package main

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func selectFinanceLedger(
	ctx context.Context,
	reader interface {
		Select(context.Context, erpwire.Select) (erpwire.Selection, error)
	},
	spec compatTableSpec,
	q erpwire.Select,
) (erpwire.Selection, error) {
	logicalCols := q.Columns
	if len(logicalCols) == 0 || (len(logicalCols) == 1 && logicalCols[0] == "*") {
		logicalCols = spec.orderedLogical
	}
	pgQuery := q
	pgQuery.Table = spec.pgTable
	pgQuery.Columns = mapColumnsForPG("finance_ledger", spec, logicalCols)
	pgQuery.Where = rewriteFinanceLedgerPredicates(spec, q.Where)
	if len(q.Any) > 0 {
		anyGroups := make([][]erpwire.Predicate, 0, len(q.Any))
		for _, grp := range q.Any {
			mapped := rewriteFinanceLedgerPredicates(spec, grp)
			if len(mapped) > 0 {
				anyGroups = append(anyGroups, mapped)
			}
		}
		pgQuery.Any = anyGroups
	}
	pgQuery.Order = rewriteOrders(spec, q.Order)

	wantLines := needsFinanceLedgerLines(logicalCols)
	if wantLines {
		pgQuery.Relations = append(slices.Clone(q.Relations), erpwire.Relation{
			Name:          "journal_lines",
			Table:         "journal_lines",
			LocalColumn:   "id",
			ForeignColumn: "entry_id",
			Columns:       []string{"org_id", "line_no", "account_code", "debit_satang", "credit_satang"},
			Relations: []erpwire.Relation{{
				Name:          "gl_account",
				Table:         "gl_accounts",
				LocalColumn:   "account_code",
				ForeignColumn: "code",
				Columns:       []string{"org_id", "code", "name_th", "name_en", "kind"},
				Many:          true,
			}},
			Many: true,
		})
	}

	sel, err := reader.Select(ctx, pgQuery)
	if err != nil {
		return erpwire.Selection{}, err
	}
	projected := make([]erpwire.Row, len(sel.Rows))
	for i, row := range sel.Rows {
		out := projectRowFromPG("finance_ledger", spec, logicalCols, row, nil)
		if wantLines {
			projectFinanceLedgerLines(out, row["journal_lines"])
		}
		projected[i] = out
	}
	return erpwire.Selection{
		Rows:    projected,
		Total:   sel.Total,
		HasMore: sel.HasMore,
	}, nil
}

// rewriteFinanceLedgerPredicates routes pattern searches on doc_no to memo because
// journal_entries.id is a UUID (PostgreSQL rejects `uuid ~~* text`).
func rewriteFinanceLedgerPredicates(spec compatTableSpec, predicates []erpwire.Predicate) []erpwire.Predicate {
	if len(predicates) == 0 {
		return nil
	}
	adjusted := make([]erpwire.Predicate, len(predicates))
	for i, pred := range predicates {
		if pred.Column == "doc_no" && (pred.Op == erpwire.Like || pred.Op == erpwire.ILike) {
			pred.Column = "memo"
		}
		adjusted[i] = pred
	}
	return rewritePredicates(spec, adjusted)
}

func needsFinanceLedgerLines(logicalCols []string) bool {
	for _, col := range logicalCols {
		switch col {
		case "account_code", "subtotal_satang", "vat_satang", "wht_satang", "total_satang", "net_satang":
			return true
		}
	}
	return false
}

func projectFinanceLedgerLines(out erpwire.Row, rawLines any) {
	lines := toRowSlice(rawLines)
	slices.SortStableFunc(lines, func(a, b map[string]any) int {
		return cmp.Compare(int64Value(a["line_no"]), int64Value(b["line_no"]))
	})

	codes := make([]string, 0, len(lines))
	var primaryName, fallbackName string
	var totalDebits, vatDebit, vatCredit, whtDebit, whtCredit int64

	for _, line := range lines {
		code := strings.TrimSpace(stringValue(line["account_code"]))
		if code != "" && !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
		if acct := matchingOrgRow(strings.TrimSpace(stringValue(line["org_id"])), line["gl_account"]); acct != nil {
			name := strings.TrimSpace(stringValue(acct["name_th"]))
			if name == "" {
				name = strings.TrimSpace(stringValue(acct["name_en"]))
			}
			kind := strings.TrimSpace(stringValue(acct["kind"]))
			if name != "" {
				if primaryName == "" && (kind == "income" || kind == "expense") {
					primaryName = name
				}
				if fallbackName == "" {
					fallbackName = name
				}
			}
		}
		debit := max(int64(0), int64Value(line["debit_satang"]))
		credit := max(int64(0), int64Value(line["credit_satang"]))
		totalDebits += debit
		// shortcut: VAT (1140/2130) and WHT (1150/2140) split applies only to the fixed Thai SME chart, upgrade when charts become editable
		switch code {
		case "1140", "2130":
			vatDebit += debit
			vatCredit += credit
		case "1150", "2140":
			whtDebit += debit
			whtCredit += credit
		}
	}

	if primaryName == "" {
		primaryName = fallbackName
	}
	accountLabel := strings.Join(codes, "/")
	if accountLabel != "" && primaryName != "" {
		accountLabel += " " + primaryName
	}

	vatSatang := min(totalDebits, max(vatDebit, vatCredit))
	whtSatang := min(totalDebits, max(whtDebit, whtCredit))
	totalSatang := totalDebits
	subtotalSatang := totalDebits - vatSatang
	netSatang := totalDebits - whtSatang

	updates := map[string]any{
		"account_code":    accountLabel,
		"subtotal_satang": subtotalSatang,
		"vat_satang":      vatSatang,
		"wht_satang":      whtSatang,
		"total_satang":    totalSatang,
		"net_satang":      netSatang,
	}
	for col, val := range updates {
		if _, selected := out[col]; selected {
			out[col] = val
		}
	}
}

func matchingOrgRow(orgID string, raw any) map[string]any {
	if orgID == "" {
		return nil
	}
	for _, item := range toRowSlice(raw) {
		if strings.TrimSpace(stringValue(item["org_id"])) == orgID {
			return item
		}
	}
	return nil
}

func toRowSlice(raw any) []map[string]any {
	switch typed := raw.(type) {
	case []any:
		out := make([]map[string]any, 0, len(typed))
		for _, item := range typed {
			if m := toRowMap(item); m != nil {
				out = append(out, m)
			}
		}
		return out
	case []erpwire.Row:
		out := make([]map[string]any, 0, len(typed))
		for _, item := range typed {
			if item != nil {
				out = append(out, map[string]any(item))
			}
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, 0, len(typed))
		for _, item := range typed {
			if item != nil {
				out = append(out, item)
			}
		}
		return out
	default:
		return nil
	}
}

func toRowMap(raw any) map[string]any {
	switch typed := raw.(type) {
	case map[string]any:
		return typed
	case erpwire.Row:
		return map[string]any(typed)
	default:
		return nil
	}
}
