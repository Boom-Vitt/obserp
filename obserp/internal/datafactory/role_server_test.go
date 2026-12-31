package datafactory

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestOmniVoiceUsesProfileApprovalOutsideStore(t *testing.T) {
	tmp := makePrivateTestDir(t)
	s := NewStore(filepath.Join(tmp, "profile"))
	defer s.Close()
	model := filepath.Join(tmp, "models", "mlx-community--OmniVoice-bf16")
	makeInertModelDir(t, model, `{"model_type":"omnivoice"}`, "", "")
	if _, err := s.omniVoiceModel(); err == nil {
		t.Fatal("unapproved model")
	}
	trusted, err := s.TrustMLXModelDir(model)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.omniVoiceModel(); err != nil || got != trusted {
		t.Fatalf("external checkpoint not found: %v", err)
	}
	if err = s.UntrustMLXModelDir(model); err != nil {
		t.Fatal(err)
	}
	if _, err := s.omniVoiceModel(); err == nil {
		t.Fatal("revoked model")
	}
}

func TestMLXServerExitsWhenDaemonPipeCloses(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 unavailable")
	}
	dir := safeTempDir(t)
	pkg := filepath.Join(dir, "mlx_lm")
	if err = os.Mkdir(pkg, 0700); err != nil {
		t.Fatal(err)
	}
	const stub = "import time\nclass ModelProvider: pass\nclass ResponseGenerator:\n    def _serve_single(self, request, stream): pass\n    def _tokenize(self, tokenizer, request, args): pass\nclass APIHandler:\n    def handle_chat_completions(self): pass\ndef _make_logits_processors(args): pass\ndef load(path, **kwargs): pass\ndef main():\n    print('ready',flush=True)\n    time.sleep(60)\n"
	if err = os.WriteFile(filepath.Join(pkg, "server.py"), []byte(stub), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(python, "-I", "-S", "-c", mlxServerScript, dir, dir, "test/checkpoint", "12345")
	writer, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	line, err := bufio.NewReader(output).ReadString('\n')
	if err != nil || line != "ready\n" {
		t.Fatalf("startup: %q %v", line, err)
	}
	// A parent exit closes all its descriptors, including this end of stdin.
	if err = writer.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("orphaned model server after parent exit")
	}
}

// Upstream mlx_lm sends 200 for /v1/models and then scans the Hugging Face cache, so a Mac without
// one got an empty body. The pinned server lists exactly the names it loads, including the resolved
// checkpoint path that clients send back, and still refuses any other path.
func TestMLXServerListsExactlyItsCheckpoints(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 unavailable")
	}
	site := safeTempDir(t)
	if err = os.Mkdir(filepath.Join(site, "mlx_lm"), 0700); err != nil {
		t.Fatal(err)
	}
	const stub = `import io, json, os, sys
class ModelProvider:
    def load(self, model_path, adapter_path=None, draft_model_path=None):
        return model_path
class ResponseGenerator:
    def _serve_single(self, request, stream): pass
    def _tokenize(self, tokenizer, request, args): pass
class APIHandler:
    created = 1
    def _set_completion_headers(self, status_code=200):
        self.status = status_code
    def end_headers(self): pass
    def handle_chat_completions(self): pass
    def handle_models_request(self):  # upstream: 200 first, then the Hugging Face cache scan
        self._set_completion_headers(200)
        self.end_headers()
        os.listdir(os.path.expanduser("~/.cache/huggingface/hub"))
def _make_logits_processors(args): pass
def load(path, **kwargs): pass
def main():
    h = APIHandler()
    h.wfile = io.BytesIO()
    h.handle_models_request()
    listed = json.loads(h.wfile.getvalue())
    class Disconnected:
        def write(self, data): raise BrokenPipeError()
    h.wfile = Disconnected()
    h.handle_models_request()
    loads = []
    for name in [m["id"] for m in listed["data"]] + ["/elsewhere/mlx-community--Other-4bit"]:
        try:
            loads.append(ModelProvider().load(name))
        except ValueError as e:
            loads.append(str(e))
    print(json.dumps({"argv": sys.argv, "status": h.status, "listed": listed, "loads": loads}), flush=True)
    os._exit(0)  # the real server never returns; a normal exit races the stdin watcher thread
`
	if err = os.WriteFile(filepath.Join(site, "mlx_lm", "server.py"), []byte(stub), 0600); err != nil {
		t.Fatal(err)
	}
	checkpoint := safeTempDir(t)
	resolved, err := filepath.EvalSymlinks(checkpoint) // on macOS /var links to /private/var
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(python, "-I", "-S", "-B", "-c", mlxServerScript, site, checkpoint, "test/alias", "12345")
	cmd.Env = append(os.Environ(), "HOME="+safeTempDir(t)) // no Hugging Face cache
	// Held open: EOF on stdin would end the script before it reports.
	writer, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	type model struct{ ID, Object string }
	var got struct {
		Argv   []string
		Status int
		Listed struct {
			Object string
			Data   []model
		}
		Loads []string
	}
	if err = json.Unmarshal(out, &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	// Check the launch arguments received by mlx_lm, including the absence of --kv-bits.
	wantArgs := []string{"mlx_lm.server", "--model", checkpoint, "--host", "127.0.0.1", "--port", "12345",
		"--allowed-origins", "", "--chat-template-args", `{"enable_thinking":false}`, "--prompt-concurrency", "4",
		"--decode-concurrency", "12", "--prompt-cache-size", "32", "--prompt-cache-bytes", "12GB"}
	if !reflect.DeepEqual(got.Argv, wantArgs) {
		t.Errorf("server arguments: %q, want %q", got.Argv, wantArgs)
	}
	listed := []model{{"test/alias", "model"}, {"default_model", "model"}, {resolved, "model"}}
	if got.Status != 200 || got.Listed.Object != "list" || !reflect.DeepEqual(got.Listed.Data, listed) {
		t.Fatalf("/v1/models: %s", out)
	}
	loads := []string{checkpoint, checkpoint, checkpoint, "Only the configured local model is available"}
	if !reflect.DeepEqual(got.Loads, loads) {
		t.Fatalf("loads: %q", got.Loads)
	}
}

// The script runs against fake mlx_lm, mlx_vlm, mlx and PIL modules (testdata/mlx_server_stub),
// whose server.main() drives the patched hooks and reports what happened.
func TestMLXServerSharesVisionWeightsAndRoutesImages(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 unavailable")
	}
	stub, err := filepath.Abs(filepath.Join("testdata", "mlx_server_stub"))
	if err != nil {
		t.Fatal(err)
	}
	vision, text, unsupported, nested := safeTempDir(t), safeTempDir(t), safeTempDir(t), safeTempDir(t)
	for dir, marker := range map[string]string{unsupported: "unsupported", nested: "nested"} {
		if err = os.WriteFile(filepath.Join(dir, marker), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for dir, config := range map[string]string{vision: `{"vision_config":{"depth":1}}`, text: `{"model_type":"qwen3"}`, unsupported: `{"vision_config":{}}`, nested: `{"vision_config":{"depth":1}}`} {
		if err = os.WriteFile(filepath.Join(dir, "config.json"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(python, "-I", "-S", "-B", "-c", mlxServerScript, stub, vision, "test/vision", "12345")
	cmd.Env = append(os.Environ(), "STUB_TEXT_DIR="+text, "STUB_UNSUPPORTED_DIR="+unsupported, "STUB_NESTED_DIR="+nested)
	writer, err := cmd.StdinPipe() // held open: EOF would end the script before it reports
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var got struct {
		Shared        []any
		Text          []any
		Image         [][]any
		Generated     []map[string]any
		Remote        any
		TextOnly      []any   `json:"text_only"`
		TextOnlyImage [][]any `json:"text_only_image"`
		Unsupported   []any
		Nested        []any
		Cleared       int
		Segments      [][][]string
	}
	if err = json.Unmarshal(out, &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	// The text server keeps no weights of its own: it holds mlx-vlm's arrays, loaded once.
	if !reflect.DeepEqual(got.Shared, []any{"vlm", "vlm-head", true, []any{vision}}) {
		t.Fatalf("vision checkpoint weights not shared: %v", got.Shared)
	}
	if !reflect.DeepEqual(got.Text, []any{"text-path"}) {
		t.Fatalf("a text request must stay on mlx_lm: %v", got.Text)
	}
	// mlx-vlm flushes its last text with the stop; mlx_lm would drop text sent with a stop.
	want := [][]any{{"ctx", "normal", []any{7.0, 8.0, 9.0}}, {"LIME ", nil}, {"973.25", nil}, {"", "stop"}, nil}
	if !reflect.DeepEqual(got.Image, want) {
		t.Fatalf("image request: %v", got.Image)
	}
	g := got.Generated[0]
	if g["images"] == nil || len(g["images"].([]any)) != 1 || g["max_tokens"] != 99.0 || g["temperature"] != 0.0 || g["repetition_penalty"] != 1.05 ||
		g["prompt"] != "[{'role': 'system', 'content': 's'}, {'role': 'user', 'content': 'read'}]|images=1|thinking=False" {
		t.Fatalf("vision generation arguments: %v", g)
	}
	if got.Remote != nil {
		t.Fatalf("remote image URLs must not be fetched: %v", got.Remote)
	}
	// A text-only checkpoint loads normally and refuses images instead of loading mlx-vlm.
	if !reflect.DeepEqual(got.TextOnly, []any{"lm", false}) || len(got.TextOnlyImage) != 1 || got.TextOnlyImage[0][0] != "error" {
		t.Fatalf("text-only checkpoint: %v %v", got.TextOnly, got.TextOnlyImage)
	}
	// The thread before this turn's user messages (graph excerpts, the question) gets its own cache
	// checkpoint, so the next ask of the chat reuses it; first turns and system-less chats keep upstream's split.
	segments := [][][]string{
		{{"system", "user", "user", "assistant"}, {"|system:S|user:", "u1|assistant:a1|user:", "G|user:Q", "|a:"}},
		{{"system", "user", "assistant"}, {"|system:S|user:", "Q", "|a:"}},
		{{"user", "assistant"}, {"|user:u1|assistant:a1|user:Q", "|a:"}},
	}
	if !reflect.DeepEqual(got.Segments, segments) {
		t.Fatalf("prompt segments: %v", got.Segments)
	}
	// A vision checkpoint that mlx-vlm cannot load keeps serving chat.
	if !reflect.DeepEqual(got.Unsupported, []any{"lm", false}) {
		t.Fatalf("unsupported vision checkpoint: %v", got.Unsupported)
	}
	// mlx-lm 0.32.3 holds the 27B's text model at model.language_model; it still shares mlx-vlm's weights.
	if !reflect.DeepEqual(got.Nested, []any{"vlm", "vlm-head", true}) {
		t.Fatalf("nested text model: %v", got.Nested)
	}
	// Swapping away from a vision checkpoint frees MLX's pool, so chat and vision are never resident together.
	if got.Cleared != 1 {
		t.Fatalf("pool cleared %d times, want 1 (only the vision checkpoint was swapped out)", got.Cleared)
	}
}
