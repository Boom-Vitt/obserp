package main

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/filescan"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/Boom-Vitt/obserp/internal/raster"
)

func reviewUnavailable(err error) bool {
	return errors.Is(err, errPhotoReviewUnavailable) || errors.Is(err, datafactory.ErrKnowledgeReviewUnavailable) || errors.Is(err, filescan.ErrAntivirusUnavailable)
}

func writePhotoError(w http.ResponseWriter, err error) {
	switch {
	case reviewUnavailable(err):
		rpcutil.WriteJSON(w, 503, map[string]string{"error": "attachment_review_unavailable"})
	case errors.Is(err, phiguard.ErrBlocked), errors.Is(err, filescan.ErrBlockedMedicalScan):
		rpcutil.WriteJSON(w, 422, map[string]string{"error": "patient_data_blocked", "message": patientDataHeldTH})
	default:
		rpcutil.WriteJSON(w, 422, map[string]string{"error": "attachment_unreadable"})
	}
}

// Only sanitized pixels may enter the private reader. A positive description
// cannot override missing evidence in the original, before it was resized.
func (rt *daemonRuntime) reviewPixels(ctx context.Context, actor erpwire.Actor, clean []byte, held bool) (photoReview, error) {
	if !raster.Validate(clean).OK {
		return photoReview{}, errUnsafeAttachment
	}
	if ctx.Err() != nil || actor.Validate(rt.now()) != nil {
		return photoReview{}, errPhotoReviewUnavailable
	}
	read := rt.photoReviewer
	if read == nil {
		read = rt.reviewLocalPhoto
	}
	verdict, err := read(ctx, actor, clean, held)
	if err != nil {
		return photoReview{}, err
	}
	if ctx.Err() != nil || actor.Validate(rt.now()) != nil {
		return photoReview{}, errPhotoReviewUnavailable
	}
	if !datafactory.PageSourceAllows(ctx, verdict.Kind) || strings.TrimSpace(verdict.Summary) == "" ||
		photoReviewWarning.MatchString(verdict.Summary) || !photoReviewSafe(verdict.Summary) || !photoReviewSafe(verdict.Text) ||
		!photoReviewSafe(verdict.Summary+"\n"+verdict.Text) {
		return photoReview{}, phiguard.ErrBlocked
	}
	switch verdict.Kind {
	case "document":
		if strings.TrimSpace(verdict.Text) == "" {
			return photoReview{}, phiguard.ErrBlocked
		}
	case "blank":
		if verdict.Text != "" {
			return photoReview{}, phiguard.ErrBlocked
		}
	case "object":
	default:
		return photoReview{}, phiguard.ErrBlocked
	}
	return verdict, nil
}

func (rt *daemonRuntime) reviewStill(ctx context.Context, actor erpwire.Actor, scan *filescan.Result) (photoReview, error) {
	prepared := scan
	if !raster.Validate(scan.CleanBytes).OK {
		var err error
		prepared, err = filescan.ScanAndSanitize(ctx, scan.CleanBytes, filescan.Options{Filename: scan.SafeName, CheckMedicalScan: true, LocalReview: true, PrepareImage: true})
		if err != nil {
			return photoReview{}, err
		}
	}
	verdict, err := rt.reviewPixels(ctx, actor, prepared.CleanBytes, scan.MedicalHold || prepared.MedicalHold)
	if err != nil {
		return photoReview{}, err
	}
	if !scan.SourceHold.Allows(verdict.Kind) || !prepared.SourceHold.Allows(verdict.Kind) {
		return photoReview{}, phiguard.ErrBlocked
	}
	return verdict, nil
}

func (p photoReview) description() string {
	if p.Kind == "blank" {
		return p.Summary + " (ไม่พบข้อความที่อ่านได้ในภาพ)"
	}
	if p.Kind == "document" {
		return p.Text
	}
	return strings.TrimSpace(p.Summary + "\n" + p.Text)
}

// The local review happens even on faint and text-bearing PDF pages. Only
// confirmed documents may go on to the normal transcription step.
func (rt *daemonRuntime) localPageReader(actor erpwire.Actor, transcribe datafactory.PageOCRFunc) datafactory.PageOCRFunc {
	return func(ctx context.Context, name string, page int, img []byte) (datafactory.PageOCRResult, error) {
		v, err := rt.reviewPixels(ctx, actor, img, datafactory.PageMedicalHold(ctx))
		if err != nil {
			return datafactory.PageOCRResult{}, err
		}
		if v.Kind == "document" && transcribe != nil {
			result, err := transcribe(ctx, name, page, img)
			if err != nil {
				return datafactory.PageOCRResult{}, err
			}
			if ok, reason := datafactory.ValidateScannedPageText(result.Text, result.Independent); !ok {
				return datafactory.PageOCRResult{}, &datafactory.PageRefusedError{ReasonTH: reason}
			}
			return result, nil
		}
		return datafactory.PageOCRResult{Text: v.description(), DescriptionOnly: v.Text == ""}, nil
	}
}
