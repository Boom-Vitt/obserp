# pgTAP

The `ERP core flows` GitHub Actions job starts an isolated Supabase stack and
runs the three MFA SQL regressions (`mfa_trusted_context.sql`,
`membership_mfa.sql`, `profile_mfa.sql`) before its browser flow. Other SQL
fixtures below remain administrator-run; `pnpm test` provides source/unit checks.

The close-activity hash chain is checked two ways:

- `lib/finance/close-chain.test.ts` proves the payload, the SHA-256, a missing row, an edited row, and a stored head that still names a removed last row. `pnpm test` runs that file.
- `db/tests/close_chain.sql` proves the same rules inside Postgres, including the unit-test vector `c4f7f4b763bc9aa183ad7f5b730f5b3e7fed442bcf56e0bf65f5985a18c0cd23`.

Run the SQL file when a local Supabase stack is already up:

```sh
pnpm exec supabase test db --workdir .local-stack db/tests/close_chain.sql
pnpm exec supabase test db --workdir .local-stack db/tests/draft_journal.sql
pnpm exec supabase test db --workdir .local-stack db/tests/sales_invoice_journal.sql
```

`sales_invoice_journal.sql` posts one VAT-exclusive invoice, one VAT-inclusive invoice, and one zero-VAT invoice into a locked day. It refuses withholding, a draft, a second post, and a member.

```sh
pnpm exec supabase test db --workdir .local-stack db/tests/follow_on_journal.sql
```

`follow_on_journal.sql` posts a partial credit note, a verified cash receipt, and a bank transfer after the sale. The transfer debits bank account 1120. It refuses a credit note before the sale, an unclassified receipt method, a second credit note, and a member.

```sh
pnpm exec supabase test db --workdir .local-stack db/tests/customer_deposit_journal.sql
```

`customer_deposit_journal.sql` posts a 2,500 satang deposit to liability 2120, then applies that whole base on the final invoice. It refuses the final invoice before the deposit is posted.

```sh
pnpm exec supabase test db --workdir .local-stack db/tests/draft_close_acceptance.sql
```

`draft_close_acceptance.sql` accepts a balanced draft trial balance inside a locked period. Two finance users require a second confirmation. The requester cannot confirm their own request. A member cannot accept. The stored figures hash is `c19e039fcea6e8aa5a2a925d72200b5e5df3beadce8ad68560bbdbe2833e577e`.

```sh
pnpm exec supabase test db --workdir .local-stack db/tests/purchase_posting.sql
```

`purchase_posting.sql` covers posting rules and settings (defaults, an accountant's change, a wrong account kind, a member and another workspace refused), manual posting of a vendor bill, a stock bill, a vendor credit and a cost under the closed-period rule, a vendor payment run with withholding under the open-period rule, automatic posting of a cost, a payment run and an expense claim (approve, reject reverses, approve again posts again), an approval refused because its automatic posting is refused, the pending list (purchase, sales invoice and depreciation rows), and that the draft trial balance balances. The automatic-posting triggers are deferred to commit, so the file sets them immediate.

`draft_journal.sql` checks a balanced post into a locked period, and it checks that an unbalanced journal, an unknown account, an open period, a member, and a forged audit row are refused.

```sh
pnpm exec supabase test db --workdir .local-stack db/tests/accounting_period_close.sql
```

`accounting_period_close.sql` posts an issued invoice and checks its rows, then closes January and February 2020 through the close policy: the accountant prepares and an owner approves, the preparer cannot approve while an admin can, a review and two approvals when the policy asks for them, a final lock that refuses new journals and a reopen, a reopen through the existing two-person flow, an opening-balance batch refused while a later period is closed, an automatic reversal that posts once, a one-owner workspace whose own approval is marked solo, and reads refused to a member and to another workspace.

That command needs Postgres, pgTAP, and the migrations applied. A machine without that stack cannot execute it. The Vitest file is the check that runs without Postgres.

```sh
pnpm exec supabase test db --workdir .local-stack db/tests/close_pending_hook.sql
```

`close_pending_hook.sql` checks that the close counts the documents-not-yet-posted list: an unposted vendor bill blocks the owner's approval, posting it clears the blocker and the month closes. A member and another workspace still cannot read the list or the blockers.
