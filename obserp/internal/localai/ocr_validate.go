package localai

import (
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Rule checks on scanned fields. Each check returns "" (pass) or a short plain-Thai reason that
// never repeats the value, so a reason is safe to log, store and show. A flagged field must be
// confirmed or corrected by the signed-in user before an approval built from the scan is staged.
const (
	ReasonIDLength       = "เลขประจำตัวต้องมี 13 หลัก"
	ReasonIDCheckDigit   = "เลขตรวจสอบหลักสุดท้ายของเลข 13 หลักไม่ถูกต้อง"
	ReasonHNFormat       = "รูปแบบ HN ต้องเป็นตัวเลข 6 ถึง 10 หลัก คั่นส่วนปีด้วย - / หรือเว้นวรรคได้ครั้งเดียว"
	ReasonANFormat       = "รูปแบบ AN ต้องเป็นตัวเลข 6 ถึง 10 หลัก คั่นส่วนปีด้วย - / หรือเว้นวรรคได้ครั้งเดียว"
	ReasonDateImpossible = "วันที่นี้ไม่มีอยู่จริงในปฏิทิน"
	ReasonDateFuture     = "วันที่เอกสารอยู่ในอนาคต"
	ReasonLineSum        = "ผลรวมรายการไม่เท่ากับยอดก่อนภาษี"
	ReasonTotalSum       = "ยอดก่อนภาษีบวกภาษีมูลค่าเพิ่มไม่เท่ากับยอดรวม"
	ReasonVATRate        = "ภาษีมูลค่าเพิ่มไม่เท่ากับ 7% ของยอดก่อนภาษี"
	ReasonDisagree       = "ค่าที่โมเดลอ่านได้ไม่ตรงกับค่าที่อ่านจากข้อความบนเอกสาร"
)

// bangkok is fixed UTC+7: Thailand has no daylight saving, and the tz database may be absent.
var bangkok = time.FixedZone("ICT", 7*3600)

// CheckThaiID checks a 13-digit Thai citizen or tax ID: length, then the Mod-11 check digit.
func CheckThaiID(raw string) string {
	value := normalizeTaxID(raw)
	if !taxDigits.MatchString(value) {
		return ReasonIDLength
	}
	if !ValidThaiTaxID(value) {
		return ReasonIDCheckDigit
	}
	return ""
}

// A printed "HN: 000123", "HN 12345/66" or "AN 691210-0001": upper case only, so the English word
// "an" never counts, and never inside a word (Thai letters count as letters here, unlike \b). A part
// after a space counts only when 2 to 4 digits end it, so an amount later on the line stays out.
var hnLabel = hospitalLabel("HN")
var anLabel = hospitalLabel("AN")

func hospitalLabel(tag string) *regexp.Regexp {
	return regexp.MustCompile(`(?m)(?:^|[^\p{L}\p{M}\p{N}_])` + tag + `[ \t]*[-:#.]?[ \t]*([0-9๐-๙]+(?:[-/][0-9๐-๙]+)*)(?: ([0-9๐-๙]{2,4})(?:[^0-9๐-๙,./-]|$))?`)
}

func CheckHN(number string) string { return checkHospitalNumber(number, ReasonHNFormat) }

func CheckAN(number string) string { return checkHospitalNumber(number, ReasonANFormat) }

func checkHospitalNumber(number, reason string) string {
	// HN and AN shape shared with the patient-data gate, so the two cannot drift.
	if !phiguard.ValidHospitalNumber(thaiDigits(strings.TrimSpace(number))) {
		return reason
	}
	return ""
}

var shortDMYDate = regexp.MustCompile(`^([0-9]{1,2})[/.-]([0-9]{1,2})[/.-]([0-9]{2}|[0-9]{4})$`)
var monthNameDate = regexp.MustCompile(`^([0-9]{1,2})\s+([ก-๙.]+(?:\s[ก-๙.]+)?|[A-Za-z]{3,9}\.?),?\s+([0-9]{2}|[0-9]{4})$`)

// CheckDocumentDate reads ISO, day/month/year (Thai order) and month-name dates with a Buddhist
// (25xx) or Gregorian year, and flags a date that cannot exist or lies after today
// in Bangkok. Text that is not a recognisable date passes: the parser already leaves it unknown.
func CheckDocumentDate(raw string, now time.Time) string {
	s := thaiDigits(strings.TrimSpace(raw))
	atoi := func(s string) int { n, _ := strconv.Atoi(s); return n }
	var year, month, day int
	var yearText string
	if m := isoDate.FindStringSubmatch(s); m != nil {
		year, month, day = atoi(m[1]), atoi(m[2]), atoi(m[3])
	} else if m := shortDMYDate.FindStringSubmatch(s); m != nil {
		day, month, yearText = atoi(m[1]), atoi(m[2]), m[3]
	} else if m := monthNameDate.FindStringSubmatch(s); m != nil {
		if day, month, yearText = atoi(m[1]), monthNumber(m[2]), m[3]; month == 0 {
			return ""
		}
	} else {
		return ""
	}
	if yearText != "" {
		year = atoi(yearText)
		// Two-digit years: 60-99 are Buddhist 2560-2599 and 00-59 Gregorian 2000-2059, so both
		// eras read right for documents dated 2017 to 2056 (e.g. "05/12/69" and "10/12/26").
		if len(yearText) == 2 && year >= 60 {
			year += 2500
		} else if len(yearText) == 2 {
			year += 2000
		}
	}
	if year >= 2400 {
		year -= 543
	}
	d := time.Date(year, time.Month(month), day, 0, 0, 0, 0, bangkok)
	if month < 1 || month > 12 || day < 1 || d.Day() != day || int(d.Month()) != month {
		return ReasonDateImpossible
	}
	if y, m, dd := now.In(bangkok).Date(); d.After(time.Date(y, m, dd, 0, 0, 0, 0, bangkok)) {
		return ReasonDateFuture
	}
	return ""
}

// Satang slack for a printed sum: one satang per rounded line, at least one.
func amountSlack(lines int) int64 {
	if lines < 1 {
		return 1
	}
	return int64(lines)
}

func near(a, b, slack int64) bool { return a-b <= slack && b-a <= slack }

// Cash totals are often rounded to 25 satang or to the whole baht, up, down or to the nearest, so a
// total that ends that way may sit up to one step from the exact sum.
func cashSlack(total int64) int64 {
	switch {
	case total%100 == 0:
		return 99
	case total%25 == 0:
		return 24
	}
	return 0
}

// A service charge adds to, and a discount line takes from, the amount VAT is charged on.
const percentPart = `(?:[ \t]*\(?[0-9๐-๙]+(?:\.[0-9๐-๙]+)?[ \t]*%\)?)`

var serviceChargeLabel = amountLabel(`(?:service[ \t]*charge|เซอร์วิสชาร์จ)` + percentPart + `?|ค่าบริการ` + percentPart)
var discountLabel = amountLabel(`(?:discount|ส่วนลด[ก-๙]*)` + percentPart + `?(?:[ \t]*[:.]?[ \t]*-)?`)

// printedAdjustment is every printed service charge minus every printed discount, in satang.
func printedAdjustment(layout string) int64 {
	adj := int64(0)
	for sign, label := range map[int64]*regexp.Regexp{1: serviceChargeLabel, -1: discountLabel} {
		for _, m := range label.FindAllStringSubmatch(layout, -1) {
			if v := PrintedMoneySatang(m[1]); v != nil {
				adj += sign * *v
			}
		}
	}
	return adj
}

// VATable base on mixed receipts, where VAT is 7% of the taxable part only.
var vatableLabel = amountLabel(`VATable(?:[ \t]+amount)?|มูลค่าที่ต้องเสียภาษี|มูลค่าที่เสียภาษี|ยอดที่ต้องเสียภาษี`)

// CheckAmounts returns flags keyed by field: lines vs subtotal, subtotal+VAT vs total, and VAT
// at 7% of the subtotal, a printed VATable base, or the VAT-inclusive total. Zero VAT (zero-rated
// or exempt) skips the rate check. A printed service charge or discount may sit between the
// subtotal and the VAT base, and a cash total may be rounded; each check passes with or without them.
func CheckAmounts(f OCRFields, text string) map[string]string {
	flags := map[string]string{}
	layout := strings.ReplaceAll(text, `\n`, "\n")
	slack, adj, cash := amountSlack(len(f.LineItems)), printedAdjustment(layout), int64(0)
	if f.TotalSatang != nil {
		cash = cashSlack(*f.TotalSatang)
	}
	if f.SubtotalSatang != nil && len(f.LineItems) > 0 {
		sum, complete := int64(0), true
		for _, item := range f.LineItems {
			if item.TotalSatang == nil {
				complete = false
				break
			}
			sum += *item.TotalSatang
		}
		// Lines may list the service charge or discount, or the subtotal may already include it.
		// VAT-inclusive line prices add up to the total instead of the subtotal.
		diff := sum - *f.SubtotalSatang
		if complete && !near(diff, 0, slack) && !near(diff, adj, slack) && !near(diff, -adj, slack) && (f.TotalSatang == nil || !near(sum, *f.TotalSatang, slack+cash)) {
			flags["subtotalSatang"] = ReasonLineSum
		}
	}
	if f.SubtotalSatang != nil && f.TotalSatang != nil {
		adjusted, base := f, *f.SubtotalSatang+adj
		adjusted.SubtotalSatang = &base
		if !sumsToTotal(f, slack+cash) && !sumsToTotal(adjusted, slack+cash) && !near(*f.SubtotalSatang, *f.TotalSatang, slack+cash) {
			flags["totalSatang"] = ReasonTotalSum
		}
	}
	if f.VATSatang != nil && *f.VATSatang != 0 {
		vat := *f.VATSatang
		sevenPct := func(base int64) int64 { return (base*7 + 50) / 100 }
		ok := false
		bases := []int64{}
		if f.SubtotalSatang != nil {
			bases = append(bases, *f.SubtotalSatang, *f.SubtotalSatang+adj)
		}
		if m := vatableLabel.FindStringSubmatch(layout); m != nil {
			if base := PrintedMoneySatang(m[1]); base != nil {
				bases = append(bases, *base)
			}
		}
		for _, base := range bases {
			ok = ok || near(vat, sevenPct(base), slack)
		}
		if f.TotalSatang != nil {
			// A rounded cash total moves the VAT drawn from it by under a tenth of the rounding step.
			s := slack + cash/10
			ok = ok || near(vat, (*f.TotalSatang*7+53)/107, s) || near(vat, sevenPct(*f.TotalSatang-vat), s)
		}
		if !ok && (len(bases) > 0 || f.TotalSatang != nil) {
			flags["vatSatang"] = ReasonVATRate
		}
	}
	return flags
}

// withPrintedAmounts fills amounts the parser left blank from their printed labels.
func withPrintedAmounts(f OCRFields, layout string) OCRFields {
	labels := labeledAmounts(layout)
	for key, target := range map[string]**int64{"subtotal": &f.SubtotalSatang, "vat": &f.VATSatang, "total": &f.TotalSatang, "wht": &f.WHTSatang} {
		if quote := labels[key]; *target == nil && quote != "" {
			*target = PrintedMoneySatang(quote)
		}
	}
	return f
}

// FieldFlags runs every rule over one scan. merged is the value the reviewer sees; regex is the
// deterministic reading of the same text; parseWarnings are the parser's own warnings (a printed
// label it overruled counts as a disagreement). Values the parser dropped are re-read from their
// printed labels, so an inconsistent amount is flagged instead of silently left blank.
func FieldFlags(merged, regex OCRFields, text string, parseWarnings []string, now time.Time) map[string]string {
	flags := map[string]string{}
	add := func(key, reason string) {
		if _, seen := flags[key]; !seen && reason != "" {
			flags[key] = reason
		}
	}
	layout := strings.ReplaceAll(text, `\n`, "\n")
	printed := withPrintedAmounts(merged, layout)
	if printed.Currency == nil || *printed.Currency == "THB" {
		for key, reason := range CheckAmounts(printed, text) {
			add(key, reason)
		}
	}
	date := ""
	if merged.Date != nil {
		date = *merged.Date
	} else if m := printedDateLabel.FindStringSubmatch(layout); m != nil {
		date = m[1]
	}
	add("date", CheckDocumentDate(date, now))
	if merged.TaxID != nil {
		add("taxId", CheckThaiID(*merged.TaxID))
	}
	for _, m := range citizenID.FindAllStringSubmatch(layout, -1) {
		if id := normalizeTaxID(m[1]); merged.TaxID == nil || id != normalizeTaxID(*merged.TaxID) {
			add("citizenId", CheckThaiID(id))
		}
	}
	for _, m := range hnLabel.FindAllStringSubmatch(layout, -1) {
		add("hn", CheckHN(m[1]+" "+m[2]))
	}
	for _, m := range anLabel.FindAllStringSubmatch(layout, -1) {
		add("an", CheckAN(m[1]+" "+m[2]))
	}
	differ := func(a, b *string) bool { return a != nil && b != nil && thaiDigits(*a) != thaiDigits(*b) }
	differMoney := func(a, b *int64) bool { return a != nil && b != nil && *a != *b }
	if differ(merged.Date, regex.Date) {
		add("date", ReasonDisagree)
	}
	if merged.TaxID != nil && regex.TaxID != nil && normalizeTaxID(*merged.TaxID) != normalizeTaxID(*regex.TaxID) {
		add("taxId", ReasonDisagree)
	}
	for key, pair := range map[string][2]*int64{"subtotalSatang": {merged.SubtotalSatang, regex.SubtotalSatang}, "vatSatang": {merged.VATSatang, regex.VATSatang}, "totalSatang": {merged.TotalSatang, regex.TotalSatang}, "whtSatang": {merged.WHTSatang, regex.WHTSatang}} {
		if differMoney(pair[0], pair[1]) {
			add(key, ReasonDisagree)
		}
	}
	for _, w := range parseWarnings {
		if key, ok := strings.CutSuffix(w, ": suggestion conflicts with the printed label; left unknown."); ok {
			add(key+"Satang", ReasonDisagree)
		}
	}
	return flags
}

// The document date as printed after its label, with a 2- or 4-digit year.
var printedDateLabel = regexp.MustCompile(`(?i)(?:date|วันที่)\s*[:.]?\s*([0-9๐-๙]{4}-[0-9๐-๙]{2}-[0-9๐-๙]{2}|[0-9๐-๙]{1,2}[/.-][0-9๐-๙]{1,2}[/.-](?:[0-9๐-๙]{4}|[0-9๐-๙]{2})|[0-9๐-๙]{1,2}\s+(?:[ก-๙.]+(?:\s[ก-๙.]+)?|[A-Za-z]{3,9}\.?),?\s+(?:[0-9๐-๙]{4}|[0-9๐-๙]{2}))`)

// ReviewMessage is the one line shown while a flagged scan field is still unhandled.
const ReviewMessage = "มีช่องจากเอกสารสแกนที่ไม่ผ่านการตรวจ: แก้ไขหรือยืนยันทุกช่องที่ติดธงก่อนบันทึก"

// PendingFlags returns the stored flags a reviewer has neither confirmed nor fixed. A flag is fixed
// when the reviewed value differs from the scanned one and passes its check again; a fixed amount
// re-runs every amount rule, and a new flag that raises must be confirmed too. Fields left nil in
// reviewed were not sent and count as unchanged.
// confirmed maps each confirmed key to the value the reviewer confirmed (see confirmationHolds).
func PendingFlags(scanned, reviewed OCRFields, flags map[string]string, text string, confirmed map[string]string, now time.Time) map[string]string {
	fixed := withPrintedAmounts(scanned, strings.ReplaceAll(text, `\n`, "\n"))
	changed, recheck := map[string]bool{}, map[string]string{}
	if d := reviewed.Date; d != nil && (scanned.Date == nil || *d != *scanned.Date) {
		fixed.Date, changed["date"] = d, true
		recheck["date"] = CheckDocumentDate(*d, now)
	}
	if id := reviewed.TaxID; id != nil && (scanned.TaxID == nil || normalizeTaxID(*id) != normalizeTaxID(*scanned.TaxID)) {
		fixed.TaxID, changed["taxId"] = id, true
		recheck["taxId"] = CheckThaiID(*id)
	}
	amountChanged := false
	overlay := func(key string, dst **int64, v *int64) {
		if v != nil && (*dst == nil || **dst != *v) {
			*dst, changed[key], amountChanged = v, true, true
		}
	}
	overlay("subtotalSatang", &fixed.SubtotalSatang, reviewed.SubtotalSatang)
	overlay("vatSatang", &fixed.VATSatang, reviewed.VATSatang)
	overlay("totalSatang", &fixed.TotalSatang, reviewed.TotalSatang)
	overlay("whtSatang", &fixed.WHTSatang, reviewed.WHTSatang)
	if amountChanged && (fixed.Currency == nil || *fixed.Currency == "THB") {
		for key, reason := range CheckAmounts(fixed, text) {
			recheck[key] = reason
		}
	}
	ok := func(key string) bool {
		value, seen := confirmed[key]
		return seen && confirmationHolds(key, value, reviewed, fixed)
	}
	pending := map[string]string{}
	for key, reason := range flags {
		if ok(key) || (changed[key] && recheck[key] == "") {
			continue
		}
		if again := recheck[key]; again != "" {
			reason = again
		}
		pending[key] = reason
	}
	for key, reason := range recheck {
		if reason != "" && !ok(key) {
			pending[key] = reason
		}
	}
	return pending
}

// confirmationHolds reports whether a confirmation still covers what the save carries: a field
// the form can edit holds only for the value confirmed (or "" when the save leaves the field out),
// so an edit after confirming is checked again. Values the form cannot edit (citizenId, hn, an,
// whtSatang) hold once confirmed. Amounts are satang integers.
func confirmationHolds(key, value string, reviewed, saved OCRFields) bool {
	value = strings.TrimSpace(value)
	same := func(sent bool, savedValue string) bool { return value == savedValue || (!sent && value == "") }
	text := func(p *string) string {
		if p == nil {
			return ""
		}
		return strings.TrimSpace(*p)
	}
	amount := func(p *int64) string {
		if p == nil {
			return ""
		}
		return strconv.FormatInt(*p, 10)
	}
	switch key {
	case "date":
		return same(reviewed.Date != nil, text(saved.Date))
	case "taxId":
		value = normalizeTaxID(value)
		return same(reviewed.TaxID != nil, normalizeTaxID(text(saved.TaxID)))
	case "subtotalSatang":
		return same(reviewed.SubtotalSatang != nil, amount(saved.SubtotalSatang))
	case "vatSatang":
		return same(reviewed.VATSatang != nil, amount(saved.VATSatang))
	case "totalSatang":
		return same(reviewed.TotalSatang != nil, amount(saved.TotalSatang))
	}
	return true
}
