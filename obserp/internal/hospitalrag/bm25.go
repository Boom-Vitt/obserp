package hospitalrag

import (
	"math"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	bm25K1 = 1.2
	bm25B  = 0.75
	// A Thai word yields about four trigram terms where an English word yields
	// one; without this a single long Thai word outvotes "GOP" or "VAT".
	thaiTermWeight = 0.25
	// Front-matter keywords are a document's synonyms and abbreviations. A
	// question term among them lifts every passage of that document equally:
	// it routes the question to the document and leaves the order of its
	// sections to the text.
	keywordCredit = 0.25
	// A passage must match at least this share of the question's IDF weight
	// and two of its terms; below that the honest answer is "no evidence".
	// eval_test.go holds the questions this was calibrated on.
	minCoverage = 0.40
)

var stopwords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields("a an the of to in on at for by with and or is are was were be been it its this that " +
		"these those as from do does did how what when where which who why can could should would will may must i we you " +
		"they our your my me us their there if then so not please tell about into any all each have has had need want know " +
		"much many often long") {
		m[w] = true
	}
	return m
}()

func isThai(r rune) bool { return r >= 0x0E01 && r <= 0x0E3A || r >= 0x0E40 && r <= 0x0E4E }

// Question particles carry no topic; left in, their trigrams outvote the content words.
var thaiParticles = strings.NewReplacer("หรือไม่", " ", "ได้ไหม", " ", "อย่างไร", " ", "ยังไง", " ", "เท่าไร", " ",
	"เท่าไหร่", " ", "อะไร", " ", "ครับ", " ", "ค่ะ", " ", "หน่อย", " ", "บ้าง", " ", "ไหม", " ")

// tokens yields stemmed lowercase Latin words (stopwords removed), whole
// numbers ("50,000" is one token), and overlapping 3-rune grams of each Thai run.
// shortcut: Thai has no word spaces and no dictionary is linked here, so Thai
// matches by character trigram; swap in a segmenter if recall on long Thai
// questions drops.
func tokens(s string) []string {
	var out []string
	var run []rune
	kind := 0 // 1 Latin letters, 2 digits, 3 Thai
	flush := func() {
		switch {
		case len(run) == 0:
		case kind == 3:
			for i := 0; i == 0 || i+3 <= len(run); i++ {
				out = append(out, string(run[i:min(i+3, len(run))]))
			}
		case kind == 2:
			out = append(out, string(run))
		case len(run) > 1 && !stopwords[string(run)]:
			out = append(out, stem(string(run)))
		}
		run = run[:0]
	}
	text := []rune(thaiParticles.Replace(s))
	for i, r := range text {
		r = unicode.ToLower(r)
		if r >= '๐' && r <= '๙' {
			r = '0' + r - '๐'
		}
		k := 0
		switch {
		case isThai(r):
			k = 3
		case unicode.IsDigit(r):
			k = 2
		case unicode.IsLetter(r):
			k = 1
		case r == ',' && kind == 2 && i+1 < len(text) && unicode.IsDigit(text[i+1]):
			continue // thousands separator inside a number
		}
		if k != kind {
			flush()
			kind = k
		}
		if k != 0 {
			run = append(run, r)
		}
	}
	flush()
	return out
}

// stem folds the English endings SOP prose varies most (plural, -ed, -ing,
// -ment, -ity, -al, -ication, -ion, final e/y, a doubled last letter), so
// "notified", "notifies" and "notification" all meet "notify". Documents and
// questions go through it alike, so an odd stem still matches itself.
func stem(w string) string {
	strip := func(suffixes ...string) {
		for _, suffix := range suffixes {
			if base, ok := strings.CutSuffix(w, suffix); ok && len(base) >= 3 {
				w = base
				return
			}
		}
	}
	switch {
	case len(w) > 5 && (strings.HasSuffix(w, "ies") || strings.HasSuffix(w, "ied")):
		w = w[:len(w)-3] + "y"
	case !strings.HasSuffix(w, "ss"):
		strip("es", "s")
	}
	strip("ing", "ed")
	strip("ment", "ity", "al")
	strip("ication", "ion")
	if n := len(w); n > 3 && (w[n-1] == 'e' || w[n-1] == 'y') {
		w = w[:n-1]
	}
	if n := len(w); n > 3 && w[n-1] == w[n-2] {
		w = w[:n-1]
	}
	return w
}

// search ranks chunks by BM25. Scores are rounded to millionths and ties keep
// corpus order, so the same corpus and question always give the same passages.
// shortcut: linear scan over every chunk, fine for a few hundred; build
// postings lists if the corpus grows past ~10k chunks.
func (ix *Index) search(question string, k int) []Passage {
	passages := make([]Passage, 0, k)
	for _, h := range ix.rank(question, k) {
		c := ix.chunks[h.chunk]
		passages = append(passages, Passage{Text: c.text, Score: h.score, Citation: c.cite})
	}
	return passages
}

type bm25Hit struct {
	chunk int
	score int64
}

// RankBM25 ranks texts against question with the same BM25, Thai trigram and
// coverage rules as the SOP index and returns up to k indexes into texts,
// best first. Texts below the coverage floor are left out.
func RankBM25(question string, texts []string, k int) []int {
	if len(texts) == 0 || k <= 0 {
		return nil
	}
	ix := &Index{df: map[string]int{}}
	total := 0
	for _, t := range texts {
		c := chunk{tf: map[string]int{}}
		for _, tok := range tokens(t) {
			c.tf[tok]++
			c.n++
		}
		for tok := range c.tf {
			ix.df[tok]++
		}
		total += c.n
		ix.chunks = append(ix.chunks, c)
	}
	ix.avgLen = max(float64(total)/float64(len(texts)), 1)
	var out []int
	for _, h := range ix.rank(question, k) {
		out = append(out, h.chunk)
	}
	return out
}

func (ix *Index) rank(question string, k int) []bm25Hit {
	terms := tokens(question)
	slices.Sort(terms)
	terms = slices.Compact(terms)
	idf := make([]float64, len(terms))
	total := 0.0
	n := float64(len(ix.chunks))
	for i, t := range terms {
		df := float64(ix.df[t])
		idf[i] = math.Log(1 + (n-df+0.5)/(df+0.5))
		if r, _ := utf8.DecodeRuneInString(t); isThai(r) {
			idf[i] *= thaiTermWeight
		}
		total += idf[i]
	}
	var ranked []bm25Hit
	for ci, c := range ix.chunks {
		// float64() conversions stop the compiler fusing multiply-adds, which would change low bits per CPU.
		norm := float64(bm25K1 * (1 - bm25B + float64(bm25B*float64(c.n))/ix.avgLen))
		score, matched, hits := 0.0, 0.0, 0
		for i, t := range terms {
			tf := float64(c.tf[t])
			if tf > 0 || c.keywords[t] {
				hits++
				matched += idf[i]
			}
			if tf > 0 {
				score += float64(idf[i] * tf * (bm25K1 + 1) / (tf + norm))
			}
			if c.keywords[t] {
				score += float64(keywordCredit * idf[i])
			}
		}
		if matched >= float64(minCoverage*total) && (hits >= 2 || len(terms) == 1) {
			ranked = append(ranked, bm25Hit{ci, int64(math.Round(score * 1e6))})
		}
	}
	sort.SliceStable(ranked, func(a, b int) bool { return ranked[a].score > ranked[b].score })
	return ranked[:min(k, len(ranked))]
}
