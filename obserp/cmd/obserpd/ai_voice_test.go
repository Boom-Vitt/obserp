package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"github.com/Boom-Vitt/obserp/internal/osjail"
	"log"
	"math"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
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
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// Use a plain member and explicit grants in this test's isolated auth store.
func setASRTestGrants(rt *daemonRuntime, grants ...string) {
	rt.memAuth.SetMembership(fixtureMembership{
		UserID: fixtureUserID, OrgID: fixtureOrgID, OrgName: fixtureOrgName,
		Role: erpwire.Member, Permissions: grants,
	})
}

func assertASRDeniedBeforeAudio(t *testing.T, rt *daemonRuntime, origin string, cookie *http.Cookie, status int, code string) {
	t.Helper()
	const clip = "synthetic test audio"
	body := strings.NewReader(clip)
	req := httptest.NewRequest(http.MethodPost, origin+"/api/v2/ai/voice/transcribe", body)
	req.AddCookie(cookie)
	req.Header.Set("Origin", origin)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Content-Type", "audio/wav")
	res := httptest.NewRecorder()
	rt.server.ServeHTTP(res, req)
	if res.Code != status || strings.TrimSpace(res.Body.String()) != `{"error":"`+code+`"}` || body.Len() != len(clip) {
		t.Fatalf("denied dictation = %d %s, read %d bytes", res.Code, res.Body.String(), len(clip)-body.Len())
	}
	t.Logf("%s: HTTP %d, audio bytes read = 0", code, res.Code)
}

func postTestAudio(t *testing.T, ts *httptest.Server, cookie *http.Cookie, origin, contentType string, audio []byte, status int) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v2/ai/voice/transcribe", bytes.NewReader(audio))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", origin)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Content-Type", contentType)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body := readAllClose(t, res)
	t.Logf("%s HTTP %d %s", contentType, res.StatusCode, strings.TrimSpace(string(body)))
	if res.StatusCode != status {
		t.Fatalf("POST audio = %d %s, want %d", res.StatusCode, body, status)
	}
	return string(body)
}

func TestASRSilenceGate(t *testing.T) {
	t.Parallel()
	const rate = 16000
	noise := rand.New(rand.NewPCG(1, 2))
	clip := func(seconds float64, sample func(i int) float64) []byte {
		pcm := make([]byte, int(seconds*rate)*2)
		for i := 0; i < len(pcm)/2; i++ {
			binary.LittleEndian.PutUint16(pcm[2*i:], uint16(int16(max(-32768, min(32767, sample(i))))))
		}
		return pcm
	}
	hiss := func(amp float64) func(int) float64 { return func(int) float64 { return amp * (2*noise.Float64() - 1) } }
	// Syllables: 120 ms of a 180 Hz voice-like tone at about -18 dBFS, then 80 ms of pause.
	speech := func(i int) float64 {
		if i%(rate/5) < rate*12/100 {
			return 4000 * math.Sin(2*math.Pi*180*float64(i)/rate)
		}
		return 0
	}
	for name, c := range map[string]struct {
		pcm  []byte
		want bool
	}{
		"silence":                      {clip(2, func(int) float64 { return 0 }), false},
		"steady room noise -30 dBFS":   {clip(2, hiss(1700)), false},
		"loud fan noise -15 dBFS":      {clip(2, hiss(9000)), false},
		"speech after a quiet lead-in": {append(clip(1, hiss(60)), clip(1, func(i int) float64 { return speech(i) + 60*(2*noise.Float64()-1) })...), true},
		// A synthetic voice barely pauses: 180 ms syllables, 20 ms gaps.
		"dense speech, short gaps": {append(clip(0.15, hiss(60)), clip(2.4, func(i int) float64 {
			if i%(rate/5) >= rate*18/100 {
				return 60 * (2*noise.Float64() - 1)
			}
			return (2500 + float64(i/(rate/5)%5)*600) * math.Sin(2*math.Pi*180*float64(i)/rate)
		})...), true},
		"one 20 ms click": {append(clip(1, hiss(60)), clip(0.02, func(int) float64 { return 12000 })...), false},
	} {
		if got := audiblePCM(c.pcm); got != c.want {
			t.Errorf("%s: audible=%v, want %v", name, got, c.want)
		}
	}
	// A sentence then a recording left running: the quiet tail goes, the sentence and 0.6 s stay.
	voiced := append(clip(1, hiss(60)), clip(2, func(i int) float64 { return speech(i) + 60*(2*noise.Float64()-1) })...)
	long := append(append([]byte(nil), voiced...), clip(50, hiss(60))...)
	if end := speechEnd(long); end < len(voiced)+rate || end > len(voiced)+2*rate*6/10 {
		t.Errorf("speechEnd of 3 s speech + 50 s quiet = %.2f s, want 3.5-3.6 s", float64(end)/(2*rate))
	}
	// With 15% quiet frames the softer final second must still count as speech.
	dense := append(clip(0.3, func(int) float64 { return 0 }), clip(0.7, func(int) float64 { return 5000 })...)
	dense = append(dense, clip(1, func(int) float64 { return 1200 })...)
	if end := speechEnd(dense); end != len(dense) {
		t.Errorf("clipped dense speech at %d of %d", end, len(dense))
	}
	if end := speechEnd(voiced); end != len(voiced) {
		t.Errorf("speechEnd cut a recording that ends in speech: %d of %d bytes", end, len(voiced))
	}
	if silent := clip(2, func(int) float64 { return 0 }); speechEnd(silent) != len(silent) {
		t.Errorf("speechEnd changed a silent clip")
	}
	// The real Thai recordings in testdata must still pass (they need the Mac host's FFmpeg).
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Log("no ffmpeg on PATH; real clips not checked")
		return
	}
	for _, name := range []string{"question.m4a", "command.m4a", "question-wkwebview.webm", "question-wkwebview.mp4"} {
		out, err := exec.Command(ffmpeg, "-v", "error", "-i", filepath.Join("testdata", "voice", name), "-ac", "1", "-ar", "16000", "-f", "s16le", "-").Output()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !audiblePCM(out) {
			t.Errorf("%s: real speech refused as silence", name)
		}
	}
}

func TestASRAccessAndRecovery(t *testing.T) {
	t.Setenv("OBSERP_LOCAL_MODELS", "1")
	t.Setenv("OBSERP_WHISPER_MODEL", filepath.Join(t.TempDir(), "missing.bin"))
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	setASRTestGrants(rt, "documents:access")
	cookie := loginFixtureDaemon(t, ts, ts.Client())
	assertASRDeniedBeforeAudio(t, rt, ts.URL, cookie, 403, "forbidden")
	setASRTestGrants(rt, "documents:access", "assistant:access")
	postTestAudio(t, ts, nil, ts.URL, "audio/wav", nil, 401)
	postTestAudio(t, ts, cookie, "https://invalid.example", "audio/wav", nil, 403)
	for _, c := range []struct {
		media, code string
		status      int
	}{
		{"text/html", "unsupported_audio", 415},
		{"audio/wav", "asr_unavailable", 503},
	} {
		body := postTestAudio(t, ts, cookie, ts.URL, c.media, []byte("invalid"), c.status)
		if !strings.Contains(body, c.code) {
			t.Fatalf("missing %s in %s", c.code, body)
		}
	}
	t.Setenv("OBSERP_LOCAL_MODELS", "0")
	body := postTestAudio(t, ts, cookie, ts.URL, "audio/wav", nil, 403)
	if !strings.Contains(body, "local_models_disabled") {
		t.Fatal(body)
	}
	setASRTestGrants(rt, "documents:access")
	assertASRDeniedBeforeAudio(t, rt, ts.URL, cookie, 403, "forbidden")
}

// The opt-in corpus contains only synthetic Kanya speech. An ordinary go test
// never probes or loads the operator's weights. See docs/desktop/chat-dictation.md.
func TestASRLocalThaiAudio(t *testing.T) {
	dir := os.Getenv("OBSERP_TEST_THAI_AUDIO")
	if dir == "" {
		t.Skip("set OBSERP_TEST_THAI_AUDIO and OBSERP_WHISPER_MODEL for local audio verification")
	}
	t.Setenv("OBSERP_LOCAL_MODELS", "1")
	profile := filepath.Join(t.TempDir(), "profile")
	rt, _ := startBoundTestDaemon(t, daemonConfig{DataDir: profile})
	setASRTestGrants(rt, "assistant:access")
	// Exercise the paired mobile forwarding path with a trusted loopback-only
	// TLS peer. The real kernel handles the session and the real Mac model runs.
	mainTLS := httptest.NewTLSServer(rt.server)
	t.Cleanup(mainTLS.Close)
	if err := rt.server.AllowOrigin(mainTLS.URL); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(newMobileMainServerProxyHandler(func() string { return mainTLS.URL }, mainTLS.Client()))
	t.Cleanup(ts.Close)
	cookie := loginFixtureDaemon(t, ts, ts.Client())
	model := os.Getenv("OBSERP_WHISPER_MODEL")
	t.Setenv("OBSERP_WHISPER_MODEL", "")
	postTestAudio(t, ts, cookie, ts.URL, "audio/wav", nil, 503)
	if err := os.Symlink(model, profile+".asr.bin"); err != nil {
		t.Fatal(err)
	}
	full, emptyQueue := context.WithCancel(context.Background())
	for range aiQueueCap {
		seat, leave := context.WithCancel(full)
		t.Cleanup(leave)
		go func() { _, _ = rt.asrSeats.acquire(seat, "", aiSeatASR, "", nil) }()
	}
	for queued := 0; queued < aiQueueCap; time.Sleep(time.Millisecond) {
		rt.asrSeats.mu.Lock()
		queued = len(rt.asrSeats.seated) + len(rt.asrSeats.waiting)
		rt.asrSeats.mu.Unlock()
	}
	postTestAudio(t, ts, cookie, ts.URL, "audio/wav", []byte("invalid"), 503) // ai_busy past the queue cap
	emptyQueue()
	postTestAudio(t, ts, cookie, ts.URL, "audio/wav", []byte("invalid"), 422)
	postTestAudio(t, ts, cookie, ts.URL, "audio/wav", make([]byte, asrMaxBytes+1), 413)
	for _, c := range []struct {
		name, media string
		status      int
		want        []string
	}{
		{"silence.wav", "audio/wav", 422, []string{"no_speech"}},
		{"long.wav", "audio/wav", 413, []string{"audio_too_large"}},
		{"amount.wav", "audio/wav", 200, []string{"รายการขาย", "มากกว่า", "1250", "บาท"}},
		{"amount.m4a", "audio/x-m4a", 200, []string{"รายการขาย", "มากกว่า", "1250", "บาท"}},
		{"amount.webm", "audio/webm;codecs=opus", 200, []string{"รายการขาย", "มากกว่า", "1250", "บาท"}},
		{"orders.wav", "audio/wav", 200, []string{"ใบสั่งซื้อ", "3", "ล่าสุด"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join(dir, c.name))
			if err != nil {
				t.Fatal(err)
			}
			body := postTestAudio(t, ts, cookie, ts.URL, c.media, b, c.status)
			var result map[string]any
			if err := json.Unmarshal([]byte(body), &result); err != nil {
				t.Fatal(err)
			}
			text, _ := result["error"].(string)
			if c.status == 200 {
				if result["language"] != "th" || result["route"] != "erp_command" {
					t.Fatal(body)
				}
				text = strings.NewReplacer(",", "", " ", "", "สาม", "3", "หนึ่งพันสองร้อยห้าสิบ", "1250").Replace(result["text"].(string))
			}
			for _, want := range c.want {
				if !strings.Contains(text, want) {
					t.Fatalf("missing %q in %q", want, text)
				}
			}
		})
	}
	setASRTestGrants(rt, "documents:access")
	assertASRDeniedBeforeAudio(t, rt, mainTLS.URL, cookie, 403, "forbidden")
}

func TestAsksForERPData(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]bool{
		"สรุปการเงินประจำเดือนนี้ให้หน่อย เงินสด รายได้ ลูกหนี้ และเจ้าหนี้": true,
		"เงินสดคงเหลือเท่าไร":                                             true,
		"พนักงานมีสิทธิลาพักร้อนกี่วันต่อปี":                              false,
		"ราคาหุ้น ปตท. วันนี้เท่าไร":                                      false,
		"ออกใบแจ้งหนี้ยังไง":                                              false,
		"ยอดขายไตรมาสนี้เทียบกับไตรมาสที่แล้วเป็นอย่างไร":                 true, // how the figures look, not how to
		"นโยบายเบิกค่าเดินทางเป็นอย่างไร":                                 false,
		"ยาหรือเวชภัณฑ์ล็อตไหนใกล้หมดอายุ และรายการไหนต่ำกว่าจุดสั่งซื้อ": true,
		"สินค้าคงเหลือในคลังตัวไหนต่ำกว่าขั้นต่ำ":                         true,
		"LOT-DRG-06 เหลือกี่ชิ้น":                                         true,
		"ใบกำกับภาษีเลขที่ INV 2022จ่ายแล้วหรือยัง":                       true, // ASR drops the hyphen
		"PO2026-0007 อนุมัติหรือยัง":                                      true,
		"POS ราคาเท่าไร":                                                  false,
		"วงเงินเบิกเงินสดย่อยไม่เกินกี่บาท":                               false,
		"ขั้นตอนการจัดการยาใกล้หมดอายุ":                                   false,
		"ประสิทธิภาพยอดขายเดือนนี้เทียบเดือนก่อน":                         true, // สิทธิ inside ประสิทธิ is not a rights question (AU1)
		"กำไรต่อประสิทธิผลของทีมขาย":                                      true,
		"สิทธิ์เบิกค่ารักษาของพนักงานใหม่":                                false,
	} {
		if got := asksForERPData(text); got != want {
			t.Errorf("asksForERPData(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestVoiceCommandVerb(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"ลาพักร้อนได้กี่วันต่อปี":                   "",
		"เบิกค่าเดินทางต้องทำอย่างไร":               "",
		"สร้างใบแจ้งหนี้ยังไง":                      "", // how-to belongs to the KB
		"นโยบายการลาป่วย":                           "", // no verb: default to the KB
		"ช่วยแสดงใบสั่งซื้อสามรายการล่าสุด":         "แสดง",
		"ขอดูรายการขายที่มียอดมากกว่าพันบาท":        "ดู",
		"สร้างใบเสนอราคาให้ลูกค้าเอบีซี":            "สร้าง",
		"กรุณาอนุมัติใบขอซื้อเลขที่ 12":             "อนุมัติ",
		"ช่วยเปิดตั๋วแจ้งซ่อมเครื่องพิมพ์":          "เปิดตั๋ว",
		"รบกวนช่วยเปิดเคสเครื่องสแกน":               "เปิดเคส",
		"ขอเปิดงานซ่อมบำรุง":                        "เปิดงาน",
		"เปิดเรื่องแจ้งเสียไฟทางเดิน":               "เปิดเรื่อง",
		"ช่วยแจ้งซ่อมแอร์ห้องตรวจสาม":               "แจ้งซ่อม",
		"แจ้งปัญหาระบบพิมพ์ใบเสร็จ":                 "แจ้งปัญหา",
		"แจ้งเสียเครื่องวัดความดัน":                 "แจ้งเสีย",
		"แจ้งเรื่องเน็ตหลุดห้องการเงิน":             "แจ้งเรื่อง",
		"รายงานปัญหาเครือข่ายห้องยา":                "รายงานปัญหา",
		"รายงานเสียลิฟต์ตึกหน้า":                    "รายงานเสีย",
		"ขอซ่อมเครื่องวัดความดัน":                   "ซ่อม",
		"ยื่นเรื่องซ่อมประตูหน้าตึก":                "ยื่น",
		"ส่งงานซ่อมลิฟต์อาคารบี":                    "ส่ง",
		"ขอลาป่วยพรุ่งนี้หนึ่งวัน":                  "ลาป่วย",
		"ขอลาพักร้อนวันศุกร์":                       "ลาพักร้อน",
		"ขอลากิจครึ่งวัน":                           "ลากิจ",
		"ช่วยลางานพรุ่งนี้":                         "ลางาน",
		"ขอลาคลอดเดือนหน้า":                         "ลาคลอด",
		"ช่วยสั่งซื้อกระดาษเอสี่":                   "สั่งซื้อ",
		"ขอสั่งของหมึกพิมพ์":                        "สั่งของ",
		"ขอจัดซื้อเวชภัณฑ์ประจำเดือน":               "จัดซื้อ",
		"ขอซื้อหมึกพิมพ์สองกล่อง":                   "ซื้อ",
		"ขอเบิกค่าเดินทางสามร้อยบาท":                "เบิก",
		"ขอเบิกค่าเดินทาง350บาท วันที่12กุมภาพันธ์": "เบิก",
	} {
		if got := voiceCommandVerb(text); got != want {
			t.Errorf("voiceCommandVerb(%q) = %q, want %q", text, got, want)
		}
	}
}

type voiceKBCall struct {
	user, question, conversation string
	voice                        bool
}

// startVoiceDaemon registers a stand-in kb/ask that proves the caller's own session reaches it.
func startVoiceDaemon(t *testing.T) (*daemonRuntime, *httptest.Server, *http.Cookie, chan voiceKBCall) {
	t.Helper()
	calls := make(chan voiceKBCall, 4)
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir(),
		ConfigureRoutes: func(rt *daemonRuntime, _ *authHandlers, routes map[string]http.Handler) {
			routes[kbAskPath] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, actor, err := rt.actorResolver(r)
				var in struct {
					Question       string `json:"question"`
					ConversationID string `json:"conversation_id"`
					VoiceInput     bool   `json:"voice_input"`
				}
				if err != nil || json.NewDecoder(r.Body).Decode(&in) != nil {
					http.Error(w, "unauthorized", http.StatusUnauthorized)
					return
				}
				calls <- voiceKBCall{actor.UserID(), in.Question, in.ConversationID, in.VoiceInput}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"conversation_id":"c1","message_id":"m1","answer":"ลาพักร้อนได้ 6 วัน","refused":false,"citations":[],"suggest_ticket":false}`))
			})
		}})
	setASRTestGrants(rt, "assistant:access")
	return rt, ts, loginFixtureDaemon(t, ts, ts.Client()), calls
}

func postVoice(t *testing.T, ts *httptest.Server, cookie *http.Cookie, audio []byte) map[string]any {
	t.Helper()
	contentType := "audio/mp4"
	if bytes.HasPrefix(audio, []byte("RIFF")) {
		contentType = "audio/wav"
	}
	body := postTestAudio(t, ts, cookie, ts.URL, contentType, audio, http.StatusOK)
	var out map[string]any
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	if out["audio_stored"] != false || out["language"] != "th" {
		t.Fatalf("voice response %s", body)
	}
	return out
}

// stubVoiceHelpers stands in for FFmpeg and whisper-cli so CI exercises the real HTTP path,
// Seatbelt jail, routing and kb/ask hand-off without model weights. It returns the file the
// stub whisper-cli prints as the transcript, and the TMPDIR the daemon uses.
func stubVoiceHelpers(t *testing.T) (transcript, tmp string) {
	t.Helper()
	stub := t.TempDir()
	// One second of syllables (120 ms on, 80 ms off) so the clip passes audiblePCM's speech check.
	pcm := make([]byte, 44+32000)
	copy(pcm[36:], "data")
	for i := 44; i < len(pcm); i += 2 {
		if (i-44)/2%3200 < 1920 {
			binary.LittleEndian.PutUint16(pcm[i:], uint16(int16(4000*math.Sin(float64(i)))))
		}
	}
	model := filepath.Join(stub, "ggml.bin")
	transcript = filepath.Join(stub, "transcript.txt")
	audio := filepath.Join(stub, "audio")
	for path, data := range map[string]string{
		filepath.Join(stub, "speech.wav"):   string(pcm),
		model:                               "lmgg\x99\xca\x00\x00", // vocab 51865
		filepath.Join(audio, "ffmpeg"):      "#!/bin/sh\nfor a; do out=$a; done\ncat >/dev/null\ncp '" + filepath.Join(stub, "speech.wav") + "' \"$out\"\n",
		filepath.Join(audio, "whisper-cli"): "#!/bin/sh\ncat '" + transcript + "'\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tmp = t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("OBSERP_BUNDLE", stub)
	t.Setenv("OBSERP_LOCAL_MODELS", "1")
	t.Setenv("OBSERP_WHISPER_MODEL", model)
	return transcript, tmp
}

func TestVoiceTranscribeRoutesWithStubHelpers(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("voice transcription runs on the Mac host only")
	}
	transcript, tmp := stubVoiceHelpers(t)
	rt, ts, cookie, calls := startVoiceDaemon(t)

	_ = os.WriteFile(transcript, []byte("ลาพักร้อนได้กี่วันต่อปี\n"), 0o644)
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v2/ai/voice/transcribe?conversation_id=c1", strings.NewReader("clip"))
	req.Header.Set("Origin", ts.URL)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Content-Type", "audio/mp4")
	req.AddCookie(cookie)
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(readAllClose(t, res), &out); err != nil || res.StatusCode != 200 {
		t.Fatalf("question = %d %v %v", res.StatusCode, out, err)
	}
	call := <-calls
	kb, _ := out["kb"].(map[string]any)
	if out["route"] != "kb_ask" || out["kb_status"] != float64(200) || kb["answer"] != "ลาพักร้อนได้ 6 วัน" ||
		!call.voice || call.question != "ลาพักร้อนได้กี่วันต่อปี" || call.conversation != "c1" || call.user != fixtureUserID {
		t.Fatalf("question routing: %v via %+v", out, call)
	}
	t.Logf("question timing_ms=%v", out["timing_ms"])

	_ = os.WriteFile(transcript, []byte("ช่วยแสดงใบสั่งซื้อสามรายการล่าสุด\n"), 0o644)
	out = postVoice(t, ts, cookie, []byte("clip"))
	intent, _ := out["intent"].(map[string]any)
	if out["route"] != "erp_command" || intent["verb"] != "แสดง" || out["kb"] != nil || len(calls) != 0 {
		t.Fatalf("command routing: %v", out)
	}

	// The chat's visible mode wins, as for the same text typed (routeQuestion in ui/src/lib/aiChat.ts).
	for _, c := range []struct{ query, text, want string }{
		{"mode=dictate", "ลาพักร้อนได้กี่วันต่อปี", "dictate"},
		{"mode=erp", "ลาพักร้อนได้กี่วันต่อปี", "erp_command"},
		{"mode=kb", "ช่วยแสดงใบสั่งซื้อสามรายการล่าสุด", "kb_ask"},
		{"mode=auto", "ขอเบิกค่าเดินทาง350บาท วันที่12กุมภาพันธ์", "erp_command"},
	} {
		_ = os.WriteFile(transcript, []byte(c.text+"\n"), 0o644)
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v2/ai/voice/transcribe?"+c.query, strings.NewReader("clip"))
		req.Header.Set("Origin", ts.URL)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Content-Type", "audio/mp4")
		req.AddCookie(cookie)
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if c.want == "dictate" {
			if err := json.Unmarshal(readAllClose(t, res), &out); err != nil || len(out) != 6 || out["text"] != c.text || out["model"] != "" || out["timing_ms"] == nil || out["mode"] != "dictate" || out["transcript"] != c.text || out["duration_ms"] == nil || len(calls) != 0 {
				t.Fatalf("dictate: %v", out)
			}
			continue
		}
		if err := json.Unmarshal(readAllClose(t, res), &out); err != nil || out["route"] != c.want {
			t.Fatalf("%s %q: route %v, want %s (%v)", c.query, c.text, out["route"], c.want, err)
		}
		if c.want == "kb_ask" {
			<-calls
		}
	}

	// A hospital number read aloud is refused: not returned, not sent to kb/ask.
	_ = os.WriteFile(transcript, []byte("ค้นประวัติเอชเอ็น หก ห้า หนึ่ง สอง สาม สี่ ห้า\n"), 0o644)
	if body := postTestAudio(t, ts, cookie, ts.URL, "audio/mp4", []byte("clip"), http.StatusUnprocessableEntity); !strings.Contains(body, `"patient_data_blocked"`) || strings.Contains(body, "ค้นประวัติ") || len(calls) != 0 {
		t.Fatalf("patient transcript: %s (kb calls %d)", body, len(calls))
	}

	// No clip, decoded WAV or transcript stays behind, in TMPDIR or the profile.
	for _, dir := range []string{tmp, rt.dataDir} {
		_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, _ error) error {
			if ext := filepath.Ext(p); strings.Contains(p, "obserp-speech") || ext == ".wav" || ext == ".m4a" {
				t.Errorf("audio left on disk: %s", p)
			}
			return nil
		})
	}
}

// A dictated national ID reaches kb/ask digit for digit, whichever model transcribed it, and the
// patient-data gate that every transcript-driven search runs refuses that exact text.
func TestVoiceTranscriptWithNationalIDIsBlockedAtTranscription(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("voice transcription runs on the Mac host only")
	}
	transcript, _ := stubVoiceHelpers(t)
	_, ts, cookie, calls := startVoiceDaemon(t)
	// Synthetic ID with a valid Mod-11 check digit; see gworkspace_handlers_test.go.
	_ = os.WriteFile(transcript, []byte("ค้นประวัติผู้ป่วยเลขบัตรประชาชน 1-1017-00230-70-8\n"), 0o644)
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	// The gate runs on the transcript after transcribeThai, whichever ASR route served
	// (Pathumma or the Qwen3-ASR fallback), so this whisper stub covers both routes.
	body := postTestAudio(t, ts, cookie, ts.URL, "audio/webm", []byte("clip"), http.StatusUnprocessableEntity)
	if !strings.Contains(body, "patient_data_blocked") {
		t.Fatalf("body = %s", body)
	}
	select {
	case c := <-calls:
		t.Fatalf("transcript reached kb/ask: %q", c.question)
	default:
	}
	for name, s := range map[string]string{"response": body, "logs": logs.String()} {
		if strings.Contains(s, "1-1017-00230-70-8") || strings.Contains(s, "1101700230708") {
			t.Fatalf("%s carries the national ID: %s", name, s)
		}
	}
}

// The desktop window (WKWebView) and Safari record with WebKit's MediaRecorder. Its WebM
// repeats timestamp 0 on the first Opus packets, which the strict WAV muxer rejected
// as non-monotonic: every desktop clip came back invalid_audio. Real FFmpeg, stub ASR.
func TestVoiceDecodesWebKitRecordings(t *testing.T) {
	ffmpeg := ""
	for _, p := range []string{"/opt/homebrew/bin/ffmpeg", "/usr/local/bin/ffmpeg"} {
		if _, err := os.Stat(p); err == nil {
			ffmpeg = p
			break
		}
	}
	if runtime.GOOS != "darwin" || ffmpeg == "" {
		t.Skip("needs the Mac host's FFmpeg")
	}
	stub := t.TempDir()
	model := filepath.Join(stub, "ggml.bin")
	audio := filepath.Join(stub, "audio")
	if err := os.MkdirAll(audio, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(ffmpeg, filepath.Join(audio, "ffmpeg")); err != nil {
		t.Fatal(err)
	}
	// Answers only when FFmpeg produced at least one second of 16 kHz mono PCM.
	whisper := "#!/bin/sh\nfor a; do wav=$a; done\n[ \"$(wc -c < \"$wav\")\" -gt 32044 ] && echo 'ลาพักร้อนได้กี่วันต่อปี'\n"
	for path, data := range map[string]string{model: "lmgg\x99\xca\x00\x00", filepath.Join(audio, "whisper-cli"): whisper} {
		if err := os.WriteFile(path, []byte(data), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("OBSERP_BUNDLE", stub)
	t.Setenv("OBSERP_LOCAL_MODELS", "1")
	t.Setenv("OBSERP_WHISPER_MODEL", model)
	_, ts, cookie, calls := startVoiceDaemon(t)
	for _, c := range []struct{ clip, media string }{
		{"question-wkwebview.webm", "audio/webm"}, // desktop window, Safari 18.4+
		{"question-wkwebview.mp4", "audio/mp4"},   // WebKit without WebM recording
		{"question.m4a", "audio/mp4"},
	} {
		clip, err := os.ReadFile(filepath.Join("testdata", "voice", c.clip))
		if err != nil {
			t.Fatal(err)
		}
		body := postTestAudio(t, ts, cookie, ts.URL, c.media, clip, http.StatusOK)
		if !strings.Contains(body, `"route":"kb_ask"`) {
			t.Fatalf("%s: %s", c.clip, body)
		}
		<-calls
	}
}

// Real Thai clips (synthetic macOS Kanya voice) through the operator's existing
// multilingual whisper.cpp weights. Opt-in: nothing is downloaded.
func TestVoiceThaiClipFixture(t *testing.T) {
	model := os.Getenv("OBSERP_WHISPER_MODEL")
	if model == "" {
		t.Skip("set OBSERP_WHISPER_MODEL to an existing multilingual ggml checkpoint")
	}
	t.Setenv("OBSERP_LOCAL_MODELS", "1")
	_, ts, cookie, calls := startVoiceDaemon(t)
	for _, c := range []struct{ clip, media, route, want string }{
		{"question.m4a", "audio/mp4", "kb_ask", "พักร้อน"},
		{"command.m4a", "audio/mp4", "erp_command", "ใบสั่งซื้อ"},
		{"question-wkwebview.webm", "audio/webm", "kb_ask", "พักร้อน"}, // desktop window
		{"question-wkwebview.mp4", "audio/mp4", "kb_ask", "พักร้อน"},
	} {
		clip, err := os.ReadFile(filepath.Join("testdata", "voice", c.clip))
		if err != nil {
			t.Fatal(err)
		}
		started := time.Now()
		var out map[string]any
		if err := json.Unmarshal([]byte(postTestAudio(t, ts, cookie, ts.URL, c.media, clip, http.StatusOK)), &out); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %q route=%v timing_ms=%v wall=%s", c.clip, out["text"], out["route"], out["timing_ms"], time.Since(started).Round(time.Millisecond))
		if text, _ := out["text"].(string); out["route"] != c.route || !strings.Contains(strings.ReplaceAll(text, " ", ""), c.want) {
			t.Fatalf("%s: %v", c.clip, out)
		}
		if c.route == "kb_ask" && !strings.Contains((<-calls).question, c.want) {
			t.Fatal("kb/ask did not receive the transcript")
		}
	}
}

// The embedded iOS/Android kernels use the memory fixture store. Its default
// membership must carry the assistant grant every database role has, or the
// signed-in fixture employee gets 403 from voice input while desktop works.
func TestVoiceAllowsDefaultFixtureMemberOnMobileKernel(t *testing.T) {
	t.Setenv("OBSERP_LOCAL_MODELS", "1")
	_, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir(), MobileMode: true})
	postTestAudio(t, ts, nil, ts.URL, "audio/webm", []byte("clip"), http.StatusUnauthorized)
	cookie := loginFixtureDaemon(t, ts, ts.Client())
	// Past authorization; a phone has no local Whisper, so the runtime is unavailable.
	body := postTestAudio(t, ts, cookie, ts.URL, "audio/webm", []byte("clip"), http.StatusServiceUnavailable)
	if !strings.Contains(body, "asr_unavailable") {
		t.Fatal(body)
	}
}

// Keep the Apple Silicon policy in a child process so the fixture tests stay portable.
func runASRChild(t *testing.T) bool {
	t.Helper()
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("Apple Silicon policy")
	}
	if os.Getenv("OBSERP_ASR_CHILD") == "" {
		cmd := exec.Command(os.Args[0], "-test.v", "-test.run=^"+t.Name()+"$")
		cmd.Env = append(os.Environ(), "OBSERP_ASR_CHILD=1")
		out, err := cmd.CombinedOutput()
		t.Log(string(out))
		if err != nil {
			t.Fatal(err)
		}
		return false
	}
	bundle.ApplyHostInferencePolicy()
	return true
}

func TestVoiceRequiresPaxa(t *testing.T) {
	if !runASRChild(t) {
		return
	}
	stubVoiceHelpers(t)
	rt, ts, cookie, _ := startVoiceDaemon(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, raw string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const validConfig = `{"chars":["a"],"cut":{"hidden":[1024,512]},"df":384,"db":512,"dc":256}`
	write("config.json", validConfig)
	write("model.safetensors", "inert")
	if _, err := rt.dataFactory.TrustMLXModelDir(dir); err != nil {
		t.Fatal(err)
	}
	prev := transcribeMLX
	t.Cleanup(func() { transcribeMLX = prev })
	transcribeMLX = func(_ *datafactory.Store, _ context.Context, _, path string, _ []byte, _ string, _ osjail.Policy) (string, error) {
		if path != dir {
			t.Errorf("unexpected model path %s", path)
		}
		return "ช่วยแสดงใบสั่งซื้อ", nil
	}
	const paxa = datafactory.DefaultMLXASR
	const other = "mlx-community/Qwen3-ASR-1.7B-bf16"
	rt.localRolePlan(t.Context(), true) // Finish any initial fixture probe before replacing its cached plan.
	check := func(name, model, pin string, ready bool) {
		t.Run(name, func(t *testing.T) {
			t.Setenv("OBSERP_ASR_MODEL", pin)
			rt.rolePlans.mu.Lock()
			rt.rolePlans.plan = []datafactory.LocalRoleBackend{{Role: "asr", Backend: "mlx", Model: model, Path: dir}}
			rt.rolePlans.at = time.Now()
			rt.rolePlans.mu.Unlock()
			status := accountCaller(t, ts)(cookie, "GET", "/api/v2/ai/status", nil, 200)
			asr := status["role_routing"].([]any)[4].(map[string]any)
			reason := "paxa_asr_required"
			if pin != "" && pin != paxa {
				reason = "pinned_asr_required"
			}
			if asr["role"] != "asr" || asr["served"] != ready || !ready && asr["reason"] != reason {
				t.Errorf("unexpected ASR status %v", asr)
			}
			if ready {
				out := postVoice(t, ts, cookie, []byte("clip"))
				if out["model"] != model || out["route_fallback"] != nil || asr["model"] != model {
					t.Errorf("unexpected ASR response %v for %v", out, asr)
				}
				return
			}
			assertASRDeniedBeforeAudio(t, rt, ts.URL, cookie, 503, "asr_unavailable")
		})
	}
	check("missing", "", "", false)
	check("other installed", other, "", false)
	check("unknown", "unknown", "", false)
	check("other pinned", paxa, other, false)
	check("unknown pin", paxa, "unknown", false)
	check("trusted", paxa, "", true)
	check("pinned", paxa, paxa, true)
	write("model.safetensors", "")
	check("missing weights", paxa, "", false)
	write("model.safetensors", "inert")
	write("config.json", `{"model_type":"whisper"}`)
	check("mislabeled", paxa, "", false)
	const pathumma = "nectec/Pathumma-stt-th-fastconformer-rnnt-large"
	check("alternate wrong config", pathumma, pathumma, false)
	write("config.json", `{"model_type":"parakeet","target":"nemo.collections.asr.models.rnnt_bpe_models.EncDecRNNTBPEModel"}`)
	check("alternate without pin", pathumma, "", false)
	check("alternate wrong label", paxa, "", false)
	check("explicit trusted alternate", pathumma, pathumma, true)
	check("other decoder", other, other, false)
	write("config.json", validConfig)
	check("alternate with Paxa config", pathumma, pathumma, false)
	check("no fallback from alternate", paxa, pathumma, false)
	if err := rt.dataFactory.UntrustMLXModelDir(dir); err != nil {
		t.Fatal(err)
	}
	check("revoked", paxa, "", false)
}

// Opt-in: set OBSERP_QA_ASR_PYTHON and OBSERP_QA_ASR_MODEL to the trusted runtime and model.
func TestVoiceThaiClipMLX(t *testing.T) {
	python, model := os.Getenv("OBSERP_QA_ASR_PYTHON"), os.Getenv("OBSERP_QA_ASR_MODEL")
	if python == "" || model == "" {
		t.Skip("set OBSERP_QA_ASR_PYTHON and OBSERP_QA_ASR_MODEL on Apple Silicon")
	}
	if !runASRChild(t) {
		return
	}
	t.Setenv("OBSERP_LOCAL_MODELS", "1")
	// A whisper.cpp model that would answer if the MLX path fell back to it.
	t.Setenv("OBSERP_WHISPER_MODEL", filepath.Join(t.TempDir(), "unused.bin"))
	rt, ts, cookie, calls := startVoiceDaemon(t)
	if _, err := rt.dataFactory.TrustMLXRuntime(t.Context(), python); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.dataFactory.TrustMLXModelDir(model); err != nil {
		t.Fatal(err)
	}
	rolePlanFor = func(ctx context.Context, store *datafactory.Store) []datafactory.LocalRoleBackend {
		return store.InstalledRolePlan(ctx, toAdvisorHardware(bundle.DetectHardware(ctx)))
	}
	// The daemon's background KB indexing already cached a plan from the stub; plan again from the trusted store.
	rt.rolePlans.mu.Lock()
	rt.rolePlans.plan, rt.rolePlans.at = rolePlanFor(t.Context(), rt.dataFactory), time.Now()
	rt.rolePlans.mu.Unlock()
	for _, c := range []struct{ clip, route, want string }{
		{"question.m4a", "kb_ask", "พักร้อน"},
		{"command.m4a", "erp_command", "ใบสั่งซื้อ"},
		{"question.wav", "kb_ask", "พักร้อน"},
	} {
		clip, err := os.ReadFile(filepath.Join("testdata", "voice", c.clip))
		if err != nil {
			t.Fatal(err)
		}
		started := time.Now()
		out := postVoice(t, ts, cookie, clip)
		t.Logf("%s: %q route=%v timing_ms=%v wall=%s", c.clip, out["text"], out["route"], out["timing_ms"], time.Since(started).Round(time.Millisecond))
		wantModel := os.Getenv("OBSERP_ASR_MODEL")
		if wantModel == "" {
			wantModel = datafactory.DefaultMLXASR
		}
		if out["model"] != wantModel || out["route_fallback"] != nil {
			t.Fatalf("%s: reply names model %v route_fallback %v for %s", c.clip, out["model"], out["route_fallback"], model)
		}
		if text, _ := out["text"].(string); out["route"] != c.route || !strings.Contains(strings.ReplaceAll(text, " ", ""), c.want) {
			t.Fatalf("%s: %v", c.clip, out)
		}
		if c.route == "kb_ask" && !strings.Contains((<-calls).question, c.want) {
			t.Fatal("kb/ask did not receive the transcript")
		}
	}
	// Timing probe: OBSERP_QA_ASR_CLIP is any WAV; nothing is asserted about its text.
	if path := os.Getenv("OBSERP_QA_ASR_CLIP"); path != "" {
		clip, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for i := range 2 {
			started := time.Now()
			out := postVoice(t, ts, cookie, clip)
			t.Logf("probe %d: model=%v timing_ms=%v wall=%s text=%q", i+1, out["model"], out["timing_ms"], time.Since(started).Round(time.Millisecond), out["text"])
		}
	}
}

func TestThaiSpokenNumbersToDigits(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"ขอดูรายการขายที่มียอดมากกว่าหนึ่งพันสองร้อยห้าสิบบาท": "ขอดูรายการขายที่มียอดมากกว่า1250บาท",
		"กรุณาอนุมัติใบขอซื้อเลขที่สิบสอง":                     "กรุณาอนุมัติใบขอซื้อเลขที่12",
		"ยอดยี่สิบเอ็ดล้านสามแสนบาท":                           "ยอด21300000บาท",
		"หนึ่งร้อยหนึ่ง ห้าสิบชิ้น":                            "101 50ชิ้น",
		// Words that merely start with a number word stay text.
		"สามารถส่งสามรายการร้อยละเก้าอี้สองสามตัว": "สามารถส่งสามรายการร้อยละเก้าอี้สองสามตัว",
	} {
		if got := thaiSpokenNumbersToDigits(in); got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}

// Every upload logs its size, type and outcome, and a decode failure logs FFmpeg's
// stderr, so an owner's failed recording leaves a trace without storing the audio.
func TestVoiceLogsEachUploadWithoutAudio(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("voice transcription runs on the Mac host only")
	}
	stub := t.TempDir()
	model := filepath.Join(stub, "ggml.bin")
	audio := filepath.Join(stub, "audio")
	for path, data := range map[string]string{
		model:                               "lmgg\x99\xca\x00\x00",
		filepath.Join(audio, "ffmpeg"):      "#!/bin/sh\ncat >/dev/null\necho 'EBML header parsing failed' >&2\nexit 1\n",
		filepath.Join(audio, "whisper-cli"): "#!/bin/sh\nexit 1\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("OBSERP_BUNDLE", stub)
	t.Setenv("OBSERP_LOCAL_MODELS", "1")
	t.Setenv("OBSERP_WHISPER_MODEL", model)
	_, ts, cookie, _ := startVoiceDaemon(t)
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	stubClip := []byte("\x1aE\xdf\xa3\x80") // WebKit's 5-byte WebM from a very short tap
	body := postTestAudio(t, ts, cookie, ts.URL, "audio/webm;codecs=opus", stubClip, http.StatusUnprocessableEntity)
	postTestAudio(t, ts, cookie, ts.URL, "text/html", []byte("x"), http.StatusUnsupportedMediaType)
	got := logs.String()
	for _, want := range []string{
		`obserpd voice: decode failed: exit status 1: EBML header parsing failed`,
		`obserpd voice: upload bytes=5 declared=5 type="audio/webm;codecs=opus" status=422 result=invalid_audio`,
		`obserpd voice: upload bytes=0 declared=1 type="text/html" status=415 result=unsupported_audio`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("log lacks %q in:\n%s", want, got)
		}
	}
	if !strings.Contains(body, "invalid_audio") || strings.Contains(got, string(stubClip)) {
		t.Fatalf("body %s; audio bytes must never be logged:\n%q", body, got)
	}
}

func TestThaiMonthNames(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"ขอดูยอดขายเดือนมีถุนายน":                  "ขอดูยอดขายเดือนมิถุนายน",
		"ใบลาวันที่3กุมภาพันนี้":                   "ใบลาวันที่3กุมภาพันธ์นี้",
		"รายงานเดือนพฤศจิกายนถึงธันวาคม":           "รายงานเดือนพฤศจิกายนถึงธันวาคม",
		"ภาษีเดือนสิงหาคมกับเดือนกันยายนและตุลาคม": "ภาษีเดือนสิงหาคมกับเดือนกันยายนและตุลาคม",
		"เดือนพฤษาคม เดือนมกราคม":                  "เดือนพฤษภาคม เดือนมกราคม",
		// Abbreviations and look-alike words stay as spoken.
		"มี.ค. เมษา กันยา สมาคม ตุลาการ มีนา": "มี.ค. เมษา กันยา สมาคม ตุลาการ มีนา",
		"": "",
	} {
		if got := thaiMonthNames(in); got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}

func TestThaiSpokenDigitBeforeUnit(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"ลาพักร้อนสามวัน":  "ลาพักร้อน3วัน",
		"ทำโอทีได้สองเท่า": "ทำโอทีได้2เท่า",
		"สามารถลาได้":      "สามารถลาได้",
		"สองพันห้าร้อยบาท": "2500บาท",
	} {
		if got := thaiSpokenNumbersToDigits(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// The MLX speech path runs the same transcript gate as whisper.cpp: spoken and typed digits mixed.
func TestVoiceMLXTranscriptWithNationalIDIsBlocked(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("voice transcription runs on the Mac host only")
	}
	_, _ = stubVoiceHelpers(t)
	_, ts, cookie, calls := startVoiceDaemon(t)
	usedMLX := false
	prevRuntime, prevMLX := speechRuntimeFor, transcribeMLX
	t.Cleanup(func() { speechRuntimeFor, transcribeMLX = prevRuntime, prevMLX })
	speechRuntimeFor = func(rt *daemonRuntime, ctx context.Context) (speechRuntime, string) {
		s, reason := rt.localSpeechRuntime(ctx)
		s.mlxModel = "stub-mlx-asr"
		return s, reason
	}
	transcribeMLX = func(*datafactory.Store, context.Context, string, string, []byte, string, osjail.Policy) (string, error) {
		usedMLX = true
		return "ค้นประวัติเลขบัตร หนึ่ง หนึ่ง ศูนย์ หนึ่ง 7002 30708", nil
	}
	body := postTestAudio(t, ts, cookie, ts.URL, "audio/webm", []byte("clip"), http.StatusUnprocessableEntity)
	if !usedMLX || !strings.Contains(body, "patient_data_blocked") || strings.Contains(body, "30708") {
		t.Fatalf("MLX transcript with an ID must be refused: usedMLX=%v", usedMLX)
	}
	transcribeMLX = func(*datafactory.Store, context.Context, string, string, []byte, string, osjail.Policy) (string, error) {
		return "", phiguard.ErrBlocked
	}
	body = postTestAudio(t, ts, cookie, ts.URL, "audio/webm", []byte("clip"), http.StatusUnprocessableEntity)
	if !strings.Contains(body, "patient_data_blocked") {
		t.Fatal("worker refusal did not preserve the spoken PHI response")
	}
	select {
	case <-calls:
		t.Fatal("transcript reached kb/ask")
	default:
	}
}

// Item 144 voice B01/B02: the KB names branches "สาขา 1", so a spoken branch number must reach search as a numeral.
func TestThaiSpokenBranchNumber(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"จุดรวมผลเมื่อเกิดไฟไหม้ของสาขาสองอยู่ที่ไหน": "จุดรวมผลเมื่อเกิดไฟไหม้ของสาขา2อยู่ที่ไหน",
		"จุดรวมผลเมื่อเกิดไฟไหม้ของสาขานึงอยู่ที่ไหน": "จุดรวมผลเมื่อเกิดไฟไหม้ของสาขา1อยู่ที่ไหน",
		"ตึกผู้ป่วยในสาขา สาม":                        "ตึกผู้ป่วยในสาขา 3",
		"สาขาสิบสอง": "สาขา12",
		// Not a branch number: a verb, a count of branches, a larger amount.
		"สาขาสามารถปิดได้":  "สาขาสามารถปิดได้",
		"มีสาขาสามแห่ง":     "มีสาขาสามแห่ง",
		"สาขาสองร้อยห้าสิบ": "สาขา250",
	} {
		if got := thaiSpokenNumbersToDigits(in); got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}

// D3 (F21): the lone-digit rule turned "ห้าบาท" into "5บาท" before the run rewrite read "ยี่สิบ", giving 205.
func TestSpokenAmountEndingInAUnitKeepsItsValue(t *testing.T) {
	for in, want := range map[string]string{
		"ยี่สิบห้าบาท":             "25บาท",
		"ค้างชำระยี่สิบสามวัน":     "ค้างชำระ23วัน",
		"หนึ่งพันสองร้อยห้าสิบบาท": "1250บาท",
		"สามวัน":  "3วัน",
		"สาขาสอง": "สาขา2",
	} {
		if got := thaiSpokenNumbersToDigits(in); got != want {
			t.Errorf("thaiSpokenNumbersToDigits(%q) = %q, want %q", in, got, want)
		}
	}
}

// F21/D5: a clip sent while another is transcribed waits for the speech model; it used to get a
// 429 asr_busy, which the user saw as a failed recording.
func TestVoiceQueuesWhileAnotherClipTranscribes(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("voice transcription runs on the Mac host only")
	}
	transcript, _ := stubVoiceHelpers(t)
	stub := filepath.Dir(transcript)
	gate := filepath.Join(stub, "gate")
	slow := "#!/bin/sh\nwhile [ ! -f '" + gate + "' ]; do sleep 0.05; done\ncat '" + transcript + "'\n"
	if err := os.WriteFile(filepath.Join(stub, "audio", "whisper-cli"), []byte(slow), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(transcript, []byte("ช่วยแสดงใบสั่งซื้อสามรายการล่าสุด\n"), 0o644)
	_, ts, cookie, _ := startVoiceDaemon(t)
	t.Cleanup(func() { _ = os.WriteFile(gate, nil, 0o644) })
	type reply struct {
		status int
		body   string
	}
	post := func(out chan<- reply) {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v2/ai/voice/transcribe", strings.NewReader("clip"))
		req.Header.Set("Origin", ts.URL)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Content-Type", "audio/mp4")
		req.AddCookie(cookie)
		res, err := ts.Client().Do(req)
		if err != nil {
			out <- reply{0, err.Error()}
			return
		}
		defer res.Body.Close()
		var body bytes.Buffer
		_, _ = body.ReadFrom(res.Body)
		out <- reply{res.StatusCode, body.String()}
	}
	first, second := make(chan reply, 1), make(chan reply, 1)
	go post(first)
	time.Sleep(300 * time.Millisecond) // the first clip reaches the speech model
	go post(second)
	select {
	case r := <-first:
		t.Fatalf("first clip answered before the speech model finished: %d %s", r.status, r.body)
	case r := <-second:
		t.Fatalf("second clip was not queued: %d %s", r.status, r.body)
	case <-time.After(700 * time.Millisecond):
	}
	_ = os.WriteFile(gate, nil, 0o644)
	for i, c := range []chan reply{first, second} {
		select {
		case r := <-c:
			if r.status != http.StatusOK || !strings.Contains(r.body, `"erp_command"`) {
				t.Fatalf("clip %d: %d %s", i+1, r.status, r.body)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("clip %d never answered", i+1)
		}
	}
}

func TestVoiceSpeakUnavailableAndValidation(t *testing.T) {
	_, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir(), DataFactoryDir: t.TempDir()})
	c := ts.Client()
	cookie := loginFixtureDaemon(t, ts, c)
	for text, status := range map[string]int{" ": 400, strings.Repeat("ก", 1201): 400, "สวัสดี": 503, "HN: 651187": 422} {
		res := doSameOriginReq(t, c, "POST", ts.URL, "/api/v2/ai/voice/speak", map[string]any{"text": text}, cookie)
		b := readAllClose(t, res)
		if res.StatusCode != status || status == 503 && (!bytes.Contains(b, []byte("tts_model_unavailable")) || !bytes.Contains(b, []byte("browser"))) {
			t.Fatalf("speak: %d %s", res.StatusCode, b)
		}
	}
}

func TestVoiceSpeakWAV(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	c := ts.Client()
	cookie := loginFixtureDaemon(t, ts, c)
	wav := []byte("RIFF....WAVEfmt stub")
	rt.synthesizeSpeech = func(ctx context.Context, in speechRequest) ([]byte, error) {
		if in.Text != "สวัสดี" || in.Lang != "th" || in.Voice != "female" {
			return nil, context.Canceled
		}
		return wav, nil
	}
	res := doSameOriginReq(t, c, "POST", ts.URL, "/api/v2/ai/voice/speak", map[string]string{"text": "สวัสดี", "voice": "female"}, cookie)
	if b := readAllClose(t, res); res.StatusCode != 200 || !bytes.Equal(b, wav) || res.Header.Get("Content-Type") != "audio/wav" || res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("%d %s", res.StatusCode, b)
	}
}
