#!/usr/bin/env python3
"""Convert NECTEC Pathumma FastConformer-RNNT (.nemo) into an MLX checkpoint.

Run with the trusted Data Factory venv (numpy, yaml, mlx, mlx-audio; no torch):

    ~/.data-factory/mlx-venv/bin/python scripts/local/pathumma_nemo_to_mlx.py \
        pathumma.nemo ~/.data-factory/mlx-models/nectec--Pathumma-stt-th-fastconformer-rnnt-large
    obserp-cli data-factory trust-model <that directory>

The .nemo is only read in memory (never extracted). Its weights are a torch zip
pickle, so it is read with an allow-list unpickler that accepts nothing but
tensors and OrderedDict; any other global aborts the conversion.
Model: nectec/Pathumma-stt-th-fastconformer-rnnt-large, CC-BY-4.0.
"""
import collections
import io
import json
import os
import pickle
import sys
import tarfile
import zipfile

import mlx.core as mx
import numpy as np
import yaml
from mlx.utils import tree_flatten
from mlx_audio.stt.models.parakeet import Model

_DTYPES = {"FloatStorage": np.float32, "HalfStorage": np.float16}


class _Storage:
    def __init__(self, dtype, key):
        self.dtype, self.key = dtype, key


class _Tensor:
    def __init__(self, storage, offset, size):
        self.storage, self.offset, self.size = storage, offset, tuple(size)


class _Unpickler(pickle.Unpickler):
    def find_class(self, module, name):
        if (module, name) == ("collections", "OrderedDict"):
            return collections.OrderedDict
        if (module, name) == ("torch._utils", "_rebuild_tensor_v2"):
            return lambda storage, offset, size, *_: _Tensor(storage, offset, size)
        if module == "torch" and name.endswith("Storage"):
            return name
        raise pickle.UnpicklingError(f"blocked {module}.{name}")

    def persistent_load(self, pid):
        kind, storage_type, key = pid[0], pid[1], pid[2]
        if kind != "storage":
            raise pickle.UnpicklingError(f"blocked persistent id {kind}")
        # Integer storages (num_batches_tracked) are skipped later, so any type name is fine here.
        return _Storage(_DTYPES.get(storage_type), key)


def read_nemo(path):
    with tarfile.open(path) as tar:
        names = {os.path.basename(m.name): m for m in tar.getmembers() if m.isfile()}
        config = yaml.safe_load(tar.extractfile(names["model_config.yaml"]).read())
        ckpt = zipfile.ZipFile(io.BytesIO(tar.extractfile(names["model_weights.ckpt"]).read()))
    pkl = next(n for n in ckpt.namelist() if n.endswith("data.pkl"))
    root = pkl[: -len("data.pkl")]
    tensors = {}
    for name, t in _Unpickler(ckpt.open(pkl)).load().items():
        if t.storage.dtype is None or name.startswith("preprocessor."):
            continue  # int counters and the torch mel filterbank; mlx-audio builds its own
        raw = np.frombuffer(ckpt.read(f"{root}data/{t.storage.key}"), dtype=t.storage.dtype)
        count = int(np.prod(t.size)) if t.size else 1
        tensors[name] = raw[t.offset : t.offset + count].reshape(t.size)
    return config, tensors


def to_mlx_names(tensors):
    out = {}
    for name, w in tensors.items():
        if name.endswith(("weight_ih_l0", "weight_hh_l0")):
            out[name.replace("weight_ih_l0", "0.Wx").replace("weight_hh_l0", "0.Wh")] = w
        elif name.endswith("bias_ih_l0"):
            out[name.replace("bias_ih_l0", "0.bias")] = w + tensors[name.replace("_ih_", "_hh_")]
        elif name.endswith("bias_hh_l0"):
            continue
        elif name.endswith(".weight") and w.ndim == 4:  # Conv2d: OIHW -> OHWI
            out[name] = w.transpose(0, 2, 3, 1)
        elif name.endswith(".weight") and w.ndim == 3:  # Conv1d: OIK -> OKI
            out[name] = w.transpose(0, 2, 1)
        else:
            out[name] = w
    return out


def main(src, dst):
    config, tensors = read_nemo(src)
    keys = ("model_defaults", "preprocessor", "encoder", "decoder", "joint", "decoding")
    mlx_config = {k: config[k] for k in keys}
    mlx_config["target"] = config["target"]
    mlx_config["model_type"] = "parakeet"  # the directory name carries no family hint for mlx-audio's loader
    # NeMo normalises the mel over len//hop frames and zeroes the rest; mlx-audio's default uses every STFT frame
    mlx_config["preprocessor"] = {**mlx_config["preprocessor"], "normalize_valid_frames": True}
    weights = to_mlx_names(tensors)

    # Strict check against the real model: same names and shapes, nothing left over.
    expected = {k: tuple(v.shape) for k, v in tree_flatten(Model.from_config(mlx_config).parameters())}
    got = {k: tuple(v.shape) for k, v in weights.items()}
    if expected != got:
        missing, extra = sorted(set(expected) - set(got)), sorted(set(got) - set(expected))
        bad = [k for k in expected.keys() & got.keys() if expected[k] != got[k]]
        sys.exit(f"mismatch: missing={missing[:5]} extra={extra[:5]} shape={bad[:5]}")

    os.makedirs(dst, mode=0o700, exist_ok=True)
    mx.save_safetensors(os.path.join(dst, "model.safetensors"), {k: mx.array(v) for k, v in weights.items()})
    with open(os.path.join(dst, "config.json"), "w") as f:
        json.dump(mlx_config, f, ensure_ascii=False)
    for name in ("model.safetensors", "config.json"):
        os.chmod(os.path.join(dst, name), 0o600)
    print(f"wrote {len(weights)} tensors to {dst}")


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    main(sys.argv[1], sys.argv[2])
