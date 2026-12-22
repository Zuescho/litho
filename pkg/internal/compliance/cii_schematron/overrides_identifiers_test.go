package cii_schematron

import (
	"math/big"
	"strings"
	"testing"

	"github.com/antchfx/xmlquery"
)

// TestIdentifierChecks pins each check on a number in use, taken from what its
// owner or its register publishes, and on the same number with a digit wrong.
func TestIdentifierChecks(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name  string
		valid func(string) bool
		right []string
		wrong []string
	}{
		{"GLN", validGLN13, []string{"4006381333931", "7300010000001"}, []string{"4006381333932", "400638133393", "40063813339310", "400638133393X", ""}},
		{"Belgian enterprise, a remainder of zero included", validBelgianEnterprise, []string{"0428759497", "0202239951"}, []string{"0428759400", "0202239952", "2202239951", "428759497"}},
		{"Codice IPA", validCodiceIPA, []string{"UFY9MH"}, []string{"UFY9M", "UFY9MHX", "UFY-MH"}},
		{"Codice fiscale", validCodiceFiscale, []string{"RSSMRA85T10A562S", "00743110157"}, []string{"RSSMRA85T10A5625", "0074311015", "0074311015X", "RSSMRA85T10A562"}},
		{"Partita IVA", validPartitaIVA, []string{"IT00743110157", "it00743110157", "FR1"}, []string{"IT00743110158", "IT0074311015", "IT0074311015X"}},
		{"Swedish organization", validSwedishOrganization, []string{"5560160680", "5560125790"}, []string{"5560160681", "556016068", "55601606800", "556016-0680"}},
		{"ABN", validABN, []string{"51824753556", "83914571673"}, []string{"51824753557", "5182475355", "518247535560", "5182475355X"}},
		{"Luxembourg VAT", validLuxembourgVAT, []string{"LU26375245", "lu26375245"}, []string{"LU26375246", "LU2637524", "26375245"}},
		{"Luxembourg register", validLuxembourgRegister, []string{"20102400004", "20102400005", "19992200017"}, []string{"20102400009", "19992200018", "20101900009", "2010240000"}},
		{"Norwegian VAT", validNorwegianVAT, []string{"NO923609016MVA"}, []string{"NO923609017MVA", "NO923609016", "NO000000000MVA"}},
	} {
		for _, id := range tt.right {
			if !tt.valid(id) {
				t.Errorf("%s: %q is refused", tt.name, id)
			}
		}
		for _, id := range tt.wrong {
			if tt.valid(id) {
				t.Errorf("%s: %q is accepted", tt.name, id)
			}
		}
	}
}

// TestSlackRules pins the tolerance of the two rules that call u:slack: a
// difference of exactly the slack passes and the next digit fails, XRechnung
// grants more to an invoice in forints, and an amount left out takes the value
// the rule gives it.
func TestSlackRules(t *testing.T) {
	t.Parallel()

	line := func(total, quantity, price, more string) string {
		return `<IncludedSupplyChainTradeLineItem><SpecifiedLineTradeAgreement><NetPriceProductTradePrice><ChargeAmount>` + price +
			`</ChargeAmount></NetPriceProductTradePrice></SpecifiedLineTradeAgreement><SpecifiedLineTradeDelivery>` + quantity +
			`</SpecifiedLineTradeDelivery><SpecifiedLineTradeSettlement>` + more + `<SpecifiedTradeSettlementLineMonetarySummation><LineTotalAmount>` + total +
			`</LineTotalAmount></SpecifiedTradeSettlementLineMonetarySummation></SpecifiedLineTradeSettlement></IncludedSupplyChainTradeLineItem>`
	}
	charge := func(indicator, amount string) string {
		return `<SpecifiedTradeAllowanceCharge><ChargeIndicator><Indicator>` + indicator + `</Indicator></ChargeIndicator><ActualAmount>` + amount + `</ActualAmount></SpecifiedTradeAllowanceCharge>`
	}
	allowance := func(actual, basis, percent string) string {
		return `<SpecifiedTradeAllowanceCharge><CalculationPercent>` + percent + `</CalculationPercent><BasisAmount>` + basis + `</BasisAmount>` + actual + `</SpecifiedTradeAllowanceCharge>`
	}
	const three = `<BilledQuantity>3</BilledQuantity>`
	for _, tt := range []struct {
		name, currency, xml string
		slack               slackFor
		want                bool
	}{
		{"off by the slack", "EUR", line("30.02", three, "10", ""), peppolSlack, true},
		{"off by more", "EUR", line("30.021", three, "10", ""), peppolSlack, false},
		{"off by the slack below", "EUR", line("29.98", three, "10", ""), xrechnungSlack, true},
		{"a price without decimals widens nothing", "EUR", line("30.90", three, "10", ""), xrechnungSlack, false},
		{"forints in XRechnung", "HUF", line("30.50", three, "10", ""), xrechnungSlack, true},
		{"forints in PEPPOL", "HUF", line("30.50", three, "10", ""), peppolSlack, false},
		{"no quantity counts as one", "EUR", line("10", "", "10", ""), peppolSlack, true},
		{"charges and allowances", "EUR", line("33.50", three, "10", charge("true", "5.00")+charge("false", "1.50")), peppolSlack, true},
		{"not a decimal is for the XSD check", "EUR", line("1e3", three, "10", ""), peppolSlack, true},
		{"allowance of a third", "EUR", allowance("<ActualAmount>33.32</ActualAmount>", "100", "33.34"), peppolSlack, true},
		{"allowance off by more", "EUR", allowance("<ActualAmount>33.31</ActualAmount>", "100", "33.34"), peppolSlack, false},
		{"no allowance amount counts as zero", "EUR", allowance("", "100", "5"), peppolSlack, false},
	} {
		doc, err := xmlquery.Parse(strings.NewReader(`<CrossIndustryInvoice><SupplyChainTradeTransaction>` + tt.xml + `<ApplicableHeaderTradeSettlement><InvoiceCurrencyCode>` + tt.currency +
			`</InvoiceCurrencyCode></ApplicableHeaderTradeSettlement></SupplyChainTradeTransaction></CrossIndustryInvoice>`))
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		node := findFirstByPath(doc, "CrossIndustryInvoice", "SupplyChainTradeTransaction").FirstChild
		rule := r120LineNetAmount(tt.slack)
		if node.Data == "SpecifiedTradeAllowanceCharge" {
			rule = r040AllowanceAmount(tt.slack)
		}
		got, err := rule(t.Context(), node)
		if err != nil || got != tt.want {
			t.Errorf("%s: %v, %v, want %v", tt.name, got, err, tt.want)
		}
	}
	for in, want := range map[string]string{"1.005": "1.01", "-1.005": "-1.00", "2": "2.00"} {
		v, _ := new(big.Rat).SetString(in)
		if got := roundCents(v).FloatString(2); got != want {
			t.Errorf("roundCents(%s) = %s, want %s", in, got, want)
		}
	}
}
