package hospitalrag

import (
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"
)

// The shipped pack, relative to this package directory.
const corpusDir = "../../../content/hospital-sop-jci8"

var corpusDocs = []string{
	"BO-FMS-001", "BO-GHA-001", "BO-GOV-001", "BO-LSW-001", "BO-MMU-001",
	"BO-PDPA-001", "BO-SQE-001", "BO-TAX-001", "BO-TAX-002",
}

func loadCorpus(t *testing.T) (fs.FS, *Index) {
	t.Helper()
	fsys := os.DirFS(corpusDir)
	return fsys, mustLoad(t, fsys)
}

func TestCorpusLoadsEveryDocumentWithExactCitations(t *testing.T) {
	fsys, ix := loadCorpus(t)
	assertCitations(t, fsys, ix)

	chunks := map[string]int{}
	for _, c := range ix.chunks {
		chunks[c.cite.DocID]++
		if c.cite.TitleTH == "" || !strings.HasPrefix(c.cite.Path, c.cite.DocID) {
			t.Errorf("%s: needs title_th and a file named after its id", c.cite.Path)
		}
		if n := len([]rune(c.text)); n > softChunkRunes {
			t.Errorf("%s:%d %q: %d runes is too long to quote whole; add a ### heading", c.cite.Path, c.cite.StartLine, c.cite.Section, n)
		}
	}
	var ids []string
	for id, n := range chunks {
		ids = append(ids, id)
		if n < 15 {
			t.Errorf("%s has only %d passages", id, n)
		}
	}
	slices.Sort(ids)
	if !slices.Equal(ids, corpusDocs) {
		t.Errorf("documents = %v, want %v", ids, corpusDocs)
	}
}

func TestCorpusIsBilingual(t *testing.T) {
	_, ix := loadCorpus(t)
	for _, c := range ix.chunks {
		thai, latin := 0, 0
		for _, r := range c.text {
			switch {
			case isThai(r):
				thai++
			case unicode.Is(unicode.Latin, r):
				latin++
			}
		}
		if thai < 20 || latin < 20 {
			t.Errorf("%s:%d %q has %d Thai and %d Latin letters; every passage carries both languages",
				c.cite.Path, c.cite.StartLine, c.cite.Section, thai, latin)
		}
	}
}

// The pack itself must stay inside the boundaries it describes, because a
// passage is served verbatim: no dose-like quantities (Non-SaMD), no patient
// or national identifiers (Zero-PHI), no card-like numbers (Zero-PAN).
func TestCorpusHasNoDosesPatientIdentifiersOrCardNumbers(t *testing.T) {
	dose := regexp.MustCompile(`(?i)\d\s?(mg|mcg|µg|ug|iu|ml|cc|mmol|meq)\b|mg\s?/\s?kg|\d\s?(มก\.|มิลลิกรัม|มล\.|มิลลิลิตร|ซีซี|ไมโครกรัม)`)
	longNumber := regexp.MustCompile(`\d{13,}`)
	fsys, _ := loadCorpus(t)
	files, err := fs.Glob(fsys, "*.md")
	if err != nil || len(files) != len(corpusDocs)+1 {
		t.Fatalf("pack files = %v, %v", files, err)
	}
	for _, file := range files {
		data, err := fs.ReadFile(fsys, file)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			lower := strings.ToLower(line)
			switch {
			case dose.MatchString(line):
				t.Errorf("%s:%d: dose-like quantity %q", file, i+1, dose.FindString(line))
			case longNumber.MatchString(line), sensitiveNumber(line):
				t.Errorf("%s:%d: identifier-like number", file, i+1)
			case patientID.MatchString(lower):
				t.Errorf("%s:%d: patient-number pattern %q", file, i+1, patientID.FindString(lower))
			}
		}
	}
}
