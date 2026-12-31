package main

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/localai"
	"golang.org/x/text/unicode/norm"
)

// The one whole-word matcher for every keyword list chat, tools and memory read (AU1 R4): Thai goes through the
// repo's dictionary segmenter and other text splits into words, so an entry matches only a run of whole words.
// กฎ is not found inside กรกฎาคม, who not inside whole, นาม not inside เวียดนาม. The Thai save and forget phrases are
// read on the raw text (thaiMemoryCommand, AU1 R5); wordBoundary tells where a glued เรื่อง ends (AU1 R6), wordRunsPast
// when a fact glued to จำ or ลืม could start elsewhere (AU1 R7).

type wordToken struct {
	key        string // lower case, ำ composed; an English word drops a trailing 's
	start, end int    // byte offsets in the text given to wordTokens
	thai       bool
}

func wordTokens(s string) []wordToken {
	var toks []wordToken
	runStart, runThai := -1, false
	flush := func(end int) {
		if runStart < 0 {
			return
		}
		if !runThai {
			end = runStart + len(strings.TrimRight(s[runStart:end], "-'’"))
			key := strings.ToLower(norm.NFKC.String(s[runStart:end]))
			key = strings.TrimSuffix(strings.TrimSuffix(key, "'s"), "’s")
			toks = append(toks, wordToken{key, runStart, end, false})
			runStart = -1
			return
		}
		// The dictionary is NFKC (ำ is two runes there): walk the run's own runes to map each segment back.
		pos, have, want := runStart, 0, 0
		for _, seg := range localai.SegmentThai(norm.NFKC.String(s[runStart:end])) {
			want += utf8.RuneCountInString(seg)
			from := pos
			for have < want && pos < end {
				r, size := utf8.DecodeRuneInString(s[pos:])
				have += utf8.RuneCountInString(norm.NFKC.String(string(r)))
				pos += size
			}
			if pos > from {
				toks = append(toks, wordToken{composeThaiNormalized(s[from:pos]), from, pos, true})
			}
		}
		runStart = -1
	}
	for i, r := range s {
		thai := unicode.Is(unicode.Thai, r)
		inWord := thai || unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r) ||
			strings.ContainsRune("-'’", r) && runStart >= 0 && !runThai
		if !inWord || runStart >= 0 && thai != runThai {
			flush(i)
		}
		if inWord && runStart < 0 {
			runStart, runThai = i, thai
		}
	}
	flush(len(s))
	return toks
}

// joinWords is the key of a run of words: English words keep a space between them, Thai words none.
func joinWords(toks []wordToken) string {
	var b strings.Builder
	for i, t := range toks {
		if i > 0 && !t.thai && !toks[i-1].thai {
			b.WriteByte(' ')
		}
		b.WriteString(t.key)
	}
	return b.String()
}

// wordKeys turns a keyword list into match keys once, so an entry and a prompt split the same way.
func wordKeys(entries ...string) []string {
	keys := make([]string, 0, len(entries))
	for _, e := range entries {
		keys = append(keys, joinWords(wordTokens(composeThaiNormalized(e))))
	}
	return keys
}

// wordSpans gives fn the key of each run of words from toks[i], growing it one word at a time (AU1 R5: never
// rebuilt per run, so a reader stays linear in the message), until a key passes 96 bytes or fn returns false.
func wordSpans(toks []wordToken, i int, fn func(end int, key string) bool) {
	var b strings.Builder
	for j := i; j < len(toks); j++ {
		if j > i && !toks[j].thai && !toks[j-1].thai {
			b.WriteByte(' ')
		}
		b.WriteString(toks[j].key)
		if b.Len() > 96 || !fn(j+1, b.String()) {
			return
		}
	}
}

// wordBoundary reports whether byte offset p of s falls between two words: splitting there costs the segmenter no
// extra word. One split of the whole is not enough, since the dictionary ties จำราย|งาน with จำ|รายงาน, while
// จำแนก, จำนำ and ลืมตา each need one more word when cut after จำ or ลืม, and Thatcher one more when cut after That.
// shortcut: reads at most 256 bytes past p (about 85 Thai letters) so a long message stays linear; widen it if a
// word that decides the boundary ever runs further.
func wordBoundary(s string, p int) bool {
	end := min(len(s), p+256)
	for end < len(s) && !utf8.RuneStart(s[end]) {
		end++
	}
	s = s[:end]
	return len(wordTokens(s[:p]))+len(wordTokens(s[p:])) <= len(wordTokens(s))
}

// wordRunsPast reports whether a dictionary word that starts on one of phrase's words runs on into after: จำ|ลองใน
// also reads จำลอง|ใน, ลบความจำ|รายชื่อ also reads จำราย|ชื่อ.
// shortcut: reads at most 48 bytes of after (16 Thai letters); widen it if a longer word ever starts in a phrase.
func wordRunsPast(phrase, after string) bool {
	end := min(len(after), 48)
	for _, tok := range wordTokens(phrase) {
		for j := 1; j <= end; j++ {
			if (j == len(after) || utf8.RuneStart(after[j])) && len(localai.SegmentThai(norm.NFKC.String(phrase[tok.start:]+after[:j]))) == 1 {
				return true
			}
		}
	}
	return false
}

// wordRuns holds every run of whole words in toks as a key, so a list is matched by lookup. A run that ends in
// an English word also stands without a plural s or es (invoices, branches).
func wordRuns(toks []wordToken) map[string]bool {
	runs := map[string]bool{}
	for i := range toks {
		wordSpans(toks, i, func(end int, k string) bool {
			runs[k] = true
			if !toks[end-1].thai && strings.HasSuffix(k, "s") {
				runs[strings.TrimSuffix(k, "s")] = true
				if base, ok := strings.CutSuffix(k, "es"); ok {
					runs[base] = true
				}
			}
			return true
		})
	}
	return runs
}

// wordSuffix gives the index of the first of the trailing words of toks that make up key, or -1.
func wordSuffix(toks []wordToken, key string) int {
	for j := len(toks) - 1; j >= 0; j-- {
		if k := joinWords(toks[j:]); k == key {
			return j
		} else if len(k) > len(key) {
			break
		}
	}
	return -1
}
