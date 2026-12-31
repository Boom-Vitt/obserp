/**
 * Wait for a spawned server to print "READY <url>". On a timeout, an early exit or a failed spawn the server is
 * killed before the promise rejects: the caller never got a stop handle, so nobody else could stop it, and its open
 * pipes kept `node --test` running (item 271: a slow start held the local gate for 20 minutes).
 * @param {import("node:child_process").ChildProcess} child
 * @param {number} timeoutMs
 * @returns {Promise<string>}
 */
export function waitForReady(child, timeoutMs) {
  return new Promise((resolveURL, rejectURL) => {
    let log = ""
    const fail = (why) => {
      clearTimeout(timer)
      child.kill("SIGKILL")
      rejectURL(new Error(`${why}: ${log.slice(-2000)}`))
    }
    const timer = setTimeout(() => fail(`Timed out after ${timeoutMs} ms waiting for obserpd READY`), timeoutMs)
    child.stdout?.on("data", (chunk) => {
      log += chunk.toString("utf8")
      const match = /^READY\s+(http:\/\/\S+)/m.exec(log)
      if (match) {
        clearTimeout(timer)
        resolveURL(match[1])
      }
    })
    child.stderr?.on("data", (chunk) => {
      log += chunk.toString("utf8")
    })
    child.once("exit", (code) => fail(`obserpd exited early (${code})`))
    child.once("error", (err) => fail(`obserpd failed to start (${err.message})`))
  })
}
