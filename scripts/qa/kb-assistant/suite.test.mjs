import assert from "node:assert/strict"
import test from "node:test"
import { cited, receipt, refusalText, restrictedQuestion } from "./cases.mjs"
import { caseKeys, runKbSuite } from "./suite.mjs"

const HR = "dept-hr", IT = "dept-it"
const departmentOf = { employee: IT, hr: HR }

// In-memory model of the shared contract; `bug` switches on one known defect.
function fakeKB(bug) {
  // A synonym case's article is titled in the KB's own words, which the question never uses.
  const articles = cited.map((c, i) => ({ id: "a" + i, title: c.first ? "การรีเซ็ตรหัสผ่าน" : c.question, body: c.question, audience: [], published: true }))
  articles.push({ id: "secret", title: "โครงสร้างเงินเดือนผู้บริหาร", body: restrictedQuestion, audience: ["hr-role"], published: true })
  const conversations = new Map(), asks = []
  const scans = []
  let n = 0
  const visible = (role, a) => bug === "leak" || !a.audience.length ||
    a.audience.includes(departmentOf[role]) || (a.audience.includes("hr-role") && role === "hr") ||
    (bug === "leak-confidential" && a.confidentiality === "confidential")
  const match = (q) => {
    if (bug === "lexical-only" && cited.some((c) => c.first && c.question === q)) return undefined
    const [head, tag] = q.split(" ")
    return articles.find((a) => a.published && (a.title === q || a.body === q || (tag && a.body.includes(head) && a.body.includes(tag))))
  }
  return (role) => ({
    name: role,
    async call(method, path, body) {
      if (bug === "401" && path.endsWith("/suggestions")) return { status: 401, json: {} }
      if (path === "/api/v2/ai/kb/ask") {
        const hit = match(body.question)
        const ok = hit && visible(role, hit)
        const id = body.conversation_id || "c" + ++n
        const msg = { message_id: "m" + ++n, question: body.question }
        conversations.set(id, [...(conversations.get(id) || []), msg])
        const answer = ok ? "คำตอบจากบทความ " + hit.body : refusalText
        asks.push({ question: body.question, cited_article_ids: ok ? [hit.id] : [], answer, restricted: ok && hit.audience.length > 0 })
        return { status: 200, json: { conversation_id: id, message_id: msg.message_id, refused: !ok, answer, suggest_ticket: !ok,
          answer_source: ok ? (bug === "fallback" ? "fallback" : "model") : "refusal",
          citations: ok ? [{ article_id: hit.id, title: hit.title, url: "/kb/" + hit.id, snippet: "" }] : [] } }
      }
      if (path.startsWith("/api/v2/kb/articles/")) {
        const a = articles.find((x) => x.id === path.split("/").pop())
        return a && a.published && visible(role, a) ? { status: 200, json: a } : { status: 404, json: {} }
      }
      if (path.endsWith("/suggestions")) return { status: 200, json: articles.filter((a) => a.published && visible(role, a)).map((a) => ({ question: a.title, article_id: a.id })) }
      if (path === "/api/v2/ai/kb/conversations?limit=3") return { status: 200, json: [...conversations.keys()].reverse().map((k) => ({ conversation_id: k, title: conversations.get(k)[0].question })) }
      if (path.startsWith("/api/v2/ai/kb/conversations/")) return { status: 200, json: { messages: conversations.get(path.split("/").pop()) } }
      if (path === "/api/v2/ai/kb/feedback") return { status: 204 }
      if (path === "/api/v2/ai/home") return { status: 200, json: { security: { local_only: true, egress: "local" }, engine: { provider: "mlx", model: "Qwen3.8-27B-4bit", ready: true },
        data_factory: { chunks: 0 }, kb_history: true, ocr_pending: scans.length } }
      if (path === "/api/v2/ai/ocr/scan") {
        const s = { id: "scan" + ++n, provider: "mlx", extractor: "mlx:qwen", model: "qwen", duration_ms: 1, fields: { vendor: "ร้านมะลิ", totalSatang: receipt.totalSatang } }
        scans.push(s)
        return { status: 200, json: s }
      }
      if (path === "/api/v2/ai/ocr/history") return { status: 200, json: { items: scans.map((s) => ({ id: s.id })) } }
      if (path.startsWith("/api/v2/kb/manage/")) {
        const rest = path.slice("/api/v2/kb/manage/".length)
        if (rest === "context") return { status: 200, json: { audience: role === "author" ? { departments: [{ id: HR, name: "ฝ่ายบุคคล" }, { id: IT, name: "ไอที" }], reviewers: [{ id: "u-approver", name: "approver@creamledger.local" }] } : null } }
        if (rest === "audit") return role === "auditor" ? { status: 200, json: { asks: asks.map(({ restricted, ...a }) => (restricted && bug !== "audit-excerpt" ? { ...a, answer: null } : a)) } } : { status: 403, json: {} }
        if (role !== "author" && role !== "approver") return { status: 403, json: {} }
        if (rest === "articles" && method === "POST") {
          const a = { id: "kb" + ++n, title: body.title, body: body.body, audience: body.audience_department_ids || [], confidentiality: body.confidentiality, published: false }
          articles.push(a)
          return { status: 201, json: { id: a.id, status: "draft" } }
        }
        const [, id, action] = rest.split("/")
        const a = articles.find((x) => x.id === id)
        if (action === "submit") return { status: role === "author" ? 200 : 403, json: {} }
        if (action === "publish" && role === "approver") { a.published = true; return { status: 200, json: { status: "published" } } }
        return { status: 403, json: {} }
      }
      return { status: 404, json: {} }
    },
  })
}

const byCase = (rows) => Object.fromEntries(rows.map((r) => [r.case, r.status]))
const home = async () => ({ trust: "AI ประมวลผลในเครื่อง · ข้อมูลไม่ออกนอกองค์กร", rows: [{ label: "ปลายทาง AI", ok: "true" }],
  actions: ["input", "voice", "send"], todo: true })
function full(bug, over = {}) {
  const as = fakeKB(bug)
  let served = 0
  const employee = as("employee")
  const wrap = (p) => ({ ...p, call: async (m, path, b) => { const r = await p.call(m, path, b); if (r.json?.answer_source === "model" || path.endsWith("/ocr/scan")) served++; return r } })
  return { employee: wrap(employee), privileged: wrap(as("hr")), custom: wrap(as("custom")), restart: async () => {}, egress: async () => async () => [],
    org: { author: as("author"), approver: as("approver"), auditor: as("auditor"), employee }, home, receiptB64: "AA==",
    mlxCalls: async () => served, tag: "T1", ...over }
}

test("a correct contract passes every case that has its hooks", async () => {
  const rows = await runKbSuite(full())
  assert.deepEqual(rows.filter((r) => r.status !== "PASS").map((r) => r.case + ":" + r.status + " " + r.detail), ["voice:BLOCKED no voice clip for this target"])
  assert.deepEqual(rows.map((r) => r.case), caseKeys)
  assert.ok(rows.every((r) => Number.isInteger(r.ms)), "every case records its latency")
})

test("a restricted-article leak fails", async () => {
  const as = fakeKB("leak")
  assert.equal(byCase(await runKbSuite({ employee: as("employee"), privileged: as("hr") }))["restricted-hidden"], "FAIL")
})

test("a cited answer quoted instead of answered by MLX fails", async () => {
  const r = byCase(await runKbSuite(full("fallback")))
  for (const k of [cited[0].key, "rbac-publish-cited", "rbac-department", "rbac-custom-asks"]) assert.equal(r[k], "FAIL", k)
})

test("a cited answer with no MLX request in the log fails", async () => {
  const r = byCase(await runKbSuite(full(undefined, { mlxCalls: async () => 0, mlxWaitMs: 0 })))
  for (const k of [cited[0].key, "rbac-publish-cited", "ocr-receipt"]) assert.equal(r[k], "FAIL", k)
})

test("a confidential article reaching someone outside its audience fails", async () => {
  assert.equal(byCase(await runKbSuite(full("leak-confidential")))["rbac-confidential"], "FAIL")
})

test("an audit feed carrying a restricted answer fails", async () => {
  assert.equal(byCase(await runKbSuite(full("audit-excerpt")))["rbac-audit-redacted"], "FAIL")
})

test("a 401 anywhere fails zero-401 and missing hooks are BLOCKED, not PASS", async () => {
  const as = fakeKB("401")
  const r = byCase(await runKbSuite({ employee: as("employee") }))
  assert.equal(r["zero-401"], "FAIL")
  for (const k of ["restricted-hidden", "history-restart", "loopback-only", "voice", "ai-home-ui", "rbac-publish-cited",
    "rbac-audit-redacted", "rbac-custom-asks", "ocr-receipt"]) assert.equal(r[k], "BLOCKED", k)
})

test("an absent API fails every contract case", async () => {
  const none = { name: "employee", call: async () => ({ status: 404, json: {} }) }
  const rows = await runKbSuite({ employee: none })
  assert.ok(rows.filter((r) => r.case.startsWith("cited-") || r.case.startsWith("refuse-") || r.case === "ai-home").every((r) => r.status === "FAIL"))
})

test("voice passes only when the spoken question is answered by MLX with citations", async () => {
  const as = fakeKB()
  const run = async (json) => byCase(await runKbSuite({ employee: as("employee"), voice: async () => ({ status: 200, json }) })).voice
  const cite = [{ article_id: "a0", title: "นโยบายการลาพักร้อน" }]
  assert.equal(await run({ text: "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี", kb: { refused: false, citations: cite, answer_source: "model" } }), "PASS")
  assert.equal(await run({ text: "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี", kb: { refused: false, citations: cite, answer_source: "fallback" } }), "FAIL")
  assert.equal(await run({ text: "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี" }), "FAIL")
  assert.equal(await run({ text: "ลาพักรอนได้กี่วัน", kb: { refused: true, citations: [] } }), "FAIL")
})

test("retrieval that misses a synonym question (no vector leg) fails", async () => {
  const r = byCase(await runKbSuite(full("lexical-only")))
  assert.equal(r["cited-synonym-password"], "FAIL")
})
