// Static security and schema invariants of the high-transaction hospital migration. It reads the SQL
// text only (the same lexer as static-security.test.mjs), so it runs without a database.
import assert from "node:assert/strict"
import { existsSync, readFileSync } from "node:fs"
import test from "node:test"
import {
  createdTables,
  dangerousGrants,
  disabledRls,
  functions,
  rlsTables,
  statements,
  stripComments,
  unsafeDefiner,
  unsafeFunctionChanges,
} from "./static-security.ts"

const DIR = "db/migrations"
const FILE = "20261202000100_hospital_high_tx_erp.sql"
const sql = stripComments(readFileSync(`${DIR}/${FILE}`, "utf8"))
const stmts = statements(sql)

const is = (t, word) => t?.kind === "word" && t.value === word
const starts = (ts, ...words) => words.every((word, i) => is(ts[i], word))
// Keywords in lower case, literals as written, no whitespace: comparisons ignore layout.
const text = (ts) => ts.map((t) => (t.kind === "word" ? t.value : t.raw)).join("")
const squash = (s) => s.replace(/\s+/g, "")
const has = (ts, needle) => text(ts).includes(squash(needle))
const whole = stmts.map(text).join(";")
const relation = (ts, i) => `${ts[i].value}.${ts[i + 2].value}`
const wordsIn = (ts) => ts.filter((t) => t.kind === "word").map((t) => t.value)
const group = (ts, from) => {
  const open = ts.findIndex((t, i) => i >= from && t.raw === "(")
  let depth = 0
  for (let i = open; i < ts.length; i++) {
    if (ts[i].raw === "(") depth++
    if (ts[i].raw === ")" && --depth === 0) return { open, close: i, inner: ts.slice(open + 1, i) }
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

const QUEUE = "public.hospital_his_charge_queue"
const LEDGER = "private.hospital_doctor_fee_ledger"
const VAT = "public.hospital_mixed_vat_periods"
const LOTS = "public.hospital_pharmacy_lot_fefo"
const CONTRACTS = "public.hospital_longstay_contracts"
const PUBLIC_TABLES = [QUEUE, VAT, LOTS, CONTRACTS]
const TABLES = [...PUBLIC_TABLES, LEDGER]
const MAX = 9007199254740991n

const tables = {}
const partitions = []
for (const ts of stmts.filter((ts) => starts(ts, "create", "table"))) {
  assert.ok(starts(ts, "create", "table", "if", "not", "exists"), `${text(ts).slice(0, 60)} must use IF NOT EXISTS`)
  const name = relation(ts, 5)
  if (ts.some((t, i) => is(t, "partition") && is(ts[i + 1], "of"))) {
    partitions.push({ name, parent: relation(ts, ts.findIndex((t) => is(t, "of")) + 1) })
    continue
  }
  const body = group(ts, 0)
  const items = split(body.inner)
  const isConstraint = (item) => ["primary", "foreign", "unique", "check", "constraint"].includes(item[0].value)
  tables[name] = {
    columns: items.filter((item) => !isConstraint(item)).map((item) => ({ name: item[0].value, type: item[1].value, def: item })),
    constraints: items.filter(isConstraint),
    tail: ts.slice(body.close + 1),
  }
}
// The DO block that creates the policies of the four ordinary tables.
const policyLoop = stmts.find((ts) => is(ts[0], "do")).find((t) => t.kind === "body").value
const column = (table, name) => tables[table].columns.find((c) => c.name === name)
const allColumns = TABLES.flatMap((table) => tables[table].columns.map((c) => ({ table, ...c })))

const indexes = stmts.filter((ts) => starts(ts, "create", "index")).map((ts) => {
  assert.ok(starts(ts, "create", "index", "if", "not", "exists"), `${text(ts).slice(0, 60)} must use IF NOT EXISTS`)
  const on = ts.findIndex((t) => is(t, "on"))
  const inc = ts.findIndex((t) => is(t, "include"))
  return {
    name: ts[5].value,
    table: relation(ts, on + 1),
    method: is(ts[on + 4], "using") ? ts[on + 5].value : "btree",
    keys: wordsIn(group(ts, on).inner),
    include: inc < 0 ? [] : wordsIn(group(ts, inc).inner),
    partial: ts.some((t) => is(t, "where")),
    covering: inc >= 0,
  }
})

const triggers = stmts.filter((ts) => starts(ts, "create", "trigger") || starts(ts, "create", "or", "replace", "trigger")).map((ts) => {
  assert.ok(starts(ts, "create", "or", "replace", "trigger"), `${text(ts).slice(0, 60)} must use OR REPLACE`)
  const on = ts.findIndex((t) => is(t, "on"))
  const fn = ts.findIndex((t) => is(t, "function"))
  const when = ts.findIndex((t) => is(t, "when"))
  return {
    name: ts[4].value,
    table: relation(ts, on + 1),
    timing: ts[5].value,
    events: wordsIn(ts.slice(6, on)).filter((w) => w !== "or"),
    fn: relation(ts, fn + 1),
    args: ts.slice(fn + 4).filter((t) => t.kind === "string").map((t) => t.value),
    when: when < 0 ? "" : text(ts.slice(when, fn - 1)),
  }
})
const triggersOn = (table) => triggers.filter((t) => t.table === table)

// { privilege: "insert", columns: [...] }; columns is null for a grant on the whole relation.
const grants = stmts.filter((ts) => is(ts[0], "grant")).flatMap((ts) => {
  const on = ts.findIndex((t) => is(t, "on"))
  const to = ts.findIndex((t) => is(t, "to"))
  const targets = text(ts.slice(on + 1, to))
  return split(ts.slice(1, on)).flatMap((item) => (targets.startsWith("function") ? [targets] : targets.split(",")).map((target) => ({
    privilege: item[0].value, columns: item.length > 1 ? wordsIn(group(item, 0).inner) : null,
    target, roles: wordsIn(ts.slice(to + 1)), raw: text(ts),
  })))
})
// Columns the database fills in or that only move after creation.
const SERVER_SET = ["id", "created_at", "received_at", "created_by", "posted_at", "recalled_at", "recalled_by"]
const LIFECYCLE = ["status", "journal_entry_id", "rejection_code", "excursion_at", "recall_status", "recall_ref"]

test("creates exactly the five hospital relations and the monthly partitions", () => {
  assert.deepEqual(Object.keys(tables).sort(), [...TABLES].sort())
  assert.deepEqual(createdTables(sql).sort(), [...PUBLIC_TABLES].sort())
  assert.ok(has(tables[LEDGER].tail, "partition by range (period_month)"))
  assert.deepEqual(partitions, [{ name: "private.hospital_doctor_fee_ledger_default", parent: LEDGER }])
  // The API name of the ledger is a view that runs with the caller's rights.
  assert.ok(whole.includes(squash("create or replace view public.hospital_doctor_fee_ledger with (security_invoker = true) as select")))
  assert.ok(whole.includes(squash("from private.hospital_doctor_fee_ledger;")))
})

test("is additive and can run twice", () => {
  const allowed = [
    ["create", "table"], ["create", "index"], ["create", "or", "replace", "function"], ["create", "or", "replace", "trigger"],
    ["create", "or", "replace", "view"], ["create", "policy"], ["drop", "policy", "if", "exists"], ["alter", "table"],
    ["revoke"], ["grant"], ["insert"], ["do"], ["select"], ["comment"],
  ]
  for (const ts of stmts) assert.ok(allowed.some((words) => starts(ts, ...words)), `unexpected statement: ${text(ts).slice(0, 80)}`)
  for (const ts of stmts.filter((ts) => is(ts[0], "alter"))) {
    assert.match(text(ts), /^altertable(public|private)\.hospital_[a-z_]+(enable|force)rowlevelsecurity$/)
  }
  for (const ts of stmts.filter((ts) => is(ts[0], "insert"))) assert.ok(wordsIn(ts).join(" ").includes("on conflict"), text(ts).slice(0, 60))
  for (const ts of stmts.filter((ts) => is(ts[0], "select"))) assert.match(text(ts), /^selectprivate\.hospital_ensure_month_partitions\(date'2026-12-01',25\)$/)
  // A policy cannot be replaced, so each one is dropped first, here and inside the loop.
  const policies = stmts.filter((ts) => starts(ts, "create", "policy"))
  assert.equal(policies.length, 3)
  for (const ts of policies) {
    const dropped = `droppolicyifexists${ts[2].value}on${relation(ts, 4)}`
    assert.equal(text(stmts[stmts.indexOf(ts) - 1]), dropped)
  }
  assert.ok(squash(policyLoop).includes(squash("execute format('drop policy if exists %I on public.%I', p.policy, t.tbl); execute format('create policy %I on public.%I %s'")))
  assert.deepEqual(disabledRls(sql), [])
  assert.deepEqual(unsafeFunctionChanges(sql), [])
})

test("isolates tenants with forced row level security on every table", () => {
  const enabled = rlsTables(sql)
  for (const table of PUBLIC_TABLES) assert.ok(enabled.has(table.slice("public.".length)), table)
  for (const table of [...TABLES, "private.hospital_doctor_fee_ledger_default"]) {
    assert.ok(whole.includes(`altertable${table}enablerowlevelsecurity;`), table)
    assert.ok(whole.includes(`altertable${table}forcerowlevelsecurity;`), table)
  }
  for (const table of TABLES) {
    assert.ok(has(column(table, "org_id").def, "org_id uuid not null references public.organizations(id) on delete cascade"), table)
  }
  // The ordinary tables are registered and carry the standard policy set of a module table.
  for (const [table, module] of [[QUEUE, "finance"], [VAT, "finance"], [LOTS, "inventory"], [CONTRACTS, "finance"]]) {
    const name = table.slice("public.".length)
    assert.ok(whole.includes(`('public','${name}','module','{${module}}','{${module}}',`), `${table} guardrail rule`)
    assert.ok(squash(policyLoop).includes(`('${name}','${module}',`), `${table} policy loop`)
    assert.deepEqual(triggersOn(table).filter((t) => t.name === "guard_module_action").map((t) => [t.timing, t.events.join(), t.fn]),
      [["before", "insert,update,delete", "private.guard_module_action"]], `${table} action guard`)
  }
  const loop = policyLoop
  for (const policy of ["tenant_read", "tenant_insert", "tenant_update", "guardrail_session", "workspace_sso_session",
    "guardrail_module_read", "guardrail_module_insert", "guardrail_module_update", "guardrail_module_delete", "module_view"]) {
    assert.match(loop, new RegExp(`\\('${policy}', (true|false), `), policy)
  }
  assert.equal(loop.match(/to authenticated/g).length, 10)
  assert.equal(loop.match(/as restrictive/g).length, 7)
  // Both spellings: the once-per-statement helpers when they exist, else the per-row forms that
  // 20261205010000_rls_initplan_helpers.sql rewrites.
  for (const form of [
    "'org_id = any ((select private.member_org_ids())::uuid[])'", "'private.is_org_member(org_id)'",
    "'(org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]))'", "'private.workspace_sso_allowed(org_id)'",
    "'org_id = any ((select private.module_org_ids(%L::text[]))::uuid[])'", "'private.has_any_module(org_id, %L::text[])'",
    "'org_id = any ((select private.module_action_org_ids(%L::text, ''access''::text))::uuid[])'",
    "'private.has_module_action(org_id, %L::text, ''access''::text)'",
    "(select private.session_assurance_allowed())",
  ]) assert.ok(loop.includes(form), form)
  // The ledger: one set computed per statement, built from the reviewed per-row helpers.
  for (const policy of [
    "create policy tenant_read on private.hospital_doctor_fee_ledger for select to authenticated using (org_id = any ((select private.hospital_finance_org_ids('access'))::uuid[]))",
    "create policy tenant_insert on private.hospital_doctor_fee_ledger for insert to authenticated with check (org_id = any ((select private.hospital_finance_org_ids('create'))::uuid[]))",
    "create policy guardrail_session on private.hospital_doctor_fee_ledger as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))",
  ]) assert.ok(whole.includes(squash(policy)), policy)
  const scope = functions(sql).find((fn) => fn.name === "private.hospital_finance_org_ids")
  for (const rule of ["m.user_id = (select auth.uid())", "m.deactivated_at is null", "private.workspace_sso_allowed(m.org_id)",
    "private.has_any_module(m.org_id, '{finance}'::text[])", "private.has_module_action(m.org_id, 'finance', p_action)"]) {
    assert.ok(squash(scope.body).includes(squash(rule)), rule)
  }
})

test("grants no anonymous access and no way to delete or rewrite a row", () => {
  assert.deepEqual(dangerousGrants(sql), [])
  assert.deepEqual(grants.filter((g) => g.roles.some((role) => !["authenticated", "service_role"].includes(role))), [])
  const VIEW = "public.hospital_doctor_fee_ledger"
  const onRelations = grants.filter((g) => !g.target.startsWith("function"))
  for (const g of onRelations) assert.ok([...TABLES, VIEW].includes(g.target), g.raw)
  // The server role gets the stored ledger whole; it bypasses row level security by design.
  assert.deepEqual(onRelations.filter((g) => g.roles.includes("service_role")).map((g) => [g.target, g.privilege, g.columns]),
    [[LEDGER, "select", null], [LEDGER, "insert", null]])
  // Members: SELECT on the relation, INSERT and UPDATE only by column. Nothing else, on any relation.
  const member = onRelations.filter((g) => g.roles.includes("authenticated"))
  for (const g of member) {
    assert.ok(g.privilege === "select" ? g.columns === null : ["insert", "update"].includes(g.privilege) && g.columns?.length > 0, g.raw)
  }
  for (const relationName of [...TABLES, VIEW]) {
    const stored = tables[relationName === VIEW ? LEDGER : relationName]
    const of = (privilege) => member.filter((g) => g.target === relationName && g.privilege === privilege)
    assert.equal(of("select").length, 1, `${relationName} select`)
    assert.equal(of("insert").length, 1, `${relationName} insert`)
    const insertable = of("insert")[0].columns
    assert.deepEqual(insertable.filter((name) => [...SERVER_SET, ...LIFECYCLE].includes(name)), [], `${relationName} insert`)
    assert.deepEqual(insertable.filter((name) => !stored.columns.some((c) => c.name === name)), [], `${relationName} unknown column`)
    // Every column a row needs is insertable, so the grant does not make the table unusable.
    const required = stored.columns.filter((c) => has(c.def, "not null") && !c.def.some((t) => is(t, "default"))).map((c) => c.name)
    assert.deepEqual(required.filter((name) => !insertable.includes(name)), [], `${relationName} required column`)
  }
  assert.deepEqual(member.find((g) => g.target === VIEW && g.privilege === "insert").columns,
    member.find((g) => g.target === LEDGER && g.privilege === "insert").columns)
  // UPDATE exists on three tables, only for lifecycle columns the immutability trigger lets change.
  const updatable = Object.fromEntries(member.filter((g) => g.privilege === "update").map((g) => [g.target, g.columns]))
  assert.deepEqual(updatable, {
    [QUEUE]: ["status", "journal_entry_id", "rejection_code"],
    [LOTS]: ["excursion_at", "recall_status", "recall_ref"],
    [CONTRACTS]: ["status", "end_date"],
  })
  for (const [table, columns] of Object.entries(updatable)) {
    const guard = triggersOn(table).find((t) => t.fn === "private.hospital_guard_columns")
    for (const name of columns) assert.ok(guard.args.includes(name), `${table}.${name} is granted but not a lifecycle column`)
  }
  for (const table of [...PUBLIC_TABLES, VIEW]) {
    assert.ok(stmts.some((ts) => is(ts[0], "revoke") && text(ts).includes(table) && text(ts).endsWith("frompublic,anon,authenticated")), table)
  }
  assert.ok(whole.includes(squash("revoke all on private.hospital_doctor_fee_ledger from public, anon, authenticated, service_role;")))
  assert.ok(whole.includes(squash("revoke all on private.hospital_doctor_fee_ledger_default from public, anon, authenticated, service_role;")))
  assert.deepEqual(grants.filter((g) => g.target.startsWith("function")).map((g) => [g.target, g.privilege, g.roles.join()]).sort(), [
    ["functionprivate.hospital_ensure_month_partitions(date,integer)", "execute", "service_role"],
    ["functionprivate.hospital_finance_org_ids(text)", "execute", "authenticated"],
  ])
})

test("keeps facts immutable: no update outside lifecycle columns, no delete", () => {
  const reject = "private.hospital_reject_change"
  for (const table of TABLES) {
    const list = triggersOn(table)
    assert.ok(list.some((t) => t.timing === "before" && t.events.includes("delete") && t.fn === reject && !t.when), `${table} delete`)
    assert.ok(list.some((t) => t.timing === "before" && t.events.includes("update") && !t.when
      && [reject, "private.hospital_guard_columns"].includes(t.fn)), `${table} update`)
  }
  // Append-only tables: the ledger refuses every update, a VAT revision only loses its author.
  assert.deepEqual(triggersOn(LEDGER).map((t) => [t.name, t.events.join(), t.fn]), [["hospital_append_only", "update,delete", reject]])
  assert.deepEqual(triggersOn(VAT).find((t) => t.fn === "private.hospital_guard_columns").args, ["created_by"])
  // Lifecycle tables: a posted line, an ended contract and a recall never move back.
  const frozen = (table) => triggersOn(table).find((t) => t.name === "hospital_frozen" && t.fn === reject).when
  assert.equal(frozen(QUEUE), squash("when (old.status <> 'queued')"))
  assert.equal(frozen(CONTRACTS), squash("when (old.status in ('ended', 'cancelled'))"))
  assert.ok(frozen(LOTS).includes(squash("old.recall_status = 'recalled' and (new.recall_status <> 'recalled' or new.recall_ref is distinct from old.recall_ref or new.recalled_at is distinct from old.recalled_at)")))
  // The moment and the author of a posting or a recall come from the server.
  const stamp = (table) => triggersOn(table).filter((t) => t.name === "hospital_stamp").map((t) => [t.timing, t.events.join(), t.fn, t.when])
  assert.deepEqual(stamp(QUEUE), [["before", "update", "private.hospital_stamp_posted", squash("when (old.status = 'queued' and new.status = 'posted')")]])
  assert.deepEqual(stamp(LOTS), [["before", "update", "private.hospital_stamp_recall", squash("when (old.recall_status = 'none' and new.recall_status = 'recalled')")]])
  const body = (name) => squash(functions(sql).find((fn) => fn.name === name).body)
  assert.ok(body("private.hospital_stamp_posted").includes("new.posted_at:=now();"))
  assert.ok(body("private.hospital_stamp_recall").includes("new.recalled_at:=now();new.recalled_by:=auth.uid();"))
  const guards = functions(sql).filter((fn) => [reject, "private.hospital_guard_columns"].includes(fn.name))
  assert.equal(guards.length, 2)
  assert.ok(squash(guards.find((fn) => fn.name === reject).body).includes(squash("if tg_op = 'DELETE' and pg_trigger_depth() > 1 then return old; end if; raise exception")))
  assert.ok(squash(guards.find((fn) => fn.name !== reject).body).includes(squash("if to_jsonb(old) - tg_argv is distinct from to_jsonb(new) - tg_argv then raise exception")))
})

test("stores money as integer satang and rates as integer basis points", () => {
  const money = allColumns.filter((c) => c.name.endsWith("_satang"))
  assert.equal(money.length, 16)
  for (const c of money) {
    assert.equal(c.type, "bigint", `${c.table}.${c.name}`)
    assert.ok(has(c.def, `${c.name} bigint not null`), `${c.table}.${c.name} must be NOT NULL`)
    assert.match(text(c.def), new RegExp(`check\\(${c.name}between(-${MAX}|0)and${MAX}\\)`), `${c.table}.${c.name} bound`)
  }
  assert.deepEqual(allColumns.filter((c) => c.name.endsWith("_bps")).map((c) => text(c.def)),
    [squash("share_bps integer not null default 0 check (share_bps between 0 and 10000)")])
  // No floating point, no decimal and no currency type anywhere in the file.
  const types = new Set(allColumns.map((c) => c.type))
  assert.deepEqual([...types].sort(), ["bigint", "boolean", "date", "integer", "smallint", "text", "timestamptz", "uuid"])
  assert.doesNotMatch(sql, /\b(real|float4|float8|float|double\s+precision|money|numeric|decimal)\b/i)
})

test("makes HIS intake idempotent and self-balancing", () => {
  const t = tables[QUEUE]
  const rule = (needle) => assert.ok(t.constraints.some((c) => has(c, needle)), needle)
  rule("primary key (org_id, his_message_id)")
  rule("check (net_satang = gross_satang - discount_satang)")
  rule("check ((event_kind = 'charge') = (reverses_message_id is null))")
  rule("then gross_satang >= 0 and discount_satang between 0 and gross_satang and vat_satang between 0 and net_satang")
  rule("else gross_satang <= 0 and discount_satang between gross_satang and 0 and vat_satang between net_satang and 0 end")
  rule("check (vat_treatment = 'vatable' or vat_satang = 0)")
  rule("check ((status = 'posted') = (posted_at is not null))")
  rule("check (num_nulls(posted_at, journal_entry_id) in (0, 2))")
  rule("foreign key (org_id, journal_entry_id) references public.journal_entries (org_id, id)")
  assert.ok(has(column(QUEUE, "payload_sha256").def, "check (payload_sha256 ~ '^[0-9a-f]{64}$')"))
  assert.ok(has(column(QUEUE, "payer_type").def, "in ('SELF_PAY', 'INSURER_GOP', 'SSO', 'NHSO_UCEP', 'CSMBS', 'CORPORATE')"))
  assert.ok(has(column(QUEUE, "event_kind").def, "in ('charge', 'void', 'credit_note')"))
})

test("classifies doctor fees by Revenue Code section 40 and partitions the ledger by month", () => {
  const t = tables[LEDGER]
  const rule = (needle) => assert.ok(t.constraints.some((c) => has(c, needle)), needle)
  assert.ok(has(column(LEDGER, "income_category").def, "check (income_category in ('40(1)', '40(2)', '40(6)'))"))
  assert.ok(has(column(LEDGER, "wht_form").def, "check (wht_form in ('PND1', 'PND3', 'PND53'))"))
  assert.ok(has(column(LEDGER, "fee_state").def, "in ('ACCRUED', 'HELD_INSURANCE', 'PAYABLE', 'PAID')"))
  assert.ok(has(column(LEDGER, "period_month").def, "check (isfinite(period_month) and extract(day from period_month) = 1)"))
  rule("check ((income_category in ('40(1)', '40(2)')) = (wht_form = 'PND1'))")
  rule("check (net_satang = fee_satang - wht_satang)")
  rule("check (wht_satang between least(fee_satang, 0) and greatest(fee_satang, 0))")
  // A partitioned table can only enforce keys that contain the partition column.
  rule("primary key (org_id, period_month, id)")
  rule("unique (org_id, period_month, physician_ref, source_ref, entry_kind, fee_state)")
})

test("checks the 90% rule of mixed VAT in whole satang", () => {
  const t = tables[VAT]
  const rule = (needle) => assert.ok(t.constraints.some((c) => has(c, needle)), needle)
  rule("check (creditable_input_vat_satang + disallowed_input_vat_satang = common_input_vat_satang)")
  rule("check (rule_applied <> 'exempt_90_all_disallowed' or (creditable_input_vat_satang = 0 and exempt_revenue_satang > 0 and exempt_revenue_satang * 10 >= (exempt_revenue_satang + vatable_revenue_satang) * 9))")
  rule("check (rule_applied <> 'vatable_90_all_creditable' or (disallowed_input_vat_satang = 0 and vatable_revenue_satang > 0 and vatable_revenue_satang * 10 >= (exempt_revenue_satang + vatable_revenue_satang) * 9))")
  rule("unique (org_id, branch_code, tax_month, revision)")
  // The cross-multiplication is the 90% boundary exactly, and cannot overflow a bigint at the column bounds.
  const atLeast90 = (part, other) => part > 0n && part * 10n >= (part + other) * 9n
  assert.equal(atLeast90(0n, 0n), false)
  assert.equal(atLeast90(8999n, 1001n), false)
  assert.equal(atLeast90(9000n, 1000n), true)
  assert.ok((MAX + MAX) * 9n < 2n ** 63n && MAX * 10n < 2n ** 63n)
})

test("tracks pharmacy lots by drug code, expiry, cold chain and recall", () => {
  const t = tables[LOTS]
  assert.ok(has(column(LOTS, "tmt_code").def, "tmt_code text not null check (tmt_code ~ '^[0-9]{24}$')"))
  assert.ok(has(column(QUEUE, "tmt_code").def, "check (tmt_code ~ '^[0-9]{24}$')"))
  assert.ok(has(column(LOTS, "expiry_date").def, "expiry_date date not null"))
  assert.ok(has(column(LOTS, "cold_chain_2_8c").def, "cold_chain_2_8c boolean not null default false"))
  assert.ok(has(column(LOTS, "recall_status").def, "check (recall_status in ('none', 'recalled'))"))
  const rule = (needle) => assert.ok(t.constraints.some((c) => has(c, needle)), needle)
  rule("primary key (org_id, lot_id)")
  rule("foreign key (org_id, lot_id) references public.stock_lots (org_id, id) on delete cascade")
  rule("check (num_nulls(recalled_at, recall_ref) in (0, 2))")
  rule("check ((recall_status = 'recalled') = (recalled_at is not null and recall_ref is not null))")
  rule("check (excursion_at is null or (cold_chain_2_8c and isfinite(excursion_at)))")
  const pick = stmts.find((ts) => has(ts, "create index if not exists hospital_pharmacy_lot_fefo_pick_idx"))
  assert.ok(has(pick, "(org_id, tmt_code, expiry_date) include (lot_id, cold_chain_2_8c) where recall_status = 'none' and excursion_at is null"))
})

test("holds longstay contracts with a VAT-able and an exempt monthly fee", () => {
  const names = tables[CONTRACTS].columns.map((c) => c.name)
  for (const name of ["contract_no", "resident_ref", "unit_ref", "package_code", "start_date", "end_date", "billing_day",
    "vatable_monthly_satang", "exempt_monthly_satang", "deposit_satang", "status"]) assert.ok(names.includes(name), name)
  const rule = (needle) => assert.ok(tables[CONTRACTS].constraints.some((c) => has(c, needle)), needle)
  rule("unique (org_id, contract_no)")
  rule("check (end_date is null or end_date >= start_date)")
  rule("check (status <> 'ended' or end_date is not null)")
  rule("check (vatable_monthly_satang + exempt_monthly_satang <= 9007199254740991)")
  assert.ok(has(column(CONTRACTS, "billing_day").def, "check (billing_day between 1 and 28)"))
})

test("stays a back-office ledger: no clinical data, no patient identity, no card number", () => {
  const forbidden = /diagnos|icd|symptom|clinical|soap|allerg|dos(e|age)|prescri|lab_|vital|patient_(name|id)|(first|last|full)_name|birth|dob|national_id|citizen|passport|address|phone|email|(^|_)hn(_|$)|(^|_)pan(_|$)|card|cvv|cvc|payload$|raw_|note|comment|remark|description|memo/
  assert.deepEqual(allColumns.filter((c) => forbidden.test(c.name)).map((c) => `${c.table}.${c.name}`), [])
  // No free text: every text column is limited to a list of values or to a pattern without spaces.
  const free = allColumns.filter((c) => c.type === "text" && !/check\(\w+(in\(|~')/.test(text(c.def)))
  assert.deepEqual(free.map((c) => `${c.table}.${c.name}`), [])
  for (const c of allColumns.filter((c) => c.type === "text" && text(c.def).includes("~'"))) {
    const pattern = c.def.find((t) => t.kind === "string" && t.value.startsWith("^")).value
    assert.doesNotMatch(pattern, /[ \s]|\\s|\.\*|\.\+/, `${c.table}.${c.name} pattern admits free text`)
    assert.ok(pattern.endsWith("$"), `${c.table}.${c.name} pattern is not anchored`)
  }
  const privacyInsert = stmts.find((ts) => starts(ts, "insert", "into", "public") && is(ts[4], "privacy_classification"))
  assert.ok(privacyInsert, "privacy_classification insert")
  for (const name of [...PUBLIC_TABLES, "public.hospital_doctor_fee_ledger"].map((r) => r.slice("public.".length))) {
    assert.ok(has(privacyInsert, `'${name}'`), `privacy_classification includes ${name}`)
  }
  const personalCols = ["encounter_ref", "physician_ref", "resident_ref", "created_by", "recalled_by"]
  for (const col of personalCols) assert.ok(allColumns.some((c) => c.name === col), col)
  assert.ok(has(privacyInsert, `case when a.attname in (${personalCols.map((c) => `'${c}'`).join(", ")}) then 'personal' else 'internal' end`))
})

test("indexes every foreign key and the high-volume queries", () => {
  for (const index of indexes) assert.ok(TABLES.includes(index.table), index.name)
  for (const table of TABLES) {
    const keys = [
      ...tables[table].constraints.filter((c) => has(c, "primary key") || c.some((t) => is(t, "unique"))).map((c) => wordsIn(group(c, 0).inner)),
      ...indexes.filter((i) => i.table === table && i.method === "btree" && !i.partial).map((i) => i.keys),
    ]
    const foreign = [
      ...tables[table].columns.filter((c) => c.def.some((t) => is(t, "references"))).map((c) => [c.name]),
      ...tables[table].constraints.filter((c) => starts(c, "foreign", "key")).map((c) => wordsIn(group(c, 0).inner)),
    ]
    assert.ok(foreign.length >= 1, table)
    for (const fk of foreign) {
      const supported = keys.some((k) => k.length >= fk.length && fk.every((name) => k.slice(0, fk.length).includes(name)))
      assert.ok(supported, `${table} foreign key (${fk}) has no supporting index`)
    }
  }
  const named = Object.fromEntries(indexes.map((i) => [i.name, i]))
  for (const name of ["hospital_his_charge_queue_tieout_idx", "hospital_his_charge_queue_journal_idx", "hospital_doctor_fee_ledger_tax_idx",
    "hospital_doctor_fee_ledger_state_idx", "hospital_pharmacy_lot_fefo_pick_idx", "hospital_longstay_contracts_billing_idx"]) {
    assert.ok(named[name].covering && named[name].keys[0] === "org_id", `${name} must be a composite covering index led by org_id`)
  }
  assert.deepEqual(named.hospital_his_charge_queue_tieout_idx.keys, ["org_id", "service_date", "branch_code", "payer_type"])
  assert.deepEqual(named.hospital_doctor_fee_ledger_tax_idx.keys, ["org_id", "period_month", "income_category", "wht_form"])
  assert.ok(named.hospital_doctor_fee_ledger_tax_idx.include.includes("branch_code"))
  assert.ok(named.hospital_longstay_contracts_billing_idx.include.includes("branch_code"))
  assert.ok(named.hospital_his_charge_queue_pending_idx.partial)
  assert.deepEqual([named.hospital_his_charge_queue_received_brin.method, named.hospital_his_charge_queue_received_brin.keys], ["brin", ["received_at"]])
  assert.deepEqual([named.hospital_doctor_fee_ledger_created_brin.method, named.hospital_doctor_fee_ledger_created_brin.keys], ["brin", ["created_at"]])
})

test("pins every function and keeps the partition helper server-side", () => {
  const all = functions(sql)
  assert.deepEqual(all.map((fn) => fn.name).sort(), ["private.hospital_ensure_month_partitions", "private.hospital_finance_org_ids",
    "private.hospital_guard_columns", "private.hospital_reject_change", "private.hospital_stamp_posted", "private.hospital_stamp_recall"])
  for (const fn of all) assert.ok(/set search_path = ''/.test(fn.header), `${fn.name} must pin an empty search_path`)
  const definers = all.filter((fn) => /\bsecurity definer\b/.test(fn.header))
  assert.deepEqual(definers.map((fn) => fn.name).sort(), ["private.hospital_ensure_month_partitions", "private.hospital_finance_org_ids"])
  assert.deepEqual(definers.filter(unsafeDefiner), [])
  const helper = squash(all.find((fn) => fn.name === "private.hospital_ensure_month_partitions").body)
  for (const step of [
    "p_months not between 1 and 120",
    "perform pg_advisory_xact_lock(",
    "'create table private.%I partition of private.hospital_doctor_fee_ledger for values from (%L) to (%L)'",
    "'alter table private.%I enable row level security'",
    "'alter table private.%I force row level security'",
    "'revoke all on private.%I from public, anon, authenticated, service_role'",
  ]) assert.ok(helper.includes(squash(step)), step)
  for (const signature of ["private.hospital_reject_change(), private.hospital_guard_columns(), private.hospital_stamp_posted(), private.hospital_stamp_recall() from public, anon, authenticated, service_role",
    "private.hospital_finance_org_ids(text) from public, anon, service_role",
    "private.hospital_ensure_month_partitions(date, integer) from public, anon, authenticated"]) {
    assert.ok(whole.includes(squash(`revoke all on function ${signature};`)), signature)
  }
})

test("runs at its place in the migration order as well as on an upgraded database", () => {
  // Outside quoted SQL, nothing may name an object a later migration creates.
  const later = /^(member_org_ids|module_org_ids|module_action_org_ids|sso_blocked_org_ids|module_access_pairs|boombignose_preauth|boombignose_scheduler|extensions|org_branches)$/
  assert.deepEqual(stmts.flat().filter((t) => t.kind === "word" && later.test(t.value)).map((t) => t.value), [])
  const loop = policyLoop
  for (const helper of ["private.member_org_ids()", "private.sso_blocked_org_ids()", "private.module_org_ids(text[])", "private.module_action_org_ids(text,text)"]) {
    assert.ok(loop.includes(`to_regprocedure('${helper}') is not null`), helper)
  }
  // The per-row forms must be the ones the later migration recognises, or its guard stops the replay.
  const rewrite = `${DIR}/20261205010000_rls_initplan_helpers.sql`
  if (existsSync(rewrite)) {
    assert.ok(FILE < "20261205010000_rls_initplan_helpers.sql")
    const later = readFileSync(rewrite, "utf8")
    for (const form of ["p_expr = format('private.workspace_sso_allowed(%s)', p_column)", "p_expr = 'private.is_org_member(org_id)'",
      String.raw`'^private\.has_any_module\(org_id, ''\{[a-z0-9_]+(,[a-z0-9_]+)*\}''::text\[\]\)$'`,
      String.raw`'^private\.has_module_action\(org_id, ''([a-z0-9_]+)''::text, ''access''::text\)$'`,
      "where n.nspname = 'public' and c.relkind = 'r'"]) assert.ok(later.includes(form), form)
  }
})
