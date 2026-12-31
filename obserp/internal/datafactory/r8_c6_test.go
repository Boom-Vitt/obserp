package datafactory

import (
	"context"
	"encoding/json"
	"testing"
)

// R8 class 6 (Codex r8: an image plus a distinct metadata PDF was counted as one unsaved file): every distinct
// file of a web export message is counted for the Thai notice on its own. A ChatGPT attachment is the same file
// as a part only when its id is the part's asset pointer; anything unmatched counts by itself. Run through every
// parser that merges media and attachments (ChatGPT, Claude.ai), by saveLocked and by ImportBytes.
func TestR8EachDistinctFileCounted(t *testing.T) {
	img := func(ptr string) any {
		p := map[string]any{"content_type": "image_asset_pointer"}
		if ptr != "" {
			p["asset_pointer"] = ptr
		}
		return p
	}
	att := func(id, name string) any {
		a := map[string]any{"name": name}
		if id != "" {
			a["id"] = id
		}
		return a
	}
	chatgpt := func(parts []any, atts ...any) map[string]any {
		msg := map[string]any{"author": map[string]any{"role": "user"}, "create_time": 1.0,
			"content": map[string]any{"content_type": "multimodal_text", "parts": append([]any{"ดูไฟล์นี้"}, parts...)}}
		if atts != nil {
			msg["metadata"] = map[string]any{"attachments": atts}
		}
		return map[string]any{"conversation_id": "c1", "mapping": map[string]any{"n1": map[string]any{"message": msg}}}
	}
	claudeAI := func(m map[string]any) map[string]any {
		m["sender"], m["created_at"], m["text"] = "human", "2026-12-01T00:00:00Z", "ดูไฟล์นี้"
		return map[string]any{"uuid": "c2", "chat_messages": []any{m}}
	}
	for _, c := range []struct {
		name string
		conv map[string]any
		want int
	}{
		// distinct files: each counts
		{"image and a distinct pdf", chatgpt([]any{img("file-service://file-a")}, att("file-b", "HN-651187.pdf")), 2},
		{"image and two distinct files", chatgpt([]any{img("file-service://file-a")}, att("file-a", "a.png"), att("file-b", "b.pdf"), att("file-c", "c.csv")), 3},
		{"audio and a distinct pdf", chatgpt([]any{map[string]any{"content_type": "audio_asset_pointer", "asset_pointer": "sediment://file_a"}}, att("file_b", "b.pdf")), 2},
		{"image with no pointer and an attachment", chatgpt([]any{img("")}, att("file-a", "a.png")), 2},
		{"image and an attachment with no id", chatgpt([]any{img("file-service://file-a")}, att("", "b.pdf")), 2},
		{"two attachments with no id", chatgpt(nil, att("", "a.pdf"), att("", "b.pdf")), 2},
		{"attachment not an object", chatgpt([]any{img("file-service://file-a")}, "file-a"), 2},
		// the same file shown twice: counted once
		{"image and its attachment", chatgpt([]any{img("file-service://file-a")}, att("file-a", "a.png")), 1},
		{"sediment image and its attachment", chatgpt([]any{img("sediment://file_00ab")}, att("file_00ab", "a.png")), 1},
		{"two images and their attachments", chatgpt([]any{img("file-service://file-a"), img("file-service://file-b")}, att("file-b", "b.png"), att("file-a", "a.png")), 2},
		{"attachment listed twice", chatgpt(nil, att("file-a", "a.pdf"), att("file-a", "a.pdf")), 1},
		{"image only", chatgpt([]any{img("file-service://file-a")}), 1},
		{"text only", chatgpt(nil), 0},
		{"claude.ai attachment, files and content image", claudeAI(map[string]any{
			"attachments": []any{map[string]any{"file_name": "slip.txt", "extracted_content": "x"}},
			"files":       []any{map[string]any{"file_name": "a.png"}, map[string]any{"file_name": "a.png"}},
			"content":     []any{map[string]any{"type": "text", "text": "ดูไฟล์นี้"}, map[string]any{"type": "image"}}}), 4},
		{"claude.ai text only", claudeAI(map[string]any{}), 0},
	} {
		source, sid, msgs, ok := parseWebConversation(c.conv)
		if !ok {
			t.Fatalf("%s: not parsed", c.name)
		}
		store := NewStore(safeTempDir(t))
		n, notSaved, err := store.saveLocked(context.Background(), source, sid, msgs)
		_ = store.Close()
		if err != nil || n != 1 || notSaved != c.want {
			t.Errorf("%s: saveLocked n=%d notSaved=%d want %d err=%v", c.name, n, notSaved, c.want, err)
		}
		imp := NewStore(safeTempDir(t))
		raw, _ := json.Marshal([]any{c.conv})
		res, err := imp.ImportBytes("conversations.json", raw)
		_ = imp.Close()
		if err != nil || res.MediaNotSaved != c.want {
			t.Errorf("%s: import media=%d want %d err=%v", c.name, res.MediaNotSaved, c.want, err)
		}
	}
}
