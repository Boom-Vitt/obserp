# Operational close, statutory close, and risk

The desktop product is the Wails window in `obserp/`. After the local gate it opens `http://127.0.0.1:3100`. Month-end work happens in that window. This note is the close roadmap. `docs/obserp/PHASES.md` is a different list: it tracks the desktop shell, packaging, and cutover.

Two closes are easy to mix up.

| Close | What it is | Status |
| --- | --- | --- |
| Operational close | Review open documents, cash, and bank lines, then block dates with the finance lock. Hand a support file to an accountant. | On main. Phases 1–5 below. |
| Statutory close | Books an accountant can stand behind under Thai rules, including a general ledger and the filings the Revenue Department expects. | End goal. Not shipped. |

ปิดงบปฏิบัติการได้สบายๆ ในแอปนี้ The statutory close is the end goal, and this app does not pretend the operational lock is that close.

## Done — operational close (phases 1–5)

These are on main. None of them calls the Revenue Department.

1. **Checklist.** `/reports#month-end-close` counts overdue receivables, unpaid vendor bills, unmatched bank lines, draft invoices, expense claims waiting for approval, and a seller profile. VAT on that list is support data. The screen says it is not a ภ.พ.30 filing and not a general-ledger close. Owners, admins, and an accountant can review it. A member cannot.
2. **Cash.** `/finance/cash` compares the saved cash balance with verified receipts, paid costs, and bank lines through a calendar month-end. It does not log in to a bank.
3. **Bank.** `/finance/bank` stores statement lines the operator enters. A line matches only when exactly one verified, non-reversal receipt has the same amount and trimmed reference. A close note says why an unmatched line is not a customer receipt. The note is not a journal entry. There is no bank-login automation.
4. **Accountant pack.** `/reports/accountant-pack` exports one month of output VAT, matched purchase VAT, and withholding already stored on issued invoices and credit notes. CSV and print/PDF are support files. Withholding we deducted on purchases is read from the purchase withholding records (item 4a). The difference between output and input VAT is not tax payable.
4a. **VAT report and purchase withholding lists.** `/reports/vat` shows one month of output and input VAT from the same pack, with abbreviated tax invoices (`ABB-…`) rolled into one row per day. `/reports/wht` lists withholding deducted on purchases, split into ภ.ง.ด.3 (individual payees) and ภ.ง.ด.53 (company payees), one row per WHT working-copy number. An owner or admin records withholding on a cost with `record_purchase_withholding`: it takes the base before input VAT, rounds the amount half-up, refuses credits and locked dates, and numbers `WHT-<year>-<6 digits>` without gaps. Records cannot be edited or deleted. Both pages have CSV exports (`/reports/vat/export`, `/reports/wht/export`) whose SHA-256 is stored in the activity log before download, and both carry the not-a-filing disclaimer in Thai and English. These lists do not file ภ.พ.30, ภ.ง.ด.3 or ภ.ง.ด.53, are not a signed 50 ทวิ, and do not post a journal. A payee with no tax ID is flagged for the accountant to complete.
5. **The Ollama note and optional Moli.** The external accounting export was removed on 2026-11-18 (owner decision). No invoice is pushed to outside accounting software. The month-end note on `/finance` asks Ollama on loopback to read overdue receivables, unpaid vendor bills, and unmatched bank lines. If Ollama is not running, the counts still show and nothing is sent to a cloud model. The text model is installed from Settings in the same window. The note does not post a journal. Moli is an optional local browser binary, documented in `docs/moli/README.md` and started with `pnpm moli:fetch` from a checkout. It can read one public page, including a public Revenue Department page, into Markdown under `artifacts/moli/`. It is not a button in the window, `obserp-cli serve` does not start it, and it refuses e-Filing login links. It does not file.

Other facts that are already true, and are not a statutory close:

- Roles are owner, admin, accountant, and member (`lib/permissions.ts`). An accountant can record invoices, receipts, and credit notes, read profit, and read the activity log. An accountant cannot change settings, the team, or the finance lock. Receipt reversal stays with owner and admin.
- `org_settings.lock_date` blocks invoice issue, verified receipts, and corrections dated on or before that date. The command is `update_finance_lock_date`. Owner and admin only.
- `audit_log` has no update or delete policy for signed-in users. Finance commands insert trusted rows from database functions. The activity page is `/audit`.
- `gl_accounts` is a Thai SME chart of names and codes. `install_thai_sme_chart` inserts missing codes and does not delete custom ones. `post_draft_journal` stores a balanced draft dated on or before the finance lock, using those codes, and writes `journal_draft_posted` on the close-activity chain. `/finance/journal/trial-balance` adds those lines by account. `post_issued_sales_invoice` can post one plain issued sales invoice into that journal when the stored VAT split matches the stated rate. `post_issued_credit_note` reverses part of that posted sale. `post_cash_receipt` clears part of the posted receivable for a verified receipt that is fully allocated. Cash posts to cash. A transfer, PromptPay, card, or cheque posts to the bank account, because this chart has no card-clearing account and no undeposited-cheque account. Withholding, method "other", and legacy adoptions are not posted. A deposit invoice credits customer deposits (2120), not sales. The final invoice debits that liability and credits sales only when its discount already contains the deduction and the deduction equals the whole posted deposit base. The draft and the trial balance are not signed statutory books.
- Purchase documents post to the same draft journal through posting rules (S3 below): vendor bills and recorded costs, vendor payment runs, and approved expense claims. `pending_postings(org, 'YYYY-MM')` lists every document of a month that can post and has no entry yet, and the month-end checklist counts it.
- A draft 50 ทวิ page is HTML from an issued invoice with withholding greater than zero. The payer still issues the statutory certificate. The page says it is not a Revenue Department form.
- An invoice can be issued as TX (full) or ABB (abbreviated) from its own gap-free number series, with doc type, branch code and original label frozen in the snapshot and a PDF. A plain issue stays an operational invoice. This is not an e-Tax Invoice and nothing is sent to the Revenue Department. `docs/thai/tax-invoice-gaps.md` lists what a statutory tax invoice still needs.
- A local database dump can carry a SHA-256 sidecar (`lib/install/local-backup.ts`). That checksum is for the backup file. It is not a close seal.

## Gaps before a statutory close

These are missing. Shipping a screen that claims them would be false.

- No ภ.พ.30 filing, and no other Revenue Department form filing (ภ.ง.ด. and the rest).
- No e-Tax Invoice submission. The tax-invoice checklist marks that as a gap. Nothing is sent to the Revenue Department.
- No statutory general ledger or financial statements an auditor can sign. A draft journal can store balanced lines against the chart for a date the finance lock already covers. The trial balance adds those draft lines only. It is not a set of signed statutory statements.
- No accountant sign-off that creates a legal representation. The accountant role can read and prepare support data. It cannot certify the books.
- The finance lock is a date block. An owner or admin can move it earlier or clear it. That reopen is now audited. A final-locked accounting period (S4) refuses that move unless the workspace policy allows it. It is still not a statutory period sign-off.
- The activity log is append-only for signed-in users. Close-activity rows, including a draft journal post, store a hash of the previous row. The database owner can still disable that trigger and rewrite the chain. There is no external timestamp.
- The draft 50 ทวิ is not the form the payer files.
- No bank feed and no bank login. Do not add one to "complete" the close.

## Risk management

Someone paying for this, SME or enterprise, needs to see who can do what, what was recorded, and what obserp will not take on.

| Party | Responsibility |
| --- | --- |
| obserp | Documents, the operational finance lock, and support files. |
| Accountant | Reviews those files and prepares the statutory books. |
| The business and the accountant | File with the Revenue Department (กรมสรรพากร). |

The same sentences are on the month-end checklist, finance settings, the statements VAT section, and the accountant pack, in Thai and English.

### R0 — shipped in this change

SME controls that fit the current database and the four roles.

- **Month close is a database command.** `close_completed_month` sets the lock to the last calendar day of a `YYYY-MM` month. It refuses the current month, a future month, and a month the lock already covers. February 2020 closes on the 29th. February 2021 closes on the 28th. Owner and admin only. The audit action is `period_closed`, with the previous lock date. It does not also pretend the change was a manual date edit.
- **The manual lock cannot sit in the future.** `update_finance_lock_date` still accepts any finite date on or before today in Asia/Bangkok, including a date that is not a month-end, and it can still clear the lock. A future date is refused. The same date twice does not write a second row. Moving the date earlier, or clearing it, is `finance_lock_reopened` and stores the date it left. Today is still a valid lock date, which is what the issue flow uses to block an invoice dated today.
- **Those actions cannot be typed in by a signed-in session.** `finance_lock_updated`, `finance_lock_reopened`, `period_closed`, and `support_exported` are reserved. The trigger is not security definer, so the command that owns the row can insert it and an `authenticated` or `service_role` session cannot.
- **Support downloads carry a checksum.** The accountant-pack CSV, the printable HTML, and the outstanding-pack CSV call `record_support_export` with the SHA-256 and byte length of the exact body. The response header is `X-Content-SHA256`. The download is refused when that row cannot be written. The activity summary includes the hash and says it is not a filing. An owner, admin, or accountant can record one. A member cannot. This is the checksum of the bytes that were sent. It is not a signature, and a finance user who calls the command directly can store a hash of bytes this screen did not produce.

### R1 — shipped for the screen

Still not a statutory close.

- `/audit/close` lists lock, reopen, reopen request, completed-month, and support-export rows. The previous date, the reason, and the SHA-256 are fields on the row.
- `propose_finance_lock` is what the finance-settings screen calls. A reopen needs a reason of 1–200 characters. When the workspace has one owner or admin, that person reopens and the activity row names them. When it has more than one, the lock does not move until a different owner or admin confirms. The requester cannot confirm their own request. A member cannot confirm.
- The close activity page can hash a saved CSV or HTML file in the browser and ask whether that checksum is in the log. The file is not uploaded. A match is not a signature.
- `/audit/close/export` downloads every close-activity row that exists at that moment. The checksum is stored with the same command as the other support files, after the file bytes are fixed, so the file does not include its own checksum row. The saved file can be checked on the close activity page. The screen still shows the latest 100 rows.
- A reopen with no reason is labeled on the screen and in that file as the older lock command. `update_finance_lock_date(org, date)` still applies a reopen immediately, including with no reason, so existing database checks can unlock a period. The screen does not call it.

- Close-activity rows form a hash chain. Each row stores the SHA-256 of the row before it, and the workspace stores the latest hash. `/audit/close` checks that chain. A missing middle row, an edited row, or a deleted last row whose head was left behind fails the check. The export-file checksum is a different hash. The database owner can disable the trigger and rewrite the chain. This is not an external timestamp and not a filing. `pnpm test` proves the chain rules without Postgres. `db/tests/close_chain.sql` proves them in Postgres. See `docs/obserp/PGTAP.md`. GitHub Actions does not run that SQL file.

- A support-pack review mark records that the signed-in owner, admin, or accountant looked at one stored checksum. The row names that person and the time, and it joins the close chain. The same person does not get a second row for the same file. The mark is not a legal opinion, not a statutory sign-off, and not a ภ.พ.30 filing.

### R2 — enterprise

For a payer who needs a control report, not a filing product.

- Retention: how long close and export rows are kept, and a written rule that a database restore can roll them back. This desktop install is one Postgres cluster on the machine. It is not a separate audit archive. The close-activity hash chain is already on main. It is not an external timestamp.
- Custom roles and SSO. The four roles above are the whole matrix. There is no policy editor.
- An external timestamp. Not claimed, and not implied by the SHA-256 header.
- Pen test, dependency review, and a decision about who holds the database owner role on a hosted install. The local window's operator is the database owner.

## Statutory track

### S0 — done

Operational close, phases 1–5, plus the R0 controls above. Copy and the database both say this is not a filing.

### S1 — review mark, not a sign-off

An owner, admin, or accountant can record that they looked at one stored support file. The row keeps their name, the time, and the checksum. It means "I looked at this file." It is not a legal opinion, not a sign-off letter, and not a filing receipt.

### S2 — draft journal and a trial balance of those lines

A manual draft journal posts 2 to 20 lines that debit and credit the chart in equal satang. The date has to fall on or before the finance lock. The row is `journal_draft_posted` on the close-activity chain. The screen says it is not signed statutory books and not a ภ.พ.30 or e-Tax filing. Issued documents still do not post themselves.

`/finance/journal/trial-balance` adds the stored lines by account through a date, or through every posted date. Each account shows its net debit or its net credit. The two totals match when the stored lines match. A broken set stays visible. This is not signed statutory books, not a ภ.พ.30 or e-Tax filing, and not TAS, TFRS, or TFRS for NPAEs.

One issued sales invoice can be posted by hand. No VAT debits accounts receivable and credits sales for the total. VAT exclusive credits sales for the base and output VAT for the stored VAT. VAT inclusive does the same with the base after VAT is taken out. The stored VAT must match half-up rounding for the stated rate. Withholding and a legacy adoption are refused. The invoice does not post itself.

A credit note posts only after that sale is in the journal. It debits sales and output VAT and credits the receivable, using the stored split and the same rate check. It cannot exceed the sale or the receivable still posted. A verified receipt posts only when every satang is allocated to a posted invoice with no withholding, and only up to the receivable still open. Cash debits cash. A transfer, PromptPay, card, or cheque debits the bank account. This chart has no card-clearing account and no undeposited-cheque account, so those methods are not given a separate clearing balance. Method "other" is refused. Neither document posts itself.

Account 2120, เงินรับล่วงหน้า / Customer deposits, is a liability. A deposit invoice debits accounts receivable, credits that liability for the pretax base, and credits output VAT for the stored VAT. The final invoice posts the remainder as a sale and moves the whole posted deposit into sales. The deduction must already be inside the invoice discount, and it must equal the posted deposit base. A smaller deduction, a discount that does not contain the deposit, a credit note on the deposit, or an unposted deposit is refused.

An owner, admin, or accountant can accept the draft trial balance for a date inside the finance lock. The acceptance stores the debit total, the credit total, the line count, and a hash of those figures, and it joins the close chain. When the workspace has more than one owner, admin, or accountant, a different one of them confirms. The same figures are not accepted twice. If the draft journal changes, the old acceptance stays on the chain and the screen says the figures changed. The acceptance says it is a step toward a legal close. It is not a statutory sign-off and not a ภ.พ.30 filing. Purchases and expenses that are not in the draft journal are not in the accepted figures.

The screen keeps saying these lines are not statutory financial statements until an accountant accepts a real statutory close. This acceptance is not that close.

### S3 — posting rules, purchase posting, documents not yet posted

The accounting team has not decided the chart, automatic or manual posting, who reviews, or how a closed period is corrected. Each of those that this step touches is a setting per workspace with a safe default, not a hard-coded value. Migrations `20261224010001` to `20261224010003`.

- **Posting rules.** `posting_rules` holds one account per purchase document type and line role. A missing row means the default in `private.posting_rule_defaults()`, taken from the existing Thai SME chart: vendor bill expense 6100 (inventory category 1160), input VAT 1140, payable 2110; vendor payment payable 2110, withholding payable 2140, cash or bank 1120; expense claim expense 6100, payable 2180. Account 2180 ค่าใช้จ่ายค้างจ่าย / Accrued expenses joins the chart because the chart had no account for a claim that is approved and not yet paid. An owner, admin, or accountant changes a rule with `set_posting_rule`, which refuses an account that is not on the chart or is the wrong kind, and writes `posting_rule_updated` to the activity log. A new rule applies to the next posting. The sales-side commands (`post_issued_sales_invoice`, credit note, receipt, deposit) still use their fixed codes; moving them onto this table is separate work.
- **Period rule and posting mode.** `posting_settings` holds the period rule and a mode per purchase document type. The default period rule is `closed_only`, the rule `post_draft_journal` already uses: post only on or before the finance lock. `open_only` posts when the document happens and refuses a locked date. The default mode is `manual`. `auto` posts in the same transaction as the command that records or approves the document (a deferred constraint trigger), so a posting that fails, for example on a locked date or an account missing from the chart, fails that command with the reason. Automatic posting needs `open_only`; the database refuses the other combination. `set_posting_settings` writes `posting_settings_updated`.
- **Purchase posting.** `post_purchase_document(org, type, id)`, owner, admin, or accountant. A vendor bill or recorded cost debits expense (or inventory) for the amount before VAT and input VAT, and credits payables for the gross; a vendor credit mirrors it. A foreign-currency bill keeps its own FX posting and a claim cost posts with its claim. A vendor payment run debits payables for the gross and credits withholding payable for the withholding recorded with `record_purchase_withholding`, and cash or bank for the transfer; the bills in the run must be posted first. An approved expense claim debits expense and credits 2180 on the approval date. Each document has at most one active posting (`document_postings`, unique), dated on the document date, balanced, and on the close chain as `journal_draft_posted`. A posted cost cannot change its amount, date or category, or be deleted, and a withholding in a posted run cannot be cancelled, until the posting is reversed.
- **Reversal.** `reverse_purchase_document(org, type, id, date, reason)` posts the mirrored entry under the same period rule and keeps both entries. After a reversal the document can post again. In auto mode, taking an expense claim's approval back reverses its posting in the same command; in manual mode the claim is listed as waiting for a reversal.
- **Documents not yet posted.** `pending_postings(org, month)` returns type, number, date, amount, action and a link for sales invoices, deposit invoices, credit notes, verified receipts, vendor bills and costs, vendor payment runs, approved expense claims, approved payroll runs and due depreciation without an entry. `/finance/journal/pending` shows the list and posts the purchase documents; the others post from their own page. The month-end checklist has an item "Documents not yet posted" with the count and amount. A listed document can still be refused by its own command (withholding on an invoice, receipt method "other", a legacy adoption); the accountant posts that one by hand.
- **Screen.** `/settings/finance/posting` (owner, admin, accountant) changes the period rule, the modes and the rules with the existing components. A member is refused. The page says the defaults wait for the accountant and that the result is a draft, not statutory statements.

Still to be confirmed by the accounting team before relying on S3: every default account above, whether 2180 is the right account for approved claims, whether bills held for a three-way-match variance should post before approval (they post when recorded), whether a claim's payment should post (it does not yet), which period rule and which modes to use, and whether the sales side should move onto the same rules. This is still a draft journal, not a statutory close.

### S4 — accounting period status and an approval policy

The accounting team has not decided the chart, automatic or manual posting, who reviews and approves, or how a closed month is corrected. Each of those is a setting per workspace in `accounting_close_policies`, with a safe default. Nothing is hard-coded. Migrations `20261224020000`–`20261224020200`. The screen is S5 below.

**Status.** `accounting_periods` holds one row per workspace and month: `open` → `in_review` → `closed` → `final_locked`. Each row keeps who sent it for review, who reviewed it, who closed it, who final-locked it, the times, and the last note or reason. Every status change is written to the close-activity chain (`accounting_period_submitted`, `_reviewed`, `_returned`, `_approved`, `_closed`, `_final_locked`, `_reopened`, and `close_policy_updated`). A signed-in session cannot type those rows in.

| Command | Who (default policy) | What it does |
| --- | --- | --- |
| `submit_accounting_period` | owner, admin, accountant | A completed month goes from open to in review. |
| `review_accounting_period` | owner, admin, accountant | Records a review. Required before approval only when the policy asks for it. |
| `return_accounting_period` | reviewers and approvers | Sends a month back to open with a reason. Earlier approvals stop counting. |
| `approve_accounting_period` | owner, admin | One approval. When enough are in and nothing blocks the close, the month closes. |
| `final_lock_accounting_period` | owner, admin | A closed month becomes final-locked. |
| `accounting_period_blockers` | owner, admin, accountant | Read only: what still stops a month from closing. |

**Closing reuses the finance lock.** The last approval calls the existing `close_completed_month`, which moves `org_settings.lock_date` to the month end, writes `period_closed`, and still needs the month-end checklist done. If the lock already covers the month, only the status changes. There is no second lock.

**Reopening reuses the reopen flow.** A closed month opens again only when the finance lock moves before its end, through `propose_finance_lock` (a reason, and a second owner or admin when there is one) or the older lock command. A trigger on the lock then sets every closed month after the new lock back to open, starts a new approval cycle, and writes `accounting_period_reopened`. A final-locked month refuses that move, refuses a reopen request at once, and refuses any new journal dated in it, unless the policy allows unlocking it.

**Separation of duties.** By default the person who sent the month for review does not approve or review it. When nobody else holds an approving role, that person may, and the approval and its activity row carry `solo: true`. A minimum number of approvals above the people who can approve is capped at that number; the activity row records both.

**Before a month closes**, under the policy: the draft trial balance through the month end balances (`require_balanced_trial_balance`), no tracked earlier month is still open or in review, and no document in the month is waiting for a journal (`require_no_pending_documents`). That last check counts the documents-not-yet-posted list of S3: migration `20261224040000` moves the list into `private.pending_posting_rows(org, from, to)` and adds `private.unposted_document_count`, which the close calls for whoever approves. `public.pending_postings` keeps its signature, its role check and its rows.

**Policy settings and defaults** (`update_accounting_close_policy`, owner or admin; `accounting_close_policy` reads it):

| Setting | Default | Note |
| --- | --- | --- |
| `submit_roles` | owner, admin, accountant | |
| `review_roles` | owner, admin, accountant | |
| `approve_roles` | owner, admin | Closing moves the finance lock, so an accountant cannot be an approver. |
| `min_approvals` | 1 | 1 to 5. |
| `require_review` | false | |
| `separate_preparer` | true | The preparer approves only when nobody else can; the audit row says so. |
| `allow_final_unlock` | false | |
| `require_balanced_trial_balance` | true | |
| `require_no_pending_documents` | true | Counts the S3 list of documents not yet posted. |

**Opening balances (ยอดยกมา).** The data migration import already posts opening balances as balanced journals on the batch's date, splits them past 20 lines, rolls them back with reversing journals, and locks them at cutover sign-off. That stays the one entry point. A trigger on the batch adds the period rules: one imported opening-balance set per workspace and date, and no import or rollback while an accounting period ending on or after that date is closed or final-locked.

**Automatic reversal.** `schedule_journal_reversal` sets a reversal date on one draft journal (an accrual or a prepayment). `post_due_journal_reversals` posts it once with debit and credit swapped. It uses the recurring-journal date rule (`private.recurring_journal_date_status`): the reversal waits until the finance lock covers its date, and a date on or before an accepted draft close or inside a final-locked month is skipped for good. The recurring-journals cron route runs it for every workspace with a scheduled reversal. Closing entries, recurring postings, reversals and opening balances cannot be scheduled.

**One read for the statements.** `loadStatementFeed` in `lib/finance/financial-statements-load.ts` returns the trial balance through the period end, the profit and loss and the balance sheet of a period, from the same ledger read, access rule (a member cannot read it) and formulas (`trialBalance`, `financialStatements`) as the statements page and its downloads. It always carries `draft: true` and the notice "งบร่าง ไม่ใช่งบการเงินตามกฎหมาย จนกว่านักบัญชีจะรับรอง". The assistant and the phone do not call it yet.

None of this is a statutory sign-off, a filing, or signed statutory books. `db/tests/accounting_period_close.sql` covers it.

### S5 — the close screen

`/finance/close` walks one month (owner, admin, accountant; a member gets one sentence and no figures). The period picker shows the status (open, in review, closed, final-locked), then:

0. **Lock the month's documents.** The existing month-end tasks, then `close_completed_month`. Under the default posting rule (`closed_only`) documents post only on locked dates, so this comes first.
1. **Documents not yet posted.** Count and amount from `pending_postings`, the first ten rows with links, one button that posts every purchase document of the month (bills before payment runs) and a link to post one by one. Sales documents post from their own page.
2. **Adjusting entries.** The month's manual journals, the draft-journal form, and an automatic reversal date per entry (`schedule_journal_reversal`).
3. **Trial balance** and 4. **profit and loss and balance sheet** from `loadStatementFeed`, with links to the full pages.
5. **Send for review, review, approve** under the policy, with the blockers, every name and time, and how many approvals are in.
6. **Close, final-lock, reopen.** The month closes on the last approval. Reopening asks to move the finance lock to the day before the month with a reason (`propose_finance_lock`); another owner or admin confirms on the same screen.

Every button that a person cannot press stays visible, disabled, with the reason in their language (`lib/finance/close-flow.ts` mirrors the database rules; the database still decides). Amounts start hidden behind the eye, as on the other overview pages. Every page says "งบร่าง ไม่ใช่งบการเงินตามกฎหมาย จนกว่านักบัญชีจะรับรอง" / "Draft statements, not statutory financial statements, until an accountant certifies them."

`/finance/close/settings` (a tab of the close page) holds what the accounting team still has to confirm: the posting rule and modes and the posting rules (S3; `/settings/finance/posting` now redirects here), the review and approval policy (S4; owners and admins change it, an accountant reads it), and the opening balances, which still import through `/import/migration/data`.

After a month is closed, manual adjusting entries can still post into it under `closed_only` (the rule posts on locked dates). Final-locking the month stops every entry. Whether a plain close should also stop manual entries is a decision for the accounting team.

`e2e/financial-close.spec.ts` runs the whole flow on a disposable stack: opening balance, invoice, receipt, vendor bill and payment, posting, a balanced trial balance and statements equal to a hand calculation, the accountant sends for review, the owner approves, a bill and a payment dated in the closed month are refused, the owner asks to reopen and the admin confirms; a member sees no figures or buttons and another workspace reads nothing. The product issues an invoice only on today's date, so the spec moves its one synthetic invoice into the month with SQL as the database owner on the test stack.

### End goal

A month-end close that is legally valid under Thai rules (ปิดงบได้ตามกฎหมาย).

That means a general ledger an accountant will sign, the tax invoices and withholding certificates the law actually requires, and the filings the Revenue Department accepts (including ภ.พ.30 and e-Tax where the business is required to use them). obserp can prepare and lock the operational record, and it can hand a file to the accountant. The accountant and the business remain the people who file. This product does not become the Revenue Department.

Until an accountant has accepted a real close, the product must not say the books are closed under Thai law.
