package dynorm

import (
	"slices"
	"sort"
	"strings"
)

// Predicate mirrors Odoo domain tuples [field, op, value] without unsafe SQL interpolation.
type Predicate struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value any    `json:"value,omitempty"`
}

// SearchRequest mirrors Odoo search_read with domain predicates, logical combination, sorting, pagination, and relation expansion.
type SearchRequest struct {
	ModelKey        string      `json:"model_key"`
	Domain          []Predicate `json:"domain,omitempty"`
	Logic           string      `json:"logic,omitempty"` // "and" (default) or "or"
	TargetRef       string      `json:"target_ref,omitempty"`
	IncludeArchived bool        `json:"include_archived,omitempty"`
	OrderBy         string      `json:"order_by,omitempty"`
	OrderDir        string      `json:"order_dir,omitempty"` // "asc" or "desc"
	Limit           int         `json:"limit,omitempty"`
	Offset          int         `json:"offset,omitempty"`
	Expand          bool        `json:"expand,omitempty"`
}

// SearchResult returns matched records alongside optional expanded many2one/many2many summaries.
type SearchResult struct {
	ModelKey string                       `json:"model_key"`
	Items    []Record                     `json:"items"`
	Total    int                          `json:"total"`
	HasMore  bool                         `json:"has_more"`
	Expanded map[string]map[string]Record `json:"expanded,omitempty"`
}

// GroupRequest mirrors Odoo read_group pivot aggregation on system/selection/boolean/relation keys with exact int64 totals.
type GroupRequest struct {
	ModelKey        string      `json:"model_key"`
	Domain          []Predicate `json:"domain,omitempty"`
	Logic           string      `json:"logic,omitempty"`
	GroupBy         string      `json:"group_by"`
	AggFields       []string    `json:"agg_fields,omitempty"`
	IncludeArchived bool        `json:"include_archived,omitempty"`
}

// GroupRow summarizes one pivot bucket using strictly integer satang/counts.
type GroupRow struct {
	Key   string           `json:"key"`
	Count int              `json:"count"`
	Sums  map[string]int64 `json:"sums,omitempty"`
	Mins  map[string]int64 `json:"mins,omitempty"`
	Maxs  map[string]int64 `json:"maxs,omitempty"`
}

// GroupResult holds grouped buckets and grand totals.
type GroupResult struct {
	ModelKey   string           `json:"model_key"`
	GroupBy    string           `json:"group_by"`
	Groups     []GroupRow       `json:"groups"`
	Totals     map[string]int64 `json:"totals,omitempty"`
	TotalCount int              `json:"total_count"`
}

var validOps = map[string]struct{}{
	"=": {}, "!=": {}, ">": {}, ">=": {}, "<": {}, "<=": {}, "ilike": {}, "in": {}, "not_in": {}, "is_null": {},
}

func lookupRecordFieldValue(r Record, field string) any {
	switch field {
	case "id":
		return r.ID
	case "state":
		return r.State
	case "target_ref":
		return r.TargetRef
	case "revision":
		return r.Revision
	case "created_at":
		return r.CreatedAt.UTC().Format("2006-01-02T15:04:05Z07:00")
	case "updated_at":
		return r.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z07:00")
	}
	if v, ok := r.Computed[field]; ok {
		return v
	}
	if v, ok := r.Data[field]; ok {
		return v
	}
	return nil
}

func validatePredicates(domain []Predicate, logic string) (string, error) {
	if len(domain) > 32 {
		return "", fail(ErrInvalid, "domain_too_large", "domain allows at most 32 predicates")
	}
	l := strings.ToLower(strings.TrimSpace(logic))
	if l == "" {
		l = "and"
	}
	if l != "and" && l != "or" {
		return "", fail(ErrInvalid, "invalid_logic", "logic must be and or or")
	}
	for _, p := range domain {
		if strings.TrimSpace(p.Field) == "" {
			return "", fail(ErrInvalid, "invalid_predicate", "predicate field is required")
		}
		if _, ok := validOps[p.Op]; !ok {
			return "", fail(ErrInvalid, "invalid_operator", "unsupported domain operator")
		}
	}
	return l, nil
}

func matchRecord(r Record, domain []Predicate, logic string, fields map[string]Field) bool {
	if len(domain) == 0 {
		return true
	}
	for _, p := range domain {
		hit := evalPredicate(r, p, fields[p.Field])
		if logic == "or" && hit {
			return true
		}
		if logic == "and" && !hit {
			return false
		}
	}
	return logic == "and"
}

func evalPredicate(r Record, p Predicate, f Field) bool {
	val := lookupRecordFieldValue(r, p.Field)
	if p.Op == "is_null" {
		wantNull, _ := p.Value.(bool)
		isNull := val == nil || val == ""
		if p.Value == nil {
			wantNull = true
		}
		return isNull == wantNull
	}
	if val == nil {
		return p.Op == "!=" || p.Op == "not_in"
	}

	if f.FieldType == FieldMany2Many {
		ids := toStringSlice(val)
		switch p.Op {
		case "=":
			s, ok := asStringScalar(p.Value)
			return ok && slices.Contains(ids, s)
		case "!=":
			s, ok := asStringScalar(p.Value)
			return ok && !slices.Contains(ids, s)
		case "in":
			wants := toStringSlice(p.Value)
			for _, id := range ids {
				if slices.Contains(wants, id) {
					return true
				}
			}
			return false
		case "not_in":
			wants := toStringSlice(p.Value)
			for _, id := range ids {
				if slices.Contains(wants, id) {
					return false
				}
			}
			return true
		case "ilike":
			needle, ok := asStringScalar(p.Value)
			if !ok {
				return false
			}
			needle = strings.ToLower(needle)
			for _, id := range ids {
				if strings.Contains(strings.ToLower(id), needle) {
					return true
				}
			}
			return false
		default:
			return false
		}
	}

	if p.Op == "in" || p.Op == "not_in" {
		hit := valueInList(val, p.Value)
		if p.Op == "not_in" {
			return !hit
		}
		return hit
	}

	if p.Op == "ilike" {
		ls, ok1 := asStringScalar(val)
		rs, ok2 := asStringScalar(p.Value)
		return ok1 && ok2 && strings.Contains(strings.ToLower(ls), strings.ToLower(rs))
	}

	cmp, ok := compareScalars(val, p.Value)
	if !ok {
		return false
	}
	switch p.Op {
	case "=":
		return cmp == 0
	case "!=":
		return cmp != 0
	case ">":
		return cmp > 0
	case ">=":
		return cmp >= 0
	case "<":
		return cmp < 0
	case "<=":
		return cmp <= 0
	default:
		return false
	}
}

func asStringScalar(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case bool:
		if x {
			return "true", true
		}
		return "false", true
	default:
		return "", false
	}
}

func toStringSlice(v any) []string {
	switch xs := v.(type) {
	case []string:
		return xs
	case []any:
		out := make([]string, 0, len(xs))
		for _, item := range xs {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func valueInList(val any, list any) bool {
	xs, ok := list.([]any)
	if !ok {
		if ss, ok2 := list.([]string); ok2 {
			for _, item := range ss {
				if cmp, ok3 := compareScalars(val, item); ok3 && cmp == 0 {
					return true
				}
			}
		}
		return false
	}
	for _, item := range xs {
		if cmp, ok2 := compareScalars(val, item); ok2 && cmp == 0 {
			return true
		}
	}
	return false
}

func compareScalars(a, b any) (int, bool) {
	if an, errA := coerceExactInt64(a); errA == nil {
		if bn, errB := coerceExactInt64(b); errB == nil {
			switch {
			case an < bn:
				return -1, true
			case an > bn:
				return 1, true
			default:
				return 0, true
			}
		}
		return 0, false
	}
	if ab, okA := a.(bool); okA {
		if bb, okB := b.(bool); okB {
			switch {
			case !ab && bb:
				return -1, true
			case ab && !bb:
				return 1, true
			default:
				return 0, true
			}
		}
		return 0, false
	}
	as, okA := asStringScalar(a)
	bs, okB := asStringScalar(b)
	if okA && okB {
		return strings.Compare(as, bs), true
	}
	return 0, false
}

func filterAndSortRecords(records []Record, fields []Field, req SearchRequest) ([]Record, int, bool, error) {
	logic, err := validatePredicates(req.Domain, req.Logic)
	if err != nil {
		return nil, 0, false, err
	}
	fieldMap := make(map[string]Field, len(fields))
	for _, f := range fields {
		fieldMap[f.FieldKey] = f
	}
	targetFilter := strings.TrimSpace(req.TargetRef)
	matched := make([]Record, 0, len(records))
	for _, r := range records {
		if !req.IncludeArchived && r.ArchivedAt != nil {
			continue
		}
		if targetFilter != "" && r.TargetRef != targetFilter {
			continue
		}
		if matchRecord(r, req.Domain, logic, fieldMap) {
			matched = append(matched, r)
		}
	}

	orderBy := strings.TrimSpace(req.OrderBy)
	if orderBy == "" {
		orderBy = "updated_at"
	}
	desc := !strings.EqualFold(strings.TrimSpace(req.OrderDir), "asc")
	sort.SliceStable(matched, func(i, j int) bool {
		va := lookupRecordFieldValue(matched[i], orderBy)
		vb := lookupRecordFieldValue(matched[j], orderBy)
		if va == nil && vb == nil {
			return matched[i].ID < matched[j].ID
		}
		if va == nil {
			return !desc
		}
		if vb == nil {
			return desc
		}
		cmp, ok := compareScalars(va, vb)
		if !ok || cmp == 0 {
			return matched[i].ID < matched[j].ID
		}
		if desc {
			return cmp > 0
		}
		return cmp < 0
	})

	total := len(matched)
	limit := req.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := req.Offset
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return []Record{}, total, false, nil
	}
	end := offset + limit
	hasMore := false
	if end < total {
		hasMore = true
	} else {
		end = total
	}
	return matched[offset:end], total, hasMore, nil
}

func groupRecordsSlice(records []Record, fields []Field, req GroupRequest) (GroupResult, error) {
	logic, err := validatePredicates(req.Domain, req.Logic)
	if err != nil {
		return GroupResult{}, err
	}
	groupBy := strings.TrimSpace(req.GroupBy)
	if groupBy == "" {
		return GroupResult{}, fail(ErrInvalid, "invalid_group_by", "group_by is required")
	}
	fieldMap := make(map[string]Field, len(fields))
	for _, f := range fields {
		if f.ArchivedAt == nil {
			fieldMap[f.FieldKey] = f
		}
	}
	aggFields := make([]string, 0, len(req.AggFields))
	for _, af := range req.AggFields {
		af = strings.TrimSpace(af)
		if af == "" {
			continue
		}
		f, ok := fieldMap[af]
		if !ok || !isNumericFieldType(f.FieldType) {
			return GroupResult{}, fail(ErrInvalid, "invalid_agg_field", "agg_fields must reference numeric or computed fields on the model")
		}
		if !slices.Contains(aggFields, af) {
			aggFields = append(aggFields, af)
		}
	}

	buckets := make(map[string]*GroupRow)
	totals := make(map[string]int64, len(aggFields))
	for _, af := range aggFields {
		totals[af] = 0
	}
	totalCount := 0

	for _, r := range records {
		if !req.IncludeArchived && r.ArchivedAt != nil {
			continue
		}
		if !matchRecord(r, req.Domain, logic, fieldMap) {
			continue
		}
		totalCount++
		rawKey := lookupRecordFieldValue(r, groupBy)
		key := "(unset)"
		switch x := rawKey.(type) {
		case string:
			if strings.TrimSpace(x) != "" {
				key = x
			}
		case bool:
			if x {
				key = "true"
			} else {
				key = "false"
			}
		case int64:
			key = formatInt64Key(x)
		case int:
			key = formatInt64Key(int64(x))
		}
		row := buckets[key]
		if row == nil {
			row = &GroupRow{Key: key}
			if len(aggFields) > 0 {
				row.Sums = make(map[string]int64, len(aggFields))
				row.Mins = make(map[string]int64, len(aggFields))
				row.Maxs = make(map[string]int64, len(aggFields))
			}
			buckets[key] = row
		}
		firstInBucket := row.Count == 0
		row.Count++
		for _, af := range aggFields {
			n, err := coerceExactInt64(lookupRecordFieldValue(r, af))
			if err != nil {
				n = 0
			}
			if sum, sErr := checkSafeInt64(row.Sums[af] + n); sErr == nil {
				row.Sums[af] = sum
			}
			if tot, tErr := checkSafeInt64(totals[af] + n); tErr == nil {
				totals[af] = tot
			}
			if firstInBucket || n < row.Mins[af] {
				row.Mins[af] = n
			}
			if firstInBucket || n > row.Maxs[af] {
				row.Maxs[af] = n
			}
		}
	}

	groups := make([]GroupRow, 0, len(buckets))
	for _, g := range buckets {
		groups = append(groups, *g)
	}
	sort.Slice(groups, func(i, j int) bool {
		return groups[i].Key < groups[j].Key
	})

	res := GroupResult{
		ModelKey:   req.ModelKey,
		GroupBy:    groupBy,
		Groups:     groups,
		TotalCount: totalCount,
	}
	if len(aggFields) > 0 {
		res.Totals = totals
	}
	return res, nil
}

func formatInt64Key(v int64) string {
	return strings.TrimSpace(func() string {
		if v == 0 {
			return "0"
		}
		neg := v < 0
		if neg {
			v = -v
		}
		var buf [20]byte
		pos := len(buf)
		for v > 0 {
			pos--
			buf[pos] = byte('0' + v%10)
			v /= 10
		}
		if neg {
			pos--
			buf[pos] = '-'
		}
		return string(buf[pos:])
	}())
}
