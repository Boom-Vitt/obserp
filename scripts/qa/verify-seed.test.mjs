import assert from "node:assert/strict"
import { createServer } from "node:http"
import test from "node:test"
import { verifySeed } from "../verify-seed.mjs"

async function withMockObserpd(handler, work) {
  const server = createServer(handler)
  const port = await new Promise((done) => server.listen(0, "127.0.0.1", () => done(server.address().port)))
  try {
    return await work(`http://127.0.0.1:${port}`)
  } finally {
    await new Promise((done) => server.close(done))
  }
}

test("verifySeed fails when native login rejects the demo account", async () => {
  await withMockObserpd((req, res) => {
    res.writeHead(req.url === "/api/auth/login" ? 403 : 401, { "content-type": "application/json" })
    res.end(JSON.stringify({ error: req.url === "/api/auth/login" ? "account_banned" : "authentication_required" }))
  }, async (appURL) => {
    const { failures, results } = await verifySeed({ appURL, anonDB: () => ({ ok: true, detail: "0 rows" }), log: () => {} })
    assert.ok(failures > 0)
    assert.equal(results.find((r) => r.name === "demo login")?.ok, false)
    assert.equal(results.find((r) => r.name === "deals visible to member (>0)")?.ok, false)
  })
})

test("verifySeed passes only when native login, authenticated API reads, and anonymous blocks all hold", async () => {
  const seen = []
  await withMockObserpd((req, res) => {
    seen.push(`${req.method} ${req.url}`)
    const authed = req.headers.cookie === "obserp_session=valid"
    if (req.url === "/api/auth/login" && req.method === "POST") {
      res.writeHead(200, { "content-type": "application/json", "set-cookie": "obserp_session=valid; HttpOnly" })
      return res.end(JSON.stringify({ authenticated: true, needs_mfa: false, email: "demo@boombignose.org" }))
    }
    if (req.url === "/api/auth/logout" && req.method === "POST") {
      res.writeHead(200, { "content-type": "application/json" })
      return res.end(JSON.stringify({ ok: true }))
    }
    if (!authed) {
      res.writeHead(401, { "content-type": "application/json" })
      return res.end(JSON.stringify({ error: "authentication_required" }))
    }
    res.writeHead(200, { "content-type": "application/json" })
    if (req.url === "/api/auth/session") return res.end(JSON.stringify({ authenticated: true, email: "demo@boombignose.org", org_id: "org-1" }))
    if (req.url === "/api/v2/commercial/deals") return res.end(JSON.stringify({ items: [{ id: "d1" }] }))
    if (req.url === "/api/v2/commercial/clients") return res.end(JSON.stringify({ items: [{ id: "c1" }] }))
    if (req.url === "/api/v2/finance/overview") return res.end(JSON.stringify({ settings: [{ cash_balance_satang: 85000000 }] }))
    if (req.url === "/api/v2/finance/invoices") return res.end(JSON.stringify({ items: [{ id: "i1" }] }))
    if (req.url === "/api/v2/erp/hub-summary") return res.end(JSON.stringify({ as_of: "2026-12-14T00:00:00Z", modules: { finance: { invoices: 1 } } }))
    res.end("{}")
  }, async (appURL) => {
    const { failures } = await verifySeed({ appURL, anonDB: () => ({ ok: true, detail: "0 rows" }), log: () => {} })
    assert.equal(failures, 0)
    assert.ok(seen.includes("POST /api/auth/login"))
    assert.ok(seen.includes("POST /api/auth/logout"))
  })
})

test("verifySeed fails when anonymous HTTP reads leak data and refuses non-loopback URLs", async () => {
  await assert.rejects(verifySeed({ appURL: "https://example.invalid", log: () => {} }), /non-loopback/)
  await withMockObserpd((req, res) => {
    if (req.url === "/api/auth/login") {
      res.writeHead(200, { "content-type": "application/json", "set-cookie": "obserp_session=valid; HttpOnly" })
      return res.end(JSON.stringify({ authenticated: true, needs_mfa: false, email: "demo@boombignose.org" }))
    }
    if (req.url === "/api/v2/erp/hub-summary") {
      if (!req.headers.cookie) {
        res.writeHead(401, { "content-type": "application/json" })
        return res.end(JSON.stringify({ error: "authentication_required" }))
      }
      res.writeHead(200, { "content-type": "application/json" })
      return res.end(JSON.stringify({ as_of: "2026-12-14T00:00:00Z", modules: { finance: { invoices: 1 } } }))
    }
    res.writeHead(200, { "content-type": "application/json" })
    if (req.url === "/api/auth/session") return res.end(JSON.stringify({ authenticated: true, email: "demo@boombignose.org", org_id: "org-1" }))
    if (req.url === "/api/v2/finance/overview") return res.end(JSON.stringify({ settings: [{ cash_balance_satang: 0 }] }))
    return res.end(JSON.stringify({ items: [{ id: "leaked" }] }))
  }, async (appURL) => {
    const { failures, results } = await verifySeed({ appURL, anonDB: () => ({ ok: true, detail: "0 rows" }), log: () => {} })
    assert.equal(failures, 1)
    assert.equal(results.find((r) => r.name === "anonymous blocked over HTTP (401)")?.ok, false)
  })
})

test("verifySeed reports session failure details when login succeeds but /api/auth/session rejects", async () => {
  await withMockObserpd((req, res) => {
    if (req.url === "/api/auth/login") {
      res.writeHead(200, { "content-type": "application/json", "set-cookie": ["other=1; Path=/", "obserp_session=valid; HttpOnly"] })
      return res.end(JSON.stringify({ authenticated: true, needs_mfa: false, email: "demo@boombignose.org" }))
    }
    if (req.url === "/api/auth/session") {
      res.writeHead(401, { "content-type": "application/json" })
      return res.end(JSON.stringify({ authenticated: false, error: "enrollment_required" }))
    }
    res.writeHead(401, { "content-type": "application/json" })
    res.end(JSON.stringify({ error: "authentication_required" }))
  }, async (appURL) => {
    const { failures, results } = await verifySeed({ appURL, anonDB: () => ({ ok: true, detail: "0 rows" }), log: () => {} })
    assert.ok(failures > 0)
    const login = results.find((r) => r.name === "demo login")
    assert.equal(login?.ok, false)
    assert.match(login?.extra ?? "", /401.*enrollment_required/)
  })
})
