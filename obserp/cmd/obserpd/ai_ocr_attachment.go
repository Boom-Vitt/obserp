package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/google/uuid"
)

const chatOCRKey = "chat_ocr_binding"

// The scan's primary key provides an exact lookup even when the scan was made
// after the chat turn or has left the recent history window. It grants no access.
type chatOCRBinding struct {
	AttachmentID   string `json:"attachment_id"`
	SHA256         string `json:"sha256"`
	ConversationID string `json:"conversation_id"`
	BotID          string `json:"bot_id"`
	Site           string `json:"site"`
}

func (b chatOCRBinding) id(actor erpwire.Actor) string {
	key, _ := json.Marshal([]any{chatOCRKey, actor.OrgID(), actor.UserID(), b})
	return uuid.NewHash(sha256.New(), uuid.NameSpaceOID, key, 8).String()
}

// Standalone scans use random v4 IDs. A v8 lookup with a damaged or removed
// binding must not be downgraded to a standalone scan.
func isChatOCR(id string, result map[string]any) bool {
	_, marked := result[chatOCRKey]
	return marked || len(id) == 36 && id[14] == '8'
}

func refuseChatOCR(w http.ResponseWriter) {
	rpcutil.WriteJSON(w, http.StatusNotFound, map[string]string{
		"error":   "ocr_context_unavailable",
		"message": "เปิดผลสแกนของไฟล์นี้ไม่ได้ กรุณาตรวจสิทธิ์และไฟล์แนบเดิม",
	})
}

func chatOCRThread(actor erpwire.Actor, conv string) erpwire.Select {
	return erpwire.Select{
		Table: "agent_conversations", Columns: []string{"bot_id", "site_code", "messages", "revision"}, Limit: 1,
		Where: []erpwire.Predicate{
			{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
			{Column: "user_id", Op: erpwire.Equal, Value: actor.UserID()},
			{Column: "id", Op: erpwire.Equal, Value: conv},
		},
	}
}

func chatOCRTurn(msg any, file string) map[string]any {
	m, _ := msg.(map[string]any)
	ids := parseStringSlice(m["attachment_ids"])
	if m["role"] == "user" && len(ids) == 1 && ids[0] == file {
		return m
	}
	return nil
}

// Superseded turns count too. Dropping a turn cannot turn a deleted scan into
// permission to read the document again via an ordinary chat request.
func (rt *daemonRuntime) previousChatOCR(ctx context.Context, actor erpwire.Actor, conv, file string) (seen, linked bool, err error) {
	err = rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		threads, err := tx.Select(ctx, chatOCRThread(actor, conv))
		if err != nil {
			return err
		}
		if len(threads.Rows) != 1 {
			return erpwire.ErrNotFound
		}
		for _, msg := range conversationMessages(threads.Rows[0]["messages"]) {
			if m := chatOCRTurn(msg, file); m != nil {
				seen = true
				if m["ocr_unavailable"] == true {
					linked = true
					break
				}
			}
		}
		return nil
	})
	return
}

// A multi-file turn has no single OCR context. It may reuse a document
// only while its earlier bound scan can still be opened.
func (rt *daemonRuntime) attachmentScansAvailable(ctx context.Context, actor erpwire.Actor, conv, bot string, ids []string) bool {
	for _, file := range ids {
		_, linked, err := rt.previousChatOCR(ctx, actor, conv, file)
		if err != nil || linked && len(ids) == 1 {
			return false
		}
		if linked {
			b, _, _, err := rt.chatOCRFile(ctx, actor, file, conv, bot)
			if err != nil {
				return false
			}
			id := b.id(actor)
			scan, err := rt.loadOCRScan(ctx, actor, actor.OrgID(), actor.UserID(), id)
			if err != nil || b.result(actor, id, scan) == nil {
				return false
			}
		}
	}
	return true
}

// A scan made after the original turn marks it in the scan's write transaction.
// A read clears the marker only after the result passes live validation.
func (b chatOCRBinding) markTurns(ctx context.Context, actor erpwire.Actor, tx erpwire.WriteTx, now time.Time) error {
	q := chatOCRThread(actor, b.ConversationID)
	threads, err := tx.Select(ctx, q)
	if err != nil {
		return err
	}
	if len(threads.Rows) != 1 || stringValue(threads.Rows[0]["site_code"]) != b.Site || stringValue(threads.Rows[0]["bot_id"]) != b.BotID {
		return erpwire.ErrNotFound
	}
	thread := threads.Rows[0]
	msgs := slices.Clone(conversationMessages(thread["messages"]))
	changed := false
	for i, msg := range msgs {
		m := chatOCRTurn(msg, b.AttachmentID)
		if m == nil || m["ocr_unavailable"] == true {
			continue
		}
		if err := actor.AuthorizeModule("assistant", "edit", now); err != nil {
			return err
		}
		turn := maps.Clone(m)
		turn["ocr_unavailable"] = true
		msgs[i] = turn
		changed = true
	}
	if !changed {
		return nil
	}
	data, err := json.Marshal(msgs)
	if err != nil {
		return err
	}
	rev := int64Value(thread["revision"])
	rows, err := tx.Update(ctx, q.Table, erpwire.Row{"messages": json.RawMessage(data), "revision": rev + 1}, append(q.Where, erpwire.Predicate{Column: "revision", Op: erpwire.Equal, Value: rev}), []string{"id"})
	if err == nil && len(rows) != 1 {
		return erpwire.ErrNotFound
	}
	return err
}

// A chat scan always uses the uploader's own verified CAS bytes, even for an
// administrator. The general storage endpoint also permits staff downloads.
func (rt *daemonRuntime) chatOCRFile(ctx context.Context, actor erpwire.Actor, file, conv, bot string) (chatOCRBinding, erpwire.Row, []byte, error) {
	var binding chatOCRBinding
	if rt.erpStore == nil || uuid.Validate(conv) != nil || actor.AuthorizeModule("assistant", "access", rt.now()) != nil {
		return binding, nil, nil, erpwire.ErrNotFound
	}
	var bound string
	err := rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		q := chatOCRThread(actor, conv)
		q.Columns = []string{"bot_id", "site_code"}
		thread, err := tx.Select(ctx, q)
		if err != nil {
			return err
		}
		if len(thread.Rows) != 1 || stringValue(thread.Rows[0]["site_code"]) != actor.SiteSelection().Site {
			return erpwire.ErrNotFound
		}
		bound = stringValue(thread.Rows[0]["bot_id"])
		return nil
	})
	if err != nil {
		return binding, nil, nil, err
	}
	row, data, err := rt.readAttachment(ctx, actor, file)
	if err != nil {
		return binding, nil, nil, err
	}
	// Legacy rooms predate the general bot. Keep their original room key,
	// but require a current grant for the bot that accepted the file.
	if bot == "" {
		bot = stringValue(row["bot_id"])
	}
	resolved, err := rt.conversationBot(ctx, actor, "agent_conversations", conv, bot)
	if err != nil || (bound != "" && resolved.ID != bound) {
		return binding, nil, nil, erpwire.ErrNotFound
	}
	if row["user_id"] != actor.UserID() || !attachmentMatchesTurn(row, conv, resolved.ID) || phiguard.CheckName(stringValue(row["filename"])) != nil ||
		(row["scan_status"] != "sanitized" && row["scan_status"] != "clean") || http.DetectContentType(data) != row["mime_type"] {
		return binding, nil, nil, erpwire.ErrNotFound
	}
	switch row["mime_type"] {
	case "image/jpeg", "image/png", "image/webp", "application/pdf":
	default:
		return binding, nil, nil, errUnsafeAttachment
	}
	binding = chatOCRBinding{file, stringValue(row["sha256"]), conv, bound, actor.SiteSelection().Site}
	return binding, row, data, nil
}

func (b chatOCRBinding) result(actor erpwire.Actor, id string, scan map[string]any) map[string]any {
	var stored chatOCRBinding
	raw, err := json.Marshal(scan[chatOCRKey])
	text := stringValue(scan["raw_text"])
	if err != nil || json.Unmarshal(raw, &stored) != nil || stored != b || b.id(actor) != id || scan["id"] != id ||
		scan["mode"] != "accounting" || text == "" || scan["text_sha256"] != fmt.Sprintf("%x", sha256.Sum256([]byte(text))) || ocrResultHeld(scan) {
		return nil
	}
	out := maps.Clone(scan)
	delete(out, chatOCRKey)
	return out
}

func (rt *daemonRuntime) visibleChatOCR(ctx context.Context, actor erpwire.Actor, id string, scan map[string]any) map[string]any {
	link, _ := scan[chatOCRKey].(map[string]any)
	b, _, _, err := rt.chatOCRFile(ctx, actor, stringValue(link["attachment_id"]), stringValue(link["conversation_id"]), stringValue(link["bot_id"]))
	if err != nil {
		return nil
	}
	return b.result(actor, id, scan)
}

func matchingChatTemplate(t *ocrTemplate, scan map[string]any) bool {
	if t == nil {
		return true
	}
	fields, _ := scan["extracted_fields"].([]any)
	if scan["template_name"] != t.Name || scan["output_format"] != t.Format || len(fields) != len(t.Fields) {
		return false
	}
	for i, want := range t.Fields {
		got, _ := fields[i].(map[string]any)
		if got["key"] != want.Key || got["label"] != want.Label || got["type"] != want.Type {
			return false
		}
	}
	return true
}

// Only the server can supply text or image bytes for a bound scan. A reuse
// request must never fall through to document extraction, even on a miss.
func (rt *daemonRuntime) prepareChatOCR(ctx context.Context, actor erpwire.Actor, w http.ResponseWriter, req *aiOCRScanRequest) (*chatOCRBinding, []byte) {
	if req.Text != "" || req.ImageBase64 != "" || req.Filename != "" || req.Model != "" || req.Mode != "" && req.Mode != "accounting" ||
		req.SaveHistory != nil && !*req.SaveHistory || req.ReuseOnly != (req.OCRContextID != "") {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return nil, nil
	}
	b, row, data, err := rt.chatOCRFile(ctx, actor, req.AttachmentID, req.ConversationID, req.BotID)
	if err != nil || req.ReuseOnly && req.OCRContextID != b.id(actor) {
		refuseChatOCR(w)
		return nil, nil
	}
	id := b.id(actor)
	scan, err := rt.loadOCRScan(ctx, actor, actor.OrgID(), actor.UserID(), id)
	if err != nil || scan != nil || req.ReuseOnly {
		out := b.result(actor, id, scan)
		if err != nil || out == nil {
			refuseChatOCR(w)
		} else if !matchingChatTemplate(req.OutputTemplate, out) {
			rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "ocr_template_mismatch", "message": "แม่แบบนี้ไม่ตรงกับผลสแกนเดิม กรุณาเปิดผลเดิมด้วยแม่แบบที่บันทึกไว้"})
		} else {
			phiguard.LabelTaxID(ctx, ocrLabelledTaxID(out))
			rpcutil.WriteJSON(w, http.StatusOK, out)
		}
		return nil, nil
	}
	seen, linked, err := rt.previousChatOCR(ctx, actor, b.ConversationID, b.AttachmentID)
	if err != nil || linked {
		refuseChatOCR(w)
		return nil, nil
	}
	if actor.AuthorizeModule("assistant", "create", rt.now()) != nil || seen && actor.AuthorizeModule("assistant", "edit", rt.now()) != nil {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return nil, nil
	}
	req.Filename = stringValue(row["filename"])
	if row["mime_type"] == "application/pdf" {
		req.Text, err = rt.attachmentPDFText(ctx, actor, row, data)
		if reviewUnavailable(err) {
			writePhotoError(w, err)
			return nil, nil
		}
		if err != nil || strings.TrimSpace(req.Text) == "" {
			writeChatAttachmentError(w, errUnsafeAttachment)
			return nil, nil
		}
		return &b, nil
	}
	return &b, data
}

// Typed and mixed PDFs use form feeds. For an all-image PDF the knowledge
// reader joins pages with blank lines, so retain its individual page reads.
func (rt *daemonRuntime) attachmentPDFText(ctx context.Context, actor erpwire.Actor, row erpwire.Row, data []byte) (string, error) {
	readPage := rt.localPageReader(actor, rt.ocrKnowledgePage(ctx, actor))
	var rasterPages []string
	var descriptions []int
	doc, err := extractAttachmentDocument(ctx, row, data, func(ctx context.Context, name string, page int, img []byte) (datafactory.PageOCRResult, error) {
		result, err := readPage(ctx, name, page, img)
		if result.DescriptionOnly {
			descriptions = append(descriptions, len(rasterPages))
		}
		rasterPages = append(rasterPages, strings.TrimSpace(result.Text))
		return result, err
	})
	if reviewUnavailable(err) {
		return "", err
	}
	if err != nil || len(doc.FailedPages) > 0 {
		return "", errUnsafeAttachment
	}
	pages := strings.Split(doc.Body, "\f")
	if len(pages) == 1 && len(rasterPages) > 1 {
		for i, page := range rasterPages {
			rasterPages[i] = datafactory.Redact(strings.ReplaceAll(page, "\r\n", "\n"))
		}
		if strings.Join(rasterPages, "\n\n") != doc.Body {
			return "", errUnsafeAttachment
		}
		pages = rasterPages
	}
	// A caption can help in chat, but it is never a transcription.
	for _, i := range descriptions {
		if i >= len(pages) {
			return "", errUnsafeAttachment
		}
		caption := datafactory.Redact(strings.ReplaceAll(rasterPages[i], "\r\n", "\n"))
		if pages[i] == caption {
			pages[i] = ""
		} else if typed, ok := strings.CutSuffix(pages[i], "\n"+caption); ok {
			pages[i] = typed
		} else {
			return "", errUnsafeAttachment
		}
	}
	if strings.TrimSpace(strings.Join(pages, "")) == "" {
		return "", errUnsafeAttachment
	}
	if len(pages) == 1 {
		return pages[0], nil
	}
	for i, page := range pages {
		pages[i] = fmt.Sprintf("--- หน้า %d ---\n%s", i+1, strings.TrimSpace(page))
	}
	return strings.Join(pages, "\n\n"), nil
}

// Resolve at most one stored result per distinct single-file user turn. The
// chat message itself is never trusted to name the scan.
func (rt *daemonRuntime) linkChatOCRHistory(ctx context.Context, actor erpwire.Actor, item erpwire.Row, groups [][]string) {
	msgs, _ := item["messages"].([]any)
	turns := map[string][]map[string]any{}
	for i, msg := range msgs {
		m, _ := msg.(map[string]any)
		files, _ := m["attachments"].([]storedAttachmentRef)
		if m["role"] != "user" || len(groups[i]) != 1 || len(files) != 1 {
			continue
		}
		f := files[0]
		if !strings.HasPrefix(f.MIME, "image/") && f.MIME != "application/pdf" {
			continue
		}
		b := chatOCRBinding{f.ID, f.SHA256, stringValue(item["id"]), stringValue(item["bot_id"]), actor.SiteSelection().Site}
		id := b.id(actor)
		turns[id] = append(turns[id], m)
	}
	if len(turns) == 0 {
		return
	}
	ids := make([]string, 0, len(turns))
	for id := range turns {
		ids = append(ids, id)
	}
	var rows erpwire.Selection
	err := rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		var err error
		rows, err = tx.Select(ctx, erpwire.Select{
			Table: "agent_ocr_results", Columns: []string{"id", "result"}, Limit: len(ids),
			Where: []erpwire.Predicate{
				{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
				{Column: "user_id", Op: erpwire.Equal, Value: actor.UserID()},
				{Column: "id", Op: erpwire.In, Value: ids},
			},
		})
		return err
	})
	if err != nil {
		return
	}
	for _, row := range rows.Rows {
		id := stringValue(row["id"])
		if rt.visibleChatOCR(ctx, actor, id, ocrResultMap(row)) != nil {
			for _, turn := range turns[id] {
				delete(turn, "ocr_unavailable")
				turn["ocr_context_id"] = id
			}
		}
	}
}
