# Thai voice input on the Mac host

Installed mobile clients in shared-server mode send audio through their existing authenticated main-server connection. The Mac daemon transcribes Thai speech locally and routes the text: a question goes to the KB assistant (`POST /api/v2/ai/kb/ask`) in the same process; an ERP command is returned as an intent only and never executed. A standalone mobile fixture needs a connection to the Mac to use this feature.

## Enable for one profile

**Apple silicon (darwin/arm64):** speech runs on MLX only. Trust the MLX runtime with `mlx-audio` installed (`obserp-cli data-factory trust-runtime`), then install the Thai default `nectec/Pathumma-stt-th-fastconformer-rnnt-large` (NECTEC FastConformer-RNNT, CC-BY-4.0, about 0.6 GB in memory). NECTEC publishes it only as a NeMo `.nemo` file, so convert it once with the trusted venv (no NeMo or torch is installed or shipped): `~/.data-factory/mlx-venv/bin/python -I scripts/local/pathumma_nemo_to_mlx.py <in.nemo> ~/.data-factory/mlx-models/nectec--Pathumma-stt-th-fastconformer-rnnt-large`, then trust that directory with `obserp-cli data-factory trust-model <abs-dir>`. The catalog lists it first for the `asr` role. When it is not installed, not trusted or fails to load, the next catalog entry, `mlx-community/Qwen3-ASR-1.7B-bf16` (download it the same way), transcribes instead. FFmpeg (bundle `audio` directory, `/opt/homebrew/bin` or `/usr/local/bin`) decodes the clip. The trusted Python worker (`-I -S`, sanitized environment) and FFmpeg both run under the osjail Seatbelt profile, which denies the profile data directory and all non-loopback network traffic; the model directory is the only extra read-only path. whisper.cpp is never called on Apple silicon: without a usable MLX speech model the endpoint returns 503. Spoken Thai amounts with a multiplier (หนึ่งพันสองร้อยห้าสิบ) are printed as digits (1250) before routing.

**Other platforms (Intel Mac):** use an installed `whisper-cli` and an existing multilingual whisper.cpp GGML checkpoint outside the ERP data and secrets directories, found in the same directories as FFmpeg. Verified with whisper.cpp 1.9.5, FFmpeg 9.0.1 and GGML large-v3. Set `OBSERP_WHISPER_MODEL` to the absolute model path, or link the weights next to the profile data directory:

```sh
ln -s "/absolute/path/to/ggml-large-v3.bin" "${OBSERP_DATA:?set the selected profile data directory}.asr.bin"
```

The profile link is read per request. Local-model policy must be enabled. Voice input never downloads models.

## HTTP contract

Send a same-origin `POST /api/v2/ai/voice/transcribe` with the session cookie and raw PCM WAV, AAC/M4A, or WebM/Opus bytes. Optional query parameters `conversation_id` and `branch_id` pass through to `kb/ask`. The daemon checks the current workspace's `assistant:access` grant on each request. A missing or revoked grant returns 403 before any audio is read. Use `audio/wav`, `audio/mp4`, or `audio/webm;codecs=opus`. Maximum 8 MiB and 60 seconds.

Success returns `{"text":"…","language":"th","model":"<repo that transcribed, Apple silicon only>","audio_stored":false,"route":…,"timing_ms":{"asr":…}}`. When a model other than the Thai default transcribed, the reply also carries `"route_fallback":"thai_asr_default_unavailable"`:

- `route:"kb_ask"` when the text contains a Thai question word (ไหม, อะไร, อย่างไร, ยังไง, กี่, ไหน, …) or has no leading ERP verb. The response adds `kb_status` and, on 200, `kb` (the unchanged `kb/ask` body) plus `timing_ms.kb`. `kb/ask` re-checks the caller's own session and article permissions. `kb_status:404` means that endpoint is not installed yet.
- `route:"erp_command"` when the text starts (after ช่วย/ขอ/กรุณา/รบกวน) with an ERP verb such as สร้าง, แสดง, ดู, อนุมัติ, ยกเลิก. The response adds `intent:{"kind":"erp_command","verb":…,"text":…}`. Nothing is executed.

Audio is never stored. The clip and decoded WAV live in a per-request temporary directory that is removed before the response is written. Transcripts are not persisted by this endpoint; `kb/ask` stores the question as part of its conversation.

Unsupported media returns 415, invalid audio or silence 422, oversized audio 413, a busy host 429, and an unavailable model/runtime 503. Local-model policy denial returns 403. Reuse the same session after retry or runtime recovery.

Measured on an M-series Mac with 48 GB (2026-12-05), 8 committed clips: MLX Qwen3-ASR-1.7B CER 3.0%, 1.6–1.9 s per clip (4.4 s cold), peak memory about 5.4 GB. whisper.cpp large-v3 on the same clips: about twice the real character errors, 1.2–1.4 s.

Pathumma FastConformer-RNNT vs Qwen3-ASR-1.7B on the same Mac (2026-12-10, AC 140 W, other jobs running, so timings are noisy). CER %, lower is better: tts30 (30 synthetic clips) Pathumma 2.09 (identical to the NeMo reference), Qwen3-ASR 2.72; cv200-50 (50 Common Voice clips) Pathumma 2.56 (NeMo 2.45), Qwen3-ASR 4.35. Common Voice likely sits in Pathumma's training data, so lean on tts30. A 10.4 s clip through `/api/v2/ai/voice/transcribe` (a fresh worker per request, model load included): Pathumma 0.45 s, Qwen3-ASR 1.5 s. Peak memory of the whole run: Pathumma about 0.56 GB, Qwen3-ASR about 4.3 GB (the torch NeMo reference used about 1.7 GB).

## Tests

`TestVoiceTranscribeRoutesWithStubHelpers` runs in ordinary `go test` on macOS: stub FFmpeg/whisper-cli scripts go through the real HTTP path, jail, routing and `kb/ask` hand-off, and the test checks that no audio file remains. `TestVoiceThaiClipFixture` sends the committed synthetic clips in `obserp/cmd/obserpd/testdata/voice` through the real model when `OBSERP_WHISPER_MODEL` is set. `TestVoiceThaiClipMLX` does the same through the MLX worker when `OBSERP_QA_ASR_PYTHON` (trusted runtime Python) and `OBSERP_QA_ASR_MODEL` (checkpoint directory) are set, and checks that the reply names the model and carries `route_fallback` only for a model other than the Thai default; `OBSERP_QA_ASR_CLIP` (any WAV) adds a two-run timing probe. `TestThaiDictationPrefersPathummaAndFallsBack` (in `internal/datafactory`) covers the selection order and the Qwen3-ASR fallback when Pathumma is missing, untrusted or fails to load, and `TestVoiceTranscriptWithNationalIDStillMeetsPatientDataGate` shows a transcript with a national ID still reaches the unchanged patient-data gate. `TestAppleSiliconRejectsLegacyRuntime` proves a darwin/arm64 process never runs whisper-cli, llama-server or Ollama on any AI route.

## Repeat the synthetic audio check

Generate the fixtures with the installed macOS Kanya voice. Run from the repository root with `OBSERP_WHISPER_MODEL` set to the multilingual checkpoint:

```sh
export OBSERP_TEST_THAI_AUDIO="$(mktemp -d)"
(
  cd "$OBSERP_TEST_THAI_AUDIO" || exit 1
  say -v Kanya -r 155 -o amount.aiff 'ขอดูรายการขายที่มียอดมากกว่าหนึ่งพันสองร้อยห้าสิบบาท'
  say -v Kanya -r 155 -o orders.aiff 'ช่วยแสดงใบสั่งซื้อสามรายการล่าสุด'
  for clip in amount orders; do
    ffmpeg -v error -i "$clip.aiff" -ar 16000 -ac 1 -bitexact "$clip.wav" || exit 1
  done
  ffmpeg -v error -i amount.wav -ar 48000 -c:a aac amount.m4a
  ffmpeg -v error -i amount.wav -ar 48000 -c:a libopus amount.webm
  ffmpeg -v error -f lavfi -i anullsrc=r=16000:cl=mono -t 2 -bitexact silence.wav
  ffmpeg -v error -f lavfi -i anullsrc=r=16000:cl=mono -t 61 -bitexact long.wav
)
(cd obserp && GOPROXY=off go test ./cmd/obserpd -run '^TestASR' -v -count=1)
```

The opt-in test logs in through a loopback instance of the mobile TLS forwarding handler. It sends real audio to the Mac daemon, checks the spoken sales threshold and purchase-order count, and verifies recovery after the model is provisioned in the same session.
