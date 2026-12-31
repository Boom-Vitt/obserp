package phiguard

// Medical-image hold (item 271 F23 b, F06). The OCR endpoint reads business documents. A radiograph, a CT or MR
// slice or a DICOM viewer export is patient data whatever its text says, so it is held with patientDataHeldTH,
// as an HN is. Two rules, no model call:
//
//   - LooksMedicalScan reads the pixels before OCR or any model, inside a margin of an eighth on each side so a
//     thin coloured viewer frame or crop edge does not count (review 1): a gray picture (at most 20% of sampled
//     pixels colorful, for a coloured cursor or ruler), mostly not paper (under half near-white) and spread over
//     the gray levels (six or more of sixteen luminance bands hold 2% each). Measured on the F06 set: DX 14
//     bands, CT 7 bands, both 0% colorful and mostly dark or mid-gray; scanned pages are mostly paper; receipt
//     photos, screens and shelves have color (receipt.png 25%, erp-screen.png 14%); a memo or flat render fills
//     one or two bands. Uneven light on paper also spans many bands, but its local patches stay light and flat.
//   - MedicalOverlay reads the OCR text: two or more distinct viewer-overlay signs (window/level, series and
//     image numbers, kVp or mAs, slice thickness, each DICOM header field on its own, a modality next to a body
//     part, an honorific name next to an ID that is not a business one). One sign alone is an invoice line
//     ("CT scanner"); customer, vendor, account and tax IDs are dropped first, as no viewer writes them.
//     It also holds a claim form or medical certificate: several medical-claim signs in one text (claimForm).
//
// shortcut: an invoice line with an honorific name next to a bare numeric ID plus a W/L dimension line is
// held; a header field with no value, a tinted export and a film photographed on a lightbox pass.
// shortcut: a black-and-white photo that is not a page (gray, little paper, many gray levels) is held too, and
// a color-tinted scan export, one over a fifth in colour or one framed wider than an eighth of the image passes the pixel rule (the text
// rule still reads its overlay); train a classifier if either shows up in real uploads.

import (
	"bytes"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

func LooksMedicalScan(b []byte) bool {
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return false
	}
	return LooksMedicalImage(img)
}

// LooksMedicalImage screens already decoded pixels before resizing or rotation.
func LooksMedicalImage(img image.Image) bool {
	r := img.Bounds()
	step := max(1, max(r.Dx(), r.Dy())/256)
	r = image.Rect(r.Min.X+r.Dx()/8, r.Min.Y+r.Dy()/8, r.Max.X-r.Dx()/8, r.Max.Y-r.Dy()/8)
	var n, gray, paper int
	var hist [256]int
	for y := r.Min.Y; y < r.Max.Y; y += step {
		for x := r.Min.X; x < r.Max.X; x += step {
			cr, cg, cb, ca := img.At(x, y).RGBA()
			// Composite over white, so a transparent background reads as paper, not black.
			bg := 0xffff - ca
			r8, g8, b8 := (cr+bg)>>8, (cg+bg)>>8, (cb+bg)>>8
			n++
			if max(r8, g8, b8)-min(r8, g8, b8) > 24 {
				continue // a coloured stripe or marker over a film is read around (item 271 review 2)
			}
			gray++
			l := (299*r8 + 587*g8 + 114*b8) / 1000
			if l > 215 {
				paper++
			}
			hist[l]++
		}
	}
	if n == 0 || gray*5 < n*4 || paper*2 >= gray {
		return false
	}
	// The gray levels between the 2nd and 98th percentile, stretched to 16 bands, so a dim or washed-out film
	// reads like a full-contrast one (review 2); a flat image (under 32 levels) is not read as a scan.
	lo, hi, seen := -1, -1, 0
	for l, c := range hist {
		seen += c
		if lo < 0 && seen*50 > gray {
			lo = l
		}
		if hi < 0 && seen*50 >= gray*49 {
			hi = l
		}
	}
	if hi-lo < 32 {
		return false
	}
	var bands [16]int
	for l, c := range hist[lo : hi+1] {
		bands[l*16/(hi-lo+1)] += c
	}
	spread := 0
	for _, c := range bands {
		if c*50 >= gray {
			spread++
		}
	}
	if spread < 6 {
		return lo < 32 && hi > 215 && hasScanInset(img, r)
	}
	// Keep the film hold on dark fields, coloured markings and ambiguous texture.
	if paper*16 < gray || gray != n || !shadedSurface(img, r) {
		return true
	}
	// At camera resolution a faint film can pass the corner test after compression.
	b := img.Bounds()
	return min(b.Dx(), b.Dy()) >= 640 && !OrdinaryPhotoSurface(img, "blank") && !OrdinaryPhotoSurface(img, "object")
}

// A shadow on a light surface can fill the same bands as a scan. Look for a
// smooth field with a consistent illumination gradient across its four corners.
func shadedSurface(img image.Image, r image.Rectangle) bool {
	const side, corner = 96, 16
	if min(r.Dx(), r.Dy()) < side {
		return false
	}
	var corners [4]int
	var above [side]int
	var texture [side / 4][side / 4]uint8
	edges := 0
	for y := range side {
		py := r.Min.Y + (2*y+1)*r.Dy()/(2*side)
		left := 0
		for x := range side {
			px := r.Min.X + (2*x+1)*r.Dx()/(2*side)
			red, green, blue, alpha := img.At(px, py).RGBA()
			if alpha != 0xffff || max(red, green, blue)-min(red, green, blue) > 24*257 {
				return false
			}
			l := int((299*red + 587*green + 114*blue) / 1000 >> 8)
			if min(x, side-1-x) < corner && min(y, side-1-y) < corner {
				corners[2*(y/(side/2))+x/(side/2)] += l
			}
			// Sparse object outlines are fine. Dense detail can be a smaller scan on a sheet.
			if x > 0 && y > 0 && max(l, left, above[x])-min(l, left, above[x]) > 2 {
				edges++
				texture[y/4][x/4]++
				if edges*20 > (side-1)*(side-1) || texture[y/4][x/4] > 8 {
					return false
				}
			}
			left, above[x] = l, l
		}
	}
	for i := range corners {
		corners[i] /= corner * corner
	}
	// On a shaded surface one side stays light, and opposite edges have similar slopes.
	skew := corners[0] + corners[3] - corners[1] - corners[2]
	slices.Sort(corners[:])
	return skew >= -8 && skew <= 8 && corners[0] >= 144 && corners[2] >= 210 && corners[2]-corners[1] >= 32
}

// A small scan can occupy too little of a light sheet to fill six bands globally.
// Require substantial midtones in a single region, away from black ink and paper.
func hasScanInset(img image.Image, r image.Rectangle) bool {
	const cells, samples = 8, 10
	if min(r.Dx(), r.Dy()) < cells*samples {
		return false
	}
	for row := range cells {
		for col := range cells {
			var bins [16]int
			spread := 0
			for y := range samples {
				py := r.Min.Y + (2*(row*samples+y)+1)*r.Dy()/(2*cells*samples)
				for x := range samples {
					px := r.Min.X + (2*(col*samples+x)+1)*r.Dx()/(2*cells*samples)
					red, green, blue, alpha := img.At(px, py).RGBA()
					if alpha != 0xffff || max(red, green, blue)-min(red, green, blue) > 24*257 {
						continue
					}
					l := int((red*299 + green*587 + blue*114) / 1000 >> 8)
					if l >= 32 && l < 208 {
						bins[l/16]++
						if bins[l/16] == 3 {
							spread++
						}
					}
				}
			}
			if spread >= 6 {
				return true
			}
		}
	}
	return false
}

var (
	reBusinessIDField   = regexp.MustCompile(`(?i)\b(?:tax|vat|t\.i\.n\.?|customer|client|vendor|supplier|member|account|employee|staff|user|order|line)\s*id\b`)
	medicalOverlaySigns = []*regexp.Regexp{
		// Window/level and slice thickness are one sign: a sheet quote "W=1220 L=2440 Thk 2 mm" reads as both.
		regexp.MustCompile(`(?i)\bW{1,2}\s*[:=]\s*-?\d+[\s,/]+(?:W?L|C)\s*[:=]\s*-?\d+|\b(?:ST|Thk|Slice\s*Thickness)\s*[:=]?\s*\d+(?:\.\d+)?\s*mm\b`),
		regexp.MustCompile(`(?i)\b(?:Se|Ser|Series)\s*[:#]?\s*\d+\b[^\n]{0,20}?\b(?:Im|Img|Image)\s*[:#]?\s*\d+`),
		regexp.MustCompile(`(?i)\b\d{2,3}\s*kVp\b|\b\d+(?:\.\d+)?\s*mAs\b`),
		// Each header field is its own sign: "Patient ID:" with "Study Date:" is a DICOM header (review 1).
		// A field with a number needs no separator ("Study Date 20261212", review 2).
		regexp.MustCompile(`(?i)\bAccession(?:\s*(?:No|Number))?\s*(?:[:=#]|\d)`),
		regexp.MustCompile(`(?i)\bStudy\s*(?:Date|Time)\s*(?:[:=#]|\d)`),
		regexp.MustCompile(`(?i)\bStudy\s*(?:ID\s*(?:[:=#]|\d)|Description\s*[:=#])`),
		regexp.MustCompile(`(?i)\bModality\s*[:=#]`),
		regexp.MustCompile(`(?i)\bPatient\s*ID\s*(?:[:=#]|\d)`),
		regexp.MustCompile(`(?i)\bPatient\s*Name\s*[:=#]`),
		regexp.MustCompile(`(?i)\bReferring\s*Physician\s*[:=#]`),
		// No bare MR or AN: they read the honorific in "Mr. Lee, Head Office" and the word "an" in a letter.
		regexp.MustCompile(`(?i)\b(?:CT|MRI|DX|CR|X-?ray)[\s:/-]{1,3}(?:ABDOMEN|CHEST|BRAIN|HEAD|SPINE|PELVIS|THORAX|LUNG|SKULL|KNEE|HAND|FOOT|NECK|WHOLE\s*ABDOMEN)\b`),
		regexp.MustCompile(`(?:นาย|นางสาว|นาง|ด\.ช\.|ด\.ญ\.|\b(?i:Mr|Mrs|Ms|Miss)\.?)\s*\pL+[^\n]{0,40}?\b(?i:ID|HN|MRN)\b\s*[:#.]?\s*\d`),
	}
)

// A claim form is judged by its signs together: no hospital prints every one, and OCR loses some. A diagnosis label is
// the centre: with the treating doctor, the stay or the admission number it is a patient's paper, and with an insurer
// too, unless the page is about a repair and nothing else on it is medical. Without it, an admission number or a
// hospital stay next to an insurer is enough. Shared words alone never are: a car insurer's repair bill, a travel
// policy, a ward's supplier invoice and a clinic receipt hold one or two of them.
// A sentence that names one illness, a person named with their age, a doctor's note and laboratory values count too.
// Errors on 25 forms and 25 business papers written by someone who had not seen the rule: 6 forms passed (13 before those
// signs were added; five of the six are closed since), no business paper was held. So it still misses some: a name, a
// treatment and no label (missedForms).
//
// The labels are looked for in a skeleton of the text (skeletonOf), so spaces, lost tone marks and look-alike letters
// do not hide one. A diagnosis label starts a word ("ค่าบริการวินิจฉัย" is not one); an English one needs a colon, a
// table cell, an ICD code or a line of its own, so contract wording passes.
// shortcut: reads labels only, so a name and a diagnosis without them pass; add forms as hospitals send them.
var (
	reInsuredPerson = regexp.MustCompile(`(?im)ผู้?\s*(?:เอา\s*ประกัน|ประกัน\s*ตน)|\binsured(?:['’]s)?\s*(?:person|name|member)\b|\bname\s+of\s+(?:the\s+)?insured\b|\binsured[^\pL\pN]*[:=|]|^[^\pL\pN]*insured[^\pL\pN]*$`)
	reDiagnosis     = regexp.MustCompile(`(?im)(?:^|[^\p{Thai}])(?:(?:ผล\s*)?การ\s*วินิจฉัย|ผล\s*วินิจฉัย|วินิจฉัย\s*(?:เบื้องต้น|โรค))|^[^\pL\pN\n]*วินิจฉัย|\b(?:diagnos[ie]s|P?Dx)\b[^\pL\pN]*(?:[:=|]|ICD|[A-Z]\d{2}|[/(]\s*\p{Thai})|\bP?Dx\.|^[^\pL\pN]*(?:\pL+ ){0,2}diagnosis[^\pL\pN]*$`)
	// A diagnosis with its ICD-10 code; a car's fault code ("P0300") has four digits.
	reCodedDiagnosis = regexp.MustCompile(`(?i)(?:วินิจฉัย|diagnos[ie]s|\bP?Dx\b|\bICD|รหัสโรค)(?:[^\pL\n]|ICD-?\s?10){0,12}?\b[A-Z]\d{2}(?:\.\d{1,2})?\b`)
	// A stay written short: "Admit 3/3/69 D/C 6/3/69".
	reShortStay = regexp.MustCompile(`(?i)\badm(?:it|itted)?\b[^\pL\pN]*\d{1,2}[/ .-]`)
	// The headings of a doctor's note. One or two are an e-mail ("CC:") or a proforma invoice ("PI:").
	reNoteHeading = regexp.MustCompile(`(?m)^[^\pL\pN\n]*(?:(CC|HPI|PI|PMH|PE|Hx|Dx|Imp|Rx|BT|V/S|(?i:findings|impression|clinical (?:history|information)|technique|specimen|allerg(?:y|ies)))\s*[:.]|(อาการสำคัญ|ประวัติ(?:ปัจจุบัน|การเจ็บป่วย|การแพ้ยา|แพ้ยา)|แพ้ยา|ตรวจร่างกาย|สัญญาณชีพ|แผนการรักษา|ยาที่ได้รับ)[\s:])`)
	// A result in a unit of the laboratory, and the patient it belongs to: a reagent's leaflet names nobody.
	reLabValue = regexp.MustCompile(`(?i)\d\s*(?:mg/dL|g/dL|mmol/L|mEq/L|I?U/L|ng/mL|pg/mL|mmHg|มก\.?\s*/\s*ดล|มม\.?\s*ปรอท)`)
	reAgeSex   = regexp.MustCompile(`(?i)เพศ.{0,20}\s*อายุ|อายุ.{0,20}\s*เพศ|\bage\b.{0,15}\s*\bsex\b|\bsex\b.{0,15}\s*\bage\b`)
	// A person's name with their age: "นาง สมมติ ทดสอบ อายุ 63 ปี". An employer, a broker, a doctor or a nurse is not the patient.
	notPatients = strings.NewReplacer("นายจ้าง", "", "นายหน้า", "", "นายแพทย์", "", "นางพยาบาล", "")
	reNamedAge  = regexp.MustCompile(`(?i)(?:นาย|นาง|น\.\s*ส\.|ด\.\s*[ชญ]\.|\b(?:mr|mrs|ms|miss)\b\.?)\s*\pL[\s\S]{0,60}?(?:อายุ|\bage\b)[^\pL\pN\n]{0,9}\d{1,3}`)

	signDiagnosis = labels("การวินิจฉัย", "ผลวินิจฉัย", "ผลการวินิจฉัย", "วินิจฉัยโรค", "วินิจฉัยเบื้องต้น", "คำวินิจฉัยของแพทย์", "รหัสโรค", "โรคที่เป็น", "โรคที่รักษา", "โรคที่เข้ารับการรักษา", "โรคประจำตัว", "โรค:",
		"สาเหตุการเสียชีวิต", "อาการสำคัญ", "diagnosis:", "diagnoses:", "diagnosis icd", "cause of death:", "nature of illness:", "nature of illness or injury:",
		"nature of injury:", "date first diagnosed", "date of diagnosis", "chief complaint", "ส่วนของร่างกายที่ได้รับ", "ส่วนที่ได้รับบาดเจ็บ", "ลักษณะการบาดเจ็บ", "อาการบาดเจ็บ:",
		"part of body injured", "injury sustained", "injuries sustained")
	// A certificate, a benefit request or an insurer's letter names the illness in a sentence ("ป่วยเป็นไข้หวัดใหญ่"). A leave
	// rule or a brochure names a kind of illness ("โรคทั่วไป"), and neither is enough without a word of care.
	signIllness     = labels("ด้วยโรค", "ป่วยเป็น", "ป่วยด้วย", "เจ็บป่วยด้วย", "suffering from", "diagnosed with")
	anyIllness      = labels("โรค", "ทั่วไป", "ร้ายแรง", "เรื้อรัง", "ติดต่อ", "ต่อไปนี้", "ดังกล่าว", "ใด", "อื่น", "ที่", "หรือ", "เวลา", "ประจำ", "any", "an illness", "illness", "a serious", "a critical", "critical illness")
	signCertificate = labels("ใบรับรองแพทย์", "medical certificate")
	signExamined    = labels("ได้ตรวจร่างกาย", "เห็นควรให้หยุด", "เห็นสมควรให้หยุด", "เห็นควรหยุด", "to certify that")                                                                                                            // what a certificate says, whatever it found
	signPatient     = labels("ชื่อผู้ป่วย", "ใบส่งตัวผู้ป่วย", "ใบส่งต่อผู้ป่วย", "ใบสั่งยา", "รับการรักษาที่", "เข้ารับการรักษาที่", "patient name:", "patient's name:", "name of patient:", "referral form", "referral letter") // at a word's start: a "รายชื่อผู้ป่วย" is a list
	signCare        = labels("เข้ารับการรักษา", "เข้าพักรักษา", "พักรักษาตัว", "นอนโรงพยาบาล", "ให้หยุดพัก", "ให้หยุดงาน")
	signInsured     = labels("เอาประกัน", "ประกันตน", "insured") // reInsuredPerson then tells the person from "is insured"
	signInsurer     = labels("ผู้เอาประกัน", "ผู้ประกันตน", "insured person", "insured name", "insured's name", "name of insured", "life assured",
		"บริษัทประกัน", "เคลมประกัน", "ประกันภัย", "กรมธรรม์", "สินไหม", "ประกันสุขภาพ", "ประกันชีวิต", "ประกันสังคม", "ประกันกลุ่ม", "insurance company", "insurer",
		"health insurance", "travel insurance", "policy no", "policy number", "claim form")
	signNumber = labels("เลขที่รับไว้", "เลขรับไว้", "เลขที่ผู้ป่วยใน", "เลขรับผู้ป่วย", "admission no", "admission number", "hospital number")
	signDoctor = labels("แพทย์ผู้รักษา", "แพทย์ผู้ตรวจ", "แพทย์ผู้ให้การรักษา", "แพทย์ผู้ทำการรักษา", "แพทย์ผู้ส่ง", "แพทย์ผู้รับรอง", "แพทย์ผู้ออกใบ",
		"แพทย์ที่รักษา", "แพทย์เจ้าของไข้", "ลงชื่อแพทย์", "ลายมือชื่อแพทย์", "แพทย์ผู้ผ่าตัด", "แพทย์ผู้ทำคลอด", "แพทย์ผู้วินิจฉัย", "surgeon:", "attending physician", "attending doctor", "treating physician", "treating doctor", "treating dentist", "certifying physician", "physician's signature", "doctor's signature")
	signAdmit = labels("adm")
	signStay  = labels("วันที่เข้ารักษา", "วันที่เข้ารับการรักษา", "วันที่เข้าพักรักษา", "วันที่เข้าโรงพยาบาล", "วันที่ออกจากโรงพยาบาล", "วันที่รับไว้รักษา",
		"admission date", "date of admission", "discharge date", "date of discharge", "discharge summary")
	signTreated = labels("วันที่รักษา", "วันที่ผ่าตัด", "treatment date", "date of treatment")
	signMedical = labels("ค่ารักษาพยาบาล", "ผู้ป่วยใน", "ผู้ป่วยนอก", "ประกันสุขภาพ", "บาดเจ็บ", "กระดูก", "ผู้ประสบภัย", "inpatient", "outpatient",
		"medical expense", "medical claim", "health insurance", "injury", "fracture")
	// A car, lift or appliance is diagnosed too; one such word alone is not enough ("hernia repair").
	signRepair = labels("ทะเบียน", "เครื่องยนต์", "รถยนต์", "อะไหล่", "กันชน", "ตัวถัง", "โช้คอัพ", "มอเตอร์", "ซ่อม", "ค่าแรง", "รับประกันงาน", "license plate", "vehicle",
		"engine", "garage", "brake", "bumper", "motor", "chassis", "labour", "repair", "spare parts", "warranty")
)

// skeleton is a text as label search reads it: one byte a letter, with nothing left that OCR adds, drops or swaps.
// starts says which bytes begin a word, and at where in text each one came from.
type skeleton struct {
	text   string
	s      []byte
	starts []bool
	at     []int
}

// lookAlike folds the letters OCR swaps: each first letter stands for the ones after it.
var lookAlike = func() (to [256]byte) {
	for i := range to {
		to[i] = byte(i)
	}
	for _, same := range []string{"กถภ", "คดต", "ผฝ", "พฟ", "บป", "ชซ", "ฎฏ", "li1!", "o0", "s5"} {
		letters := []rune(same)
		for _, r := range letters {
			to[letterByte(r)] = letterByte(letters[0])
		}
	}
	return to
}()

// letterByte is r in one byte: Thai above ASCII, and 0xff for any other script.
func letterByte(r rune) byte {
	switch {
	case r < 0x80:
		return byte(r)
	case r >= 0x0e00 && r < 0x0e60:
		return byte(r - 0x0e00 + 0x80)
	}
	return 0xff
}

// skeletonOf drops spaces, Thai vowel and tone marks and punctuation, except a colon or table line, which say that a label ended.
func skeletonOf(text string) skeleton {
	text = norm.NFKC.String(text)
	k := skeleton{text, make([]byte, 0, len(text)), make([]bool, 0, len(text)), make([]int, 0, len(text))}
	var prev rune
	for i, r := range text {
		if isMark(r) {
			continue
		}
		switch {
		case unicode.IsLetter(r) || r >= '0' && r <= '9' || r == '!':
			k.s, k.at = append(k.s, lookAlike[letterByte(unicode.ToLower(r))]), append(k.at, i)
			k.starts = append(k.starts, !unicode.IsLetter(prev) && !unicode.Is(unicode.Mn, prev) || (prev < 0x80) != (r < 0x80))
		case r == ':' || r == '=' || r == '|':
			k.s, k.starts, k.at = append(k.s, ':'), append(k.starts, true), append(k.at, i)
		}
		prev = r
	}
	return k
}

func labels(texts ...string) [][]byte {
	out := make([][]byte, len(texts))
	for i, t := range texts {
		out[i] = skeletonOf(t).s
	}
	return out
}

func (k skeleton) has(labels [][]byte) bool { return k.count(labels) > 0 }

// count is how many of the labels the text holds.
func (k skeleton) count(labels [][]byte) (n int) {
	for _, l := range labels {
		if bytes.Contains(k.s, l) {
			n++
		}
	}
	return n
}

// startsWord reports whether one of the labels begins a word of the text.
func (k skeleton) startsWord(labels [][]byte) bool {
	return slices.ContainsFunc(labels, func(l []byte) bool {
		for i := 0; ; i++ {
			j := bytes.Index(k.s[i:], l)
			if j < 0 {
				return false
			}
			if i += j; k.starts[i] {
				return true
			}
		}
	})
}

// formLetters is how far apart the signs of one form may be: two full pages. A manual about claims or privacy names them
// too, so in a longer text a page must show the diagnosis, the patient's stay or doctor, and the insurer.
const formLetters = 4000

// claimForm reports a medical claim form or certificate anywhere in the text, or an insured person and a diagnosis
// however far apart (one can be on the first page of a PDF and the other on the next).
func claimForm(text string) bool {
	k := skeletonOf(text)
	for i := 0; ; i += formLetters / 2 {
		if k.page(i, min(i+formLetters, len(k.s))).claims(len(k.s) > formLetters) {
			return true
		}
		if i+formLetters >= len(k.s) {
			break
		}
	}
	return k.has(signInsured) && readsLabel(text, reInsuredPerson) && readsLabel(text, reDiagnosis) && !k.onlyRepair()
}

// page is the part of k between two of its bytes.
func (k skeleton) page(i, j int) skeleton {
	from, to := 0, len(k.text)
	if i > 0 {
		from = k.at[i]
	}
	if j < len(k.at) {
		to = k.at[j]
	}
	return skeleton{k.text[from:to], k.s[i:j], k.starts[i:j], k.at[i:j]}
}

func (k skeleton) claims(long bool) bool {
	insurer, stay, doctor, number := k.has(signInsurer), k.has(signStay), k.has(signDoctor), k.has(signNumber)
	stay = stay || k.has(signAdmit) && reShortStay.MatchString(k.text)
	if !long && (number && (insurer || stay || doctor) || stay && insurer) {
		return true
	}
	certificate := k.startsWord(signCertificate)
	patient := number || stay || doctor || certificate || k.has(signTreated) || !long && k.startsWord(signPatient)
	named := patient && reNamedAge.MatchString(notPatients.Replace(k.text))
	if !long && (named || k.has(signExamined) && (doctor || certificate) || k.namesIllness() && (patient || k.has(signCare)) || k.doctorsNote() ||
		(doctor || reAgeSex.MatchString(k.text)) && len(reLabValue.FindAllString(k.text, 2)) == 2) {
		return true
	}
	// The slower patterns run only on a page that already shows another sign.
	if !patient && !insurer || long && !(patient && insurer || named) {
		return false
	}
	return (k.startsWord(signDiagnosis) || reCodedDiagnosis.MatchString(k.text) || readsLabel(k.text, reDiagnosis)) && (patient || !k.onlyRepair())
}

// doctorsNote reports three or more different headings of a clinical note, each at the start of a line.
func (k skeleton) doctorsNote() bool {
	seen := map[string]bool{}
	for _, m := range reNoteHeading.FindAllStringSubmatch(k.text, -1) {
		seen[m[1]+m[2]] = true
	}
	return len(seen) >= 3
}

// namesIllness reports a sentence that names one illness, not a kind of illness that a rule or a policy covers.
func (k skeleton) namesIllness() bool {
	for i, start := range k.starts {
		if !start {
			continue
		}
		for _, l := range signIllness {
			if rest, ok := bytes.CutPrefix(k.s[i:], l); ok {
				rest = bytes.TrimPrefix(rest, anyIllness[0]) // "ป่วยเป็นโรคติดต่อ"
				if !slices.ContainsFunc(anyIllness, func(g []byte) bool { return bytes.HasPrefix(rest, g) }) {
					return true
				}
			}
		}
	}
	return false
}

// onlyRepair reports a page about a repair with nothing medical on it.
func (k skeleton) onlyRepair() bool {
	return k.count(signRepair) >= 2 && !k.has(signMedical) && !reCodedDiagnosis.MatchString(k.text)
}

// readsLabel looks in every view: OCR and PDF text put spaces, hidden marks and full-width characters inside a label.
func readsLabel(text string, label *regexp.Regexp) bool {
	return slices.ContainsFunc(views(identity(text, false)), func(v view) bool { return label.MatchString(norm.NFKC.String(v.r.s)) })
}

// MedicalOverlay reports OCR text with two or more distinct medical-viewer overlay signs, or a claim form.
func MedicalOverlay(text string) bool {
	if claimForm(text) {
		return true
	}
	text = reBusinessIDField.ReplaceAllString(text, "")
	signs := 0
	for _, re := range medicalOverlaySigns {
		if re.MatchString(text) {
			if signs++; signs == 2 {
				return true
			}
		}
	}
	return false
}
