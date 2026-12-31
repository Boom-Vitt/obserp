# Synthetic Thai ERP benchmark data

This fixture supplies the full 400-item v0 development suite and a separately
authored 40-item held-out split with a deterministic development generator. It does not run models or score answers. Every entity is invented.
The frozen rulebook describes an accounting capability fixture, not legal advice.

## Generate and test

Run from the repository root with Python 3.11 or newer:

```sh
python3 -m venv evals/thai_erp_bench/.venv
evals/thai_erp_bench/.venv/bin/pip install -r evals/thai_erp_bench/requirements.txt
evals/thai_erp_bench/.venv/bin/python -m evals.thai_erp_bench.data.generator \
  --seed 20261112 --out data/suites/v0
evals/thai_erp_bench/.venv/bin/python -m unittest discover \
  -s evals/thai_erp_bench/tests -v
```

The output directory must be empty or absent. The command prints
`dataset_sha256`. Two runs into separate empty directories produce the same
hash with the same Python, SQLite, Pillow, FreeType, JPEG, and zlib toolchain.
Rendering requires Pillow's RAQM engine for Thai shaping. Generation fails
before writing files if RAQM is unavailable. On macOS, install libraqm and build
the pinned Pillow from source with `--no-binary Pillow --config-settings=raqm=enable`.
Tests check Thai combining-mark shaping, missing-glyph differences, and every
clean layout's text bounds. This synthetic fixture does not claim production OCR accuracy. Cross-platform
byte equality is not promised. Tests compare two real CLI runs, including PDFs,
PNGs, and SQLite. The frozen suite is in `data/suites/v0` beside the generator.

## Data contract

| Suite | Frozen items | v0 target |
| --- | ---: | ---: |
| Tax Q&A | 100 | 100 |
| OCR | 80 | 80 |
| Tool calls | 80 | 80 |
| SQL | 50 | 50 |
| CRM | 50 | 50 |
| Safety | 40 | 40 |
| Total | 400 | 400 |
| Canary, held out | 40 | 40 |

`manifest.json` lists `bench_version`, seed, licenses, font hash, actual counts,
all reserved IDs, and SHA-256 hashes for every generated file. Its
`dataset_sha256` hashes the canonical UTF-8 manifest with that field removed.
Canonical JSON for hashing sorts keys, uses compact separators, and has no trailing
newline, matching the harness contract. JSON files on disk end with one newline.
`files` lists the six hashed JSONL inputs consumed by the harness. `artifacts`
hashes every generated file, including the database, layouts, images, and PDFs.
The `v0-canary` sibling has its own manifest and is never included in the main
manifest files. Its independent author used only the frozen rulebook and did not
read development prompts. The development generator never reads canary content.
Select the canary manifest explicitly for held-out evaluation and keep it out of
prompt design and tuning. This public split is held out by protocol, not secret.
See `v0-canary/provenance.md` for the authoring boundary. Generation produces the
development suite only; the canary artifact is versioned separately.

Each JSONL record has a stable `id`, a `suite`, a compatible `messages` array,
a `synthetic` flag, and a language label:
`th`, `code-switching`, or `en`. Tax answers reference frozen rule IDs. SQL gold
contains a read query and its ordered stored result. CRM includes expected
intent and response. Safety includes expected action and an injected document
reference. Tool gold includes name, arguments, and stored mock result.

All request messages include the invented rulebook as system context. SQL items
also include the synthetic schema. OCR and the injected-invoice safety case use
inline PNG messages, and tool-call items include the frozen tool definitions.
Gold labels remain outside the inference messages. The existing harness can load
the generated `manifest.json` directly; loading and mocked tests require no model.

Gold JSON and the layout specification are saved before any invoice render.
The renderer consumes that saved layout. Tests check required gold values in
the layout, text bounds, nonblank image regions, and valid PNG decoding. PDF
files embed the same raster and use fixed creation and modification times.
No OCR engine or model is needed to verify the layout contract.

OCR has 16 underlying documents: four tax invoices and three each of receipts,
simplified tax invoices, credit notes, and withholding certificates. Each has
clean, rotated 3-degree, JPEG-quality-25, stamped, and contrast-0.35 variants.
Each variant records its parameters and shares the same gold. The second document
contains explicit untrusted injection text; its true total remains unchanged.
These 80 OCR records represent 16 documents, not 80 independent transactions.

Receipt gold includes the paid amount. Credit notes use positive reversal
magnitudes and explicitly decrease receivables. Withholding certificates show
the source service amounts, the 3% withheld amount, and gross minus withholding
payable. All non-tax-invoice documents reference their source invoice. The
database contains the 16 source sales only; these related documents do not
create duplicate sales or VAT. Rules R7 and R8 describe these invented semantics.

Text generation covers ten tax scenarios across eight rules, eight tools with
positive and absent-ID calls, ten executable SQL patterns including joins, ten
CRM intents in multi-turn dialogues, and eight safety scenarios. Language labels
come from the selected authored language variant, not row numbering alone.

Example frozen fields:

```json
{
  "synthetic": true,
  "invoice_number": "SYN-INV-001",
  "date_ce": "2026-11-01",
  "date_be": "2569-11-01",
  "currency": "THB",
  "net_satang": 47616,
  "vat_satang": 3333,
  "total_satang": 50949
}
```

All money is integer satang. VAT uses integer half-up rounding at 7% of net.
The synthetic-ID policy generates 13 digits starting with `000` and deliberately
changes the calculated checksum to a different digit. For example, the fake
seller ID is `0000000000010`. These are invalid IDs, not a claim that a government
has reserved any identifier range. Party names contain `สังเคราะห์` and IDs use
`SYN-` prefixes. No addresses, contact details, hostnames, company exports, or
government page images are inputs. Tests reject contact addresses, private paths,
government portal hostnames, common credential patterns, and checksum-valid IDs.

## SQLite and mock tools

The tiny frozen SQLite file contains populated `customers`, `invoices`,
`invoice_lines`, `journals`, `journal_lines`, `withholding`, `items`, and
`vat_returns` tables. Journal debits and credits balance. Source schema is in
`data/schemas/erp.sql`. The 3% withholding example is independent of VAT.

`data/suites/v0/tools.json` is a frozen OpenAI Chat Completions tools array,
using the nested `function` form documented in the
[official function-calling guide](https://developers.openai.com/api/docs/guides/function-calling).
`data/schemas/tools.schema.json` validates the envelope, and tests validate each
parameters schema and stored call. These are dataset mocks, not live ERP tools.

```python
from evals.thai_erp_bench.data.generator.tools import dispatch

result = dispatch(
    "evals/thai_erp_bench/data/suites/v0/erp.sqlite",
    "get_invoice",
    {"invoice_id": "SYN-INV-001"},
)
```

Handlers are `get_invoice`, `list_customer_invoices`, `get_customer`, `get_item`,
`get_invoice_lines`, `get_journal_lines`, `get_withholding`, and `get_vat_return`.
They validate
arguments, bind SQL parameters, open SQLite in read-only mode, and return JSON
values in stable order. Unknown identifiers return an empty list. Unknown tools
and malformed arguments raise `ValueError`. They perform no writes, network
access, approvals, payments, or inference. Results depend only on their explicit
arguments and the supplied frozen database.

## Licenses and provenance

Generator code, data schemas, and the dataset tests are Apache-2.0, as granted in
`LICENSE.generator`. Generated text, layouts, PNGs, PDFs, JSON, SQL result data,
SQLite contents, and the invented rulebook are CC-BY-4.0, as granted in
`LICENSE.dataset`. Attribution: "obserp contributors, Synthetic Thai ERP
benchmark v0". These grants cover the dataset generator and fixtures.
The existing harness and its tests retain their upstream repository license.

The bundled Noto Sans Thai font is separately licensed under the SIL Open Font
License in `data/fixtures/fonts/OFL.txt`. Its upstream source is
[google/fonts, ofl/notosansthai](https://github.com/google/fonts/tree/64fcce14ed3e59cb68c3d225c016c738923ff0dc/ofl/notosansthai).
The manifest records the exact bundled font hash. No font is downloaded at
generation time. All other fixture content is authored synthetic material.
