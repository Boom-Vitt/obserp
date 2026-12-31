import assert from "node:assert/strict"
import { randomBytes } from "node:crypto"
import { basename, join } from "node:path"
import { chmod, cp, mkdir, mkdtemp, readdir, readFile, realpath, rm, stat, symlink, writeFile } from "node:fs/promises"
import { tmpdir } from "node:os"
import test from "node:test"
import { attachmentManifest, compareSnapshots, fingerprintTables, nativeBundleSource, reportFailure, requireAttachmentObjects, requireHostedRunner, runCommand, runDrill, runNativeDrill, shouldReportFailure } from "./backup-drill.mjs"

const hosted = { GITHUB_ACTIONS: "true", CI: "true", RUNNER_ENVIRONMENT: "github-hosted", RUNNER_OS: "Linux", RUNNER_TEMP: tmpdir(), PATH: process.env.PATH }
const table = (name, rows = []) => ({ schema: "drill", name, rows })
const snapshot = tables => fingerprintTables(tables)

test("complete row fingerprints ignore row/table order but retain duplicates, nulls and empty tables", () => {
  const rows = ['{"a":null,"b":1}', '{"a":null,"b":1}', '{"a":"synthetic","b":2}']
  const before = snapshot([table("items", rows), table("empty")])
  compareSnapshots(before, snapshot([table("empty"), table("items", [...rows].reverse())]))
  assert.equal(before[0].count, 0)
  assert.equal(before[1].count, 3)
  assert.throws(() => compareSnapshots(before, snapshot([table("items", rows.slice(1)), table("empty")])))
})

test("same-count changes retain exact large integer and decimal digits", () => {
  for (const [left, right] of [["9007199254740992", "9007199254740993"], ["1.0000000000000000001", "1.0000000000000000002"]]) {
    const before = snapshot([table("items", [`{"value":${left}}`])])
    const after = snapshot([table("items", [`{"value":${right}}`])])
    assert.equal(before[0].count, after[0].count)
    assert.throws(() => compareSnapshots(before, after))
  }
})

test("missing, extra and renamed empty tables and extra rows fail recovery", () => {
  const before = snapshot([table("items", ['{"id":1}']), table("empty")])
  for (const after of [
    [table("items", ['{"id":1}'])],
    [table("items", ['{"id":1}']), table("empty"), table("extra")],
    [table("items", ['{"id":1}']), table("renamed")],
    [table("items", ['{"id":1}', '{"id":2}']), table("empty")],
  ]) assert.throws(() => compareSnapshots(before, snapshot(after)))
})

test("hosted-only guard refuses local, self-hosted and non-Linux jobs", () => {
  requireHostedRunner(hosted)
  for (const env of [{}, { ...hosted, CI: "false" }, { ...hosted, GITHUB_ACTIONS: "false" }, { ...hosted, RUNNER_ENVIRONMENT: "self-hosted" }, { ...hosted, RUNNER_OS: "macOS" }]) {
    assert.throws(() => requireHostedRunner(env), /^Error: safety$/)
  }
})

async function simulatedDrill(options = {}) {
  const directory = await mkdtemp(join(tmpdir(), "drill-test-"))
  const reportPath = join(directory, "result.json")
  const calls = []
  const inputs = []
  let restored = false
  let profile
  try {
    const report = await runDrill({
      env: options.env ?? hosted,
      binDirectory: "/synthetic-pg/bin",
      reportPath,
      command: async (binary, args, { env, input }) => {
        calls.push({ binary: basename(binary), args })
        profile = env.OBSERP_DATA
        if (options.fail?.(basename(binary), args)) throw new Error("private-child-output-must-not-escape")
        if (basename(binary) === "initdb") {
          const secretDir = profile + ".secrets"
          assert.equal((await stat(secretDir)).mode & 0o777, 0o700)
          for (const name of ["admin", "auth", "rest"]) {
            const path = join(secretDir, `${name}.password`)
            assert.match(await readFile(path, "utf8"), /^[a-f0-9]{64}\n$/)
            assert.equal((await stat(path)).mode & 0o777, 0o600)
          }
          assert.notEqual(env.HOME, process.env.HOME)
        }
        if (args[0] === "backup" && args[1] === "export") {
          const backupDirectory = args[args.indexOf("--dir") + 1]
          await writeFile(join(backupDirectory, "synthetic.dump.age"), "synthetic")
        }
        if (args[0] === "backup") {
          assert.match(input, /^[a-f0-9]{64}\n$/)
          assert.equal(args.includes("--passphrase-stdin"), true)
          assert.equal(args.some(arg => arg.includes(input.trim())), false)
          assert.equal(Object.values(env).includes(input.trim()), false)
          inputs.push(input)
        }
        if (args[0] === "backup" && args[1] === "restore") restored = true
        const query = args[args.indexOf("--command") + 1]
        if (basename(binary) === "psql" && query?.includes("FROM pg_class")) {
          return JSON.stringify([{ schema: "drill", name: "entries" }, { schema: "drill", name: "empty" }])
        }
        if (basename(binary) === "psql" && query?.includes('FROM "drill"."entries"')) {
          return JSON.stringify([restored && options.mismatch ? '{"value":9007199254740992}' : '{"value":9007199254740993}'])
        }
        if (basename(binary) === "psql" && query?.includes('FROM "drill"."empty"')) return "[]"
        if (basename(binary) === "psql" && query?.includes("max(recorded_at)")) return "2026-11-13 00:00:00+00\n"
        return ""
      },
    })
    const body = await readFile(reportPath, "utf8")
    for (const input of inputs) assert.equal(body.includes(input.trim()), false)
    if (inputs.length === 2) assert.equal(inputs[0] === inputs[1], true)
    assert.doesNotMatch(body, /private-child-output|synthetic-pg|obserp-backup-drill-|900719925474099|Synthetic north|password|postgresql:|127\.0\.0\.1|\/Users\//)
    if (profile && report.stage !== "cleanup") await assert.rejects(stat(profile + ".secrets"))
    return { report, calls, body, profile }
  } finally {
    await rm(directory, { recursive: true, force: true })
    if (profile) await rm(join(profile, ".."), { recursive: true, force: true })
  }
}

test("real command errors do not expose child output", async () => {
  await assert.rejects(runCommand(process.execPath, ["-e", "process.stderr.write('private-child-output');process.exit(1)"], { env: {} }), /^Error: command failed$/)
})

test("command sends a generated passphrase through stdin and closes the pipe", async () => {
  const code = "let body = ''; process.stdin.setEncoding('utf8'); process.stdin.on('data', part => body += part); process.stdin.on('end', () => process.stdout.write(/^[a-f0-9]{64}\\n$/.test(body) ? 'input received' : 'invalid input'))"
  const output = await runCommand(process.execPath, ["-e", code], { env: {}, input: randomBytes(32).toString("hex") + "\n" })
  assert.equal(output, "input received")
})

test("refusal writes a safe failed artifact before spawning anything", async () => {
  const { report, calls } = await simulatedDrill({ env: {} })
  assert.equal(report.status, "failed")
  assert.equal(report.stage, "safety")
  assert.equal(calls.length, 0)
  assert.equal(report.rto_ms, null)
  assert.equal(report.rpo_ms, null)
})

test("drill exports, drops and recreates, then restores before complete verification", async () => {
  const { report, calls } = await simulatedDrill()
  assert.equal(report.status, "passed")
  assert.equal(report.stage, "complete")
  assert.equal(report.rpo_ms, 0)
  assert.ok(report.rto_ms >= 0)
  assert.deepEqual(report.before, report.after)
  assert.equal(report.before.tables, 2)
  assert.equal(report.before.rows, 1)
  const exportIndex = calls.findIndex(call => call.args[1] === "export")
  const dropIndex = calls.findIndex(call => call.args.includes("DROP DATABASE boombignose"))
  const createIndex = calls.findIndex(call => call.args.includes("CREATE DATABASE boombignose TEMPLATE template0"))
  const restoreIndex = calls.findIndex(call => call.args[1] === "restore")
  assert.equal(calls[restoreIndex].args.at(-1).endsWith(".dump.age"), true)
  assert.ok(exportIndex < dropIndex && dropIndex < createIndex && createIndex < restoreIndex)
  assert.deepEqual(calls.at(-1).args.slice(-4), ["-m", "immediate", "-w", "stop"])
})

test("CLI errors and same-count mismatches fail with enumerated stages and stop the cluster", async () => {
  for (const [options, stage] of [
    [{ fail: (_binary, args) => args[1] === "export" }, "backup"],
    [{ fail: (_binary, args) => args[1] === "restore" }, "restore"],
    [{ mismatch: true }, "verify"],
    [{ fail: (binary, args) => binary === "pg_ctl" && args.at(-1) === "stop" }, "cleanup"],
  ]) {
    const { report, calls } = await simulatedDrill(options)
    assert.equal(report.status, "failed")
    assert.equal(report.stage, stage)
    assert.equal(calls.at(-1).binary, "pg_ctl")
    assert.equal(calls.at(-1).args.at(-1), "stop")
  }
})

test("only failed scheduled/manual main runs are eligible for issue filing", () => {
  for (const eventName of ["schedule", "workflow_dispatch", "pull_request", "push"]) {
    for (const ref of ["refs/heads/main", "refs/heads/feature"]) {
      for (const result of ["success", "failure", "cancelled"]) {
        assert.equal(shouldReportFailure({ eventName, ref, result }), result === "failure" && ref === "refs/heads/main" && ["schedule", "workflow_dispatch"].includes(eventName))
      }
    }
  }
})

test("failure reporter creates an issue once then comments on the matching open issue", async () => {
  for (const existing of [false, true]) {
    const calls = []
    const github = {
      paginate: async () => existing ? [{ number: 205, body: "<!-- backup-recovery-drill-204 -->" }] : [],
      rest: { issues: { listForRepo: {}, create: async input => calls.push(["create", input]), createComment: async input => calls.push(["comment", input]) } },
    }
    await reportFailure(github, { repo: { owner: "synthetic-owner", repo: "synthetic-repo" }, serverUrl: "https://github.com", runId: 123 })
    assert.equal(calls[0][0], existing ? "comment" : "create")
    assert.match(calls[0][1].body, /actions\/runs\/123/)
    assert.match(calls[0][1].body, /#204/)
    assert.doesNotMatch(calls[0][1].body, /private-child-output|\/Users\//)
  }
})

test("workflow keeps the artifact allowlist and notification permission boundary", async () => {
  const workflow = await readFile(new URL("../workflows/backup-drill.yml", import.meta.url), "utf8")
  // Manual only: CI is macOS-only and the drills need a GitHub-hosted Linux runner.
  assert.match(workflow, /on:\n  workflow_dispatch:\n\n/)
  assert.doesNotMatch(workflow, /cron:|pull_request:/)
  assert.match(workflow, /continue-on-error: true\n        uses: actions\/upload-artifact@/)
  assert.match(workflow, /path: \.local-stack\/backup-drill-result\.json\n/)
  assert.doesNotMatch(workflow, /backup-drill\.mjs\n\s+continue-on-error:/)
  assert.match(workflow, /include-hidden-files: true/)
  assert.match(workflow, /if \(shouldReportFailure\(/)
  assert.match(workflow, /needs: drill\n    if: >-\n      always\(\) && needs\.drill\.result == 'failure' &&/)
  assert.doesNotMatch(workflow, /erp-drill/) // TestZeroDockerInCI guards Docker
  assert.match(workflow, /github\.ref == 'refs\/heads\/main'/)
  assert.match(workflow, /github\.event_name == 'schedule' \|\| github\.event_name == 'workflow_dispatch'/)
  assert.doesNotMatch(workflow.split("  report-failure:")[0], /issues: write/)
  assert.match(workflow.split("  report-failure:")[1], /issues: write/)
})

const nativeTools = ["obserpd", "postgres/bin/postgres", "postgres/bin/initdb", "postgres/bin/pg_ctl", "postgres/bin/psql", "postgres/bin/pg_dump", "postgres/bin/pg_restore"]

async function syntheticBundle(directory) {
  for (const tool of nativeTools) {
    await mkdir(join(directory, tool, ".."), { recursive: true })
    await writeFile(join(directory, tool), "#!/bin/sh\n", { mode: 0o755 })
  }
  return directory
}

test("native drill copies a slim portable bundle without Auth or PostgREST and refuses an installed application", async () => {
  const home = await realpath(await mkdtemp(join(tmpdir(), "native-home-")))
  try {
    const portable = await syntheticBundle(join(home, "copies", "bundle"))
    assert.equal(await nativeBundleSource({ BACKUP_DRILL_NATIVE_BUNDLE: portable, HOME: home }, "darwin"), portable)
    const installed = await syntheticBundle(join(home, "Applications", "obserp.app", "Contents", "Resources", "bundle"))
    await symlink(installed, join(home, "linked-bundle"))
    const missingKernel = join(home, "missing-kernel")
    await cp(portable, missingKernel, { recursive: true })
    await rm(join(missingKernel, "obserpd"))
    const missingPg = join(home, "missing-pg")
    await cp(portable, missingPg, { recursive: true })
    await rm(join(missingPg, "postgres", "bin", "pg_restore"))
    for (const [env, platform] of [
      [{ HOME: home }, "darwin"],
      [{ BACKUP_DRILL_NATIVE_BUNDLE: "copies/bundle", HOME: home }, "darwin"],
      [{ BACKUP_DRILL_NATIVE_BUNDLE: installed, HOME: home }, "darwin"],
      [{ BACKUP_DRILL_NATIVE_BUNDLE: join(home, "linked-bundle"), HOME: home }, "darwin"],
      [{ BACKUP_DRILL_NATIVE_BUNDLE: missingKernel, HOME: home }, "linux"],
      [{ BACKUP_DRILL_NATIVE_BUNDLE: missingPg, HOME: home }, "linux"],
      [{ BACKUP_DRILL_NATIVE_BUNDLE: portable, HOME: home }, "win32"],
    ]) await assert.rejects(nativeBundleSource(env, platform), /^Error: safety$/)
  } finally { await rm(home, { recursive: true, force: true }) }
})

test("attachment manifests catch changed bytes, modes, missing, extra and linked objects", async () => {
  const root = await realpath(await mkdtemp(join(tmpdir(), "native-files-")))
  try {
    const files = join(root, "attachments")
    await mkdir(join(files, "a0000000-0000-4000-8000-000000000001"), { recursive: true, mode: 0o700 })
    await writeFile(join(files, "11111111-1111-4111-8111-111111111111"), randomBytes(64), { mode: 0o400 })
    await writeFile(join(files, "a0000000-0000-4000-8000-000000000001", "22222222-2222-4222-8222-222222222222"), "synthetic slip", { mode: 0o400 })
    const before = await attachmentManifest(files)
    assert.deepEqual(before.map(entry => entry.path), ["11111111-1111-4111-8111-111111111111", "a0000000-0000-4000-8000-000000000001/", "a0000000-0000-4000-8000-000000000001/22222222-2222-4222-8222-222222222222"])
    const copy = async () => {
      const target = join(root, `copy-${randomBytes(4).toString("hex")}`)
      await cp(files, target, { recursive: true })
      return target
    }
    compareSnapshots(before, await attachmentManifest(await copy()))
    const changed = await copy()
    const object = join(changed, "11111111-1111-4111-8111-111111111111")
    const bytes = await readFile(object)
    bytes[63] ^= 1
    await chmod(object, 0o600)
    await writeFile(object, bytes)
    await chmod(object, 0o400)
    const mode = await copy()
    await chmod(join(mode, "11111111-1111-4111-8111-111111111111"), 0o600)
    const missing = await copy()
    await rm(join(missing, "a0000000-0000-4000-8000-000000000001", "22222222-2222-4222-8222-222222222222"), { force: true })
    const extra = await copy()
    await writeFile(join(extra, "33333333-3333-4333-8333-333333333333"), "x", { mode: 0o400 })
    for (const target of [changed, mode, missing, extra]) {
      const after = await attachmentManifest(target)
      assert.throws(() => compareSnapshots(before, after), /^Error: verification$/)
    }
    const linked = await copy()
    await symlink(join(linked, "11111111-1111-4111-8111-111111111111"), join(linked, "44444444-4444-4444-8444-444444444444"))
    await assert.rejects(attachmentManifest(linked), /^Error: attachments$/)
    const rows = [{ id: "11111111-1111-4111-8111-111111111111", size: 64 }]
    requireAttachmentObjects(rows, before)
    for (const bad of [[], [{ ...rows[0], size: 63 }], [...rows, { id: "55555555-5555-4555-8555-555555555555", size: 1 }]]) {
      assert.throws(() => requireAttachmentObjects(bad, before), /^Error: verification$/)
    }
  } finally {
    await rm(root, { recursive: true, force: true })
  }
})

async function simulatedNativeDrill(options = {}) {
  const root = await realpath(await mkdtemp(join(tmpdir(), "native-drill-test-")))
  const outside = await realpath(await mkdtemp(join(tmpdir(), "native-drill-bundle-")))
  for (const path of ["obserp/internal/kernel/uidist", "db/migrations", "packaging/postgres"]) await mkdir(join(root, path), { recursive: true })
  await writeFile(join(root, "db", "migrations", "20260101000000_synthetic.sql"), "select 1;\n")
  await writeFile(join(root, "db", "migrations", "README.md"), "not a migration\n")
  await writeFile(join(root, "db", "seed.sql"), "-- synthetic seed\n")
  await writeFile(join(root, "packaging", "postgres", "prelude-after-auth.sql"), "select 1;\n")
  if (!options.missingUiDist) await writeFile(join(root, "obserp", "internal", "kernel", "uidist", "index.html"), "<!doctype html>\n")
  if (options.envLocal) await writeFile(join(root, ".env.local"), "NEXT_PUBLIC_APP_URL=http://127.0.0.1:3000\n")
  const source = await syntheticBundle(join(outside, "bundle"))
  const calls = []
  const installs = []
  let current
  let restored = false
  const object = randomBytes(1024)
  try {
    const report = await runNativeDrill({
      root,
      env: options.env ?? { PATH: process.env.PATH, HOME: outside, BACKUP_DRILL_NATIVE_BUNDLE: source, OBSERP_DATA: "/real/profile/pg", OBSERP_PG_PORT: "54329" },
      sleep: async () => {},
      fetchImpl: async () => ({ ok: true, json: async () => ({ ok: true, app: "boombignose-erp" }) }),
      reportPath: ".local-stack/result.json",
      serve: async (cli, env) => {
        calls.push({ binary: "serve", args: [env.OBSERP_DATA], env })
        current = env.OBSERP_DATA
        installs.push({
          data: current,
          bundleEntries: (await readdir(env.OBSERP_BUNDLE)).sort(),
          migrations: await readdir(join(env.OBSERP_BUNDLE, "postgres", "migrations")),
          sourceGone: await stat(join(current, "..", "..", "source")).then(() => false, () => true),
        })
        await mkdir(join(current, "attachments"), { recursive: true, mode: 0o700 })
        await mkdir(current + ".secrets", { mode: 0o700 })
        await writeFile(join(current + ".secrets", "admin.password"), "a".repeat(64) + "\n", { mode: 0o600 })
        return { exited: new Promise(() => {}), stop: async () => { calls.push({ binary: "stop-serve", args: [] }) } }
      },
      command: async (binary, args, settings) => {
        const { env, input = "" } = settings
        calls.push({ binary: basename(binary), args, env, input })
        if (options.fail?.(basename(binary), args, env)) throw new Error("private-child-output-must-not-escape")
        if (basename(binary) === "go" && args[0] === "build" && args[1] === "-o") {
          await mkdir(join(args[2], ".."), { recursive: true })
          await writeFile(args[2], "#!/bin/sh\n", { mode: 0o755 })
          return ""
        }
        if (basename(binary) === "tar") return runCommand(binary, args, { env: { PATH: process.env.PATH } })
        if (basename(binary) !== "psql") return ""
        if (input.includes("FROM public.security_events WHERE source = 'backup'")) return "2026-11-18 15:03:32.682332+07\n"
        if (input.includes("count(*) FROM public.security_events")) return options.lateWrite ? "2\n" : "1\n"
        if (input.includes("drill_fingerprint")) {
          return JSON.stringify({ tables: [{ table: "auth.users", count: 5, sha256: restored && options.mismatch ? "b".repeat(64) : "a".repeat(64) }, { table: "public.record_attachments", count: 1, sha256: "c".repeat(64) }], acl: "d".repeat(64) })
        }
        if (input.includes("extract(epoch")) return "1795497810.625921\n"
        if (input.includes("FROM public.record_attachments")) return JSON.stringify([{ id: "11111111-1111-4111-8111-111111111111", size: options.lostObject ? 1 : 1024 }])
        return ""
      },
      exercise: async ({ phase, statePath }) => {
        const phaseEnv = { BACKUP_DRILL_NATIVE_PHASE: phase }
        calls.push({ binary: "exercise", args: [phase], env: phaseEnv })
        if (options.fail?.("exercise", [phase], phaseEnv)) throw new Error("private-child-output-must-not-escape")
        const state = JSON.parse(await readFile(statePath, "utf8"))
        if (phase === "source") {
          await writeFile(join(current, "attachments", "11111111-1111-4111-8111-111111111111"), object, { mode: 0o400 })
          await writeFile(statePath, JSON.stringify({ ...state, dump: "boombignose-20261118T080331Z.dump.age" }))
        }
        if (phase === "restore") restored = true
      },
    })
    const body = await readFile(join(root, ".local-stack", "result.json"), "utf8")
    const build = calls.find(call => call.binary === "go")
    const temp = build && join(build.args[2], "..", "..")
    return { report, calls, body, installs, temp, kept: temp ? await stat(temp).then(() => true, () => false) : false }
  } finally {
    await rm(root, { recursive: true, force: true })
    await rm(outside, { recursive: true, force: true })
  }
}

test("native drill backs up a full native profile, loses it, reinstalls and restores through Settings", async () => {
  const { report, calls, body, installs } = await simulatedNativeDrill()
  assert.deepEqual([report.status, report.stage, report.scope, report.rpo_ms], ["passed", "complete", "synthetic-native-profile", 0])
  assert.ok(report.rto_ms >= 0)
  assert.deepEqual(report.before, report.after)
  assert.deepEqual(report.attachments.before, report.attachments.after)
  assert.deepEqual([report.attachments.before.objects, report.attachments.before.bytes], [1, 1024])
  // Each install is a new profile in the drill's own folder, running this source's migrations.
  assert.equal(installs.length, 2)
  assert.notEqual(installs[0].data, installs[1].data)
  assert.deepEqual(installs.map(install => install.bundleEntries), [["obserpd", "postgres"], ["obserpd", "postgres"]])
  assert.deepEqual(installs.map(install => install.migrations), [["20260101000000_synthetic.sql"], ["20260101000000_synthetic.sql"]])
  assert.deepEqual(installs.map(install => install.sourceGone), [false, true])
  const serves = calls.filter(call => call.binary === "serve")
  for (const { env } of serves) {
    assert.equal(env.OBSERP_DATA.includes("obserp-native-drill-"), true)
    assert.notEqual(env.OBSERP_PG_PORT, "54329")
    assert.equal(env.OBSERP_LOCAL_MODELS, "0")
    assert.equal(env.HOME.startsWith(installs[0].data.split("/source/")[0]), true)
    assert.equal(env.BACKUP_DRILL_NATIVE_BUNDLE, undefined)
  }
  const index = predicate => calls.findIndex(predicate)
  const phase = name => index(call => call.env?.BACKUP_DRILL_NATIVE_PHASE === name)
  const seed = index(call => call.input?.includes("drill-outsider@example.invalid") && call.input.includes("installation_bootstrap"))
  const archive = index(call => call.binary === "tar" && call.args[0] === "-cf")
  const extract = index(call => call.binary === "tar" && call.args[0] === "-xpf")
  const firstStop = index(call => call.binary === "stop-serve")
  const order = [
    index(call => call.binary === "go" && call.args.includes("./cmd/obserp-cli")),
    index(call => call.binary === "pnpm" && call.args[0] === "build"),
    index(call => call.binary === "go" && call.args.includes("./cmd/obserpd")),
    calls.indexOf(serves[0]), seed, phase("source"), firstStop, archive, calls.indexOf(serves[1]), phase("restore"), extract, phase("verify"),
  ]
  assert.deepEqual([...order].sort((a, b) => a - b), order)
  assert.ok(order.every(position => position >= 0))
  assert.equal(calls.at(-1).args[0], "stop")
  assert.equal(calls.at(-2).binary, "stop-serve")
  for (const call of calls.filter(call => call.binary === "psql")) assert.equal(call.args.some(arg => /a{64}/.test(arg)), false)
  const outsider = /'drill-outsider@example\.invalid', crypt\('([a-f0-9]{48})'/.exec(calls[seed].input)[1]
  assert.equal(body.includes(outsider), false)
  assert.doesNotMatch(body, /private-child-output|obserp-native-drill-|drill-outsider|127\.0\.0\.1|\/Users\/|\/tmp\/|\/var\/|11111111-1111/)
})

test("native drill refuses unsafe targets and fails each recovery stage loudly", async () => {
  for (const options of [{ env: { PATH: process.env.PATH } }, { envLocal: true }]) {
    const { report, calls } = await simulatedNativeDrill(options)
    assert.deepEqual([report.status, report.stage, calls.length], ["failed", "safety", 0])
  }
  for (const [options, stage] of [
    [{ fail: (binary, args) => binary === "pnpm" && args[0] === "build" }, "build"],
    [{ missingUiDist: true }, "assemble"],
    [{ fail: (_binary, args, env) => env?.BACKUP_DRILL_NATIVE_PHASE === "source" }, "backup"],
    [{ lateWrite: true }, "snapshot"],
    [{ fail: (_binary, args, env) => env?.BACKUP_DRILL_NATIVE_PHASE === "restore" }, "restore"],
    [{ mismatch: true }, "verify"],
    [{ lostObject: true }, "verify"],
    [{ fail: (_binary, args, env) => env?.BACKUP_DRILL_NATIVE_PHASE === "verify" }, "app"],
    [{ fail: (binary, args) => basename(binary) === "obserp-cli" && args[0] === "stop" }, "cleanup"],
  ]) {
    const { report, calls, temp, kept } = await simulatedNativeDrill(options)
    assert.deepEqual([report.status, report.stage], ["failed", stage])
    if (stage !== "build" && stage !== "assemble") assert.equal(calls.at(-1).args[0], "stop")
    assert.equal(report.rto_ms, null)
    // A profile whose stack did not confirm it stopped is kept, never deleted under it.
    assert.equal(kept, stage === "cleanup")
    if (kept) await rm(temp, { recursive: true, force: true })
  }
})
