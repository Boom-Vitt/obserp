package main

// Item 72 W15: knowledge-base management ("จัดการคลังความรู้"). Capabilities come
// from the role catalog through the actor's live permission snapshot (kb:author,
// kb:publish, kb:admin, kb:audit); every write goes through
// public.kb_article_command, which re-checks them with separation of duties and
// records version history (db/migrations/20261231030000_kb_assistant_rbac.sql).
// Signed-in members without the capability get 403, never 401.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpcore"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
)

const kbManagePrefix = "/api/v2/kb/manage/"

var (
	kbArticleColumns = []string{"id", "title", "body", "category", "tags", "suggested_question", "status", "department_id",
		"confidentiality", "reviewer_id", "audience_everyone", "audience_roles", "audience_department_ids", "audience_branch_codes",
		"review_note", "version", "created_by", "created_at", "updated_at"}
	kbRoleKey    = regexp.MustCompile(`^[a-z][a-z_]{1,31}$`)
	kbBranchCode = regexp.MustCompile(`^[0-9]{5}$`)
	// Lifecycle commands and the capability each needs before the database re-checks it.
	kbActionCapability = map[string]string{
		"submit": "kb:author", "send_back": "kb:publish", "publish": "kb:publish",
		"unpublish": "kb:publish", "archive": "kb:publish", "audience": "kb:publish",
	}
)

type kbArticleInput struct {
	Title                 string   `json:"title"`
	Body                  string   `json:"body"`
	Category              string   `json:"category"`
	Tags                  []string `json:"tags"`
	SuggestedQuestion     string   `json:"suggested_question"`
	DepartmentID          string   `json:"department_id"`
	Confidentiality       string   `json:"confidentiality"`
	AudienceEveryone      *bool    `json:"audience_everyone"`
	AudienceRoles         []string `json:"audience_roles"`
	AudienceDepartmentIDs []string `json:"audience_department_ids"`
	AudienceBranchCodes   []string `json:"audience_branch_codes"`
	ReviewerID            string   `json:"reviewer_id"`
	Reason                string   `json:"reason"`
}

func kbHasAny(actor erpwire.Actor, keys ...string) bool {
	for _, k := range keys {
		if actor.HasPermission(k) {
			return true
		}
	}
	return false
}

// kbManageError adds the input and conflict mappings the shared writer lacks.
func kbManageError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, erpcore.ErrInvalidInput):
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
	case errors.Is(err, erpcore.ErrConflict):
		rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "conflict"})
	default:
		rpcutil.WriteError(w, err)
	}
}

// audience validates the ACL part of the input into command payload fields.
func (in kbArticleInput) audience() (erpwire.Row, bool) {
	clean := func(list []string, ok func(string) bool) ([]string, bool) {
		if len(list) > 20 {
			return nil, false
		}
		out := []string{}
		for _, v := range list {
			if v = strings.TrimSpace(v); !ok(v) {
				return nil, false
			}
			out = append(out, v)
		}
		return out, true
	}
	roles, ok1 := clean(in.AudienceRoles, kbRoleKey.MatchString)
	depts, ok2 := clean(in.AudienceDepartmentIDs, func(v string) bool { return uuid.Validate(v) == nil })
	branches, ok3 := clean(in.AudienceBranchCodes, kbBranchCode.MatchString)
	everyone := len(roles)+len(depts)+len(branches) == 0
	conf := in.Confidentiality
	if conf == "" {
		conf = "general"
	}
	// Only general may target everyone; internal and confidential name an audience (the database checks it too).
	valid := ok1 && ok2 && ok3 && (conf == "general" || conf == "internal" || conf == "confidential") &&
		(in.AudienceEveryone == nil || *in.AudienceEveryone == everyone) && (conf == "general" || !everyone)
	return erpwire.Row{"confidentiality": conf, "audience_roles": roles, "audience_department_ids": depts, "audience_branch_codes": branches}, valid
}

// draft validates a save into the command payload.
func (in kbArticleInput) draft() (erpwire.Row, bool) {
	payload, ok := in.audience()
	title, okTitle := rpcutil.CleanText(in.Title, 200, true)
	body := strings.TrimSpace(in.Body)
	category, okCat := rpcutil.CleanText(in.Category, 80, false)
	question, okQ := rpcutil.CleanText(in.SuggestedQuestion, 200, false)
	tags := []string{}
	okTags := true
	for _, t := range in.Tags {
		t, valid := rpcutil.CleanText(t, 40, true)
		okTags = okTags && valid
		tags = append(tags, t)
	}
	if !ok || !okTitle || !okCat || !okQ || !okTags || body == "" || len([]rune(body)) > 50000 || len(tags) > 20 || uuid.Validate(in.DepartmentID) != nil {
		return nil, false
	}
	payload["title"], payload["body"], payload["category"], payload["tags"] = title, body, category, tags
	payload["suggested_question"], payload["department_id"] = question, in.DepartmentID
	return payload, true
}

func (rt *daemonRuntime) kbCommand(r *http.Request, actor erpwire.Actor, command, articleID string, payload erpwire.Row, reason string) (json.RawMessage, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, rpcutil.ErrInvalidPayload
	}
	args := erpwire.Row{"p_org_id": actor.OrgID(), "p_command": command, "p_payload": json.RawMessage(encoded)}
	if articleID != "" {
		args["p_article_id"] = articleID
	}
	if reason = strings.TrimSpace(reason); reason != "" {
		args["p_reason"] = reason
	}
	var out json.RawMessage
	write := func(version string) error {
		return rt.erpStore.Write(r.Context(), actor, func(tx erpwire.WriteTx) error {
			if version != "" {
				// Fresh authorization and a fresh snapshot. Never overwrite
				// another author's changes while retrying an index collision.
				current, err := tx.Select(r.Context(), erpwire.Select{Table: "kb_articles", Columns: []string{"version"},
					Where: []erpwire.Predicate{{Column: "id", Op: erpwire.Equal, Value: articleID}}, Limit: 1})
				if err != nil {
					return err
				}
				if len(current.Rows) != 1 || fmt.Sprint(current.Rows[0]["version"]) != version {
					return erpcore.ErrConflict
				}
			}
			var err error
			out, err = tx.Command(r.Context(), "kb_article_command", args)
			return err
		})
	}
	err = write("")
	// Only the index trigger emits this tagged rollback. Ordinary concurrent
	// edits, timeouts and unknown commit outcomes must not be replayed.
	var db *erpcore.DatabaseError
	if articleID != "" && errors.As(err, &db) && db.SQLState() == "40001" {
		if version, ok := strings.CutPrefix(db.ConstraintName(), "kb_index_snapshot_"); ok && version != "" {
			err = write(version)
		}
	}
	if err == nil {
		// Publishing (or archiving) changes what is searchable; index it in the background, never in this request.
		rt.kbIndexRequest(actor.OrgID())
	}
	return out, err
}

func (rt *daemonRuntime) kbReadRPC(r *http.Request, actor erpwire.Actor, name string, args erpwire.Row) (json.RawMessage, error) {
	var out json.RawMessage
	err := rt.erpStore.Read(r.Context(), actor, func(tx erpwire.ReadTx) error {
		var err error
		out, err = tx.ReadRPC(r.Context(), name, args)
		return err
	})
	return out, err
}

// handleKBManage serves /api/v2/kb/manage/{context,audit,articles[/{id}[/history|/{action}]],authors/{user_id}}.
func (rt *daemonRuntime) handleKBManage(nowFn func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, nowFn(), "")
		if !ok {
			return
		}
		r = r.WithContext(ctx)
		parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, kbManagePrefix), "/"), "/")
		forbid := func(keys ...string) bool {
			if kbHasAny(actor, keys...) {
				return false
			}
			rpcutil.WriteError(w, erpwire.ErrForbidden)
			return true
		}
		reply := func(raw json.RawMessage, err error, status int) {
			if err != nil {
				kbManageError(w, err)
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(status)
			_, _ = w.Write(raw)
		}
		switch {
		case len(parts) == 1 && parts[0] == "context":
			if rpcutil.RequireMethod(w, r, http.MethodGet) {
				raw, err := rt.kbReadRPC(r, actor, "kb_manage_context", erpwire.Row{"p_org_id": actor.OrgID()})
				reply(raw, err, http.StatusOK)
			}
		case len(parts) == 1 && parts[0] == "audit":
			if rpcutil.RequireMethod(w, r, http.MethodGet) && !forbid("kb:audit") {
				raw, err := rt.kbReadRPC(r, actor, "kb_audit_feed", erpwire.Row{"p_org_id": actor.OrgID(), "p_limit": 200})
				reply(raw, err, http.StatusOK)
			}
		case len(parts) == 2 && parts[0] == "authors" && uuid.Validate(parts[1]) == nil:
			if !rpcutil.RequireMethod(w, r, http.MethodPut) || forbid("kb:admin") {
				return
			}
			var in struct {
				DepartmentIDs []string `json:"department_ids"`
			}
			if err := rpcutil.DecodeJSON(r, 8*1024, &in); err != nil || len(in.DepartmentIDs) > 50 {
				rpcutil.WriteError(w, rpcutil.ErrInvalidPayload)
				return
			}
			ids := []string{}
			for _, id := range in.DepartmentIDs {
				if uuid.Validate(id) != nil {
					rpcutil.WriteError(w, rpcutil.ErrInvalidPayload)
					return
				}
				ids = append(ids, id)
			}
			err := rt.erpStore.Write(r.Context(), actor, func(tx erpwire.WriteTx) error {
				_, err := tx.Command(r.Context(), "kb_set_author_departments", erpwire.Row{"p_org_id": actor.OrgID(), "p_user_id": parts[1], "p_department_ids": ids})
				return err
			})
			if err != nil {
				kbManageError(w, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case parts[0] == "articles" && len(parts) == 1:
			if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost) {
				return
			}
			if r.Method == http.MethodGet {
				if forbid("kb:author", "kb:publish", "kb:admin") {
					return
				}
				rt.kbListArticles(w, r, actor)
				return
			}
			if forbid("kb:author") {
				return
			}
			var in kbArticleInput
			if err := rpcutil.DecodeJSON(r, 128*1024, &in); err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			if in.DepartmentID == "" {
				raw, err := rt.kbReadRPC(r, actor, "kb_manage_context", erpwire.Row{"p_org_id": actor.OrgID()})
				var info struct{ Departments []struct{ ID string } }
				if err == nil {
					err = json.Unmarshal(raw, &info)
				}
				if err != nil {
					rpcutil.WriteError(w, err)
					return
				}
				if len(info.Departments) > 0 {
					in.DepartmentID = info.Departments[0].ID
					primary := fixtureKBSeats[actor.UserID()].department
					if rt.memERP == nil {
						err = rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
							seats, e := tx.Select(ctx, erpwire.Select{Table: "org_positions", Columns: []string{"department_id"}, Where: append(orgWhere(actor), factoryEq("user_id", actor.UserID())), Limit: 1})
							if len(seats.Rows) > 0 {
								primary = stringValue(seats.Rows[0]["department_id"])
							}
							return e
						})
						if err != nil {
							rpcutil.WriteError(w, err)
							return
						}
					}
					for _, d := range info.Departments {
						if d.ID == primary {
							in.DepartmentID = primary
							break
						}
					}
				}
			}
			payload, valid := in.draft()
			if !valid {
				rpcutil.WriteError(w, rpcutil.ErrInvalidPayload)
				return
			}
			raw, err := rt.kbCommand(r, actor, "save", "", payload, "")
			reply(raw, err, http.StatusCreated)
		case parts[0] == "articles" && len(parts) >= 2 && len(parts) <= 3 && uuid.Validate(parts[1]) == nil:
			id := parts[1]
			if len(parts) == 3 && parts[2] == "history" {
				if rpcutil.RequireMethod(w, r, http.MethodGet) && !forbid("kb:author", "kb:publish", "kb:admin", "kb:audit") {
					raw, err := rt.kbReadRPC(r, actor, "kb_article_history", erpwire.Row{"p_org_id": actor.OrgID(), "p_article_id": id})
					reply(raw, err, http.StatusOK)
				}
				return
			}
			if len(parts) == 3 {
				capability, known := kbActionCapability[parts[2]]
				if !known {
					rpcutil.WriteError(w, erpwire.ErrNotFound)
					return
				}
				if !rpcutil.RequireMethod(w, r, http.MethodPost) || forbid(capability) {
					return
				}
				var in kbArticleInput
				if err := rpcutil.DecodeJSON(r, 16*1024, &in); err != nil {
					rpcutil.WriteError(w, err)
					return
				}
				reason, okReason := rpcutil.CleanText(in.Reason, 1000, false)
				payload := erpwire.Row{}
				valid := okReason
				if parts[2] == "audience" {
					payload, valid = in.audience()
					valid = valid && okReason
				}
				if parts[2] == "submit" && in.ReviewerID != "" {
					payload["reviewer_id"] = in.ReviewerID
					valid = valid && uuid.Validate(in.ReviewerID) == nil
				}
				if !valid {
					rpcutil.WriteError(w, rpcutil.ErrInvalidPayload)
					return
				}
				raw, err := rt.kbCommand(r, actor, parts[2], id, payload, reason)
				reply(raw, err, http.StatusOK)
				return
			}
			if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPut) || forbid("kb:author", "kb:publish", "kb:admin") {
				return
			}
			if r.Method == http.MethodGet {
				rt.kbGetArticle(w, r, actor, id)
				return
			}
			if forbid("kb:author") {
				return
			}
			var in kbArticleInput
			if err := rpcutil.DecodeJSON(r, 128*1024, &in); err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			payload, valid := in.draft()
			if !valid {
				rpcutil.WriteError(w, rpcutil.ErrInvalidPayload)
				return
			}
			raw, err := rt.kbCommand(r, actor, "save", id, payload, "")
			reply(raw, err, http.StatusOK)
		default:
			rpcutil.WriteError(w, erpwire.ErrNotFound)
		}
	}
}

// kbListArticles returns the articles the caller may manage (row security decides), newest first.
func (rt *daemonRuntime) kbListArticles(w http.ResponseWriter, r *http.Request, actor erpwire.Actor) {
	var where []erpwire.Predicate
	if status := r.URL.Query().Get("status"); status != "" {
		if status != "draft" && status != "in_review" && status != "published" && status != "archived" {
			rpcutil.WriteError(w, rpcutil.ErrInvalidPayload)
			return
		}
		where = append(where, erpwire.Predicate{Column: "status", Op: erpwire.Equal, Value: status})
	}
	columns := make([]string, 0, len(kbArticleColumns))
	for _, c := range kbArticleColumns {
		if c != "body" {
			columns = append(columns, c)
		}
	}
	var sel erpwire.Selection
	err := rt.erpStore.Read(r.Context(), actor, func(tx erpwire.ReadTx) error {
		var err error
		sel, err = tx.Select(r.Context(), erpwire.Select{Table: "kb_articles", Columns: columns, Where: where,
			Order: []erpwire.Order{{Column: "updated_at", Descending: true}, {Column: "id"}}, Limit: 200})
		return err
	})
	if err != nil {
		kbManageError(w, err)
		return
	}
	rows := sel.Rows
	if rows == nil {
		rows = []erpwire.Row{}
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"articles": rows})
}

func (rt *daemonRuntime) kbGetArticle(w http.ResponseWriter, r *http.Request, actor erpwire.Actor, id string) {
	var sel erpwire.Selection
	err := rt.erpStore.Read(r.Context(), actor, func(tx erpwire.ReadTx) error {
		var err error
		sel, err = tx.Select(r.Context(), erpwire.Select{Table: "kb_articles", Columns: kbArticleColumns,
			Where: []erpwire.Predicate{{Column: "id", Op: erpwire.Equal, Value: id}}, Limit: 1})
		return err
	})
	if err == nil && len(sel.Rows) == 0 {
		err = erpwire.ErrNotFound
	}
	if err != nil {
		kbManageError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, sel.Rows[0])
}

// kbRequire wraps a member-facing KB handler with a capability check (kb:ask or kb:read).
func (rt *daemonRuntime) kbRequire(capability string, nowFn func() time.Time, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var resolveErr error
		resolve := func(req *http.Request) (context.Context, erpwire.Actor, error) {
			if rt.actorResolver == nil {
				resolveErr = erpwire.ErrAuthUnavailable
				return req.Context(), erpwire.Actor{}, resolveErr
			}
			ctx, actor, err := rt.actorResolver(req)
			resolveErr = err
			return ctx, actor, err
		}
		_, actor, ok := rpcutil.RequireActor(w, r, resolve, nowFn(), "")
		if !ok {
			if rt.actorResolver == nil || errors.Is(resolveErr, erpwire.ErrAuthUnavailable) {
				log.Printf("obserpd kb: %s: 503 (actor: %v)", r.URL.Path, resolveErr)
			}
			return
		}
		if !actor.HasPermission(capability) {
			rpcutil.WriteError(w, erpwire.ErrForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
