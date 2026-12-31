"""Fake mlx_lm.server. main() drives the patched hooks and prints what happened as JSON."""
import json
import os
import queue
import sys
from dataclasses import dataclass
from types import SimpleNamespace


class Arr:
    shape, dtype = (2,), "q4"

    def __init__(self, name):
        self.name = name


class Module:
    def __init__(self, params):
        self.params = params

    def parameters(self):
        return self.params

    def update(self, tree):
        self.params = tree


@dataclass
class GenerationContext:
    has_thinking: bool
    has_tool_calling: bool
    tool_parser: object
    text_sm: object
    initial_state: str
    prompt: list
    _should_stop: bool = False


@dataclass
class Response:
    text: str
    token: int
    logprob: float
    finish_reason: object
    top_tokens: tuple


class ModelProvider:
    pass


def load(path, **kwargs):
    lazy = kwargs.get("lazy", False)
    if os.path.exists(os.path.join(path, "nested")):  # mlx-lm 0.32.3's qwen3_5 layout
        nested = Module({"model": {"language_model": {"w": Arr("lm")}}, "lm_head": Arr("lm-head")})
        nested.lazy = lazy
        return nested, "tokenizer", {}
    text = Module({"model": {"w": Arr("lm")}, "lm_head": Arr("lm-head")})
    return SimpleNamespace(language_model=text, lazy=lazy), "tokenizer", {}


class ResponseGenerator:
    def _serve_single(self, request, stream):
        request[0].put("text-path")

    def _tokenize(self, tokenizer, request, args):
        if not isinstance(tokenizer, ChatTokenizer):
            return [], [], [], "normal", None
        # Upstream's segments: system (through the first user header), the rest, a 3-token tail.
        prompt = tokenizer.apply_chat_template(request.messages, add_generation_prompt=True)
        segments, types = [], []
        if request.messages[0]["role"] == "system":
            head = tokenizer.apply_chat_template(request.messages[:1] + [{"role": "user", "content": ""}])
            sys_end = next((i for i, (a, b) in enumerate(zip(head, prompt)) if a != b), len(head))
            segments, types = [prompt[:sys_end]], ["system"]
        else:
            sys_end = 0
        segments += [prompt[sys_end:-3], prompt[-3:]]
        return prompt, segments, types + ["user", "assistant"], "normal", None


class ChatTokenizer:
    """One token per character of "|role:content" turns."""

    def apply_chat_template(self, messages, add_generation_prompt=False, tools=None, tokenize=True, **kwargs):
        text = "".join("|%s:%s" % (m["role"], m["content"]) for m in messages) + ("|a:" if add_generation_prompt else "")
        return [ord(c) for c in text]


class APIHandler:
    def handle_chat_completions(self):
        return SimpleNamespace()


def _make_logits_processors(args):
    return []


def _image_url(part):
    return part.get("image_url", {}).get("url") if part.get("type") == "image_url" else None


def _image_parts(messages):
    for m in messages:
        if isinstance(m.get("content"), list):
            yield from (p for p in m["content"] if _image_url(p))


def _decode_image(url):
    if not url.startswith("data:"):
        raise ValueError("Images must be data URLs")
    return url


def _inline_image_urls(messages):
    raise AssertionError("remote image fetch")


class Tokenizer:
    has_thinking, has_tool_calling, tool_parser, response_initial_state = True, False, None, None

    def encode(self, text, add_special_tokens=True):
        return [7, 8, 9]

    def rfind_think_start(self, ids):
        return -1

    def rfind_think_end(self, ids):
        return -1


def run(gen, kind, messages):
    q = queue.Queue()
    req = SimpleNamespace(request_type=kind, messages=messages)
    args = SimpleNamespace(max_tokens=99, stop_words=[], chat_template_kwargs={"enable_thinking": False},
                           sampling=SimpleNamespace(temperature=0, top_p=1.0),
                           logits=SimpleNamespace(repetition_penalty=1.05))
    ResponseGenerator._serve_single(gen, (q, req, args), None)
    out = []
    while not q.empty():
        item = q.get()
        if isinstance(item, Response):
            out.append([item.text, item.finish_reason])
        elif isinstance(item, GenerationContext):
            out.append(["ctx", item.initial_state, item.prompt])
        elif isinstance(item, Exception):
            out.append(["error", str(item)])
        else:
            out.append(item)
    return out


def main():
    import mlx_vlm

    result = {}
    model, _, _ = load(sys.argv[2], return_config=True)
    tree = model.language_model.parameters()
    result["shared"] = [tree["model"]["w"].name, tree["lm_head"].name, model.lazy, list(mlx_vlm.loads)]
    gen = SimpleNamespace(cli_args=SimpleNamespace(chat_template_args={"enable_thinking": True}),
                          model_provider=SimpleNamespace(tokenizer=Tokenizer(), model_key="k", cli_args=SimpleNamespace(chat_template_args={})),
                          _make_state_machine=lambda key, tok, words: (None, "sm"))
    image = {"type": "image_url", "image_url": {"url": "data:image/png;base64,AA=="}}
    result["text"] = run(gen, "chat", [{"role": "user", "content": "hi"}])
    result["image"] = run(gen, "chat", [{"role": "system", "content": "s"},
                                        {"role": "user", "content": [{"type": "text", "text": "read"}, image]}])
    result["generated"] = mlx_vlm.generated
    result["remote"] = _inline_image_urls([{"role": "user", "content": [{"type": "image_url", "image_url": {"url": "http://x"}}]}])
    model, _, _ = load(os.environ["STUB_TEXT_DIR"], return_config=True)
    result["text_only"] = [model.language_model.parameters()["model"]["w"].name, model.lazy]
    result["text_only_image"] = run(gen, "chat", [{"role": "user", "content": [image]}])
    model, _, _ = load(os.environ["STUB_UNSUPPORTED_DIR"], return_config=True)
    result["unsupported"] = [model.language_model.parameters()["model"]["w"].name, model.lazy]
    model, _, _ = load(os.environ["STUB_NESTED_DIR"], return_config=True)
    tree = model.parameters()
    result["nested"] = [tree["model"]["language_model"]["w"].name, tree["lm_head"].name, model.lazy]
    import mlx.core

    result["cleared"] = len(mlx.core.cleared)  # once per swap away from a vision checkpoint
    result["segments"] = []
    for messages in ([{"role": "system", "content": "S"}, {"role": "user", "content": "u1"}, {"role": "assistant", "content": "a1"},
                      {"role": "user", "content": "G"}, {"role": "user", "content": "Q"}],
                     [{"role": "system", "content": "S"}, {"role": "user", "content": "Q"}],
                     [{"role": "user", "content": "u1"}, {"role": "assistant", "content": "a1"}, {"role": "user", "content": "Q"}]):
        req = SimpleNamespace(request_type="chat", messages=messages, tools=None)
        _, segments, types, _, _ = ResponseGenerator._tokenize(gen, ChatTokenizer(), req, SimpleNamespace(chat_template_kwargs=None))
        result["segments"].append([types, ["".join(map(chr, s)) for s in segments]])
    print(json.dumps(result), flush=True)
    os._exit(0)  # the script's stdin watcher thread blocks a normal interpreter exit
