# Local model hardware fit (catalog version 1)

Settings shows provisional candidates for the computer hosting the bundled model
service. It does not select a production default or claim measured quality or
speed. Thai ERP quality remains unverified on each new machine.

The Go supervisor supplies its own executable to Next.js. The read-only
`--model-hardware` flag returns JSON; it never starts a model service, downloads
weights, or runs inference. Both native and web pull handlers recheck hardware
before contacting the downloader. Unknown capacity fails closed. Standalone web
installs without the supervisor can inspect/remove models but cannot download
through this screen. Manual RAM input is advisory and cannot bypass the gate.

The detector reads OS/architecture, macOS chip and total memory, Linux total and
available memory, Windows total and available memory, and NVIDIA memory when its
CLI is available. Missing commands produce unknown fields. The largest single
GPU is used; VRAM is never summed. NVIDIA fit is an untested estimate, with no
partial offload. macOS available memory is currently unknown; unified total
memory drives its budget. The existing model list reports runtime availability
without starting inference.

## Local runtime detection

The probe also reports which local model servers answer on loopback. It sends
one bodiless `GET` with a 0.7 s timeout to each default port, follows no
redirect and never starts a server:

| Reported name | Address | Request |
| --- | --- | --- |
| Ollama | `127.0.0.1:11434` | `/api/version` |
| LM Studio | `127.0.0.1:1234` | `/v1/models` |
| llama.cpp server | `127.0.0.1:8080` | `/props` |
| MLX server or other OpenAI-compatible server | `127.0.0.1:8080` | `/v1/models` |

A name is a guess from the default port and response shape, not proof of the
server's identity; Settings says so. A server on a custom port is not found.
The list is informational: ERP chat and OCR keep using the configured bundled
service, and nothing is sent to a detected server beyond that request.

## Fit rules

All memory quantities use GiB (2^30 bytes), even where JSON names end in `GB`.

- Apple Silicon: total unified memory × 0.75 − 4 GiB app reserve (minimum zero).
- NVIDIA: largest individual VRAM × 0.9; no partial offload.
- CPU: total RAM × 0.6.
- Disk: complete estimated file size × 1.1; no credit for cached partial downloads.
- Tight: the estimated peak uses at least 90% of the memory budget, while fitting.
- Too large: memory, disk, or platform prevents installation. No install button.
- Unknown: missing RAM, disk, or catalog estimate. No install button.

A suggested candidate is the first fitting non-opt-in entry per text/OCR role
in catalog order. It is not a quality ranking. A 16 GiB Apple Silicon computer
has an 8 GiB budget; the 16 GiB chat candidate is blocked. Existing installed
models remain removable even when they no longer fit.

The bundled daemon currently stores models under the OS user's `.ollama/models`,
not the ERP data directory. Free space is read there, or from its closest existing
ancestor before the first download. Custom external daemon storage is outside
this first slice. Hardware stays on the local backend; no telemetry is sent.

## Catalog and future lab results

`obserp/internal/bundle/model_catalog.json` is the single catalog used by Go
and TypeScript. Version 1 adds role, quant/format, estimated complete file size,
estimated runtime peak, context (16384 for default OCR and 32768 for chat), capabilities and model-card
links. Footprints are planning estimates of weights + KV cache + runtime overhead,
not guaranteed minima, even when file sizes come from prior artifact records.
The default OCR/chat estimates (10/16 GiB) conservatively include their existing
16K/32K context settings; these are provisional planning values, not observed peaks.
The optional Thai OCR path uses a 32K context and has no defensible peak estimate
in this slice. Its zero estimate means unknown and keeps its download blocked.
The 4B default may resolve to a platform-specific format; this slice does not
change model identity or force a different runtime.

To publish a lab result, add a `measuredRuns` array to the relevant catalog entry:

```json
{
  "os": "darwin",
  "chip": "Fixture chip",
  "runtime": "fixture-runtime/version",
  "context": 32768,
  "quant": "Q4_K_M",
  "measured_peak_memory": 8.5,
  "measured_tokens_per_sec_decode": 12.3,
  "date": "2026-11-12"
}
```

These are fake example numbers; the shipped catalog has no lab runs yet. Paste
only a real result, with `measured_peak_memory` in GiB and `date` as
`YYYY-MM-DD`. The catalog fails to load (and the Go tests fail) when a run has
an empty OS, chip or runtime, a non-positive number, a malformed date, or a
`quant`/`context` that differs from its entry, so a run for another build of the
model cannot be attached by mistake.

Settings shows a run only on a computer whose OS and chip string equal the
run's (`os` uses Go names such as `darwin`; `chip` is the string the detector
prints, compared without case). The newest matching run appears in a separate
"Lab measurement" box with its chip, runtime and date. Every other row says
"Estimate only". Fit states, the suggested candidates and the download gate
keep using the catalog estimate; a lab run on the same chip model is evidence,
not a guarantee for this computer. Thai ERP quality is not part of a run.
The benchmark harness is unchanged and its results are not imported automatically.

## Download boundaries

Downloads start only from the explicit Install button and go through the
bundled service's own registry pull, which shows progress and can be cancelled;
Cancel aborts the request and does not promise rollback of cached files.
This feature does not add a download source, move the model directory, pin the
default models' artifacts, or keep a download running after the page is closed.
Moving the directory would strand models already downloaded on existing
installs, and a pin on a default tag would disable that default whenever its
publisher updates the tag; both need an owner decision. The opt-in OCR entry
keeps the pinned file check added with it. Publisher model cards describe the
original models, not proof of a registry artifact's digest.

## Verification

Go table tests cover Apple 8/16/24/32/48/64 GiB, NVIDIA 8/12/24 GiB, CPU 16 GiB,
unknown capacity, disk shortage, tight boundaries, tiers and catalog metadata.
Native API and web tests ensure a refused model never reaches the downloader.
Runtime detection is tested against local fixture servers, and lab runs with
fixture records: validation, OS/chip matching and the separate Settings label.
The bridge tests mock process output; CI never downloads or executes a model.
