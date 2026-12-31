package main

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/kbsec"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// The screen integration ec921e052 ran, copied as it was: kbsec.Redact and redactImageReply. The held-turn screen is
// compared with it (item 271). arabicDigits and phiguard are unchanged since ec921e052 and are shared.
const refDigitClass = `[0-9๐-๙]`

var (
	refPatientID = regexp.MustCompile(`(?i)\b(?:hn|vn|mrn)\s?[-:#.]?\s?` + refDigitClass + `[0-9๐-๙-]{2,}` +
		`|\ban(?:\s?[-:#]\s?` + refDigitClass + `[0-9๐-๙-]{2,}|` + refDigitClass + `{4,})` +
		`|(?:เลข(?:ที่)?|รหัส)(?:ประจำตัว)?ผู้ป่วย\s*[:#]?\s*` + refDigitClass + `[0-9๐-๙-]*`)
	refDocCode       = regexp.MustCompile(`\b(?:[A-Z]{2,5})(?:-[0-9]+)+\b`)
	refPatientPrefix = regexp.MustCompile(`^(?:HN|VN|AN|MRN)-`)
	refAdmissionNo   = regexp.MustCompile(`\bAN(?:\s*[:#]\s*|\s+)([0-9๐-๙０-９]{2,}(?:[-/ \x{2010}-\x{2015}][0-9๐-๙０-９]{2,})?)`)
)

func refKbsecRedact(text string) string {
	isDigit := func(r rune) bool { return r >= '0' && r <= '9' || r >= '๐' && r <= '๙' }
	text = refPatientID.ReplaceAllString(text, kbsec.Redacted)
	var b strings.Builder
	for i := 0; i < len(text); {
		r, w := utf8.DecodeRuneInString(text[i:])
		if !isDigit(r) {
			b.WriteString(text[i : i+w])
			i += w
			continue
		}
		end, digits := i, 0
		for j := i; j < len(text); {
			r, w := utf8.DecodeRuneInString(text[j:])
			if isDigit(r) {
				digits++
				j += w
				end = j
				continue
			}
			if r == ' ' || r == '-' {
				if next, _ := utf8.DecodeRuneInString(text[j+1:]); isDigit(next) {
					j++
					continue
				}
			}
			break
		}
		if digits >= 9 {
			b.WriteString(kbsec.Redacted)
		} else {
			b.WriteString(text[i:end])
		}
		i = end
	}
	return b.String()
}

func refRedactImageReply(s string) string {
	var kept []string
	s = refDocCode.ReplaceAllStringFunc(s, func(m string) string {
		if refPatientPrefix.MatchString(m) {
			return m
		}
		kept = append(kept, m)
		return "\x00" + strings.Repeat("\x01", len(kept)) + "\x00"
	})
	s = refKbsecRedact(s)
	s = refAdmissionNo.ReplaceAllStringFunc(s, func(m string) string {
		if phiguard.ValidHospitalNumber(arabicDigits(refAdmissionNo.FindStringSubmatch(m)[1])) {
			return kbsec.Redacted
		}
		return m
	})
	for i := len(kept) - 1; i >= 0; i-- {
		s = strings.Replace(s, "\x00"+strings.Repeat("\x01", i+1)+"\x00", kept[i], 1)
	}
	return s
}

// d1Reference is what integration showed and stored for a held turn's events: each run of one held type screened
// alone, and the answer's rounds joined by newlines and screened.
func d1Reference(evs [][2]string, stream string) (chat, stored string) {
	var seg, round, all strings.Builder
	heldType := ""
	endRound := func() {
		if round.Len() > 0 {
			if all.Len() > 0 {
				all.WriteByte('\n')
			}
			all.WriteString(round.String())
			round.Reset()
		}
	}
	var shown strings.Builder
	for _, ev := range append(evs, [2]string{"done", ""}) {
		if seg.Len() > 0 && ev[0] != heldType {
			if heldType == stream {
				shown.WriteString(refRedactImageReply(seg.String()))
			}
			seg.Reset()
		}
		switch ev[0] {
		case "token", "thinking":
			seg.WriteString(ev[1])
			heldType = ev[0]
			if ev[0] == "token" {
				round.WriteString(ev[1])
			}
		case "tool_call", "done":
			endRound()
		}
	}
	return shown.String(), refRedactImageReply(cleanThaiAnswer(strings.TrimSpace(all.String())))
}

// d1Branch is what the branch shows and stores for the same events, through the handler's own hold and screen.
func d1Branch(evs [][2]string, stream string) (chat, stored string) {
	held := map[string]*strings.Builder{"thinking": {}, "token": {}}
	for _, ev := range append(evs, [2]string{"done", ""}) {
		holdEvent(held, ev[0], ev[1])
	}
	return screenHeld(held[stream].String()), redactImageReply(cleanThaiAnswer(strings.TrimSpace(storedHeld(held["token"].String()))))
}

// TestHeldScreenMatchesIntegration cuts each patient ID and each keep string at every character, once and twice, by
// the other held stream or by a tool round, and compares the chat and the stored answer with integration's: the branch
// blanks every ID integration blanks, keeps every string integration keeps, and an ID it blanks whole stays blanked at
// every cut (r1, r2). Land criterion of item 271.
func TestHeldScreenMatchesIntegration(t *testing.T) {
	type line struct {
		pre, item, post string
		keep            bool
	}
	var lines []line
	for _, id := range []string{
		"HN 6612345", "HN-66-12345", "HN ๖๖๑๒๓๔๕", "HN ６６１２３４５", "HN 6612345", "HN 66​12345", "HN 66–12345",
		"AN 66-12345", "AN ๖๖-๑๒๓๔๕", "AN: 6612345", "เลขผู้ป่วย 6612345",
		"1101700230708", "1-1017-00230-70-8", "๑๑๐๑๗๐๐๒๓๐๗๐๘", "1 1017 00230 70 8", "1 1017 00230 70 8",
		"１１０１７００２３０７０８", "11017​00230708",
	} {
		lines = append(lines, line{"ผู้ป่วย ", id, " ค้างชำระ", false}, line{"X", id, " ค้างชำระ", false})
	}
	// r3 class A: an ID or phone number behind a code prefix, grouped any way; held "CID-" then the digits split it.
	for _, pre := range []string{"CID-", "AB-"} {
		for _, id := range []string{"1-2345-67890-121", "1-2345-67890-12-1", "1234-56789-0121", "123-456-789-0121", "123456-7890121",
			"1-1017-00230-708", "91-2345-67890-121", "08-1234-5678", "081-234-5678", "0812-345-678", "02-123-4567", "0-8123-45678"} {
			lines = append(lines, line{pre, id, " ค้างชำระ", false})
		}
	}
	for _, k := range []string{"INV-00001-2026-000003", "INV-2026-0142", "QT-2026-0088", "๑๒๘.๕๐ บาท", "1,234.50 บาท", "ใบแจ้งหนี้",
		"PO-2026-0001", "SO-0001-12345", "JE-2026-12-0001", "INV-2026-1234567"} {
		lines = append(lines, line{"ใบ ", k, " ค้างชำระ", true})
	}
	blanked := func(s string) bool { return !strings.ContainsFunc(s, unicode.IsDigit) }
	type cut struct {
		at   int
		tool bool
	}
	cases, failed := 0, []string{}
	for _, ln := range lines {
		text := []rune(ln.pre + ln.item + ln.post)
		from, to := utf8.RuneCountInString(ln.pre), utf8.RuneCountInString(ln.pre+ln.item)
		var cutSets [][]cut
		for a := from; a <= to; a++ {
			for _, ta := range []bool{false, true} {
				cutSets = append(cutSets, []cut{{a, ta}})
				for b := a + 1; b <= to; b++ {
					cutSets = append(cutSets, []cut{{a, ta}, {b, false}}, []cut{{a, ta}, {b, true}})
				}
			}
		}
		for _, stream := range []string{"token", "thinking"} {
			other := map[string]string{"token": "thinking", "thinking": "token"}[stream]
			wholeChat, wholeStored := d1Branch([][2]string{{stream, string(text)}}, stream)
			for _, cuts := range cutSets {
				cases++
				var evs [][2]string
				var name strings.Builder
				last := 0
				for _, c := range cuts {
					evs = append(evs, [2]string{stream, string(text[last:c.at])})
					name.WriteString(string(text[last:c.at]))
					if c.tool {
						evs = append(evs, [2]string{"tool_call", ""}, [2]string{"tool_result", ""})
						name.WriteString("|tool|")
					} else {
						evs = append(evs, [2]string{other, "ok"})
						name.WriteString("|" + other + "|")
					}
					last = c.at
				}
				evs = append(evs, [2]string{stream, string(text[last:])})
				name.WriteString(string(text[last:]))
				for i := 0; i < len(evs); i++ {
					if evs[i][0] == stream && evs[i][1] == "" {
						evs = append(evs[:i], evs[i+1:]...)
						i--
					}
				}
				refChat, refStored := d1Reference(evs, stream)
				chat, stored := d1Branch(evs, stream)
				surfaces := [][4]string{{"chat", refChat, chat, wholeChat}}
				if stream == "token" {
					surfaces = append(surfaces, [4]string{"stored", refStored, stored, wholeStored})
				}
				for _, sf := range surfaces {
					why := ""
					switch {
					case ln.keep && strings.Contains(sf[1], ln.item) && !strings.Contains(sf[2], ln.item):
						why = "blanks a string integration keeps"
					case !ln.keep && blanked(sf[1]) && !blanked(sf[2]):
						why = "shows an ID integration blanks"
					case !ln.keep && blanked(sf[3]) && !blanked(sf[2]):
						why = "shows an ID it blanks uncut"
					}
					if why != "" {
						failed = append(failed, fmt.Sprintf("%s [%s %s] %s: got %q, integration %q", name.String(), stream, sf[0], why, sf[2], sf[1]))
					}
				}
			}
		}
	}
	t.Logf("%d lines, %d cut cases", len(lines), cases)
	for i, f := range failed {
		if i == 40 {
			t.Errorf("... %d more", len(failed)-40)
			break
		}
		t.Error(f)
	}
	if len(failed) > 0 {
		t.Errorf("%d of %d cases differ", len(failed), cases)
	}
}
