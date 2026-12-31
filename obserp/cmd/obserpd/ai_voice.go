package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/osjail"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

const asrMaxBytes = 8 << 20

// Test seams: the MLX speech path needs a trusted model, so tests swap these two.
var (
	speechRuntimeFor = (*daemonRuntime).localSpeechRuntime
	transcribeMLX    = (*datafactory.Store).TranscribeStaff
)

type speechRuntime struct {
	decoder, whisper, model string
	mlxModel                string // trusted MLX speech checkpoint on Apple Silicon
	mlxRepo                 string // catalog id of that checkpoint, named in the reply
}

// Apple Silicon transcribes only with the selected trusted checkpoint from the role plan.
// Elsewhere only the host operator selects a whisper.cpp model. The profile can use a
// sibling symlink to read-only weights without granting children access to ERP data.
func (rt *daemonRuntime) localSpeechRuntime(ctx context.Context) (speechRuntime, string) {
	var s speechRuntime
	if bundle.CheckLocalModels() != nil {
		return s, "local_models_disabled"
	}
	if rt.mobileMode || runtime.GOOS != "darwin" || !filepath.IsAbs(rt.dataDir) {
		return s, "mac_speech_host_required"
	}
	audioDir := filepath.Join(os.Getenv("OBSERP_BUNDLE"), "audio")
	helper := func(name string) string {
		for _, dir := range []string{audioDir, "/opt/homebrew/bin", "/usr/local/bin"} {
			if filepath.IsAbs(dir) {
				if p, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
					return p
				}
			}
		}
		return ""
	}
	if bundle.DirectMLXOnly() {
		route := rt.routeRole(ctx, "asr", true)
		if !route.Served {
			return s, route.Reason
		}
		s.mlxRepo = route.Model
		if s.mlxModel, s.decoder = route.backend.ModelPath, helper("ffmpeg"); s.decoder == "" {
			return s, "local_speech_helpers_required"
		}
		return s, ""
	}
	model := os.Getenv("OBSERP_WHISPER_MODEL")
	if model == "" {
		model = rt.dataDir + ".asr.bin"
	}
	if !filepath.IsAbs(model) {
		return s, "multilingual_whisper_model_required"
	}
	s.model, _ = filepath.EvalSymlinks(model)
	// ggml multilingual Whisper vocabularies include a language token for Thai.
	// Refuse English-only and incompatible checkpoints before processing audio.
	info, err := os.Stat(s.model)
	if err != nil || !info.Mode().IsRegular() {
		return s, "multilingual_whisper_model_required"
	}
	file, err := os.Open(s.model)
	if err != nil {
		return s, "multilingual_whisper_model_required"
	}
	var header [8]byte
	_, err = io.ReadFull(file, header[:])
	file.Close()
	vocab := binary.LittleEndian.Uint32(header[4:])
	if err != nil || string(header[:4]) != "lmgg" || (vocab != 51865 && vocab != 51866) {
		return s, "multilingual_whisper_model_required"
	}
	s.decoder, s.whisper = helper("ffmpeg"), helper("whisper-cli")
	if s.decoder == "" || s.whisper == "" {
		return s, "local_speech_helpers_required"
	}
	return s, ""
}

const kbAskPath = "/api/v2/ai/kb/ask"

// handleVoiceTranscribe turns Thai speech into text on this Mac, then routes it:
// questions go to the KB assistant in-process; ERP commands come back as an intent only.
// Audio is never stored: the temp clip is removed before the response is written.
func (rt *daemonRuntime) handleVoiceTranscribe(nowFn func() time.Time, routes map[string]http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		now := nowFn()
		ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
		if !ok {
			return
		}
		if err := actor.AuthorizeModule("assistant", "access", now); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		// One line per upload so a failed recording leaves a trace: sizes, type and outcome only, never audio or text.
		upload := &countingBody{ReadCloser: r.Body}
		r.Body = upload
		status, result := 0, ""
		defer func() {
			if status != 0 {
				log.Printf("obserpd voice: upload bytes=%d declared=%d type=%q status=%d result=%s",
					upload.n, r.ContentLength, r.Header.Get("Content-Type"), status, result)
			}
		}()
		fail := func(code int, reason string) {
			status, result = code, reason
			body := map[string]string{"error": reason}
			if reason == "ai_busy" {
				body["message"] = aiBusyMessageTH
			}
			rpcutil.WriteJSON(w, code, body)
		}
		s, reason := speechRuntimeFor(rt, ctx)
		if reason == "local_models_disabled" {
			fail(http.StatusForbidden, reason)
			return
		}
		media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		var demuxer, codecs string
		switch media {
		case "audio/wav", "audio/x-wav", "audio/wave":
			demuxer, codecs = "wav", "pcm_s16le,pcm_s24le,pcm_s32le,pcm_f32le,pcm_u8"
		case "audio/mp4", "audio/x-m4a", "audio/m4a":
			demuxer, codecs = "mov", "aac"
		case "audio/webm":
			demuxer, codecs = "matroska", "opus"
		default:
			fail(http.StatusUnsupportedMediaType, "unsupported_audio")
			return
		}
		if reason != "" {
			fail(http.StatusServiceUnavailable, "asr_unavailable")
			return
		}
		if r.ContentLength > asrMaxBytes {
			fail(http.StatusRequestEntityTooLarge, "audio_too_large")
			return
		}
		started := time.Now()
		text, durationMs, st, code := rt.transcribeThai(ctx, actor.UserID(), w, r, s, demuxer, codecs)
		if code != "" {
			fail(st, code)
			return
		}
		// A transcript that carries patient data is not returned, routed to kb/ask or logged.
		if phiguard.Check(phiguard.Field{Name: "transcript", Text: text, Spoken: true}) != nil {
			fail(http.StatusUnprocessableEntity, "patient_data_blocked")
			return
		}
		out := map[string]any{"text": text, "language": "th", "audio_stored": false,
			"timing_ms": map[string]int64{"asr": time.Since(started).Milliseconds()}}
		if s.mlxRepo != "" {
			out["model"] = s.mlxRepo
		}
		// Route like the same text typed (ui/src/lib/aiChat.ts routeQuestion): the chat's visible mode wins.
		mode := r.URL.Query().Get("mode")
		if mode == "dictate" {
			status, result = http.StatusOK, mode
			rpcutil.WriteJSON(w, status, map[string]any{
				"transcript": text, "text": text, "mode": mode, "duration_ms": durationMs,
				"model": s.mlxRepo, "timing_ms": out["timing_ms"],
			})
			return
		}
		if mode == "transcribe" {
			out["transcript"] = text
			out["duration_ms"] = durationMs
			out["route"] = "transcribe"
			status, result = http.StatusOK, "transcribe"
			rpcutil.WriteJSON(w, http.StatusOK, out)
			return
		}
		if verb := voiceCommandVerb(text); mode == "erp" || mode != "kb" && (verb != "" || asksForERPData(text) || rt.kbAsksForAction(ctx, actor, text)) {
			out["route"], out["intent"] = "erp_command", map[string]string{"kind": "erp_command", "verb": verb, "text": text}
			status, result = http.StatusOK, "erp_command"
			rpcutil.WriteJSON(w, http.StatusOK, out)
			return
		}
		out["route"] = "kb_ask"
		status, result = http.StatusOK, "kb_ask"
		kb := routes[kbAskPath]
		if kb == nil {
			out["kb_status"] = http.StatusNotFound
			rpcutil.WriteJSON(w, http.StatusOK, out)
			return
		}
		body, _ := json.Marshal(kbAskRequest{
			Question: text, VoiceInput: true,
			ConversationID: r.URL.Query().Get("conversation_id"), BranchID: r.URL.Query().Get("branch_id"),
		})
		// Same session, same process: kb/ask re-checks the caller's own grants and article ACLs.
		sub := r.Clone(r.Context())
		sub.URL = &url.URL{Path: kbAskPath}
		sub.RequestURI = kbAskPath
		sub.Header.Set("Content-Type", "application/json")
		sub.Body, sub.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
		rec := httptest.NewRecorder()
		kbStarted := time.Now()
		kb.ServeHTTP(rec, sub)
		out["timing_ms"].(map[string]int64)["kb"] = time.Since(kbStarted).Milliseconds()
		out["kb_status"] = rec.Code
		if rec.Code == http.StatusOK && json.Valid(rec.Body.Bytes()) {
			out["kb"] = json.RawMessage(rec.Body.Bytes())
		}
		rpcutil.WriteJSON(w, http.StatusOK, out)
	}
}

// transcribeThai returns the transcript and audio duration in ms, or an HTTP status and error code.
func (rt *daemonRuntime) transcribeThai(ctx context.Context, user string, w http.ResponseWriter, r *http.Request, s speechRuntime, demuxer, codecs string) (string, int64, int, string) {
	dir, err := os.MkdirTemp("", "obserp-speech-*")
	if err != nil {
		return "", 0, http.StatusServiceUnavailable, "asr_unavailable"
	}
	defer os.RemoveAll(dir)
	input, err := os.CreateTemp(dir, "clip-*")
	if err != nil {
		return "", 0, http.StatusServiceUnavailable, "asr_unavailable"
	}
	defer input.Close()
	_ = os.Remove(input.Name()) // Only the open descriptor is needed on macOS.
	reader := http.NewResponseController(w)
	_ = reader.SetReadDeadline(time.Now().Add(30 * time.Second))
	n, err := io.Copy(input, io.LimitReader(r.Body, asrMaxBytes+1))
	_ = reader.SetReadDeadline(time.Time{})
	if n > asrMaxBytes {
		return "", 0, http.StatusRequestEntityTooLarge, "audio_too_large"
	}
	if err != nil || n == 0 {
		return "", 0, http.StatusUnprocessableEntity, "invalid_audio"
	}
	if _, err := input.Seek(0, io.SeekStart); err != nil {
		return "", 0, http.StatusServiceUnavailable, "asr_unavailable"
	}
	// The clip waits for whisper instead of a 429; past the queue cap it gets ai_busy (D5 part 4).
	release, err := rt.asrSeats.acquire(ctx, user, aiSeatASR, "", nil)
	if err != nil {
		if code, _, busy := modelLoadRefused(err); busy {
			return "", 0, http.StatusServiceUnavailable, code
		}
		return "", 0, http.StatusServiceUnavailable, "asr_unavailable"
	}
	defer release()
	wav := filepath.Join(dir, "speech.wav")
	// The jail also blocks non-loopback network, so neither helper can send audio out.
	jail := osjail.Policy{DenyPaths: []string{rt.dataDir, rt.dataDir + ".secrets"}}
	if s.model != "" {
		jail.ReadOnlyPaths = []string{s.model}
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	// A seekable descriptor handles trailing MP4 indexes. No input protocol
	// can open another file or a network URL. Discard container metadata.
	// Decode one extra second to reject (rather than truncate) overlong input.
	// WebKit's MediaRecorder WebM repeats timestamp 0 on its first Opus packets, which
	// -xerror turns into a fatal non-monotonic DTS; PCM needs no source timestamps, so
	// asetpts renumbers them by sample count.
	decode, err := osjail.Command(ctx, jail, s.decoder, "-nostdin", "-v", "error", "-xerror",
		"-max_alloc", "33554432", "-threads", "1", "-protocol_whitelist", "fd",
		"-f", demuxer, "-codec_whitelist", codecs, "-i", "fd:", "-map", "0:a:0",
		"-af", "asetpts=N/SR/TB",
		"-t", "61", "-fs", "2048000", "-map_metadata", "-1", "-ac", "1", "-ar", "16000",
		"-bitexact", "-c:a", "pcm_s16le", "-f", "wav", wav)
	if err != nil {
		return "", 0, http.StatusServiceUnavailable, "asr_unavailable"
	}
	decode.Env = []string{"PATH=/usr/bin:/bin", "TMPDIR=" + dir}
	decode.Stdin = input
	var stderr bytes.Buffer
	decode.Stderr = &stderr
	if err := decode.Run(); err != nil {
		log.Printf("obserpd voice: decode failed: %v: %.300s", err, strings.TrimSpace(stderr.String()))
		return "", 0, http.StatusUnprocessableEntity, "invalid_audio"
	}
	pcm, err := os.ReadFile(wav)
	// FFmpeg's bitexact mono PCM16 WAV has a canonical 44-byte header.
	if err != nil || len(pcm) <= 44 || string(pcm[36:40]) != "data" {
		return "", 0, http.StatusUnprocessableEntity, "invalid_audio"
	}
	if len(pcm)-44 > 60*16000*2 {
		return "", 0, http.StatusRequestEntityTooLarge, "audio_too_large"
	}
	if !audiblePCM(pcm[44:]) {
		return "", 0, http.StatusUnprocessableEntity, "no_speech"
	}
	durationMs := int64(len(pcm)-44) * 1000 / (16000 * 2)
	var out []byte
	if s.mlxModel != "" {
		var transcript string
		// The worker reads the samples after the 44-byte header and ignores its stale size fields.
		transcript, err = transcribeMLX(rt.dataFactory, ctx, s.mlxRepo, s.mlxModel, pcm[:44+speechEnd(pcm[44:])], "th", jail)
		if errors.Is(err, phiguard.ErrBlocked) {
			return "", 0, http.StatusUnprocessableEntity, "patient_data_blocked"
		}
		log.Printf("obserpd voice: asr model %s ok=%t err=%v", filepath.Base(s.mlxModel), err == nil, err)
		out = []byte(thaiSpokenNumbersToDigits(transcript))
	} else {
		cmd, cmdErr := osjail.Command(ctx, jail, s.whisper, "-m", s.model, "-l", "th", "-np", "-nt", "-sns", "-f", wav)
		if cmdErr != nil {
			return "", 0, http.StatusServiceUnavailable, "asr_unavailable"
		}
		cmd.Env = decode.Env
		out, err = cmd.Output()
	}
	if code, _, refused := modelLoadRefused(err); refused {
		return "", 0, http.StatusServiceUnavailable, code
	}
	if err != nil {
		return "", 0, http.StatusServiceUnavailable, "asr_unavailable"
	}
	text := thaiMonthNames(strings.TrimSpace(string(out)))
	if text == "" {
		return "", 0, http.StatusUnprocessableEntity, "no_speech"
	}
	return text, durationMs, 0, ""
}

var (
	// A question marker anywhere wins: "สร้างใบแจ้งหนี้ยังไง" is a how-to for the KB.
	thaiQuestionMarkers = []string{"?", "ไหม", "มั้ย", "หรือไม่", "หรือเปล่า", "อะไร", "อย่างไร", "ยังไง", "เท่าไร", "เท่าไหร่", "กี่", "ไหน", "เมื่อไร", "เมื่อไหร่", "ทำไม", "ใคร"}
	thaiPolitePrefixes  = []string{"กรุณา", "รบกวน", "ช่วย", "ขอ"}
	thaiCommandVerbs    = []string{
		"สร้าง", "เพิ่ม", "ลบ", "แก้ไข", "อนุมัติ", "บันทึก", "ออกใบ", "เปิดใบ", "ยกเลิก", "ส่ง", "แสดง", "ดู", "ค้นหา", "พิมพ์", "โอน", "จ่าย",
		"เปิดตั๋ว", "เปิดเคส", "เปิดงาน", "เปิดเรื่อง",
		"แจ้งซ่อม", "แจ้งปัญหา", "แจ้งเสีย", "แจ้งเรื่อง", "รายงานปัญหา", "รายงานเสีย", "ซ่อม",
		"ยื่น", "ลาป่วย", "ลาพักร้อน", "ลากิจ", "ลางาน", "ลาคลอด",
		"สั่งซื้อ", "สั่งของ", "จัดซื้อ", "ซื้อ", "เบิก",
	}
	// Same lists as ui/src/lib/aiChat.ts asksForErpData: live ERP figures, stock lots, reorder status or documents.
	thaiERPDataTerms = []string{
		"เงินสด", "รายได้", "ลูกหนี้", "เจ้าหนี้", "ยอดขาย", "ยอดค้าง", "ค้างชำระ", "ใบแจ้งหนี้", "บิลค้าง",
		"กำไร", "ขาดทุน", "สรุปการเงิน", "งบการเงิน", "กระแสเงินสด", "ใบเสนอราคา", "ใบสำคัญจ่าย",
		"รายการเบิก", "ใบสั่งซื้อ", "ใบขอซื้อ", "รออนุมัติ", "สินค้าคงคลัง", "สต็อก", "คลังสินค้า", "คงคลัง",
		"ในคลัง", "ยอดคงเหลือ", "จำนวนคงเหลือ", "ล็อต", "ใกล้หมดอายุ", "หมดอายุ", "จุดสั่งซื้อ", "ต่ำกว่าขั้นต่ำ",
		"ต่ำกว่าเกณฑ์", "ใกล้หมด", "ขาดสต็อก",
	}
	// ASR writes a spoken "INV-2026-0042" as "INV 2022" or "INV2026", so a digit may follow a space or nothing.
	thaiERPCodePattern = regexp.MustCompile(`(?i)\b(?:INV|EXP|PO|QT|LOT|DRG|SUP|MED|WH)(?:-[A-Z0-9-]+|\s?\d[0-9-]*)\b`)
	thaiHowToMarkers   = []string{"อย่างไร", "ยังไง", "วิธี", "ขั้นตอน", "นโยบาย", "ระเบียบ", "สิทธิ", "แนวทาง"}
)

// asksForERPData reports a question about the company's live ERP figures, stock lots, reorder status or documents.
func asksForERPData(text string) bool {
	// "เป็นอย่างไร" asks how the figures look, not how to do something; ประสิทธิ (efficiency) is not สิทธิ (a right).
	asked := strings.NewReplacer("เป็นอย่างไร", "", "เป็นยังไง", "", "ประสิทธิ", "").Replace(text)
	if slices.ContainsFunc(thaiHowToMarkers, func(m string) bool { return strings.Contains(asked, m) }) {
		return false
	}
	check := strings.ReplaceAll(text, "เงินสดย่อย", "")
	return slices.ContainsFunc(thaiERPDataTerms, func(t string) bool { return strings.Contains(check, t) }) ||
		thaiERPCodePattern.MatchString(text)
}

// voiceCommandVerb returns the leading ERP verb of an imperative, or "" for a question.
// shortcut: keyword rules, not a classifier; swap for the chat planner if misroutes show up.
func voiceCommandVerb(text string) string {
	for _, m := range thaiQuestionMarkers {
		if strings.Contains(text, m) {
			return ""
		}
	}
	t := strings.TrimSpace(text)
	for _, p := range thaiPolitePrefixes {
		t = strings.TrimSpace(strings.TrimPrefix(t, p))
	}
	for _, v := range thaiCommandVerbs {
		if strings.HasPrefix(t, v) {
			return v
		}
	}
	return ""
}

// A silent or noise-only recording must not reach Whisper, which invents text for it (on
// 2026-12-06 a near-silent clip came back as "มีการใช้ในภาพยนตร์เรื่อง The Last Samurai").
// Speech needs about 200 ms of 20 ms frames above -45 dBFS RMS that also stand 6 dB over the
// clip's own quiet floor (its 10th-percentile frame). Speech, even unbroken, swings about 10 dB
// between syllables; steady room or fan noise stays within about 1 dB.
func audiblePCM(pcm []byte) bool {
	const speechFrames = 10
	power, need := framePower(pcm)
	if len(power) < speechFrames {
		return false
	}
	loud := 0
	for _, p := range power {
		if p >= need {
			loud++
		}
	}
	return loud >= speechFrames
}

var thaiNumberWords = []struct {
	word  string
	value int64 // digits 0-9; multipliers 10..1e6
}{
	{"ศูนย์", 0}, {"หนึ่ง", 1}, {"เอ็ด", 1}, {"ยี่", 2}, {"สอง", 2}, {"สาม", 3}, {"สี่", 4}, {"ห้า", 5}, {"หก", 6},
	{"เจ็ด", 7}, {"แปด", 8}, {"เก้า", 9}, {"สิบ", 10}, {"ร้อย", 100}, {"พัน", 1000}, {"หมื่น", 1e4}, {"แสน", 1e5}, {"ล้าน", 1e6},
}

// thaiDigitBeforeUnit turns a lone spoken digit before a counting unit into a numeral ("สามวัน" -> "3วัน");
// without the unit the word stays, since "สาม" also starts words such as "สามารถ".
var thaiDigitBeforeUnit = regexp.MustCompile(`(หนึ่ง|สอง|สาม|สี่|ห้า|หก|เจ็ด|แปด|เก้า)(\s?)(วัน|เดือน|ปี|ชั่วโมง|นาที|คน|ครั้ง|บาท|ถุง|ชิ้น|เท่า|โมง)`)

// thaiBranchNumber turns a spoken branch number into the numeral the KB uses ("สาขาสอง" -> "สาขา2",
// colloquial "สาขานึง" -> "สาขา1"). The optional tail matches สามารถ, a count of branches (แห่ง) or
// a larger amount, which are left for the run rewrite below.
var thaiBranchNumber = regexp.MustCompile(`(สาขา\s?)(หนึ่ง|นึง|สอง|สาม|สี่|ห้า|หก|เจ็ด|แปด|เก้า)(ารถ|\s?แห่ง|สิบ|ร้อย|พัน|หมื่น|แสน|ล้าน)?`)

// thaiSpokenNumbersToDigits rewrites spelled-out amounts ("หนึ่งพันสองร้อยห้าสิบ" -> "1250") the
// way whisper.cpp prints them. Only runs of two or more number words that include a multiplier
// are rewritten, so ordinary words that start with one (สามารถ, เก้าอี้, ร้อยละ, สองสาม) stay text.
func thaiSpokenNumbersToDigits(text string) string {
	var out strings.Builder
	for i := 0; i < len(text); {
		var values []int64
		j := i
		for matched := true; matched; {
			matched = false
			for _, w := range thaiNumberWords {
				if strings.HasPrefix(text[j:], w.word) {
					values, j, matched = append(values, w.value), j+len(w.word), true
					break
				}
			}
		}
		if len(values) < 2 || !slices.ContainsFunc(values, func(v int64) bool { return v >= 10 }) {
			_, size := utf8.DecodeRuneInString(text[i:])
			out.WriteString(text[i : i+size])
			i += size
			continue
		}
		var total, group, digit int64
		for _, v := range values {
			switch {
			case v < 10:
				digit = v
			case v == 1e6:
				total, group, digit = (total+group+digit)*v, 0, 0
			default:
				group += max(digit, 1) * v
				digit = 0
			}
		}
		out.WriteString(strconv.FormatInt(total+group+digit, 10))
		i = j
	}
	// Lone digits go after the runs, or "ยี่สิบห้าบาท" reads as "ยี่สิบ" + "5บาท" = "205บาท".
	text = out.String()
	text = thaiDigitBeforeUnit.ReplaceAllStringFunc(text, func(m string) string {
		for i, w := range []string{"หนึ่ง", "สอง", "สาม", "สี่", "ห้า", "หก", "เจ็ด", "แปด", "เก้า"} {
			if strings.HasPrefix(m, w) {
				return strconv.Itoa(i+1) + strings.TrimPrefix(m, w)
			}
		}
		return m
	})
	text = thaiBranchNumber.ReplaceAllStringFunc(text, func(m string) string {
		p := thaiBranchNumber.FindStringSubmatch(m)
		if p[3] != "" {
			return m
		}
		// นึง is not in the list, so its index -1 lifts to 1.
		return p[1] + strconv.Itoa(max(1, slices.Index([]string{"หนึ่ง", "สอง", "สาม", "สี่", "ห้า", "หก", "เจ็ด", "แปด", "เก้า"}, p[2])+1))
	})
	return text
}

var thaiMonths = [][]rune{
	[]rune("มกราคม"), []rune("กุมภาพันธ์"), []rune("มีนาคม"), []rune("เมษายน"), []rune("พฤษภาคม"), []rune("มิถุนายน"),
	[]rune("กรกฎาคม"), []rune("สิงหาคม"), []rune("กันยายน"), []rune("ตุลาคม"), []rune("พฤศจิกายน"), []rune("ธันวาคม"),
}

// thaiMonthNames repairs misspelled full month names in a transcript ("มีถุนายน" -> "มิถุนายน",
// "กุมภาพัน" -> "กุมภาพันธ์") so date filters match. A run counts as a month when it starts with
// the month's first letter and is within 1 edit (2 for names of 8+ letters); abbreviations such
// as "มี.ค." or "เมษา" are too far off and stay as spoken.
func thaiMonthNames(text string) string {
	r := []rune(text)
	var out []rune
	for i := 0; i < len(r); {
		bestLen, bestName, bestDist := 0, []rune(nil), 99
		for _, name := range thaiMonths {
			if r[i] != name[0] {
				continue
			}
			d := 1
			if len(name) >= 8 {
				d = 2
			}
			for l := len(name) - d; l <= len(name)+d && i+l <= len(r); l++ {
				// Never end inside a letter's vowel or tone marks.
				if i+l < len(r) && unicode.Is(unicode.Mn, r[i+l]) {
					continue
				}
				if dist := runeEdits(r[i:i+l], name); dist <= d && dist < bestDist {
					bestLen, bestName, bestDist = l, name, dist
				}
			}
		}
		if bestName == nil {
			out = append(out, r[i])
			i++
			continue
		}
		out = append(out, bestName...)
		i += bestLen
	}
	return string(out)
}

func runeEdits(a, b []rune) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := []int{i}
		for j := 1; j <= len(b); j++ {
			cur = append(cur, min(prev[j]+1, cur[j-1]+1, prev[j-1]+boolInt(a[i-1] != b[j-1])))
		}
		prev = cur
	}
	return prev[len(b)]
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// countingBody counts the uploaded bytes the handler actually read.
type countingBody struct {
	io.ReadCloser
	n int64
}

func (b *countingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.n += int64(n)
	return n, err
}

// framePower returns the mean square of each 20 ms frame of 16 kHz PCM16 and the power a frame needs
// to count as speech: -45 dBFS, or 6 dB over the quietest tenth of the clip (the room's floor).
func framePower(pcm []byte) (power []int64, need int64) {
	const samples = 320
	for ; len(pcm) >= 2*samples; pcm = pcm[2*samples:] {
		var energy int64
		for i := 0; i < 2*samples; i += 2 {
			v := int64(int16(binary.LittleEndian.Uint16(pcm[i:])))
			energy += v * v
		}
		power = append(power, energy/samples)
	}
	if len(power) == 0 {
		return nil, 0
	}
	sorted := slices.Clone(power)
	slices.Sort(sorted)
	return power, max(int64(184*184), sorted[len(sorted)/10]*4) // +6 dB is x4 in power
}

// speechEnd is the byte length of pcm up to 0.6 s after its last speech frame. Whisper loops
// ("ก็คือคือคือ…") on long quiet tails, such as a recording left running to the 55 s limit.
func speechEnd(pcm []byte) int {
	const frame, keep = 640, 30 // bytes per 20 ms frame; 30 frames = 0.6 s
	power, need := framePower(pcm)
	for i := len(power) - 1; i >= 0; i-- {
		if power[i] >= need {
			return min(len(pcm), (i+1+keep)*frame)
		}
	}
	return len(pcm)
}
