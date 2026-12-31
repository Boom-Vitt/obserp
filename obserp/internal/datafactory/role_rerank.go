package datafactory

import (
	"context"
	"errors"
	"time"
)

// Qwen3-Reranker scores a (query, document) pair as P("yes") from the last-token logits of
// its yes/no judgement prompt. One JSON request {"q","docs"} per line, one score list back.
const mlxRerankScript = `import sys, json, threading, os, time
def watch_parent(pid):
    while os.getppid() == pid:
        time.sleep(0.25)
    os._exit(0)
threading.Thread(target=watch_parent, args=(int(sys.argv[3]),), daemon=True).start()
sys.path.append(sys.argv[1])
import mlx.core as mx
from mlx_lm import load
model, tok = load(sys.argv[2], lazy=True, trust_remote_code=False)
pre = "<|im_start|>system\nJudge whether the Document meets the requirements based on the Query and the Instruct provided. Note that the answer can only be \"yes\" or \"no\".<|im_end|>\n<|im_start|>user\n"
suf = "<|im_end|>\n<|im_start|>assistant\n<think>\n\n</think>\n\n"
task = "Given a question about an organisation's knowledge base, judge whether the passage answers it"
yes, no = tok.convert_tokens_to_ids("yes"), tok.convert_tokens_to_ids("no")
pre_ids, suf_ids = tok.encode(pre), tok.encode(suf)
for line in sys.stdin:
    req = json.loads(line)
    out = []
    for doc in req["docs"]:
        body = tok.encode("<Instruct>: " + task + "\n<Query>: " + req["q"] + "\n<Document>: " + doc)[:2048]
        # Project only the last position: full-vocabulary logits for every token of 20 passages
        # filled the MLX buffer cache with ~30 GB and starved the chat model's load.
        h = model.model(mx.array([pre_ids + body + suf_ids]))[:, -1:]
        logits = (model.lm_head(h) if hasattr(model, "lm_head") else model.model.embed_tokens.as_linear(h))[0, -1]
        pair = mx.softmax(mx.stack([logits[no], logits[yes]]).astype(mx.float32))
        out.append(pair[1].item())
    mx.clear_cache()
    print(json.dumps(out), flush=True)
`

// RerankMLX scores each doc against query with a trusted MLX reranker, higher is more
// relevant. It keeps its own resident worker beside the embedder.
func (s *Store) RerankMLX(ctx context.Context, modelDir, query string, docs []string) ([]float64, error) {
	if len(docs) == 0 {
		return nil, errors.New("no documents to rerank")
	}
	s.rerankMu.Lock()
	defer s.rerankMu.Unlock()
	defer func() { s.rerankLast = time.Now() }()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var scores []float64
	req := struct {
		Q    string   `json:"q"`
		Docs []string `json:"docs"`
	}{query, docs}
	if err := s.callMLXWorker(ctx, &s.rerankWorker, mlxRerankScript, modelDir, req, &scores); err != nil {
		return nil, err
	}
	if len(scores) != len(docs) {
		stopWorker(&s.rerankWorker)
		return nil, errors.New("mlx rerank returned an unexpected result")
	}
	return scores, nil
}
