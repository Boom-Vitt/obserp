package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// Probe: which chat turns end with no text, and what happened in them (scratch, not committed).
func TestEmptyReplyProbeLiveMLX(t *testing.T) {
	if runtime.GOOS != "darwin" || os.Getenv("OBSERP_EMPTY_PROBE") != "1" {
		t.Skip("probe")
	}
	if os.Getenv("OBSERP_TEST_DIRECT_ONLY") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestEmptyReplyProbeLiveMLX$", "-test.v", "-test.timeout=40m")
		cmd.Env = append(os.Environ(), "OBSERP_TEST_DIRECT_ONLY=1")
		out, err := cmd.CombinedOutput()
		t.Logf("%s", out)
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	bundle.ApplyHostInferencePolicy()
	rolePlanFor = func(ctx context.Context, store *datafactory.Store) []datafactory.LocalRoleBackend {
		return store.InstalledRolePlan(ctx, toAdvisorHardware(bundle.DetectHardware(ctx)))
	}
	env := testEnv()
	env.AIProvider, env.AIBaseURL, env.MLXHost = "", "", ""
	if env.FixtureDataFactoryHome == "" {
		home, _ := os.UserHomeDir()
		env.FixtureDataFactoryHome = filepath.Join(home, ".data-factory")
	}
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	t.Cleanup(rt.stopManagedAIRuntime)
	client := &http.Client{Timeout: 5 * time.Minute}
	owner := loginFixtureDaemon(t, ts, client)
	staff, _ := addFrontierTestUser(t, rt, fixtureOrgID, fixtureOrgName, "staff-probe@clinic.local", "Staff-Probe-2026!", erpwire.Member)
	asks := []string{
		"ตอนนี้บริษัทมีเงินสดเท่าไร",
		"รายได้เดือนนี้เท่าไร",
		"ลูกหนี้ค้างชำระรวมเท่าไร",
		"เจ้าหนี้ที่ต้องจ่ายเดือนนี้มีเท่าไร",
		"สรุปสถานะการเงินของบริษัทให้หน่อย",
		"ใบแจ้งหนี้ที่ยังไม่ได้รับเงินมีกี่ใบ",
		"กำไรเดือนที่แล้วเท่าไร",
		"ค่าใช้จ่ายรวมเดือนนี้เท่าไร",
	}
	for _, who := range []struct {
		name   string
		cookie *http.Cookie
	}{{"staff", staff}, {"owner", owner}} {
		for _, q := range asks {
			res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{"scope": "erp", "message": q}, who.cookie)
			var calls []string
			var tokens, thinking strings.Builder
			var errs []string
			done := false
			sc := bufio.NewScanner(res.Body)
			sc.Buffer(make([]byte, 1<<20), 4<<20)
			for sc.Scan() {
				var ev map[string]any
				if json.Unmarshal(sc.Bytes(), &ev) != nil {
					continue
				}
				switch ev["type"] {
				case "tool_call":
					n, _ := ev["name"].(string)
					calls = append(calls, n)
				case "tool_result":
					if s, _ := ev["summary"].(string); s != "" {
						calls = append(calls, "→"+s)
					}
				case "token":
					d, _ := ev["delta"].(string)
					tokens.WriteString(d)
				case "thinking":
					d, _ := ev["delta"].(string)
					thinking.WriteString(d)
				case "error":
					b, _ := json.Marshal(ev)
					errs = append(errs, string(b))
				case "done":
					done = true
				}
			}
			_ = res.Body.Close()
			reply := strings.TrimSpace(tokens.String())
			flag := "OK"
			if reply == "" {
				flag = "EMPTY"
			}
			t.Logf("PROBE %s %s %q status=%d done=%v calls=%v think=%d reply=%d %q errs=%v", flag, who.name, q, res.StatusCode, done, calls, len([]rune(thinking.String())), len([]rune(reply)), firstRunes(reply, 120), errs)
		}
	}
}

func firstRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}
