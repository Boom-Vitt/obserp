package datafactory

import (
	"context"
	_ "embed"
	"errors"
	"regexp"
	"strings"
	"time"
)

//go:embed mlx_ocr.py
var mlxOCRScript string

// ReadImageMLX reads one page image with a trusted OCR-parser model (OpenThai2.2-OCR-Markdown)
// in a resident worker, like the embedder, and returns the page as Markdown blocks.
func (s *Store) ReadImageMLX(ctx context.Context, modelDir string, image []byte) (string, error) {
	if len(image) == 0 {
		return "", errors.New("no image to read")
	}
	s.ocrMu.Lock()
	defer s.ocrMu.Unlock()
	defer func() { s.ocrLast = time.Now() }()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var resp struct {
		Text  string `json:"text"`
		Error string `json:"error"`
	}
	// []byte encodes as base64, which the worker decodes.
	if err := s.callMLXWorker(ctx, &s.ocrWorker, mlxOCRScript, modelDir, map[string][]byte{"image": image}, &resp); err != nil {
		return "", err
	}
	if resp.Error != "" {
		return "", errors.New("mlx ocr: " + resp.Error)
	}
	return ocrParserMarkdown(resp.Text), nil
}

var (
	ocrParserClass = regexp.MustCompile(`<class_[^>]*>`)
	ocrParserTag   = regexp.MustCompile(`<[xy]_[0-9.]+>|</?s>|<pad>`)
)

// ocrParserMarkdown turns the parser's blocks (<x_..><y_..>text<x_..><y_..><class_X>) into
// Markdown blocks separated by blank lines. Headers and footers stay: they often name the vendor.
func ocrParserMarkdown(raw string) string {
	var blocks []string
	for _, b := range ocrParserClass.Split(raw, -1) {
		// The tokenizer spells ำ as nikhahit + sara aa; Thai text and search expect the single code point.
		b = strings.ReplaceAll(strings.TrimSpace(ocrParserTag.ReplaceAllString(b, "")), "ํา", "ำ")
		if b != "" {
			blocks = append(blocks, b)
		}
	}
	return strings.Join(blocks, "\n\n")
}
