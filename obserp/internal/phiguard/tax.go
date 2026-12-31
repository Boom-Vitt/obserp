package phiguard

import "regexp"

// The general scanner allows part numbers. Tax exports also refuse a
// dotted diagnosis code without a label and a person's ID inside a longer
// run of numbers (adjacent free-text invoice lines have no reliable boundary).
var dottedDiagnosis = regexp.MustCompile(`(?i)\b[A-Z][0-9]{2}\.[0-9A-Z]{1,4}\b`)

// BlockedTaxText checks free text only. Corporate IDs have their own fields.
func BlockedTaxText(text string) bool {
	if len(Scan(Field{Name: "document", Text: text})) > 0 {
		return true
	}
	for _, view := range readings(text, false) {
		if MentionsHealth(view.s) || dottedDiagnosis.MatchString(view.s) {
			return true
		}
		for _, run := range reDigitRun.FindAllString(view.s, -1) {
			for digits := asciiDigits(run); len(digits) >= 13; digits = digits[1:] {
				if validThaiNationalID(digits[:13]) {
					return true
				}
			}
		}
	}
	return false
}
