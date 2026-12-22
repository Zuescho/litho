package cii_schematron

import (
	"context"
	"math/big"
	"regexp"
	"strings"

	"github.com/antchfx/xmlquery"

	"github.com/gotenberg/litho/pkg/internal/schematron"
)

// The rules of this file compare a declared amount with a computed one through
// the XSLT function u:slack(expected, value, slack), which holds when the two
// differ by slack at most. They compute with exact decimals, as xs:decimal
// does: in binary floating point an amount that is off by exactly the slack
// falls on either side of it.

// slackFor returns the tolerance a rule set grants to the invoice node
// belongs to.
type slackFor func(node *xmlquery.Node) *big.Rat

// peppolSlack is the tolerance of PEPPOL BIS Billing: 0.02 in every currency.
func peppolSlack(*xmlquery.Node) *big.Rat { return big.NewRat(2, 100) }

// xrechnungSlack is the tolerance of XRechnung, its variable slackValue: 0.5
// for an invoice in forints and 0.02 for any other.
func xrechnungSlack(node *xmlquery.Node) *big.Rat {
	settlement := findFirstByPath(topAncestor(node), "CrossIndustryInvoice", "SupplyChainTradeTransaction", "ApplicableHeaderTradeSettlement")
	if childText(settlement, "InvoiceCurrencyCode") == "HUF" {
		return big.NewRat(1, 2)
	}
	return peppolSlack(node)
}

// withinSlack is u:slack.
func withinSlack(expected, value, slack *big.Rat) bool {
	diff := new(big.Rat).Sub(expected, value)
	return diff.Abs(diff).Cmp(slack) <= 0
}

// maxDecimalLength caps the text of an amount that is read as an exact
// decimal, whose products cost more than its length. Anti-DoS guard, not
// spec-mandated: XML Schema asks for 18 digits (Part 2, 3.2.3), and a longer
// text than this is no amount of an invoice.
const maxDecimalLength = 100

// xsDecimal is the lexical form of xs:decimal (XML Schema Part 2, 3.2.3.1).
var xsDecimal = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)$`)

// decimalChild reads the first child of n with the given local name as an
// exact decimal. present is false when there is no such child; valid is false
// when its text is not a decimal, which the XSD check reports.
func decimalChild(n *xmlquery.Node, name string) (value *big.Rat, present, valid bool) {
	c := findChild(n, name)
	if c == nil {
		return nil, false, true
	}
	s := normalizeSpace(c.InnerText())
	if len(s) > maxDecimalLength || !xsDecimal.MatchString(s) {
		return nil, true, false
	}
	value, valid = new(big.Rat).SetString(s)
	return value, true, valid
}

// decimalChildOr is [decimalChild] with a value for an absent child.
func decimalChildOr(n *xmlquery.Node, name string, absent int64) (value *big.Rat, valid bool) {
	value, present, valid := decimalChild(n, name)
	if !present {
		return new(big.Rat).SetInt64(absent), true
	}
	return value, valid
}

// roundCents rounds v to two decimals, halves toward positive infinity
// (fn:round).
func roundCents(v *big.Rat) *big.Rat {
	scaled := new(big.Rat).Mul(v, big.NewRat(100, 1))
	scaled.Add(scaled, big.NewRat(1, 2))
	// The denominator is positive, so the Euclidean quotient is the floor.
	cents := new(big.Int).Div(scaled.Num(), scaled.Denom())
	return new(big.Rat).SetFrac(cents, big.NewInt(100))
}

// r040AllowanceAmount implements PEPPOL-EN16931-R040: where an allowance or a
// charge has a base amount and a percentage, its amount is their product.
//
//	not(ram:CalculationPercent and ram:BasisAmount) or
//	u:slack(ram:ActualAmount, ram:BasisAmount * ram:CalculationPercent div 100, slack)
//
// An absent amount counts as zero. Context: ram:SpecifiedTradeAllowanceCharge.
func r040AllowanceAmount(slack slackFor) schematron.RuleOverride {
	return func(_ context.Context, node *xmlquery.Node) (bool, error) {
		percent, hasPercent, ok1 := decimalChild(node, "CalculationPercent")
		basis, hasBasis, ok2 := decimalChild(node, "BasisAmount")
		actual, ok3 := decimalChildOr(node, "ActualAmount", 0)
		if !hasPercent || !hasBasis || !ok1 || !ok2 || !ok3 {
			return true, nil
		}
		product := new(big.Rat).Mul(basis, percent)
		return withinSlack(actual, product.Mul(product, big.NewRat(1, 100)), slack(node)), nil
	}
}

// r120LineNetAmount implements PEPPOL-EN16931-R120: the net amount of an
// invoice line is its quantity multiplied by the net price of one item, plus
// its charges, minus its allowances.
//
//	u:slack($lineExtensionAmount,
//	        ($quantity * ($priceAmount div $baseQuantity)) + $chargesTotal - $allowancesTotal,
//	        slack)
//
// An absent quantity, and an absent or zero base quantity, count as one; any
// other absent amount counts as zero. Charges and allowances are each summed,
// then rounded to two decimals. Context: ram:IncludedSupplyChainTradeLineItem.
func r120LineNetAmount(slack slackFor) schematron.RuleOverride {
	return func(_ context.Context, node *xmlquery.Node) (bool, error) {
		settlement := findChild(node, "SpecifiedLineTradeSettlement")
		price := findChild(findChild(node, "SpecifiedLineTradeAgreement"), "NetPriceProductTradePrice")
		declared, ok1 := decimalChildOr(findChild(settlement, "SpecifiedTradeSettlementLineMonetarySummation"), "LineTotalAmount", 0)
		quantity, ok2 := decimalChildOr(findChild(node, "SpecifiedLineTradeDelivery"), "BilledQuantity", 1)
		amount, ok3 := decimalChildOr(price, "ChargeAmount", 0)
		base, ok4 := decimalChildOr(price, "BasisQuantity", 1)
		charges, allowances, ok5 := lineChargeTotals(settlement)
		if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
			return true, nil
		}
		if base.Sign() != 0 {
			amount.Quo(amount, base)
		}
		computed := new(big.Rat).Mul(quantity, amount)
		computed.Add(computed, charges).Sub(computed, allowances)
		return withinSlack(declared, computed, slack(node)), nil
	}
}

// lineChargeTotals sums the charges and the allowances of an invoice line and
// rounds each sum to two decimals. valid is false when an amount is not a
// decimal.
func lineChargeTotals(settlement *xmlquery.Node) (charges, allowances *big.Rat, valid bool) {
	charges, allowances = new(big.Rat), new(big.Rat)
	if settlement == nil {
		return charges, allowances, true
	}
	for c := settlement.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != xmlquery.ElementNode || c.Data != "SpecifiedTradeAllowanceCharge" {
			continue
		}
		var total *big.Rat
		switch strings.TrimSpace(childText(findChild(c, "ChargeIndicator"), "Indicator")) {
		case "true":
			total = charges
		case "false":
			total = allowances
		default:
			continue
		}
		actual, ok := decimalChildOr(c, "ActualAmount", 0)
		if !ok {
			return nil, nil, false
		}
		total.Add(total, actual)
	}
	return roundCents(charges), roundCents(allowances), true
}
