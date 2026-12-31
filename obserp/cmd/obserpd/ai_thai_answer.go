package main

import (
	"strings"
	"unicode"
)

// Finance field-name words a model copies from tool keys (mrr_baht, monthly_burn_baht, pipeline_baht).
var thaiAnswerJargon = map[string]bool{"mrr": true, "burn": true, "pipeline": true, "runway": true}

// English glosses a model put in brackets after a Thai term in the 2026-12-06 pass. Other bracketed
// English stays: names, acronyms and file types such as (DGH) or (PDF) are real content.
var thaiAnswerGlosses = map[string]bool{"total": true, "read-only": true, "pending expense": true}

// Malay and Indonesian words a model slipped into Thai answers (Jika, Jurnal in the 2026-12-12 audit). None is an
// English word, a code or a unit; "dan" is left out because it is also a name.
var thaiAnswerForeign = map[string]bool{
	"jika": true, "jurnal": true, "untuk": true, "adalah": true, "dengan": true, "tidak": true, "yang": true,
	"akan": true, "dari": true, "pada": true, "atau": true, "sudah": true, "belum": true, "bisa": true,
	"karena": true, "kerana": true, "sebagai": true, "tersebut": true, "telah": true, "dapat": true, "juga": true,
	"harus": true, "ialah": true, "boleh": true, "anda": true, "kami": true, "akaun": true, "invois": true,
}

func hasThai(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return unicode.Is(unicode.Thai, r) }) >= 0
}

// thaiAnswerFilter cleans a streamed answer to a Thai question: it drops bracketed English glosses
// such as "(MRR)" or "(read-only)", bare "[1]" source markers (the chat shows no source chips), the
// finance jargon above, Vietnamese and Malay words and stray tags such as "<r2e2>". Text is held back only while a bracket or an English word is still
// open, so the answer keeps streaming.
type thaiAnswerFilter struct{ held []rune }

// Write takes the next streamed delta and returns the text that is safe to show now.
func (f *thaiAnswerFilter) Write(delta string) string {
	var out strings.Builder
	for _, r := range delta {
		f.held = append(f.held, r)
		f.settle(&out, false)
	}
	return out.String()
}

// Flush returns whatever is still held when the answer ends.
func (f *thaiAnswerFilter) Flush() string {
	var out strings.Builder
	f.settle(&out, true)
	return out.String()
}

func (f *thaiAnswerFilter) settle(out *strings.Builder, end bool) {
	for len(f.held) > 0 {
		h := f.held
		switch {
		case h[0] == '(' || h[0] == '[':
			closer := map[rune]rune{'(': ')', '[': ']'}[h[0]]
			last := h[len(h)-1]
			if len(h) > 1 && last == closer {
				if !droppable(h[0], h[1:len(h)-1]) {
					out.WriteString(string(h))
				}
				f.held = nil
				return
			}
			if _, ok := glossRunes(h[0], h[1:]); !end && ok && last != '\n' && len(h) < 48 {
				return // still open and still looks like a gloss or a marker
			}
			out.WriteRune(h[0]) // not a gloss: let the rest through on its own
			f.held = h[1:]
		case h[0] == '<':
			// OpenThai2.2 writes <t>...</t> around Thai paragraphs as plain text; drop the tags only.
			s := string(h)
			// A short tag with a digit in its name, such as <r2e2>, is a model token fragment: drop it whole.
			// A plain tag such as <b> stays, as content the model meant to write.
			if tag := paragraphTag(s); tag != "" {
				f.held = h[len(tag):]
				continue
			}
			if !end && openTag(h) {
				return // the tag may still be arriving
			}
			out.WriteRune('<')
			f.held = h[1:]
		case unicode.Is(unicode.Latin, h[0]):
			n := 0
			for n < len(h) && unicode.Is(unicode.Latin, h[n]) {
				n++
			}
			if n == len(h) && !end {
				return // the word may continue
			}
			if w := string(h[:n]); !thaiAnswerJargon[strings.ToLower(w)] && !thaiAnswerForeign[strings.ToLower(w)] && !vietnameseWord(h[:n]) {
				out.WriteString(w)
			}
			f.held = h[n:]
		default:
			out.WriteRune(h[0])
			f.held = h[1:]
		}
	}
}

// droppable: "(" + a known gloss or jargon word, or "[" + a citation number.
func droppable(open rune, inner []rune) bool {
	_, ok := glossRunes(open, inner)
	if !ok || len(inner) == 0 {
		return false
	}
	if open == '[' {
		return true
	}
	key := strings.ToLower(strings.TrimSpace(string(inner)))
	return thaiAnswerJargon[key] || thaiAnswerGlosses[key]
}

// glossRunes reports whether inner could still be a gloss (or a marker) and counts its letters.
func glossRunes(open rune, inner []rune) (letters int, ok bool) {
	for _, r := range inner {
		switch {
		case open == '[' && (r >= '0' && r <= '9' || r == ',' || r == ' ' || r == '-'):
		case open == '(' && isASCIILetter(r):
			letters++
		case open == '(' && strings.ContainsRune(" -/&.',", r):
		default:
			return letters, false
		}
	}
	return letters, true
}

func isASCIILetter(r rune) bool { return r < 128 && unicode.IsLetter(r) }

// paragraphTag returns the tag s starts with when it is one to drop: <t>, </t>, or a short letter-led tag with a
// digit such as <r2e2>. A "<" before a space or a digit is a comparison and stays.
func paragraphTag(s string) string {
	if strings.HasPrefix(s, "<t>") || strings.HasPrefix(s, "</t>") {
		return s[:strings.IndexByte(s, '>')+1]
	}
	r := []rune(s)
	if !openTag(r) {
		return ""
	}
	for i, c := range r {
		if c == '>' && i > 1 {
			if strings.ContainsAny(string(r[:i]), "0123456789") {
				return string(r[:i+1])
			}
			return ""
		}
	}
	return ""
}

// openTag reports whether h could be the start of such a tag: "<", "/" optional, an ASCII letter, then up to 15
// letters or digits, the ">" included once it arrives.
func openTag(h []rune) bool {
	i := 1
	if i < len(h) && h[i] == '/' {
		i++
	}
	if i < len(h) && !isASCIILetter(h[i]) {
		return false
	}
	for j := i; j < len(h); j++ {
		if h[j] == '>' {
			return j > i
		}
		if !(isASCIILetter(h[j]) || h[j] >= '0' && h[j] <= '9' || h[j] == '_') || j-i >= 16 {
			return false
		}
	}
	return true
}

// vietnameseWord: a word with a letter only Vietnamese uses (ă đ ơ ư ĩ ũ ã õ and the dotted and hooked vowels), or a
// lowercase word with any accent, such as "mã", "không" or "là". A capitalised accented word such as "Nestlé" is a
// name and stays.
func vietnameseWord(w []rune) bool {
	accented := false
	for _, r := range w {
		switch {
		case r >= 0x1EA0 && r <= 0x1EF9 || strings.ContainsRune("ăĂđĐơƠưƯĩĨũŨãÃõÕ", r):
			return true
		case r >= 128:
			accented = true
		}
	}
	return accented && unicode.IsLower(w[0])
}

// cleanThaiAnswer applies the same filter to a whole answer, for the stored conversation.
func cleanThaiAnswer(s string) string {
	var f thaiAnswerFilter
	return strings.TrimSpace(f.Write(s) + f.Flush())
}
