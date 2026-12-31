package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type glCloseCommand struct {
	DocumentID   string `json:"document_id,omitempty"`
	DocumentKind string `json:"document_kind,omitempty"`
	Period       string `json:"period"`
	Action       string `json:"action"`
	Version      string `json:"version"`
	Note         string `json:"note,omitempty"`
	YearEndMonth int    `json:"year_end_month,omitempty"`
	Task         string `json:"task_key,omitempty"`
	Completed    *bool  `json:"completed,omitempty"`
}

var closeMonth = regexp.MustCompile(`^(19[0-9]{2}|[2-9][0-9]{3})-(0[1-9]|1[0-2])$`)

// This route closes only the organization's statutory chart GL. The separate
// ERP suite book and its review history remain isolated.
func (rt *daemonRuntime) handleGLClose(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost) {
		return
	}
	now := rt.now()
	ctx, a, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
	if !ok {
		return
	}
	if a.AuthorizeOrgWide("finance", "access", "", now) != nil {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	read := r.Method == http.MethodGet
	var in glCloseCommand
	var cmd []byte
	if read {
		q, e := url.ParseQuery(r.URL.RawQuery)
		if e != nil || len(q) != 1 || len(q["period"]) != 1 {
			rpcutil.WriteError(w, erpwire.ErrBadArguments)
			return
		}
		in.Period = q.Get("period")
	} else {
		if r.URL.RawQuery != "" || rpcutil.DecodeJSON(r, 4096, &in) != nil || len(in.Version) != 64 {
			rpcutil.WriteError(w, erpwire.ErrBadArguments)
			return
		}
		if (in.Action == "post" && (len(in.DocumentID) != 36 || uuid.Validate(in.DocumentID) != nil ||
			!slices.Contains([]string{"vendor_bill", "sales_invoice", "expense_claim", "expense_claim_reversal"}, in.DocumentKind))) ||
			(in.Action == "task" && (strings.TrimSpace(in.Task) == "" || in.Completed == nil)) {
			rpcutil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "close_invalid"})
			return
		}
		permission := "create"
		switch in.Action {
		case "start", "task", "submit":
		case "approve", "return", "review", "lock", "configure", "cutoff", "post":
			permission = "approve"
		default:
			rpcutil.WriteError(w, erpwire.ErrBadArguments)
			return
		}
		if a.AuthorizeOrgWide("finance", permission, "", now) != nil || (in.Action == "post" && a.AuthorizeOrgWide("finance", "create", "", now) != nil) {
			rpcutil.WriteError(w, erpwire.ErrForbidden)
			return
		}
		cmd, _ = json.Marshal(in)
	}
	if !closeMonth.MatchString(in.Period) {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	var out json.RawMessage
	err := rt.withInboxAuthTx(ctx, r, a, read, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "select public.org_gl_close($1::uuid,$2::text,$3::jsonb)", a.OrgID(), in.Period, cmd).Scan(&out)
	})
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) {
			switch pg.Code {
			case "42501":
				rpcutil.WriteError(w, erpwire.ErrForbidden)
				return
			case "40001", "40P01", "23505":
				rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "close_changed"})
				return
			case "P0001", "22P02", "22023", "22003", "23514":
				rpcutil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "close_blocked"})
				return
			}
		}
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, out)
}
