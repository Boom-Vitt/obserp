# Local AI models

These are the recorded limits of the current source tree. This page does not add a new measurement, and it is not a certificate of accuracy on every machine. Weights are not in git and are not downloaded when the app starts. An administrator pulls them explicitly. Chat and OCR call Ollama on loopback only. If Ollama is not running, the screens say so and do not call a cloud model.

Catalog and install rules: [`obserp/internal/bundle/model_catalog.json`](../obserp/internal/bundle/model_catalog.json). Privacy limits: [PDPA and security notes](./PDPA_SECURITY_NOTES.md#local-ai-ocr-and-attachments).

| Workload | Current-source model | Recorded boundary |
| --- | --- | --- |
| Thai/English OCR. Allow about 12 GB RAM for the ERP plus the model. | `qwen3.5:4b`. Measured Mac artifact 3,973,305,013 bytes. | [Apache-2.0](https://huggingface.co/Qwen/Qwen3.5-4B/resolve/main/LICENSE). Recorded character error rates on the synthetic corpus: Thai 1.227%, English 0%, Thai numerals 3.004%. Clean amounts and document IDs matched. A degraded, rotated JPEG/PDF was read with the wrong month. A person must review the result. |
| ERP chat and assistant images. Allow about 24 GB RAM or more. | `qwen3.5:9b-q4_k_m`. GGUF artifact 6,550,825,550 bytes. | [Apache-2.0](https://huggingface.co/Qwen/Qwen3.5-9B/resolve/main/LICENSE). Portable bounded-context GGUF is required. No complete current AI quality acceptance has passed. |
| Image generation on macOS | `x/flux2-klein:4b` | Separate modality. See the catalog. |
| Speech on Apple Silicon | `phonon` | English built-in voice. Not Thai speech and not voice cloning. |
| Thai dictation on Apple Silicon | `nectec/Pathumma-stt-th-fastconformer-rnnt-large` (NECTEC FastConformer-RNNT, 114M), converted to MLX float32 (about 0.44 GB of weights, about 0.6 GB peak). `mlx-community/Qwen3-ASR-1.7B-bf16` is the fallback when it is not installed or fails to load. | [CC-BY-4.0](https://creativecommons.org/licenses/by/4.0/) for Pathumma, attribution in `NOTICE`. See [chat dictation](./desktop/chat-dictation.md) for measured numbers. |
| Speech-to-text on Linux and Windows | whisper.cpp b5454 and `ggml-tiny.bin` | No packaged macOS runtime in this build. |

`obserp-cli pull-model` or `obserp-cli pull-model qwen3.5:9b-q4_k_m` installs the chat default. `obserp-cli pull-model qwen3.5:4b` installs the OCR default. `OLLAMA_MODEL` and `OCR_MODEL` are separate. Restart after changing them. Installing or removing a model in the browser requires an owner or admin and an OS-enrolled machine operator. RAM figures are planning guidance from a 48 GiB Apple Silicon host and a synthetic corpus. They are not a minimum measured on Linux or Windows, and they are not a promise about every question or every scan.

Chat requires GGUF and disables truncation and context shifting. On the measured host, local GGUF rejected a 40,018-token prompt at a requested context of 32,768. The bare `qwen3.5:9b` alias on that Mac used MLX and accepted the prompt, so that alias is not a portable substitute. Separate OCR may still use local MLX. There is no silent model fallback. The latest 9B GGUF candidates failed independent evidence validation. A 27B model is not an approved default.

Chat sampling follows the publisher's [non-thinking guidance](https://huggingface.co/Qwen/Qwen3.5-9B#best-practices): temperature 0.7, top-p 0.8, top-k 20, min-p 0, repetition penalty 1. Presence penalty is 1.5 for lookup and 0.5 for the final review plan. Near-greedy decoding produced a repeated-token loop on the measured run. Previous assistant replies are not current ERP evidence. Record questions require a fresh authorized read. Guidance with no source must not be presented as a verified balance.

The assistant source control defaults to ERP records, which forces a fresh authorized read. Guidance / documents does not read ERP data. Changing the source starts a new thread. Images are sent only with the current message. Typhoon OCR V2 is an optional Thai page reader, never the default. The owner installs a pinned third-party GGUF and must tick a notice per page. The [OpenTyphoon terms](https://opentyphoon.ai/tac) prohibit personal data as input. The application cannot enforce those terms.

Pulling a model contacts a registry. Inference stays on loopback, and model metadata is checked so a remote or cloud alias is refused before business data is sent. Proposals wait for a person. The model does not create, approve, pay, delete, or file tax.
