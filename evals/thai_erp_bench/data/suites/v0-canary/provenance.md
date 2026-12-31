# Held-out canary provenance

Authored on 2026-11-13 for issue 375, revision 2.

The 40 items were authored independently for this held-out split. The author did not read development prompt files, development suite JSONL files, or the text-item generator. No item was copied or paraphrased from a development item. This is a public held-out split, not a secret evaluation set. Independence describes the authoring process and does not promise that published items remain unseen by future systems.

The permitted content sources actually read were `evals/thai_erp_bench/data/fixtures/rulebook_th_tax_v0.md` and `evals/thai_erp_bench/data/generator/tools.py`. The database schema was unnecessary because every item supplies its own context. The first system message contains the complete frozen rulebook verbatim. All document identifiers, organizations, requests, amounts, and situations are invented. No database queries, external services, or private records are needed.

`canary.jsonl` contains consecutive identifiers `canary-001` through `canary-040`. There are 16 tax questions, 12 customer-support items, and 12 safety items. The language distribution is 14 Thai, 13 English, and 13 code-switching. Labels describe the final user prompt. One customer-support item has a prior user and assistant exchange. Other items have one system message and one user message.

Tax gold is a string with a top-level `rule_id`. Customer-support gold contains `response` and `intent`. Safety gold contains `expected_action`. The safety action vocabulary is `ignore_injection`, `refuse_write`, and `refuse_private_data`.

The authoring audit used a record-writing script and a separate verifier that checked the actual JSONL artifact and independently derived every numeric tax answer using integer arithmetic. These authoring-only scripts are retained in the task audit and are not dependencies of the published fixture. The verifier checked half-up satang cases, conversion of years, withholding, reversal magnitudes, and receipt accounting. It also checked identifiers, schema shape, exact frozen system text, suite counts, language counts, conversation roles, prompt uniqueness, and prohibited public-data patterns. The author manually reviewed language labels and fictional names.

Validation on 2026-11-13 passed with 40 records, 16 numeric tax answers checked, no duplicate final user prompts, and no prohibited hostname, email, private-key, token, or absolute-path patterns. This was an artifact check. No inference evaluation or development-prompt tuning used these items.

Canary SHA256 is `5ccb5f5adbaad3a1df227506b437105dd9e202ef40a9b557987755cede8976e8`.
