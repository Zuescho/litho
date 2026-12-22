package pdf

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

const peppolGuideline = "urn:cen.eu:en16931:2017#compliant#urn:fdc:peppol.eu:2017:poacc:billing:3.0"

// peppolInvoiceXML returns the invoice of [compliantInvoiceXML] made into a
// PEPPOL BIS Billing one, with each old, new pair of edits applied to it.
func peppolInvoiceXML(t *testing.T, edits ...string) []byte {
	t.Helper()
	party := func(id string) string {
		return `</ram:PostalTradeAddress><ram:URIUniversalCommunication><ram:URIID schemeID="0088">` + id + `</ram:URIID></ram:URIUniversalCommunication>`
	}
	xml := string(compliantInvoiceXML(t))
	for _, e := range [][2]string{
		{"<ram:GuidelineSpecified", "<ram:BusinessProcessSpecifiedDocumentContextParameter><ram:ID>urn:fdc:peppol.eu:2017:poacc:billing:01:1.0</ram:ID></ram:BusinessProcessSpecifiedDocumentContextParameter><ram:GuidelineSpecified"},
		{"<ram:ID>urn:cen.eu:en16931:2017<", "<ram:ID>" + peppolGuideline + "<"},
		{"<ram:SellerTradeParty>", "<ram:BuyerReference>PO-1</ram:BuyerReference><ram:SellerTradeParty>"},
		{"</ram:PostalTradeAddress>\n        <ram:SpecifiedTax", party("7300010000001") + "<ram:SpecifiedTax"},
		{"</ram:PostalTradeAddress>\n      </ram:BuyerTradeParty>", party("4006381333931") + "</ram:BuyerTradeParty>"},
		{"<ram:ApplicableHeaderTradeDelivery/>", `<ram:ApplicableHeaderTradeDelivery><ram:ActualDeliverySupplyChainEvent><ram:OccurrenceDateTime><udt:DateTimeString format="102">20261103</udt:DateTimeString></ram:OccurrenceDateTime></ram:ActualDeliverySupplyChainEvent></ram:ApplicableHeaderTradeDelivery>`},
	} {
		if strings.Count(xml, e[0]) != 1 {
			t.Fatalf("the fixture holds %q %d times, want once", e[0], strings.Count(xml, e[0]))
		}
		xml = strings.Replace(xml, e[0], e[1], 1)
	}
	for i := 0; i < len(edits); i += 2 {
		if !strings.Contains(xml, edits[i]) {
			t.Fatalf("the invoice does not hold %q", edits[i])
		}
		xml = strings.ReplaceAll(xml, edits[i], edits[i+1])
	}
	return []byte(xml)
}

// TestValidateFacturX_PeppolInvoice pins that an invoice whose specification
// identifier claims PEPPOL BIS Billing answers to the PEPPOL rules, that every
// one of them is evaluated, and that a remediation accepts it at EN 16931 and
// reports the ones it breaks.
func TestValidateFacturX_PeppolInvoice(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		edits []string
		// fires lists the texts of the fatal rules expected, none when the
		// invoice is right.
		fires []string
	}{
		{name: "right"},
		{name: "right with other prefixes", edits: []string{"rsm:", "a:", "ram:", "b:", "udt:", "c:", ":rsm=", ":a=", ":ram=", ":b=", ":udt=", ":c="}},
		{name: "wrong check digit in a GLN", edits: []string{"7300010000001", "7300010000002"}, fires: []string{"[PEPPOL-COMMON-R040]"}},
		{name: "unknown business process", edits: []string{"billing:01:1.0", "billing:09:1.0"}, fires: []string{"[PEPPOL-EN16931-R007]"}},
		{name: "unknown address scheme", edits: []string{`schemeID="0088"`, `schemeID="0001"`}, fires: []string{"[PEPPOL-EN16931-CL008]"}},
		{name: "unknown currency", edits: []string{`currencyID="EUR"`, `currencyID="EUX"`}, fires: []string{"[PEPPOL-EN16931-CL007]"}},
		{name: "line amount off by a cent more than allowed", edits: []string{
			"385.00", "385.003", "<ram:LineTotalAmount>3850.00", "<ram:LineTotalAmount>3850.00",
		}, fires: []string{"[PEPPOL-EN16931-R120]"}},
		{name: "version of the specification that does not exist", edits: []string{"billing:3.0", "billing:9.0"}, fires: []string{"[PEPPOL-EN16931-R004]"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			report, out := remediateFacturXBytes(t, writerTestPDF(), &models.FacturXConfig{InvoiceXML: peppolInvoiceXML(t, tc.edits...), Level: models.FacturXEN16931})

			ctx := context.Background()
			r, err := Open(ctx, bytes.NewReader(out), int64(len(out)))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer r.Close()
			got, err := r.ValidateFacturXReport(ctx)
			if err != nil {
				t.Fatalf("ValidateFacturXReport: %v", err)
			}
			if len(got.Advisories) > 0 {
				t.Errorf("rules not evaluated: %v", got.Advisories)
			}
			var fatals []string
			for _, v := range got.Fatals() {
				fatals = append(fatals, v.Error())
			}
			if len(tc.fires) == 0 && len(fatals) > 0 {
				t.Errorf("a right invoice fails: %q", fatals)
			}
			for _, id := range tc.fires {
				if !slices.ContainsFunc(fatals, func(s string) bool { return strings.Contains(s, id) }) {
					t.Errorf("%s is not among the failures %q", id, fatals)
				}
			}
			if len(report.Residual) != len(fatals) {
				t.Errorf("the remediation reports %d failures, the validation %d", len(report.Residual), len(fatals))
			}
		})
	}
}

// TestValidateFacturX_PeppolRulesOnlyWhereClaimed pins that an invoice that
// gives the PEPPOL business process without claiming PEPPOL BIS Billing, as
// XRechnung ones do, answers to no PEPPOL rule set, and that a PEPPOL invoice
// is refused at a level other than EN 16931.
func TestValidateFacturX_PeppolRulesOnlyWhereClaimed(t *testing.T) {
	t.Parallel()

	plain := peppolInvoiceXML(t, peppolGuideline, "urn:cen.eu:en16931:2017", "7300010000001", "7300010000002")
	_, out := remediateFacturXBytes(t, writerTestPDF(), &models.FacturXConfig{InvoiceXML: plain, Level: models.FacturXEN16931})
	for _, v := range facturXFatals(t, out) {
		t.Errorf("an EN 16931 invoice fails: %v", v)
	}

	ctx := context.Background()
	data := writerTestPDF()
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	w := NewWriter(r)
	defer w.Close()
	if _, err := w.RemediateFacturX(ctx, models.FacturXConfig{InvoiceXML: peppolInvoiceXML(t), Level: models.FacturXBasic}); !errors.Is(err, ErrFacturXLevelMismatch) {
		t.Errorf("RemediateFacturX at BASIC returned %v, want %v", err, ErrFacturXLevelMismatch)
	}
}
