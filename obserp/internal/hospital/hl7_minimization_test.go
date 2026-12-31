package hospital

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestHospitalHL7MinimizationOnReplay(t *testing.T) {
	segments := strings.Split(demoHL7(tDemoAsOf), "\r")
	segments[2] = "PID|1||FAKE-HN||FAKE-FAMILY^FAKE-GIVEN||||||FAKE-ADDRESS"
	segments[4] += "||||FAKE-DX^FAKE-DIAGNOSIS" // FT1-19
	msg := strings.Join(segments, "\r")
	batch, err := ParseDFTP03(msg)
	if err != nil {
		t.Fatal(err)
	}
	// PGStore serializes the batch before posting. Exercise its replay path offline.
	payload, err := json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(payload, []byte(`"encounter_ref":"AN-DEMO-0077"`)) {
		t.Fatal("posted payload lost the billing encounter reference")
	}
	posted, err := NewLedger().Ingest(batch)
	if err != nil {
		t.Fatal(err)
	}
	event := hisEvent{kind: eventPosted, entryRef: posted.EntryRef, payload: payload}
	book, err := event.replay(NewBook())
	if err != nil {
		t.Fatal(err)
	}
	// Changing only nonbilling descriptors must not change the financial fingerprint.
	changed, err := ParseDFTP03(strings.ReplaceAll(msg, "FAKE-", "FAKE-UPDATED-"))
	if err != nil {
		t.Fatal(err)
	}
	retry, err := book.Ledger.Ingest(changed)
	if err != nil || retry.Status != StatusDuplicate || retry.EntryRef != posted.EntryRef {
		t.Fatalf("descriptor-only retry: status %q, error %v", retry.Status, err)
	}
	overview, err := book.Overview(tDemoAsOf)
	if err != nil {
		t.Fatal(err)
	}
	tie := overview.Consolidated.TieOut
	if tie.MessagesPosted != 1 || tie.DuplicatesIgnored != 1 || tie.HISNetSatang != 1_556_000 || !tie.Tied {
		t.Fatal("replayed overview did not account for exactly one posting and one retry")
	}
	for name, value := range map[string]any{
		"event": json.RawMessage(payload), "posting": posted, "retry": retry, "overview": overview,
	} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte("FAKE-")) {
			t.Errorf("%s contains a nonbilling descriptor", name)
		}
	}
}

func TestHospitalHL7MinimizationOnRefusal(t *testing.T) {
	msg := demoHL7(tDemoAsOf)
	_, err := ParseDFTP03(strings.Replace(msg, "12500.00", "FAKE-RAW-AMOUNT", 1))
	if err == nil || err.Error() != "FT1[1]-11: "+ErrHL7Field.Error() {
		t.Error("expected only a field location and the fixed malformed-field error")
	}
	batch, err := ParseDFTP03(strings.Replace(msg, "INSURER_GOP", "FAKE-RAW-PAYER", 1))
	if err != nil {
		t.Fatal(err)
	}
	_, err = NewLedger().Ingest(batch)
	if err == nil || err.Error() != "charge 1: "+ErrPayerSplit.Error() {
		t.Error("expected only a line number and the fixed invalid-payer error")
	}
}
