#!/usr/bin/env node
// Demo seed loader: runs every part in parts/ against one workspace, org (branches and people) first, then the
// rest in dependency order. Safe to run twice: parts key rows by natural or stable ids and never duplicate.
// See README.md for the part contract.
//
//        [--only <part> | --skip <part,...>] --data <OBSERP_DATA> [--psql <bin>]
//
// The workspace must already hold the hospital pack's accounts (scripts/seed/hospital-demo, which also creates a
// fresh fixture workspace with --signup); their secrets are read from <data>.hospital-demo-accounts.json, and only
// when a selected part needs them (org, planner and data-factory do).
// Prints one JSON line: rows per part after the load.
import { existsSync, readFileSync } from "node:fs"
import { parseArgs } from "node:util"
import { guardPort, psqlRunner, readPack } from "../hospital-demo/lib.mjs"
import { findPeople, loadParts, makeContext } from "./lib.mjs"

const { values: flags } = parseArgs({ options: {
  origin: { type: "string" }, "pg-port": { type: "string" }, "org-slug": { type: "string" }, only: { type: "string" }, skip: { type: "string" },
  data: { type: "string" },
  psql: { type: "string", default: "/Applications/obserp.app/Contents/Resources/bundle/postgres/bin/psql" },
} })
if (!flags.data || !flags.origin || !flags["pg-port"] || !flags["org-slug"]) {
  console.error("usage: load.mjs --origin <url> --pg-port <port> --org-slug <slug> [--only <part> | --skip <part,...>] --data <OBSERP_DATA>")
  process.exit(2)
}
const origin = new URL(flags.origin).origin
if (new URL(origin).hostname !== "127.0.0.1" || !new URL(origin).port) throw new Error("isolated loopback fixture required")
guardPort(new URL(origin).port, "origin")
guardPort(flags["pg-port"], "database")
const accountsFile = flags.data + ".hospital-demo-accounts.json"
const readAccounts = () => {
  if (!existsSync(accountsFile)) throw new Error(`no hospital pack accounts at ${accountsFile}: load scripts/seed/hospital-demo first`)
  const text = readFileSync(accountsFile, "utf8")
  // A SyntaxError quotes the start of its input, so it would print the secrets: throw a fixed message, no cause.
  try { return JSON.parse(text) } catch { throw new Error("hospital pack accounts file is not valid JSON") }
}
const run = psqlRunner({ psql: flags.psql, port: flags["pg-port"], password: readFileSync(flags.data + ".secrets/admin.password", "utf8").trim() })
const orgId = JSON.parse((await run(`select to_json(id) from public.organizations where slug = '${flags["org-slug"].replace(/'/g, "''")}'`)) || "null")
if (!orgId) throw new Error("no workspace with slug " + flags["org-slug"])

const { org } = readPack()
const branches = JSON.parse(await run(`select coalesce(json_agg(json_build_object('code', branch_code, 'name', name) order by branch_code), '[]')
  from public.org_branches where org_id = '${orgId}' and active`))
const ctx = makeContext({ run, origin, orgSlug: flags["org-slug"], orgId, branches, org, readAccounts, dataDir: flags.data })

let parts = await loadParts()
if (flags.only) {
  parts = parts.filter((p) => p.name === flags.only)
  if (!parts.length) throw new Error(`no part named ${flags.only}`)
}
if (flags.skip) {
  const skip = flags.skip.split(",").map((s) => s.trim())
  for (const name of skip) if (!parts.some((p) => p.name === name)) throw new Error(`no part named ${name}`)
  parts = parts.filter((p) => !skip.includes(p.name))
}
const rows = {}
for (const part of parts) {
  ctx.people = await findPeople(ctx)
  ctx.log = (...a) => console.error(`[demo-all:${part.name}]`, ...a)
  const started = Date.now()
  rows[part.name] = (await part.seed(ctx)) ?? {}
  ctx.log(`done in ${((Date.now() - started) / 1000).toFixed(1)} s`, JSON.stringify(rows[part.name]))
}
console.log(JSON.stringify({ org_id: orgId, rows }))
