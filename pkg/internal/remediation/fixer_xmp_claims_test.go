package remediation

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/compliance"
)

// everyRule returns each rule of every PDF/A and PDF/UA profile once.
func everyRule() []compliance.Rule {
	lists := [][]compliance.Rule{
		compliance.PDFA1aRules(), compliance.PDFA1bRules(),
		compliance.PDFA2aRules(), compliance.PDFA2bRules(), compliance.PDFA2uRules(),
		compliance.PDFA3aRules(), compliance.PDFA3bRules(), compliance.PDFA3uRules(),
		compliance.PDFA4Rules(), compliance.PDFA4eRules(), compliance.PDFA4fRules(),
		compliance.PDFUA1Rules(), compliance.PDFUA2Rules(),
	}
	seen := make(map[compliance.Rule]bool)
	var rules []compliance.Rule
	for _, list := range lists {
		for _, r := range list {
			if !seen[r] {
				seen[r] = true
				rules = append(rules, r)
			}
		}
	}
	return rules
}

// claimers returns the names of the fixers of the registry that match a
// violation of r with no context.
func claimers(r compliance.Rule) []string {
	var names []string
	for _, f := range registry {
		if f.matches(compliance.Violation{Rule: r}) {
			names = append(names, f.name)
		}
	}
	return names
}

// metadataObject reports whether object is one veraPDF states the metadata
// rules on: the XMP packets, their properties and extension schemas, the
// PDF/A and PDF/UA identification, the metadata stream and the document
// information it repeats.
func metadataObject(object string) bool {
	switch object {
	case "MainXMPPackage", "XMPPackage", "XMPProperty", "PDFAIdentification", "PDFUAIdentification", "PDMetadata", "CosInfo":
		return true
	}
	return strings.HasPrefix(object, "ExtensionSchema")
}

// TestMatchXMPClaimsTheMetadataRulesAlone pins what xmp-metadata claims: every
// rule a metadata object states, and the rules that require the catalog's
// metadata stream, which veraPDF states on the document. It claims no other
// rule: the tests a clause shares with the metadata rules are other fixers'
// to repair, and some of them fail once per content item, structure element
// or annotation.
func TestMatchXMPClaimsTheMetadataRulesAlone(t *testing.T) {
	metadataStream := []string{
		"ISO_19005_1 6.7.2 t1",
		"ISO_19005_2 6.6.2.1 t1",
		"ISO_19005_3 6.6.2.1 t1",
		"ISO_19005_4 6.7.2.1 t1",
		"ISO_14289_1 7.1 t8",
		"ISO_14289_2 8.11.1 t2",
	}
	// ISO 19005-4, 6.1.3 t5 states the trailer's document information
	// dictionary, which trailer-id repairs.
	trailerInfo := "ISO_19005_4 6.1.3 t5"
	for _, r := range everyRule() {
		want := metadataObject(r.Object) && ruleName(r) != trailerInfo || slices.Contains(metadataStream, ruleName(r))
		if got := matchXMP(compliance.Violation{Rule: r}); got != want {
			t.Errorf("matchXMP(%s, %s) = %v, want %v", ruleName(r), r.Object, got, want)
		}
	}
}

// TestRulesLeftByMatchXMPKeepTheirFixers pins, for each test the clause
// prefixes of xmp-metadata reached and it does not repair, the fixers that
// claim it, or none: a test nobody repairs stays a residual, as it did when
// xmp-metadata claimed it and repaired nothing of it.
func TestRulesLeftByMatchXMPKeepTheirFixers(t *testing.T) {
	ua1 := func(clause string, test int) string { return fmt.Sprintf("ISO_14289_1 %s t%d", clause, test) }
	want := map[string][]string{
		"ISO_19005_1 6.6.2 t1":   {"annotations"},
		"ISO_19005_1 6.6.2 t2":   {"annotations"},
		"ISO_19005_1 6.6.2 t3":   {"annotations"},
		"ISO_19005_2 6.7.2.2 t1": {"auto-tag", "mark-info"},
		"ISO_19005_3 6.7.2.2 t1": {"auto-tag", "mark-info"},
		"ISO_19005_2 6.7.3.3 t1": {"auto-tag", "struct-tree"},
		"ISO_19005_3 6.7.3.3 t1": {"auto-tag", "struct-tree"},
		"ISO_19005_2 6.7.3.4 t1": nil,
		"ISO_19005_3 6.7.3.4 t1": nil,
		"ISO_19005_2 6.7.3.4 t2": {"rolemap"},
		"ISO_19005_3 6.7.3.4 t2": {"rolemap"},
		"ISO_19005_2 6.7.3.4 t3": {"rolemap"},
		"ISO_19005_3 6.7.3.4 t3": {"rolemap"},
		ua1("7.1", 1):            nil,
		ua1("7.1", 2):            nil,
		ua1("7.1", 3):            {"auto-tag", "content-tag", "marked-content-close", "content-artifact", "parent-tree"},
		ua1("7.1", 4):            {"suspects"},
		ua1("7.1", 5):            nil,
		ua1("7.1", 6):            {"rolemap"},
		ua1("7.1", 7):            {"rolemap"},
		ua1("7.1", 10):           {"viewer-prefs"},
		ua1("7.1", 11):           {"auto-tag", "struct-tree"},
		ua1("7.1", 12):           {"struct-parent"},
		ua1("7.10", 1):           {"catalog-cleanup"},
		ua1("7.10", 2):           {"catalog-cleanup"},
		ua1("7.11", 1):           {"filespec-fuf"},
		ua1("7.15", 1):           {"xfa"},
		ua1("7.16", 1):           nil,
		ua1("7.18.1", 1):         {"annot-nesting"},
		ua1("7.18.1", 2):         {"form-tooltip", "link-contents"},
		ua1("7.18.1", 3):         {"form-tooltip"},
		ua1("7.18.2", 1):         nil,
		ua1("7.18.3", 1):         {"page-tabs"},
		ua1("7.18.4", 1):         {"annot-nesting"},
		ua1("7.18.4", 2):         nil,
		ua1("7.18.5", 1):         {"annot-nesting"},
		ua1("7.18.5", 2):         {"link-contents"},
		ua1("7.18.6.2", 1):       nil,
		ua1("7.18.6.2", 2):       nil,
		ua1("7.18.8", 1):         nil,
		"ISO_14289_2 8.11.2 t1":  {"viewer-prefs"},
	}
	byName := make(map[string]compliance.Rule)
	for _, r := range everyRule() {
		byName[ruleName(r)] = r
	}
	for name, fixers := range want {
		r, ok := byName[name]
		if !ok {
			t.Errorf("%s: no such rule", name)
			continue
		}
		// catalog-lang claims the PDF/UA-1 rules some fixer answers by
		// writing text in a language (see matchCatalogLang), which is not a
		// repair of the rule.
		got := slices.DeleteFunc(claimers(r), func(n string) bool { return n == "catalog-lang" })
		if !slices.Equal(got, fixers) {
			t.Errorf("%s is claimed by %v, want %v", name, got, fixers)
		}
	}
}
