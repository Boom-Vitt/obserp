package etax

import (
	"encoding/xml"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/money"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// Paths follow the ETDA TaxInvoice and Receipt CrossIndustryInvoice_2p0 schemas.
type envelope struct {
	XMLName xml.Name
	RSM     string      `xml:"xmlns:rsm,attr"`
	RAM     string      `xml:"xmlns:ram,attr"`
	Guide   guideline   `xml:"rsm:ExchangedDocumentContext>ram:GuidelineSpecifiedDocumentContextParameter>ram:ID"`
	Number  string      `xml:"rsm:ExchangedDocument>ram:ID"`
	Name    string      `xml:"rsm:ExchangedDocument>ram:Name"`
	Kind    string      `xml:"rsm:ExchangedDocument>ram:TypeCode"`
	Issued  string      `xml:"rsm:ExchangedDocument>ram:IssueDateTime"`
	Created string      `xml:"rsm:ExchangedDocument>ram:CreationDateTime"`
	Trade   transaction `xml:"rsm:SupplyChainTradeTransaction"`
}

type guideline struct {
	Agency  string `xml:"schemeAgencyID,attr"`
	Version string `xml:"schemeVersionID,attr"`
	ID      string `xml:",chardata"`
}

type transaction struct {
	Seller   tradeParty   `xml:"ram:ApplicableHeaderTradeAgreement>ram:SellerTradeParty"`
	Buyer    tradeParty   `xml:"ram:ApplicableHeaderTradeAgreement>ram:BuyerTradeParty"`
	Delivery struct{}     `xml:"ram:ApplicableHeaderTradeDelivery"`
	Currency string       `xml:"ram:ApplicableHeaderTradeSettlement>ram:InvoiceCurrencyCode"`
	Taxes    []tradeTax   `xml:"ram:ApplicableHeaderTradeSettlement>ram:ApplicableTradeTax"`
	Totals   headerTotals `xml:"ram:ApplicableHeaderTradeSettlement>ram:SpecifiedTradeSettlementHeaderMonetarySummation"`
	Lines    []tradeLine  `xml:"ram:IncludedSupplyChainTradeLineItem"`
}

type tradeParty struct {
	Name        string       `xml:"ram:Name"`
	ID          registration `xml:"ram:SpecifiedTaxRegistration>ram:ID"`
	Postcode    string       `xml:"ram:PostalTradeAddress>ram:PostcodeCode"`
	Address     string       `xml:"ram:PostalTradeAddress>ram:LineOne"`
	District    string       `xml:"ram:PostalTradeAddress>ram:CityName,omitempty"`
	Subdistrict string       `xml:"ram:PostalTradeAddress>ram:CitySubDivisionName,omitempty"`
	Country     string       `xml:"ram:PostalTradeAddress>ram:CountryID"`
	Province    string       `xml:"ram:PostalTradeAddress>ram:CountrySubDivisionID,omitempty"`
	Building    string       `xml:"ram:PostalTradeAddress>ram:BuildingNumber,omitempty"`
}

type registration struct {
	Scheme string `xml:"schemeID,attr"`
	Value  string `xml:",chardata"`
}

func (p Party) tradeParty() tradeParty {
	return tradeParty{Name: p.Name, ID: registration{"TXID", p.TaxID + p.BranchCode}, Postcode: p.Postcode, Address: p.Address,
		District: p.DistrictCode, Subdistrict: p.SubdistrictCode, Country: "TH", Province: p.ProvinceCode, Building: p.BuildingNumber}
}

type amount struct {
	Currency string `xml:"currencyID,attr"`
	Value    string `xml:",chardata"`
}

func thb(n int64) amount { return amount{"THB", money.FormatBaht(money.Satang(n))} }

type tradeTax struct {
	Type  string `xml:"ram:TypeCode"`
	Rate  string `xml:"ram:CalculatedRate"`
	Basis amount `xml:"ram:BasisAmount"`
	VAT   amount `xml:"ram:CalculatedAmount"`
}

func (g taxGroup) tradeTax() tradeTax {
	return tradeTax{g.kind, fmt.Sprintf("%d.%02d", g.rate/100, g.rate%100), thb(g.net), thb(g.vat)}
}

type headerTotals struct {
	Net   amount `xml:"ram:LineTotalAmount"`
	Basis amount `xml:"ram:TaxBasisTotalAmount"`
	VAT   amount `xml:"ram:TaxTotalAmount"`
	Gross amount `xml:"ram:GrandTotalAmount"`
}

type tradeLine struct {
	Number      int        `xml:"ram:AssociatedDocumentLineDocument>ram:LineID"`
	Description string     `xml:"ram:SpecifiedTradeProduct>ram:Name"`
	UnitPrice   amount     `xml:"ram:SpecifiedLineTradeAgreement>ram:GrossPriceProductTradePrice>ram:ChargeAmount"`
	Quantity    quantity   `xml:"ram:SpecifiedLineTradeDelivery>ram:BilledQuantity"`
	Tax         tradeTax   `xml:"ram:SpecifiedLineTradeSettlement>ram:ApplicableTradeTax"`
	Totals      lineTotals `xml:"ram:SpecifiedLineTradeSettlement>ram:SpecifiedTradeSettlementLineMonetarySummation"`
}

type quantity struct {
	Unit  string `xml:"unitCode,attr"`
	Count int64  `xml:",chardata"`
}

type lineTotals struct {
	VAT   amount `xml:"ram:TaxTotalAmount"`
	Net   amount `xml:"ram:NetLineTotalAmount"`
	Gross amount `xml:"ram:NetIncludingTaxesLineTotalAmount"`
}

// ErrParty identifies invalid frozen party details without returning those details.
var ErrParty = errors.New("invalid document party")

// UnsignedXML prepares XML for separate validation and signing. It never marks a sale as submitted.
func UnsignedXML(d Document) ([]byte, error) {
	var prefix, name string
	var numberLimit int
	switch d.Kind {
	case TaxInvoice:
		prefix, name, numberLimit = "TaxInvoice", "ใบกำกับภาษี", 35
	case Receipt:
		prefix, name, numberLimit = "Receipt", "ใบเสร็จรับเงิน", 16
	default:
		return nil, errors.New("etax: unsupported document kind")
	}
	if !textOK(d.Number, numberLimit) {
		return nil, errors.New("etax: invalid document number")
	}
	zone := time.FixedZone("ICT", 7*60*60)
	issued, err := time.ParseInLocation(time.DateOnly, d.IssueDate, zone)
	created := d.CreatedAt.In(zone)
	if err != nil || issued.Year() == 0 || d.CreatedAt.IsZero() || created.Format(time.DateOnly) != d.IssueDate {
		return nil, errors.New("etax: invalid issue or creation date")
	}
	if err := d.Seller.validate(true); err != nil {
		return nil, fmt.Errorf("%w: seller: %w", ErrParty, err)
	}
	if err := d.Buyer.validate(false); err != nil {
		return nil, fmt.Errorf("%w: buyer: %w", ErrParty, err)
	}
	groups, err := d.taxes()
	if err != nil {
		return nil, err
	}
	// Screen each descriptor and their ordered text together. A label and its number
	// may be on adjacent lines. Only structurally validated corporate IDs are exempt.
	texts := []string{d.Number, d.Seller.Name, d.Seller.Address, d.Seller.BuildingNumber, d.Buyer.Name, d.Buyer.Address, d.Buyer.BuildingNumber}
	for _, line := range d.Lines {
		texts = append(texts, line.Description)
	}
	for _, text := range append(texts, strings.Join(texts, " "), strings.Join(texts, "")) {
		if phiguard.BlockedTaxText(text) {
			return nil, phiguard.ErrBlocked
		}
	}

	ns := "urn:etda:uncefact:data:standard:" + prefix
	e := envelope{
		XMLName: xml.Name{Local: "rsm:" + prefix + "_CrossIndustryInvoice"},
		RSM:     ns + "_CrossIndustryInvoice:2",
		RAM:     ns + "_ReusableAggregateBusinessInformationEntity:2",
		Guide:   guideline{"ETDA", "v2.0", "ER3-2560"},
		Number:  d.Number, Name: name, Kind: d.Kind,
		Issued: created.Format(time.RFC3339Nano), Created: created.Format(time.RFC3339Nano),
		Trade: transaction{Seller: d.Seller.tradeParty(), Buyer: d.Buyer.tradeParty(), Currency: "THB"},
	}
	var basis int64
	for _, g := range groups {
		if g.net == 0 {
			continue
		}
		e.Trade.Taxes = append(e.Trade.Taxes, g.tradeTax())
		if g.kind == VAT {
			basis += g.net
		}
	}
	if d.Kind == TaxInvoice && basis == 0 {
		return nil, errors.New("etax: exempt-only sale requires a receipt")
	}
	e.Trade.Totals = headerTotals{thb(d.NetSatang), thb(basis), thb(d.VATSatang), thb(d.TotalSatang)}
	for i, l := range d.Lines {
		tax := taxGroup{l.TaxType, l.VATBasisPoints, l.NetSatang, l.VATSatang}
		e.Trade.Lines = append(e.Trade.Lines, tradeLine{
			Number: i + 1, Description: l.Description, UnitPrice: thb(l.UnitPriceSatang),
			Quantity: quantity{l.UnitCode, l.Quantity}, Tax: tax.tradeTax(),
			Totals: lineTotals{thb(l.VATSatang), thb(l.NetSatang), thb(l.NetSatang + l.VATSatang)},
		})
	}
	b, err := xml.Marshal(e)
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), b...), nil
}
