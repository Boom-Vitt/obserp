package main

// Knowledge-base capabilities and lifecycle (item 72 W15) for the memory fixture
// store (:3199 demo): the same rules as kb_articles row security and
// public.kb_article_command in db/migrations/20261231030000_kb_assistant_rbac.sql,
// plus the author, approver and auditor demo users.

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"sort"
	"strings"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

const (
	fixtureKBAuthorID      = "11111111-1111-4111-8111-111111111174"
	fixtureKBAuthorEmail   = "author@creamledger.local"
	fixtureKBApproverID    = "11111111-1111-4111-8111-111111111175"
	fixtureKBApproverEmail = "approver@creamledger.local"
	fixtureKBAuditorID     = "11111111-1111-4111-8111-111111111176"
	fixtureKBAuditorEmail  = "auditor@creamledger.local"
	fixtureKBCustomID      = "11111111-1111-4111-8111-111111111177"
	fixtureKBCustomEmail   = "custom@creamledger.local"
	fixtureDeptHR          = "7d000000-0000-4000-8000-000000000001"
	fixtureDeptIT          = "7d000000-0000-4000-8000-000000000002"
	fixtureBranchHQ        = "00001"
	fixtureBranchCNX       = "00002"
)

// fixtureDepartments stands in for org_departments.
var fixtureDepartments = []struct{ id, name, category string }{
	{fixtureDeptHR, "ฝ่ายบุคคล", "ฝ่ายบุคคล"},
	{fixtureDeptIT, "ไอที", "ไอที"},
}

// fixtureBranches stands in for org_branches.
var fixtureBranches = []struct{ code, name string }{{fixtureBranchHQ, "สำนักงานใหญ่"}, {fixtureBranchCNX, "สาขาเชียงใหม่"}}

// fixtureKBSeats stands in for org_positions (department) and the employee record's home_branch.
var fixtureKBSeats = map[string]struct{ department, branch string }{
	fixtureKBEmployeeID: {fixtureDeptIT, fixtureBranchHQ},
	fixtureKBHRID:       {fixtureDeptHR, fixtureBranchCNX},
}

// fixtureKBRolePermissions mirrors the kb:* rows of role_permissions for the base roles.
func fixtureKBRolePermissions(role erpwire.Role) []string {
	switch role {
	case erpwire.Owner:
		return []string{"kb:admin", "kb:audit", "kb:author", "kb:publish"}
	case erpwire.Admin:
		return []string{"kb:admin", "kb:author", "kb:publish"}
	}
	return nil
}

// fixtureKBPermissions is the fixture's my_permissions: kb:read and kb:ask for every member (the
// membership baseline), the base role's kb capabilities and the membership's job-role permissions.
func fixtureKBPermissions(mem fixtureMembership) []string {
	out := append(slices.Clone(mem.Permissions), fixtureKBRolePermissions(mem.Role)...)
	out = append(out, "kb:ask", "kb:read")
	slices.Sort(out)
	return slices.Compact(out)
}

// addFixtureKBStaff adds a knowledge author (HR), an approver and an auditor, each a member.
func addFixtureKBStaff(auth *memoryAuthStore, passHash string) {
	if passHash == "" {
		return
	}
	for _, u := range []struct{ id, email, perm string }{
		{fixtureKBAuthorID, fixtureKBAuthorEmail, "kb:author"},
		{fixtureKBApproverID, fixtureKBApproverEmail, "kb:publish"},
		{fixtureKBAuditorID, fixtureKBAuditorEmail, "kb:audit"},
	} {
		auth.AddUser(nativeauth.UserRecord{ID: u.id, Email: u.email, EncryptedPass: passHash},
			// Dashboard, assistant and documents access come with the member base role (rbac_roles.sql).
			fixtureMembership{UserID: u.id, OrgID: fixtureOrgID, OrgName: fixtureOrgName, Role: erpwire.Member, Permissions: []string{"assistant:access", "dashboard:access", "documents:access", u.perm}}, nil, nil)
	}
	// A member whose only assignment is a custom role (a POS cashier here): no built-in job role and no
	// assistant module. kb:read and kb:ask come from the membership baseline, as in my_permissions.
	auth.AddUser(nativeauth.UserRecord{ID: fixtureKBCustomID, Email: fixtureKBCustomEmail, EncryptedPass: passHash},
		fixtureMembership{UserID: fixtureKBCustomID, OrgID: fixtureOrgID, OrgName: fixtureOrgName, Role: erpwire.Member, Permissions: []string{"pos:access", "pos:create"}}, nil, nil)
}

// seedFixtureKBRBAC gives the demo articles their department and ACL columns and assigns the author to HR.
func seedFixtureKBRBAC(s *memoryERPStore) {
	for _, a := range s.tables["kb_articles"] {
		for _, d := range fixtureDepartments {
			if stringValue(a["category"]) == d.category {
				a["department_id"] = d.id
			}
		}
		everyone := len(parseStringSlice(a["audience_roles"])) == 0
		a["audience_everyone"], a["confidentiality"], a["version"] = everyone, "general", int64(1)
		if !everyone {
			a["confidentiality"] = "internal"
		}
	}
	s.tables["kb_author_departments"] = []erpwire.Row{{"org_id": fixtureOrgID, "user_id": fixtureKBAuthorID, "department_id": fixtureDeptHR}}
}

func (tx *memoryERPTx) kbCan(permission string) bool {
	mem, ok := tx.store.auth.membership(tx.actorUserID)
	return ok && mem.OrgID == tx.actorOrgID && slices.Contains(fixtureKBPermissions(mem), permission)
}

// kbCanAuthor mirrors private.kb_can_author. Callers hold tx.store.mu.
func (tx *memoryERPTx) kbCanAuthor(departmentID string) bool {
	if !tx.kbCan("kb:author") {
		return false
	}
	if tx.kbCan("kb:admin") {
		return true
	}
	for _, a := range tx.store.tables["kb_author_departments"] {
		if stringValue(a["org_id"]) == tx.actorOrgID && stringValue(a["user_id"]) == tx.actorUserID && departmentID != "" && stringValue(a["department_id"]) == departmentID {
			return true
		}
	}
	return false
}

// kbAssignedAuthor mirrors kb_author_department_ids: a department assigned to the knowledge author,
// without kb:admin's write-anywhere pass. Callers hold tx.store.mu.
func (tx *memoryERPTx) kbAssignedAuthor(departmentID string) bool {
	if departmentID == "" || !tx.kbCan("kb:author") {
		return false
	}
	return slices.ContainsFunc(tx.store.tables["kb_author_departments"], func(a erpwire.Row) bool {
		return stringValue(a["org_id"]) == tx.actorOrgID && stringValue(a["user_id"]) == tx.actorUserID && stringValue(a["department_id"]) == departmentID
	})
}

// kbArticleVisible mirrors the kb_articles_read policy. Callers hold tx.store.mu.
func (tx *memoryERPTx) kbArticleVisible(row erpwire.Row) bool {
	if stringValue(row["status"]) == "published" && tx.kbCan("kb:read") && tx.kbReads(row) {
		return true
	}
	return (tx.kbCan("kb:publish") || tx.kbCan("kb:admin")) && (stringValue(row["confidentiality"]) != "confidential" ||
		stringValue(row["reviewer_id"]) == tx.actorUserID || tx.kbInAudience(row)) ||
		(stringValue(row["status"]) != "published" && tx.kbAssignedAuthor(stringValue(row["department_id"])))
}

// kbConfidentialRank orders the levels for the widening check.
var kbConfidentialRank = map[string]int{"general": 0, "internal": 1, "confidential": 2}

// kbIsApprover is whether a member of the actor's workspace holds kb:publish.
func (tx *memoryERPTx) kbIsApprover(userID string) bool {
	mem, ok := tx.store.auth.membership(userID)
	return ok && mem.OrgID == tx.actorOrgID && slices.Contains(fixtureKBPermissions(mem), "kb:publish")
}

var kbSnapshotFields = []string{"title", "body", "category", "tags", "suggested_question", "department_id", "confidentiality",
	"reviewer_id", "audience_everyone", "audience_roles", "audience_department_ids", "audience_branch_codes"}

func kbSnapshot(row erpwire.Row) erpwire.Row {
	out := erpwire.Row{}
	for _, k := range kbSnapshotFields {
		out[k] = row[k]
	}
	return out
}

func kbStringList(v any) []string {
	out := parseStringSlice(v)
	if out == nil {
		out = []string{}
	}
	return out
}

// kbArticleCommandLocked mirrors public.kb_article_command; Command holds tx.store.mu.
func (tx *memoryERPTx) kbArticleCommandLocked(args erpwire.Row) (json.RawMessage, error) {
	if stringValue(args["p_org_id"]) != tx.actorOrgID {
		return nil, erpwire.ErrForbidden
	}
	command, id, reason := stringValue(args["p_command"]), stringValue(args["p_article_id"]), strings.TrimSpace(stringValue(args["p_reason"]))
	var payload map[string]any
	if raw, ok := args["p_payload"].(json.RawMessage); ok && json.Unmarshal(raw, &payload) != nil {
		return nil, erpwire.ErrBadArguments
	}
	var row erpwire.Row
	for _, r := range tx.store.tables["kb_articles"] {
		if id != "" && stringValue(r["org_id"]) == tx.actorOrgID && stringValue(r["id"]) == id {
			row = r
		}
	}
	if id != "" && row == nil {
		return nil, erpwire.ErrForbidden
	}
	if row != nil && stringValue(row["confidentiality"]) == "confidential" && !(stringValue(row["reviewer_id"]) == tx.actorUserID ||
		tx.kbInAudience(row) || (stringValue(row["status"]) != "published" && tx.kbAssignedAuthor(stringValue(row["department_id"])))) {
		return nil, erpwire.ErrForbidden
	}
	if id == "" && command != "save" {
		return nil, erpwire.ErrBadArguments
	}
	var before erpwire.Row
	if row != nil {
		before = kbSnapshot(row)
	}
	canPublish := tx.kbCan("kb:publish")
	status := stringValue(row["status"])
	action := command
	switch command {
	case "save", "audience":
		if command == "save" {
			dept := stringValue(payload["department_id"])
			if (row != nil && !tx.kbCanAuthor(stringValue(row["department_id"]))) || !tx.kbCanAuthor(dept) {
				return nil, erpwire.ErrForbidden
			}
			if row != nil && status != "draft" {
				return nil, erpwire.ErrBadArguments
			}
			if row == nil {
				action = "create"
				row = erpwire.Row{"id": uuid.NewString(), "org_id": tx.actorOrgID, "status": "draft", "version": int64(0),
					"created_by": tx.actorUserID, "created_at": fixtureNow(), "review_note": nil}
				tx.store.tables["kb_articles"] = append([]erpwire.Row{row}, tx.store.tables["kb_articles"]...)
			} else {
				action = "edit"
			}
			for _, k := range []string{"title", "body", "category", "suggested_question"} {
				row[k] = stringValue(payload[k])
			}
			if row["suggested_question"] == "" {
				row["suggested_question"] = nil
			}
			row["tags"], row["department_id"] = kbStringList(payload["tags"]), dept
		} else if !canPublish || status == "archived" {
			return nil, erpwire.ErrForbidden
		}
		roles, depts, branches := kbStringList(payload["audience_roles"]), kbStringList(payload["audience_department_ids"]), kbStringList(payload["audience_branch_codes"])
		everyone := len(roles)+len(depts)+len(branches) == 0
		conf := stringValue(payload["confidentiality"])
		if conf == "" {
			conf = "general"
		}
		if _, known := kbConfidentialRank[conf]; !known || (conf != "general" && everyone) {
			return nil, erpwire.ErrBadArguments
		}
		if command == "audience" {
			subset := func(next []string, key string) bool {
				for _, v := range next {
					if !slices.Contains(kbStringList(row[key]), v) {
						return false
					}
				}
				return true
			}
			widened := kbConfidentialRank[conf] < kbConfidentialRank[stringValue(row["confidentiality"])] ||
				(row["audience_everyone"] != true && (everyone || !subset(roles, "audience_roles") ||
					!subset(depts, "audience_department_ids") || !subset(branches, "audience_branch_codes")))
			if widened {
				action = "widen"
				if status == "published" {
					row["status"], row["reviewer_id"] = "in_review", nil
				}
			}
		}
		row["audience_roles"], row["audience_department_ids"], row["audience_branch_codes"] = roles, depts, branches
		row["audience_everyone"], row["confidentiality"] = everyone, conf
	case "submit", "send_back", "publish", "unpublish", "archive":
		next := map[string]string{"submit": "in_review", "send_back": "draft", "publish": "published", "unpublish": "draft", "archive": "archived"}[command]
		from := map[string]bool{"submit": status == "draft", "send_back": status == "in_review", "publish": status == "in_review",
			"unpublish": status == "published", "archive": status != "archived"}[command]
		if (command == "submit" && !tx.kbCanAuthor(stringValue(row["department_id"]))) || (command != "submit" && !canPublish) {
			return nil, erpwire.ErrForbidden
		}
		if !from || ((command == "send_back" || command == "unpublish") && reason == "") {
			return nil, erpwire.ErrBadArguments
		}
		var reviewer any
		if r := stringValue(payload["reviewer_id"]); command == "submit" && r != "" {
			if r == tx.actorUserID || r == stringValue(row["created_by"]) || !tx.kbIsApprover(r) {
				return nil, erpwire.ErrBadArguments
			}
			reviewer = r
		}
		row["reviewer_id"] = reviewer
		if command == "publish" {
			contributed := stringValue(row["created_by"]) == tx.actorUserID
			for _, v := range tx.store.tables["kb_article_versions"] {
				contributed = contributed || (stringValue(v["article_id"]) == id && stringValue(v["actor_id"]) == tx.actorUserID &&
					slices.Contains([]string{"create", "edit", "submit", "widen"}, stringValue(v["action"])))
			}
			if contributed {
				return nil, erpwire.ErrForbidden
			}
		}
		row["status"] = next
		switch command {
		case "send_back", "unpublish":
			row["review_note"] = reason
		case "submit":
			row["review_note"] = nil
		}
	default:
		return nil, erpwire.ErrBadArguments
	}
	if before == nil || (stringValue(before["title"]) != stringValue(row["title"]) ||
		stringValue(before["body"]) != stringValue(row["body"]) || stringValue(before["category"]) != stringValue(row["category"]) || status != stringValue(row["status"])) {
		tx.dropFixtureChunksLocked(kbSourceKind, stringValue(row["id"]))
	}
	row["version"] = int64Value(row["version"]) + 1
	row["updated_at"] = fixtureNow()
	after := kbSnapshot(row)
	changed := []string{}
	for _, k := range kbSnapshotFields {
		a, _ := json.Marshal(after[k])
		b, _ := json.Marshal(before[k])
		if before == nil || string(a) != string(b) {
			changed = append(changed, k)
		}
	}
	sort.Strings(changed)
	var reasonValue any
	if reason != "" {
		reasonValue = reason
	}
	tx.store.tables["kb_article_versions"] = append(tx.store.tables["kb_article_versions"], erpwire.Row{
		"org_id": tx.actorOrgID, "article_id": row["id"], "version": row["version"], "action": action, "actor_id": tx.actorUserID,
		"status": row["status"], "reason": reasonValue, "changed_fields": changed, "snapshot": after, "created_at": fixtureNow(),
	})
	tx.store.persistLocked()
	return json.Marshal(row)
}

// kbSetAuthorDepartmentsLocked mirrors public.kb_set_author_departments.
func (tx *memoryERPTx) kbSetAuthorDepartmentsLocked(args erpwire.Row) (json.RawMessage, error) {
	if stringValue(args["p_org_id"]) != tx.actorOrgID || !tx.kbCan("kb:admin") {
		return nil, erpwire.ErrForbidden
	}
	user := stringValue(args["p_user_id"])
	mem, ok := tx.store.auth.membership(user)
	if !ok || mem.OrgID != tx.actorOrgID || !slices.Contains(fixtureKBPermissions(mem), "kb:author") {
		return nil, erpwire.ErrBadArguments
	}
	kept := []erpwire.Row{}
	for _, a := range tx.store.tables["kb_author_departments"] {
		if stringValue(a["org_id"]) != tx.actorOrgID || stringValue(a["user_id"]) != user {
			kept = append(kept, a)
		}
	}
	for _, d := range parseStringSlice(args["p_department_ids"]) {
		kept = append(kept, erpwire.Row{"org_id": tx.actorOrgID, "user_id": user, "department_id": d})
	}
	tx.store.tables["kb_author_departments"] = kept
	tx.store.persistLocked()
	return json.RawMessage(`null`), nil
}

// kbRecordAskAuditLocked keeps the redacted ask row kbsec.RecordAsk sends, for the audit feed.
func (tx *memoryERPTx) kbRecordAskAuditLocked(args erpwire.Row) (json.RawMessage, error) {
	if stringValue(args["p_org_id"]) != tx.actorOrgID {
		return nil, erpwire.ErrForbidden
	}
	if tx.kbAuditKeyLocked() == nil {
		key := make([]byte, 32)
		_, _ = rand.Read(key)
		tx.store.tables["kb_audit_secrets"] = append(tx.store.tables["kb_audit_secrets"], erpwire.Row{"org_id": tx.actorOrgID, "secret": hex.EncodeToString(key)})
	}
	cited := []string{}
	for _, id := range kbStringList(args["p_article_ids"]) {
		for _, a := range tx.store.tables["kb_articles"] {
			if stringValue(a["org_id"]) == tx.actorOrgID && stringValue(a["id"]) == id && stringValue(a["status"]) == "published" && tx.kbReads(a) {
				cited = append(cited, id)
			}
		}
	}
	tx.store.tables["kb_ask_audit"] = append(tx.store.tables["kb_ask_audit"], erpwire.Row{
		"org_id": tx.actorOrgID, "user_id": tx.actorUserID, "asked_at": fixtureNow(), "question_redacted": stringValue(args["p_question"]),
		"answer_redacted": stringValue(args["p_answer"]), "cited_article_ids": cited, "refused": args["p_refused"] == true,
	})
	tx.store.persistLocked()
	return json.Marshal(len(tx.store.tables["kb_ask_audit"]))
}

// kbAuditKeyLocked is the workspace's pseudonym key (private.kb_audit_secrets), or nil before the first ask.
func (tx *memoryERPTx) kbAuditKeyLocked() []byte {
	for _, k := range tx.store.tables["kb_audit_secrets"] {
		if stringValue(k["org_id"]) == tx.actorOrgID {
			key, _ := hex.DecodeString(stringValue(k["secret"]))
			return key
		}
	}
	return nil
}

func (tx *memoryERPTx) kbArticleLocked(id string) erpwire.Row {
	for _, a := range tx.store.tables["kb_articles"] {
		if stringValue(a["org_id"]) == tx.actorOrgID && stringValue(a["id"]) == id {
			return a
		}
	}
	return nil
}

func (tx *memoryERPTx) kbActorName(userID string) string {
	tx.store.auth.mu.RLock()
	defer tx.store.auth.mu.RUnlock()
	return tx.store.auth.users[userID].Email
}

// readKBManageContext mirrors public.kb_manage_context.
func (tx *memoryERPTx) readKBManageContext() (json.RawMessage, error) {
	tx.store.mu.RLock()
	defer tx.store.mu.RUnlock()
	perms := []string{}
	if mem, ok := tx.store.auth.membership(tx.actorUserID); ok {
		for _, p := range fixtureKBPermissions(mem) {
			if strings.HasPrefix(p, "kb:") {
				perms = append(perms, p)
			}
		}
	}
	depts := []erpwire.Row{}
	for _, d := range fixtureDepartments {
		if tx.kbCanAuthor(d.id) {
			depts = append(depts, erpwire.Row{"id": d.id, "name": d.name})
		}
	}
	out := erpwire.Row{"permissions": perms, "departments": depts}
	if tx.kbCan("kb:author") || tx.kbCan("kb:publish") || tx.kbCan("kb:admin") {
		all, branches := []erpwire.Row{}, []erpwire.Row{}
		for _, d := range fixtureDepartments {
			all = append(all, erpwire.Row{"id": d.id, "name": d.name})
		}
		for _, b := range fixtureBranches {
			branches = append(branches, erpwire.Row{"code": b.code, "name": b.name})
		}
		reviewers := []erpwire.Row{}
		tx.store.auth.mu.RLock()
		for id, mem := range tx.store.auth.memberships {
			if id != tx.actorUserID && mem.OrgID == tx.actorOrgID && slices.Contains(fixtureKBPermissions(mem), "kb:publish") {
				reviewers = append(reviewers, erpwire.Row{"id": id, "name": tx.store.auth.users[id].Email})
			}
		}
		tx.store.auth.mu.RUnlock()
		sort.Slice(reviewers, func(i, j int) bool { return stringValue(reviewers[i]["name"]) < stringValue(reviewers[j]["name"]) })
		out["audience"] = erpwire.Row{"departments": all, "branches": branches, "reviewers": reviewers,
			"roles": []erpwire.Role{erpwire.Owner, erpwire.Admin, erpwire.Member, erpwire.Accountant}}
	}
	return json.Marshal(out)
}

// readKBArticleHistory mirrors public.kb_article_history.
func (tx *memoryERPTx) readKBArticleHistory(args erpwire.Row) (json.RawMessage, error) {
	tx.store.mu.RLock()
	defer tx.store.mu.RUnlock()
	id := stringValue(args["p_article_id"])
	allowed := false
	for _, a := range tx.store.tables["kb_articles"] {
		if stringValue(a["org_id"]) == tx.actorOrgID && stringValue(a["id"]) == id {
			allowed = tx.kbCan("kb:publish") || tx.kbCan("kb:admin") || tx.kbCan("kb:audit") || tx.kbCanAuthor(stringValue(a["department_id"]))
		}
	}
	if !allowed {
		return nil, erpwire.ErrForbidden
	}
	out := []erpwire.Row{}
	for _, v := range tx.store.tables["kb_article_versions"] {
		if stringValue(v["org_id"]) == tx.actorOrgID && stringValue(v["article_id"]) == id {
			out = append(out, erpwire.Row{"version": v["version"], "action": v["action"], "actor_id": v["actor_id"],
				"actor_name": tx.kbActorName(stringValue(v["actor_id"])), "status": v["status"], "reason": v["reason"],
				"changed_fields": v["changed_fields"], "created_at": v["created_at"]})
		}
	}
	return json.Marshal(out)
}

// readKBAuditFeed mirrors public.kb_audit_feed: pseudonymous askers, publish history without bodies.
func (tx *memoryERPTx) readKBAuditFeed() (json.RawMessage, error) {
	if !tx.kbCan("kb:audit") {
		return nil, erpwire.ErrForbidden
	}
	tx.store.mu.RLock()
	defer tx.store.mu.RUnlock()
	asks, publishing := []erpwire.Row{}, []erpwire.Row{}
	audit := tx.store.tables["kb_ask_audit"]
	for i := len(audit) - 1; i >= 0 && len(asks) < 200; i-- {
		q := audit[i]
		if stringValue(q["org_id"]) != tx.actorOrgID {
			continue
		}
		mac := hmac.New(sha256.New, tx.kbAuditKeyLocked())
		mac.Write([]byte(stringValue(q["user_id"])))
		var answer any
		if text := []rune(stringValue(q["answer_redacted"])); !slices.ContainsFunc(parseStringSlice(q["cited_article_ids"]), func(id string) bool {
			a := tx.kbArticleLocked(id)
			return a != nil && (stringValue(a["confidentiality"]) == "confidential" || !tx.kbReads(a))
		}) {
			answer = string(text[:min(len(text), 300)])
		}
		asks = append(asks, erpwire.Row{"at": q["asked_at"], "asker": hex.EncodeToString(mac.Sum(nil))[:12], "question": q["question_redacted"],
			"answer": answer, "cited_article_ids": q["cited_article_ids"], "refused": q["refused"]})
	}
	versions := tx.store.tables["kb_article_versions"]
	for i := len(versions) - 1; i >= 0 && len(publishing) < 200; i-- {
		v := versions[i]
		article := tx.kbArticleLocked(stringValue(v["article_id"]))
		if stringValue(v["org_id"]) != tx.actorOrgID || article == nil ||
			!slices.Contains([]string{"send_back", "publish", "unpublish", "archive", "audience", "widen"}, stringValue(v["action"])) {
			continue
		}
		snap, _ := v["snapshot"].(erpwire.Row)
		if snap == nil {
			snap, _ = v["snapshot"].(map[string]any)
		}
		var title any
		if tx.kbReads(article) {
			title = snap["title"]
		}
		publishing = append(publishing, erpwire.Row{"at": v["created_at"], "article_id": v["article_id"], "title": title, "confidentiality": article["confidentiality"],
			"action": v["action"], "actor_id": v["actor_id"], "actor_name": tx.kbActorName(stringValue(v["actor_id"])), "reason": v["reason"], "status": v["status"]})
	}
	return json.Marshal(erpwire.Row{"asks": asks, "publishing": publishing})
}
