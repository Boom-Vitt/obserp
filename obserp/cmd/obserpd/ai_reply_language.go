package main

import (
	"regexp"
	"strings"
)

// Only accept a direct request. In particular, a language before a noun
// ("two English words") qualifies the noun unless it is an output format.
const (
	replyNumber = `(?:[0-9๐-๙]+|หนึ่ง|สอง|สาม|สี่|ห้า|one|two|three|four|five)`
	replyCount  = `(?:` + replyNumber + `\s*)?`
	replyPoints = `(?:ข้อ|หัวข้อ|บูลเล็ต|bullets?(?: points?)?|points?)`
	replyLang   = `(?:ภาษา\s*)?(อังกฤษ|ไทย|English|Thai)`
	replyEnd    = `(?:$|\s|[!?,]|\.$|ครับ|ค่ะ|คะ|นะ|หน่อย|เท่านั้น|แบบ|อีกครั้ง|อีกที|ใหม่|สั้น|จำนวน|เกี่ยวกับ|` + replyNumber + `)`
	replyVerb   = `(?:(?:can|could|would) you )?(?:please )?(?:answer|respond|reply|summari[sz]e|write|rewrite|explain|translate|give me|list)(?: (?:this|it|that|again))? `
)

// A question may precede the directive on the same line. Do not search
// inside quoted examples, parentheticals, Markdown blocks or pasted data.
var replyQuestion = regexp.MustCompile("^[^?\"'‘“`(（[<>]+?(?:[?？]|อะไร|อย่างไร|ยังไง|เท่าไร|ไหม|บ้าง) ")

var replyLanguageRequests = []*regexp.Regexp{
	regexp.MustCompile(`(?i)^(?:โปรด|กรุณา|ช่วย|ขอ(?:ให้)?)?\s*(?:` +
		`(?:ขอ(?:คำตอบ)?|ตอบ|เขียน)\s*(?:ใหม่|อีกครั้ง|อีกที|สั้น ?ๆ)?\s*(?:เป็น)?|` +
		`(?:สรุป|อธิบาย|เขียน|แปล)\s*(?:ข้อความนี้|เรื่องนี้|ข้อมูลนี้|ให้หน่อย)?\s*เป็น|` +
		`(?:ขอ|ตอบ|เขียน|สรุป)\s*(?:ข้อความนี้|ข้อมูลนี้)?\s*(?:เป็น)?\s*` + replyCount + replyPoints + `\s*(?:เป็น)?` +
		`)\s*` + replyLang + replyEnd),
	regexp.MustCompile(`(?i)^` + replyVerb + `(?:(?:in )?` + replyCount + replyPoints + ` )?(?:in|into) ` + replyLang + replyEnd),
	regexp.MustCompile(`(?i)^` + replyVerb + `(?:in )?` + replyCount + replyLang + ` ` + replyPoints + replyEnd),
	regexp.MustCompile(`(?i)^(?:in |(?:please )?use |เป็น|ใช้)` + replyLang + `(?: only|,? please|เท่านั้น)?[.!?]?$`),
	regexp.MustCompile(`(?i)^` + replyLang + `(?:,?\s*(?:please|only|instead|เท่านั้น|หน่อย|นะ|ครับ|ค่ะ|คะ))+[.!?]?$`),
	regexp.MustCompile(`(?i)^` + replyLang + `\s*` + replyNumber + `\s*` + replyPoints + replyEnd),
}

// requestedReplyLanguage sees only the current screened request, before
// attachments, history and tool results. Never change the actual user text.
func requestedReplyLanguage(words string) string {
	words = strings.TrimSpace(words)
	if i := strings.IndexAny(words, "\r\n:："); i >= 0 {
		words = words[:i]
	}
	instruction := strings.Join(strings.Fields(words), " ")
	if lang := directReplyLanguage(instruction); lang != "" {
		return lang
	}
	if question := replyQuestion.FindString(instruction); question != "" {
		return directReplyLanguage(strings.TrimPrefix(instruction, question))
	}
	return ""
}

func directReplyLanguage(instruction string) string {
	for _, pattern := range replyLanguageRequests {
		if m := pattern.FindStringSubmatch(instruction); m != nil {
			if m[1] == "ไทย" || strings.EqualFold(m[1], "Thai") {
				return "Thai"
			}
			return "English"
		}
	}
	return ""
}
