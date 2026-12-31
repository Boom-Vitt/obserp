package main

import (
	"encoding/json"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestVoiceTranscribeModeReturnsTranscriptOnly(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("voice transcription runs on the Mac host only")
	}
	transcript, _ := stubVoiceHelpers(t)
	_, ts, cookie, calls := startVoiceDaemon(t)

	postMode := func(query, contentType string, wantStatus int) (int, string) {
		t.Helper()
		url := ts.URL + "/api/v2/ai/voice/transcribe"
		if query != "" {
			url += "?" + query
		}
		req, err := http.NewRequest(http.MethodPost, url, strings.NewReader("clip"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", ts.URL)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Content-Type", contentType)
		req.AddCookie(cookie)
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body := string(readAllClose(t, res))
		if res.StatusCode != wantStatus {
			t.Fatalf("POST %s = %d %s, want %d", url, res.StatusCode, body, wantStatus)
		}
		return res.StatusCode, body
	}

	// Both a KB-style question and an ERP-style command stay transcript-only in mode=transcribe.
	for _, sample := range []struct {
		name string
		text string
	}{
		{"kb_like_question", "ลาพักร้อนได้กี่วันต่อปี"},
		{"erp_like_command", "ช่วยแสดงใบสั่งซื้อสามรายการล่าสุด"},
		{"general_sop_note", "ขั้นตอนการเบิกค่าเดินทางให้แนบใบเสร็จภายใน 7 วัน"},
	} {
		t.Run(sample.name, func(t *testing.T) {
			_ = os.WriteFile(transcript, []byte(sample.text+"\n"), 0o644)
			_, body := postMode("mode=transcribe", "audio/mp4", http.StatusOK)
			var out map[string]any
			if err := json.Unmarshal([]byte(body), &out); err != nil {
				t.Fatalf("unmarshal: %v (%s)", err, body)
			}
			if out["transcript"] != sample.text {
				t.Fatalf("transcript = %v, want %q", out["transcript"], sample.text)
			}
			if out["language"] != "th" {
				t.Fatalf("language = %v, want th", out["language"])
			}
			dur, ok := out["duration_ms"].(float64)
			if !ok || dur <= 0 {
				t.Fatalf("duration_ms = %v, want > 0", out["duration_ms"])
			}
			if out["route"] != "transcribe" {
				t.Fatalf("route = %v, want transcribe", out["route"])
			}
			if out["audio_stored"] != false {
				t.Fatalf("audio_stored = %v, want false", out["audio_stored"])
			}
			if out["kb"] != nil || out["kb_status"] != nil || out["intent"] != nil {
				t.Fatalf("unexpected kb/intent fields in transcribe mode: %v", out)
			}
			if len(calls) != 0 {
				t.Fatalf("mode=transcribe must not invoke kb/ask, got %d calls", len(calls))
			}
		})
	}

	// PHI in mode=transcribe is still blocked fail-closed.
	t.Run("phi_blocked_fail_closed", func(t *testing.T) {
		_ = os.WriteFile(transcript, []byte("ข้อมูลผู้ป่วยเลขบัตรประชาชน 1-1017-00230-70-8\n"), 0o644)
		_, body := postMode("mode=transcribe", "audio/webm", http.StatusUnprocessableEntity)
		if !strings.Contains(body, `"patient_data_blocked"`) || strings.Contains(body, "1-1017-00230-70-8") {
			t.Fatalf("PHI body = %s", body)
		}
		_, dictate := postMode("mode=dictate", "audio/webm", http.StatusUnprocessableEntity)
		if !strings.Contains(dictate, `"patient_data_blocked"`) || strings.Contains(dictate, "1-1017-00230-70-8") {
			t.Fatal("dictation leaked spoken PHI")
		}
		if len(calls) != 0 {
			t.Fatalf("PHI must not invoke kb/ask, got %d calls", len(calls))
		}
	})

	// Default mode (omitted) preserves existing kb_ask / erp_command routing.
	t.Run("default_mode_unchanged", func(t *testing.T) {
		_ = os.WriteFile(transcript, []byte("ลาพักร้อนได้กี่วันต่อปี\n"), 0o644)
		_, body := postMode("", "audio/mp4", http.StatusOK)
		var out map[string]any
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if out["route"] != "kb_ask" || out["kb"] == nil {
			t.Fatalf("default mode question = %v, want kb_ask", out)
		}
		<-calls

		_ = os.WriteFile(transcript, []byte("ช่วยแสดงใบสั่งซื้อสามรายการล่าสุด\n"), 0o644)
		_, body = postMode("", "audio/mp4", http.StatusOK)
		out = nil
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if out["route"] != "erp_command" || out["intent"] == nil {
			t.Fatalf("default mode command = %v, want erp_command", out)
		}
	})
}
