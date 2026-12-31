"""Fake mlx-vlm: a model whose language weights the text server must reuse."""
import os
from types import SimpleNamespace

from mlx_lm.server import Arr, Module

loads, generated = [], []


def load(path, trust_remote_code=False):
    loads.append(path)
    if os.path.exists(os.path.join(path, "unsupported")):
        raise RuntimeError("unsupported architecture")
    lang = Module({"model": {"w": Arr("vlm"), "rotary_emb": {}}, "lm_head": Arr("vlm-head")})
    return SimpleNamespace(language_model=lang, config="cfg"), "processor"


def apply_chat_template(processor, config, messages, num_images=0, enable_thinking=None):
    return f"{messages}|images={num_images}|thinking={enable_thinking}"


def stream_generate(model, processor, prompt, image=None, **kwargs):
    generated.append({"prompt": prompt, "images": image, **kwargs})
    yield SimpleNamespace(text="LIME ", token=1, finish_reason=None)
    yield SimpleNamespace(text="973.25", token=2, finish_reason="stop")
