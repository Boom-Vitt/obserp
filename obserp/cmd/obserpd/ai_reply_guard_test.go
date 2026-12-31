package main

import (
	"strings"
	"testing"
)

func TestERPToolFiguresBackThaiReply(t *testing.T) {
	read := map[string]bool{}
	addJSONNumbers(read, []byte(`{"balances":[123,456,789],"total_baht":"12,345.50"}`))
	answer := "ยอด 12,345.50 บาท จำนวน 456 รายการ"
	note, stored := unbackedReply(answer, "ยอดเท่าไร", "", read, true, false, true, false)
	if note != "" || stored != answer {
		t.Fatalf("ERP result changed: %s %s", note, stored)
	}
	for _, success := range []bool{true, false} {
		note, _ = unbackedReply("มี 77 รายการ", "", "", nil, true, false, success, false)
		if strings.Contains(note, unbackedNoteTH) == success {
			t.Fatalf("wrong claim about data access: %s", note)
		}
	}
}
