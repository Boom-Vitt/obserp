import assert from "node:assert/strict"
import { execFileSync } from "node:child_process"
import { existsSync } from "node:fs"
import { chmod, lstat, mkdir, mkdtemp, readFile, realpath, rm, symlink, writeFile } from "node:fs/promises"
import { createServer } from "node:net"
import { tmpdir } from "node:os"
import { delimiter, dirname, join } from "node:path"
import { fileURLToPath } from "node:url"
import test from "node:test"
import { allocatePorts, assertContained, freePort, createOwnedRoot, launcherIdentity, launchEnvironment, prepareLaunchProfile, removeOwnedRoot, requireHostedRunner, reservePorts, validateOwnedRoot, validatePorts, validateProfile } from "./isolation.mjs"
import { detachMacosMount, installMacosApp, loadReleaseRoutes, platforms, publicLogTail, waitForHealth } from "./installed-app.mjs"

async function fixture(t) {
  const parent = await realpath(await mkdtemp(join(tmpdir(), "qa-isolation-")))
  t.after(() => rm(parent, { recursive: true, force: true }))
  const env = { GITHUB_ACTIONS: "true", RUNNER_ENVIRONMENT: "github-hosted", RUNNER_TEMP: parent, GITHUB_RUN_ID: "123", GITHUB_RUN_ATTEMPT: "1", QA_OS: { darwin: "macos", win32: "windows", linux: "linux" }[process.platform] }
  const root = await createOwnedRoot(env)
  return { parent, root, env: { ...env, QA_PRIVATE_DIR: root } }
}

test("execution rejects workstations and self-hosted runners", () => {
  assert.throws(() => requireHostedRunner({ RUNNER_TEMP: tmpdir() }), /GitHub-hosted/)
  assert.throws(() => requireHostedRunner({ RUNNER_TEMP: tmpdir(), GITHUB_ACTIONS: "true", RUNNER_ENVIRONMENT: "self-hosted" }), /GitHub-hosted/)
})

test("roots are fresh, private, and bound to the workflow attempt", async t => {
  const { root, env, parent } = await fixture(t)
  const second = await createOwnedRoot(env)
  assert.notEqual(second, root)
  assert.equal(await validateOwnedRoot(root, env), root)
  if (process.platform !== "win32") assert.equal((await lstat(root)).mode & 0o077, 0)
  await assert.rejects(validateOwnedRoot(parent, env), /direct child/)
  await assert.rejects(validateOwnedRoot(root, { ...env, GITHUB_RUN_ATTEMPT: "2" }), /ownership/)
  const link = join(parent, "obserp-qa-link")
  await symlink(root, link, process.platform === "win32" ? "junction" : "dir")
  await assert.rejects(validateOwnedRoot(link, env), /symlinked/)
  const unowned = join(parent, "obserp-qa-unowned")
  await mkdir(unowned, { mode: 0o700 })
  await assert.rejects(validateOwnedRoot(unowned, env), /ownership/)
})

test("preexisting data, secrets, home, and dangling directory links cannot become a launch profile", async t => {
  const { root, parent } = await fixture(t)
  for (const name of ["data", "data.secrets", "home"]) {
    const path = join(root, name)
    await mkdir(path)
    await writeFile(join(path, "keep"), "sentinel")
    await assert.rejects(prepareLaunchProfile(root), /reuse/)
    assert.equal(await readFile(join(path, "keep"), "utf8"), "sentinel")
    await rm(path, { recursive: true })
  }
  const link = join(root, "data")
  await symlink(join(parent, "missing"), link, process.platform === "win32" ? "junction" : "dir")
  await assert.rejects(prepareLaunchProfile(root), /reuse/)
  await assert.rejects(validateProfile(root), /redirected/)
})

test("runtime paths and live profile paths cannot escape through symlinks", async t => {
  const { root, parent } = await fixture(t)
  const outside = join(parent, "outside")
  await mkdir(outside)
  await symlink(outside, join(root, "runtime"), process.platform === "win32" ? "junction" : "dir")
  await assert.rejects(assertContained(root, join(root, "runtime")), /escapes/)
  await symlink(outside, join(root, "data"), process.platform === "win32" ? "junction" : "dir")
  await assert.rejects(validateProfile(root), /redirected/)
})

test("all six ports are distinct and occupied ports are refused without disturbing their listener", async () => {
  const ports = await allocatePorts()
  validatePorts(ports)
  assert.equal(new Set(Object.values(ports)).size, 6)
  for (const port of [3100, 3200, 3210, 3443, 54329, 54331, 54339, 54429, 54321, 54323, 54324, 54325, 11434]) {
    assert.throws(() => validatePorts({ ...ports, model: port }), /non-reserved/)
  }
  assert.throws(() => validatePorts({ ...ports, model: ports.erp }), /distinct/)
  const server = createServer()
  await new Promise((done, reject) => { server.once("error", reject); server.listen(ports.model, "127.0.0.1", done) })
  try {
    await assert.rejects(reservePorts(ports), /unavailable/)
    assert.equal(server.listening, true)
  } finally { await new Promise(done => server.close(done)) }
  const release = await reservePorts(ports)
  await release()
  await release()
})

test("a free port in a range is never reserved, avoided or occupied", async () => {
  const port = await freePort(55000, 60000)
  assert.ok(port >= 55000 && port < 60000)
  await assert.rejects(freePort(54329, 54330), /No free port/)
  await assert.rejects(freePort(port, port + 1, [port]), /No free port/)
  const server = createServer()
  await new Promise((done, reject) => { server.once("error", reject); server.listen(port, "127.0.0.1", done) })
  try {
    await assert.rejects(freePort(port, port + 1), /No free port/)
    assert.equal(server.listening, true)
  } finally { await new Promise(done => server.close(done)) }
})

test("runtime home, storage and endpoints are derived from the owned profile only", async t => {
  const { root } = await fixture(t)
  const ports = await allocatePorts()
  const bundle = join(root, "installed", "bundle")
  const env = launchEnvironment(root, bundle, ports, { PATH: "bin", HOME: "outside", USERPROFILE: "outside", TEMP: "outside", OBSERP_DATA: "outside", OBSERP_PUBLIC_ORIGIN: "outside", OBSERP_LOCAL_AUTH_PORT: "54325", AI_PROVIDER: "llamacpp", AI_BASE_URL: "outside", AI_MODEL: "outside", OBSERP_LLAMA_MODEL: "outside", OLLAMA_HOST: "outside", GITHUB_TOKEN: "omitted" })
  assert.equal(env.PATH, "bin")
  assert.equal(env.GITHUB_TOKEN, undefined)
  assert.equal(env.OBSERP_PUBLIC_ORIGIN, undefined)
  assert.equal(env.OBSERP_LOCAL_AUTH_PORT, undefined)
  for (const name of ["AI_PROVIDER", "AI_BASE_URL", "AI_MODEL", "OBSERP_LLAMA_MODEL"]) assert.equal(env[name], undefined)
  assert.equal(env.OBSERP_DATA, join(root, "data"))
  assert.equal(env.OBSERP_BUNDLE, bundle)
  assert.equal(env.OBSERP_ERP_URL, `http://127.0.0.1:${ports.erp}`)
  assert.equal(env.OLLAMA_HOST, `127.0.0.1:${ports.model}`)
  for (const name of ["HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "TEMP", "TMP", "TMPDIR", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "OLLAMA_MODELS"]) assert.ok(env[name].startsWith(join(root, "home")))
})

test("macOS checks the copied app, records only fixed diagnostics, and always detaches", async t => {
  const { root } = await fixture(t)
  const calls = []
  const mounted = []
  const install = join(root, "installed")
  const run = (command, args) => { calls.push([command, ...args]); return "" }
  await installMacosApp(root, join(root, "fake.dmg"), "obserp.app", install, value => mounted.push(value), run)
  assert.deepEqual(calls.map(call => call[0]), ["hdiutil", "ditto", "codesign", "spctl", "hdiutil"])
  assert.ok(calls[0].includes("-readonly"))
  assert.deepEqual(calls[2], ["codesign", "--verify", "--deep", "--strict", join(install, "obserp.app")])
  assert.deepEqual(calls[3], ["spctl", "--assess", "--type", "execute", join(install, "obserp.app")])
  assert.deepEqual(mounted, [true, false])
  for (const failed of ["ditto", "codesign", "spctl"]) {
    calls.length = 0
    await assert.rejects(installMacosApp(root, "fake.dmg", "obserp.app", install, () => {}, (command, args) => {
      calls.push([command, ...args])
      if (command === failed) throw new Error("private tool details")
      return ""
    }))
    assert.deepEqual(calls.at(-1), ["hdiutil", "detach", join(root, "mount")])
  }
  const safe = publicLogTail(await readFile(join(root, "server.raw.log"), "utf8"))
  assert.match(safe, /Gatekeeper accepted/)
  assert.match(safe, /security assessment failed/)
  assert.ok(!safe.includes("private tool details"))
})

test("failed attach still detaches and a busy owned mount prevents removal", async t => {
  const { root } = await fixture(t)
  const calls = []
  await assert.rejects(installMacosApp(root, "fake.dmg", "obserp.app", join(root, "installed"), () => {}, (command, args) => {
    calls.push([command, ...args])
    if (args[0] === "attach") throw new Error("attach failed")
    return ""
  }), /attach failed/)
  assert.equal(calls.at(-1)[1], "detach")
  const mount = join(root, "mount")
  await assert.rejects(detachMacosMount(mount, command => {
    if (command === "hdiutil") throw new Error("busy")
    return `disk on ${mount} (apfs, local)`
  }), /busy/)
  await detachMacosMount(mount, command => { if (command === "hdiutil") throw new Error("not mounted"); return "" })
})

test("cleanup is idempotent and removes only its exact root and dependency link", async t => {
  const { root, env, parent } = await fixture(t)
  const workspace = join(parent, "workspace")
  const target = join(root, "tools", "node_modules")
  await mkdir(workspace)
  await mkdir(target, { recursive: true })
  await writeFile(join(parent, "keep"), "sentinel")
  await symlink(target, join(workspace, "node_modules"), process.platform === "win32" ? "junction" : "dir")
  await removeOwnedRoot(root, env, workspace)
  await removeOwnedRoot(root, env, workspace)
  assert.equal(existsSync(root), false)
  assert.equal(existsSync(join(workspace, "node_modules")), false)
  assert.equal(await readFile(join(parent, "keep"), "utf8"), "sentinel")
  const second = await createOwnedRoot(env)
  const unrelated = join(parent, "unrelated")
  await mkdir(unrelated)
  await symlink(unrelated, join(workspace, "node_modules"), process.platform === "win32" ? "junction" : "dir")
  await removeOwnedRoot(second, env, workspace)
  assert.equal((await lstat(join(workspace, "node_modules"))).isSymbolicLink(), true)
  await assert.rejects(removeOwnedRoot(unrelated, env, workspace), /direct child/)
})

test("launcher receipts require the exact executable and process creation identity", () => {
  const cli = join(tmpdir(), "owned", "obserp-cli")
  const receipt = `Thu Nov 12 10:00:00 2026 ${cli} serve`
  assert.equal(launcherIdentity(123, cli, "darwin", () => receipt), receipt)
  assert.equal(launcherIdentity(123, cli, "linux", () => "another process"), null)
  assert.equal(launcherIdentity(123, cli, "win32", () => JSON.stringify({ path: cli, created: "2026-11-12T10:00:00Z" })), JSON.stringify({ path: cli.toLowerCase(), created: "2026-11-12T10:00:00Z" }))
  assert.equal(launcherIdentity(123, cli, "win32", () => JSON.stringify({ created: "2026-11-12T10:00:00Z", path: cli })), JSON.stringify({ path: cli.toLowerCase(), created: "2026-11-12T10:00:00Z" }))
  assert.equal(launcherIdentity(123, cli, "win32", () => JSON.stringify({ path: "other", created: "2026-11-12T10:00:00Z" })), null)
  assert.throws(() => launcherIdentity(1, cli), /PID/)
})

test("Windows can read the real current Node process creation identity", { skip: process.platform !== "win32" }, () => {
  const receipt = JSON.parse(launcherIdentity(process.pid, process.execPath))
  assert.equal(receipt.path.toLowerCase(), process.execPath.toLowerCase())
  assert.match(receipt.created, /^\d{4}-\d{2}-\d{2}T/)
})

test("health refuses a successful response when the owned launcher has exited", async () => {
  await assert.rejects(waitForHealth("http://127.0.0.1:45000", 20, async () => ({ ok: true, json: async () => ({ ok: true, app: "boombignose-erp" }) }), () => { throw new Error("launcher exited") }), /launcher exited/)
})

test("release resolution keeps its navigation snapshot and dynamic origin in one owned profile", { skip: process.platform === "win32" }, async t => {
  const { env, parent } = await fixture(t)
  const bin = join(parent, "bin")
  const output = join(parent, "github-env")
  await mkdir(bin)
  await writeFile(output, "")
  const stub = join(bin, "gh")
  const nav = Buffer.from('const links = [{ href: "/dashboard" }, { href: "/settings" }]').toString("base64")
  await writeFile(stub, `#!${process.execPath}
const args = process.argv.slice(2);
if (args[0] === 'api') console.log(${JSON.stringify(nav)});
else if (args[0] === 'release' && args[1] === 'view') console.log(JSON.stringify({ isDraft: false, publishedAt: '2026-11-13', assets: [{ name: ${JSON.stringify(platforms[env.QA_OS].asset)} }, { name: 'SHA256SUMS' }] }));
else process.exit(1);
`)
  await chmod(stub, 0o700)
  const helper = fileURLToPath(new URL("./installed-app.mjs", import.meta.url))
  const runtime = { ...process.env, ...env, QA_PRIVATE_DIR: "", GITHUB_ENV: output, GITHUB_REPOSITORY: "fixture/repo", QA_REQUESTED_TAG: "boombignose-v1.0.0", PATH: `${bin}${delimiter}${process.env.PATH}` }
  execFileSync(process.execPath, [helper, "resolve"], { env: runtime, timeout: 20_000 })
  const exported = Object.fromEntries((await readFile(output, "utf8")).trim().split(/\r?\n/).map(line => {
    const equals = line.indexOf("=")
    return [line.slice(0, equals), line.slice(equals + 1)]
  }))
  const root = exported.QA_PRIVATE_DIR
  assert.equal(await validateOwnedRoot(root, env), root)
  const state = JSON.parse(await readFile(join(root, "state.json"), "utf8"))
  assert.equal(exported.QA_BASE_URL, `http://127.0.0.1:${state.ports.erp}`)
  assert.equal(exported.QA_ROUTES_PATH, join(root, "routes.json"))
  assert.deepEqual(loadReleaseRoutes(exported.QA_ROUTES_PATH, exported.QA_TAG), ["/dashboard", "/settings"])
  execFileSync(process.execPath, [helper, "cleanup"], { env: { ...runtime, QA_PRIVATE_DIR: root }, timeout: 20_000 })
  assert.equal(existsSync(root), false)
})

test("the real lifecycle launches and cleans a fake CLI without touching a neighboring profile", { skip: process.platform === "win32" }, async t => {
  const { root, env, parent } = await fixture(t)
  const macos = process.platform === "darwin"
  const base = join(root, "installed")
  const cli = macos ? join(base, "obserp.app", "Contents", "MacOS", "obserp-cli") : join(base, "obserp-cli")
  const bundle = macos ? join(base, "obserp.app", "Contents", "Resources", "bundle") : join(base, "bundle")
  await mkdir(dirname(cli), { recursive: true })
  await mkdir(bundle, { recursive: true })
  await writeFile(cli, `#!${process.execPath}
const fs = require('node:fs');
if (process.argv[2] === 'serve') {
  fs.mkdirSync(process.env.OBSERP_DATA, { mode: 0o700 });
  fs.writeFileSync(process.env.OBSERP_DATA + '/environment.json', JSON.stringify(process.env));
  const http = require('node:http');
  const server = http.createServer((_, response) => response.end(JSON.stringify({ ok: true, app: 'boombignose-erp' })));
  server.listen(Number(new URL(process.env.OBSERP_ERP_URL).port), '127.0.0.1');
  process.on('SIGTERM', () => server.close(() => process.exit()));
}
`)
  await chmod(cli, 0o700)
  const ports = await allocatePorts()
  const stateFile = join(root, "state.json")
  const initial = { os: env.QA_OS, tag: "boombignose-v1.0.0", asset: macos ? "obserp-macos-arm64.dmg" : "obserp-linux-amd64.tar.gz", legacy: false, ports }
  await writeFile(stateFile, JSON.stringify(initial))
  await writeFile(join(parent, "keep"), "sentinel")
  const helper = fileURLToPath(new URL("./installed-app.mjs", import.meta.url))
  const execute = command => execFileSync(process.execPath, [helper, command], { env: { ...process.env, ...env, OBSERP_DATA: parent }, encoding: "utf8", timeout: 20_000, stdio: ["ignore", "pipe", "pipe"] })
  try {
    await writeFile(stateFile, JSON.stringify({ ...initial, launchAttempt: true }))
    assert.throws(() => execute("cleanup"), /QA failed/)
    assert.equal(existsSync(root), true)
    await writeFile(stateFile, JSON.stringify(initial))
    execute("launch")
    execute("health")
    const receipt = JSON.parse(await readFile(stateFile, "utf8"))
    await writeFile(stateFile, JSON.stringify({ ...receipt, launcher: "stale identity" }))
    assert.throws(() => execute("cleanup"), /QA failed/)
    assert.equal(launcherIdentity(receipt.pid, cli), receipt.launcher)
    assert.equal(existsSync(root), true)
    await writeFile(stateFile, JSON.stringify(receipt))
    const runtimeEnv = JSON.parse(await readFile(join(root, "data", "environment.json"), "utf8"))
    assert.equal(runtimeEnv.OBSERP_DATA, join(root, "data"))
    assert.equal(runtimeEnv.OBSERP_ERP_URL, `http://127.0.0.1:${ports.erp}`)
    execute("cleanup")
    execute("cleanup")
    assert.equal(existsSync(root), false)
    assert.equal(await readFile(join(parent, "keep"), "utf8"), "sentinel")
  } finally {
    if (existsSync(root)) {
      const state = JSON.parse(await readFile(join(root, "state.json"), "utf8"))
      if (state.pid && state.launcher && launcherIdentity(state.pid, cli) === state.launcher) process.kill(state.pid, "SIGTERM")
    }
  }
})

test("QA workflow exports diagnostics before reporting and always removes the owned profile", async () => {
  const workflow = await readFile(new URL("../../.github/workflows/qa-matrix.yml", import.meta.url), "utf8")
  assert.ok(workflow.indexOf("installed-app.mjs logs") < workflow.indexOf("report-issues.mjs"))
  assert.ok(workflow.indexOf("installed-app.mjs cleanup") < workflow.indexOf("report-issues.mjs"))
  assert.ok(workflow.indexOf("installed-app.mjs cleanup") < workflow.indexOf("verify-closures.mjs"))
  const verification = workflow.slice(workflow.indexOf("      - name: Verify closed issues"), workflow.indexOf("      - name: Prepare sanitized failure candidates"))
  assert.match(verification, /QA_TESTS_OUTCOME:.*steps\.stop\.outcome == 'failure'.*steps\.cleanup\.outcome == 'failure'.*&& 'failure'/)
  for (const step of ["stop", "cleanup"]) assert.ok(verification.includes(`steps.${step}.outcome == 'failure' && 'launch'`))
  assert.match(workflow, /if: always\(\)\r?\n\s+run: node scripts\/qa\/installed-app\.mjs cleanup/)
  const checks = await readFile(new URL("../../.github/workflows/pr-ci.yml", import.meta.url), "utf8")
  assert.match(checks, /bundles-only: true/)
  for (const key of ["include-linux", "require-windows"]) assert.match(checks, new RegExp(`${key}: false`))
  assert.match(checks, /pnpm test:qa/)
  assert.doesNotMatch(checks, /secrets:|environment:|^  pull_request_target:/m)
})
