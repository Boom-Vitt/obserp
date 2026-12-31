package main

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/google/uuid"
)

type ocrTemplateField struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Type  string `json:"type,omitempty"`
}
type ocrTemplate struct {
	ID          string             `json:"id,omitempty"`
	Name        string             `json:"name"`
	Description string             `json:"description,omitempty"`
	Fields      []ocrTemplateField `json:"fields"`
	Format      string             `json:"format"`
	Shared      bool               `json:"is_shared"`
	Builtin     bool               `json:"builtin,omitempty"`
}

var defaultOCRTemplates = []ocrTemplate{
	{ID: "invoice", Name: "Invoice", Format: "table", Builtin: true, Fields: []ocrTemplateField{{"invoice_no", "Invoice number", "text"}, {"vendor", "Vendor", "text"}, {"total", "Total", "number"}}},
	{ID: "purchase", Name: "Purchase order", Format: "table", Builtin: true, Fields: []ocrTemplateField{{"order_no", "Order number", "text"}, {"supplier", "Supplier", "text"}, {"quantity", "Quantity", "number"}}},
	{ID: "delivery", Name: "Delivery note", Format: "table", Builtin: true, Fields: []ocrTemplateField{{"tracking", "Tracking number", "text"}, {"destination", "Destination", "text"}, {"date", "Delivery date", "date"}}},
	{ID: "payment", Name: "หลักฐานการโอน", Format: "table", Builtin: true, Fields: []ocrTemplateField{{"bank", "ธนาคาร", "text"}, {"amount", "จำนวนเงิน", "number"}, {"reference", "เลขอ้างอิง", "text"}}},
}

var ocrKey = regexp.MustCompile(`^[\p{L}_][\p{L}\p{M}0-9_-]{0,63}$`)
var ocrNumericDate = regexp.MustCompile(`^[+-]?\p{Nd}+(?:\.\p{Nd}+)?(?:[Ee][+-]?\p{Nd}+)?$`)
var ocrMarkdownRule = regexp.MustCompile(`^:?-{3,}:?$`)

func (t *ocrTemplate) valid() bool {
	t.Name = strings.TrimSpace(t.Name)
	if t.Format == "" {
		t.Format = "table"
	}
	if t.Name == "" || utf8.RuneCountInString(t.Name) > 80 || utf8.RuneCountInString(t.Description) > 300 || len(t.Fields) < 1 || len(t.Fields) > 30 || (t.Format != "json" && t.Format != "table" && t.Format != "markdown") {
		return false
	}
	seen := map[string]bool{}
	for i := range t.Fields {
		f := &t.Fields[i]
		f.Label = strings.TrimSpace(f.Label)
		if !ocrKey.MatchString(f.Key) || seen[f.Key] || f.Label == "" || utf8.RuneCountInString(f.Label) > 120 || len(f.Type) > 32 {
			return false
		}
		seen[f.Key] = true
	}
	b, err := json.Marshal(t)
	return err == nil && phiguard.Do(phiguard.JSONReadings(string(b)), func() error { return nil }) == nil
}

func ocrTableCells(line, sep string) []string {
	if sep == "|" {
		line = strings.TrimSpace(line)
		if len(line) >= 2 && line[0] == '|' && line[len(line)-1] == '|' {
			line = line[1 : len(line)-1]
		}
	}
	if sep != "|" && strings.Contains(line, `"`) {
		r := csv.NewReader(strings.NewReader(line))
		r.Comma = rune(sep[0])
		cells, err := r.Read()
		if err != nil {
			return nil
		}
		return cells
	}
	return strings.Split(line, sep)
}

// Word can put a title before the table. Inspect one line at a time so a
// quoted field cannot make us re-read the rest of the document on every row.
func (t ocrTemplate) tableValues(text string) map[string]string {
	keys := map[string]string{}
	for _, f := range t.Fields {
		for _, name := range []string{strings.ToLower(f.Label), strings.ToLower(f.Key)} {
			if prev, exists := keys[name]; exists && prev != f.Key {
				keys[name] = ""
			} else {
				keys[name] = f.Key
			}
		}
	}
	for text = strings.Trim(text, "\r\n"); text != ""; {
		var line string
		line, text, _ = strings.Cut(text, "\n")
		i := strings.IndexAny(line, ",\t|")
		if i < 0 {
			continue
		}
		sep := line[i : i+1]
		columns := ocrTableCells(line, sep)
		seen := map[string]bool{}
		for j, col := range columns {
			columns[j] = strings.TrimSpace(col)
			if key, ok := keys[strings.ToLower(columns[j])]; ok {
				if key == "" || seen[key] {
					return map[string]string{}
				}
				seen[key] = true
			}
		}
		if len(seen) == 0 || len(columns) < 2 {
			continue
		}
		if len(seen) == 1 && len(columns) == 2 {
			// Consecutive label/value pairs have a known label on each line.
			next, _, _ := strings.Cut(strings.TrimLeft(text, "\r\n "), "\n")
			if next == "" {
				continue
			}
			if i := strings.IndexAny(next, ":：=\t|"); i >= 0 {
				key := keys[strings.ToLower(strings.TrimSpace(next[:i]))]
				if key != "" && !seen[key] {
					continue
				}
			}
		}
		if len(seen) != len(columns) {
			return map[string]string{}
		}
		return ocrTableRecord(columns, text, sep, keys)
	}
	return nil
}

func ocrTableRecord(columns []string, body, sep string, keys map[string]string) map[string]string {
	if rule, rest, more := strings.Cut(body, "\n"); more && sep == "|" {
		cells := ocrTableCells(rule, sep)
		if len(cells) != len(columns) {
			return map[string]string{}
		}
		for _, cell := range cells {
			if !ocrMarkdownRule.MatchString(strings.TrimSpace(cell)) {
				return map[string]string{}
			}
		}
		body = rest
	}
	if strings.ContainsAny(body, "\r\n") {
		return map[string]string{}
	}
	// datafactory.formatTableRows repeats the Excel header beside each value.
	excel := sep == "|" && strings.Contains(body, " · ")
	var cells []string
	if excel {
		cells = strings.Split(body, " · ")
	} else {
		cells = ocrTableCells(body, sep)
	}
	if len(cells) != len(columns) {
		return map[string]string{}
	}
	values := map[string]string{}
	for i, col := range columns {
		value := cells[i]
		if excel {
			var ok bool
			value, ok = strings.CutPrefix(value, col+": ")
			if !ok {
				return map[string]string{}
			}
		}
		value = strings.TrimSpace(value)
		// A repeated heading or a lone labelled Excel cell is not a data row.
		label := value
		if !excel && sep == "|" {
			label, _, _ = strings.Cut(value, ": ")
		}
		if _, heading := keys[strings.ToLower(label)]; heading || sep == "|" && ocrMarkdownRule.MatchString(value) {
			return map[string]string{}
		}
		values[strings.ToLower(col)] = value
	}
	return values
}

// Match only a complete line label or key. Keep source spelling, order and empty slots.
func ocrLineValues(text string) map[string]string {
	values := map[string]string{}
	for line := range strings.SplitSeq(text, "\n") {
		if i := strings.IndexAny(line, ":：=\t|"); i >= 0 {
			k := strings.ToLower(strings.TrimSpace(line[:i]))
			if values[k] == "" {
				values[k] = strings.TrimSpace(strings.TrimLeft(line[i:], ":：=\t|"))
			}
		}
	}
	return values
}

func (t ocrTemplate) extract(text string) []map[string]string {
	values := t.tableValues(text)
	table := values != nil
	if !table {
		values = ocrLineValues(text)
	}
	rows := make([]map[string]string, 0, len(t.Fields))
	for _, f := range t.Fields {
		v := values[strings.ToLower(f.Label)]
		if v == "" {
			v = values[strings.ToLower(f.Key)]
		}
		// A spreadsheet serial alone cannot establish a calendar date.
		if f.Type == "date" && ocrNumericDate.MatchString(v) {
			v = ""
		}
		row := map[string]string{"key": f.Key, "label": f.Label, "type": f.Type, "value": v}
		if table {
			row["source"] = "table"
		}
		rows = append(rows, row)
	}
	return rows
}

const ocrTemplatesPath = "/api/v2/ai/ocr/templates"

func (rt *daemonRuntime) handleOCRTemplates(w http.ResponseWriter, r *http.Request) {
	collection := r.URL.Path == ocrTemplatesPath
	if (collection && !rpcutil.RequireMethod(w, r, "GET", "POST")) || (!collection && !rpcutil.RequireMethod(w, r, "DELETE")) {
		return
	}
	now := rt.now()
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
	if !ok {
		return
	}
	if err := actor.AuthorizeModule("assistant", "access", now); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if rt.erpStore == nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	org := erpwire.Predicate{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}
	own := erpwire.Predicate{Column: "user_id", Op: erpwire.Equal, Value: actor.UserID()}
	shared := erpwire.Predicate{Column: "is_shared", Op: erpwire.Equal, Value: true}
	switch r.Method {
	case "GET":
		items := append([]ocrTemplate(nil), defaultOCRTemplates...)
		err := rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
			sel, err := tx.Select(ctx, erpwire.Select{Table: "ocr_templates", Columns: []string{"id", "name", "description", "fields_json", "output_format", "is_shared"}, Where: []erpwire.Predicate{org}, Any: [][]erpwire.Predicate{{own, shared}}, Order: []erpwire.Order{{Column: "name"}}, Limit: 500})
			if err != nil {
				return err
			}
			for _, row := range sel.Rows {
				item := ocrTemplate{ID: stringValue(row["id"]), Name: stringValue(row["name"]), Description: stringValue(row["description"]), Format: stringValue(row["output_format"]), Shared: row["is_shared"] == true}
				b, err := json.Marshal(row["fields_json"])
				if raw, ok := row["fields_json"].(string); ok {
					b = []byte(raw)
				}
				if err == nil && json.Unmarshal(b, &item.Fields) == nil && item.valid() {
					items = append(items, item)
				}
			}
			return nil
		})
		if err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		rpcutil.WriteJSON(w, 200, map[string]any{"items": items})
	case "POST":
		var item ocrTemplate
		if rpcutil.DecodeJSON(r, 32768, &item) != nil || item.ID != "" || item.Builtin || !item.valid() {
			rpcutil.WriteError(w, erpwire.ErrBadArguments)
			return
		}
		if err := actor.AuthorizeModule("assistant", "create", now); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		item.ID = uuid.NewString()
		fields, _ := json.Marshal(item.Fields)
		err := rt.erpStore.Write(ctx, actor, func(tx erpwire.WriteTx) error {
			_, err := tx.Insert(ctx, erpwire.Insert{Table: "ocr_templates", Rows: []erpwire.Row{{
				"id": item.ID, "org_id": actor.OrgID(), "user_id": actor.UserID(), "name": item.Name, "description": item.Description,
				"fields_json": json.RawMessage(fields), "output_format": item.Format, "is_shared": item.Shared,
			}}})
			return err
		})
		if err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		rpcutil.WriteJSON(w, 201, map[string]any{"item": item})
	case "DELETE":
		if actor.AuthorizeModule("assistant", "delete", now) != nil && actor.AuthorizeModule("assistant", "edit", now) != nil {
			rpcutil.WriteError(w, erpwire.ErrForbidden)
			return
		}
		id := strings.TrimPrefix(r.URL.Path, ocrTemplatesPath+"/")
		if uuid.Validate(id) != nil {
			rpcutil.WriteError(w, erpwire.ErrNotFound)
			return
		}
		err := rt.erpStore.Write(ctx, actor, func(tx erpwire.WriteTx) error {
			where := []erpwire.Predicate{org, {Column: "id", Op: erpwire.Equal, Value: id}}
			rows, err := tx.Delete(ctx, "ocr_templates", append(where, own), []string{"id"})
			if err == nil && len(rows) == 0 && (actor.Role() == erpwire.Owner || actor.Role() == erpwire.Admin) && actor.AuthorizeModule("assistant", "delete", now) == nil {
				rows, err = tx.Delete(ctx, "ocr_templates", append(where, shared), []string{"id"})
			}
			if err == nil && len(rows) == 0 {
				return erpwire.ErrNotFound
			}
			return err
		})
		if err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
