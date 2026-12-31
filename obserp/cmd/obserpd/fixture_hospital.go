package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// The offline phone demo opens on the trading seed. OBSERP_MOBILE_FIXTURE_PACK=hospital asks for the hospital group
// the desktop demo installs (scripts/seed/hospital-demo and scripts/seed/demo-all). The kernel cannot run those Node
// loaders, so the offline fixture carries the pack's organisation layer (a verbatim copy of org.json, checked against
// the source by TestMobileFixtureHospitalPackByName) and a small invented sample of the lists the phone shows.
const (
	fixturePackHospital = "hospital"
	fixturePackTrading  = "trading"
)

//go:embed fixture_hospital_org.json
var hospitalPackOrgJSON []byte

type hospitalPackOrg struct {
	Group struct {
		Name string `json:"name"`
		Slug string `json:"slug"`
	} `json:"group"`
	Branches []struct {
		Code    string `json:"code"`
		Name    string `json:"name"`
		Address string `json:"address"`
	} `json:"branches"`
	Departments []struct {
		Code      string     `json:"code"`
		NameTH    string     `json:"name_th"`
		Positions [][]string `json:"positions"`
	} `json:"departments"`
	Staff []struct {
		Name          string   `json:"name"`
		Dept          *string  `json:"dept"`
		Position      string   `json:"position"`
		PositionTitle []string `json:"position_title"`
		Branch        string   `json:"branch"`
	} `json:"staff"`
}

// mobileFixturePack picks the seeded fixture: the trading seed unless the hospital pack is asked for by name.
func mobileFixturePack(env string) string {
	if strings.EqualFold(strings.TrimSpace(env), fixturePackHospital) {
		return fixturePackHospital
	}
	return fixturePackTrading
}

var hospitalCompanies = [][2]string{
	{"บริษัท โรงงานสาธิตอุตสาหกรรม จำกัด (สมมติ)", "hr@factory.example"},
	{"บริษัท ประกันสุขภาพตัวอย่าง จำกัด (สมมติ)", "claims@insure.example"},
	{"โรงเรียนนานาชาติสาธิตวิทยา (สมมติ)", "office@school.example"},
	{"บริษัท โลจิสติกส์ทดลอง จำกัด (สมมติ)", "admin@logistics.example"},
	{"นิคมอุตสาหกรรมสมมติ (ข้อมูลสาธิต)", "welfare@estate.example"},
	{"บริษัท รีสอร์ตผู้สูงวัยตัวอย่าง จำกัด (สมมติ)", "care@resort.example"},
}

// applyHospitalPack swaps the trading rows for the hospital group's, before persisted tables load.
func (s *memoryERPStore) applyHospitalPack(now time.Time) error {
	var pack hospitalPackOrg
	if err := json.Unmarshal(hospitalPackOrgJSON, &pack); err != nil {
		return fmt.Errorf("hospital pack org.json: %w", err)
	}
	row := func(kv ...any) erpwire.Row {
		r := erpwire.Row{"org_id": fixtureOrgID}
		for i := 0; i < len(kv); i += 2 {
			r[kv[i].(string)] = kv[i+1]
		}
		return r
	}
	day := func(offset int) string { return now.AddDate(0, 0, offset).Format(time.DateOnly) }
	t := s.tables
	t["organizations"] = []erpwire.Row{{"id": fixtureOrgID, "name": pack.Group.Name, "slug": pack.Group.Slug}}

	t["org_sites"], t["org_branches"] = []erpwire.Row{}, []erpwire.Row{}
	siteCodes := []string{}
	for _, b := range pack.Branches {
		var parent any
		if b.Code != pack.Branches[0].Code {
			parent = pack.Branches[0].Code
		}
		t["org_sites"] = append(t["org_sites"], row("site_code", b.Code, "name", b.Name, "parent_site_code", parent))
		t["org_branches"] = append(t["org_branches"], row("branch_code", b.Code, "name", b.Name, "address", b.Address, "active", true))
		siteCodes = append(siteCodes, b.Code)
	}

	deptName, headcount, head := map[string]string{}, map[string]int{}, map[string]string{}
	for _, d := range pack.Departments {
		deptName[d.Code] = d.NameTH
	}
	t["employees"] = []erpwire.Row{}
	firstSeat := map[string]string{} // the seed's department head: whoever holds the department's first position
	for _, d := range pack.Departments {
		if len(d.Positions) > 0 {
			firstSeat[d.Code] = d.Positions[0][0]
		}
	}
	for i, p := range pack.Staff {
		title, dept := p.Position, ""
		if len(p.PositionTitle) == 2 {
			title = p.PositionTitle[1]
		}
		if p.Dept != nil {
			dept = deptName[*p.Dept]
			headcount[*p.Dept]++
			if head[*p.Dept] == "" && p.Position == firstSeat[*p.Dept] {
				head[*p.Dept] = p.Name
			}
		}
		t["employees"] = append(t["employees"], row("id", fmt.Sprintf("em%d", i+1), "employee_code", fmt.Sprintf("EMP-%04d", i+1),
			"full_name", p.Name, "department", dept, "title", title, "home_branch", p.Branch,
			"hire_date", "2022-01-03", "termination_date", nil, "contract_ended", false))
	}
	t["org_units"] = []erpwire.Row{}
	for i, d := range pack.Departments {
		t["org_units"] = append(t["org_units"], row("id", fmt.Sprintf("ou%d", i+1), "name", d.NameTH, "parent_id", "", "manager_name", head[d.Code], "headcount", headcount[d.Code]))
	}
	t["payroll_runs"] = []erpwire.Row{row("id", "py1", "period", now.Format("2006-01"), "home_branch", siteCodes[0], "headcount", len(pack.Staff),
		"gross_satang", int64(214000000), "wht_satang", int64(6420000), "net_satang", int64(207580000), "status", "ready")}

	// Sales: the invented corporate customers, deals and quotes of the demo-all sales part.
	t["clients"], t["quotes"] = []erpwire.Row{}, []erpwire.Row{}
	for i, c := range hospitalCompanies {
		t["clients"] = append(t["clients"], row("id", fmt.Sprintf("c0000000-0000-0000-0000-%012d", i+1), "name", c[0], "email", c[1],
			"phone", fmt.Sprintf("02-555-%04d", 100+i), "period", "this_month", "lifetime_satang", int64(48500000-i*6000000)))
	}
	t["deals"] = []erpwire.Row{}
	for i, d := range []struct {
		title, stage string
		baht         int64
	}{
		{"ตรวจสุขภาพพนักงานโรงงานประจำปี", "proposal", 480000}, {"สัญญาคู่สัญญาประกันสุขภาพกลุ่ม", "negotiation", 1250000},
		{"วัคซีนไข้หวัดใหญ่โรงเรียนนานาชาติ", "contacted", 96000}, {"แพ็กเกจดูแลผู้สูงอายุระยะยาว", "won", 780000},
	} {
		t["deals"] = append(t["deals"], row("id", fmt.Sprintf("d%d", i+1), "title", d.title, "stage", d.stage, "value_satang", d.baht*100, "owner_name", "ฝ่ายการตลาด"))
	}
	for i, q := range []struct {
		company int
		baht    int64
		status  string
	}{{0, 480000, "sent"}, {1, 1250000, "draft"}, {2, 96000, "accepted"}} {
		sub := q.baht * 100
		t["quotes"] = append(t["quotes"], row("id", fmt.Sprintf("qt%d", i+1), "quote_no", fmt.Sprintf("QT-2026-%04d", 88+i), "client_name", hospitalCompanies[q.company][0],
			"status", q.status, "branch_code", siteCodes[1+i%3], "subtotal_satang", sub, "vat_satang", sub*7/100, "total_satang", sub+sub*7/100))
	}
	t["telesale_calls"] = []erpwire.Row{row("id", "ts1", "lead_name", hospitalCompanies[3][0], "outcome", "demo_booked", "duration_sec", 312)}

	// Receivables spread over all four branches; the doc number carries its branch like the real series.
	for i, inv := range t["invoices"] {
		site := siteCodes[i%len(siteCodes)]
		inv["client_name"] = hospitalCompanies[i%len(hospitalCompanies)][0]
		inv["branch_code"], inv["operating_site_code"] = site, site
		inv["doc_no"] = fmt.Sprintf("INV-%s-2026-%06d", site, i+1)
	}

	// Expenses and stock: claims by staff of the branches, and the hospital's central stores with pharmacy and supply lines.
	t["expenses"] = []erpwire.Row{}
	for i, e := range []struct {
		category, status string
		baht             int64
	}{
		{"inventory", "paid", 1284}, {"other", "approved", 420}, {"contractor", "submitted", 2150},
		{"inventory", "draft", 865}, {"infra", "paid", 3480}, {"other", "approved", 1860},
	} {
		sub := e.baht * 100
		vat := sub * 7 / 107
		t["expenses"] = append(t["expenses"], row("id", fmt.Sprintf("ex%d", i+1), "claim_no", fmt.Sprintf("EXP-%s-2026-%06d", siteCodes[1+i%3], i+1),
			"branch_code", siteCodes[1+i%3], "category", e.category, "status", e.status, "subtotal_satang", sub-vat, "vat_satang", vat, "wht_satang", int64(0), "net_satang", sub))
	}
	t["warehouses"] = []erpwire.Row{}
	for i, w := range [][3]string{{"CENTRAL", "คลังกลาง", "74"}, {"MEDSUP", "คลังเวชภัณฑ์มิใช่ยา", "61"}, {"PHARM", "คลังเภสัชกรรมกลาง", "82"}} {
		pct := 0
		_, _ = fmt.Sscan(w[2], &pct)
		t["warehouses"] = append(t["warehouses"], row("id", fmt.Sprintf("wh%d", i+1), "code", w[0], "name", w[1], "city", "กรุงเทพฯ", "capacity_pct", pct, "home_branch", siteCodes[0]))
	}
	t["inventory_items"], t["products"] = []erpwire.Row{}, []erpwire.Row{}
	for i, p := range []struct {
		sku, name, unit, wh string
		qty                 int
		baht                int64
	}{
		{"MED-001", "พาราเซตามอล 500 มก. (เม็ด)", "กล่อง", "PHARM", 1200, 85}, {"MED-002", "ไอบูโพรเฟน 400 มก. (เม็ด)", "กล่อง", "PHARM", 640, 140},
		{"MED-003", "น้ำเกลือ NSS 0.9% 1000 มล.", "ขวด", "PHARM", 900, 38}, {"SUP-001", "ถุงมือยางไนไตรล์ (กล่อง 100 ชิ้น)", "กล่อง", "MEDSUP", 310, 220},
		{"SUP-002", "หน้ากากอนามัย 3 ชั้น (กล่อง 50 ชิ้น)", "กล่อง", "MEDSUP", 520, 60}, {"SUP-003", "เข็มฉีดยาปลอดเชื้อ 23G", "กล่อง", "MEDSUP", 180, 150},
		{"GEN-001", "แอลกอฮอล์ 70% 450 มล.", "ขวด", "CENTRAL", 410, 45}, {"GEN-002", "ผ้าก๊อซปลอดเชื้อ 4x4 นิ้ว", "แพ็ก", "CENTRAL", 260, 95},
	} {
		t["inventory_items"] = append(t["inventory_items"], row("id", fmt.Sprintf("iv%d", i+1), "sku", p.sku, "name", p.name, "qty_on_hand", p.qty, "warehouse_code", p.wh, "branch_code", siteCodes[0]))
		t["products"] = append(t["products"], row("id", fmt.Sprintf("pr%d", i+1), "sku", p.sku, "name", p.name, "unit_price_satang", p.baht*100, "unit", p.unit, "home_branch", siteCodes[0]))
	}
	t["vendors"] = []erpwire.Row{row("id", "v1", "name", "บริษัท เวชภัณฑ์สาธิต จำกัด (สมมติ)", "tax_id_masked", "****1234", "payment_terms_days", 30, "home_branch", siteCodes[0], "total_satang", int64(18200000))}
	t["purchases"] = []erpwire.Row{row("id", "pu1", "po_no", "PO-2026-0031", "branch_code", siteCodes[0], "vendor_name", "บริษัท เวชภัณฑ์สาธิต จำกัด (สมมติ)", "status", "received",
		"subtotal_satang", int64(2400000), "vat_satang", int64(168000), "wht_satang", int64(0), "total_satang", int64(2568000), "net_satang", int64(2568000))}
	t["requisitions"] = []erpwire.Row{row("id", "rq1", "req_no", "REQ-2026-051", "department", deptName["PHA"], "status", "pending", "requested_by", "พยาบาลเวร")}

	// Collaboration and clinic rows named for the group instead of the trading shops.
	t["chat_messages"] = []erpwire.Row{
		row("id", "m1", "channel", "finance-close", "author_name", "คุณปรีดา", "body", "ตรวจสอบใบหัก ณ ที่จ่ายไตรมาส 4 แล้ว", "created_at", day(-1)+"T02:10:00Z"),
		row("id", "m2", "channel", "branch-1", "author_name", "คุณกมล", "body", "คลังเภสัชสาขา 1 นับสต็อกเสร็จแล้ว", "created_at", day(-1)+"T02:35:00Z"),
	}
	t["notes"] = []erpwire.Row{
		row("id", "n1", "title", "ปิดบัญชีประจำเดือน", "tags", "ตรวจใบหัก ณ ที่จ่ายและภาษีซื้อ 7% ของทุกสาขาก่อนปิดบัญชี", "updated_at", day(-1)),
		row("id", "n2", "title", "ขั้นตอนนับสต็อกยา", "tags", "นับสต็อกยาและเวชภัณฑ์ที่คลังเภสัชกลางทุกสิ้นเดือน", "updated_at", day(-2)),
	}
	t["knowledge_note_links"] = []erpwire.Row{row("id", "knl1", "source_note_id", "n1", "target_kind", "note", "target_id", "n2", "target_ref", "n2", "display_label", "ขั้นตอนนับสต็อกยา")}
	t["pos_orders"] = []erpwire.Row{row("id", "po1", "receipt_no", "POS-OTC-0081", "total_satang", int64(142500), "payment_method", "PromptPay", "status", "settled")}
	t["appointments"] = []erpwire.Row{row("id", "ap1", "client_name", "ผู้ป่วยสมมติ 001", "scheduled_at", day(1)+"T14:00:00+07:00", "branch_name", pack.Branches[1].Name, "status", "confirmed")}
	t["clinic_encounters"] = []erpwire.Row{row("id", "cl1", "patient_name", "ผู้ป่วยสมมติ 001", "visit_date", day(-1), "status", "completed", "soap_note", "S/O/A/P documented in chart")}
	t["meetings"] = []erpwire.Row{row("id", "mt1", "title", "ประชุมสต็อกและงบประมาณรายสัปดาห์", "starts_at", day(0)+"T10:00:00+07:00", "room", "อาคารสาธิต 1", "attendees_count", 6)}
	t["agent_conversations"] = []erpwire.Row{row("id", "ac1", "user_id", fixtureUserID, "title", "ภาพรวมลูกหนี้และสต็อกเวชภัณฑ์", "revision", int64(2), "updated_at", now.UTC().Format(time.RFC3339),
		"messages", []map[string]any{
			{"role": "user", "content": "ช่วยสรุปภาพรวมลูกหนี้ค้างรับและสต็อกเวชภัณฑ์ของกลุ่มโรงพยาบาล"},
			{"role": "assistant", "content": "ลูกหนี้ค้างรับกระจายอยู่ทั้ง 4 สาขา และสต็อกเวชภัณฑ์ที่คลังกลางยังอยู่ในระดับปกติครับ"},
		})}

	// The owner and the picker see every branch of the pack, and the session reports the group's name.
	s.auth.mu.Lock()
	defer s.auth.mu.Unlock()
	for id, mem := range s.auth.memberships {
		if mem.OrgID != fixtureOrgID {
			continue
		}
		mem.OrgName = pack.Group.Name
		for g := range mem.RoleGrants {
			if slices.Contains(mem.RoleGrants[g].SiteCodes, siteCodes[0]) {
				mem.RoleGrants[g].SiteCodes = append(slices.Clone(mem.RoleGrants[g].SiteCodes), slices.DeleteFunc(slices.Clone(siteCodes), func(c string) bool {
					return slices.Contains(mem.RoleGrants[g].SiteCodes, c)
				})...)
			}
		}
		s.auth.memberships[id] = mem
	}
	return nil
}
