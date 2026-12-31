// Package kbsec holds the security controls of the staff knowledge assistant
// (item 72): the local-only model guard, PII/PHI redaction before anything is
// logged, and the ask audit row. Article audience filtering lives in the
// database (private.kb_audience_allows), so every read path gets it.
package kbsec

import (
	"context"
	"errors"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/google/uuid"
)

// ErrRemoteModel means a KB model or embedding origin is not on this machine.
var ErrRemoteModel = errors.New("kbsec: knowledge assistant models must run on a loopback origin")

// InProcessOrigin stands for a model obserpd runs itself, such as the MLX embedder: it opens no
// socket, so nothing it is given can leave the machine.
const InProcessOrigin = "in-process:"

// CheckLocalModelURL refuses any model origin that is not a loopback IP or the
// literal "localhost". Call it on every chat and embedding origin right before
// a KB request: hostnames that merely resolve to loopback are refused too, so
// DNS cannot redirect staff questions off the machine.
func CheckLocalModelURL(raw string) error {
	val := strings.TrimSpace(raw)
	if val == InProcessOrigin {
		return nil
	}
	if !strings.Contains(val, "://") {
		val = "http://" + val
	}
	u, err := url.Parse(val)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return ErrRemoteModel
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return ErrRemoteModel
}

// Redacted replaces each personal or patient identifier. It has no digits, so
// Redact is idempotent.
const Redacted = "[ปกปิด]"

const digitClass = `[0-9๐-๙]`

// Patient identifiers by keyword: HN/VN/MRN with 3+ digits, AN followed by a
// separator or 4+ digits (so the English word "an" stays), and the Thai
// "เลข/รหัส(ประจำตัว)ผู้ป่วย" label with its value.
var patientID = regexp.MustCompile(`(?i)\b(?:hn|vn|mrn)\s?[-:#.]?\s?` + digitClass + `[0-9๐-๙-]{2,}` +
	`|\ban(?:\s?[-:#]\s?` + digitClass + `[0-9๐-๙-]{2,}|` + digitClass + `{4,})` +
	`|(?:เลข(?:ที่)?|รหัส)(?:ประจำตัว)?ผู้ป่วย\s*[:#]?\s*` + digitClass + `[0-9๐-๙-]*`)

// taxIDLayout is a digit run written as one tax ID: 13 digits bare or grouped 1-4-5-2-1. A phone number run into
// the next number ("081-234-5678 154") can carry a juristic check digit, but not this layout.
var taxIDLayout = regexp.MustCompile(`^(?:` + digitClass + `{13}|` + digitClass + `[ -]` + digitClass + `{4}[ -]` +
	digitClass + `{5}[ -]` + digitClass + `{2}[ -]` + digitClass + `)$`)

func isDigit(r rune) bool { return r >= '0' && r <= '9' || r >= '๐' && r <= '๙' }

// asciiDigits reads a grouped digit run as its ASCII digits.
func asciiDigits(run string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= '๐' && r <= '๙':
			return '0' + r - '๐'
		case r == ' ' || r == '-':
			return -1
		}
		return r
	}, run)
}

// Redact removes Thai national IDs, phone numbers and patient identifiers
// before text is logged or audited. Any digit run of 9+ digits (Arabic or Thai,
// grouped by single spaces or hyphens) is removed: that covers 13-digit IDs,
// landline and mobile numbers with or without +66, and card numbers, while
// dates, amounts and extensions stay readable. Over-redaction is the intended
// error direction; a company tax ID (phiguard.CompanyTaxID) is business data and
// stays (item 271 I05).
func Redact(text string) string {
	// Read as written and as phiguard reads it (digits, spaces and dashes folded, an invisible joiner dropped or
	// read as a space), so an ID hidden that way goes too (item 271 F23). A fold can also hide one: "๑HN" keeps
	// the word boundary before HN that "1HN" loses.
	found := append(Spans(text), phiguard.ViewSpans(text, Spans)...)
	slices.SortFunc(found, func(a, b [2]int) int { return a[0] - b[0] })
	var b strings.Builder
	last := 0
	for _, sp := range found {
		if sp[0] < last { // overlaps the cut before: widen it
			last = max(last, sp[1])
			continue
		}
		b.WriteString(text[last:sp[0]])
		b.WriteString(Redacted)
		last = sp[1]
	}
	b.WriteString(text[last:])
	return b.String()
}

// Spans returns the byte ranges Redact replaces in text as written, in order and
// apart; a caller that folds the text itself (the image reply screen) passes each
// view. A patient identifier starts with a letter and Redacted has no digits, so a
// digit run never reaches into one.
func Spans(text string) [][2]int {
	var spans [][2]int
	from := 0
	for _, m := range append(patientID.FindAllStringIndex(text, -1), []int{len(text), len(text)}) {
		seg := text[:m[0]]
		for i := from; i < len(seg); {
			r, w := utf8.DecodeRuneInString(seg[i:])
			if !isDigit(r) {
				i += w
				continue
			}
			end, digits := i, 0
			for j := i; j < len(seg); {
				r, w := utf8.DecodeRuneInString(seg[j:])
				if isDigit(r) {
					digits++
					j += w
					end = j
					continue
				}
				if r == ' ' || r == '-' {
					if next, _ := utf8.DecodeRuneInString(seg[j+1:]); isDigit(next) {
						j++
						continue
					}
				}
				break
			}
			if digits >= 9 && !(taxIDLayout.MatchString(seg[i:end]) && phiguard.CompanyTaxID(asciiDigits(seg[i:end]))) {
				spans = append(spans, [2]int{i, end})
			}
			i = end
		}
		if m[0] < m[1] {
			spans = append(spans, [2]int{m[0], m[1]})
		}
		from = m[1]
	}
	return spans
}

// Ask is one knowledge-assistant question for the audit log.
type Ask struct {
	OrgID      string // the actor's workspace; the RPC refuses any other org
	Question   string
	Answer     string
	ArticleIDs []string // cited article ids
	Refused    bool
}

const maxAuditRunes = 2000

func clip(s string) string {
	if utf8.RuneCountInString(s) <= maxAuditRunes {
		return s
	}
	return string([]rune(s)[:maxAuditRunes])
}

// RecordAsk writes the audit row inside the caller's actor-bound write
// transaction. Only redacted text leaves this function; the user and time come
// from auth.uid() and now() in the database, never from the caller.
func RecordAsk(ctx context.Context, tx erpwire.WriteTx, ask Ask) error {
	ids := make([]string, 0, len(ask.ArticleIDs))
	for _, id := range ask.ArticleIDs {
		if uuid.Validate(id) != nil {
			return errors.New("kbsec: cited article id is not a uuid")
		}
		ids = append(ids, id)
	}
	_, err := tx.Command(ctx, "kb_record_ask_audit", erpwire.Row{
		"p_org_id":      ask.OrgID,
		"p_question":    clip(Redact(ask.Question)),
		"p_answer":      clip(Redact(ask.Answer)),
		"p_article_ids": ids,
		"p_refused":     ask.Refused,
	})
	return err
}
