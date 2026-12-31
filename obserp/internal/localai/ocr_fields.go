package localai

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

type OCRFields struct {
	Vendor         *string       `json:"vendor"`
	Date           *string       `json:"date"`
	DocumentNumber *string       `json:"documentNumber"`
	Description    *string       `json:"description"`
	SubtotalSatang *int64        `json:"subtotalSatang"`
	VATSatang      *int64        `json:"vatSatang"`
	TotalSatang    *int64        `json:"totalSatang"`
	TaxID          *string       `json:"taxId,omitempty"`
	Branch         *string       `json:"branch,omitempty"`
	Currency       *string       `json:"currency,omitempty"`
	WHTSatang      *int64        `json:"whtSatang,omitempty"`
	LineItems      []OCRLineItem `json:"lineItems,omitempty"`
}

type OCRLineItem struct {
	Description     string   `json:"description"`
	Quantity        *float64 `json:"quantity"`
	UnitPriceSatang *int64   `json:"unitPriceSatang"`
	TotalSatang     *int64   `json:"totalSatang"`
}

type OCRFieldMeta struct {
	Confidence float64 `json:"confidence"`
	Source     string  `json:"source"`
}

var printedMoneyPattern = regexp.MustCompile(`^(?:[0-9]+|[1-9][0-9]{0,2}(?:,[0-9]{3})+)(?:\.[0-9]{1,2})?$`)
var moneyPrefix = regexp.MustCompile(`(?i)^(?:฿|THB)\s*`)
var moneySuffix = regexp.MustCompile(`(?i)\s*(?:บาท|THB)$`)

func thaiDigits(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '๐' && r <= '๙' {
			return '0' + r - '๐'
		}
		return r
	}, s)
}

// PrintedMoneySatang accepts only exact nonnegative printed THB, with no float,
// rounding, arbitrary punctuation stripping, conversion or model arithmetic.
func PrintedMoneySatang(raw string) *int64 {
	if utf16Length(raw) > 40 {
		return nil
	}
	s := thaiDigits(strings.TrimSpace(raw))
	s = moneyPrefix.ReplaceAllString(s, "")
	s = moneySuffix.ReplaceAllString(s, "")
	if strings.HasSuffix(s, ".-") { // Thai receipts print whole baht as "1,070.-"
		s = strings.TrimSuffix(s, ".-")
		if strings.Contains(s, ".") {
			return nil
		}
	}
	if !printedMoneyPattern.MatchString(s) {
		return nil
	}
	s = strings.ReplaceAll(s, ",", "")
	parts := strings.Split(s, ".")
	whole, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || whole > erpwire.MaxSafeInteger/100 {
		return nil
	}
	value := whole * 100
	if len(parts) == 2 {
		dec := parts[1]
		if len(dec) == 1 {
			dec += "0"
		}
		fraction, _ := strconv.ParseInt(dec, 10, 64)
		value += fraction
	}
	if value > erpwire.MaxSafeInteger {
		return nil
	}
	return &value
}

var isoDate = regexp.MustCompile(`^([0-9]{4})-([0-9]{2})-([0-9]{2})$`)
var dmyDate = regexp.MustCompile(`^([0-9]{1,2})[/.-]([0-9]{1,2})[/.-]([0-9]{4})$`)
var thaiDate = regexp.MustCompile(`^([0-9]{1,2})\s+([ก-๙.]+(?:\s[ก-๙.]+)?|[A-Za-z]{3,9}\.?),?\s+([0-9]{4})$`)
var thaiMonths = []string{"มกราคม", "กุมภาพันธ์", "มีนาคม", "เมษายน", "พฤษภาคม", "มิถุนายน", "กรกฎาคม", "สิงหาคม", "กันยายน", "ตุลาคม", "พฤศจิกายน", "ธันวาคม"}
var thaiMonthAbbr = []string{"มค", "กพ", "มีค", "เมย", "พค", "มิย", "กค", "สค", "กย", "ตค", "พย", "ธค"}
var englishMonths = []string{"january", "february", "march", "april", "may", "june", "july", "august", "september", "october", "november", "december"}

// monthNumber reads a printed month name: Thai full or abbreviated ("พ.ย."), English full or three-letter.
func monthNumber(name string) int {
	abbr := strings.NewReplacer(".", "", " ", "").Replace(name)
	lower := strings.ToLower(abbr)
	for i := range thaiMonths {
		if name == thaiMonths[i] || abbr == thaiMonthAbbr[i] || lower == englishMonths[i] || lower == englishMonths[i][:3] || i == 8 && lower == "sept" {
			return i + 1
		}
	}
	return 0
}

func PrintedDate(raw string) *string {
	s := thaiDigits(strings.TrimSpace(raw))
	year, month, day := 0, 0, 0
	atoi := func(s string) int { n, _ := strconv.Atoi(s); return n }
	if m := isoDate.FindStringSubmatch(s); m != nil {
		year, month, day = atoi(m[1]), atoi(m[2]), atoi(m[3])
	} else if m := dmyDate.FindStringSubmatch(s); m != nil {
		day, month, year = atoi(m[1]), atoi(m[2]), atoi(m[3])
		if year < 2400 && day <= 12 && month <= 12 && day != month {
			return nil
		}
	} else if m := thaiDate.FindStringSubmatch(s); m != nil {
		day, month, year = atoi(m[1]), monthNumber(m[2]), atoi(m[3])
	} else {
		return nil
	}
	if year >= 2400 {
		year -= 543
	}
	if year < 1900 || year > 2200 || month < 1 || month > 12 || day < 1 || day > 31 {
		return nil
	}
	d := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	if d.Year() != year || int(d.Month()) != month || d.Day() != day {
		return nil
	}
	result := d.Format("2006-01-02")
	return &result
}

var quantityPattern = regexp.MustCompile(`^[0-9]+(?:\.[0-9]{1,4})?$`)
var ocrTableRow = regexp.MustCompile(`(?is)<tr(?:\s[^>]*)?>.*?</tr\s*>`)
var unsupportedField = regexp.MustCompile(`(?i)\[unreadable\]|^(?:unknown|n/a|null)$`)
var foreignCurrency = regexp.MustCompile(`(?i)(?:\b(?:USD|EUR|GBP|JPY|CNY|SGD|AUD|MYR|LAK|KHR|MMK)\b|[$€£¥])`)

// A substring of a larger amount (or a percentage) is not a printed price.
func containsPrintedNumber(source, quote string) bool {
	if quote == "" {
		return false
	}
	for start := 0; start < len(source); {
		i := strings.Index(source[start:], quote)
		if i < 0 {
			break
		}
		i += start
		end := i + len(quote)
		if (i == 0 || strings.IndexByte("0123456789.,+/-", source[i-1]) < 0) &&
			(end == len(source) || strings.IndexByte("0123456789.,/-", source[end]) < 0) &&
			!strings.HasPrefix(strings.TrimLeft(source[end:], " \t"), "%") {
			return true
		}
		start = i + 1
	}
	return false
}

// ParseOCRFields validates model-supplied structured OCR JSON against verbatim source text.
func ParseOCRFields(raw, source string) (OCRFields, []string) { return parseOCRFields(raw, source) }

// OCRStructureSchema returns the JSON schema for Thai/English accounting OCR extraction.
func OCRStructureSchema() map[string]any { return ocrStructureSchema(true) }

// FieldMetadata computes conservative review metadata and arithmetic/ID/Thai-digit warnings for
// OCR fields. text is the transcription the fields came from; independent is a second reader's
// transcription of the same page (Tesseract tha), used only to detect Thai digits. Either may be empty.
func FieldMetadata(fields OCRFields, source, text, independent string) (map[string]OCRFieldMeta, []string) {
	return fieldMetadata(fields, source, text, independent)
}

func parseOCRFields(raw, source string) (OCRFields, []string) {
	fields := OCRFields{}
	warnings := []string{}
	// Thai and Arabic digits are the same printed value; models often transliterate one into the other.
	foldedSource := thaiDigits(source)
	inSource := func(s string) bool { return strings.Contains(foldedSource, thaiDigits(s)) }
	var data map[string]any
	if strictJSON([]byte(raw), &data) != nil || data == nil {
		return fields, []string{"Structured fields could not be read; use the source text and enter fields manually."}
	}
	var schemaValue any
	_ = strictJSON(jsonBytes(ocrStructureSchema(false)), &schemaValue)
	if validateSchema(schemaValue, data) != nil {
		return fields, []string{"Structured fields did not match the review schema; enter fields manually."}
	}
	quoted := func(key string, max int) *string {
		v := data[key]
		if v == nil {
			return nil
		}
		s, ok := v.(string)
		if !ok {
			warnings = append(warnings, key+": unsupported by the extracted source; left unknown.")
			return nil
		}
		s = strings.TrimSpace(s)
		if s == "" || utf16Length(s) > max || unsupportedField.MatchString(s) || !inSource(s) {
			warnings = append(warnings, key+": unsupported by the extracted source; left unknown.")
			return nil
		}
		return &s
	}
	fields.Vendor = quoted("vendor", 200)
	fields.DocumentNumber = quoted("documentNumber", 200)
	fields.Description = quoted("description", 1000)
	fields.TaxID = quoted("taxId", 40)
	if fields.TaxID != nil {
		normalized := normalizeTaxID(*fields.TaxID)
		if len(normalized) == 13 {
			fields.TaxID = &normalized
		} else {
			fields.TaxID = nil
		}
	}
	fields.Branch = quoted("branch", 100)
	if value := quoted("currency", 3); value != nil && *value == "THB" {
		fields.Currency = value
	}
	if date := quoted("date", 30); date != nil {
		fields.Date = PrintedDate(*date)
		if fields.Date == nil {
			warnings = append(warnings, "Date is invalid or day/month order is ambiguous; left unknown.")
		}
	}
	for _, pair := range []struct {
		key    string
		target **int64
	}{{"subtotal", &fields.SubtotalSatang}, {"vat", &fields.VATSatang}, {"total", &fields.TotalSatang}, {"wht", &fields.WHTSatang}} {
		if s := quoted(pair.key, 40); s != nil {
			if containsPrintedNumber(foldedSource, thaiDigits(*s)) {
				*pair.target = PrintedMoneySatang(*s)
			}
			if *pair.target == nil {
				warnings = append(warnings, pair.key+": malformed THB amount; left unknown (no rounding).")
			}
		}
	}
	if rows, ok := data["lineItems"].([]any); ok && len(rows) <= 100 {
		tableRows := ocrTableRow.FindAllString(foldedSource, -1)
		for _, raw := range rows {
			row, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			description, ok := row["description"].(string)
			if !ok || strings.TrimSpace(description) == "" || unsupportedField.MatchString(description) || utf16Length(description) > 500 || !inSource(description) {
				continue
			}
			evidence := foldedSource
			if len(tableRows) != 0 {
				evidence = ""
				for _, printedRow := range tableRows {
					if strings.Contains(printedRow, thaiDigits(description)) {
						if evidence != "" { // Same description on multiple rows.
							evidence = ""
							break
						}
						evidence = printedRow
					}
				}
				if evidence == "" {
					continue
				}
			}
			item := OCRLineItem{Description: description}
			if text, ok := row["quantity"].(string); ok && len(text) <= 20 && containsPrintedNumber(evidence, thaiDigits(text)) && quantityPattern.MatchString(thaiDigits(text)) {
				if quantity, err := strconv.ParseFloat(thaiDigits(text), 64); err == nil && quantity > 0 && quantity <= 1_000_000 {
					item.Quantity = &quantity
				}
			}
			for key, target := range map[string]**int64{"unitPrice": &item.UnitPriceSatang, "total": &item.TotalSatang} {
				if text, ok := row[key].(string); ok && containsPrintedNumber(evidence, thaiDigits(text)) {
					*target = PrintedMoneySatang(text)
				}
			}
			fields.LineItems = append(fields.LineItems, item)
		}
	}
	if foreignCurrency.MatchString(source) {
		fields.SubtotalSatang = nil
		fields.VATSatang = nil
		fields.TotalSatang = nil
		fields.WHTSatang = nil
		fields.LineItems = nil
		warnings = append(warnings, "Foreign or mixed currency found; monetary fields left unknown. THB conversion is never inferred.")
	}
	// A verbatim price from elsewhere on the page can still be the wrong field.
	labels := labeledAmounts(strings.ReplaceAll(source, `\n`, "\n"))
	for key, target := range map[string]**int64{"subtotal": &fields.SubtotalSatang, "vat": &fields.VATSatang, "total": &fields.TotalSatang, "wht": &fields.WHTSatang} {
		if quote, ok := labels[key]; ok && *target != nil {
			if labeled := PrintedMoneySatang(quote); labeled == nil || **target != *labeled {
				*target = nil
				if key == "vat" {
					fields.SubtotalSatang = nil
				}
				warnings = append(warnings, key+": suggestion conflicts with the printed label; left unknown.")
			}
		}
	}
	// A model may quote a real VAT amount as the invoice total. Require
	// independent evidence when these values coincide.
	if _, explicit := labels["total"]; !explicit && fields.TotalSatang != nil {
		if vat := PrintedMoneySatang(labels["vat"]); vat != nil && *vat == *fields.TotalSatang {
			fields.TotalSatang = nil
			warnings = append(warnings, "Total repeats the printed VAT without its own label; left unknown.")
		}
	}
	if fields.TotalSatang != nil && *fields.TotalSatang <= 0 {
		fields.TotalSatang = nil
		warnings = append(warnings, "Total must be above zero; left unknown.")
	}
	if fields.VATSatang != nil && (fields.TotalSatang == nil || *fields.VATSatang > *fields.TotalSatang) {
		fields.VATSatang = nil
		warnings = append(warnings, "VAT cannot be checked against a valid total; left unknown.")
	}
	if fields.SubtotalSatang != nil && fields.TotalSatang != nil && !sumsToTotal(fields, 0) {
		fields.SubtotalSatang = nil
		fields.VATSatang = nil
		warnings = append(warnings, "Subtotal + VAT does not equal total exactly in satang; subtotal/VAT left unknown. Check discounts and other charges manually.")
	}
	warnings = append(warnings, "VAT is transcribed only, not calculated or certified. Verify tax invoice eligibility, rate, discounts and totals manually.")
	return fields, warnings
}

// sumsToTotal checks subtotal (+ VAT) against the printed total within slack
// satang. A withholding voucher may print the total gross or net of WHT, so
// both readings count when WHT is known.
func sumsToTotal(f OCRFields, slack int64) bool {
	gross := *f.SubtotalSatang
	if f.VATSatang != nil {
		gross += *f.VATSatang
	}
	matches := func(total int64) bool {
		if f.VATSatang == nil {
			return *f.SubtotalSatang <= total+slack
		}
		return gross-total >= -slack && gross-total <= slack
	}
	return matches(*f.TotalSatang) || f.WHTSatang != nil && matches(*f.TotalSatang+*f.WHTSatang)
}

func ocrStructureSchema(request bool) map[string]any {
	props := map[string]any{}
	keys := []string{"vendor", "date", "documentNumber", "description", "subtotal", "vat", "total"}
	for _, key := range keys {
		props[key] = map[string]any{"type": []string{"string", "null"}}
	}
	for _, key := range []string{"taxId", "branch", "currency", "wht"} {
		props[key] = map[string]any{"type": []string{"string", "null"}}
	}
	itemProps := map[string]any{}
	for _, key := range []string{"description", "quantity", "unitPrice", "total"} {
		itemProps[key] = map[string]any{"type": []string{"string", "null"}}
	}
	props["lineItems"] = map[string]any{"type": "array", "maxItems": 100, "items": objectSchema(itemProps, "description", "quantity", "unitPrice", "total")}
	// The request form requires every field, each of which may be null: under constrained decoding
	// a model can skip an optional one outright, and vLLM lost 4 of 12 tax IDs that way.
	if request {
		keys = append(keys, "taxId", "branch", "currency", "wht", "lineItems")
	}
	return objectSchema(props, keys...)
}

var taxSeparator = regexp.MustCompile(`[\s-]`)
var taxDigits = regexp.MustCompile(`^[0-9]{13}$`)

func normalizeTaxID(raw string) string { return taxSeparator.ReplaceAllString(thaiDigits(raw), "") }

// ValidThaiTaxID is the Mod-11 check shared by 13-digit tax IDs and citizen IDs. It is a
// partial guard: weights run 13..2, so an error in the third digit (weight 11) never changes
// the check, and about one in ten wholly wrong numbers still passes.
func ValidThaiTaxID(raw string) bool {
	value := normalizeTaxID(raw)
	if !taxDigits.MatchString(value) || value == "0000000000000" {
		return false
	}
	sum := 0
	for i := 0; i < 12; i++ {
		sum += int(value[i]-'0') * (13 - i)
	}
	return (11-sum%11)%10 == int(value[12]-'0')
}

// Four Thai digits in a row, one separator allowed between digits: a printed ID, date or amount.
// Tesseract's Thai model also emits stray single digits; this run caught every Thai-digit page
// and no Arabic-digit page in the 120-page Thai OCR benchmark (2026-12-06).
var thaiDigitRun = regexp.MustCompile(`[๐-๙](?:[,.:/ -]?[๐-๙]){3}`)

// A labeled citizen ID on a hospital form: "เลขประจำตัวประชาชน", "เลขบัตรประชาชน", "Citizen ID".
var citizenID = regexp.MustCompile(`(?i)(?:(?:เลข|บัตร)[^0-9๐-๙\n]{0,16}ประชาชน|citizen\s*id|national\s*id|id\s*card)[^0-9๐-๙\n]*([0-9๐-๙][0-9๐-๙ -]{8,24}[0-9๐-๙])`)

func fieldMetadata(fields OCRFields, source, text, independent string) (map[string]OCRFieldMeta, []string) {
	meta := map[string]OCRFieldMeta{}
	warnings := []string{}
	base := 0.8
	if source == "tesseract" {
		base = 0.65
	}
	for key, known := range map[string]bool{"vendor": fields.Vendor != nil, "date": fields.Date != nil, "documentNumber": fields.DocumentNumber != nil, "description": fields.Description != nil, "subtotalSatang": fields.SubtotalSatang != nil, "vatSatang": fields.VATSatang != nil, "totalSatang": fields.TotalSatang != nil, "taxId": fields.TaxID != nil, "branch": fields.Branch != nil, "currency": fields.Currency != nil, "whtSatang": fields.WHTSatang != nil, "lineItems": len(fields.LineItems) > 0} {
		confidence := 0.0
		if known && source != "manual" {
			confidence = base
		}
		meta[key] = OCRFieldMeta{Confidence: confidence, Source: source}
	}
	lower := func(key string) { meta[key] = OCRFieldMeta{Confidence: 0.25, Source: source} }
	if fields.TaxID != nil && !ValidThaiTaxID(*fields.TaxID) {
		lower("taxId")
		warnings = append(warnings, "Tax ID checksum failed. Compare all thirteen digits with the original.")
	}
	if fields.SubtotalSatang != nil && fields.VATSatang != nil {
		vatExpected := (*fields.SubtotalSatang*7 + 50) / 100
		difference := *fields.VATSatang - vatExpected
		if difference < -1 || difference > 1 {
			lower("vatSatang")
			warnings = append(warnings, "VAT differs from 7% of subtotal. Review the applicable rate and original amounts.")
		}
	}
	if fields.SubtotalSatang != nil && fields.VATSatang != nil && fields.TotalSatang != nil {
		if !sumsToTotal(fields, 1) {
			lower("subtotalSatang")
			lower("vatSatang")
			lower("totalSatang")
			warnings = append(warnings, "Subtotal plus VAT differs from total. Review discounts and other charges.")
		}
	}
	if fields.SubtotalSatang != nil && len(fields.LineItems) > 0 {
		sum, complete := int64(0), true
		for _, item := range fields.LineItems {
			if item.TotalSatang == nil {
				complete = false
				break
			}
			sum += *item.TotalSatang
		}
		if complete && (sum-*fields.SubtotalSatang > 1 || *fields.SubtotalSatang-sum > 1) {
			lower("lineItems")
			lower("subtotalSatang")
			warnings = append(warnings, "Line items do not add up to the subtotal. Check each row and any discount against the original.")
		}
	}
	// Partial guard (see ValidThaiTaxID): only labeled IDs are checked.
	for _, m := range citizenID.FindAllStringSubmatch(text, -1) {
		if id := normalizeTaxID(m[1]); (fields.TaxID == nil || id != *fields.TaxID) && !ValidThaiTaxID(id) {
			warnings = append(warnings, "A citizen ID on this page fails its checksum. Compare all thirteen digits with the original.")
			break
		}
	}
	// Vision models also rewrite Thai digits as wrong Arabic ones (5 of 37 benchmark pages kept
	// none), so a second reader's transcript counts too.
	if thaiDigitRun.MatchString(text) || thaiDigitRun.MatchString(independent) {
		for _, key := range []string{"taxId", "date", "documentNumber", "branch", "subtotalSatang", "vatSatang", "totalSatang", "whtSatang", "lineItems"} {
			if meta[key].Confidence > 0.25 {
				lower(key)
			}
		}
		warnings = append(warnings, "Thai digits are printed on this page. Local OCR often misreads them or rewrites them as wrong Arabic digits; check every ID, date and amount against the original.")
	}
	return meta, warnings
}
