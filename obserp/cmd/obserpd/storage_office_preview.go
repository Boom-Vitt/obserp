package main

import (
	"context"
	"errors"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/filescan"
)

// The OCR preview may discard reviewed figures. Never use this path to
// authorize the original file for chat, knowledge ingestion or storage.
func (rt *daemonRuntime) scanOCRDocument(ctx context.Context, actor erpwire.Actor, name string, raw []byte) (scannedAttachment, error) {
	opts := attachmentScanOptions{Filename: name, Scope: "prepare_document"}
	scan, err := rt.scanAttachment(ctx, actor, raw, opts)
	if !errors.Is(err, filescan.ErrOfficeMedia) {
		return scan, err
	}
	body, stills, err := filescan.SplitOfficePreview(ctx, name, raw)
	if err != nil {
		return scannedAttachment{}, err
	}
	scan, err = rt.scanAttachment(ctx, actor, body, opts)
	if err != nil {
		return scannedAttachment{}, err
	}
	for _, pic := range stills {
		if _, err := rt.scanAttachment(ctx, actor, pic.Data, attachmentScanOptions{Filename: pic.Name, Scope: "prepare_image"}); err != nil {
			return scannedAttachment{}, err
		}
	}
	return scan, ctx.Err()
}
