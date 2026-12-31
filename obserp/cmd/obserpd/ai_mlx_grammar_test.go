package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/localai"
)

// mlxGrammarCheck runs the real mlx_server.py against a fake mlx_lm, takes the grammar it attaches to
// each request, and says whether that grammar lets a model write the whole reply. Each reply is tried
// with the tool-call markers as tokens of their own, as Qwen has them, and typed out byte by byte.
const mlxGrammarCheck = `
import json, os, sys, types
import llguidance

server = types.SimpleNamespace(
    ModelProvider=object, load=None, main=lambda: None, _make_logits_processors=lambda args: [],
    ResponseGenerator=type("G", (), {"_serve_single": None, "_tokenize": None}),
    APIHandler=type("H", (), {"handle_chat_completions": lambda self: types.SimpleNamespace()}))
sys.modules["mlx_lm"] = types.SimpleNamespace(server=server)


MARKERS = [b"<tool_call>", b"</tool_call>"]


class Bytes:
    eos_token_id, bos_token_id, special_token_ids = 256, None, [256, 257, 258]
    tokens = [bytes([i]) for i in range(256)] + [b"<eos>"] + MARKERS

    def __call__(self, text):
        return list(text)


def encode(text, markers):
    ids, i = [], 0
    while i < len(text):
        for n, marker in enumerate(MARKERS if markers else []):
            if text.startswith(marker, i):
                ids.append(257 + n)
                i += len(marker)
                break
        else:
            ids.append(text[i])
            i += 1
    return ids


tokenizer = llguidance.LLTokenizer(llguidance.TokenizerWrapper(Bytes()))
job = json.loads(sys.stdin.buffer.readline())
sys.argv = ["", "/none", "/none", "alias", "0"]
exec(compile(open(job["script"], encoding="utf-8").read(), "mlx_server.py", "exec"), {"__name__": "__main__"})
out = []
for case in job["cases"]:
    try:
        wanted = server.APIHandler.handle_chat_completions(types.SimpleNamespace(body=case["body"])).grammar
    except ValueError:
        out.append("refused")
        continue
    if wanted is None:
        out.append("unconstrained")
        continue
    verdicts = set()
    for markers in (True, False):
        matcher = llguidance.LLMatcher(tokenizer, wanted[0])
        ok = all(matcher.consume_token(t) for t in encode(case["reply"].encode(), markers)) and matcher.is_accepting()
        verdicts.add("allowed" if ok else "blocked")
    out.append("/".join(sorted(verdicts)))
print(json.dumps(out), flush=True)
os._exit(0)  # the script's stdin watcher blocks a normal exit
`

func TestMLXRefusesMalformedReplies(t *testing.T) {
	t.Parallel()
	python := os.Getenv("OBSERP_TEST_MLX_PYTHON")
	if python == "" {
		home, _ := os.UserHomeDir()
		python = filepath.Join(home, ".data-factory", "mlx-venv", "bin", "python")
	}
	if err := exec.Command(python, "-I", "-c", "import llguidance").Run(); err != nil {
		t.Skip("needs the managed MLX environment (llguidance)")
	}
	tools := openAIAgentToolDefinitions(slices.Sorted(maps.Keys(executiveAgentToolSpecs)))
	chat := map[string]any{"tools": tools}
	form := map[string]any{"response_format": map[string]any{"type": "json_schema",
		"json_schema": map[string]any{"schema": localai.OCRStructureSchema()}}}
	call := func(name string, params ...string) string {
		out := "<tool_call>\n<function=" + name + ">\n"
		for i := 0; i < len(params); i += 2 {
			out += "<parameter=" + params[i] + ">\n" + params[i+1] + "\n</parameter>\n"
		}
		return out + "</function>\n</tool_call>"
	}
	action := []string{"action_type", "flag_lot_recall", "payload", `{"lot_no": "L-1"}`, "rationale", "ล็อตหมดอายุ\n<ด่วน>"}
	fields := `{"branch": null, "currency": null, "date": null, "description": null, "documentNumber": "INV-9", "lineItems": [], ` +
		`"subtotal": null, "taxId": null, "total": "107.00", "vat": "7.00", "vendor": "ร้านตัวอย่าง", "wht": null}`
	cases := []struct {
		name, reply, want string
		body              map[string]any
	}{
		{"plain answer", "ยอดค้างชำระ 107 บาท", "allowed", chat},
		{"text then two calls", "ขอดูก่อน\n\n" + call("list_invoices", "status", "overdue", "limit", "5") + "\n" + call("get_finance_overview"), "allowed", chat},
		{"proposal", call("propose_erp_action", action...), "allowed", chat},
		{"parameters in another order", call("propose_erp_action", "rationale", "r", "payload", "{}", "action_type", "flag_lot_recall"), "allowed", chat},
		{"checker flag is not the model's (r3)", call("propose_erp_action", "rationale", "r", "flag_for_checker_review", "true", "payload", "{}", "action_type", "flag_lot_recall"), "blocked", chat},
		{"unknown tool", call("delete_ledger"), "blocked", chat},
		{"unknown parameter", call("list_invoices", "customer", "x"), "blocked", chat},
		{"value outside enum", call("list_invoices", "status", "late"), "blocked", chat},
		{"words for a number", call("list_invoices", "limit", "five"), "blocked", chat},
		{"repeated parameter", call("list_invoices", "limit", "5", "limit", "6"), "blocked", chat},
		{"missing required parameter", call("propose_erp_action", action[:4]...), "blocked", chat},
		{"broken JSON argument", call("propose_erp_action", "action_type", "flag_lot_recall", "payload", `{"lot_no": }`, "rationale", "r"), "blocked", chat},
		{"call never closed", "<tool_call>\n<function=get_finance_overview>\n", "blocked", chat},
		{"call without a function", "<tool_call>\n{\"name\": \"get_finance_overview\"}\n</tool_call>", "blocked", chat},

		{"form", fields, "allowed", form},
		// Blocking the model's other spacing made it close lists early and drop the rest.
		{"form without spaces", strings.NewReplacer(`": `, `":`, `, "`, `,"`).Replace(fields), "allowed", form},
		{"fenced form", "```json\n" + fields + "\n```", "blocked", form},
		{"form cut short", fields[:60], "blocked", form},
		{"form missing a field", `{"total": "107.00"}`, "blocked", form},
		{"not an object", `[1]`, "blocked", map[string]any{"response_format": map[string]any{"type": "json_object"}}},

		{"schema the engine cannot enforce", `{}`, "refused", map[string]any{"response_format": map[string]any{"type": "json_schema",
			"json_schema": map[string]any{"schema": map[string]any{"type": "object", "if": map[string]any{"required": []string{"a"}}, "then": map[string]any{"required": []string{"b"}}}}}}},
		{"no format asked", "anything", "unconstrained", map[string]any{}},
	}

	script, err := filepath.Abs(filepath.Join("..", "..", "internal", "datafactory", "mlx_server.py"))
	if err != nil {
		t.Fatal(err)
	}
	sent := make([]map[string]any, len(cases))
	for i, c := range cases {
		sent[i] = map[string]any{"body": c.body, "reply": c.reply}
	}
	job, err := json.Marshal(map[string]any{"script": script, "cases": sent})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(python, "-I", "-B", "-c", mlxGrammarCheck)
	writer, err := cmd.StdinPipe() // held open: the server script exits when its stdin closes
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err = writer.Write(append(job, '\n')); err != nil {
		t.Fatal(err)
	}
	if err = cmd.Wait(); err != nil {
		t.Fatalf("%v: %s", err, stderr.String())
	}
	var got []string
	if err = json.Unmarshal(stdout.Bytes(), &got); err != nil || len(got) != len(cases) {
		t.Fatalf("%v: %s %s", err, stdout.String(), stderr.String())
	}
	for i, c := range cases {
		if got[i] != c.want {
			t.Errorf("%s: %s, want %s\n%s", c.name, got[i], c.want, stderr.String())
		}
	}
}
