"""Resident mlx_lm.server pinned to trusted checkpoints, launched with a verified interpreter.

argv: site-packages, checkpoint dir, repo alias, port, optional JSON {alias: dir}

A vision checkpoint loads once through mlx-vlm and the text server reuses its language weights,
so chat, OCR and image chat share one copy of the model. Image requests are decoded by mlx-vlm
on mlx_lm's single generation thread, so they queue behind chat instead of loading a second copy.

A requested format is enforced token by token with llguidance, which ships with mlx-vlm: mlx_lm
itself ignores response_format and silently drops a tool call it cannot parse.
"""
from functools import wraps
import json
import logging
import os
import sys
import threading


# The native launcher can terminate obserpd without running Go shutdown hooks.
# Its stdin pipe has a single writer in obserpd; EOF also covers an abrupt exit.
def watch_daemon():
    sys.stdin.buffer.read()
    os._exit(0)


threading.Thread(target=watch_daemon, daemon=True).start()
site, checkpoint, alias, port = sys.argv[1:5]
checkpoints = json.loads(sys.argv[5]) if len(sys.argv) > 5 else {alias: checkpoint}
checkpoints["default_model"] = checkpoint
# mlx_lm names the checkpoint by its resolved path, which OpenAI clients then send back.
checkpoints[os.path.realpath(checkpoint)] = checkpoint
sys.path.append(site)
from mlx_lm import server


# The upstream server accepts model and adapter paths in requests. Pin its loader to the
# validated checkpoints, including on subsequent requests, and expose their repo aliases.
class PinnedModel(server.ModelProvider):
    def load(self, model_path, adapter_path=None, draft_model_path=None):
        if model_path not in checkpoints or adapter_path is not None or draft_model_path not in (None, "default_model"):
            raise ValueError("Only the configured local model is available")
        return super().load(checkpoints[model_path], None, None)


def handle_disconnect(fn):
    @wraps(fn)
    def run(self, *args, **kwargs):
        try:
            return fn(self, *args, **kwargs)
        except (BrokenPipeError, ConnectionResetError):
            logging.info("MLX client disconnected")
            return
    return run


# Upstream sends 200 and then scans the Hugging Face cache, so a Mac without one got an empty body,
# and it listed cached repos this server refuses. List exactly the names PinnedModel accepts.
@handle_disconnect
def handle_models(self):
    self._set_completion_headers(200)
    self.end_headers()
    models = [{"id": name, "object": "model", "created": self.created} for name in checkpoints]
    self.wfile.write(json.dumps({"object": "list", "data": models}).encode())
    self.wfile.flush()


vision = {}  # mlx-vlm model and processor of the loaded checkpoint when it reads images
load_text = server.load


def shared_weights(ours, theirs):
    """theirs' weights as a tree for ours, or None when the two layouts differ."""
    from mlx.utils import tree_flatten, tree_unflatten

    # mlx-lm 0.32.3 nests the text model at model.language_model; mlx-vlm keeps it at model.
    a = [(k, k.replace("language_model.", "", 1), v) for k, v in tree_flatten(ours.parameters())]
    b = dict(tree_flatten(theirs.parameters()))
    if sorted(n for _, n, _ in a) != sorted(b) or any((v.shape, v.dtype) != (b[n].shape, b[n].dtype) for _, n, v in a):
        return None
    return tree_unflatten([(k, b[n]) for k, n, _ in a])


def load_shared(path, **kwargs):
    if vision:
        # Upstream emptied MLX's buffer pool before this load; vision still held its model then.
        import gc
        import mlx.core as mx

        vision.clear()
        gc.collect()
        mx.clear_cache()
    try:
        with open(os.path.join(path, "config.json"), encoding="utf-8") as f:
            config = json.load(f)
        reads_images = bool(config.get("vision_config")) and not config.get("language_model_only")
    except (OSError, ValueError):
        reads_images = False
    if reads_images:
        try:
            from mlx_vlm import load as load_vlm

            model, processor = load_vlm(path, trust_remote_code=False)
        except Exception:  # a checkpoint mlx-vlm cannot load still serves text
            logging.exception("mlx-vlm cannot load %s: serving text only", path)
            reads_images = False
    if not reads_images:
        return load_text(path, **kwargs)
    loaded = load_text(path, **{**kwargs, "lazy": True})
    text, lang = getattr(loaded[0], "language_model", loaded[0]), getattr(model, "language_model", None)
    weights = shared_weights(text, lang) if lang is not None else None
    if weights is None:
        # Serve text only rather than hold a second copy of the weights.
        logging.warning("%s: mlx-lm and mlx-vlm weights differ: serving text only", path)
        del model, processor, loaded
        return load_text(path, **kwargs)
    text.update(weights)  # the lazy text weights are dropped before they are read
    vision.update(model=model, processor=processor)
    return loaded


def tool_grammar(tools):
    """Qwen's tool-call XML inside free text: a call names a declared tool and gives each of its
    parameters at most once, the required ones always."""
    rules, close = [], "\n</parameter>\n"
    for i, tool in enumerate(tools):
        function = tool["function"]
        schema = function.get("parameters") or {}
        props, required = schema.get("properties") or {}, set(schema.get("required") or ())
        names = list(props) + sorted(required - set(props))
        for j, name in enumerate(names):
            prop = props.get(name) or {}
            words = prop.get("enum")
            if words and all(isinstance(w, str) for w in words):
                rules.append(f"v{i}_{j}: " + " | ".join(json.dumps(w + close) for w in words))
            elif prop.get("type") in ("integer", "number", "boolean", "object", "array"):
                rules += [f"v{i}_{j}: j{i}_{j} {json.dumps(close)}", f"j{i}_{j}: %json {json.dumps(prop)}"]
            else:  # a string is written bare, not as JSON
                rules.append(f"v{i}_{j}[suffix={json.dumps(close)}]: /(.|\\n)*/")
            opening = json.dumps(f"<parameter={name}>\n")
            rules.append(f"p{i}_{j}: {opening} v{i}_{j}")
        need = sum(1 << j for j, name in enumerate(names) if name in required)
        if not names:
            order = ""
        elif len(names) <= 6:  # any order: one rule per set of parameters already written
            for used in range((1 << len(names)) - 1):
                left = " | ".join(f"p{i}_{j}" + (f" a{i}_{used | 1 << j}" if used | 1 << j != (1 << len(names)) - 1 else "")
                                  for j in range(len(names)) if not used >> j & 1)
                rules.append(f"a{i}_{used}: ({left}){'?' if used & need == need else ''}")
            order = f"a{i}_0"
        else:  # too many sets: declared order
            order = " ".join(f"p{i}_{j}" + ("" if need >> j & 1 else "?") for j in range(len(names)))
        opening = json.dumps(function["name"] + ">\n")
        rules.append(f"f{i}: {opening} {order}")
    # <tool_call> is a token of its own, which llguidance matches by name and never as text.
    # The quoted forms catch a model that types the marker out; mlx_lm parses that too.
    return "\n".join([
        "%llguidance {}",
        "start: call* TEXT",
        "TEXT: /(.|\\n)*/",
        'trigger[lazy]: TEXT "<tool_call>"',
        "open: trigger | TEXT <tool_call>",
        'close: "</tool_call>" | </tool_call>',
        'call: open "\\n<function=" function "</function>\\n" close',
        "function: " + " | ".join(f"f{i}" for i in range(len(tools))),
        *rules,
    ])


def request_grammar(body):
    """(llguidance grammar, whether it only shapes tool calls) for a chat request, or None."""
    wanted = (body.get("response_format") or {}).get("type")
    if wanted not in ("json_schema", "json_object") and not body.get("tools"):
        return None
    try:
        import llguidance
    except ImportError:
        logging.warning("llguidance is not installed: the reply format is not enforced")
        return None
    if wanted in ("json_schema", "json_object"):
        schema = (body["response_format"].get("json_schema") or {}).get("schema") or {"type": "object"}
        # The space is optional: forcing one made Qwen close a list early and drop the rest of it.
        grammar = llguidance.JsonCompiler(separators=(",", ":"), whitespace_pattern="[ ]?").compile(json.dumps(schema))
        if error := llguidance.LLMatcher.validate_grammar(grammar):
            raise ValueError(f"Unsupported response_format schema: {error}")  # HTTP 400, as vLLM answers
        return grammar, False
    # A tool schema llguidance cannot express keeps today's behaviour instead of losing the tools.
    try:
        grammar = llguidance.grammar_from("lark", tool_grammar(body["tools"]))
        error = llguidance.LLMatcher.validate_grammar(grammar)
    except Exception as e:
        error = str(e)
    if error:
        logging.warning("Tool calls are not constrained: %s", error)
        return None
    return grammar, True


def constraint(tokenizer, wanted, thinking):
    """The logits processor for request_grammar's result, or None."""
    if wanted is None:
        return None
    grammar, tools_only = wanted
    if tools_only and getattr(tokenizer.tool_parser, "__module__", "") != "mlx_lm.tool_parsers.qwen3_coder":
        return None  # another model's tool-call format
    from llguidance import hf
    from mlx_vlm.structured import LLGuidanceLogitsProcessor, ThinkingAwareLogitsProcessor

    base = tokenizer._tokenizer
    if not hasattr(base, "llg_tokenizer"):  # kept on the tokenizer, so a model switch frees it
        base.llg_tokenizer = hf.from_tokenizer(base)  # walks the vocabulary, about a second
    processor = LLGuidanceLogitsProcessor(grammar, base.llg_tokenizer)
    if thinking:
        processor = ThinkingAwareLogitsProcessor(processor, base, enable_thinking=True)

    # An error raised here would end mlx_lm's only generation thread.
    def apply(tokens, logits):
        nonlocal processor
        if processor is not None:
            try:
                return processor(tokens, logits)
            except Exception:
                logging.exception("Constrained decoding stopped")
                processor = None
        return logits

    return apply


chat_request = server.APIHandler.handle_chat_completions
tokenize = server.ResponseGenerator._tokenize
logits_processors = server._make_logits_processors


def handle_chat(self):
    request = chat_request(self)
    request.grammar = request_grammar(self.body)
    return request


def history_segment(self, tokenizer, request, args, out):
    # mlx_lm checkpoints only the system prompt and the whole prompt; this turn's user messages (graph
    # excerpts, retrieved data, the question) change every turn, so also checkpoint the thread before them.
    prompt, segments, types, state, vision = out
    messages = request.messages
    turn = len(messages)
    while turn > 0 and messages[turn - 1]["role"] == "user":
        turn -= 1
    if types[:2] != ["system", "user"] or turn < 2 or messages[turn - 1]["role"] == "system":
        return out
    options = {**self.model_provider.cli_args.chat_template_args, **(args.chat_template_kwargs or {})}
    try:
        head = tokenizer.apply_chat_template(messages[:turn] + [{"role": "user", "content": ""}],
                                             add_generation_prompt=False, tools=request.tools, tokenize=True, **options)
    except Exception:  # the checkpoint is an optimisation; never fail a chat upstream would serve
        return out
    cut = next((i for i, (a, b) in enumerate(zip(head, prompt)) if a != b), len(head))
    sys_end = len(segments[0])
    user_end = sys_end + len(segments[1])
    if not sys_end < cut < user_end:
        return out
    return prompt, [segments[0], prompt[sys_end:cut], prompt[cut:user_end], *segments[2:]], ["system", "user", "user", *types[2:]], state, vision


def tokenize_constrained(self, tokenizer, request, args):
    out = tokenize(self, tokenizer, request, args)
    args.constraint = constraint(tokenizer, getattr(request, "grammar", None), out[3] == "reasoning")
    return history_segment(self, tokenizer, request, args, out) if request.request_type == "chat" else out


def make_logits_processors(args):
    extra = getattr(args, "constraint", None)
    return logits_processors(args) + ([extra] if extra else [])


serve_text = server.ResponseGenerator._serve_single


def serve_single(self, request, stream):
    rqueue, req, args = request
    if req.request_type != "chat" or not any(server._image_parts(req.messages)):
        return serve_text(self, request, stream)
    try:
        if not vision:
            raise ValueError("This model cannot read images")
        from mlx_vlm import apply_chat_template, stream_generate
        from PIL import Image

        messages, images = [], []
        for message in req.messages:
            content = message.get("content")
            if isinstance(content, list):
                images += [Image.fromarray(server._decode_image(u)) for p in content if (u := server._image_url(p))]
                content = "".join(p.get("text", "") for p in content if p.get("type") == "text")
            messages.append({"role": message["role"], "content": content or ""})
        options = {**self.cli_args.chat_template_args, **(args.chat_template_kwargs or {})}
        prompt = apply_chat_template(vision["processor"], vision["model"].config, messages,
                                     num_images=len(images), enable_thinking=bool(options.get("enable_thinking")))
        tokenizer = self.model_provider.tokenizer
        if hasattr(self, "_make_state_machine"):
            _, text_sm = self._make_state_machine(self.model_provider.model_key, tokenizer, args.stop_words)
        else:  # shortcut: on mlx-lm 0.32.3 image turns ignore stop words; obserpd sends none, add a stop check if a caller does
            text_sm = server.TextStateMachine.from_tokenizer(tokenizer)
        ids = tokenizer.encode(prompt, add_special_tokens=False)
        state = "normal"
        if tokenizer.has_thinking and tokenizer.rfind_think_start(ids) > tokenizer.rfind_think_end(ids):
            state = "reasoning"
        ctx = server.GenerationContext(
            has_thinking=tokenizer.has_thinking, has_tool_calling=tokenizer.has_tool_calling,
            tool_parser=tokenizer.tool_parser, text_sm=text_sm,
            initial_state=tokenizer.response_initial_state or state, prompt=ids)
        extra = constraint(tokenizer, getattr(req, "grammar", None), ctx.initial_state == "reasoning")
        rqueue.put(ctx)
        for gen in stream_generate(vision["model"], vision["processor"], prompt, image=images,
                                   logits_processors=[extra] if extra else None,
                                   max_tokens=args.max_tokens, temperature=args.sampling.temperature,
                                   top_p=args.sampling.top_p,
                                   repetition_penalty=args.logits.repetition_penalty or None):
            # mlx_lm drops the text of a stop response; mlx-vlm flushes its last text there.
            if gen.text:
                rqueue.put(server.Response(gen.text, gen.token, 0.0, None, ()))
            if gen.finish_reason:
                rqueue.put(server.Response("", gen.token, 0.0, gen.finish_reason, ()))
            if gen.finish_reason or ctx._should_stop:
                break
        rqueue.put(None)
    except Exception as e:
        rqueue.put(e)


server.ModelProvider = PinnedModel
server.APIHandler.handle_models_request = handle_models
server.load = load_shared
server.ResponseGenerator._serve_single = serve_single
server.APIHandler.handle_chat_completions = handle_disconnect(handle_chat)
# Upstream writes and flushes the streaming response inside do_POST.
if hasattr(server.APIHandler, "do_POST"):
    server.APIHandler.do_POST = handle_disconnect(server.APIHandler.do_POST)
server.ResponseGenerator._tokenize = tokenize_constrained
server._make_logits_processors = make_logits_processors
server._inline_image_urls = lambda messages: None  # never fetch remote images; only data URLs decode
# Match the daemon's text seats and leave KV quantization off for continuous batching.
sys.argv = ["mlx_lm.server", "--model", checkpoint, "--host", "127.0.0.1", "--port", port,
            "--allowed-origins", "", "--chat-template-args", '{"enable_thinking":false}',
            "--prompt-concurrency", "4", "--decode-concurrency", "12",
            "--prompt-cache-size", "32", "--prompt-cache-bytes", "12GB"]
server.main()
