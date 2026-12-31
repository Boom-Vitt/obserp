# Configure inference for desktop and GPU servers

The ERP assistant, agent studio, and one-shot text drafts share a server-only
provider. MLX, llama.cpp and vLLM all use the same OpenAI-compatible
`/v1/models` and `/v1/chat/completions` requests. Ollama is not supported.

All model origins are credential-free loopback origins. The provider refuses
remote hosts, redirects, origin paths, and explicitly enabled Node environment
proxy routing. `localhost` resolves to the literal loopback address in the
application. A GPU installation runs ERP beside vLLM on the GPU server. Mobile
clients reach ERP through the private network; they never contact a model port.
There is no cloud fallback or model download during an inference request.

## Select the provider per installation

Set these server-only environment variables before starting the installation.
Restart the ERP process after changing them.

| Variable | Values and behavior |
| --- | --- |
| `AI_PROVIDER` | `mlx`, `llamacpp` or `vllm`. Unset, obserpd uses a llama.cpp server answering on `127.0.0.1:8080`, then MLX on `127.0.0.1:8081`. |
| `AI_BASE_URL` | Bare loopback origin for compatible providers, default `http://127.0.0.1:8080` (`http://127.0.0.1:8000` for `vllm`, which must also answer `/health`). Do not append `/v1`. |
| `AI_MODEL` | Required served model ID for compatible providers, for example `chat`. Case is preserved. |
| `OCR_MODEL` | Separate installed vision checkpoint. |

On Apple Silicon, text chat uses a trusted on-disk MLX checkpoint unless
`AI_PROVIDER=vllm` is set. That moves text chat to your own loopback vLLM
server, for example one run by vllm-metal, which you start and stop yourself.
Start it with `VLLM_NO_USAGE_STATS=1` (vLLM reports usage by default),
`--kv-cache-memory-bytes` (or it sizes its cache to most of the unified memory)
and, for a thinking model, `--reasoning-parser`: obserp asks vLLM to think on
some questions, which it never does on MLX.
Speech input and embeddings stay on direct MLX. Two features stop while vLLM is
chosen:

- Image reading (OCR and image chat) reports unavailable: it runs on the MLX
  chat server, which is not started beside vLLM.
- Knowledge-base answers are MLX-only, so they quote the article instead.

For example, an independently managed compatible server on the ERP host uses:

```sh
AI_PROVIDER=llamacpp
AI_BASE_URL=http://127.0.0.1:8080
AI_MODEL=chat
```

The model must already exist. Compatible providers check `/v1/models` before
sending a prompt. This check proves that the endpoint serves the configured ID;
it does not certify model provenance, context capacity, vision support, or
answer quality.

## Use the managed desktop llama.cpp runtime

Provision a reviewed llama.cpp server binary at
`bundle/llama/llama-server`, or `bundle/llama/llama-server.exe` on Windows, with
its required runtime libraries. Provision the GGUF separately. No weights are
included or downloaded automatically. Automatic acquisition of the llama.cpp
binary is outside this first slice.
Place these files during bundle assembly, before platform signing. Do not
modify an already signed application in place.

Select `AI_PROVIDER=llamacpp`, set `AI_MODEL=chat`, and set
`OBSERP_LLAMA_MODEL` to the absolute path of the existing GGUF. The desktop
runtime uses a loopback proxy to start its owned server on demand. It loads one
configured model and stops its owned process after five minutes without an
active request. The memory guard must pass before startup. Independently
managed servers remain the operator's responsibility.

The lightweight proxy listens at the configured port while no model server
process runs. Model listing and explicit downloads also acquire a runtime lease.
Requests share one lease across managed runtimes, including response
bodies. Switching between OCR and compatible text inference stops and reaps the
previous owned runtime first. Queued requests can be cancelled. Application
shutdown closes the proxies and stops their owned children. An already listening
independent server is never adopted or stopped.
Passive hardware discovery neither starts a runtime nor extends its idle lease.
On macOS and Linux, private process groups include runner descendants, and
cleanup finishes before the leader is reaped or another runtime can start.

The llama.cpp guard verifies a regular GGUF file and estimates memory as one
and a half times its file size plus two GiB. The budget is at most 60 percent of
physical RAM, further limited to 80 percent of available RAM when the platform
reports it. Unknown physical RAM refuses startup. The macOS probe currently
reports total RAM only. This guard is an estimate, not proof that a model or its
KV cache fits; a vetted per-model peak-memory catalog remains future work.

The selected server build must support a single slot, a fixed context limit,
disabled context shifting, offline loading, and the configured model alias.
See the upstream [llama.cpp server reference](https://github.com/ggml-org/llama.cpp/blob/master/tools/server/README.md).
The process lifecycle tests use injected runners and loopback stubs, never a
real model on the shared development machine.

## Run vLLM beside ERP on a Linux GPU server

Use a Linux NVIDIA GPU host with the NVIDIA driver, NVIDIA Container Toolkit,
and Docker Compose GPU support already installed. vLLM requires a supported GPU;
the referenced release supports NVIDIA compute capability 7.0 or newer. Device
support and driver requirements depend on the selected image. Check the
[GPU installation reference](https://docs.vllm.ai/en/v0.12.0/getting_started/installation/gpu/)
for that image before installation.

VRAM must hold the weights, runtime workspaces, and KV cache for the configured
context. Model size alone is insufficient. Choose a model and context that fit
the installed GPU, then measure them on the approved GPU host. The supplied
profile permits one concurrent sequence, a context of 32768 tokens, and at most
85 percent of GPU memory. These settings are limits, not a performance or
minimum-VRAM claim.

Provision an offline model directory containing the weights, tokenizer, and
chat template. Review its license separately. The image does not download a
model. Run the profile only on the GPU server, never on the shared development
Mac:

```sh
VLLM_MODEL_DIR=/srv/obserp/models/chat \
  docker compose -f packaging/inference/compose.yaml --profile vllm up -d --build
```

Configure the ERP process on the same host:

```sh
AI_PROVIDER=vllm
AI_BASE_URL=http://127.0.0.1:8080
AI_MODEL=chat
```

The published model port binds to `127.0.0.1` only. Do not expose it through the
private ERP front door. The profile mounts weights read-only and sets offline
mode. It does not enable remote model code. See the upstream
[vLLM container deployment reference](https://docs.vllm.ai/en/v0.12.0/deployment/docker/).

Stop the explicitly created server when it is no longer needed:

```sh
docker compose -f packaging/inference/compose.yaml --profile vllm down
```

## Check failures and token metrics

`listInferenceModels` lists model IDs and `inferenceHealth` returns availability
without a prompt. Compatible model checks allow a bounded cold load. Inference
has a two-minute deadline, or one minute for one-shot drafts. Caller cancellation
covers the response body. Responses are limited to one million bytes. Empty,
truncated, malformed, or unfinished compatible streams are refused.

Compatible token streams remain inside the server. The assistant releases a
final answer only after its existing source, evidence, and numeric checks.
The provider publishes successful token counts and duration through the Node
`diagnostics_channel` channel `obserp.ai.inference`. Events contain provider,
model, prompt-token count, completion-token count, and duration in milliseconds.
They contain no prompt, answer, source text, or account identity. Counts are
omitted when the backend does not report valid usage. Assistant and agent turns
also pass normalized backend counters to the existing organization-scoped
runtime ledger. This slice does not export telemetry externally.

Compatible servers must have their weights installed by the operator, and vision support is a
backend/model capability. The adapter converts validated image attachments to
image content blocks, but does not claim that a text-only checkpoint can see
images. There is no automatic provider fallback.

## Run the stub checks

```sh
pnpm exec vitest run lib/ai/inference.test.ts lib/ai/client.test.ts lib/ai/assistant-chat.test.ts --maxWorkers=1
cd obserp
go test -race ./internal/bundle ./internal/policy -run 'Test(ModelProxy|ModelRuntime|ModelProcessGroup|LlamaCommand|InferenceChildEnv|ChildEnv|AllowedBundleCommand|CheckEnv|DetectRuntimes)' -count=1
```

The tests cover protocol conversion, a complete assistant document-tool round,
metadata and model checks, response bounds, cancellation, timeouts, token usage,
and redirects. They do not establish model quality or hardware performance.
