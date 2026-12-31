# Month-end checklist

Open **Finance settings → Month-end tasks**, or follow **Tasks, owners and completion** from the month-end report. Owners, admins, and accountants can select a month and start its saved checklist. The built-in template has reconciliations, depreciation, accruals, VAT, and payroll.

Assign each task to an owner, admin, or accountant in the same workspace. Save its completion status after reviewing the work. Completion records the signed-in actor and time. A task needs an eligible owner before it can be completed. An owner or admin can close a completed calendar month once every saved task in that month's checklist is complete. The existing finance lock and close audit are written together. Starting or editing the checklist does not post accounting entries or file tax.

Owners and admins can edit each category's Thai and English template titles, add their own categories, remove categories, and move them up or down. A template keeps at least one category and at most 30. Template changes affect checklists started afterward. Existing months retain their saved tasks, titles, order, owners, and completion records. A removed built-in category can be added again as a new category with the same title.

The existing lock date determines whether a month's checklist is locked. Locked checklists cannot be changed. Use the existing finance settings reopen flow to reopen, with a reason and confirmation by another owner or admin when the workspace has more than one. The existing reopen audit retains its actors, dates, and reason. Reopening preserves the checklist so work can be corrected and the month closed again.

Manual date locks remain available for periods without a started checklist. This is a deliberate compatibility choice: workspaces that locked by date before checklists existed keep that workflow, and **Close month** always requires a started, complete checklist. Once a checklist has started, every forward date-lock command refuses to cover it while any task is incomplete or its owner is no longer eligible. This also applies when skipping ahead over an earlier started month. The older database-only `update_finance_lock_date` command retains its existing immediate reopen behavior. The screen uses the reason and confirmation workflow.

The operational document review in reports remains advisory supporting evidence. Checklist completion is a recorded staff review, not automatic verification of reconciliations, depreciation entries, accruals, VAT, or payroll calculations. Task deadlines, reminders, and evidence attachments are not part of the checklist.

`db/tests/month_end_checklists.sql` uses synthetic users and workspaces and rolls back. CI runs it with the other isolated database checks. Vitest covers action boundaries, bilingual controls, template validation, category add/remove/reorder, and close availability.
