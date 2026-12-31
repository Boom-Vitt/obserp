package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	eventTable    = "workflow_telemetry_events"
	baselineTable = "workflow_baselines"
	feedbackTable = "ai_micro_feedback"
	surveyTable   = "user_satisfaction_surveys"
	backlogTable  = "optimization_backlog_items"
	surveyPeriod  = 14 * 24 * time.Hour
)

func defaultWorkflows() []erpwire.Row {
	return []erpwire.Row{
		{"workflow_key": "erp_report_lookup", "label_th": "ค้นหารายงาน", "label_en": "ERP report lookup", "baseline_p50_sec": 120, "baseline_clicks": 8, "source_kind": "industry_estimate", "sample_count": 0},
		{"workflow_key": "kb_policy_lookup", "label_th": "ค้นหานโยบาย", "label_en": "Policy lookup", "baseline_p50_sec": 180, "baseline_clicks": 7, "source_kind": "industry_estimate", "sample_count": 0},
		{"workflow_key": "doc_ocr_entry", "label_th": "บันทึกเอกสาร", "label_en": "Document entry", "baseline_p50_sec": 300, "baseline_clicks": 15, "source_kind": "industry_estimate", "sample_count": 0},
		{"workflow_key": "voice_to_kb", "label_th": "บันทึกเสียงเป็นบทความ", "label_en": "Voice to knowledge", "baseline_p50_sec": 600, "baseline_clicks": 12, "source_kind": "industry_estimate", "sample_count": 0},
		{"workflow_key": "expense_or_leave_submit", "label_th": "ส่งคำขอเบิกหรือลา", "label_en": "Expense or leave request", "baseline_p50_sec": 240, "baseline_clicks": 12, "source_kind": "industry_estimate", "sample_count": 0},
		{"workflow_key": "approval_decision", "label_th": "พิจารณาอนุมัติ", "label_en": "Approval decision", "baseline_p50_sec": 120, "baseline_clicks": 6, "source_kind": "industry_estimate", "sample_count": 0},
		{"workflow_key": "helpdesk_resolve", "label_th": "แก้ปัญหาผู้ใช้", "label_en": "Helpdesk resolution", "baseline_p50_sec": 900, "baseline_clicks": 18, "source_kind": "industry_estimate", "sample_count": 0},
		{"workflow_key": "object_check", "label_th": "ตรวจสอบวัตถุ", "label_en": "Object check", "baseline_p50_sec": 90, "baseline_clicks": 5, "source_kind": "industry_estimate", "sample_count": 0},
	}
}

func knownWorkflow(key string) bool {
	return slices.ContainsFunc(defaultWorkflows(), func(b erpwire.Row) bool { return b["workflow_key"] == key })
}

func (rt *daemonRuntime) handleSpeedFeedback(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		now := nowFn().UTC()
		ctx, a, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
		if !ok {
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/api/v2/ai/")
		manage := !a.Auditor() && hasRoleGovernance(a)
		report := path == "analytics/speed" || path == "analytics/baselines" || path == "feedback/summary"
		canReport := manage || r.Method == http.MethodGet && execReader(a)
		if report && !canReport || strings.HasPrefix(path, "feedback/backlog/") && !manage || a.Auditor() && r.Method != http.MethodGet {
			rpcutil.WriteError(w, erpwire.ErrForbidden)
			return
		}
		days, _ := strconv.Atoi(r.URL.Query().Get("days"))
		if days <= 0 {
			days = 30
		}
		days = min(days, 365)
		recent := erpwire.Predicate{Column: "created_at", Op: erpwire.GreaterEqual, Value: now.AddDate(0, 0, -days).Format(time.RFC3339Nano)}
		switch {
		case path == "analytics/events" && r.Method == "POST":
			rt.addWorkflowEvent(ctx, w, r, a)
		case path == "analytics/baselines" && r.Method == "GET":
			rows, e := rt.factoryList(ctx, a, baselineTable)
			factoryReply(w, 200, erpwire.Row{"items": rows}, e)
		case path == "analytics/baselines" && r.Method == "PUT":
			rt.setWorkflowBaseline(ctx, w, r, a)
		case path == "analytics/speed" && r.Method == "GET":
			baselines, e := rt.factoryList(ctx, a, baselineTable)
			if e != nil {
				rpcutil.WriteError(w, e)
				return
			}
			events, e := rt.factoryList(ctx, a, eventTable, recent)
			if e != nil {
				rpcutil.WriteError(w, e)
				return
			}
			rpcutil.WriteJSON(w, 200, speedReport(days, baselines, events))
		case path == "feedback" && r.Method == "POST":
			rt.recordMicroFeedback(ctx, w, r, a)
		case path == "feedback/survey/eligibility" && r.Method == "GET" || path == "feedback/survey" && r.Method == "POST":
			rt.survey(ctx, w, r, a, now)
		case path == "feedback/summary" && r.Method == "GET":
			surveys, e := rt.factoryList(ctx, a, surveyTable, recent)
			if e != nil {
				rpcutil.WriteError(w, e)
				return
			}
			feedback, e := rt.factoryList(ctx, a, feedbackTable, recent)
			if e != nil {
				rpcutil.WriteError(w, e)
				return
			}
			backlog := []erpwire.Row{}
			if manage {
				backlog, e = rt.factoryList(ctx, a, backlogTable)
			}
			factoryReply(w, 200, feedbackReport(surveys, feedback, backlog), e)
		case strings.HasPrefix(path, "feedback/backlog/") && r.Method == "PATCH":
			id := strings.TrimPrefix(path, "feedback/backlog/")
			var in struct {
				Status string `json:"status"`
			}
			if uuid.Validate(id) != nil || rpcutil.DecodeJSON(r, 4096, &in) != nil || !slices.Contains([]string{"open", "in_progress", "resolved"}, in.Status) {
				rpcutil.WriteError(w, erpwire.ErrBadArguments)
				return
			}
			var item erpwire.Row
			err := rt.erpStore.Write(ctx, a, func(tx erpwire.WriteTx) error {
				var e error
				item, e = factoryUpdate(ctx, tx, backlogTable, factoryWhere(a, id), erpwire.Row{"status": in.Status, "updated_at": factoryTime()})
				return e
			})
			factoryReply(w, 200, erpwire.Row{"item": item}, err)
		default:
			rpcutil.WriteError(w, erpwire.ErrNotFound)
		}
	})
}

func satisfactionHash(key []byte, value string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

func factoryRole(a erpwire.Actor) string {
	if roles := a.Access().Roles; len(roles) > 0 && governanceRole(a) == "member" {
		return roles[0]
	}
	return governanceRole(a)
}

func (rt *daemonRuntime) addWorkflowEvent(ctx context.Context, w http.ResponseWriter, r *http.Request, a erpwire.Actor) {
	var in struct {
		Workflow  string `json:"workflow_key"`
		Mode      string `json:"mode"`
		Role      string `json:"role_key"`
		Bot       string `json:"bot_id"`
		Version   int    `json:"bot_version"`
		Duration  int    `json:"duration_ms"`
		Edit      int    `json:"human_edit_ms"`
		Clicks    int    `json:"click_count"`
		Turns     int    `json:"turns_count"`
		Rework    int    `json:"rework_count"`
		First     bool   `json:"first_pass_success"`
		Abandoned bool   `json:"abandoned"`
	}
	if rpcutil.DecodeJSON(r, 8192, &in) != nil || !knownWorkflow(in.Workflow) || in.Mode != "obserp_ai" && in.Mode != "traditional_ui" || in.Duration <= 0 || in.Duration > 86400000 || in.Edit < 0 || in.Edit > 86400000 || min(in.Version, in.Clicks, in.Turns, in.Rework) < 0 || max(in.Version, in.Clicks, in.Turns, in.Rework) > 100000 || in.Bot != "" && uuid.Validate(in.Bot) != nil {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	key, e := rt.factoryKey(a.OrgID(), "tasks")
	if e != nil {
		rpcutil.WriteError(w, e)
		return
	}
	row := factoryNew(a)
	row["task_key"] = satisfactionHash(key, a.UserID())
	row["workflow_key"] = in.Workflow
	row["mode"] = in.Mode
	row["role_key"] = factoryRole(a)
	row["bot_id"] = factoryNullable(in.Bot)
	row["bot_version"] = in.Version
	row["duration_ms"] = in.Duration
	row["human_edit_ms"] = in.Edit
	row["click_count"] = in.Clicks
	row["turns_count"] = in.Turns
	row["rework_count"] = in.Rework
	row["abandoned"] = in.Abandoned
	row["first_pass_success"] = in.First && in.Rework == 0 && !in.Abandoned
	factoryReply(w, 201, erpwire.Row{"ok": true, "id": row["id"]}, rt.factorySave(ctx, a, eventTable, row))
}

func (rt *daemonRuntime) setWorkflowBaseline(ctx context.Context, w http.ResponseWriter, r *http.Request, a erpwire.Actor) {
	var in struct {
		Workflow string  `json:"workflow_key"`
		Seconds  float64 `json:"baseline_p50_sec"`
		Clicks   int     `json:"baseline_clicks"`
		Source   string  `json:"source_kind"`
	}
	if rpcutil.DecodeJSON(r, 4096, &in) != nil || !knownWorkflow(in.Workflow) || in.Seconds < 0.01 || in.Seconds > 86400 || in.Clicks < 0 || in.Clicks > 100000 || !slices.Contains([]string{"measured_traditional", "org_reported", "industry_estimate"}, in.Source) {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	var item erpwire.Row
	err := rt.erpStore.Write(ctx, a, func(tx erpwire.WriteTx) error {
		var e error
		item, e = factoryUpdate(ctx, tx, baselineTable, append(orgWhere(a), factoryEq("workflow_key", in.Workflow)), erpwire.Row{"baseline_p50_sec": aiRound(in.Seconds), "baseline_clicks": in.Clicks, "source_kind": in.Source, "updated_by": a.UserID(), "updated_at": factoryTime()})
		return e
	})
	factoryReply(w, 200, erpwire.Row{"baseline": item}, err)
}

type workflowStats struct {
	durations, traditional, traditionalClicks []float64
	first, abandoned                          int
	spent, clicks                             float64
}

func samplePercent(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}
	slices.Sort(values)
	return values[int(math.Ceil(p*float64(len(values))))-1]
}

func aiRate(n, d int) float64 {
	if d == 0 {
		return 0
	}
	return aiRound(float64(n) * 100 / float64(d))
}

func speedReport(days int, baselines, events []erpwire.Row) erpwire.Row {
	stats := map[string]*workflowStats{}
	for _, b := range baselines {
		stats[stringValue(b["workflow_key"])] = &workflowStats{}
	}
	byVersion := map[int]*workflowStats{}
	traditional, total, first := 0, 0, 0
	for _, event := range events {
		s := stats[stringValue(event["workflow_key"])]
		if s == nil {
			continue
		}
		sec := numericFloat(event["duration_ms"]) / 1000
		if event["mode"] == "traditional_ui" {
			if event["abandoned"] != true {
				traditional++
				s.traditional = append(s.traditional, sec)
				s.traditionalClicks = append(s.traditionalClicks, numericFloat(event["click_count"]))
			}
			continue
		}
		// Duration covers one attempt. Charge retries and human editing, and
		// charge abandoned attempts without crediting a completed baseline.
		cost := sec*(1+numericFloat(event["rework_count"])) + numericFloat(event["human_edit_ms"])/1000
		s.spent += cost
		s.clicks += numericFloat(event["click_count"])
		if event["abandoned"] == true {
			s.abandoned++
			continue
		}
		total++
		s.durations = append(s.durations, cost)
		pass := event["first_pass_success"] == true && intValue(event["rework_count"]) == 0
		if pass {
			first++
			s.first++
		}
		if v := intValue(event["bot_version"]); v > 0 {
			if byVersion[v] == nil {
				byVersion[v] = &workflowStats{}
			}
			vs := byVersion[v]
			vs.spent += cost
			vs.durations = append(vs.durations, cost)
			if pass {
				vs.first++
			}
		}
	}
	var baseSeconds, spent, baseClicks, clicks float64
	workflows := []erpwire.Row{}
	slices.SortFunc(baselines, func(x, y erpwire.Row) int {
		return strings.Compare(stringValue(x["workflow_key"]), stringValue(y["workflow_key"]))
	})
	for _, b := range baselines {
		key := stringValue(b["workflow_key"])
		s := stats[key]
		n := len(s.durations)
		base, bc := numericFloat(b["baseline_p50_sec"]), numericFloat(b["baseline_clicks"])
		source := stringValue(b["source_kind"])
		samples := intValue(b["sample_count"])
		if len(s.traditional) >= 10 {
			base = samplePercent(s.traditional, .5)
			bc = samplePercent(s.traditionalClicks, .5)
			samples = len(s.traditional)
			source = "measured_traditional"
		}
		expected := base * float64(n)
		baseSeconds += expected
		spent += s.spent
		baseClicks += bc * float64(n)
		clicks += s.clicks
		p50 := samplePercent(s.durations, .5)
		var ratio any
		if n >= 10 && p50 > 0 {
			ratio = aiRound(base / p50)
		}
		workflows = append(workflows, erpwire.Row{"workflow_key": key, "label_th": b["label_th"], "label_en": b["label_en"], "baseline_p50_sec": aiRound(base), "baseline_source": source, "baseline_samples": samples, "ai_p50_sec": aiRound(p50), "ai_p90_sec": aiRound(samplePercent(s.durations, .9)), "ai_samples": n, "first_pass_rate_pct": aiRate(s.first, n+s.abandoned), "speedup_x": ratio, "net_hours_saved": aiRound((expected - s.spent) / 3600)})
	}
	trend := []erpwire.Row{}
	for v, s := range byVersion {
		n := len(s.durations)
		trend = append(trend, erpwire.Row{"bot_version": v, "avg_sec": aiRound(s.spent / float64(n)), "first_pass_rate_pct": aiRate(s.first, n), "samples": n})
	}
	slices.SortFunc(trend, func(x, y erpwire.Row) int { return intValue(x["bot_version"]) - intValue(y["bot_version"]) })
	var headline, clickRate any
	if total >= 10 && spent > 0 {
		headline = aiRound(baseSeconds / spent)
	}
	if baseClicks > 0 {
		clickRate = aiRound(100 * (baseClicks - clicks) / baseClicks)
	}
	attempts := total
	for _, s := range stats {
		attempts += s.abandoned
	}
	return erpwire.Row{"days": days, "total_ai_tasks": total, "total_traditional_tasks": traditional, "min_samples_met": total >= 10, "headline_speedup_x": headline, "net_time_saved_hours": aiRound((baseSeconds - spent) / 3600), "first_pass_rate_pct": aiRate(first, attempts), "click_reduction_pct": clickRate, "workflows": workflows, "version_trend": trend}
}

var feedbackCode = regexp.MustCompile(`^[a-zA-Z0-9_./:-]{1,96}$`)

func backlogReason(reason string) bool {
	return reason == "too_slow" || reason == "ui_confusing" || reason == "access_issue"
}

func (rt *daemonRuntime) recordMicroFeedback(ctx context.Context, w http.ResponseWriter, r *http.Request, a erpwire.Actor) {
	var in struct {
		Message string `json:"message_id"`
		Bot     string `json:"bot_id"`
		Version int    `json:"bot_version"`
		Route   string `json:"route"`
		Device  string `json:"device"`
		Helpful *bool  `json:"helpful"`
		Reason  string `json:"reason_tag"`
		Note    string `json:"correction_note"`
		First   int    `json:"ttft_ms"`
		Total   int    `json:"total_ms"`
	}
	if rpcutil.DecodeJSON(r, 32768, &in) != nil {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	if in.Route == "" {
		in.Route = "chat"
	}
	if in.Device == "" {
		in.Device = "desktop"
	}
	if !feedbackCode.MatchString(in.Message) || in.Bot != "" && uuid.Validate(in.Bot) != nil || in.Helpful == nil || !feedbackCode.MatchString(in.Route) || factoryUnsafe(in.Route) || in.Device != "desktop" && in.Device != "mobile" || min(in.First, in.Total, in.Version) < 0 || max(in.First, in.Total, in.Version) > 86400000 {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	if factoryUnsafe(in.Note) {
		factoryErr(w, 422, "unsafe_text")
		return
	}
	correction := slices.Contains([]string{"wrong_data", "not_found", "thai_quality"}, in.Reason)
	optimize := backlogReason(in.Reason)
	if !*in.Helpful && !correction && !optimize && in.Reason != "other" && in.Reason != "" {
		factoryErr(w, 422, "invalid_reason")
		return
	}
	if *in.Helpful {
		in.Reason = ""
	}
	row := factoryNew(a)
	row["user_id"] = a.UserID()
	row["message_id"] = in.Message
	row["bot_id"] = factoryNullable(in.Bot)
	row["bot_version"] = in.Version
	row["route"] = in.Route
	row["device"] = in.Device
	row["helpful"] = *in.Helpful
	row["reason_tag"] = in.Reason
	row["correction_note"] = in.Note
	row["ttft_ms"] = in.First
	row["total_ms"] = in.Total
	rt.factoryMu.Lock()
	defer rt.factoryMu.Unlock()
	err := rt.erpStore.Write(ctx, a, func(tx erpwire.WriteTx) error {
		where := append(orgWhere(a), factoryEq("user_id", a.UserID()), factoryEq("message_id", in.Message))
		previous, e := factoryRows(ctx, tx, feedbackTable, where)
		if e != nil {
			return e
		}
		var old erpwire.Row
		if len(previous) == 0 {
			e = factoryInsert(ctx, tx, feedbackTable, row)
		} else {
			old = previous[0]
			delete(row, "id")
			delete(row, "org_id")
			delete(row, "created_at")
			_, e = factoryUpdate(ctx, tx, feedbackTable, where, row)
		}
		if e != nil {
			return e
		}
		repeat := old["helpful"] == false && old["reason_tag"] == in.Reason
		if repeat && (!optimize || old["route"] == in.Route && old["device"] == in.Device) {
			return nil
		}
		// Mirror the PostgreSQL feedback_vote trigger for the in-memory store.
		if rt.memERP != nil && old["helpful"] == false && backlogReason(stringValue(old["reason_tag"])) {
			if err := fixtureFeedbackVote(ctx, tx, a, old, -1); err != nil {
				return err
			}
		}
		if *in.Helpful {
			return nil
		}
		if correction {
			prompt, reply, err := ratedChatPair(ctx, tx, a, in.Message, in.Bot)
			if err != nil {
				return err
			}
			example := factoryExample(a, in.Bot, "correction", prompt, reply)
			example["bot_version"] = in.Version
			example["status"] = "correction_needed"
			example["corrected_reply"] = in.Note
			return factoryInsert(ctx, tx, queueTable, example)
		}
		if optimize && rt.memERP != nil {
			return fixtureFeedbackVote(ctx, tx, a, row, 1)
		}
		return nil
	})
	factoryReply(w, 200, erpwire.Row{"ok": true}, err)
}

func (rt *daemonRuntime) survey(ctx context.Context, w http.ResponseWriter, r *http.Request, a erpwire.Actor, now time.Time) {
	key, e := rt.factoryKey(a.OrgID(), "survey")
	if e != nil {
		rpcutil.WriteError(w, e)
		return
	}
	bucket := now.Unix() / int64(surveyPeriod/time.Second)
	hash := func(n int64) string { return satisfactionHash(key, a.UserID()+strconv.FormatInt(n, 10)) }
	current, previous := hash(bucket), hash(bucket-1)
	taskKey, e := rt.factoryKey(a.OrgID(), "tasks")
	if e != nil {
		rpcutil.WriteError(w, e)
		return
	}
	var count int64
	e = rt.erpStore.Read(ctx, a, func(tx erpwire.ReadTx) error {
		res, err := tx.Select(ctx, erpwire.Select{Table: eventTable, Columns: []string{"id"}, Where: append(orgWhere(a), factoryEq("task_key", satisfactionHash(taskKey, a.UserID())), factoryEq("abandoned", false)), Limit: 1, Count: true})
		if res.Total != nil {
			count = *res.Total
		}
		return err
	})
	if e != nil {
		rpcutil.WriteError(w, e)
		return
	}
	rt.factoryMu.Lock()
	defer rt.factoryMu.Unlock()
	var last *time.Time
	if rt.appPool != nil {
		e = rt.withInboxWorkerTx(ctx, true, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "select public.factory_last_survey($1,$2,$3)", a.OrgID(), current, previous).Scan(&last)
		})
	} else if rt.memERP != nil {
		// Match factory_last_survey without granting respondents survey list access.
		rt.memERP.mu.RLock()
		for _, row := range rt.memERP.tables[surveyTable] {
			if row["org_id"] != a.OrgID() || row["dedup_hash"] != current && row["dedup_hash"] != previous {
				continue
			}
			stamp, err := time.Parse(time.RFC3339Nano, stringValue(row["created_at"]))
			if err == nil && (last == nil || stamp.After(*last)) {
				last = &stamp
			}
		}
		rt.memERP.mu.RUnlock()
	}
	if e != nil {
		rpcutil.WriteError(w, e)
		return
	}
	wait := 0
	if last != nil {
		wait = max(0, int(math.Ceil(last.Add(surveyPeriod).Sub(now).Hours()/24)))
	}
	if r.Method == "GET" {
		rpcutil.WriteJSON(w, 200, erpwire.Row{"eligible": count >= 5 && wait == 0, "completed_tasks": count, "days_until_next": wait})
		return
	}
	if wait > 0 {
		factoryErr(w, 409, "already_submitted")
		return
	}
	if count < 5 {
		factoryErr(w, 422, "not_eligible")
		return
	}
	var in struct {
		Anonymous bool   `json:"anonymous"`
		CSAT      int    `json:"csat_score"`
		Speed     int    `json:"speed_vs_traditional"`
		Category  string `json:"top_category"`
		Comment   string `json:"comment"`
	}
	if rpcutil.DecodeJSON(r, 32768, &in) != nil || min(in.CSAT, in.Speed) < 1 || max(in.CSAT, in.Speed) > 5 || in.Category != "" && !feedbackCode.MatchString(in.Category) {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	if factoryUnsafe(in.Comment + "\n" + in.Category) {
		factoryErr(w, 422, "unsafe_text")
		return
	}
	row := factoryNew(a)
	row["created_at"] = now.Format(time.RFC3339Nano)
	row["anonymous"] = in.Anonymous
	row["dedup_hash"] = current
	if !in.Anonymous {
		row["user_id"] = a.UserID()
	}
	row["role_bucket"] = factoryRole(a)
	row["branch_bucket"] = factoryNullable(a.SiteSelection().Site)
	row["csat_score"] = in.CSAT
	row["speed_vs_traditional"] = in.Speed
	row["top_category"] = in.Category
	row["comment"] = in.Comment
	err := rt.factorySave(ctx, a, surveyTable, row)
	if isPGUniqueViolation(err) {
		factoryErr(w, 409, "already_submitted")
		return
	}
	factoryReply(w, 201, erpwire.Row{"ok": true}, err)
}

func feedbackReport(surveys, feedback, backlog []erpwire.Row) erpwire.Row {
	type bucket struct{ sum, count int }
	roles := map[string]bucket{}
	reasons := map[string]int{}
	total, faster, helpful, resolved := 0, 0, 0, 0
	for _, s := range surveys {
		role := stringValue(s["role_bucket"])
		score := intValue(s["csat_score"])
		total += score
		if intValue(s["speed_vs_traditional"]) >= 4 {
			faster++
		}
		b := roles[role]
		b.sum += score
		b.count++
		roles[role] = b
	}
	for _, v := range feedback {
		if v["helpful"] == true {
			helpful++
		} else if tag := stringValue(v["reason_tag"]); tag != "" {
			reasons[tag]++
		}
	}
	for _, item := range backlog {
		if item["status"] == "resolved" {
			resolved++
		}
	}
	roleSlices, breakdown := []erpwire.Row{}, []erpwire.Row{}
	for role, b := range roles {
		if b.count >= 3 {
			roleSlices = append(roleSlices, erpwire.Row{"role": role, "count": b.count, "csat_avg": aiRound(float64(b.sum) / float64(b.count))})
		}
	}
	for tag, count := range reasons {
		breakdown = append(breakdown, erpwire.Row{"tag": tag, "count": count})
	}
	slices.SortFunc(roleSlices, func(x, y erpwire.Row) int { return strings.Compare(stringValue(x["role"]), stringValue(y["role"])) })
	slices.SortFunc(breakdown, func(x, y erpwire.Row) int { return strings.Compare(stringValue(x["tag"]), stringValue(y["tag"])) })
	slices.SortFunc(backlog, func(x, y erpwire.Row) int { return intValue(y["votes"]) - intValue(x["votes"]) })
	return erpwire.Row{"csat_avg": aiRound(float64(total) / float64(max(1, len(surveys)))), "csat_count": len(surveys), "helpful_rate_pct": aiRate(helpful, len(feedback)), "helpful_count": helpful, "faster_pct": aiRate(faster, len(surveys)), "reason_breakdown": breakdown, "role_slices": roleSlices, "backlog": backlog, "resolved_count": resolved}
}

// ERP ratings use the conversation id and the live message index. Legacy
// clients may send a transient id with no recoverable message.
func ratedChatPair(ctx context.Context, tx factoryReader, a erpwire.Actor, message, bot string) (string, string, error) {
	if uuid.Validate(message) == nil {
		return ratedKBPair(ctx, tx, a, message, bot)
	}
	i := strings.LastIndexByte(message, '-')
	if i < 1 {
		return "", "", nil
	}
	id := message[:i]
	index, err := strconv.Atoi(message[i+1:])
	if err != nil || index < 1 || uuid.Validate(id) != nil {
		return "", "", nil
	}
	rows, err := tx.Select(ctx, erpwire.Select{Table: "agent_conversations", Columns: []string{"id", "messages", "bot_id", "site_code"}, Where: append(factoryWhere(a, id), factoryEq("user_id", a.UserID())), Limit: 1})
	if err != nil || len(rows.Rows) == 0 {
		return "", "", err
	}
	row := rows.Rows[0]
	if stringValue(row["bot_id"]) != bot || stringValue(row["site_code"]) != a.SiteSelection().Site {
		return "", "", nil
	}
	if _, hidden, err := erpHistoryFiles(ctx, tx, a, row, false); err != nil || hidden {
		return "", "", err
	}
	msgs := liveConversationMessages(conversationMessages(row["messages"]))
	if index >= len(msgs) {
		return "", "", nil
	}
	q, _ := msgs[index-1].(map[string]any)
	answer, _ := msgs[index].(map[string]any)
	if q["role"] != "user" || answer["role"] != "assistant" {
		return "", "", nil
	}
	return correctionText(q, answer)
}

func ratedKBPair(ctx context.Context, tx factoryReader, a erpwire.Actor, message, bot string) (string, string, error) {
	own := factoryEq("user_id", a.UserID())
	live := erpwire.Predicate{Column: "superseded_at", Op: erpwire.Is, Value: nil}
	answers, err := tx.Select(ctx, erpwire.Select{Table: "kb_messages", Columns: []string{"content", "conversation_id", "created_at"}, Where: append(factoryWhere(a, message), own, live, factoryEq("role", "assistant")), Limit: 1})
	if err != nil || len(answers.Rows) == 0 {
		return "", "", err
	}
	answer := answers.Rows[0]
	id := stringValue(answer["conversation_id"])
	conv, err := tx.Select(ctx, erpwire.Select{Table: "kb_conversations", Columns: []string{"id", "bot_id"}, Where: append(factoryWhere(a, id), own), Limit: 1})
	if err != nil || len(conv.Rows) == 0 || stringValue(conv.Rows[0]["bot_id"]) != bot {
		return "", "", err
	}
	if hidden, err := kbHistoryBlocked(ctx, tx, a, conv.Rows[0]); err != nil || hidden {
		return "", "", err
	}
	questions, err := tx.Select(ctx, erpwire.Select{Table: "kb_messages", Columns: []string{"content"}, Where: append(orgWhere(a), own, live, factoryEq("role", "user"), factoryEq("conversation_id", id), erpwire.Predicate{Column: "created_at", Op: erpwire.Less, Value: answer["created_at"]}), Order: []erpwire.Order{{Column: "created_at", Descending: true}}, Limit: 1})
	if err != nil || len(questions.Rows) == 0 {
		return "", "", err
	}
	return correctionText(questions.Rows[0], answer)
}

func correctionText(q, answer erpwire.Row) (string, string, error) {
	prompt, reply := datafactory.Redact(stringValue(q["content"])), datafactory.Redact(stringValue(answer["content"]))
	if factoryUnsafe(prompt + "\n" + reply) {
		return "", "", nil
	}
	return prompt, reply, nil
}
