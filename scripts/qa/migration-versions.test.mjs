import assert from "node:assert/strict"
import { execFile, execFileSync, spawnSync } from "node:child_process"
import { chmodSync, existsSync, lstatSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, readlinkSync, realpathSync, renameSync, rmSync, statSync, symlinkSync, writeFileSync } from "node:fs"
import { devNull, tmpdir } from "node:os"
import { basename, dirname, join, relative, resolve } from "node:path"
import { test } from "node:test"
import { promisify } from "node:util"
import { BASELINE, ceilValid, checkTree, createMigration, gitEnv, nextVersion, publish, withLock } from "./migration-versions-lib.mjs"

test("database migration timestamp versions are unique", () => {
  const versions = new Map()
  for (const name of readdirSync("db/migrations").filter(name => name.endsWith(".sql"))) {
    const version = name.split("_")[0]
    assert.match(version, /^\d{14}$/, `Invalid migration timestamp in ${name}`)
    assert.equal(versions.has(version), false, `Duplicate migration timestamp in ${versions.get(version)} and ${name}`)
    versions.set(version, name)
  }
})

test("new migrations in this tree sort after the base history", () => {
  const result = checkTree(".", process.env.MIGRATION_BASE)
  assert.deepEqual(result.errors, [], `base ${result.base}`)
})

const at = iso => new Date(iso)

test("ceilValid keeps valid stamps and rolls invalid ones to the next calendar second", () => {
  assert.equal(ceilValid("20261231235959"), "20261231235959")
  assert.equal(ceilValid("20261231099800"), "20261231100000")
  assert.equal(ceilValid("20261231240000"), "20270101000000")
  assert.equal(ceilValid("20260230000000"), "20260301000000")
  assert.equal(ceilValid("20240230000000"), "20240301000000")
  assert.equal(ceilValid("20240229235960"), "20240301000000")
  assert.equal(ceilValid("20261300000000"), "20270101000000")
  assert.equal(ceilValid("20261200000000"), "20261201000000")
  assert.equal(ceilValid("00000000000000"), "10000101000000")
  assert.throws(() => ceilValid("99991231235960"), /overflow/)
  for (const bad of ["2026123110000", "202612311000000", "2026-12-31 10:00", "", undefined]) {
    assert.throws(() => ceilValid(bad), /14-digit/)
  }
})

test("nextVersion allocates strictly above the greatest existing version", () => {
  const history = ["20261202096000", "20261231000000", "20261231099800"]
  assert.equal(nextVersion(history, at("2026-12-12T08:04:29Z")), "20261231100000")
  assert.equal(nextVersion(["20261212080429"], at("2026-12-12T08:04:29Z")), "20261212080430")
  assert.equal(nextVersion(["20261231235959"], at("2026-12-12T00:00:00Z")), "20270101000000")
  assert.equal(nextVersion(["20261212235959"], at("2026-12-12T00:00:00Z")), "20261213000000")
  assert.equal(nextVersion(["20261231099800"], at("2027-01-05T03:04:05Z")), "20270105030405")
  assert.equal(nextVersion([], at("2026-12-12T08:04:29.999Z")), "20261212080429")
  assert.throws(() => nextVersion(["99991231235959"], at("2026-12-12T00:00:00Z")), /overflow/)
  assert.throws(() => nextVersion(["99999999999999"], at("2026-12-12T00:00:00Z")), /overflow/)
  assert.throws(() => nextVersion(["2026121208042"], at("2026-12-12T00:00:00Z")), /14-digit/)
})

const tempDir = t => {
  const dir = mkdtempSync(join(tmpdir(), "migration-versions-"))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  return dir
}

// A child the tests start gets the caller's environment minus what the caller set for the real tree only.
const CALLER_ONLY = ["MIGRATION_BASE"]
const fixtureEnv = (vars = {}) => ({ ...Object.fromEntries(Object.entries(process.env).filter(([key]) => !CALLER_ONLY.includes(key))), ...vars })
// What a caller may have exported while running test:qa; no fixture may depend on it. A new leak is one more row.
const AMBIENT = [undefined, "", "5c99de73d", "HEAD", "main", "local/integration", "no/such-ref", "--output=x"]

test("createMigration names the file after the tip and never overwrites", t => {
  const root = tempDir(t)
  const dir = join(root, "db/migrations")
  mkdirSync(dir, { recursive: true })
  writeFileSync(join(dir, "20261231099800_owner_access_rules.sql"), "-- old\n")
  writeFileSync(join(dir, "notes.txt"), "")
  const now = at("2026-12-12T08:04:29Z")
  assert.equal(createMigration(root, "add_widgets", { now }), join(dir, "20261231100000_add_widgets.sql"))
  assert.equal(createMigration(root, "add_widgets", { now }), join(dir, "20261231100001_add_widgets.sql"))
  assert.equal(createMigration(root, "seed", { now, body: "select 1;\n" }), join(dir, "20261231100002_seed.sql"))
  assert.equal(readFileSync(join(dir, "20261231100002_seed.sql"), "utf8"), "select 1;\n")
  assert.equal(readFileSync(join(dir, "20261231099800_owner_access_rules.sql"), "utf8"), "-- old\n")
  for (const bad of ["Add-Widgets", "../escape", "", "_lead", "a b", undefined]) {
    assert.throws(() => createMigration(root, bad, { now }), /name/)
  }
  writeFileSync(join(dir, "2026123110_short.sql"), "")
  assert.throws(() => createMigration(root, "after_bad", { now }), /14-digit/)
  assert.equal(readdirSync(dir).filter(name => name.endsWith(".sql")).length, 5)
})

// Fixtures never run index, checkout, commit or ref commands: objects come from plumbing, refs, HEAD and
// files from plain writes inside the fixture. Inherited GIT_* variables and user or system config are
// dropped on every call, and init must land in the fixture before anything else runs.
const git = (cwd, args, input = "") => execFileSync("git", ["-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", ...args], {
  cwd, input, encoding: "utf8", env: { ...gitEnv(), GIT_CONFIG_NOSYSTEM: "1", GIT_CONFIG_GLOBAL: devNull },
}).trim()

function fixtureRepo(t) {
  const root = tempDir(t)
  mkdirSync(join(root, "db/migrations"), { recursive: true })
  return initRepo(root)
}

// The fixture's own repository, so a checkout around it (TMPDIR inside a repository) can never be its base.
function initRepo(root) {
  git(root, ["init", "-q", "--ref-format=files"])
  assert.equal(git(root, ["rev-parse", "--absolute-git-dir"]), join(realpathSync(root), ".git"))
  return root
}

function commit(root, names, ...parents) {
  const blob = git(root, ["hash-object", "-w", "--stdin"])
  const mktree = lines => git(root, ["mktree"], lines.map(line => `${line}\n`).join(""))
  let tree = mktree(names.map(name => `100644 blob ${blob}\t${name}`))
  if (names.length) for (const dir of ["migrations", "db"]) tree = mktree([`040000 tree ${tree}\t${dir}`])
  return git(root, ["commit-tree", tree, ...parents.flatMap(parent => ["-p", parent]), "-m", "fixture"])
}

const setBranch = (root, branch, sha) => writeFileSync(join(root, ".git/refs/heads", branch), `${sha}\n`)

// Point the branch at sha, HEAD at the branch, and make the working files match names.
function onBranch(root, branch, sha, names) {
  setBranch(root, branch, sha)
  writeFileSync(join(root, ".git/HEAD"), `ref: refs/heads/${branch}\n`)
  const dir = join(root, "db/migrations")
  for (const name of readdirSync(dir)) rmSync(join(dir, name))
  for (const name of names) writeFileSync(join(dir, name), `-- ${name}\n`)
}

function repoOn(t, names, branch = "main") {
  const root = fixtureRepo(t)
  const sha = commit(root, names)
  onBranch(root, branch, sha, names)
  return { root, sha }
}

const legacy = ["20261202096000_non_calendar.sql", "20261212000000_old_low.sql", "20261231099800_owner_access_rules.sql"]
const plus = (...names) => [...legacy, ...names]

test("checkTree accepts a clean base and a valid tail without judging old history", t => {
  const { root, sha } = repoOn(t, legacy)
  assert.deepEqual(checkTree(root, "main"), { base: "main", errors: [] })
  const tail = plus("20261231100000_tail.sql", "20261231100001_tail_two.sql")
  onBranch(root, "lane", commit(root, tail, sha), tail)
  assert.deepEqual(checkTree(root, "main"), { base: "main", errors: [] })
})

test("checkTree rejects lower, duplicate and malformed additions, committed or not", t => {
  const { root, sha } = repoOn(t, legacy)
  const lane = plus("20261212080429_today.sql")
  onBranch(root, "lane", commit(root, lane, sha), lane)
  writeFileSync(join(root, "db/migrations/20261231099800_same_as_tip.sql"), "")
  writeFileSync(join(root, "db/migrations/20261231100000_ok.sql"), "")
  writeFileSync(join(root, "db/migrations/20261231100000_twin.sql"), "")
  writeFileSync(join(root, "db/migrations/20261231106000_bad_clock.sql"), "")
  writeFileSync(join(root, "db/migrations/2026123110_short.sql"), "")
  const { errors } = checkTree(root, "main")
  assert.equal(errors.length, 5, errors.join("\n"))
  assert.match(errors.join("\n"), /20261212080429_today\.sql.*20261231099800/)
  assert.match(errors.join("\n"), /20261231099800_same_as_tip\.sql/)
  assert.match(errors.join("\n"), /20261231100000_twin\.sql.*20261231100000_ok\.sql/)
  assert.match(errors.join("\n"), /20261231106000_bad_clock\.sql.*calendar/)
  assert.match(errors.join("\n"), /2026123110_short\.sql/)
})

test("createMigration also clears the tip of a base the branch is behind", t => {
  const { root, sha } = repoOn(t, legacy)
  setBranch(root, "main", commit(root, plus("20270101000000_merged_elsewhere.sql"), sha))
  onBranch(root, "lane", sha, legacy)
  assert.equal(createMigration(root, "lane_change", { now: at("2026-12-12T08:04:29Z") }), join(root, "db/migrations/20270101000001_lane_change.sql"))
  assert.deepEqual(checkTree(root, "main"), { base: "main", errors: [] })
})

test("checkTree catches a branch that fell behind a newer base tip", t => {
  const { root, sha } = repoOn(t, legacy)
  const other = plus("20261231100005_other_lane.sql")
  const main = commit(root, other, sha)
  setBranch(root, "main", main)
  const lane = plus("20261231100000_lane.sql")
  onBranch(root, "lane", commit(root, lane, sha), lane)
  assert.match(checkTree(root, "main").errors.join("\n"), /20261231100000_lane\.sql.*20261231100005/)
  const rebased = [...other, "20261231100000_lane.sql"]
  onBranch(root, "lane", commit(root, rebased, main), rebased)
  assert.equal(checkTree(root, "main").errors.length, 1)
  renameSync(join(root, "db/migrations/20261231100000_lane.sql"), join(root, "db/migrations/20261231100006_lane.sql"))
  assert.deepEqual(checkTree(root, "main").errors, [])
})

test("checkTree and createMigration fail closed when the base cannot be resolved or read", t => {
  const { root, sha } = repoOn(t, legacy)
  assert.throws(() => checkTree(root, "no/such-ref"), /no\/such-ref/)
  assert.throws(() => checkTree(root, "--output=x"), /not a commit/)
  assert.throws(() => createMigration(root, "x", { base: "no/such-ref" }), /no\/such-ref/)
  // The base tip has a higher file than the lane's addition; losing its tree must not hide that.
  setBranch(root, "main", commit(root, plus("20261231100005_other_lane.sql"), sha))
  const lane = plus("20261231100000_lane.sql")
  onBranch(root, "lane", commit(root, lane, sha), lane)
  const tree = git(root, ["rev-parse", "main:db/migrations"])
  rmSync(join(root, ".git/objects", tree.slice(0, 2), tree.slice(2)))
  assert.throws(() => checkTree(root, "main"), /cannot read db\/migrations/)
  assert.throws(() => createMigration(root, "x", { now: at("2026-12-12T08:04:29Z") }), /cannot read db\/migrations/)
  assert.deepEqual(readdirSync(join(root, "db/migrations")).sort(), lane)
})

// What CI sees on a shallow checkout, or with origin/main still on supabase/migrations: no usable base.
test("without a usable base the check runs against the verified baseline and fails closed on a mismatch", t => {
  const history = readdirSync("db/migrations").filter(name => name.endsWith(".sql") && name.split("_")[0] <= BASELINE.top)
  assert.equal(history.length, BASELINE.count)
  const noRef = repoOn(t, history, "trunk").root
  const noHistory = repoOn(t, [], "main").root
  onBranch(noHistory, "main", commit(noHistory, []), history)
  const noGit = tempDir(t)
  mkdirSync(join(noGit, "db/migrations"), { recursive: true })
  for (const name of history) writeFileSync(join(noGit, "db/migrations", name), "")
  for (const root of [noRef, noHistory, noGit]) {
    const dir = join(root, "db/migrations")
    assert.deepEqual(checkTree(root), { base: "verified baseline", errors: [] }, root)
    writeFileSync(join(dir, "20261231100000_tail.sql"), "")
    writeFileSync(join(dir, "20261231100000_twin.sql"), "")
    assert.match(checkTree(root).errors.join("\n"), /^20261231100000_twin\.sql: duplicate/)
    rmSync(join(dir, "20261231100000_twin.sql"))
    writeFileSync(join(dir, "20261212080429_today.sql"), "")
    assert.match(checkTree(root).errors.join("\n"), /verified baseline of 475 files \(found 476\)/)
    rmSync(join(dir, "20261212080429_today.sql"))
    renameSync(join(dir, history[0]), join(dir, history[0].replace(/^\d+/, "20261231100001")))
    assert.equal(checkTree(root).errors.length, 1, "an old version stem must not change")
    assert.equal(createMigration(root, "next_one", { now: at("2026-12-12T08:04:29Z") }), join(dir, "20261231100002_next_one.sql"))
  }
})

const MODULE = JSON.stringify(new URL("./migration-versions-lib.mjs", import.meta.url).href)
const TIP = "20261231099800_owner_access_rules.sql"
const NOW = at("2026-12-12T08:04:29Z")
// A preload that starts the process clock at iso and keeps it running; given after NODE_OPTIONS, it wins over the caller's.
const clockAt = iso => `--import=data:text/javascript;base64,${Buffer.from(`const off = ${Date.parse(iso)} - Date.now(), D = Date
globalThis.Date = class extends D { constructor(...a) { super(...(a.length ? a : [D.now() + off])) } static now() { return D.now() + off } }`).toString("base64")}`
const CLOCK = clockAt(NOW.toISOString())
// Every node child of a fixture runs at NOW, in the caller's environment minus CALLER_ONLY.
const node = (args, { env, ...options } = {}) => spawnSync(process.execPath, [CLOCK, ...args], { encoding: "utf8", ...options, env: fixtureEnv(env) })
const run = promisify(execFile)
const sqlIn = dir => readdirSync(dir).filter(name => name.endsWith(".sql")).sort()
const sameDir = (a, b) => {
  try {
    const [x, y] = [statSync(a), statSync(b)]
    return x.dev === y.dev && x.ino === y.ino
  } catch (error) {
    if (error.code === "ENOENT" || error.code === "ENOTDIR") return false // a spelling this volume cannot express
    throw error
  }
}

// One physical db/migrations (dir) with the spellings that reach it, plus folders that are not it.
function places(t) {
  const checkout = root => {
    mkdirSync(join(root, "db/migrations"), { recursive: true })
    writeFileSync(join(root, "db/migrations", TIP), "")
    return root
  }
  const root = checkout(realpathSync(tempDir(t)))
  const link = join(tempDir(t), "checkout")
  symlinkSync(root, link)
  const shared = tempDir(t)
  mkdirSync(join(shared, "db"))
  symlinkSync(join(root, "db/migrations"), join(shared, "db/migrations"))
  const [tmpA, tmpB, cwdA, cwdB] = [0, 1, 2, 3].map(() => realpathSync(tempDir(t)))
  return { root, dir: join(root, "db/migrations"), other: checkout(realpathSync(tempDir(t))), nested: checkout(join(root, "nested")), link, shared, tmpA, tmpB, cwdA, cwdB }
}

// How a contender reaches a folder while a holder (cwdA, the real path, TMPDIR tmpA) holds the lock, and
// whether it must wait. Every way to one physical db/migrations shares the lock; another folder never
// waits on it. A newly found alias is one more row; a row the volume cannot express is skipped.
const LOCK_ROWS = [
  ["TMPDIR differs", p => ({ tmp: p.tmpB }), true],
  ["TMPDIR unset", () => ({ tmp: null }), true],
  ["relative root from another cwd", p => ({ cwd: p.cwdB, root: relative(p.cwdB, p.root) }), true],
  [". from inside the checkout", p => ({ cwd: p.root, root: "." }), true],
  ["symlinked checkout", p => ({ root: p.link }), true],
  ["db/migrations symlinked into another checkout", p => ({ root: p.shared }), true],
  ["dot segments and a trailing slash", p => ({ root: `${p.root}/nested/../` }), true],
  ["letter case on a case-insensitive volume", p => ({ root: p.root.toUpperCase() }), true],
  ["macOS firmlink to the data volume", p => ({ root: `/System/Volumes/Data${p.root}` }), true],
  ["cwd, symlink and TMPDIR all differ", p => ({ cwd: p.cwdB, root: relative(p.cwdB, p.link), tmp: null }), true],
  ["another checkout", p => ({ root: p.other }), false],
  ["another checkout under another TMPDIR", p => ({ root: p.other, tmp: p.tmpB }), false],
  ["checkout nested inside the holder's", p => ({ root: p.nested }), false],
]

test("every way to reach one db/migrations shares its lock, and other folders never wait on it", async t => {
  const script = `import { join } from "node:path"
import { createMigration, withLock } from ${MODULE}
const [holder, contender] = JSON.parse(process.argv[1])
const now = new Date(${JSON.stringify(NOW)})
const enter = ({ cwd, tmp }) => { process.chdir(cwd); if (tmp) process.env.TMPDIR = tmp; else delete process.env.TMPDIR }
enter(holder)
const during = withLock(join(holder.root, "db/migrations"), () => {
  enter(contender)
  try { return createMigration(contender.root, "contender", { now }) } catch (error) { return error.message } finally { enter(holder) }
})
createMigration(holder.root, "holder", { now })
console.log(during)`
  const failed = await Promise.all(LOCK_ROWS.map(async ([name, spell, blocks]) => {
    const p = places(t)
    const holder = { cwd: p.cwdA, root: p.root, tmp: p.tmpA }
    const contender = { ...holder, ...spell(p) }
    if (blocks && !sameDir(join(resolve(contender.cwd, contender.root), "db/migrations"), p.dir)) return t.diagnostic(`skipped on this volume: ${name}`)
    const during = (await run(process.execPath, ["--input-type=module", "-e", script, JSON.stringify([holder, contender])], { env: fixtureEnv() })).stdout.trim()
    const ok = blocks ? /holds/.test(during) : during === join(contender.root, "db/migrations/20261231100000_contender.sql")
    const files = sqlIn(p.dir).join(" ")
    if (!ok || files !== `${TIP} 20261231100000_holder.sql`) return `${name}: contender got ${during}; folder has ${files}`
  }))
  assert.deepEqual(failed.filter(Boolean), [])
})

test("concurrent creators under two TMPDIR values and several spellings get distinct versions", async t => {
  const p = places(t)
  const ways = [
    { cwd: p.cwdA, root: p.root, tmp: p.tmpA },
    { cwd: p.cwdB, root: p.root, tmp: p.tmpB },
    { cwd: p.cwdA, root: p.link, tmp: p.tmpB },
    { cwd: p.cwdB, root: relative(p.cwdB, p.shared), tmp: p.tmpA },
  ]
  const start = Date.now() + 1500
  const script = `import { createMigration } from ${MODULE}
while (Date.now() < ${start});
createMigration(process.argv[1], process.argv[2], { now: new Date(${JSON.stringify(NOW)}) })`
  await Promise.all(Array.from({ length: 8 }, (_, i) => {
    const { cwd, root, tmp } = ways[i % ways.length]
    return run(process.execPath, ["--input-type=module", "-e", script, root, `lane_${i}`], { cwd, env: fixtureEnv({ TMPDIR: tmp }) })
  }))
  assert.deepEqual(sqlIn(p.dir).slice(1).map(name => name.split("_")[0]), Array.from({ length: 8 }, (_, i) => `2026123110000${i}`))
  assert.deepEqual(readdirSync(p.dir).sort(), sqlIn(p.dir), "no staging file or lock may outlive a creator")
})

test("a lock left by a killed run stops creators under any TMPDIR and stays for its owner to remove", t => {
  const p = places(t)
  const killed = spawnSync(process.execPath, ["--input-type=module", "-e", `import { withLock } from ${MODULE}
withLock(process.argv[1], () => process.exit(9))`, p.dir], { env: fixtureEnv({ TMPDIR: p.tmpA }) })
  assert.equal(killed.status, 9, String(killed.stderr))
  const message = withEnv({ TMPDIR: p.tmpB }, () => {
    try {
      return `wrote ${createMigration(p.link, "after_crash", { now: NOW })}`
    } catch (error) {
      return error.message
    }
  })
  const lock = message.match(/holds (.+); remove it/)?.[1]
  assert.ok(lock, message)
  assert.ok(existsSync(lock), "a creator must not remove a lock it does not hold")
  assert.deepEqual(sqlIn(p.dir), [TIP])
})

const breakBaseTree = (root, sha) => {
  setBranch(root, "main", commit(root, plus("20261231100005_other_lane.sql"), sha))
  const tree = git(root, ["rev-parse", "main:db/migrations"])
  rmSync(join(root, ".git/objects", tree.slice(0, 2), tree.slice(2)))
}
const addFile = name => root => writeFileSync(join(root, "db/migrations", name), "")
const chmodFolder = mode => root => chmodSync(join(root, "db/migrations"), mode)

// Each row makes a creator fail in its own run; it must write nothing and leave the lock free.
const FAILURES = [
  ["base is not a commit", () => ({ base: "no/such-ref" }), /no\/such-ref/],
  ["base tree cannot be read", breakBaseTree, /cannot read db\/migrations/],
  ["malformed version in the folder", addFile("2026123110_short.sql"), /14-digit/],
  ["version overflow", addFile("99991231235959_top.sql"), /overflow/],
  ["read-only folder", chmodFolder(0o555), /EACCES/, chmodFolder(0o755)],
]

test("a creator that fails writes nothing and leaves the lock free", t => {
  for (const [name, setup, error, undo] of FAILURES) {
    const { root, sha } = repoOn(t, legacy)
    const dir = join(root, "db/migrations")
    const options = setup(root, sha) ?? {}
    const before = readdirSync(dir).sort()
    try {
      assert.throws(() => createMigration(root, "x", { now: NOW, ...options }), error, name)
    } finally {
      undo?.(root)
    }
    assert.deepEqual(readdirSync(dir).sort(), before, name)
    assert.equal(withLock(dir, () => "free"), "free", name)
  }
})

// The tool's runtime files. Fixtures run copies of them inside a fixture checkout so no real migration is written.
const CLI = "scripts/qa/migration-versions.mjs"
const LIB = "scripts/qa/migration-versions-lib.mjs"
const PACK = "scripts/learning-pack-migration.mjs"
const SCRIPTS = [CLI, LIB, PACK]
const REPO = join(import.meta.dirname, "../..")
// Every Node the docs support (docs/testing/erp-gates.md: 22 or later); a test spawns only the one running it, so
// each copy is made to run as it would on the others: before Node 22.18 import.meta.main does not exist.
// A runtime newly found to differ is one more row.
const RUNTIMES = [
  ["this Node", source => source],
  ["Node 22.0 to 22.17, no import.meta.main", source => source.replace(/^(#!.*\n)?/, "$1delete import.meta.main;\n")],
]
const [[, NATIVE]] = RUNTIMES
function copyScripts(root, runtime = NATIVE) {
  for (const file of SCRIPTS) {
    mkdirSync(dirname(join(root, file)), { recursive: true })
    writeFileSync(join(root, file), runtime(readFileSync(join(REPO, file), "utf8")))
  }
}
// Every generator in scope.
const GENERATORS = { new: [CLI, "new", "add_widgets"], pack: [PACK, "demo"] }
const BODY = { new: /add_widgets: forward-only.*\n$/s, pack: /"pack_id":"demo".*x{8192}.*\n$/s }
function generatorCheckout(t, spelled = tempDir(t), runtime = NATIVE) {
  const root = realpathSync(spelled)
  copyScripts(root, runtime)
  mkdirSync(join(root, "content/learning"), { recursive: true })
  writeFileSync(join(root, "content/learning/demo.json"), JSON.stringify({ format: "obserp.learning-pack", pack_id: "demo", version: 1, notes: "x".repeat(8192) }))
  mkdirSync(join(root, "db/migrations"), { recursive: true })
  writeFileSync(join(root, "db/migrations", TIP), "")
  return initRepo(root)
}
// blocks is the file size limit (ulimit -f), so the write fails after open with a real EFBIG.
const generate = (root, generator, blocks, { nodeArgs = [], env } = {}) => {
  const [copy, ...args] = GENERATORS[generator]
  return spawnSync("sh", ["-c", 'ulimit -f "$1" && shift && exec "$@"', "sh", String(blocks), process.execPath, CLOCK, ...nodeArgs, join(root, copy), ...args], { encoding: "utf8", env: fixtureEnv(env) })
}

// A write that fails after the file opens; the reviewer saw 16 bytes of SQL left visible after the lock was released.
const WRITE_FAILURES = [
  ["db:migration new, no byte fits", "new", 0],
  ["learning pack, no byte fits", "pack", 0],
  ["learning pack, only a prefix fits", "pack", 1],
]

// The fixtures are not Git checkouts, so a MIGRATION_BASE meant for the real tree would fail them before the write.
test("a generator whose write fails after open leaves no SQL, no staging file and no lock, and keeps EFBIG, whatever MIGRATION_BASE the caller set", t => {
  for (const ambient of AMBIENT) withEnv({ MIGRATION_BASE: ambient }, () => {
    const seen = WRITE_FAILURES.map(([name, generator, blocks]) => {
      const root = generatorCheckout(t)
      const result = generate(root, generator, blocks)
      return [name, result.status !== 0 && /EFBIG/.test(result.stderr), readdirSync(join(root, "db/migrations"))]
    })
    assert.deepEqual(seen, WRITE_FAILURES.map(([name]) => [name, true, [TIP]]), `MIGRATION_BASE=${ambient}`)
    for (const generator of Object.keys(GENERATORS)) {
      const root = generatorCheckout(t)
      const result = generate(root, generator, "unlimited")
      assert.equal(result.status, 0, `MIGRATION_BASE=${ambient}: ${result.stderr}`)
      const file = result.stdout.trim()
      assert.deepEqual(readdirSync(join(root, "db/migrations")).sort(), [TIP, basename(file)].sort(), generator)
      assert.match(readFileSync(file, "utf8"), BODY[generator])
    }
  })
})

// The CLI still reads MIGRATION_BASE: only the tests' children drop the caller's value, and a value they pass reaches it.
const EXPLICIT_BASES = [
  [undefined, 1, /verified baseline of 475 files \(found 3\)/],
  ["", 1, /verified baseline of 475 files \(found 3\)/],
  ["trunk", 0, /^migration order ok against trunk\n$/],
  ["no/such-ref", 1, /^migration base no\/such-ref is not a commit/],
]

test("db:migration check in a fixture uses the MIGRATION_BASE it is given, never the caller's", t => {
  const { root } = repoOn(t, legacy, "trunk")
  copyScripts(root)
  const seen = withEnv({ MIGRATION_BASE: "trunk" }, () => EXPLICIT_BASES.map(([base]) => {
    const result = node([join(root, CLI), "check"], { env: { MIGRATION_BASE: base } })
    return [base, result.status, result.stdout + result.stderr]
  }))
  assert.deepEqual(seen.map(([base, status, out], i) => [base, status, EXPLICIT_BASES[i][2].test(out) || out]), EXPLICIT_BASES.map(([base, status]) => [base, status, true]))
})

// Node runs the entry module from its real path; argv[1] keeps the spelling it was given. Every spelling of the
// CLI's path must run it, never exit 0 having done nothing. A row this volume cannot express is skipped.
// pnpm db:migration runs exactly this, from the checkout root.
const PNPM_RUN = JSON.parse(readFileSync(join(REPO, "package.json"), "utf8")).scripts["db:migration"]
const CLI_SPELLINGS = [
  ["as pnpm db:migration runs it", c => (assert.equal(PNPM_RUN, `node ${CLI}`), { cwd: c.root, path: CLI })],
  ["real path", c => ({ path: join(c.root, CLI) })],
  ["temp folder as TMPDIR spells it (/var for /private/var on macOS)", c => ({ path: join(c.spelled, CLI) })],
  ["symlinked checkout", c => ({ path: join(c.link, CLI) })],
  ["symlink to the script file", c => ({ path: c.scriptLink })],
  ["relative path through a symlink from another cwd", c => ({ cwd: c.cwd, path: relative(c.cwd, join(c.link, CLI)) })],
  ["dot segments", c => ({ path: `${c.link}/scripts/../${CLI}` })],
  ["letter case on a case-insensitive volume", c => ({ path: join(c.root.toUpperCase(), CLI) })],
  ["macOS firmlink to the data volume", c => ({ path: `/System/Volumes/Data${join(c.root, CLI)}` })],
]

test("the db:migration CLI runs through every spelling of its path, on every supported Node", t => {
  const failed = RUNTIMES.flatMap(([runtime, transform]) => CLI_SPELLINGS.map(([name, spell]) => {
    const spelled = tempDir(t)
    const root = generatorCheckout(t, spelled, transform)
    const link = join(tempDir(t), "checkout")
    symlinkSync(spelled, link)
    const scriptLink = join(tempDir(t), "db-migration.mjs")
    symlinkSync(join(root, CLI), scriptLink)
    const { cwd = tempDir(t), path } = spell({ root, spelled, link, scriptLink, cwd: realpathSync(tempDir(t)) })
    if (!sameDir(resolve(cwd, path), join(root, CLI))) return t.diagnostic(`skipped on this volume: ${name}`)
    const result = node([path, "next", "x"], { cwd })
    const out = `${result.status} ${result.stdout}${result.stderr}`
    if (out !== "0 20261231100000  db/migrations/20261231100000_x.sql  (dry run, base none)\n") return `${runtime}, ${name}: ${JSON.stringify(out)}`
  }))
  assert.deepEqual(failed.filter(Boolean), [])
  // Must still hold: the learning-pack generator imports the module and, through a symlinked checkout, runs only itself.
  const spelled = tempDir(t)
  const root = generatorCheckout(t, spelled)
  const link = join(tempDir(t), "checkout")
  symlinkSync(spelled, link)
  const pack = node([join(link, PACK), "demo"])
  assert.deepEqual([pack.status, pack.stdout, pack.stderr], [0, `${join(root, "db/migrations/20261231100000_learning_packs_demo.sql")}\n`, ""])
})

// What a caller may bring besides MIGRATION_BASE: a clock past the tip, a TMPDIR inside a repository whose base
// branches exist, an exported GIT_DIR. No fixture result may change with it; a new leak is one more row.
const AMBIENT_STATE = [
  ["as given", () => ({})],
  ["clock at 2027-01-01", () => ({ NODE_OPTIONS: clockAt("2027-01-01T00:00:00Z") })],
  ["clock at the last second of 2026", () => ({ NODE_OPTIONS: clockAt("2026-12-31T23:59:59Z") })],
  ["TMPDIR inside a repository", p => ({ TMPDIR: p.tmp })],
  ["GIT_DIR of that repository", p => ({ GIT_DIR: p.gitDir })],
  ["all of them", p => ({ NODE_OPTIONS: clockAt("2027-01-01T00:00:00Z"), TMPDIR: p.tmp, GIT_DIR: p.gitDir })],
]
const MISMATCH = `db/migrations up to ${BASELINE.top} differs from the verified baseline of ${BASELINE.count} files (found 1): new files must sort after it and old ones never change; fetch origin/main or set MIGRATION_BASE to name the file\n`
// Every place a fixture reads the clock or looks for a base, with its one expected output.
const IN_FIXTURE = [
  ["db:migration next", root => node([join(root, CLI), "next", "x"]), () => "0 20261231100000  db/migrations/20261231100000_x.sql  (dry run, base none)\n"],
  ["db:migration new", root => node([join(root, CLI), "new", "x"]), root => `0 ${join(root, "db/migrations/20261231100000_x.sql")}\n`],
  ["db:migration check", root => node([join(root, CLI), "check"]), () => `1 ${MISMATCH}`],
  ["learning pack", root => node([join(root, PACK), "demo"]), root => `0 ${join(root, "db/migrations/20261231100000_learning_packs_demo.sql")}\n`],
]

test("generator fixtures give one result whatever clock, TMPDIR or Git the caller has", t => {
  const { root: parent, sha } = repoOn(t, legacy)
  mkdirSync(join(parent, ".git/refs/heads/local"))
  setBranch(parent, "local/integration", sha)
  const p = { tmp: join(parent, "tmp"), gitDir: join(parent, ".git") }
  mkdirSync(p.tmp)
  const seen = []
  const want = []
  for (const [ambient, vars] of AMBIENT_STATE) withEnv(vars(p), () => {
    for (const [place, spawn, expected] of IN_FIXTURE) {
      const root = generatorCheckout(t)
      const result = spawn(root)
      seen.push([ambient, place, `${result.status} ${result.stdout}${result.stderr}`])
      want.push([ambient, place, expected(root)])
    }
  })
  assert.deepEqual(seen, want)
})

// Fault injection for a generator child: each [fs function, path part, caller] makes that call throw EIO. A caller
// limits it to calls with that file on the stack, so the loader, which resolves the entry with fs too, still runs.
const injectFaults = faults => `--import=data:text/javascript;base64,${Buffer.from(`import fs from "node:fs"
import { syncBuiltinESMExports } from "node:module"
for (const [fn, part, caller = ""] of ${JSON.stringify(faults)}) {
  const real = fs[fn]
  fs[fn] = (...args) => {
    if (String(args[0]).includes(part) && new Error().stack.split("\\n").slice(2).join("\\n").includes(caller)) throw Object.assign(new Error(\`EIO: i/o error, \${fn} '\${args[0]}'\`), { code: "EIO" })
    return real(...args)
  }
}
syncBuiltinESMExports()`).toString("base64")}`

// The link is the commit point. A failure after it leaves the whole SQL in place, so the error must name that file
// and warn that a rerun adds the same SQL under a second version; a failure before it must never claim a file.
const STAGING = ".db-migration-new."
const LOCK_DIR = ".db-migration.lock"
const COMMIT_FAULTS = [
  ["staging file removal fails", [["unlinkSync", STAGING]], true],
  ["lock removal fails", [["rmdirSync", LOCK_DIR]], true],
  ["staging file and lock removal both fail", [["unlinkSync", STAGING], ["rmdirSync", LOCK_DIR]], true],
  ["lock cannot be taken", [["mkdirSync", LOCK_DIR]], false],
  ["staging file cannot be opened", [["openSync", STAGING]], false],
  ["write fails", [["writeFileSync", ""]], false],
  ["flush fails", [["fsyncSync", ""]], false],
  ["close fails", [["closeSync", ""]], false],
  ["link fails", [["linkSync", STAGING]], false],
  ["link and staging file removal fail", [["linkSync", STAGING], ["unlinkSync", STAGING]], false],
  ["write and lock removal fail", [["writeFileSync", ""], ["rmdirSync", LOCK_DIR]], false],
]

test("a failure after the migration is in place names it and warns against a rerun; one before never claims a file", t => {
  const seen = []
  const want = []
  for (const [name, faults, published] of COMMIT_FAULTS) for (const generator of Object.keys(GENERATORS)) {
    const root = generatorCheckout(t)
    const dir = join(root, "db/migrations")
    const result = generate(root, generator, "unlimited", { nodeArgs: [injectFaults(faults)] })
    const added = sqlIn(dir).filter(name => name !== TIP)
    const file = join(dir, added[0] ?? "none")
    const claims = result.stderr.includes(`${file} is in place`) && /do not run this again/.test(result.stderr)
    const left = [readdirSync(dir).includes(LOCK_DIR), readdirSync(dir).some(name => name.startsWith(STAGING))]
    seen.push([name, generator, result.status !== 0 && /EIO/.test(result.stderr), added.length, claims || /do not run/.test(result.stderr) && result.stderr, published && BODY[generator].test(readFileSync(file, "utf8")), left])
    const faulted = fn => faults.some(([f]) => f === fn)
    want.push([name, generator, true, published ? 1 : 0, published, published, [faulted("rmdirSync"), faulted("unlinkSync")]])
  }
  assert.deepEqual(seen, want)
})

// The CLI file runs its command on every supported Node however it is loaded, and the functions file never runs one. No fs error
// may make it skip a command and exit 0: each fault makes that fs call from the tool's own code throw EIO. A new
// runtime, way to look or way to load is one more row.
const ENTRY_FAULTS = [[], ...["realpathSync", "lstatSync", "statSync", "readlinkSync", "accessSync"].map(fn => [[fn, "", "scripts/qa/migration-versions"]])]
const BAD_BASE = { MIGRATION_BASE: "no/such-ref" }
const USAGE = "usage: pnpm db:migration next [name] | new <name> | check\n"
const ENTRY_RUNS = [
  ["check against a base that is not a commit", root => [join(root, CLI), "check"], BAD_BASE, "1 migration base no/such-ref is not a commit in this repository\n"],
  ["next with a bad name", root => [join(root, CLI), "next", "Bad-Name"], {}, '1 migration name must be lower_snake_case, got "Bad-Name"\n'],
  ["new without a name", root => [join(root, CLI), "new"], {}, `2 ${USAGE}`],
  ["no command", root => [join(root, CLI)], {}, `2 ${USAGE}`],
  ["next", root => [join(root, CLI), "next", "x"], {}, "0 20261231100000  db/migrations/20261231100000_x.sql  (dry run, base none)\n"],
  ["an import of the functions while argv names the CLI", root => ["--input-type=module", "-e", `import ${JSON.stringify(join(root, LIB))}`, join(root, CLI), "check"], BAD_BASE, "0 "],
  ["the functions file run as a script", root => [join(root, LIB), "check"], BAD_BASE, "0 "],
  ["an import of the CLI file, which is the command", root => ["--input-type=module", "-e", `import ${JSON.stringify(join(root, CLI))}`, "-", "check"], BAD_BASE, "1 migration base no/such-ref is not a commit in this repository\n"],
  ["learning pack, which imports it", root => [join(root, PACK), "demo"], {}, `0 ${join("<root>", "db/migrations/20261231100000_learning_packs_demo.sql")}\n`],
]

test("the db:migration CLI runs on every supported Node whatever fs error it meets, and its functions file runs nothing", t => {
  const seen = []
  const want = []
  for (const [runtime, transform] of RUNTIMES) for (const faults of ENTRY_FAULTS) {
    const root = generatorCheckout(t, undefined, transform)
    for (const [name, args, env, expected] of ENTRY_RUNS) {
      const result = node([injectFaults(faults), ...args(root)], { env })
      seen.push([runtime, faults[0]?.[0] ?? "no fault", name, `${result.status} ${result.stdout}${result.stderr}`.replaceAll(root, "<root>")])
      want.push([runtime, faults[0]?.[0] ?? "no fault", name, expected])
    }
  }
  assert.deepEqual(seen, want)
})

// The tool's runtime code uses nothing the oldest supported Node (22.0) lacks, and never asks whether it is the entry:
// the CLI file always runs its command and the functions live in a file that never does. Each row is a form that must
// not appear, with text it must catch; ALLOWED is what the tool uses that Node 22.0 has. A new form is one more row.
const UNSUPPORTED = [
  ["import\\.meta\\.main", "if (import.meta.main) main()", "entry check, and Node 22.18 or later"],
  ["process\\.argv\\[1\\]", "realpathSync(process.argv[1]) === here", "entry check by path"],
  ["\\brequire\\.main\\b", "if (require.main === module)", "entry check"],
  ["process\\.getBuiltinModule", "process.getBuiltinModule(\"node:fs\")", "not in Node 22.0"],
  ["\\bregisterHooks\\b", "module.registerHooks({ load })", "not in Node 22.0"],
  ["\\bURL\\.parse\\(", "URL.parse(href)", "not in Node 22.0"],
  ["\\bmatchesGlob\\b", "path.matchesGlob(file, \"*.sql\")", "Node 22.5 or later"],
  ["\\bpartialDeepStrictEqual\\b", "assert.partialDeepStrictEqual(a, b)", "Node 22.13 or later"],
  ["[\"']node:sqlite[\"']", "import { DatabaseSync } from \"node:sqlite\"", "not in Node 22.0"],
  ["\\bmkdtempDisposableSync\\b", "fs.mkdtempDisposableSync(prefix)", "not in Node 22"],
  ["\\b(Promise\\.try|RegExp\\.escape|Error\\.isError|Float16Array|Atomics\\.pause)\\b", "RegExp.escape(name)", "JavaScript newer than Node 22's V8"],
  ["\\.(to|from)(Base64|Hex)\\(", "Uint8Array.fromBase64(text)", "JavaScript newer than Node 22's V8"],
  ["\\b(await\\s+)?using\\s+[$\\w]+\\s*=", "using lock = take()", "JavaScript newer than Node 22's V8"],
]
const ALLOWED = ["import.meta.dirname", "import.meta.url", "process.argv.slice(2)", "Atomics.wait(cell, 0, 0, 10)", "names.at(-1)", "the file using the lock", "require.resolve(x)", "Buffer.from(x).toString(\"base64\")"]

test("the tool's runtime code uses only what Node 22.0 has and never checks whether it is the entry", () => {
  const rows = UNSUPPORTED.map(([source, sample, why]) => [new RegExp(source), sample, why])
  assert.deepEqual(rows.filter(([re, sample]) => !re.test(sample)).map(([re]) => re.source), [], "a row misses its own sample")
  assert.deepEqual(ALLOWED.filter(text => rows.some(([re]) => re.test(text))), [], "a row catches what Node 22.0 has")
  const found = SCRIPTS.flatMap(file => {
    const text = readFileSync(join(REPO, file), "utf8")
    return rows.filter(([re]) => re.test(text)).map(([re, , why]) => `${file}: /${re.source}/ (${why})`)
  })
  assert.deepEqual(found, [])
})

const snapshot = dir => readdirSync(dir).sort().map(name => {
  const path = join(dir, name)
  const stat = lstatSync(path)
  return [name, stat.isSymbolicLink() ? `-> ${readlinkSync(path)}` : stat.isFile() ? readFileSync(path, "utf8") : "dir"]
})

// A final name taken by something that never held the lock: publish refuses it and leaves it as found.
const TAKEN = [
  ["a file", file => writeFileSync(file, "-- theirs\n")],
  ["a dangling symlink", file => symlinkSync(join(dirname(file), "elsewhere.sql"), file)],
  ["a directory", file => mkdirSync(file)],
]

test("publish never replaces an existing name and removes only its own staging file", t => {
  for (const [name, take] of TAKEN) {
    const dir = tempDir(t)
    const file = join(dir, "20261231100000_x.sql")
    take(file)
    const before = snapshot(dir)
    assert.throws(() => publish(file, "select 1;\n"), { code: "EEXIST" }, name)
    assert.deepEqual(snapshot(dir), before, name)
  }
  const dir = tempDir(t)
  publish(join(dir, "20261231100000_x.sql"), "select 1;\n")
  assert.deepEqual(snapshot(dir), [["20261231100000_x.sql", "select 1;\n"]])
})

test("a cleanup failure is added to the creator's error, never put in its place", t => {
  const dir = tempDir(t)
  const lock = join(dir, ".db-migration.lock")
  t.after(() => rmSync(lock, { recursive: true, force: true }))
  assert.throws(() => withLock(dir, () => {
    writeFileSync(join(lock, "stuck"), "")
    throw Object.assign(new Error("write failed"), { code: "EFBIG" })
  }), error => error.code === "EFBIG" && /^write failed; cleanup also failed: ENOTEMPTY/.test(error.message))
})

function withEnv(vars, fn) {
  const saved = Object.fromEntries(Object.keys(vars).map(key => [key, process.env[key]]))
  const set = values => Object.entries(values).forEach(([key, value]) => value === undefined ? delete process.env[key] : (process.env[key] = value))
  set(vars)
  try {
    return fn()
  } finally {
    set(saved)
  }
}

// A git hook exports an absolute GIT_DIR and GIT_INDEX_FILE; a throwaway parent stands in for the caller's repository.
test("fixtures, checks and createMigration leave an inherited GIT_DIR's index and HEAD untouched", t => {
  const parent = repoOn(t, legacy).root
  git(parent, ["read-tree", "HEAD"])
  git(parent, ["update-index", "--add", "--cacheinfo", `100644,${git(parent, ["hash-object", "-w", "--stdin"], "staged\n")},db/migrations/20261231100000_staged.sql`])
  const gitDir = join(parent, ".git")
  const snapshot = () => readdirSync(gitDir, { recursive: true }).sort().map(path => [path, statSync(join(gitDir, path)).isFile() ? readFileSync(join(gitDir, path), "base64") : ""])
  const before = snapshot()
  withEnv({ GIT_DIR: gitDir, GIT_INDEX_FILE: join(gitDir, "index"), GIT_WORK_TREE: parent }, () => {
    const { root, sha } = repoOn(t, legacy)
    const lane = plus("20261212080429_today.sql")
    onBranch(root, "lane", commit(root, lane, sha), lane)
    assert.match(checkTree(root, "main").errors.join("\n"), /^20261212080429_today\.sql: .* after 20261231099800 from main/)
    assert.equal(createMigration(root, "inside", { now: at("2026-12-12T08:04:29Z") }), join(root, "db/migrations/20261231100000_inside.sql"))
  })
  assert.deepEqual(snapshot(), before)
  assert.match(git(parent, ["ls-files", "--stage"]), /20261231100000_staged\.sql/)
})
