package dynorm

// TemplateMeta describes a built-in starter Dynamic ORM extension template for
// hospital back-office or Odoo-parity enterprise workflows.
type TemplateMeta struct {
	ID          string `json:"id"`
	ModelKey    string `json:"model_key"`
	LabelEN     string `json:"label_en"`
	LabelTH     string `json:"label_th"`
	Module      string `json:"module"`
	SummaryEN   string `json:"summary_en"`
	SummaryTH   string `json:"summary_th"`
	FieldCount  int    `json:"field_count"`
}

type templateDef struct {
	meta   TemplateMeta
	model  ModelUpsert
	fields []FieldUpsert
	sample []RecordUpsert
}

func starterTemplates() []templateDef {
	z := true
	return []templateDef{
		{
			meta: TemplateMeta{
				ID:         "hospital_biomed_calibration",
				ModelKey:   "x_biomed_calibration",
				LabelEN:    "Hospital Biomed Calibration & PM",
				LabelTH:    "สอบเทียบเครื่องมือแพทย์ & แผน PM",
				Module:     "hospital",
				SummaryEN:  "Track ISO 13485 / HA calibration dates, certificates, VAT 7% fees (int64 satang), and quarantine state anchored to fixed_assets.",
				SummaryTH:  "ติดตามรอบสอบเทียบเครื่องมือแพทย์ เลขใบรับรอง ค่าบริการ + VAT 7% (สตางค์) และสถานะกักใช้งาน เชื่อม fixed_assets",
				FieldCount: 8,
			},
			model: ModelUpsert{
				ModelKey:      "x_biomed_calibration",
				LabelEN:       "Hospital Biomed Calibration & PM",
				LabelTH:       "สอบเทียบเครื่องมือแพทย์ & แผน PM",
				Module:        "hospital",
				ExtendsTarget: "fixed_assets",
				ZeroPHI:       &z,
				ReadCap:       "record:write",
				WriteCap:      "inventory:manage",
				States:        []string{"scheduled", "calibrated", "overdue", "quarantined"},
				Transitions: map[string][]string{
					"scheduled":   {"calibrated", "overdue", "quarantined"},
					"overdue":     {"calibrated", "quarantined"},
					"calibrated":  {"scheduled", "overdue"},
					"quarantined": {"scheduled", "calibrated"},
				},
			},
			fields: []FieldUpsert{
				{ModelKey: "x_biomed_calibration", FieldKey: "asset_code", LabelEN: "Asset Code", LabelTH: "รหัสครุภัณฑ์", FieldType: FieldText, Required: true, UniqueInOrg: true, SortOrder: 10},
				{ModelKey: "x_biomed_calibration", FieldKey: "department", LabelEN: "Department", LabelTH: "แผนก", FieldType: FieldSelection, Required: true, Options: []string{"ICU", "OR", "ER", "RADIOLOGY", "LAB", "WARD"}, SortOrder: 20},
				{ModelKey: "x_biomed_calibration", FieldKey: "vendor_ref", LabelEN: "Calibration Vendor", LabelTH: "ผู้ให้บริการสอบเทียบ", FieldType: FieldText, SortOrder: 30},
				{ModelKey: "x_biomed_calibration", FieldKey: "next_cal_date", LabelEN: "Next Calibration Date", LabelTH: "วันครบสอบเทียบถัดไป", FieldType: FieldDate, Required: true, SortOrder: 40},
				{ModelKey: "x_biomed_calibration", FieldKey: "cal_cost_satang", LabelEN: "Calibration Fee (Satang)", LabelTH: "ค่าสอบเทียบ (สตางค์)", FieldType: FieldSatang, SortOrder: 50},
				{ModelKey: "x_biomed_calibration", FieldKey: "vat_satang", LabelEN: "VAT 7% (Satang)", LabelTH: "ภาษีมูลค่าเพิ่ม 7% (สตางค์)", FieldType: FieldComputed, Formula: "bps(cal_cost_satang, 700)", SortOrder: 60},
				{ModelKey: "x_biomed_calibration", FieldKey: "total_satang", LabelEN: "Total Fee (Satang)", LabelTH: "รวมทั้งสิ้น (สตางค์)", FieldType: FieldComputed, Formula: "cal_cost_satang + vat_satang", SortOrder: 70},
				{ModelKey: "x_biomed_calibration", FieldKey: "cert_no", LabelEN: "Certificate No.", LabelTH: "เลขที่ใบรับรอง", FieldType: FieldText, SortOrder: 80},
			},
			sample: []RecordUpsert{
				{
					ModelKey:  "x_biomed_calibration",
					ID:        "CAL-ICU-001",
					TargetRef: "FA-VENT-01",
					State:     "scheduled",
					Data: map[string]any{
						"asset_code":      "FA-VENT-01",
						"department":      "ICU",
						"vendor_ref":      "MED-CAL-TH",
						"next_cal_date":   "2026-12-30",
						"cal_cost_satang": int64(1500000),
						"cert_no":         "ISO17025-26-081",
					},
				},
			},
		},
		{
			meta: TemplateMeta{
				ID:         "hospital_payer_claim_tracker",
				ModelKey:   "x_payer_claim_tracker",
				LabelEN:    "Hospital Multi-Payer Claim & Appeal",
				LabelTH:    "ติดตามเคลมสิทธิ์คู่สัญญา (GOP / NHSO / SSO)",
				Module:     "hospital",
				SummaryEN:  "Zero-PHI reconciliation tracker for insurer GOP, SSO, NHSO UCEP, and CSMBS claims with computed variance in satang.",
				SummaryTH:  "ติดตามสถานะตั้งเบิกและส่วนต่างคู่สัญญา (GOP, ประกันสังคม, สปสช., กรมบัญชีกลาง) แบบปลอดข้อมูลผู้ป่วย (Zero-PHI)",
				FieldCount: 7,
			},
			model: ModelUpsert{
				ModelKey:      "x_payer_claim_tracker",
				LabelEN:       "Hospital Multi-Payer Claim & Appeal",
				LabelTH:       "ติดตามเคลมสิทธิ์คู่สัญญา (GOP / NHSO / SSO)",
				Module:        "hospital",
				ExtendsTarget: "hospital_his_events",
				ZeroPHI:       &z,
				ReadCap:       "profit:view",
				WriteCap:      "payment:verify",
				States:        []string{"submitted", "pending_doc", "approved", "settled", "appealed"},
				Transitions: map[string][]string{
					"submitted":   {"pending_doc", "approved", "appealed"},
					"pending_doc": {"submitted", "approved", "appealed"},
					"approved":    {"settled", "appealed"},
					"appealed":    {"pending_doc", "approved"},
					"settled":     {},
				},
			},
			fields: []FieldUpsert{
				{ModelKey: "x_payer_claim_tracker", FieldKey: "encounter_ref", LabelEN: "Encounter Ref", LabelTH: "เลขที่ Visit/AN อ้างอิง", FieldType: FieldText, Required: true, SortOrder: 10},
				{ModelKey: "x_payer_claim_tracker", FieldKey: "payer_type", LabelEN: "Payer Category", LabelTH: "ประเภทสิทธิ์", FieldType: FieldSelection, Required: true, Options: []string{"INSURER_GOP", "SSO", "NHSO_UCEP", "CSMBS", "CORPORATE"}, SortOrder: 20},
				{ModelKey: "x_payer_claim_tracker", FieldKey: "claim_ref", LabelEN: "Claim Batch Ref", LabelTH: "เลขที่ใบเบิก", FieldType: FieldText, Required: true, UniqueInOrg: true, SortOrder: 30},
				{ModelKey: "x_payer_claim_tracker", FieldKey: "billed_satang", LabelEN: "Billed Amount (Satang)", LabelTH: "ยอดเรียกเก็บ (สตางค์)", FieldType: FieldSatang, Required: true, SortOrder: 40},
				{ModelKey: "x_payer_claim_tracker", FieldKey: "approved_satang", LabelEN: "Approved Amount (Satang)", LabelTH: "ยอดอนุมัติ (สตางค์)", FieldType: FieldSatang, SortOrder: 50},
				{ModelKey: "x_payer_claim_tracker", FieldKey: "variance_satang", LabelEN: "Disputed Variance (Satang)", LabelTH: "ส่วนต่างรอโต้แย้ง (สตางค์)", FieldType: FieldComputed, Formula: "billed_satang - approved_satang", SortOrder: 60},
				{ModelKey: "x_payer_claim_tracker", FieldKey: "due_date", LabelEN: "Settlement Due Date", LabelTH: "กำหนดรับชำระ", FieldType: FieldDate, SortOrder: 70},
			},
			sample: []RecordUpsert{
				{
					ModelKey:  "x_payer_claim_tracker",
					ID:        "CLM-DGH9-001",
					TargetRef: "AN6912-0001",
					State:     "submitted",
					Data: map[string]any{
						"encounter_ref":   "AN6912-0001",
						"payer_type":      "INSURER_GOP",
						"claim_ref":       "GOP-2026-8801",
						"billed_satang":   int64(800000),
						"approved_satang": int64(750000),
						"due_date":        "2026-12-31",
					},
				},
			},
		},
		{
			meta: TemplateMeta{
				ID:         "enterprise_capex_request",
				ModelKey:   "x_capex_request",
				LabelEN:    "Capital Expenditure Approval",
				LabelTH:    "คำขออนุมัติงบลงทุน (Capex Committee)",
				Module:     "accounting",
				SummaryEN:  "Multi-stage Capex approval workflow with automatic subtotal, 7% VAT, and PO conversion tracking.",
				SummaryTH:  "เวิร์กโฟลว์ขออนุมัติงบลงทุน (Capex) คำนวณยอดรวม + VAT 7% อัตโนมัติและเชื่อมใบสั่งซื้อ PO",
				FieldCount: 8,
			},
			model: ModelUpsert{
				ModelKey:      "x_capex_request",
				LabelEN:       "Capital Expenditure Approval",
				LabelTH:       "คำขออนุมัติงบลงทุน (Capex Committee)",
				Module:        "accounting",
				ExtendsTarget: "purchase_orders",
				ZeroPHI:       &z,
				ReadCap:       "profit:view",
				WriteCap:      "record:write",
				States:        []string{"draft", "dept_approved", "finance_review", "committee_approved", "po_issued", "rejected"},
				Transitions: map[string][]string{
					"draft":              {"dept_approved", "rejected"},
					"dept_approved":      {"finance_review", "rejected"},
					"finance_review":     {"committee_approved", "rejected"},
					"committee_approved": {"po_issued", "rejected"},
					"po_issued":          {},
					"rejected":           {"draft"},
				},
			},
			fields: []FieldUpsert{
				{ModelKey: "x_capex_request", FieldKey: "req_no", LabelEN: "Capex Request No.", LabelTH: "เลขที่คำขอ Capex", FieldType: FieldText, Required: true, UniqueInOrg: true, SortOrder: 10},
				{ModelKey: "x_capex_request", FieldKey: "cost_center", LabelEN: "Cost Center", LabelTH: "ศูนย์ต้นทุน", FieldType: FieldText, Required: true, SortOrder: 20},
				{ModelKey: "x_capex_request", FieldKey: "item_title", LabelEN: "Asset / Project Description", LabelTH: "รายการจัดหา", FieldType: FieldText, Required: true, SortOrder: 30},
				{ModelKey: "x_capex_request", FieldKey: "qty", LabelEN: "Quantity", LabelTH: "จำนวน", FieldType: FieldInteger, Required: true, SortOrder: 40},
				{ModelKey: "x_capex_request", FieldKey: "unit_cost_satang", LabelEN: "Unit Cost (Satang)", LabelTH: "ราคาต่อหน่วย (สตางค์)", FieldType: FieldSatang, Required: true, SortOrder: 50},
				{ModelKey: "x_capex_request", FieldKey: "subtotal_satang", LabelEN: "Subtotal (Satang)", LabelTH: "มูลค่าก่อน VAT (สตางค์)", FieldType: FieldComputed, Formula: "qty * unit_cost_satang", SortOrder: 60},
				{ModelKey: "x_capex_request", FieldKey: "vat_satang", LabelEN: "VAT 7% (Satang)", LabelTH: "VAT 7% (สตางค์)", FieldType: FieldComputed, Formula: "bps(subtotal_satang, 700)", SortOrder: 70},
				{ModelKey: "x_capex_request", FieldKey: "total_satang", LabelEN: "Grand Total (Satang)", LabelTH: "ยอดรวมสุทธิ (สตางค์)", FieldType: FieldComputed, Formula: "subtotal_satang + vat_satang", SortOrder: 80},
			},
			sample: []RecordUpsert{
				{
					ModelKey:  "x_capex_request",
					ID:        "CPX-2026-001",
					TargetRef: "PO-2026-0041",
					State:     "finance_review",
					Data: map[string]any{
						"req_no":           "CPX-2026-001",
						"cost_center":      "OPERATIONS",
						"item_title":       "Warehouse Workstation Refresh",
						"qty":              int64(2),
						"unit_cost_satang": int64(12000000),
					},
				},
			},
		},
		{
			meta: TemplateMeta{
				ID:         "enterprise_digital_document",
				ModelKey:   "x_digital_document",
				LabelEN:    "Digital Document Database",
				LabelTH:    "ฐานข้อมูลเอกสารดิจิทัล",
				Module:     "ops",
				SummaryEN:  "General-purpose searchable digital database for scanned documents, full extracted text, and structured metadata.",
				SummaryTH:  "คลังเอกสารดิจิทัลแบบค้นหาได้สำหรับเอกสารสแกน เก็บข้อความเต็มและข้อมูลโครงสร้างของทุกธุรกิจ",
				FieldCount: 10,
			},
			model: ModelUpsert{
				ModelKey: "x_digital_document",
				LabelEN:  "Digital Document Database",
				LabelTH:  "ฐานข้อมูลเอกสารดิจิทัล",
				Module:   "ops",
				ZeroPHI:  &z,
				ReadCap:  "record:write",
				WriteCap: "record:write",
				States:   []string{"draft", "verified", "archived"},
				Transitions: map[string][]string{
					"draft":    {"verified", "archived"},
					"verified": {"archived", "draft"},
					"archived": {"draft"},
				},
			},
			fields: []FieldUpsert{
				{ModelKey: "x_digital_document", FieldKey: "title", LabelEN: "Document Title", LabelTH: "ชื่อเอกสาร", FieldType: FieldText, Required: true, SortOrder: 10},
				{ModelKey: "x_digital_document", FieldKey: "document_type", LabelEN: "Document Type", LabelTH: "ประเภทเอกสาร", FieldType: FieldSelection, Required: true, Options: []string{"accounting", "payment_slip", "contract", "receipt", "invoice", "general", "other"}, SortOrder: 20},
				{ModelKey: "x_digital_document", FieldKey: "document_date", LabelEN: "Document Date", LabelTH: "วันที่เอกสาร", FieldType: FieldDate, SortOrder: 30},
				{ModelKey: "x_digital_document", FieldKey: "reference_no", LabelEN: "Reference No.", LabelTH: "เลขที่เอกสาร / อ้างอิง", FieldType: FieldText, SortOrder: 40},
				{ModelKey: "x_digital_document", FieldKey: "counterparty", LabelEN: "Counterparty / Issuer", LabelTH: "คู่ค้า / หน่วยงานผู้ออกเอกสาร", FieldType: FieldText, SortOrder: 50},
				{ModelKey: "x_digital_document", FieldKey: "full_text", LabelEN: "Full Extracted Text", LabelTH: "ข้อความเต็มที่ถอดได้", FieldType: FieldText, Required: true, SortOrder: 60},
				{ModelKey: "x_digital_document", FieldKey: "extracted_fields_json", LabelEN: "Extracted Fields (JSON)", LabelTH: "ข้อมูลโครงสร้างที่สกัดได้ (JSON)", FieldType: FieldText, SortOrder: 70},
				{ModelKey: "x_digital_document", FieldKey: "source_ocr_id", LabelEN: "Source Scan ID", LabelTH: "รหัสอ้างอิงการสแกน", FieldType: FieldText, SortOrder: 80},
				{ModelKey: "x_digital_document", FieldKey: "tags", LabelEN: "Tags", LabelTH: "แท็กค้นหา", FieldType: FieldText, SortOrder: 90},
				{ModelKey: "x_digital_document", FieldKey: "confidence", LabelEN: "Confidence (bps)", LabelTH: "ความมั่นใจ (bps)", FieldType: FieldBPS, SortOrder: 100},
			},
			sample: []RecordUpsert{
				{
					ModelKey: "x_digital_document",
					ID:       "DOC-2026-001",
					State:    "verified",
					Data: map[string]any{
						"title":                 "Service Agreement — Office Supplies",
						"document_type":         "contract",
						"document_date":         "2026-12-01",
						"reference_no":          "CTR-2026-001",
						"counterparty":          "Siam Office Co., Ltd.",
						"full_text":             "Annual office supply service agreement covering paper, toner, and stationery deliveries.",
						"extracted_fields_json": `{"documentNumber":"CTR-2026-001","vendor":"Siam Office Co., Ltd."}`,
						"source_ocr_id":         "sample-scan-001",
						"tags":                  "contract, operations",
						"confidence":            int64(9800),
					},
				},
			},
		},
	}
}

// Templates returns public metadata for all built-in starter Dynamic ORM templates.
func Templates() []TemplateMeta {
	defs := starterTemplates()
	out := make([]TemplateMeta, 0, len(defs))
	for _, d := range defs {
		out = append(out, d.meta)
	}
	return out
}

func findTemplate(id string) (templateDef, bool) {
	for _, d := range starterTemplates() {
		if d.meta.ID == id {
			return d, true
		}
	}
	return templateDef{}, false
}
