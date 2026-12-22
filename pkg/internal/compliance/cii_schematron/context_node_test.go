package cii_schematron

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/schematron"
)

// TestXRechnung_CleanVehiclesRulesRun pins that the rules of the Clean
// Vehicles Directive run on an invoice that claims that specification, which
// the let isCVD reads from the document root, and on no other.
func TestXRechnung_CleanVehiclesRulesRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	schema, err := LoadXRechnung(ctx)
	if err != nil {
		t.Fatalf("LoadXRechnung: %v", err)
	}
	const plain = "xrechnung_3.0</ram:ID>"
	cvd := strings.Replace(xrechnungLetsNoBG19, plain, "xrechnung_3.0#compliant#urn:xeinkauf.de:kosit:xrechnung:cvd_0.9</ram:ID>", 1)
	for _, tt := range []struct {
		name, payload string
		want          bool
	}{
		{name: "clean vehicles invoice without a contract reference", payload: cvd, want: true},
		{name: "plain invoice", payload: xrechnungLetsNoBG19},
	} {
		violations, _, err := schematron.Validate(ctx, schema, []byte(tt.payload))
		if err != nil {
			t.Fatalf("%s: Validate: %v", tt.name, err)
		}
		ids := uniqueRuleIDs(violations)
		if got := slices.Contains(ids, "BR-DE-CVD-01"); got != tt.want {
			t.Errorf("%s: BR-DE-CVD-01 fired %v, want %v (%v)", tt.name, got, tt.want, ids)
		}
	}
}

// TestLoadPeppol_ReadsDanishIdentifiers pins that the PEPPOL rule set loads,
// that a right Danish organization number passes, and that a wrong one fires.
func TestLoadPeppol_ReadsDanishIdentifiers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	schema, err := LoadPeppol(ctx)
	if err != nil {
		t.Fatalf("LoadPeppol: %v", err)
	}
	invoice := func(legal string) []byte {
		return []byte(`<rsm:CrossIndustryInvoice xmlns:rsm="urn:un:unece:uncefact:data:standard:CrossIndustryInvoice:100" xmlns:ram="urn:un:unece:uncefact:data:standard:ReusableAggregateBusinessInformationEntity:100">
  <rsm:SupplyChainTradeTransaction><ram:ApplicableHeaderTradeAgreement><ram:SellerTradeParty>` + legal +
			`<ram:PostalTradeAddress><ram:CountryID>DK</ram:CountryID></ram:PostalTradeAddress></ram:SellerTradeParty></ram:ApplicableHeaderTradeAgreement></rsm:SupplyChainTradeTransaction>
</rsm:CrossIndustryInvoice>`)
	}
	for _, tt := range []struct {
		name, legal string
		want        []string
	}{
		{name: "right number", legal: `<ram:SpecifiedLegalOrganization><ram:ID schemeID="0184">12345678</ram:ID></ram:SpecifiedLegalOrganization>`},
		{name: "wrong number", legal: `<ram:SpecifiedLegalOrganization><ram:ID schemeID="0184">1234</ram:ID></ram:SpecifiedLegalOrganization>`, want: []string{"PEPPOL-COMMON-R042"}},
		{name: "no legal entity", want: []string{"DK-R-002"}},
	} {
		violations, _, err := schematron.Validate(ctx, schema, invoice(tt.legal), schematron.WithRuleOverrides(BuiltinRuleOverrides()))
		if err != nil {
			t.Fatalf("%s: Validate: %v", tt.name, err)
		}
		var got []string
		for _, id := range uniqueRuleIDs(violations) {
			if strings.HasPrefix(id, "DK-") || id == "PEPPOL-COMMON-R042" {
				got = append(got, id)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: fired %v, want %v", tt.name, got, tt.want)
		}
	}
}
