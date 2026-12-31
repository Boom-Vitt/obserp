package etax

import (
	"bytes"
	"crypto"
	"crypto/rsa"
	"crypto/sha512"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"time"
)

// RD Digital Signature guide, pp. 14–17. Never accept caller-supplied XML,
// transforms, namespace declarations, key material or reference URIs.
const (
	dsNS         = "http://www.w3.org/2000/09/xmldsig#"
	xadesNS      = "http://uri.etsi.org/01903/v1.3.2#"
	digestMethod = `<ds:DigestMethod Algorithm="http://www.w3.org/2001/04/xmlenc#sha512"></ds:DigestMethod>`
)

var (
	ErrCertificate = errors.New("etax: invalid signing certificate")
	ErrSignature   = errors.New("etax: signature verification failed")
)

func checkCertificate(c *x509.Certificate, at time.Time) (*rsa.PublicKey, error) {
	if c == nil || c.IsCA || c.KeyUsage&(x509.KeyUsageDigitalSignature|x509.KeyUsageContentCommitment) == 0 ||
		at.Before(c.NotBefore) || at.After(c.NotAfter) || c.SerialNumber.Sign() <= 0 || len(c.RawIssuer) == 0 {
		return nil, ErrCertificate
	}
	key, ok := c.PublicKey.(*rsa.PublicKey)
	if !ok || key.N.BitLen() < 2048 {
		return nil, ErrCertificate
	}
	return key, nil
}

var canonicalText = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\r", "&#xD;")

// exclusiveDocument canonicalizes only UnsignedXML's fixed vocabulary. All
// attributes are unqualified codes emitted in lexical order. The two prefixes
// are defined once on the root. Emit each at its first visible use per subtree.
func exclusiveDocument(input []byte) (string, string, error) {
	doc, ok := bytes.CutPrefix(input, []byte(xml.Header))
	if !ok {
		return "", "", ErrSignature
	}
	dec := xml.NewDecoder(bytes.NewReader(doc))
	var out strings.Builder
	var ram, rsm string
	depth, ramDepth := 0, 0
	for {
		tok, err := dec.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", "", ErrSignature
		}
		switch el := tok.(type) {
		case xml.StartElement:
			depth++
			name := el.Name.Space + ":" + el.Name.Local
			out.WriteString("<" + name)
			if depth == 1 {
				if len(el.Attr) != 2 || el.Attr[0].Name != (xml.Name{Space: "xmlns", Local: "rsm"}) || el.Attr[1].Name != (xml.Name{Space: "xmlns", Local: "ram"}) {
					return "", "", ErrSignature
				}
				rsm = ` xmlns:rsm="` + el.Attr[0].Value + `"`
				ram = ` xmlns:ram="` + el.Attr[1].Value + `"`
				out.WriteString(rsm)
				el.Attr = nil
			}
			if el.Name.Space == "ram" && ramDepth == 0 {
				ramDepth = depth
				out.WriteString(ram)
			}
			if el.Name.Space != "ram" && el.Name.Space != "rsm" {
				return "", "", ErrSignature
			}
			last := ""
			for _, attr := range el.Attr {
				if attr.Name.Space != "" || attr.Name.Local <= last || strings.ContainsAny(attr.Value, "&<\"\t\r\n") {
					return "", "", ErrSignature
				}
				last = attr.Name.Local
				out.WriteString(" " + last + `="` + attr.Value + `"`)
			}
			out.WriteByte('>')
		case xml.EndElement:
			if depth == ramDepth {
				ramDepth = 0
			}
			depth--
			out.WriteString("</" + el.Name.Space + ":" + el.Name.Local + ">")
		case xml.CharData:
			out.WriteString(canonicalText.Replace(string(el)))
		default:
			return "", "", ErrSignature
		}
	}
	if depth != 0 || ram == "" || rsm == "" {
		return "", "", ErrSignature
	}
	return out.String(), ram + rsm, nil
}

func digest64(b []byte) string {
	hash := sha512.Sum512(b)
	return base64.StdEncoding.EncodeToString(hash[:])
}

// The two apex nodes explicitly declare every in-scope namespace in prefix
// order. This emits their inclusive Canonical XML 1.0 bytes directly.
func signedParts(input []byte, c *x509.Certificate, at time.Time) (string, string, error) {
	doc, ns, err := exclusiveDocument(input)
	if err != nil {
		return "", "", err
	}
	ns = ` xmlns:ds="` + dsNS + `"` + ns
	var issuer pkix.RDNSequence
	if rest, err := asn1.Unmarshal(c.RawIssuer, &issuer); err != nil || len(rest) != 0 || len(issuer) == 0 {
		return "", "", ErrCertificate
	}
	props := `<xades:SignedProperties` + ns + ` xmlns:xades="` + xadesNS + `" Id="signedprops">` +
		`<xades:SignedSignatureProperties><xades:SigningTime>` + at.In(time.FixedZone("ICT", 7*3600)).Format(time.RFC3339Nano) + `</xades:SigningTime>` +
		`<xades:SigningCertificate><xades:Cert><xades:CertDigest>` + digestMethod + `<ds:DigestValue>` + digest64(c.Raw) + `</ds:DigestValue></xades:CertDigest>` +
		`<xades:IssuerSerial><ds:X509IssuerName>` + canonicalText.Replace(issuer.String()) + `</ds:X509IssuerName>` +
		`<ds:X509SerialNumber>` + c.SerialNumber.String() + `</ds:X509SerialNumber></xades:IssuerSerial>` +
		`</xades:Cert></xades:SigningCertificate></xades:SignedSignatureProperties></xades:SignedProperties>`
	info := `<ds:SignedInfo` + ns + `><ds:CanonicalizationMethod Algorithm="http://www.w3.org/TR/2001/REC-xml-c14n-20010315"></ds:CanonicalizationMethod>` +
		`<ds:SignatureMethod Algorithm="http://www.w3.org/2001/04/xmldsig-more#rsa-sha512"></ds:SignatureMethod>` +
		`<ds:Reference URI=""><ds:Transforms><ds:Transform Algorithm="` + dsNS + `enveloped-signature"></ds:Transform>` +
		`<ds:Transform Algorithm="http://www.w3.org/2001/10/xml-exc-c14n#"></ds:Transform></ds:Transforms>` +
		digestMethod + `<ds:DigestValue>` + digest64([]byte(doc)) + `</ds:DigestValue></ds:Reference>` +
		`<ds:Reference Type="http://uri.etsi.org/01903#SignedProperties" URI="#signedprops">` +
		digestMethod + `<ds:DigestValue>` + digest64([]byte(props)) + `</ds:DigestValue></ds:Reference></ds:SignedInfo>`
	return info, props, nil
}

func embed(input []byte, info, props string, c *x509.Certificate, sig []byte) []byte {
	end := bytes.LastIndex(input, []byte("</rsm:"))
	return []byte(string(input[:end]) + `<ds:Signature xmlns:ds="` + dsNS + `" Id="signature">` + info +
		`<ds:SignatureValue>` + base64.StdEncoding.EncodeToString(sig) + `</ds:SignatureValue>` +
		`<ds:KeyInfo><ds:X509Data><ds:X509Certificate>` + base64.StdEncoding.EncodeToString(c.Raw) + `</ds:X509Certificate></ds:X509Data></ds:KeyInfo>` +
		`<ds:Object><xades:QualifyingProperties xmlns:xades="` + xadesNS + `" Target="#signature">` + props +
		`</xades:QualifyingProperties></ds:Object></ds:Signature>` + string(input[end:]))
}

func signXML(input []byte, t Token, c *x509.Certificate, at time.Time) ([]byte, []byte, error) {
	return signWhenReady(input, t, c, func() (time.Time, error) { return at, nil }, nil)
}

func signWhenReady(input []byte, t Token, c *x509.Certificate, ready func() (time.Time, error), authorize func() error) ([]byte, []byte, error) {
	var info, props string
	var at time.Time
	var err error
	prepare := func() ([]byte, error) {
		at, err = ready()
		if err != nil {
			return nil, err
		}
		if _, err = checkCertificate(c, at); err != nil {
			return nil, err
		}
		info, props, err = signedParts(input, c, at)
		if err != nil {
			return nil, err
		}
		digest := sha512.Sum512([]byte(info))
		if authorize != nil {
			if err := authorize(); err != nil {
				return nil, err
			}
		}
		return digest[:], nil
	}
	var sig []byte
	if hw, ok := t.(*PKCS11Token); ok {
		sig, err = hw.signPrepared(prepare)
	} else {
		digest, e := prepare()
		if e != nil {
			return nil, nil, e
		}
		sig, err = t.SignSHA512(digest)
	}
	if err != nil {
		return nil, nil, err
	}
	signed := embed(input, info, props, c, sig)
	if err := verifyXML(input, signed, c, at); err != nil {
		return nil, nil, err
	}
	return signed, sig, nil
}

// Rebuild both references and the exact envelope from the approved source and
// pinned certificate. No untrusted KeyInfo, XPath, ID resolution or dereference.
func verifyXML(input, signed []byte, c *x509.Certificate, at time.Time) error {
	key, err := checkCertificate(c, at)
	if err != nil {
		return err
	}
	var doc struct {
		Value []byte `xml:"http://www.w3.org/2000/09/xmldsig# Signature>SignatureValue"`
	}
	if xml.Unmarshal(signed, &doc) != nil {
		return ErrSignature
	}
	sig, err := base64.StdEncoding.DecodeString(string(doc.Value))
	if err != nil || len(sig) != key.Size() {
		return ErrSignature
	}
	info, props, err := signedParts(input, c, at)
	if err != nil || !bytes.Equal(signed, embed(input, info, props, c, sig)) {
		return ErrSignature
	}
	digest := sha512.Sum512([]byte(info))
	if rsa.VerifyPKCS1v15(key, crypto.SHA512, digest[:], sig) != nil {
		return ErrSignature
	}
	return nil
}
