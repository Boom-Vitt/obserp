#!/usr/bin/env node
// D5 load tiers: several signed-in test accounts ask the local AI at the same moment.
//   node scripts/qa/ai-load/load.mjs --origin http://127.0.0.1:<port> --accounts <seed accounts file> --tier L1|L2|M5|L3 [--users 10] [--out run.json]
// L1 one user, L2 five users chat, M5 five departments at once (OCR, tool question, knowledge, chat, voice, image chat),
// L3 --users N chat (scratch stack only). Per request: ms to the first visible status, first token, the whole
// answer, error kind and whether it was lost; swap and memory pressure once a second.
// Credentials are read inside this process only and never printed; every account must be a seed fixture.
import { execFile } from "node:child_process"
import { readFileSync, writeFileSync } from "node:fs"
import { fileURLToPath } from "node:url"
import { parseArgs, promisify } from "node:util"

const repo = fileURLToPath(new URL("../../../", import.meta.url))

// User tiers from the owner's brief; the seed pack has no clerk or storekeeper title, so U3 and U4 are the nearest roles.
export const USERS = { U1: "doccontrol", U2: "apofficer", U3: "hrofficer", U4: "buyer", U5: "nurseb1" }
const CHAT = {
  U1: "ช่วยร่างบันทึกข้อความแจ้งเวียนเอกสารฉบับแก้ไขให้หน่อย สั้น ๆ 3 บรรทัด",
  U2: "อธิบายขั้นตอนตรวจใบแจ้งหนี้ก่อนตั้งเจ้าหนี้แบบสั้น ๆ",
  U3: "ช่วยร่างอีเมลนัดประชุมฝ่ายบุคคลวันพฤหัสบ่ายสองโมง สั้น ๆ",
  U4: "ใบขอซื้อกับใบสั่งซื้อต่างกันอย่างไร ตอบสั้น ๆ",
  U5: "สรุปหลักการส่งเวรทางการพยาบาลแบบ SBAR สั้น ๆ",
}
// p95 answer bars (ms) from the owner's L2 requirement.
export const BARS = { chat: 30_000, tool: 30_000, kb: 45_000, ocr: 45_000, image: 20_000, voice: 60_000 }
export const STATUS_BAR_MS = 3_000
// The bar is no swap growth; 16 MB is the tolerance for the few MB other processes move in vm.swapusage.
const SWAP_SLACK_MB = 16

export function plan(tier, users = 10, staff = []) {
  const u = (id, kind, extra = {}) => ({ user: id, account: USERS[id], kind, ...extra })
  if (tier === "L1") return [u("U4", "chat", { message: CHAT.U4 })]
  if (tier === "L2") return Object.keys(USERS).map((id) => u(id, "chat", { message: CHAT[id] }))
  if (tier === "M5") return [
    u("U1", "ocr", { file: "bench/results/ai/receipts/receipt-01.jpg", mode: "general" }),
    u("U2", "tool", { message: "เดือนนี้มีใบแจ้งหนี้ผู้ขายค้างชำระกี่ใบ ยอดรวมเท่าไร" }),
    u("U3", "kb", { question: "ลาป่วยกี่วันต้องมีใบรับรองแพทย์" }),
    u("U4", "chat", { message: CHAT.U4 }),
    u("U5", "voice", { file: "obserp/cmd/obserpd/testdata/voice/question.wav" }),
    // U5's voice takes an ASR seat, so their image chat is their only AI seat.
    u("U5", "image", { file: "bench/results/ai/receipts/receipt-01.jpg", message: "รูปนี้เป็นเอกสารอะไร ยอดรวมเท่าไร ตอบสั้น ๆ" }),
  ]
  if (tier === "L3") {
    if (staff.length < users) throw new Error(`L3 needs ${users} seed accounts, the pack has ${staff.length}`)
    const ids = Object.keys(USERS)
    return staff.slice(0, users).map((account, i) => ({ user: `L3-${i + 1}`, account, kind: "chat", message: CHAT[ids[i % ids.length]] }))
  }
  throw new Error("unknown tier " + tier)
}

// A Thai status is a stream status in Thai, a queue line, or (as the UI polls it) a queue read that shows the user.
const thaiStatus = (ev) => ev.type === "queue" || (ev.type === "status" && /[\u0E00-\u0E7F]/.test(ev.message || ""))
// The ui aiQueueLine rule: a place in line, or the "AI full" line for a user with no seat. status-cases.json holds both to it.
const showsUser = (q) => q != null && (q.place > 0 || (q.full && !q.seated))

// One request on a signed-in session; GET /api/v2/ai/queue is polled every pollMs while it runs, like the UI.
export async function ask(session, step, { timeoutMs = 300_000, pollMs = 1_000, read = (f) => readFileSync(repo + f) } = {}) {
  const t0 = performance.now(), ms = () => Math.round(performance.now() - t0)
  const r = { user: step.user, kind: step.kind, http: 0, status_ms: null, token_ms: null, total_ms: null, error: null, lost: false }
  const headers = { Origin: session.origin, "Sec-Fetch-Site": "same-origin", Cookie: session.cookie() }
  const poll = setInterval(async () => {
    try {
      const res = await fetch(session.origin + "/api/v2/ai/queue", { headers, signal: AbortSignal.timeout(Math.max(pollMs, 1_000)) })
      // The UI drops the queue line once the answer shows, so a read after the first token or the end is no status.
      if (res.ok && showsUser(await res.json()) && r.token_ms == null && r.total_ms == null) r.status_ms ??= ms()
    } catch {}
  }, pollMs)
  let path, body, type = "application/json"
  if (step.kind === "chat" || step.kind === "tool" || step.kind === "image") {
    path = "/api/v2/ai/chat"
    body = { conversation_id: step.conversation_id, scope: "erp", message: step.message, use_rag: false, use_memory: false, use_tools: step.kind === "tool" }
    if (step.kind === "image") body.image_base64 = read(step.file).toString("base64")
  } else if (step.kind === "kb") { path = "/api/v2/ai/kb/ask"; body = { question: step.question } }
  else if (step.kind === "ocr") { path = "/api/v2/ai/ocr/scan"; body = { image_base64: read(step.file).toString("base64"), filename: "D5 check.jpg", mode: step.mode, save_history: false } }
  else if (step.kind === "voice") { path = "/api/v2/ai/voice/transcribe"; body = read(step.file); type = "audio/wav" }
  try {
    const res = await fetch(session.origin + path, {
      method: "POST", redirect: "manual", signal: AbortSignal.timeout(timeoutMs),
      headers: { ...headers, "Content-Type": type },
      body: type === "application/json" ? JSON.stringify(body) : body,
    })
    r.http = res.status
    if ((res.headers.get("content-type") || "").includes("ndjson")) {
      let buf = "", done = false
      const dec = new TextDecoder()
      for await (const chunk of res.body) {
        buf += dec.decode(chunk, { stream: true })
        let nl
        while ((nl = buf.indexOf("\n")) >= 0) {
          const line = buf.slice(0, nl).trim(); buf = buf.slice(nl + 1)
          if (!line) continue
          let ev; try { ev = JSON.parse(line) } catch { continue }
          if (thaiStatus(ev)) r.status_ms ??= ms()
          if (ev.type === "token") r.token_ms ??= ms()
          if (ev.type === "error") r.error ??= "stream:" + (ev.code || ev.error || "error")
          if (ev.type === "done") done = true
        }
      }
      r.total_ms = ms()
      if (!done && !r.error) { r.error = "no_done"; r.lost = true }
    } else {
      const text = await res.text()
      r.total_ms = ms()
      let json = null; try { json = JSON.parse(text) } catch {}
      if (res.status >= 400) r.error = `http_${res.status}:${json?.error || "-"}`
      else { r.status_ms ??= r.total_ms; r.token_ms = r.total_ms; r.conversation_id = json?.conversation_id }
    }
  } catch (e) {
    r.total_ms = ms()
    r.error = e.name === "TimeoutError" ? "timeout" : "network:" + (e.cause?.code || e.message)
    r.lost = true
  } finally { clearInterval(poll) }
  return r
}

export const pct = (xs, p) => {
  const s = xs.filter((x) => x != null).sort((a, b) => a - b)
  return s.length ? s[Math.min(s.length - 1, Math.ceil((p / 100) * s.length) - 1)] : null
}

// Pass or fail for each L2 bar; L3 is judged only on lost requests and the first status.
export function judge(tier, results, samples) {
  const bars = []
  const bar = (name, ok, value) => bars.push({ name, ok, value })
  bar("lost requests = 0", results.every((r) => !r.lost), results.filter((r) => r.lost).length)
  bar(`Thai status <= ${STATUS_BAR_MS / 1000} s for every user`, results.every((r) => r.status_ms != null && r.status_ms <= STATUS_BAR_MS),
    Math.max(...results.map((r) => r.status_ms ?? Infinity)))
  if (tier !== "L3") {
    bar("errors = 0", results.every((r) => !r.error), results.filter((r) => r.error).map((r) => `${r.user}:${r.error}`).join(" ") || 0)
    for (const kind of new Set(results.map((r) => r.kind))) {
      const p95 = pct(results.filter((r) => r.kind === kind && !r.error).map((r) => r.total_ms), 95)
      bar(`${kind} p95 <= ${BARS[kind] / 1000} s`, p95 != null && p95 <= BARS[kind], p95)
    }
  }
  const swap = samples.map((s) => s.swap_mb).filter((x) => x != null)
  // No swap samples is no evidence, so the bar fails rather than going missing.
  bar(`swap growth <= ${SWAP_SLACK_MB} MB`, swap.length > 0 && Math.max(...swap) - swap[0] <= SWAP_SLACK_MB, swap.length ? Math.round(Math.max(...swap) - swap[0]) : "no samples")
  return bars
}

const run = promisify(execFile)
export async function sampleHost() {
  const out = (cmd, args) => run(cmd, args).then((r) => r.stdout, () => "")
  const [swap, level, free] = await Promise.all([out("sysctl", ["-n", "vm.swapusage"]), out("sysctl", ["-n", "kern.memorystatus_vm_pressure_level"]), out("memory_pressure", ["-Q"])])
  const num = (s, re) => { const m = s.match(re); return m ? Number(m[1]) : null }
  return { swap_mb: num(swap, /used = ([\d.]+)M/), pressure_level: num(level, /(\d+)/), free_pct: num(free, /percentage: (\d+)%/) }
}

// Samples once a second until stop(); a sample still running when the next tick comes is skipped.
export function sampler(sample = sampleHost, everyMs = 1_000) {
  const samples = [], t0 = Date.now()
  let busy = false
  const tick = async () => { if (busy) return; busy = true; try { samples.push({ t_ms: Date.now() - t0, ...(await sample()) }) } finally { busy = false } }
  tick()
  const id = setInterval(tick, everyMs)
  return { samples, stop: () => clearInterval(id) }
}

// Every step starts at the same moment, after all sign-ins.
export async function runTier(steps, sessions, opts = {}) {
  const s = sampler(opts.sample, opts.everyMs)
  const results = await Promise.all(steps.map((step) => ask(sessions[step.account], step, opts)))
  s.stop()
  return { results, samples: s.samples }
}

async function main() {
  const { values: f } = parseArgs({ options: {
    origin: { type: "string" }, accounts: { type: "string" }, tier: { type: "string", default: "L2" },
    users: { type: "string", default: "10" }, out: { type: "string" }, scratch: { type: "boolean", default: false },
  } })
  if (!f.origin || !f.accounts) throw new Error("--origin and --accounts are required")
  const { guardPort, signIn, emailOf } = await import(repo + "scripts/seed/hospital-demo/lib.mjs")
  const port = Number(new URL(f.origin).port)
  guardPort(port, "origin")
  // 3210 is the installed demo: L3 overloads the Mac on purpose, so it runs only on a fixture stack.
  if (f.tier === "L3" && (!f.scratch || port === 3210)) throw new Error("L3 runs only on a scratch fixture stack (--scratch, not the demo)")
  const org = JSON.parse(readFileSync(repo + "scripts/seed/hospital-demo/org.json", "utf8"))
  const fixtures = org.staff.filter((s) => !s.fixture_only && s.role !== "owner").map((s) => s.key)
  const steps = plan(f.tier, Number(f.users), fixtures)
  const secrets = JSON.parse(readFileSync(f.accounts, "utf8"))
  const sessions = {}
  for (const key of new Set(steps.map((s) => s.account))) {
    if (!fixtures.includes(key) || !secrets.accounts?.[key]) throw new Error(`no seed fixture account for ${key}`)
    const s = await signIn(f.origin, emailOf(org, key), secrets.password, secrets.accounts[key].totp)
    const me = await s.call("GET", "/api/auth/session")
    if (me.json?.email !== emailOf(org, key) || !me.json.email.endsWith("@" + org.email_domain)) throw new Error(`signed-in account for ${key} is not the seed fixture`)
    sessions[key] = s
  }
  for (const step of steps.filter((s) => s.kind === "chat" || s.kind === "tool" || s.kind === "image")) {
    step.conversation_id = (await sessions[step.account].must("POST", "/api/v2/ai/conversations", { title: "D5 check" }))?.item?.id
  }
  const started = new Date().toISOString()
  const { results, samples } = await runTier(steps, sessions)
  // kb/ask names its thread after the question; remove the ones this run made.
  for (const r of results.filter((x) => x.kind === "kb" && x.conversation_id)) {
    await sessions[steps.find((s) => s.user === r.user).account].call("DELETE", "/api/v2/ai/kb/conversations/" + r.conversation_id)
  }
  const bars = judge(f.tier, results, samples)
  const report = { tier: f.tier, started, results, bars, samples }
  if (f.out) writeFileSync(f.out, JSON.stringify(report, null, 2))
  for (const r of results) console.log(r.user.padEnd(6), r.kind.padEnd(6), `http=${r.http}`, `status=${r.status_ms}`, `token=${r.token_ms}`, `total=${r.total_ms}`, r.error || "ok", r.lost ? "LOST" : "")
  const swap = samples.map((s) => s.swap_mb), free = samples.map((s) => s.free_pct).filter((x) => x != null)
  console.log(`swap MB start ${swap[0]} max ${Math.max(...swap)}; free% min ${Math.min(...free)}; pressure max ${Math.max(...samples.map((s) => s.pressure_level ?? 0))}`)
  for (const b of bars) console.log(b.ok ? "PASS" : "FAIL", b.name, "→", b.value)
  process.exitCode = bars.every((b) => b.ok) ? 0 : 1
}

if (process.argv[1] === fileURLToPath(import.meta.url)) await main()
