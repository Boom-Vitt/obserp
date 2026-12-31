# Organisation chart

Workspace members can open `/org-chart`. Owners and administrators maintain departments, positions, internal contact details and reporting lines. Departments and positions support English and optional Thai labels.

The chart supports wheel/button zoom, pointer pan, branch collapse, keyboard detail panels and drag-and-drop reporting-line changes. Touch users can pinch with two fingers to zoom and pan together. Pinching cancels any seat drag. The reporting-line select provides an alternative to dragging. PNG exports the complete visible tree, and Print / PDF prints the chart without the application shell.

## Departments and people

The department panel supports add, rename, optional parent department and delete. The parent label appears beside a department. The database rejects self-parenting, cycles and references to another workspace. Deleting a parent keeps its child departments and positions.

Clicking a position shows role, internal contact, manager and current project tasks. A member sees their own tasks and tasks assigned to people anywhere in their reporting subtree, including through vacant positions. Existing staff visibility and database row policies still apply. Other members' workspace roles are omitted when the viewer cannot read them.

## Approval defaults

Reporting lines choose a review destination. They do not grant purchase or expense approval authority.

- Submitting an expense claim creates a review activity for the nearest occupied owner/admin ancestor. Vacant seats, inactive members and ancestors without financial approval authority are skipped. With no eligible ancestor, review activities go to the existing owner/admin approvers other than the claimant. Existing anti-self-approval and claim transitions remain authoritative. Withdraw/reopen and resubmit resolves the chart again.
- A purchase order above the configured approval threshold offers **Request approval**. It creates a review activity for the creator's nearest eligible owner/admin ancestor, or the existing owner/admin pool when there is no eligible chart ancestor. Repeating the request keeps one active activity per recipient. Approval, rejection or leaving draft/sent completes these activities. Existing purchase content snapshots and threshold checks still govern confirmation. Authorized administrators retain their ability to approve.
- Leave allowance setup defaults the approving manager to the nearest occupied active chart ancestor. The administrator can select an explicit manager instead. When no chart manager exists, an explicit choice is required. The resolved manager is stored on the annual allowance, so chart edits do not silently move pending leave reviews. Save the allowance with **Org chart default** again to adopt a changed reporting line. Existing explicit manager changes still move pending reviews immediately.

The position panel's default approver shows the nearest occupied ancestor. Financial review routing can skip this person if they lack approval authority.

## Verification

`lib/org-chart.test.ts` covers chart layout, loops, labels, reporting subtree scope, department input and pinch view math. `lib/org-chart-server.test.ts` checks task query scope and failed detail reads. HR schema/service tests cover the optional manager default. `db/tests/org_chart_routing.sql` exercises department constraints, tenant boundaries, leave defaults/overrides, financial routing/fallback, request retries and activity completion. CI runs this alongside the existing chart and leave database tests.
