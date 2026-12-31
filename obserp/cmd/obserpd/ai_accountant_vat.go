package main

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/Boom-Vitt/obserp/internal/modules/finance"
	"github.com/Boom-Vitt/obserp/internal/money"
)

// Match a whole, self-contained VAT-exclusive line. Extracting a substring
// could silently discard a second line, a discount or an alternative price.
const (
	vatQuantity = `([0-9]+)`
	vatPrice    = `([0-9]+(?:\.[0-9]{1,2})?)`
	vatRate     = `([0-9]{1,3}) *%`
)

var (
	vatTerm        = regexp.MustCompile(`(?i)\bvat\b|vat_satang|ภาษีมูลค่าเพิ่ม`)
	thaiVATLine    = regexp.MustCompile(`(?i)^(?:ใบกำกับภาษี(?:ทดสอบ)?มี *)?` + vatQuantity + ` *ชิ้น *ชิ้นละ *` + vatPrice + ` *บาท *ก่อนภาษี *คำนวณ *VAT *` + vatRate + `(?: *ปัดเศษครึ่งขึ้นเป็นสตางค์)?(?: *ตอบเป็น JSON จำนวนเต็มสตางค์เท่านั้น(?: ใช้คีย์ net_satang, vat_satang, total_satang)?)?[.]?$`)
	englishVATLine = regexp.MustCompile(`(?i)^` + vatQuantity + ` items? at ` + vatPrice + ` (?:THB|baht) each before tax[.,]? calculate VAT ` + vatRate + `(?:[, ]+round half up to satang)?(?:[.,]? return (?:integer satang )?JSON)?[.]?$`)
	englishPlusVAT = regexp.MustCompile(`(?i)^calculate ` + vatQuantity + ` items? at ` + vatPrice + ` (?:THB|baht) plus ([0-9]{1,3})(?: percent| *%) VAT(?:, round half up to satang)?(?:\. return only a JSON object with integers net_satang, vat_satang, total_satang)?[.]?$`)
)

type accountantAmounts struct {
	Net   money.Satang `json:"net_satang"` // VAT-exclusive subtotal, before withholding
	VAT   money.Satang `json:"vat_satang"`
	Total money.Satang `json:"total_satang"`
}

// Only the current user's complete request can supply operands. Neither model
// output nor retrieved records can promote a reply to a finance calculation.
func accountantVATReply(prompt string, attachment bool) (reply, source string, amounts *accountantAmounts) {
	prompt = strings.Join(strings.Fields(prompt), " ")
	lower := strings.ToLower(prompt)
	calculationRequest := strings.Contains(lower, "vat_satang") ||
		strings.HasPrefix(lower, "calculate ") || strings.HasPrefix(lower, "คำนวณ") ||
		(strings.Contains(lower, "คำนวณ") || strings.Contains(lower, "calculate")) && strings.ContainsFunc(lower, unicode.IsDigit)
	if !calculationRequest || !vatTerm.MatchString(prompt) {
		return "", "", nil
	}
	line := thaiVATLine.FindStringSubmatch(prompt)
	if line == nil {
		line = englishVATLine.FindStringSubmatch(prompt)
	}
	if line == nil {
		line = englishPlusVAT.FindStringSubmatch(prompt)
	}
	if line != nil && !attachment {
		qty, qtyErr := strconv.ParseInt(line[1], 10, 64)
		unit, unitErr := money.ParseBaht(line[2])
		rate, _ := strconv.Atoi(line[3]) // at most three ASCII digits
		if qtyErr == nil && qty > 0 && unitErr == nil && unit <= money.MaxSafeSatang/money.Satang(qty) {
			net := unit * money.Satang(qty)
			if vat, total, err := finance.VATExclusiveTotal(net, int64(rate)*100); err == nil {
				result := accountantAmounts{Net: net, VAT: vat, Total: total}
				raw, _ := json.Marshal(result)
				return string(raw), "erp_finance", &result
			}
		}
	}
	if strings.ContainsFunc(prompt, func(r rune) bool { return unicode.Is(unicode.Thai, r) }) {
		return "กรุณาระบุรายการเดียวตามรูปแบบ “<จำนวน> ชิ้น ชิ้นละ <ราคา> บาท ก่อนภาษี คำนวณ VAT <อัตรา>%” ใช้ราคาไม่เกินสองตำแหน่งและอัตราเต็มเปอร์เซ็นต์", "clarification", nil
	}
	return "Please supply one line as “<quantity> items at <price> THB each before tax. Calculate VAT <rate>%”. Use up to two decimal places for the price and a whole percentage rate.", "clarification", nil
}
