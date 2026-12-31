package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type memDataFactoryRun struct {
	ID         string           `json:"id"`
	OrgID      string           `json:"-"`
	Dataset    string           `json:"dataset"`
	Parser     string           `json:"parser"`
	FileName   string           `json:"file_name,omitempty"`
	FileSHA256 string           `json:"file_sha256"`
	FileBytes  int64            `json:"file_bytes"`
	BatchID    *string          `json:"batch_id"`
	Counts     map[string]int   `json:"counts"`
	State      string           `json:"state"`
	Status     string           `json:"status"`
	Rows       []map[string]any `json:"-"`
	Undo       map[string]any   `json:"undo,omitempty"`
	CreatedBy  string           `json:"created_by"`
	CreatedAt  string           `json:"created_at"`
	RevertedBy *string          `json:"reverted_by,omitempty"`
	RevertedAt *string          `json:"reverted_at,omitempty"`
	UndoLog    []map[string]any `json:"-"`
}

var (
	dfValidDatasets = []string{"gl_account", "vendor", "product", "opening_balance", "open_ar", "open_ap", "stock_on_hand", "ocr_document", "chat_message"}
	dfValidParsers  = []string{"csv", "xlsx", "ocr_review", "chat_json", "chat_text"}
	dfPIIFields     = map[string]map[string]bool{
		"vendor":       {"name": true, "tax_id": true, "email": true, "phone": true, "address": true},
		"open_ar":      {"party_key": true},
		"open_ap":      {"party_key": true},
		"ocr_document": {"vendor": true, "description": true},
		"chat_message": {"author": true, "text": true},
	}
	dfPIIModeledSegment = map[string]bool{
		"open_ar": true, "open_ap": true, "ocr_document": true, "chat_message": true,
	}
)

// canAccessDataFactoryLineage gates /api/v2/data-factory/* on the same platform/import right
// as the /data-factory page (owner, admin, technology_ops, or an explicit import:access grant
// beyond the legacy member baseline).
func canAccessDataFactoryLineage(actor erpwire.Actor) bool {
	if isInboxStaffRole(actor.Role()) {
		return true
	}
	if slices.Contains(actor.Access().Roles, "technology_ops") {
		return true
	}
	return actor.HoldsModuleBeyond("import", string(erpwire.Member))
}

func (rt *daemonRuntime) requireDataFactoryLineageAccess(w http.ResponseWriter, r *http.Request, now time.Time) (context.Context, erpwire.Actor, bool) {
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
	if !ok {
		return nil, erpwire.Actor{}, false
	}
	if !canAccessDataFactoryLineage(actor) {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{
			"error":   "forbidden",
			"message": "Data Factory import access requires an owner, admin, platform operator, or import role.",
		})
		return nil, erpwire.Actor{}, false
	}
	return ctx, actor, true
}

func (rt *daemonRuntime) handleDataFactoryRuns(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	now := rt.now().UTC()
	ctx, actor, ok := rt.requireDataFactoryLineageAccess(w, r, now)
	if !ok {
		return
	}
	isStaff := isInboxStaffRole(actor.Role())
	raw, err := rt.execDataFactory(ctx, r, actor, "list", map[string]any{}, true)
	if err != nil {
		writeDataFactoryError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"runs":`))
	if len(raw) == 0 {
		_, _ = w.Write([]byte("[]"))
	} else {
		_, _ = w.Write(raw)
	}
	_, _ = fmt.Fprintf(w, `,"can_manage":%t}`, isStaff)
}

func (rt *daemonRuntime) handleDataFactoryDataset(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	now := rt.now().UTC()
	ctx, actor, ok := rt.requireDataFactoryLineageAccess(w, r, now)
	if !ok {
		return
	}
	isStaff := isInboxStaffRole(actor.Role())
	includePII := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("include_pii")), "true") || r.URL.Query().Get("include_pii") == "1"
	if includePII && !isStaff {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{
			"error":   "forbidden",
			"message": "Your role cannot include personal data.",
		})
		return
	}
	raw, err := rt.execDataFactory(ctx, r, actor, "dataset", map[string]any{"include_pii": includePII}, true)
	if err != nil {
		writeDataFactoryError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (rt *daemonRuntime) handleDataFactoryCommand(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	now := rt.now().UTC()
	ctx, actor, ok := rt.requireDataFactoryLineageAccess(w, r, now)
	if !ok {
		return
	}
	var req struct {
		Command string         `json:"command"`
		Data    map[string]any `json:"data"`
	}
	if err := rpcutil.DecodeJSON(r, 8*1024*1024, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	cmd := strings.ToLower(strings.TrimSpace(req.Command))
	if !slices.Contains([]string{"list", "keys", "dataset", "export", "lineage", "record", "undo"}, cmd) {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{
			"error":   "invalid_command",
			"message": "Invalid Data Factory command.",
		})
		return
	}
	isStaff := isInboxStaffRole(actor.Role())
	if slices.Contains([]string{"keys", "lineage", "record", "undo"}, cmd) && !isStaff {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{
			"error":   "forbidden",
			"message": "Owner or admin access is required for Data Factory lineage and modifications.",
		})
		return
	}
	data := req.Data
	if data == nil {
		data = map[string]any{}
	}
	if cmd == "dataset" || cmd == "export" {
		if wantPII, _ := data["include_pii"].(bool); wantPII && !isStaff {
			rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{
				"error":   "forbidden",
				"message": "Your role cannot include personal data.",
			})
			return
		}
	}
	readOnly := cmd == "list" || cmd == "keys" || cmd == "dataset" || cmd == "lineage"
	raw, err := rt.execDataFactory(ctx, r, actor, cmd, data, readOnly)
	if err != nil {
		writeDataFactoryError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func writeDataFactoryError(w http.ResponseWriter, err error) {
	if errors.Is(err, phiguard.ErrBlocked) {
		rpcutil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{
			"error":   "patient_data_blocked",
			"message": "ไฟล์หรือแถวนี้มีข้อมูลระบุตัวผู้ป่วย จึงไม่ได้บันทึก ลบเลขหรือชื่อผู้ป่วยออกแล้วลองใหม่",
		})
		return
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		if pgErr.Code == "42501" {
			rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{
				"error":   "forbidden",
				"message": pgErr.Message,
			})
			return
		}
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{
			"error":   "data_factory_error",
			"message": pgErr.Message,
		})
		return
	}
	msg := err.Error()
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "required") || strings.Contains(lower, "cannot include") {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{
			"error":   "forbidden",
			"message": msg,
		})
		return
	}
	if strings.Contains(lower, "not found") {
		rpcutil.WriteJSON(w, http.StatusNotFound, map[string]string{
			"error":   "not_found",
			"message": msg,
		})
		return
	}
	rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{
		"error":   "data_factory_error",
		"message": msg,
	})
}

func (rt *daemonRuntime) execDataFactory(ctx context.Context, r *http.Request, actor erpwire.Actor, cmd string, data map[string]any, readOnly bool) ([]byte, error) {
	if rt.appPool != nil {
		payloadBytes, err := json.Marshal(data)
		if err != nil {
			return nil, err
		}
		var out string
		err = rt.withInboxAuthTx(ctx, r, actor, readOnly, func(tx pgx.Tx) error {
			return phiguard.QueryRowPG(
				ctx, tx,
				`SELECT public.data_factory($1::uuid, $2, $3::jsonb)::text`,
				actor.OrgID(), cmd, string(payloadBytes),
			).Scan(&out)
		})
		if err != nil {
			return nil, err
		}
		return []byte(out), nil
	}
	return rt.execMemoryDataFactory(actor, cmd, data)
}

func dfModelRow(dataset string, cleaned map[string]any) map[string]any {
	if cleaned == nil {
		return nil
	}
	modeled := map[string]any{}
	switch dataset {
	case "ocr_document":
		if v := stringValue(cleaned["document_date"]); v != "" {
			modeled["on"] = v
		}
		if amt, ok := dfInt64(cleaned["total_satang"]); ok {
			modeled["amount_satang"] = amt
		}
		if seg := stringValue(cleaned["vendor"]); seg != "" {
			modeled["segment"] = seg
		}
		if ref := stringValue(cleaned["document_number"]); ref != "" {
			modeled["ref"] = ref
		}
	case "chat_message":
		if v := stringValue(cleaned["sent_at"]); len(v) >= 10 {
			modeled["on"] = v[:10]
		}
		if seg := stringValue(cleaned["author"]); seg != "" {
			modeled["segment"] = seg
		}
	case "open_ar", "open_ap":
		if v := stringValue(cleaned["document_date"]); v != "" {
			modeled["on"] = v
		}
		if amt, ok := dfInt64(cleaned["open_satang"]); ok {
			modeled["amount_satang"] = amt
		}
		if seg := stringValue(cleaned["party_key"]); seg != "" {
			modeled["segment"] = seg
		}
		if ref := stringValue(cleaned["source_key"]); ref != "" {
			modeled["ref"] = ref
		}
	default:
		if ref := stringValue(cleaned["source_key"]); ref != "" {
			modeled["ref"] = ref
		} else if ref := stringValue(cleaned["code"]); ref != "" {
			modeled["ref"] = ref
		}
		if amt, ok := dfInt64(cleaned["value_satang"]); ok {
			modeled["amount_satang"] = amt
		} else if amt, ok := dfInt64(cleaned["list_price_satang"]); ok {
			modeled["amount_satang"] = amt
		}
	}
	return modeled
}

func dfInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	case float64:
		return int64(n), true
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	default:
		return 0, false
	}
}

func dfDatasetFields(dataset string, includePII bool) []map[string]any {
	piiSet := dfPIIFields[dataset]
	var fields []string
	switch dataset {
	case "ocr_document":
		fields = []string{"document_date", "vendor", "document_number", "description", "subtotal_satang", "vat_satang", "total_satang"}
	case "chat_message":
		fields = []string{"sent_at", "author", "text"}
	default:
		fields = []string{"source_key", "name"}
	}
	out := make([]map[string]any, 0, len(fields))
	for _, f := range fields {
		isPII := piiSet[f]
		cls := "internal"
		if isPII {
			cls = "personal"
		}
		out = append(out, map[string]any{
			"field":          f,
			"kind":           "text",
			"classification": cls,
			"pii":            isPII,
			"included":       includePII || !isPII,
		})
	}
	return out
}

func (rt *daemonRuntime) execMemoryDataFactory(actor erpwire.Actor, cmd string, data map[string]any) ([]byte, error) {
	rt.dataFactoryMu.Lock()
	defer rt.dataFactoryMu.Unlock()

	orgID := actor.OrgID()
	isStaff := isInboxStaffRole(actor.Role())
	nowISO := rt.now().UTC().Format(time.RFC3339)

	switch cmd {
	case "list":
		out := make([]map[string]any, 0)
		for i := len(rt.dataFactoryRuns) - 1; i >= 0; i-- {
			run := rt.dataFactoryRuns[i]
			if run.OrgID != orgID {
				continue
			}
			item := map[string]any{
				"id":          run.ID,
				"dataset":     run.Dataset,
				"parser":      run.Parser,
				"file_sha256": run.FileSHA256,
				"file_bytes":  run.FileBytes,
				"batch_id":    run.BatchID,
				"counts":      run.Counts,
				"created_at":  run.CreatedAt,
				"reverted_at": run.RevertedAt,
				"status":      run.Status,
			}
			if isStaff {
				item["file_name"] = run.FileName
			}
			out = append(out, item)
		}
		return json.Marshal(out)

	case "keys":
		dataset := stringValue(data["dataset"])
		seen := map[string]bool{}
		keys := make([]string, 0)
		for _, run := range rt.dataFactoryRuns {
			if run.OrgID != orgID || run.Dataset != dataset || run.State == "reverted" {
				continue
			}
			for _, row := range run.Rows {
				if _, ok := row["cleaned"].(map[string]any); ok {
					k := stringValue(row["key"])
					if k != "" && !seen[k] {
						seen[k] = true
						keys = append(keys, k)
					}
				}
			}
		}
		return json.Marshal(keys)

	case "dataset", "export":
		includePII, _ := data["include_pii"].(bool)
		if includePII && !isStaff {
			return nil, errors.New("Your role cannot include personal data")
		}
		filterRuns := map[string]bool{}
		if rawIDs, ok := data["runs"].([]any); ok {
			for _, x := range rawIDs {
				if s := stringValue(x); s != "" {
					filterRuns[s] = true
				}
			}
		}
		runsOut := make([]map[string]any, 0)
		rowsOut := make([]map[string]any, 0)
		fieldsOut := map[string]any{}
		for _, run := range rt.dataFactoryRuns {
			if run.OrgID != orgID || run.State == "reverted" {
				continue
			}
			if len(filterRuns) > 0 && !filterRuns[run.ID] {
				continue
			}
			if _, ok := fieldsOut[run.Dataset]; !ok {
				fieldsOut[run.Dataset] = dfDatasetFields(run.Dataset, includePII)
			}
			runMeta := map[string]any{
				"id":          run.ID,
				"dataset":     run.Dataset,
				"parser":      run.Parser,
				"file_sha256": run.FileSHA256,
				"file_bytes":  run.FileBytes,
				"batch_id":    run.BatchID,
				"counts":      run.Counts,
				"created_at":  run.CreatedAt,
			}
			if includePII {
				runMeta["file_name"] = run.FileName
			}
			runsOut = append(runsOut, runMeta)
			piiFields := dfPIIFields[run.Dataset]
			for _, row := range run.Rows {
				cleaned, ok := row["cleaned"].(map[string]any)
				if !ok || cleaned == nil {
					continue
				}
				dataCopy := map[string]any{}
				for k, v := range cleaned {
					if !includePII && piiFields[k] {
						continue
					}
					dataCopy[k] = v
				}
				modCopy := map[string]any{}
				if mod, ok := row["modeled"].(map[string]any); ok {
					for k, v := range mod {
						if !includePII && k == "segment" && dfPIIModeledSegment[run.Dataset] {
							continue
						}
						modCopy[k] = v
					}
				}
				rowsOut = append(rowsOut, map[string]any{
					"run":     run.ID,
					"row":     row["row"],
					"dataset": run.Dataset,
					"data":    dataCopy,
					"modeled": modCopy,
				})
			}
		}
		return json.Marshal(map[string]any{
			"generated_at": nowISO,
			"include_pii":  includePII,
			"truncated":    false,
			"runs":         runsOut,
			"fields":       fieldsOut,
			"rows":         rowsOut,
		})

	case "lineage":
		runID := stringValue(data["id"])
		for _, run := range rt.dataFactoryRuns {
			if run.OrgID == orgID && run.ID == runID {
				return json.Marshal(map[string]any{
					"offset": 0,
					"run": map[string]any{
						"id":          run.ID,
						"dataset":     run.Dataset,
						"parser":      run.Parser,
						"file_name":   run.FileName,
						"file_sha256": run.FileSHA256,
						"file_bytes":  run.FileBytes,
						"batch_id":    run.BatchID,
						"counts":      run.Counts,
						"created_at":  run.CreatedAt,
						"created_by":  run.CreatedBy,
						"reverted_at": run.RevertedAt,
						"reverted_by": run.RevertedBy,
						"undo":        run.Undo,
						"status":      run.Status,
					},
					"fields":   dfDatasetFields(run.Dataset, true),
					"total":    len(run.Rows),
					"rows":     run.Rows,
					"undo_log": run.UndoLog,
				})
			}
		}
		return nil, errors.New("Data Factory run not found")

	case "undo":
		runID := stringValue(data["id"])
		for i := range rt.dataFactoryRuns {
			run := &rt.dataFactoryRuns[i]
			if run.OrgID == orgID && run.ID == runID {
				if run.State == "reverted" {
					return json.Marshal(map[string]any{"id": run.ID, "state": "reverted", "undo": run.Undo})
				}
				undoRes := map[string]any{"excluded_rows": run.Counts["cleaned"]}
				revBy := actor.UserID()
				run.State = "reverted"
				run.Status = "reverted"
				run.RevertedAt = &nowISO
				run.RevertedBy = &revBy
				run.Undo = undoRes
				run.UndoLog = append(run.UndoLog, map[string]any{
					"at": nowISO, "action": "data_factory_reverted", "summary": "Reverted a Data Factory run", "actor": actor.UserID(),
				})
				return json.Marshal(map[string]any{"id": run.ID, "state": "reverted", "undo": undoRes})
			}
		}
		return nil, errors.New("Data Factory run not found")

	case "record":
		dataset := stringValue(data["dataset"])
		parser := stringValue(data["parser"])
		if !slices.Contains(dfValidDatasets, dataset) || !slices.Contains(dfValidParsers, parser) {
			return nil, errors.New("Supply a valid dataset and parser")
		}
		fileMap, _ := data["file"].(map[string]any)
		fileName := strings.TrimSpace(stringValue(fileMap["name"]))
		if fileName == "" || len(fileName) > 255 {
			return nil, errors.New("Supply a valid file name")
		}
		rawRows, ok := data["rows"].([]any)
		if !ok || len(rawRows) == 0 || len(rawRows) > 5000 {
			return nil, errors.New("Supply 1 to 5000 rows")
		}
		fileSHA := stringValue(fileMap["sha256"])
		var screenedSHA any = fileSHA
		if len(fileSHA) != 64 {
			sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d:%d", dataset, fileName, len(rawRows), rt.now().UnixNano())))
			fileSHA = hex.EncodeToString(sum[:])
			screenedSHA = phiguard.OpaqueText(fileSHA) // server-made digest; caller-supplied sha256 stays screened (r8)
		}
		fileBytes, _ := dfInt64(fileMap["bytes"])

		priorKeys := map[string]string{}
		for _, prev := range rt.dataFactoryRuns {
			if prev.OrgID != orgID || prev.Dataset != dataset || prev.State == "reverted" {
				continue
			}
			for _, pr := range prev.Rows {
				if _, hasCleaned := pr["cleaned"].(map[string]any); hasCleaned {
					if k := stringValue(pr["key"]); k != "" {
						if _, exists := priorKeys[k]; !exists {
							priorKeys[k] = prev.ID
						}
					}
				}
			}
		}

		seenInFile := map[string]bool{}
		elements := make([]map[string]any, 0, len(rawRows))
		cleanedCount, rejectedCount, dupCount, patientCount := 0, 0, 0, 0
		for _, item := range rawRows {
			rm, ok := item.(map[string]any)
			if !ok {
				return nil, errors.New("Invalid row object")
			}
			// Free-text parsers carry OCR and chat text; a row with a patient identifier is dropped, only counted.
			if parser == "ocr_review" || parser == "chat_json" || parser == "chat_text" {
				if txt, _ := json.Marshal([]any{rm["raw"], rm["cleaned"]}); phiguard.Check(phiguard.Field{Name: "row", Text: string(txt)}) != nil {
					patientCount++
					continue
				}
			}
			rowNo, ok := dfInt64(rm["row"])
			if !ok {
				return nil, errors.New("Each row needs a numeric row number")
			}
			key := stringValue(rm["key"])
			rawVal := rm["raw"]
			cleaned, hasCleaned := rm["cleaned"].(map[string]any)
			var issues []string
			if rawIss, ok := rm["issues"].([]any); ok {
				for _, x := range rawIss {
					if s := stringValue(x); s != "" {
						issues = append(issues, s)
					}
				}
			}
			var modeled map[string]any
			if !hasCleaned || cleaned == nil {
				rejectedCount++
				cleaned = nil
			} else if priorRun, dup := priorKeys[key]; key != "" && dup {
				dupCount++
				issues = append(issues, fmt.Sprintf("Already imported in run %s.", priorRun))
				cleaned = nil
			} else if key != "" && seenInFile[key] {
				dupCount++
				issues = append(issues, "Repeated earlier in this file.")
				cleaned = nil
			} else {
				if key != "" {
					seenInFile[key] = true
				}
				cleanedCount++
				modeled = dfModelRow(dataset, cleaned)
			}
			if issues == nil {
				issues = []string{}
			}
			elements = append(elements, map[string]any{
				"row":     rowNo,
				"key":     key,
				"raw":     rawVal,
				"cleaned": cleaned,
				"issues":  issues,
				"modeled": modeled,
			})
		}
		counts := map[string]int{
			"raw":          len(elements),
			"cleaned":      cleanedCount,
			"rejected":     rejectedCount,
			"duplicates":   dupCount,
			"patient_data": patientCount,
		}
		run := memDataFactoryRun{
			ID:         uuid.NewString(),
			OrgID:      orgID,
			Dataset:    dataset,
			Parser:     parser,
			FileName:   fileName,
			FileSHA256: fileSHA,
			FileBytes:  fileBytes,
			Counts:     counts,
			State:      "imported",
			Status:     "imported",
			Rows:       elements,
			CreatedBy:  actor.UserID(),
			CreatedAt:  nowISO,
			UndoLog: []map[string]any{
				{"at": nowISO, "action": "data_factory_recorded", "summary": "Recorded a Data Factory run", "actor": actor.UserID()},
			},
		}
		// the same gate as the PG path: file name and digest as sent, keys and every stored row
		stored, err := json.Marshal(elements)
		if err != nil {
			return nil, err
		}
		if err := phiguard.ScreenRow(fileName, screenedSHA, string(stored)); err != nil {
			return nil, err
		}
		rt.dataFactoryRuns = append(rt.dataFactoryRuns, run)
		return json.Marshal(map[string]any{
			"id":     run.ID,
			"state":  run.State,
			"counts": run.Counts,
		})
	}
	return nil, errors.New("Invalid Data Factory command")
}
