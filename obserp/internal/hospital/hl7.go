package hospital

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Boom-Vitt/obserp/internal/money"
)

var (
	ErrHL7Structure = errors.New("hospital: not a well-formed HL7 v2 DFT^P03 message (MSH, PID, PV1 and FT1 are required)")
	ErrHL7Field     = errors.New("hospital: an HL7 field is missing or malformed")
)

// ParseDFTP03 maps one HL7 v2 DFT^P03 message to a Batch.
//
// It reads billing references only: MSH-3/4/7/10, PV1-3/19 and
// FT1-2/6/7/11/13/14/15. PID (patient identity) and FT1-19 (diagnosis) are
// never copied out of the message, and an error never quotes a field value.
//
// Mapping: MSH-4 is the hospital, MSH-7 the business date and MSH-10 the
// idempotency key. FT1-6 CG is a charge and CD a credit. HL7 v2 has no field
// that links a credit to its charge, so by local convention FT1-2 of a CD names
// the charge it reverses, and a CD without an amount voids what is left of it.
// FT1-14 with FT1-15 gives the insured part; the rest of FT1-11 is self pay.
// PV1 is optional in the standard but required here: PV1-19 is the encounter.
func ParseDFTP03(msg string) (Batch, error) {
	// An MLLP frame wraps the message in 0x0B ... 0x1C 0x0D.
	msg = strings.Trim(msg, "\x0b\x1c\r\n\t ")
	segments := strings.FieldsFunc(msg, func(r rune) bool { return r == '\r' || r == '\n' })
	if len(segments) == 0 || !strings.HasPrefix(segments[0], `MSH|^~\&|`) {
		return Batch{}, ErrHL7Structure
	}
	// MSH-1 is the separator itself, so MSH-n sits at index n-1.
	msh := strings.Split(segments[0], "|")
	messageType := strings.Split(hl7Field(msh, 8), "^")
	if len(messageType) < 2 || messageType[0] != "DFT" || messageType[1] != "P03" {
		return Batch{}, ErrHL7Structure
	}
	stamp := hl7Field(msh, 6)
	if len(stamp) < 8 {
		return Batch{}, fmt.Errorf("MSH-7: %w", ErrHL7Field)
	}
	b := Batch{
		HospitalID:   hl7Component(hl7Field(msh, 3)),
		SendingApp:   hl7Component(hl7Field(msh, 2)),
		MsgControlID: hl7Field(msh, 9),
		BusinessDate: stamp[:4] + "-" + stamp[4:6] + "-" + stamp[6:8],
	}
	if err := b.validateHeader(); err != nil {
		return Batch{}, fmt.Errorf("MSH-3/4/7/10: %w", ErrHL7Field)
	}

	var hasPID, hasPV1 bool
	var encounter, ward string
	for _, segment := range segments[1:] {
		f := strings.Split(segment, "|")
		switch f[0] {
		case "PID":
			hasPID = true
		case "PV1":
			if hasPV1 {
				return Batch{}, ErrHL7Structure
			}
			hasPV1 = true
			ward = hl7Component(hl7Field(f, 3))
			encounter = hl7Component(hl7Field(f, 19))
			if encounter == "" {
				return Batch{}, fmt.Errorf("PV1-19: %w", ErrHL7Field)
			}
		case "FT1":
			if !hasPID || !hasPV1 || len(b.Charges) >= maxBatchCharges {
				return Batch{}, ErrHL7Structure
			}
			n := len(b.Charges) + 1
			c, err := parseFT1(f, b.MsgControlID+"-"+strconv.Itoa(n), ward)
			if err != nil {
				return Batch{}, fmt.Errorf("FT1[%d]-%w", n, err)
			}
			c.EncounterRef = encounter
			b.Charges = append(b.Charges, c)
		}
	}
	if !hasPID || !hasPV1 || len(b.Charges) == 0 {
		return Batch{}, ErrHL7Structure
	}
	return b, nil
}

// parseFT1 maps one FT1 segment; lineRef names a line that has no usable FT1-2.
func parseFT1(f []string, lineRef, ward string) (Charge, error) {
	bad := func(field string) error { return fmt.Errorf("%s: %w", field, ErrHL7Field) }
	txnID := hl7Component(hl7Field(f, 2))
	amountText := hl7Field(f, 11)
	var c Charge
	switch hl7Field(f, 6) {
	case "CG":
		c.Type, c.TxnRef = ChargeTypeCharge, txnID
		if c.TxnRef == "" {
			c.TxnRef = lineRef
		}
		if c.CostCenter = hl7Component(hl7Field(f, 13)); c.CostCenter == "" {
			c.CostCenter = ward
		}
		c.RevenueClass = classForCostCenter(c.CostCenter)
		code := strings.Split(hl7Field(f, 7), "^")
		if len(code) >= 3 && strings.TrimSpace(code[2]) == "TMT" {
			c.TMTCode = strings.TrimSpace(code[0])
			if c.TMTCode == "" {
				return Charge{}, bad("7")
			}
		} else {
			c.ChargeCode = strings.TrimSpace(code[0])
		}
	case "CD":
		if txnID == "" {
			return Charge{}, bad("2")
		}
		c.TxnRef, c.ReversesTxnRef = lineRef, txnID
		if amountText == "" {
			c.Type = ChargeTypeVoid
			return c, nil
		}
		c.Type = ChargeTypeCredit
	default:
		return Charge{}, bad("6")
	}

	total, negative, err := parseHL7Money(amountText)
	if err != nil || (negative && c.Type == ChargeTypeCharge) {
		return Charge{}, bad("11")
	}
	payer := PayerType(hl7Component(hl7Field(f, 14)))
	insuredText := hl7Field(f, 15)
	switch {
	case payer == "" && insuredText != "":
		return Charge{}, bad("14")
	case payer == "" || payer == PayerSelfPay:
		c.Payers = []PayerAmount{{PayerSelfPay, total}}
	case insuredText == "":
		c.Payers = []PayerAmount{{payer, total}}
	default:
		insured, negInsured, err := parseHL7Money(insuredText)
		if err != nil || (negInsured && c.Type == ChargeTypeCharge) || insured > total {
			return Charge{}, bad("15")
		}
		if insured > 0 {
			c.Payers = append(c.Payers, PayerAmount{payer, insured})
		}
		if total > insured {
			c.Payers = append(c.Payers, PayerAmount{PayerSelfPay, total - insured})
		}
	}
	return c, nil
}

// parseHL7Money reads the amount of a CP/MO value ("1500.00", "1500.00&THB",
// "1500.00&THB^UP") as exact satang. A credit may carry a minus sign.
func parseHL7Money(v string) (satang int64, negative bool, err error) {
	v = hl7Component(v)
	amount, currency, hasCurrency := strings.Cut(v, "&")
	if hasCurrency && strings.TrimSpace(currency) != "THB" {
		return 0, false, ErrHL7Field
	}
	amount = strings.TrimSpace(amount)
	amount, negative = strings.CutPrefix(amount, "-")
	parsed, err := money.ParseBaht(amount)
	if err != nil {
		return 0, false, ErrHL7Field
	}
	return int64(parsed), negative, nil
}

// classForCostCenter derives the VAT class of an HL7 charge.
//
// shortcut: the class is the department code's leading word (RETAIL-OTC is
// RETAIL, anything else is MEDICAL); read it from the HIS charge master once
// that mapping is agreed.
func classForCostCenter(costCenter string) RevenueClass {
	head, _, _ := strings.Cut(strings.ToUpper(costCenter), "-")
	if class := RevenueClass(head); class.valid() {
		return class
	}
	return RevMedical
}

func hl7Field(fields []string, i int) string {
	if i < len(fields) {
		return strings.TrimSpace(fields[i])
	}
	return ""
}

// hl7Component returns the first component of a field.
func hl7Component(v string) string {
	first, _, _ := strings.Cut(v, "^")
	return strings.TrimSpace(first)
}
