# Member agent profiles and human approval

Each workspace membership has one optional agent profile. Owners and admins manage autonomy, tool grants and a monthly satang budget. Other members see their own profile and may change only their standing instructions. Effective tools intersect grants with current role permissions. All autonomy levels preserve human confirmation before business writes.

The web screen is `/assistant/profiles`. The mobile AI screen opens **Agent profiles**, using the signed-in ERP session and exact selected Origin. The server filters visible members and decisions. A pairing credential does not authorize profile or approval access. Mobile shows autonomy, instructions, granted/effective tools, satang budget reservations and the full proposal payload before a confirmation dialog. Decisions refresh from the server.

## Supported business actions

- A project-task proposal uses `kind: "action"`, `toolName: "propose_agent_output"`, a reviewed `title`, and `payload: {"action":"create_project_task","projectId":"11111111-1111-4111-8111-111111111111"}`. The example ID is synthetic. Queueing creates no task. Human approval creates one `todo` task in that workspace project and stores its ID under `payload.confirmedRecord`. The approval transition, task and audit entry commit together. Repeated decisions cannot create duplicate tasks. Current proposer permissions, autonomy, grant, reviewer module access, project scope and budget are checked again when approved.
- OCR bills and journals keep the dedicated ERP AI confirmation card and `confirm_agent_ocr_draft` transaction. That flow checks finance permissions, corrected fields, account references, totals and the finance lock before posting. The generic profile decision endpoint cannot bypass it.
- Unsupported or legacy action payloads can be rejected. They cannot be marked approved without an execution handler. Draft text approvals record a human decision and do not execute commands or post ERP records.

The web queue form lists workspace projects permitted by the caller’s current module access for task actions. The agent tool also accepts `projectId`. The title becomes the task name. No arbitrary SQL, scripts, outgoing messages or automatic financial payments are executable payloads.

## Specialist bots and bounded subagent delegation

Members with `assistant` module access and `delegate_subagent` in their effective profile can invoke caller-owned Studio specialist bots (`obserp-research`, `obserp-writer`, `obserp-planner`, and in `full` surface mode `obserp-finance`, `obserp-sales`, `obserp-ops`) from the primary `obserp AI` coordinator or a delegating bot:

- **Strict privilege narrowing:** a delegated subagent receives `specialist.grantedTools ∩ callerEffectiveTools ∩ roleAuthorizedTools` minus write/proposal and recursion tools (`delegate_subagent`, `remember_user`, `forget_memory`, `propose_agent_output`, `propose_ocr_draft`, `propose_work`). A specialist bot can never escalate beyond the caller's live RBAC, autonomy level or surface mode (`harness` strips all ERP ledger tools).
- **Bounded depth and fan-out:** delegation is capped at depth `1` (subagents never receive `delegate_subagent`) and at most `3` delegations per turn, in an isolated subagent message context with sanitized instructions, prompt-injection checks and redacted `subagentId` tool-call audit entries.
- **Verified evidence separation:** specialist prose is treated as unverified analysis; only actual `kind: "erp"` evidence read by an authorized specialist is forwarded to the parent turn's citation set.

## Budget and usage meaning

`agent_approvals.estimated_cost_satang` reserves the proposal estimate for pending and approved items in the Bangkok calendar month. Rejection releases the reservation. Approval rechecks the current cap. These values are estimates, not external provider charges.

The supported model transport is loopback-only and has no cloud fallback (`lib/ai/client.ts`, `lib/ai/local-runtime.ts`, `lib/ai/assistant-chat.ts`). It receives no external billing response. `ops_agent_runs.cost_satang` therefore stays nullable. Missing telemetry is unknown, never an invented zero. Authenticated callers cannot assert a provider cost through `record_ops_agent_run`. Token counts alone cannot establish a THB price or exchange rate. Exact external token-to-satang accounting is not applicable to this runtime; adding an external provider would require its verified billing telemetry and currency contract rather than a guessed conversion.

## Verification

`db/tests/agent_action_execution.sql` covers no effect before approval, one task after approval, rejection, replay, unsupported actions, forged receipts, cross-workspace references, lowered budgets, revoked autonomy/grants/module access and transaction rollback. `agent_profiles.sql` covers profile RLS and budgets. `agent_ocr_accounting_drafts.sql` covers finance execution. The ERP core-flow CI job runs these suites on an isolated stack.

Targeted Vitest tests cover action payloads, role checks and agent tool staging. Flutter parser, session-transport and widget tests cover the mobile screen and confirmation flow. Tests use synthetic data. No live model, real workspace, provider account or physical device is needed by these tests.
