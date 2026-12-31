import assert from "node:assert/strict"
import { readdirSync, readFileSync } from "node:fs"
import { join } from "node:path"
import test from "node:test"
import {
  createdTables,
  dangerousGrants,
  disabledRls,
  functions,
  rlsTables,
  stripComments,
  unsafeDefiner,
  unsafeFunctionChanges,
} from "./static-security.ts"

const migrations = readdirSync("db/migrations")
  .filter((name) => name.endsWith(".sql"))
  .sort()
  .map((name) => ({
    name,
    sql: stripComments(readFileSync(join("db/migrations", name), "utf8")),
  }))
const allSql = migrations.map((migration) => migration.sql).join("\n")

test("finds a nonempty migration inventory and pins every definer function to empty search_path", () => {
  const definers = migrations.flatMap((migration) =>
    functions(migration.sql)
      .filter((fn) => /\bsecurity\s+definer\b/i.test(fn.header))
      .map((fn) => ({ ...fn, file: migration.name })),
  )
  assert.ok(migrations.length >= 262)
  assert.ok(definers.length > 600)
  assert.deepEqual(migrations.flatMap((m) => unsafeFunctionChanges(m.sql)), [])
  assert.deepEqual(
    definers.filter(unsafeDefiner).map((fn) => `${fn.file}: ${fn.name}`),
    [],
  )
})

test("enables RLS for all public tables and disallows disabling RLS", () => {
  const tables = createdTables(allSql)
  assert.ok(tables.length > 200)
  const enabled = rlsTables(allSql)
  assert.deepEqual(
    tables.filter((table) => !enabled.has(table.slice("public.".length))),
    [],
  )
  assert.deepEqual(disabledRls(allSql), [])
})

test("rejects anonymous/PUBLIC grants except the two session-scoped mobile push cleanup RPCs", () => {
  const permitted = new Set([
    "function public . set_mobile_push_workspace ( uuid )",
    "function public . clear_session_mobile_push ( )",
  ])
  const grants = migrations.flatMap((migration) =>
    dangerousGrants(migration.sql).map((grant) => ({ ...grant, file: migration.name })),
  )
  assert.deepEqual(
    grants.map((grant) => grant.target).sort(),
    [...permitted].sort(),
  )
  assert.deepEqual(
    grants.filter(
      (grant) =>
        grant.file !== "20261120034500_mobile_push_lifecycle.sql" ||
        grant.privileges.join(" ") !== "execute" ||
        !permitted.has(grant.target) ||
        grant.roles.join(",") !== "anon,authenticated",
    ),
    [],
  )
})

test("detects unsafe grants and DDL without mistaking string literals or comments for SQL", () => {
  for (const sql of [
    "grant select on public.fixture to public;",
    'grant all privileges on all tables in schema public to "anon";',
    "grant execute on function public.fixture() to authenticated, anon;",
    "alter default privileges in schema public grant execute on functions to public;",
    "grant authenticated to anon;",
    "do $$ begin grant select on public.fixture to anon; end $$;",
    "do $$ declare t text; begin execute format('grant select on public.%I to anon', t); end $$;",
  ]) {
    assert.equal(dangerousGrants(sql).length, 1, sql)
  }
  assert.deepEqual(dangerousGrants("-- grant all on public.fixture to anon;\nselect 'grant all on public.fixture to anon;';"), [])
  assert.deepEqual(createdTables('create table "public"."fixture" (id int);'), ["public.fixture"])
  assert.equal(rlsTables('alter table only "public"."fixture" enable row level security;').has("fixture"), true)
  assert.deepEqual(disabledRls('alter table if exists "public"."fixture" disable row level security;'), ["public.fixture"])
  assert.equal(rlsTables("select 'alter table public.fixture enable row level security';").size, 0)
  assert.equal(rlsTables("do $$ begin foreach t in array array['a'] loop execute format('alter table public.%I enable row level security', t); end loop; end $$;").has("a"), true)
  assert.equal(rlsTables("do $$ begin foreach t in array array['a'] loop execute format('alter table public.%I force row level security', t); end loop; end $$;").has("a"), false)
})

test("retains SQL audit views and definer isolation", () => {
  const rls = readFileSync("db/audit/rls.sql", "utf8")
  const guardrails = readFileSync("db/audit/guardrails.sql", "utf8")
  assert.ok(rls.includes("create or replace temp view schema_audit_rls_gaps as"))
  assert.ok(guardrails.includes("create or replace temp view schema_audit_guardrail_gaps as"))
  assert.equal(unsafeFunctionChanges("alter function public.fixture() reset search_path;").length, 1)
  assert.deepEqual(unsafeFunctionChanges("alter function public.fixture() set search_path to '';"), [])
})
