// The demo seed loader: part ordering, SQL binding, the generated demo figures, and (with a database) a run-twice
// check. Set DEMO_ALL_TEST_PG_PORT and DEMO_ALL_TEST_DATA to a throwaway copy of the demo database and a profile
// directory holding its hospital-pack accounts to run the loader twice and require that the second run writes nothing.
import assert from "node:assert/strict"
import { execFileSync, spawnSync } from "node:child_process"
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readdirSync, rmSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import test from "node:test"
import { readPack } from "../hospital-demo/lib.mjs"
import { bind, loadParts, makeContext, orderParts, partsDir } from "./lib.mjs"
import { APPOINTMENTS, CLINIC_ROOMS, CLINIC_SERVICES, CONTACTS, INBOX_THREADS, TELESALE_CALLS, seed as seedCrmOps } from "./parts/crm-ops.mjs"
import { conversations, seed as seedDataFactory } from "./parts/data-factory.mjs"
import { INVOICES, seed as seedFinance } from "./parts/finance.mjs"
import { plan } from "./parts/hr.mjs"
import { monthlyWithholding, payslip } from "./parts/payroll.mjs"
import { CENTRAL_STORES, PRODUCTS, PURCHASE_ORDERS, VENDORS, seed as seedSupply } from "./parts/supply.mjs"
import { bills } from "./parts/withholding.mjs"
import { CHAT_CHANNELS, DMS_SOPS, DRIVE_FILES, KNOWLEDGE_NOTES, MEETINGS, OCR_DRAFTS, seed as seedWorkspace } from "./parts/workspace.mjs"

const part = (name, after = []) => ({ name, after, seed: () => {} })

test("org runs first, then parts after what they name, ties by name", () => {
  const order = orderParts([part("withholding", ["org"]), part("payroll", ["hr"]), part("hr"), part("clinic"), part("org")]).map((p) => p.name)
  assert.deepEqual(order, ["org", "clinic", "hr", "payroll", "withholding"])
  assert.throws(() => orderParts([part("a", ["b"]), part("b", ["a"])]), /cycle/)
  assert.throws(() => orderParts([part("a", ["missing"])]), /unknown part/)
})

test("bind quotes values and refuses missing ones", () => {
  assert.equal(bind("select $1, $2, $3, $10", ["it's", 5, null, true, 0, 0, 0, 0, 0, [1, "a"]]), `select 'it''s', 5, null, '[1,"a"]'`)
  assert.throws(() => bind("select $2", ["x"]), /no value for \$2/)
})

test("the hospital pack's account secrets are read only when a part uses them, and once", () => {
  let reads = 0
  const ctx = makeContext({ run: async () => "", origin: "http://127.0.0.1:9", orgSlug: "x", orgId: "x", branches: [], org: {}, dataDir: "x",
    readAccounts: () => (reads++, { password: "p", accounts: {} }) })
  assert.equal(reads, 0)
  assert.equal(ctx.accounts.password, "p")
  assert.equal(ctx.accounts.password, "p")
  assert.equal(reads, 1)
})

test("load.mjs runs a part that needs no accounts without the secrets file, and names the file for one that does", () => {
  // A stub psql answers the loader's setup queries; the data profile holds a dummy database password and no accounts file.
  const dir = mkdtempSync(join(tmpdir(), "demo-all-load-"))
  try {
    mkdirSync(join(dir, "pg.secrets"))
    writeFileSync(join(dir, "pg.secrets", "admin.password"), "dummy\n")
    const psql = join(dir, "psql")
    writeFileSync(psql, `#!/bin/sh\nif grep -q 'from public.organizations' ; then echo '"00000000-0000-4000-8000-000000000001"'; else echo '[]'; fi\n`)
    chmodSync(psql, 0o755)
    const load = (part) => spawnSync("node", [join(partsDir, "..", "load.mjs"), "--origin", "http://127.0.0.1:9", "--pg-port", "9",
      "--org-slug", "x", "--data", join(dir, "pg"), "--psql", psql, "--only", part], { encoding: "utf8" }).stderr
    // withholding reaches its own check (no people in the stub workspace): setup never asked for the accounts file.
    const withholding = load("withholding")
    assert.match(withholding, /withholding: the hospital pack's KB admin account is missing/)
    assert.doesNotMatch(withholding, /hospital-demo-accounts/)
    assert.match(load("org"), /no hospital pack accounts at .*pg\.hospital-demo-accounts\.json/)
    // A malformed dummy accounts file fails with a fixed message that quotes none of the file. The unquoted value
    // makes JSON.parse quote the text around it in its own SyntaxError.
    writeFileSync(join(dir, "pg.hospital-demo-accounts.json"), '{"password": DUMMY-SECRET-7f3a}')
    const malformed = load("org")
    assert.match(malformed, /hospital pack accounts file is not valid JSON/)
    for (const piece of ["DUMMY", "SECR", "password", "SyntaxError"]) assert.ok(!malformed.includes(piece), piece)
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
})

test("payroll figures are consistent", () => {
  assert.equal(monthlyWithholding(15500, 750), 0)
  assert.ok(monthlyWithholding(210000, 750) > 30000 && monthlyWithholding(210000, 750) < 45000)
  for (const key of ["owner", "nurseb1", "employee", "qa"]) {
    const slip = payslip(key, "id", "2026-08-01")
    const sum = (type) => slip.lines.filter((l) => l.type === type).reduce((a, l) => a + l.amountSatang, 0)
    assert.ok(sum("earning") > sum("deduction"), key)
    assert.ok(slip.lines.every((l) => Number.isInteger(l.amountSatang) && l.amountSatang > 0), key)
    assert.ok(slip.lines.find((l) => l.code === "social_security" && l.type === "deduction").amountSatang <= 75000, key)
  }
})

test("leave requests fall on working days, never overlap and stay inside a 10-day quota", () => {
  const requests = plan(["employee", "nurseb1", "owner", "qa", "zz"], 2026, "2026-12-06")
  const byKey = Map.groupBy(requests, (r) => r.key)
  for (const [key, list] of byKey) {
    let days = 0
    const sorted = [...list].sort((a, b) => a.start.localeCompare(b.start))
    sorted.forEach((r, i) => {
      assert.ok(![0, 6].includes(new Date(r.start + "T00:00:00Z").getUTCDay()), `${key} starts on a weekend`)
      assert.ok(r.end >= r.start && (i === 0 || r.start > sorted[i - 1].end), `${key} overlaps`)
      assert.equal(r.status === "pending", r.end >= "2026-12-06", `${key} ${r.start}`)
      days += (new Date(r.end) - new Date(r.start)) / 864e5 + 1
    })
    assert.ok(days <= 10, `${key} asks ${days} days`)
  }
})

test("withholding bills are paid by today, one per payee per month", () => {
  const list = bills("2026-12-06")
  assert.ok(list.every((b) => b.paid <= "2026-12-06" && b.paid.slice(0, 7) === b.billDate.slice(0, 7)))
  assert.equal(new Set(list.map((b) => b.key)).size, list.length)
  assert.ok(list.filter((b) => b.paid.startsWith("2026-12")).length >= 8)
})

test("data-factory conversations come from general articles only, with stable ids and Claude.ai export fields", () => {
  const { articles } = readPack()
  const id = (...p) => p.join(":")
  const list = conversations(articles, id)
  const general = new Set(articles.filter((a) => a.status === "published" && a.conf === "general").map((a) => a.body))
  assert.ok(list.length >= 40)
  assert.deepEqual(conversations(articles, id), list)
  assert.equal(new Set(list.map((c) => c.uuid)).size, list.length)
  for (const c of list) {
    assert.deepEqual(c.chat_messages.map((m) => m.sender), ["human", "assistant", "human", "assistant"])
    assert.ok(c.chat_messages.every((m) => m.text && m.created_at < "2026-12-01"))
    // A shorter question is a "steer" in the Data Factory and makes no training pair.
    for (const m of c.chat_messages.filter((m) => m.sender === "human")) assert.ok([...m.text].length >= 60, m.text)
    for (const m of c.chat_messages.filter((m) => m.sender === "assistant")) assert.ok(general.has(m.text.split("\n\nอ้างอิง: ")[0]), c.name)
  }
})

test("data-factory seed exports general docs under dirname(dataDir)/data-factory-docs and confirms only that folder", async () => {
  const root = mkdtempSync(join(tmpdir(), "demo-df-seed-"))
  const dataDir = join(root, "pg")
  const calls = []
  try {
    const out = await seedDataFactory({
      dataDir,
      id: (...p) => p.join(":"),
      api: async (method, path, body) => {
        calls.push({ method, path, body })
        if (path === "/api/v2/ai/data-factory/import") {
          return { import: { imported: 1 }, overview: { sessions: 1, messages: 2, pairs: 1 } }
        }
        if (path === "/api/v2/ai/data-factory/pipeline/roots") {
          return { confirmed_roots: body.roots }
        }
        // #956's knowledge upload in the same seed step: an empty, settled knowledge store.
        if (path === "/api/v2/ai/knowledge") return method === "GET" ? { status: { state: "ready", files: [], documents: 0 } } : {}
        throw new Error(`unexpected API call: ${method} ${path}`)
      },
    })
    const wantDocsDir = join(root, "data-factory-docs")
    assert.equal(out.docs_dir, wantDocsDir)
    assert.ok(out.docs_exported > 0 && existsSync(wantDocsDir))
    const files = readdirSync(wantDocsDir).filter((f) => f.startsWith("HDG-") && f.endsWith(".md"))
    assert.equal(files.length, out.docs_exported)
    const df = calls.filter((c) => c.path !== "/api/v2/ai/knowledge")
    assert.deepEqual(df.map((c) => [c.method, c.path]), [
      ["POST", "/api/v2/ai/data-factory/import"],
      ["POST", "/api/v2/ai/data-factory/pipeline/roots"],
    ])
    assert.deepEqual(df[1].body, { roots: [wantDocsDir], confirm: true })
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
})

test("all demo-all parts load in valid topological order including supply, finance, crm-ops, workspace", async () => {
  const parts = await loadParts()
  const names = parts.map((p) => p.name)
  assert.equal(names[0], "org")
  for (const required of ["supply", "finance", "crm-ops", "workspace", "warehouse-branches", "sales", "requisitions"]) {
    assert.ok(names.includes(required), `missing part ${required}`)
  }
  assert.ok(names.indexOf("supply") < names.indexOf("warehouse-branches"), "supply must precede warehouse-branches")
  assert.ok(names.indexOf("supply") < names.indexOf("finance"), "supply must precede finance")
  assert.ok(names.indexOf("sales") < names.indexOf("finance"), "sales must precede finance")
  assert.ok(names.indexOf("sales") < names.indexOf("crm-ops"), "sales must precede crm-ops")
})

test("new synthetic hospital seed parts match counts, determinism, zero emojis, and zero PHI", async () => {
  assert.equal(VENDORS.length, 6)
  assert.equal(PRODUCTS.length, 18)
  assert.equal(CENTRAL_STORES.length, 3)
  assert.equal(PURCHASE_ORDERS.length, 6)
  assert.equal(INVOICES.length, 12)
  assert.equal(CONTACTS.length, 6)
  assert.equal(TELESALE_CALLS.length, 6)
  assert.equal(CLINIC_ROOMS.length, 4)
  assert.equal(CLINIC_SERVICES.length, 5)
  assert.equal(APPOINTMENTS.length, 10)
  assert.equal(INBOX_THREADS.length, 4)
  assert.equal(DRIVE_FILES.length, 6)
  assert.equal(DMS_SOPS.length, 3)
  assert.equal(MEETINGS.length, 5)
  assert.equal(CHAT_CHANNELS.length, 3)
  assert.equal(CHAT_CHANNELS.reduce((n, [, , msgs]) => n + msgs.length, 0), 12)
  assert.equal(KNOWLEDGE_NOTES.length, 4)
  assert.equal(OCR_DRAFTS.length, 2)

  // Zero emojis, zero real Thai 13-digit national IDs, zero real Thai mobile phones, zero credit cards
  const serialized = JSON.stringify({
    VENDORS, PRODUCTS, CENTRAL_STORES, PURCHASE_ORDERS, INVOICES, CONTACTS, TELESALE_CALLS,
    CLINIC_ROOMS, CLINIC_SERVICES, APPOINTMENTS, INBOX_THREADS, DRIVE_FILES, DMS_SOPS,
    MEETINGS, CHAT_CHANNELS, KNOWLEDGE_NOTES, OCR_DRAFTS,
  })
  assert.doesNotMatch(serialized, /\p{Extended_Pictographic}/u, "seed data must contain zero emojis")
  assert.doesNotMatch(serialized, /\b\d{13}\b/, "seed data must contain zero 13-digit IDs")
  assert.doesNotMatch(serialized, /\b0[689]\d[- ]?\d{3}[- ]?\d{4}\b/, "seed data must contain zero real Thai mobile numbers")
  assert.doesNotMatch(serialized, /\b(?:\d[ -]?){15,16}\b/, "seed data must contain zero payment card numbers")

  // Idempotency & determinism check against stub SQL runner
  const makeStubCtx = () => {
    const queries = []
    const ctx = makeContext({
      run: async (sqlText) => {
        queries.push(sqlText)
        if (/from public\.clients/.test(sqlText)) return JSON.stringify(["10000000-0000-4000-8000-000000000001", "10000000-0000-4000-8000-000000000002"])
        if (/from public\.org_sites/.test(sqlText)) return JSON.stringify(["00000", "00001", "00002"])
        if (/from public\.chat_channels/.test(sqlText)) return JSON.stringify("20000000-0000-4000-8000-000000000001")
        return "{}"
      },
      origin: "http://127.0.0.1:9",
      orgSlug: "nose-demo",
      orgId: "00000000-0000-4000-8000-000000000001",
      branches: [{ code: "00000", name: "HQ" }, { code: "00001", name: "Branch 1" }],
      org: { staff: [] },
      dataDir: "/tmp/stub",
      readAccounts: () => ({ password: "", accounts: {} }),
    })
    ctx.people = {
      owner: "30000000-0000-4000-8000-000000000001",
      kbadmin: "30000000-0000-4000-8000-000000000002",
      qa: "30000000-0000-4000-8000-000000000003",
      nursedirector: "30000000-0000-4000-8000-000000000004",
      purmanager: "30000000-0000-4000-8000-000000000005",
    }
    return { ctx, queries }
  }
  for (const fn of [seedSupply, seedFinance, seedCrmOps, seedWorkspace]) {
    const a = makeStubCtx()
    const b = makeStubCtx()
    await fn(a.ctx)
    await fn(b.ctx)
    assert.deepEqual(a.queries, b.queries, `${fn.name} SQL must be 100% deterministic across runs`)
    for (const q of a.queries) {
      if (/\binsert into\b/i.test(q)) {
        assert.match(q, /on conflict|(?:where|and) not exists/i, `${fn.name} insert must be idempotent: ${q.slice(0, 120)}`)
      }
    }
    if (fn === seedCrmOps) {
      const telesaleInserts = a.queries.filter((q) => /insert into public\.telesale_calls/i.test(q))
      assert.equal(telesaleInserts.length, TELESALE_CALLS.length)
      for (const q of telesaleInserts) {
        assert.match(q, /request\.jwt\.claims/, "telesale_calls insert must set jwt claims for guard_telesale_call")
        assert.match(q, /where not exists/i, "telesale_calls insert must guard re-runs with where not exists")
      }
    }
    if (fn === seedWorkspace) {
      const versionInserts = a.queries.filter((q) => /insert into public\.drive_file_versions/i.test(q))
      assert.equal(versionInserts.length, DRIVE_FILES.length)
      for (const q of versionInserts) {
        assert.match(q, /request\.jwt\.claims/, "drive_file_versions insert must set jwt claims for guard_drive_version")
        assert.match(q, /where not exists/i, "drive_file_versions insert must guard re-runs with where not exists")
      }
      for (const [table, minCount] of [
        ["dms_document_versions", DMS_SOPS.length],
        ["chat_channels", CHAT_CHANNELS.length],
        ["chat_channel_members", CHAT_CHANNELS.length],
        ["chat_messages", CHAT_CHANNELS.reduce((n, [, , msgs]) => n + msgs.length, 0)],
        ["chat_reminders", 4],
      ]) {
        const inserts = a.queries.filter((q) => new RegExp(`insert into public\\.${table}\\b`, "i").test(q))
        assert.ok(inserts.length >= minCount, `${table} must have at least ${minCount} inserts`)
        for (const q of inserts) {
          assert.match(q, /request\.jwt\.claims/, `${table} insert must set jwt claims for trigger guard`)
        }
      }
    }
  }
})

test("a second run writes nothing", { skip: !process.env.DEMO_ALL_TEST_PG_PORT && "set DEMO_ALL_TEST_PG_PORT and DEMO_ALL_TEST_DATA" }, () => {
  const port = process.env.DEMO_ALL_TEST_PG_PORT, data = process.env.DEMO_ALL_TEST_DATA
  const psql = "/Applications/obserp.app/Contents/Resources/bundle/postgres/bin/psql"
  const audit = () => execFileSync(psql, ["-X", "-At", "-h", "127.0.0.1", "-p", port, "-U", "boombignose", "-d", "boombignose", "-c", "select count(*) from public.audit_log"], { encoding: "utf8" }).trim()
  // The origin is a closed port: the parts must not need the daemon for a re-run.
  // data-factory imports through the daemon, which a database copy does not have.
  const load = () => JSON.parse(execFileSync("node", [join(partsDir, "..", "load.mjs"), "--origin", "http://127.0.0.1:9", "--pg-port", port, "--org-slug", "nose-demo", "--data", data, "--skip", "data-factory"],
    { encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] }))
  const first = load(), before = audit()
  assert.deepEqual(load(), first)
  assert.equal(audit(), before)
})
