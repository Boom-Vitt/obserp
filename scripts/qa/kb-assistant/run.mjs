#!/usr/bin/env node
// Item 72 KB-assistant E2E: every case on every target, `--passes` times (default 2).
// Exit 0 only when every pass is clean (all PASS); writes <out>/kb-assistant-<stamp>.{json,md}.
// Env: QA_KB_PASSWORD, QA_KB_EMPLOYEE_EMAIL, QA_KB_PRIVILEGED_EMAIL, QA_KB_DESKTOP_ORIGIN,
// QA_KB_DESKTOP_RESTART, QA_KB_IOS_UDID, QA_KB_DEVTOOLS_PORT, NODE_EXTRA_CA_CERTS for a TLS :3199,
// QA_KB_LINK_ORIGIN (required for phones: the org server they link to, https://<mac>.ts.net:<port>),
// QA_KB_ORG_ORIGIN (that org server on loopback, default http://127.0.0.1:3198; authors, approvers and
// the auditor sign in there), QA_KB_MLX_LOG (the org daemon's log, which carries the MLX request lines).
import { mkdirSync, readFileSync, writeFileSync } from "node:fs"
import { homedir } from "node:os"
import { join } from "node:path"
import { parseArgs } from "node:util"
import { Blocked, caseKeys, runKbSuite } from "./suite.mjs"
import { receipt } from "./cases.mjs"
import { mlxLogCounter, orgPersonas, targets } from "./targets.mjs"

const { values: flags } = parseArgs({ options: {
  targets: { type: "string", default: "desktop,ios,android" },
  passes: { type: "string", default: "2" },
  out: { type: "string", default: join(homedir(), ".obserp/reports") },
} })

export async function runKbAssistant(names, passes) {
  const columns = []
  for (let pass = 1; pass <= passes; pass++) for (const name of names) {
    let t, rows
    try {
      t = await targets[name]()
      const tag = name[0].toUpperCase() + pass + Date.now().toString(36).toUpperCase().slice(-4)
      rows = await runKbSuite({ ...t, tag, org: await orgPersonas().catch(() => undefined),
        receiptB64: readFileSync(new URL("../../../" + receipt.path, import.meta.url)).toString("base64"),
        mlxCalls: mlxLogCounter(process.env.QA_KB_MLX_LOG) })
    } catch (err) {
      const status = err instanceof Blocked ? "BLOCKED" : "FAIL"
      rows = caseKeys.map((key) => ({ case: key, status, detail: "target setup: " + err.message }))
    } finally { await t?.close() }
    columns.push({ target: name, pass, rows })
    console.log(`${name} pass ${pass}: ${rows.filter((r) => r.status === "PASS").length}/${rows.length} PASS`)
  }
  return columns
}

// One cell per case: status, latency, and peak RSS of the org daemon + MLX (and the app, when read).
export function cell(r) {
  if (!r) return "-"
  const ram = [r.host_mb && `${(r.host_mb / 1024).toFixed(1)} GB`, r.app_mb && `app ${r.app_mb} MB`].filter(Boolean).join(", ")
  return [r.status, r.ms !== undefined && `${(r.ms / 1000).toFixed(1)} s`, ram].filter(Boolean).join(" · ")
}
export function table(columns) {
  const head = ["case", ...columns.map((c) => `${c.target} #${c.pass}`)]
  const lines = [head, head.map(() => "---"), ...caseKeys.map((key) =>
    [key, ...columns.map((c) => cell(c.rows.find((r) => r.case === key)))])]
  return lines.map((l) => "| " + l.join(" | ") + " |").join("\n")
}

if (import.meta.url === `file://${process.argv[1]}`) {
  const names = flags.targets.split(",")
  for (const n of names) if (!targets[n]) throw new Error("unknown target " + n)
  const columns = await runKbAssistant(names, Number(flags.passes))
  const stamp = new Date().toISOString().replace(/[:.]/g, "-")
  mkdirSync(flags.out, { recursive: true })
  const failures = columns.flatMap((c) => c.rows[0]?.detail.startsWith("target setup:")
    ? [`- ${c.target} #${c.pass} all cases: ${c.rows[0].status} ${c.rows[0].detail}`]
    : c.rows.filter((r) => r.status !== "PASS").map((r) => `- ${c.target} #${c.pass} ${r.case}: ${r.status} ${r.detail}`))
  const md = `# KB assistant E2E (item 72) ${stamp}\n\n${table(columns)}\n\n## Not passing\n${failures.join("\n") || "none"}\n`
  writeFileSync(join(flags.out, `kb-assistant-${stamp}.json`), JSON.stringify(columns, null, 2))
  writeFileSync(join(flags.out, `kb-assistant-${stamp}.md`), md)
  console.log(table(columns) + "\nreport: " + join(flags.out, `kb-assistant-${stamp}.md`))
  process.exitCode = failures.length ? 1 : 0
}
