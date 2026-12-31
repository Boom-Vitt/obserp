package nav

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

func TestScript(t *testing.T) {
	got, err := Script("http://127.0.0.1:3100")
	if err != nil {
		t.Fatal(err)
	}
	want := `window.location.replace("http://127.0.0.1:3100")`
	if got != want {
		t.Fatalf("got %s", got)
	}
	if _, err := Script("https://example.com"); err == nil {
		t.Fatal("non-loopback target must be refused")
	}
	got, err = Script(`http://127.0.0.1:3100/x"y`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `\"`) || strings.Contains(got, `");alert`) {
		t.Fatalf("quote was not kept inside the script string: %s", got)
	}
}

func TestBootFailureStaysOnTheSplash(t *testing.T) {
	got, err := BootFailure("127.0.0.1:3100 is already in use\n<script>")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "location.replace") || strings.Contains(got, "<script>") {
		t.Fatalf("script = %s", got)
	}
	if !strings.Contains(got, "boot-status") || !strings.Contains(got, "เปิด ERP ไม่สำเร็จ") || !strings.Contains(got, "already in use") || !strings.Contains(got, "ลองใหม่") {
		t.Fatalf("script = %s", got)
	}
}

func TestBootFailureTreatsUntrustedMessageAsText(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is required to execute the webview script")
	}
	for _, message := range []string{`";globalThis.injected=true;//`, "'\\\n</script><script>injected=true</script>\u2028\u2029"} {
		script, err := BootFailure(message)
		if err != nil {
			t.Fatal(err)
		}
		for _, unsafe := range []string{"</script>", "<script>", "\u2028", "\u2029"} {
			if strings.Contains(script, unsafe) {
				t.Fatalf("unsafe literal in script: %q", unsafe)
			}
		}
		input, err := json.Marshal(map[string]string{"script": script, "want": "เปิด ERP ไม่สำเร็จ " + message + " ลองใหม่โดยปิดแล้วเปิดแอปอีกครั้ง"})
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(node, "-e", `
const {script, want} = JSON.parse(require('node:fs').readFileSync(0, 'utf8'));
const vm = require('node:vm');
const assert = require('node:assert/strict');
for (const hook of [true, false]) {
  const element = {textContent: ''};
  const seen = [];
  const context = {window: {}, document: {getElementById(id) { assert.equal(id, 'boot-status'); return element; }}};
  if (hook) context.window.bbnBootFailed = value => seen.push(value);
  vm.runInNewContext(script, context);
  assert.equal(context.injected, undefined);
  assert.deepEqual(hook ? seen : [element.textContent], [want]);
}`)
		cmd.Stdin = strings.NewReader(string(input))
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("boot failure script changed message or executed input: %v\n%s", err, output)
		}
	}
}
