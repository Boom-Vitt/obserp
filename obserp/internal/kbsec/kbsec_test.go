package kbsec

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func TestCheckLocalModelURL(t *testing.T) {
	for _, ok := range []string{
		"http://127.0.0.1:8000", "http://localhost:8080/v1", "https://[::1]:8081", "127.0.0.1:8081", "http://127.0.0.2:9000", InProcessOrigin,
	} {
		if err := CheckLocalModelURL(ok); err != nil {
			t.Errorf("CheckLocalModelURL(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{
		"", "https://api.openai.com/v1", "http://192.168.1.10:8000", "http://10.0.0.5:8080", "http://0.0.0.0:8000",
		"http://localhost.evil.example:8000", "http://127.0.0.1.nip.io:8080", "http://user:pw@127.0.0.1:8000",
		"ftp://127.0.0.1", "http://100.64.0.1:8000", "http://[::ffff:8.8.8.8]:80", "http://models:8000",
		"in-process:evil.example", "in-process://10.0.0.5",
	} {
		if err := CheckLocalModelURL(bad); err == nil {
			t.Errorf("CheckLocalModelURL(%q) = nil, want refusal", bad)
		}
	}
}

func TestRedact(t *testing.T) {
	cases := []struct{ in, want string }{
		{"บัตรประชาชน 1-1037-02071-81-1 หาย", "บัตรประชาชน " + Redacted + " หาย"},
		{"เลข1103702071811ครับ", "เลข" + Redacted + "ครับ"},
		{"เลข ๑๑๐๓๗๐๒๐๗๑๘๑๑", "เลข " + Redacted},
		{"โทร 081-234-5678 หรือ 02 123 4567", "โทร " + Redacted + " หรือ " + Redacted},
		{"call +66 81 234 5678", "call +" + Redacted},
		{"ผู้ป่วย HN 12-34567 แพ้ยา", "ผู้ป่วย " + Redacted + " แพ้ยา"},
		{"hn:6512345 and AN650001234", Redacted + " and " + Redacted},
		{"เลขผู้ป่วย 778899 ย้ายตึก", Redacted + " ย้ายตึก"},
		// Ordinary numbers stay readable.
		{"ลาพักร้อนได้ 10 วัน ตั้งแต่ 2026-12-04 ค่าเดินทาง 1,500.00 บาท", "ลาพักร้อนได้ 10 วัน ตั้งแต่ 2026-12-04 ค่าเดินทาง 1,500.00 บาท"},
		{"ต่อ 1234 ห้อง 501", "ต่อ 1234 ห้อง 501"},
	}
	for _, c := range cases {
		if got := Redact(c.in); got != c.want {
			t.Errorf("Redact(%q) = %q, want %q", c.in, got, c.want)
		}
		if again := Redact(Redact(c.in)); again != c.want {
			t.Errorf("Redact is not idempotent for %q: %q", c.in, again)
		}
	}
}

type fakeTx struct {
	erpwire.WriteTx
	name string
	args erpwire.Row
}

func (f *fakeTx) Command(_ context.Context, name string, args erpwire.Row) (json.RawMessage, error) {
	f.name, f.args = name, args
	return json.RawMessage(`null`), nil
}

func TestRecordAskRedactsBeforeWriting(t *testing.T) {
	tx := &fakeTx{}
	ids := []string{"5b0f6f39-3c55-4c55-9a3c-1d2e3f405060"}
	err := RecordAsk(context.Background(), tx, Ask{
		Question:   "ผู้ป่วย HN 12-34567 โทร 0812345678 เบิกค่ารักษาได้ไหม",
		Answer:     "ติดต่อ 1103702071811",
		ArticleIDs: ids,
		Refused:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if tx.name != "kb_record_ask_audit" {
		t.Fatalf("rpc = %q", tx.name)
	}
	q, _ := tx.args["p_question"].(string)
	a, _ := tx.args["p_answer"].(string)
	for _, secret := range []string{"34567", "0812345678", "1103702071811"} {
		if strings.Contains(q+a, secret) {
			t.Fatalf("audit args leak %q: %v", secret, tx.args)
		}
	}
	if tx.args["p_refused"] != true || len(tx.args["p_article_ids"].([]string)) != 1 {
		t.Fatalf("args = %v", tx.args)
	}
}

func TestRecordAskRejectsBadArticleIDs(t *testing.T) {
	if err := RecordAsk(context.Background(), &fakeTx{}, Ask{Question: "x", ArticleIDs: []string{"not-a-uuid"}}); err == nil {
		t.Fatal("want error for non-uuid article id")
	}
}
