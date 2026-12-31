package filescan

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"encoding/ascii85"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const (
	pdfWhitespace                  = "\x00\t\n\f\r "
	maxPDFStreamDecompressed int64 = 10 << 20 // 10 MiB per decoded stage
	maxPDFTotalDecompressed  int64 = 50 << 20 // 50 MiB total across all streams
)

var blockedPDFNames = map[string]bool{
	"/JavaScript":   true,
	"/JS":           true,
	"/Launch":       true,
	"/OpenAction":   true,
	"/AA":           true,
	"/XFA":          true,
	"/RichMedia":    true,
	"/EmbeddedFile": true,
	"/SubmitForm":   true,
	"/URI":          true,
	"/GoToR":        true,
	"/GoToE":        true,
	"/ImportData":   true,
}

func scanPDF(raw []byte) error {
	if i := bytes.LastIndex(raw, []byte("%%EOF")); i >= 0 {
		if reason, hit := detectTrailingPolyglot(raw[i+len("%%EOF"):]); hit {
			return fmt.Errorf("%w: PDF trailing %s", ErrBlockedPolyglot, reason)
		}
	}
	// Inspect names even inside strings and raw binary streams, independently of parsing.
	if err := scanPDFSyntaxChunk(raw); err != nil {
		return err
	}
	remaining := maxPDFTotalDecompressed
	tokens := pdfTokens(raw)
	for len(tokens) > 0 {
		if tokens.next() != "<<" {
			continue
		}
		// Only the outer dictionary immediately before stream describes its filters.
		dict := tokens
		for depth := 1; depth > 0; {
			switch tokens.next() {
			case "<<":
				depth++
			case ">>":
				depth--
			case "", "stream":
				return fmt.Errorf("%w: malformed PDF dictionary", ErrBlockedPDFActiveContent)
			}
		}
		dict = dict[:len(dict)-len(tokens)-2]
		next := tokens
		if next.next() != "stream" {
			continue
		}
		tokens = next
		info, err := parsePDFStreamDict(dict)
		if err != nil {
			return err
		}
		body, err := tokens.streamBody(info.length)
		if err != nil {
			return err
		}
		if err := scanPDFSyntaxChunk(body); err != nil {
			return err
		}
		for i, filter := range info.filters {
			if filter == "/DCTDecode" || filter == "/JPXDecode" {
				if info.subtype != "/Image" || (info.kind != "" && info.kind != "/XObject") || i != len(info.filters)-1 {
					return fmt.Errorf("%w: misplaced PDF image filter", ErrBlockedPDFActiveContent)
				}
				break
			}
			body, err = decodePDFStream(body, filter, min(maxPDFStreamDecompressed, remaining))
			if err != nil {
				return err
			}
			remaining -= int64(len(body))
			if hasEICAR(body) {
				return fmt.Errorf("%w: EICAR inside PDF stream", ErrBlockedMalwareSignature)
			}
			if err := scanPDFSyntaxChunk(body); err != nil {
				return err
			}
		}
	}
	return nil
}

// pdfTokens skips comments and strings so their delimiters cannot change dictionary depth.
type pdfTokens []byte

func (p *pdfTokens) next() string {
	b := *p
	for len(b) > 0 {
		if isPDFSpace(b[0]) {
			b = b[1:]
		} else if b[0] == '%' {
			for len(b) > 0 && b[0] != '\r' && b[0] != '\n' {
				b = b[1:]
			}
		} else {
			break
		}
	}
	if len(b) == 0 {
		*p = nil
		return ""
	}
	n := 1
	switch {
	case b[0] == '/':
		name, end := readNormalizedPDFName(b, 0)
		*p = b[end:]
		return name
	case len(b) >= 2 && (b[0] == '<' || b[0] == '>') && b[1] == b[0]:
		n = 2
	case b[0] == '(':
		for depth := 1; n < len(b) && depth > 0; n++ {
			switch b[n] {
			case '\\':
				if n+1 < len(b) {
					n++
				}
			case '(':
				depth++
			case ')':
				depth--
			}
		}
		*p = b[n:]
		return "()"
	case b[0] == '<':
		for n < len(b) && b[n] != '>' {
			n++
		}
		*p = b[min(n+1, len(b)):]
		return "<>"
	case !isPDFDelimOrSpace(b[0]):
		for n < len(b) && !isPDFDelimOrSpace(b[n]) {
			n++
		}
	}
	*p = b[n:]
	return string(b[:n])
}

type pdfStreamDict struct {
	length        int
	filters       []string
	kind, subtype string
}

func parsePDFStreamDict(d pdfTokens) (pdfStreamDict, error) {
	info := pdfStreamDict{length: -1}
	invalid := fmt.Errorf("%w: malformed PDF stream dictionary", ErrBlockedPDFActiveContent)
	for key := d.next(); key != ""; key = d.next() {
		value := d.next()
		if !strings.HasPrefix(key, "/") || value == "" {
			return info, invalid
		}
		if key == "/Filter" {
			if info.filters != nil {
				return info, invalid
			}
			array := value == "["
			if array {
				value = d.next()
			}
			for {
				if !strings.HasPrefix(value, "/") || len(info.filters) >= 16 {
					return info, invalid
				}
				info.filters = append(info.filters, value)
				if !array {
					break
				}
				value = d.next()
				if value == "]" {
					break
				}
			}
			continue
		}
		// Consume the entire value so a name or nested dictionary cannot spoof a key.
		if value == "<<" || value == "[" {
			for depth := 1; depth > 0; {
				switch d.next() {
				case "<<", "[":
					depth++
				case ">>", "]":
					depth--
				case "":
					return info, invalid
				}
			}
		} else if _, err := strconv.Atoi(value); err == nil {
			peek := d
			if _, err := strconv.Atoi(peek.next()); err == nil && peek.next() == "R" {
				d, value = peek, "indirect"
			}
		}
		switch key {
		case "/Type":
			if info.kind != "" {
				return info, invalid
			}
			info.kind = value
		case "/Subtype":
			if info.subtype != "" {
				return info, invalid
			}
			info.subtype = value
		case "/Length":
			if value != "indirect" {
				size, err := strconv.Atoi(value)
				if err != nil || size < 0 || info.length >= 0 {
					return info, invalid
				}
				info.length = size
			}
		}
	}
	return info, nil
}

func (p *pdfTokens) streamBody(length int) ([]byte, error) {
	b := *p
	if len(b) == 0 || (b[0] != '\n' && b[0] != '\r') {
		return nil, fmt.Errorf("%w: missing PDF stream EOL", ErrBlockedPDFActiveContent)
	}
	b = bytes.TrimPrefix(bytes.TrimPrefix(b, []byte("\r")), []byte("\n"))
	if length < 0 {
		// Indirect lengths require locating the terminator. Remove only its separator.
		end := bytes.Index(b, []byte("endstream"))
		if end < 0 {
			return nil, fmt.Errorf("%w: unterminated PDF stream", ErrBlockedPDFActiveContent)
		}
		length = len(bytes.TrimSuffix(bytes.TrimSuffix(b[:end], []byte("\n")), []byte("\r")))
	}
	if length > len(b) {
		return nil, fmt.Errorf("%w: truncated PDF stream", ErrBlockedPDFActiveContent)
	}
	*p = b[length:]
	if p.next() != "endstream" {
		return nil, fmt.Errorf("%w: invalid PDF stream length", ErrBlockedPDFActiveContent)
	}
	return b[:length], nil
}

func decodePDFStream(body []byte, filter string, limit int64) ([]byte, error) {
	switch filter {
	case "/FlateDecode", "/Fl":
		return inflatePDFStream(body, limit)
	case "/ASCIIHexDecode", "/AHx":
		var out []byte
		high := true
		for i, c := range body {
			if isPDFSpace(c) {
				continue
			}
			if c == '>' && len(bytes.Trim(body[i+1:], pdfWhitespace)) == 0 {
				return out, nil
			}
			v, ok := hexVal(c)
			if !ok || high && int64(len(out)) >= limit {
				break
			}
			if high {
				out = append(out, v<<4)
			} else {
				out[len(out)-1] |= v
			}
			high = !high
		}
	case "/ASCII85Decode", "/A85":
		data, ok := bytes.CutSuffix(bytes.TrimRight(body, pdfWhitespace), []byte("~>"))
		if ok {
			r := ascii85.NewDecoder(bytes.NewReader(data))
			out, err := io.ReadAll(io.LimitReader(r, limit+1))
			if err == nil && int64(len(out)) <= limit {
				return out, nil
			}
		}
	}
	return nil, fmt.Errorf("%w: unsupported, corrupt or oversized PDF stream", ErrBlockedPDFActiveContent)
}

func inflatePDFStream(compressed []byte, remaining int64) ([]byte, error) {
	src := bytes.NewReader(compressed)
	zr, err := zlib.NewReader(src)
	if err == zlib.ErrHeader {
		src.Reset(compressed)
		zr = flate.NewReader(src)
	} else if err != nil {
		return nil, fmt.Errorf("%w: invalid PDF FlateDecode header", ErrBlockedPDFActiveContent)
	}
	defer zr.Close()
	limit := min(maxPDFStreamDecompressed, remaining)
	out, err := io.ReadAll(io.LimitReader(zr, limit+1))
	if err != nil || src.Len() != 0 {
		return nil, fmt.Errorf("%w: corrupt PDF FlateDecode stream", ErrBlockedPDFActiveContent)
	}
	if int64(len(out)) > limit {
		return nil, fmt.Errorf("%w: PDF FlateDecode decompression bomb", ErrBlockedPDFActiveContent)
	}
	if int64(len(out)) > ratioThresholdBytes && int64(len(out)) > int64(len(compressed))*maxArchiveRatio {
		return nil, fmt.Errorf("%w: PDF FlateDecode ratio exceeded", ErrBlockedPDFActiveContent)
	}
	return out, nil
}

func scanPDFSyntaxChunk(b []byte) error {
	for i := 0; i < len(b); i++ {
		if b[i] != '/' {
			continue
		}
		name, end := readNormalizedPDFName(b, i)
		if blockedPDFNames[name] {
			return fmt.Errorf("%w: %s", ErrBlockedPDFActiveContent, name)
		}
		i = end - 1
	}
	return nil
}

// readNormalizedPDFName decodes a PDF Name starting at b[start] == '/', expanding #XX hex escapes.
func readNormalizedPDFName(b []byte, start int) (string, int) {
	var out strings.Builder
	out.WriteByte('/')
	i := start + 1
	for i < len(b) && !isPDFDelimOrSpace(b[i]) {
		if b[i] == '#' && i+2 < len(b) {
			if hi, ok1 := hexVal(b[i+1]); ok1 {
				if lo, ok2 := hexVal(b[i+2]); ok2 {
					out.WriteByte((hi << 4) | lo)
					i += 3
					continue
				}
			}
		}
		out.WriteByte(b[i])
		i++
	}
	return out.String(), i
}

func isPDFSpace(c byte) bool {
	return c == 0x00 || c == '\t' || c == '\n' || c == '\f' || c == '\r' || c == ' '
}

func isPDFDelimOrSpace(c byte) bool {
	if isPDFSpace(c) {
		return true
	}
	switch c {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

func hexVal(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}
