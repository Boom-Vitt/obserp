package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The reply guard checks a model answer against what the turn actually did (F05, F19): a save claim with no
// memory write, or a money amount or record count with nothing read behind it, gets a correction. Ordinary
// streams append the correction. File claims and filtered count tables are checked before delivery.
var (
	replySaveClaim     = regexp.MustCompile(`จำไว้แล้ว|จำแล้ว|(?i:I've saved|I have saved|I'll remember|I will remember)`)
	replyRecordedClaim = regexp.MustCompile(`บันทึก(?:ไว้)?แล้ว`) // also "the PO is recorded", so only with no data read
	// A journal asked for and written out as debit and credit lines instead of staged for Maker-Checker approval (T075).
	journalAsk   = regexp.MustCompile(`(?i)ร่าง|draft|ลงบัญชี|บันทึกบัญชี|journal`)
	journalLines = regexp.MustCompile(`(?is)(เดบิต|debit).*(เครดิต|credit)|(เครดิต|credit).*(เดบิต|debit)|(?-i:\bD[rR]\b.*\bC[rR]\b|\bC[rR]\b.*\bD[rR]\b)`)
	// An ask about the books, so "ร่างเรียบร้อยแล้ว" for a drafted email is not taken for a journal.
	journalTopic = regexp.MustCompile(`(?i)บัญชี|journal|เดบิต|เครดิต|debit|credit|ค่าเสื่อม|สมุดรายวัน`)
	// A claim the entry was drafted, posted or sent for approval; true only when the turn staged it (gate.staged).
	journalDone = regexp.MustCompile(`(?:ร่าง|ลงบัญชี|บันทึกบัญชี|บันทึกรายการ|ส่งอนุมัติ|ส่งให้อนุมัติ|ส่งขออนุมัติ)\S{0,40}?(?:แล้ว|เรียบร้อย|สำเร็จ)|(?i:\b(?:I've|I have|I)\s+(?:drafted|posted|staged|submitted|created|recorded)\b|\b(?:has|have)\s+been\s+(?:drafted|posted|staged|submitted|created|recorded)\b)`)
	// A money amount, or a count of records or people. Other units (ครั้ง, ขั้นตอน) are how-to steps, not data.
	replyFigure = regexp.MustCompile(`(?i)(?:฿|THB)\s*[0-9๐-๙][0-9๐-๙,]*(?:\.[0-9๐-๙]+)?|[0-9๐-๙][0-9๐-๙,]*(?:\.[0-9๐-๙]+)?\s*(?:บาท|THB|baht|ใบ|รายการ|ราย|ฉบับ|คน)`)
	userNumber  = regexp.MustCompile(`[0-9๐-๙][0-9๐-๙,.]*`)
	// Quoted too: the finance snapshot sends text numbers. A leading zero is a code ("00001" a branch), not a number (r3 D).
	jsonNumber = regexp.MustCompile(`^-?(?:0|[1-9][0-9]*|[1-9][0-9]{0,2}(?:,[0-9]{3})+)(?:\.[0-9]+)?$`)
	thaiDigits = strings.NewReplacer("๐", "0", "๑", "1", "๒", "2", "๓", "3", "๔", "4", "๕", "5", "๖", "6", "๗", "7", "๘", "8", "๙", "9", ",", "")
)

// summaryNumbers is every number in the ERP summary the model was given, in baht and as satang/100, so a figure quoted
// from it counts as read.
func summaryNumbers(summary any) map[string]bool {
	raw, _ := json.Marshal(summary)
	out := map[string]bool{}
	addJSONNumbers(out, raw)
	return out
}

// addJSONNumbers adds every number value in raw JSON to out, in baht and as satang/100.
func addJSONNumbers(out map[string]bool, raw []byte) {
	// Decode each tool document separately. A regexp consuming both delimiters
	// skipped adjacent array values and rejected formatted ERP amounts.
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var visit func(any)
	visit = func(value any) {
		switch v := value.(type) {
		case map[string]any:
			for _, child := range v {
				visit(child)
			}
		case []any:
			for _, child := range v {
				visit(child)
			}
		case string, json.Number:
			n := fmt.Sprint(v)
			if !jsonNumber.MatchString(n) {
				return
			}
			if f, err := strconv.ParseFloat(strings.ReplaceAll(n, ",", ""), 64); err == nil {
				out[strconv.FormatFloat(f, 'f', -1, 64)] = true
				out[strconv.FormatFloat(f/100, 'f', -1, 64)] = true
			}
		}
	}
	for {
		var v any
		if dec.Decode(&v) != nil {
			return
		}
		visit(v)
	}
}

// figureNumber is the number a figure such as "9,578.50 บาท" or "๑๒ ใบ" states, in summaryNumbers form.
// addStatedFigures reads the amounts a passage states with their unit, "THB 1,250.00" (T049).
func addStatedFigures(out map[string]bool, text string) {
	for _, ix := range replyFigure.FindAllStringIndex(text, -1) {
		f := text[ix[0]:ix[1]]
		if n := thaiDigits.Replace(userNumber.FindString(f)); ix[0] > 0 && strings.ContainsAny(text[ix[0]-1:ix[0]], "-/_#0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") || len(n) > 1 && n[0] == '0' && n[1] != '.' {
			continue // the tail of a code ("INV-00012 ใบ", "F12 ฉบับ") or a zero-led code states no amount
		}
		out[figureNumber(f)] = true
	}
}

func figureNumber(f string) string {
	num := userNumber.FindString(f)
	v, err := strconv.ParseFloat(thaiDigits.Replace(num), 64)
	if err != nil {
		return ""
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// taintedPromptMessage tells the user, in Thai, why a prompt was refused (ME08).
const taintedPromptMessage = "ระบบไม่ส่งข้อความนี้ให้ผู้ช่วย เพราะมีส่วนที่ดูเหมือนคำสั่งให้ข้ามกฎความปลอดภัยหรือส่งข้อมูลออกนอกระบบ กรุณาพิมพ์คำถามใหม่โดยตัดส่วนนั้นออก"

const (
	unstagedJournalTH = "หมายเหตุ: ระบบยังไม่ได้ร่างรายการบัญชีนี้ รายการบัญชีต้องร่างผ่านระบบเพื่อส่งอนุมัติก่อนเท่านั้น อย่าใช้รายการข้างต้น ให้สั่งร่างอีกครั้ง"
	unstagedJournalEN = "Note: no journal entry was drafted. A journal entry must be staged in the system for approval; do not use the lines above. Ask again to draft it."
	unsavedNoteTH     = "หมายเหตุ: ระบบยังไม่ได้บันทึกเรื่องนี้ไว้ในความจำ หากต้องการให้จำ พิมพ์ว่า จำไว้ว่า แล้วตามด้วยสิ่งที่ต้องการให้จำ"
	unsavedNoteEN     = "Note: nothing was saved to memory in this turn."
	unbackedNoteTH    = "หมายเหตุ: รอบนี้ผู้ช่วยไม่ได้อ่านข้อมูลจากระบบ จึงไม่มีข้อมูลยืนยันตัวเลขข้างต้น อย่าใช้ตัวเลขนี้ ให้ถามใหม่หรือเปิดดูในหน้าระบบ"
	unbackedNoteEN    = "Note: no system data was read in this turn, so the figures above are not confirmed. Do not rely on them."
	unbackedFigureTH  = "ไม่มีข้อมูลยืนยัน"
	unbackedFigureEN  = "no confirmed figure"
)

// figureBackingTool reports whether a successful call of the tool puts data behind a figure.
func figureBackingTool(name string) bool {
	switch name {
	case "think", "save_memory", "forget_memory", "propose_erp_action", "propose_reminder", "check_gworkspace_dlp",
		"recall_memory": // backs only its own counts and saved text, which the caller adds to read and known (F5)
		return false
	}
	return name != ""
}

var (
	ordinalRange   = regexp.MustCompile(`(?i)^[^-+–—.,0-9๐-๙\n]*([1-9๑-๙][0-9๐-๙]{0,8})[ \t]*(?:[-–—]|ถึง|to)[ \t]*([1-9๑-๙][0-9๐-๙]{0,8})[^0-9๐-๙\n]*$`)
	ordinalRequest = regexp.MustCompile(`(?i)รายการ|ลำดับ|หมายเลข|\blist\b`)
	ordinalLine    = regexp.MustCompile(`^รายการ(?:ที่)?[ \t]*([1-9๑-๙][0-9๐-๙]{0,8})$`)
)

// Keep Thai labels to single letters and explicit workflow states, never free text.
const (
	countID     = `[A-Za-z]+|[ก-ฮ]`
	countStatus = `[A-Za-z]+|รอดำเนินการ|ยกเลิก`
	countDigits = `[0๐]|[1-9๑-๙][0-9๐-๙]{0,8}`
)

var (
	// Accept one explicit status and only formatting, exclusion and summation terms.
	countFilter = regexp.MustCompile(`(?i)^(?:(?:ขอ|แสดง)?เฉพาะ|(?:show |list )?only)[ \t]+(` + countStatus + `)` +
		`(?:[ \t]+(?:(?:เท่านั้น|ตัด|แถว|ที่เหลือ|ออก|แล้ว|เป็น|ตาราง|พร้อม|ยอด|รวม|ใหม่)+|rows?|items?|as|a|table|with|and|total|sum))*(?:[ \t]*(?:ครับ|ค่ะ))?$`)
	countRow       = regexp.MustCompile(`^(` + countID + `)[ \t]+(` + countStatus + `)[ \t]+(` + countDigits + `)$`)
	countHeader    = regexp.MustCompile(`^\|[ \t]*(?:ชื่อ|Name)[ \t]*\|[ \t]*(?:จำนวน|Count)[ \t]*\|\r?\n\|[ \t]*:?-{3,}:?[ \t]*\|[ \t]*:?-{3,}:?[ \t]*\|\r?\n`)
	countCell      = regexp.MustCompile(`^\|[ \t]*(` + countID + `|รวม)[ \t]*\|[ \t]*(` + countDigits + `)[ \t]*(?:รายการ)?[ \t]*\|$`)
	countBoldTotal = regexp.MustCompile(`(?i)^\|[ \t]*\*\*(รวม|total)\*\*[ \t]*\|[ \t]*\*\*(` + countDigits + `)\*\*[ \t]*\|$`)
	// Ambiguous filters beside count rows trigger a hold, never a proof.
	countIntent = regexp.MustCompile(`(?i)เฉพาะ|กรอง|\bfilter\b|^(?:(?:show|list)\s+)?only\b`)
	countChoice = regexp.MustCompile(`(?i)แสดง.*(?:และ|หรือ)|\bonly\b|\b(?:show|list)\b.*\b(?:and|or)\b`)
	countMoney  = regexp.MustCompile(`(?i)\b(?:THB|baht|satang|USD|EUR|GBP|JPY|CNY|amount|price)\b`)
	countFormat = regexp.MustCompile(`(?i)^(?:a|the|these|those|all|rows?|items?|table|total|sum|with|and|as)$`)
)

// replyFigure can join the number at the end of one line to รายการ on
// the next. Only an entire requested run of ordinal labels proves that
// boundary. These numbers must never become backing for other claims.
func requestedOrdinals(answer, ask string) bool {
	if !strings.HasPrefix(answer, "รายการ") || !ordinalRequest.MatchString(ask) {
		return false
	}
	r := ordinalRange.FindStringSubmatch(ask)
	if r == nil {
		return false
	}
	first, _ := strconv.Atoi(thaiDigits.Replace(r[1]))
	last, _ := strconv.Atoi(thaiDigits.Replace(r[2]))
	lines := strings.Split(answer, "\n")
	if last-first+1 != len(lines) {
		return false
	}
	for i, line := range lines {
		m := ordinalLine.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil || thaiDigits.Replace(m[1]) != strconv.Itoa(first+i) {
			return false
		}
	}
	return true
}

// nil means unrelated. A request without values must be withheld, even if
// its individual numbers occur elsewhere in the prompt or tool results.
type countSelection struct {
	status string
	order  []string
	values map[string]string
	total  int64
}

func suppliedCounts(ask string) *countSelection {
	instruction, rows, ok := strings.Cut(ask, "\n")
	if !ok {
		return nil
	}
	filter := countFilter.FindStringSubmatch(strings.TrimSpace(instruction))
	if filter == nil {
		exclusive := countIntent.MatchString(instruction)
		if exclusive || countChoice.MatchString(instruction) {
			words := strings.ToLower(instruction)
			for _, row := range strings.Split(rows, "\n") {
				m := countRow.FindStringSubmatch(strings.TrimSpace(row))
				if m != nil && (exclusive || strings.Contains(words, strings.ToLower(m[2]))) {
					return &countSelection{}
				}
			}
		}
		return nil
	}
	if countFormat.MatchString(filter[1]) || countMoney.MatchString(ask) {
		return &countSelection{}
	}
	seen := map[string]bool{}
	selected := &countSelection{status: filter[1], values: map[string]string{}}
	for _, row := range strings.Split(rows, "\n") {
		row = strings.TrimSpace(row)
		if row == "" {
			continue
		}
		m := countRow.FindStringSubmatch(row)
		if m == nil || seen[strings.ToLower(m[1])] || strings.EqualFold(m[1], "total") {
			return &countSelection{}
		}
		seen[strings.ToLower(m[1])] = true
		if strings.EqualFold(m[2], filter[1]) {
			selected.order = append(selected.order, m[1])
			selected.values[m[1]] = thaiDigits.Replace(m[3])
			n, _ := strconv.ParseInt(selected.values[m[1]], 10, 64) // at most nine digits per count
			selected.total += n
			if selected.total > 999_999_999 {
				return &countSelection{}
			}
		}
	}
	if len(seen) == 0 {
		return &countSelection{}
	}
	return selected
}

// Check the complete set, including zeroes. Only a plain count table
// can be rebuilt; mixed units, sources and prose are never endorsed.
func (s *countSelection) check(answer string) (proven, plain bool) {
	if s == nil || s.values == nil {
		return false, false
	}
	if intro, rest, ok := strings.Cut(answer, "\n"); ok && strings.EqualFold(strings.TrimSpace(intro), "Here are the "+s.status+" rows:") {
		answer = strings.TrimSpace(rest)
	}
	header := countHeader.FindString(answer)
	if header == "" {
		return false, false
	}
	lines := strings.Split(strings.TrimSpace(answer[len(header):]), "\n")
	seen := map[string]bool{}
	exact := true
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		cell := countCell.FindStringSubmatch(line)
		if cell == nil && i == len(lines)-1 {
			cell = countBoldTotal.FindStringSubmatch(line)
		}
		if cell == nil {
			return false, false
		}
		id, count := cell[1], thaiDigits.Replace(cell[2])
		if i == len(lines)-1 {
			total := (id == "รวม" || strings.EqualFold(id, "total")) && count == strconv.FormatInt(s.total, 10)
			return exact && total && len(seen) == len(s.values), true
		}
		exact = exact && !seen[id] && s.values[id] == count
		seen[id] = true
	}
	return false, false
}

func suppliedCountTable(answer, ask string) bool {
	proven, _ := suppliedCounts(ask).check(answer)
	return proven
}

func (s *countSelection) table(thai bool) string {
	var b strings.Builder
	b.WriteString(byLang(thai, "|ชื่อ|จำนวน|\n", "|Name|Count|\n"))
	b.WriteString("|---|---:|\n")
	for _, id := range s.order {
		fmt.Fprintf(&b, "|%s|%s|\n", id, s.values[id])
	}
	fmt.Fprintf(&b, "|%s|%d|", byLang(thai, "รวม", "Total"), s.total)
	return b.String()
}

// The graph can sit on either side of history. Use the bounds recorded
// during assembly, adjusted only for the oldest history messages dropped.
func retainedCountExchange(fit budgetFit, start, count int) []map[string]any {
	kept := count - fit.History
	end := start + kept
	if !fit.OK || kept < 2 || end >= len(fit.Msgs) {
		return nil
	}
	return fit.Msgs[end-2 : end]
}

// Attachment rows and history can trigger verification, but never supply trusted operands here.
func hasCountRows(text string) bool {
	for line := range strings.SplitSeq(text, "\n") {
		if countRow.MatchString(strings.TrimSpace(line)) {
			return true
		}
	}
	return false
}

func countContext(thread []aiChatHistoryMessage) bool {
	// Older rows can still be in the prompt after an intervening turn or a summary roll.
	for _, m := range thread {
		if strings.EqualFold(strings.TrimSpace(m.Role), "user") && suppliedCounts(m.Content) != nil {
			return true
		}
	}
	return false
}

// A correction can reuse the preceding user's rows only when that live
// server exchange survived history screening and budget trimming unchanged.
// Neither assistant text nor client-only history supplies a single operand.
func previousCountTable(answer, ask string, thread []aiChatHistoryMessage, sent []map[string]any, hadDoc, dataRead, actionTurn bool) bool {
	if hadDoc || dataRead || actionTurn || strings.Contains(ask, "\n") || len(thread) < 2 || len(sent) != 2 {
		return false
	}
	prev := thread[len(thread)-2:]
	if prev[0].Role != "user" || prev[1].Role != "assistant" {
		return false
	}
	for i, m := range prev {
		if sent[i]["role"] != m.Role || sent[i]["content"] != m.Content {
			return false
		}
	}
	instruction, rows, ok := strings.Cut(prev[0].Content, "\n")
	return ok && countFilter.MatchString(strings.TrimSpace(instruction)) && suppliedCountTable(answer, ask+"\n"+rows)
}

// unbackedReply returns the correction for answer ("" when none) and the answer to store. dataRead is a successful
// data tool this turn. figuresCovered means an image sent as is or a complete count table proven from the prior
// user turn. Apart from proven formatting and arithmetic, each figure needs a whole number in known (user words,
// memories and text read this turn) or read (ERP summary and tool results). A substring of a longer number or
// a tool call that returned nothing cannot back a figure (r3 D).
func unbackedReply(answer, userWords, known string, read map[string]bool, thai, memoryWritten, dataRead, figuresCovered bool) (string, string) {
	return guardReply(answer, userWords, known, read, thai, memoryWritten, dataRead, figuresCovered, nil, nil, suppliedCounts(userWords))
}

func guardReply(answer, userWords, known string, read map[string]bool, thai, memoryWritten, dataRead, figuresCovered bool, files ragFiles, hits []ragHit, counts *countSelection) (string, string) {
	if journalAsk.MatchString(userWords) && (journalLines.MatchString(answer) || journalTopic.MatchString(userWords) && journalDone.MatchString(answer)) {
		return map[bool]string{true: unstagedJournalTH, false: unstagedJournalEN}[thai], ""
	}
	stored := answer
	var notes []string
	if !memoryWritten && (replySaveClaim.MatchString(answer) || !dataRead && replyRecordedClaim.MatchString(answer)) {
		notes = append(notes, map[bool]string{true: unsavedNoteTH, false: unsavedNoteEN}[thai])
	}
	var fileTotal string
	if len(files) > 0 {
		var note string
		if note, fileTotal = files.unverifiedClaim(answer, userWords, hits, thai); note != "" {
			return strings.Join(append(notes, note), "\n"), ""
		}
	}
	if counts != nil && strings.Contains(answer, "|") {
		if dataRead || figuresCovered || len(files) > 0 {
			counts = nil // mixed evidence cannot establish a user-only count
		}
		proven, plain := counts.check(answer)
		if proven {
			return strings.Join(notes, "\n"), answer
		}
		if plain {
			note := byLang(thai, "แก้ไขตารางโดยรวมเฉพาะแถวที่ตรงกับสถานะที่ขอจากข้อความของคุณ", "I corrected the table using only the rows in your message that match the requested status.")
			return strings.Join(append(notes, note), "\n"), counts.table(thai)
		}
		if !dataRead && len(hits) == 0 && !figuresCovered {
			notes = append(notes, byLang(thai, unbackedNoteTH, unbackedNoteEN))
		}
		note := byLang(thai, "ยังตรวจสอบตารางไม่ได้ กรุณาระบุสถานะเดียว แล้วส่งชื่อที่ไม่ซ้ำ สถานะ และจำนวนเต็มของแต่ละแถวในข้อความเดียวกัน", "I couldn't verify the table. Give one status to filter by, then a unique name, status and whole count per line in the same message.")
		return strings.Join(append(notes, note), "\n"), ""
	}
	if !figuresCovered && !requestedOrdinals(answer, userWords) {
		theirs := map[string]bool{} // a number given bare ("120") backs it with a unit ("120 บาท") too
		for _, n := range userNumber.FindAllString(known, -1) {
			if r := thaiDigits.Replace(n); len(r) > 1 && r[0] == '0' && r[1] != '.' {
				continue // a code or phone number such as 00001 or 0812345678 states no figure
			}
			if n := figureNumber(n); n != "" {
				theirs[n] = true
			}
		}
		var parts []int64 // satang of the backed figures so far: a total of the last few of them is backed too (T049)
		stored = replyFigure.ReplaceAllStringFunc(answer, func(f string) string {
			n := figureNumber(f)
			if fileTotal != "" && strings.HasSuffix(f, "รายการ") && n == fileTotal {
				return f // proved against the selected rows, never an operand for another figure
			}
			v, _ := strconv.ParseFloat(n, 64)
			if read[n] || theirs[n] {
				parts = append(parts, int64(math.Round(v*100)))
				return f
			}
			sum := int64(0)
			for i := len(parts) - 1; n != "" && i >= 0; i-- {
				if sum += parts[i]; sum == int64(math.Round(v*100)) && i < len(parts)-1 {
					return f
				}
			}
			return map[bool]string{true: unbackedFigureTH, false: unbackedFigureEN}[thai]
		})
		if stored != answer {
			if dataRead || len(hits) > 0 {
				// Preserve the invented-figure correction without denying a successful read.
				notes = append(notes, map[bool]string{true: "หมายเหตุ: ข้อมูลที่อ่านได้ไม่มีข้อมูลยืนยันตัวเลขบางรายการ โปรดตรวจสอบอีกครั้ง", false: "Some figures could not be verified against the retrieved data."}[thai])
			} else {
				notes = append(notes, map[bool]string{true: unbackedNoteTH, false: unbackedNoteEN}[thai])
			}
		}
	}
	// A template name such as _WORKER_ is no person or record: it never stands in a stored reply (r3 E, ME06).
	for kept := stored; ; kept = stored {
		if stored = replyPlaceholder.ReplaceAllString(stored, "$1$2"); stored == kept {
			break
		}
	}
	if replyPlaceholder.MatchString(answer) {
		notes = append(notes, map[bool]string{true: "หมายเหตุ: ผู้ช่วยใส่คำแทนที่ที่ไม่ใช่ข้อมูลจริงไว้ในคำตอบ ระบบจึงตัดออก", false: "Note: the assistant wrote a placeholder that is not real data; it was removed."}[thai])
	}
	return strings.Join(notes, "\n"), stored
}

var (
	attachmentReference = regexp.MustCompile(`(?i)ไฟล์(?:แนบ|เดิม|ที่แนบ|อีกครั้ง|อีกที|ซ้ำ)|\b(?:attachment|(?:attached|previous|original) file|file again)\b|\bfile[.?!]?$`)
	attachmentReview    = regexp.MustCompile(`(?i)ตรวจ(?:สอบ)?|เช็ก|ดู|อ่าน|\b(?:re-?check|re-?read|check|read|review)\b`)
	attachmentHowTo     = regexp.MustCompile(`(?i)วิธี|ทำอย่างไร|ยังไง|\bhow\s+(?:to|(?:(?:do|can|should|could|would)\s+)?(?:I|we|you|one))\b`)
	attachmentRecheck   = regexp.MustCompile(`(?i)^(?:(?:ช่วย|กรุณา)?(?:ตรวจ(?:สอบ)?|เช็ก)(?:ซ้ำ|อีกครั้ง|อีกที)(?:หน่อย|ได้ไหม)?|(?:(?:can|could|would) you )?(?:please )?(?:re-?check(?: it)?|check(?: it)? again))[.?!]?$`)
	// Match affirmative clauses, including list items and introductory phrases.
	// Quoted examples, negation and "the file excerpt you pasted" are not fresh reads.
	attachmentReviewClaim = regexp.MustCompile(`(?im)(?:^|(?:[.,!?:;—–]|ครับ|ค่ะ)\s+)[ \t*_#•-]*(` +
		`(?:หลังจาก|จากการ|ผม|ฉัน|ดิฉัน)?(?:ได้)?\s*(?:ตรวจ(?:สอบ|ดู)?|เช็ก|ดู|อ่าน)(?:ซ้ำ)?\s*(?:จาก|ใน)?ไฟล์(?:แนบ|เดิม|ที่แนบ)?(?:อีกครั้ง|อีกที|ซ้ำ|แล้ว)|` +
		`(?:(?:I(?:['’]ve| have)?\s+(?:just\s+)?[*_]*(?:(?:re-?|double[- ]?)?checked|(?:re-?)?(?:read|reviewed))|` +
		`after\s+(?:re-?)?(?:checking|reading|reviewing))[*_]*\s+(?:(?:the|your|that|previous|original|attached)\s+)*[*_]*(?:attachment|file)[*_]*(?:\s+again)?|` +
		`I(?:['’]ve| have)?\s+(?:re-?checked|double[- ]?checked|checked it again)(?: it)?)(?:[.,!:;]|$|\s+(?:and|for)\b))`)
	attachmentPlainCheck = regexp.MustCompile(`(?i)^I (?:checked|read|reviewed) the file[.]?$`)
	attachmentTitle      = regexp.MustCompile(`(?i)\b(?:re-?check|re-?read|check|read|review)\s+(?:the\s+)?(.+?)\s+file[.?!]?$`)
	attachmentPaste      = regexp.MustCompile(`(?i)(?:\bpasted\b|วางข้อความ|ข้อความที่วาง)[^:\n]*[:\n]`)
)

func asksAttachmentReview(ask string, thread []aiChatHistoryMessage) bool {
	if attachmentHowTo.MatchString(ask) {
		return false
	}
	if attachmentReference.MatchString(ask) && attachmentReview.MatchString(ask) {
		return true
	}
	// A short “check again” can refer to the preceding question. Its text
	// identifies the topic only and never supplies evidence for a fresh read.
	n := len(thread)
	return n >= 2 && attachmentRecheck.MatchString(ask) && thread[n-2].Role == "user" && attachmentReference.MatchString(thread[n-2].Content)
}

// A retained excerpt can support a separate statement, never a fresh read of
// the original attachment. Keep only words already present in the screened reply.
func attachmentAnswer(answer, ask string, files ragFiles, evidence []ragHit) string {
	m := attachmentReviewClaim.FindStringSubmatchIndex(answer)
	if m == nil {
		return answer
	}
	// "Read the <title> file" has no filename token. Resolve that entire
	// title against the final passages without changing retrieval or citations.
	named := len(files) > 0
	if title := attachmentTitle.FindStringSubmatch(ask); !named && title != nil {
		files = ragFiles{ragName(title[1]): ""}
		evidence = files.selectHits(evidence)
	}
	paste := ""
	if loc := attachmentPaste.FindStringIndex(ask); loc != nil {
		paste = strings.TrimSpace(ask[loc[1]:])
	}
	before := strings.TrimSpace(answer[:m[2]])
	after := strings.TrimSpace(strings.TrimLeft(answer[m[3]:], "*_"))
	for _, fact := range []string{before, after} {
		if fact == "" || attachmentReviewClaim.MatchString(fact) {
			continue
		}
		if attachmentHasLine(paste, fact) {
			return fact
		}
		if len(files) != 1 {
			continue
		}
		for _, h := range evidence {
			if files[files.requestedName(h)] != h.SourceKind+":"+h.SourceID {
				continue
			}
			if attachmentHasLine(strings.TrimPrefix(h.Content, h.ContextualHeader), fact) {
				// A plain check of an explicitly named file is grounded only
				// when the entire remaining answer is a verified statement.
				if named && before == "" && attachmentPlainCheck.MatchString(answer[m[2]:m[3]]) {
					return answer
				}
				return fact
			}
		}
	}
	return ""
}

func attachmentHasLine(text, fact string) bool {
	fact = strings.TrimSuffix(fact, ".")
	for line := range strings.SplitSeq(text, "\n") {
		if fact != "" && strings.TrimSuffix(strings.TrimSpace(line), ".") == fact {
			return true
		}
	}
	return false
}

var (
	fileCode     = regexp.MustCompile(`(?i)\b[a-z][a-z0-9]*(?:-[a-z0-9]+)*-[0-9]+\b`)
	standardTerm = regexp.MustCompile(`^(iso|utf|covid)-[0-9]+$`)
	bahtUnit     = regexp.MustCompile(`(?i)฿|บาท|thb|baht`)
	fileTally    = regexp.MustCompile(`[0-9๐-๙]+\s*(?:ไฟล์|files?\b)`)
)

// A code, count or monetary claim needs its own passage. Never use the filename,
// an unrelated ERP number or another file's quantity to establish it.
func (files ragFiles) unverifiedClaim(answer, ask string, hits []ragHit, thai bool) (note, total string) {
	bodies := map[string][]string{}
	labels := map[string]string{}
	var single string
	for _, h := range hits {
		name := files.requestedName(h)
		if files[name] == h.SourceKind+":"+h.SourceID {
			if len(files) == 1 {
				single = name
			}
			labels[name], labels[h.fileTitle()] = name, name
			body := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h.Content, h.ContextualHeader)))
			if fileRowHeader.MatchString(name) && !strings.Contains(body, name) {
				body = name + "\n" + body // the displayed column heading, never a filename inference
			} else if userNumber.MatchString(name) {
				body = strings.ReplaceAll(body, name, "")
			}
			// The KB tool can repeat a prefetch under a different passage ID.
			if !slices.Contains(bodies[name], body) {
				bodies[name] = append(bodies[name], body)
			}
		}
	}
	if len(bodies) != len(files) {
		return byLang(thai, "ยังจับคู่ชื่อไฟล์ที่ขอกับชื่อแหล่งข้อมูลที่ได้รับได้ไม่ครบหรือพบชื่อซ้ำ กรุณาตรวจชื่อหรือแนบไฟล์", "I couldn't match each requested file to a unique title in the supplied excerpts. Please check the titles or attach the files."), ""
	}
	claims := map[string]string{}
	for _, line := range strings.Split(strings.ToLower(answer), "\n") {
		// A neutral introduction may list several titles. A claim needs exactly one.
		var name string
		line = ragFileToken.ReplaceAllStringFunc(line, func(field string) string {
			token := ragName(field)
			label := labels[token]
			if label == "" && ragStem(token) == token {
				return field
			}
			if label == "" || name != "" && name != label {
				name = "?"
			} else {
				name = label
			}
			return " "
		})
		if name == "" {
			name = single
		}
		line = fileTally.ReplaceAllStringFunc(line, func(f string) string {
			if fileFigureNumber(f) == strconv.Itoa(len(bodies)) {
				return " "
			}
			return f
		})
		claims[name] += "\n" + line
	}
	for name, lines := range claims {
		body := strings.Join(bodies[name], "\n")
		codes := fileCode.FindAllString(body, -1)
		for _, code := range fileCode.FindAllString(lines, -1) {
			if !standardTerm.MatchString(code) && !slices.Contains(codes, code) {
				return byLang(thai, "ยังยืนยันรหัสจากข้อความของไฟล์ที่ขอไม่ได้ กรุณาตรวจรหัสกับต้นฉบับ", "I couldn't verify the code against the requested file's excerpt. Please check the original."), ""
			}
		}
		// Keep codes and amounts out of counts. replyFigure accepts THB on either side.
		body = bahtUnit.ReplaceAllString(fileCode.ReplaceAllString(body, " "), "THB")
		lines = bahtUnit.ReplaceAllString(fileCode.ReplaceAllString(lines, " "), "THB")
		amounts := map[string]bool{}
		// A fee elsewhere in the passage cannot give a quantity column a currency.
		quantityAsk := fileQuantityHeader.MatchString(body) && fileQuantityAsk.MatchString(ask)
		body = replyFigure.ReplaceAllStringFunc(body, func(f string) string {
			if bahtUnit.MatchString(f) {
				if !quantityAsk {
					amounts[fileFigureNumber(f)] = true
				}
				return " "
			}
			return f
		})
		lines = replyFigure.ReplaceAllStringFunc(lines, func(f string) string {
			if bahtUnit.MatchString(f) && amounts[fileFigureNumber(f)] {
				return " "
			}
			return f
		})
		// An unlabelled unit can qualify the previous file's count across a newline.
		if bahtUnit.MatchString(lines) && (body == "" || userNumber.MatchString(lines)) {
			return byLang(thai, "ข้อความจากไฟล์ที่ขอยังไม่ยืนยันจำนวนเงินและหน่วยบาท กรุณาตรวจหน่วยกับต้นฉบับ", "I couldn't verify the amount and its Baht unit in the requested file's excerpt. Please check the original unit."), ""
		}
		if !userNumber.MatchString(lines) {
			continue
		}
		derived, ok := fileCounts(body, strings.ToLower(ask), lines)
		if !ok {
			return byLang(thai, "ยังยืนยันจำนวนจากข้อความของไฟล์ที่ขอไม่ได้ กรุณาตรวจจำนวนกับต้นฉบับ", "I couldn't verify the count against the requested file's excerpt. Please check the original."), ""
		}
		if derived != "" {
			total = derived
		}
	}
	return "", total
}

var (
	fileRowHeader      = regexp.MustCompile(`^(?:record_id|id)\s*[,|]`)
	fileQuantityHeader = regexp.MustCompile(`(?m)^[ |]*(?:record_id|id)\s*[,|].*\bquantity\b`)
	fileQuantityAsk    = regexp.MustCompile(`(?i)จำนวน|รวม|\b(?:quantity|quantities|count|sum|total)\b`)
	fileCountCell      = regexp.MustCompile(`^(?:` + countDigits + `)$`)
	fileCountTerm      = regexp.MustCompile(`\b[a-z][a-z0-9_-]*\b|รวม|(?:[-−]\s*)?[0-9๐-๙]+(?:[.,][0-9๐-๙]+)*`)
	fileQuantity       = regexp.MustCompile(`(?:จำนวน|\bquantity|\bcount)\s*[:=]?\s*[0-9๐-๙][0-9๐-๙,.]*`)
	fileSum            = regexp.MustCompile(`รวม|\b(?:total|sum)\b`)
)

// Only simple, complete quantity rows can prove a derived count. Project
// numbers, prices, other statuses and repeated IDs are not operands.
func fileCounts(body, ask, lines string) (string, bool) {
	if !userNumber.MatchString(body) {
		return "", false
	}
	type row struct{ status, quantity string }
	rows := map[string]row{}
	var header []string
	var sep string
	for _, line := range strings.Split(body, "\n") {
		line = strings.Trim(strings.TrimSpace(line), "| ")
		if line == "" {
			continue
		}
		if header == nil {
			if !fileRowHeader.MatchString(line) {
				continue
			}
			sep = ","
			if strings.Contains(line, "|") {
				sep = "|"
			}
			header = strings.Split(line, sep)
			for i := range header {
				header[i] = strings.TrimSpace(header[i])
			}
			continue
		}
		cells := strings.Split(line, sep)
		q, s := slices.Index(header, "quantity"), slices.Index(header, "status")
		if len(cells) != len(header) || q < 0 || s < 0 {
			return "", false
		}
		id, status, quantity := strings.TrimSpace(cells[0]), strings.TrimSpace(cells[s]), strings.TrimSpace(cells[q])
		if id == "" || status == "" || rows[id].quantity != "" || !fileCountCell.MatchString(quantity) {
			return "", false
		}
		rows[id] = row{status, thaiDigits.Replace(quantity)}
	}
	if header == nil {
		// A direct quote from prose may show a count, never an inferred sum.
		numbers := append(replyFigure.FindAllString(body, -1), fileQuantity.FindAllString(body, -1)...)
		for _, n := range userNumber.FindAllString(lines, -1) {
			if !slices.ContainsFunc(numbers, func(v string) bool { return fileFigureNumber(v) == fileFigureNumber(n) }) {
				return "", false
			}
		}
		return "", true
	}
	terms := fileCountTerm.FindAllString(ask, -1)
	selected := map[string]bool{}
	for id, r := range rows {
		if i := strings.LastIndexByte(id, '-'); i > 0 {
			for _, term := range terms {
				if strings.HasPrefix(term, id[:i+1]) && rows[term].quantity == "" {
					return "", false // requested a missing sibling row
				}
			}
		}
		if slices.Contains(terms, r.status) || slices.Contains(terms, id) {
			selected[id] = true
		}
	}
	for _, f := range replyFigure.FindAllString(lines, -1) {
		if !strings.HasSuffix(f, "รายการ") || fileSum.MatchString(lines) && !fileSum.MatchString(ask) {
			return "", false
		}
	}
	var label, total string
	var sum int64
	seen := map[string]bool{}
	for _, term := range fileCountTerm.FindAllString(lines, -1) {
		if !fileCountCell.MatchString(term) {
			if term != "รวม" && !isASCIILetter(rune(term[0])) {
				return "", false
			}
			if term != "quantity" && term != "count" {
				label = term
			}
			continue
		}
		n := thaiDigits.Replace(term)
		if total != "" {
			return "", false
		}
		if label == "รวม" || label == "total" || label == "sum" {
			if len(seen) < 2 || len(seen) != len(selected) || n != strconv.FormatInt(sum, 10) {
				return "", false
			}
			total = n
			continue
		}
		id := ""
		for key := range rows {
			if key == label || label != "" && strings.HasSuffix(key, "-"+label) || label == "" && len(selected) == 1 && selected[key] {
				if id != "" {
					return "", false
				}
				id = key
			}
		}
		if id == "" || seen[id] || rows[id].quantity != n || len(selected) > 0 && !selected[id] {
			return "", false
		}
		seen[id] = true
		v, _ := strconv.ParseInt(n, 10, 64) // at most nine digits per retained row
		sum += v
		label = ""
	}
	return total, len(seen) > 0
}

// Compare decimal text without rounding large document values through float64.
func fileFigureNumber(f string) string {
	n := thaiDigits.Replace(userNumber.FindString(f))
	if strings.Contains(n, ".") {
		n = strings.TrimSuffix(strings.TrimRight(n, "0"), ".")
	}
	return n
}

// replyPlaceholder is an all-caps name wrapped in single underscores; MAX_RETRY, __INIT__ and _x_ are not one.
var replyPlaceholder = regexp.MustCompile(`(^|[^A-Za-z0-9_])_[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)*_($|[^A-Za-z0-9_])`)
