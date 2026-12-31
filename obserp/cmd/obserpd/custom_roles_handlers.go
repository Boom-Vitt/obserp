package main

import (
	"context"
	"encoding/json"
	"log"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
)

const roleTable = "org_custom_roles"
const assignmentTable = "org_user_custom_roles"

var roleFields = strings.Fields("slug name_th name_en category base_preset allowed_tabs allowed_tools assigned_bot_ids erp_read_only")
var roleColumns = slices.Concat([]string{"id", "org_id"}, roleFields, []string{"created_by", "created_at", "updated_at"})
var roleSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,47}$`)
var roleTabs = []erpwire.Row{
	{"key": "erp", "label_th": "ระบบ ERP", "label_en": "ERP"},
	{"key": "finance", "label_th": "การเงิน", "label_en": "Finance"},
	{"key": "dashboard", "label_th": "แดชบอร์ด", "label_en": "Dashboard"},
	{"key": "data-factory", "label_th": "โรงงานข้อมูล", "label_en": "Data Factory"},
	{"key": "acl", "label_th": "สิทธิ์การเข้าถึง", "label_en": "Access control"},
	{"key": "reminders", "label_th": "การแจ้งเตือน", "label_en": "Reminders"},
	{"key": "settings", "label_th": "การตั้งค่า", "label_en": "Settings"},
}

// Only executable tool keys belong in the presets. Receipt OCR has no chat tool.
var rolePresets = []erpwire.Row{
	{"slug": "normal_user_bot_only", "name_th": "พนักงานทั่วไป (เฉพาะบอท)", "name_en": "Normal User (Bot Only)", "category": "bot_only", "base_preset": "member", "allowed_tabs": []string{}, "allowed_tools": []string{"search_knowledge_rag"}, "assigned_bot_ids": []string{}, "erp_read_only": true},
	{"slug": "accountant_erp", "name_th": "บัญชีและการเงิน", "name_en": "Accountant / Finance", "category": "erp_specialist", "base_preset": "accountant", "allowed_tabs": []string{"erp", "finance", "settings"}, "allowed_tools": []string{"search_knowledge_rag", "list_invoices", "list_expenses", "get_finance_overview"}, "assigned_bot_ids": []string{}, "erp_read_only": false},
	{"slug": "executive_board", "name_th": "ผู้บริหาร / คณะกรรมการ", "name_en": "CEO / Board Executive", "category": "executive", "base_preset": "grp_exec", "allowed_tabs": []string{"dashboard", "erp", "settings"}, "allowed_tools": []string{"search_knowledge_rag", "list_invoices", "observe_sales_team", "get_finance_overview", "get_erp_suite_overview"}, "assigned_bot_ids": []string{}, "erp_read_only": true},
	{"slug": "it_ai_admin", "name_th": "ฝ่ายปฏิบัติการ IT", "name_en": "IT Operations", "category": "it_admin", "base_preset": "technology_ops", "allowed_tabs": []string{"data-factory", "acl", "dashboard", "settings"}, "allowed_tools": []string{"search_knowledge_rag"}, "assigned_bot_ids": []string{}, "erp_read_only": true},
}

var roleToolLabels = map[string][2]string{
	"get_finance_overview":       {"อ่านสรุปการเงินและเงินสด", "Finance Overview"},
	"list_invoices":              {"ตรวจรายการใบแจ้งหนี้", "Invoices Check"},
	"list_expenses":              {"ตรวจค่าใช้จ่ายรออนุมัติ", "Expense Claims"},
	"observe_sales_team":         {"ดูผลงานทีมขายและไปป์ไลน์", "Sales Team Pipeline"},
	"observe_crm_inbox":          {"ดูคิวแชทลูกค้าและ CRM", "CRM Customer Queue"},
	"list_team_activity":         {"ดูรายชื่อพนักงาน · POS · นัดหมาย", "Team Activity"},
	"list_inventory_products":    {"ตรวจคลังสินค้าและสินค้า", "Inventory & Products"},
	"list_purchase_orders":       {"ตรวจรายการใบสั่งซื้อ", "Purchase Orders"},
	"list_purchase_requisitions": {"ตรวจรายการใบขอซื้อ", "Purchase Requisitions"},
	"list_vendors":               {"ดูรายชื่อผู้ขาย", "Vendors"},
	"list_leave_requests":        {"ตรวจรายการการลา", "Leave Requests"},
	"search_knowledge_rag":       {"ค้นหาฐานความรู้บริษัท", "Knowledge Search"},
	"search_data_factory":        {"ค้นหาบันทึก Data Factory", "Data Factory Search"},
	"recall_memory":              {"เรียกดูความจำระยะยาว", "Recall Memory"},
	"save_memory":                {"บันทึกลงความจำระยะยาว", "Save Memory"},
	"forget_memory":              {"ลบความจำระยะยาว", "Forget Memory"},
	"think":                      {"วางแผนขั้นตอนก่อนตอบ", "Planning"},
	"get_hospital_overview":      {"อ่านภาพรวมงานหลังบ้านโรงพยาบาล", "Hospital Overview"},
	"search_hospital_sop":        {"ค้นหาระเบียบปฏิบัติโรงพยาบาล (SOP)", "Hospital SOP Search"},
	"check_gworkspace_dlp":       {"ตรวจข้อมูลอ่อนไหวก่อนส่งออก", "Workspace DLP Check"},
	"get_erp_suite_overview":     {"อ่านภาพรวมระบบ ERP", "ERP Suite Overview"},
	"get_dynamic_orm_overview":   {"ดูโมเดลข้อมูลที่สร้างเอง", "Custom Models Overview"},
	"propose_erp_action":         {"เสนอรายการรอยืนยันก่อนบันทึก", "Propose ERP Action"},
	"propose_reminder":           {"ตั้งการแจ้งเตือน", "Set a Reminder"},
}

func (rt *daemonRuntime) roleToolsCatalog() []erpwire.Row {
	tools := make([]erpwire.Row, 0, len(executiveAgentToolSpecs))
	for _, key := range slices.Sorted(maps.Keys(executiveAgentToolSpecs)) {
		if hospitalAgentTools[key] && !rt.hospitalOn() {
			continue
		}
		labels := roleToolLabels[key]
		group, _, _ := strings.Cut(agentToolAccess[key][0], ":")
		tools = append(tools, erpwire.Row{"key": key, "label_th": labels[0], "label_en": labels[1], "group": group})
	}
	return tools
}

func validRoleIDs(ids []string) bool {
	for i, id := range ids {
		parsed, err := uuid.Parse(id)
		if err != nil || parsed.String() != id || slices.Contains(ids[:i], id) {
			return false
		}
	}
	return true
}

func validateRole(ctx context.Context, tx erpwire.WriteTx, a erpwire.Actor, row erpwire.Row) error {
	if !roleSlug.MatchString(stringValue(row["slug"])) ||
		!slices.Contains([]string{"bot_only", "erp_specialist", "executive", "it_admin"}, stringValue(row["category"])) ||
		!slices.Contains([]string{"member", "accountant", "grp_exec", "site_exec", "warehouse", "sales", "hr", "technology_ops"}, stringValue(row["base_preset"])) {
		return erpwire.ErrBadArguments
	}
	for _, key := range []string{"name_th", "name_en"} {
		name, ok := row[key].(string)
		name = strings.TrimSpace(name)
		if !ok || name == "" || utf8.RuneCountInString(name) > 64 {
			return erpwire.ErrBadArguments
		}
		row[key] = name
	}
	if _, reason := screenBotFieldsCombined(stringValue(row["name_th"]), stringValue(row["name_en"]), ""); reason != "" {
		return erpwire.ErrBadArguments
	}
	if _, ok := row["erp_read_only"].(bool); !ok {
		return erpwire.ErrBadArguments
	}
	for _, key := range []string{"allowed_tabs", "allowed_tools", "assigned_bot_ids"} {
		raw, ok := row[key].([]any)
		values := parseStringSlice(raw)
		if !ok || len(raw) != len(values) {
			return erpwire.ErrBadArguments
		}
		switch key {
		case "allowed_tabs":
			for _, v := range values {
				if !slices.ContainsFunc(roleTabs, func(tab erpwire.Row) bool { return tab["key"] == v }) {
					return erpwire.ErrBadArguments
				}
			}
		case "allowed_tools":
			clean, ok := validateBotTools(values)
			if !ok || !slices.Equal(clean, values) {
				return erpwire.ErrBadArguments
			}
		case "assigned_bot_ids":
			if len(values) > 200 || !validRoleIDs(values) {
				return erpwire.ErrBadArguments
			}
			if len(values) > 0 {
				sel, err := tx.Select(ctx, erpwire.Select{Table: "ai_bots", Columns: []string{"id", "visibility"}, Where: append(orgWhere(a), erpwire.Predicate{Column: "id", Op: erpwire.In, Value: values}), Limit: len(values)})
				if err != nil {
					return err
				}
				if len(sel.Rows) != len(values) || slices.ContainsFunc(sel.Rows, func(b erpwire.Row) bool { return b["visibility"] == "private" }) {
					return erpwire.ErrBadArguments
				}
			}
		}
	}
	return nil
}

func (rt *daemonRuntime) workspaceCustomRoles(ctx context.Context, w http.ResponseWriter, r *http.Request, a erpwire.Actor, path string) {
	owner := a.Role() == erpwire.Owner
	id := strings.TrimPrefix(path, "custom-roles/")
	if path == "custom-roles" || id == "" {
		if !rpcutil.RequireMethod(w, r, "GET", "POST") {
			return
		}
		if r.Method == "GET" {
			items := []erpwire.Row{}
			err := rt.erpStore.Read(ctx, a, func(tx erpwire.ReadTx) error {
				for {
					sel, err := tx.Select(ctx, erpwire.Select{Table: roleTable, Columns: roleColumns, Where: orgWhere(a), Order: []erpwire.Order{{Column: "slug"}}, Limit: 500, Offset: len(items)})
					if err != nil {
						return err
					}
					items = append(items, sel.Rows...)
					if !sel.HasMore {
						return nil
					}
				}
			})
			if err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			rpcutil.WriteJSON(w, 200, erpwire.Row{"items": items, "presets": rolePresets, "available_tabs": roleTabs, "available_tools": rt.roleToolsCatalog(), "is_owner": owner, "can_manage_all": owner, "can_manage_bot_only": owner})
			return
		}
		id = uuid.NewString()
	} else if uuid.Validate(id) != nil {
		rpcutil.WriteError(w, erpwire.ErrNotFound)
		return
	} else if !rpcutil.RequireMethod(w, r, "PATCH", "DELETE") {
		return
	}
	if !owner {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	patch := erpwire.Row{}
	if r.Method != "DELETE" {
		if rpcutil.DecodeJSON(r, 32768, &patch) != nil || len(patch) == 0 {
			rpcutil.WriteError(w, erpwire.ErrBadArguments)
			return
		}
		for k, v := range patch {
			if !slices.Contains(roleFields, k) || v == nil {
				rpcutil.WriteError(w, erpwire.ErrBadArguments)
				return
			}
		}
	}
	var result erpwire.Row
	err := rt.erpStore.Write(ctx, a, func(tx erpwire.WriteTx) error {
		where := append(orgWhere(a), erpwire.Predicate{Column: "id", Op: erpwire.Equal, Value: id})
		row := erpwire.Row{"id": id, "org_id": a.OrgID(), "created_by": a.UserID(), "slug": "role-" + id, "base_preset": "member", "allowed_tabs": []any{}, "allowed_tools": []any{}, "assigned_bot_ids": []any{}, "erp_read_only": false}
		if r.Method != "POST" {
			sel, err := tx.Select(ctx, erpwire.Select{Table: roleTable, Columns: roleColumns, Where: where, Limit: 1})
			if err != nil {
				return err
			}
			if len(sel.Rows) == 0 {
				return erpwire.ErrNotFound
			}
			row = sel.Rows[0]
		}
		if r.Method == "DELETE" {
			rows, err := tx.Delete(ctx, roleTable, where, []string{"id"})
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				return erpwire.ErrForbidden
			}
			return nil
		}
		maps.Copy(row, patch)
		if err := validateRole(ctx, tx, a, row); err != nil {
			return err
		}
		var rows []erpwire.Row
		var err error
		if r.Method == "POST" {
			rows, err = tx.Insert(ctx, erpwire.Insert{Table: roleTable, Rows: []erpwire.Row{row}, Returning: roleColumns})
		} else {
			for k := range patch {
				patch[k] = row[k]
			}
			rows, err = tx.Update(ctx, roleTable, patch, where, roleColumns)
		}
		if err != nil {
			return err
		}
		if len(rows) != 1 {
			return erpwire.ErrForbidden
		}
		result = rows[0]
		return nil
	})
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if r.Method == "DELETE" {
		rpcutil.WriteJSON(w, 200, erpwire.Row{"ok": true})
		return
	}
	status := 200
	if r.Method == "POST" {
		status = 201
	}
	rpcutil.WriteJSON(w, status, erpwire.Row{"role": result})
}

type roleReader interface {
	Select(context.Context, erpwire.Select) (erpwire.Selection, error)
}

func customRoleRows(ctx context.Context, tx roleReader, a erpwire.Actor, ids []string) ([]erpwire.Row, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	sel, err := tx.Select(ctx, erpwire.Select{Table: roleTable, Columns: roleColumns, Where: append(orgWhere(a), erpwire.Predicate{Column: "id", Op: erpwire.In, Value: ids}), Limit: len(ids)})
	if err != nil {
		return nil, err
	}
	if len(sel.Rows) != len(ids) {
		return nil, erpwire.ErrForbidden
	}
	return sel.Rows, nil
}

func assignedRoleIDs(ctx context.Context, tx roleReader, a erpwire.Actor, user string) ([]string, error) {
	sel, err := tx.Select(ctx, erpwire.Select{Table: assignmentTable, Columns: []string{"custom_role_id"}, Where: append(orgWhere(a), erpwire.Predicate{Column: "user_id", Op: erpwire.Equal, Value: user}), Order: []erpwire.Order{{Column: "created_at"}, {Column: "custom_role_id"}}, Limit: 10000})
	if err != nil {
		return nil, err
	}
	if sel.HasMore {
		return nil, erpwire.ErrForbidden
	}
	ids := make([]string, 0, len(sel.Rows))
	for _, row := range sel.Rows {
		ids = append(ids, stringValue(row["custom_role_id"]))
	}
	return ids, nil
}

type customAccess struct {
	roles       []erpwire.Row
	tabs, tools []string
	botOnly     bool
}

// Match private.governance_role: owner and admin require a base membership.
func hasRoleGovernance(a erpwire.Actor) bool {
	return a.Role() == erpwire.Owner || a.Role() == erpwire.Admin || governanceRole(a) == "technology_ops"
}

func (access customAccess) permits(a erpwire.Actor, name string) bool {
	return a.Role() == erpwire.Owner || len(access.roles) == 0 || slices.Contains(access.tools, name)
}

func (rt *daemonRuntime) customAccess(ctx context.Context, a erpwire.Actor) (customAccess, error) {
	var result customAccess
	if rt.erpStore == nil {
		return result, nil
	}
	// Fixture assignments live in memERP even when the content reader is unavailable.
	store := rt.erpStore
	if rt.memERP != nil {
		store = rt.memERP
	}
	err := store.Read(ctx, a, func(tx erpwire.ReadTx) error {
		ids, err := assignedRoleIDs(ctx, tx, a, a.UserID())
		if err != nil || len(ids) == 0 {
			return err
		}
		roles, err := customRoleRows(ctx, tx, a, ids)
		if err != nil {
			return err
		}
		byID := map[string]erpwire.Row{}
		for _, row := range roles {
			byID[stringValue(row["id"])] = row
		}
		result.tabs = []string{}
		result.tools = []string{}
		for _, id := range ids {
			row := byID[id]
			result.roles = append(result.roles, erpwire.Row{"id": id, "slug": row["slug"], "name_th": row["name_th"], "name_en": row["name_en"], "category": row["category"]})
			for _, key := range parseJSONStringSlice(row["allowed_tabs"]) {
				if !slices.Contains(result.tabs, key) {
					result.tabs = append(result.tabs, key)
				}
			}
			for _, key := range parseJSONStringSlice(row["allowed_tools"]) {
				if !slices.Contains(result.tools, key) {
					result.tools = append(result.tools, key)
				}
			}
		}
		result.botOnly = len(result.tabs) == 0 && !hasRoleGovernance(a)
		return nil
	})
	return result, err
}

func (rt *daemonRuntime) addCustomSession(ctx context.Context, a erpwire.Actor, payload map[string]any) error {
	payload["has_published_documents"] = false
	if a.AuthorizeModule("dms", "access", rt.now()) == nil {
		items, err := rt.approvedDocuments(ctx, nil, a, true)
		if err != nil {
			log.Printf("session: publication lookup unavailable (%T)", err)
		} else {
			payload["has_published_documents"] = len(items) > 0
		}
	}
	access, err := rt.customAccess(ctx, a)
	if err != nil || len(access.roles) == 0 {
		return err
	}
	payload["custom_roles"] = access.roles
	payload["custom_role_label"] = access.roles[0]["name_th"]
	if a.Role() != erpwire.Owner {
		payload["effective_tabs"] = access.tabs
	}
	payload["effective_tools"] = slices.DeleteFunc(access.tools, func(key string) bool { return !rt.agentToolAllowed(ctx, a, key) })
	payload["bot_only_mode"] = access.botOnly
	return nil
}

func (rt *daemonRuntime) checkCustomAssignment(ctx context.Context, a erpwire.Actor, ids []string) error {
	if len(ids) > 200 || !validRoleIDs(ids) {
		return erpwire.ErrBadArguments
	}
	if a.Role() != erpwire.Owner {
		return erpwire.ErrForbidden
	}
	return rt.erpStore.Read(ctx, a, func(tx erpwire.ReadTx) error { _, err := customRoleRows(ctx, tx, a, ids); return err })
}
func (rt *daemonRuntime) replaceCustomRoles(ctx context.Context, a erpwire.Actor, dir accountDirectory, user string, ids []string) error {
	if ids == nil {
		return erpwire.ErrBadArguments
	}
	index := slices.IndexFunc(dir.Members, func(m accountMember) bool { return m.ID == user })
	if index < 0 {
		return erpwire.ErrNotFound
	}
	if err := rt.checkCustomAssignment(ctx, a, ids); err != nil {
		return err
	}
	if rt.memERP != nil {
		return rt.memERP.replaceCustomRoles(a, user, ids)
	}
	return rt.erpStore.Write(ctx, a, func(tx erpwire.WriteTx) error {
		old, err := assignedRoleIDs(ctx, tx, a, user)
		if err != nil {
			return err
		}
		for _, id := range old {
			if slices.Contains(ids, id) {
				continue
			}
			rows, err := tx.Delete(ctx, assignmentTable, append(orgWhere(a), erpwire.Predicate{Column: "user_id", Op: erpwire.Equal, Value: user}, erpwire.Predicate{Column: "custom_role_id", Op: erpwire.Equal, Value: id}), []string{"custom_role_id"})
			if err != nil {
				return err
			}
			if len(rows) != 1 {
				return erpwire.ErrForbidden
			}
		}
		var add []erpwire.Row
		for _, id := range ids {
			if !slices.Contains(old, id) {
				add = append(add, assignmentRow(a, user, id))
			}
		}
		if len(add) == 0 {
			return nil
		}
		_, err = tx.Insert(ctx, erpwire.Insert{Table: assignmentTable, Rows: add, NoReturning: true})
		return err
	})
}

func assignmentRow(a erpwire.Actor, user, id string) erpwire.Row {
	return erpwire.Row{"org_id": a.OrgID(), "user_id": user, "custom_role_id": id, "assigned_by": a.UserID()}
}

// AI delegates never receive the staff directory or the general role editor.
func (rt *daemonRuntime) aiTeam(ctx context.Context, w http.ResponseWriter, r *http.Request, a erpwire.Actor) {
	if !rpcutil.RequireMethod(w, r, "GET", "POST") {
		return
	}
	if rt.appPool == nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	args := erpwire.Row{"p_org_id": a.OrgID()}
	var result json.RawMessage
	var err error
	if r.Method == "GET" {
		err = rt.erpStore.Read(ctx, a, func(tx erpwire.ReadTx) error {
			var e error
			result, e = tx.ReadRPC(ctx, "ai_team", args)
			return e
		})
	} else {
		var body struct {
			Action  string  `json:"action"`
			Target  string  `json:"target"`
			Profile *string `json:"profile"`
			Enabled *bool   `json:"enabled"`
		}
		if rpcutil.DecodeJSON(r, 2048, &body) != nil || body.Enabled == nil || !slices.Contains([]string{"team", "profile", "assign"}, body.Action) || uuid.Validate(body.Target) != nil || (body.Action == "assign") != (body.Profile != nil) || body.Profile != nil && uuid.Validate(*body.Profile) != nil {
			rpcutil.WriteError(w, erpwire.ErrBadArguments)
			return
		}
		args["p_action"], args["p_target"], args["p_enabled"], args["p_profile"] = body.Action, body.Target, *body.Enabled, nil
		if body.Profile != nil {
			args["p_profile"] = *body.Profile
		}
		err = rt.erpStore.Write(ctx, a, func(tx erpwire.WriteTx) error {
			_, e := tx.Command(ctx, "set_ai_team", args)
			return e
		})
		result = json.RawMessage(`{"ok":true}`)
	}
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	rpcutil.WriteJSON(w, 200, result)
}
