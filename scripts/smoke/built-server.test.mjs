import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { existsSync, mkdtempSync, readdirSync, readFileSync, rmSync } from "node:fs"
import http from "node:http"
import { tmpdir } from "node:os"
import { join, resolve } from "node:path"
import { test } from "node:test"
import { waitForReady } from "./wait-for-ready.mjs"

const repoRoot = resolve(import.meta.dirname, "../..")
const uidistDir = join(repoRoot, "obserp", "internal", "kernel", "uidist")

async function startObserpd() {
  const workDir = mkdtempSync(join(tmpdir(), "obserp-smoke-"))
  const binPath = join(workDir, process.platform === "win32" ? "obserpd.exe" : "obserpd")
  const fixturePass = "smoke-fixture-pass"
  execFileSync("go", ["build", "-tags", "qafixtures", "-o", binPath, "./cmd/obserpd"], {
    cwd: join(repoRoot, "obserp"),
    env: { ...process.env, CGO_ENABLED: "0" },
    stdio: "pipe",
  })

  const child = spawn(binPath, ["-memory-fixture", "-listen", "127.0.0.1:0", "-data-dir", join(workDir, "data")], {
    stdio: ["ignore", "pipe", "pipe"],
    env: { ...process.env, OBSERPD_FIXTURE_PASSWORD: fixturePass },
  })

  const baseURL = await waitForReady(child, 15_000)

  const stop = async () => {
    if (child.exitCode === null && !child.killed) {
      child.kill("SIGTERM")
      await new Promise((done) => {
        const force = setTimeout(() => {
          child.kill("SIGKILL")
          done()
        }, 3_000)
        child.once("exit", () => {
          clearTimeout(force)
          done()
        })
      })
    }
    rmSync(workDir, { recursive: true, force: true })
  }

  return { baseURL, fixturePass, stop }
}

test("built obserpd serves health, enforces 401 before HttpOnly auth, and embeds CSP-hardened Cream Ledger SPA", async () => {
  assert.equal(existsSync(join(uidistDir, "index.html")), true, "Run pnpm --dir ui build to generate embedded uidist")
  const server = await startObserpd()
  try {
    const health = await fetch(`${server.baseURL}/api/health`, { signal: AbortSignal.timeout(5_000) })
    assert.equal(health.status, 200)
    assert.deepEqual(await health.json(), {
      ok: true,
      app: "boombignose-erp",
      kernel: "obserpd",
      surfaceMode: "full",
      erpEnabled: true,
    })

    const unauth = await fetch(`${server.baseURL}/api/v2/commercial/clients`, { signal: AbortSignal.timeout(5_000) })
    assert.equal(unauth.status, 401)

    const login = await fetch(`${server.baseURL}/api/auth/login`, {
      method: "POST",
      headers: {
        "content-type": "application/json",
        origin: server.baseURL,
        "sec-fetch-site": "same-origin",
      },
      body: JSON.stringify({ email: "owner@creamledger.local", password: server.fixturePass }),
      signal: AbortSignal.timeout(5_000),
    })
    assert.equal(login.status, 200)
    const setCookie = login.headers.get("set-cookie") ?? ""
    assert.match(setCookie, /httponly/i)
    assert.match(setCookie, /samesite=strict/i)
    const cookiePair = setCookie.split(";")[0]

    const authed = await fetch(`${server.baseURL}/api/v2/commercial/clients`, {
      headers: { cookie: cookiePair, origin: server.baseURL, "sec-fetch-site": "same-origin" },
      signal: AbortSignal.timeout(5_000),
    })
    assert.equal(authed.status, 200)

    // Node fetch() forbids setting Sec-* request headers per Fetch spec; use node:http to send browser navigation headers.
    const spa = await new Promise((resolveRes, rejectRes) => {
      const req = http.request(
        `${server.baseURL}/dashboard`,
        { method: "GET", headers: { "sec-fetch-site": "none", "sec-fetch-mode": "navigate" } },
        (res) => {
          const chunks = []
          res.on("data", (chunk) => chunks.push(chunk))
          res.on("end", () => resolveRes({ status: res.statusCode, headers: res.headers, body: Buffer.concat(chunks).toString("utf8") }))
        },
      )
      req.on("error", rejectRes)
      req.end()
    })
    assert.equal(spa.status, 200)
    const csp = spa.headers["content-security-policy"] ?? ""
    assert.match(csp, /'nonce-/)
    assert.doesNotMatch(csp, /unsafe-eval/)
    assert.doesNotMatch(spa.body, /smoke-fixture-pass/)
  } finally {
    await server.stop()
  }
})

test("embedded uidist bundles carry neither SUPABASE_JWT_SECRET nor its runtime value", () => {
  assert.equal(existsSync(join(uidistDir, "index.html")), true, "Expected embedded uidist bundle")
  const needles = ["SUPABASE_JWT_SECRET", process.env.SUPABASE_JWT_SECRET].filter((v) => v && v.length >= 8)
  const hits = readdirSync(uidistDir, { recursive: true, withFileTypes: true })
    .filter((entry) => entry.isFile() && /\.(js|mjs|css|json|html|txt|map)$/.test(entry.name))
    .flatMap((entry) => {
      const text = readFileSync(join(entry.parentPath, entry.name), "utf8")
      return needles
        .filter((needle) => text.includes(needle))
        .map((needle) => `${join(entry.parentPath, entry.name)} contains ${needle === "SUPABASE_JWT_SECRET" ? needle : "secret"}`)
    })
  assert.deepEqual(hits, [])
})

// A server that misses its READY wait is never handed back to a caller, so nobody else can stop it: the wait must.
// Each row is one way a start can go wrong (item 271: a slow start left obserpd running and held the gate 20 min).
const fakeServer = (script) => spawn(process.execPath, ["-e", script], { stdio: ["ignore", "pipe", "pipe"] })
const gone = (child) =>
  child.pid === undefined || child.exitCode !== null || child.signalCode !== null
    ? Promise.resolve(true)
    : new Promise((done) => {
        const t = setTimeout(() => done(false), 2_000)
        child.once("exit", () => {
          clearTimeout(t)
          done(true)
        })
      })
for (const row of [
  { name: "never prints READY", start: () => fakeServer("setInterval(() => {}, 1000)"), error: /Timed out/ },
  {
    name: "prints READY only after the wait",
    start: () => fakeServer("setTimeout(() => console.log('READY http://127.0.0.1:9'), 1500); setInterval(() => {}, 1000)"),
    error: /Timed out/,
  },
  {
    name: "says why on stderr, then hangs",
    start: () => fakeServer("console.error('opening store'); setInterval(() => {}, 1000)"),
    error: /opening store/,
  },
  { name: "exits early", start: () => fakeServer("console.error('bad flag'); process.exit(3)"), error: /exited early \(3\).*bad flag/s },
  { name: "is missing its binary", start: () => spawn("/nonexistent/obserpd", [], { stdio: ["ignore", "pipe", "pipe"] }), error: /ENOENT/ },
]) {
  test(`a server that ${row.name} is stopped by the READY wait`, async () => {
    const child = row.start()
    try {
      await assert.rejects(waitForReady(child, 300), row.error)
      assert.equal(await gone(child), true, "the server is still running")
    } finally {
      child.kill("SIGKILL")
    }
  })
}

test("a server that prints READY in time is handed back running (must still pass)", async () => {
  const child = fakeServer("console.log('READY http://127.0.0.1:9'); setInterval(() => {}, 1000)")
  try {
    assert.equal(await waitForReady(child, 5_000), "http://127.0.0.1:9")
    assert.equal(child.exitCode, null)
  } finally {
    child.kill("SIGKILL")
  }
})
