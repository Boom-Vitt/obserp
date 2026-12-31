package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/finance"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/money"
)

// Only whole, read-only questions. In particular, a reminder, a past period or a
// document containing the same words must never turn into a live totals query.
var (
	compareAR   = regexp.MustCompile(`^(?:เปรียบเทียบ|เทียบ)(?:ยอดลูกหนี้|ยอดค้างชำระ|ยอดค้าง)?สาขา([0-9]{1,5})(?:กับ|และ)(?:สาขา)?([0-9]{1,5})$`)
	highestAR   = regexp.MustCompile(`^สาขา(?:ไหน|ใด)(?:มี)?(?:ยอด)?(?:ลูกหนี้|ค้างชำระ|ค้าง)(?:สูงสุด|มากที่สุด)$`)
	totalAR     = regexp.MustCompile(`^(?:วันนี้)?(?:(?:ทุก|ทั้ง(?:หมด|[0-9]{1,4}|หนึ่ง|สอง|สาม|สี่|ห้า|หก|เจ็ด|แปด|เก้า|สิบ))สาขา(?:มี)?(?:ยอด)?(?:ลูกหนี้|ค้างชำระ|ค้าง)(?:รวม)?|(?:สรุป|รวม|ขอ)?(?:ยอด)?(?:ลูกหนี้|ค้างชำระ|ค้าง)(?:รวม)?(?:ทุก|ทั้งหมด)สาขา)(?:วันนี้)?(?:เท่าไร|เท่าไหร่)?$`)
	waitFinance = regexp.MustCompile(`^(?:มี)?งาน(?:อะไร|ไหน|ใด)?(?:ที่)?(?:กำลัง|ยัง)?(?:ติด|ค้าง|รอ)(?:อยู่)?(?:ที่|ใน)?(?:ฝ่าย)?การเงิน(?:บ้าง)?$`)
	waitQueue   = regexp.MustCompile(`^(?:มี|ขอดู|ดู|แสดง|สรุป)?งาน(?:อะไร|ไหน)?(?:ที่)?(?:ยัง)?(?:ไม่มีคนรับ|ไม่มีใครรับ|ไม่ได้รับ|รอรับ)(?:บ้าง)?$`)
	todayWork   = regexp.MustCompile(`^(?:ขอ)?(?:สรุป|ภาพรวม)งาน(?:ทั้งหมด|ทุกสาขา)?(?:ของ)?วันนี้$`)
)

const reportUnavailable = "ยังตรวจข้อมูลปัจจุบันไม่ได้ กรุณาลองใหม่อีกครั้ง"
const reportRestricted = "ขอบเขตนี้ดูรายงานดังกล่าวไม่ได้ ลองเปิดผู้ช่วยงาน ERP ในสาขาที่คุณมีสิทธิ์"

// liveReport rechecks both the offer for this bot/turn and the current grant.
// The second result is the tool actually read, empty when no read was made.
func (rt *daemonRuntime) liveReport(ctx context.Context, actor erpwire.Actor, words string, offered []string) (string, string) {
	if len(words) > 600 {
		return "", ""
	}
	q := strings.Join(strings.Fields(arabicDigits(composeThaiNormalized(words))), "")
	q = strings.TrimRight(q, "?!？.")
	for _, tail := range []string{"ครับ", "ค่ะ", "คะ", "หน่อย", "ให้ผม", "ให้ฉัน"} {
		q = strings.TrimSuffix(q, tail)
	}
	q = thaiSpokenNumbersToDigits(q)
	pair := compareAR.FindStringSubmatch(q)
	high := highestAR.MatchString(q)
	moneyRead := pair != nil || high || totalAR.MatchString(q)
	financeQueue, unclaimed := waitFinance.MatchString(q), waitQueue.MatchString(q)
	if !moneyRead && !financeQueue && !unclaimed && !todayWork.MatchString(q) {
		return "", ""
	}
	sel := actor.SiteSelection()
	if moneyRead && sel.Site != "" {
		return siteAllBranchStep(sel, actor.Role(), true), ""
	}
	name := "list_team_activity"
	if moneyRead {
		name = "get_finance_overview"
	}
	if sel.State == erpwire.SiteRevoked || !slices.Contains(offered, name) || !rt.agentToolAllowed(ctx, actor, name) {
		return reportRestricted, ""
	}
	if rt.erpStore == nil {
		return reportUnavailable, ""
	}
	if moneyRead {
		now := rt.clock()
		if actor.AuthorizeOrgWide("finance", "access", "", now) != nil {
			return reportRestricted, ""
		}
		rows, _, err := finance.ReadReceivablesByBranch(ctx, rt.erpStore, actor, now, "", "")
		if err != nil {
			return reportUnavailable, name
		}
		return receivableReport(rows, pair, high), name
	}
	// workflow_today checks leadership, current membership and sites in PostgreSQL.
	raw, err := rt.callWorkflow(ctx, actor, workflowRoutes["today"][http.MethodGet], http.MethodGet, erpwire.Row{"p_org_id": actor.OrgID()})
	if err != nil {
		return reportUnavailable, name
	}
	return queueReport(raw, sel.Site, financeQueue, unclaimed), name
}

func receivableReport(rows []finance.BranchReceivables, pair []string, high bool) string {
	amount := func(s int64) string { return money.GroupBaht(money.FormatBaht(money.Satang(s))) + " บาท" }
	describe := func(r finance.BranchReceivables) string {
		return fmt.Sprintf("สาขา %s · %s (%d ใบ)", r.SiteCode, amount(r.OpenSatang), r.OpenCount)
	}
	var total int64
	var count int
	var other []string
	var branches []finance.BranchReceivables
	for _, r := range rows {
		if r.SiteCode == "" || r.SiteCode == "00000" {
			if r.OpenCount > 0 {
				label := "ไม่ระบุสาขา"
				if r.SiteCode != "" {
					label = "สำนักงานใหญ่"
				}
				other = append(other, label+" "+amount(r.OpenSatang))
			}
			continue
		}
		if !rpcutil.ValidSiteCode(r.SiteCode) || r.OpenSatang < 0 || total > math.MaxInt64-r.OpenSatang {
			return reportUnavailable
		}
		total += r.OpenSatang
		count += r.OpenCount
		branches = append(branches, r)
	}
	const source = "\n\nแหล่งข้อมูล · ลูกหนี้คงค้างในเมนูเลือกสาขา"
	if len(pair) != 0 {
		get := func(request string) int {
			code := strings.Repeat("0", 5-len(request)) + request
			return slices.IndexFunc(branches, func(r finance.BranchReceivables) bool { return r.SiteCode == code })
		}
		a, b := get(pair[1]), get(pair[2])
		if a < 0 || b < 0 {
			return "ไม่พบข้อมูลครบทั้งสองสาขาในขอบเขตนี้" + source
		}
		diff := branches[a].OpenSatang - branches[b].OpenSatang
		if diff < 0 {
			diff = -diff
		}
		return "เปรียบเทียบยอดค้างชำระ\n\n" + describe(branches[a]) + "\n" + describe(branches[b]) + "\n\nส่วนต่าง " + amount(diff) + source
	}
	if len(branches) == 0 {
		return "ไม่พบสาขาปฏิบัติงานในขอบเขตนี้" + source
	}
	if high {
		if total == 0 {
			return "ไม่มีบิลค้างชำระในสาขาปฏิบัติงาน" + source
		}
		var best int64
		for _, r := range branches {
			best = max(best, r.OpenSatang)
		}
		lines := []string{"ยอดลูกหนี้คงค้างสูงสุด"}
		for _, r := range branches {
			if r.OpenSatang == best {
				lines = append(lines, describe(r))
				if len(lines) == 11 {
					break
				}
			}
		}
		return strings.Join(lines, "\n") + source
	}
	s := fmt.Sprintf("ยอดค้างชำระ %d สาขา รวม %s จาก %d ใบ", len(branches), amount(total), count)
	if len(other) > 0 {
		s += "\n\nแยกจากยอดสาขา · " + strings.Join(other, " · ")
	}
	return s + source
}

func queueReport(raw json.RawMessage, selected string, billing, waiting bool) string {
	var snapshot struct {
		Workflows []struct {
			Sites []struct {
				Code  string `json:"site_code"`
				Cases int    `json:"cases_open"`
				Steps []struct {
					Role               string `json:"role_key"`
					Open, Queued, Late int
					Triage             int `json:"no_one"`
				}
			}
		}
	}
	if json.Unmarshal(raw, &snapshot) != nil || snapshot.Workflows == nil {
		return reportUnavailable
	}
	roles := map[string]string{"ipd_billing": "การเงินผู้ป่วยใน", "cashier": "แคชเชียร์", "ar_claims_acct": "บัญชีประกัน", "acct_manager": "ผู้จัดการบัญชี", "ward_nurse": "พยาบาล", "pos_clinic_desk": "หน้าเคาน์เตอร์"}
	var cases, open, queued, late, triage, n int
	var lines []string
	for _, flow := range snapshot.Workflows {
		for _, site := range flow.Sites {
			if selected != "" && site.Code != selected {
				continue
			}
			cases += site.Cases
			if site.Code != "" && !rpcutil.ValidSiteCode(site.Code) {
				return reportUnavailable
			}
			for _, s := range site.Steps {
				if billing && s.Role != "ipd_billing" && s.Role != "cashier" {
					continue
				}
				open += s.Open
				queued += s.Queued
				late += s.Late
				triage += s.Triage
				if s.Open == 0 || waiting && s.Queued == 0 {
					continue
				}
				n++
				if len(lines) >= 10 {
					continue
				}
				name := roles[s.Role]
				if name == "" {
					name = "งานอื่น"
				}
				if site.Code != "" {
					name = "สาขา " + site.Code + " · " + name
				}
				if waiting {
					lines = append(lines, fmt.Sprintf("%s รอรับ %d งาน", name, s.Queued))
				} else {
					lines = append(lines, fmt.Sprintf("%s %d งาน · รอรับ %d · เกินเวลา %d", name, s.Open, s.Queued, s.Late))
				}
			}
		}
	}
	head := fmt.Sprintf("ภาพรวมงานขณะนี้ %d เคส · %d งาน · รอรับ %d · เกินเวลา %d", cases, open, queued, late)
	if billing {
		head = fmt.Sprintf("การเงินและแคชเชียร์ · เปิดอยู่ %d งาน · รอรับ %d · เกินเวลา %d", open, queued, late)
	}
	if waiting {
		head = fmt.Sprintf("รอรับ %d งาน · ในจำนวนนี้รอจัดคน %d งาน", queued, triage)
	}
	if selected != "" {
		head = "สาขา " + selected + " · " + head
	}
	if n > len(lines) {
		lines = append(lines, fmt.Sprintf("อีก %d ขั้นตอน ดูได้ในภาพรวมวันนี้", n-len(lines)))
	}
	return strings.Join(append([]string{head}, lines...), "\n") + "\n\nแหล่งข้อมูล · ภาพรวมวันนี้ เฉพาะคิวที่ยังเปิดอยู่และคุณมีสิทธิ์ดู"
}
