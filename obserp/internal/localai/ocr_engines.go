package localai

import (
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"regexp"
	"strings"
)

// ParseFallbackFields deterministically extracts grounded Thai/English invoice, receipt,
// and payment-slip fields from verbatim OCR source text without calling any external binary.
func ParseFallbackFields(text string, warnings []string) (OCRFields, []string) {
	return parseFallbackFields(text, warnings)
}

// A line-oriented reader cannot choose a receipt from a table. Let the
// output template check the columns and record count instead.
func receiptTable(layout string) bool {
	for line := range strings.SplitSeq(layout, "\n") {
		if !strings.ContainsAny(line, ",\t|") {
			continue
		}
		labels, receipt := 0, false
		for _, cell := range strings.FieldsFunc(line, func(r rune) bool { return r == ',' || r == '\t' || r == '|' }) {
			switch strings.ToLower(strings.Trim(strings.TrimSpace(cell), `"`)) {
			case "ผู้ขาย", "ร้านค้า", "ชื่อร้าน", "vendor", "seller", "supplier", "วันที่", "date",
				"เลขผู้เสียภาษี", "tax_id", "เลขที่ใบกำกับภาษี", "invoice_no", "เลขที่เอกสาร", "doc_no",
				"ยอดรวมสุทธิ", "ยอดสุทธิ", "grand_total":
				receipt = true
			case "ยอดก่อนภาษี", "subtotal", "ภาษีมูลค่าเพิ่ม", "vat", "ราคา", "price", "จำนวนเงิน", "amount", "ยอดรวม", "total":
				// Price and amount alone can be the header of an item list.
			default:
				continue
			}
			labels++
			if receipt && labels >= 2 {
				return true
			}
		}
	}
	return false
}

var vendorCell = regexp.MustCompile(`(?im)^[ \t]*(?:ผู้ขาย|ร้านค้า|ชื่อร้าน|vendor|seller|supplier)[ \t]*[|\t]`)

func parseFallbackFields(text string, warnings []string) (OCRFields, []string) {
	// Typhoon sometimes prints literal line escapes or joins rows with spaces.
	// Keep the transcript itself intact and use this view only to locate labels.
	layout := strings.ReplaceAll(text, `\n`, "\n")
	if receiptTable(layout) {
		layout = "" // Keep the original text for currency and source checks.
	}
	data := map[string]any{"vendor": nil, "date": nil, "documentNumber": nil, "description": nil, "subtotal": nil, "vat": nil, "total": nil, "taxId": nil, "branch": nil, "currency": nil, "wht": nil, "lineItems": []any{}}
	patterns := map[string]string{
		"taxId":          phiguard.TaxIDLabel.String(), // the label the patient-data gate lets through
		"branch":         `(?i)(?:branch|สาขา)\s*[:.]?\s*([^\n]{1,60})`,
		"documentNumber": `(?i)(?:invoice\s*(?:no|number)|receipt\s*no|ref(?:erence)?\s*(?:no|id)?|เลขที่(?:เอกสาร|อ้างอิง)?|เลขเอกสาร|รหัสอ้างอิง)\s*[.:#]?\s*([^\s\n]{1,100})`,
		"date":           `(?i)(?:date|วันที่)\s*[:.]?\s*([0-9๐-๙]{4}-[0-9๐-๙]{2}-[0-9๐-๙]{2}|[0-9๐-๙]{1,2}[/.-][0-9๐-๙]{1,2}[/.-][0-9๐-๙]{4}|[0-9๐-๙]{1,2}\s+(?:[ก-๙.]+(?:\s[ก-๙.]+)?|[A-Za-z]{3,9}\.?),?\s+[0-9๐-๙]{4})`,
	}
	for key, pattern := range patterns {
		if match := regexp.MustCompile(pattern).FindStringSubmatch(layout); match != nil {
			data[key] = strings.TrimSpace(match[1])
		}
	}
	for key, value := range labeledAmounts(layout) {
		data[key] = value
	}
	if data["date"] == nil {
		if match := regexp.MustCompile(`([0-9]{4}-[0-9]{2}-[0-9]{2})`).FindStringSubmatch(layout); match != nil {
			data["date"] = strings.TrimSpace(match[1])
		}
	}
	// The template handles vertical seller cells. Never substitute the title or the whole row.
	if !vendorCell.MatchString(layout) {
		for _, line := range strings.Split(layout, "\n") {
			if strings.TrimSpace(line) != "" {
				vendor, _, _ := strings.Cut(strings.TrimSpace(line), "  ")
				data["vendor"] = vendor
				break
			}
		}
	}
	if strings.Contains(text, "THB") || strings.Contains(text, "฿") || strings.Contains(text, "บาท") {
		if strings.Contains(text, "THB") {
			data["currency"] = "THB"
		}
	}
	fields, parsedWarnings := parseOCRFields(string(jsonBytes(data)), text)
	if fields.Currency == nil && (strings.Contains(text, "฿") || strings.Contains(text, "บาท")) && !foreignCurrency.MatchString(text) {
		thb := "THB"
		fields.Currency = &thb
	}
	return fields, append(warnings, parsedWarnings...)
}

func amountLabel(label string) *regexp.Regexp {
	return regexp.MustCompile(`(?im)(?:^[ \t]*|[ \t]{2,})(?:` + label + `)[ \t]*[:.]?[ \t]*(?:฿|THB)?[ \t]*([0-9๐-๙][0-9๐-๙,]*(?:\.[0-9๐-๙]+|\.-))`)
}

// A bilingual row may name the same field twice. Pair only equivalent
// labels, never a subtotal and total or an arbitrary text prefix.
func amountNames(thai, english string) string {
	const slash = `[ \t]*/[ \t]*`
	th, en := "(?:"+thai+")", "(?:"+english+")"
	return th + slash + en + "|" + en + slash + th + "|" + th + "|" + en
}

const vatRate = `(?:[ \t]*\(?[ \t]*[7๗][ \t]*%[ \t]*\)?)?`

var printedAmountLabels = map[string]*regexp.Regexp{
	"sum":      amountLabel(`รวมเป็นเงิน`),
	"subtotal": amountLabel(amountNames(`ยอดก่อนภาษี|มูลค่าก่อนภาษี|รวมก่อนภาษี`, `subtotal`) + `|มูลค่าสินค้า|รวมเงิน`),
	"vat":      amountLabel(`(?:` + amountNames(`ภาษีมูลค่าเพิ่ม`+vatRate, `VAT\b`+vatRate) + `)[ \t]*(?:amount|จำนวนเงิน|จำนวน)?`),
	"wht":      amountLabel(`(?:WHT|withholding tax|ภาษีหัก ณ ที่จ่าย|หักภาษี ณ ที่จ่าย|หัก ณ ที่จ่าย)(?:[ \t]*[0-9๐-๙]+(?:\.[0-9๐-๙]+)?[ \t]*%)?`),
	"total":    amountLabel(amountNames(`ยอดรวมสุทธิ|ยอดสุทธิ|ยอดชำระสุทธิ|ยอดรวม|รวมทั้งสิ้น`, `(?:grand )?total`) + `|transfer amount|amount|ยอดชำระ|รวมเงินทั้งสิ้น|จำนวนเงินรวมทั้งสิ้น|จำนวนเงิน|ยอดโอน`),
}

// OpenThai sometimes emits two-column LaTeX instead of ordinary lines.
// Only unwrap a complete printed label/value pair in this matching view.
// Keep the original transcript as the evidence for every value.
func printedTableRows(layout string) string {
	const begin, end = `\begin{tabular}{cc}`, `\end{tabular}`
	if !strings.Contains(layout, begin) {
		return layout
	}
	lines := strings.Split(layout, "\n")
	start := -1
	for i, line := range lines {
		switch line {
		case begin:
			start = i + 1
		case end:
			if start < 0 {
				continue
			}
			for j := start; j < i; j++ {
				row, ok := strings.CutSuffix(lines[j], `\\`)
				label, amount, pair := strings.Cut(row, " & ")
				if !ok || !pair || strings.Contains(label+amount, "&") || PrintedMoneySatang(amount) == nil {
					continue
				}
				label = strings.ReplaceAll(label, `\%`, "%")
				plain := label + " " + amount
				for _, pattern := range printedAmountLabels {
					span := pattern.FindStringSubmatchIndex(plain)
					if span != nil && span[0] == 0 && span[2] == len(label)+1 && span[3] == len(plain) {
						lines[j] = plain
						break
					}
				}
			}
			start = -1
		}
	}
	return strings.Join(lines, "\n")
}

// An empty value marks a conflicting or malformed label that requires review.
func labeledAmounts(layout string) map[string]string {
	layout = printedTableRows(layout)
	// A flattened row may separate fields with two spaces, but the gap in
	// "VAT  amount" does not create a second field at the same printed price.
	vatPrices := make(map[int]bool)
	values := make(map[string]string)
	repeated := false
	for _, key := range []string{"vat", "subtotal", "wht", "total", "sum"} {
		for _, span := range printedAmountLabels[key].FindAllStringSubmatchIndex(layout, -1) {
			if key == "vat" {
				vatPrices[span[2]] = true
			} else if key == "total" && vatPrices[span[2]] {
				continue
			}
			// A wide gap after a slash cannot start an independent field.
			if span[0] > 0 && layout[span[0]-1] == '/' {
				continue
			}
			value := layout[span[2]:span[3]]
			tail := layout[span[3]:]
			prev, seen := values[key]
			if seen && (key == "vat" || key == "total" || key == "sum") {
				repeated = true
			}
			if (seen && thaiDigits(prev) != thaiDigits(value)) || (tail != "" && strings.IndexByte(" \t\r\n<|", tail[0]) < 0 && !strings.HasPrefix(tail, "บาท")) {
				value = ""
			}
			values[key] = value
		}
	}
	// รวมเป็นเงิน can also be the final price. Only copy the printed value
	// when two separate labels establish that it is the pre-tax amount.
	if quote, ok := values["sum"]; ok {
		delete(values, "sum")
		sum, vat, total := PrintedMoneySatang(quote), PrintedMoneySatang(values["vat"]), PrintedMoneySatang(values["total"])
		if _, explicit := values["subtotal"]; !explicit && !repeated && sum != nil && vat != nil && total != nil && *vat > 0 && *sum+*vat == *total {
			values["subtotal"] = quote
		}
	}
	return values
}
