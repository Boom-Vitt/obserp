package main

import (
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func TestKBFuseAddsBM25OnlyArticlesAndRanksAgreement(t *testing.T) {
	t.Parallel()
	vector := []kbPassage{{ArticleID: "a", Title: "Parking"}, {ArticleID: "b", Title: "Annual leave"}}
	articles := []erpwire.Row{
		{"id": "a", "title": "Parking", "body": "Staff parking permits are issued by security."},
		{"id": "b", "title": "Annual leave", "body": "Employees get 10 days of annual leave per year."},
		{"id": "c", "title": "Leave carry-over", "body": "Unused annual leave days carry over up to 5 days."},
	}
	fuseTerms := kbQueryTerms("annual leave days")
	fuseW := kbTermWeights(fuseTerms, []string{"parking", "annual leave", "leave carry-over"})
	got := kbFuse(vector, articles, "annual leave days", fuseTerms, fuseW, 20)
	ids := make([]string, len(got))
	for i, p := range got {
		ids[i] = p.ArticleID
	}
	if len(got) != 3 || got[0].ArticleID != "b" {
		t.Fatalf("fused order %v, want b (both legs) first and c added", ids)
	}
	for _, p := range got {
		if p.ArticleID == "c" && (p.Content == "" || !p.supported) {
			t.Fatal("BM25-only article must carry its body and its own support (it passed the coverage floor)")
		}
	}
	if got := kbFuse(vector, articles, "annual leave days", fuseTerms, fuseW, 1); len(got) != 1 {
		t.Fatalf("limit ignored: %d", len(got))
	}
}

func TestKBOrderByScores(t *testing.T) {
	t.Parallel()
	in := []kbPassage{{ArticleID: "a"}, {ArticleID: "b"}, {ArticleID: "c"}}
	out := kbOrderByScores(in, []float64{0.1, 0.9, 0.1})
	if out[0].ArticleID != "b" || out[1].ArticleID != "a" || out[2].ArticleID != "c" {
		t.Fatalf("got %v, want b a c (ties keep fused order)", out)
	}
}

func TestKBRerankConfident(t *testing.T) {
	t.Parallel()
	if kbRerankConfident([]float64{0.0067, 0.001, 0.004}) {
		t.Fatal("near-zero scores must keep the fused order")
	}
	if !kbRerankConfident([]float64{0.1, 0.98}) {
		t.Fatal("a confident top score must reorder")
	}
}

func TestKBFuseDropsWeakBM25OnlyArticle(t *testing.T) {
	t.Parallel()
	// BM25's own floor keeps "night shift" (coverage 0.47); the kbMinCoverage support check must not.
	q := "annual leave days per year for nurses"
	docs := [][2]string{{"Night shift", "Nurses rotate night shifts; days off per year are listed."}, {"Annual leave", "Annual leave is 10 days per year."},
		{"Parking", "Permits from security."}, {"Meals", "Canteen hours."}, {"Uniforms", "Washed weekly."}}
	var articles []erpwire.Row
	var folded []string
	for i, d := range docs {
		articles = append(articles, erpwire.Row{"id": string(rune('a' + i)), "title": d[0], "body": d[1]})
		folded = append(folded, kbFold(d[0]+"\n"+d[1]))
	}
	terms := kbQueryTerms(q)
	got := kbFuse(nil, articles, q, terms, kbTermWeights(terms, folded), 20)
	if len(got) != 1 || got[0].ArticleID != "b" {
		t.Fatalf("got %+v, want only the annual leave article", got)
	}
}

func TestKBBestChunkPicksMatchingSection(t *testing.T) {
	t.Parallel()
	body := "# Parking\n" + strings.Repeat("Parking permits are issued by security. ", 60) + "\n# Leave\nAnnual leave is 10 days per year."
	if got := kbBestChunk("annual leave days", body); !strings.Contains(got, "Annual leave") {
		t.Fatalf("got the wrong chunk: %.60q", got)
	}
}
