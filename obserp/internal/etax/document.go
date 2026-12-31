// Package etax prepares unsigned ETDA v2.0 sales documents from posted THB amounts.
package etax

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/money"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

const (
	TaxInvoice = "388"
	Receipt    = "T01"
	VAT        = "VAT"
	Exempt     = "FRE"
)

// Document is an immutable sale snapshot. IssueDate is the Thai calendar day in YYYY-MM-DD (CE).
type Document struct {
	Kind        string    `json:"kind"`
	Number      string    `json:"number"`
	IssueDate   string    `json:"issue_date"`
	CreatedAt   time.Time `json:"created_at"`
	Seller      Party     `json:"seller"`
	Buyer       Party     `json:"buyer"`
	Lines       []Line    `json:"lines"`
	NetSatang   int64     `json:"net_satang"`
	VATSatang   int64     `json:"vat_satang"`
	TotalSatang int64     `json:"total_satang"`
}

// Party is a Thai juristic person. The seller must supply structured address codes.
type Party struct {
	Name            string `json:"name"`
	TaxID           string `json:"tax_id"`
	BranchCode      string `json:"branch_code"`
	Address         string `json:"address"`
	Postcode        string `json:"postcode"`
	BuildingNumber  string `json:"building_number,omitempty"`
	ProvinceCode    string `json:"province_code,omitempty"`
	DistrictCode    string `json:"district_code,omitempty"`
	SubdistrictCode string `json:"subdistrict_code,omitempty"`
}

// Line prices are net of VAT. FRE and zero-rated VAT are separate classifications.
type Line struct {
	Description     string `json:"description"`
	UnitCode        string `json:"unit_code"`
	Quantity        int64  `json:"quantity"`
	UnitPriceSatang int64  `json:"unit_price_satang"`
	TaxType         string `json:"tax_type"`
	VATBasisPoints  int64  `json:"vat_basis_points"`
	NetSatang       int64  `json:"net_satang"`
	VATSatang       int64  `json:"vat_satang"`
}

func textOK(s string, limit int) bool {
	return s != "" && strings.TrimSpace(s) == s && utf8.ValidString(s) && utf8.RuneCountInString(s) <= limit &&
		!strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0xfffe || r == 0xffff || r == utf8.RuneError })
}

func digits(s string, n int) bool { return len(s) == n && strings.Trim(s, "0123456789") == "" }

func (p Party) validLocation() bool {
	s := p.SubdistrictCode
	if len(s) != 6 || s[:4] != p.DistrictCode || s[:2] != p.ProvinceCode {
		return false
	}
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return false
	}
	i := sort.Search(len(subdistricts), func(i int) bool { return subdistricts[i][1] >= uint32(n) })
	return i < len(subdistricts) && subdistricts[i][0] <= uint32(n)
}

// ErrAddress identifies location details that can be corrected during preparation.
var ErrAddress = errors.New("invalid address codes, postcode or building number")

func (p Party) validate(seller bool) error {
	if !phiguard.CompanyTaxID(p.TaxID) || !digits(p.BranchCode, 5) {
		return errors.New("invalid corporate tax ID or branch code")
	}
	if !textOK(p.Name, 256) || !textOK(p.Address, 256) {
		return errors.New("invalid name or address")
	}
	if !digits(p.Postcode, 5) || p.Postcode[0] == '0' {
		return ErrAddress
	}
	if seller || p.BuildingNumber != "" || p.ProvinceCode != "" || p.DistrictCode != "" || p.SubdistrictCode != "" {
		if !textOK(p.BuildingNumber, 16) || !p.validLocation() {
			return ErrAddress
		}
	}
	return nil
}

// SaleUnit recognizes the supported codes from https://service.unece.org/trade/uncefact/vocabulary/rec20/
func SaleUnit(code string) bool {
	switch code {
	case "BX", "C62", "DAY", "E48", "EA", "GRM", "H87", "HUR", "KGM", "LTR", "MIN", "MLT", "MON", "MTR", "PK", "SET":
		return true
	}
	return false
}

type taxGroup struct {
	kind           string
	rate, net, vat int64
}

// Reconcile to posted amounts before serializing anything.
func (d Document) taxes() ([]taxGroup, error) {
	const maxSatang = int64(money.MaxSafeSatang)
	if len(d.Lines) == 0 {
		return nil, errors.New("etax: missing sale lines")
	}
	groups := []taxGroup{{kind: VAT, rate: 700}, {kind: VAT}, {kind: Exempt}}
	var net, vat int64
	for i, l := range d.Lines {
		if !textOK(l.Description, 256) || !SaleUnit(l.UnitCode) {
			return nil, fmt.Errorf("etax: invalid description or unit on line %d", i+1)
		}
		if l.Quantity <= 0 || l.UnitPriceSatang <= 0 || l.UnitPriceSatang > maxSatang/l.Quantity || l.Quantity*l.UnitPriceSatang != l.NetSatang {
			return nil, fmt.Errorf("etax: invalid quantity, price or net on line %d", i+1)
		}
		var g *taxGroup
		for j := range groups {
			if groups[j].kind == l.TaxType && groups[j].rate == l.VATBasisPoints {
				g = &groups[j]
				break
			}
		}
		// At most 700 bps times MaxSafeSatang fits in int64, including the half-up offset.
		if g == nil || l.VATSatang != (l.NetSatang*g.rate+5000)/10000 {
			return nil, fmt.Errorf("etax: invalid tax type, rate or VAT on line %d", i+1)
		}
		net += l.NetSatang
		vat += l.VATSatang
		if net+vat > maxSatang {
			return nil, errors.New("etax: amount outside safe satang range")
		}
		g.net += l.NetSatang
		g.vat += l.VATSatang
	}
	if net != d.NetSatang || vat != d.VATSatang || net+vat != d.TotalSatang {
		return nil, errors.New("etax: totals do not reconcile")
	}
	return groups, nil
}
