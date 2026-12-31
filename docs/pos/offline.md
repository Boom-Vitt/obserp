# Sell during a POS connection outage

## Prepare this browser while connected

1. Open POS as the cashier in the workspace you will use. Open the intended shift first.
2. Reopen POS after changing tax, branch, reviewer or shift settings.
3. Select **Download / refresh offline data**. Wait for the downloaded product and customer counts.
4. Bookmark **Open offline POS** for recovery during an outage.

Preparation requires HTTPS or a local secure browser context, service workers and Web Locks. The download contains active products, customer names and member codes, and the settings from the open POS page. It excludes customer contact details and payment recipient settings. Downloads support up to 10,000 products and 10,000 customers. An error, browser quota failure or larger catalog fails preparation instead of silently saving a partial catalog.

Use a trusted browser profile. Anyone using that profile can read its downloaded data. Only one workspace and cashier is prepared for cold offline use at a time. Preparing another replaces the download, while each cashier's saved sales remain separate. **Remove download (keep saved sales)** deletes the catalog and settings without deleting queued sales.

Downloads expire 24 hours after preparation. An expired download is removed when checked; it cannot start another offline sale. A reversed device clock also invalidates the download. Expiry does not delete saved sales. An open POS also stops using a removed, expired or replaced download. If another tab refreshes the download, reload the offline shell before using the new catalog and settings. Reconnect as the original cashier and workspace to synchronize them, then reopen POS and prepare a fresh download. Do not clear browser data or switch profiles before all sales sync.

## Record cash sales offline

Open the bookmarked offline POS, or reload `/pos` when the server is unreachable. The service worker opens the downloaded generic shell. It caches that public shell and immutable application assets; it never caches authenticated POS pages, API responses or checkout requests. Offline search includes downloaded SKU, barcode, customer name and member code. Without a full download, an already open POS can still use products and customers loaded in that tab.

Complete each cash sale as usual. POS saves the exact command, cash, total, branch, shift and unique key before submission. The queue displays the local reference, total and change. The local reference is provisional and is not an invoice or tax receipt number. PromptPay requires online verification and cannot be initiated from the offline shell.

For a pending cash sale, select **Print provisional acknowledgment**. Review the local reference, items, total, cash and change, then print. The document states that stock and the sale await server confirmation and that it is not an official receipt or tax invoice. Issue the official receipt after successful synchronization. Provisional acknowledgments are not offered for uncertain PromptPay submissions.

## Reconnect and resolve rejected sales

POS retries pending sales on reconnect, page load and every 15 seconds while open. **Retry saved sale** also starts synchronization. Requests that stall for ten seconds remain pending with their original keys. A shared Web Lock serializes queue changes and sync across tabs. Lost responses replay the original result without another invoice, payment or stock deduction.

Every replay checks current authentication, membership, permissions and the original workspace/cashier scope on the server. A changed session leaves an uncertain command pending. Sign in to the original workspace and cashier before retrying. After a server upgrade, use **Reconnect and open POS** if the cached shell cannot synchronize.

The server checks current prices, tax settings, stock, branch and shift state and assigns official document numbers atomically. An explicit rejection stays in the queue as **Needs review**; unrelated pending sales continue syncing. When a workspace requires a different reviewer, a synchronized command transfers to the server review workflow. Open connected POS to review its eventual receipt or rejection.

Registers do not reserve stock while offline. The first server-confirmed sale receives available stock; a competing sale that exceeds remaining stock is rejected without posting. Resolve that sale as follows:

1. Keep the rejected entry until cash is reconciled. Never recreate a pending sale with an uncertain outcome.
2. Load its products and customer, or download a current catalog, then select **Edit rejected sale** with an empty cart.
3. Reduce quantities, remove unavailable items or correct prices, discounts, branch and customer. The original rejected entry stays saved while editing. The current open shift applies to the correction.
4. Reconcile the original cash: return the corrected change or collect any difference. Review the displayed total and change before confirming.
5. Complete the corrected cash sale. POS atomically replaces the rejected entry with a new-key command and synchronizes it. Another tab cannot correct the same entry twice.

**Cancel correction** retains the original rejection. If a sale cannot be completed, refund or otherwise reconcile the collected cash, select **Dismiss rejected sale**, then explicitly confirm that cash was reconciled. Pending or uncertain sales cannot be dismissed or edited. Rejected PromptPay commands use the connected payment/review workflow rather than the cash correction editor.

## Verification

`lib/pos/offline.test.ts`, `offline-actions.test.ts` and `pending.test.ts` use synthetic data to cover scope binding, permissions, pagination, retention, corruption, failed writes, immutable retries and correction races. `tests/theme/pos-offline.spec.ts` drives the production app without a database to test cold offline startup, reload, concurrent tabs, provisional print layout, correction and download removal. The offline case in `e2e/pos-completion.spec.ts` runs against an isolated synthetic database in CI and verifies a downloaded catalog, cold offline checkout, lost-response replay, stock conflict correction, unique numbering and final stock. Existing POS PostgreSQL suites enforce atomic stock and numbering, rollback and authorization.
