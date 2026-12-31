package filescan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

const (
	// DefaultMaxBytes is the default maximum file size (25 MiB).
	DefaultMaxBytes int64 = 25 << 20
	// EngineName identifies the built-in scanner engine.
	EngineName = "obserp-filescan-v1"
)

// Options configures a single ScanAndSanitize invocation.
type Options struct {
	Filename         string
	DeclaredMIME     string
	MaxBytes         int64 // default 25 << 20 (25 MiB)
	CheckMedicalScan bool  // run phiguard.LooksMedicalScan on images when true (e.g. KB/shared)
	// LocalReview requires CheckMedicalScan, applies text-only Office checks
	// and uses ClamAV when installed. Only a quarantined local reader may
	// inspect these bytes. This never authorizes a preview, storage or export.
	LocalReview    bool
	PrepareImage   bool // images only, sized for direct OCR
	TextOnlyOffice bool // stored chat/KB attachments cannot include unreviewed media
	EnableClamAV   bool // optionally invoke local clamdscan/clamscan if present in PATH (fail-closed on virus hit)
}

// Result holds the verified (and for still images, cleanly re-encoded) file output.
type Result struct {
	CleanBytes  []byte    // sanitized bytes (re-encoded for JPEG/PNG images; original verified bytes for other allowed files)
	MIME        string    // sniffed & verified canonical MIME type
	SafeName    string    // sanitized filename (no path traversal/control chars)
	Engine      string    // e.g. "obserp-filescan-v1" or "obserp-filescan-v1+clamav"
	Sanitized   bool      // true when image was re-encoded / metadata stripped
	MedicalHold bool      // source or rendered pixels require review before any use
	SourceHold  PhotoHold // evidence before orientation, shrinking and lossy encoding
	Details     string    // brief human-readable summary
}

var (
	ErrBlockedExecutable       = errors.New("filescan: blocked executable")
	ErrBlockedPolyglot         = errors.New("filescan: blocked polyglot payload")
	ErrBlockedMalwareSignature = errors.New("filescan: blocked malware signature")
	ErrBlockedPDFActiveContent = errors.New("filescan: blocked PDF active content")
	ErrBlockedArchiveBomb      = errors.New("filescan: blocked archive bomb or traversal")
	ErrBlockedOfficeMacro      = errors.New("filescan: blocked office macro")
	ErrOfficeMedia             = errors.New("filescan: unchecked office media")
	ErrBlockedImageBomb        = errors.New("filescan: blocked image decompression bomb")
	ErrBlockedMedicalScan      = errors.New("filescan: blocked medical scan")
	ErrUnsupportedType         = errors.New("filescan: unsupported file type")
	ErrUnsupportedImage        = fmt.Errorf("%w: unsupported or unreadable image", ErrUnsupportedType)
	ErrTooLarge                = errors.New("filescan: file exceeds max size")
	ErrInvalidFilename         = errors.New("filescan: invalid filename")
)

// ScanAndSanitize runs all four fail-closed security layers (signatures, structural
// PDF/archive inspection, image decompression-bomb/polyglot/re-encode sanitization,
// and optional local ClamAV) and returns clean verified bytes.
func ScanAndSanitize(ctx context.Context, raw []byte, opts Options) (*Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if opts.LocalReview && !opts.CheckMedicalScan {
		return nil, errors.New("filescan: local review requires medical screening")
	}

	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("%w: empty file", ErrUnsupportedType)
	}
	if int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("%w: %d bytes exceeds limit %d", ErrTooLarge, len(raw), maxBytes)
	}

	safeName, ext, err := sanitizeFilename(opts.Filename)
	if err != nil {
		return nil, err
	}

	if opts.CheckMedicalScan && opts.Filename != "" {
		if err := phiguard.CheckName(opts.Filename); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrBlockedMedicalScan, err)
		}
	}

	// Layer 1a: Global EICAR signature check on raw bytes.
	if hasEICAR(raw) {
		return nil, fmt.Errorf("%w: EICAR test signature", ErrBlockedMalwareSignature)
	}

	// Layer 1b: Hard-block dangerous macro and executable extensions.
	if err := checkBlockedExtension(ext); err != nil {
		return nil, err
	}

	// Layer 1c: Hard-block binary executable headers regardless of extension/MIME.
	if reason, blocked := detectExecutableHeader(raw); blocked {
		return nil, fmt.Errorf("%w: %s", ErrBlockedExecutable, reason)
	}

	// Layer 2/3/4: Magic-byte format sniffing & structural verification.
	var (
		cleanBytes             []byte
		mimeType               string
		sanitized, medicalHold bool
		sourceHold             PhotoHold
		details                string
	)

	imgMIME := sniffImageMagic(raw)
	switch {
	case imgMIME != "":
		// A camera picker can transcode a still but retain its original photo suffix.
		if ext != "" && !photoExtension(ext) {
			return nil, fmt.Errorf("%w: extension %q does not match %s", ErrUnsupportedType, ext, imgMIME)
		}
		cleanBytes, mimeType, medicalHold, err = scanAndSanitizeImage(ctx, raw, imgMIME, opts, &sourceHold)
		if err != nil {
			return nil, err
		}
		if int64(len(cleanBytes)) > maxBytes {
			return nil, ErrTooLarge
		}
		sanitized, details = true, "decoded and re-encoded still image (metadata stripped)"
		if ext == "" || !isExtensionAllowedForMIME(ext, mimeType) {
			suffix := ".png"
			if mimeType == "image/jpeg" {
				suffix = ".jpg"
			}
			safeName = strings.TrimSuffix(safeName, path.Ext(safeName)) + suffix
			if len(safeName) > 255 {
				return nil, ErrInvalidFilename
			}
		}
	case opts.PrepareImage:
		return nil, ErrUnsupportedImage

	case isPDFMagic(raw):
		if !isExtensionAllowedForMIME(ext, "application/pdf") {
			return nil, fmt.Errorf("%w: extension %q does not match application/pdf", ErrUnsupportedType, ext)
		}
		if err := scanPDF(raw); err != nil {
			return nil, err
		}
		cleanBytes = raw
		mimeType = "application/pdf"
		details = "verified clean PDF"

	case isZIPMagic(raw):
		ooxmlMIME, err := scanArchive(raw, opts.TextOnlyOffice || opts.LocalReview)
		if err != nil {
			return nil, err
		}
		if ooxmlMIME == "" {
			return nil, fmt.Errorf("%w: generic zip archive is not allowed", ErrUnsupportedType)
		}
		if !isExtensionAllowedForMIME(ext, ooxmlMIME) {
			return nil, fmt.Errorf("%w: extension %q does not match %s", ErrUnsupportedType, ext, ooxmlMIME)
		}
		cleanBytes = raw
		mimeType = ooxmlMIME
		details = "verified clean OOXML document"

	case sniffAudioMagic(raw) != "":
		audioMIME := sniffAudioMagic(raw)
		if !isExtensionAllowedForMIME(ext, audioMIME) {
			return nil, fmt.Errorf("%w: extension %q does not match %s", ErrUnsupportedType, ext, audioMIME)
		}
		cleanBytes = raw
		mimeType = audioMIME
		details = "verified clean audio"

	case isValidPlainText(raw):
		if err := scanTextSignatures(raw); err != nil {
			return nil, err
		}
		if isBlockedMarkupExtension(ext) || looksLikeHTMLOrSVG(raw) {
			return nil, fmt.Errorf("%w: active markup format blocked", ErrUnsupportedType)
		}
		textMIME, err := resolveTextMIME(raw, ext, opts.DeclaredMIME)
		if err != nil {
			return nil, err
		}
		cleanBytes = raw
		mimeType = textMIME
		details = "verified clean text"

	default:
		if photoExtension(ext) {
			return nil, ErrUnsupportedImage
		}
		return nil, fmt.Errorf("%w: unrecognized or disallowed file format", ErrUnsupportedType)
	}

	engine := EngineName
	// A local reader must not see a derivative of a refused original.
	var sourceChecked bool
	if opts.LocalReview && sanitized {
		sourceChecked, err = scanWithClamAV(ctx, raw, true)
		if err != nil {
			return nil, err
		}
	}
	if opts.EnableClamAV || opts.LocalReview {
		used, err := scanWithClamAV(ctx, cleanBytes, opts.LocalReview)
		if err != nil {
			return nil, err
		}
		if opts.LocalReview && sanitized && sourceChecked != used {
			return nil, ErrAntivirusUnavailable
		}
		if used {
			engine = EngineName + "+clamav"
		}
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &Result{
		CleanBytes:  cleanBytes,
		MIME:        mimeType,
		SafeName:    safeName,
		Engine:      engine,
		Sanitized:   sanitized,
		MedicalHold: medicalHold,
		SourceHold:  sourceHold,
		Details:     details,
	}, nil
}

// sanitizeFilename validates and returns a safe basename and lowercase extension.
func sanitizeFilename(name string) (safeName string, ext string, err error) {
	if name == "" {
		return "upload", "", nil
	}
	if len(name) > 255 || !utf8.ValidString(name) {
		return "", "", fmt.Errorf("%w: invalid length or encoding", ErrInvalidFilename)
	}
	if strings.ContainsRune(name, 0) {
		return "", "", fmt.Errorf("%w: NUL byte", ErrInvalidFilename)
	}
	if strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return "", "", fmt.Errorf("%w: path traversal", ErrInvalidFilename)
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || isBidiControl(r) {
			return "", "", fmt.Errorf("%w: control or bidi character", ErrInvalidFilename)
		}
	}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || trimmed == "." || trimmed == ".." || strings.HasPrefix(trimmed, ".") {
		return "", "", fmt.Errorf("%w: empty or hidden filename", ErrInvalidFilename)
	}
	if len(trimmed) >= 2 && isASCIIAlpha(trimmed[0]) && trimmed[1] == ':' {
		return "", "", fmt.Errorf("%w: drive prefix", ErrInvalidFilename)
	}
	return trimmed, strings.ToLower(path.Ext(trimmed)), nil
}

func isBidiControl(r rune) bool {
	return (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) || r == 0x200E || r == 0x200F
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isValidPlainText(b []byte) bool {
	// Strip optional UTF-8 BOM.
	if bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}) {
		b = b[3:]
	}
	if !utf8.Valid(b) {
		return false
	}
	for _, c := range b {
		if c == 0 {
			return false
		}
		if c < 0x20 && c != '\t' && c != '\n' && c != '\r' && c != '\f' {
			return false
		}
	}
	return true
}

func resolveTextMIME(raw []byte, ext, declared string) (string, error) {
	decl := strings.ToLower(strings.TrimSpace(strings.Split(declared, ";")[0]))
	if decl == "text/html" || decl == "application/xhtml+xml" || decl == "image/svg+xml" {
		return "", fmt.Errorf("%w: disallowed MIME %q", ErrUnsupportedType, decl)
	}
	switch ext {
	case ".json":
		trimmed := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
		if !json.Valid(trimmed) {
			return "", fmt.Errorf("%w: invalid JSON payload", ErrUnsupportedType)
		}
		return "application/json", nil
	case ".csv":
		return "text/csv", nil
	case ".tsv":
		return "text/tab-separated-values", nil
	case ".md", ".markdown":
		return "text/markdown", nil
	case ".txt", ".log", ".text":
		return "text/plain", nil
	case "":
		switch decl {
		case "application/json":
			trimmed := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
			if !json.Valid(trimmed) {
				return "", fmt.Errorf("%w: invalid JSON payload", ErrUnsupportedType)
			}
			return "application/json", nil
		case "text/csv":
			return "text/csv", nil
		case "text/tab-separated-values":
			return "text/tab-separated-values", nil
		case "text/markdown":
			return "text/markdown", nil
		case "", "text/plain":
			return "text/plain", nil
		default:
			return "", fmt.Errorf("%w: disallowed declared MIME %q", ErrUnsupportedType, decl)
		}
	default:
		return "", fmt.Errorf("%w: disallowed text extension %q", ErrUnsupportedType, ext)
	}
}

var allowedExtByMIME = map[string]map[string]bool{
	"image/jpeg":      {".jpg": true, ".jpeg": true, ".jpe": true, ".jfif": true},
	"image/png":       {".png": true},
	"image/webp":      {".webp": true},
	"image/gif":       {".gif": true},
	"image/bmp":       {".bmp": true},
	"image/tiff":      {".tiff": true, ".tif": true},
	"image/heif":      {".heic": true, ".heif": true, ".avif": true},
	"application/pdf": {".pdf": true},
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   {".docx": true},
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         {".xlsx": true},
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": {".pptx": true},
	"audio/wav":  {".wav": true, ".wave": true},
	"audio/mpeg": {".mp3": true},
	"audio/mp4":  {".m4a": true, ".mp4": true, ".aac": true},
	"audio/webm": {".webm": true, ".weba": true},
	"audio/ogg":  {".ogg": true, ".oga": true, ".opus": true},
}

func photoExtension(ext string) bool {
	for mime, allowed := range allowedExtByMIME {
		if strings.HasPrefix(mime, "image/") && allowed[ext] {
			return true
		}
	}
	return false
}

func isExtensionAllowedForMIME(ext, mime string) bool {
	if ext == "" {
		return true
	}
	allowed, ok := allowedExtByMIME[mime]
	if !ok {
		return false
	}
	return allowed[ext]
}
