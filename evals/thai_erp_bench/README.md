# Run the Thai ERP benchmark

The [scoring guide](SCORING.md) grades saved outputs from the frozen development
pack, records scorer provenance, and produces deterministic weighted summaries
with a safety gate. It runs without a model or server.

The harness runs frozen synthetic fixtures against an existing loopback server
using Python 3.9 or newer and the standard library. The dataset generator and
combined test suite require Python 3.11 or newer and the dependencies in
`requirements.txt`. Run commands from the repository root.
The runner never starts a runtime, downloads weights, discovers processes, or calls a cloud API directly.
Use synthetic inputs only. Model output is untrusted and remains in ignored result files.

## Generate synthetic fixtures

The [dataset generator guide](DATASET.md) documents the complete 400-item v0 suite, a separate
40-item held-out split, the frozen rulebook, and licenses. Its generated manifest loads
directly in the harness. Example fake invoice fields are:

```json
{
  "invoice_number": "SYN-INV-002",
  "date_ce": "2026-11-02",
  "date_be": "2569-11-02",
  "seller": {"tax_id": "0000000000010"},
  "total_satang": 75043
}
```

Tax IDs deliberately fail their checksum. The invented rulebook is a capability
fixture, not legal advice. Generation and mocked tests run without a model.

## Run five smoke items

Configure your existing server's context and thinking mode first. Substitute its
loaded model identifier and quantization label in this command.

```sh
python3 -m evals.thai_erp_bench.harness.runner \
  --base-url http://127.0.0.1:8080/v1 \
  --model synthetic-bench-model --quant fixture \
  --runtime local-compatible --runtime-version unknown \
  --context-length 8192 --thinking unspecified \
  --limit 5 --out evals/thai_erp_bench/results/smoke-001
```

The default manifest contains five transport fixtures for Thai text, CRM, tools,
inline image input, and safety. The image is one synthetic pixel, not a realistic
invoice or an OCR quality test. The prompts contain no real taxpayer identifiers,
customer records, or tax advice. The synthetic VAT rule is a fixture assumption.
These transport fixtures are separate from the dataset starter in #375 and the
scorer from #376.

The CLI prints the item count and execution error count. It writes four files.

- `records.jsonl` contains one run record per item, including failed requests.
- `summary.json` contains counts and the dataset digest.
- `summary.csv` contains per-item metrics and configuration labels.
- `summary.md` contains per-item timing and score status for review.

The output directory must be new. An existing directory causes exit code 2.
Exit code 0 means every request completed and no installed scorer returned `fail`.
Exit code 1 means an inference or scoring error occurred, or a scorer returned
`fail`. An absent scorer records `pending`, which is not a quality pass.
Malformed configuration or fixture inputs cause exit code 2 before any requests.
Requests run once, sequentially, without retries that could bias latency.

Run `python3 -m evals.thai_erp_bench.harness.runner --help` for all flags.
Sampling flags are `--temperature`, `--top-p`, `--max-tokens`, and `--seed`.
`--context-length` and `--thinking` record operator-declared server settings.
The compatible API does not define portable controls for those settings.
`--request-options` accepts a JSON object with `think` or `chat_template_kwargs`
for runtimes that support them. Other overrides are rejected. The runner records
those options without claiming that the server honored them.

## Verify with a mock server

Install the dataset test dependencies using the virtual environment steps in
[DATASET.md](DATASET.md), then run:

```sh
evals/thai_erp_bench/.venv/bin/python -m unittest discover -s evals/thai_erp_bench/tests -v
```

The harness tests start a temporary standard-library HTTP server on an ephemeral
loopback port. It runs the real CLI over all five fixtures and checks the output
files, tools and image payloads, failure records, timing arithmetic, and hooks.
No model or installed inference server is needed. The CLI smoke test removes its
temporary output directory when it completes. CI must use this command, never a
model download or real inference request.

## Supply a frozen dataset

Pass `--manifest path/to/manifest.json`. The manifest has this shape.

```json
{
  "bench_version": "synthetic-v0",
  "files": [
    {"path": "items.jsonl", "sha256": "replace-with-the-file-sha256"}
  ]
}
```

Every file is UTF-8 JSONL. Each item needs a unique `id`, a `suite` string, and a
nonempty compatible `messages` array. Optional `tools`, `tool_choice`, and
`response_format` fields pass through to the request. Inline PNG, JPEG, WebP,
and GIF data URLs are supported for image messages. Remote image URLs are rejected
so a fixture cannot ask the runtime to fetch an external resource. The dataset
generator owns the image contents and tool schemas.

Other item fields, including gold labels, remain available to a scorer but never
enter the inference request. Tool calls are retained in `output.tool_calls`.
The runner does not execute them or access an ERP database.

The loader verifies all files and items before applying `--limit`. Paths must
remain within the manifest directory, including after symlink resolution.
Duplicate item IDs, duplicate files, malformed data, and mismatched hashes fail.

`dataset_sha256` is SHA256 of canonical manifest JSON after removing its optional
`dataset_sha256` field. Canonical JSON uses sorted keys, UTF-8, literal Unicode,
no extra whitespace, and no nonfinite numbers. The ordered file entries include
the verified raw-byte hashes, so the digest identifies the complete suite even
when a run selects a subset. An optional declared `dataset_sha256` must match.

## Extend scoring and hardware capture

The Python API returns records before the report writer creates any files.

```python
from evals.thai_erp_bench.harness.runner import RunConfig, run
from evals.thai_erp_bench.harness.report import write_reports

config = RunConfig(
    base_url="http://127.0.0.1:8080/v1",
    model="synthetic-bench-model",
    quant="fixture",
    context_length=8192,
    runtime="local-compatible",
)
records = run("suite/manifest.json", config, scorer=my_scorer,
              fingerprint_hook=my_fingerprint)
write_reports(records, "evals/thai_erp_bench/results/scored-001")
```

`my_scorer(item, output_message)` returns a JSON object with `status` equal to
`pending`, `pass`, or `fail`. It can include scores and diagnostic fields.
Exceptions and invalid score objects produce sanitized `scoring_error` records.
The scorer does not run after inference failure. The scoring module owns Thai
normalization, gold comparisons, weights, safety gates, and scorer provenance.

`my_fingerprint()` returns a public-safe JSON object. The default reports OS and
architecture, with chip, RAM, and unified memory set to `null` with a reason.
The hardware module from #377 can replace it without changing request execution.
Runtime name and version are always recorded separately from the fingerprint.
Do not include hostnames, usernames, serial numbers, credentials, or local paths.

The record contract is in
[`harness/schemas/run_record.schema.json`](harness/schemas/run_record.schema.json).
The runner does not need a JSON Schema dependency. Consumers can validate records
with any Draft 2020-12 validator.

## Interpret measurements

`wall_time_s` uses a monotonic clock around the complete HTTP request and response.
It includes transport, runtime queueing, prompt processing, and generation.
The client is nonstreaming, so `ttft_s` is always `null` with a reason.
Token counts use returned usage fields, or forwarded native count fields.

Prefill and decode rates use matching runtime count and duration pairs only.
Recognized fields are `timings.prompt_n` with `prompt_ms`, and
`timings.predicted_n` with `predicted_ms`. Forwarded native fields
`prompt_eval_count` with `prompt_eval_duration`, and `eval_count` with
`eval_duration`, use nanoseconds. Cached prompt counts can differ from usage
totals. Missing, invalid, zero-duration, or overflowing metrics become `null`
with a reason. The runner never divides output tokens by end-to-end wall time
and labels that value decode speed.

Without `--runtime-pid`, runtime memory is unknown. With an explicit PID, the
runner samples that process's RSS using `ps` every 50 ms, with samples before
and after the request. `runtime_peak_rss_bytes` is the maximum sampled RSS, not
an exact peak. It excludes child processes, dedicated GPU allocations, and
unified-memory accounting beyond process RSS. A missing process or unavailable
`ps` produces `null`. The PID itself is not written to reports.

Loopback URLs support HTTP or HTTPS and an optional `/v1` suffix. Credentials,
queries, fragments, other URL paths, HTTP redirects, and proxy environment
variables are rejected or disabled. The runner does not require an API key.
Use an unauthenticated test endpoint. Runtime error bodies and URLs are not
copied into diagnostics. Successful model messages are kept for scoring, so
review them before publishing any report. A local server can itself proxy a
remote model. Configure the runtime for offline inference independently.

## Configure an existing runtime

These are server configuration examples for an operator on an approved inference machine. The harness does not execute them, start servers, or download weights. Only mocked inference was tested for this change. Use already installed local artifacts and record the server version. Context length and thinking mode are operator declarations, because compatible servers do not share one reliable configuration API.

| Runtime | Existing-server setup | Tools and images |
| --- | --- | --- |
| LM Studio | Load an existing model with `lms load <installed-model-id> --context-length 8192`, then `lms server start --port 1234`. Use `http://127.0.0.1:1234/v1` and disable serving on the network in the server settings. | Send `tools` to a compatible model. Load a vision model with its required artifacts for images. There is no universal enable-tools or enable-vision flag. |
| MLX compatible wrapper | For a compatible installed mlx-lm release, `python -m mlx_lm.server --model ./models/model --host 127.0.0.1 --port 8080`. Use `http://127.0.0.1:8080/v1`. | Current upstream resolves tool parsing and image processing from the model's tokenizer and processor. Older wrappers may lack one or both. There is no universal enable-tools or enable-vision switch. Record the wrapper version and mark unsupported suites as unavailable. |
| vLLM | `vllm serve ./models/model --host 127.0.0.1 --port 8000 --max-model-len 8192`. Use `http://127.0.0.1:8000/v1`. | Tools need `--enable-auto-tool-choice` and the model's `--tool-call-parser`. Send inline `image_url` content with a vision-capable model. |

Do not use a cloud-backed model alias through a local gateway. A loopback address alone does not establish offline execution. This harness does not discover models or authenticate to gateways.

Set context on the server; the compatible API has no portable context-size parameter. Configure thinking in the runtime before recording a declared mode. MLX exposes `--chat-template-args '{"enable_thinking":false}'` and vLLM exposes `--default-chat-template-kwargs '{"enable_thinking": false}'` for templates that support it. Consult the installed version's help and model documentation.

Upstream references checked on 2026-11-12: [LM Studio tool use](https://lmstudio.ai/docs/developer/openai-compat/tools), [model loading](https://lmstudio.ai/docs/cli/local-models/load), and [MLX server implementation](https://github.com/ml-explore/mlx-lm/blob/main/mlx_lm/server.py); on 2026-12-07: [vLLM serve flags](https://docs.vllm.ai/en/stable/cli/serve/) and [vLLM reasoning outputs](https://docs.vllm.ai/en/stable/features/reasoning_outputs/). These establish configuration syntax, not measured compatibility or performance on any particular model.
