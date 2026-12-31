package kbgen

import (
	"reflect"
	"regexp"
	"testing"
	"unicode/utf8"
)

func TestDocIsDeterministicAndSafe(t *testing.T) {
	idLike := regexp.MustCompile(`\d{6,}`)
	langs := map[string]int{}
	topicsSeen := map[int]bool{}
	for i := 0; i < 2000; i++ {
		a, b := Doc(7, i), Doc(7, i)
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("doc %d differs between calls", i)
		}
		if idLike.MatchString(a.Title + a.Body) {
			t.Fatalf("doc %d has an ID-like number: %q", i, a.Title)
		}
		if n := utf8.RuneCountInString(a.Body); n < 200 || n > 2000 {
			t.Fatalf("doc %d body %d runes, want one chunk", i, n)
		}
		langs[a.Lang]++
		topicsSeen[a.Topic] = true
	}
	if Doc(7, 0).Body == Doc(8, 0).Body && Doc(7, 1).Body == Doc(8, 1).Body {
		t.Fatal("seed does not change the stream")
	}
	if langs["en"] < 200 || langs["th"] < 1200 || len(topicsSeen) != len(topics) {
		t.Fatalf("mix: %v topics %d", langs, len(topicsSeen))
	}
}
