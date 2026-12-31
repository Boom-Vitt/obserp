import assert from "node:assert/strict"
import { execFile } from "node:child_process"
import { existsSync, mkdtempSync, mkdirSync, readFileSync, realpathSync, rmSync, symlinkSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { join, resolve } from "node:path"
import test from "node:test"
import { fileURLToPath } from "node:url"
import { promisify } from "node:util"

const exec = promisify(execFile)
const runner = fileURLToPath(new URL("./pgtap-all.sh", import.meta.url))

async function fixture(t) {
  const root = mkdtempSync(join(realpathSync(tmpdir()), "pgtap-all-"))
  t.after(() => rmSync(root, { recursive: true, force: true }))
  await exec("git", ["init", "-q", root])
  const scripts = join(root, ".github", "scripts")
  mkdirSync(scripts, { recursive: true })
  for (const dir of ["bin", "lib", "share/extension", "include"]) {
    mkdirSync(join(root, "pg", dir), { recursive: true })
  }
  writeFileSync(join(root, "pg", "share", "extension", "vector.control"), "")
  writeFileSync(join(root, "pg", "bin", "psql"), String.raw`#!/bin/sh
. "$SYNC/wait.sh"
while [ "$#" -gt 0 ]; do
  if [ "$1" = -f ]; then
    case "$2" in
      a-fail.sql) echo 'A failure'; exit 1 ;;
      a-tail.sql) touch "$SYNC/a-recorded"; wait_for_file "$SYNC/b-done"; exit $? ;;
      b-pass.sql) echo 'B passed'; exit 0 ;;
    esac
  fi
  shift
done
`, { mode: 0o755 })
  writeFileSync(join(root, "wait.sh"), String.raw`wait_for_file() {
  for _ in $(seq 600); do [ ! -f "$1" ] || return 0; sleep 0.05; done
  echo "Timed out waiting for $1" >&2
  return 1
}
`)
  writeFileSync(join(scripts, "pg-stack.sh"), String.raw`#!/bin/sh
set -eu
. "$SYNC/wait.sh"
if [ "$1" = start ]; then
  [ "$CASE" != B ] || wait_for_file "$SYNC/a-recorded"
  [ ! -f "$ERP_STACK_DIR/foreign" ] || exit 1
  printf '%s\n' "$ERP_STACK_DIR" >"$SYNC/$CASE-stack-dir"
  case "$CASE" in
    pgdata-alias) ln -s "$SYNC/foreign" "$ERP_STACK_DIR/pgdata"; exit 1 ;;
    replaced-stack)
      mv "$ERP_STACK_DIR" "$ERP_STACK_DIR.orig"
      mv "$SYNC/foreign" "$ERP_STACK_DIR"
      exit 1 ;;
  esac
  mkdir -p "$ERP_STACK_DIR/bin"
  cp "$ERP_PG_TREE/bin/psql" "$ERP_STACK_DIR/bin/psql"
  echo "stack $CASE"
  echo "postgres $CASE" >"$ERP_STACK_DIR/postgres.log"
elif [ "$1" = stop ]; then
  printf '%s\n' "$ERP_STACK_DIR" >"$SYNC/$CASE-stop-dir"
  [ "$CASE" != D ]
elif [ "$CASE" = replaced-stage ]; then
  printf '%s\n' "$ERP_PG_TREE" >"$SYNC/$CASE-stage-dir"
  mv "$ERP_PG_TREE" "$ERP_PG_TREE.orig"
  mv "$SYNC/foreign" "$ERP_PG_TREE"
  exit 1
fi
`)
  for (const name of ["a-fail.sql", "a-tail.sql", "b-pass.sql"]) writeFileSync(join(root, name), "select 1;\n")

  const run = (id, files, stack = "") => exec("sh", [runner, ...files], {
    cwd: root,
    env: {
      ...process.env,
      SYNC: root,
      CASE: id,
      OBSERP_PG_BIN: join(root, "pg", "bin"),
      PGTAP_OUT: join(root, "reports"),
      PGTAP_STACK_DIR: stack,
    },
    timeout: 45_000,
  }).then(({ stdout }) => ({ code: 0, stdout }), ({ code, stdout, stderr }) => ({ code, stdout, stderr }))
  return { root, run }
}

test("concurrent pgTAP runs keep their own failures even with the same output directory", async (t) => {
  const { root, run } = await fixture(t)
  // B truncates the old shared records after A has recorded its failure, but before A reads it back.
  const stack = join(root, "gate-stack")
  const aRun = run("A", ["a-fail.sql", "a-tail.sql"], stack)
  const bRun = run("B", ["b-pass.sql"]).finally(() => writeFileSync(join(root, "b-done"), ""))
  const [a, b] = await Promise.all([aRun, bRun])
  assert.equal(b.code, 0, JSON.stringify(b))
  assert.equal(a.code, 1, JSON.stringify(a))
  assert.match(a.stdout, /^  FAIL: a-fail\.sql/m)
  const aStack = readFileSync(join(root, "A-stack-dir"), "utf8").trim()
  const bStack = readFileSync(join(root, "B-stack-dir"), "utf8").trim()
  assert.equal(aStack, join(realpathSync(root), "gate-stack"))
  assert.notEqual(bStack, aStack)
  assert.equal(readFileSync(join(root, "A-stop-dir"), "utf8").trim(), aStack)
  assert.equal(readFileSync(join(root, "B-stop-dir"), "utf8").trim(), bStack)
  assert.equal(existsSync(aStack), false)
  assert.equal(existsSync(bStack), false)
  const dir = (result) => result.stdout.match(/^pgTAP logs: (.+)$/m)?.[1]
  assert.notEqual(dir(a), dir(b))
  for (const [result, id] of [[a, "A"], [b, "B"]]) {
    assert.match(dir(result), /\/reports\/run\.\d+\.[A-Za-z0-9]+$/)
    assert.equal(readFileSync(join(dir(result), "stack.log"), "utf8"), "stack " + id + "\n")
    assert.equal(readFileSync(join(dir(result), "postgres.log"), "utf8"), "postgres " + id + "\n")
  }
  assert.equal(readFileSync(join(dir(a), "status.txt"), "utf8"), "FAIL 0 1 a-fail.sql\nPASS 0 0 a-tail.sql\n")
  assert.equal(readFileSync(join(dir(b), "status.txt"), "utf8"), "PASS 0 0 b-pass.sql\n")
  assert.match(readFileSync(join(dir(a), "run.log"), "utf8"), /^A failure$/m)
  assert.match(readFileSync(join(dir(b), "run.log"), "utf8"), /^B passed$/m)

  mkdirSync(stack)
  const occupied = await run("C", ["b-pass.sql"], stack)
  assert.equal(occupied.code, 1, JSON.stringify(occupied))
  assert.equal(existsSync(join(root, "C-stack-dir")), false)
  assert.equal(existsSync(stack), true)

  const leakedStack = join(root, "failed-stop-stack")
  const failedStop = await run("D", ["b-pass.sql"], leakedStack)
  assert.equal(failedStop.code, 1, JSON.stringify(failedStop))
  assert.match(failedStop.stderr, /could not stop PostgreSQL/)
  assert.equal(existsSync(leakedStack), true)
  assert.equal(readFileSync(join(dir(failedStop), "postgres.log"), "utf8"), "postgres D\n")
})

test("a symlink and .. cannot turn a fresh stack into an existing sibling", async (t) => {
  const { root, run } = await fixture(t)
  const physical = join(root, "physical")
  const foreign = join(root, "stack")
  mkdirSync(join(physical, "child"), { recursive: true })
  mkdirSync(foreign)
  writeFileSync(join(foreign, "foreign"), "keep")
  symlinkSync(join(physical, "child"), join(root, "alias"))

  const result = await run("alias", ["b-pass.sql"], `${root}/alias/../stack`)
  assert.notEqual(result.code, 0, JSON.stringify(result))
  assert.deepEqual({
    stopped: existsSync(join(root, "alias-stop-dir")),
    foreign: existsSync(join(foreign, "foreign")),
    created: existsSync(join(physical, "stack")),
  }, { stopped: false, foreign: true, created: false })
})

test("supplied stack paths reject symlink parents and .. even if their target is unused", async (t) => {
  const { root, run } = await fixture(t)
  mkdirSync(join(root, "parent"))
  symlinkSync(join(root, "parent"), join(root, "alias"))
  for (const [id, stack] of [
    ["symlink-parent", `${root}/alias/stack`],
    ["parent-traversal", `${root}/parent/../stack`],
  ]) {
    const result = await run(id, ["b-pass.sql"], stack)
    assert.notEqual(result.code, 0, JSON.stringify(result))
    assert.equal(existsSync(join(root, `${id}-stack-dir`)), false)
  }
})

for (const id of ["pgdata-alias", "replaced-stack", "replaced-stage"]) {
  test(`runner cleanup refuses a ${id}`, async (t) => {
    const { root, run } = await fixture(t)
    const foreign = join(root, "foreign")
    const stack = join(root, "owned")
    mkdirSync(foreign)
    writeFileSync(join(foreign, "foreign"), "keep")
    const result = await run(id, ["b-pass.sql"], stack)
    const protectedDir = id === "pgdata-alias" ? foreign : id === "replaced-stack" ? stack
      : resolve(root, readFileSync(join(root, "replaced-stage-stage-dir"), "utf8").trim())
    assert.notEqual(result.code, 0, JSON.stringify(result))
    assert.deepEqual({
      stopped: existsSync(join(root, `${id}-stop-dir`)),
      foreign: existsSync(join(protectedDir, "foreign")),
      stack: existsSync(stack),
    }, { stopped: false, foreign: true, stack: id !== "replaced-stage" })
  })
}
