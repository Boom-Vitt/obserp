// Package phiguard is the one patient-data gate. It finds Thai patient identifiers,
// clinical text and card numbers before text leaves for Google Workspace, is kept
// from an ASR transcript or an OCR scan, or goes into a Data Factory log, dataset or
// fine-tune. A finding names the rule, never the matched text.
package phiguard

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Rule names reported in findings, audit events and the status endpoint.
const (
	RuleThaiNationalID  = "thai_national_id"
	RuleHospitalNumber  = "hospital_number"
	RuleICD10           = "icd10_code"
	RuleClinicalTerm    = "clinical_term"
	RulePatientIdentity = "patient_identity"
	RuleCardPAN         = "card_pan"
	RuleUnscannable     = "unscannable_binary"
)

// Rules lists every rule Scan reports.
var Rules = []string{
	RuleThaiNationalID, RuleHospitalNumber, RuleICD10, RuleClinicalTerm,
	RulePatientIdentity, RuleCardPAN, RuleUnscannable,
}

// Field is one named part of a payload (subject, body, transcript, export file).
// Spoken marks a speech transcript, which gets the looser spoken-number rules.
type Field struct {
	Name   string
	Text   string
	Spoken bool
}

// Finding says which rule fired where. It never carries the matched text.
type Finding struct {
	Rule  string `json:"rule"`
	Field string `json:"field"`
	Count int    `json:"count"`
}

// ErrBlocked is wrapped by every Check refusal, so callers can answer 422 instead of 500.
var ErrBlocked = errors.New("blocked by the patient-data gate")

// Check returns nil when fields may pass, or an error that names the rules, never the text.
// It refuses a patient identifier, a card number or text it cannot scan. A clinical word
// or an ICD-10 code alone is not patient data, so it passes here; Scan still reports it,
// and the Google Workspace guard refuses on every Scan finding.
func Check(fields ...Field) error {
	blanked := make([]Field, len(fields))
	for i, f := range fields {
		blanked[i] = Field{Name: f.Name, Text: blankTaxIDs(f.Text), Spoken: f.Spoken}
	}
	if findings := scan(false, blanked); len(findings) > 0 {
		return fmt.Errorf("%w (%s)", ErrBlocked, strings.Join(RuleNames(findings), ","))
	}
	return nil
}

// RuleNames returns the distinct rule names in findings, sorted.
func RuleNames(findings []Finding) []string {
	var names []string
	for _, f := range findings {
		if !slices.Contains(names, f.Rule) {
			names = append(names, f.Rule)
		}
	}
	slices.Sort(names)
	return names
}

// HospitalNumberShape is an HN or AN as hospitals print it: digit parts split at
// most once by "-", "/" or a space. ValidHospitalNumber adds the 6-10 digit count.
// The gate and the scan validators share both.
const HospitalNumberShape = `[0-9]{2,}(?:[-/ ][0-9]{2,})?`

var reHospitalNumberWhole = regexp.MustCompile(`^` + HospitalNumberShape + `$`)

// ValidHospitalNumber reports whether n (Arabic digits) is a printed HN or AN.
func ValidHospitalNumber(n string) bool {
	digits := strings.NewReplacer("-", "", "/", "", " ", "").Replace(n)
	return reHospitalNumberWhole.MatchString(n) && len(digits) >= 6 && len(digits) <= 10
}

// blankTaxIDs replaces each labelled tax ID number with x, so Check does not
// read it as a national ID. Scan, and so outgoing mail, still sees it.
func blankTaxIDs(s string) string {
	// r10 (commander A1, strict): only a label the integration gate reads is a label; a written "\nTax ID" is no
	// label, so its number stays a national ID. A JSON reply or json.RawMessage column is read with its escapes
	// read decoded too (JSONReadings, item 271 A2), so a real break the server wrote as that escape still labels it.
	for _, m := range TaxIDLabel.FindAllStringSubmatchIndex(s, -1) {
		// The label is looked for in every reading Scan reads (D3g): NATIONAL_ID or HN_ before the number.
		// D3h: the label line and the line before it, whatever the break is written as, so the raw text and
		// its JSON give one verdict ("NATIONAL_ID", break, "Tax ID ...").
		// r10: never narrower than the raw line, so a path's literal "\notes" never cuts the label off, and the
		// raw window is read too, so the label is found in every spelling the integration gate finds it in.
		w := s[min(strings.LastIndexByte(s[:m[0]], '\n')+1, prevLineStart(lineBreaks(s), m[0])):m[2]]
		if rePatientLabelBefore.MatchString(w) || slices.ContainsFunc(readings(w, false), func(r reading) bool { return rePatientLabelBefore.MatchString(r.s) }) {
			continue
		}
		// The migrant rule (a number starting 00) names a person whatever label it carries (item 271 review 2); a
		// labelled DBD person-series number stays exempt, as review-970 keeps for sole proprietors.
		if d := asciiDigits(s[m[2]:m[3]]); len(d) == 13 && strings.HasPrefix(d, "00") {
			continue
		}
		s = s[:m[2]] + strings.Repeat("x", m[3]-m[2]) + s[m[3]:]
	}
	return s
}

// asciiDigits are the digits of s, Thai and full-width read as ASCII.
func asciiDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r = foldRune(r, true, dropMarks); r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// reAnyBreak is a line break raw or escaped once or more ("\n", "\\n" in JSON inside JSON).
var reAnyBreak = regexp.MustCompile(`\\+[nr]|\r|\x{2028}|\x{2029}`)

// lineBreaks writes every break as '\n' padded to the same length, so offsets hold.
func lineBreaks(s string) string {
	return reAnyBreak.ReplaceAllStringFunc(s, func(b string) string { return "\n" + strings.Repeat(" ", len(b)-1) })
}

// prevLineStart is where the last non-blank line before the line holding i starts.
func prevLineStart(lines string, i int) int {
	j := strings.LastIndexByte(lines[:i], '\n')
	for j >= 0 {
		k := strings.LastIndexByte(lines[:j], '\n')
		if strings.TrimSpace(lines[k+1:j]) != "" {
			return k + 1
		}
		j = k
	}
	return 0
}

func countHospitalNumbers(text string) int {
	n := len(reHospitalNo.FindAllStringIndex(text, -1))
	for _, re := range []*regexp.Regexp{reAdmissionNo, reBareHN} {
		eachNumber(re, text, func(m []int) {
			if ValidHospitalNumber(hnPart(text[m[2]:m[3]])) {
				n++
			}
		})
	}
	return n
}

// hnPart is the hospital number in a match of HospitalNumberShape: the part before its space when that part is
// valid on its own or the whole is not, so "AN 651187 128.50" reads 651187 and the amount stays (item 271
// review 2), while a number printed in two groups ("AN 66 12345") reads whole.
func hnPart(g string) string {
	if i := strings.IndexByte(g, ' '); i > 0 && (ValidHospitalNumber(g[:i]) || !ValidHospitalNumber(g)) {
		return g[:i]
	}
	return g
}

// eachNumber calls f with each match of re in text, offsets in text. r11: each search resumes on the number's
// (group 1) last digit, never after the character the pattern reads past it, so a short number that is dropped
// cannot eat the next label ("AN 12-AN 651187"). reAdmissionNo and reBareHN end group 1 in an ASCII digit and
// look back one character at most, so this reads as FindAll on the whole text. Check and Redact both use it.
func eachNumber(re *regexp.Regexp, text string, f func(m []int)) {
	for i := 0; ; {
		m := re.FindStringSubmatchIndex(text[i:])
		if m == nil {
			return
		}
		for k := range m {
			if m[k] >= 0 {
				m[k] += i
			}
		}
		f(m)
		i = m[3] - 1
	}
}

// hnDigits is a hospital or admission number in Arabic or Thai digits. Three
// characters, as Data Factory Redact always masked: a small clinic's "HN 105" counts.
const hnDigits = `[0-9๐-๙][0-9๐-๙/\-]{2,}`

// The label vocabulary. Detection and the tax-ID exemption read these same lists, so a label the
// detector knows always cancels the exemption (D3h: "H.N. Tax ID ..." passed).
const (
	hnLabelLatin = `(?i:\bh\.?n\.?|\bhospital\s+number)`
	hnLabelThai  = `เลข(?:ที่)?(?:ผู้ป่วย(?:นอก|ใน)?|รับไว้|รับผู้ป่วย(?:ใน)?|เวชระเบียน)|เลขประจำตัวผู้ป่วย|รหัสผู้ป่วย`
	idLabel      = `บัตรประชาชน|เลขประจำตัวประชาชน`
	patientWord  = `ผู้ป่วย|คนไข้|คนป่วย`
)

var (
	// A run of digits written with optional single dashes, dots or slashes, or up to two spaces.
	reDigitRun = regexp.MustCompile(`\d(?:(?:[\-./]| {1,2})?\d)+`)

	// HN/AN or a Thai label followed by a number, however it is punctuated
	// ("HN-1", "HN no. 1", "?hn=1", "เลขที่ผู้ป่วยนอก ๑"). Lower-case "an" is an
	// English word, so it needs a separator glued to it ("an-6600123") to count.
	reHospitalNo = regexp.MustCompile(`(?:` + hnLabelLatin + `|` + hnLabelThai + `)` +
		`\s*(?i:no\.?|number|เลขที่|\((?:AN|HN)\))?[\s\pP\pS]*` + hnDigits +
		`|\b[aA]n[:#\-=_]\s*` + hnDigits)

	// An admission number: "AN" then a colon, hash, bracket or space and the shape hospitals
	// print, with or without a letter and dash before it ("(AN) B-260001"), checked by
	// ValidHospitalNumber. "AN-2024001" and "A.N. 5531" are invoice and PO codes, not admissions.
	reAdmissionNo = regexp.MustCompile(`\bAN(?:(?:\s*[^\pL\pN\s\-./]){1,4}\s*|\s+)(?:(?i:no\.?|number|เลขที่)[\s:]*)?(?:[A-Z]{1,2}-)?(` + HospitalNumberShape + `)(?:[^0-9/\-]|[/\-]\D|$)`)

	// A bare HN with its year part ("6612345/67"), the shape the scan validators accept.
	reBareHN = regexp.MustCompile(`(?:^|[\s(:])([0-9]{5,8}/[0-9]{2})(?:[^0-9/]|$)`)

	// A Thai label then a name in Latin letters ("คนไข้ John Smith"). Untitled Thai
	// or English names after ผู้ป่วย/Patient are not matched: "ผู้ป่วยติดเตียง" and
	// "Patient Safety Goals" have the same shape.
	reLatinNameAfterThaiLabel = regexp.MustCompile(`(?:ผู้ป่วย|คนไข้)\s*[A-Z][a-z]+\s+[A-Z][a-z]+`)

	// TaxIDLabel is a labelled 13-digit tax ID; group 1 is the number. The scan
	// validators read the same label, and Check lets the number through: a
	// sole proprietor's tax ID is a taxpayer's number, not a patient's.
	TaxIDLabel = regexp.MustCompile(`(?:(?i:\btax\s*(?:id|no)\b)|\bT\.?I\.?N\b|เลข(?:ประจำตัว)?ผู้เสียภาษี(?:อากร)?)(?i:\s*(?:no\.?|number|เลขที่))?[\s:#.\-]*([0-9๐-๙][0-9๐-๙ -]{11,24}[0-9๐-๙])`)

	// A patient or national-ID label before a tax-labelled number cancels the exemption.
	// The Latin labels need a non-Latin letter after them, so "Hnin" or "ANNUAL" is not a label but
	// "HNเดิม" is (r10: a Thai letter after HN is a word break, as \b reads it).
	rePatientLabelBefore = regexp.MustCompile(`(?i:national\s*id|citizen\s*id|patient)|(?:` + hnLabelLatin + `|\bA\.?N)(?:[^A-Za-z]|$)|` +
		hnLabelThai + `|` + idLabel + `|` + patientWord)

	// ICD-10 shaped tokens, with or without the dot ("E11.9", "E119"), only
	// count in a clinical context, otherwise every part number such as "B12"
	// would block a purchase order.
	reICD10      = regexp.MustCompile(`(?i)\b[A-Z][0-9]{2}(?:\.?[0-9A-Z]{1,4})?\b`)
	reICDContext = regexp.MustCompile(`(?i)\bICD|\bP?Dx\b|\bdiagnos(?:is|es|ed)\b|วินิจฉัย|รหัสโรค`)

	reClinical = regexp.MustCompile(`(?i)\bdiagnos(?:is|es|ed)\b|\bHIV\b|\bGOP\s+patients?\b` +
		`|\bmedical\s+records?\b|\blab(?:oratory)?\s+results?\b|\bdischarge\s+summar(?:y|ies)\b` +
		`|วินิจฉัย|เวชระเบียน|ผลตรวจ|ผลแล็บ|ผลแลป|ผลเลือด|ประวัติการรักษา|ใบรับรองแพทย์|เอชไอวี`)

	// Links percent-encode Thai text and separators.
	rePercent = regexp.MustCompile(`(?:%[0-9A-Fa-f]{2})+`)

	// A labelled patient name ("ชื่อผู้ป่วย" not inside a phrase such as "ยืนยันชื่อผู้ป่วย"),
	// or a labelled date of birth followed by a date.
	rePatientIdentity = regexp.MustCompile(`(?i)\b(?:patient|pt)(?:'s)?\s*name\b|\bpatient\s*:` +
		`|\bpatient\s+(?:mr|mrs|ms|miss)\b` +
		`|(?:ผู้ป่วย|คนไข้)\s*(?:นาย|นาง|น\.ส\.|ด\.ช\.|ด\.ญ\.|เด็กชาย|เด็กหญิง|คุณ|ชื่อ|:|(?:mr|mrs|ms|miss)\b)` +
		`|(?:^|[^ก-๙])ชื่อ[\s\-]*(?:นามสกุล|สกุล)?\s*(?:ของ)?\s*(?:ผู้ป่วย|คนไข้)` +
		`|(?:\bDOB\b|\bdate\s+of\s+birth\b|\bbirth\s?date\b|วันเกิด|วันเดือนปีเกิด|เกิดวันที่|เกิดเมื่อ)[^\n\d]{0,24}\d{1,4}(?:[/.\-]\d|\s*(?i:[ก-ฮ]\.\s?[ก-ฮ]|มกรา|กุมภา|มีนา|เมษา|พฤษภา|มิถุนา|กรกฎา|สิงหา|กันยา|ตุลา|พฤศจิกา|ธันวา|jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec))`)
)

// "ผลตรวจ" (test result) is clinical; these continuations are back-office
// inspection, goods-receipt and stock-count results. "ผลตรวจนับเม็ดเลือด" is
// a blood count, so it stays clinical.
var benignAfterResult = []string{"สอบ", "รับ", "นับ"}

// groupedLayouts are the group sizes a national ID or a card number is
// written in: 1-4-5-2-1, 4-4-4-4, 4-6-5 (Amex), 4-6-4 (Diners), 4-4-4-4-3.
var groupedLayouts = []string{"14521", "4444", "465", "464", "44443"}

// The gate's readings (item 271 review 1). Check, Redact, the tax-ID exemption and ViewSpans read one set of
// spellings, and every new spelling is added beside the ones read before, never in place of one, so the gate
// never reads less than the build gate did (r271_differential_test.go).
//
// A view folds the digit, separator and mark variants someone could use, by accident or on purpose, to slip an
// identifier past the patterns. Digits: Thai and full-width digits read as ASCII, or kept, since a Thai digit is
// a word break the ASCII one is not ("๑HN 6612345"). Marks (every format character, variation selector and
// default-ignorable: zero-width, soft hyphen, bidi marks and isolates, the grapheme joiner): only the zero-width
// set the build gate dropped is dropped, all are dropped, or all read as a space ("x\u200bHN").
// A joint view (jointView) reads a mark between letters as a space at one joint of a word and drops the rest
// ("x<ZWSP>H<ZWSP>N"), up to maxJoints joints a word; past that Scan fails closed. A mark
// kept as written reads no wider than a space: no pattern takes a mark where it refuses a space.
const (
	dropLegacyMarks = iota // the build gate's normalize
	dropMarks
	spaceMarks
)

func isMark(r rune) bool {
	return unicode.In(r, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point)
}

// foldRune is a view for one rune; -1 drops it.
func foldRune(r rune, digits bool, marks int) rune {
	switch {
	case digits && r >= '๐' && r <= '๙': // Thai
		return '0' + (r - '๐')
	case digits && r >= '０' && r <= '９': // full-width
		return '0' + (r - '０')
	case isMark(r):
		switch {
		case marks == dropLegacyMarks && !strings.ContainsRune("\u200b\u200c\u200d\u2060\ufeff\u00ad", r):
			return r
		case marks == spaceMarks:
			return ' '
		}
		return -1
	case r >= '\u2010' && r <= '\u2015':
		return '-'
	case r != '\n' && r != '\r' && r != '\t' && unicode.IsSpace(r):
		return ' '
	}
	return r
}

// A reading is one spelling of a source text. When mapped (Redact, ViewSpans), byte j of s stands for
// src[from[j]:to[j]], so a match in s masks the source as written; Scan reads it unmapped (nil maps).
type reading struct {
	s        string
	from, to []int
}

// An edit replaces s[i:j] (i < j) with with; a list of them is sorted and does not overlap.
type edit struct {
	i, j int
	with string
}

func identity(s string, mapped bool) reading {
	r := reading{s: s}
	if mapped {
		r.from, r.to = make([]int, len(s)), make([]int, len(s))
		for j := range len(s) {
			r.from[j], r.to[j] = j, j+1
		}
	}
	return r
}

// apply makes the edits; the bytes put in stand for what the bytes they replace stood for.
func (r reading) apply(edits []edit) reading {
	if len(edits) == 0 {
		return r
	}
	var b strings.Builder
	var from, to []int
	if r.from != nil {
		from, to = make([]int, 0, len(r.s)), make([]int, 0, len(r.s))
	}
	last := 0
	for _, e := range append(edits, edit{len(r.s), len(r.s), ""}) {
		b.WriteString(r.s[last:e.i])
		b.WriteString(e.with)
		if r.from != nil {
			from, to = append(from, r.from[last:e.i]...), append(to, r.to[last:e.i]...)
			for range len(e.with) {
				from, to = append(from, r.from[e.i]), append(to, r.to[e.j-1])
			}
		}
		last = e.j
	}
	return reading{b.String(), from, to}
}

// replace is ReplaceAllString with a literal.
func (r reading) replace(re *regexp.Regexp, with string) reading {
	var edits []edit
	for _, m := range re.FindAllStringIndex(r.s, -1) {
		edits = append(edits, edit{m[0], m[1], with})
	}
	return r.apply(edits)
}

// fold reads r in one view. An invalid byte is no rune and stays as it is.
func (r reading) fold(digits bool, marks int) reading {
	var edits []edit
	for i, c := range r.s {
		if f := foldRune(c, digits, marks); f != c {
			e := edit{i, i + utf8.RuneLen(c), ""}
			if f >= 0 {
				e.with = string(f)
			}
			edits = append(edits, e)
		}
	}
	return r.apply(edits)
}

type view struct {
	r      reading
	digits bool
	marks  int
}

// views are the distinct views of src, the build gate's first. shortcut: each view reads the whole text, so text with
// marks and Thai digits throughout (a decoded 1 MiB non-image payload) costs six readings, about 20 s; read the
// other views only around the runes they change if large bodies reach a hot path.
func views(src reading) []view {
	var out []view
	for _, marks := range []int{dropLegacyMarks, dropMarks, spaceMarks} {
		for _, digits := range []bool{true, false} {
			r := src.fold(digits, marks)
			if !slices.ContainsFunc(out, func(v view) bool { return v.r.s == r.s }) {
				out = append(out, view{r, digits, marks})
			}
		}
	}
	for k := 1; k <= maxJoints; k++ {
		r, hit := jointView(src, k)
		if !hit {
			break
		}
		if !slices.ContainsFunc(out, func(v view) bool { return v.r.s == r.s }) {
			out = append(out, view{r, true, dropMarks})
		}
	}
	return out
}

// maxJoints is how many joints of one word the views split; Scan holds a word with more (fail closed).
const maxJoints = 8

// jointView reads src with a space at the k-th joint of every word and its other marks dropped (item 271 review 2).
// A joint is a mark between two ASCII letters or digits, or an ASCII letter beside a Thai or full-width digit, so
// "x<ZWSP>H<ZWSP>N 6612345" reads "x HN" at k=1 and "๑AN ๖๖๑๒๓๔๕" reads "1 AN 6612345", while a word with no mark
// and no foreign digit ("JOHN", "PLAN") is never split and Thai words (no joint runes) are left as they are.
func jointView(src reading, k int) (reading, bool) {
	var edits []edit
	n, hit, marks := 0, false, -1
	var prev rune
	for i, c := range src.s {
		if isMark(c) {
			if marks < 0 {
				marks = i
			}
			continue
		}
		switch {
		case !jointRune(c) || !jointRune(prev):
			n = 0
		case marks >= 0 || isASCIILetter(prev) != isASCIILetter(c) && (foreignDigit(prev) || foreignDigit(c)):
			if n++; n == k {
				hit = true
				if marks >= 0 {
					edits = append(edits, edit{marks, i, " "})
				} else {
					edits = append(edits, edit{i, i + utf8.RuneLen(c), " " + string(c)})
				}
			}
		}
		prev, marks = c, -1
	}
	return src.apply(edits).fold(true, dropMarks), hit
}

func isASCIILetter(r rune) bool { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }
func foreignDigit(r rune) bool  { return r >= '๐' && r <= '๙' || r >= '０' && r <= '９' }
func jointRune(r rune) bool     { return isASCIILetter(r) || r >= '0' && r <= '9' || foreignDigit(r) }

// foldSpellings is the one place the gate reads other spellings of the same identifier (D3f): an escaped
// line break (JSON's two characters \n), "@", "_" or "+" where a space would stand (HN@651187, 1_1017_…,
// patient_name), "-" "." "/" between two letters (patient-name, ผู้ป่วย/นาย) and AN glued to its number
// (AN651187, an.651187). Scan reads it beside the text itself and keeps the larger count, so it only adds
// findings. Upper-case AN- (an invoice code), lower-case "an" then a space (the English word), and digits
// split by tabs or line breaks (table cells, one folder per line) are left as they are.
var (
	reEscapedBreak = regexp.MustCompile(`\\[nrt]`)
	reGluedAN      = regexp.MustCompile(`(?i)(^|[^\pL\pN])an[@_./+]?(\d)`)
	spaceForJoint  = strings.NewReplacer("@", " ", "_", " ", "+", " ")
)

func (r reading) foldSpellings() reading {
	r = r.replace(reEscapedBreak, "\n")
	var edits []edit
	for _, m := range reGluedAN.FindAllStringSubmatchIndex(r.s, -1) {
		edits = append(edits, edit{m[3], m[4], "AN "}) // "${1}AN $2"
	}
	r = r.apply(edits)
	r.s = foldLetterJoints(spaceForJoint.Replace(r.s)) // byte for byte: the map stands
	return r
}

// foldLetterJoints turns "-" or "/" between two letters into a space, and "." only after a word of two
// or more letters (D3g): a one-letter run is an abbreviation (น.ส., ด.ช., h.n., T.I.N) the rules read
// with its dots, so "ผู้ป่วย.น.ส.สมหญิง" folds to "ผู้ป่วย น.ส.สมหญิง", not "ผู้ป่วย น ส สมหญิง".
func foldLetterJoints(s string) string {
	b := []byte(s)
	letters := 0 // letters, not marks, in the word ending before i
	inWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.Is(unicode.M, r) }
	var prev rune
	for i, r := range s {
		switch {
		case unicode.IsLetter(r):
			letters++
		case unicode.Is(unicode.M, r):
		default:
			if r == '-' || r == '/' || r == '.' && letters >= 2 {
				if next, _ := utf8.DecodeRuneInString(s[i+1:]); inWord(prev) && inWord(next) {
					b[i] = ' '
				}
			}
			letters = 0
		}
		prev = r
	}
	return string(b)
}

// An ASR transcript reads a number aloud one digit word at a time and spells out
// "HN". Runs of four or more digit words become digits, so a dictated ID or HN is
// caught like a typed one; shorter runs ("สองสาม", "สามารถ") stay words.
var (
	reSpokenDigits = regexp.MustCompile(`(?:(?:ศูนย์|หนึ่ง|สอง|สาม|สี่|ห้า|หก|เจ็ด|แปด|เก้า)\s*){4,}`)
	// Any run of digit words; one that touches a typed digit is folded too, since
	// ASR writes "หนึ่ง หนึ่ง ศูนย์" and then digits.
	reSpokenWords = regexp.MustCompile(`(?:(?:ศูนย์|หนึ่ง|สอง|สาม|สี่|ห้า|หก|เจ็ด|แปด|เก้า)[ ]*)+`)
	spokenDigit   = strings.NewReplacer("ศูนย์", "0", "หนึ่ง", "1", "สอง", "2", "สาม", "3", "สี่", "4",
		"ห้า", "5", "หก", "6", "เจ็ด", "7", "แปด", "8", "เก้า", "9", " ", "", "\t", "", "\n", "", "\r", "")
	reSpokenHN = regexp.MustCompile(`เอ็?ช\s*เอ็น`)
	reSpokenAN = regexp.MustCompile(`เอ\s*เอ็น`)
)

func (r reading) foldSpoken() reading {
	s := r.s
	var edits []edit
	for _, m := range reSpokenWords.FindAllStringIndex(s, -1) {
		run := s[m[0]:m[1]]
		before := strings.TrimRight(s[:m[0]], " ")
		after := strings.TrimLeft(s[m[1]:], " ")
		touchesDigit := (before != "" && before[len(before)-1] >= '0' && before[len(before)-1] <= '9') ||
			(after != "" && after[0] >= '0' && after[0] <= '9')
		if reSpokenDigits.MatchString(run) || touchesDigit {
			edits = append(edits, edit{m[0], m[1], spokenDigit.Replace(run)})
		}
	}
	return r.apply(edits).replace(reSpokenHN, " HN ").replace(reSpokenAN, " AN ")
}

// A speech model can mishear a digit of a dictated ID or HN as a short word
// ("เจ็ด" as "เจบ") and "HN" as another spelled code ("เอฟเอ็น"). The broken
// run fails the Mod-11 check and loses its label, so the parts are joined again.
var (
	reDigitWord = regexp.MustCompile(`ศูนย์|หนึ่ง|สอง|สาม|สี่|ห้า|หก|เจ็ด|แปด|เก้า`)
	// Up to three digit groups glued to one or two Thai words of at most four letters;
	// a Latin letter among digits is a hash, UUID or serial, not a misheard digit.
	brokenNumber    = `\d(?:[ \-]?\d)*(?:[ก-๙]{1,4}\d(?:[ \-]?\d)*){0,2}`
	reBrokenNumber  = regexp.MustCompile(brokenNumber)
	reIDKeywordThen = regexp.MustCompile(`(` + idLabel + `|\b[HA]N\b)[^\d\n]{0,20}(` + brokenNumber + `)`)
	rePatientWord   = regexp.MustCompile(patientWord)
	// A two-letter code spelled in Thai that ends in เอ็น, then the number.
	reSpelledNCode = regexp.MustCompile(`[ก-๙]เอ็น ?(` + brokenNumber + `)`)
	reNotDigit     = regexp.MustCompile(`\D+`)
	rePhone        = regexp.MustCompile(`^0(?:[689]\d{8}|[2-7]\d{7})$`)
)

// countBrokenNumbers counts digit runs split by misheard words: after an ID, HN or
// AN keyword (6+ digits), anywhere (11+ digits), and after a spelled "?N" code in
// text that names a patient (6+ digits). A phone number or a juristic tax ID passes.
func countBrokenNumbers(text string) (ids, hns int) {
	text = reDigitWord.ReplaceAllStringFunc(text, spokenDigit.Replace) // short runs foldSpoken left as words
	digits := func(run string) (n int, broken, exempt bool) {
		groups := reNotDigit.Split(strings.NewReplacer(" ", "", "-", "").Replace(run), -1)
		d := strings.Join(groups, "")
		// A phone-shaped group does not save a 13-digit person ID (020200000อ้า0035).
		exempt = juristicTaxID(d) || slices.ContainsFunc(groups, rePhone.MatchString) && !validThaiNationalID(d)
		return len(d), len(groups) > 1, exempt
	}
	for _, run := range reBrokenNumber.FindAllString(text, -1) {
		// shortcut: a misheard word set off by spaces does not join; widen if ASR output carries spaces.
		if n, broken, exempt := digits(run); broken && n >= 11 && !exempt {
			ids++
		}
	}
	for _, m := range reIDKeywordThen.FindAllStringSubmatch(text, -1) {
		isHN := m[1] == "HN" || m[1] == "AN"
		// A bare "AN-2024001" is an invoice code; only a broken run after HN/AN counts here.
		if n, broken, exempt := digits(m[2]); n >= 6 && !exempt && (broken || !isHN) {
			if isHN {
				hns++
			} else {
				ids++
			}
		}
	}
	if rePatientWord.MatchString(text) {
		for _, m := range reSpelledNCode.FindAllStringSubmatch(text, -1) {
			if n, _, exempt := digits(m[1]); n >= 6 && !exempt {
				hns++
			}
		}
	}
	return ids, hns
}

// spokenDigits turns digit words into digits where they read out a number: a run of
// two or more, or one standing alone or touching a digit. One inside another word
// (สามารถ, ห้าม, หกล้ม, ศูนย์บริการ) stays a word.
func spokenDigits(s string) string {
	thai := func(r rune) bool { return r >= 'ก' && r <= '\u0e4e' }
	digit := func(r rune) bool { return r >= '0' && r <= '9' }
	var b strings.Builder
	last := 0
	for _, m := range reSpokenWords.FindAllStringIndex(s, -1) {
		end := m[0] + len(strings.TrimRight(s[m[0]:m[1]], " "))
		prev, _ := utf8.DecodeLastRuneInString(s[:m[0]])
		next, _ := utf8.DecodeRuneInString(s[end:])
		if len(reDigitWord.FindAllStringIndex(s[m[0]:end], 2)) > 1 || digit(prev) || digit(next) ||
			!thai(prev) && !thai(next) {
			b.WriteString(s[last:m[0]])
			b.WriteString(reDigitWord.ReplaceAllStringFunc(s[m[0]:end], spokenDigit.Replace))
			last = end
		}
	}
	return b.String() + s[last:]
}

// A transcript can split a dictated number with spaces and misheard words and say
// "HN" as FN, SN or เอฟซีเอ็น. On speech only, an ID keyword with 4+ digits, or a code
// ending in N followed by 6+ digits, in the next dozen words counts however they are split.
// The N codes are the HN and AN mishearings seen in the voice set, as a token of their own.
var (
	reIDKeyword = regexp.MustCompile(`บัตรประชาชน|ประจำตัวประชาชน`)
	reNCode     = regexp.MustCompile(`(?i)\b(?:[a-z]{0,3}[fhs]|a)? ?n|(?:ฟ|ซี|เอส) ?เอ็น`)
	// A date, or a number followed by a counting or money word, is not one read out.
	reNotReadOut = regexp.MustCompile(`\d{1,2}[/.-]\d{1,2}[/.-]\d{2,4}|\d[\d,.]* ?(?:ใบ|บาท|วัน|เดือน|ปี|ครั้ง|คน|ชั่วโมง|นาที|ชุด|ฉบับ|แผ่น|ชิ้น|เม็ด|ราย|สตางค์|ร้อย|พัน|หมื่น|แสน|ล้าน)`)
)

func countSpokenNumbers(text string) (ids, hns int) {
	window := func(end int) string {
		rest := text[end:]
		rest = rest[:min(len(rest), 600)] // 12 words of at most 60 runes; keeps this linear
		f := strings.Fields(rest)
		w := []rune(strings.Join(f[:min(12, len(f))], " "))
		return string(w[:min(60, len(w))])
	}
	enough := func(w string, need int) bool {
		d := reNotDigit.ReplaceAllString(w, "")
		// A leading-0 13-digit serial or company number passes; a valid person-series ID does not.
		return len(d) >= need && !rePhone.MatchString(d) && !(len(d) == 13 && d[0] == '0' && !validThaiNationalID(d))
	}
	for _, m := range reIDKeyword.FindAllStringIndex(text, -1) {
		if enough(reNotReadOut.ReplaceAllString(spokenDigits(window(m[1])), ""), 4) {
			ids++
		}
	}
	for _, m := range reNCode.FindAllStringIndex(text, -1) {
		// Right after a spoken code every digit word reads the number, and the number must
		// start there: "INV 2026" or "ไอเอ็นวี" is an invoice.
		w := reDigitWord.ReplaceAllStringFunc(window(m[1]), spokenDigit.Replace)
		if w != "" && w[0] >= '0' && w[0] <= '9' && enough(w, 6) {
			hns++
		}
	}
	return ids, hns
}

// validThaiNationalID checks the 13-digit Mod-11 check digit.
func validThaiNationalID(d string) bool {
	// Every tax invoice must print the seller's juristic ID; everything else is a person.
	return mod11(d) && !juristicTaxID(d) && !thaiBarcode(d)
}

// CompanyTaxID reports 13 ASCII digits that are a juristic (company) tax ID with a valid check digit: business
// data the gate never reads as a person's ID, so a redactor may keep it (item 271 I05).
func CompanyTaxID(d string) bool {
	return strings.Trim(d, "0123456789") == "" && mod11(d) && juristicTaxID(d)
}

func mod11(d string) bool {
	if len(d) != 13 {
		return false
	}
	sum := 0
	for i := 0; i < 12; i++ {
		sum += int(d[i]-'0') * (13 - i)
	}
	return int(d[12]-'0') == (11-sum%11)%10
}

// juristicTaxID reports a leading-0 company number outside the person series
// that share its space: 00… and …89… (migrant and stateless persons), and
// digits 6-7 00 with digit 8 0, which DBD's renumbering notice lists as non-Thai
// persons' IDs (https://www.dbd.go.th/data-storage/attachment/78fc76c10393f0b9a1a5f66ab.pdf).
func juristicTaxID(d string) bool {
	return len(d) > 1 && d[0] == '0' && d[1] != '0' &&
		!(len(d) > 7 && (d[5:7] == "89" || d[5:7] == "00" && d[7] == '0'))
}

// thaiBarcode reports a GS1 Thailand (885…) EAN-13 with a valid check digit.
// Pharmacy and supply invoices print these, and one in ten also passes Mod-11.
// shortcut: an ID that starts 885 and happens to pass the EAN check is not
// flagged (about one in ten IDs from that prefix); add context if that matters.
func thaiBarcode(d string) bool {
	if len(d) != 13 || !strings.HasPrefix(d, "885") {
		return false
	}
	sum := 0
	for i := 0; i < 12; i++ {
		sum += int(d[i]-'0') * (1 + 2*(i%2))
	}
	return int(d[12]-'0') == (10-sum%10)%10
}

// validPAN checks length, a plausible card-network prefix and the Luhn digit.
func validPAN(d string) bool {
	switch n := len(d); {
	case n < 13 || n > 19:
		return false
	case n == 13 && d[0] != '4': // legacy Visa only; keeps EAN-13 barcodes out
		return false
	case n == 14 && d[0] != '3': // Diners
		return false
	case n == 15 && d[:2] != "34" && d[:2] != "37": // Amex
		return false
	case d[0] < '2' || d[0] > '6':
		return false
	}
	sum, double := 0, false
	for i := len(d) - 1; i >= 0; i-- {
		v := int(d[i] - '0')
		if double {
			if v *= 2; v > 9 {
				v -= 9
			}
		}
		sum += v
		double = !double
	}
	return sum%10 == 0
}

// countIDsAndPANs checks each separator-delimited group, each digit run as a
// whole, and each window of groups written in a known layout. The last one
// matters because an expiry date, phone number or date written next to a
// grouped number joins its digit run ("4111 1111 1111 1111 12/27").
// shortcut: a number glued to a longer digit string is not found; add a
// sliding window if exports ever carry unseparated identifier columns.
func countIDsAndPANs(text string) (ids, pans int) {
	check := func(d string) {
		if validThaiNationalID(d) {
			ids++
		}
		if validPAN(d) {
			pans++
		}
	}
	for _, run := range reDigitRun.FindAllString(text, -1) {
		groups := strings.FieldsFunc(run, func(r rune) bool { return r == ' ' || r == '-' || r == '.' || r == '/' })
		for _, g := range groups {
			check(g)
		}
		if len(groups) == 1 {
			continue
		}
		check(strings.Join(groups, ""))
		for i := range groups {
			layout := ""
			for j := i; j < len(groups) && len(layout) < 5 && len(groups[j]) <= 6; j++ {
				layout += strconv.Itoa(len(groups[j]))
				whole := i == 0 && j == len(groups)-1 // already checked above
				if !whole && slices.Contains(groupedLayouts, layout) {
					check(strings.Join(groups[i:j+1], ""))
				}
			}
		}
	}
	return ids, pans
}

func countICD10(text string) int {
	if !reICDContext.MatchString(text) {
		return 0
	}
	return len(reICD10.FindAllStringIndex(text, -1))
}

func countClinical(text string) int {
	n := 0
	for _, loc := range reClinical.FindAllStringIndex(text, -1) {
		rest := text[loc[1]:]
		if text[loc[0]:loc[1]] == "ผลตรวจ" && !strings.HasPrefix(rest, "นับเม็ด") &&
			slices.ContainsFunc(benignAfterResult, func(s string) bool { return strings.HasPrefix(rest, s) }) {
			continue
		}
		n++
	}
	return n
}

var scanRules = [...]string{
	RuleThaiNationalID, RuleHospitalNumber, RuleICD10, RuleClinicalTerm, RulePatientIdentity, RuleCardPAN,
}

// ruleCounts returns one count per scanRules entry.
// ruleCounts counts each rule in one reading; clinical words and ICD-10 codes only when clinical is set.
func ruleCounts(text string, spoken, clinical bool) [len(scanRules)]int {
	ids, pans := countIDsAndPANs(text)
	brokenIDs, brokenHNs := countBrokenNumbers(text)
	if spoken {
		i, h := countSpokenNumbers(text)
		brokenIDs, brokenHNs = brokenIDs+i, brokenHNs+h
	}
	var icd, terms int
	if clinical {
		icd, terms = countICD10(text), countClinical(text)
	}
	return [len(scanRules)]int{
		ids + brokenIDs,
		countHospitalNumbers(text) + brokenHNs,
		icd,
		terms,
		len(rePatientIdentity.FindAllStringIndex(text, -1)) + len(reLatinNameAfterThaiLabel.FindAllStringIndex(text, -1)),
		pans,
	}
}

func percentDecode(s string) string {
	d, err := url.PathUnescape(s)
	if err != nil || !utf8.ValidString(d) || strings.ContainsRune(d, 0) {
		return s
	}
	return d
}

// readings are the spellings of s the gate reads, distinct: each view, as written and with spoken digits and
// codes folded; each of those and its folded spelling; and, when it holds percent-escapes (a link can carry the
// same data encoded), the decoded text read in the same view, and its folded spelling.
func readings(s string, mapped bool) []reading {
	var out []reading
	add := func(r reading) {
		if !slices.ContainsFunc(out, func(o reading) bool { return o.s == r.s }) {
			out = append(out, r)
		}
	}
	for _, v := range views(identity(s, mapped)) {
		for _, x := range []reading{v.r, v.r.foldSpoken()} {
			add(x)
			add(x.foldSpellings())
			var edits []edit
			for _, m := range rePercent.FindAllStringIndex(x.s, -1) {
				if d := percentDecode(x.s[m[0]:m[1]]); d != x.s[m[0]:m[1]] {
					edits = append(edits, edit{m[0], m[1], d})
				}
			}
			if len(edits) > 0 {
				d := x.apply(edits).fold(v.digits, v.marks)
				add(d)
				add(d.foldSpellings())
			}
		}
	}
	return out
}

// Scan returns every finding in fields; an empty result means the payload may
// leave. Content that is not valid UTF-8, or that contains NUL bytes (UTF-16,
// binary formats), cannot be inspected and is reported as a finding, so
// binary exports fail closed.
func Scan(fields ...Field) []Finding { return scan(true, fields) }

func scan(clinical bool, fields []Field) []Finding {
	var out []Finding
	for _, f := range fields {
		if !utf8.ValidString(f.Text) || strings.ContainsRune(f.Text, 0) {
			out = append(out, Finding{Rule: RuleUnscannable, Field: f.Name, Count: 1})
			continue
		}
		if _, over := jointView(identity(f.Text, false), maxJoints+1); over { // more joints than the views split
			out = append(out, Finding{Rule: RuleUnscannable, Field: f.Name, Count: 1})
			continue
		}
		var counts [len(scanRules)]int
		for _, r := range readings(f.Text, false) {
			for i, n := range ruleCounts(r.s, f.Spoken, clinical) {
				counts[i] = max(counts[i], n)
			}
		}
		for i, n := range counts {
			if n > 0 {
				out = append(out, Finding{Rule: scanRules[i], Field: f.Name, Count: n})
			}
		}
	}
	return out
}

var (
	emailPattern     = regexp.MustCompile(`(?i)[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}`)
	citizenIDPattern = regexp.MustCompile(`(?i)((?:เลข(?:ที่|ประจำตัว)?บัตร(?:ประจำตัว)?ประชาชน|เลขประจำตัวประชาชน|\b(?:thai )?(?:national|citizen) id)[ \t:#=]*)(?:[0-9๐-๙][ -]{0,2}){12}[0-9๐-๙]`)

	// healthTerms are what an assistant must not remember about a person. The list
	// is broader than Scan on purpose: "medical supplies" may go out in a purchase
	// order, but a memory about someone's medical condition may not be kept.
	healthTerms = regexp.MustCompile(`(?i)เลขบัตรประชาชน|passport|พาสปอร์ต|โรค|ป่วย|วินิจฉัย|เบาหวาน|ความดัน|ตั้งครรภ์|diagnos|prescription|medical|diabet|pregnan|\bhiv\b|cancer|มะเร็ง`)
)

// Redact masks email addresses, hospital and admission numbers and labelled
// citizen IDs in text that is kept, such as Data Factory sessions. It does not
// decide what may pass: Check does. It reads the text as written and in every
// reading Check reads (readings), and masks each match in the text as written,
// so an ID Check reads behind a hidden character, an escape or a Thai digit goes
// too; text outside a match is kept byte for byte (item 271 F23).
func Redact(s string) string {
	type cut struct {
		span [2]int
		mask string
	}
	var cuts []cut
	for _, r := range append(readings(s, true), identity(s, true)) {
		mask := func(a, b int, with string) {
			if a < b {
				cuts = append(cuts, cut{[2]int{r.from[a], r.to[b-1]}, with})
			}
		}
		for _, m := range emailPattern.FindAllStringIndex(r.s, -1) {
			mask(m[0], m[1], "[REDACTED_EMAIL]")
		}
		for _, m := range reHospitalNo.FindAllStringIndex(r.s, -1) {
			mask(m[0], m[1], "[REDACTED_HN]")
		}
		// Every admission-shaped number, valid or not, as Redact always masked; the boundary after it stays.
		eachNumber(reAdmissionNo, r.s, func(m []int) { mask(m[0], m[2]+len(hnPart(r.s[m[2]:m[3]])), "[REDACTED_HN]") })
		for _, m := range citizenIDPattern.FindAllStringSubmatchIndex(r.s, -1) {
			mask(m[3], m[1], "[REDACTED_ID]") // the label stays
		}
		for _, run := range reDigitRun.FindAllStringIndex(r.s, -1) {
			for _, g := range heldGroups(r.s, run) {
				mask(g.span[0], g.span[1], g.mask)
			}
		}
	}
	slices.SortStableFunc(cuts, func(a, b cut) int { return a.span[0] - b.span[0] })
	var b strings.Builder
	last := 0
	for _, c := range cuts {
		if c.span[1] <= last {
			continue
		}
		if c.span[0] < last { // overlaps the mask before it: extend that one
			last = c.span[1]
			continue
		}
		b.WriteString(s[last:c.span[0]])
		b.WriteString(c.mask)
		last = c.span[1]
	}
	return b.String() + s[last:]
}

type heldGroup struct {
	span [2]int
	mask string
}

// heldGroups are the fewest whole space-separated digit groups of the run that, read after the line before them,
// add an ID, HN or card number to what Check reads there without them, so Redact masks every number Check holds
// whatever separates its digits ("6612345/67", "1.1017.00230.70.8", item 271 review 2) and keeps the groups
// around it ("6612345/67 128.50"). shortcut: the text after a run is not read, so a number Check frees by what
// follows it ("6612345/67/x") is masked too; read the next rune if that masks business text.
func heldGroups(s string, run []int) []heldGroup {
	line := max(run[0]-128, strings.LastIndexByte(s[:run[0]], '\n')+1)
	for line < run[0] && !utf8.RuneStart(s[line]) {
		line++
	}
	adds := func(a, b int) string {
		before, with := ruleCounts(blankTaxIDs(s[line:a]), false, false), ruleCounts(blankTaxIDs(s[line:b]), false, false)
		switch {
		case with[0] > before[0]:
			return "[REDACTED_ID]"
		case with[1] > before[1]:
			return "[REDACTED_HN]"
		case with[5] > before[5]:
			return "[REDACTED_PAN]"
		}
		return ""
	}
	whole := adds(run[0], run[1])
	if whole == "" {
		return nil
	}
	var groups [][2]int
	for i := run[0]; i < run[1]; {
		j := i + strings.IndexByte(s[i:run[1]]+" ", ' ')
		groups = append(groups, [2]int{i, j})
		for i = j; i < run[1] && s[i] == ' '; i++ {
		}
	}
	// The search reads Check once per window over the whole line: a long run (a flattened table) is masked whole,
	// which fails closed. shortcut: over 32 groups the numbers around the ID are masked too; bound the line read
	// per window if long numeric runs must keep their amounts.
	if len(groups) > 32 {
		return []heldGroup{{[2]int{run[0], run[1]}, whole}}
	}
	var out []heldGroup
	done := make([]bool, len(groups))
	for size := 1; size <= len(groups); size++ {
		for i := 0; i+size <= len(groups); i++ {
			j := i + size - 1
			if slices.Contains(done[i:j+1], true) || len(asciiDigits(s[groups[i][0]:groups[j][1]])) > 19 {
				continue
			}
			if mask := adds(groups[i][0], groups[j][1]); mask != "" {
				out = append(out, heldGroup{[2]int{groups[i][0], groups[j][1]}, mask})
				for k := i; k <= j; k++ {
					done[k] = true
				}
			}
		}
	}
	return out
}

// ViewSpans runs find on each view of s the gate reads (digits, separators and
// marks folded) and maps each match back to s, from its first rune to the end of
// its last: a mark just outside a match stays, one inside it is covered. Spans
// come in the order found and may overlap.
func ViewSpans(s string, find func(view string) [][2]int) [][2]int {
	var out [][2]int
	for _, v := range views(identity(s, true)) {
		for _, m := range find(v.r.s) {
			if m[0] < m[1] {
				out = append(out, [2]int{v.r.from[m[0]], v.r.to[m[1]-1]})
			}
		}
	}
	return out
}

// MentionsHealth reports a health condition or an identity document: the rule
// for what an assistant may save to memory.
func MentionsHealth(s string) bool { return healthTerms.MatchString(s) }
