#!/usr/bin/env node
// Summarises click-timing JSONL runs as Markdown.
//
//   node scripts/perf/summarize.mjs .scratch/perf/normal.jsonl .scratch/perf/quiet.jsonl
//
// One row per click plus an overall row. With several files the labels sit side by side in each
// cell ("normal / quiet"). Percentiles use the nearest-rank method: with the default 5 measured
// rounds a click's p95 is its slowest round, and the overall row pools every sample.
import { readFileSync } from "node:fs"
import { basename } from "node:path"
import { pathToFileURL } from "node:url"

/** Nearest-rank percentile of a list of numbers; null when there is nothing to rank. */
export function percentile(values, p) {
  const sorted = values.filter(value => Number.isFinite(value)).sort((a, b) => a - b)
  if (!sorted.length) return null
  const rank = Math.max(1, Math.ceil((p / 100) * sorted.length))
  return sorted[rank - 1]
}

export const median = values => percentile(values, 50)

const sum = (record, groups, field) => groups.reduce((total, group) => total + (record.calls?.[group]?.[field] ?? 0), 0)

/** Reduces one label's samples for one click to the numbers the table shows. */
export function summarizeClick(records) {
  const column = pick => records.map(pick).filter(value => value !== null && value !== undefined)
  return {
    n: records.length,
    timedOut: records.filter(record => record.timedOut).length,
    noChange: records.filter(record => record.feedbackMs === null).length,
    feedbackP50: median(column(record => record.feedbackMs)),
    feedbackP95: percentile(column(record => record.feedbackMs), 95),
    settledP50: median(column(record => record.settledMs)),
    settledP95: percentile(column(record => record.settledMs), 95),
    serverP50: median(column(record => record.serverMs)),
    authCalls: median(column(record => sum(record, ["auth"], "n"))),
    authMs: median(column(record => sum(record, ["auth"], "ms"))),
    dataCalls: median(column(record => sum(record, ["rest", "rpc"], "n"))),
    dataMs: median(column(record => sum(record, ["rest", "rpc"], "ms"))),
    sqlMs: median(column(record => record.sqlMs)),
  }
}

const whole = value => (value === null || value === undefined ? "–" : String(Math.round(value)))
const tenth = value => (value === null || value === undefined ? "–" : String(Math.round(value * 10) / 10))

const columns = [
  ["Feedback p50", summary => whole(summary.feedbackP50)],
  ["Feedback p95", summary => whole(summary.feedbackP95)],
  ["Settled p50", summary => whole(summary.settledP50)],
  ["Settled p95", summary => whole(summary.settledP95)],
  ["Server p50", summary => whole(summary.serverP50)],
  ["Auth calls", summary => tenth(summary.authCalls)],
  ["Auth ms", summary => whole(summary.authMs)],
  ["REST+RPC calls", summary => tenth(summary.dataCalls)],
  ["REST+RPC ms", summary => whole(summary.dataMs)],
  ["SQL ms", summary => tenth(summary.sqlMs)],
]

/** Builds the Markdown report for an ordered list of { label, records }. */
export function render(runs) {
  const labels = runs.map(run => run.label)
  const names = []
  for (const run of runs) for (const record of run.records) if (!names.includes(record.name)) names.push(record.name)
  const rows = names.map(name => [name, runs.map(run => summarizeClick(run.records.filter(record => record.name === name)))])
  rows.push(["**All clicks**", runs.map(run => summarizeClick(run.records))])
  const cell = (summaries, format) => summaries.map(format).join(" / ")
  const lines = []
  lines.push(`Cells read \`${labels.join(" / ")}\`. Times are milliseconds. Feedback and settled are browser DOM times from the click; server, Auth, REST+RPC and SQL are medians per click.`)
  lines.push("")
  lines.push(`| Click | ${columns.map(([title]) => title).join(" | ")} | Rounds | Timed out | No DOM change |`)
  lines.push(`|---|${columns.map(() => "---:").join("|")}|---:|---:|---:|`)
  for (const [name, summaries] of rows) {
    lines.push(`| ${name} | ${columns.map(([, format]) => cell(summaries, format)).join(" | ")} | ${cell(summaries, summary => summary.n)} | ${cell(summaries, summary => summary.timedOut)} | ${cell(summaries, summary => summary.noChange)} |`)
  }
  lines.push("")
  for (const run of runs) {
    const loads = run.records.map(record => record.load1).filter(Number.isFinite)
    const mean = loads.length ? loads.reduce((total, load) => total + load, 0) / loads.length : null
    lines.push(`- \`${run.label}\`: ${run.records.length} samples, 1-minute load average while running: mean ${tenth(mean)}, min ${tenth(percentile(loads, 0))}, max ${tenth(Math.max(...loads))}.`)
  }
  return lines.join("\n")
}

export function readRun(path) {
  const records = readFileSync(path, "utf8").split("\n").filter(Boolean).map(line => JSON.parse(line))
  return { label: records[0]?.label ?? basename(path, ".jsonl"), records }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const files = process.argv.slice(2)
  if (!files.length) {
    console.error("usage: node scripts/perf/summarize.mjs <label>.jsonl [<label>.jsonl ...]")
    process.exit(2)
  }
  console.log(render(files.map(readRun)))
}
