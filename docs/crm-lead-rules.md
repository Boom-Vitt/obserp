# CRM Lead Scoring & Auto-Assignment Rules

Lead scoring and auto-assignment extend the existing CRM entities (`public.deals`, `public.activities`, `public.org_departments`, and `public.org_positions`) rather than introducing a separate lead table.

## Scoring Rules (`public.lead_scoring_rules`)

Active workspace scoring rules evaluate three factors and clamp the total score to `[0, 1000]` on `deals.lead_score`:

- **`source`**: Case-insensitive trimmed match against `deals.source`.
- **`activity`**: Minimum count (`1..100`) of activities linked to the deal, optionally filtered by `activity_type` (`note`, `call`, `email`, `meeting`, `follow_up`).
- **`deal_size`**: Inclusive `deals.value_satang` bounds (integer satang; converted at the UI boundary via `bahtToSatang` / `formatTHB`).

Scores refresh automatically via Postgres triggers whenever a deal's `source` or `value_satang` changes, when linked `public.activities` are inserted/updated/deleted, or when workspace scoring rules are created, toggled, or deleted.

## Auto-Assignment Rules (`public.lead_assignment_rules`)

Active assignment rules are evaluated in `(priority asc, created_at asc, id asc)` order when an unassigned open deal is created (unless `lead_routing_settings.auto_assign_enabled` is turned off) or when a member clicks **Auto-assign by rule**:

- **`round_robin`**: Rotates across explicit `assignee_ids` after `last_assigned_user_id`.
- **`team`**: Resolves eligible members seated in `org_positions` for `department_id` first, followed by fallback `assignee_ids`, rotating circularly.
- **`territory`**: Matches `deals.territory` (case-insensitive) and rotates across `assignee_ids`.

Every candidate is checked against `private.lead_assignee_eligible(org_id, user_id)` so only active workspace members holding `deals:access` can be assigned.

## Owner Inactivity Reassignment

Workspace owners and admins can enable inactivity reassignment (`inactivity_days` between `1` and `365`) in `/deals/lead-rules`:

- Open deals (`stage not in ('won', 'lost')`) with an assigned `owner` are checked against the latest timestamp among `deals.owner_assigned_at`, activities on the deal, and deal notes authored by the owner.
- Stale leads are reassigned to the next eligible member from matching assignment rules (excluding the inactive owner) and logged with reason `inactivity`.
- Scheduled execution runs via `POST /api/cron/lead-inactivity` authenticated with the `X-Cron-Secret` header (`CRON_SECRET`). Workspace owners/admins can also trigger an immediate workspace scan from `/deals/lead-rules`.

## Assignment History (`public.lead_assignment_history`)

Every ownership assignment or change on `public.deals` appends an immutable row to `public.lead_assignment_history` recording `previous_owner`, `new_owner`, `reason` (`manual`, `round_robin`, `team`, `territory`, `inactivity`, `web_form`), `rule_id`, `actor_id`, `lead_score`, and `created_at`. History is displayed directly on `/deals/[id]`.

## Permissions & RLS

- All four tables enforce RLS (`ENABLE` + `FORCE ROW LEVEL SECURITY`) restricted to workspace members holding `deals:access`, with direct `INSERT`/`UPDATE`/`DELETE` revoked from `authenticated`.
- Rule and policy mutations require both `deals:access` and workspace owner/admin status (`settings:manage` in server actions + `private.lead_rules_admin_allowed(org_id)` in Postgres).
- Reassigning a lead already owned by another member requires workspace owner/admin status (`team:manage` in server actions + `private.is_org_staff(org_id)` in Postgres).
