# Manual exchange-rate register

The finance exchange-rate page stores manual rates for USD, EUR, GBP, and SGD. THB is the base currency. Each rate means THB per one foreign currency unit on the displayed date.

Owners, admins, and accountants can read and save rates within their active workspace. Database RLS and the save command enforce finance membership and session assurance. Direct table writes are unavailable to application roles.

Rates accept up to six decimal places, from 0.000001 through 999999.999999. Storage uses integer millionths of THB. The preview accepts nonnegative amounts with up to two decimals for the supported currencies. Conversion uses exact integer arithmetic and rounds once to satang, with half a satang rounded up. Inputs or results outside safe integer money bounds fail.

The page displays the latest 100 dated entries, ordered by date and currency. Each row shows the foreign amount and THB estimate using that exact dated rate. There is no automatic lookup of an earlier, later, or market rate. Saving a replacement for the same currency and date requires a reason. The save transaction records the previous and new rates, source reference, actor, and reason in the existing audit log. Concurrent saves serialize within the workspace.

The register and previews do not change operational documents or post journals. The [multi-currency accounting workflow](multi-currency.md) uses saved rates to attach immutable currency evidence, record settlement FX, and post reversible period-end revaluation. Existing source tax lines and journal amounts remain THB satang.

Unit and action checks are in `lib/finance/exchange-rate*.test.ts`. Database checks are in `db/tests/exchange_rates.sql` and use synthetic identifiers only. Run them on an isolated development database after replaying migrations.
