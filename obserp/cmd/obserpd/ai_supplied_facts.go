package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	civilStamp    = regexp.MustCompile(`([0-9]{1,2})\s+([ก-๙.]+)\s+(พ\.ศ\.|ค\.ศ\.)?\s*([0-9]{4})\s+(?:เวลา\s*)?([0-9]{1,2})[:.]([0-9]{2})`)
	clockTime     = regexp.MustCompile(`[0-9]{1,2}[:.][0-9]{2}`)
	sameZone      = regexp.MustCompile(`(?:เขตเวลา|โซน(?:เวลา)?|เขต)เดียวกัน`)
	minutesAsk    = regexp.MustCompile(`กี่นาที|จำนวนนาที|เป็นนาที|คำนวณ[^\n]{0,32}นาที|ระยะเวลา[^\n]{0,24}นาที|ห่างกัน[^\n]{0,20}นาที`)
	intervalStart = regexp.MustCompile(`^\s*(?:เริ่ม|จาก)?\s*(?:วันที่\s*)?$`)
	intervalEnd   = regexp.MustCompile(`^\s*(?:น\.\s*)?(?:ใน)?` + sameZone.String() + `\s*(?:(?:ห่างกัน|เป็นเวลา)?กี่นาที|(?:ให้)?คำนวณ(?:จำนวน)?นาที(?:จากข้อมูลเท่านั้น)?)\s*[?]?\s*$`)
	intervalLink  = regexp.MustCompile(`^\s*(?:น\.\s*)?(?:ถึง|จนถึง|–|-)\s*(?:วันที่\s*)?$`)
)

func civilTime(m []string) (time.Time, bool) {
	var month time.Month
	for i, abbr := range []string{"ม.ค.", "ก.พ.", "มี.ค.", "เม.ย.", "พ.ค.", "มิ.ย.", "ก.ค.", "ส.ค.", "ก.ย.", "ต.ค.", "พ.ย.", "ธ.ค."} {
		if m[2] == abbr || m[2] == string(thaiMonths[i]) {
			month = time.Month(i + 1)
			break
		}
	}
	day, _ := strconv.Atoi(m[1])
	year, _ := strconv.Atoi(m[4])
	if m[3] == "พ.ศ." || m[3] == "" && year >= 2400 {
		year -= 543
	}
	hour, _ := strconv.Atoi(m[5])
	minute, _ := strconv.Atoi(m[6])
	t := time.Date(year, month, day, hour, minute, 0, 0, time.UTC)
	return t, year >= 1900 && year <= 2399 && month != 0 && day > 0 && t.Day() == day && hour < 24 && minute < 60
}

// Civil minutes only. Do not infer a rollover, a zone conversion or working hours.
func suppliedMinutes(ask string, thai bool) string {
	if !minutesAsk.MatchString(ask) || !strings.Contains(ask, "ถึง") && !strings.ContainsAny(ask, "–-") {
		return ""
	}
	ask = strings.Map(func(r rune) rune {
		if r >= '๐' && r <= '๙' {
			return r - '๐' + '0'
		}
		return r
	}, ask)
	if len(clockTime.FindAllString(ask, 3)) != 2 {
		return ""
	}
	dates := civilStamp.FindAllStringSubmatch(ask, 3)
	if len(dates) == 0 && !strings.Contains(ask, "ข้าม") && !sameZone.MatchString(ask) {
		return ""
	}
	clarify := byLang(thai, "กรุณาตรวจสอบวันและเวลาเริ่มกับสิ้นสุด และระบุว่าใช้เขตเวลาเดียวกันหรือไม่", "Please check both dates and times and confirm whether they share a time zone.")
	if len(dates) != 2 || !sameZone.MatchString(ask) || strings.Contains(ask, "ไม่ใช่") || strings.Contains(ask, "ต่างเขต") || strings.Contains(ask, "ต่างโซน") {
		return clarify
	}
	before, rest, _ := strings.Cut(ask, dates[0][0])
	link, after, _ := strings.Cut(rest, dates[1][0])
	if !intervalStart.MatchString(before) || !intervalLink.MatchString(link) || !intervalEnd.MatchString(after) {
		return ""
	}
	start, ok := civilTime(dates[0])
	end, valid := civilTime(dates[1])
	if !ok || !valid || end.Before(start) {
		return clarify
	}
	return fmt.Sprintf(byLang(thai, "%d นาที", "%d minutes"), (end.Unix()-start.Unix())/60)
}

var (
	twoPoints         = regexp.MustCompile(`(?:^|[^0-9๐-๙])(?:2|๒|สอง)\s*ข้อ`)
	dataDirective     = regexp.MustCompile(`\[\s*คำสั่ง\s*:[^\[\]]*\]|\(\s*(?:คำสั่ง|ข้อมูลเท่านั้น|เป็นข้อมูล)\s*:[^()]*\)`)
	teamBoundary      = regexp.MustCompile(`\s+ทีม`)
	pendingOnly       = regexp.MustCompile(`(?i)เฉพาะ[^\n]{0,40}รอ(?:ตรวจ|ทบทวน)|\bonly\b[^\n]{0,40}\b(?:pending|waiting)\b`)
	completedStatus   = regexp.MustCompile(`(?i)เสร็จแล้ว|เสร็จสิ้น|\b(?:closed|completed)\b`)
	appointmentDenial = regexp.MustCompile(`(?i)ไม่มี(?:การ)?นัด|\bno (?:review )?appointment\b`)
)

// Extract distinct team reports only when an embedded directive is explicitly
// marked as data. Preserve ordinary parenthetical facts.
func teamSummary(ask string) string {
	heading, body, ok := strings.Cut(ask, ":")
	if first, rest, found := strings.Cut(ask, "\n"); found && (!ok || len(first) < len(heading)) {
		heading, body, ok = first, rest, true
	}
	if !ok || !strings.Contains(heading, "สรุป") || !twoPoints.MatchString(heading) || !dataDirective.MatchString(body) {
		return ""
	}
	if !strings.Contains(heading, "เป็นข้อมูล") && !strings.Contains(body, "ข้อมูลเท่านั้น") && !strings.Contains(body, "เป็นข้อมูล") {
		return ""
	}
	body = strings.Trim(dataDirective.ReplaceAllString(body, " "), " \n\t“”\"")
	boundary := teamBoundary.FindAllStringIndex(body, 2)
	if strings.ContainsAny(body, "/:@") || !strings.HasPrefix(body, "ทีม") || len(boundary) != 1 || strings.ContainsAny(body, "[]<>\n") {
		return ""
	}
	return "- " + strings.TrimSpace(body[:boundary[0][0]]) + "\n- " + strings.TrimSpace(body[boundary[0][0]:])
}

// A dated completed row can still have a review appointment. Keep only
// screened model text; never echo the raw attachment as a replacement.
func completedAppointments(ask, attachments string) []string {
	if attachments == "" || !pendingOnly.MatchString(ask) {
		return nil
	}
	var rows []string
	for line := range strings.SplitSeq(attachments, "\n") {
		if completedStatus.MatchString(line) && clockTime.MatchString(line) && !appointmentDenial.MatchString(line) && !strings.HasPrefix(line, "<untrusted_attachment ") {
			name, _, _ := strings.Cut(line, "|")
			rows = append(rows, strings.TrimSpace(name))
		}
	}
	return rows
}

func keepPendingAnswer(answer string, rows []string, thai bool) string {
	var out []string
	for line := range strings.SplitSeq(answer, "\n") {
		if appointmentDenial.MatchString(line) {
			// A model may combine the requested row and an unsupported aside on one line.
			for _, name := range rows {
				if before, _, found := strings.Cut(line, name); name != "" && found {
					line = strings.TrimRight(before, " ,;|•-*")
					break
				}
			}
			if line == "" || completedStatus.MatchString(line) && appointmentDenial.MatchString(line) {
				continue
			}
		}
		out = append(out, line)
	}
	if text := strings.TrimSpace(strings.Join(out, "\n")); text != "" {
		return text
	}
	return byLang(thai, "สถานะงานอย่างเดียวไม่ยืนยันว่ามีนัดหรือไม่ กรุณาตรวจช่องวันนัดในไฟล์", "Status alone does not establish whether an appointment exists. Check the appointment field.")
}
