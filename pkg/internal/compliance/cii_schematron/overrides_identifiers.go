package cii_schematron

import (
	"context"
	"maps"
	"regexp"
	"strings"

	"github.com/antchfx/xmlquery"

	"github.com/gotenberg/litho/pkg/internal/schematron"
)

// PeppolRuleOverrides returns the Go evaluators of the PEPPOL BIS Billing rule
// set: those of [BuiltinRuleOverrides], and one for each rule that calls an
// XSLT function the rule set declares, which XPath cannot. Most of these
// functions check the digits of a national identifier.
//
// PEPPOL-EN16931-R040 and PEPPOL-EN16931-R120 replace the ones of
// [BuiltinRuleOverrides]: PEPPOL allows 0.02 in every currency, where
// XRechnung allows 0.5 in forints.
//
// The returned map is fresh on each call.
func PeppolRuleOverrides() map[string]schematron.RuleOverride {
	out := BuiltinRuleOverrides()
	maps.Copy(out, map[string]schematron.RuleOverride{
		"PEPPOL-EN16931-R040": r040AllowanceAmount(peppolSlack),
		"PEPPOL-EN16931-R120": r120LineNetAmount(peppolSlack),
		"PEPPOL-COMMON-R040":  identifierRule(validGLN13),
		"PEPPOL-COMMON-R043":  identifierRule(validBelgianEnterprise),
		"PEPPOL-COMMON-R044":  identifierRule(validCodiceIPA),
		"PEPPOL-COMMON-R045":  identifierRule(validCodiceFiscale),
		"PEPPOL-COMMON-R046":  identifierRule(validCodiceFiscale),
		"PEPPOL-COMMON-R047":  identifierRule(validPartitaIVA),
		"PEPPOL-COMMON-R049":  identifierRule(validSwedishOrganization),
		"PEPPOL-COMMON-R050":  identifierRule(validABN),
		"PEPPOL-COMMON-R058":  identifierRule(validLuxembourgVAT),
		"PEPPOL-COMMON-R059":  identifierRule(validLuxembourgRegister),
		"PEPPOL-COMMON-R062":  belgianVAT,
		"NO-R-001":            norwegianVAT,
		"SE-R-013":            swedishLegalOrganization,
	})
	return out
}

// identifierRule returns the evaluator of a rule whose context is the element
// that holds an identifier, and whose test is valid on its text.
func identifierRule(valid func(id string) bool) schematron.RuleOverride {
	return func(_ context.Context, node *xmlquery.Node) (bool, error) {
		return valid(normalizeSpace(node.InnerText())), nil
	}
}

// normalizeSpace is fn:normalize-space (XQuery 1.0 and XPath 2.0 Functions and
// Operators, 7.4.5), which knows the four white space characters of XML alone.
func normalizeSpace(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r'
	}), " ")
}

var (
	thirteenDigits    = regexp.MustCompile(`^[0-9]{13}$`)
	belgianEnterprise = regexp.MustCompile(`^[01][0-9]{9}$`)
	codiceIPA         = regexp.MustCompile(`^[A-Za-z0-9]{6}$`)
	codiceFiscale11   = regexp.MustCompile(`^[+-]?[0-9]+$`)
	codiceFiscale16   = regexp.MustCompile(`^[A-Za-z]{6}[0-9]{2}[A-Za-z][0-9]{2}.{3}[0-9][A-Za-z]$`)
	partitaIVA        = regexp.MustCompile(`^[0-9]{11}$`)
	tenDigits         = regexp.MustCompile(`^[0-9]{10}`)
	digitsOnly        = regexp.MustCompile(`^[0-9]+$`)
	luxembourgVAT     = regexp.MustCompile(`^LU[0-9]{8}$`)
	elevenDigits      = regexp.MustCompile(`^[0-9]{11}$`)
	norwegianVATForm  = regexp.MustCompile(`^NO[0-9]{9}MVA$`)
)

// digitsValue reads digits, which the caller has matched and which are at most
// eight, as a number.
func digitsValue(digits string) int {
	n := 0
	for i := range len(digits) {
		n = n*10 + int(digits[i]-'0')
	}
	return n
}

// weightedSum adds the products of the digits and the weights, pair by pair.
func weightedSum(digits string, weights ...int) int {
	sum := 0
	for i, w := range weights {
		sum += int(digits[i]-'0') * w
	}
	return sum
}

// validGLN13 checks a Global Location Number of 13 digits, the last of which is
// the GS1 check digit (u:gln).
func validGLN13(id string) bool {
	if !thirteenDigits.MatchString(id) {
		return false
	}
	sum := weightedSum(id, 1, 3, 1, 3, 1, 3, 1, 3, 1, 3, 1, 3)
	return (10-sum%10)%10 == int(id[12]-'0')
}

// validBelgianEnterprise checks a Belgian enterprise number: eight digits and
// what their remainder by 97 lacks to 97 (u:mod97-0208).
func validBelgianEnterprise(id string) bool {
	return belgianEnterprise.MatchString(id) && 97-digitsValue(id[:8])%97 == digitsValue(id[8:])
}

// validCodiceIPA checks an Italian office code (u:checkCodiceIPA).
func validCodiceIPA(id string) bool { return codiceIPA.MatchString(id) }

// validCodiceFiscale checks the form of an Italian tax code, 16 characters for
// a person and 11 digits for a company (u:checkCF). The rule checks no check
// character.
func validCodiceFiscale(id string) bool {
	return codiceFiscale16.MatchString(id) || len(id) == 11 && codiceFiscale11.MatchString(id)
}

// validPartitaIVA checks an Italian VAT number after its IT prefix: 11 digits
// whose Luhn sum is a multiple of ten (u:checkPIVAseIT). The rule leaves a
// number with another prefix alone.
func validPartitaIVA(id string) bool {
	number, italian := strings.CutPrefix(id, "IT")
	if !italian {
		number, italian = strings.CutPrefix(id, "it")
	}
	if !italian {
		return true
	}
	if !partitaIVA.MatchString(number) {
		return false
	}
	return luhnSum(number)%10 == 0
}

// luhnSum adds the digits, every second one from the second on doubled and
// reduced to the sum of its own digits.
func luhnSum(digits string) int {
	sum := 0
	for i := range len(digits) {
		d := int(digits[i] - '0')
		if i%2 == 1 {
			d = d*2/10 + d*2%10
		}
		sum += d
	}
	return sum
}

// validSwedishOrganization checks a Swedish organization number, ten digits.
func validSwedishOrganization(id string) bool {
	return len(id) == 10 && validSwedishCheckDigit(id)
}

// validSwedishCheckDigit checks the tenth digit of number against the nine
// before it with the Luhn algorithm (u:checkSEOrgnr). Like the published
// function, it reads no digit past the tenth.
func validSwedishCheckDigit(number string) bool {
	if !digitsOnly.MatchString(number) || !tenDigits.MatchString(number) {
		return false
	}
	sum := weightedSum(number, 0, 1, 0, 1, 0, 1, 0, 1)
	for _, i := range []int{0, 2, 4, 6, 8} {
		d := int(number[i]-'0') * 2
		sum += d/10 + d%10
	}
	return (10-sum%10)%10 == int(number[9]-'0')
}

// validABN checks an Australian Business Number: with one taken from the first
// digit, the weighted sum is a multiple of 89 (u:abn). The published function
// computes on character codes and does not ask for digits; a character that is
// none cannot belong to a number, so it fails here.
func validABN(id string) bool {
	if !elevenDigits.MatchString(id) {
		return false
	}
	return (weightedSum(id, 10, 1, 3, 5, 7, 9, 11, 13, 15, 17, 19)-10)%89 == 0
}

// validLuxembourgVAT checks a Luxembourg VAT number: six digits and their
// remainder by 89 (u:mod89-LU_VAT).
func validLuxembourgVAT(id string) bool {
	id = strings.ToUpper(id)
	return luxembourgVAT.MatchString(id) && digitsValue(id[2:8])%89 == digitsValue(id[8:])
}

// validLuxembourgRegister checks a number of the Luxembourg Register of Legal
// Persons (u:check-lux-0240): 11 digits, a legal form from 20 to 99 in the
// fifth and sixth, and a check digit by 11. Legal form 24 has a second
// admissible check digit.
func validLuxembourgRegister(id string) bool {
	if !elevenDigits.MatchString(id) {
		return false
	}
	form := digitsValue(id[4:6])
	if form < 20 {
		return false
	}
	remainder := weightedSum(id, 5, 4, 3, 2, 7, 6, 5, 4, 3, 2) % 11
	first, second := 11-remainder, 12-remainder
	switch remainder {
	case 0:
		first, second = 0, 1
	case 1:
		second = 0
	}
	check := int(id[10] - '0')
	return check == first || form == 24 && check == second
}

// belgianVAT implements PEPPOL-COMMON-R062: a Belgian VAT number is BE and an
// enterprise number. Context: ram:SpecifiedTaxRegistration.
func belgianVAT(_ context.Context, node *xmlquery.Node) (bool, error) {
	number, belgian := strings.CutPrefix(strings.ToUpper(normalizeSpace(childText(node, "ID"))), "BE")
	return belgian && validBelgianEnterprise(number), nil
}

// swedishLegalOrganization implements SE-R-013: the last digit of a Swedish
// organization number is its check digit. Context:
// ram:SpecifiedLegalOrganization.
func swedishLegalOrganization(_ context.Context, node *xmlquery.Node) (bool, error) {
	return validSwedishCheckDigit(normalizeSpace(childText(node, "ID"))), nil
}

// norwegianVAT implements NO-R-001: a VAT number that starts with NO goes on
// with a valid organization number and MVA. The rule leaves a seller with
// another VAT number, or none, alone. Context: ram:SellerTradeParty.
func norwegianVAT(_ context.Context, node *xmlquery.Node) (bool, error) {
	for c := node.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != xmlquery.ElementNode || c.Data != "SpecifiedTaxRegistration" {
			continue
		}
		id := findChild(c, "ID")
		if id == nil || attrValue(id, "schemeID") != "VA" {
			continue
		}
		number := id.InnerText()
		if strings.HasPrefix(number, "NO") && !validNorwegianVAT(number) {
			return false, nil
		}
	}
	return true, nil
}

// validNorwegianVAT checks NO, nine digits the last of which is a check digit
// by 11, and MVA (u:mod11).
func validNorwegianVAT(number string) bool {
	if !norwegianVATForm.MatchString(number) {
		return false
	}
	digits := number[2:11]
	sum := weightedSum(digits, 3, 2, 7, 6, 5, 4, 3, 2)
	return digits != "000000000" && (11-sum%11)%11 == int(digits[8]-'0')
}
