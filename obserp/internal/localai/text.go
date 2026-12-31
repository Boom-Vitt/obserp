package localai

import (
	_ "embed"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

func utf16Length(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r > 0xffff {
			n++
		}
	}
	return n
}

func fold(s string) string { return strings.ToLower(norm.NFKC.String(s)) }

//go:embed thaidict.txt
var thaiDictionary string
var thaiOnce sync.Once
var thaiWords []string
var thaiMax int

func loadThai() {
	thaiWords = make([]string, 0, 27000)
	for line := range strings.SplitSeq(thaiDictionary, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = norm.NFKC.String(line)
		thaiWords = append(thaiWords, line)
		if n := utf8.RuneCountInString(line); n > thaiMax {
			thaiMax = n
		}
	}
	sort.Strings(thaiWords)
}

func isThai(r rune) bool { return r >= 0x0e01 && r <= 0x0e4e }

// Thai uses dictionary boundaries rather than whitespace or substring bans.
// Dynamic programming minimizes unknown characters, then dictionary word count;
// equal analyses prefer a longer first word. This retains compound words while
// recognizing numeric words adjacent to ordinary Thai words. O(n*maxWord) work
// and O(n) memory are bounded by the accepted prose/query length.
func thaiSegments(s string) []string {
	thaiOnce.Do(loadThai)
	r := []rune(s)
	n := len(r)
	unknown := make([]int, n+1)
	words := make([]int, n+1)
	next := make([]int, n)
	for i := n - 1; i >= 0; i-- {
		unknown[i] = unknown[i+1] + 1
		words[i] = words[i+1] + 1
		next[i] = i + 1
		end := i + thaiMax
		if end > n {
			end = n
		}
		for j := i + 1; j <= end; j++ {
			word := string(r[i:j])
			at := sort.SearchStrings(thaiWords, word)
			if at == len(thaiWords) || thaiWords[at] != word {
				continue
			}
			u, w := unknown[j], words[j]+1
			if u < unknown[i] || (u == unknown[i] && (w < words[i] || (w == words[i] && j > next[i]))) {
				unknown[i] = u
				words[i] = w
				next[i] = j
			}
		}
	}
	out := []string{}
	for i := 0; i < n; i = next[i] {
		out = append(out, string(r[i:next[i]]))
	}
	return out
}

// SegmentThai segments Thai script using the embedded dictionary.
func SegmentThai(s string) []string { return thaiSegments(s) }

// LexicalWords tokenizes text into normalized English words, numbers, and dictionary-segmented Thai words.
func LexicalWords(s string) []string { return lexicalWords(s) }

func lexicalWords(s string) []string {
	s = fold(s)
	result := []string{}
	start := -1
	thai := false
	flush := func(end int) {
		if start < 0 {
			return
		}
		word := s[start:end]
		if thai {
			result = append(result, thaiSegments(word)...)
		} else {
			result = append(result, word)
		}
		start = -1
	}
	for at, r := range s {
		word := unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsNumber(r)
		t := isThai(r)
		if !word {
			flush(at)
			continue
		}
		if start >= 0 && thai != t {
			flush(at)
		}
		if start < 0 {
			start = at
			thai = t
		}
	}
	flush(len(s))
	return result
}
