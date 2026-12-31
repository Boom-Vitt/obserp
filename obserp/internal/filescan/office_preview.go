package filescan

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"io/fs"
	"path"
	"strings"
)

// OfficeStill is untrusted input for the local image scanner only.
type OfficeStill struct {
	Name string
	Data []byte
}

// SplitOfficePreview is for temporary text extraction only. Neither the XML
// package nor the stills are cleared for use until individually reviewed.
func SplitOfficePreview(ctx context.Context, name string, raw []byte) ([]byte, []OfficeStill, error) {
	ext := strings.ToLower(path.Ext(name))
	if !isZIPMagic(raw) || (ext != ".docx" && ext != ".xlsx") {
		return nil, nil, ErrOfficeMedia
	}
	// LocalReview rejects media before the antivirus step. Check the entire
	// archive with the same strict antivirus behavior before splitting it.
	if _, err := ScanAndSanitize(ctx, raw, Options{Filename: name, CheckMedicalScan: true}); err != nil {
		return nil, nil, err
	}
	if _, err := scanWithClamAV(ctx, raw, true); err != nil {
		return nil, nil, err
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, nil, err
	}
	media := "word/media"
	if ext == ".xlsx" {
		media = "xl/media"
	}
	var body bytes.Buffer
	zw := zip.NewWriter(&body)
	var stills []OfficeStill
	remaining := DefaultMaxBytes
	seen := map[string]bool{}
	for _, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if f.FileInfo().IsDir() && f.UncompressedSize64 == 0 {
			continue
		}
		key := strings.ToLower(f.Name)
		if !f.Mode().IsRegular() || !fs.ValidPath(key) || seen[key] || strings.Contains("/"+key, "/embeddings/") {
			return nil, nil, ErrOfficeMedia
		}
		seen[key] = true
		suffix := path.Ext(key)
		if (suffix == ".xml" || suffix == ".rels") && !strings.Contains("/"+key, "/media/") {
			// Rebuild XML entries without unreviewed ZIP comments or extra fields.
			dst, err := zw.Create(f.Name)
			if err != nil {
				return nil, nil, err
			}
			src, err := f.Open()
			if err != nil {
				return nil, nil, err
			}
			_, err = io.Copy(dst, src)
			_ = src.Close()
			if err != nil {
				return nil, nil, err
			}
			if int64(body.Len()) > DefaultMaxBytes {
				return nil, nil, ErrTooLarge
			}
			continue
		}
		if path.Dir(key) != media || !photoExtension(suffix) || len(stills) >= 8 || f.UncompressedSize64 > uint64(remaining) {
			return nil, nil, ErrOfficeMedia
		}
		r, err := f.Open()
		if err != nil {
			return nil, nil, err
		}
		b, err := io.ReadAll(io.LimitReader(r, remaining+1))
		_ = r.Close()
		if err != nil || int64(len(b)) > remaining || !isExtensionAllowedForMIME(suffix, sniffImageMagic(b)) {
			return nil, nil, ErrOfficeMedia
		}
		remaining -= int64(len(b))
		stills = append(stills, OfficeStill{Name: path.Base(f.Name), Data: b})
	}
	if err := zw.Close(); err != nil {
		return nil, nil, err
	}
	if len(stills) == 0 {
		return nil, nil, ErrOfficeMedia
	}
	return body.Bytes(), stills, nil
}
