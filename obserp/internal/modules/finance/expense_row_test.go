package finance

import (
	"encoding/json"
	"errors"
	"math"
	"testing"

	"github.com/google/uuid"
)

// An amount above money.MaxSafeSatang (1e20 from a model, or MaxInt64 after a saturating
// float cast) must never reach expense_claims, from the AI confirmation or POST /finance/expenses.
func TestExpenseRowRejectsHugeReceiptTotals(t *testing.T) {
	key := uuid.NewString()
	if _, err := ExpenseClaimRow("AI-1", "ค่าเดินทาง", "2026-02-12", key, math.MaxInt64); err == nil {
		t.Fatal("ExpenseClaimRow accepted MaxInt64 satang")
	}
	for _, total := range []string{"100000000000000000000", "1e20", "9223372036854775807"} {
		req := createExpenseRequest{ClaimNo: "EXP-1", Category: "Travel", ReviewedReceipt: &reviewedReceipt{
			ScanID: key, SpentOn: "2026-02-12", TotalSatang: json.RawMessage(total),
		}}
		if _, err := expenseRow(req); err == nil {
			t.Fatalf("expenseRow accepted total_satang %s", total)
		}
	}
	if row, err := ExpenseClaimRow("AI-1", "ค่าเดินทาง", "2026-02-12", key, 35000); err != nil || row["net_satang"] != int64(35000) {
		t.Fatalf("valid claim: row=%v err=%v", row, err)
	}
}

// A claim form typed in by hand is refused before anything is saved, as a scan of one is; a receipt number is not.
func TestExpenseRowRefusesPatientData(t *testing.T) {
	row := func(no, category string) error {
		_, err := expenseRow(createExpenseRequest{ClaimNo: no, Category: category, SubtotalSatang: json.RawMessage("1250000")})
		return err
	}
	for _, c := range [][2]string{
		{"AN B-260001", "ค่ารักษา"}, {"(AN) B-260001", "other"}, {"HN 6612345", "other"},
		{"POL-1", "กรมธรรม์ 1 วันที่เข้ารักษา 1/2/69 การวินิจฉัย ปอดอักเสบ"},
	} {
		if err := row(c[0], c[1]); !errors.Is(err, errPatientData) {
			t.Errorf("claim_no %q category %q: %v", c[0], c[1], err)
		}
	}
	for _, c := range [][2]string{{"", "ค่ายา"}, {"0012345/69", "ค่าอาหาร"}, {"INV-2026001", "อุปกรณ์การแพทย์"}, {"AN-2024001", "ค่าเดินทาง"}} {
		if err := row(c[0], c[1]); err != nil {
			t.Errorf("claim_no %q category %q refused: %v", c[0], c[1], err)
		}
	}
}
