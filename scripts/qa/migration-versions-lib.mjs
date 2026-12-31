// The code behind pnpm db:migration (scripts/qa/migration-versions.mjs). Importing it runs nothing.
// Every applier runs db/migrations in filename order, and the desktop runner applies any file missing from
// its journal, so a new file must sort after all history or fresh and upgraded databases diverge.
// History already holds future dates (31 Dec 2026), so a plain clock stamp is not enough. See docs/database/migrations.md.
import { execFileSync } from "node:child_process"
import { createHash, randomBytes } from "node:crypto"
import { closeSync, fsyncSync, linkSync, mkdirSync, openSync, readdirSync, rmdirSync, unlinkSync, writeFileSync } from "node:fs"
import { dirname, join } from "node:path"

export const DIR = "db/migrations"
const NAME = /^\d{14}_[a-z0-9][a-z0-9_]*\.sql$/
const BASES = ["local/integration", "origin/main", "main"]
const MIN = [1000, 1, 1, 0, 0, 0]
const MAX = [9999, 12, 31, 23, 59, 59]
// History pinned on 2026-12-12 (sha256 of the sorted names up to top). It stands in for a base with no
// db/migrations (origin/main still uses supabase/migrations) or no base at all (shallow checkout, no .git).
export const BASELINE = { top: "20261231099800", count: 475, sha256: "988cb7d84b806e5812bcc47e6a86ea655841421297a4e7c4f1185ff6f009c96e" }
const LOCK = ".db-migration.lock"
const LOCK_WAIT_MS = 2000

const versionOf = name => name.split("_")[0]
const sqlNames = dir => readdirSync(dir).filter(name => name.endsWith(".sql"))

function assertVersion(version) {
  if (!/^\d{14}$/.test(version ?? "")) throw new Error(`migration version must be 14-digit YYYYMMDDHHMMSS, got ${JSON.stringify(version)}`)
}

// Smallest calendar-valid UTC YYYYMMDDHHMMSS at or above version: 20261231099800 -> 20261231100000.
export function ceilValid(version) {
  assertVersion(version)
  const f = version.match(/(\d{4})(\d\d)(\d\d)(\d\d)(\d\d)(\d\d)/).slice(1).map(Number)
  for (let i = 0; i < 6;) {
    const max = i === 2 ? new Date(Date.UTC(f[0], f[1], 0)).getUTCDate() : MAX[i]
    if (f[i] >= MIN[i] && f[i] <= max) { i++; continue }
    const carry = f[i] > max
    if (carry && i === 0) throw new Error(`migration version overflow after ${version}`)
    for (let j = i; j < 6; j++) f[j] = MIN[j]
    if (!carry) break
    f[--i]++
  }
  return f.map((n, i) => String(n).padStart(i ? 2 : 4, "0")).join("")
}

// Strictly above every existing version, and not behind the clock.
export function nextVersion(versions, now = new Date()) {
  let top = ""
  for (const version of versions) {
    assertVersion(version)
    if (version > top) top = version
  }
  const clock = now.toISOString().replace(/\D/g, "").slice(0, 14)
  if (!top) return clock
  const after = String(Number(top) + 1).padStart(14, "0")
  if (after.length > 14) throw new Error(`migration version overflow after ${top}`)
  const next = ceilValid(after)
  return clock > next ? clock : next
}

const sha256 = text => createHash("sha256").update(text).digest("hex")

// root alone picks the repository: git hooks export GIT_DIR and GIT_INDEX_FILE, which would point git elsewhere.
export const gitEnv = () => Object.fromEntries(Object.entries(process.env).filter(([key]) => !key.startsWith("GIT_")))

function git(root, ...args) {
  try {
    return execFileSync("git", args, { cwd: root, env: gitEnv(), encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] }).trim()
  } catch {
    return null
  }
}

function resolveBase(root, base) {
  const commit = ref => !ref.startsWith("-") && git(root, "rev-parse", "--verify", "--quiet", `${ref}^{commit}`)
  const ref = base || BASES.find(commit)
  if (!ref) return null
  const sha = commit(ref)
  if (!sha) throw new Error(`migration base ${ref} is not a commit in this repository`)
  return { ref, sha }
}

// A failed read must not pass for an empty history: that would drop the base from the check and the allocator.
function refNames(root, commit) {
  const out = git(root, "ls-tree", "--name-only", commit, `${DIR}/`)
  if (out === null) throw new Error(`cannot read ${DIR} in ${commit}; fetch the base again or set MIGRATION_BASE`)
  return out.split("\n").filter(path => path.endsWith(".sql")).map(path => path.slice(DIR.length + 1))
}

// Files in the working tree that are in neither the base nor the fork point must sort after both.
export function checkTree(root, base) {
  const names = sqlNames(join(root, DIR))
  const found = resolveBase(root, base)
  const fork = found && git(root, "merge-base", found.sha, "HEAD")
  let history = new Set(found ? [...refNames(root, found.sha), ...(fork ? refNames(root, fork) : [])] : [])
  const label = history.size ? found.ref : "verified baseline"
  if (!history.size) {
    history = new Set(names.filter(name => versionOf(name) <= BASELINE.top))
    if (sha256([...history].sort().join("\n")) !== BASELINE.sha256) {
      return { base: label, errors: [`${DIR} up to ${BASELINE.top} differs from the verified baseline of ${BASELINE.count} files (found ${history.size}): new files must sort after it and old ones never change; fetch origin/main or set MIGRATION_BASE to name the file`] }
    }
  }
  const top = [...history].map(versionOf).sort().at(-1)
  const seen = new Map()
  const errors = []
  for (const name of names.filter(name => !history.has(name)).sort()) {
    const version = versionOf(name)
    if (!NAME.test(name)) errors.push(`${name}: name must be YYYYMMDDHHMMSS_lower_snake.sql`)
    else if (!isCalendar(version)) errors.push(`${name}: ${version} is not a calendar UTC timestamp`)
    else if (version <= top) errors.push(`${name}: ${version} must sort after ${top} from ${label}; git mv it to the version from pnpm db:migration next`)
    else if (seen.has(version)) errors.push(`${name}: duplicate version of ${seen.get(version)}`)
    else seen.set(version, name)
  }
  return { base: label, errors }
}

function isCalendar(version) {
  try {
    return ceilValid(version) === version
  } catch {
    return false
  }
}

export function checkName(name) {
  if (typeof name !== "string" || !/^[a-z0-9][a-z0-9_]*$/.test(name)) throw new Error(`migration name must be lower_snake_case, got ${JSON.stringify(name)}`)
}

// Above the working tree and the base tip, so a branch behind its base still lands after it.
export function allocate(root, base, now) {
  const found = resolveBase(root, base)
  const versions = [...sqlNames(join(root, DIR)), ...(found ? refNames(root, found.sha) : [])].map(versionOf)
  return { version: nextVersion(versions, now), base: found?.ref ?? "none" }
}

// Runs fn, then cleanup whether fn threw or not. A cleanup failure is added to fn's error, never put in its place;
// after fn succeeded it carries fn's result as done, so a caller can tell work that happened from work that did not.
function settle(fn, cleanup) {
  let result
  try {
    result = fn()
  } catch (error) {
    try {
      cleanup()
    } catch (also) {
      error.message += `; cleanup also failed: ${also.message}`
    }
    throw error
  }
  try {
    cleanup()
  } catch (error) {
    throw Object.assign(error, { done: result })
  }
  return result
}

// A unique name alone cannot stop two different names reading the same tip and sharing a version:
// allocation and write hold a lock directory (mkdir is atomic) inside the migration folder itself, so every
// creator of that physical folder meets it whatever its TMPDIR, cwd or path spelling. Appliers read only
// *.sql files. A lock left by a killed run is reported, never removed here.
export function withLock(dir, fn) {
  const lock = join(dir, LOCK)
  const until = Date.now() + LOCK_WAIT_MS
  for (;;) {
    try {
      mkdirSync(lock)
      break
    } catch (error) {
      if (error.code !== "EEXIST") throw error
      if (Date.now() > until) throw new Error(`another db:migration new holds ${lock}; remove it if none is running`)
      Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 10)
    }
  }
  return settle(fn, () => rmdirSync(lock))
}

// A failed write must never leave part of a migration under a .sql name. The body goes to a staging file
// this run creates (wx) in the same folder, so on the same filesystem, under a name no applier reads. Once
// flushed it is hard-linked to its final name, which appears whole or not at all and never replaces a file.
// Only that staging file is ever removed. The link is the commit point: it returns the file it published.
// shortcut: needs hard links (APFS, ext4, NTFS); elsewhere creation fails cleanly. Add a fallback if one is needed.
export function publish(file, body) {
  const staging = join(dirname(file), `.db-migration-new.${process.pid}.${randomBytes(6).toString("hex")}.tmp`)
  const fd = openSync(staging, "wx")
  return settle(() => {
    settle(() => {
      writeFileSync(fd, body)
      fsyncSync(fd)
    }, () => closeSync(fd))
    linkSync(staging, file)
    return file
  }, () => unlinkSync(staging))
}

export function createMigration(root, name, { now = new Date(), base, body } = {}) {
  checkName(name)
  try {
    return withLock(join(root, DIR), () => {
      const file = join(root, DIR, `${allocate(root, base, now).version}_${name}.sql`)
      return publish(file, body ?? `-- ${name}: forward-only; never edit or rename after it merges.\n`)
    })
  } catch (error) {
    // A rerun cannot see that this run published, so it would add the same SQL under a second version.
    if (error.done) error.message = `${error.done} is in place and complete, but cleanup then failed: ${error.message}. Keep that file and do not run this again: a rerun adds the same SQL under a second version.`
    throw error
  }
}
