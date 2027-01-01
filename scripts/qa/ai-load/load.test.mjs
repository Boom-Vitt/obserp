import assert from "node:assert/strict"
import { readFileSync } from "node:fs"
import { createServer } from "node:http"
import test from "node:test"
import { ask, judge, pct, plan, runTier, USERS } from "./load.mjs"

// A fake obserpd: chat streams a queue status then tokens; one user's stream dies without "done";
// kb answers JSON after a delay; voice refuses with 429 like the ASR TryLock.
async function fakeServer(t) {
  const seen = [], bodies = [], state = { queue: null }, waiters = new Map()
  const wait = (ms) => new Promise((r) => setTimeout(r, ms))
  // Wait for the next /api/v2/ai/queue response for this cookie (bounded so a broken poller still fails).
  const nextQueue = (cookie, maxMs = 2_000) => new Promise((resolve) => {
    const timer = setTimeout(() => { waiters.delete(cookie); resolve() }, maxMs)
    waiters.set(cookie, () => { clearTimeout(timer); waiters.delete(cookie); resolve() })
  })
  const srv = createServer(async (req, res) => {
    let raw = ""
    for await (const c of req) raw += c
    seen.push({ path: req.url, cookie: req.headers.cookie, origin: req.headers.origin })
    const body = req.headers["content-type"] === "application/json" ? JSON.parse(raw) : null
    if (body) bodies.push(body)
    if (req.url === "/api/v2/ai/queue") {
      const q = typeof state.queue === "function" ? state.queue(req.headers.cookie) : state.queue
      const notify = () => waiters.get(req.headers.cookie)?.()
      if (!q) { res.writeHead(404).end(); return notify() }
      res.writeHead(200, { "Content-Type": "application/json" }).end(JSON.stringify(q), notify)
    } else if (req.url === "/api/v2/ai/chat") {
      res.writeHead(200, { "Content-Type": "application/x-ndjson" })
      res.write(JSON.stringify({ type: "meta" }) + "\n")
      // "hold" waits for one queue poll before sending its token; "late" sends its token at once and ends 150 ms later.
      if (body.message === "hold" || body.message === "late") {
        if (body.message === "hold") { await nextQueue(req.headers.cookie); await wait(100) }
        res.write(JSON.stringify({ type: "token", delta: "สวัสดี" }) + "\n")
        if (body.message === "late") await wait(150)
        return res.end(JSON.stringify({ type: "done" }) + "\n")
      }
      await wait(20)
      // "bare" sends only tokens; "english" sends a status a Thai user cannot read; "thai" a Thai status.
      const first = { bare: null, english: { type: "status", message: "thinking" }, thai: { type: "status", message: "กำลังคิดคำตอบ" } }[body.message]
      if (first !== null) res.write(JSON.stringify(first ?? { type: "queue", message: "คิวที่ 2" }) + "\n")
      await wait(30)
      if (body.message === "die") return res.end() // the server gave up without "done"
      res.write(JSON.stringify({ type: "token", delta: "สวัสดี" }) + "\n")
      res.end(JSON.stringify({ type: "done" }) + "\n")
    } else if (req.url === "/api/v2/ai/kb/ask") {
      if (body.question === "slow") { await nextQueue(req.headers.cookie); await wait(250) }
      else await wait(40)
      res.writeHead(200, { "Content-Type": "application/json" }).end(JSON.stringify({ conversation_id: "kb-1", answer: "ok" }))
    } else if (req.url === "/api/v2/ai/voice/transcribe") {
      res.writeHead(429, { "Content-Type": "application/json" }).end(JSON.stringify({ error: "asr_busy" }))
    } else res.writeHead(404).end()
  })
  await new Promise((r) => srv.listen(0, "127.0.0.1", r))
  t.after(() => srv.close())
  return { origin: `http://127.0.0.1:${srv.address().port}`, seen, bodies, state }
}
const session = (origin) => ({ origin, cookie: () => "sid=test" })

test("a streamed chat records first status, first token and the whole answer", async (t) => {
  const { origin, seen } = await fakeServer(t)
  const r = await ask(session(origin), { user: "U4", kind: "chat", message: "hi" })
  assert.equal(r.http, 200)
  assert.equal(r.error, null)
  assert.equal(r.lost, false)
  assert.ok(r.status_ms >= 15 && r.token_ms >= r.status_ms && r.total_ms >= r.token_ms, JSON.stringify(r))
  assert.deepEqual(seen[0], { path: "/api/v2/ai/chat", cookie: "sid=test", origin })
})

test("a stream that ends without done is lost; a 429 is an error, not lost; a dead port is lost", async (t) => {
  const { origin } = await fakeServer(t)
  const died = await ask(session(origin), { user: "U1", kind: "chat", message: "die" })
  assert.deepEqual([died.error, died.lost], ["no_done", true])
  const busy = await ask(session(origin), { user: "U5", kind: "voice", file: "x.wav" }, { read: () => Buffer.from("RIFF") })
  assert.deepEqual([busy.http, busy.error, busy.lost, busy.status_ms], [429, "http_429:asr_busy", false, null])
  const gone = await ask(session("http://127.0.0.1:1"), { user: "U2", kind: "kb", question: "q" })
  assert.equal(gone.lost, true)
  assert.match(gone.error, /^network:/)
})

test("runTier starts every user at once, samples the host and judges the L2 bars", async (t) => {
  const { origin } = await fakeServer(t)
  const steps = [...plan("L2").slice(0, 2), { user: "U3", account: "hrofficer", kind: "kb", question: "q" }]
  const sessions = Object.fromEntries(Object.values(USERS).map((k) => [k, session(origin)]))
  let swap = 1000
  const { results, samples } = await runTier(steps, sessions, { sample: async () => ({ swap_mb: (swap += 300) }), everyMs: 10 })
  assert.equal(results.length, 3)
  assert.ok(samples.length >= 2)
  const kb = results.find((r) => r.kind === "kb")
  assert.equal(kb.conversation_id, "kb-1")
  assert.equal(kb.status_ms, kb.total_ms) // a JSON answer shows nothing until it ends
  const bars = Object.fromEntries(judge("L2", results, samples).map((b) => [b.name, b.ok]))
  assert.equal(bars["lost requests = 0"], true)
  assert.equal(bars["errors = 0"], true)
  assert.equal(bars["chat p95 <= 30 s"], true)
  assert.equal(bars["swap growth <= 16 MB"], false)
})

test("only a Thai status or a queue line counts as status, never a bare token", async (t) => {
  const { origin } = await fakeServer(t)
  const [bare, english, thai] = await Promise.all(["bare", "english", "thai"].map((message) => ask(session(origin), { user: "U4", kind: "chat", message })))
  assert.deepEqual([bare.status_ms, english.status_ms], [null, null])
  assert.ok(bare.token_ms != null && thai.status_ms != null && thai.status_ms < thai.token_ms, JSON.stringify(thai))
})

test("a JSON answer takes its status from the first queue poll that shows the user", async (t) => {
  const { origin, seen, state } = await fakeServer(t)
  state.queue = { place: 0, seated: false, full: false }
  const hidden = await ask(session(origin), { user: "U3", kind: "kb", question: "slow" }, { pollMs: 50 })
  assert.equal(hidden.status_ms, hidden.total_ms)
  state.queue = { place: 2, seated: false, full: false }
  const shown = await ask(session(origin), { user: "U3", kind: "kb", question: "slow" }, { pollMs: 50 })
  assert.ok(shown.status_ms < shown.total_ms - 100, JSON.stringify(shown))
  assert.ok(seen.some((s) => s.path === "/api/v2/ai/queue" && s.cookie === "sid=test"))
})

// The same rows drive ui/src/__tests__/aiQueueLoadParity.test.ts, so the probe credits a queue read only when the UI draws it.
const CASES = JSON.parse(readFileSync(new URL("./status-cases.json", import.meta.url))).queue

test("a queue read counts as status only when the UI draws a line for it, on a token-only stream and a JSON answer", async (t) => {
  const { origin, state } = await fakeServer(t)
  state.queue = (cookie) => CASES[Number(cookie.slice(4))].queue
  const as = (i) => ({ origin, cookie: () => `sid=${i}` })
  const runs = await Promise.all(CASES.map(async (row, i) => ({
    row,
    image: await ask(as(i), { user: "U5", kind: "image", message: "hold" }, { pollMs: 50, read: () => Buffer.from("JPEG") }),
    kb: await ask(as(i), { user: "U3", kind: "kb", question: "slow" }, { pollMs: 50 }),
  })))
  for (const { row, image, kb } of runs) {
    const got = { image: image.status_ms != null, kb: kb.status_ms < kb.total_ms }
    assert.deepEqual(got, { image: row.shows, kb: row.shows }, `${row.why}: ${JSON.stringify({ image, kb })}`)
    if (row.shows) assert.ok(image.status_ms < image.token_ms, row.why)
  }
})

test("a queue read after the first token or the end is not a status: the UI drops the queue line once the answer shows", async (t) => {
  const { origin, state } = await fakeServer(t)
  state.queue = { place: 2, seated: false, full: false }
  const late = await ask(session(origin), { user: "U5", kind: "image", message: "late" }, { pollMs: 40, read: () => Buffer.from("JPEG") })
  assert.equal(late.error, null)
  assert.equal(late.status_ms, null, JSON.stringify(late))
})

test("swap growth fails without swap evidence and passes only on flat swap", () => {
  const ok = { user: "U1", kind: "chat", status_ms: 900, total_ms: 1, error: null, lost: false }
  const rows = [
    { samples: [], ok: false },
    { samples: [{}], ok: false },
    { samples: [{ swap_mb: null }, { swap_mb: null }], ok: false },
    { samples: [{ swap_mb: 1000 }, { swap_mb: 1090 }], ok: false },
    { samples: [{ swap_mb: 1000 }], ok: true },
    { samples: [{ swap_mb: 1000 }, {}, { swap_mb: 1010 }], ok: true },
  ]
  for (const tier of ["L2", "M5", "L3"]) for (const { samples, ok: want } of rows) {
    const swap = judge(tier, [ok], samples).find((b) => b.name === "swap growth <= 16 MB")
    assert.equal(swap?.ok, want, `${tier} ${JSON.stringify(samples)}`)
  }
})

test("image chat sends the picture with a Thai question to the chat stream", async (t) => {
  const { origin, bodies } = await fakeServer(t)
  const r = await ask(session(origin), plan("M5").find((s) => s.kind === "image"), { read: () => Buffer.from("JPEG") })
  assert.deepEqual([r.http, r.error], [200, null])
  assert.equal(bodies[0].image_base64, Buffer.from("JPEG").toString("base64"))
  assert.match(bodies[0].message, /[\u0E00-\u0E7F]/)
})

test("judge holds image chat to 20 s and swap growth to 16 MB", () => {
  const ok = (kind, total_ms) => ({ user: "U5", kind, status_ms: 900, total_ms, error: null, lost: false })
  const bars = (results, swap) => Object.fromEntries(judge("M5", results, swap.map((swap_mb) => ({ swap_mb }))).map((b) => [b.name, b.ok]))
  assert.equal(bars([ok("image", 30_000)], [1000])["image p95 <= 20 s"], false)
  assert.equal(bars([ok("image", 19_000)], [1000])["image p95 <= 20 s"], true)
  assert.equal(bars([ok("chat", 1)], [1000, 1090])["swap growth <= 16 MB"], false)
  assert.equal(bars([ok("chat", 1)], [1000, 1010, 1005])["swap growth <= 16 MB"], true)
})

test("plan covers the tiers and L3 refuses more users than the pack has", () => {
  assert.deepEqual(plan("L2").map((s) => s.account), Object.values(USERS))
  assert.deepEqual(plan("M5").map((s) => s.kind), ["ocr", "tool", "kb", "chat", "voice", "image"])
  assert.equal(plan("L3", 3, ["a", "b", "c"]).length, 3)
  assert.throws(() => plan("L3", 20, ["a"]), /needs 20/)
  assert.equal(pct([5, 1, 3, null], 50), 3)
  assert.equal(pct([1, 2, 3, 4, 100], 95), 100)
})
