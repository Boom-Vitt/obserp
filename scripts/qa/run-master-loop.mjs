#!/usr/bin/env node
// Run one verification sweep. Exit 1 = open findings, 2 = invalid/incomplete run.
// preflight exercises provenance, migrations, clock bursts, DOM and save/restart.
// l0-l2 runs static, unit, PG audit and auth gates. full also runs RBAC, save/restart
// and device checks. --manual-mobile requires a human at the simulator/emulator launcher.
import assert from "node:assert/strict"
import { spawn, spawnSync } from "node:child_process"
import { createHash, randomBytes, randomUUID } from "node:crypto"
import * as fs from "node:fs"
import { homedir } from "node:os"
import { basename, dirname, join, resolve } from "node:path"
import { createInterface } from "node:readline/promises"
import { fileURLToPath } from "node:url"
import { parseArgs } from "node:util"
import { setTimeout as delay } from "node:timers/promises"
import { gzipSync } from "node:zlib"
import { allocatePorts, launchEnvironment, prepareLaunchProfile } from "./isolation.mjs"

const { values: flags } = parseArgs({ options: {
  repo: { type: "string" }, ledger: { type: "string" }, mode: { type: "string", default: "preflight" },
  "skip-mobile": { type: "boolean" }, "target-url": { type: "string" },
  "target-installed": { type: "boolean" }, "manual-mobile": { type: "boolean" },
} })
const repo = resolve(flags.repo || process.env.QA_REPO || fileURLToPath(new URL("../..", import.meta.url)))
const ledger = resolve(flags.ledger || process.env.QA_LEDGER || join(homedir(), ".obserp/reports/defect-ledger.json"))
const mode = flags.mode
const forbidden = [3100, 54329, 3200, 54429]
const pgRoot = resolve(process.env.QA_PG_ROOT || "/Applications/obserp.app/Contents/Resources/bundle/postgres")
const pgBin = join(pgRoot, "bin")
const goDir = join(repo, "obserp")
const read = file => fs.readFileSync(file, "utf8").trim()
const digest = file => createHash("sha256").update(fs.readFileSync(file)).digest("hex")
const runID = "loop-" + randomUUID()
const checks = [], findings = []
const interrupted = new AbortController()
let tmp, env, ports, head, headTime, previous, repro, sandbox, clockFile
const pgData = () => join(tmp, "data")
const probe = () => join(tmp, "master.test")

function run(cmd, args, options = {}) {
  const result = spawnSync(cmd, args, { cwd: repo, encoding: "utf8", timeout: 180_000,
    maxBuffer: 32 * 1024 ** 2, env: env || process.env, ...options })
  if (result.error) throw new Error(`${basename(cmd)}: ${result.error.code || result.error.message}`)
  if (result.status !== 0) {
    const lines = (result.stderr + "\n" + result.stdout).trim().split(/\r?\n/)
    const detail = lines.filter(line => /fatal|error|fail|missing|not found|unavailable|MASTER_|not ok/i.test(line)).slice(0, 5)
    throw new Error(`${basename(cmd)} exited ${result.status ?? result.signal}: ${(detail.length ? detail : lines.slice(-2)).join(" ").slice(0, 850)}`)
  }
  return result.stdout.trim()
}
// Keep even tests with legacy compiled-in defaults away from shared services.
const guarded = (cmd, args, opts) => run("/usr/bin/sandbox-exec", ["-p", sandbox, cmd, ...args], opts)
function checkStatus(response, expected, route) {
  if (!(Array.isArray(expected) ? expected : [expected]).includes(response.status)) throw Object.assign(
    new Error(`${route} returned HTTP ${response.status}`), { httpStatus: response.status })
}
async function check(key, layer, owner, route, expected, action, role = "qa") {
  interrupted.signal.throwIfAborted()
  try {
    const evidence = await action()
    checks.push({ key, layer, status: "PASS", evidence: evidence ?? "passed" })
    console.log("PASS", key)
    return true
  } catch (err) {
    interrupted.signal.throwIfAborted()
    const actual = err.message.replaceAll(tmp, "<qa-temp>").replaceAll(env.QA_PASSWORD, "[redacted]")
      .replaceAll(env.QA_BOOTSTRAP, "[redacted]").replace(/\x1b\[[0-9;]*m/g, "").slice(0, 1400)
    const status = err.httpStatus ?? (Number(/(?:HTTP |MASTER_STATUS=)(\d{3})\b/.exec(actual)?.[1]) || null)
    const old = previous?.defects?.find(d => d.check === key)
    findings.push({ id: old?.id || nextID(), sha: head, layer, severity: "P0-BLOCKER",
      role, surface: key, endpoint_or_route: route, expected, actual, http_status: status,
      dom_or_log_excerpt: actual, repro_cmd: repro, suspected_files: [], owning_worktree: owner,
      attempt: old?.attempt || 1, status: "OPEN", check: key,
      red_repro_sha: old?.red_repro_sha || old?.sha || head })
    checks.push({ key, layer, status: "FAIL" })
    console.error("FAIL", key, actual)
    return false
  }
}
function nextID() {
  const used = [...previous?.defects || [], ...findings].map(d => Number(d.id?.replace("DEF-", "")) || 0)
  return "DEF-" + String(Math.max(0, ...used) + 1).padStart(3, "0")
}

// This Go overlay adds only test code. The application already injects its clock
// through daemonConfig.Now. Traffic goes through the same kernel and cookie vault.
const goProbe = `package main

import (
	"context"
	"fmt"
	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/kernel"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func TestMasterLocalPG(t *testing.T) {
	layout := bundle.Layout{Postgres: filepath.Join(os.Getenv("OBSERP_BUNDLE"), "postgres", "bin", "postgres")}
	data := os.Getenv("OBSERP_DATA")
	if err := bundle.EnsurePostgres(context.Background(), layout, data); err != nil {
		t.Fatal(err)
	}
	if err := bundle.EnsureSlimDatabase(context.Background(), layout, data); err != nil {
		t.Fatal(err)
	}
}

func TestMasterBrowser(t *testing.T) {
	clock := func() time.Time {
		b, err := os.ReadFile(os.Getenv("QA_CLOCK"))
		if err != nil {
			panic(err)
		}
		sec, err := strconv.ParseInt(string(b), 10, 64)
		if err != nil {
			panic(err)
		}
		return time.Unix(sec, 0).UTC()
	}
	ln, err := net.Listen("tcp4", os.Getenv("QA_LISTEN"))
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	rt, err := buildDaemon(context.Background(), daemonConfig{Now: clock, ListenAddr: addr, MemoryFixture: true,
		DataDir: t.TempDir(), FixturePass: os.Getenv("QA_PASSWORD")}, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	fmt.Println("MASTER_READY", addr)
	t.Fatal(http.Serve(ln, rt.server))
}

func TestMasterClock(t *testing.T) {
	for _, entry := range []string{"fixture", "login"} {
		t.Run(entry, func(t *testing.T) {
			var seconds atomic.Int64
			seconds.Store(time.Now().Unix())
			clock := func() time.Time { return time.Unix(seconds.Load(), 0).UTC() }
			pass, token := os.Getenv("QA_PASSWORD"), os.Getenv("QA_BOOTSTRAP")
			rt, ts := startBoundTestDaemon(t, daemonConfig{Now: clock, FixturePass: pass, FixtureBootstrapToken: token})
			client := ts.Client()
			client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
			var res *http.Response
			if entry == "fixture" {
				res = doSameOriginReq(t, client, "GET", ts.URL, "/auth/fixture-bootstrap?token="+token, nil, nil)
			} else {
				res = doSameOriginReq(t, client, "POST", ts.URL, "/api/auth/login", map[string]string{"email": fixtureEmail, "password": pass}, nil)
			}
			res.Body.Close()
			cookie := findSessionCookie(res, kernel.DefaultCookieName)
			if cookie == nil {
				t.Fatalf("MASTER_STATUS=%d missing initial cookie", res.StatusCode)
			}
			binding, ok := rt.server.CanonicalHost(ts.Listener.Addr().String())
			if !ok {
				t.Fatal("unbound fixture host")
			}
			tokens, err := rt.vault.Open(cookie.Value, binding, clock())
			if err != nil {
				t.Fatal(err)
			}
			if tokens.RefreshToken == "" || tokens.ExpiresAt.Sub(tokens.IssuedAt) != 15*time.Minute {
				t.Errorf("MASTER_COOKIE refresh_present=%t access_ttl=%s", tokens.RefreshToken != "", tokens.ExpiresAt.Sub(tokens.IssuedAt))
			}
			routes := []string{"/api/v2/erp/overview", "/api/v2/hospital/overview", "/api/v2/commercial/clients", "/api/auth/session"}
			baseline := doSameOriginReq(t, client, "GET", ts.URL, routes[0], nil, cookie)
			baseline.Body.Close()
			if baseline.StatusCode != 200 {
				t.Fatalf("MASTER_STATUS=%d at t=0", baseline.StatusCode)
			}
			for _, minute := range []int{16, 32} {
				seconds.Add(16 * 60)
				type result struct {
					status int
					cookie *http.Cookie
					err    error
				}
				results := make(chan result, 20)
				gate := make(chan struct{})
				for i := 0; i < 20; i++ {
					req, err := http.NewRequest("GET", ts.URL+routes[i%len(routes)], nil)
					if err != nil {
						t.Fatal(err)
					}
					req.AddCookie(cookie)
					req.Header.Set("Sec-Fetch-Site", "same-origin")
					go func() {
						<-gate
						r, err := client.Do(req)
						if err != nil {
							results <- result{err: err}
							return
						}
						r.Body.Close()
						results <- result{r.StatusCode, findSessionCookie(r, kernel.DefaultCookieName), nil}
					}()
				}
				close(gate)
				var next *http.Cookie
				var rotated string
				statuses := map[int]int{}
				rotationOK := true
				for i := 0; i < 20; i++ {
					result := <-results
					if result.err != nil {
						t.Error(result.err)
						continue
					}
					statuses[result.status]++
					if result.cookie == nil {
						rotationOK = false
						continue
					}
					fresh, err := rt.vault.Open(result.cookie.Value, binding, clock())
					if err != nil || fresh.RefreshToken == "" || fresh.RefreshToken == tokens.RefreshToken || (rotated != "" && fresh.RefreshToken != rotated) {
						rotationOK = false
						continue
					}
					next = result.cookie
					rotated = fresh.RefreshToken
				}
				if statuses[200] != 20 || !rotationOK {
					t.Errorf("MASTER_BURST +%dm HTTP counts=%v single_rotation=%t", minute, statuses, rotationOK)
				}
				if next != nil {
					cookie = next
					tokens.RefreshToken = rotated
				}
			}
		})
	}
}
`

function buildProbe() {
  const source = join(tmp, "master_test.go")
  const overlay = join(tmp, "overlay.json")
  fs.writeFileSync(source, goProbe)
  fs.writeFileSync(overlay, JSON.stringify({ Replace: { [join(goDir, "cmd/obserpd/qa_master_test.go")]: source } }))
  guarded("go", ["test", "-c", "-overlay", overlay, "-o", probe(), "./cmd/obserpd"], { cwd: goDir, timeout: 600_000 })
}
function clockCheck(entry) {
  try {
    const result = guarded(probe(), ["-test.v", "-test.run", "^TestMasterClock$/^" + entry + "$"], { cwd: goDir,
      env: { ...env, OBSERP_HOSPITAL: "1" } })
    assert.ok(result.includes("--- PASS: TestMasterClock/" + entry), "clock case did not execute")
    return "20 simultaneous requests at +16m and +32m, one distinct refresh per burst"
  } catch (err) {
    if (/401:[1-9]/.test(err.message)) err.httpStatus = 401
    throw err
  }
}

function psql(args) {
  return guarded(join(pgBin, "psql"), ["-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-h", "127.0.0.1",
    "-p", String(ports.pg), "-U", "boombignose", "-d", "boombignose", ...args], {
    env: { ...env, PGPASSWORD: read(pgData() + ".secrets/admin.password"), PGCONNECT_TIMEOUT: "4",
      PGOPTIONS: "-c search_path=public,extensions" } })
}
const sql = query => psql(["-c", query])
function startPG() {
  const version = run(join(pgBin, "postgres"), ["--version"])
  assert.match(version, /\b16\.15\b/)
  guarded(probe(), ["-test.v", "-test.run", "^TestMasterLocalPG$"], { timeout: 600_000 })
  assert.equal(sql("show data_directory"), pgData())
  assert.equal(sql("show server_version_num"), "160015")
  const expected = fs.readdirSync(join(repo, "db/migrations")).filter(n => n.endsWith(".sql")).sort()
  assert.deepEqual(sql("select filename from public.erp_schema_migrations order by filename").split("\n"), expected)
  return { version, migrations: expected.length, port: ports.pg }
}
function stopPG() {
  const pidFile = join(pgData(), "postmaster.pid")
  if (!fs.existsSync(pidFile)) return
  const lines = read(pidFile).split("\n")
  assert.equal(lines[1], pgData())
  assert.equal(lines[3], String(ports.pg))
  guarded(join(pgBin, "pg_ctl"), ["stop", "-D", pgData(), "-m", "fast", "-w"])
  assert.ok(!fs.existsSync(pidFile), "owned postmaster is still running")
}
async function withDaemon(browserFixture, action) {
  const address = "127.0.0.1:" + ports.erp
  const origin = "http://" + address
  const cmd = browserFixture ? probe() : join(tmp, "obserpd")
  const args = browserFixture ? ["-test.run", "^TestMasterBrowser$"] : ["-listen", address, "-data-dir", pgData()]
  const child = spawn("/usr/bin/sandbox-exec", ["-p", sandbox, cmd, ...args], {
    cwd: goDir, env: { ...env, QA_LISTEN: address, QA_CLOCK: clockFile, OBSERP_NATIVE: "1",
      OBSERP_MFA_OPTIONAL: "1", OBSERP_HOSPITAL: "1" }, stdio: ["ignore", "pipe", "pipe"] })
  let output = ""
  for (const stream of [child.stdout, child.stderr]) stream.on("data", d => { output = (output + d).slice(-4000) })
  const closed = new Promise(resolve => { child.once("close", resolve); child.once("error", resolve) })
  const stop = () => child.kill("SIGTERM")
  interrupted.signal.addEventListener("abort", stop, { once: true })
  try {
    const ready = browserFixture ? "MASTER_READY " + address : "READY " + origin
    const end = Date.now() + 45_000
    while (!output.includes(ready)) {
      if (child.exitCode !== null || child.signalCode || Date.now() >= end) throw new Error("Owned daemon startup failed: " + output.slice(-450))
      await delay(100)
    }
    return await action(origin)
  } finally {
    interrupted.signal.removeEventListener("abort", stop)
    if (child.exitCode === null && !child.signalCode) child.kill("SIGTERM")
    const timeout = setTimeout(() => child.kill("SIGKILL"), 3000)
    try { await closed } finally { clearTimeout(timeout) }
  }
}
function clockAt(seconds) {
  fs.writeFileSync(clockFile + ".new", String(seconds))
  fs.renameSync(clockFile + ".new", clockFile)
}
function authHeaders(origin) { return { Origin: origin, "Sec-Fetch-Site": "same-origin" } }
async function request(origin, path, expected, cookie = "", body) {
  const r = await fetch(origin + path, { method: body ? "POST" : "GET", redirect: "manual",
    signal: AbortSignal.timeout(12_000), headers: { ...authHeaders(origin), Cookie: cookie, "Content-Type": "application/json" },
    body: body && JSON.stringify(body) })
  checkStatus(r, expected, path)
  return r
}
async function durability() {
  const before = sql("select pg_postmaster_start_time()::text")
  const ref = "MASTER-" + randomUUID()
  const satang = 5345678901n
  let cookie
  const row = () => sql(`select (record->>'total_satang')::bigint from private.hospital_workflow_events where record_ref='${ref}'`)
  await withDaemon(false, async origin => {
    sql("update private.authentication_policy set totp_required=false where singleton")
    const signup = await request(origin, "/api/auth/signup", 201, "", { email: "owner@master.example.test",
      password: env.QA_PASSWORD, org_name: "Master QA Hospital", segment: "hospital" })
    cookie = signup.headers.getSetCookie().map(c => c.split(";")[0]).join("; ")
    assert.ok(cookie, "owner signup did not issue a session")
    const payload = { ref, input: { period: "2026-11", doctors: [{ doctor_ref: "QA-DR",
      contracts: [{ income_type: "40(2)", fixed_satang: Number(satang) }] }] } }
    await request(origin, "/api/v2/hospital/df/statements", [200, 201], cookie, payload)
    assert.equal(row(), satang.toString())
  })
  stopPG()
  startPG()
  assert.notEqual(sql("select pg_postmaster_start_time()::text"), before)
  assert.equal(row(), satang.toString())
  await withDaemon(false, async origin => {
    const res = await request(origin, "/api/v2/hospital/overview", 200, cookie)
    const { workflow_records } = await res.json()
    assert.ok(workflow_records?.some(r => r.ref === ref && String(r.total_satang) === String(satang)), "saved amount or reference absent from reopened API")
  })
  return { satang: String(satang), postmaster_restarted: true, signed_in_readback: true }
}

function uiWorkspace() {
  const work = join(tmp, "ui")
  fs.cpSync(join(repo, "ui"), work, { recursive: true, filter: p => basename(p) !== "node_modules" })
  // pnpm worktrees can share the root installation. Reuse only a matching lockfile.
  const installedRoot = dirname(fs.realpathSync(join(repo, "node_modules")))
  assert.equal(digest(join(installedRoot, "pnpm-lock.yaml")), digest(join(repo, "pnpm-lock.yaml")), "dependency lockfile mismatch")
  const deps = fs.existsSync(join(repo, "ui/node_modules")) ? join(repo, "ui/node_modules") : join(installedRoot, "ui/node_modules")
  fs.mkdirSync(join(work, "node_modules"))
  for (const name of fs.readdirSync(deps).filter(n => !n.startsWith(".") || n === ".bin")) {
    fs.symlinkSync(join(deps, name), join(work, "node_modules", name))
  }
  return work
}
async function staticAndUnit() {
  await check("zero-docker", "L0", "devsecops", "internal/bundle", "TestZeroDockerPolicy passes", () =>
    guarded("go", ["test", "-v", "-count=1", "-run", "^TestZeroDockerPolicy$", "./internal/bundle"], { cwd: goDir }))
  await check("tracked-paths", "L0", "devsecops", "tracked source", "zero developer home paths", () => {
    const r = spawnSync("git", ["grep", "-IlE", "/Users/[[:alnum:]_.-]+/", "--", "obserp", "ui", "db", "mobile", "scripts/qa"], { cwd: repo, encoding: "utf8" })
    if (r.status !== 1) throw new Error(r.status === 0 ? r.stdout.trim().slice(0, 400) : "git grep failed")
  })
  await check("secrets", "L0", "devsecops", "git history", "gitleaks detect returns 0", () => {
    run("gitleaks", ["detect", "--source", repo, "--redact", "--no-banner"], { timeout: 600_000 })
  })
  let ui
  if (await check("ui-dependencies", "L0", "qa-e2e", "ui", "matching installed UI dependencies", () => { ui = uiWorkspace() })) {
    const tool = (name, args) => guarded(join(ui, "node_modules/.bin", name), args, { cwd: ui })
    await check("typescript", "L0", "mobile-app", "ui/src", "tsc --noEmit succeeds", () => tool("tsc", ["--noEmit"]))
    await check("bundle", "L0", "mobile-app", "ui production entry", "initial JS gzip <= 250 KiB", () => {
      tool("vite", ["build"])
      const dist = join(tmp, "obserp/internal/kernel/uidist")
      const html = read(join(dist, "index.html"))
      const chunks = new Set([...html.matchAll(/<script[^>]+src="([^"]+\.js)"|<link[^>]+rel="modulepreload"[^>]+href="([^"]+\.js)"/g)]
        .map(match => match[1] || match[2]))
      assert.ok(chunks.size, "no initial entry JS in Vite build")
      let bytes = 0
      for (const name of chunks) bytes += gzipSync(fs.readFileSync(join(dist, name)), { level: 9 }).length
      assert.ok(bytes <= 250 * 1024, `initial entry JS is ${bytes} gzip bytes`)
      return { gzip_bytes: bytes, budget_bytes: 250 * 1024 }
    })
    await check("vitest", "L1", "mobile-app", "ui/src", "Vitest passes", () =>
      tool("vitest", ["run", "src"]).split("\n").slice(-5).join("\n"))
  }
  await check("go-race", "L1", "qa-e2e", "obserp/...", "all Go packages pass uncached with -race", () => {
    const out = guarded("go", ["test", "-race", "-count=1", "./..."], { cwd: goDir, timeout: 1800_000 })
    return { packages: out.split("\n").filter(line => /^ok\s/.test(line)).length }
  })
}
function tap(file) {
  const out = psql(["-f", join(repo, file)])
  if (file.endsWith("/fk_index_upgrade.sql")) return "SQL assertions completed with ON_ERROR_STOP"
  const plan = /(?:^|\n)1\.\.(\d+)(?:\n|$)/.exec(out)
  const passed = out.split("\n").filter(s => /^ok \d+\b/.test(s)).length
  assert.ok(plan && passed > 0 && passed === Number(plan[1]) && !/^not ok|#\s*(?:skip|todo)\b/im.test(out), "incomplete or failed pgTAP plan in " + file)
  return { passed }
}

function binaryParity(file, revision, modified = false, timestamp = fs.statSync(file).mtime.toISOString()) {
  const sha256 = digest(file)
  // For builds without embedded VCS metadata, use a build-time receipt indexed
  // by artifact digest, e.g. QA_BUILD_MANIFEST={"<sha256>":"<full commit>"} in a file.
  const recorded = revision || (process.env.QA_BUILD_MANIFEST && JSON.parse(read(process.env.QA_BUILD_MANIFEST))[sha256])
  if (recorded !== head || modified) throw new Error(
    `artifact commit=${recorded || "unverified"} modified=${modified} mtime=${timestamp} sha256=${sha256}; expected ${head} (${headTime})`)
  return { revision: recorded, sha256, timestamp, predates_head: Date.parse(timestamp) < Date.parse(headTime) }
}
function goParity(file) {
  const build = run("go", ["version", "-m", file])
  return binaryParity(file, /vcs\.revision=([a-f0-9]{40})/.exec(build)?.[1], build.includes("vcs.modified=true"))
}
function listenerParity() {
  const pid = run("/usr/sbin/lsof", ["-nP", "-t", "-iTCP:3199", "-sTCP:LISTEN"])
  assert.match(pid, /^\d+$/, "expected one local test listener")
  const record = run("/usr/sbin/lsof", ["-a", "-p", pid, "-d", "txt", "-Ffin"]).split("ftxt\n")[1]
  const file = record?.match(/^n(.+)$/m)?.[1]
  assert.ok(file && /\/obserpd(?:-test)?$/.test(file), "listener executable is not obserpd")
  assert.equal(fs.statSync(file, { bigint: true }).ino.toString(), record.match(/^i(\d+)$/m)?.[1], "listener executable was replaced")
  return goParity(file)
}

async function manualShot(surface, stop, capture) {
  assert.ok(flags["manual-mobile"] && process.stdin.isTTY, "manual cold icon tap awaits an interactive --manual-mobile run")
  const io = createInterface({ input: process.stdin, output: process.stdout })
  try {
    stop()
    await io.question(`Tap the obserp icon on ${surface} from the home screen. After the app finishes loading, press Return. `, { signal: interrupted.signal })
    const file = join(tmp, "cold-launch.png")
    fs.rmSync(file, { force: true })
    capture(file)
    const png = fs.readFileSync(file)
    assert.ok(png.length > 1024 && png.subarray(0, 8).equals(Buffer.from("89504e470d0a1a0a", "hex")), "invalid screenshot")
    const answer = await io.question("Confirm the loaded app shows its sign-in, mode selector or workspace and zero 401 banners (yes/no): ", { signal: interrupted.signal })
    const evidence = { surface, captured_at: new Date().toISOString(), sha256: digest(file), png_base64: png.toString("base64") }
    if (answer.trim().toLowerCase() !== "yes") {
      checks.push({ key: surface + "-image", layer: "L5", status: "EVIDENCE", evidence })
      throw new Error("operator could not confirm the cold-launch screen")
    }
    return evidence
  } finally { io.close() }
}
async function devices() {
  if (flags["skip-mobile"]) {
    checks.push({ key: "mobile", layer: "L5", status: "SKIPPED", reason: "--skip-mobile" })
    return
  }
  const host = { ...process.env }
  // Device tooling uses the owner's local simulator registries. Never forward a
  // configured remote adb server, device selector, or simulator launch override.
  for (const key of Object.keys(host)) if (/^(ADB_|ANDROID_ADB_|ANDROID_SERIAL|SIMCTL_CHILD_)/.test(key)) delete host[key]
  const sim = args => run("xcrun", ["simctl", ...args], { env: host, timeout: 15_000 })
  const appID = "org.boombignose.bbnMobile.app"
  const pkg = appID.toLowerCase()
  const adbPath = process.env.QA_ADB || join(homedir(), "Library/Android/sdk/platform-tools/adb")
  const adb = args => run(adbPath, args, { env: host, timeout: 30_000 })
  await check("ios-inventory", "L5", "mobile-ios", "simctl list devices booted", "booted iPhone and iPad inventory", async () => {
    const list = Object.values(JSON.parse(sim(["list", "devices", "booted", "-j"])).devices).flat().filter(d => d.state === "Booted")
    for (const family of ["iPhone", "iPad"]) {
      const owner = family === "iPad" ? "mobile-ipad" : "mobile-ios"
      const targets = list.filter(d => d.name.startsWith(family))
      if (mode === "full" && !targets.length) throw new Error("no booted " + family)
      for (const { udid, name } of targets) {
        const key = name + "-" + udid
        const ok = await check(key, "L5", owner, "installed Runner.app", "installed artifact commit equals HEAD", () => {
          const app = sim(["get_app_container", udid, appID, "app"])
          const info = JSON.parse(run("/usr/bin/plutil", ["-convert", "json", "-o", "-", join(app, "Info.plist")]))
          return binaryParity(join(app, info.CFBundleExecutable), info.OBSERPGitSHA)
        })
        if (mode === "full" && ok) await check(key + "-tap", "L5", owner, "home screen", "cold icon tap, screenshot and zero visible 401 banners",
          () => manualShot(name, () => {
            try { sim(["terminate", udid, appID]) } catch (e) { if (!/nothing to terminate|not running|found nothing/i.test(e.message)) throw e }
          }, file => sim(["io", udid, "screenshot", file])))
      }
    }
    return list.map(d => d.name)
  })
  await check("android-inventory", "L5", "mobile-android", "local emulator APK", "local Android emulator inventory", async () => {
    const serials = [...adb(["devices"]).matchAll(/^(emulator-\d+)\s+device$/gm)].map(m => m[1])
    const sizes = new Set()
    for (const serial of serials) {
      const device = (...args) => adb(["-s", serial, ...args])
      const size = device("shell", "wm", "size").match(/(\d+)x(\d+)\s*$/)
      const density = Number(device("shell", "wm", "density").match(/(\d+)\s*$/)?.[1])
      assert.ok(size && density, "cannot classify emulator display")
      sizes.add(Math.min(+size[1], +size[2]) * 160 / density >= 600 ? "tablet" : "phone")
      const ok = await check(serial, "L5", "mobile-android", "installed base.apk", "installed APK commit equals HEAD", () => {
        const path = device("shell", "pm", "path", pkg).split("\n").find(line => /^package:\/.*\/base\.apk$/.test(line))?.slice(8)
        assert.ok(path && /^\/[\w./+=~-]+$/.test(path), "missing installed base.apk")
        const timestamp = new Date(Number(device("shell", "stat", "-c", "%Y", path)) * 1000).toISOString()
        const apk = join(tmp, serial + ".apk")
        device("pull", path, apk)
        const stamp = spawnSync("/usr/bin/unzip", ["-p", apk, "assets/obserp-git-sha"], { encoding: "utf8" })
        return binaryParity(apk, stamp.status === 0 ? stamp.stdout.trim() : null, false, timestamp)
      })
      if (mode === "full" && ok) await check(serial + "-tap", "L5", "mobile-android", "launcher", "cold icon tap, screenshot and zero visible 401 banners",
        () => manualShot(serial, () => { device("shell", "am", "force-stop", pkg); device("shell", "input", "keyevent", "HOME") }, file => {
          assert.ok(device("shell", "dumpsys", "activity", "activities").split("\n").some(l => /mResumedActivity|topResumedActivity/.test(l) && l.includes(pkg)), "foreground activity is not obserp")
          const shot = spawnSync(adbPath, ["-s", serial, "exec-out", "screencap", "-p"], { env: host, timeout: 20_000, maxBuffer: 16 * 1024 ** 2 })
          assert.equal(shot.status, 0, "screencap failed")
          fs.writeFileSync(file, shot.stdout)
        }))
    }
    if (mode === "full") assert.equal(sizes.size, 2, "both phone and tablet emulators are required")
    return serials
  })
}

async function sweep(target) {
  await check("desktop-3199", "L5", "desktop-macos", "127.0.0.1:3199", "running executable matches HEAD", listenerParity)
  if (flags["target-installed"]) await check("installed-app", "L5", "desktop-macos", "/Applications/obserp.app",
    "installed daemon matches HEAD", () => goParity("/Applications/obserp.app/Contents/Resources/bundle/obserpd"))
  if (target) await check("readonly-" + target.port, "L2.6", "desktop-macos", target.origin, "healthy daemon and anonymous 401", async () => {
    const health = await (await request(target.origin, "/healthz", 200)).json()
    assert.ok(health.ok && health.kernel === "obserpd", "unexpected health document")
    assert.equal((await (await request(target.origin, "/api/v2/erp/overview", 401)).json()).error, "authentication_required")
  }, "anonymous")
  await devices()
  if (mode !== "preflight") await staticAndUnit()
  if (!await check("probe-build", "L1", "qa-e2e", "cmd/obserpd", "local test daemon builds", buildProbe)) return
  const started = await check("postgres", "L1", "database", "db/migrations", "ephemeral PostgreSQL 16.15 replays every migration", startPG)
  if (started) for (const file of ["check_rls.sql", "check_fk_indexes.sql"]) {
    await check("audit-" + file, "L1", "database", "db/audit/" + file, "zero catalog audit gaps", () => {
      psql(["-f", join(repo, "db/audit", file)])
    })
  }
  if (started && mode !== "preflight") {
    const audits = fs.readdirSync(join(repo, "db/audit/tests")).filter(f => f.endsWith(".sql")).map(f => "db/audit/tests/" + f)
    const available = await check("pgtap", "L1", "database", "pg_available_extensions", "pgTAP installed in the portable test toolchain", () => {
      assert.equal(sql("select exists(select from pg_available_extensions where name='pgtap')"), "t", "native PostgreSQL 16.15 toolchain lacks pgTAP")
      sql("create schema if not exists extensions; grant usage on schema extensions to public")
    })
    for (const f of [...audits, "db/tests/privacy_data_layer.sql", "db/tests/rbac_roles.sql",
      "db/tests/custom_role_actions.sql", "db/tests/erp_scoped_roles.sql"]) {
      if (!available && !f.endsWith("/fk_index_upgrade.sql")) {
        checks.push({ key: "tap-" + basename(f), layer: "L1", status: "BLOCKED", reason: "pgTAP unavailable" })
        continue
      }
      await check("tap-" + basename(f), "L1", "database", f, "complete passing pgTAP plan", () => tap(f))
    }
  }
  for (const entry of ["fixture", "login"]) await check("clock-" + entry, entry === "fixture" ? "L2.1" : "L2.4", "desktop-macos",
    entry === "fixture" ? "/auth/fixture-bootstrap" : "/api/auth/login", "15m access TTL, refresh cookie, 20 HTTP 200s and one rotation at +16m and +32m", () => clockCheck(entry), "owner")
  clockAt(Math.floor(Date.now() / 1000))
  if (mode === "full") {
    await check("role-gates", "L3", "devsecops", "ERP, hospital and CRM", "existing route authorization suites pass", () => {
      const tests = ["TestERPRolesGateEveryRoute", "TestHospitalRolesGateEveryRoute", "TestInboxSessionEffectiveAccessByRole"]
      const out = guarded(probe(), ["-test.v", "-test.run", "^(" + tests.join("|") + ")$"])
      for (const t of tests) assert.ok(out.includes("--- PASS: " + t + " "), "missing " + t)
      return tests
    })
  }
  if (started && mode !== "l0-l2") await check("save-restart", "L4", "business", "/api/v2/hospital/df/statements", "same int64 satang in SQL and API after stopping and restarting PG and daemon", async () => {
    guarded("go", ["build", "-buildvcs=true", "-o", join(tmp, "obserpd"), "./cmd/obserpd"], { cwd: goDir })
    goParity(join(tmp, "obserpd"))
    return durability()
  }, "owner")
}
function publish() {
  const passed = new Set(checks.filter(c => c.status === "PASS").map(c => c.key))
  const defects = [...findings]
  for (const d of previous?.defects || []) {
    if (findings.some(f => f.id === d.id)) continue
    // A partial sweep cannot clear an untested finding or invent its fix commit.
    if (!passed.has(d.check)) { defects.push(d); continue }
    const first = d.verified_sha === head ? d.verified_pass_1 : null
    defects.push({ ...d, status: "CLOSED", verified_sha: head, verified_pass_1: first || runID,
      verified_pass_2: first ? d.verified_pass_2 || runID : null })
  }
  const open = defects.filter(d => d.status !== "CLOSED")
  const clean = mode === "full" && !open.length && checks.every(c => c.status === "PASS")
  const summary = { run_id: runID, head_sha: head, mode, scope: "W5 verification", checks,
    consecutive_clean_passes: clean ? (previous?.head_sha === head ? previous.consecutive_clean_passes : 0) + 1 : 0, defects }
  const file = ledger + "." + runID
  try {
    fs.writeFileSync(file, JSON.stringify(summary, null, 2) + "\n", { mode: 0o600, flag: "wx" })
    fs.renameSync(file, ledger)
  } finally { fs.rmSync(file, { force: true }) }
  console.log(`${mode}: ${checks.length} checks, ${open.length} open findings. ${ledger}`)
  if (open.length || mode === "full" && !clean) process.exitCode = 1
}
async function main() {
  assert.equal(process.platform, "darwin", "requires local macOS")
  assert.ok(["preflight", "l0-l2", "full"].includes(mode), "unknown mode")
  const target = flags["target-url"] ? new URL(flags["target-url"]) : flags["target-installed"] ? new URL("http://127.0.0.1:3200") : null
  if (target?.hostname === "localhost") target.hostname = "127.0.0.1"
  if (target) assert.ok(target.protocol === "http:" && ["127.0.0.1", "[::1]"].includes(target.hostname) && target.port &&
    ![3100, 54329, 54429].includes(+target.port) && target.href === target.origin + "/", "target must be a permitted explicit loopback HTTP origin")
  assert.ok(!flags["manual-mobile"] || (mode === "full" && !flags["skip-mobile"]), "--manual-mobile requires full mobile mode")
  head = run("git", ["rev-parse", "HEAD"])
  headTime = run("git", ["show", "-s", "--format=%cI", "HEAD"])
  assert.match(head, /^[0-9a-f]{40}$/)
  const quote = s => "'" + s.replaceAll("'", "'\\''") + "'"
  repro = [process.execPath, fileURLToPath(import.meta.url), "--repo", repo, "--mode", mode,
    ...(target ? ["--target-url", target.origin] : []), ...["skip-mobile", "manual-mobile", "target-installed"].filter(k => flags[k]).map(k => "--" + k),
    "--ledger", ledger].map(quote).join(" ")
  fs.mkdirSync(dirname(ledger), { recursive: true })
  const lock = ledger + ".lock"
  fs.writeFileSync(lock, String(process.pid), { mode: 0o600, flag: "wx" })
  try {
    if (fs.existsSync(ledger)) {
      previous = JSON.parse(read(ledger))
      assert.ok(Array.isArray(previous.defects) && Number.isInteger(previous.consecutive_clean_passes), "invalid existing ledger")
    }
    tmp = fs.realpathSync(fs.mkdtempSync("/tmp/obserp-master-"))
    await prepareLaunchProfile(tmp)
    do { ports = await allocatePorts() } while (Object.values(ports).some(p => forbidden.includes(p)))
    sandbox = '(version 1)(allow default)(deny file-write* (subpath "/Applications/obserp.app"))(deny network-outbound)(allow network-outbound (remote ip "localhost:*") (remote unix-socket))(deny network-outbound ' +
      forbidden.map(p => '(remote tcp "localhost:' + p + '")').join(" ") + ")"
    const bundle = join(tmp, "bundle")
    const pg = join(bundle, "postgres")
    fs.mkdirSync(pg, { recursive: true })
    for (const dir of ["bin", "lib", "share"]) fs.symlinkSync(join(pgRoot, dir), join(pg, dir))
    fs.cpSync(join(repo, "db/migrations"), join(pg, "migrations"), { recursive: true })
    fs.copyFileSync(join(repo, "packaging/postgres/prelude-after-auth.sql"), join(pg, "prelude-after-auth.sql"))
    const cache = JSON.parse(run("go", ["env", "-json", "GOROOT", "GOCACHE", "GOMODCACHE", "GOPATH"], { cwd: goDir }))
    const dataFactory = join(tmp, "df")
    fs.mkdirSync(dataFactory, { mode: 0o700 })
    env = { ...launchEnvironment(tmp, bundle, ports), ...cache, PATH: join(cache.GOROOT, "bin") + ":" + process.env.PATH,
      GOTOOLCHAIN: "local", GOPROXY: "off", QA_PASSWORD: randomBytes(24).toString("hex") + "Aa!",
      QA_BOOTSTRAP: randomBytes(32).toString("hex"), DATA_FACTORY_HOME: dataFactory, OBSERP_TAILSCALE_CLI: "none",
      OBSERP_LOCAL_AUTH_PORT: String(ports.model), OBSERP_TEST_PG_BIN: pgBin, OBSERP_PG_BIN: pgBin }
    clockFile = join(tmp, "clock")
    for (const sig of ["SIGTERM", "SIGINT"]) process.once(sig, () => interrupted.abort(new Error("interrupted by " + sig)))
    try { await sweep(target) } finally { stopPG() }
    interrupted.signal.throwIfAborted()
    publish()
  } finally {
    try {
      if (tmp && !fs.existsSync(join(pgData(), "postmaster.pid"))) fs.rmSync(tmp, { recursive: true, force: true })
    } finally { fs.unlinkSync(lock) }
  }
}
main().catch(err => { console.error(err.message); process.exitCode = 2 })
