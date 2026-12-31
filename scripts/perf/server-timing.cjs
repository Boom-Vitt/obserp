// Node preloads (--require) must use CommonJS.
// Opt-in server timing for the performance harness. Load it with
// NODE_OPTIONS="--require ./scripts/perf/server-timing.cjs" and PERF_LOG=<file>.
// Without PERF_LOG it does nothing.
//
// For every incoming HTTP request it appends one JSON line: method, path
// (query string dropped, UUIDs replaced by :id), request kind (page, rsc,
// prefetch, action), status, duration, and each outgoing fetch the request
// made (port, path, method, start offset, time to response headers).
// No headers, cookies, bodies or query strings are recorded.
"use strict"

const log = process.env.PERF_LOG
if (log) {
  const { AsyncLocalStorage } = require("node:async_hooks")
  const fs = require("node:fs")
  const http = require("node:http")
  const { performance } = require("node:perf_hooks")

  const store = new AsyncLocalStorage()
  const fd = fs.openSync(log, "a", 0o600)
  const uuid = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/gi
  const clean = (path) => path.split("?")[0].replace(uuid, ":id")
  let sequence = 0

  const kindOf = (req) => {
    if (req.headers["next-action"]) return "action"
    if (req.headers.rsc) return req.headers["next-router-prefetch"] ? "prefetch" : "rsc"
    return req.method === "GET" ? "page" : req.method.toLowerCase()
  }

  const emit = http.Server.prototype.emit
  http.Server.prototype.emit = function (event, req, res) {
    if (event !== "request" || !req || !res) return emit.apply(this, arguments)
    const context = { start: performance.now(), calls: [] }
    const entry = { id: ++sequence, method: req.method, path: clean(req.url || ""), kind: kindOf(req) }
    res.once("finish", () => {
      const record = { ...entry, at: Date.now(), status: res.statusCode, ms: performance.now() - context.start, calls: context.calls }
      fs.writeSync(fd, JSON.stringify(record) + "\n")
    })
    return store.run(context, () => emit.apply(this, arguments))
  }

  const originalFetch = globalThis.fetch
  globalThis.fetch = async function timedFetch(input, init) {
    const context = store.getStore()
    const started = performance.now()
    try {
      return await originalFetch.call(this, input, init)
    } finally {
      if (context) {
        let url
        try {
          url = new URL(typeof input === "string" || input instanceof URL ? input : input.url)
        } catch {
          url = null
        }
        context.calls.push({
          port: url ? url.port : "",
          path: url ? clean(url.pathname) : "?",
          method: (init && init.method) || (input && typeof input === "object" && "method" in input ? input.method : "GET"),
          at: started - context.start,
          ms: performance.now() - started,
        })
      }
    }
  }
}
