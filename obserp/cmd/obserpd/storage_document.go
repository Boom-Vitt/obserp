package main

import (
	"context"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// The OCR preview only needs text. Do not persist an attachment or a chat turn.
func (rt *daemonRuntime) prepareOCRDocument(ctx context.Context, actor erpwire.Actor, w http.ResponseWriter, r *http.Request, name string, raw []byte) {
	w.Header().Set("Cache-Control", "no-store")
	scan, err := rt.scanOCRDocument(ctx, actor, name, raw)
	if err != nil || scan.Status != "clean" || len(scan.Data) == 0 || scan.Engine == "" {
		rejectAttachment(w, err, len(raw))
		return
	}
	var text string
	switch {
	case attachmentIsText(scan.MIME):
		text = string(scan.Data)
	case scan.MIME == "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		scan.MIME == "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		text, err = rt.attachmentDocumentText(ctx, actor, erpwire.Row{"filename": scan.Filename, "mime_type": scan.MIME}, scan.Data)
	default:
		rpcutil.WriteJSON(w, 422, map[string]string{"error": "unsafe_attachment", "reason": "unsupported_document"})
		return
	}
	text = strings.TrimSpace(strings.TrimPrefix(text, "\ufeff"))
	if err != nil || text == "" || !utf8.ValidString(text) || phiguard.Check(phiguard.Field{Name: "file", Text: text}) != nil || phiguard.MedicalOverlay(text) {
		rejectAttachment(w, err, len(raw))
		return
	}
	if utf8.RuneCountInString(text) > pdfTextMaxRunes {
		rpcutil.WriteJSON(w, 422, map[string]string{"error": "unsafe_attachment", "reason": "text_too_long"})
		return
	}
	if _, _, ok := rt.currentMediaActor(w, r, actor, "prepare_document"); !ok {
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]string{"text": text})
}
