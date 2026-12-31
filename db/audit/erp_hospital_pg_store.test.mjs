// Static schema and security invariants of the obserpd book store migration (internal/erpmodules and
// internal/hospital pg_store.go). It reads the SQL text only, with the lexer of static-security.test.mjs,
// so it runs without a database; the Go store tests apply the same file to a native PostgreSQL.
import assert from "node:assert/strict"
import { readFileSync } from "node:fs"
import test from "node:test"
import { createdTables, dangerousGrants, disabledRls, functions, rlsTables, statements, stripComments } from "./static-security.ts"

const sql = stripComments(readFileSync("db/migrations/20261230000000_erp_hospital_pg_store.sql", "utf8"))
const stmts = statements(sql)
const TABLES = ["erp_book_events", "erp_journal_entries", "erp_journal_lines", "erp_closed_periods", "hospital_his_events"]

const is = (t, word) => t?.kind === "word" && t.value === word
const starts = (ts, ...words) => words.every((word, i) => is(ts[i], word))
// Keywords in lower case, literals as written, no whitespace at all: comparisons ignore layout.
const squash = (s) => s.replace(/\s+/g, "")
const text = (ts) => squash(ts.map((t) => (t.kind === "word" ? t.value : t.raw)).join(""))
const has = (ts, needle) => text(ts).includes(squash(needle))
const words = (ts) => ts.filter((t) => t.kind === "word").map((t) => t.value)
const group = (ts, from) => {
  const open = ts.findIndex((t, i) => i >= from && t.raw === "(")
  let depth = 0
  for (let i = open; i < ts.length; i++) {
    if (ts[i].raw === "(") depth++
    if (ts[i].raw === ")" && --depth === 0) return ts.slice(open + 1, i)
  }
  throw new Error("Unbalanced parentheses")
}
const split = (ts) => {
  const items = [[]]
  let depth = 0
  for (const t of ts) {
    if (t.raw === "(") depth++
    if (t.raw === ")") depth--
    if (t.raw === "," && depth === 0) items.push([])
    else items.at(-1).push(t)
  }
  return items
}

const tables = {}
for (const ts of stmts.filter((ts) => starts(ts, "create", "table"))) {
  assert.ok(starts(ts, "create", "table", "if", "not", "exists"), `${text(ts).slice(0, 60)} must use IF NOT EXISTS`)
  const items = split(group(ts, 0))
  const constraint = (item) => ["primary", "foreign", "unique", "check", "constraint"].includes(item[0].value)
  tables[`${ts[5].value}.${ts[7].value}`] = {
    columns: Object.fromEntries(items.filter((item) => !constraint(item)).map((item) => [item[0].value, item])),
    constraints: items.filter(constraint).map(text),
  }
}
const columnsOf = (table) => tables[`public.${table}`].columns
const constraintsOf = (table) => tables[`public.${table}`].constraints
// Statements inside DO blocks, and the SQL text of the format() strings they execute.
const doBodies = stmts.filter((ts) => is(ts[0], "do")).flatMap((ts) => ts.filter((t) => t.kind === "body").map((t) => statements(t.value)))
const executed = doBodies.flat().flatMap((ts) => ts.filter((t, i) => t.kind === "string" && ts[i - 1]?.raw === "(" && is(ts[i - 2], "format")))
  .map((t) => statements(t.value)[0])
const policies = executed.filter((ts) => starts(ts, "create", "policy")).map((ts) => ({
  name: ts[2].value,
  restrictive: ts.some((t, i) => is(t, "as") && is(ts[i + 1], "restrictive")),
  command: ts[ts.findIndex((t) => is(t, "for")) + 1].value,
  roles: [ts[ts.findIndex((t) => is(t, "to")) + 1].value],
  raw: text(ts),
}))

test("creates the five tenant tables in public, each with row level security enabled and forced", () => {
  assert.deepEqual(Object.keys(tables).sort(), TABLES.map((t) => `public.${t}`).sort())
  assert.deepEqual(createdTables(sql).sort(), TABLES.map((t) => `public.${t}`).sort())
  const enabled = rlsTables(sql)
  for (const table of TABLES) {
    assert.ok(enabled.has(table), `${table} enables row level security`)
    assert.ok(stmts.some((ts) => text(ts) === `altertablepublic.${table}forcerowlevelsecurity`), `${table} forces row level security`)
    assert.ok(text(columnsOf(table).organization_id).startsWith("organization_idtextnotnull"), `${table}.organization_id is text not null`)
  }
  assert.deepEqual(disabledRls(sql), [])
})

test("keeps every amount in bigint satang inside the JSON-safe range and never in floating point", () => {
  const amounts = TABLES.flatMap((table) => Object.entries(columnsOf(table)).filter(([name]) => name.endsWith("_satang")).map(([name, def]) => ({ table, name, def })))
  assert.deepEqual(amounts.map((a) => `${a.table}.${a.name}`).sort(), [
    "erp_journal_entries.total_satang", "erp_journal_lines.credit_satang", "erp_journal_lines.debit_satang", "hospital_his_events.net_satang",
  ])
  for (const { table, name, def } of amounts) {
    assert.equal(def[1].value, "bigint", `${table}.${name} is bigint`)
    assert.ok(text(def).includes("9007199254740991"), `${table}.${name} is bounded by the JSON-safe satang range`)
  }
  for (const word of ["real", "float", "float4", "float8", "double", "numeric", "decimal", "money"]) {
    assert.ok(!words(stmts.flat()).includes(word), `no ${word} anywhere in the migration`)
  }
})

test("holds the event log, ledger, period and HIS keys the Go stores rely on", () => {
  const events = columnsOf("erp_book_events")
  assert.deepEqual(Object.fromEntries(Object.entries(events).map(([name, def]) => [name, def[1].value])), {
    id: "bigserial", organization_id: "text", seq: "bigint", kind: "text", idempotency_key: "text", payload: "jsonb", created_at: "timestamptz",
  })
  assert.ok(constraintsOf("erp_book_events").includes("unique(organization_id,seq)"))
  assert.ok(constraintsOf("erp_journal_entries").includes("primarykey(organization_id,entry_id)"))
  assert.ok(constraintsOf("erp_journal_lines").includes("primarykey(organization_id,entry_id,line_no)"))
  assert.ok(constraintsOf("erp_journal_lines").includes("check(debit_satang>=0andcredit_satang>=0)"))
  assert.ok(constraintsOf("erp_journal_lines").includes("check((debit_satang>0)<>(credit_satang>0))"), "exactly one side of a line is positive")
  assert.ok(constraintsOf("erp_closed_periods").includes("primarykey(organization_id,period_ym)"))
  for (const table of ["erp_journal_entries", "erp_closed_periods"]) {
    assert.ok(constraintsOf(table).includes("foreignkey(organization_id,event_seq)referencespublic.erp_book_events(organization_id,seq)"), `${table} rows name their event`)
    assert.ok(stmts.some((ts) => starts(ts, "create", "index", "if", "not", "exists") && has(ts, `on public.${table} (organization_id, event_seq)`)), `${table} indexes its event key`)
  }
  assert.ok(constraintsOf("hospital_his_events").includes("unique(organization_id,seq)"))
  // DB-level DFT^P03 idempotency: a posted message key is unique per organisation.
  assert.ok(stmts.some((ts) => text(ts) === squash(`createuniqueindexifnotexistshospital_his_events_posted_key
    onpublic.hospital_his_events(organization_id,hospital_id,sending_app,message_control_id)wherekind='posted'`)))
})

test("lets the daemon role read and append one organisation's rows, nothing more", () => {
  assert.deepEqual(dangerousGrants(sql), [])
  const grants = stmts.filter((ts) => is(ts[0], "grant"))
  assert.ok(grants.length > 0)
  for (const ts of grants) {
    const on = ts.findIndex((t) => is(t, "on"))
    const to = ts.findIndex((t) => is(t, "to"))
    assert.deepEqual(words(ts.slice(to + 1)), ["boombignose_app"], text(ts))
    assert.ok(words(ts.slice(1, on)).every((p) => ["select", "insert", "usage"].includes(p)), `${text(ts)} grants only select, insert or usage`)
  }
  assert.ok(stmts.some((ts) => starts(ts, "revoke", "all") && TABLES.every((t) => has(ts, `public.${t}`)) && is(ts.at(-1), "public")))
  const tenant = "organization_id = (select current_setting('app.organization_id', true))"
  const permissive = policies.filter((p) => !p.restrictive)
  assert.deepEqual(permissive.map((p) => [p.name, p.command, p.roles.join()]), [["tenant_read", "select", "boombignose_app"], ["tenant_append", "insert", "boombignose_app"]])
  assert.ok(permissive[0].raw.endsWith(squash(`using (${tenant})`)), "reads are scoped once per statement")
  assert.ok(permissive[1].raw.endsWith(squash(`with check (${tenant})`)), "appends are checked once per statement")
  const loop = doBodies.flat().find((ts) => has(ts, "create policy tenant_read"))
  assert.ok(has(loop, `foreach t in array array[${TABLES.map((t) => `'${t}'`).join(",")}]`), "every table gets the tenant policies")
  assert.deepEqual(functions(sql), [], "no function, so no definer surface")
})

test("creates boombignose_app locked and hands it only to the native daemon login", () => {
  const roleBlock = doBodies.find((body) => body.some((ts) => has(ts, "create role boombignose_app")))
  assert.ok(roleBlock.some((ts) => has(ts, "create role boombignose_app nologin noinherit nosuperuser nocreatedb nocreaterole noreplication nobypassrls")))
  const block = text(roleBlock.flat())
  assert.ok(block.includes(squash("raise exception 'boombignose_app must remain a locked non-privileged role'")))
  assert.ok(block.includes(squash("if exists (select 1 from pg_roles where rolname = 'boombignose_rest') then grant boombignose_app to boombignose_rest")))
  const memberships = doBodies.flat().flat().filter((t, i, all) => is(all[i - 1], "grant") && t.value === "boombignose_app")
  assert.equal(memberships.length, 1, "boombignose_app is granted to one login only")
})

test("guards every Supabase-only statement, so the file also runs on a bare PostgreSQL", () => {
  for (const ts of stmts.filter((ts) => !is(ts[0], "do"))) {
    for (const word of ["anon", "authenticated", "service_role", "authenticator", "private"]) {
      assert.ok(!words(ts).includes(word), `${text(ts).slice(0, 60)} names ${word} outside a guarded block`)
    }
  }
  const revokes = doBodies.find((body) => body.some((ts) => has(ts, "foreach r in array array['anon','authenticated','service_role']")))
  assert.ok(text(revokes.flat()).includes(squash("if exists (select 1 from pg_roles where rolname = r) then")))
  const guardrails = doBodies.find((body) => body.some((ts) => has(ts, "insert into private.guardrail_table_rules")))
  assert.ok(text(guardrails.flat()).includes(squash("if to_regclass('private.guardrail_table_rules') is null then return")))
  const session = policies.filter((p) => p.restrictive)
  assert.deepEqual(session.map((p) => [p.name, p.command, p.roles.join()]), [["guardrail_session", "all", "authenticated"]])
})
