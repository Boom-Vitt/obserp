// Real parallel connections against the workflow engine: one owner per work item, no lost join when two people
// finish parallel steps, one case per admission, no work alive in a cancelled case, and no draft saved or published over another one. The server runs each caller in a REPEATABLE READ transaction and retries 40001 and 40P01 in
// a fresh one (obserp/internal/erpcore/store.go), so the sessions here do the same; a plain READ COMMITTED run follows.
// Synthetic fixtures on an isolated stack only (.local-stack, or the one named by ERP_STACK_DIR).
import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { randomUUID } from "node:crypto"
import { readFileSync, realpathSync } from "node:fs"

const stack = process.env.ERP_STACK_DIR ?? ".local-stack"
const isolation = JSON.parse(readFileSync(`${stack}/isolation.json`, "utf8"))
assert.equal(isolation.root, realpathSync(process.cwd()))
const psql = `${stack}/bin/psql`
const args = ["-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-v", "VERBOSITY=verbose", "-U", "postgres", "-d", "postgres"]
const sql = input => execFileSync(psql, args, { input, encoding: "utf8" }).trim()
assert.equal(sql("show port"), String(isolation.db))

const org = randomUUID(), nurses = Array.from({ length: 20 }, randomUUID)
const [doctor, pharmacist, billing] = [randomUUID(), randomUUID(), randomUUID()]
const officers = [randomUUID(), randomUUID()], heads = [randomUUID(), randomUUID()]
const [owner, editor, approver] = [randomUUID(), randomUUID(), randomUUID()]
const people = [...nurses.map(id => [id, "ward_nurse"]), [doctor, "practitioner"], [pharmacist, "pharmacist"], [billing, "ipd_billing"], ...officers.map(id => [id, "ar_claims_acct"]), ...heads.map(id => [id, "ward_head"])]

// Opens a transaction, waits until every session has its snapshot, then calls.
function attempt(user, call, isolationLevel, startAt) {
  const child = spawn(psql, args)
  let output = ""
  const done = new Promise((resolve, reject) => {
    child.on("error", reject)
    child.stdout.on("data", bytes => { output += bytes })
    child.stderr.on("data", bytes => { output += bytes })
    child.on("close", code => resolve({ ok: code === 0, output }))
  })
  child.stdin.end(`begin isolation level ${isolationLevel};set local statement_timeout='20s';
    select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal2","sub":"${user}"}',true);set local role authenticated;
    select pg_sleep(greatest(0,extract(epoch from '${startAt}'::timestamptz-clock_timestamp())));
    ${call};commit;`)
  return done
}
let retries = 0
async function session(user, call, isolationLevel, startAt) {
  // The server retries 3 times; 20 presses at once are far beyond one ward, so the loop only stops at a real answer.
  for (;;) {
    const result = await attempt(user, call, isolationLevel, startAt)
    if (result.ok || !/ERROR:\s+(40001|40P01):/.test(result.output)) return result
    retries++
  }
}
const soon = () => new Date(Date.now() + 1500).toISOString()
const as = (user, call) => JSON.parse(sql(`begin;select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal2","sub":"${user}"}',true) is null;
  set local role authenticated;${call};commit;`).split("\n").at(-1))
const begin = (reference, event, insured = true) => `select public.start_case('${org}','discharge','${reference}',null,'{"insured":${insured}}','${event}')`
const start = reference => as(nurses[0], begin(reference, reference)).case_id
const draft = () => as(owner, `select public.workflow_draft('${org}','discharge')`)
const save = ({ version_id: base, definition: { steps: [first, ...rest], ...other } }, minutes) =>
  `select public.save_workflow_draft('${org}','discharge','${JSON.stringify({ ...other, steps: [{ ...first, minutes }, ...rest] })}','${base}')`
const test = id => `select public.test_workflow('${org}','${id}')`
const publish = id => `select public.publish_workflow('${org}','${id}')`
const item = (caseId, step) => sql(`select id from public.work_items where case_id='${caseId}' and step_key='${step}' and not superseded`)
const take = (id, attempt = 0) => `select public.take_work('${org}','${id}',${attempt})`
const pass = (id, to, holder) => `select public.hand_over_work('${org}','${id}',${to ? `'${to}'` : "null"},${holder ? `'${holder}'` : "null"})`
const undo = (id, notDone = false) => `select public.undo_work('${org}','${id}',${notDone})`
const reverse = (id, reason = null, caseId = null) => `select public.reverse_work('${org}','${id}',${reason ? `'${reason}'` : "null"},0,${caseId ? `'${caseId.slice(0, 8)}'` : "null"})`
const cancel = (caseId, progress, reason = "wrong_number") => `select public.cancel_case('${org}','${caseId}','${reason}','${progress}')`
const poll = "select set_config('request.jwt.claims','',true);reset role;select public.fire_late_work()"
const finish = (id, outcome = "done", reason = null, attempt = 0) => `select public.finish_work('${org}','${id}','${outcome}',${reason ? `'${reason}'` : "null"},${attempt})`

// The last pharmacist leaves between the start's snapshot and its commit.
// Neither the original start nor the role-change trigger sees the other write.
async function coverageAfterStaffChange() {
  const ref = "STAFF-RR", nurse = nurses[0]
  const startCase = begin(ref, ref, false)
  const child = spawn(psql, args, { stdio: ["pipe", "pipe", "inherit"] })
  const closed = new Promise((resolve, reject) => {
    child.on("error", reject)
    child.on("close", resolve)
  })
  try {
    child.stdin.write(`begin isolation level repeatable read;
      set local idle_in_transaction_session_timeout='20s';
      select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal2","sub":"${nurse}"}',true) is not null;
      set local role authenticated;\n`)
    // Wait for psql to return the first SELECT. This transaction now holds its snapshot.
    const snapshot = await Promise.race([new Promise(resolve => child.stdout.once("data", resolve)), closed])
    assert.match(String(snapshot), /^t/)
    sql(`delete from public.user_roles where org_id='${org}' and user_id='${pharmacist}' and role_key='pharmacist'`)
    child.stdin.end(startCase + ";commit;\n")
    assert.equal(await closed, 0)
  } finally {
    if (!child.stdin.writableEnded) child.stdin.end()
    await closed
  }
  const list = () => as(nurse, `select public.my_cases('${org}')`).cases.find(c => c.reference === ref)
  const needs = x => x.needs_staff.map(s => s.name_en)
  const current = list()
  assert.deepEqual(needs(current), ["Prepare take-home medicine"])
  assert.deepEqual(needs(as(nurse, startCase)), needs(current))
  sql(`insert into public.user_roles(org_id,user_id,role_key) values('${org}','${pharmacist}','pharmacist')`)
  assert.deepEqual(needs(list()), [])
  as(nurse, cancel(current.id, "none"))
  console.log("PASS current staffing on the first list and retry after a concurrent staff change")
}

async function restartDuringRelease(isolationLevel) {
  const [mali, dao] = nurses, ref = `REUSE-${isolationLevel === "repeatable read" ? "RR" : "RC"}`
  const original = as(mali, begin(ref, ref, false)).case_id
  for (const [user, step] of [[pharmacist, "medicine"], [doctor, "summary"], [billing, "bill"], [mali, "teach"], [owner, "collect"]]) {
    const id = item(original, step)
    as(user, `${take(id)};${finish(id)}`)
  }
  // Commit Release only once Start is waiting on this very transaction, with the old case still open in its snapshot.
  const release = item(original, "release"), name = `${ref}-${org}`, now = new Date().toISOString()
  const waitFor = condition => `do $$ begin loop
    perform pg_stat_clear_snapshot();
    exit when exists (select 1 from pg_stat_activity where ${condition});
    perform pg_sleep(0.01);
  end loop; end $$`
  const closing = session(mali, `${take(release)};${finish(release)};set local application_name='close-${name}';
    ${waitFor(`application_name='start-${name}' and pg_backend_pid()=any(pg_blocking_pids(pid))`)}`, isolationLevel, now)
  sql(`set statement_timeout='20s';${waitFor(`application_name='close-${name}'`)}`)
  const opening = session(dao, `set local application_name='start-${name}';${begin(ref, `${ref}-again`, false)}`, isolationLevel, now)
  const [closed, opened] = await Promise.all([closing, opening])
  assert.ok(closed.ok && opened.ok, `${ref}\n${closed.output}\n${opened.output}`)
  const next = JSON.parse(opened.output.trim().split("\n").at(-1))
  assert.ok(next.created && next.case_id !== original, opened.output)
  as(dao, cancel(next.case_id, "none"))
  assert.equal(sql(`select status from public.workflow_cases where id='${next.case_id}'`), "cancelled", ref)
  assert.match((await session(mali, undo(release, true), isolationLevel, now)).output, /ERROR:\s+55000: undo_too_late/)
  assert.match((await session(heads[0], reverse(release, "not_done"), isolationLevel, now)).output, /ERROR:\s+55000: work_changed/)
  assert.equal(sql(`select status='done' and restarted from public.workflow_cases where id='${original}'`), "t", ref)
}

async function run(isolationLevel) {
  await restartDuringRelease(isolationLevel)
  const caseId = start(`RACE-${isolationLevel === "repeatable read" ? "RR" : "RC"}`)
  const must = async (user, call) => { const r = await session(user, call, isolationLevel, soon()); assert.ok(r.ok, r.output) }

  const medicine = item(caseId, "medicine"), summary = item(caseId, "summary")
  await must(pharmacist, `${take(medicine)};${finish(medicine)}`)

  // 20 nurses press "take" on the same work.
  const teach = item(caseId, "teach"), at = soon()
  const takes = await Promise.all(nurses.map(user => session(user, take(teach), isolationLevel, at)))
  const winners = takes.filter(r => r.ok)
  assert.equal(winners.length, 1, takes.map(r => r.output).join("\n"))
  assert.ok(takes.filter(r => !r.ok).every(r => /ERROR:\s+55000: work_already_taken/.test(r.output)), takes.map(r => r.output).join("\n"))
  assert.equal(sql(`select assignee='${nurses[takes.findIndex(r => r.ok)]}' from public.work_items where id='${teach}'`), "t")
  assert.equal(sql(`select count(*) from public.work_item_events where work_item_id='${teach}' and kind='taken'`), "1")
  // Every nurse was alerted, and the one take ended all of those alerts; the winner's later steps start new ones.
  assert.equal(sql(`select count(*)||' '||count(read_at) from public.notifications where work_item_id='${teach}' and event='work_queued'`), `${nurses.length} ${nurses.length}`)

  // The summary and the bill are finished at the same moment; the claim pack needs both.
  const bill = item(caseId, "bill")
  await must(doctor, take(summary))
  await must(billing, take(bill))
  const together = soon()
  const finishes = await Promise.all([session(doctor, finish(summary), isolationLevel, together), session(billing, finish(bill), isolationLevel, together)])
  assert.ok(finishes.every(r => r.ok), finishes.map(r => r.output).join("\n"))
  assert.equal(sql(`select count(*) from public.work_items where case_id='${caseId}' and step_key='check_pack' and status='queued'`), "1")

  // Both officers ask to finish the pack at once: one does. Then both take the recheck at once, and each other way round after it was
  // sent back. Whoever finished the pack never gets it, also when that person is the first to press.
  for (const [outcome, reason] of [["send_back", "wrong_amount"], ["correct", null]]) {
    const pack = item(caseId, "check_pack"), at = soon()
    const packs = await Promise.all(officers.map(user => session(user, `${take(pack)};${finish(pack)}`, isolationLevel, at)))
    assert.equal(packs.filter(r => r.ok).length, 1, packs.map(r => r.output).join("\n"))
    const author = officers[packs.findIndex(r => r.ok)], second = officers.find(id => id !== author)
    assert.equal(sql(`select done_by from public.work_items where id='${pack}'`), author)
    const again = item(caseId, "again"), next = soon()
    const rechecks = await Promise.all([author, author, second, owner].map(user => session(user, take(again), isolationLevel, next)))
    assert.deepEqual(rechecks.map(r => r.ok), [false, false, true, false], rechecks.map(r => r.output).join("\n"))
    assert.ok(rechecks.slice(0, 2).every(r => /ERROR:\s+22023: own_recheck/.test(r.output)), rechecks.map(r => r.output).join("\n"))
    // Nor can an owner hand it to the author, while it is free or taken.
    for (const holder of [second, null]) assert.match((await session(owner, pass(again, author, holder), isolationLevel, soon())).output, holder ? /invalid_person/ : /work_changed/)
    // Giving it back and taking it race: the author still has no moment to slip in.
    const back = soon()
    const swaps = await Promise.all([session(second, `select public.release_work('${org}','${again}')`, isolationLevel, back), ...Array.from({ length: 4 }, () => session(author, take(again), isolationLevel, back))])
    assert.ok(swaps[0].ok && swaps.slice(1).every(r => !r.ok), swaps.map(r => r.output).join("\n"))
    const attempt = JSON.parse(swaps[0].output.trim().split("\n").at(-1)).attempt
    assert.equal(attempt, 1)
    await must(second, `${take(again, attempt)};${finish(again, outcome, reason, attempt)}`)
    assert.equal(sql(`select count(*) from public.work_items where assignee=not_user or done_by=not_user`), "0")
  }
  assert.equal(sql(`select status||' '||round from public.work_items where id='${item(caseId, "send")}'`), "queued 1")

  // Twenty nurses start the same admission, each from a form of their own.
  const reference = `SAME-${isolationLevel === "repeatable read" ? "RR" : "RC"}`, admitted = soon()
  const starts = await Promise.all(nurses.map((user, i) => session(user, begin(reference, `${reference}-${i}`), isolationLevel, admitted)))
  assert.ok(starts.every(r => r.ok), starts.map(r => r.output).join("\n"))
  const answers = starts.map(r => JSON.parse(r.output.trim().split("\n").at(-1)))
  assert.equal(answers.filter(a => a.created).length, 1)
  assert.equal(new Set(answers.map(a => a.case_id)).size, 1)
  assert.equal(sql(`select count(*) from public.workflow_cases where org_id='${org}' and reference='${reference}'`), "1")

  // Cancelling races Take, Done, a second cancel, a new start of the same number and the poller. Whoever comes first, a cancelled case has no open
  // work and no unread work alert, and a case that is still open lost nothing.
  for (const race of ["take", "finish", "cancel", "start", "poll"]) {
    const ref = `GONE-${race}-${isolationLevel === "repeatable read" ? "RR" : "RC"}`, gone = start(ref), work = item(gone, "medicine"), at = soon()
    if (race === "finish") await must(pharmacist, take(work))
    if (race === "poll") {
      // Late work, and taken work whose holder lost the role where no trigger sees it: the poller alerts on one and gives back the other.
      sql(`update public.work_items set due_at=now()-interval '1 minute' where case_id='${gone}';
        update public.work_items set status='taken',assignee='${nurses[5]}',taken_at=now() where id='${work}'`)
    }
    const when = race === "finish" || race === "poll" ? soon() : at
    const other = { take: [pharmacist, take(work)], finish: [pharmacist, finish(work)], cancel: [nurses[1], cancel(gone, "none", "patient_stays")],
      start: [nurses[1], begin(ref, `${ref}-again`)], poll: [owner, `select pg_sleep(0.4);${poll}`] }[race]
    // The poller meets a cancel that has not committed yet, so it waits with the old item in hand.
    const first = cancel(gone, "none") + (race === "poll" ? ";select pg_sleep(1)" : "")
    const [ended, met] = await Promise.all([session(nurses[0], first, isolationLevel, when), session(...other, isolationLevel, when)])
    const refused = r => /ERROR:\s+55000: (work_changed|case_in_progress)/.test(r.output)
    assert.ok([ended, met].every(r => r.ok || refused(r)) && (ended.ok || met.ok), `${race}\n${ended.output}\n${met.output}`)
    if (race === "cancel") assert.equal([ended, met].filter(r => r.ok).length, 1, "one person cancels it")
    if (race === "start" || race === "poll") assert.ok(ended.ok && met.ok, `${ended.output}\n${met.output}`)
    assert.equal(sql(`select status from public.workflow_cases where id='${gone}'`), ended.ok || race === "cancel" ? "cancelled" : "open")
    assert.equal(sql(`select count(*) from public.work_items i join public.workflow_cases c on c.id=i.case_id where c.org_id='${org}' and c.status='cancelled' and i.status in ('queued','taken')`), "0", race)
    assert.equal(sql(`select count(*) from public.notifications n join public.work_items i on i.id=n.work_item_id where i.case_id='${gone}' and i.status='cancelled' and n.read_at is null and n.event<>'work_cancelled'`), "0", race)
    if (race === "start") {
      const again = JSON.parse(met.output.trim().split("\n").at(-1))
      assert.equal(sql(`select id from public.workflow_cases where org_id='${org}' and reference='${ref.toUpperCase()}' and status='open'`), again.created ? again.case_id : "")
    }
  }

  // Passing work on races Take, Done, giving back a whole shift and a second head. One of them wins; nobody loses work they took unseen, and
  // the item has one holder, who is the one the last event names.
  const [mali, dao, colleague] = nurses
  for (const race of ["take", "finish", "release", "head"]) {
    const passed = start(`PASS-${race}-${isolationLevel === "repeatable read" ? "RR" : "RC"}`), pills = item(passed, "medicine")
    await must(pharmacist, `${take(pills)};${finish(pills)}`)
    const work = item(passed, "teach"), holder = race === "take" || race === "head" ? null : mali
    if (holder) await must(mali, take(work))
    const at = soon()
    const other = { take: [mali, take(work)], finish: [mali, finish(work)], release: [mali, `select public.release_all_work('${org}')`], head: [heads[1], pass(work, dao, null)] }[race]
    const [handed, met] = await Promise.all([session(heads[0], pass(work, colleague, holder), isolationLevel, at), session(...other, isolationLevel, at)])
    assert.ok([handed, met].every(r => r.ok || /ERROR:\s+55000: (work_changed|work_already_taken)/.test(r.output)) && (handed.ok || met.ok), `${race}\n${handed.output}\n${met.output}`)
    if (race !== "release") assert.notEqual(handed.ok, met.ok, `${race}: one of the two wins\n${handed.output}\n${met.output}`)
    const [status, assignee] = sql(`select status||' '||coalesce(assignee::text,'-') from public.work_items where id='${work}'`).split(" ")
    assert.equal(assignee, handed.ok ? colleague : { take: mali, finish: mali, release: "-", head: dao }[race], race)
    assert.equal(status, handed.ok ? "taken" : { take: "taken", finish: "done", release: "queued", head: "taken" }[race], race)
    assert.equal(sql(`select coalesce(to_user::text,case when kind in ('taken','done') then actor_id::text end,'-') from public.work_item_events where work_item_id='${work}' order by seq desc limit 1`), assignee, race)
  }
  // Undo races the next person's Take, and for the last step a new start of the same number: never both.
  for (const race of ["take", "start"]) {
    const ref = `UNDO-${race.toUpperCase()}-${isolationLevel === "repeatable read" ? "RR" : "RC"}`, undone = as(nurses[0], begin(ref, ref, false)).case_id
    const quick = async (user, step) => { const id = item(undone, step); await must(user, `${take(id)};${finish(id)}`); return id }
    let last = await quick(pharmacist, "medicine")
    if (race === "start") {
      for (const [user, step] of [[doctor, "summary"], [billing, "bill"], [mali, "teach"], [owner, "collect"]]) await quick(user, step)
      last = await quick(mali, "release")
      assert.equal(sql(`select status from public.workflow_cases where id='${undone}'`), "done")
    }
    const who = race === "take" ? pharmacist : mali, at = soon()
    const next = race === "take" ? [billing, take(item(undone, "bill"))] : [dao, begin(ref, `${ref}-again`, false)]
    const [back, went] = await Promise.all([session(who, undo(last, true), isolationLevel, at), session(...next, isolationLevel, at)])
    assert.ok(back.ok || /ERROR:\s+55000: undo_too_late/.test(back.output), back.output)
    const began = went.ok && (race === "take" || JSON.parse(went.output.trim().split("\n").at(-1)).created)
    assert.notEqual(back.ok, began, `${race}\n${back.output}\n${went.output}`)
    assert.equal(sql(`select status from public.work_items where id='${last}'`), back.ok ? "taken" : "done")
    assert.equal(sql(`select count(*) from public.workflow_cases where org_id='${org}' and reference='${ref}' and status='open'`), "1")
  }
  // A supervisor reversing a Done races the next person's Take and Done, the person's own Undo, a second supervisor, a cancel and the poller. Where both
  // would contradict each other one wins; nobody is left holding work that was withdrawn, and whoever had it is told.
  for (const race of ["take", "finish", "undo", "head", "cancel", "poll"]) {
    const reversed = start(`BACK-${race}-${isolationLevel === "repeatable read" ? "RR" : "RC"}`), pills = item(reversed, "medicine")
    await must(pharmacist, `${take(pills)};${finish(pills)}`)
    const next = item(reversed, "bill")
    if (race === "finish") await must(billing, take(next))
    if (race === "poll") sql(`update public.work_items set due_at=now()-interval '1 minute' where id='${next}'`)
    const at = soon()
    // There is no pharmacy head. Both covering administrators need the code supplied by the ward.
    const other = { take: [billing, take(next)], finish: [billing, finish(next)], undo: [pharmacist, undo(pills)], head: [editor, reverse(pills, null, reversed)],
      cancel: [heads[0], cancel(reversed, "started")], poll: [owner, poll] }[race]
    const [back, met] = await Promise.all([session(owner, reverse(pills, null, reversed), isolationLevel, at), session(...other, isolationLevel, at)])
    assert.ok([back, met].every(r => r.ok || /ERROR:\s+55000: (work_changed|next_finished|undo_too_late)/.test(r.output)), `${race}\n${back.output}\n${met.output}`)
    if (race === "take" || race === "poll") assert.ok(back.ok && (met.ok || race === "take"), `${race}\n${back.output}\n${met.output}`)
    else assert.notEqual(back.ok, met.ok, `${race}: one of the two wins\n${back.output}\n${met.output}`)
    const undone = back.ok || race === "undo" || race === "head"
    assert.equal(sql(`select status||coalesce(' '||assignee,'') from public.work_items where id='${pills}'`), `${undone ? "taken" : "done"} ${pharmacist}`, race)
    assert.equal(sql(`select status from public.work_items where id='${next}'`), undone ? "withdrawn" : race === "finish" ? "done" : "cancelled", race)
    assert.equal(sql(`select count(*) from public.work_item_events where work_item_id='${pills}' and kind in ('undone','reversed')`), undone ? "1" : "0", race)
    assert.equal(sql(`select count(*) from public.notifications where work_item_id='${next}' and recipient_id='${billing}' and event='work_moved' and read_at is null`),
      back.ok && (race === "finish" || (race === "take" && met.ok)) ? "1" : "0", race)
  }
  assert.equal(sql(`select count(*) from public.notifications n join public.work_items i on i.id=n.work_item_id where i.org_id='${org}' and i.status='withdrawn' and n.read_at is null and n.event<>'work_moved'`), "0")

  // Two editors save over the same copy: first when that opens a draft, then over the draft itself.
  for (const step of ["opening a draft", "changing the draft"]) {
    const base = draft(), at = soon()
    const saves = await Promise.all([session(owner, save(base, 61), isolationLevel, at), session(editor, save(base, 62), isolationLevel, at)])
    assert.deepEqual(saves.map(r => r.ok).sort(), [false, true], `${step}\n${saves.map(r => r.output).join("\n")}`)
    assert.match(saves.find(r => !r.ok).output, /ERROR:\s+55000: draft_changed/)
    assert.equal(draft().definition.steps[0].minutes, saves[0].ok ? 61 : 62)
  }
  // Publishing races one more save. Either the save was first and nothing goes live, or what was tested goes live; a
  // save just behind it then starts the next draft, from the same content.
  const tested = draft()
  as(owner, test(tested.version_id))
  const now = soon()
  const [published, saved] = await Promise.all([session(approver, publish(tested.version_id), isolationLevel, now), session(editor, save(tested, 63), isolationLevel, now)])
  assert.ok(published.ok || saved.ok, `${published.output}\n${saved.output}`)
  for (const r of [published, saved]) assert.ok(r.ok || /ERROR:\s+55000: draft_changed/.test(r.output), r.output)
  const after = draft()
  if (published.ok) assert.deepEqual([after.live, after.version], [tested.definition, tested.version + (saved.ok ? 1 : 0)])
  else assert.deepEqual([after.status, after.tested_at, after.definition.steps[0].minutes], ["draft", null, 63])
}

try {
  sql(`begin;
    insert into auth.users(id) values ${people.map(([id]) => `('${id}')`).join(",")};
    insert into public.organizations(id,name,slug) values('${org}','Synthetic take race','take-race-${org}');
    insert into public.memberships(org_id,user_id,role) values ${people.map(([id]) => `('${org}','${id}','member')`).join(",")};
    insert into public.user_roles(org_id,user_id,role_key) values ${people.map(([id, role]) => `('${org}','${id}','${role}')`).join(",")};
    insert into auth.users(id) values ('${owner}'),('${editor}'),('${approver}');
    insert into public.memberships(org_id,user_id,role) values('${org}','${owner}','owner'),('${org}','${editor}','admin'),('${org}','${approver}','admin');
    commit;`)
  // The claim pack is rechecked before it is sent, here by the two claims officers.
  const { version_id: builtin, definition } = draft()
  const recheck = { ...definition.steps.find(s => s.key === "check_pack"), key: "again", recheck_of: "check_pack", after: ["check_pack"], locked: false, max_rounds: null,
    outcomes: [{ key: "correct", name_th: "ถูกต้อง", name_en: "Correct" }, { key: "send_back", name_th: "ส่งกลับ", name_en: "Send back", goto: "check_pack" }] }
  const steps = [...definition.steps.map(s => (s.key === "send" ? { ...s, after: ["again"] } : s)), recheck]
  const first = as(editor, `select public.save_workflow_draft('${org}','discharge','${JSON.stringify({ ...definition, steps })}','${builtin}')`)
  assert.deepEqual(first.problems, [])
  as(owner, test(first.version_id))
  as(owner, publish(first.version_id))
  await coverageAfterStaffChange()
  await run("repeatable read")
  assert.ok(retries > 0, "the sessions never collided, so this proved nothing")
  await run("read committed")
  console.log(`PASS 20 simultaneous takes leave one owner, two simultaneous finishes queue the next step once, 20 simultaneous starts open one case, a cancelled case keeps no open work or alert whatever it met, a recheck never reaches whoever finished the step, passing work on leaves one holder whatever it met, undoing Done never takes the next person's work away, reversing one tells whoever had it and never meets a later Done, and parallel saves and publishes keep one draft (${retries} serialization retries)`)
} finally {
  sql(`begin;delete from public.organizations where id='${org}';delete from auth.users where id in (${[...people.map(([id]) => id), owner, editor, approver].map(id => `'${id}'`).join(",")});commit;`)
}
