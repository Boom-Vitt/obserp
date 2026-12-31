package datafactory

import "regexp"

// msgPathRE matches an absolute or home path in a message: it starts at the message start or after a space, quote,
// bracket, '=' or ':', and runs to the next ": ", quote, line end or the end. A URL's "//" is left alone.
var msgPathRE = regexp.MustCompile(`(^|[\s"'(\[=:])(~?/[^/\s"'][^\n"']*?)(: |["'\n]|$)`)

// msgWithheld replaces a message that names patient data without a path to cut out.
const msgWithheld = "details withheld: the message named patient data"

// PublicError is the one place that builds the message an admin sees for err, in an API answer, a run event or a
// stored run: every path in it becomes <path>, and a message that still holds patient data is withheld.
func PublicError(err error) string {
	if err == nil {
		return ""
	}
	return publicMessage(err.Error())
}

func publicMessage(msg string) string {
	msg = msgPathRE.ReplaceAllString(msg, "${1}<path>${3}")
	if holdsPatientData(msg) {
		return msgWithheld
	}
	return msg
}
