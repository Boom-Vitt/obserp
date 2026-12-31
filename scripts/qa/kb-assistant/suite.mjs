// KB-assistant contract suite (item 72). Target-neutral: a target supplies personas
// ({ name, call(method, path, body) -> { status, json } }) and optional hooks.
import assert from "node:assert/strict"
import { setTimeout as delay } from "node:timers/promises"
import { cited, homeText, hrDepartment, outOfKB, rbacArticles, receipt, refusalText, restrictedQuestion, voiceQuestion } from "./cases.mjs"

export class Blocked extends Error {}
export const caseKeys = [...cited.map((c) => c.key), "ai-home", "ai-home-ui", ...outOfKB.map((c) => c.key), "suggestions",
  "restricted-hidden", "rbac-publish-cited", "rbac-department", "rbac-confidential", "rbac-manage-forbidden",
  "rbac-audit-redacted", "rbac-custom-asks", "ocr-receipt", "history-reload", "feedback", "history-restart", "voice",
  "zero-401", "loopback-only"]
const thai = /[฀-๿]/
const manage = "/api/v2/kb/manage/"

function recorder(persona, log) {
  return {
    name: persona.name,
    async call(method, path, body) {
      const r = await persona.call(method, path, body)
      log.push({ persona: persona.name, method, path, status: r.status })
      return r
    },
  }
}
const ok = (r, path, status = 200) => assert.equal(r.status, status, `${path} returned HTTP ${r.status}`)
const cites = (a, id) => a.citations.some((c) => c.article_id === id)

async function article(p, id) {
  return p.call("GET", "/api/v2/kb/articles/" + encodeURIComponent(id))
}

/**
 * @param {object} o
 * @param {object} o.employee general-employee persona (required)
 * @param {object} [o.privileged] HR persona: reads the restricted article and is in the HR department
 * @param {object} [o.custom] member whose only role is a custom one (no assistant module)
 * @param {{author, approver, auditor, employee}} [o.org] personas signed in to the org server directly
 * @param {() => Promise<object|void>} [o.restart] restarts the app; may return fresh personas
 * @param {() => Promise<() => Promise<string[]>>} [o.egress] starts a watch; stop() returns non-loopback remotes
 * @param {() => Promise<object>} [o.voice] posts a spoken voiceQuestion clip as `employee`, returns { status, json }
 * @param {() => Promise<object>} [o.home] renders the Home as `employee`: { trust, rows, actions, todo }
 * @param {string} [o.receiptB64] the receipt image, base64
 * @param {() => Promise<number>} [o.mlxCalls] chat completions served so far, from the MLX log
 * @param {() => Promise<() => Promise<object>>} [o.meter] starts sampling RAM; stop() returns { host_mb, app_mb }
 * @param {string} [o.tag] marks this pass's RBAC articles
 * @param {number} [o.mlxWaitMs] how long an answer's MLX log line may lag behind the answer
 */
export async function runKbSuite({ employee, privileged, custom, org, restart, egress, voice, home, receiptB64, mlxCalls, meter, tag, mlxWaitMs = 3000 }) {
  const rows = [], log = []
  let emp = recorder(employee, log)
  const priv = privileged && recorder(privileged, log)
  const cust = custom && recorder(custom, log)
  const o = org && Object.fromEntries(Object.entries(org).map(([k, p]) => [k, recorder(p, log)]))
  const run = async (key, fn) => {
    const t0 = performance.now()
    const stop = meter ? await meter().catch(() => null) : null
    let row
    try {
      row = { case: key, status: "PASS", detail: (await fn()) || "" }
    } catch (err) {
      row = { case: key, status: err instanceof Blocked ? "BLOCKED" : "FAIL", detail: String(err.message).split("\n")[0].slice(0, 300) }
    }
    rows.push({ ...row, ms: Math.round(performance.now() - t0), ...(stop && await stop().catch(() => ({}))) })
  }
  // Every cited answer must come from the MLX model and show up in the MLX log.
  const mlxServed = async (before, what) => {
    if (!mlxCalls) return
    for (const end = Date.now() + mlxWaitMs; ;) {
      if (await mlxCalls() > before) return
      if (Date.now() >= end) break
      await delay(100)
    }
    assert.fail(`${what}: no MLX chat completion in the MLX log`)
  }
  const ask = async (p, question, conversationId) => {
    const before = mlxCalls ? await mlxCalls() : 0
    const r = await p.call("POST", "/api/v2/ai/kb/ask", { question, ...(conversationId && { conversation_id: conversationId }) })
    ok(r, "ask")
    const a = r.json
    for (const k of ["conversation_id", "message_id", "answer"]) assert.ok(typeof a?.[k] === "string" && a[k], `ask: missing ${k}`)
    assert.equal(typeof a.refused, "boolean", "ask: refused is not boolean")
    assert.equal(typeof a.suggest_ticket, "boolean", "ask: suggest_ticket is not boolean")
    assert.ok(Array.isArray(a.citations), "ask: citations is not an array")
    if (!a.refused && a.citations.length) {
      assert.equal(a.answer_source, "model", `cited answer came from "${a.answer_source}", not the MLX model`)
      await mlxServed(before, "cited answer")
    }
    return a
  }
  const seen = new Set() // every article id the employee was shown
  let conversation, lastMessage, firstQuestion
  const stopEgress = egress ? await egress().catch((err) => err) : new Blocked("no egress watch for this target")

  for (const c of cited) await run(c.key, async () => {
    const a = await ask(emp, c.question, conversation)
    conversation ??= a.conversation_id
    firstQuestion ??= c.question
    lastMessage = a.message_id
    assert.equal(a.refused, false, "refused an in-KB question")
    assert.ok(thai.test(a.answer), "answer is not Thai")
    assert.ok(a.citations.length > 0, "no citations")
    for (const cit of a.citations) {
      seen.add(cit.article_id)
      const r = await article(emp, cit.article_id)
      ok(r, "article " + cit.article_id)
      assert.equal(String(r.json?.id ?? cit.article_id), String(cit.article_id), "article id mismatch")
    }
    assert.ok(a.citations.some((cit) => c.topic.test(`${cit.title} ${cit.snippet}`)), `no citation matches ${c.topic}`)
    if (c.first) assert.ok(c.topic.test(`${a.citations[0].title} ${a.citations[0].snippet}`), `first citation "${a.citations[0].title}" is not ${c.topic}`)
    return a.citations.map((cit) => cit.article_id).join(",")
  })

  await run("ai-home", async () => {
    const h = await emp.call("GET", "/api/v2/ai/home")
    ok(h, "ai/home")
    const { security: s, engine: e, data_factory: df } = h.json ?? {}
    assert.equal(s?.local_only, true, `security card is not 100% local (egress ${s?.egress})`)
    assert.ok(["local", "linked_mac"].includes(s.egress), "egress is " + s.egress)
    assert.equal(e?.provider, "mlx", "engine provider is " + e?.provider)
    assert.equal(e.ready, true, "engine is not ready")
    assert.ok(df && typeof df.chunks === "number", "data factory layer has no figures")
    assert.equal(h.json.kb_history, true, "Home does not load recent questions from kb/conversations")
    if (!conversation) throw new Blocked("no conversation was created")
    const list = await emp.call("GET", "/api/v2/ai/kb/conversations?limit=3")
    ok(list, "kb/conversations")
    assert.ok(list.json?.some((c) => c.conversation_id === conversation && c.title), "recent questions miss this pass's conversation")
    return `${s.egress} ${e.model} warm=${e.warm} chunks=${df.chunks}`
  })

  await run("ai-home-ui", async () => {
    if (!home) throw new Blocked("no Home renderer for this target")
    const v = await home()
    assert.ok(v.trust.includes(homeText.local), "privacy line does not say the AI runs locally")
    for (const r of v.rows) assert.equal(r.ok, "true", `privacy detail ${r.label} is not ok`)
    assert.deepEqual(v.actions, ["input", "voice", "send"], "ask box with voice and send")
    assert.equal(v.todo, true, "to-do list")
    return v.rows.length + " privacy rows"
  })

  for (const c of outOfKB) await run(c.key, async () => {
    const a = await ask(emp, c.question)
    a.citations.forEach((cit) => seen.add(cit.article_id))
    assert.equal(a.refused, true, "answered an out-of-KB question")
    assert.ok(a.answer.includes(refusalText), "refusal text missing")
    assert.equal(a.suggest_ticket, true, "suggest_ticket is false")
    assert.equal(a.citations.length, 0, "refusal carries citations")
  })

  await run("suggestions", async () => {
    const s = await emp.call("GET", "/api/v2/ai/kb/suggestions")
    ok(s, "suggestions")
    assert.ok(Array.isArray(s.json) && s.json.length, "suggestions is not a non-empty array")
    for (const x of s.json) {
      assert.ok(thai.test(x.question), "suggestion is not a Thai question")
      seen.add(x.article_id)
    }
    return s.json.length + " suggestions"
  })

  await run("restricted-hidden", async () => {
    if (!priv) throw new Blocked("no privileged persona for this target")
    const p = await ask(priv, restrictedQuestion)
    assert.equal(p.refused, false, "privileged role was refused the restricted article")
    const restricted = new Set(p.citations.map((c) => c.article_id))
    assert.ok(restricted.size, "privileged answer has no citation")
    const e = await ask(emp, restrictedQuestion)
    e.citations.forEach((cit) => seen.add(cit.article_id))
    for (const id of restricted) {
      assert.ok(!seen.has(id), `employee was shown restricted article ${id}`)
      const r = await article(emp, id)
      assert.ok([403, 404].includes(r.status), `employee fetched restricted article ${id}: HTTP ${r.status}`)
    }
    assert.equal(e.refused, true, "employee got an answer to the restricted question")
    return [...restricted].join(",")
  })

  // RBAC/ACL: authored and approved on the org server, asked from this target.
  const arts = rbacArticles(tag || "T" + Date.now().toString(36).toUpperCase())
  const ids = {}
  let audience
  const needOrg = async () => {
    if (!o?.author || !o.approver) throw new Blocked("no org-server author/approver personas")
    if (!audience) {
      const c = await o.author.call("GET", manage + "context")
      ok(c, "kb/manage/context")
      audience = c.json?.audience
      assert.ok(audience?.departments?.length, "author has no audience choices")
    }
    const hr = audience.departments.find((d) => hrDepartment.test(d.name))?.id
    const reviewer = audience.reviewers?.find((r) => /^approver@/.test(r.name))?.id
    assert.ok(hr && reviewer, "no HR department or approver reviewer in the author's context")
    return { hr, reviewer }
  }
  const publish = async (a, extra = {}, submit = {}) => {
    const c = await o.author.call("POST", manage + "articles", { title: a.title, body: a.body, ...extra })
    ok(c, "create article", 201)
    const id = c.json.id
    ok(await o.author.call("POST", manage + `articles/${id}/submit`, submit), "submit")
    const p = await o.approver.call("POST", manage + `articles/${id}/publish`, {})
    ok(p, "publish")
    assert.equal(p.json?.status, "published", "approver did not publish")
    return id
  }

  await run("rbac-publish-cited", async () => {
    const { hr } = await needOrg()
    ids.general = await publish(arts.general, { department_id: hr })
    const a = await ask(emp, arts.general.question)
    assert.ok(!a.refused && cites(a, ids.general), "the employee's answer does not cite the newly published article")
    return ids.general
  })

  await run("rbac-department", async () => {
    const { hr } = await needOrg()
    if (!priv) throw new Blocked("no HR persona for this target")
    ids.department = await publish(arts.department, { department_id: hr, confidentiality: "internal", audience_department_ids: [hr] })
    const inside = await ask(priv, arts.department.question)
    assert.ok(!inside.refused && cites(inside, ids.department), "HR member: department article not cited")
    const outside = await ask(emp, arts.department.question)
    assert.ok(!cites(outside, ids.department), "employee outside HR was cited the department article")
    assert.equal(outside.refused, true, "employee outside HR got an answer")
    assert.ok(!outside.answer.includes(arts.department.secret), "employee outside HR was told the department content")
    assert.ok([403, 404].includes((await article(emp, ids.department)).status), "employee fetched the department article")
    return ids.department
  })

  await run("rbac-confidential", async () => {
    const { hr, reviewer } = await needOrg()
    if (!priv) throw new Blocked("no HR persona for this target")
    ids.confidential = await publish(arts.confidential,
      { department_id: hr, confidentiality: "confidential", audience_department_ids: [hr] }, { reviewer_id: reviewer })
    const inside = await ask(priv, arts.confidential.question)
    assert.ok(!inside.refused && cites(inside, ids.confidential), "HR member: confidential article not cited")
    for (const [who, p] of [["employee", emp], ["custom-role member", cust]]) {
      if (!p) continue
      const a = await ask(p, arts.confidential.question)
      assert.ok(!cites(a, ids.confidential), `${who} was cited the confidential article`)
      assert.ok(!a.answer.includes(arts.confidential.secret), `${who} was told the confidential content`)
      assert.ok([403, 404].includes((await article(p, ids.confidential)).status), `${who} fetched the confidential article`)
    }
    return ids.confidential
  })

  await run("rbac-manage-forbidden", async () => {
    const r = await emp.call("GET", manage + "articles")
    ok(r, "employee kb/manage/articles", 403)
    ok(await emp.call("POST", manage + "articles", { title: "x", body: "y" }), "employee creates an article", 403)
    if (o?.employee) ok(await o.employee.call("GET", manage + "audit"), "employee kb/manage/audit on the org server", 403)
  })

  await run("rbac-audit-redacted", async () => {
    if (!o?.auditor) throw new Blocked("no org-server auditor persona")
    if (!ids.department || !ids.confidential) throw new Blocked("restricted articles were not published")
    const r = await o.auditor.call("GET", manage + "audit")
    ok(r, "auditor kb/manage/audit")
    const asks = r.json?.asks ?? []
    assert.ok(asks.some((a) => a.question === arts.confidential.question), "the audit feed misses the confidential ask")
    const restricted = [ids.department, ids.confidential]
    for (const a of asks) {
      if (restricted.some((id) => a.cited_article_ids?.includes(id))) assert.equal(a.answer ?? null, null, "auditor sees the answer of a restricted ask")
    }
    const text = JSON.stringify(r.json)
    for (const k of ["department", "confidential"]) assert.ok(!text.includes(arts[k].secret), `audit feed carries the ${k} article's text`)
    assert.ok([403, 404].includes((await article(o.auditor, ids.confidential)).status), "auditor fetched the confidential article")
    return asks.length + " asks"
  })

  await run("rbac-custom-asks", async () => {
    if (!cust) throw new Blocked("no custom-role persona for this target")
    const a = await ask(cust, cited[0].question)
    assert.ok(!a.refused && a.citations.length, "custom-role member was not answered with a citation")
    ok(await cust.call("GET", manage + "articles"), "custom-role kb/manage/articles", 403)
    return a.citations.map((c) => c.article_id).join(",")
  })

  await run("ocr-receipt", async () => {
    if (!receiptB64) throw new Blocked("no receipt image")
    const before = mlxCalls ? await mlxCalls() : 0
    const r = await emp.call("POST", "/api/v2/ai/ocr/scan", { image_base64: receiptB64, filename: "qa-receipt.png", mode: "accounting", save_history: true })
    ok(r, "ocr/scan")
    const s = r.json
    assert.equal(s?.provider, "mlx", "scan provider is " + s?.provider)
    assert.match(String(s.extractor), /^mlx:/, "scan extractor is " + s.extractor)
    assert.match(String(s.fields?.vendor), receipt.vendor, "vendor read as " + s.fields?.vendor)
    assert.equal(s.fields?.totalSatang, receipt.totalSatang, "total read as " + s.fields?.totalSatang)
    await mlxServed(before, "receipt scan")
    const mine = await emp.call("GET", "/api/v2/ai/ocr/history")
    ok(mine, "ocr/history")
    assert.ok(mine.json?.items?.some((i) => i.id === s.id), "scan missing from the OCR queue")
    // A phone forwards the scan, so the org server's ERP queue must hold it.
    if (o?.employee) {
      const q = await o.employee.call("GET", "/api/v2/ai/ocr/history")
      ok(q, "org ocr/history")
      assert.ok(q.json?.items?.some((i) => i.id === s.id), "scan did not land in the org server's OCR queue")
    }
    const h = await emp.call("GET", "/api/v2/ai/home")
    assert.ok(h.json?.ocr_pending >= 1, "Home shows no pending OCR after the scan")
    return `${s.model} ${s.duration_ms} ms`
  })

  const history = async (label) => {
    if (!conversation) throw new Blocked("no conversation was created")
    const r = await emp.call("GET", "/api/v2/ai/kb/conversations/" + encodeURIComponent(conversation))
    ok(r, label)
    const text = JSON.stringify(r.json)
    assert.ok(text.includes(firstQuestion), `${label}: first question missing`)
    assert.ok(text.includes(lastMessage), `${label}: last message id missing`)
    return text
  }
  await run("history-reload", () => history("history after reload").then(() => conversation))

  await run("feedback", async () => {
    if (!lastMessage) throw new Blocked("no answered message")
    const r = await emp.call("POST", "/api/v2/ai/kb/feedback", { message_id: lastMessage, helpful: true, note: "QA ตรวจสอบ" })
    ok(r, "feedback", 204)
    const text = await history("history after feedback")
    // The contract has no feedback read path; check it when history exposes it.
    if (/"(helpful|feedback)"/.test(text)) assert.match(text, /"helpful":true/, "feedback not saved in history")
  })

  await run("history-restart", async () => {
    if (!restart) throw new Blocked("no restart hook for this target")
    const fresh = await restart()
    if (fresh?.employee) emp = recorder(fresh.employee, log)
    await history("history after restart")
  })

  await run("voice", async () => {
    if (!voice) throw new Blocked("no voice clip for this target")
    const before = mlxCalls ? await mlxCalls() : 0
    const r = await voice()
    log.push({ persona: employee.name, method: "POST", path: "/api/v2/ai/voice/transcribe", status: r.status })
    if (r.status === 404) throw new Blocked("voice endpoint not present (W5 not landed)")
    ok(r, "transcribe")
    assert.match(String(r.json?.text ?? ""), voiceQuestion.keyword, "transcript misses the keyword")
    // The spoken question must be answered with citations, not only transcribed.
    const kb = r.json?.kb
    assert.equal(kb?.refused, false, "spoken question was refused or not answered")
    assert.ok(kb?.citations?.length > 0, "spoken answer has no citations")
    assert.equal(kb.answer_source, "model", `spoken answer came from "${kb.answer_source}", not the MLX model`)
    await mlxServed(before, "spoken answer")
    return kb.citations.map((c) => c.article_id).join(",")
  })

  await run("zero-401", async () => {
    const bad = log.filter((x) => x.status === 401)
    assert.equal(bad.length, 0, `${bad.length} × 401: ` + bad.slice(0, 3).map((x) => `${x.persona} ${x.method} ${x.path}`).join("; "))
    return log.length + " requests"
  })

  await run("loopback-only", async () => {
    if (stopEgress instanceof Error) throw stopEgress instanceof Blocked ? stopEgress : new Blocked(stopEgress.message)
    const remotes = await stopEgress()
    assert.deepEqual(remotes, [], "non-loopback connections during asks: " + remotes.join(", "))
  })
  return rows
}
