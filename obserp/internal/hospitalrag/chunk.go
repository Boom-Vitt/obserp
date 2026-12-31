package hospitalrag

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// A section longer than this is split at the next blank line.
const softChunkRunes = 3000

type chunk struct {
	cite     Citation
	text     string
	tf       map[string]int
	n        int
	keywords map[string]bool // the document's front-matter keywords, shared by its chunks
}

// parseDoc splits one SOP into citable chunks: front matter (`key: value`
// between `---` lines) names the document, and each #/##/### heading starts a
// chunk whose text is the exact source lines it cites.
func parseDoc(file, data string) ([]chunk, error) {
	lines := strings.Split(strings.ReplaceAll(strings.TrimPrefix(data, "\xef\xbb\xbf"), "\r\n", "\n"), "\n")
	if strings.TrimSpace(lines[0]) != "---" {
		return nil, errors.New("missing front matter")
	}
	meta := map[string]string{}
	body := 0
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			body = i + 1
			break
		}
		key, value, ok := strings.Cut(lines[i], ":")
		if !ok {
			return nil, fmt.Errorf("line %d: front matter needs key: value", i+1)
		}
		meta[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	if body == 0 {
		return nil, errors.New("front matter is not closed")
	}
	for _, key := range []string{"id", "title", "version", "effective"} {
		if meta[key] == "" {
			return nil, fmt.Errorf("front matter needs %s", key)
		}
	}
	base := Citation{DocID: meta["id"], Title: meta["title"], TitleTH: meta["title_th"],
		Version: meta["version"], Effective: meta["effective"], Path: file}
	keywords := map[string]bool{}
	for _, t := range tokens(meta["keywords"]) {
		if t[0] < '0' || t[0] > '9' { // "TM.30" must not claim every question with a 30 in it
			keywords[t] = true
		}
	}

	var out []chunk
	section, h2 := meta["title"], ""
	start, last, size := 0, 0, 0 // open chunk: 1-based line span and rune count of its body
	emit := func() {
		if start != 0 && size > 0 {
			cite := base
			cite.Section, cite.StartLine, cite.EndLine = section, start, last
			text := strings.Join(lines[start-1:last], "\n")
			sum := sha256.Sum256([]byte(text))
			cite.SHA256 = hex.EncodeToString(sum[:])
			c := chunk{cite: cite, text: text, tf: map[string]int{}, keywords: keywords}
			for _, t := range tokens(section + "\n" + text) {
				c.tf[t]++
				c.n++
			}
			out = append(out, c)
		}
		start, size = 0, 0
	}
	fence, gap := false, false
	for i := body; i < len(lines); i++ {
		line, no := lines[i], i+1
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			fence = !fence
		} else if !fence {
			if level, text := Heading(line); level > 0 {
				emit()
				switch level {
				case 2:
					h2, section = text, text
				case 3:
					section = h2 + " › " + text
				default:
					h2, section = "", text
				}
				start, last, gap = no, no, false
				continue
			}
			if trimmed == "" {
				gap = true
				continue
			}
			if gap && size >= softChunkRunes {
				emit()
			}
		}
		if start == 0 {
			start = no
		}
		last, gap = no, false
		size += utf8.RuneCountInString(line)
	}
	emit()
	if len(out) == 0 {
		return nil, errors.New("document has no content")
	}
	return out, nil
}

// Heading returns the markdown heading level (1-3) and text of line, or 0.
func Heading(line string) (int, string) {
	for level, prefix := range []string{"# ", "## ", "### "} {
		if text, ok := strings.CutPrefix(line, prefix); ok {
			return level + 1, strings.TrimSpace(text)
		}
	}
	return 0, ""
}
