// Package rpcutil provides shared request decoding, actor authorization,
// transaction-scoped selection, integer-satang formatting, and JSON error
// helpers for obserp native Go domain modules.
package rpcutil

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/money"
	"github.com/google/uuid"
)

// ErrInvalidPayload indicates malformed or oversized request JSON.
var ErrInvalidPayload = errors.New("rpcutil: invalid request payload")

// ErrOperatingSiteChanged rejects a request made for an operating site that
// is no longer the caller's live selection.
var ErrOperatingSiteChanged = errors.New("rpcutil: operating site changed")

// OperatingSiteHeader names the operating site a client acted on: a site code,
// or "*" for no selection. Requests without it keep the legacy behavior.
const OperatingSiteHeader = "X-Obserp-Operating-Site"

// OperatingOrgHeader names the organization in which the client saw the site.
const OperatingOrgHeader = "X-Obserp-Operating-Org"

var siteCode = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$`)

// ValidSiteCode reports whether s has the org_sites.site_code format.
func ValidSiteCode(s string) bool { return siteCode.MatchString(s) }

// CheckOperatingOrg compares the optional organization expectation with the
// authenticated actor. Only a single hyphenated UUID is valid on the wire.
func CheckOperatingOrg(r *http.Request, actor erpwire.Actor) error {
	expected := r.Header.Values(OperatingOrgHeader)
	if len(expected) == 0 {
		return nil
	}
	if len(expected) != 1 || len(expected[0]) != 36 || uuid.Validate(expected[0]) != nil {
		return ErrInvalidPayload
	}
	if !strings.EqualFold(expected[0], actor.OrgID()) {
		return ErrOperatingSiteChanged
	}
	return nil
}

// CheckOperatingSite checks the client's organization and site expectations.
func CheckOperatingSite(r *http.Request, actor erpwire.Actor) error {
	if err := CheckOperatingOrg(r, actor); err != nil {
		return err
	}
	expected := r.Header.Values(OperatingSiteHeader)
	if len(expected) == 0 {
		return nil
	}
	if len(expected) > 1 || (expected[0] != "*" && !siteCode.MatchString(expected[0])) {
		return ErrInvalidPayload
	}
	live := actor.SiteSelection().Site
	if live == "" {
		live = "*"
	}
	if expected[0] != live {
		return ErrOperatingSiteChanged
	}
	return nil
}

// ActorResolver authenticates an HTTP request and returns an immutable erpwire.Actor.
type ActorResolver func(*http.Request) (context.Context, erpwire.Actor, error)

// ModuleResolver applies the named route's grant before either a fixture or
// native store is opened. The store still reauthorizes the actor and scopes rows.
func ModuleResolver(resolve ActorResolver, now func() time.Time, module string) ActorResolver {
	if resolve == nil {
		return nil
	}
	return func(r *http.Request) (context.Context, erpwire.Actor, error) {
		ctx, actor, err := resolve(r)
		if err != nil {
			return ctx, actor, err
		}
		action := "access"
		switch r.Method {
		case http.MethodGet:
		case http.MethodPost:
			action = "create"
		default:
			return ctx, actor, erpwire.ErrForbidden
		}
		scope := r.URL.Query()
		return ctx, actor, actor.AuthorizeScope(module, action, scope.Get("site_code"), scope.Get("department_code"), now())
	}
}

// WriteJSON encodes payload as JSON with strict no-store cache headers.
func WriteJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if w.Header().Get("Cache-Control") != "private, no-store" {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// FieldReviewError refuses a write while fields read from a scan still need a person's review.
// Fields maps each field key to a short reason; it never carries the field's value.
type FieldReviewError struct {
	Message string
	Fields  map[string]string
}

func (e *FieldReviewError) Error() string { return "review_required" }

// Refusal answers the client with its own status and code.
type Refusal struct {
	Status int
	Code   string
}

func (e *Refusal) Error() string { return e.Code }

// SerializationFailure reports that PostgreSQL rolled the transaction back because another one won.
func SerializationFailure(err error) bool {
	var db interface{ SQLState() string }
	return errors.As(err, &db) && (db.SQLState() == "40001" || db.SQLState() == "40P01")
}

// WriteRetry runs fn in a write transaction, up to three times while another transaction wins: requests run
// at repeatable read, so only a fresh transaction sees what the winner did. fn must not keep state between runs.
func WriteRetry(ctx context.Context, store erpwire.Store, actor erpwire.Actor, fn func(erpwire.WriteTx) error) error {
	var err error
	for range 3 {
		if err = store.Write(ctx, actor, fn); !SerializationFailure(err) {
			break
		}
	}
	return err
}

// WriteError maps erpwire and validation errors to safe HTTP status codes without leaking internals.
func WriteError(w http.ResponseWriter, err error) {
	var review *FieldReviewError
	var refusal *Refusal
	switch {
	case err == nil:
		return
	case errors.As(err, &refusal):
		WriteJSON(w, refusal.Status, map[string]string{"error": refusal.Code})
	case errors.As(err, &review):
		WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "review_required", "message": review.Message, "fields": review.Fields})
	case errors.Is(err, erpwire.ErrUnauthenticated):
		WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication_required"})
	case errors.Is(err, erpwire.ErrStepUpRequired):
		WriteJSON(w, http.StatusForbidden, map[string]string{"error": "step_up_required"})
	case errors.Is(err, erpwire.ErrForbidden):
		WriteJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
	case errors.Is(err, erpwire.ErrNotFound):
		WriteJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
	case errors.Is(err, erpwire.ErrIdentityChanged):
		WriteJSON(w, http.StatusConflict, map[string]string{"error": "identity_changed"})
	case errors.Is(err, ErrOperatingSiteChanged):
		WriteJSON(w, http.StatusConflict, map[string]string{"error": "operating_site_changed"})
	case siteNotChosen(err):
		WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "choose_operating_site", "message": "เลือกสาขาที่ทำงานก่อน แล้วส่งอีกครั้ง ระบบยังไม่ได้บันทึกอะไร"})
	case duplicateDocumentNumber(err):
		WriteJSON(w, http.StatusConflict, map[string]string{"error": "duplicate_document"})
	case errors.Is(err, erpwire.ErrBadArguments), errors.Is(err, ErrInvalidPayload):
		WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_request"})
	case errors.Is(err, erpwire.ErrAuthUnavailable):
		WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "auth_unavailable"})
	default:
		WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
	}
}

// siteNotChosen reports a write by someone who works at several branches and chose none (private.creator_site); it rolled back.
func siteNotChosen(err error) bool {
	var db interface {
		SQLState() string
		BusinessMessage() string
	}
	return errors.As(err, &db) && db.SQLState() == "22023" && db.BusinessMessage() == "Choose an operating site before creating this record"
}

// duplicateDocumentNumber reports a unique (org_id, number) violation: the document
// number is taken, by an exact retry or another document. The write rolled back.
func duplicateDocumentNumber(err error) bool {
	var db interface {
		SQLState() string
		ConstraintName() string
	}
	return errors.As(err, &db) && db.SQLState() == "23505" && strings.HasSuffix(db.ConstraintName(), "_org_id_number_key")
}

// DecodeJSON decodes a single size-bounded JSON object preserving exact json.Number integers.
func DecodeJSON(r *http.Request, maxBytes int64, dst any) error {
	if r == nil || r.Body == nil || maxBytes <= 0 {
		return ErrInvalidPayload
	}
	limited := io.LimitReader(r.Body, maxBytes+1)
	raw, err := io.ReadAll(limited)
	if err != nil || int64(len(raw)) > maxBytes {
		return ErrInvalidPayload
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return ErrInvalidPayload
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return ErrInvalidPayload
	}
	return nil
}

// RequireMethod verifies r.Method matches one of allowed methods, writing 405 otherwise.
func RequireMethod(w http.ResponseWriter, r *http.Request, allowed ...string) bool {
	for _, m := range allowed {
		if r.Method == m {
			return true
		}
	}
	w.Header().Set("Allow", strings.Join(allowed, ", "))
	WriteJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
	return false
}

// RequireActor resolves, validates, and capability-checks the request Actor.
func RequireActor(
	w http.ResponseWriter,
	r *http.Request,
	resolve ActorResolver,
	now time.Time,
	cap erpwire.Capability,
) (context.Context, erpwire.Actor, bool) {
	if resolve == nil {
		WriteError(w, erpwire.ErrAuthUnavailable)
		return r.Context(), erpwire.Actor{}, false
	}
	ctx, actor, err := resolve(r)
	// A stale operating site outranks a scope refusal from a wrapping resolver.
	if actor.UserID() != "" && (err == nil || errors.Is(err, erpwire.ErrForbidden)) {
		if siteErr := CheckOperatingSite(r, actor); siteErr != nil {
			err = siteErr
		}
	}
	if err != nil {
		WriteError(w, err)
		return ctx, erpwire.Actor{}, false
	}
	if err := actor.Authorize(cap, now); err != nil {
		WriteError(w, err)
		return ctx, erpwire.Actor{}, false
	}
	return ctx, actor, true
}

// OrgSelect builds an org-scoped erpwire.Select with safe pagination defaults.
func OrgSelect(
	table string,
	columns []string,
	actor erpwire.Actor,
	extraWhere []erpwire.Predicate,
	order []erpwire.Order,
	limit, offset int,
	count bool,
) erpwire.Select {
	where := make([]erpwire.Predicate, 0, len(extraWhere)+1)
	where = append(where, erpwire.Predicate{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()})
	where = append(where, extraWhere...)
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	return erpwire.Select{
		Table:   table,
		Columns: columns,
		Where:   where,
		Order:   order,
		Limit:   limit,
		Offset:  offset,
		Count:   count,
	}
}

// Business list aliases refer to the branch columns in the native PostgreSQL tables.
// A NULL branch belongs to the organization as a whole. Keep the predicate in the
// selection so that pagination and totals cannot expose rows from other branches.
var businessListBranches = map[string]struct{ module, column string }{
	"invoices": {"finance", "branch_code"}, "quotes": {"quotes", "branch_code"},
	"purchases": {"purchases", "branch_code"}, "expenses": {"expenses", "branch_code"},
	"vendors": {"vendors", "home_branch"}, "products": {"products", "home_branch"},
	"inventory_items": {"inventory", "branch_code"}, "warehouses": {"inventory", "home_branch"},
	"employees": {"hr", "home_branch"}, "payroll_runs": {"payroll", "home_branch"},
	"finance_ledger": {"finance", "home_branch"},
}

// RestrictBusinessBranches applies the list pages' branch rule to a Select outside ReadList,
// narrowed to the actor's operating site, and returns the site applied. A site the actor
// did not choose (their only grant) does not narrow an organisation-wide reader.
func RestrictBusinessBranches(q *erpwire.Select, actor erpwire.Actor, department string, now time.Time) string {
	sel := actor.SiteSelection()
	site := sel.Site
	if branch, ok := businessListBranches[q.Table]; ok && sel.State == erpwire.SiteOnlyGrant &&
		actor.AuthorizeOrgWide(branch.module, "access", department, now) == nil {
		site = ""
	}
	restrictBusinessBranches(q, actor, site, department, now)
	return site
}

func restrictBusinessBranches(q *erpwire.Select, actor erpwire.Actor, site, department string, now time.Time) {
	branch, ok := businessListBranches[q.Table]
	if !ok {
		return
	}
	bound := actor.AuthorizeOrgWide(branch.module, "access", department, now) != nil
	// Owner answer 2026-12-11, item 266: a stock reader bound to a branch never sees a warehouse without a branch
	// (private.inventory_warehouse_visible); staff not bound to a branch see the whole organisation.
	// Bound means tied to a branch, so the department filter is not asked here.
	noBranchless := branch.module == "inventory" && actor.AuthorizeOrgWide(branch.module, "access", "", now) != nil
	restrict := func(column string) {
		var allowed []erpwire.Predicate
		if !noBranchless || column != branch.column {
			allowed = append(allowed, erpwire.Predicate{Column: column, Op: erpwire.Equal, Value: nil})
		}
		for _, candidate := range actor.Access().AllowedSites {
			if (site == "" || site == candidate) && actor.AuthorizeScope(branch.module, "access", candidate, department, now) == nil {
				allowed = append(allowed, erpwire.Predicate{Column: column, Op: erpwire.Equal, Value: candidate})
			}
		}
		if len(allowed) == 0 {
			allowed = append(allowed, erpwire.Predicate{Column: "id", Op: erpwire.Equal, Value: nil}) // no row: id is never null
		}
		q.Any = append(q.Any, allowed)
	}
	// An unbound grant reaches every statutory branch (bindAccess, private.in_branch_view).
	if site != "" || bound {
		restrict(branch.column)
	}
	if q.Table == "products" || q.Table == "vendors" || q.Table == "invoices" {
		restrict("operating_site_code")
	}
}

// SatangFromRow extracts an exact integer satang amount from row[key], rejecting floats.
func SatangFromRow(row erpwire.Row, key string) (money.Satang, bool) {
	if row == nil {
		return 0, false
	}
	v, ok := row[key]
	if !ok || v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case money.Satang:
		return n, true
	case int64:
		return money.Satang(n), true
	case int:
		return money.Satang(n), true
	case int32:
		return money.Satang(n), true
	case uint64:
		if n > math.MaxInt64 {
			return 0, false
		}
		return money.Satang(n), true
	case json.Number:
		s := n.String()
		if strings.ContainsAny(s, ".eE") {
			return 0, false
		}
		parsed, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return 0, false
		}
		return money.Satang(parsed), true
	default:
		return 0, false
	}
}

// FormatSatangFields clones row and annotates exact integer satang values plus
// fixed-decimal Baht strings formatted by internal/money.FormatBaht.
func FormatSatangFields(row erpwire.Row, keys ...string) map[string]any {
	out := make(map[string]any, len(row)+len(keys))
	maps.Copy(out, row)
	for _, key := range keys {
		satang, ok := SatangFromRow(out, key)
		if !ok {
			continue
		}
		out[key] = int64(satang)
		base := strings.TrimSuffix(key, "_satang")
		out[base+"_baht"] = money.FormatBaht(satang)
	}
	return out
}

// ReadList executes an org-scoped Select inside ReadStore.Read and transforms rows before returning.
func ReadList(
	w http.ResponseWriter,
	r *http.Request,
	store erpwire.ReadStore,
	resolve ActorResolver,
	now time.Time,
	table string,
	columns []string,
	extraWhere []erpwire.Predicate,
	order []erpwire.Order,
	limit, offset int,
	transform func(actor erpwire.Actor, row erpwire.Row) map[string]any,
) {
	if !RequireMethod(w, r, http.MethodGet) {
		return
	}
	ctx, actor, ok := RequireActor(w, r, resolve, now, "")
	if !ok {
		return
	}
	if store == nil {
		WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	var sel erpwire.Selection
	err := store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		var txErr error
		query := OrgSelect(table, columns, actor, extraWhere, order, limit, offset, true)
		scope := r.URL.Query()
		restrictBusinessBranches(&query, actor, scope.Get("site_code"), scope.Get("department_code"), now)
		sel, txErr = tx.Select(ctx, query)
		return txErr
	})
	if err != nil {
		WriteError(w, err)
		return
	}
	items := make([]map[string]any, 0, len(sel.Rows))
	for _, row := range sel.Rows {
		if transform != nil {
			items = append(items, transform(actor, row))
			continue
		}
		cloned := make(map[string]any, len(row))
		maps.Copy(cloned, row)
		items = append(items, cloned)
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":    items,
		"total":    sel.Total,
		"has_more": sel.HasMore,
		"org_id":   actor.OrgID(),
	})
}

// ReadRPC executes an allowlisted ReadRPC inside ReadStore.Read and returns its raw JSON under data.
func ReadRPC(
	w http.ResponseWriter,
	r *http.Request,
	store erpwire.ReadStore,
	resolve ActorResolver,
	now time.Time,
	rpcName string,
	cap erpwire.Capability,
) {
	if !RequireMethod(w, r, http.MethodGet) {
		return
	}
	ctx, actor, ok := RequireActor(w, r, resolve, now, cap)
	if !ok {
		return
	}
	if store == nil {
		WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	var payload json.RawMessage
	err := store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		var txErr error
		payload, txErr = tx.ReadRPC(ctx, rpcName, erpwire.Row{"p_org_id": actor.OrgID()})
		return txErr
	})
	if err != nil {
		WriteError(w, err)
		return
	}
	var decoded any
	if len(payload) > 0 {
		dec := json.NewDecoder(strings.NewReader(string(payload)))
		dec.UseNumber()
		if err := dec.Decode(&decoded); err != nil {
			WriteError(w, err)
			return
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"rpc":    rpcName,
		"org_id": actor.OrgID(),
		"data":   decoded,
	})
}

// CleanText trims s and verifies length (in runes) and absence of ASCII control characters.
func CleanText(raw string, maxRunes int, required bool) (string, bool) {
	s := strings.TrimSpace(raw)
	if required && s == "" {
		return "", false
	}
	if maxRunes > 0 && utf8.RuneCountInString(s) > maxRunes {
		return "", false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	return s, true
}

// ParseNonNegativeSatang parses an exact JSON integer token within [0, money.MaxSafeSatang].
// Floats, scientific notation, quoted strings, negatives, and overflows are rejected.
func ParseNonNegativeSatang(raw json.RawMessage) (money.Satang, error) {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return 0, erpwire.ErrBadArguments
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, erpwire.ErrBadArguments
		}
	}
	parsed, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, erpwire.ErrBadArguments
	}
	satang := money.Satang(parsed)
	if satang < 0 || satang > money.MaxSafeSatang || erpwire.ValidateSatang(satang) != nil {
		return 0, erpwire.ErrBadArguments
	}
	return satang, nil
}

// CreateSite accepts the site_code used by workspace APIs and the catalog row field.
type CreateSite struct {
	SiteCode          *string `json:"site_code"`
	OperatingSiteCode *string `json:"operating_site_code"`
}

// Bind validates the explicit request dimensions against the live actor before
// setting the row site. An unbound create grant can still create shared rows.
func (input CreateSite) Bind(r *http.Request, actor erpwire.Actor, module string, now time.Time, row erpwire.Row) (erpwire.Row, error) {
	scope, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, ErrInvalidPayload
	}
	if org, ok := scope["org_id"]; ok && (len(org) != 1 || !strings.EqualFold(org[0], actor.OrgID())) {
		return nil, erpwire.ErrForbidden
	}
	if org, err := r.Cookie("active_org"); err == nil && org.Value != "" && !strings.EqualFold(org.Value, actor.OrgID()) {
		return nil, erpwire.ErrForbidden
	}
	selection := actor.SiteSelection()
	site := selection.Site
	supplied := []*string{input.SiteCode, input.OperatingSiteCode}
	if values, ok := scope["site_code"]; ok {
		if len(values) != 1 {
			return nil, ErrInvalidPayload
		}
		supplied = append(supplied, &values[0])
	}
	for _, explicit := range supplied {
		if explicit == nil {
			continue
		}
		if !ValidSiteCode(*explicit) {
			return nil, ErrInvalidPayload
		}
		if site != "" && site != *explicit {
			return nil, erpwire.ErrForbidden
		}
		site = *explicit
	}
	if site == "" {
		if selection.State == erpwire.SiteRevoked {
			return nil, erpwire.ErrForbidden
		}
		return row, actor.AuthorizeSharedCreate(module, scope.Get("department_code"), now)
	}
	if err := actor.AuthorizeScope(module, "create", site, scope.Get("department_code"), now); err != nil {
		return nil, err
	}
	row["operating_site_code"] = site
	return row, nil
}

// WriteInsert authorizes record:write, strictly decodes reqDst, derives org_id from
// the verified actor, executes Store.Write + WriteTx.Insert, and returns 201 JSON.
func WriteInsert(
	w http.ResponseWriter,
	r *http.Request,
	store erpwire.ReadStore,
	resolve ActorResolver,
	now time.Time,
	table string,
	returning []string,
	satangKeys []string,
	reqDst any,
	buildRow func(actor erpwire.Actor) (erpwire.Row, error),
) {
	WriteInsertUpTo(16*1024, w, r, store, resolve, now, table, returning, satangKeys, reqDst, buildRow)
}

// WriteInsertUpTo is WriteInsert for a request of up to maxBytes, such as one with a picture.
func WriteInsertUpTo(
	maxBytes int64,
	w http.ResponseWriter,
	r *http.Request,
	store erpwire.ReadStore,
	resolve ActorResolver,
	now time.Time,
	table string,
	returning []string,
	satangKeys []string,
	reqDst any,
	buildRow func(actor erpwire.Actor) (erpwire.Row, error),
) {
	ctx, actor, ok := RequireActor(w, r, resolve, now, "record:write")
	if !ok {
		return
	}
	ws, ok := store.(erpwire.Store)
	if store == nil || !ok {
		WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	if err := DecodeJSON(r, maxBytes, reqDst); err != nil {
		WriteError(w, err)
		return
	}
	row, err := buildRow(actor)
	if err != nil {
		WriteError(w, err)
		return
	}
	// Never trust any client-supplied tenant identifier; always stamp server-verified org_id.
	row["org_id"] = actor.OrgID()
	var inserted []erpwire.Row
	err = ws.Write(ctx, actor, func(tx erpwire.WriteTx) error {
		var txErr error
		inserted, txErr = tx.Insert(ctx, erpwire.Insert{
			Table:     table,
			Rows:      []erpwire.Row{row},
			Returning: returning,
		})
		return txErr
	})
	if err != nil {
		WriteError(w, err)
		return
	}
	var item map[string]any
	if len(inserted) > 0 {
		item = FormatSatangFields(inserted[0], satangKeys...)
	}
	// Older OCR clients submit every successful save, including an unchanged claim after a lost response.
	if table == "expenses" && item["receipt_replayed"] == true && r.Header.Get("X-Obserp-Receipt-Replay") != "1" {
		WriteError(w, &Refusal{Status: http.StatusConflict, Code: "expense_review_required"})
		return
	}
	WriteJSON(w, http.StatusCreated, map[string]any{"item": item})
}

// ArchiveRecord serves a list's POST .../archive {"id"} through public.erp_archive_record, which checks
// module:delete and the row's scope, hides the row and writes the audit entry. kind names the record for
// that function ("vendor", "product" or "expense_claim").
func ArchiveRecord(w http.ResponseWriter, r *http.Request, store erpwire.ReadStore, resolve ActorResolver, now time.Time, module, kind string) {
	if !RequireMethod(w, r, http.MethodPost) {
		return
	}
	ctx, actor, ok := RequireActor(w, r, resolve, now, "record:write")
	if !ok {
		return
	}
	if err := actor.AuthorizeModule(module, "delete", now); err != nil {
		WriteError(w, err)
		return
	}
	ws, ok := store.(erpwire.Store)
	if store == nil || !ok {
		WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if err := DecodeJSON(r, 1024, &req); err != nil || uuid.Validate(req.ID) != nil {
		WriteError(w, erpwire.ErrBadArguments)
		return
	}
	var raw json.RawMessage
	err := ws.Write(ctx, actor, func(tx erpwire.WriteTx) error {
		var txErr error
		raw, txErr = tx.Command(ctx, "erp_archive_record", erpwire.Row{"p_org": actor.OrgID(), "p_kind": kind, "p_id": req.ID})
		return txErr
	})
	if err == nil && (len(raw) == 0 || string(raw) == "null") {
		err = erpwire.ErrNotFound
	}
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, raw)
}

// ArchivedFilter keeps archived rows out of a list unless ?archived=1 asks for them alone. Archiving clears
// the boolean column active (vendors, products) or sets the timestamp column archived_at (expense claims).
func ArchivedFilter(r *http.Request, column string) []erpwire.Predicate {
	archived := r != nil && r.URL.Query().Get("archived") == "1"
	if column == "active" {
		return []erpwire.Predicate{{Column: column, Op: erpwire.Is, Value: !archived}}
	}
	if archived {
		return []erpwire.Predicate{{Column: column, Op: erpwire.NotEqual, Value: nil}}
	}
	return []erpwire.Predicate{{Column: column, Op: erpwire.Is, Value: nil}}
}

// UnarchivedPredicates returns the default non-archived predicate for tables whose pages hide
// archived rows with ArchivedFilter (expenses via archived_at; products and vendors via active).
func UnarchivedPredicates(table string) []erpwire.Predicate {
	switch table {
	case "expenses":
		return ArchivedFilter(nil, "archived_at")
	case "products", "vendors":
		return ArchivedFilter(nil, "active")
	default:
		return nil
	}
}
