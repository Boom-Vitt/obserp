package hospitalrag

import (
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestTokens(t *testing.T) {
	for in, want := range map[string]string{
		"The Licenses of the policies": "licens polic",
		"TM.30 and TM30, PP.30":        "tm 30 tm 30 pp 30",
		"Sec. 40(6) at 2–8 °C":         "sec 40 6 2 8",
		"THB 1,234,567.89 or 50,000":   "thb 1234567 89 50000",
		"ร้อยละ ๙๐":                    "ร้อ ้อย อยล ยละ 90",
		"ยา FEFO lot":                  "ยา fefo lot",
		"ภาษีซื้อ":                     "ภาษ าษี ษีซ ีซื ซื้ ื้อ",
		"ภาษีซื้อเฉลี่ยอย่างไรครับ":           "ภาษ าษี ษีซ ีซื ซื้ ื้อ ้อเ อเฉ เฉล ฉลี ลี่ ี่ย",
		"คลังยา12ชั้น":                        "คลั ลัง ังย งยา 12 ชั้ ั้น",
		"How do I ... ? A B c":                "",
		"how much, how many, how often":       "",
		"Invoice, invoices; INVOICE’s.":       "invoic invoic invoic",
		"store stored storing stores":         "stor stor stor stor",
		"notify notified notification":        "notif notif notif",
		"expire expired expiry expiring":      "expir expir expir expir",
		"nurse nurses nursing":                "nurs nurs nurs",
		"approve approval approved":           "approv approv approv",
		"apportion apportioned apportionment": "apport apport apport",
		"reappointed reappointment":           "reappoint reappoint",
		"valid validity":                      "valid valid",
		"class classes process bps fees":      "clas clas proces bps fee",
		"submit submitted billing bill":       "submit submit bil bil",
	} {
		if got := strings.Join(tokens(in), " "); got != want {
			t.Errorf("tokens(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSearchRanksTheSectionThatAnswers(t *testing.T) {
	ix := mustLoad(t, sampleFS())
	for q, wantSection := range map[string]string{
		"what is the cold chain temperature range":      "5.1 Cold chain range",
		"when must a recalled lot be frozen in the ERP": "5.2 Lot recall",
		"how long are temperature logs kept":            "6. Records",
		"exempt ratio 9,250 bps":                        "8.1 Rule applies",
		"เรียกคืนยาต้องระงับ lot ภายในกี่ชั่วโมง": "5.2 Lot recall",
		"ตู้เย็นเก็บยากี่องศา":                    "5.1 Cold chain range",
		"how is common input VAT apportioned":     "5.1 Apportionment",
	} {
		got := ix.search(q, topK)
		if len(got) == 0 || !strings.Contains(got[0].Citation.Section, wantSection) {
			t.Errorf("search(%q) top = %+v, want section %q", q, got, wantSection)
			continue
		}
		for i := 1; i < len(got); i++ {
			if got[i].Score > got[i-1].Score {
				t.Errorf("search(%q) is not sorted by score", q)
			}
		}
	}
	if got := ix.search("zebra quantum llama", topK); len(got) != 0 {
		t.Errorf("unknown words must find nothing, got %+v", got)
	}
	if got := ix.search("?!", topK); len(got) != 0 {
		t.Errorf("a question without words must find nothing, got %+v", got)
	}
	if got := ix.search("cold France", topK); len(got) != 0 {
		t.Errorf("one matching word out of two is not evidence, got %+v", got)
	}
}

// "fridge" appears only in the front-matter keywords of T-MMU-001: it routes
// the question to that document, and the text still decides the section.
func TestKeywordsRouteToTheDocumentNotTheSection(t *testing.T) {
	ix := mustLoad(t, sampleFS())
	got := ix.search("fridge", topK)
	if len(got) != topK {
		t.Fatalf("keyword-only question found %d passages", len(got))
	}
	for i, p := range got {
		if p.Citation.DocID != "T-MMU-001" || i > 0 && (p.Score != got[0].Score || p.Citation.StartLine <= got[i-1].Citation.StartLine) {
			t.Errorf("keyword credit must be equal across the document and keep file order: %+v", p.Citation)
		}
	}
	if got := ix.search("fridge lot recall", topK); len(got) == 0 || !strings.Contains(got[0].Citation.Section, "5.2 Lot recall") {
		t.Errorf("text must still pick the section, got %+v", got)
	}
}

// Equal scores keep corpus order, so duplicated text cannot reorder between runs.
func TestSearchBreaksTiesByCorpusOrder(t *testing.T) {
	ix := mustLoad(t, sampleFS())
	got := ix.search("common input VAT apportioned by the revenue ratio", topK)
	if len(got) < 2 || got[0].Citation.StartLine >= got[1].Citation.StartLine {
		t.Fatalf("want both halves of the split section in file order, got %+v", got)
	}
}

func TestAskIsDeterministicAndSafeForConcurrentUse(t *testing.T) {
	questions := []string{
		"what is the cold chain temperature range", "เรียกคืนยาต้องทำอย่างไร", "how is common input VAT apportioned",
		"dose of insulin", "how do I bake a cake", "temperature logs",
	}
	ix, again := mustLoad(t, sampleFS()), mustLoad(t, sampleFS())
	want := make([]Answer, len(questions))
	for i, q := range questions {
		want[i] = ix.Ask(q)
		if got := again.Ask(q); !reflect.DeepEqual(got, want[i]) {
			t.Errorf("a second index answers %q differently", q)
		}
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				for i, q := range questions {
					if got := ix.Ask(q); !reflect.DeepEqual(got, want[i]) {
						t.Errorf("concurrent Ask(%q) changed its answer", q)
					}
				}
			}
		}()
	}
	wg.Wait()
}

func TestRankBM25(t *testing.T) {
	texts := []string{
		"Annual leave policy: employees get 10 days of leave per year.",
		"การเบิกค่ารักษาพยาบาล ต้องแนบใบเสร็จภายใน 30 วัน",
		"Overtime pay is 1.5 times the hourly rate.",
	}
	if got := RankBM25("how many days of annual leave", texts, 3); len(got) == 0 || got[0] != 0 {
		t.Fatalf("leave question ranked %v, want 0 first", got)
	}
	if got := RankBM25("เบิกค่ารักษาพยาบาลอย่างไร", texts, 3); len(got) == 0 || got[0] != 1 {
		t.Fatalf("Thai question ranked %v, want 1 first", got)
	}
	if got := RankBM25("parking permit", texts, 3); len(got) != 0 {
		t.Fatalf("unrelated question ranked %v, want none", got)
	}
	if RankBM25("leave", nil, 3) != nil {
		t.Fatal("empty corpus must rank nothing")
	}
}
