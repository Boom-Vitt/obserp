import { spawn } from "node:child_process"
import { createHash, randomBytes } from "node:crypto"
import { constants } from "node:fs"
import { access, cp, lstat, mkdir, mkdtemp, open, readdir, readFile, realpath, rm, writeFile } from "node:fs/promises"
import net from "node:net"
import { tmpdir } from "node:os"
import { isAbsolute, join, resolve } from "node:path"
import { fileURLToPath } from "node:url"

const resultPath = ".local-stack/backup-drill-result.json"
const fixture = `
CREATE ROLE drill_reader NOLOGIN;
CREATE SCHEMA drill;
CREATE TABLE drill.accounts (id integer PRIMARY KEY, label text NOT NULL);
CREATE TABLE drill.entries (account_id integer REFERENCES drill.accounts, amount bigint, note text);
CREATE TABLE drill.empty (id integer);
CREATE TABLE drill.events (id integer PRIMARY KEY, recorded_at timestamptz NOT NULL);
INSERT INTO drill.accounts VALUES (1, 'Synthetic north'), (2, 'Synthetic south');
INSERT INTO drill.entries VALUES (1, 9007199254740993, NULL), (1, 9007199254740993, NULL), (2, -300, 'Synthetic adjustment');
INSERT INTO drill.events VALUES (1, clock_timestamp());
GRANT USAGE ON SCHEMA drill TO drill_reader;
GRANT SELECT ON ALL TABLES IN SCHEMA drill TO drill_reader;
`

function sha256(value) {
  return createHash("sha256").update(JSON.stringify(value)).digest("hex")
}

export function fingerprintTables(tables) {
  return tables.map(({ schema, name, rows }) => ({
    table: `${schema}.${name}`,
    count: rows.length,
    sha256: sha256([...rows].sort()),
  })).sort((a, b) => a.table.localeCompare(b.table))
}

export function compareSnapshots(before, after) {
  if (JSON.stringify(before) !== JSON.stringify(after)) throw new Error("verification")
}

function aggregate(snapshot) {
  return { tables: snapshot.length, rows: snapshot.reduce((sum, table) => sum + table.count, 0), sha256: sha256(snapshot) }
}

export function requireHostedRunner(env) {
  if (env.GITHUB_ACTIONS !== "true" || env.CI !== "true" || env.RUNNER_ENVIRONMENT !== "github-hosted" || env.RUNNER_OS !== "Linux") {
    throw new Error("safety")
  }
}

// Child output stays private unless `visible` (build and browser logs, fake data only).
export function runCommand(binary, args, { input, timeout = 120_000, visible = false, ...options } = {}) {
  return new Promise((done, fail) => {
    const child = spawn(binary, args, { ...options, timeout, stdio: ["pipe", visible ? "inherit" : "pipe", visible ? "inherit" : "pipe"] })
    let stdout = ""
    child.stdout?.setEncoding("utf8").on("data", part => { stdout += part })
    child.stderr?.resume()
    child.once("error", () => fail(new Error("command failed")))
    child.once("close", code => code === 0 ? done(stdout) : fail(new Error("command failed")))
    child.stdin.on("error", () => fail(new Error("command failed")))
    child.stdin.end(input)
  })
}

async function unusedPort() {
  const server = net.createServer()
  await new Promise((done, fail) => {
    server.once("error", fail)
    server.listen(0, "127.0.0.1", done)
  })
  const port = server.address().port
  await new Promise((done, fail) => server.close(error => error ? fail(error) : done()))
  return port
}

async function postgresBin() {
  const root = "/usr/lib/postgresql"
  const versions = (await readdir(root)).filter(version => /^\d+$/.test(version)).sort((a, b) => Number(b) - Number(a))
  for (const version of versions) {
    const directory = join(root, version, "bin")
    try {
      await Promise.all(["initdb", "pg_ctl", "psql", "pg_dump", "pg_restore"].map(name => access(join(directory, name))))
      return directory
    } catch { continue }
  }
  throw new Error("tools")
}

const quote = name => `"${name.replaceAll('"', '""')}"`

export async function runDrill({ env = process.env, command = runCommand, binDirectory, reportPath = resultPath } = {}) {
  const report = { version: 1, scope: "synthetic-cli-database", status: "failed", stage: "safety", timings_ms: {}, rto_ms: null, rpo_ms: null }
  let root
  let data
  let pgBin
  let childEnv
  let clusterMayBeRunning = false
  let stage = "safety"
  const started = performance.now()
  const step = async (name, work) => {
    stage = name
    const begin = performance.now()
    try { return await work() }
    finally { report.timings_ms[name] = Math.round(performance.now() - begin) }
  }
  try {
    requireHostedRunner(env)
    await step("setup", async () => {
      pgBin = binDirectory ?? await postgresBin()
      root = await mkdtemp(join(tmpdir(), "obserp-backup-drill-"))
      data = join(root, "pg")
      const secrets = data + ".secrets"
      await Promise.all([mkdir(secrets, { mode: 0o700 }), mkdir(join(root, "home"), { mode: 0o700 }), mkdir(join(root, "backups"), { mode: 0o700 })])
      const values = Object.fromEntries(["admin", "auth", "rest"].map(name => [name, randomBytes(32).toString("hex")]))
      await Promise.all(Object.entries(values).map(([name, value]) => writeFile(join(secrets, `${name}.password`), value + "\n", { mode: 0o600 })))
      const port = await unusedPort()
      const passfile = join(root, "drill.pgpass")
      await writeFile(passfile, `127.0.0.1:${port}:*:boombignose:${values.admin}\n`, { mode: 0o600 })
      childEnv = { PATH: env.PATH, LC_ALL: "C", HOME: join(root, "home"), PGPASSFILE: passfile, PGHOST: "127.0.0.1", PGPORT: String(port), PGUSER: "boombignose", OBSERP_DATA: data, OBSERP_PG_PORT: String(port), OBSERP_PG_BIN: pgBin }
      await command(join(pgBin, "initdb"), ["-D", data, "-U", "boombignose", "--auth-local=scram-sha-256", "--auth-host=scram-sha-256", "--encoding=UTF8", "--locale=C", `--pwfile=${join(secrets, "admin.password")}`], { env: childEnv })
      clusterMayBeRunning = true
      await command(join(pgBin, "pg_ctl"), ["-D", data, "-l", join(root, "server.log"), "-w", "-o", `-c listen_addresses=127.0.0.1 -c port=${port} -c unix_socket_directories=`, "start"], { env: childEnv })
    })
    const sql = (database, query) => command(join(pgBin, "psql"), ["--no-password", "--no-psqlrc", "--set=ON_ERROR_STOP=1", "--tuples-only", "--no-align", `--dbname=${database}`, "--command", query], { env: childEnv })
    const snapshot = async () => {
      const tables = JSON.parse(await sql("boombignose", "SELECT coalesce(json_agg(json_build_object('schema', n.nspname, 'name', c.relname) ORDER BY n.nspname, c.relname), '[]'::json) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE c.relkind = 'r' AND n.nspname !~ '^pg_' AND n.nspname <> 'information_schema'"))
      for (const table of tables) {
        table.rows = JSON.parse(await sql("boombignose", `SELECT coalesce(json_agg(to_jsonb(t)::text), '[]'::json) FROM ${quote(table.schema)}.${quote(table.name)} t`))
      }
      return fingerprintTables(tables)
    }
    await step("seed", async () => {
      await sql("postgres", "CREATE DATABASE boombignose")
      await sql("boombignose", fixture)
    })
    const before = await step("snapshot", snapshot)
    report.before = aggregate(before)
    const latestBefore = Date.parse((await sql("boombignose", "SELECT max(recorded_at) FROM drill.events")).trim())
    if (!Number.isFinite(latestBefore)) throw new Error("snapshot")
    const cli = join(env.RUNNER_TEMP, "backup-drill-cli")
    const url = `postgresql://boombignose@127.0.0.1:${childEnv.PGPORT}/boombignose`
    const input = randomBytes(32).toString("hex") + "\n"
    await step("backup", () => command(cli, ["backup", "export", "--passphrase-stdin", "--url", url, "--dir", join(root, "backups")], { env: childEnv, input }))
    const dumps = (await readdir(join(root, "backups"))).filter(name => name.endsWith(".dump.age"))
    if (dumps.length !== 1) throw new Error("backup")
    const recoveryStarted = performance.now()
    await step("wipe", async () => {
      await sql("postgres", "DROP DATABASE boombignose")
      await sql("postgres", "CREATE DATABASE boombignose TEMPLATE template0")
    })
    await step("restore", () => command(cli, ["backup", "restore", "--passphrase-stdin", "--url", url, "--file", join(root, "backups", dumps[0])], { env: childEnv, input }))
    await step("verify", async () => {
      const after = await snapshot()
      report.after = aggregate(after)
      compareSnapshots(before, after)
      const latestAfter = Date.parse((await sql("boombignose", "SELECT max(recorded_at) FROM drill.events")).trim())
      if (!Number.isFinite(latestAfter) || latestAfter !== latestBefore) throw new Error("verification")
      report.rpo_ms = latestBefore - latestAfter
    })
    report.rto_ms = Math.round(performance.now() - recoveryStarted)
    report.status = "passed"
    stage = "complete"
  } catch {
    report.status = "failed"
  } finally {
    if (clusterMayBeRunning) {
      try {
        await command(join(pgBin, "pg_ctl"), ["-D", data, "-m", "immediate", "-w", "stop"], { env: childEnv })
        clusterMayBeRunning = false
      } catch {
        report.status = "failed"
        stage = "cleanup"
      }
    }
    if (root && !clusterMayBeRunning) {
      try { await rm(root, { recursive: true, force: true }) }
      catch { report.status = "failed"; stage = "cleanup" }
    }
    report.stage = stage
    report.timings_ms.total = Math.round(performance.now() - started)
    await mkdir(resolve(reportPath, ".."), { recursive: true })
    await writeFile(reportPath, JSON.stringify(report, null, 2) + "\n")
  }
  return report
}

const outsiderEmail = "drill-outsider@example.invalid"
const outsiderSql = password => `
INSERT INTO auth.users (instance_id, id, aud, role, email, encrypted_password, email_confirmed_at, raw_app_meta_data, raw_user_meta_data, created_at, updated_at, confirmation_token, recovery_token, email_change_token_new, email_change)
VALUES ('00000000-0000-0000-0000-000000000000', 'd0000000-0000-4000-8000-000000000204', 'authenticated', 'authenticated', '${outsiderEmail}', crypt('${password}', gen_salt('bf')), now(), '{"provider":"email","providers":["email"]}', '{"full_name":"Drill outsider"}', clock_timestamp(), clock_timestamp(), '', '', '', '');
INSERT INTO auth.identities (id, user_id, provider_id, identity_data, provider, last_sign_in_at, created_at, updated_at)
VALUES (gen_random_uuid(), 'd0000000-0000-4000-8000-000000000204', 'd0000000-0000-4000-8000-000000000204', '{"sub":"d0000000-0000-4000-8000-000000000204","email":"${outsiderEmail}","email_verified":true}', 'email', now(), now(), now());
`

const nativeResultPath = ".local-stack/backup-drill-native-result.json"
const nativeRuntime = ["postgres"]
const nativeTools = ["obserpd", "postgres/bin/postgres", "postgres/bin/initdb", "postgres/bin/pg_ctl", "postgres/bin/psql", "postgres/bin/pg_dump", "postgres/bin/pg_restore"]
const clone = { recursive: true, verbatimSymlinks: true, mode: constants.COPYFILE_FICLONE }
// The Vite SPA build (.github/scripts/build-standalone.sh) embedded into obserpd at compile time.
const nativeBuildEnv = { NODE_OPTIONS: "--max-old-space-size=4096", BBN_EDITION: "community" }
// Seeding through SQL is not a public signup, so it names the seeded owner
// machine operator, as the first signup of an install would be.
const operatorSql = "UPDATE private.installation_bootstrap SET operator_user_id = 'b0000000-0000-0000-0000-000000000001' WHERE singleton;"
// Per-table count and SHA-256 of sorted complete row JSON, plus one SHA-256 of
// every relation's owner and effective ACL. Security events from the export's
// own record on are left out: the export records it after its dump, and the
// restore records one after replacing the database.
const nativeFingerprintSql = cutoff => `
CREATE FUNCTION pg_temp.drill_fingerprint(cutoff timestamptz) RETURNS jsonb LANGUAGE plpgsql AS $f$
DECLARE t record; n bigint; h text; tables jsonb := '[]'; acl text;
BEGIN
  FOR t IN SELECT ns.nspname AS s, c.relname AS r FROM pg_class c JOIN pg_namespace ns ON ns.oid = c.relnamespace
    WHERE c.relkind IN ('r', 'p') AND ns.nspname !~ '^pg_' AND ns.nspname <> 'information_schema' ORDER BY 1, 2 LOOP
    EXECUTE format('SELECT count(*), encode(sha256(convert_to(coalesce(string_agg(x, E''\\n'' ORDER BY x COLLATE "C"), ''''), ''UTF8'')), ''hex'') FROM (SELECT to_jsonb(t)::text AS x FROM %I.%I t %s) q', t.s, t.r,
      CASE WHEN t.s = 'public' AND t.r = 'security_events' THEN format('WHERE created_at < %L', cutoff) ELSE '' END) INTO n, h;
    tables := tables || jsonb_build_object('table', t.s || '.' || t.r, 'count', n, 'sha256', h);
  END LOOP;
  SELECT encode(sha256(convert_to(string_agg(c.oid::regclass::text || ' ' || pg_get_userbyid(c.relowner) || ' ' || coalesce(c.relacl, acldefault(CASE c.relkind WHEN 'S' THEN 's' ELSE 'r' END::"char", c.relowner))::text, E'\\n' ORDER BY c.oid::regclass::text COLLATE "C"), 'UTF8')), 'hex') INTO acl
    FROM pg_class c JOIN pg_namespace ns ON ns.oid = c.relnamespace WHERE ns.nspname !~ '^pg_' AND ns.nspname <> 'information_schema';
  RETURN jsonb_build_object('tables', tables, 'acl', acl);
END $f$;
SELECT pg_temp.drill_fingerprint('${cutoff}');
`

// A portable bundle the drill copies. An installed application is refused; the
// drill never reads an existing profile or inherits its settings.
export async function nativeBundleSource(env, platform = process.platform) {
  if (platform !== "darwin" && platform !== "linux") throw new Error("safety")
  const raw = env.BACKUP_DRILL_NATIVE_BUNDLE
  if (!raw || !isAbsolute(raw)) throw new Error("safety")
  let source
  try {
    source = await realpath(raw)
    await Promise.all(nativeTools.map(tool => access(join(source, tool), constants.X_OK)))
  } catch { throw new Error("safety") }
  for (const installed of ["/Applications", env.HOME && join(resolve(env.HOME), "Applications")]) {
    if (installed && (source === installed || source.startsWith(installed + "/"))) throw new Error("safety")
  }
  return source
}

// Every directory and object under an attachment root, with its mode, size and SHA-256.
export async function attachmentManifest(root) {
  const entries = []
  const walk = async (directory, prefix) => {
    for (const name of (await readdir(directory)).sort()) {
      const path = join(directory, name)
      const relative = prefix + name
      const info = await lstat(path)
      if (info.isDirectory()) {
        entries.push({ path: relative + "/", mode: info.mode & 0o777 })
        await walk(path, relative + "/")
      } else if (info.isFile()) {
        entries.push({ path: relative, mode: info.mode & 0o777, size: info.size, sha256: createHash("sha256").update(await readFile(path)).digest("hex") })
      } else throw new Error("attachments")
    }
  }
  await walk(root, "")
  return entries
}

function aggregateFiles(manifest) {
  const files = manifest.filter(entry => entry.sha256)
  return { objects: files.length, bytes: files.reduce((sum, file) => sum + file.size, 0), sha256: sha256(manifest) }
}

// Every attachment row must have its object, and the restore must have some to prove.
export function requireAttachmentObjects(rows, manifest) {
  if (!rows.length || rows.some(row => !manifest.some(entry => entry.path === row.id && entry.size === row.size))) throw new Error("verification")
}

async function unusedPorts(count) {
  const servers = []
  try {
    for (let index = 0; index < count; index++) {
      const server = net.createServer()
      await new Promise((done, fail) => { server.once("error", fail); server.listen(0, "127.0.0.1", done) })
      servers.push(server)
    }
    return servers.map(server => server.address().port)
  } finally {
    await Promise.all(servers.map(server => new Promise(done => server.close(done))))
  }
}

// The shipped supervisor in the foreground, as the desktop runs it. Its output
// stays in a private log inside the drill's temporary folder.
export async function startServe(cli, env, log) {
  const output = await open(log, "a", 0o600)
  let child
  try { child = spawn(cli, ["serve"], { env, stdio: ["ignore", output.fd, output.fd] }) }
  finally { await output.close() }
  const exited = new Promise(done => { child.once("exit", () => done()); child.once("error", () => done()) })
  return {
    exited,
    stop: async () => {
      if (child.exitCode === null && child.signalCode === null) child.kill("SIGTERM")
      const stopped = await Promise.race([exited.then(() => true), new Promise(done => setTimeout(done, 90_000, false))])
      if (!stopped) throw new Error("cleanup")
    },
  }
}

export async function runNativeDrill({ env = process.env, command = runCommand, serve = startServe, fetchImpl = fetch, sleep = ms => new Promise(done => setTimeout(done, ms)), exercise = async () => { throw new Error("native drill exercise driver not configured") }, root, reportPath = nativeResultPath } = {}) {
  const report = { version: 1, scope: "synthetic-native-profile", status: "failed", stage: "safety", timings_ms: {}, rto_ms: null, rpo_ms: null }
  let stage = "safety"
  let temp
  let cli
  let running
  const started = performance.now()
  const step = async (name, work) => {
    stage = name
    const begin = performance.now()
    try { return await work() }
    finally { report.timings_ms[name] = Math.round(performance.now() - begin) }
  }
  const run = (binary, args, options = {}) => command(binary, args, { env, cwd: root, ...options })
  try {
    root = await realpath(root ?? process.cwd())
    const source = await nativeBundleSource(env)
    // A developer's .env.local would be inlined into the build the bundle ships.
    if (await access(join(root, ".env.local")).then(() => true, () => false)) throw new Error("safety")
    const parent = await realpath(tmpdir())
    if (/\s/.test(parent)) throw new Error("safety")
    let bundle, archive, statePath
    await step("setup", async () => {
      temp = await mkdtemp(join(parent, "obserp-native-drill-"))
      for (const name of ["home", "home/tmp", "archive", "cli", "drill", "source", "target"]) await mkdir(join(temp, name), { mode: 0o700 })
      cli = join(temp, "cli", "obserp-cli")
      bundle = join(temp, "bundle")
      archive = join(temp, "archive")
      statePath = join(temp, "state.json")
      await run("go", ["build", "-o", cli, "./cmd/obserp-cli"], { cwd: join(root, "obserp"), timeout: 600_000 })
    })
    // Not recovery time: an install ships an already built app.
    await step("build", () => run("pnpm", ["build"], { env: { ...env, ...nativeBuildEnv }, timeout: 1_200_000, visible: true }))
    // Same layout as a slim installed bundle: copied PostgreSQL, this checkout's migrations, and obserpd embedding the Vite build.
    await step("assemble", async () => {
      await access(join(root, "obserp", "internal", "kernel", "uidist", "index.html"))
      for (const part of nativeRuntime) await cp(join(source, part), join(bundle, part), clone)
      const migrations = join(bundle, "postgres", "migrations")
      await rm(migrations, { recursive: true, force: true })
      await mkdir(migrations)
      for (const name of (await readdir(join(root, "db", "migrations"))).filter(name => name.endsWith(".sql"))) {
        await cp(join(root, "db", "migrations", name), join(migrations, name))
      }
      await cp(join(root, "packaging", "postgres", "prelude-after-auth.sql"), join(bundle, "postgres", "prelude-after-auth.sql"))
      await run("go", ["build", "-o", join(bundle, "obserpd"), "./cmd/obserpd"], { cwd: join(root, "obserp"), timeout: 600_000 })
    })
    const lib = join(bundle, "postgres", "lib")
    const install = async name => {
      const data = join(temp, name, "pg")
      const [erp, api, auth, rest, pg, localAuth] = await unusedPorts(6)
      const baseURL = `http://127.0.0.1:${erp}`
      // Only the drill's own profile and ports; nothing from the caller's environment.
      const serveEnv = {
        PATH: env.PATH, HOME: join(temp, "home"), TMPDIR: join(temp, "home", "tmp"), LANG: "en_US.UTF-8",
        OBSERP_BUNDLE: bundle, OBSERP_DATA: data, OBSERP_ERP_URL: baseURL,
        OBSERP_API_PORT: String(api), OBSERP_AUTH_PORT: String(auth), OBSERP_REST_PORT: String(rest),
        OBSERP_PG_PORT: String(pg), OBSERP_LOCAL_AUTH_PORT: String(localAuth),
        OBSERP_LOCAL_MODELS: "0", OLLAMA_HOST: "127.0.0.1:1", OBSERP_ALLOW_SIGNUP: "1",
      }
      running = { ...await serve(cli, serveEnv, join(temp, `${name}.log`)), env: serveEnv }
      let exited = false
      running.exited.then(() => { exited = true })
      for (let attempt = 0; ; attempt++) {
        if (exited || attempt >= 300) throw new Error("install")
        const body = await fetchImpl(`${baseURL}/api/health`, { signal: AbortSignal.timeout(5000) }).then(response => response.ok ? response.json() : null).catch(() => null)
        if (body?.ok === true && body.app === "boombignose-erp") break
        await sleep(2000)
      }
      const pgpass = join(temp, `${name}.pgpass`)
      const password = (await readFile(`${data}.secrets/admin.password`, "utf8")).trim()
      await writeFile(pgpass, `127.0.0.1:${pg}:boombignose:boombignose:${password}\n`, { mode: 0o600 })
      const psql = sql => run(join(bundle, "postgres", "bin", "psql"), ["--no-password", "--no-psqlrc", "--quiet", "--set=ON_ERROR_STOP=1", "--tuples-only", "--no-align", "--host=127.0.0.1", `--port=${pg}`, "--username=boombignose", "--dbname=boombignose", "--file=-"], {
        input: sql, env: { PATH: env.PATH, LC_ALL: "C", PGPASSFILE: pgpass, DYLD_LIBRARY_PATH: lib, LD_LIBRARY_PATH: lib },
      })
      return { data, baseURL, psql }
    }
    // SIGTERM stops everything the supervisor started; `stop` then confirms for this profile only.
    const shutdown = async () => {
      await running.stop()
      await run(cli, ["stop"], { env: running.env, timeout: 120_000 })
      running = undefined
    }
    const browser = (phase, baseURL) => exercise({ phase, baseURL, statePath, outputDir: join(temp, "drill") })
    const latestWrite = async target => Math.round(Number((await target.psql("SELECT extract(epoch FROM max(greatest(created_at, updated_at))) FROM auth.users")).trim()) * 1000)

    const original = await step("install", () => install("source"))
    const outsiderPassword = randomBytes(24).toString("hex")
    await step("seed", async () => {
      await original.psql(await readFile(join(root, "db", "seed.sql"), "utf8") + outsiderSql(outsiderPassword) + operatorSql)
      await writeFile(statePath, JSON.stringify({
        passphrase: randomBytes(24).toString("hex"),
        archive,
        outsider: { email: outsiderEmail, password: outsiderPassword },
        operator: { email: "drill-operator@example.invalid", password: `Drill-${randomBytes(16).toString("hex")}!` },
        factors: {},
        attachments: [],
      }), { mode: 0o600 })
    })
    // In the browser: enrol authenticators, attach files, export from Settings.
    await step("backup", () => browser("source", original.baseURL))
    let cutoff
    const before = await step("snapshot", async () => {
      // Nothing may be recorded after the dump but the export's own event.
      cutoff = (await original.psql("SELECT max(created_at) FROM public.security_events WHERE source = 'backup' AND event = 'export' AND outcome = 'success'")).trim()
      if (!/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}(\.\d+)?[+-]\d{2}(:\d{2})?$/.test(cutoff) || (await original.psql(`SELECT count(*) FROM public.security_events WHERE created_at >= '${cutoff}'`)).trim() !== "1") throw new Error("snapshot")
      return { database: JSON.parse(await original.psql(nativeFingerprintSql(cutoff))), files: await attachmentManifest(join(original.data, "attachments")), latest: await latestWrite(original) }
    })
    report.before = { ...aggregate(before.database.tables), acl_sha256: before.database.acl }
    report.attachments = { before: aggregateFiles(before.files) }
    if (!Number.isFinite(before.latest)) throw new Error("snapshot")
    // The documented full cold backup of attachment bytes: stop, then archive.
    await step("cold-backup", async () => {
      await shutdown()
      await run("tar", ["-cf", join(archive, "attachments.tar"), "-C", original.data, "attachments"])
    })
    const recoveryStarted = performance.now()
    // The original profile is lost: database, attachments, credentials and keys.
    await step("wipe", () => rm(join(temp, "source"), { recursive: true }))
    const fresh = await step("reinstall", () => install("target"))
    // In the browser: the fresh install's first account restores in Settings.
    await step("restore", () => browser("restore", fresh.baseURL))
    await step("files", () => run("tar", ["-xpf", join(archive, "attachments.tar"), "-C", fresh.data]))
    await step("verify", async () => {
      const database = JSON.parse(await fresh.psql(nativeFingerprintSql(cutoff)))
      report.after = { ...aggregate(database.tables), acl_sha256: database.acl }
      compareSnapshots(before.database, database)
      const files = await attachmentManifest(join(fresh.data, "attachments"))
      report.attachments.after = aggregateFiles(files)
      compareSnapshots(before.files, files)
      requireAttachmentObjects(JSON.parse(await fresh.psql("SELECT coalesce(json_agg(json_build_object('id', id, 'size', size)), '[]') FROM public.record_attachments")), files)
      const latest = await latestWrite(fresh)
      if (latest !== before.latest) throw new Error("verification")
      report.rpo_ms = before.latest - latest
    })
    // In the browser: restored sign-in, authenticators, roles and attachment downloads.
    await step("app", () => browser("verify", fresh.baseURL))
    report.rto_ms = Math.round(performance.now() - recoveryStarted)
    report.status = "passed"
    stage = "complete"
  } catch {
    report.status = "failed"
  } finally {
    if (running) {
      try {
        await running.stop()
        await command(cli, ["stop"], { env: running.env, cwd: root, timeout: 120_000 })
        running = undefined
      } catch { report.status = "failed"; stage = "cleanup" }
    }
    // A stack that may still be running keeps its private folder; fake data only.
    if (temp && !running) {
      try { await rm(temp, { recursive: true, force: true }) }
      catch { report.status = "failed"; stage = "cleanup" }
    }
    report.stage = stage
    report.timings_ms.total = Math.round(performance.now() - started)
    const path = resolve(root ?? ".", reportPath)
    await mkdir(resolve(path, ".."), { recursive: true })
    await writeFile(path, JSON.stringify(report, null, 2) + "\n")
  }
  return report
}

export function shouldReportFailure({ eventName, ref, result }) {
  return result === "failure" && ref === "refs/heads/main" && ["schedule", "workflow_dispatch"].includes(eventName)
}

export async function reportFailure(github, context) {
  const marker = "<!-- backup-recovery-drill-204 -->"
  const issues = await github.paginate(github.rest.issues.listForRepo, { ...context.repo, state: "open", per_page: 100 })
  const existing = issues.find(issue => !issue.pull_request && issue.body?.includes(marker))
  const run = `${context.serverUrl}/${context.repo.owner}/${context.repo.repo}/actions/runs/${context.runId}`
  const body = `${marker}\nA synthetic backup/recovery drill (CLI database or full ERP) failed.\n\nRun: ${run}\n\nInspect the failed stage and sanitized recovery artifact. No database dump or process log is uploaded. Scope and recovery steps are in docs/operations/backup-recovery-drill.md. Tracked by #204.`
  if (existing) return github.rest.issues.createComment({ ...context.repo, issue_number: existing.number, body })
  return github.rest.issues.create({ ...context.repo, title: "[Task] Synthetic backup/recovery drill failed", body })
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    const drills = { native: runNativeDrill }
    const report = await (drills[process.argv[2]] ?? runDrill)()
    console.log(`Synthetic ${report.scope} drill ${report.status}; stage=${report.stage}`)
    process.exitCode = report.status === "passed" ? 0 : 1
  } catch {
    console.error("Synthetic backup drill failed; stage=report")
    process.exitCode = 1
  }
}
