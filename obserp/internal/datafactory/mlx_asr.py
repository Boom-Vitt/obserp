"""Offline MLX speech worker launched with a verified interpreter and checkpoint.

Length-prefixed binary PCM16 WAV in, one JSON line out. No clips or transcripts on disk.
"""

import json
import os
import sys
import threading
import time


def watch_parent(pid):
    while os.getppid() == pid:
        time.sleep(0.25)
    os._exit(0)


SR = 16000


def is_poopey(cfg):
    return (
        isinstance(cfg.get("chars"), list)
        and isinstance(cfg.get("cut"), dict)
        and all(key in cfg for key in ("df", "db", "dc"))
    )


def transcribe_poopey(audio, decode):
    # Keep each whole-clip pass below 30 s. Split at the quietest 20 ms frame.
    parts = []
    while len(audio) > 28 * SR:
        cut = min(range(22 * SR, 28 * SR, 320), key=lambda i: sum(x * x for x in audio[i : i + 320]))
        parts.append(decode(audio[:cut]).strip())
        audio = audio[cut:]
    parts.append(decode(audio).strip())
    return " ".join(part for part in parts if part)


# Paxa PoopeyASR by Paxa Labs, Copyright 2026 Paxa Labs (https://paxalabs.com).
# Adapted from the MLX port of paxalabs/paxa-poopeyasr-50m/infer.py, Apache-2.0
# (https://www.apache.org/licenses/LICENSE-2.0). Weights are separate, CC BY-SA 4.0.
# Embedded whole-clip inference only. Conversion code removed, config read once.
def load_poopey(path, cfg, mx, np):
    from mlx import nn

    NFFT, HOP, NMEL = 400, 160, 128

    def _mel_filters():
        def h2m(f):
            f = np.asarray(f, np.float64)
            m = 3.0 * f / 200.0
            lo = f >= 1000.0
            return np.where(lo, 15.0 + np.log(np.maximum(f, 1e-10) / 1000.0) / (np.log(6.4) / 27.0), m)

        def m2h(m):
            m = np.asarray(m, np.float64)
            f = 200.0 * m / 3.0
            lo = m >= 15.0
            return np.where(lo, 1000.0 * np.exp((np.log(6.4) / 27.0) * (m - 15.0)), f)

        fft = np.linspace(0, SR / 2, NFFT // 2 + 1)
        pts = m2h(np.linspace(h2m(0.0), h2m(8000.0), NMEL + 2))
        d = np.diff(pts)
        slopes = pts[None, :] - fft[:, None]
        down = -slopes[:, :-2] / d[:-1]
        up = slopes[:, 2:] / d[1:]
        fb = np.maximum(0, np.minimum(down, up)) * (2.0 / (pts[2 : NMEL + 2] - pts[:NMEL]))[None]
        return fb.astype(np.float32)

    _FB = _mel_filters()
    _WIN = (0.5 - 0.5 * np.cos(2 * np.pi * np.arange(NFFT) / NFFT)).astype(np.float32)

    def features(wav):
        """16 kHz mono float samples -> ([1, T, 128] float32, n valid frames)"""
        wav = np.asarray(wav, np.float32)
        n = len(wav) // HOP
        T = max(100, -(-n // 100) * 100)
        if len(wav) < T * HOP:
            wav = np.pad(wav, (0, T * HOP - len(wav)))
        p = np.pad(wav, (NFFT // 2, NFFT // 2), mode="reflect")
        fr = np.lib.stride_tricks.sliding_window_view(p, NFFT)[::HOP][:T] * _WIN
        x = np.log10(np.maximum((np.abs(np.fft.rfft(fr, axis=-1)) ** 2).astype(np.float32) @ _FB, 1e-10))
        valid = np.arange(T) < n
        if n:
            x = (np.maximum(x, x[valid].max() - 8.0) + 4.0) / 4.0
        x[~valid] = 0.0
        return x[None].astype(np.float32), n

    class Block(nn.Module):
        def __init__(self, d, heads):
            super().__init__()
            self.n1 = nn.LayerNorm(d)
            self.qkv = nn.Linear(d, 3 * d)
            self.o = nn.Linear(d, d)
            self.n2 = nn.LayerNorm(d)
            self.f1 = nn.Linear(d, 4 * d)
            self.f2 = nn.Linear(4 * d, d)
            self.h = heads

        def __call__(self, x, mask=None):
            B, T, D = x.shape
            y = self.n1(x)
            q, k, v = mx.split(
                self.qkv(y).reshape(B, T, 3 * self.h, D // self.h), 3, axis=2
            )  # [B,T,h,dh] each
            q, k, v = [t.transpose(0, 2, 1, 3) for t in (q, k, v)]
            a = mx.fast.scaled_dot_product_attention(q, k, v, scale=(D // self.h) ** -0.5, mask=mask)
            x = x + self.o(a.transpose(0, 2, 1, 3).reshape(B, T, D))
            return x + self.f2(nn.gelu(self.f1(self.n2(x))))

    class Cut(nn.Module):
        def __init__(self, df, hidden):
            super().__init__()
            hs = [hidden] if isinstance(hidden, int) else [int(h) for h in hidden]
            self.n = len(hs) + 1
            for i, (m, o) in enumerate(zip([2 * df] + hs, hs + [2])):
                setattr(self, f"l{i + 1}", nn.Linear(m, o))

        def __call__(self, p):
            for i in range(1, self.n):
                p = nn.gelu(getattr(self, f"l{i}")(p))
            return getattr(self, f"l{self.n}")(p)

    class Net(nn.Module):
        def __init__(self, c):
            super().__init__()
            self.c = c
            df, db, dc = c["df"], c["db"], c["dc"]
            self.c1 = nn.Conv2d(1, 32, 3, stride=2, padding=1)
            self.c2 = nn.Conv2d(32, 32, 3, stride=(1, 2), padding=1)
            self.proj = nn.Linear(32 * (((NMEL + 1) // 2 + 1) // 2), df)
            self.pos = nn.Conv1d(df, df, 31, padding=30, groups=16)
            self.fblocks = [Block(df, c["hf"]) for _ in range(c["lf"])]
            self.fnorm = nn.LayerNorm(df)
            self.cut = Cut(df, c["cut"]["hidden"])
            self.q = nn.Linear(df, c["nq"])
            self.to_b = nn.Linear(c["nq"] * df, db)
            self.dur = nn.Embedding(64, db)
            self.bpos = nn.Conv1d(db, db, 15, padding=7, groups=16)
            self.bblocks = [Block(db, c["hb"]) for _ in range(c["lb"])]
            self.bnorm = nn.LayerNorm(db)
            self.cproj = nn.Linear(db, dc)
            self.rep = mx.zeros((c["upmax"], dc))
            self.cblocks = [Block(dc, c["hc"]) for _ in range(c["lc"])]
            self.cnorm = nn.LayerNorm(dc)
            self.ch = nn.Linear(dc, c["nch"] + 1)

        def frames(self, x, n):
            olen = (n - 1) // 2 + 1
            h = nn.relu(self.c1(x[..., None]))
            T = h.shape[1]  # [1,T,64,32]
            valid = (mx.arange(T) < olen)[None, :, None, None]
            h = nn.relu(self.c2(h * valid.astype(h.dtype)))  # [1,T,32,32] (time, mel, ch)
            h = self.proj(h.transpose(0, 1, 3, 2).reshape(1, T, -1))
            h = h + nn.gelu(self.pos(h)[:, :T])
            mask = mx.where(mx.arange(T) < olen, 0.0, -1e9).astype(h.dtype)[None, None, None]
            for b in self.fblocks:
                h = b(h, mask)
            return self.fnorm(h)[:, :olen], olen

        def read(self, h, seg, k):
            c = self.c
            w = self.q(h[0]).astype(mx.float32)
            oh = (seg[:, None] == mx.arange(k)[None]).astype(mx.float32)  # [T,nq],[T,K]
            e = mx.where(oh[..., None] > 0, w[:, None, :], -1e30)
            a = mx.softmax(e, axis=0) * oh[..., None]
            ctx = mx.einsum("tkq,td->kqd", a, h[0].astype(mx.float32)).reshape(k, -1).astype(h.dtype)
            nfr = oh.sum(0).astype(mx.int32)
            z = self.to_b(ctx[None]) + self.dur(mx.minimum(nfr, 63))[None]
            z = z + nn.gelu(self.bpos(z))
            for b in self.bblocks:
                z = b(z)
            z = self.bnorm(z)[0]
            pl = mx.minimum(c["up"] + 2 * (nfr // 12), c["upmax"])
            u = self.cproj(z)[:, None, :] + self.rep[None].astype(z.dtype)  # [K,upmax,dc]
            keep = np.array(mx.arange(c["upmax"])[None] < pl[:, None])
            ks, us = np.nonzero(keep)
            p = u[mx.array(ks), mx.array(us)][None]
            for b in self.cblocks:
                p = b(p)
            return self.ch(self.cnorm(p))[0], ks

    class Model:
        def __init__(self, net, cfg):
            self.net, self.cfg, self.chars = net, cfg, cfg["chars"]

        def transcribe(self, wav):
            x, n = features(wav)
            if n < 2:
                return ""
            dt = self.net.c1.weight.dtype
            h, olen = self.net.frames(mx.array(x).astype(dt), n)
            hh = h[0]
            nxt = mx.concatenate([hh[1:], mx.zeros_like(hh[:1])])
            v = np.array(self.net.cut(mx.concatenate([hh, nxt], -1))[:, 0] > 0)
            ends = np.nonzero(v)[0]
            if not len(ends):
                ends = np.array([len(v) - 1])
            k = len(ends)
            seg = np.minimum(np.searchsorted(ends, np.arange(olen), side="left"), k - 1)
            logits, slots = self.net.read(h, mx.array(seg), k)
            toks = np.array(mx.argmax(logits.astype(mx.float32), -1))
            per = {}
            prev = 0
            for t, s in zip(toks.tolist(), slots.tolist()):
                if t != prev and t > 1:
                    per[s] = per.get(s, "") + self.chars[t]
                prev = t
            return "".join(per[s] for s in sorted(per))

    def quant_predicate(path, m):
        """linear layers that are quantized: not the syllable-boundary classifier or the 4-wide attention-pool scorer"""
        return (
            isinstance(m, nn.Linear)
            and m.weight.shape[-1] % 64 == 0
            and not path.startswith("cut")
            and path != "q"
        )

    net = Net(cfg)
    qc = cfg.get("quantization")
    if qc:
        nn.quantize(net, group_size=qc["group_size"], bits=qc["bits"], class_predicate=quant_predicate)
    net.load_weights(os.path.join(path, "model.safetensors"), strict=True)
    mx.eval(net.parameters())
    return Model(net, cfg)


def load_mlx_audio(path, cfg, mx):
    from mlx_audio.stt import load

    # A NeMo export with no model_type (OpenThai2.1 ASR Edge) is mlx-audio's parakeet; it reads the NeMo target.
    nemo = "model_type" not in cfg and str(cfg.get("target", "")).startswith("nemo.collections.asr.")
    model = load(path, **({"model_type": "parakeet"} if nemo else {}))
    kwargs = {}
    if ".whisper." in type(model).__module__:
        # Greedy only: temperature fallback turns quiet tails into invented Thai.
        kwargs.update(temperature=0.0, condition_on_previous_text=False)
    elif ".parakeet." in type(model).__module__:
        # generate() casts audio to bfloat16 by default; that drops the first word of some clips versus NeMo.
        kwargs["dtype"] = mx.float32
        # NeMo normalises the mel over the valid frames only, as these models were trained.
        model.preprocessor_config.normalize_valid_frames = True

    return lambda audio, language: model.generate(mx.array(audio), language=language, **kwargs).text.strip()


def main():
    threading.Thread(target=watch_parent, args=(int(sys.argv[3]),), daemon=True).start()
    reply = os.fdopen(os.dup(1), "w")
    os.dup2(2, 1)  # keep native library output off the protocol channel
    sys.stdout = sys.stderr

    with open(os.path.join(sys.argv[2], "config.json"), encoding="utf-8") as f:
        cfg = json.load(f)
    poopey = is_poopey(cfg)
    if sys.argv[4:] == ["pathumma"]:
        if (poopey or cfg.get("model_type") != "parakeet" or
                cfg.get("target") != "nemo.collections.asr.models.rnnt_bpe_models.EncDecRNNTBPEModel"):
            raise ValueError("Pathumma RNNT required")
    elif sys.argv[4:] != ["auto"] and (sys.argv[4:] != ["poopey"] or not poopey):
        raise ValueError("Paxa PoopeyASR required")

    sys.path.append(sys.argv[1])
    import mlx.core as mx
    import numpy as np

    if not mx.metal.is_available():
        raise RuntimeError("Metal unavailable")
    if poopey:
        model = load_poopey(sys.argv[2], cfg, mx, np)

        def decode(audio, language):
            return transcribe_poopey(audio, model.transcribe)
    else:
        decode = load_mlx_audio(sys.argv[2], cfg, mx)

    def transcribe(wav, language):
        audio = np.frombuffer(wav, dtype="<i2", offset=44).astype(np.float32) / 32768.0
        return decode(audio, language.decode("utf-8"))

    stream = sys.stdin.buffer
    while header := stream.read(5):
        if len(header) != 5:
            return
        size = int.from_bytes(header[:4], "big")
        if not 44 < size <= 44 + 60 * SR * 2 or not header[4]:
            return
        language = stream.read(header[4])
        wav = stream.read(size)
        if len(wav) != size:
            return
        try:
            result = {"text": transcribe(wav, language)}
        except Exception:  # noqa: BLE001 - never expose audio, transcript or library errors on the wire
            result = {"error": "transcription failed"}
        print(json.dumps(result), file=reply, flush=True)
        del wav, language, result


if __name__ == "__main__":
    main()
