// The sales part writes each customer, deal and quote once: a second run over what it made posts and updates nothing.
import assert from "node:assert/strict"
import test from "node:test"
import { bind } from "./lib.mjs"
import { DEALS, QUOTES, seed } from "./parts/sales.mjs"

test("sales seed fills clients, deals and quotes once", async () => {
  const have = { name: [], title: [], quoted: [] }
  const writes = []
  const ctx = {
    orgId: "a0000000-0000-0000-0000-000000000001",
    people: { kbadmin: "b0000000-0000-0000-0000-000000000001" },
    claims: () => "",
    json: async (text, params) => {
      bind(text, params)
      if (text.includes("json_build_object")) return { deals: have.title.length }
      if (text.includes("c.name")) return have.quoted
      return text.includes("public.clients") ? have.name : have.title
    },
    sql: async (text, params) => { writes.push(bind(text, params)) },
    api: async (_method, path, body) => {
      writes.push(path)
      assert.notEqual(body.stage, "lost", "the deal route cannot take a lost reason")
      if (path.endsWith("/clients")) have.name.push(body.name)
      else if (path.endsWith("/deals")) have.title.push(body.title)
      else have.quoted.push(body.client_name)
    },
  }
  await seed(ctx)
  assert.equal(have.title.length, DEALS.length)
  assert.equal(have.quoted.length, QUOTES.length)
  assert.ok(writes.some((w) => w.includes("lost_reason_id")))
  writes.length = 0
  await seed(ctx)
  assert.deepEqual(writes, [])
})
