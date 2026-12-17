package compliance

import (
	"context"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
)

func checkDisplayDocTitle(ctx context.Context, doc *document.Document, catalog ast.PdfDict, profile string) []Violation {
	rule := displayDocTitleRule(profile)

	vpObj, ok := catalog["ViewerPreferences"]
	if !ok {
		return locatedAt(withValues(fail(rule, "ViewerPreferences missing"), nil, nil), "")
	}

	vp, err := document.ResolveDict(ctx, doc, vpObj)
	if err != nil || vp == nil {
		doc.Logger.Debug("compliance.accessibility: cannot resolve /ViewerPreferences", "error", err)
		return fail(rule, "ViewerPreferences unresolvable")
	}

	ddtObj, ok := vp["DisplayDocTitle"]
	if !ok {
		return locatedAt(withValues(fail(rule, "DisplayDocTitle missing"), directDictValue(vpObj), nil), "")
	}

	ddt, err := document.ResolveBool(ctx, doc, ddtObj)
	if err != nil || !ddt {
		v := fail(rule, "DisplayDocTitle=false")
		if _, direct := ddtObj.(ast.PdfBool); direct && err == nil {
			v = locatedAt(withValues(v, directDictValue(vpObj), false), "")
		}
		return v
	}

	return nil
}

func checkSuspects(ctx context.Context, doc *document.Document, catalog ast.PdfDict, profile string) []Violation {
	rule := suspectsRule(profile)
	if rule.Specification == "" {
		return nil
	}

	miObj, ok := catalog["MarkInfo"]
	if !ok {
		return nil
	}

	mi, err := document.ResolveDict(ctx, doc, miObj)
	if err != nil || mi == nil {
		doc.Logger.Debug("compliance.accessibility: cannot resolve /MarkInfo", "error", err)
		return nil
	}

	susObj, ok := mi["Suspects"]
	if !ok {
		return nil
	}

	sus, err := document.ResolveBool(ctx, doc, susObj)
	if err != nil {
		doc.Logger.Debug("compliance.accessibility: cannot resolve /Suspects", "error", err)
		return nil
	}

	if sus {
		return fail(rule, "Suspects=true")
	}

	return nil
}

func checkTabOrder(ctx context.Context, doc *document.Document, catalog ast.PdfDict, profile string) []Violation {
	isPDFUA1 := profile == string("PDF/UA-1")
	isPDFUA2 := profile == string("PDF/UA-2")

	if !isPDFUA1 && !isPDFUA2 {
		return nil
	}

	rule := tabOrderRule(profile)

	pages := collectPages(ctx, doc, catalog)
	var results []Violation

	for pageIdx, page := range pages {
		if ctx.Err() != nil {
			return results
		}

		// Skip pages without annotations.
		annotsObj, hasAnnots := page["Annots"]
		if hasAnnots {
			annots, err := document.ResolveArray(ctx, doc, annotsObj)
			if err != nil || len(annots) == 0 {
				hasAnnots = false
			}
		}

		if !hasAnnots {
			// Both PDF/UA-1 and PDF/UA-2 only require /Tabs on pages with annotations.
			continue
		}

		at := fmt.Sprintf("page %d", pageIdx)
		tabsObj, ok := page["Tabs"]
		if !ok {
			if isPDFUA1 {
				// PDF/UA-1 §7.18.3: every page with annotations must have /Tabs = /S.
				results = append(results, Violation{Rule: rule, Context: at + ", Tabs missing", values: []any{nil}, where: at, located: true})
			} else if isPDFUA2 {
				results = append(results, Violation{Rule: rule, Context: at + ", Tabs missing", values: []any{nil}, where: at, located: true})
			}
			continue
		}

		tabsName, err := document.ResolveName(ctx, doc, tabsObj)
		if err != nil {
			doc.Logger.Debug("compliance.accessibility: cannot resolve /Tabs", "page", pageIdx, "error", err)
			continue
		}

		tabs := nameEntryValue(page, "Tabs")
		if isPDFUA1 && tabsName != "S" {
			results = append(results, Violation{Rule: rule, Context: fmt.Sprintf("%s, Tabs=%s", at, tabsName), values: []any{tabs}, where: at, located: true})
		} else if isPDFUA2 && hasAnnots && tabsName != "S" && tabsName != "A" && tabsName != "W" {
			results = append(results, Violation{Rule: rule, Context: fmt.Sprintf("%s, Tabs=%s", at, tabsName), values: []any{tabs}, where: at, located: true})
		}
	}

	return results
}

// checkXMPTitle validates that the catalog XMP metadata carries a dc:title
// (ISO 14289-1 §7.1 t9, ISO 14289-2 §8.11.1 t1).
//
// # Corpus evidence
//
//   - verapdf 7.1-t08-fail-a: has no XMP metadata and fires only the §7.1
//     metadata-presence check, so firing the dc:title rule as well
//     over-reports.
func checkXMPTitle(ctx context.Context, doc *document.Document, catalog ast.PdfDict, profile string) []Violation {
	rule := xmpTitleRule(profile)

	xmpData, ok := readCatalogXMP(ctx, doc, catalog)
	if !ok {
		// No XMP metadata at all: veraPDF scopes the dc:title rule to the XMP
		// package object, so with no package it does not fire. The missing
		// metadata itself is reported by the §7.1 metadata-presence check, so
		// firing here as well over-reports.
		return nil
	}

	// A packet that is not well-formed XML yields no property at all. XML 1.0
	// §2.1 gives a document that is not well-formed no infoset, and veraPDF's
	// XMPCore parse fails outright, so its dc_title reads null. litho parses
	// XMP leniently everywhere else, which recovered a title out of a packet
	// litho had already reported as malformed under §6.7.9 / §6.6.2.1 t4.
	if !xmpWellFormed(xmpData) {
		return fail(rule, "XMP packet is not well-formed XML")
	}

	if !containsDCTitle(xmpData) {
		return fail(rule, "")
	}

	// A dc:title language alternative with two or more entries but no
	// xml:lang="x-default" does not resolve to a value: veraPDF treats it as a
	// missing title (ISO 14289-1 §7.1 t9 / ISO 14289-2 §8.11.1 t1).
	if dcTitleLangAltMalformed(xmpData) {
		return fail(rule, "dc:title language alternative has no x-default value")
	}

	return nil
}
