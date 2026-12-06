package fieldname

import (
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// Chain is what a widget annotation's /Parent chain says of the field the
// widget presents (see [Climb]).
type Chain struct {
	// Root is the outermost node the climb reached, the widget itself when
	// it has no parent, and RootDict its dictionary.
	Root     ast.PdfObject
	RootDict ast.PdfDict
	// FieldRoot is the outermost node of the field tree on the chain, and
	// FieldRootDict its dictionary: the climb's nodes up to the first parent
	// that is no field node (see [FieldNode]), which a producer may point
	// /Parent at, a font or the page tree. It is the root /Fields lists for
	// the field (ISO 32000-1, 12.7.2).
	FieldRoot     ast.PdfObject
	FieldRootDict ast.PdfDict
	// Type is the field type the widget's field has: the /FT of the widget
	// or of its nearest ancestor that states one, "" when none does.
	Type ast.PdfName
	// Deep reports a chain that goes on past [MaxTreeDepth] hops: Root is
	// then the node the climb stopped at, and Type "" when no node up to it
	// states /FT.
	Deep bool
}

// Field reports whether the widget presents a form field: whether it or an
// ancestor states /FT. /FT is inheritable (ISO 32000-1, 12.7.3.1, Table 220),
// so the nearest statement going up types the field, and the nodes above it,
// whatever they state, do not unmake it.
func (c Chain) Field() bool {
	return c.Type != ""
}

// Climb follows the /Parent chain of the widget annotation widgetObj, whose
// dictionary is widget, at most [MaxTreeDepth] hops, the one reading of a
// widget's field every walk of the form shares: the listing, the search for a
// field, flattening, signing, validation and remediation. resolve reads a
// parent's dictionary, from wherever the caller holds the newest copies, and
// name an /FT entry. The widget is on the chain itself, so a /Parent leading
// back to it, or to any node passed, ends the climb there.
func Climb(widgetObj ast.PdfObject, widget ast.PdfDict, resolve func(ast.PdfObject) (ast.PdfDict, error), name func(ast.PdfObject) (ast.PdfName, error)) Chain {
	c := Chain{Root: widgetObj, RootDict: widget, FieldRoot: widgetObj, FieldRootDict: widget}
	inField := true
	seen := make(map[int]bool)
	if ref, ok := widgetObj.(ast.PdfIndirectRef); ok {
		seen[ref.ObjectNum] = true
	}
	typeOf := func(dict ast.PdfDict) {
		if c.Type != "" {
			return
		}
		if ft, err := name(dict["FT"]); err == nil && ft != "" {
			c.Type = ft
		}
	}
	typeOf(widget)
	for range MaxTreeDepth {
		parentObj, parent, ok := document.ResolveFieldParentWith(c.RootDict, seen, resolve)
		if !ok {
			return c
		}
		c.Root, c.RootDict = parentObj, parent
		if inField = inField && FieldNode(parent); inField {
			c.FieldRoot, c.FieldRootDict = parentObj, parent
		}
		typeOf(parent)
	}
	_, _, c.Deep = document.ResolveFieldParentWith(c.RootDict, seen, resolve)
	return c
}

// FieldNode reports whether dict, reached up a widget's /Parent chain, is a
// node of the field tree: it states a partial name, a field type or kids
// (ISO 32000-1, 12.7.3.1, Table 220). A non-terminal field without a name
// states its kids, so a dictionary that states none of the three is not one.
func FieldNode(dict ast.PdfDict) bool {
	for _, key := range []ast.PdfName{"T", "FT", "Kids"} {
		if _, ok := dict[key]; ok {
			return true
		}
	}
	return false
}

// Ancestors returns the nodes of the /Parent chain of the widget widgetObj,
// whose dictionary is widget, and their dictionaries, from the topmost down
// to the widget's parent, at most [MaxTreeDepth] of them: what a walk that
// reaches the widget alone reads its fully qualified name and inherited
// entries from (ISO 32000-1, 12.7.3.1 and 12.7.3.2). resolve is as for
// [Climb].
func Ancestors(widgetObj ast.PdfObject, widget ast.PdfDict, resolve func(ast.PdfObject) (ast.PdfDict, error)) ([]ast.PdfObject, []ast.PdfDict) {
	var objs []ast.PdfObject
	var dicts []ast.PdfDict
	seen := make(map[int]bool)
	if ref, ok := widgetObj.(ast.PdfIndirectRef); ok {
		seen[ref.ObjectNum] = true
	}
	dict := widget
	for range MaxTreeDepth {
		parentObj, parent, ok := document.ResolveFieldParentWith(dict, seen, resolve)
		if !ok {
			break
		}
		objs, dicts = append(objs, parentObj), append(dicts, parent)
		dict = parent
	}
	slices.Reverse(objs)
	slices.Reverse(dicts)
	return objs, dicts
}
