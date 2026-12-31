#!/usr/bin/env node
/**
 * Verifies the local demo seed end-to-end through native obserpd HTTP login and API:
 *   1. the demo user signs in through obserpd (/api/auth/login -> CookieVault session),
 *   2. authenticated reads return seeded deals, clients and cash settings over HTTP,
 *   3. anonymous requests are blocked over HTTP (401) and at PostgreSQL RLS (0 rows / denied).
 *
 * Usage (from project root, after `sh .github/scripts/pg-stack.sh start` and `db/seed.sql`):
 *   node scripts/verify-seed.mjs
 * Optional env:
 *   OBSERP_APP_URL  loopback URL of an already-running obserpd (otherwise builds & starts one)
 *   OBSERP_BIN      prebuilt obserpd binary path (skips `go build` when OBSERP_APP_URL is unset)
 *   PSQL            pinned psql binary (default .local-stack/bin/psql)
 */
import { execFileSync, spawn } from "node:child_process"
import { randomBytes } from "node:crypto"
import { mkdirSync, mkdtempSync, readFileSync, rmSync } from "node:fs"
import { createServer } from "node:http"
import { tmpdir } from "node:os"
import { join, resolve } from "node:path"
import { pathToFileURL } from "node:url"
import { reservedPort } from "./qa/isolation.mjs"

const DEMO = { email: "demo@boombignose.org", password: "BoomDemo123!" }
const LOOPBACK = new Set(["127.0.0.1", "localhost", "[::1]"])

function assertLoopback(raw) {
  const url = new URL(raw)
  if (!LOOPBACK.has(url.hostname)) throw new Error(`Refusing non-loopback target: ${raw}`)
  return url.origin
}

async function freeLoopbackPort() {
  const server = createServer()
  let port
  do {
    port = await new Promise((done, fail) => {
      server.once("error", fail)
      server.listen(0, "127.0.0.1", () => done(server.address().port))
    })
    await new Promise((done) => server.close(done))
  } while (reservedPort(port))
  return port
}

function checkAnonDB(psqlBin) {
  const sql = (input) => execFileSync(psqlBin, ["-h", "127.0.0.1", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "postgres"], { input, encoding: "utf8" }).trim()
  try {
    const count = Number(sql("begin;\nselect set_config('request.jwt.claims','{\"role\":\"anon\"}',true);\nset local role anon;\nselect count(*) from public.deals;\nrollback;").split("\n").at(-1))
    return count === 0 ? { ok: true, detail: "0 rows" } : { ok: false, detail: `${count} rows` }
  } catch (error) {
    if (/permission denied/.test(String(error.stderr))) return { ok: true, detail: "permission denied" }
    throw error
  }
}

async function startTempObserpd() {
  const workDir = mkdtempSync(join(tmpdir(), "obserp-verify-seed-"))
  const dataDir = join(workDir, "data")
  mkdirSync(dataDir, { recursive: true, mode: 0o700 })
  let proc
  try {
    const bin = process.env.OBSERP_BIN || join(workDir, "obserpd")
    if (!process.env.OBSERP_BIN) {
      execFileSync("go", ["build", "-o", bin, "./cmd/obserpd"], {
        cwd: resolve("obserp"),
        env: { ...process.env, CGO_ENABLED: "0" },
        stdio: ["ignore", "pipe", "pipe"],
      })
    }
    let databaseURL = process.env.OBSERP_DATABASE_URL
    if (!databaseURL) {
      const isolation = JSON.parse(readFileSync(".local-stack/isolation.json", "utf8"))
      const password = readFileSync(".local-stack/pg.password", "utf8").trim()
      databaseURL = `postgresql://postgres:${password}@127.0.0.1:${isolation.db}/postgres`
    }
    const port = await freeLoopbackPort()
    const origin = `http://127.0.0.1:${port}`
    proc = spawn(bin, ["-listen", `127.0.0.1:${port}`, "-data-dir", dataDir], {
      env: {
        ...process.env,
        OBSERP_DATABASE_URL: databaseURL,
        OBSERP_DATA: dataDir,
        SUPABASE_JWT_SECRET: randomBytes(32).toString("hex"),
        OBSERP_MFA_OPTIONAL: "1",
      },
      stdio: ["ignore", "pipe", "pipe"],
    })
    for (let attempt = 0; ; attempt++) {
      if (proc.exitCode !== null) throw new Error(`obserpd exited early (${proc.exitCode})`)
      try { if ((await fetch(`${origin}/api/health`)).ok) break } catch {}
      if (attempt >= 200) throw new Error("obserpd did not become ready")
      await new Promise((done) => setTimeout(done, 100))
    }
    return {
      origin,
      stop: async () => {
        if (proc && proc.exitCode === null) {
          proc.kill("SIGTERM")
          await new Promise((done) => { proc.once("exit", done); setTimeout(() => { proc.kill("SIGKILL"); done() }, 3000).unref() })
        }
        rmSync(workDir, { recursive: true, force: true })
      },
    }
  } catch (error) {
    if (proc && proc.exitCode === null) proc.kill("SIGKILL")
    rmSync(workDir, { recursive: true, force: true })
    throw error
  }
}

async function readJSON(response) {
  const text = await response.text()
  try { return JSON.parse(text) } catch { return { raw: text.slice(0, 200) } }
}

export async function verifySeed({
  appURL,
  fetchImpl = fetch,
  anonDB = () => checkAnonDB(process.env.PSQL || ".local-stack/bin/psql"),
  log = console.log,
} = {}) {
  const origin = assertLoopback(appURL)
  let failures = 0
  const results = []
  const check = (name, ok, extra = "") => {
    results.push({ name, ok, extra })
    log(`${ok ? "✓" : "✗"} ${name}${extra ? ` — ${extra}` : ""}`)
    if (!ok) failures++
  }

  const sameOrigin = (cookie) => ({
    "content-type": "application/json",
    origin,
    "sec-fetch-site": "same-origin",
    ...(cookie ? { cookie } : {}),
  })

  // 1) Demo login through native obserpd /api/auth/login + /api/auth/session
  const loginRes = await fetchImpl(`${origin}/api/auth/login`, {
    method: "POST",
    headers: sameOrigin(),
    body: JSON.stringify(DEMO),
  })
  const loginBody = await readJSON(loginRes)
  const setCookies = typeof loginRes.headers.getSetCookie === "function"
    ? loginRes.headers.getSetCookie()
    : (loginRes.headers.get("set-cookie") ? [loginRes.headers.get("set-cookie")] : [])
  const cookie = setCookies.map((c) => c.split(";")[0]).find((c) => c.startsWith("obserp_session="))
    ?? setCookies.map((c) => c.split(";")[0]).find(Boolean)
    ?? ""
  let sessionBody = null
  let loginDetail = `HTTP ${loginRes.status} ${loginBody?.error ?? "rejected"}`
  let loginOK = loginRes.status === 200 && loginBody?.authenticated === true && !loginBody?.needs_mfa && loginBody?.email === DEMO.email && Boolean(cookie)
  if (loginOK) {
    const sessRes = await fetchImpl(`${origin}/api/auth/session`, { headers: { cookie } })
    sessionBody = await readJSON(sessRes)
    loginOK = sessRes.status === 200 && sessionBody?.authenticated === true && sessionBody?.email === DEMO.email && Boolean(sessionBody?.org_id)
    loginDetail = loginOK
      ? `${DEMO.email} (org ${sessionBody.org_id})`
      : `session HTTP ${sessRes.status} ${sessionBody?.error ?? "invalid"}`
  }
  check("demo login", loginOK, loginDetail)

  try {
    // 2) Authenticated reads over obserpd HTTP API using the real CookieVault session
    const authHeaders = cookie ? { cookie } : {}
    const dealsRes = loginOK ? await fetchImpl(`${origin}/api/v2/commercial/deals`, { headers: authHeaders }) : null
    const dealsBody = dealsRes ? await readJSON(dealsRes) : null
    const dealCount = dealsRes?.status === 200 && Array.isArray(dealsBody?.items) ? dealsBody.items.length : 0
    check("deals visible to member (>0)", loginOK && dealsRes.status === 200 && dealCount > 0, loginOK ? `${dealCount} deals` : "login failed")

    const clientsRes = loginOK ? await fetchImpl(`${origin}/api/v2/commercial/clients`, { headers: authHeaders }) : null
    const clientsBody = clientsRes ? await readJSON(clientsRes) : null
    const clientCount = clientsRes?.status === 200 && Array.isArray(clientsBody?.items) ? clientsBody.items.length : 0
    check("clients visible (>0)", loginOK && clientsRes.status === 200 && clientCount > 0, loginOK ? `${clientCount} clients` : "login failed")

    const finRes = loginOK ? await fetchImpl(`${origin}/api/v2/finance/overview`, { headers: authHeaders }) : null
    const finBody = finRes ? await readJSON(finRes) : null
    const cash = finBody?.settings?.[0]?.cash_balance_satang ?? finBody?.snapshot?.cash_balance_satang
    const hasCash = loginOK && finRes.status === 200 && cash !== null && cash !== undefined && String(cash) !== ""
    check("org cash settings present", hasCash, hasCash ? `${cash} satang` : (loginOK ? `HTTP ${finRes.status}` : "login failed"))

    if (loginOK) {
      const invRes = await fetchImpl(`${origin}/api/v2/finance/invoices`, { headers: authHeaders })
      const invBody = await readJSON(invRes)
      const invoices = invRes.status === 200 && Array.isArray(invBody?.items) ? invBody.items.length : "?"
      log(`  context: invoices=${invoices}, deals=${dealCount}, clients=${clientCount}`)

      const hubRes = await fetchImpl(`${origin}/api/v2/erp/hub-summary`, { headers: authHeaders })
      const hubText = await hubRes.text()
      let hubBody = null
      try { hubBody = JSON.parse(hubText) } catch {}
      const hubOK = hubRes.status === 200 && hubBody && typeof hubBody.modules === "object" && !Array.isArray(hubBody.modules) && Buffer.byteLength(hubText, "utf8") < 2048
      check("erp hub-summary (<2KB JSON)", hubOK, hubOK ? `${Object.keys(hubBody.modules).length} modules (${Buffer.byteLength(hubText, "utf8")}B)` : `HTTP ${hubRes.status}`)
    }

    // 3) Anonymous requests are blocked at both HTTP API and PostgreSQL RLS
    const anonRes = await fetchImpl(`${origin}/api/v2/commercial/deals`)
    const anonBody = await readJSON(anonRes)
    const anonHTTPBlocked = anonRes.status === 401 && !Array.isArray(anonBody?.items)
    check("anonymous blocked over HTTP (401)", anonHTTPBlocked, `HTTP ${anonRes.status} ${anonBody?.error ?? ""}`.trim())

    const anonHubRes = await fetchImpl(`${origin}/api/v2/erp/hub-summary`)
    check("anonymous hub-summary blocked (401)", anonHubRes.status === 401, `HTTP ${anonHubRes.status}`)

    const dbAnon = await anonDB()
    check("anonymous sees 0 deals (RLS)", dbAnon.ok, dbAnon.detail)
  } finally {
    if (cookie) {
      await fetchImpl(`${origin}/api/auth/logout`, { method: "POST", headers: sameOrigin(cookie) }).catch(() => {})
    }
  }

  return { failures, results }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  let managed
  try {
    const appURL = process.env.OBSERP_APP_URL ? assertLoopback(process.env.OBSERP_APP_URL) : (managed = await startTempObserpd()).origin
    const { failures } = await verifySeed({ appURL })
    console.log(failures === 0 ? "\n✅ ALL CHECKS PASSED" : `\n❌ ${failures} CHECK(S) FAILED`)
    process.exitCode = failures === 0 ? 0 : 1
  } finally {
    await managed?.stop()
  }
}
