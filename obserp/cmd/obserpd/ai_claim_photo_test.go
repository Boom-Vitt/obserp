package main

import (
	"cmp"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// A claim form names the insured person and the diagnosis and often carries no hospital number. Synthetic.
const claimFormText = "ผู้เอาประกัน นายสมมติ ทดสอบ\nการวินิจฉัย J18.9"

// photoModel answers the transcription of a photo with page (or fails) and any other turn with a chat reply,
// and keeps what each was sent.
type photoModel struct {
	mu          sync.Mutex
	page, reply string
	stream      string // sent as it is instead of reply
	fail        bool
	read, chats []string
}

func (m *photoModel) set(page string, fail bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.page, m.fail, m.read, m.chats = page, fail, nil, nil
}

func (m *photoModel) seen() (read, chats []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.read, m.chats
}

func (m *photoModel) serve(model string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, model)
		case "/v1/chat/completions":
			raw, _ := io.ReadAll(r.Body)
			body := string(raw)
			m.mu.Lock()
			defer m.mu.Unlock()
			if strings.Contains(body, "offline Thai/English OCR transcriber") {
				m.read = append(m.read, body)
				if m.fail {
					http.Error(w, "synthetic failure", http.StatusInternalServerError)
					return
				}
				writeOpenAIReply(w, false, m.page)
				return
			}
			m.chats = append(m.chats, body)
			if m.stream != "" {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, m.stream)
				return
			}
			writeOpenAIReply(w, strings.Contains(body, `"stream":true`), cmp.Or(m.reply, "ตอบจากโมเดล"))
		default:
			http.NotFound(w, r)
		}
	}
}

// askAboutClaimPhoto sends a photo in every chat mode: a claim form, or one no check could read, reaches no answer model.
func askAboutClaimPhoto(t *testing.T, ts *httptest.Server, client *http.Client, cookie *http.Cookie, model *photoModel, name string) {
	t.Helper()
	for _, mode := range []struct {
		scope string
		tools bool
	}{{"erp", true}, {"erp", false}, {"general", true}, {"general", false}} {
		photo := makeValidPNGDataURL(32, 32)
		ask := func() (int, string) {
			res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{"model": name, "scope": mode.scope,
				"use_tools": mode.tools, "message": "สรุปรูปนี้ให้หน่อย", "image_base64": photo}, cookie)
			return res.StatusCode, string(readAllClose(t, res))
		}
		model.set(claimFormText, false)
		code, body := ask()
		read, chats := model.seen()
		if code != http.StatusUnprocessableEntity || !strings.Contains(body, `"patient_data_blocked"`) || !strings.Contains(body, patientDataHeldTH) ||
			strings.Contains(body, "J18") || len(read) != 1 || len(chats) != 0 {
			t.Errorf("%+v claim form = %d %.300s; %d reads, %d chats", mode, code, body, len(read), len(chats))
		}
		model.set("", true)
		code, body = ask()
		if _, chats := model.seen(); code < 400 || len(chats) != 0 {
			t.Errorf("%+v unread photo = %d %.300s; %d chats", mode, code, body, len(chats))
		}
		model.set("ร้านมะลิ ยอด 128.50 บาท", false)
		code, body = ask()
		if _, chats := model.seen(); code != http.StatusOK || !strings.Contains(body, "ตอบจากโมเดล") || len(chats) == 0 {
			t.Errorf("%+v receipt = %d %.300s; %d chats", mode, code, body, len(chats))
		}
		// A radiograph carries no text to check, so its pixels are, before any model sees it.
		photo = grayPNG(256, dxFilm)
		model.set("", false)
		code, body = ask()
		if read, chats := model.seen(); code != http.StatusUnprocessableEntity || !strings.Contains(body, patientDataHeldTH) || len(read)+len(chats) != 0 {
			t.Errorf("%+v radiograph = %d %.300s; %d reads, %d chats", mode, code, body, len(read), len(chats))
		}
		// With no text in the transcript the model reads the photo itself, so its reply is the first text to check.
		photo = makeValidPNGDataURL(32, 32)
		model.reply = claimFormText
		code, body = ask()
		model.reply = ""
		if _, chats := model.seen(); len(chats) == 0 || strings.Contains(body, "J18") || !strings.Contains(body, patientDataHeldTH) {
			t.Errorf("%+v form read by the answer itself = %d %.500s; %d chats", mode, code, body, len(chats))
		}
	}
}

// A form pasted as text is the same paper: it reaches no model, now or as an earlier turn, and is not saved.
// A question about such forms is not one.
func TestPastedClaimFormReachesNoChatModel(t *testing.T) {
	t.Parallel()
	const name = "qwen3.5:9b-q4_K_M"
	const form = "ผู้เอาประกัน นายสมมติ ทดสอบ\nวันที่เข้ารักษา 3/12/2569\nการวินิจฉัย ปอดอักเสบ\nแพทย์ผู้รักษา นพ.ตัวอย่าง\nรวมเคลมได้เท่าไร"
	model := &photoModel{}
	server := httptest.NewServer(model.serve(name))
	defer server.Close()
	env := testEnv()
	env.AIProvider, env.AIBaseURL = "llamacpp", server.URL
	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)
	ask := func(message string, history ...map[string]string) (int, string, string) {
		model.set("", false)
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{"model": name, "scope": "general",
			"message": message, "history": history}, cookie)
		body := string(readAllClose(t, res))
		_, chats := model.seen()
		return res.StatusCode, body, strings.Join(chats, "\n")
	}
	if code, body, sent := ask(form); code != http.StatusUnprocessableEntity || !strings.Contains(body, typedPatientDataTH) || sent != "" {
		t.Errorf("pasted form = %d %.300s; sent %.300q", code, body, sent)
	}
	// The knowledge base's question box, and the step that chooses between the two, take no text with a line break at all.
	for _, path := range []string{"/api/v2/ai/route", "/api/v2/ai/kb/ask"} {
		model.set("", false)
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, path, map[string]any{"question": form}, cookie)
		body := string(readAllClose(t, res))
		if _, chats := model.seen(); res.StatusCode != http.StatusBadRequest || len(chats) != 0 {
			t.Errorf("%s pasted form = %d %.300s; %d chats", path, res.StatusCode, body, len(chats))
		}
	}
	if code, body, sent := ask("สรุปสั้นๆ ให้หน่อย", map[string]string{"role": "user", "content": form}); code != http.StatusOK || sent == "" || strings.Contains(sent, "ปอดอักเสบ") {
		t.Errorf("form as an earlier turn = %d %.300s; sent %.600q", code, body, sent)
	}
	for _, question := range []string{
		"ใบเคลมประกันสุขภาพปี 2569 ต้องมีการวินิจฉัยและแพทย์ผู้รักษาไหม",
		"ช่วยร่างแบบฟอร์มเคลม มีช่อง\n- ชื่อผู้เอาประกัน\n- การวินิจฉัย\n- วันที่เข้ารักษา\n- แพทย์ผู้รักษา",
	} {
		if code, body, sent := ask(question); code != http.StatusOK || sent == "" {
			t.Errorf("%q = %d %.300s", question, code, body)
		}
	}
}

func TestChatPhotoOfAClaimFormReachesNoChatModel(t *testing.T) {
	t.Parallel()
	const name = "qwen3.5:9b-q4_K_M"
	model := &photoModel{}
	server := httptest.NewServer(model.serve(name))
	defer server.Close()
	env := testEnv()
	env.AIProvider, env.AIBaseURL = "llamacpp", server.URL
	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)
	askAboutClaimPhoto(t, ts, client, cookie, model, name)

	// This route streams: neither the reasoning nor an answer cut off before its end shows the form.
	for _, stream := range []string{
		"data: " + d1Delta("reasoning_content", claimFormText) + "\n\ndata: " + d1Delta("content", "เอกสารหนึ่งหน้า") + "\n\ndata: [DONE]\n\n",
		"data: " + d1Delta("content", claimFormText) + "\n\n",
	} {
		model.set("", false)
		model.stream = stream
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{"model": name, "scope": "general",
			"message": "สรุปรูปนี้ให้หน่อย", "image_base64": makeValidPNGDataURL(32, 32)}, cookie)
		body := string(readAllClose(t, res))
		if _, chats := model.seen(); len(chats) == 0 || strings.Contains(body, "J18") {
			t.Errorf("streamed form = %d %.500s; %d chats", res.StatusCode, body, len(chats))
		}
	}
}

// A scan saved before the check must not come back through history, search or a chat that names it.
func TestStoredClaimScanIsHeldOnRead(t *testing.T) {
	t.Parallel()
	scan := map[string]any{"raw_text": claimFormText, "filename": "slip.png"}
	if !ocrResultHeld(scan) {
		t.Error("the stored claim form is shown")
	}
	if title, text := ocrRowSearchSummary(erpwire.Row{"result": scan}); title+text != "" {
		t.Errorf("the stored claim form reaches search and chat: %q %q", title, text)
	}
	if ocrResultHeld(map[string]any{"raw_text": "ร้านมะลิ ยอด 128.50 บาท", "filename": "slip.png"}) {
		t.Error("a receipt is held")
	}
}

func TestImageTextStepHoldsAClaimForm(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{"": "", "ร้านมะลิ 128.50": "tools", claimFormText: "refuse", "HN 651187": "refuse"} {
		if got := imageTextStep(text); got != want {
			t.Errorf("imageTextStep(%q) = %q, want %q", text, got, want)
		}
	}
}

// The same on Apple Silicon, where a photo has its own vision route. The runtime rule is process-wide, so it runs in a child.
func TestChatPhotoOfAClaimFormReachesNoMLXChatModel(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("Apple Silicon policy")
	}
	if os.Getenv("OBSERP_TEST_DIRECT_ONLY") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestChatPhotoOfAClaimFormReachesNoMLXChatModel$")
		cmd.Env = append(os.Environ(), "OBSERP_TEST_DIRECT_ONLY=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return
	}
	bundle.ApplyHostInferencePolicy()
	t.Setenv("OBSERP_LOCAL_MODELS", "1")
	model := &photoModel{}
	_, ts, client, cookie := setupMLXVisionDaemon(t, model.serve("mlx-community/Qwen3.8-27B-4bit"))
	askAboutClaimPhoto(t, ts, client, cookie, model, "")
}
