package graphics

import (
	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// OCHides reports whether a BDC tagged /OC whose property list is props hides
// the content it marks (ISO 32000-1, 8.11.3.2), as the content machine reads
// it: a name by its entry in active, a dictionary written inline by
// [evaluateOCMD]. active maps the names the /Properties of the resources give
// optional content to their visibility ([document.PropertiesOCs]). A name it
// does not hold, and anything else, hides nothing.
func OCHides(active map[string]bool, props ast.PdfObject) bool {
	switch v := props.(type) {
	case ast.PdfName:
		visible, exists := active[string(v)]
		return exists && !visible
	case ast.PdfDict:
		return !evaluateOCMD(active, v)
	}
	return false
}

// evaluateOCMD evaluates an inline Optional Content Membership Dictionary and
// returns true if the content should be visible. It defaults to visible for
// malformed dictionaries or unknown layer names.
func evaluateOCMD(active map[string]bool, dict ast.PdfDict) bool {
	ocgsObj, ok := dict["OCGs"]
	if !ok {
		return true
	}

	// Collect layer names from /OCGs (single name or array).
	var names []string
	switch v := ocgsObj.(type) {
	case ast.PdfName:
		names = append(names, string(v))
	case ast.PdfArray:
		for _, item := range v {
			if n, ok := item.(ast.PdfName); ok {
				names = append(names, string(n))
			}
		}
	}

	if len(names) == 0 {
		return true
	}

	// Determine the policy; default is AnyOn.
	policy := ast.PdfName("AnyOn")
	if p, ok := dict["P"]; ok {
		if pn, ok := p.(ast.PdfName); ok {
			policy = pn
		}
	}

	switch policy {
	case "AllOn":
		for _, name := range names {
			visible, exists := active[name]
			if !exists {
				continue
			}
			if !visible {
				return false
			}
		}
		return true

	case "AnyOff":
		for _, name := range names {
			visible, exists := active[name]
			if !exists {
				continue
			}
			if !visible {
				return true
			}
		}
		return false

	case "AllOff":
		for _, name := range names {
			visible, exists := active[name]
			if !exists {
				continue
			}
			if visible {
				return false
			}
		}
		return true

	default: // AnyOn
		for _, name := range names {
			visible, exists := active[name]
			if !exists {
				continue
			}
			if visible {
				return true
			}
		}
		return false
	}
}
