# Resident OCR worker for an OCR-parser checkpoint (OpenThai2.2-OCR-Markdown, Nemotron 3.5 Parse).
# argv: site-packages, model dir, parent pid. One JSON request per stdin line: {"image": base64};
# one JSON reply per line on the real stdout: {"text": raw tokens incl. box/class tags} or {"error": ...}.
import sys, json, threading, os, time, base64, io
def watch_parent(pid):
    while os.getppid() == pid:
        time.sleep(0.25)
    os._exit(0)
threading.Thread(target=watch_parent, args=(int(sys.argv[3]),), daemon=True).start()
sys.path.append(sys.argv[1])
reply = os.fdopen(os.dup(1), "w")
os.dup2(2, 1)  # library prints and progress bars must not corrupt the JSON channel
sys.stdout = sys.stderr
import mlx.core as mx
from PIL import Image
from mlx_vlm import load, stream_generate
model, processor = load(sys.argv[2], trust_remote_code=False)
tok = processor.tokenizer if hasattr(processor, "tokenizer") else processor
# The vendor's full-structure prompt (run_transformers_inference.py): boxes, classes, Markdown, text in pictures.
PROMPT = "</s><s><predict_bbox><predict_classes><output_markdown><predict_text_in_pic>"
for line in sys.stdin:
    try:
        req = json.loads(line)
        img = Image.open(io.BytesIO(base64.b64decode(req["image"]))).convert("RGB")
        ids, finish = [], None
        for r in stream_generate(model, processor, PROMPT, image=[img], max_tokens=4096,
                                 temperature=0.0, repetition_penalty=1.1):
            if r.token is not None:
                ids.append(r.token)
            finish = r.finish_reason or finish
        out = {"text": tok.decode(ids, skip_special_tokens=False), "finish": finish or ""}
    except Exception as e:  # one bad page must not take the worker down
        out = {"error": type(e).__name__ + ": " + str(e)[:300]}
    mx.clear_cache()
    reply.write(json.dumps(out) + "\n")
    reply.flush()
