import { createHash } from "node:crypto"
import { createReadStream, existsSync, openSync, closeSync, readFileSync } from "node:fs"
import { appendFile, lstat, mkdir, readFile, writeFile } from "node:fs/promises"
import { execFileSync, spawn } from "node:child_process"
import { join, resolve } from "node:path"
import { pathToFileURL } from "node:url"
import { allocatePorts, assertContained, createOwnedRoot, launcherIdentity, launchEnvironment, prepareLaunchProfile, removeOwnedRoot, requireHostedRunner, reservePorts, validateOwnedRoot, validatePorts, validateProfile } from "./isolation.mjs"

export { prepareLaunchProfile } from "./isolation.mjs"

export const platforms = {
  windows: { asset: "obserp-windows-x64-setup.exe", cli: "obserp-cli.exe", bundle: "bundle" },
  macos: { asset: "obserp-macos-arm64.dmg", cli: "obserp.app/Contents/MacOS/obserp-cli", bundle: "obserp.app/Contents/Resources/bundle" },
  linux: { asset: "obserp-linux-amd64.tar.gz", cli: "obserp-cli", bundle: "bundle" },
}

// Releases cut before the obserp rename ship BoomBigNose-* installers and BoomBigNose.app.
export const legacyName = (name) => name.replaceAll("obserp", "BoomBigNose")

export function installedLayout(os, install, legacy) {
  const layout = (path) => legacy ? legacyName(path) : path
  const cli = legacy && os === "linux" ? "boombignose" : layout(platforms[os].cli)
  return { cli: join(install, cli), bundle: join(install, layout(platforms[os].bundle)) }
}

function validateRoutes(routes) {
  if (!Array.isArray(routes) || !routes.every((route) => typeof route === "string" && /^\/[a-z0-9_-]+(?:\/[a-z0-9_-]+)*$/i.test(route))
    || !routes.includes("/dashboard") || !routes.includes("/settings")) {
    throw new Error("Release navigation must contain local routes including dashboard and settings")
  }
  return [...new Set(routes)]
}

export function navigationRoutes(source) {
  if (typeof source !== "string") throw new Error("Release navigation source is required")
  return validateRoutes([...source.matchAll(/href:\s*["']([^"']*)["']/g)].map((match) => match[1]))
}

export function loadReleaseRoutes(path, tag) {
  try {
    const snapshot = JSON.parse(readFileSync(path, "utf8"))
    if (!tag || snapshot?.tag !== tag) throw new Error("Release tag mismatch")
    return validateRoutes(snapshot.routes)
  } catch {
    throw new Error("QA_ROUTES_PATH must contain valid navigation for QA_TAG")
  }
}

export function latestDesktopTag(releases) {
  const release = releases.filter((item) => !item.isDraft && /^boombignose-v[0-9][\w.+-]*$/.test(item.tagName) && Date.parse(item.publishedAt) > 0)
    .sort((a, b) => Date.parse(b.publishedAt) - Date.parse(a.publishedAt))[0]
  if (!release) throw new Error("No published desktop release found")
  return release.tagName
}

export async function verifyChecksum(asset, sums) {
  const name = asset.replaceAll("\\", "/").split("/").pop()
  const hashes = sums.split(/\r?\n/).map((line) => /^([a-fA-F0-9]{64})\s+\*?(.+)$/.exec(line))
    .filter((match) => match && match[2] === name).map((match) => match[1].toLowerCase())
  if (hashes.length !== 1) throw new Error("SHA256SUMS must contain exactly one matching asset")
  const hash = createHash("sha256")
  for await (const chunk of createReadStream(asset)) hash.update(chunk)
  if (hash.digest("hex") !== hashes[0]) throw new Error("Release asset checksum mismatch")
}

// Only fixed summaries enter public logs. Raw output can contain runtime keys or SQL.
export function publicLogTail(raw) {
  return raw.split(/\r?\n/).filter(Boolean).slice(-80).map((line) => {
    if (line === "macOS security assessment failed") return line
    if (/macOS (signature|Gatekeeper)/.test(line)) return line === "macOS Gatekeeper accepted" ? "macOS Gatekeeper accepted" : line === "macOS signature verified" ? "macOS signature verified" : "macOS security assessment failed"
    if (/already in use|EADDRINUSE/i.test(line)) return "Runtime port already in use"
    if (/GLIBC_|glibc/i.test(line)) return "Bundled runtime needs a newer glibc than this operating system"
    if (/initdb|database system is|postgres:/i.test(line)) return "Database initialization failed"
    if (/incomplete|runtime missing|binary.*not found|ENOENT/i.test(line)) return "Bundled runtime file missing"
    if (/private current-user-owned directory|0700\/private ACL|refusing to change unrelated permissions/i.test(line)) return "Runtime data directory is not private"
    if (/unknown command|usage: obserp/i.test(line)) return "Shipped CLI command unavailable"
    if (/ready|started server|listening/i.test(line)) return "Runtime readiness message"
    if (/fatal|panic|error|failed/i.test(line)) return "Runtime error; private details omitted"
    return "Runtime output; private details omitted"
  }).join("\n") + "\n"
}

export async function waitForHealth(baseURL, timeoutMs = 600_000, fetchImpl = fetch, checkOwner = () => {}) {
  const end = Date.now() + timeoutMs
  while (Date.now() < end) {
    checkOwner()
    try {
      const response = await fetchImpl(`${baseURL}/api/health`, { signal: AbortSignal.timeout(5000) })
      if (response.ok) {
        const body = await response.json()
        if (body.ok === true && body.app === "boombignose-erp") { checkOwner(); return }
      }
    } catch { /* Startup can take several minutes on a fresh portable database. */ }
    await new Promise((done) => setTimeout(done, Math.min(2000, Math.max(0, end - Date.now()))))
  }
  throw new Error("Installed ERP health timed out")
}

function run(command, args, options = {}) {
  try {
    return execFileSync(command, args, { encoding: "utf8", stdio: ["ignore", "pipe", "pipe"], ...options })
  } catch {
    throw new Error(`QA command failed: ${command.split(/[\\/]/).pop()}; private output omitted`)
  }
}

async function saveState(root, state) {
  await writeFile(join(root, "state.json"), JSON.stringify(state), { mode: 0o600 })
}

async function logs(root) {
  await mkdir("qa-logs", { recursive: true })
  let raw = ""
  try { if (root) raw = await readFile(join(root, "server.raw.log"), "utf8") } catch { /* Install may have failed before launch. */ }
  const safe = publicLogTail(raw) || "No server output available\n"
  await writeFile("qa-logs/server.log", safe)
  return safe
}

export async function detachMacosMount(mount, runImpl = run) {
  try { runImpl("hdiutil", ["detach", mount]) }
  catch (error) {
    if (runImpl("mount", []).split(/\r?\n/).some(line => line.includes(` on ${mount} (`))) throw error
  }
}

export async function installMacosApp(root, asset, app, install, saveMount, runImpl = run) {
  const mount = join(root, "mount")
  await mkdir(mount, { recursive: true })
  await saveMount(true)
  try {
    runImpl("hdiutil", ["attach", asset, "-readonly", "-nobrowse", "-mountpoint", mount])
    runImpl("ditto", [join(mount, app), join(install, app)])
    try {
      runImpl("codesign", ["--verify", "--deep", "--strict", join(install, app)])
      await appendFile(join(root, "server.raw.log"), "macOS signature verified\n", { mode: 0o600 })
      runImpl("spctl", ["--assess", "--type", "execute", join(install, app)])
      await appendFile(join(root, "server.raw.log"), "macOS Gatekeeper accepted\n")
    } catch {
      await appendFile(join(root, "server.raw.log"), "macOS security assessment failed\n", { mode: 0o600 })
      throw new Error("macOS security assessment failed")
    }
  } finally {
    await detachMacosMount(mount, runImpl)
    await saveMount(false)
  }
}

function assertLauncher(state, cli) {
  if (!state.launcher || launcherIdentity(state.pid, cli) !== state.launcher) throw new Error("Owned QA launcher is no longer running")
}

async function stopProfile(root, state, cli, bundle) {
  await validateProfile(root)
  if (state.launchAttempt && !state.stopped) {
    if (!state.pid) throw new Error("QA launch was interrupted without a process receipt; preserving its profile")
    await assertContained(root, cli)
    await assertContained(root, bundle)
    const current = state.pid ? launcherIdentity(state.pid, cli) : null
    if (current && current !== state.launcher) throw new Error("QA launcher identity changed; refusing to signal it")
    run(cli, ["stop"], { env: launchEnvironment(root, bundle, state.ports), timeout: 30_000 })
    if (current && launcherIdentity(state.pid, cli) === current) {
      if (process.platform === "win32") run("taskkill", ["/PID", String(state.pid), "/F"])
      else process.kill(state.pid, "SIGTERM")
      const deadline = Date.now() + 10_000
      while (launcherIdentity(state.pid, cli) === current) {
        if (Date.now() >= deadline) throw new Error("Owned QA launcher did not stop")
        await new Promise(done => setTimeout(done, 100))
      }
    }
    const deadline = Date.now() + 10_000
    for (;;) {
      try { const release = await reservePorts(state.ports); await release(); break }
      catch (error) {
        if (Date.now() >= deadline) throw error
        await new Promise(done => setTimeout(done, 100))
      }
    }
    state.stopped = true
    await saveState(root, state)
  }
}

async function main() {
  requireHostedRunner(process.env)
  const command = process.argv[2]
  const os = process.env.QA_OS
  if (!Object.hasOwn(platforms, os)) throw new Error("QA_OS must be windows, macos, or linux")
  if ({ windows: "win32", macos: "darwin", linux: "linux" }[os] !== process.platform) throw new Error("QA_OS does not match the runner")
  const platform = platforms[os]
  if (command === "resolve") {
    if (process.env.QA_PRIVATE_DIR) throw new Error("Refusing to reuse a resolved QA run")
    if (!process.env.GITHUB_ENV) throw new Error("GITHUB_ENV is required")
    const root = await createOwnedRoot(process.env)
    await appendFile(process.env.GITHUB_ENV, `QA_PRIVATE_DIR=${root}\n`)
    const repo = process.env.GITHUB_REPOSITORY
    if (!repo) throw new Error("GITHUB_REPOSITORY is required")
    const requested = process.env.QA_REQUESTED_TAG?.trim()
    const tag = requested || latestDesktopTag(JSON.parse(run("gh", ["release", "list", "--repo", repo, "--limit", "1000", "--json", "tagName,isDraft,publishedAt"])))
    if (!/^boombignose-v[0-9][\w.+-]*$/.test(tag)) throw new Error("Tag must identify a boombignose-v desktop release")
    const release = JSON.parse(run("gh", ["release", "view", tag, "--repo", repo, "--json", "isDraft,publishedAt,assets"]))
    if (release.isDraft || !release.publishedAt) throw new Error("QA requires a published release")
    const has = (name) => release.assets.some((item) => item.name === name)
    const wanted = os === "linux" ? [platform.asset, "obserp-linux-amd64.AppImage"] : [platform.asset]
    const asset = [...wanted, ...wanted.map(legacyName)].find(has)
    if (!asset || !has("SHA256SUMS")) throw new Error("Release is missing the OS asset or SHA256SUMS")
    const encoded = run("gh", ["api", "--method", "GET", `repos/${repo}/contents/components/nav.ts`, "-f", `ref=${tag}`, "--jq", ".content"])
    const routes = navigationRoutes(Buffer.from(encoded, "base64").toString("utf8"))
    const routesPath = join(root, "routes.json")
    await writeFile(routesPath, JSON.stringify({ tag, routes }), { mode: 0o600 })
    const ports = await allocatePorts()
    await saveState(root, { tag, asset, legacy: !wanted.includes(asset), os, ports })
    await appendFile(process.env.GITHUB_ENV, `QA_TAG=${tag}\nQA_ROUTES_PATH=${routesPath}\nQA_BASE_URL=http://127.0.0.1:${ports.erp}\n`)
    console.log(`Selected ${tag}: ${asset}`)
    return
  }
  const finishing = ["logs", "stop", "cleanup"].includes(command)
  const root = process.env.QA_PRIVATE_DIR ? await validateOwnedRoot(process.env.QA_PRIVATE_DIR, process.env, finishing) : null
  if (!root) {
    if (!finishing) throw new Error("QA_PRIVATE_DIR is required")
    if (command === "logs") console.log(await logs(null))
    return
  }
  if (command === "logs") { console.log(await logs(root)); return }
  const statePath = join(root, "state.json")
  if (!existsSync(statePath) && finishing) {
    if (command === "cleanup") await removeOwnedRoot(root, process.env)
    return
  }
  const stateFile = await lstat(statePath)
  if (!stateFile.isFile() || stateFile.isSymbolicLink()) throw new Error("QA state must be an owned regular file")
  const state = JSON.parse(await readFile(statePath, "utf8"))
  const assets = [platform.asset, ...(os === "linux" ? ["obserp-linux-amd64.AppImage"] : [])]
  if (state.os !== os || !/^boombignose-v[0-9][\w.+-]*$/.test(state.tag) || ![...assets, ...assets.map(legacyName)].includes(state.asset) || state.legacy !== !assets.includes(state.asset)) throw new Error("Invalid QA release state")
  validatePorts(state.ports)
  const layout = (path) => state.legacy ? legacyName(path) : path
  const install = join(root, "installed")
  const runtime = os === "linux" && state.asset.endsWith(".AppImage") ? join(install, "squashfs-root", "usr", "bin") : install
  const { cli, bundle } = installedLayout(os, runtime, state.legacy)
  if (command === "install") {
    if (state.launchAttempt) throw new Error("Cannot reinstall a launched QA profile")
    const downloads = join(root, "downloads")
    await mkdir(downloads, { recursive: true })
    run("gh", ["release", "download", state.tag, "--repo", process.env.GITHUB_REPOSITORY, "--pattern", state.asset, "--pattern", "SHA256SUMS", "--dir", downloads])
    const asset = join(downloads, state.asset)
    await verifyChecksum(asset, await readFile(join(downloads, "SHA256SUMS"), "utf8"))
    await mkdir(install)
    if (os === "windows") {
      run(asset, ["/S", `/D=${install}`])
    } else if (os === "macos") {
      if (process.arch !== "arm64") throw new Error("macos-latest must be arm64")
      await installMacosApp(root, asset, layout("obserp.app"), install, async mounted => { state.mounted = mounted; await saveState(root, state) })
    } else if (state.asset.endsWith(".tar.gz")) {
      run("tar", ["-xzf", asset, "-C", install])
    } else {
      run("chmod", ["+x", asset])
      run(asset, ["--appimage-extract"], { cwd: install, stdio: "ignore" })
    }
    if (!existsSync(cli) || !existsSync(join(bundle, os === "windows" ? "node.exe" : "node"))) throw new Error("Installed release has no headless CLI or bundle")
    await assertContained(root, cli)
    await assertContained(root, bundle)
    await saveState(root, state)
  } else if (command === "launch") {
    if (state.launchAttempt) throw new Error("Refusing to relaunch an existing QA profile")
    await assertContained(root, cli)
    await assertContained(root, bundle)
    await prepareLaunchProfile(root)
    const env = launchEnvironment(root, bundle, state.ports)
    const release = await reservePorts(state.ports)
    let fd
    try {
      state.launchAttempt = true
      await saveState(root, state)
      fd = openSync(join(root, "server.raw.log"), "a", 0o600)
      // shortcut: the shipped CLI cannot inherit reserved sockets; a handoff race remains until its launch protocol supports them.
      await release()
      const child = spawn(cli, ["serve"], { env, cwd: runtime, detached: true, windowsHide: true, stdio: ["ignore", fd, fd] })
      try {
        await new Promise((done, reject) => { child.once("spawn", done); child.once("error", reject) })
      } catch (error) {
        state.stopped = true
        await saveState(root, state)
        throw error
      }
      state.pid = child.pid
      child.unref()
      await saveState(root, state)
      state.launcher = launcherIdentity(state.pid, cli)
      if (!state.launcher) throw new Error("Cannot verify the new QA launcher")
    } finally { await release(); if (fd !== undefined) closeSync(fd) }
    await saveState(root, state)
  } else if (command === "health") {
    try {
      await waitForHealth(`http://127.0.0.1:${state.ports.erp}`, 600_000, fetch, () => assertLauncher(state, cli))
      assertLauncher(state, cli)
      await validateProfile(root)
      await assertContained(root, join(root, "data"))
    }
    catch (error) { console.log(await logs(root)); throw error }
    console.log("Installed ERP health passed")
  } else if (command === "stop" || command === "cleanup") {
    await stopProfile(root, state, cli, bundle)
    if (state.mounted) {
      await detachMacosMount(join(root, "mount"))
      state.mounted = false
      await saveState(root, state)
    }
    if (command === "cleanup") await removeOwnedRoot(root, process.env)
  } else throw new Error("Unknown QA lifecycle command")
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  main().catch(() => { console.error("Installed release QA failed; private details omitted"); process.exitCode = 1 })
}
