import assert from "node:assert/strict"
import { spawnSync } from "node:child_process"
import { chmodSync, existsSync, mkdtempSync, mkdirSync, readdirSync, readFileSync, realpathSync, rmSync, symlinkSync, utimesSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import test, { after } from "node:test"
import { fileURLToPath } from "node:url"

const script = fileURLToPath(new URL("./pg-stack.sh", import.meta.url))
const pgtap = fileURLToPath(new URL("./pgtap.sh", import.meta.url))

const stackFixtures = mkdtempSync(join(realpathSync(tmpdir()), "pg-stack-"))
// Fake postmaster.pid files must not reach the gate's PostgreSQL cleanup.
after(() => rmSync(stackFixtures, { recursive: true, force: true }))

function write(path, body) {
  writeFileSync(path, body)
  chmodSync(path, 0o755)
}
const bin = (root, name, body) => write(join(root, "bin", name), body)

/**
 * Runs the stack script with fake sleep, uptime and ps, and a PostgreSQL tree whose pg_ctl only records
 * its arguments. The host lock lives in the fixture, so no test touches the real one when this file runs
 * on a self-hosted runner.
 */
function runStack(command, options = {}) {
  const root = mkdtempSync(join(stackFixtures, "run-"))
  mkdirSync(join(root, "bin"))
  mkdirSync(join(root, "tree", "bin"), { recursive: true })
  const log = join(root, "calls.log")
  const lock = join(root, "lock")
  options.beforeRun?.({ root, lock })
  bin(root, "sleep", options.freeLockOnSleep
    ? `#!/bin/sh\nprintf 'sleep\\n' >> ${JSON.stringify(log)}\nrm -rf ${JSON.stringify(lock)}\nexit 0\n`
    : "#!/bin/sh\nexit 0\n")
  bin(root, "uptime", `#!/bin/sh\nexit ${options.failUptime ? 1 : 0}\n`)
  // A fake `ps` makes the process tree above the script whatever the test needs, wherever the suite runs.
  if (options.ps) bin(root, "ps", options.ps)
  write(join(root, "tree", "bin", "pg_ctl"), `#!/bin/sh\nprintf 'pg_ctl %s\\n' "$*" >> ${JSON.stringify(log)}\n`)
  const result = spawnSync("sh", [script, command], {
    cwd: root,
    env: {
      ...process.env,
      PATH: `${join(root, "bin")}:${process.env.PATH}`,
      RUNNER_ENVIRONMENT: options.environment ?? "github-hosted",
      RUNNER_NAME: options.runner ?? "GitHub Actions 7",
      ERP_STACK_LOCK: lock,
      ERP_STACK_OWNER_PID: options.ownerPid === null ? "" : String(options.ownerPid ?? process.pid),
      ERP_STACK_DIR: options.privateStack ? join(root, "private-stack") : "",
      ERP_PG_TREE: join(root, "tree"),
      GITHUB_RUN_ID: "42",
      GITHUB_RUN_ATTEMPT: "1",
      GITHUB_JOB: options.job ?? "core-flows",
    },
    encoding: "utf8",
  })
  return { status: result.status, stdout: result.stdout, stderr: result.stderr, root, lock, log: existsSync(log) ? readFileSync(log, "utf8") : "" }
}

const studio = { environment: "self-hosted", runner: "obserp-studio-2" }
const ownerFile = (extra = "") => `job=obserp-studio-1 41.1 oidc-flow\n${extra}`
const holdLock = (owner) => ({ lock }) => {
  mkdirSync(lock)
  if (owner !== undefined) writeFileSync(join(lock, "owner"), owner)
}
const minutesAgo = (minutes) => new Date(Date.now() - minutes * 60_000)
// A previous job's cluster in this checkout, next to a file that is not the cluster's.
const leftover = ({ root }) => {
  mkdirSync(join(root, ".local-stack", "pgdata"), { recursive: true })
  mkdirSync(join(root, ".local-stack", "bin"))
  writeFileSync(join(root, ".local-stack", "pgdata", "PG_VERSION"), "16\n")
  for (const name of ["pgpass", "pg.password", "isolation.json", "bin/psql", "unrelated"]) writeFileSync(join(root, ".local-stack", name), "x")
}
const stopped = /^pg_ctl -D \.local-stack\/pgdata -m fast -w -t 60 stop$/m
const remaining = (root) => readdirSync(join(root, ".local-stack"), { recursive: true }).sort()

test("stop stops and deletes only this checkout's cluster and releases only its own lock", () => {
  const result = runStack("stop", { ...studio, beforeRun: (context) => {
    leftover(context)
    holdLock(`job=obserp-studio-2 42.1 core-flows\npid=${process.pid}\n`)(context)
  } })
  assert.equal(result.status, 0, result.stderr)
  assert.match(result.log, stopped)
  assert.deepEqual(remaining(result.root), ["bin", "unrelated"])
  assert.equal(existsSync(result.lock), false)
  const other = runStack("stop", { ...studio, beforeRun: holdLock(ownerFile(`pid=${process.pid}\n`)) })
  assert.equal(other.status, 0, other.stderr)
  assert.equal(other.log, "", "no cluster, nothing to stop")
  assert.equal(existsSync(other.lock), true, "another job's lock stays")
})

test("private stack cleanup leaves the checkout stack and a reused postmaster PID alone", () => {
  const result = runStack("stop", { ...studio, privateStack: true, beforeRun: (context) => {
    leftover(context)
    const data = join(context.root, "private-stack", "pgdata")
    mkdirSync(data, { recursive: true })
    writeFileSync(join(data, "postmaster.pid"), `${process.pid}\n`)
  } })
  assert.equal(result.status, 1)
  assert.match(result.stderr, /does not own .*private-stack\/pgdata/)
  assert.equal(result.log, "")
  assert.ok(existsSync(join(result.root, "private-stack", "pgdata", "postmaster.pid")))
  assert.ok(existsSync(join(result.root, ".local-stack", "pgdata", "PG_VERSION")))
})

for (const alias of ["private-stack", "pgdata", "postmaster.pid"]) {
  test(`private stack cleanup refuses a symlink at ${alias}`, () => {
    const result = runStack("stop", { privateStack: true, ps: `#!/bin/sh
printf '%s/tree/bin/postgres -D %s/pgdata -c listen_addresses=\n' "$PWD" "$ERP_STACK_DIR"
`, beforeRun: ({ root }) => {
      const stack = join(root, "private-stack")
      const foreign = join(root, "foreign")
      mkdirSync(join(foreign, "pgdata"), { recursive: true })
      writeFileSync(join(foreign, "pgdata", "postmaster.pid"), `${process.pid}\n`)
      if (alias === "private-stack") {
        symlinkSync(foreign, stack)
      } else {
        mkdirSync(stack)
        if (alias === "pgdata") {
          symlinkSync(join(foreign, "pgdata"), join(stack, "pgdata"))
        } else {
          mkdirSync(join(stack, "pgdata"))
          symlinkSync(join(foreign, "pgdata", "postmaster.pid"), join(stack, "pgdata", "postmaster.pid"))
        }
      }
    } })
    assert.equal(result.log, "", "pg_ctl must not receive an aliased path or PID")
    assert.equal(result.status, 1, result.stderr)
    assert.ok(existsSync(join(result.root, "private-stack", "pgdata", "postmaster.pid")))
  })
}

test("private stack cleanup cannot delete a wrapper through a symlink at bin", () => {
  const result = runStack("stop", { privateStack: true, beforeRun: ({ root }) => {
    mkdirSync(join(root, "private-stack"))
    mkdirSync(join(root, "foreign"))
    writeFileSync(join(root, "foreign", "psql"), "keep")
    symlinkSync(join(root, "foreign"), join(root, "private-stack", "bin"))
  } })
  assert.ok(existsSync(join(result.root, "foreign", "psql")))
  assert.equal(result.status, 1, result.stderr)
})

for (const child of ["pgdata", "bin", "postmaster.pid"]) {
  test(`checkout stack cleanup refuses an alias at ${child}`, () => {
    const result = runStack("stop", { beforeRun: (context) => {
      const { root } = context
      leftover(context)
      const stack = join(root, ".local-stack")
      const target = child === "postmaster.pid" ? join(stack, "pgdata", child) : join(stack, child)
      const foreign = join(root, "foreign")
      if (child === "postmaster.pid") {
        writeFileSync(foreign, `${process.pid}\n`)
      } else {
        rmSync(target, { recursive: true })
        mkdirSync(foreign)
        writeFileSync(join(foreign, child === "pgdata" ? "PG_VERSION" : "psql"), "keep")
      }
      symlinkSync(foreign, target)
    } })
    assert.equal(result.log, "", "pg_ctl must not receive an aliased directory or PID")
    assert.equal(result.status, 1, result.stderr)
    assert.ok(existsSync(join(result.root, "foreign")))
    if (child === "bin") assert.ok(existsSync(join(result.root, "foreign", "psql")))
  })
}

test("checkout stack cleanup refuses an alias at .local-stack", () => {
  const result = runStack("stop", { beforeRun: ({ root }) => {
    const foreign = join(root, "foreign")
    mkdirSync(join(foreign, "pgdata"), { recursive: true })
    writeFileSync(join(foreign, "pgdata", "PG_VERSION"), "16\n")
    symlinkSync(foreign, join(root, ".local-stack"))
  } })
  assert.equal(result.log, "", "pg_ctl must not receive an aliased checkout stack")
  assert.equal(result.status, 1, result.stderr)
  assert.ok(existsSync(join(result.root, "foreign", "pgdata", "PG_VERSION")))
})

test("a self-hosted job holds the host lock from prepare to stop and starts clean; hosted jobs take none", () => {
  const taken = runStack("prepare", { ...studio, beforeRun: leftover })
  assert.equal(taken.status, 0, taken.stderr)
  assert.match(readFileSync(join(taken.lock, "owner"), "utf8"), /^job=obserp-studio-2 42\.1 core-flows\n/)
  assert.match(taken.log, stopped)
  assert.deepEqual(remaining(taken.root), ["bin", "unrelated"])
  assert.equal(existsSync(runStack("prepare").lock), false)
})

test("a second job waits for the lock until the holder releases it", () => {
  const result = runStack("prepare", { ...studio, freeLockOnSleep: true, beforeRun: holdLock(ownerFile(`pid=${process.pid}\n`)) })
  assert.equal(result.status, 0, result.stderr)
  assert.match(result.stderr, /Waiting for the ERP stack lock held by obserp-studio-1 41\.1 oidc-flow/)
  assert.match(result.log, /^sleep$/m)
  assert.match(readFileSync(join(result.lock, "owner"), "utf8"), /^job=obserp-studio-2 /)
})

test("a lock whose runner process is gone is replaced", () => {
  const gone = spawnSync("sh", ["-c", "exit 0"]).pid
  const result = runStack("prepare", { ...studio, beforeRun: holdLock(ownerFile(`pid=${gone}\n`)) })
  assert.equal(result.status, 0, result.stderr)
  assert.match(result.stderr, /Removing the ERP stack lock of a finished job: obserp-studio-1 41\.1 oidc-flow/)
  assert.doesNotMatch(result.log, /^sleep$/m)
  assert.match(readFileSync(join(result.lock, "owner"), "utf8"), /^job=obserp-studio-2 /)
})

test("the lock names the Runner.Worker above the step and its start time", () => {
  // comm answers Runner.Worker for pid 4242 only; every other process has 4242 as its parent.
  const ps = `#!/bin/sh
case "$*" in
  "-o comm= -p 4242") echo /runner/bin/Runner.Worker ;;
  "-o comm= -p "*) echo sh ;;
  "-o lstart= -p 4242") echo "Fri Nov 20 19:00:00 2026" ;;
  "-o ppid= -p "*) echo 4242 ;;
esac
`
  const result = runStack("prepare", { ...studio, ownerPid: null, ps })
  assert.equal(result.status, 0, result.stderr)
  assert.match(readFileSync(join(result.lock, "owner"), "utf8"), /^job=obserp-studio-2 42\.1 core-flows\npid=4242\nstart=Fri Nov 20 19:00:00 2026\n$/)
})

test("a step with no Runner.Worker above it never takes the lock, so a cancelled job leaves none behind", () => {
  const ps = `#!/bin/sh\ncase "$*" in\n  "-o comm= -p "*) echo sh ;;\n  "-o ppid= -p "*) echo 1 ;;\nesac\n`
  const result = runStack("prepare", { ...studio, ownerPid: null, ps, beforeRun: leftover })
  assert.equal(result.status, 1)
  assert.match(result.stderr, /No Runner\.Worker above this step/)
  assert.equal(existsSync(result.lock), false)
  assert.equal(result.log, "", "nothing was stopped on the way out either")
})

test("a lock whose owner pid is alive but started at another time belongs to a finished job", () => {
  const result = runStack("prepare", { ...studio, beforeRun: holdLock(ownerFile(`pid=${process.pid}\nstart=Mon Jan  1 00:00:00 2001\n`)) })
  assert.equal(result.status, 0, result.stderr)
  assert.match(result.stderr, /Removing the ERP stack lock of a finished job: obserp-studio-1 41\.1 oidc-flow/)
  assert.doesNotMatch(result.log, /^sleep$/m)
})

test("a lock whose owner is alive with the recorded start time is respected", () => {
  const started = spawnSync("ps", ["-o", "lstart=", "-p", String(process.pid)], { encoding: "utf8" }).stdout.trim()
  const result = runStack("prepare", { ...studio, freeLockOnSleep: true, beforeRun: holdLock(ownerFile(`pid=${process.pid}\nstart=${started}\n`)) })
  assert.equal(result.status, 0, result.stderr)
  assert.match(result.stderr, /Waiting for the ERP stack lock held by obserp-studio-1 41\.1 oidc-flow/)
  assert.match(result.log, /^sleep$/m)
})

test("a lock with no usable owner is abandoned after minutes, not hours, and waited for before that", () => {
  for (const owner of [undefined, "", ownerFile("pid=0\n")]) {
    const old = runStack("prepare", { ...studio, beforeRun: (context) => { holdLock(owner)(context); utimesSync(context.lock, minutesAgo(5), minutesAgo(5)) } })
    assert.equal(old.status, 0, old.stderr)
    assert.match(old.stderr, /Removing the ERP stack lock of a finished job/)
    assert.doesNotMatch(old.log, /^sleep$/m)
    const fresh = runStack("prepare", { ...studio, freeLockOnSleep: true, beforeRun: holdLock(owner) })
    assert.equal(fresh.status, 0, fresh.stderr)
    assert.match(fresh.log, /^sleep$/m, "a lock that was just made may still be getting its owner file")
  }
})

test("a prepare that fails after taking the lock gives it back", () => {
  const result = runStack("prepare", { ...studio, failUptime: true })
  assert.equal(result.status, 1)
  assert.equal(existsSync(result.lock), false, "the failed step must not strand the lock until a timeout")
  const ready = runStack("prepare", studio)
  assert.equal(existsSync(ready.lock), true, "a prepare that succeeds keeps it until stop")
})

/** Runs pgtap.sh against a fake .local-stack/bin/psql and a fake prove that record their arguments. */
function runPgtap(files, { installed = false, proveStatus = 0, database = true } = {}) {
  const root = mkdtempSync(join(tmpdir(), "pgtap-"))
  mkdirSync(join(root, "bin"))
  mkdirSync(join(root, ".local-stack", "bin"), { recursive: true })
  const log = join(root, "calls.log")
  if (database) write(join(root, ".local-stack", "bin", "psql"), `#!/bin/sh
printf 'psql %s %s\\n' "$PGUSER" "$*" >> ${JSON.stringify(log)}
case "$*" in *"select not exists"*) echo ${installed ? "f" : "t"} ;; esac
`)
  bin(root, "prove", `#!/bin/sh\nprintf 'prove %s\\n' "$*" >> ${JSON.stringify(log)}\nexit ${proveStatus}\n`)
  const result = spawnSync("sh", [pgtap, ...files], {
    cwd: root,
    env: { ...process.env, PATH: `${join(root, "bin")}:${process.env.PATH}`, PGUSER: "someone" },
    encoding: "utf8",
  })
  return { status: result.status, stderr: result.stderr, log: existsSync(log) ? readFileSync(log, "utf8") : "" }
}

test("pgtap.sh runs the files as postgres under prove with pg_prove's psql flags, with pgTAP only for the run", () => {
  const result = runPgtap(["a.sql", "b.sql"], { proveStatus: 1 })
  assert.equal(result.status, 1, "a failing file fails the step")
  const calls = result.log.trim().split("\n")
  assert.equal(calls.length, 4, result.log)
  assert.match(calls[0], /^psql postgres .*select not exists \(select from pg_extension where extname = 'pgtap'\)/)
  assert.equal(calls[1], "psql postgres -X -q -v ON_ERROR_STOP=1 -c create extension pgtap with schema extensions")
  assert.equal(calls[2], "prove --exec psql --no-psqlrc --no-align --quiet --pset pager=off --pset tuples_only=true --set ON_ERROR_STOP=1 --file a.sql b.sql")
  assert.equal(calls[3], "psql postgres -X -q -v ON_ERROR_STOP=1 -c drop extension if exists pgtap")
})

test("pgtap.sh keeps a pgTAP it did not create and needs files and a test database", () => {
  const kept = runPgtap(["a.sql"], { installed: true })
  assert.equal(kept.status, 0, kept.stderr)
  assert.doesNotMatch(kept.log, /create extension|drop extension/)
  assert.match(kept.log, /^prove .* --file a\.sql$/m)
  assert.equal(runPgtap([]).status, 2)
  const missing = runPgtap(["a.sql"], { database: false })
  assert.equal(missing.status, 1)
  assert.match(missing.stderr, /run pg-stack\.sh start first/)
  assert.equal(missing.log, "")
})
