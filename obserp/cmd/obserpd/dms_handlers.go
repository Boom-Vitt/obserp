package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/Boom-Vitt/obserp/internal/erpcore"
	"github.com/Boom-Vitt/obserp/internal/erpmodules"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/jackc/pgx/v5"
)

// PostgreSQL owns author/checker identity, scope and the transaction that publishes a version.
func registerDMSRoutes(routes map[string]http.Handler, rt *daemonRuntime) {
	routes["/api/v2/erp/dms/publications"] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, "GET") {
			return
		}
		ctx, a, ok := rpcutil.RequireActor(w, r, rt.actorResolver, rt.now(), "")
		if !ok {
			return
		}
		if err := a.AuthorizeModule("dms", "access", rt.now()); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		items, err := rt.approvedDocuments(ctx, r, a, false)
		if err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		rpcutil.WriteJSON(w, 200, erpwire.Row{"items": items})
	})
	for _, op := range []string{"draft", "approve", "activate"} {
		routes["/api/v2/erp/dms/"+op] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !rpcutil.RequireMethod(w, r, http.MethodPost) {
				return
			}
			ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, rt.now(), "")
			if !ok {
				return
			}
			action := "approve"
			if op == "draft" {
				action = "create"
			}
			if err := actor.AuthorizeModule("dms", action, rt.now()); err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			if rt.erpStore == nil {
				rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
				return
			}
			var key struct {
				Code    string `json:"code"`
				Version int    `json:"version"`
			}
			args := erpwire.Row{"p_org_id": actor.OrgID()}
			if op == "draft" {
				draft := struct {
					Code       string   `json:"code"`
					Version    int      `json:"version"`
					Title      string   `json:"title"`
					Body       string   `json:"body"`
					Department string   `json:"department"`
					Sites      []string `json:"site_codes"`
					Modules    []string `json:"allowed_modules"`
					Roles      []string `json:"allowed_roles"`
				}{Sites: []string{}, Modules: []string{}, Roles: []string{}}
				if err := rpcutil.DecodeJSON(r, 256<<10, &draft); err != nil {
					rpcutil.WriteError(w, err)
					return
				}
				key.Code, key.Version = draft.Code, draft.Version
				args["p_title"], args["p_body"], args["p_department"] = draft.Title, draft.Body, draft.Department
				args["p_site_codes"], args["p_allowed_modules"], args["p_allowed_roles"] = draft.Sites, draft.Modules, draft.Roles
			} else if err := rpcutil.DecodeJSON(r, 4096, &key); err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			args["p_code"], args["p_version"] = key.Code, key.Version
			var result json.RawMessage
			err := rt.erpStore.Write(ctx, actor, func(tx erpwire.WriteTx) error {
				var err error
				result, err = tx.Command(ctx, "dms_"+op+"_sop", args)
				return err
			})
			switch {
			case errors.Is(err, erpcore.ErrFunctionUnavailable):
				rpcutil.WriteJSON(w, http.StatusNotImplemented, map[string]string{"error": "dms_publication_unavailable"})
			case errors.Is(err, erpcore.ErrInvalidInput):
				rpcutil.WriteError(w, erpwire.ErrBadArguments)
			case errors.Is(err, erpcore.ErrConflict):
				rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "version_conflict"})
			case err != nil:
				rpcutil.WriteError(w, err)
			default:
				rpcutil.WriteJSON(w, http.StatusOK, result)
			}
		})
	}
}

func (rt *daemonRuntime) approvedDocuments(ctx context.Context, r *http.Request, a erpwire.Actor, first bool) ([]erpwire.Row, error) {
	items := []erpwire.Row{}
	// Approval signs one immutable revision. Only the scoped ERP book knows
	// which revision is active and which department owns it.
	type signature struct {
		code    string
		version int
		hash    string
	}
	approved := map[signature]bool{}
	if rt.memERP != nil {
		rt.memERP.mu.RLock()
		for _, row := range rt.memERP.tables["dms_document_versions"] {
			if row["org_id"] == a.OrgID() && stringValue(row["approved_by"]) != "" {
				approved[signature{stringValue(row["document_code"]), intValue(row["version"]), stringValue(row["content_sha256"])}] = true
			}
		}
		rt.memERP.mu.RUnlock()
	} else if rt.appPool != nil {
		err := rt.withInboxAuthTx(ctx, r, a, true, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `select document_code, version, content_sha256
				from public.dms_document_versions where org_id=$1 and approved_by is not null`, a.OrgID())
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var sig signature
				if err := rows.Scan(&sig.code, &sig.version, &sig.hash); err != nil {
					return err
				}
				approved[sig] = true
			}
			return rows.Err()
		})
		if err != nil {
			return nil, err
		}
	}
	if len(approved) == 0 || rt.erpParity == nil {
		return items, nil
	}
	now := rt.now()
	overview, err := rt.erpParity.overview(ctx, a.OrgID(), now, func(module, site, dept string) bool {
		return module == "dms" && businessScope(a, "dms:access", site, dept, now) == nil
	})
	if err != nil {
		return nil, err
	}
	for _, doc := range overview.HR.Documents {
		if doc.ActiveVersion == 0 || !slices.ContainsFunc(doc.Versions, func(v erpmodules.DocVersion) bool {
			return v.Version == doc.ActiveVersion && approved[signature{doc.Code, v.Version, v.ContentSHA256}]
		}) {
			continue
		}
		items = append(items, erpwire.Row{"id": doc.Code + ":" + strconv.Itoa(doc.ActiveVersion), "document_code": doc.Code,
			"version": doc.ActiveVersion, "title": doc.Code, "department": doc.Department, "effective_at": nil})
		if first {
			break
		}
	}
	slices.SortFunc(items, func(a, b erpwire.Row) int {
		return strings.Compare(stringValue(a["document_code"]), stringValue(b["document_code"]))
	})
	return items, nil
}
