# Workflow engine: build contract for steps 1–7

2026-12-20. Parent plan: `hospital-claim-loop.md` (rules and reasons). This file is the contract between the database,
server and UI work. If code and this file disagree, stop and report; do not invent a second shape.
Made-up data only. No migration is applied to a live database, and nothing is deployed or pushed, by this work.

## Decisions taken here

- **Money decisions stay where they are.** An expense is decided by `transition_expense_claim`, which allows only the claimant's
  assigned manager. The engine follows the claim's status through a trigger; "Done" never approves money.
  So receipt work is assigned to that **person**, not to a role queue.
- **Escalation has one level**: the step's `escalate_role` at that site; if nobody holds it, owners and admins. One alert per item per round.
- **Pause** stops automatic starts, deadline alerts and AI suggestions. Handover continues, or a patient would be stuck. On resume, a late item alerts once.
- **Facts are fixed when a case starts.** A step whose condition is false is skipped at once.
- **Owner-approved defaults** from the parent plan's decision table apply. Restricted documents stay off until a privacy approver turns them on.

## Definition (jsonb, at most 64 KiB, at most 40 steps)

```json
{"trigger":"manual|expense_submitted|his_import",
 "facts":[{"key":"insured","name_th":"มีประกัน","name_en":"Insured"}],
 "steps":[{"key":"check_pack","block":"task|notify","name_th":"…","name_en":"…",
   "role":"ar_claims_acct","assignee":null,"after":["summary","bill"],
   "when":{"fact":"insured","is":true},"minutes":15,"escalate_role":"acct_manager","place":"obserp|his",
   "outcomes":[{"key":"done","name_th":"เสร็จแล้ว","name_en":"Done"},
               {"key":"more_info","name_th":"…","name_en":"…","goto":"check_pack"}],
   "max_rounds":3,"locked":false,"skill":null}]}
```

A step may also hold `"recheck_of":"<earlier step>"` (see "Recheck by a second person"); leaving the key out means no recheck, and `null` is refused.
Facts are booleans, at most 3. `assignee` is null or `"expense_manager"`. `when`, `escalate_role`, `skill` may be null.
`notify` tells the role and completes at once. `skill` is null or a key from the closed skill list (`insurer_letter`, `bill_check`).
Unknown keys, HTML, URLs and code are refused.

## Tables (`public`, RLS on and forced, no direct grants; all access through functions)

- `workflow_definitions(org_id, key, name_th, name_en, live_version_id, paused, paused_by, paused_at, paused_reason null)`
- `workflow_versions(id, org_id, key, version, status draft|published|retired, definition, editors uuid[], updated_at, updated_by null, tested_at, tested_by, published_by, published_at)`
- `workflow_cases(id, org_id, key, version_id, site_code null, reference, facts, subject_type null, subject_id null, event_key, status open|done|cancelled, is_test, opened_by, opened_at, closed_at, closed_by null, cancel_reason null, revision)`, unique `(org_id, event_key)`; at most one open case per subject, and per `(org_id, key, reference, site_code)`.
  Every write updates `revision` first, so parallel REPEATABLE READ writers collide (40001, retried by the server) instead of missing a join
- `work_items(id, org_id, case_id, step_key, round, attempt, role_key, origin_role_key, site_code, only_user null, status queued|taken|done|skipped|cancelled|withdrawn, superseded, superseded_by null, assignee null, done_by null, not_user null, triage, problem_reason null, outcome null, back_reason null, back_from null, tell_user null, created_at, taken_at, done_at, due_at null, alerted_at null)`; one live row per `(case_id, step_key, round)`
- `work_item_events(id, org_id, work_item_id, actor_id null, from_user null, to_user null, kind, from_status, to_status, detail jsonb, at)`, append-only: no update or delete, for anyone.
  Two exceptions, both made by the table's own foreign keys: removing a whole organisation, and clearing a person (`actor_id`, `from_user`, `to_user`) when that account is erased.
  Kinds: `queued`, `skipped`, `taken`, `released`, `returned`, `problem`, `done`, `superseded`, `cancelled`, `reassigned`, `late`, `seen`, `handed_over`, `undone`, `reversed`, `withdrawn`, `restored`; `detail` holds `step`, `round`,
  and `outcome`, `goto` or `reason` where they apply

`reference` is an admission or claim number: `^[A-Za-z0-9][A-Za-z0-9/_-]{0,39}$`. Never a name.

## Engine rules

1. Advance: for each step with no live item, if `when` is false insert `skipped`; else if every `after` step is done or skipped, insert `queued`. Repeat until stable. All items finished → case `done`.
2. State change, next items, notifications, events and audit row commit together. The same `event_key` or a repeated finish creates nothing new.
3. An outcome with `goto` supersedes the live items of that step and of every step downstream of it, then advances with `round+1`. Past `max_rounds`, the new item goes to `escalate_role`.
4. Eligible: active member, holds `role_key`, has `work:access`, and either an active binding containing the site, or is an unbound owner or admin, or the item has no site. `only_user` narrows this to that person (still an active member).
5. Nobody eligible → `triage=true`, shown to owners and admins. What else they may see: "What owners and admins may see and do".
6. `take` is one conditional update. `release` puts it back. Deactivating a member, removing the role or removing the site binding releases their taken items.
7. `problem` moves the item to `escalate_role` with a reason code and clears the assignee; `return` sends it back to `origin_role_key`.
8. Reads and writes recheck eligibility every time. Another organisation, site or role gets "not found", never a hint that it exists.
9. Notification text is fixed: `You have new work. / คุณมีงานใหม่` or `Work is late. / มีงานเกินเวลา`, link `/my-work`. No reference, name or amount. Notify every eligible person for a role queue; for `only_user`, that person only. If the source already notifies that person about the same thing (expense → `hr_approval_requested`), do not send a second one.
   A late item is also listed, read only (`can_take` and `can_finish` false), last in the list (first for a head), for whoever may be alerted about it: the step's
   `escalate_role` at that site, or owners and admins when nobody holds it. The right comes from the published step and is rechecked on every read, so it ends
   with the role, the site binding, or the item. Actions on it still answer `work_not_found`.
   Owners and admins may take a role item in triage, or one escalated to them. An `only_user` item is never taken by anyone else, triage or not.
   `start_case` on a paused workflow is refused with `workflow_paused`, and `start_options` leaves it out.
   Each alert stores its `work_item_id`, shown nowhere in its text or link. When the item is taken, finished, cancelled, replaced by a later round or
   moved to another role, its unread `work_queued` and `work_late` alerts become read for everyone who got them, in the same transaction. Back in a
   queue, a late alert still holds and whoever can take the item is told anew. A person who loses the role, site or membership has theirs read too.
10. New notification events: `work_queued`, `work_late`, `work_cancelled` (see "Cancelling a case"), `work_moved` (see "Handing over"), all under `work:access`, with the existing per-event preferences.

## Engine details settled while building ticket A

- Triage: a role item goes to owners and admins at that site, who may act on it. An `only_user` item in triage is shown to them read only.
- Who may act on a queued item may also report a problem or return it without taking it first. `return_work` needs a role other than `origin_role_key`, else `work_changed`,
  and clears `problem_reason`. Repeating `take` or `finish` (same person, same outcome) succeeds and changes nothing.
- For an item decided elsewhere, `finish`, `problem` and `return` answer `work_decided_elsewhere`. Its `role_key` and `site_code` are null.
- A caller without membership or `work:access`: `work_forbidden` from `my_work`, `start_options`, `start_case`; `work_not_found` from the item functions.
- `start_case`: unknown workflow or site → `work_not_found`. An organisation with sites must name one, else `work_forbidden` (an item without a site is open to its role everywhere).
  `facts` must answer every fact of the workflow with true or false. `event_key` is stored scoped to workflow and site, at most 200 characters.
- Each submission of an expense claim is its own event. The trigger never raises: on failure it logs a warning, and `fire_late_work()` repairs an open case
  (claim already decided, or the manager changed) at the next poll. A case that failed to open is not created later; the manager still has `hr_approval_requested`.
- A test run opens a case with `private.workflow_open(…, p_test => true)`, closes items with `private.work_complete`, moves the clock with
  `private.work_alert_late(p_now, p_case)`, and rolls back its sub-transaction, because history cannot be deleted.
- `workflow_draft`: `live` is the live definition or null, `editors` is an array of user ids.
- `record_reply` starts at 120 minutes; the parent plan gives no figure. Template steps have no `skill` until ticket G.
- `ar_claims_acct` and `acct_manager` also receive `work:access` and `notifications:access`.

## Functions (first argument `p_org_id uuid`; `authenticated` unless noted)

| Function | Returns |
|---|---|
| `my_work(p_org_id, p_team boolean)` | jsonb array of WorkItem, what the caller holds first, then nearest deadline, at most 200. `false` = taken by me or mine only; `true` = also everything I could take |
| `take_work(p_org_id, p_id, p_attempt integer default 0)`, `release_work(p_org_id, p_id, p_attempt integer default 0, p_not_done boolean default false)`, `return_work(…)` | WorkItem |
| `finish_work(p_org_id, p_id, p_outcome text, p_reason text default null, p_attempt integer default 0)` | WorkItem; `p_reason` only for a recheck that sends work back |
| `report_work_problem(p_org_id, p_id, p_reason text, p_attempt integer default 0)` | WorkItem; reason is `waiting_person`, `missing_information`, `system_down`, `wrong_queue`, `other` |
| `team_work(p_org_id)` | jsonb array of WorkItem, late first, at most 500: "Handing over" |
| `hand_over_options(p_org_id, p_id)` | `{"holder": id\|null, "holder_name", "people": [{id, name}]}` |
| `hand_over_work(p_org_id, p_id, p_to, p_holder, p_attempt integer default 0)` | WorkItem, as in `team_work` |
| `release_all_work(p_org_id)` | `{"released", "alone"}` |
| `undo_work(p_org_id, p_id, p_not_done, p_attempt)` | WorkItem: "Undoing Done" |
| `reverse_work(p_org_id, p_id, p_reason, p_attempt, p_case_code text default null)` | WorkItem, as in `team_work`: "Reversing someone's Done" |
| `start_options(p_org_id)` | live manual workflows with facts and the caller's sites; `paused`: those the caller could start if they were not paused, with `reason`; `leads`: the caller may have a team to look after; `many_cases`: more than 3 cases are open at their branches (yes or no, never which) |
| `start_case(p_org_id, p_key, p_reference, p_site_code, p_facts jsonb, p_event_key text)` | `{"case_id","created"}`. Caller must hold a role used by the workflow at that site, be its `ward_head` where the workflow has one, or be an owner or admin |
| `my_cases(p_org_id)` | `{"cases":[…]}`: open cases the caller may cancel or started, and those with a Done they may reverse, newest first, at most 500. See "Cancelling a case" and "Reversing someone's Done" |
| `cancel_case(p_org_id, p_case_id, p_reason text, p_progress text)` | `{"case_id","reference"}`; `p_progress` is what the caller saw |
| `confirm_cancelled_work(p_org_id, p_id, p_event_id uuid default null)` | `{"id"}`. A cancellation needs only the item ID. A move needs its displayed event ID. A missing or older event cannot dismiss another move. Repeating the acknowledgement is harmless. |
| `fire_late_work()` — role `ai_action_worker` only | number of items alerted |
| `workflow_setup(p_org_id)` | definitions with live version, draft version, paused, counts. `workflows:access` |
| `workflow_draft(p_org_id, p_key)` | `{version_id, version, status, definition, problems[], tested_at, editors, live, publishers, updated_at, updated_by}`. `workflows:access` |
| `save_workflow_draft(p_org_id, p_key, p_definition, p_base_version_id)` | same; opens a draft from live when none exists; a stale base is refused. `workflows:edit` |
| `test_workflow(p_org_id, p_version_id)` | `{ok, runs:[{facts, timeline:[{step,role,at_minute,due_minute,state}], finished}]}` for every fact combination, on the real engine with `is_test`, nothing sent, rows removed; sets `tested_at` when all finish. `workflows:edit` |
| `publish_workflow(p_org_id, p_version_id)` | draft shape. `workflows:approve`; refused to anyone in `editors`, with open problems, or tested before the last edit |
| `discard_workflow_draft(p_org_id, p_version_id)` | draft shape of what is left. `workflows:edit` or `workflows:approve`: "The way out" |
| `pause_workflow(p_org_id, p_key, p_paused, p_reason)` | setup row; the reason is `system_down`, `wrong_steps`, `other` or null ("not said"), and is dropped on resume. `workflows:approve` or `workflows:edit` |
| `workflow_live(p_org_id, p_key)` | `{cases_open, steps:[{key, queued, taken, late, triage, problem, oldest_at}], stuck:[WorkItem without reference, case_id and handover]}`. `workflows:access` |
| `workflow_metrics(p_org_id, p_key, p_from date, p_to date)` | `{cases_done, cases_cancelled, case_minutes_median, steps:[{key, samples, wait_minutes_median, touch_minutes_median, returned, late}]}` from `work_item_events`; null medians below 1 sample; test cases excluded. A cancelled case is counted only in `cases_cancelled` |
| `workflow_today(p_org_id)` | Today, see below. Read only |
| `my_expense_approver(p_org_id)` | `{"assigned":bool,"name":text\|null}`: who decides a claim the caller would send now. `expenses:access` |

Refusals raise one lowercase code as the message: `work_not_found` P0002, `work_forbidden` 42501,
`work_already_taken` / `work_changed` / `draft_changed` / `workflow_paused` / `case_facts_differ` / `case_in_progress` / `case_money_taken` / `undo_too_late` / `next_finished` / `patient_released` / `settle_later_work` 55000,
`work_decided_elsewhere` / `own_recheck` / `own_reversal` / `undo_unconfirmed` / `invalid_person` / `invalid_outcome` / `invalid_reason` / `invalid_reference` / `invalid_facts` / `invalid_definition` / `workflow_untested` / `workflow_incomplete` / `own_change` 22023.
HTTP: P0002 → 404, 42501 → 403, 55000 → 409, 22023 → 422, body `{"error":"<code>"}`.

WorkItem: `{id, case_id, reference, workflow_key, workflow_th, workflow_en, step_key, step_th, step_en, role_key, role_th, role_en, site_code, site_name,
status, round, attempt, mine, assignee_name, created_at, taken_at, due_at, late, triage, problem_reason, place, recheck, outcomes[], link, can_take, can_finish, can_pass}`, and `handover` from `my_work` and the actions only, and `cancelled`, `moved` and `undo_until` from `my_work` only (`undo_until` also after Done).
Beside `undo_until`, `supervisor: {role_th, role_en}` is who can reverse it later; null is an owner or admin, because nobody at the branch heads the step.
After a result that sent work back too often, the answer to `finish_work` has `passed_to: {role_th, role_en}`: the team that has it now.
`link` is a path inside the app when the decision is made elsewhere (`/expenses/<id>`); then `can_finish` is false.

## Definition problems (block publishing; each `{code, step}`)

`no_steps`, `missing_name`, `missing_role`, `unknown_role`, `missing_minutes`, `missing_escalation`, `unknown_step`, `cycle`, `unknown_fact`,
`bad_goto` (must point upstream and avoid repeating an external action), `after_release`, `locked_changed` (a locked template step is missing, or its `when`, `outcomes`, `locked` or
locked predecessors changed), `fact_dead_end`, `bad_recheck`, `open_role`. Saving a draft with problems is allowed.

A locked step's `block` and `assignee` count as well as its `when`, `outcomes` and `locked`. Its locked predecessors are read through
unlocked steps (`check_pack` → `send` → `record_reply`), so removing `send` must leave `record_reply` after `check_pack`.

`after_release` prevents a task, including a recheck, anywhere downstream of release. Put it before release. Notifications can follow release.
For each combination of facts, a send-back may replace a payment, insurer submission or release only if that action is still waiting for the decision. This includes parallel work and paths through skipped steps. The discharge exception is `record_reply.more_info` returning to `check_pack` after `send` because the insurer has requested more information. At runtime, a send-back also checks for a completed release and unsettled external work.

### Draft and test rules for ticket B

- Every save gives the draft a **new `version_id`** and clears `tested_at`. A save, test or publish naming an older id answers `draft_changed`,
  so two editors cannot overwrite each other and nobody can publish content that changed after the test or after they read it.
- `editors` keeps everyone who ever saved this draft, across saves. Anyone in it gets `own_change` on publish.
- **The way out when every publisher has edited the draft** is to discard it (`discard_workflow_draft`). The draft is closed and kept in the record, and the next one starts from the live version, or from the built-in
  template when nothing is live, with no editors. Then one person makes the change and another publishes it. "Whoever didn't make the last change may publish" was refused: a small last edit by a colleague would let someone
  publish their own earlier change unseen. `publishers` counts the people who may still publish this draft; at 0 the page explains it and offers the button. `updated_by` names who saved last, for "changed by someone else".
- The test timeline has one row per step and round; `state` is `queued`, `taken`, `done`, `skipped`, `cancelled` or `late`.
- `draft.live` is the live definition, or null.

Settled while building ticket B:

- **A skipped step holds nothing back**, so a locked step's locked predecessors are checked for every combination of facts. An unlocked step
  between two locked ones may not get a condition that skips it where both are needed. This is `locked_changed`, although the links look intact.
  The fact behind a locked condition may not be renamed, and only the template can lock a step; both are `locked_changed` too.
- **`invalid_definition` (nothing saved)** also covers: a missing step key (`goto` is the only optional one), a trigger other than the built-in one
  (a discharge that listened for expenses would take them over), any fact in a workflow that starts by itself, names over 120 characters,
  more than 20 outcomes, and minutes or rounds outside 1 to 999999. Empty names, roles and minutes can be saved and are listed as problems.
- `assignee: expense_manager` on any step other than the template's own is `missing_role`. `fact_dead_end` is a task without an outcome that moves
  forward (with its step), or an answer that leaves no task at all (`step` null).
- `version_id` names the draft, or the live version when there is no draft. An id that is unknown, older or another organisation's answers `draft_changed`.
- In a test run everyone finishes exactly at the deadline, and each outcome with `goto` is used once (at most ten per run). `late` marks work nobody can finish.
  Only a run in which some work was done and the case ended is `finished`. A failed test clears `tested_at`. A test writes no activity row.
- `workflow_live.stuck` holds late, triage and problem items, at most 200. `assignee_name` and `link` are always null; use `status` to tell taken from waiting.
- Metrics use Bangkok days, both included; an item counts on the day it was finished. Wait is all its time in a queue, touch all its time taken (null when nobody
  pressed take). `returned` counts work that came back to the step, by `goto` or by `return_work`. Medians are rounded to 0.1 minute; notices are not samples.

### Two rules added after ticket A

- **One open case per admission.** For the same organisation, workflow, site and reference, `start_case` while a case is open returns that case with
  `created:false` for a new key or a matching request, including concurrent starts. An open admission takes precedence over an older finished request for that reference. A cancelled form still returns `work_changed` even after a replacement opens. Use a fresh key to start again after completion or cancellation. Test cases are exempt.
  If the facts differ from the open case, refuse with `case_facts_differ` (55000), so a wrong insurance answer is noticed.
  An `event_key` already used for another reference is refused with `invalid_reference`; before, it answered with the other admission's case.
- **`discharge` is not live by default.** An organisation's first use creates it as a draft with no editors; it goes live only through test and publish.
  `expense_approval` is live by default, because it only mirrors a rule that already exists.

## Recheck by a second person (phase 1, second part)

```json
{"key":"recheck_pack","recheck_of":"check_pack","block":"task","role":"ar_claims_acct","assignee":null,"after":["check_pack"],
 "outcomes":[{"key":"correct","name_th":"ถูกต้อง","name_en":"Correct"},
             {"key":"send_back","name_th":"ส่งกลับแก้ไข","name_en":"Send back","goto":"check_pack"}], "…":"the other keys as in any step"}
```

**The rule.** Whoever **finished** the checked step in this round can never hold or finish the recheck. "Finished" is `work_items.done_by`: the person who pressed
the result, not who took it first, gave it back, or reported a problem. "This round" is the checked step's item that is live now: after "send back" someone else may redo
the step, and then that person is the one refused, also if it is the person who did the last recheck.

**Where it is enforced.** A recheck item is created with `not_user` = the `done_by` of the checked item. It cannot go stale: sending the checked step back also
replaces the recheck. A table constraint refuses any row whose `assignee` or `done_by` is `not_user`, so no function, present or future, and no owner or admin can hand it over.

| Route | What happens for that person |
|---|---|
| `my_work`, alerts | Not offered, not told, also as owner or admin. A late recheck, or one in triage, is still shown read only to whoever follows up such work |
| `take_work`, `finish_work`, `report_work_problem`, `return_work` | `own_recheck` (22023, HTTP 422), also in a race and also as owner or admin. Someone without the role still gets `work_not_found` |
| `release_work` | The holder gives it back; it returns to everyone but `not_user` |
| A head: `return_work`, problem → `escalate_role`, rounds past `max_rounds` | The item changes role, `not_user` stays. `not_user` is never among the people it can be handed to, and may not choose who gets it |
| Nobody else can do it | `triage`: owners and admins, without `not_user`. It is never offered to the same person. Giving a second person the role or site ends the triage and tells them |

**Skipped, or finished by the system.**
- The checked step is not needed for this case (`when` is false): the recheck is skipped at once too. There is nothing to check, and like any skipped step it holds
  nothing back. `workflow_problems` and the engine use one function for this, `private.workflow_runs`.
- The checked step was finished by no person on record (`done_by` null: the system finished it, or that account was erased): the recheck still has to be done, and
  nobody is refused, because no one would be checking their own work. Publishing already refuses a recheck of a notice or of a claim decision, the two things the system finishes.

**Sending back** needs `p_reason`: `missing_information`, `wrong_information`, `missing_document`, `wrong_amount` or `other`, else `invalid_reason`; any other
result given a reason is also `invalid_reason`. It is the step's `goto`, so the checked step and all that follow start a new round and `max_rounds` of the checked
step applies. The reason is kept as `back_reason` on the recheck item and in its `done` event. The same press again succeeds only with the same result and reason.

**Definition.** `bad_recheck` (blocks publishing) unless: the recheck and the checked step are both tasks for a role; the checked step is not itself a recheck;
the results are exactly `correct` and `send_back` with `goto` = the checked step (names may change); and for every combination of answers in which the recheck is
needed, it waits for the checked step, directly or through other steps. On a locked step `recheck_of` counts like its results: adding, changing or losing it is
`locked_changed`. An open recheck between two locked steps is checked like any other open step. The built-in workflows have none.

**Test.** A test run has no people: steps are finished by nobody, so it assumes a second person is there. It sends work back once and passes it the next time.

**Undo.** Before release, revert the branch. Afterwards, take the step out of the draft and publish; open cases keep their version, and owners and admins can finish a recheck
in triage. The new columns are nullable and nothing else reads them.

## Handover, in My work only

`handover` = `{"given":{name, at}|null, "reversed":{name, at, reason}|null, "answers":[{name_th, name_en, value}], "from":[{step_th, step_en, name, at}], "back":{step_th, step_en, name, at, outcome_th, outcome_en, reason}|null}`.
- `from`: the finished tasks right before this one, through skipped steps and notices, in the workflow's order; for a recheck also the checked step. `name` is null when no person is on record.
- `back`: set when a result of another step sent the work here in this round (`back_from`). `reason` is null when that result has no reason list (the insurer's "More information needed").
- `reversed`: who reversed the last Done, and what had really happened, until it is done again.
- `given`: who handed it to the person who has it now. `answers`: the answer to a question of the case ("Insured: yes"), only on a step that waits directly for a step that depends on it. So the cashier knows whether the
  patient is insured or pays alone, and nobody else is told; never an amount.
- Only `my_work` and the actions return it, and an action only while the caller may still act on or follow the item: the people who can open that case. It is never in an alert, `workflow_live`,
  `workflow_today`, `workflow_metrics`, a test or the activity log.
- A problem that a head returned to its team is not a new round: it shows as before, without `back`.

## Handing over

"A team's open work" is a role item (never an expense, which belongs to one person), queued or taken, late or not. Migration `…516`.

| Who | Sees in `team_work` | May pass it on |
|---|---|---|
| A head: holds the step's `escalate_role` at that site | all open work of the steps they head, with its number | yes |
| Owner, admin at that site | all open work of the site: step, branch, holder, lateness, **no number** (next section) | yes |
| The holder | their own work, in `my_work` | no: they give it back, one item or all at once |
| Anyone else, another site, another organisation, IT | nothing | `work_not_found` |

- **`hand_over_work(p_org_id, p_id, p_to, p_holder, p_attempt integer default 0)`**. `p_to` is a person, or null for "back to the team". `p_holder` is who the screen showed (null: nobody); if that is no longer true, `work_changed`,
  so nobody loses work they have just taken. Passing it to whoever already has it changes nothing.
- **To whom**: an active person who holds at that site the role the work waits for, or the step's own role when it was moved to a head (it then returns to that role and its problem ends), or an owner or
  admin when it is in triage. Never `not_user`. Anyone else is `invalid_person`. `hand_over_options(p_org_id, p_id)` lists exactly these people, without the holder; an empty list means that nobody else at the
  branch can do it, and the screen says so. A name falls back to the e-mail address, so two people without a name can be told apart.
- **The recheck rule**: whoever finished the checked step may not choose who rechecks it, nor send it back: `own_recheck`. The table constraint still stands behind it.
- The work is then `taken` by the new person; the deadline does not change. They may give it back.
- **Told inside the app**, whatever their notification settings: the new holder finds it first in My work, with who gave it and when (`handover.given`), and gets `work_queued`. The old holder finds it in My work, read only
  (`moved: {event_id, name, at, to}`; `to` null is "the team"), until they press "Got it" (`confirm_cancelled_work`), and gets `work_moved`: `Work you had is no longer with you. / งานของคุณไม่ได้อยู่กับคุณแล้ว`. It ends with the role or site, and
  when they get the work again. Nobody is told about what they did themselves.
- **In the record**: a `handed_over` event with the actor, `from_user` and `to_user`. Both are cleared when an account is erased, like `actor_id`. The activity log holds who passed which item, not the names.
- **End of a shift**: `release_all_work(p_org_id)` gives back every role item the caller holds, all or none → `{"released", "alone"}`. `alone` counts those that nobody else at the branch can do; `release_work` answers
  `alone` for its one item. The screen then says to tell the head. Giving work back does not alert the person who gave it back.
- For `send` and `collect` a bulk or unconfirmed return keeps the HIS check pending. An individual holder who verified the external action has not happened can explicitly set `not_done` when returning an item. This records their check in restricted history. It cannot clear an existing `to_correct` obligation. When taking over, check the HIS even if a previous reversal said the work had not happened at that time.

## Undoing Done

Each item starts at `attempt: 0`. Giving work back, changing its holder or queue, restoring a cancelled item, Undo and Reverse advance this number without changing the item ID or workflow round. Take, Release, Return, Finish, Report a problem, Hand over, Undo and Reverse send the attempt displayed when the action was chosen. The end-of-shift command releases the caller’s current holdings. Marking a notice as seen only acknowledges it. An omitted attempt means zero. Under the case lock, an old attempt returns `work_changed` (409), except for an exact retry of the last handover, Undo or Reverse after a lost response. A late alert or acknowledgement alone does not invalidate that retry. Returning work to its original holder still requires a fresh confirmation. The read-only stuck list omits this counter.

`undo_work(p_org_id, p_id, p_not_done boolean, p_attempt integer default 0)`: the person who pressed Done, for **5 minutes**, while they still hold the role and site.

- **Not while someone has what followed, or did something with it**: an item of any later step that is taken or finished, was passed on, or had a problem reported, the same person's next step included. Taken and given back
  untouched does not count. Also not when another result has since sent that work back, the case was cancelled, or the number was started again. All are `undo_too_late`, and the screen names the role that can still reverse it
  (next section); once the patient was released, `patient_released`.
- **What happens**, in one transaction: the work is `taken` by the same person again, with its old deadline; it never returns to a queue by itself. What followed becomes `withdrawn` with its alerts read; it is never late, and
  its round does not count. A result that had sent work back is undone whole: the replaced items come back as they were, and those in a queue alert again. A finished case is open again. E-mail and push already sent cannot be called back.
- **In the record**: the `done` event stays, then `undone`, `withdrawn` and `restored`. Measurement counts only the last Done, and nothing that was withdrawn.
- **`send`, `collect` and `release` have a stricter rule.** The insurer's papers, the money and the patient are outside this system, so undoing the record must never stand in for calling them back. The person has to state that it
  **did not happen** (`p_not_done` true, kept in the event); without it, `undo_unconfirmed`. If it did happen, Done was right, and the supervisor reverses it, saying what was done about it.
  Refusing undo here would be worse: a mistaken "money collected" lets a patient leave unpaid. After undoing `collect` the cashier holds it again, so the ward still cannot end the case over it.
- A failed press keeps the button while time is left: whoever has the next work may give it back.
- `undo_until` (a time, or null) is in the answer to `finish_work`, and in `my_work` for work the caller finished that can still be undone, so it survives a reload. The message after Done names the number.

## Reversing someone's Done

`reverse_work(p_org_id, p_id, p_reason, p_attempt, p_case_code text default null)`: a supervisor takes back a Done that the person can no longer undo, or is not there to undo, **as long as nothing that followed is finished**.

| Who, at that branch | May reverse |
|---|---|
| The head of the step (`escalate_role`; for the payment and the claim steps the accounting manager) | yes |
| Owner, admin, when the step is theirs to see (next section), judged as it was when it was done | yes |
| Owner, admin, where nobody holds the step's `escalate_role` | yes; they see the step, the branch, who finished it and when, but the number only by the rules of the next section |
| Whoever pressed that Done, though one of the above | only when nobody else above could: else `own_reversal` |
| Whoever may not recheck it (`not_user`) | `own_recheck` |
| Anyone else, another branch or organisation | `work_not_found` |

- **Refused**: a later step is finished (`next_finished`: that one is reversed first); the patient was released (`patient_released`; the screen says to correct the payment or claim in the HIS and contact the patient or insurer);
  the case was cancelled, the number was started again, or this Done no longer stands (`work_changed`).
- **Which work depends on this step?** Undo and Reverse follow active dependencies only. In self-pay cases a skipped insurance step cannot connect a summary to a payment. A later payment or insurer submission in hand or awaiting settlement blocks an earlier reversal (`settle_later_work`). A forced transfer to a queue, including loss of access, keeps that obligation until the holder checks the source system. A holder may individually confirm and return untouched work. A `to_correct` obligation survives even a voluntary return. An ordinary Undo has the stricter downstream checks above.
- **`release` itself** can be reversed for one day, by the ward head, while the patient is still there or is back. The case is open again.
- **What really happened** is asked for `send`, `collect` and `release`: `not_done` (it did not happen), `taken_back` (the claim was recalled, the money returned, the patient is back), and for the first two `to_correct`
  (it happened, but wrongly, and will be corrected). Without it `undo_unconfirmed`; any other word, or a reason for another step, is `invalid_reason`. Other steps are confirmed on the screen only.
- **What happens**, in one transaction: the work is `taken` again by the person who finished it, who is told (`work_queued`, and `handover.reversed`); if they can no longer do it, it waits for the team. Re-evaluate eligibility using current staffing when reopening or restoring work. The deadline does not change.
  A reversed payment therefore stays with the cashier, and the ward cannot cancel the case over it. If that person went home, the head hands it over. All that followed is `withdrawn`, exactly as for undo, and starts again, with a
  new alert, when the step is done again.
- **Whoever had following work is told**, as when it is passed on: `work_moved`, and in My work, read only until "Got it", `moved: {event_id, name, at, to: null, waits_for: {step_th, step_en}}`.
- **In the record**: `done` stays, then `reversed` with the actor, the old result and the reason, and `withdrawn` for each item. These details stay in restricted work events. The shared activity log omits the reason and previous result. Measurement as for undo: only the Done that stands, and nothing withdrawn.
- **The recheck rule holds**: the next recheck excludes whoever does the step the next time, and nobody reverses a recheck of their own work. Every write locks the case first, so Take, Done, Undo, cancel and the poller come before
  it or find the work changed.
- **The way in** is "Open cases": `my_cases` adds `reversible: [{id, attempt, step_key, step_th, step_en, name, at}]`, `closed_at` (null while open; a case finished less than a day ago is listed last for the ward receipt below or whoever may reverse its
  release) and a null `reference` for the third row above.
- For a hidden number, obtain the eight-character case code from the identified case in the ward's Open cases list. Confirm it before reversal. The code is the first eight hexadecimal characters of the case ID and only distinguishes cases. At a ward without a head, the nurse who started or released the case can still read the code during the one-day reversal window while they hold the release role at that site. This receipt has no additional action. The server still checks authority and refuses a mismatch. If the response is lost, the phone retries the original confirmation once with the same attempt and reason.

## What owners and admins may see and do

They run the organisation; they do not treat the patients. An owner or admin sees a number, and may take or finish a step, only when

1. they hold its role at that site themselves, or
2. it is in triage: nobody at the site holds its role (or only the person a recheck excludes), or
3. it is escalated to them: moved to the role `owner` or `admin`, or late at a site where nobody holds the step's `escalate_role`, so the alert came to them.

| Route | Owner or admin, otherwise |
|---|---|
| `my_work`, `take_work`, `finish_work`, `release_work`, `return_work`, `report_work_problem`, `undo_work` | not listed; `work_not_found` |
| `team_work`, `hand_over_options`, `hand_over_work` | every open role item of the site with `reference` and `case_id` null, and no `handover` |
| `my_cases`, `cancel_case` | case numbers for cases they started, cases with an open item visible by 1 to 3, and cases where they stand in for a missing `ward_head` before money is involved or a missing accounting manager afterwards. Covering a missing ward head alone gives no financial-stage number. Withdrawn work cannot grant fresh late access. |
| `start_case`, `start_options` | as before. Whoever types a number learns whether it is open at that site, and nothing more |
| `workflow_live`, `workflow_today`, alerts, activity log | never a number, for anyone |

- **A small organisation** keeps working: where the owner does everything, every step is in triage and they stand in for every head.
- `technology_ops` adds nothing: a person with IT duties who is also an admin sees and does what an admin does.
- An `only_user` item in triage (an expense whose approver left) is still shown to them read only.

## Cancelling a case

A mistyped number, a patient who stays, a transfer or a death must not leave work and late alerts behind. Only cases started by hand; an expense follows its claim.

**Who may cancel an open case.** "Finished" is a task with a result, in any round; a notice is not.

| | Nothing finished | A step finished | The claim was sent or answered | Payment taken, or being taken |
|---|---|---|---|---|
| The person who started it, or a colleague with the same role at that site | yes | `case_in_progress` | `case_in_progress` | `case_money_taken` |
| `ward_head` at that site | yes | yes, warned | yes, warned | `case_money_taken` |
| The supervisor of the payment step at that site (`escalate_role`, the accounting manager) | – | – | – | yes, warned |
| Owner, admin, for a case with an open step they may see (see above) | yes | yes, warned | yes, warned | yes, warned |
| Owner, admin, where the site has no `ward_head` (no accounting manager, once money is involved) | as that person | as that person | as that person | as that person |

- **After a shift change** the starter's team may cancel, because the nurse who typed the wrong number goes home and a night shift may have no ward head. It is limited to people who
  hold, at that site, a role of this workflow that the starter holds there too, and to the time before anything is finished: nothing is lost, the case can be started again, and the record says who.
  Every role that may *start* a case is too wide: a cashier must not end the ward's case. If the starter has left or lost the role, the ward head does it.
- **The claim** (`send` or `record_reply` finished): the insurer has the papers and the system cannot call them back. Cancelling is allowed, with a warning first; whoever finished those steps is told.
- **Money** (`collect` finished, or taken by a cashier who may have the cash in hand): the ward may not end it. Someone who answers for the money does, after it is settled, or the cashier gives
  the work back first. The cashier is told, and keeps it in My work until they confirm. A `to_correct` reversal preserves `claim` or `money` progress even when the item returns to the team queue.
- `p_progress` is `none`, `started`, `claim` or `money`, as the screen showed it. If it is no longer true, `work_changed`, and the person sees the new state before deciding.
- Everyone else, another organisation or site, a test case or an expense: `work_not_found`. A case that is closed already: `work_changed`; the same press again by the same person succeeds.

**Reasons:** `wrong_number`, `patient_stays`, `transferred`, `died`, `other`, else `invalid_reason`. No free text.

**What happens**, in one transaction: queued and taken work becomes `cancelled` with an event each, so its alerts are read and it can never become late; finished work keeps its history; the case gets
`status`, `closed_at`, `closed_by` and `cancel_reason`. The same number can be started again; the old form's `event_key` then answers `work_changed`, never "already started".
Every write takes the case first, so Take, Done, the poller and a second cancel either come before it or find the work cancelled. The activity log says who and when, not why: its readers are many, and a death is
the patient's business. The reason is in the case, and shown to those below.

**Who is told.** Whoever had taken the cancelled work, and whoever finished a claim or payment step, except the person who cancels: one `work_cancelled` alert each, always
`Work you had was cancelled. / งานของคุณถูกยกเลิก`, link `/my-work`. `work_items.tell_user` holds that person, so My work shows the item, read only and first, with
`cancelled: {name, at, reason}`, until they press "Got it" (`confirm_cancelled_work`, kept as a `seen` event). That does not depend on notification settings, and ends with the role or site like any other work.

**The way in.** "Case started" shows the number and a "Cancel this case" button. My work has a third list, "Open cases", from `my_cases`:
`{id, reference, workflow_th, workflow_en, site_code, opened_at, opened_by_name, progress, held, refusal}`. It holds the cases the caller may cancel, all open ones of the site for a ward head, and those
the caller started; `refusal` is the code they would get, or null, and `held` counts the people at work on it now.

**Measurement.** `cases_cancelled` counts cases closed on those days; their steps, deadlines and returns are in no other figure. This includes an expense its owner withdrew.

**Undo.** Before release, revert. Afterwards take the execute right from `cancel_case`; the new columns are nullable.

## IT and AI team: `technology_ops`

| | `workflows` | Sees |
|---|---|---|
| `technology_ops` | access, create, edit; may pause and resume | setup, draft, test, live, measurement. Never a reference, case id or person, except the colleague who saved the draft last |
| owner, admin | all five | as before |

- **Publishing** needs `workflows:approve` and not being in `editors`. A person with both roles who edited gets `own_change`. Saving again after someone else's test clears the test and keeps every
  editor, so it has to be tested again and published by someone who never saved this draft. The only way to clear its editors is to discard the draft, which drops their changes too.
  Where the owner lets IT make staff accounts, IT gives a new one only workspace roles whose every right it holds itself, so it cannot make its own second person.
- **Pause and resume** need `workflows:edit` or `workflows:approve`, so a custom editor role may pause too: stopping is safe, and resuming only brings back a version someone else approved.
- **No case numbers.** `my_work`, `start_options`, `start_case` need `work:access` and a step's role; `technology_ops` has neither. Because an editor chooses the roles, `open_role` blocks publishing a step
  whose `role` or `escalate_role` is `technology_ops` or `member`: the first would give IT the case numbers, the second everyone. A person who is also, say, a ward nurse still sees the ward's work as a nurse.
- **Undo:** a migration that deletes the three `technology_ops` rows from `role_permissions`. Drafts and published versions stay.

## HTTP (`/api/v2/workflow/…`)

`GET my-work?team=1` `{items, as_of}` · `POST work/take|release|return|finish|problem` `{id, outcome?, reason?, attempt?, not_done?}` (all send `attempt`, `finish` takes the outcome and optional reason, `problem` takes the reason and `release` accepts `not_done`) ·
`POST work/seen` `{id, event_id?}` · `GET team` `{items, as_of}` · `GET work/people?id=` · `POST work/pass` `{id, to, holder, attempt}` · `POST work/release-all` `{}` · `POST work/undo` `{id, not_done?, attempt?}` · `POST work/reverse` `{id, reason?, attempt?, case_code?}` · `GET start-options` · `GET cases` · `POST cases` `{key, reference, site_code, facts, event_key}` · `POST cases/cancel` `{id, reason, progress}` · `GET setup` · `GET draft?key=` ·
`POST draft` `{key, definition, base_version_id}` · `POST test|publish` `{version_id}` · `POST discard` `{version_id}` · `POST pause` `{key, paused, reason?}` ·
`GET live?key=` · `GET today` · `GET metrics?key=&from=&to=`. Every answer is `Cache-Control: no-store`.

Settled shapes: `start-options` → `{"workflows":[{key,name_th,name_en,facts:[{key,name_th,name_en}]}],"sites":[{site_code,name}],"paused":[{key,name_th,name_en,reason}],"leads":bool,"many_cases":bool}`.
`setup` → `{"workflows":[row]}`; `pause` → one bare row. `row` = `{key,name_th,name_en,live_version:int|null,draft_version:int|null,paused,paused_reason,cases_open}`.

### Deciding an expense (found missing: no screen or route decides a claim today, and `/expenses/<id>` is a dead link)

- `GET /api/v2/finance/expenses/claim?id=` → `{id, claim_no, claimant, status, total_satang, submitted_at, lines:[{spent_on, category, description, amount_satang}], can_decide, note}`.
  `can_decide` is true only for the assigned manager while the claim is submitted.
- `POST /api/v2/finance/expenses/decide` `{id, decision:"approve"|"return", note, submitted_at}` → the same shape. Calls the existing `transition_expense_claim`
  (`approved` or `rejected`; a return needs a note of 1 to 2000 characters). No new approval rule; the function stays the only authority.
  `submitted_at` is the one the approver's page showed: a claim corrected and sent again since is refused, never approved unseen.
  Refusals: 403 `expense_not_yours`, 404 `expense_not_found`, 409 `expense_already_decided` or `expense_changed`, 422 `invalid_note`.
- `/expenses/<id>` in the SPA shows the claim with Approve and Return. Ticket C owns the routes, ticket D the page.
- The trigger must fire on insert as well as on a status change.
- **Submitting (also missing):** `capture_expense_claim` leaves a saved receipt as `draft` and nothing in the app submits it, so no manager was ever told.
  `POST /api/v2/finance/expenses/submit` `{id}` → the claim shape, through `transition_expense_claim(…, 'submitted')`, claimant only.
  Refusals: 403 `expense_not_yours`, 404 `expense_not_found`, 409 `expense_already_decided`, 422 `no_manager` or `no_lines`. Submitting a submitted claim is a success.
  A returned claim goes back to draft and then to submitted in one request.
- After a receipt is confirmed on the scan screen, the app saves it, then submits it. It says "Sent to your manager", or "Saved as a draft" with the reason.
  A failed submit never loses or duplicates the saved claim. `/expenses/<id>` offers "Send for approval" to the claimant for a draft or returned claim.
  The claim shape gains `can_submit`.
- **The approver (also missing):** `GET /api/v2/ops/hr/approvers` → `{people:[{id, name, branch, approver_id, approver_name, own, ask}], approvers:[{id, name}]}`, people
  without an approver first. `POST` `{employee_ids, approver_id}` sets one approver for all of them or none → the same shape. Needs `hr:edit`; an HR role covers the
  employees of its branches. Refusals: 403 `forbidden`, 422 `approver_is_self`, `approver_unavailable` or `own_approver`:
  nobody but the only administrator sets their own (`own`), and `ask` names who can. In the app: "Who approves for whom" on `/hr`.
  It calls `hr_set_leave_allowance` with no quota, so leave days never change. A year without a row takes the approver of the latest earlier year on the
  person's first claim or request; someone who left is not carried over. Waiting claims follow a changed approver.

### Today, for people who lead (phase 1)

`GET /api/v2/workflow/today` → `workflow_today`, migration `…520`. For `owner`, `admin`, `grp_exec`, `grp_cfo` and `site_exec` (the executives of
`private.exec_read_orgs`), by an active role only; anyone else gets `work_forbidden`. `work:access` is not asked: an executive's login may hold no other role.

```json
{"approvals_waiting":2,
 "workflows":[{"key":"discharge","name_th":"…","name_en":"…","status":"live|paused|not_in_use",
   "cases_open":7,"cases_late":2,"late_minutes":95,
   "sites":[{"site_code":"00001","name":"…","in_use":true,"cases_open":7,"cases_late":2,"late_minutes":95,
     "steps":[{"key":"bill","name_th":"…","name_en":"…","role_key":"ipd_billing","role_th":"…","role_en":"…","open":3,"queued":2,"late":2,"late_minutes":95,"no_one":0,"problem":1}]}]}]}
```

- **Sites**: the active binding's sites; every site for an unbound owner or admin; none for an unbound executive, as everywhere else in the engine.
  A workspace without sites gives one row with `site_code` and `name` null. Counts cover only the sites shown.
- **Not in use is not zero.** With no live version `status` is `not_in_use`, the three figures are null and `sites` is empty. A site where no case was ever
  started has `in_use` false. A paused workflow keeps its figures, and the page says that nobody is alerted.
- A case is late when any of its open items is; `late_minutes` is the longest, null when nothing is late. `steps` holds only steps with open work, the most
  overdue first. Group by step and current role so escalated items appear under the team that handles them now. A case can wait at two steps at once, so steps do not add up to cases. `queued` counts open items without a holder. `open` minus `queued` counts those taken. `no_one` is the subset of queued work in triage.
- `approvals_waiting` counts submitted expense claims that the caller decides. Expense approval is left out of `workflows`: it belongs to people, not sites.
- Never a reference, case or item id, person's name, or fact. Test cases are not counted.

`GET /api/v2/finance/expenses/approver` → `my_expense_approver`. The scan screen, `/expenses/<id>` and the request form show it before sending.

### The inbox

`POST /api/v2/ai/inbox/read-all` `{until}` → `read_all_ai_inbox(p_org_id, p_until, p_assistant_only)`: the caller's own unread notices up to the newest one on the screen, within the same limits as reading one. The badge is unread notices plus what waits for the person
(approvals, tasks, and the open work in My work). A sign-in notice is listed but not counted, and neither is a work alert: its work already is. Alerts never show a number.

## Built-in workflows and roles

Templates live in the migration as the source of locked steps; each organisation gets its own rows on first use.

- `expense_approval`, trigger `expense_submitted`, one locked step `review`, `assignee: expense_manager`, 480 minutes, escalate `admin`. Claim returned to draft → case cancelled; approved or rejected → done.
- `discharge`, trigger `manual`, fact `insured`, steps and minutes from the parent plan's table. Locked: `check_pack`, `record_reply`, `collect`, `release`.
  `summary` (practitioner), `medicine` (pharmacist), `bill` (ipd_billing, after medicine), `teach` (ward_nurse, after medicine),
  `check_pack` (ar_claims_acct, insured, after summary and bill), `send` (ar_claims_acct, insured), `record_reply` (ar_claims_acct, insured;
  outcomes accept, patient_pays, more_info → check_pack), `collect` (cashier, after bill and record_reply), `release` (ward_nurse, after collect and teach).
- New roles: `ward_nurse`, `ward_head`, `pharmacist`, `pharmacy_head`, `ipd_billing`, `cashier`, with `work:access` and `notifications:access` only.
  Claims lead and finance head are `acct_manager`. Every staff role that can receive work needs `work:access`.
- New permission module `workflows` (access, create, edit, approve, delete) for owner and admin. Nothing uses `delete`; every module exposes the same five
  actions, and custom roles and existing tests rely on that.

## Steps 5 and 6 (after the engine is merged)

- `case_documents`: kinds `bill`, `insurer_letter`. Off until someone with `privacy:approve` turns it on for the organisation. Bytes encrypted at rest with the
  existing local key handling, never in general OCR, search, drive or logs. Opening writes an access-log row in the same transaction; if that fails, nothing is returned.
  Retention date per document; erasure removes bytes, extracted fields and suggestions, and keeps only the log.
- HIS export: CSV with a header, a row-count trailer and an export time. Columns: reference, site_code, insured, ordered_at. Extra columns, a wrong count, or an
  export older than the last accepted one refuse the whole file. Each row starts a `discharge` case with an `event_key` from its reference and ordered_at.
- Skills: a closed, versioned map from (step, document kind) to one local skill. Output is suggestions with source page, model and input hash. A person accepts each one.
  Document text never changes role, step, status or recipient. After two failures the person works without it.

## Tickets

| # | Work | Owns these files | Needs |
|---|---|---|---|
| A | Engine, deadlines, templates, roles | `db/migrations/20261231100516_workflow_engine.sql`, `db/tests/workflow_engine.sql`, a concurrent-take check | – |
| B | Setup, test, publish, pause, live, metrics | `db/migrations/20261231100517_workflow_setup.sql`, `db/tests/workflow_setup.sql` | A |
| C | HTTP routes, poller call, allowlists, fixture mode, role and module lists | `obserp/**` | contract |
| D | My work (phone first), start a case | `ui/src/routes/workflow/MyWork*`, `ui/src/lib/workflow.ts`, shared UI role, module, menu and route lists | contract |
| E | Setup page: Design, Test, Live, Measure | `ui/src/routes/workflow/Setup*` | contract, D's `workflow.ts` |
| F | Restricted documents, HIS export | migration `…518`, `obserp/**`, `ui/src/routes/workflow/Case*` | A–D merged |
| G | Local OCR skills | migration `…519`, `obserp/**`, same UI | F |

## Undo

Nothing existing is rewritten except the notification event list and one added trigger on `expense_claims`. Before release: revert the branch.
After a migration has run: pause every workflow, then a follow-up migration drops the trigger and the new functions; tables stay for the audit trail.
