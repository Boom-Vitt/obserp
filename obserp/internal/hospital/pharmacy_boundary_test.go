package hospital

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestHospitalDrugBillingAndDispenseAreIndependent(t *testing.T) {
	b := NewBook()
	b.stock = newTestStock(t, Lot{LotNo: "QA-L01", Location: "OPD", DrugCode: rxDrugA, Expiry: "2027-06-30", QtyBase: 30})
	checkStock := func(qty int64, records int) {
		t.Helper()
		lots := b.stock.Lots()
		if len(lots) != 1 || lots[0].QtyBase != qty || len(b.workflowRecords()) != records {
			t.Fatalf("want %d units and %d records, got lots=%+v records=%+v", qty, records, lots, b.workflowRecords())
		}
	}

	// A matching drug code identifies a billed item, not a prescription or an issue.
	line := tCharge("BILL-01", "QA-VN01", "OPD", RevMedical, PayerAmount{PayerSelfPay, 12_750})
	line.TMTCode = rxDrugA
	bill := tBatch("HIS-01", line)
	if got, err := b.Ledger.Ingest(bill); err != nil || got.Status != StatusPosted || got.PostedSatang != 12_750 {
		t.Fatalf("billing: %+v, %v", got, err)
	}
	checkStock(30, 0)

	now, err := time.Parse(time.DateOnly, bill.BusinessDate)
	if err != nil {
		t.Fatal(err)
	}
	dispense := func(qty int) (WorkflowRecord, error) {
		payload := fmt.Sprintf(`{"ref":"ISSUE-01","drug_code":%q,"qty_base":%d}`, rxDrugA, qty)
		return b.RecordWorkflow(WorkflowDispense, []byte(payload), now)
	}
	if _, err := dispense(31); !errors.Is(err, ErrInsufficientStock) {
		t.Fatalf("overdraw: %v", err)
	}
	checkStock(30, 0)
	got, err := dispense(6)
	if err != nil || got.Status != "dispensed" || len(got.Picks) != 1 || got.Picks[0].LotNo != "QA-L01" || got.Picks[0].QtyBase != 6 {
		t.Fatalf("corrected issue: %+v, %v", got, err)
	}
	checkStock(24, 1)
	if _, err := dispense(6); !errors.Is(err, ErrWorkflowConflict) {
		t.Fatalf("duplicate issue: %v", err)
	}
	checkStock(24, 1)

	if got, err := b.Ledger.Ingest(bill); err != nil || got.Status != StatusDuplicate || got.TieOut.HISNetSatang != 12_750 {
		t.Fatalf("billing replay: %+v, %v", got, err)
	}
	checkStock(24, 1)
	void := tBatch("HIS-02", Charge{TxnRef: "VOID-01", Type: ChargeTypeVoid, ReversesTxnRef: line.TxnRef, EncounterRef: line.EncounterRef})
	if got, err := b.Ledger.Ingest(void); err != nil || got.PostedSatang != -12_750 || !got.TieOut.Tied || got.TieOut.HISNetSatang != 0 {
		t.Fatalf("billing void: %+v, %v", got, err)
	}
	checkStock(24, 1)
}
