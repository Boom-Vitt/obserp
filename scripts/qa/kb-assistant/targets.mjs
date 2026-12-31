// Target adapters for the KB suite: desktop :3199, iPhone Simulator, Android Emulator.
// Each returns { employee, privileged?, restart?, egress?, voice?, close() } or throws Blocked.
// Phones run local-only and must be linked to the organisation server (#915): set
// QA_KB_LINK_ORIGIN=https://<mac>.ts.net:<port>; every phone sign-in then links that persona.
import assert from "node:assert/strict"
import { execFile } from "node:child_process"
import { lookup } from "node:dns/promises"
import { mkdtempSync, readFileSync, rmSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { setTimeout as delay } from "node:timers/promises"
import { promisify } from "node:util"
import { voiceQuestion } from "./cases.mjs"
import { Blocked } from "./suite.mjs"

const exec = promisify(execFile)
const forbidden = new Set(["3100", "3200", "54329", "54429"])
const fixtureEmail = (who) => `${who}@creamledger.local`
const creds = () => ({
  employee: process.env.QA_KB_EMPLOYEE_EMAIL || fixtureEmail("employee"),
  privileged: process.env.QA_KB_PRIVILEGED_EMAIL || fixtureEmail("hr"),
  custom: process.env.QA_KB_CUSTOM_EMAIL || fixtureEmail("custom"),
  password: process.env.QA_KB_PASSWORD,
})

export function checkOrigin(origin) {
  const u = new URL(origin)
  assert.ok(["127.0.0.1", "[::1]", "localhost"].includes(u.hostname), "target must be loopback: " + origin)
  assert.ok(!forbidden.has(u.port), "refusing shared prod/dev port " + u.port)
  return u.origin
}

// Non-loopback ESTABLISHED TCP peers of a host process, sampled until stopped.
export function isLoopbackPeer(peer) {
  return /^(127\.|\[::1\]|\[::ffff:127\.|localhost:)/.test(peer)
}
// The one non-loopback peer a linked phone may have: the organisation server's own address and port.
export async function linkPeers(origin) {
  if (!origin) return new Set()
  const u = new URL(origin)
  const port = u.port || (u.protocol === "https:" ? "443" : "80")
  const addrs = await lookup(u.hostname, { all: true })
  return new Set(addrs.map((a) => (a.family === 6 ? `[${a.address}]` : a.address) + ":" + port))
}
function watch(sample, allowed = new Set()) {
  const remotes = new Set()
  let stopped = false
  const loop = (async () => {
    while (!stopped) {
      for (const peer of await sample().catch(() => [])) if (!isLoopbackPeer(peer) && !allowed.has(peer)) remotes.add(peer)
      await delay(250)
    }
  })()
  return async () => { stopped = true; await loop; return [...remotes] }
}
const lsofPeers = (pid) => async () => {
  const { stdout } = await exec("/usr/sbin/lsof", ["-nP", "-a", "-p", String(pid), "-iTCP", "-sTCP:ESTABLISHED", "-Fn"]).catch((e) => e)
  return String(stdout || "").split("\n").filter((l) => l.startsWith("n") && l.includes("->")).map((l) => l.split("->")[1])
}
async function listenerPid(port) {
  const { stdout } = await exec("/usr/sbin/lsof", ["-nP", "-t", `-iTCP:${port}`, "-sTCP:LISTEN"]).catch((e) => e)
  return Number(String(stdout || "").trim().split("\n")[0]) || null
}

// Spoken Thai clip made on this Mac; nothing is downloaded.
async function thaiClip() {
  const dir = mkdtempSync(join(tmpdir(), "kb-voice-"))
  try {
    await exec("/usr/bin/say", ["-v", "Kanya", "-o", join(dir, "q.aiff"), voiceQuestion.text])
    await exec("/usr/bin/afconvert", ["-f", "WAVE", "-d", "LEI16@16000", join(dir, "q.aiff"), join(dir, "q.wav")])
    return readFileSync(join(dir, "q.wav"))
  } finally { rmSync(dir, { recursive: true, force: true }) }
}

// Cookie-jar persona over Node fetch. The daemon's TLS cert must be trusted (NODE_EXTRA_CA_CERTS).
// Cookie-jar persona. With linkOrigin (phones) the sign-in also links this persona to the org server.
export async function login(origin, email, password, linkOrigin) {
  const headers = { Origin: origin, "Sec-Fetch-Site": "same-origin", "Content-Type": "application/json" }
  const r = await fetch(origin + "/api/auth/login", { method: "POST", headers, redirect: "manual",
    body: JSON.stringify({ email, password }), signal: AbortSignal.timeout(15_000) })
  let cookie = r.headers.getSetCookie().map((c) => c.split(";")[0]).join("; ")
  if (r.status !== 200 || !cookie) throw new Blocked(`sign-in as ${email} returned HTTP ${r.status}`)
  if (linkOrigin) {
    const l = await fetch(origin + "/api/mobile/ai-link", { method: "POST", headers: { ...headers, Cookie: cookie }, redirect: "manual",
      body: JSON.stringify({ origin: linkOrigin, email, password }), signal: AbortSignal.timeout(30_000) })
    if (l.status !== 200) throw new Blocked(`linking ${email} to ${linkOrigin} returned HTTP ${l.status}: ${(await l.text()).slice(0, 120)}`)
    cookie += "; " + l.headers.getSetCookie().map((c) => c.split(";")[0]).join("; ")
  }
  // raw: { data, type } posts an audio clip the way the ถาม AI page does (raw body, its own Content-Type).
  const send = async (method, path, body, raw) => {
    const res = await fetch(origin + path, { method, redirect: "manual", signal: AbortSignal.timeout(120_000),
      headers: { Origin: origin, "Sec-Fetch-Site": "same-origin", Cookie: cookie,
        ...(raw ? { "Content-Type": raw.type } : body && { "Content-Type": "application/json" }) },
      body: raw ? raw.data : body && JSON.stringify(body) })
    const text = await res.text()
    let json = null
    try { json = text ? JSON.parse(text) : null } catch {}
    return { status: res.status, json }
  }
  return { name: email, call: (m, p, b) => send(m, p, b), send, origin, cookie }
}
const voiceVia = (persona) => async () =>
  persona.send("POST", "/api/v2/ai/voice/transcribe", null, { data: await thaiClip(), type: "audio/wav" })
const linkOrigin = () => {
  const origin = process.env.QA_KB_LINK_ORIGIN
  if (!origin) throw new Blocked("phones must be linked to the organisation server: set QA_KB_LINK_ORIGIN=https://<mac>.ts.net:<port>")
  return origin
}

async function waitReady(origin) {
  for (let i = 0; i < 120; i++) {
    const r = await fetch(origin + "/api/auth/session", { signal: AbortSignal.timeout(2_000) }).catch(() => null)
    if (r && r.status < 500) return
    await delay(500)
  }
  throw new Error("daemon did not come back at " + origin)
}

// Org-server personas (authoring, approval, audit, the employee's own view of the ERP queues).
// Every target is checked against the same org server: the desktop daemon phones link to.
export async function orgPersonas() {
  const origin = checkOrigin(process.env.QA_KB_ORG_ORIGIN || process.env.QA_KB_DESKTOP_ORIGIN || "http://127.0.0.1:3198")
  const { employee, password } = creds()
  const out = {}
  for (const [k, email] of [["author", fixtureEmail("author")], ["approver", fixtureEmail("approver")], ["auditor", fixtureEmail("auditor")], ["employee", employee]])
    out[k] = await login(origin, email, password)
  return out
}

// Chat completions the MLX server has served, from the org daemon's log (#919 keeps its request lines).
export const mlxLogCounter = (file) => file && (async () =>
  (readFileSync(file, "utf8").match(/"POST \/v1\/chat\/completions HTTP\/1\.[01]" 200/g) || []).length)

// Peak memory while a case runs: the org daemon and its MLX children on this Mac, plus the app when
// appRss() can read it (a Simulator app is a Mac process; an emulator app is read over adb).
// macOS phys_footprint, not RSS: MLX weights live in Metal buffers that RSS leaves out.
export const footprintKB = (text) =>
  [...text.matchAll(/\]: .*?Footprint: (\d+) B/g)].reduce((kb, m) => kb + Number(m[1]) / 1024, 0)
async function footprint(pids) {
  const { stdout } = await exec("/usr/bin/footprint", ["-f", "bytes", ...pids.map(String)])
  return footprintKB(stdout)
}
async function processTree(rootPid) {
  const { stdout } = await exec("/bin/ps", ["-axo", "pid=,ppid="])
  const rows = stdout.trim().split("\n").map((l) => l.trim().split(/\s+/).map(Number))
  const pids = new Set([rootPid])
  for (let grew = true; grew;) {
    grew = false
    for (const [pid, ppid] of rows) if (pids.has(ppid) && !pids.has(pid)) { pids.add(pid); grew = true }
  }
  return footprint([...pids])
}
export const pidRss = (pid) => () => footprint([pid])
export function ramMeter(orgPort, appRss) {
  return async () => {
    const root = await listenerPid(orgPort)
    let host = 0, app = 0, stopped = false
    const loop = (async () => {
      while (!stopped) {
        if (root) host = Math.max(host, await processTree(root).catch(() => 0))
        if (appRss) app = Math.max(app, await appRss().catch(() => 0))
        await delay(500)
      }
    })()
    return async () => {
      stopped = true
      await loop
      return { host_mb: Math.round(host / 1024), ...(appRss && { app_mb: Math.round(app / 1024) }) }
    }
  }
}
const orgPort = () => new URL(process.env.QA_KB_ORG_ORIGIN || "http://127.0.0.1:3198").port

// The executive Home as one persona sees it (used by the Android WebView DevTools probe).
const homeProbe = `(() => {
  const q = (s) => document.querySelector(s), all = (s) => [...document.querySelectorAll(s)]
  const trust = q("[data-testid=home-trust]"), rows = all("[data-testid=home-trust] dl > div")
  if (!trust || !rows.length || !q("[data-testid=home-todo]")) return null
  return { trust: trust.querySelector("summary").textContent, rows: rows.map((r) => ({ label: r.querySelector("dt").textContent, ok: r.dataset.ok })),
    actions: ["input", "voice", "send"].filter((a) => q("[data-testid=home-ask-" + a + "]")), todo: true }
})()`

export async function desktop() {
  const origin = checkOrigin(process.env.QA_KB_DESKTOP_ORIGIN || "https://127.0.0.1:3199")
  const { employee, privileged, password } = creds()
  if (!password) throw new Blocked("QA_KB_PASSWORD (fixture password of the :3199 daemon) is not set")
  const port = new URL(origin).port
  let emp = await login(origin, employee, password)
  const restartCmd = process.env.QA_KB_DESKTOP_RESTART
  return {
    employee: emp,
    privileged: await login(origin, privileged, password).catch(() => undefined),
    custom: await login(origin, creds().custom, password).catch(() => undefined),
    meter: ramMeter(orgPort()),
    voice: () => voiceVia(emp)(), // the session in use after a restart, not the first one
    egress: async () => {
      const pid = await listenerPid(port)
      if (!pid) throw new Blocked("no listener pid on :" + port)
      return watch(lsofPeers(pid))
    },
    restart: restartCmd && (async () => {
      await exec("/bin/sh", ["-c", restartCmd], { timeout: 180_000 })
      await waitReady(origin)
      emp = await login(origin, employee, password)
      return { employee: emp }
    }),
    close() {},
  }
}

// iPhone Simulator: the app's embedded daemon listens on host loopback.
const iosBundle = "org.boombignose.bbnMobile.app"
async function iosLaunch(udid, password) {
  const { stdout } = await exec("/usr/bin/xcrun", ["simctl", "launch", "--terminate-running-process", udid, iosBundle], {
    env: { ...process.env, SIMCTL_CHILD_OBSERP_MOBILE_LOCAL_ONLY: "1", SIMCTL_CHILD_OBSERP_MOBILE_SEED_FIXTURE: "1",
      SIMCTL_CHILD_OBSERP_MOBILE_FIXTURE_PASSWORD: password } })
  const pid = Number(/:\s*(\d+)/.exec(stdout)?.[1])
  assert.ok(pid, "simctl launch gave no pid")
  for (let i = 0; i < 60; i++) {
    const { stdout: l } = await exec("/usr/sbin/lsof", ["-nP", "-a", "-p", String(pid), "-iTCP", "-sTCP:LISTEN", "-Fn"]).catch((e) => e)
    const addr = /^n(127\.0\.0\.1:\d+)$/m.exec(String(l || ""))?.[1]
    if (addr) return { pid, origin: checkOrigin("http://" + addr) }
    await delay(500)
  }
  throw new Error("iOS app opened no loopback listener")
}
export async function ios() {
  const { stdout } = await exec("/usr/bin/xcrun", ["simctl", "list", "devices", "booted", "-j"])
  const udid = process.env.QA_KB_IOS_UDID || Object.values(JSON.parse(stdout).devices).flat().find((d) => /iPhone/.test(d.name))?.udid
  if (!udid) throw new Blocked("no booted iPhone Simulator")
  const { employee, privileged, password } = creds()
  if (!password) throw new Blocked("no KB fixture password for the embedded iOS daemon (QA_KB_PASSWORD)")
  const link = linkOrigin()
  let app = await iosLaunch(udid, password)
  let emp = await login(app.origin, employee, password, link)
  return {
    employee: emp,
    privileged: await login(app.origin, privileged, password, link).catch(() => undefined),
    custom: await login(app.origin, creds().custom, password, link).catch(() => undefined),
    meter: ramMeter(orgPort(), () => pidRss(app.pid)()),
    voice: () => voiceVia(emp)(),
    egress: async () => watch(lsofPeers(app.pid), await linkPeers(link)),
    restart: async () => {
      app = await iosLaunch(udid, password)
      emp = await login(app.origin, employee, password, link)
      return { employee: emp }
    },
    close() {},
  }
}

// Android Emulator: drive the WebView's own session over DevTools, so cookies stay the app's.
const apk = "org.boombignose.bbnmobile.app"
const adb = (...args) => exec("adb", args, { maxBuffer: 16 * 1024 ** 2 }).then((r) => r.stdout.trim())
async function devtools(pid, port) {
  await adb("forward", `tcp:${port}`, `localabstract:webview_devtools_remote_${pid}`)
  for (let i = 0; i < 60; i++) {
    const pages = await fetch(`http://127.0.0.1:${port}/json`).then((r) => r.json()).catch(() => [])
    const page = pages.find((p) => p.type === "page" && /^http:\/\/127\.0\.0\.1:\d+\//.test(p.url))
    if (page) {
      const ws = new WebSocket(page.webSocketDebuggerUrl)
      await new Promise((ok, fail) => { ws.onopen = ok; ws.onerror = () => fail(new Error("devtools websocket failed")) })
      let id = 0
      const pending = new Map()
      ws.onmessage = (e) => { const m = JSON.parse(e.data); pending.get(m.id)?.(m); pending.delete(m.id) }
      const evaluate = async (expression) => {
        const m = await new Promise((ok) => { pending.set(++id, ok); ws.send(JSON.stringify({ id, method: "Runtime.evaluate",
          params: { expression, awaitPromise: true, returnByValue: true } })) })
        if (m.error || m.result?.exceptionDetails) throw new Error("page evaluate failed: " + JSON.stringify(m.error || m.result.exceptionDetails).slice(0, 200))
        return m.result.result.value
      }
      // Wait out the bootstrap redirect: until then a relative fetch has no base URL.
      for (let j = 0; j < 80; j++) {
        const st = await evaluate("location.protocol + '|' + document.readyState + '|' + location.pathname").catch(() => "")
        if (/^http:\|complete\|/.test(st) && !st.includes("bootstrap")) break
        await delay(250)
      }
      return { evaluate, close: () => ws.close() }
    }
    await delay(500)
  }
  throw new Error("no embedded WebView page on DevTools")
}
async function androidLaunch(port, password) {
  await adb("shell", "am", "force-stop", apk)
  await adb("shell", "am", "start", "-n", `${apk}/org.boombignose.bbnmobile.MainActivity`,
    "--ez", "obserp_local_only", "true", "--ez", "obserp_seed_fixture", "true",
    ...(password ? ["--es", "obserp_fixture_password", password] : []))
  let pid = ""
  for (let i = 0; i < 60 && !pid; i++) pid = await adb("shell", "pidof", apk).catch(() => "") || (await delay(500), "")
  assert.ok(pid, "app did not start")
  return devtools(pid, port)
}
// wavB64 posts a raw audio/wav body, as the ถาม AI page does.
const pageFetch = (page) => (method, path, body, wavB64) => page.evaluate(`(async () => {
  let body = ${body ? JSON.stringify(JSON.stringify(body)) : "undefined"}
  const b64 = ${JSON.stringify(wavB64 || "")}
  if (b64) body = new Blob([Uint8Array.from(atob(b64), c => c.charCodeAt(0))], { type: "audio/wav" })
  const r = await fetch(${JSON.stringify(path)}, { method: ${JSON.stringify(method)}, credentials: "include", body,
    headers: ${wavB64 ? '{ "Content-Type": "audio/wav" }' : body ? '{ "Content-Type": "application/json" }' : "{}"} })
  return { status: r.status, json: await r.json().catch(() => null) }
})()`)
// Peers of a uid's ESTABLISHED sockets in /proc/net/tcp{,6} text; loopback shown as 127.0.0.1:port.
export function procNetPeers(text, uid) {
  const peers = []
  for (const line of text.split("\n")) {
    const f = line.trim().split(/\s+/)
    if (f[3] !== "01" || f[7] !== uid) continue
    const [hex, port] = f[2].split(":")
    const v4 = hex.length === 8 ? hex : hex.startsWith("0000000000000000FFFF0000") ? hex.slice(24) : ""
    if (hex === "00000000000000000000000001000000") peers.push("[::1]:" + parseInt(port, 16))
    // /proc/net/tcp stores IPv4 little-endian: 6F646B64 is 100.107.100.111.
    else if (v4) peers.push(v4.match(/../g).reverse().map((h) => parseInt(h, 16)).join(".") + ":" + parseInt(port, 16))
    else peers.push(f[2])
  }
  return peers
}
const uidPeers = (uid) => async () => procNetPeers(await adb("shell", "cat", "/proc/net/tcp", "/proc/net/tcp6"), uid)
export async function android() {
  const devices = (await adb("devices").catch(() => "")).split("\n").slice(1).filter((l) => /\tdevice$/.test(l))
  if (!devices.length) throw new Blocked("no Android Emulator attached")
  const port = Number(process.env.QA_KB_DEVTOOLS_PORT || 9333)
  const link = linkOrigin()
  const { employee, privileged, password } = creds()
  const uid = /uid:(\d+)/.exec(await adb("shell", "pm", "list", "packages", "-U", apk))?.[1]
  if (!uid) throw new Blocked("app uid unknown")
  // Each pass starts as a fresh install, watched from before launch: first render is where
  // WebView's own Google calls (Autofill's content-autofill.googleapis.com) used to leave the phone.
  await adb("shell", "pm", "clear", apk)
  const stopEgress = watch(uidPeers(uid), await linkPeers(link))
  let page = await androidLaunch(port, password)
  // Without fixture credentials the WebView's own bootstrap session plays the employee.
  let active = null
  const persona = (email) => {
    const send = async (m, p, b, formB64) => {
      if (email && active !== email) {
        const r = await pageFetch(page)("POST", "/api/auth/login", { email, password })
        if (r.status !== 200) throw new Blocked(`sign-in as ${email} returned HTTP ${r.status}`)
        // Every persona switch re-links, so the server answers as this persona.
        const l = await pageFetch(page)("POST", "/api/mobile/ai-link", { origin: link, email, password })
        if (l.status !== 200) throw new Blocked(`linking ${email} to ${link} returned HTTP ${l.status}`)
        active = email
      }
      return pageFetch(page)(m, p, b, formB64)
    }
    return { name: email || "webview-session", send, call: (m, p, b) => send(m, p, b) }
  }
  const emp = persona(password ? employee : null)
  const appRss = async () => {
    const pid = await adb("shell", "pidof", apk)
    return Number(/VmRSS:\s+(\d+)/.exec(await adb("shell", "cat", `/proc/${pid}/status`))?.[1]) || 0
  }
  return {
    employee: emp,
    privileged: password ? persona(privileged) : undefined,
    custom: password ? persona(creds().custom) : undefined,
    // The WebView itself renders the Home, signed in as the employee.
    home: async () => {
      await emp.send("GET", "/api/v2/ai/home")
      await page.evaluate(`location.assign("/"); true`).catch(() => {})
      for (let i = 0; i < 120; i++) {
        await delay(500)
        const v = await page.evaluate(homeProbe).catch(() => null)
        if (v) return v
      }
      throw new Error("the WebView did not render the AI Home")
    },
    meter: ramMeter(orgPort(), appRss),
    voice: async () => emp.send("POST", "/api/v2/ai/voice/transcribe", null, (await thaiClip()).toString("base64")),
    egress: async () => stopEgress,
    restart: async () => { page.close(); page = await androidLaunch(port, password); active = null },
    close: () => { page.close(); stopEgress() },
  }
}

export const targets = { desktop, ios, android }
