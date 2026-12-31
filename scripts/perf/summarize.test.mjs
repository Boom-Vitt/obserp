// Run with: node --test scripts/perf/summarize.test.mjs
import assert from "node:assert/strict"
import { test } from "node:test"
import { median, percentile, render, summarizeClick } from "./summarize.mjs"

test("percentile uses the nearest rank", () => {
  const values = [15, 20, 35, 40, 50]
  assert.equal(percentile(values, 50), 35)
  assert.equal(percentile(values, 95), 50)
  assert.equal(percentile(values, 0), 15)
  assert.equal(percentile(values, 100), 50)
  assert.equal(percentile([7], 95), 7)
  assert.equal(percentile(Array.from({ length: 100 }, (_, i) => i + 1), 95), 95)
})

test("percentile ignores unsorted input order, nulls and NaN, and does not mutate its input", () => {
  const values = [50, null, 10, Number.NaN, 30, undefined]
  assert.equal(median(values), 30)
  assert.deepEqual(values, [50, null, 10, Number.NaN, 30, undefined])
  assert.equal(percentile([], 95), null)
  assert.equal(percentile([null, undefined], 50), null)
})

const record = (name, extra) => ({ label: "a", name, load1: 2, feedbackMs: 40, settledMs: 90, serverMs: 60, sqlMs: 5, timedOut: false, calls: { auth: { n: 2, ms: 30 }, rest: { n: 3, ms: 20 }, rpc: { n: 1, ms: 4 } }, ...extra })

test("summarizeClick takes medians, sums REST and RPC, and counts clicks with no DOM change", () => {
  const summary = summarizeClick([
    record("x", { feedbackMs: 10, settledMs: 100 }),
    record("x", { feedbackMs: 20, settledMs: 200, timedOut: true }),
    record("x", { feedbackMs: null, settledMs: null }),
  ])
  assert.equal(summary.n, 3)
  assert.equal(summary.feedbackP50, 10)
  assert.equal(summary.feedbackP95, 20)
  assert.equal(summary.settledP95, 200)
  assert.equal(summary.timedOut, 1)
  assert.equal(summary.noChange, 1)
  assert.equal(summary.authCalls, 2)
  assert.equal(summary.dataCalls, 4)
  assert.equal(summary.dataMs, 24)
})

test("render puts labels side by side and ends the table with an all-clicks row", () => {
  const markdown = render([
    { label: "normal", records: [record("open /a", { feedbackMs: 80 }), record("open /b", { feedbackMs: 120 })] },
    { label: "quiet", records: [record("open /a", { feedbackMs: 60 }), record("open /b", { feedbackMs: 90 })] },
  ])
  assert.match(markdown, /Cells read `normal \/ quiet`/)
  assert.match(markdown, /\| open \/a \| 80 \/ 60 \|/)
  assert.match(markdown, /\| \*\*All clicks\*\* \| 80 \/ 60 \| 120 \/ 90 \|/)
})
