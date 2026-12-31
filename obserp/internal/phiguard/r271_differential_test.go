package phiguard_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/Boom-Vitt/obserp/internal/phiguard/phiguardtest/buildgate"
)

// Item 271 review 1: the gate refuses every variant the integration build gate (d4f06decd, copied as buildgate)
// refuses. The variants are seeds with one hiding character at every position (each default-ignorable mark, a
// break raw or escaped, a percent escape, an invalid byte at every byte), two marks at every pair of positions,
// and the digits in Thai or full width. Redact must clear what Check holds in an HN or AN seed.
func TestR271NeverWeakerThanBuildGate(t *testing.T) {
	seeds := []string{
		"HN 6612345", "AN 651187", "x HN 6612345", "ผู้ป่วย HN 6612345", "AN 12-AN 651187",
		"HN Tax ID 1101700230708", "เลขบัตรประชาชน 1101700230708", "National ID 1101700230708",
	}
	inserts := []string{
		"\u200b", "\u200c", "\u200d", "\u2060", "\ufeff", "\u00ad", "\u200e", "\u2066", "\u034f", "\ufe0f",
		"\U000E0100", "\u180b", "\U000E0001", "\n", `\n`, `\t`, " ", "%20", "%E2%80%8B",
	}
	pairs := [][2]string{{"\u200e", "\u200b"}, {"\u200b", "\u200e"}, {"\U000E0100", "\u00ad"}}
	digits := func(zero rune) func(string) string {
		return func(s string) string {
			return strings.Map(func(r rune) rune {
				if r >= '0' && r <= '9' {
					return zero + r - '0'
				}
				return r
			}, s)
		}
	}
	oldHolds := func(s string) bool { return buildgate.Check(buildgate.Field{Name: "text", Text: s}) != nil }
	// A mask reads as a label itself ("[REDACTED_HN] 2345" is "HN 2345" to Check), so the masks are read as spaces.
	unmask := strings.NewReplacer("[REDACTED_HN]", " ", "[REDACTED_ID]", " ", "[REDACTED_EMAIL]", " ")
	var weaker, kept, n int
	try := func(seed, v string) {
		n++
		if !oldHolds(v) {
			return
		}
		if !held(v) {
			if weaker++; weaker <= 10 {
				t.Errorf("build gate refuses %+q, this gate passes it", v)
			}
			return
		}
		// Redact masks HN, AN and labelled citizen IDs; the national ID behind "HN Tax ID" is Check's alone.
		if (strings.HasPrefix(seed, "HN 6") || strings.HasPrefix(seed, "AN") || strings.HasPrefix(seed, "ผู้ป่วย")) && utf8.ValidString(v) {
			if got := phiguard.Redact(v); held(unmask.Replace(got)) {
				if kept++; kept <= 10 {
					t.Errorf("Check refuses Redact(%+q) = %+q", v, got)
				}
			}
		}
	}
	for _, seed := range seeds {
		for _, base := range []string{seed, digits('๐')(seed), digits('０')(seed)} {
			for i := range len(base) + 1 {
				if i == len(base) || utf8.RuneStart(base[i]) {
					for _, in := range inserts {
						try(seed, base[:i]+in+base[i:])
					}
				}
				try(seed, base[:i]+"\xff"+base[i:])
			}
		}
		for i := range len(seed) + 1 {
			for j := i; j <= len(seed); j++ {
				if (i < len(seed) && !utf8.RuneStart(seed[i])) || (j < len(seed) && !utf8.RuneStart(seed[j])) {
					continue
				}
				for _, p := range pairs {
					try(seed, seed[:i]+p[0]+seed[i:j]+p[1]+seed[j:])
				}
			}
		}
	}
	if weaker+kept > 0 {
		t.Errorf("%d variants: %d passed that the build gate refuses, %d kept an ID after Redact", n, weaker, kept)
	}
}
