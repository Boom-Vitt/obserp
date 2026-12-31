package main

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/money"
)

// financeSnapshotBahtKeys names the Baht field each assistant_finance_snapshot satang field becomes.
var financeSnapshotBahtKeys = map[string]string{
	"cash_balance_satang":   "cash_baht",
	"unpaid_satang":         "receivable_baht",
	"pending_claims_satang": "payable_baht",
	"invoiced_total_satang": "invoiced_baht",
	"pipeline_satang":       "pipeline_baht",
}

// financeLabelsTH names the finance figures the way the home page does, so a Thai answer needs no English glosses.
var financeLabelsTH = map[string]string{
	"cash_baht":            "เงินสดคงเหลือ",
	"invoiced_baht":        "รายได้ (ออกใบแจ้งหนี้แล้ว)",
	"receivable_baht":      "ลูกหนี้ค้างรับ",
	"payable_baht":         "เจ้าหนี้ค้างจ่าย",
	"pipeline_baht":        "ดีลขายที่กำลังเจรจา",
	"open_quotes_baht":     "ใบเสนอราคาที่ยังเปิดอยู่",
	"mrr_baht":             "รายได้ประจำจากสัญญาสมาชิก (เทียบต่อเดือน)",
	"monthly_burn_baht":    "ค่าใช้จ่ายต่อเดือน",
	"costs_total_baht":     "ค่าใช้จ่ายรวม",
	"verified_paid_baht":   "รับชำระแล้ว",
	"unpaid_invoices_baht": "ใบแจ้งหนี้ค้างชำระ",
}

// financeSnapshotForModel decodes assistant_finance_snapshot and renames its headline satang fields to Baht.
// The SQL returns satang as text ("85000000"), which rpcutil.SatangFromRow does not read, so before this
// the model only saw raw satang and divided by 100 itself (85,000 in one answer, 850,000 in the next).
func financeSnapshotForModel(raw json.RawMessage) map[string]any {
	var snap map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&snap) != nil || snap == nil {
		return nil
	}
	for from, to := range financeSnapshotBahtKeys {
		if s, ok := satangValue(snap[from]); ok {
			snap[to] = money.FormatBaht(s)
			delete(snap, from)
		}
	}
	return snap
}

// modelMoneyView rewrites a payload for the model so each amount appears once, as a grouped Baht string
// ("850,000.00"): *_satang integers become *_baht and plain *_baht strings get thousands separators.
// With both forms side by side, small local models quote the wrong one or shift the decimal point.
func modelMoneyView(v any) any {
	raw, err := json.Marshal(v)
	if err != nil {
		return v
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out any
	if dec.Decode(&out) != nil {
		return v
	}
	return rewriteModelMoney(out)
}

func rewriteModelMoney(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			if base, ok := strings.CutSuffix(k, "_satang"); ok {
				if s, ok := satangValue(val); ok {
					if _, has := t[base+"_baht"]; !has {
						out[base+"_baht"] = money.GroupBaht(money.FormatBaht(s))
					}
					continue
				}
			}
			if str, ok := val.(string); ok && strings.HasSuffix(k, "_baht") {
				out[k] = money.GroupBaht(str)
				continue
			}
			out[k] = rewriteModelMoney(val)
		}
		return out
	case []any:
		for i := range t {
			t[i] = rewriteModelMoney(t[i])
		}
		return t
	}
	return v
}

// satangValue reads an integer satang amount, including the text form Postgres RPCs return.
func satangValue(v any) (money.Satang, bool) {
	if s, ok := v.(string); ok {
		n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		return money.Satang(n), err == nil
	}
	return rpcutil.SatangFromRow(erpwire.Row{"v": v}, "v")
}

// erpCodeLabelsTH mirrors ui/src/lib/labels.ts VALUE so AI tool rows carry the Thai labels pages show
// instead of leaking raw English codes such as draft or submitted.
var erpCodeLabelsTH = map[string]string{
	"draft": "ร่าง", "pending": "รอดำเนินการ", "pending_approval": "รออนุมัติ", "submitted": "ส่งแล้ว",
	"in_review": "รอตรวจ", "review": "รอตรวจ", "approved": "อนุมัติแล้ว", "rejected": "ไม่อนุมัติ",
	"cancelled": "ยกเลิก", "canceled": "ยกเลิก", "sent": "ส่งแล้ว", "accepted": "ตอบรับแล้ว",
	"converted": "แปลงเป็นเอกสารแล้ว", "received": "รับของแล้ว", "posted": "ลงบัญชีแล้ว", "paid": "ชำระแล้ว",
	"unpaid": "ยังไม่ชำระ", "partially_paid": "ชำระบางส่วน", "overdue": "เกินกำหนด", "settled": "ชำระครบแล้ว",
	"billed": "ออกบิลแล้ว", "final_locked": "ปิดงวดแล้ว", "open": "เปิดอยู่", "closed": "ปิดแล้ว",
	"done": "เสร็จแล้ว", "completed": "เสร็จแล้ว", "in_progress": "กำลังดำเนินการ", "queued": "อยู่ในคิว",
	"ready": "พร้อมแล้ว", "waiting": "รอ", "scheduled": "นัดแล้ว", "booked": "จองแล้ว", "confirmed": "ยืนยันแล้ว",
	"admitted": "รับเข้ารักษา", "delivered": "ส่งมอบแล้ว", "registered": "ลงทะเบียนแล้ว",
	"verified": "ตรวจสอบแล้ว", "resolved": "แก้ไขแล้ว", "active": "ใช้งานอยู่", "inactive": "ไม่ใช้งาน",
	"suspended": "ระงับ", "expired": "หมดอายุ", "archived": "เก็บถาวร", "published": "เผยแพร่แล้ว",
	"failed": "ไม่สำเร็จ", "error": "ผิดพลาด", "all": "ทั้งหมด",
	"lead": "ผู้มุ่งหวัง", "contacted": "ติดต่อแล้ว", "discovery": "สำรวจความต้องการ", "qualified": "คัดกรองแล้ว",
	"proposal": "เสนอราคา", "negotiation": "ต่อรอง", "won": "ปิดการขายได้", "lost": "ไม่ได้งาน",
	"answered": "รับสาย", "no_answer": "ไม่รับสาย", "busy": "สายไม่ว่าง", "wrong_number": "เบอร์ผิด",
	"callback": "นัดโทรกลับ", "interested": "สนใจ", "not_interested": "ไม่สนใจ", "sale": "ปิดการขาย",
	"dnc": "ห้ามโทร", "demo_booked": "นัดสาธิตแล้ว",
	"cash": "เงินสด", "promptpay": "พร้อมเพย์", "card": "บัตร", "transfer": "โอนเงิน",
}

func erpCodeLabelTH(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if th, ok := erpCodeLabelsTH[strings.ToLower(trimmed)]; ok {
		return th
	}
	return raw
}

func localizeToolRowCodes(row map[string]any) map[string]any {
	for _, key := range []string{"status", "stage", "outcome", "payment_method"} {
		if s, ok := row[key].(string); ok {
			row[key] = erpCodeLabelTH(s)
		}
	}
	return row
}
