package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/filescan"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const queueTable = "data_factory_ingest_queue"
const connectorTable = "data_factory_connectors"

func aiRound(v float64) float64 { return math.Round(v*100) / 100 }
func factoryTime() string       { return time.Now().UTC().Format(time.RFC3339Nano) }
func factoryNullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func factoryEq(col string, v any) erpwire.Predicate {
	return erpwire.Predicate{Column: col, Op: erpwire.Equal, Value: v}
}

func factoryWhere(a erpwire.Actor, id string) []erpwire.Predicate {
	return append(orgWhere(a), factoryEq("id", id))
}

func factoryNew(a erpwire.Actor) erpwire.Row {
	return erpwire.Row{"id": uuid.NewString(), "org_id": a.OrgID(), "created_at": factoryTime()}
}

func factoryErr(w http.ResponseWriter, status int, reason string) {
	rpcutil.WriteJSON(w, status, erpwire.Row{"error": reason})
}

func factoryReply(w http.ResponseWriter, status int, out erpwire.Row, err error) {
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	rpcutil.WriteJSON(w, status, out)
}

type factoryReader interface {
	Select(context.Context, erpwire.Select) (erpwire.Selection, error)
}

func factoryRows(ctx context.Context, tx factoryReader, table string, where []erpwire.Predicate) ([]erpwire.Row, error) {
	rows := []erpwire.Row{}
	for {
		page, err := tx.Select(ctx, erpwire.Select{Table: table, Where: where, Limit: 1000, Offset: len(rows), Order: []erpwire.Order{{Column: "id"}}})
		if err != nil {
			return nil, err
		}
		rows = append(rows, page.Rows...)
		if !page.HasMore || len(page.Rows) == 0 {
			return rows, nil
		}
	}
}

func (rt *daemonRuntime) factoryList(ctx context.Context, a erpwire.Actor, table string, filters ...erpwire.Predicate) (rows []erpwire.Row, err error) {
	err = rt.erpStore.Read(ctx, a, func(tx erpwire.ReadTx) error {
		var e error
		rows, e = factoryRows(ctx, tx, table, append(orgWhere(a), filters...))
		return e
	})
	return
}

// The database boundary accepts exact JSON decimals, never float parameters.
func factoryDecimals(row erpwire.Row) {
	for k, v := range row {
		if f, ok := v.(float64); ok {
			row[k] = json.Number(strconv.FormatFloat(aiRound(f), 'f', 2, 64))
		}
	}
}

func factoryInsert(ctx context.Context, tx erpwire.WriteTx, table string, rows ...erpwire.Row) error {
	if len(rows) == 0 {
		return nil
	}
	for _, row := range rows {
		factoryDecimals(row)
	}
	_, err := tx.Insert(ctx, erpwire.Insert{Table: table, Rows: rows, NoReturning: true})
	return err
}

func (rt *daemonRuntime) factorySave(ctx context.Context, a erpwire.Actor, table string, row erpwire.Row) error {
	return rt.erpStore.Write(ctx, a, func(tx erpwire.WriteTx) error { return factoryInsert(ctx, tx, table, row) })
}

func factoryUpdate(ctx context.Context, tx erpwire.WriteTx, table string, where []erpwire.Predicate, values erpwire.Row) (erpwire.Row, error) {
	factoryDecimals(values)
	rows, err := tx.Update(ctx, table, values, where, nil)
	if err != nil {
		return nil, err
	}
	if len(rows) != 1 {
		return nil, erpwire.ErrNotFound
	}
	return rows[0], nil
}

func factoryHash(prompt string) string {
	folded := strings.ToLower(strings.Join(strings.Fields(composeThaiNormalized(prompt)), " "))
	return fmt.Sprintf("%x", sha256.Sum256([]byte(folded)))
}

func factoryUnsafe(text string) bool {
	return len(text) > 65536 || datafactory.Redact(text) != text || memorySecretPattern.MatchString(text) || memoryLongDigitsRe.MatchString(normalizeMemoryDigits(text)) || phiguard.Check(phiguard.Field{Name: "text", Text: text}) != nil || phiguard.MentionsHealth(text)
}

func factoryExample(a erpwire.Actor, bot, source, prompt, reply string) erpwire.Row {
	row := factoryNew(a)
	row["created_by"] = a.UserID()
	row["bot_id"] = factoryNullable(bot)
	row["source_kind"] = source
	roles := a.Access().Roles
	if a.Role() == erpwire.Owner || len(roles) == 0 {
		roles = []string{string(a.Role())}
	}
	if source == "external_api" {
		roles = []string{}
	} else {
		row["source_branch_code"] = factoryNullable(a.SiteSelection().Site)
	}
	row["source_role_scope"] = roles
	row["status"] = "staging"
	row["updated_at"] = row["created_at"]
	row["tool_verified"] = false
	row["is_owner_private"] = source != "external_api" && a.Role() == erpwire.Owner
	row["redacted_prompt"] = prompt
	row["redacted_reply"] = reply
	row["prompt_sha256"] = factoryHash(prompt)
	return row
}

func (rt *daemonRuntime) recordChatToDataFactory(a erpwire.Actor, bot, prompt, reply string, verified bool) {
	if rt.erpStore == nil || a.Auditor() || strings.TrimSpace(prompt) == "" || strings.TrimSpace(reply) == "" {
		return
	}
	rt.dfJobMu.Lock()
	defer rt.dfJobMu.Unlock()
	if rt.dfClosed {
		return
	}
	rt.dfJobWG.Go(func() {
		prompt, reply := datafactory.Redact(prompt), datafactory.Redact(reply)
		if factoryUnsafe(prompt + "\n" + reply) {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		row := factoryExample(a, bot, "chat", prompt, reply)
		row["tool_verified"] = verified
		_ = rt.erpStore.Write(ctx, a, func(tx erpwire.WriteTx) error {
			if bot != "" {
				versions, err := factoryRows(ctx, tx, "ai_bot_versions", append(orgWhere(a), factoryEq("bot_id", bot), factoryEq("status", "active")))
				if err != nil {
					return err
				}
				if len(versions) > 0 {
					row["bot_version"] = versions[0]["version_num"]
				}
			}
			return factoryInsert(ctx, tx, queueTable, row)
		})
	})
}

func (rt *daemonRuntime) handleFactory(now func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v2/ai/data-factory/"), "/")
		if len(parts) > 1 && !(parts[0] == "ingest" && parts[1] == "export") && uuid.Validate(parts[1]) != nil {
			rpcutil.WriteError(w, erpwire.ErrNotFound)
			return
		}
		if parts[0] == "connectors" && len(parts) == 3 && parts[2] == "webhook" {
			if rpcutil.RequireMethod(w, r, "POST") {
				rt.factoryWebhook(w, r, parts[1], now())
			}
			return
		}
		ctx, a, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now(), "")
		if !ok {
			return
		}
		if a.Auditor() || !hasRoleGovernance(a) {
			rpcutil.WriteError(w, erpwire.ErrForbidden)
			return
		}
		policy, err := rt.itPolicy(ctx, a)
		if err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		connectors := parts[0] == "connectors"
		if governanceRole(a) == "technology_ops" && (connectors && policy["it_can_manage_external_apis"] != true || !connectors && policy["it_can_train_bots"] != true) {
			rpcutil.WriteError(w, erpwire.ErrForbidden)
			return
		}
		if connectors {
			rt.factoryConnectors(ctx, w, r, a, parts)
			return
		}
		viewChats := governanceRole(a) != "technology_ops" || policy["it_can_view_staff_chats_redacted"] == true
		switch {
		case len(parts) == 1 && r.Method == "GET":
			q := r.URL.Query()
			limit, _ := strconv.Atoi(q.Get("limit"))
			if limit < 1 || limit > 500 {
				limit = 50
			}
			filters := []erpwire.Predicate{}
			if id := q.Get("bot_id"); id != "" {
				if uuid.Validate(id) != nil {
					rpcutil.WriteError(w, erpwire.ErrBadArguments)
					return
				}
				filters = append(filters, factoryEq("bot_id", id))
			}
			rows, err := rt.factoryList(ctx, a, queueTable, filters...)
			if err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			slices.SortFunc(rows, func(x, y erpwire.Row) int {
				return strings.Compare(stringValue(y["created_at"]), stringValue(x["created_at"]))
			})
			counts := map[string]int{"staging": 0, "approved": 0, "correction_needed": 0, "rejected": 0}
			items := []erpwire.Row{}
			for _, row := range rows {
				if !viewChats && (row["source_kind"] == "chat" || row["source_kind"] == "correction") {
					continue
				}
				status := stringValue(row["status"])
				counts[status]++
				if len(items) < limit && (q.Get("status") == "" || q.Get("status") == status) {
					items = append(items, row)
				}
			}
			rpcutil.WriteJSON(w, 200, erpwire.Row{"items": items, "counts": counts})
		case len(parts) == 2 && parts[1] == "export" && r.Method == "POST":
			var in struct {
				BotID string `json:"bot_id"`
			}
			if rpcutil.DecodeJSON(r, 4096, &in) != nil {
				rpcutil.WriteError(w, erpwire.ErrBadArguments)
				return
			}
			bot, acl, err := rt.loadReadableAIBot(ctx, a, in.BotID)
			if err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			var items []erpwire.Row
			var blocked int
			err = rt.erpStore.Read(ctx, a, func(tx erpwire.ReadTx) error {
				var e error
				items, blocked, e = factoryExport(ctx, tx, a, bot, acl, viewChats)
				return e
			})
			factoryReply(w, 200, erpwire.Row{"items": items, "exported_count": len(items), "eval_leak_blocked_count": blocked}, err)
		case len(parts) == 2 && parts[1] != "export" && r.Method == "PATCH":
			var in struct {
				Status    string  `json:"status"`
				Corrected *string `json:"corrected_reply"`
				Share     *bool   `json:"share_with_org"`
			}
			if rpcutil.DecodeJSON(r, 1<<17, &in) != nil {
				rpcutil.WriteError(w, erpwire.ErrBadArguments)
				return
			}
			changes := erpwire.Row{"updated_at": factoryTime(), "reviewed_by": a.UserID()}
			if in.Share != nil {
				if a.Role() != erpwire.Owner {
					rpcutil.WriteError(w, erpwire.ErrForbidden)
					return
				}
				changes["is_owner_private"] = !*in.Share
			}
			if in.Corrected != nil {
				if factoryUnsafe(*in.Corrected) {
					factoryErr(w, 422, "unsafe_text")
					return
				}
				changes["corrected_reply"] = *in.Corrected
			}
			if in.Status != "" {
				if !slices.Contains([]string{"staging", "approved", "rejected", "excluded", "correction_needed"}, in.Status) {
					factoryErr(w, 422, "invalid_status")
					return
				}
				changes["status"] = in.Status
			}
			where := factoryWhere(a, parts[1])
			if !viewChats {
				where = append(where, erpwire.Predicate{Column: "source_kind", Op: erpwire.In, Value: []string{"external_api", "upload"}})
			}
			var item erpwire.Row
			err = rt.erpStore.Write(ctx, a, func(tx erpwire.WriteTx) error {
				var e error
				item, e = factoryUpdate(ctx, tx, queueTable, where, changes)
				return e
			})
			factoryReply(w, 200, erpwire.Row{"item": item}, err)
		default:
			rpcutil.WriteError(w, erpwire.ErrNotFound)
		}
	})
}

func factoryExport(ctx context.Context, tx factoryReader, a erpwire.Actor, bot aiBotItem, acl []aiBotACLEntry, viewChats bool) ([]erpwire.Row, int, error) {
	rows, err := factoryRows(ctx, tx, queueTable, append(orgWhere(a), factoryEq("status", "approved")))
	if err != nil {
		return nil, 0, err
	}
	cases, err := factoryRows(ctx, tx, "ai_bot_eval_cases", orgWhere(a))
	if err != nil {
		return nil, 0, err
	}
	held := map[string]bool{}
	for _, c := range cases {
		held[stringValue(c["normalized_prompt_sha256"])] = true
	}
	items := []erpwire.Row{}
	blocked := 0
	for _, row := range rows {
		if id := stringValue(row["bot_id"]); id != "" && id != bot.ID {
			continue
		}
		if !viewChats && (row["source_kind"] == "chat" || row["source_kind"] == "correction") {
			continue
		}
		if row["is_owner_private"] == true && (a.Role() != erpwire.Owner || bot.Visibility != "private" || bot.OwnerUserID != a.UserID()) {
			continue
		}
		if !factoryFitsScope(row, bot, acl) {
			continue
		}
		if held[stringValue(row["prompt_sha256"])] || held[factoryHash(stringValue(row["redacted_prompt"]))] {
			blocked++
			continue
		}
		items = append(items, row)
	}
	return items, blocked, nil
}

func factoryFitsScope(row erpwire.Row, bot aiBotItem, acl []aiBotACLEntry) bool {
	if bot.Visibility == "private" {
		return bot.OwnerUserID == row["created_by"]
	}
	roles := parseJSONStringSlice(row["source_role_scope"])
	if len(roles) == 0 {
		return row["source_kind"] == "external_api" && (row["bot_id"] == bot.ID || bot.Visibility == "org" && stringValue(row["bot_id"]) == "")
	}
	// A shared example can be reviewed without being safe for a wider audience.
	// A role-specific example requires every grant to stay inside that role.
	for _, role := range roles {
		switch role {
		case "general", "member", "org":
			continue
		case "", "owner":
			return false
		}
		if bot.Visibility != "roles" || len(acl) == 0 || slices.ContainsFunc(acl, func(entry aiBotACLEntry) bool {
			return entry.SubjectType != "role" || entry.SubjectID != role
		}) {
			return false
		}
	}
	branch := stringValue(row["source_branch_code"])
	return bot.Visibility != "branches" || branch != "" && slices.ContainsFunc(acl, func(entry aiBotACLEntry) bool { return entry.SubjectType == "branch" && entry.SubjectID == branch })
}

func (rt *daemonRuntime) factoryKey(org, purpose string) ([]byte, error) {
	root, err := rt.getInboxAESKey()
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, root)
	mac.Write([]byte("factory/" + purpose + "/" + org))
	return mac.Sum(nil), nil
}

func connectorPublic(row erpwire.Row) erpwire.Row {
	out := erpwire.Row{"has_secret": stringValue(row["encrypted_secret"]) != ""}
	for _, k := range strings.Fields("id org_id name kind endpoint_url auth_header_name target_bot_id enabled last_sync_at last_status last_imported_count created_by created_at allowed_cidr_override") {
		out[k] = row[k]
	}
	return out
}

func (rt *daemonRuntime) connectorSecret(row erpwire.Row) ([]byte, error) {
	if stringValue(row["encrypted_secret"]) == "" {
		return nil, nil
	}
	key, err := rt.factoryKey(stringValue(row["org_id"]), "connector")
	if err != nil {
		return nil, err
	}
	return openInboxPayload(key, stringValue(row["encrypted_secret"]), stringValue(row["id"]))
}

func (rt *daemonRuntime) factoryConnectors(ctx context.Context, w http.ResponseWriter, r *http.Request, a erpwire.Actor, parts []string) {
	switch {
	case len(parts) == 1 && r.Method == "GET":
		rows, err := rt.factoryList(ctx, a, connectorTable)
		for i, row := range rows {
			rows[i] = connectorPublic(row)
		}
		factoryReply(w, 200, erpwire.Row{"items": rows}, err)
	case len(parts) == 1 && r.Method == "POST":
		var in struct {
			Name     string `json:"name"`
			Kind     string `json:"kind"`
			Endpoint string `json:"endpoint_url"`
			Header   string `json:"auth_header_name"`
			Secret   string `json:"secret"`
			Bot      string `json:"target_bot_id"`
			Enabled  *bool  `json:"enabled"`
			Override string `json:"allowed_cidr_override"`
		}
		if rpcutil.DecodeJSON(r, 32768, &in) != nil {
			rpcutil.WriteError(w, erpwire.ErrBadArguments)
			return
		}
		if in.Override != "" {
			if a.Role() != erpwire.Owner && a.Role() != erpwire.Admin {
				rpcutil.WriteError(w, erpwire.ErrForbidden)
				return
			}
			if _, err := netip.ParsePrefix(in.Override); err != nil {
				factoryErr(w, 422, "invalid_cidr")
				return
			}
		}
		if in.Header == "" {
			in.Header = "Authorization"
		}
		if strings.TrimSpace(in.Name) == "" || len(in.Name) > 180 || factoryUnsafe(in.Name) || !datafactory.ValidAuthHeader(in.Header) || strings.ContainsAny(in.Secret, "\r\n") ||
			(in.Kind != "webhook_push" && in.Kind != "rest_pull") || ((in.Endpoint != "" || in.Kind == "rest_pull") && !datafactory.ValidConnectorURL(in.Endpoint)) {
			factoryErr(w, 422, "invalid_connector")
			return
		}
		if in.Bot != "" {
			if _, _, err := rt.loadReadableAIBot(ctx, a, in.Bot); err != nil {
				rpcutil.WriteError(w, err)
				return
			}
		}
		row := factoryNew(a)
		row["created_by"] = a.UserID()
		row["name"] = in.Name
		row["kind"] = in.Kind
		row["endpoint_url"] = in.Endpoint
		row["auth_header_name"] = in.Header
		row["enabled"] = in.Enabled == nil || *in.Enabled
		row["target_bot_id"] = factoryNullable(in.Bot)
		row["allowed_cidr_override"] = factoryNullable(in.Override)
		row["last_imported_count"] = 0
		out := erpwire.Row{}
		if in.Kind == "webhook_push" {
			var b [32]byte
			rand.Read(b[:])
			in.Secret = base64.RawURLEncoding.EncodeToString(b[:])
			out["webhook_secret"] = in.Secret
			hash := sha256.Sum256([]byte(in.Secret))
			row["webhook_secret_hash"] = hex.EncodeToString(hash[:])
		}
		if in.Secret != "" {
			key, err := rt.factoryKey(a.OrgID(), "connector")
			if err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			row["encrypted_secret"], err = sealInboxPayload(key, []byte(in.Secret), stringValue(row["id"]))
			if err != nil {
				rpcutil.WriteError(w, err)
				return
			}
		}
		out["item"] = connectorPublic(row)
		factoryReply(w, 201, out, rt.factorySave(ctx, a, connectorTable, row))
	case len(parts) == 2 && r.Method == "DELETE":
		err := rt.erpStore.Write(ctx, a, func(tx erpwire.WriteTx) error {
			rows, err := tx.Delete(ctx, connectorTable, factoryWhere(a, parts[1]), []string{"id"})
			if err == nil && len(rows) == 0 {
				return erpwire.ErrNotFound
			}
			return err
		})
		factoryReply(w, 200, erpwire.Row{"ok": true}, err)
	case len(parts) == 3 && parts[2] == "sync" && r.Method == "POST":
		rows, err := rt.factoryList(ctx, a, connectorTable, factoryEq("id", parts[1]))
		if err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		if len(rows) != 1 || rows[0]["enabled"] != true || rows[0]["kind"] != "rest_pull" {
			rpcutil.WriteError(w, erpwire.ErrNotFound)
			return
		}
		row := rows[0]
		secret, err := rt.connectorSecret(row)
		if err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		raw, err := datafactory.FetchConnector(ctx, stringValue(row["endpoint_url"]), stringValue(row["auth_header_name"]), string(secret), stringValue(row["allowed_cidr_override"]))
		if err != nil {
			factoryErr(w, 422, "fetch_failed")
			return
		}
		staged, blocked, err := factoryScreen(ctx, raw, a, stringValue(row["target_bot_id"]))
		if err != nil {
			factoryErr(w, 422, "unsafe_import")
			return
		}
		err = rt.erpStore.Write(ctx, a, func(tx erpwire.WriteTx) error {
			if _, e := factoryUpdate(ctx, tx, connectorTable, append(factoryWhere(a, parts[1]), factoryEq("enabled", true)), erpwire.Row{"last_sync_at": factoryTime(), "last_status": "ok", "last_imported_count": len(staged)}); e != nil {
				return e
			}
			return factoryInsert(ctx, tx, queueTable, staged...)
		})
		factoryReply(w, 200, erpwire.Row{"status": "ok", "imported_count": len(staged), "blocked_count": blocked}, err)
	default:
		rpcutil.WriteError(w, erpwire.ErrNotFound)
	}
}

func factoryScreen(ctx context.Context, raw []byte, a erpwire.Actor, bot string) ([]erpwire.Row, int, error) {
	scan, err := filescan.ScanAndSanitize(ctx, raw, filescan.Options{Filename: "import.json", MaxBytes: datafactory.ConnectorMaxBytes})
	if err != nil {
		return nil, 0, err
	}
	rows, blocked, err := datafactory.ScreenConnector(ctx, scan)
	if err != nil {
		return nil, 0, err
	}
	staged := []erpwire.Row{}
	for _, pair := range rows {
		if factoryUnsafe(pair.Prompt + "\n" + pair.Reply) {
			blocked++
			continue
		}
		staged = append(staged, factoryExample(a, bot, "external_api", pair.Prompt, pair.Reply))
	}
	return staged, blocked, nil
}

// The worker cannot select arbitrary organization data. Both calls bind to
// the same enabled connector; the server chooses creator, target and org.
func (rt *daemonRuntime) webhookStore(ctx context.Context, id string, items []erpwire.Row) (erpwire.Row, error) {
	if rt.appPool == nil {
		return rt.memERP.factoryWebhook(id, items)
	}
	var result json.RawMessage
	var arg any
	if items != nil {
		arg = items
	}
	err := rt.withInboxWorkerTx(ctx, items == nil, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "select public.factory_webhook($1,$2)", id, arg).Scan(&result)
	})
	if err != nil {
		return nil, err
	}
	if len(result) == 0 || string(result) == "null" {
		return nil, erpwire.ErrNotFound
	}
	row := erpwire.Row{"id": id}
	if items == nil {
		err = json.Unmarshal(result, &row)
	}
	return row, err
}

func (rt *daemonRuntime) factoryWebhook(w http.ResponseWriter, r *http.Request, id string, now time.Time) {
	ctx := r.Context()
	row, err := rt.webhookStore(ctx, id, nil)
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	// Older senders sign only the body and omit the Unix-seconds header.
	if stamps := r.Header.Values("X-Obserp-Timestamp"); len(stamps) > 0 {
		stamp, err := strconv.ParseInt(stamps[0], 10, 64)
		if err != nil || len(stamps) != 1 || stamp < now.Unix()-300 || stamp > now.Unix()+300 {
			factoryErr(w, 401, "replay_window_exceeded")
			return
		}
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, datafactory.ConnectorMaxBytes))
	if err != nil {
		factoryErr(w, 413, "payload_too_large")
		return
	}
	secret, err := rt.connectorSecret(row)
	if err != nil || !datafactory.VerifyWebhook(secret, raw, r.Header.Get("X-Obserp-Signature")) {
		rpcutil.WriteError(w, erpwire.ErrUnauthenticated)
		return
	}
	staged, blocked, err := factoryScreen(ctx, raw, erpwire.Actor{}, "")
	if err != nil {
		factoryErr(w, 422, "unsafe_import")
		return
	}
	_, err = rt.webhookStore(ctx, id, staged)
	factoryReply(w, 200, erpwire.Row{"imported_count": len(staged), "blocked_count": blocked}, err)
}
