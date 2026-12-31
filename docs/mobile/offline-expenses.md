# Offline expense capture

The mobile companion captures a receipt photo, amount, date, category, and description without a connection. It keeps a prepared JPEG and queue index in app storage. Sync creates a draft claim and one line, attaches the receipt, then runs OCR as an unverified review aid. OCR does not change the claim amount.

## Account and workspace

Sign in to the ERP and return to Connect while online before the first offline capture. `GET /api/mobile/expenses` verifies the session, MFA, trusted Origin, expenses module, and write capability. The phone stores the last verified account and workspace for offline use and keeps each queue under that scope and paired server.

Capture and queued OCR requests send `x-expense-user-id` and `x-expense-org-id`. The server compares them with its verified session before accepting receipt bytes. A changed account or workspace returns HTTP 409. Return to Connect after signing in or switching workspace to open its queue. A queue with a write in progress stays open until that operation finishes.

Deploy the database migration and server together with the updated mobile app. Earlier apps omit the scope headers and cannot upload to the updated capture endpoint until upgraded.

## Retry and recovery

The phone generates one client key at capture and reuses it after restart or a lost reply. The capture command serializes that key and returns the original claim. It checks expenses access before both creation and replay.

Each mobile attachment carries a capture key. A database unique index selects one attachment when requests overlap. Files retain random immutable object IDs. A rejected duplicate insert removes only that request's orphan; an uncertain insert response keeps evidence. The API checks for the winning attachment before reporting a retryable failure.

The phone saves completed queue state before deleting its JPEG. A failed removal retains the queued item and photo. Synced claim summaries remain in the list until removed.

Earlier app versions did not record queue ownership. Their root `queue.json` and JPEGs remain untouched on the phone, and the screen displays a recovery notice. They are not adopted into the next account's queue. Keep the app installed. An administrator must establish the original claimant and workspace, compare any existing server claims, and preserve a copy of the original index and photos before restoring them to a verified scope. Do not bulk replay an unassigned queue into a newly signed-in account.

## Execution and verification

Sync runs on app launch, resume, every minute while open, and Sync now. The OS can suspend the app when closed. OCR output remains a review aid; editing queued items, background scheduling, and automatic summary pruning are outside this capture contract.

`mobile/test/expense_queue_test.dart` covers restart, lost replies, account and workspace isolation, offline cache reuse, legacy queue preservation, and disk-write failures. `lib/mobile/expense-capture.test.ts`, `lib/ocr/route.test.ts`, and the attachment tests cover the API boundaries and uncertain saves. `db/tests/mobile_expense_capture.sql` and `mobile-expense-concurrency.test.mjs` run against CI's isolated database. Tests use synthetic data. A physical camera and airplane-mode walkthrough require a phone.
