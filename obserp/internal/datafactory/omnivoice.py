"""Local framed WAV worker. The parent closes it after 90 seconds idle."""
import io
import json
import os
from pathlib import Path
import struct
import sys
import wave

# Keep model/library progress away from the binary protocol.
out = os.fdopen(os.dup(1), "wb")
os.dup2(2, 1)
sys.path.append(sys.argv[1])
import mlx.core as mx
import numpy as np
from mlx_audio.tts.utils import load_model

model = load_model(Path(sys.argv[2]))
for line in sys.stdin.buffer:
    try:
        req = json.loads(line)
        audio = io.BytesIO()
        with wave.open(audio, "wb") as wav:
            wav.setnchannels(1)
            wav.setsampwidth(2)
            wav.setframerate(model.sample_rate)
            for result in model.generate(text=req["text"], language=req["lang"],
                                         instruct=req["voice"] or "None"):
                samples = np.asarray(result.audio, dtype=np.float32).reshape(-1)
                wav.writeframes((np.clip(samples, -1, 1) * 32767).astype("<i2").tobytes())
                del result, samples
        out.write(struct.pack(">I", audio.tell()))
        out.write(audio.getbuffer())
        out.flush()
        del audio, req
    finally:
        mx.clear_cache()
