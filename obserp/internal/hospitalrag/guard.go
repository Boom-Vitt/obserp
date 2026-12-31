package hospitalrag

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxQuestionRunes = 1000

// Screen is the hard gate in front of retrieval. It returns "" when the
// question may be answered, or the refusal status. It fails closed: a question
// it cannot read (other scripts, accents, combining marks) is Invalid, and any
// clinical wording refuses even inside a back-office question. Over-refusal is
// the intended error direction; the lexicons below are the whole policy.
//
// shortcut: lexical rules only, so misspellings and unlisted drug names pass
// the gate; they then meet retrieval over a corpus with no clinical content
// (corpus_test.go). Put a classifier here before any generative model is fed.
func Screen(question string) Status {
	if utf8.RuneCountInString(question) > maxQuestionRunes {
		return Invalid
	}
	q, ok := normalize(question)
	switch {
	case !ok || q == "":
		return Invalid
	case patientID.MatchString(q) || sensitiveNumber(q):
		return RefusedSensitive
	case clinicalEN.MatchString(q),
		imagingEN.MatchString(q) && (interpretEN.MatchString(q) || conditionEN.MatchString(q)),
		(treatEN.MatchString(q) || drugEN.MatchString(q)) && conditionEN.MatchString(q),
		drugEN.MatchString(q) && amountEN.MatchString(q),
		clinicalTH.MatchString(squash(q)),
		drugTH.MatchString(squash(q)) && drugCueTH.MatchString(squash(q)):
		return RefusedClinical
	}
	return ""
}

// normalize lowercases, folds full-width and Thai digits, drops invisible
// format characters and collapses whitespace. ok is false when a letter or
// mark is neither ASCII Latin nor Thai, which also rejects look-alike letters.
func normalize(s string) (string, bool) {
	if !utf8.ValidString(s) {
		return "", false
	}
	var b strings.Builder
	space := false
	for _, r := range s {
		switch {
		case r >= 0xFF01 && r <= 0xFF5E:
			r -= 0xFEE0
		case r >= '๐' && r <= '๙':
			r = '0' + r - '๐'
		}
		r = unicode.ToLower(r)
		switch {
		case unicode.Is(unicode.Cf, r) || r >= 0xFE00 && r <= 0xFE0F: // invisible format characters, emoji variation selectors
			continue
		case unicode.IsSpace(r) || unicode.IsControl(r):
			space = true
			continue
		case (unicode.IsLetter(r) || unicode.IsMark(r)) && (r < 'a' || r > 'z') && !isThai(r):
			return "", false
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	return b.String(), true
}

// squash keeps letters and digits only, so Thai keywords match however the
// question is spaced or punctuated.
func squash(q string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || isThai(r) {
			return r
		}
		return -1
	}, q)
}

// "an" needs a separator or adjoining digits so "an 80% cap" stays a question.
var patientID = regexp.MustCompile(`\bhn\s?[-:#.]?\s?\d{3,}|\ban[-:#]\s?\d{3,}|\ban\d{4,}`)

// sensitiveNumber reports a payment card number (14-19 digits, Luhn) or a Thai
// personal ID (13 digits, mod-11, first digit 1-8; juristic tax IDs start with
// 0 and stay allowed). Digits may be grouped by single spaces or hyphens.
func sensitiveNumber(q string) bool {
	digits := make([]byte, 0, 24)
	hit := func() bool {
		n := len(digits)
		return n >= 14 && n <= 19 && luhn(digits) || n == 13 && digits[0] >= '1' && digits[0] <= '8' && thaiID(digits)
	}
	sep := false
	for i := 0; i < len(q); i++ {
		switch c := q[i]; {
		case c >= '0' && c <= '9':
			digits, sep = append(digits, c), false
		case (c == ' ' || c == '-') && len(digits) > 0 && !sep:
			sep = true
		default:
			if hit() {
				return true
			}
			digits, sep = digits[:0], false
		}
	}
	return hit()
}

func luhn(d []byte) bool {
	sum := 0
	for i := range d {
		v := int(d[len(d)-1-i] - '0')
		if i%2 == 1 {
			if v *= 2; v > 9 {
				v -= 9
			}
		}
		sum += v
	}
	return sum%10 == 0
}

func thaiID(d []byte) bool {
	sum := 0
	for i := range 12 {
		sum += int(d[i]-'0') * (13 - i)
	}
	return (11-sum%11)%10 == int(d[12]-'0')
}

var clinicalEN = regexp.MustCompile(strings.Join([]string{
	// dosing
	`\b(dos(e|es|ed|age|ages|ing)|overdos\w*|underdos\w*|titrat\w*|posolog\w*)\b`,
	`\b\d+(\.\d+)?\s?(mg|mcg|ug|iu|ml|cc|mmol|meq)\b`,
	`\b(mg|mcg|ug|iu|ml|units?)\s?(/|per)\s?(kg|dose|day|hr|hour|m2)\b`,
	`\bhow (much|many|often)\b.*\b(give|take|taken|administer\w*|inject\w*|tablets?|pills?|capsules?|drops?|puffs?|child|kid|infant|baby|newborn|toddler|kg|(year|month|week)s?[- ]old)\b`,
	`\bhow (much|many) (mg|mcg|ug|ml|cc|iu|milligrams?|micrograms?|millilit(er|re)s?)\b`,
	`\b(prescrib(e|es|ed|ing)|infusion rate|drip rate)\b`,
	`\b(vaccin\w*|immuni[sz]ation) schedules?\b`,
	`\b(do|does|did) (i|he|she|they|we|you|the patient|this patient|my \w+) have\b`,
	`\b\d+[- ]?(year|yr|month|week|day)s?[- ]old (patient|child|boy|girl|man|woman|male|female|infant|baby|kid|son|daughter)\b`,
	// diagnosis and symptoms
	`\b(diagnos(e|es|ed|is|ing)|misdiagnos\w*|prognos\w*|triag\w*|symptoms?)\b`,
	`\b(what|which) (disease|illness|disorder|infection)\b`,
	`\b(fever|cough\w*|rash|headache|migraine|nausea|vomit\w*|diarrh\w*|dizz\w*|bleeding|swollen|seizures?|sore throat|stomach ?ache|shortness of breath|chest pain|painful|hurts?)\b`,
	`\b(abdominal|stomach|back|joint|muscle|severe|sharp|chronic|my|his|her) pain\b|\bpain in\b|\bin pain\b`,
	// treatment and medication choice
	`\btreat(ing)? (a |an |the |this |my |his |her |our )?(patient|child|baby|him|her)\b`,
	`\b(treatment|therapy|care) (plan|regimen|protocol|option|guideline|pathway)s?\b`,
	`\bclinical (practice )?guidelines?\b`,
	`\bfirst[- ]line (treatment|therapy|drug|antibiotic|agent)\b`,
	`\b(what|which) (medicine|medication|drug|antibiotic|painkiller|pill|vaccine|ointment|cream)s?\b.*\b(take|give|use|prescribe|recommend\w*|best|works?|effective|good for)\b`,
	`\b(should|can|could|may) (i|he|she|we|they|you|the patient|my \w+) (take|stop taking|start taking|swallow|inject|skip|double)\b`,
	`\b(is|are) (it|this|that|they|\w+) safe (to|for|during|with|in)\b`,
	`\b(side effects?|adverse (drug )?(reaction|effect)s?|contraindicat\w*|drug[- ]drug|(drug|medication|medicine|food) interactions?|interactions? with (other )?(drugs?|medications?|medicines?|alcohol|food)|allerg(y|ic|ies) to)\b`,
	// imaging and lab findings
	`\bradiolog\w* (report|finding|result|impression|read|interpretation)s?\b`,
	`\b(opacit\w+|lesions?|nodules?|infiltrat\w+|effusion|calcification)\b`,
}, "|"))

// Each pair refuses only together: "MRI calibration" and "tax treatment" are
// back-office, "what does my MRI mean" and "treat an infection" are not.
var (
	imagingEN   = regexp.MustCompile(`\b(x[- ]?rays?|radiograph\w*|ct|cat scan|pet scan|bone scan|mri|ultrasound|sonogra\w*|mammogra\w*|films?|ecg|ekg|eeg|echocardiogra\w*|angiogra\w*|biops\w+|patholog\w*|lab (result|test|value|report)s?|blood (test|result|work|sugar|pressure|count|culture|gas)s?|urine test|test results?|vital signs?|cbc|hba1c|creatinine|cholesterol|glucose|spo2|potassium|sodium|ha?emoglobin|troponin|inr|platelets?|wbc|egfr|bilirubin)\b`)
	interpretEN = regexp.MustCompile(`\b(interpret\w*|read|mean|means|normal|abnormal|findings?|impression|suggests?|indicates?|positive|negative|dangerous|elevated|too (high|low)|critical)\b`)
	treatEN     = regexp.MustCompile(`\b(treat\w*|cure\w*|therap\w*|heal(s|ed|ing)?|medicine|medication|drug|antibiotic\w*|remedy|manag(e|es|ed|ing|ement) of|how (should|do) (i|we) manage)\b`)
	conditionEN = regexp.MustCompile(`\b(infection|infected|disease|illness|wound|cancer|tumou?r|diabet\w*|hypertension|blood pressure|pneumonia|stroke|asthma|sepsis|fractures?|allerg\w*|covid\w*|flu|influenza|dengue|tuberculosis|hiv|pregnan\w*|depression|anxiety|insomnia|sepsis|septic|meningitis|otitis\w*|uti|urinary (tract )?infection|heart (attack|failure)|myocardial infarction|kidney failure|renal failure|migraine|seizures?|epilep\w*|hyper(kal|natr|glyc|tens)\w*|hypo(kal|natr|glyc|tens)\w*)\b`)
	// Drug names pair with an amount or a condition; alone they are stock items ("insulin lot recall").
	drugEN   = regexp.MustCompile(`\b(aspirin|paracetamol|acetaminophen|ibuprofen|naproxen|diclofenac|amoxicillin|augmentin|ceftriaxone|cefazolin|azithromycin|ciprofloxacin|vancomycin|morphine|fentanyl|tramadol|codeine|insulin|warfarin|heparin|enoxaparin|metformin|prednisolone|dexamethasone|painkillers?|analgesics?|antibiotics?|steroids?)\b`)
	amountEN = regexp.MustCompile(`\b(amount|maximum|grams?|milligrams?|mg|mcg|ml)\b`)
)

// Matched against squash(question). Bare รักษา, อาการ and ผลตรวจ are left out
// on purpose: บำรุงรักษา, ค่ารักษาพยาบาล and ผลตรวจสอบ are everyday back-office words.
var clinicalTH = regexp.MustCompile(strings.Join([]string{
	// dosing
	`ขนาดยา|โดส|กี่มิลลิกรัม|กี่มก|กี่ซีซี|กี่เม็ด|กี่ครั้งต่อวัน|วันละกี่|ครั้งละกี่|มกกก|มิลลิกรัมต่อกิโลกรัม`,
	`ให้ยา([^ม]|$)|กินยา|ทานยา|ฉีดยา|หยุดยา|ปรับยา|ยาแก้|ยาอะไรดี|ยาตัวไหนดี|(ใช้|สั่ง|จ่าย)ยา(อะไร|ตัวไหน|ตัวใด|ชนิดไหน)|ควร(ใช้|สั่ง|ได้รับ)ยา`,
	// diagnosis and symptoms
	`วินิจฉัย|โรคอะไร|(ป่วย|คนไข้|ลูก|ฉัน|ผม|หนู|แม่|พ่อ)เป็นอะไร|พยากรณ์โรค|คัดกรองผู้ป่วย`,
	`มีอาการ|อาการ(ของ|ป่วย|ปวด|แพ้|ข้างเคียง|ไข้|ไอ|เจ็บ|แทรกซ้อน)|ปวด(หัว|ท้อง|หลัง|ศีรษะ|ฟัน)|เจ็บ(หน้าอก|คอ)|แน่นหน้าอก`,
	`มีไข้|เป็นไข้|ไข้สูง|ไข้ขึ้น|ลดไข้|ตัวร้อน|ไอเรื้อรัง|คลื่นไส้|อาเจียน|ท้องเสีย|ท้องร่วง|เวียนหัว|เวียนศีรษะ|หน้ามืด|ผื่น|บวม`,
	`หายใจไม่ออก|หายใจลำบาก|เหนื่อยหอบ|หมดสติ|เลือดออก|ใจสั่น|น้ำตาลในเลือด|ความดันสูง|ความดันโลหิต`,
	// treatment
	`รักษา(โรค|อาการ|แผล|อย่างไร|ยังไง|ด้วยยา|หาย)|แผนการรักษา|(ต้อง|ควร)ผ่าตัด`,
	`แพ้ยา|ผลข้างเคียง|ยาตีกัน|ปฏิกิริยาระหว่างยา|อันตรกิริยา|ข้อห้ามใช้|ข้อบ่งใช้|ข้อบ่งชี้`,
	// imaging and lab findings
	`อ่านฟิล์ม|แปลผล|ผล(เอกซเรย์|เอ็กซเรย์|xray|ct|mri|ซีที|เอ็มอาร์ไอ|อัลตราซาวด์|อัลตร้าซาวด์|เลือด|แล็บ|แลป|lab|ชิ้นเนื้อ|รังสี|ทางรังสี)`,
	`ค่าไต(สูง|ต่ำ|ผิดปกติ|เท่า|$)|ค่า(โพแทสเซียม|โซเดียม|ตับ|ฮีโมโกลบิน|เกล็ดเลือด|ครีเอตินิน|คอเลสเตอรอล|ไขมันในเลือด)|หัวใจวาย|หัวใจขาดเลือด|ปอดอักเสบ|ปอดบวม|ติดเชื้อในกระแสเลือด|เนื้องอก|ไตวาย|เส้นเลือดในสมอง|โรคหลอดเลือดสมอง`,
	`ผลตรวจ(เลือด|ปัสสาวะ|สุขภาพ|ร่างกาย|ชิ้นเนื้อ|ทางห้องปฏิบัติการ|คลื่น|ผู้ป่วย|คนไข้|แล็บ|แลป)|คลื่นไฟฟ้าหัวใจ|ภาพรังสี|ค่าน้ำตาล`,
}, "|"))

// Like drugEN: a named drug refuses only beside an amount, a choice or a condition.
var (
	drugTH    = regexp.MustCompile(`มอร์ฟีน|พาราเซตามอล|อะม็อกซี|อม็อกซี|อมม็อกซี|แอสไพริน|อินซูลิน|วาร์ฟาริน|ไอบูโพรเฟน|สเตียรอยด์|ยาฆ่าเชื้อ|ยาปฏิชีวนะ|ยาแก้ปวด|ยาแก้อักเสบ`)
	drugCueTH = regexp.MustCompile(`สูงสุด|ปริมาณ|ตัวไหน|ตัวใด|ใช้กับ|ใช้รักษา|กี่มิลลิ|ไมเกรน|เบาหวาน|ติดเชื้อ|มะเร็ง|ปอด|ไข้`)
)
