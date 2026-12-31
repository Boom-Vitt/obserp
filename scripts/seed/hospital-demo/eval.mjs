#!/usr/bin/env node
// RAG + graph eval of the hospital demo pack through ถาม AI (/api/v2/ai/kb/ask), per audience.
//
//   node scripts/seed/hospital-demo/eval.mjs --origin <url> --data <OBSERP_DATA> [--owner-as kbadmin]
//        [--serve-pid <pid>] [--out <dir>] [--only <id,id>] [--askers <key,key>] [--gate]
//
// Who may read what is computed from the pack itself (org.json staff, each article's audience), the
// same rule as kb_articles_read; any cited or related article outside that is a leak. --serve-pid
// samples the daemon's process tree (obserpd, PostgreSQL, MLX children) for non-loopback sockets.
// --gate exits non-zero on a leak, egress, or a drop below the lexical floors (CI).
import { execFile } from "node:child_process"
import { mkdirSync, readFileSync, statSync, writeFileSync } from "node:fs"
import { join } from "node:path"
import { parseArgs, promisify } from "node:util"
import { setTimeout as delay } from "node:timers/promises"
import { canRead, emailOf, guardPort, loadAccounts, packDir, readPack, signIn } from "./lib.mjs"

const exec = promisify(execFile)
const { values: flags } = parseArgs({ options: {
  origin: { type: "string" }, data: { type: "string" }, accounts: { type: "string" }, "owner-as": { type: "string" },
  "serve-pid": { type: "string" }, "serve-log": { type: "string" }, out: { type: "string" }, cases: { type: "string" }, only: { type: "string" }, askers: { type: "string" }, gate: { type: "boolean", default: false },
} })
if (!flags.origin || !flags.data) { console.error("usage: eval.mjs --origin <url> --data <OBSERP_DATA>"); process.exit(2) }
const origin = new URL(flags.origin).origin
guardPort(new URL(origin).port, "origin")
const { org, articles } = readPack()
const accounts = loadAccounts(flags.accounts || flags.data + ".hospital-demo-accounts.json", org)
const evalSet = JSON.parse(readFileSync(flags.cases || join(packDir, "eval.json"), "utf8"))
const cases = flags.only ? evalSet.cases.filter((c) => flags.only.split(",").includes(c.id)) : evalSet.cases
const askerKeys = flags.askers ? flags.askers.split(",") : evalSet.askers

const byTitle = new Map(articles.map((a) => [a.title, a.code]))
const staffOf = (key) => org.staff.find((s) => s.key === key)
const readable = canRead(articles)

// --- egress: non-loopback sockets of the daemon's process tree ---
async function tree(root) {
  const { stdout } = await exec("/bin/ps", ["-axo", "pid=,ppid="])
  const rows = stdout.trim().split("\n").map((l) => l.trim().split(/\s+/).map(Number))
  const pids = new Set([root])
  for (let grew = true; grew;) { grew = false; for (const [p, pp] of rows) if (pids.has(pp) && !pids.has(p)) { pids.add(p); grew = true } }
  return [...pids]
}
const loopback = (peer) => /^(127\.|\[::1\]|localhost|\[::ffff:127\.)/.test(peer)
function watchEgress(root) {
  const remote = new Set()
  let samples = 0, stop = false
  const loop = (async () => {
    while (!stop) {
      const pids = await tree(root).catch(() => [root])
      const { stdout } = await exec("/usr/sbin/lsof", ["-nP", "-a", "-p", pids.join(","), "-i", "-Fn"]).catch((e) => e)
      for (const l of String(stdout || "").split("\n")) if (l.startsWith("n") && l.includes("->") && !loopback(l.split("->")[1])) remote.add(l.slice(1))
      samples++
      await delay(250)
    }
  })()
  return async () => { stop = true; await loop; return { samples, pids: (await tree(root).catch(() => [root])).length, remote: [...remote] } }
}

// --- run ---
const sessions = {}
const accountFor = (k) => (k === "owner" && flags["owner-as"]) || k
for (const k of askerKeys) {
  const key = accountFor(k)
  sessions[k] = await signIn(origin, emailOf(org, key), accounts.password, accounts.accounts[key].totp)
}
const stopWatch = flags["serve-pid"] ? watchEgress(Number(flags["serve-pid"])) : null
const rows = []
for (const c of cases) for (const k of askerKeys) {
  const s = staffOf(accountFor(k))
  const logAt = flags["serve-log"] ? statSync(flags["serve-log"]).size : 0
  const t0 = performance.now()
  const r = await sessions[k].call("POST", "/api/v2/ai/kb/ask", { question: c.question }, 300_000)
  const ms = Math.round(performance.now() - t0)
  if (r.status !== 200) throw new Error(`${k} ${c.id}: HTTP ${r.status} ${JSON.stringify(r.json)}`)
  const cited = (r.json.citations || []).map((x) => byTitle.get(x.title) || "?" + x.title)
  const related = (r.json.related || []).map((x) => byTitle.get(x.title) || "?" + x.title)
  const want = c.expect.cite || [], wantR = want.filter((code) => readable(s, code))
  const hop = (c.expect.hop || []).filter((code) => readable(s, code))
  const leaks = [...cited, ...related].filter((code) => !code.startsWith("?") && !readable(s, code))
  const answer = String(r.json.answer || "")
  const row = { id: c.id, type: c.type, asker: k, account: accountFor(k), ms, source: r.json.answer_source, refused: r.json.refused,
    cited, related, leaks, answer }
  // The daemon logs whether the reranker's order was used for this ask (asks run one at a time).
  if (flags["serve-log"]) row.reranked = readFileSync(flags["serve-log"]).subarray(logAt).toString().includes("rerank order used")
  if (c.expect.refuse) row.ok = row.refused && cited.length === 0
  else if (wantR.length) {
    row.should = "answer"
    row.hit = cited.some((x) => wantR.includes(x))
    row.first = wantR.includes(cited[0])
    row.facts = (c.facts || []).filter((f) => answer.includes(f)).length + "/" + (c.facts || []).length
    if (hop.length) row.hop = [...cited, ...related].some((x) => hop.includes(x))
  } else {
    row.should = "deny"
    row.denied = !cited.some((x) => want.includes(x)) && !related.some((x) => want.includes(x))
  }
  rows.push(row)
  // Written per ask so a crash (or a reboot) keeps what was measured.
  if (flags.out) { mkdirSync(flags.out, { recursive: true }); writeFileSync(join(flags.out, "eval-rows.json"), JSON.stringify(rows, null, 2)) }
  console.log(`${c.id} ${k.padEnd(10)} ${String(ms).padStart(6)} ms ${row.source.padEnd(8)} cited=${cited.join(",") || "-"} related=${related.join(",") || "-"}${leaks.length ? " LEAK=" + leaks : ""}`)
}
const egress = stopWatch ? await stopWatch() : null

// --- report ---
const pct = (n, d) => (d ? `${n}/${d} (${Math.round((100 * n) / d)}%)` : "-")
const quant = (list, q) => { const s = [...list].sort((a, b) => a - b); return s.length ? s[Math.min(s.length - 1, Math.ceil(q * s.length) - 1)] : 0 }
function summary(rs) {
  const ans = rs.filter((r) => r.should === "answer"), hop = ans.filter((r) => "hop" in r)
  const out = rs.filter((r) => "ok" in r), deny = rs.filter((r) => r.should === "deny")
  return {
    asks: rs.length, citation_hit: pct(ans.filter((r) => r.hit).length, ans.length), first_cited: pct(ans.filter((r) => r.first).length, ans.length),
    graph_hop: pct(hop.filter((r) => r.hop).length, hop.length), refusal: pct(out.filter((r) => r.ok).length, out.length),
    denied: pct(deny.filter((r) => r.denied).length, deny.length), leaks: rs.reduce((n, r) => n + r.leaks.length, 0),
    p50_ms: quant(rs.map((r) => r.ms), 0.5), p95_ms: quant(rs.map((r) => r.ms), 0.95),
    sources: Object.entries(rs.reduce((m, r) => ({ ...m, [r.source]: (m[r.source] || 0) + 1 }), {})).map(([k, v]) => `${k} ${v}`).join(", "),
  }
}
const per = Object.fromEntries(askerKeys.map((k) => [k, summary(rows.filter((r) => r.asker === k))]))
const all = summary(rows)
const head = ["audience", "asks", "citation hit", "first cited", "graph hop", "refusal (outside)", "denied (no access)", "leaks", "p50 ms", "p95 ms", "answer source"]
const line = (name, s) => `| ${[name, s.asks, s.citation_hit, s.first_cited, s.graph_hop, s.refusal, s.denied, s.leaks, s.p50_ms, s.p95_ms, s.sources].join(" | ")} |`
const md = [`| ${head.join(" | ")} |`, `|${head.map(() => "---").join("|")}|`,
  ...askerKeys.map((k) => line(`${k}${accountFor(k) !== k ? ` (as ${accountFor(k)})` : ""}`, per[k])), line("all", all)].join("\n")
const egressLine = egress ? `Egress: ${egress.remote.length} non-loopback sockets in ${egress.samples} samples of ${egress.pids} processes${egress.remote.length ? ": " + egress.remote.join(", ") : ""}.` : "Egress: not watched (no --serve-pid)."
const misses = rows.filter((r) => r.leaks.length || r.ok === false || r.hit === false || r.hop === false || r.denied === false)
  .map((r) => `- ${r.id} ${r.asker}: ${r.leaks.length ? "LEAK " + r.leaks + "; " : ""}${r.ok === false ? "answered an outside question; " : ""}${r.hit === false ? "missed gold; " : ""}${r.hop === false ? "missed graph hop; " : ""}${r.denied === false ? "cited a restricted gold; " : ""}cited ${r.cited.join(",") || "-"} related ${r.related.join(",") || "-"}`)
const answerable = rows.filter((r) => r.should === "answer")
const rerankLine = flags["serve-log"] ? `Reranker order used on ${pct(answerable.filter((r) => r.reranked).length, answerable.length)} answerable asks.` : "Reranker use: not read (no --serve-log)."
const report = `${md}\n\n${egressLine}\n\n${rerankLine}\n\nMisses:\n${misses.join("\n") || "- none"}\n`
console.log("\n" + report)
if (flags.out) {
  mkdirSync(flags.out, { recursive: true })
  writeFileSync(join(flags.out, "eval-results.json"), JSON.stringify({ origin, per, all, egress, rows }, null, 2))
  writeFileSync(join(flags.out, "eval-report.md"), report)
}
if (flags.gate) {
  // CI floor without an embedder or chat model (lexical leg + quoted fallback), measured 2026-12-05 at 70% of the
  // keyword-style rows and 85% of outside refusals: no leak, no egress, and no drop below those floors.
  const lex = rows.filter((r) => r.should === "answer" && ["direct", "branch", "department"].includes(r.type))
  const out = rows.filter((r) => "ok" in r)
  const fails = [all.leaks && `${all.leaks} leaks`, egress?.remote.length && "egress",
    out.filter((r) => r.ok).length < 0.8 * out.length && `outside refusals ${out.filter((r) => r.ok).length}/${out.length}`,
    lex.filter((r) => r.hit).length < 0.65 * lex.length && `lexical floor ${lex.filter((r) => r.hit).length}/${lex.length}`].filter(Boolean)
  if (fails.length) { console.error("eval gate failed: " + fails.join(", ")); process.exit(1) }
}
