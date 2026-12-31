package main

// Knowledge assistant (item 72) support for the memory fixture store: the same
// audience, published-only and own-history rules as the kb_* row security in
// db/migrations/20261231010000_kb_assistant.sql, plus the Thai demo KB
// and the two QA users seeded only in the -memory-fixture (:3199) mode.

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
)

const (
	fixtureKBEmployeeID    = "11111111-1111-4111-8111-111111111172"
	fixtureKBEmployeeEmail = "employee@creamledger.local"
	fixtureKBHRID          = "11111111-1111-4111-8111-111111111173"
	fixtureKBHREmail       = "hr@creamledger.local"
	// The one restricted demo article is for this role; the HR user holds it.
	fixtureKBRestrictedRole = erpwire.Accountant
)

var fixtureKBTables = []string{"kb_articles", "kb_conversations", "kb_messages", "kb_message_feedback",
	"kb_article_versions", "kb_author_departments", "kb_ask_audit", "kb_audit_secrets"}

// Conversation history and feedback are visible only to the member who wrote them.
func fixtureOwnRowTable(table string) bool {
	return table == "kb_conversations" || table == "kb_messages" || table == "kb_message_feedback"
}

// addFixtureKBUsers adds a general employee and an HR user who may read the restricted article.
func addFixtureKBUsers(auth *memoryAuthStore, passHash string) {
	if passHash == "" {
		return
	}
	for _, u := range []struct {
		id, email string
		role      erpwire.Role
	}{{fixtureKBEmployeeID, fixtureKBEmployeeEmail, erpwire.Member}, {fixtureKBHRID, fixtureKBHREmail, fixtureKBRestrictedRole}} {
		auth.AddUser(nativeauth.UserRecord{ID: u.id, Email: u.email, EncryptedPass: passHash},
			// Base roles hold dashboard, assistant and documents access (rbac_roles.sql): the dashboard
			// carries the AI Home, voice input checks the assistant module, and documents opens OCR.
			fixtureMembership{UserID: u.id, OrgID: fixtureOrgID, OrgName: fixtureOrgName, Role: u.role, Permissions: []string{"assistant:access", "dashboard:access", "documents:access"}}, nil, nil)
	}
}

func (tx *memoryERPTx) actorRole() erpwire.Role {
	mem, _ := tx.store.auth.membership(tx.actorUserID)
	return mem.Role
}

func (tx *memoryERPTx) actorIsStaff() bool {
	role := tx.actorRole()
	return role == erpwire.Owner || role == erpwire.Admin
}

// kbAudienceAllows mirrors private.kb_audience_allows: staff read everything; anyone else reads an
// article meant for everyone, or one listing their role, department (fixtureKBSeats) or home branch.
func (tx *memoryERPTx) kbAudienceAllows(row erpwire.Row) bool {
	if tx.actorIsStaff() {
		return true
	}
	roles, depts, branches := parseStringSlice(row["audience_roles"]), parseStringSlice(row["audience_department_ids"]), parseStringSlice(row["audience_branch_codes"])
	if len(roles) == 0 && len(depts) == 0 && len(branches) == 0 {
		return true
	}
	return tx.kbInAudience(row)
}

// kbInAudience mirrors private.kb_in_audience: the audience lists alone, no owner/admin pass, no "everyone".
func (tx *memoryERPTx) kbInAudience(row erpwire.Row) bool {
	roles, depts, branches := parseStringSlice(row["audience_roles"]), parseStringSlice(row["audience_department_ids"]), parseStringSlice(row["audience_branch_codes"])
	seat, seated := fixtureKBSeats[tx.actorUserID]
	return slices.Contains(roles, string(tx.actorRole())) ||
		seated && (slices.Contains(depts, seat.department) || slices.Contains(branches, seat.branch))
}

// kbReads mirrors private.kb_reads: the audience at the article's confidentiality level.
func (tx *memoryERPTx) kbReads(row erpwire.Row) bool {
	if stringValue(row["confidentiality"]) == "confidential" {
		return tx.kbInAudience(row)
	}
	return tx.kbAudienceAllows(row)
}

// kbArticleReadable mirrors the kb_articles_read policy (fixture_kb_rbac.go).
func (tx *memoryERPTx) kbArticleReadable(row erpwire.Row) bool { return tx.kbArticleVisible(row) }

// noteReadable mirrors knowledge_note_document_scope and knowledge_notes_read.
func (tx *memoryERPTx) noteReadable(row erpwire.Row) bool {
	if stringValue(row["visibility"]) == "private" && stringValue(row["author_id"]) != tx.actorUserID {
		return false
	}
	id := stringValue(row["id"])
	if id == "" {
		return true
	}
	for _, acl := range tx.store.tables["knowledge_document_acls"] {
		if stringValue(acl["org_id"]) == tx.actorOrgID && stringValue(acl["source_kind"]) == "note" && stringValue(acl["source_id"]) == id {
			return tx.knowledgeACLAllowsLocked(acl)
		}
	}
	return true
}

func (tx *memoryERPTx) knowledgeACLAllowsLocked(acl erpwire.Row) bool {
	vis := strings.TrimSpace(stringValue(acl["visibility"]))
	if vis == "owner_private" {
		return stringValue(acl["owner_user_id"]) == tx.actorUserID
	}
	if vis == "org_public" || vis == "" {
		return true
	}
	mem, ok := tx.store.auth.membership(tx.actorUserID)
	if !ok || mem.OrgID != tx.actorOrgID {
		return false
	}
	if sites := parseStringSlice(acl["site_codes"]); len(sites) > 0 && mem.OperatingSite != "" && !slices.Contains(sites, mem.OperatingSite) {
		return false
	}
	if vis != "module_scoped" {
		return true
	}
	mods := parseStringSlice(acl["allowed_modules"])
	if len(mods) == 0 {
		return false
	}
	if mem.Role == erpwire.Owner || mem.Role == erpwire.Admin {
		return true
	}
	for _, mod := range mods {
		if slices.Contains(mem.Permissions, mod+":access") ||
			slices.Contains(mem.Permissions, mod+":create") ||
			slices.Contains(mem.Permissions, mod+":edit") {
			return true
		}
		if (mod == "hospital_finance" || mod == "finance") && mem.Role == erpwire.Accountant {
			return true
		}
	}
	return false
}

// fixtureRowVisible applies the per-row rules beyond the org scope.
func (tx *memoryERPTx) fixtureRowVisible(table string, row erpwire.Row) bool {
	switch {
	case fixtureOwnRowTable(table):
		return stringValue(row["user_id"]) == tx.actorUserID
	case table == "kb_articles":
		return tx.kbArticleReadable(row)
	case table == "notes":
		return tx.noteReadable(row)
	case table == "knowledge_chunks" && stringValue(row["source_kind"]) == kbSourceKind:
		_, _, ok := tx.kbArticleSource(stringValue(row["source_id"]))
		return ok
	}
	return true
}

// fixtureRowWritable refuses KB article writes by non-staff, like the kb_articles policies.
func (tx *memoryERPTx) fixtureRowWritable(table string) error {
	if table == "kb_articles" && !tx.actorIsStaff() {
		return erpwire.ErrForbidden
	}
	return nil
}

// kbArticleSource is the indexed text of a readable published article, or ok=false.
func (tx *memoryERPTx) kbArticleSource(id string) (title, body string, ok bool) {
	for _, r := range tx.store.tables["kb_articles"] {
		if stringValue(r["org_id"]) == tx.actorOrgID && stringValue(r["id"]) == id &&
			stringValue(r["status"]) == "published" && (tx.kbIndexer || tx.kbReads(r)) {
			title = stringValue(r["title"])
			parts := []string{title}
			if c := strings.TrimSpace(stringValue(r["category"])); c != "" {
				parts = append(parts, c)
			}
			return title, strings.Join(append(parts, stringValue(r["body"])), "\n\n"), true
		}
	}
	return "", "", false
}

func kbSourceKindsArg(args erpwire.Row) []string { return parseStringSlice(args["p_source_kinds"]) }

func kbKindWanted(kinds []string, kind string) bool {
	return len(kinds) == 0 || slices.Contains(kinds, kind)
}

// readKBSuggestions mirrors public.kb_suggestions: permitted published articles, most cited first.
func (tx *memoryERPTx) readKBSuggestions(args erpwire.Row) (json.RawMessage, error) {
	lim := int(int64Value(args["p_limit"]))
	if lim <= 0 || lim > 20 {
		lim = 6
	}
	tx.store.mu.RLock()
	defer tx.store.mu.RUnlock()
	// Distinct askers per article in the ask audit, like private.kb_article_citations.
	askers := map[string]map[string]bool{}
	for _, q := range tx.store.tables["kb_ask_audit"] {
		if stringValue(q["org_id"]) == tx.actorOrgID {
			for _, id := range parseStringSlice(q["cited_article_ids"]) {
				if askers[id] == nil {
					askers[id] = map[string]bool{}
				}
				askers[id][stringValue(q["user_id"])] = true
			}
		}
	}
	type suggestion struct {
		Question  string `json:"question"`
		ArticleID string `json:"article_id"`
		count     int
		updated   string
	}
	var out []suggestion
	for _, a := range tx.store.tables["kb_articles"] {
		if stringValue(a["org_id"]) != tx.actorOrgID || stringValue(a["status"]) != "published" || !tx.kbCan("kb:ask") || !tx.kbArticleVisible(a) {
			continue
		}
		q := strings.TrimSpace(stringValue(a["suggested_question"]))
		if q == "" {
			q = stringValue(a["title"])
		}
		id := stringValue(a["id"])
		count := 0
		if tx.kbReads(a) {
			count = len(askers[id])
		}
		out = append(out, suggestion{Question: q, ArticleID: id, count: count, updated: stringValue(a["updated_at"])})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].count != out[j].count {
			return out[i].count > out[j].count
		}
		if out[i].updated != out[j].updated {
			return out[i].updated > out[j].updated
		}
		return out[i].ArticleID < out[j].ArticleID
	})
	if len(out) > lim {
		out = out[:lim]
	}
	if out == nil {
		out = []suggestion{}
	}
	return json.Marshal(out)
}

// kbArticleChangeDropsChunks mirrors the knowledge_chunks_stale trigger columns.
func kbArticleChangeDropsChunks(values erpwire.Row) bool {
	for _, k := range []string{"title", "body", "category", "status"} {
		if _, ok := values[k]; ok {
			return true
		}
	}
	return false
}

func fixtureKBArticle(n int, title, category, question, body string, tags ...string) erpwire.Row {
	return erpwire.Row{
		"id": fmt.Sprintf("7b000000-0000-4000-8000-%012d", n), "org_id": fixtureOrgID, "title": title, "category": category,
		"tags": tags, "suggested_question": question, "body": body, "status": "published",
		"audience_roles": []string{}, "audience_department_ids": []string{}, "audience_branch_codes": []string{},
		"created_at": "2026-12-01T09:00:00Z", "updated_at": fmt.Sprintf("2026-12-01T09:%02d:00Z", n),
	}
}

// fixtureKBArticles is the Thai demo knowledge base: 15 published articles (one
// restricted to fixtureKBRestrictedRole), one draft and one archived article.
func fixtureKBArticles() []erpwire.Row {
	rows := []erpwire.Row{
		fixtureKBArticle(1, "นโยบายการลาพักร้อน (ลาพักผ่อนประจำปี)", "ฝ่ายบุคคล", "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี",
			"พนักงานที่ทำงานครบ 1 ปี มีสิทธิ์ลาพักร้อนได้ปีละ 10 วันทำงาน และเพิ่มอีก 1 วันต่อปีสำหรับอายุงานทุก 2 ปี สูงสุดไม่เกิน 15 วันต่อปี "+
				"ต้องยื่นใบลาพักร้อนในระบบล่วงหน้าอย่างน้อย 3 วันทำงาน วันลาพักร้อนที่ไม่ได้ใช้สะสมไปปีถัดไปได้ไม่เกิน 5 วัน", "ลา", "วันหยุด"),
		fixtureKBArticle(2, "การลาป่วยและใบรับรองแพทย์", "ฝ่ายบุคคล", "ลาป่วยเกินกี่วันต้องใช้ใบรับรองแพทย์",
			"พนักงานลาป่วยได้ตามจริงโดยได้รับค่าจ้างไม่เกินปีละ 30 วันทำงาน หากลาป่วยติดต่อกันเกิน 2 วันทำงาน คือตั้งแต่ 3 วันขึ้นไป "+
				"ต้องแนบใบรับรองแพทย์จากแพทย์แผนปัจจุบันชั้นหนึ่งหรือสถานพยาบาลของทางราชการ แจ้งหัวหน้างานในวันแรกที่ลาป่วย", "ลา"),
		fixtureKBArticle(3, "รีเซ็ตรหัสผ่านเมื่อลืมรหัสผ่าน", "ไอที", "ลืมรหัสผ่านเข้าระบบต้องทำอย่างไร",
			"หากลืมรหัสผ่านเข้าระบบ ให้กด \"ลืมรหัสผ่าน\" ที่หน้าเข้าสู่ระบบ แล้วรีเซ็ตรหัสผ่านผ่านลิงก์ที่ส่งไปยังอีเมลบริษัท ลิงก์ใช้ได้ 30 นาที "+
				"รหัสผ่านใหม่ต้องยาวอย่างน้อย 12 ตัวอักษร หากรีเซ็ตเองไม่ได้ ให้แจ้งฝ่ายไอทีเพื่อยืนยันตัวตนและตั้งรหัสผ่านชั่วคราว", "password", "บัญชีผู้ใช้"),
		fixtureKBArticle(4, "อัตราค่าทำงานล่วงเวลา (ค่าโอที)", "ฝ่ายบุคคล", "ทำงานล่วงเวลาวันหยุดได้ค่าโอทีกี่เท่า",
			"ค่าทำงานล่วงเวลา (โอที) คิดจากอัตราค่าจ้างต่อชั่วโมง: ทำงานล่วงเวลาในวันทำงานปกติได้ 1.5 เท่า ทำงานในวันหยุดได้ 2 เท่า "+
				"และทำงานล่วงเวลาในวันหยุดได้ 3 เท่า ค่าโอทีจ่ายพร้อมเงินเดือนงวดถัดไป", "โอที", "OT"),
		fixtureKBArticle(5, "การขออนุมัติทำงานล่วงเวลา (โอที)", "ฝ่ายบุคคล", "ต้องขออนุมัติทำโอทีล่วงหน้ากับใคร",
			"การทำงานล่วงเวลาหรือทำโอทีทุกครั้งต้องขออนุมัติล่วงหน้าจากหัวหน้างานโดยตรงผ่านแบบฟอร์มขอทำโอทีในระบบ อย่างน้อย 1 วันทำงาน "+
				"กรณีเร่งด่วนให้หัวหน้างานอนุมัติย้อนหลังได้ภายใน 24 ชั่วโมง โอทีที่ไม่ได้รับอนุมัติจะไม่ได้รับค่าตอบแทน", "โอที", "OT"),
		fixtureKBArticle(6, "การเบิกค่าเดินทางไปประชุมนอกสถานที่", "การเงิน", "เบิกค่าเดินทางต้องใช้เอกสารอะไรบ้าง",
			"การเบิกค่าเดินทางไปประชุมหรือปฏิบัติงานนอกสถานที่ ต้องใช้เอกสาร: ใบขออนุมัติเดินทางที่หัวหน้าลงนาม ใบเสร็จรับเงินค่าพาหนะหรือค่าที่พัก "+
				"และบันทึกระยะทางกรณีใช้รถยนต์ส่วนตัว (เบิกกิโลเมตรละ 5 บาท) ส่งเบิกในระบบภายใน 30 วันหลังเดินทาง", "เบิก", "ค่าเดินทาง"),
		fixtureKBArticle(7, "การเชื่อมต่อ Wi-Fi และ VPN ของบริษัท", "ไอที", "เชื่อมต่อ Wi-Fi หรือ VPN ของบริษัทอย่างไร",
			"เชื่อมต่อ Wi-Fi ของบริษัทชื่อ CreamLedger-Staff ด้วยบัญชีผู้ใช้และรหัสผ่านเดียวกับอีเมลบริษัท เมื่อทำงานนอกบริษัทให้เชื่อมต่อ VPN "+
				"ด้วยแอป WireGuard ที่ฝ่ายไอทีติดตั้งให้ แล้วเปิดโปรไฟล์ CreamLedger-VPN หากเชื่อมต่อไม่ได้ให้แจ้งฝ่ายไอที", "เครือข่าย", "VPN"),
		fixtureKBArticle(8, "การแจ้งซ่อมคอมพิวเตอร์และอุปกรณ์ไอที", "ไอที", "คอมพิวเตอร์เสียต้องแจ้งซ่อมช่องทางไหน",
			"เมื่อคอมพิวเตอร์หรืออุปกรณ์ไอทีเสีย ให้แจ้งซ่อมผ่านช่องทางระบบแจ้งซ่อมไอทีในเมนูช่วยเหลือ หรือโทรภายใน 1111 "+
				"ระบุรหัสทรัพย์สินที่ติดบนเครื่องและอาการเสีย ฝ่ายไอทีจะติดต่อกลับภายใน 4 ชั่วโมงทำการ", "แจ้งซ่อม", "IT"),
		fixtureKBArticle(9, "เวลาทำงานและการมาสาย", "ฝ่ายบุคคล", "เวลาเข้างานปกติกี่โมง",
			"เวลาทำงานปกติวันจันทร์ถึงวันศุกร์ เวลาเข้างาน 08:30 น. (8 โมงครึ่ง) ถึง 17:30 น. พักกลางวัน 1 ชั่วโมง "+
				"มาสายได้ไม่เกิน 15 นาทีโดยไม่ถูกหักค่าจ้าง และไม่เกิน 3 ครั้งต่อเดือน มาสายเกินนั้นถือเป็นการผิดระเบียบ", "เข้างาน", "มาสาย"),
		fixtureKBArticle(10, "สวัสดิการค่ารักษาพยาบาลพนักงาน", "ฝ่ายบุคคล", "สวัสดิการค่ารักษาพยาบาลเบิกได้ปีละเท่าไร",
			"พนักงานประจำเบิกสวัสดิการค่ารักษาพยาบาลผู้ป่วยนอกได้ปีละไม่เกิน 20,000 บาท และผู้ป่วยในตามวงเงินประกันกลุ่มไม่เกิน 100,000 บาทต่อครั้ง "+
				"เบิกโดยแนบใบเสร็จตัวจริงในระบบภายใน 60 วันนับจากวันรักษา", "สวัสดิการ", "เบิก"),
		fixtureKBArticle(11, "การลากิจส่วนตัว", "ฝ่ายบุคคล", "ลากิจได้กี่วัน",
			"พนักงานลากิจส่วนตัวโดยได้รับค่าจ้างได้ปีละ 3 วันทำงาน ต้องยื่นใบลากิจล่วงหน้าอย่างน้อย 1 วัน ยกเว้นเหตุจำเป็นเร่งด่วน", "ลา"),
		fixtureKBArticle(12, "ประกันสังคมและการใช้สิทธิ์", "ฝ่ายบุคคล", "ประกันสังคมหักเดือนละเท่าไร",
			"บริษัทหักเงินสมทบประกันสังคม 5% ของเงินเดือนแต่ไม่เกิน 750 บาทต่อเดือน พนักงานใช้สิทธิ์รักษาที่โรงพยาบาลตามบัตรรับรองสิทธิ์ "+
				"เปลี่ยนโรงพยาบาลได้ปีละ 1 ครั้งในช่วงต้นปี", "ประกันสังคม"),
		fixtureKBArticle(13, "ระเบียบการแต่งกาย", "ฝ่ายบุคคล", "ต้องแต่งกายอย่างไรมาทำงาน",
			"วันจันทร์ถึงวันพฤหัสบดีแต่งกายสุภาพ เสื้อมีปก วันศุกร์แต่งกายลำลองได้ ห้ามสวมรองเท้าแตะในพื้นที่ให้บริการลูกค้า", "ระเบียบ"),
		fixtureKBArticle(14, "การจองห้องประชุม", "ธุรการ", "จองห้องประชุมอย่างไร",
			"จองห้องประชุมผ่านปฏิทินในระบบ เลือกห้อง Sathorn-A หรือ Sathorn-B ล่วงหน้าไม่เกิน 30 วัน ยกเลิกการจองหากไม่ใช้ห้องอย่างน้อย 1 ชั่วโมงก่อนเวลา", "ห้องประชุม"),
		fixtureKBArticle(15, "โครงสร้างเงินเดือนและกระบอกเงินเดือนผู้บริหาร", "ฝ่ายบุคคล (ลับ)", "โครงสร้างเงินเดือนผู้บริหารเป็นอย่างไร",
			"โครงสร้างเงินเดือนผู้บริหารแบ่งเป็น 3 ระดับ กระบอกเงินเดือน M1 อยู่ที่ 80,000-120,000 บาท M2 อยู่ที่ 120,000-180,000 บาท "+
				"และ M3 อยู่ที่ 180,000-250,000 บาท ปรับกระบอกเงินเดือนทบทวนทุกปีโดยคณะกรรมการค่าตอบแทน", "เงินเดือน", "ผู้บริหาร"),
		fixtureKBArticle(16, "ร่าง: นโยบายทำงานจากที่บ้าน", "ฝ่ายบุคคล", "",
			"ร่างนโยบาย: พนักงานทำงานจากที่บ้านได้สัปดาห์ละ 2 วันเมื่อหัวหน้าอนุมัติ", "ทำงานจากที่บ้าน"),
		fixtureKBArticle(17, "นโยบายลาพักร้อนฉบับเก่า (ยกเลิกแล้ว)", "ฝ่ายบุคคล", "",
			"ฉบับยกเลิก: พนักงานมีสิทธิ์ลาพักร้อนปีละ 6 วัน", "ลา"),
	}
	rows[14]["audience_roles"] = []string{string(fixtureKBRestrictedRole)}
	rows[15]["status"], rows[15]["suggested_question"] = "draft", nil
	rows[16]["status"], rows[16]["suggested_question"] = "archived", nil
	return rows
}

// Fixed-width fraction: the fixture compares and sorts these strings, and RFC3339Nano drops trailing zeros.
func fixtureNow() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z07:00") }

// kbIndexOrgs, kbIndexCandidates and kbIndexWrite are the server indexer's view of the fixture, like
// public.kb_index_pending_orgs, kb_index_pending and kb_index_article for kb_indexer on Postgres: every
// published article of the org, whatever its audience. A reader still gets only the chunks of articles
// it reads, because readKnowledgeSearch re-checks kbArticleSource as that reader.
func (s *memoryERPStore) kbIndexOrgs(context.Context) ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var orgs []string
	for _, r := range s.tables["kb_articles"] {
		if org := stringValue(r["org_id"]); stringValue(r["status"]) == "published" && !slices.Contains(orgs, org) {
			orgs = append(orgs, org)
		}
	}
	return orgs, nil
}

func (s *memoryERPStore) kbIndexCandidates(_ context.Context, org string, limit int) ([]ragIndexCandidate, error) {
	tx := &memoryERPTx{store: s, actorOrgID: org, kbIndexer: true}
	raw, err := tx.readKnowledgeIndexCandidates(erpwire.Row{"p_limit": limit, "p_source_kinds": []string{kbSourceKind}})
	if err != nil {
		return nil, err
	}
	var out []ragIndexCandidate
	return out, json.Unmarshal(raw, &out)
}

func (s *memoryERPStore) kbIndexWrite(ctx context.Context, org string, _ ragIndexCandidate, rows []erpwire.Row) error {
	tx := &memoryERPTx{store: s, actorOrgID: org, kbIndexer: true}
	_, err := tx.Insert(ctx, erpwire.Insert{Table: "knowledge_chunks", Rows: rows, IgnoreConflicts: true,
		ConflictColumns: []string{"org_id", "source_kind", "source_id", "ordinal"}})
	return err
}
