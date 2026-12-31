import { createServer } from "node:net"
import { lstat, mkdir, mkdtemp, readFile, readlink, realpath, rm, writeFile } from "node:fs/promises"
import { basename, dirname, isAbsolute, join, relative, resolve, toNamespacedPath } from "node:path"
import { execFileSync } from "node:child_process"

const services = ["erp", "api", "auth", "rest", "pg", "model"]
// The owner's installs: desktop 3100, dev 3200/3443, demo 3210/54331, PostgreSQL prod 54329, dev 54429, demo 54339, and their services.
const reserved = new Set([3100, 3200, 3210, 3443, 5432, 11434, 54321, 54323, 54324, 54325, 54329, 54331, 54339, 54429])
export const reservedPort = port => reserved.has(port)

export function requireHostedRunner(env) {
  if (env.GITHUB_ACTIONS !== "true" || env.RUNNER_ENVIRONMENT !== "github-hosted" || !env.RUNNER_TEMP) {
    throw new Error("Installed-app execution requires a disposable GitHub-hosted runner")
  }
}

function owner(env) {
  if (!/^\d+$/.test(env.GITHUB_RUN_ID ?? "") || !/^\d+$/.test(env.GITHUB_RUN_ATTEMPT ?? "") || !/^(macos|windows|linux)$/.test(env.QA_OS ?? "")) {
    throw new Error("QA requires a run identity and platform")
  }
  return `${env.GITHUB_RUN_ID}:${env.GITHUB_RUN_ATTEMPT}:${env.QA_OS}`
}

async function info(path) {
  try { return await lstat(path) }
  catch (error) { if (error.code === "ENOENT") return null; throw error }
}

export async function createOwnedRoot(env) {
  requireHostedRunner(env)
  const identity = owner(env)
  const parent = await realpath(env.RUNNER_TEMP)
  if (/\s/.test(parent)) throw new Error("QA requires runner temporary storage without spaces")
  const root = await mkdtemp(join(parent, "obserp-qa-"))
  await writeFile(join(root, ".qa-owner"), identity, { mode: 0o600, flag: "wx" })
  return root
}

export async function validateOwnedRoot(root, env, allowMissing = false) {
  requireHostedRunner(env)
  const identity = owner(env)
  const parent = await realpath(env.RUNNER_TEMP)
  if (typeof root !== "string" || dirname(root) !== parent || !/^obserp-qa-[\w-]+$/.test(basename(root))) {
    throw new Error("QA root must be an owned direct child of runner temporary storage")
  }
  const stat = await info(root)
  if (!stat && allowMissing) return null
  if (!stat?.isDirectory() || stat.isSymbolicLink() || await realpath(root) !== root) throw new Error("QA root cannot be reused or symlinked")
  if (process.platform !== "win32" && (stat.uid !== process.getuid() || (stat.mode & 0o077) !== 0)) throw new Error("QA root must be private and current-user-owned")
  const marker = await info(join(root, ".qa-owner"))
  if (!marker?.isFile() || marker.isSymbolicLink() || await readFile(join(root, ".qa-owner"), "utf8") !== identity) {
    throw new Error("QA root ownership does not match this run")
  }
  return root
}

export async function assertContained(root, path) {
  const actual = await realpath(path)
  const child = relative(root, actual)
  if (!child || isAbsolute(child) || child === ".." || child.startsWith(`..${process.platform === "win32" ? "\\" : "/"}`) || resolve(root, child) !== actual) {
    throw new Error("QA runtime path escapes its owned directory")
  }
  return actual
}

export async function prepareLaunchProfile(root) {
  for (const name of ["home", "data", "data.secrets"]) {
    if (await info(join(root, name))) throw new Error("Refusing to reuse an existing QA profile")
  }
  const home = join(root, "home")
  await mkdir(home, { mode: 0o700 })
  await mkdir(join(home, "tmp"), { mode: 0o700 })
  // The shipped app must create data itself to apply its private Windows ACL.
  return { home, data: join(root, "data"), filesRoot: join(root, "data", "attachments") }
}

export async function validateProfile(root) {
  for (const name of ["home", "data", "data.secrets", "data/attachments"]) {
    const path = join(root, name)
    const stat = await info(path)
    if (stat && (!stat.isDirectory() || stat.isSymbolicLink() || await realpath(path) !== path)) {
      throw new Error("QA profile cannot contain redirected directories")
    }
  }
}

function close(server) {
  return new Promise((done, reject) => server.close(error => error ? reject(error) : done()))
}

function listen(port) {
  const server = createServer(socket => socket.destroy())
  return new Promise((done, reject) => {
    server.once("error", () => reject(new Error("QA port is unavailable; no existing service was stopped")))
    server.listen({ host: "127.0.0.1", port, exclusive: true }, () => done(server))
  })
}

export function validatePorts(ports) {
  const values = services.map(name => ports?.[name])
  if (values.some(port => !Number.isInteger(port) || port < 1024 || port > 65535 || reserved.has(port)) || new Set(values).size !== services.length) {
    throw new Error("QA requires six distinct non-reserved ports")
  }
}

export async function reservePorts(ports) {
  validatePorts(ports)
  const servers = []
  try {
    for (const name of services) servers.push(await listen(ports[name]))
  } catch (error) {
    await Promise.all(servers.map(close))
    throw error
  }
  let released = false
  return async () => {
    if (released) return
    released = true
    await Promise.all(servers.map(close))
  }
}

/** A free loopback port in [min, max), never one of the owner's installs or one in `avoid`. */
export async function freePort(min, max, avoid = []) {
  for (let attempt = 0; attempt < 200; attempt++) {
    const port = min + Math.floor(Math.random() * (max - min))
    if (reserved.has(port) || avoid.includes(port)) continue
    try { await close(await listen(port)); return port } catch {}
  }
  throw new Error(`No free port in ${min}-${max - 1}`)
}

export async function allocatePorts() {
  const servers = []
  const ports = {}
  try {
    for (const name of services) {
      let server
      do {
        server = await listen(0)
        if (reserved.has(server.address().port)) { await close(server); server = null }
      } while (!server)
      servers.push(server)
      ports[name] = server.address().port
    }
    return ports
  } finally { await Promise.all(servers.map(close)) }
}

export function launchEnvironment(root, bundle, ports, parent = process.env) {
  validatePorts(ports)
  const home = join(root, "home")
  const env = Object.fromEntries(Object.entries(parent).filter(([key]) => /^(path|systemroot|windir|comspec|lang|lc_all)$/i.test(key)))
  return Object.assign(env, {
    HOME: home, USERPROFILE: home, APPDATA: join(home, "appdata"), LOCALAPPDATA: join(home, "localappdata"),
    XDG_CONFIG_HOME: join(home, "config"), XDG_CACHE_HOME: join(home, "cache"), XDG_DATA_HOME: join(home, "share"),
    TMPDIR: join(home, "tmp"), TEMP: join(home, "tmp"), TMP: join(home, "tmp"),
    OLLAMA_MODELS: join(home, "models"), OLLAMA_HOST: `127.0.0.1:${ports.model}`, OLLAMA_NO_CLOUD: "1",
    OBSERP_BUNDLE: bundle, OBSERP_DATA: join(root, "data"), OBSERP_FILES_ROOT: join(root, "data", "attachments"),
    OBSERP_ERP_URL: `http://127.0.0.1:${ports.erp}`, OBSERP_API_PORT: String(ports.api), OBSERP_AUTH_PORT: String(ports.auth),
    OBSERP_REST_PORT: String(ports.rest), OBSERP_PG_PORT: String(ports.pg), OBSERP_ALLOW_SIGNUP: "1",
  })
}

export function launcherIdentity(pid, cli, platform = process.platform, exec = execFileSync) {
  if (!Number.isSafeInteger(pid) || pid <= 1) throw new Error("Invalid QA launcher PID")
  try {
    if (platform === "win32") {
      const script = `$p = Get-CimInstance Win32_Process -Filter 'ProcessId = ${pid}'; if ($p) { @{ path = $p.ExecutablePath; created = $p.CreationDate.ToUniversalTime().ToString('o') } | ConvertTo-Json -Compress }`
      const text = exec("powershell.exe", ["-NoProfile", "-NonInteractive", "-Command", script], { encoding: "utf8", timeout: 5000, stdio: ["ignore", "pipe", "pipe"] }).trim()
      if (!text) return null
      const identity = JSON.parse(text)
      return identity.path?.toLowerCase() === cli.toLowerCase() && identity.created ? JSON.stringify({ path: identity.path.toLowerCase(), created: identity.created }) : null
    }
    const identity = exec("ps", ["-ww", "-p", String(pid), "-o", "lstart=", "-o", "command="], { encoding: "utf8", timeout: 5000, stdio: ["ignore", "pipe", "pipe"] }).trim()
    return identity.endsWith(` ${cli} serve`) ? identity : null
  } catch (error) {
    if (error.status === 1) return null
    throw new Error("Cannot verify QA launcher identity")
  }
}

export async function removeOwnedRoot(root, env, workspace = process.cwd()) {
  if (!await validateOwnedRoot(root, env, true)) return
  const link = join(workspace, "node_modules")
  if ((await info(link))?.isSymbolicLink()) {
    const target = resolve(dirname(link), await readlink(link))
    if (toNamespacedPath(target) === toNamespacedPath(join(root, "tools", "node_modules"))) await rm(link)
  }
  await rm(root, { recursive: true })
}
