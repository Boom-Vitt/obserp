package datafactory

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func d3ePNG(t *testing.T) []byte { return d3eImage(t, false, 0) }

// d3eImage is a real 4×4 image of one grey shade, as PNG or JPEG: the store decodes what it is given.
func d3eImage(t *testing.T, jpg bool, shade uint8) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 4, 4))
	for i := range img.Pix {
		img.Pix[i] = shade
	}
	var buf bytes.Buffer
	err := png.Encode(&buf, img)
	if jpg {
		buf.Reset()
		err = jpeg.Encode(&buf, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// d3eAPNG marks a still PNG as an animation with an acTL chunk after IHDR; its first frame still decodes.
func d3eAPNG(t *testing.T) []byte {
	raw := d3ePNG(t)
	body := []byte("acTL\x00\x00\x00\x02\x00\x00\x00\x00")
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(body)-4))
	chunk = binary.BigEndian.AppendUint32(append(chunk, body...), crc32.ChecksumIEEE(body))
	const ihdrEnd = 8 + 4 + 4 + 13 + 4
	return append(append(append([]byte{}, raw[:ihdrEnd]...), chunk...), raw[ihdrEnd:]...)
}

func d3eGIF(t *testing.T, frames int) []byte {
	t.Helper()
	g := &gif.GIF{}
	for i := 0; i < frames; i++ {
		g.Image = append(g.Image, image.NewPaletted(image.Rect(0, 0, 4, 4), color.Palette{color.White, color.Black}))
		g.Delay = append(g.Delay, 10)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func d3eTurn(raw []byte) []ParsedMessage {
	return []ParsedMessage{{Role: "user", Text: "ดูสลิปนี้", Media: []PastedMedia{{MediaType: "image/png", Data: base64.StdEncoding.EncodeToString(raw)}}}}
}

// D3e (Codex): the declared type was trusted, so a GIF labelled PNG was stored whole once OCR read its first frame,
// an animation was dropped before its first frame's patient number could hold the turn,
// and bytes OCR never reads (after the image's end) were stored with it.
func TestMediaIsScreenedAsItsRealFrames(t *testing.T) {
	d3RequireGated(t, d3HN)
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	ocr := "ใบเสร็จ 50 บาท"
	var read [][]byte
	store.ReadMedia = func(_ context.Context, _ string, raw []byte) (string, bool) {
		read = append(read, raw)
		return ocr, true
	}

	if n, notSaved, err := store.saveLocked(context.Background(), "claude-code", "gif", d3eTurn(d3eGIF(t, 2))); err != nil || n != 1 || notSaved != 1 || len(mediaFiles(t, store)) != 0 {
		t.Fatalf("GIF labelled PNG: n=%d notSaved=%d err=%v files=%v", n, notSaved, err, mediaFiles(t, store))
	}
	ocr = "ใบเสร็จ " + d3HN
	if _, _, err := store.saveLocked(context.Background(), "claude-code", "apng", d3eTurn(d3eAPNG(t))); !IsHeldPatientData(err) {
		t.Fatalf("animation with a patient number on frame one: err = %v", err)
	}

	ocr, read = "ใบเสร็จ 50 บาท", nil
	tail := append(d3ePNG(t), []byte(d3HN)...)
	if n, notSaved, err := store.saveLocked(context.Background(), "claude-code", "png", d3eTurn(tail)); err != nil || n != 1 || notSaved != 0 || len(mediaFiles(t, store)) != 1 {
		t.Fatalf("clean still PNG: n=%d notSaved=%d err=%v files=%v", n, notSaved, err, mediaFiles(t, store))
	}
	stored, err := os.ReadFile(mediaFiles(t, store)[0])
	if err != nil || len(read) != 1 || !bytes.Equal(stored, read[0]) || bytes.Contains(stored, []byte("651187")) {
		t.Fatalf("stored bytes are not the screened frame: err=%v reads=%d", err, len(read))
	}
}

// D3e (Codex): the manifest alias was screened, but the resolved path it points at was saved in the index.
func TestOCRIndexScreensTheResolvedManifestPath(t *testing.T) {
	d3RequireGated(t, d3HN)
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	dir := filepath.Join(safeTempDir(t), "slips")
	ocrFolder(t, dir)
	if err := os.Rename(filepath.Join(dir, "manifest.jsonl"), filepath.Join(dir, d3HN+".jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(d3HN+".jsonl", filepath.Join(dir, "clean.jsonl")); err != nil {
		t.Fatal(err)
	}
	ocrFolder(t, dir) // a clean manifest too, so an index is written
	res, err := store.AddOCR(dir)
	if err != nil {
		t.Fatal(err)
	}
	if index, _ := os.ReadFile(res.OutputFile); strings.Contains(string(index), "651187") {
		t.Fatalf("index keeps the patient file name: %s", index)
	}
}

// D3e (Codex): the model name, timestamp and source are stored with every row but were not screened.
func TestEveryStoredTurnFieldIsScreened(t *testing.T) {
	d3RequireGated(t, d3HN)
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	hn := d3HN
	for name, m := range map[string]ParsedMessage{
		"model": {Role: "assistant", Text: "ยอดขาย 1,200 บาท", Model: &hn},
		"ts":    {Role: "user", Text: "สรุปยอดขาย", TS: &hn},
	} {
		if _, _, err := store.saveLocked(context.Background(), "claude-code", name, []ParsedMessage{m}); !IsHeldPatientData(err) {
			t.Fatalf("patient %s: err = %v", name, err)
		}
	}
	if _, _, err := store.saveLocked(context.Background(), d3HN, "src", []ParsedMessage{{Role: "user", Text: "สรุปยอดขาย"}}); !IsHeldPatientData(err) {
		t.Fatalf("patient source: err = %v", err)
	}
	if _, err := store.Log("mcp", "สรุปยอดขาย", "1,200 บาท", d3HN); err == nil {
		t.Fatal("Log stored a patient model name")
	}
	if _, err := store.Log(d3HN, "สรุปยอดขาย", "1,200 บาท", "m"); err == nil {
		t.Fatal("Log stored a patient source")
	}
	if files, _ := filepath.Glob(filepath.Join(store.SessionsDir(), "*", "*")); len(files) != 0 {
		t.Fatalf("held turns left files: %v", files)
	}
}

// D3e (Codex): a role's domain, base model, id and keywords are stored but only its name and prompts were screened.
func TestEveryStoredRoleFieldIsScreened(t *testing.T) {
	d3RequireGated(t, d3HN)
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	ctx := context.Background()
	for name, in := range map[string]CreateRoleInput{
		"domain":  {Name: "ผู้ช่วยขาย", SystemPrompt: "ตอบเรื่องบัญชี", Domain: d3HN},
		"base":    {Name: "ผู้ช่วยขาย", SystemPrompt: "ตอบเรื่องบัญชี", BaseModel: d3HN},
		"id":      {ID: d3HN, Name: "ผู้ช่วยขาย", SystemPrompt: "ตอบเรื่องบัญชี"},
		"keyword": {Name: "ผู้ช่วยขาย", SystemPrompt: "ตอบเรื่องบัญชี", FilterKeywords: []string{d3HN}},
	} {
		if role, err := store.UpsertBotRole(ctx, in); err == nil {
			t.Fatalf("patient %s stored as role %+v", name, role)
		}
	}
}

// D3e (Codex): each pasted image had its own two-minute read under the store lock, so one sweep could hold
// it for minutes per image. One deadline now covers the whole sweep; images it leaves unread are not stored.
func TestMediaScreeningSharesOneDeadline(t *testing.T) {
	old := mediaScreenBudget
	mediaScreenBudget = 50 * time.Millisecond
	defer func() { mediaScreenBudget = old }()
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	reads := 0
	store.ReadMedia = func(ctx context.Context, _ string, _ []byte) (string, bool) {
		reads++
		<-ctx.Done() // a reader that never finishes on its own
		return "", false
	}
	var turns []ParsedMessage
	for i := 0; i < 4; i++ {
		turns = append(turns, d3eTurn(d3eImage(t, false, uint8(i*40)))...)
	}
	start := time.Now()
	_, err := store.Save("claude-code", "slow", turns)
	if took := time.Since(start); err != nil || reads != 1 || took > 5*time.Second || len(mediaFiles(t, store)) != 0 {
		t.Fatalf("err=%v reads=%d took=%v files=%v", err, reads, took, mediaFiles(t, store))
	}
}
