package fieldname

import (
	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// SignedWidget is the signed signature field a widget annotation presents,
// as [ReadSignedWidget] reads it.
type SignedWidget struct {
	// Path is the place of the field's fully qualified name, nil when no
	// names were asked for.
	Path *Path
	// Terminal is the terminal field: the widget itself when it carries a
	// partial name or has no parent, merged with its field, its parent
	// otherwise (ISO 32000-1, 12.5.6.19).
	Terminal ast.PdfObject
	// Value is the field's /V, the signature dictionary.
	Value ast.PdfObject
	// Deep reports a /Parent chain past [MaxTreeDepth]: the parts above may
	// name or type the field otherwise.
	Deep bool
}

// ReadSignedWidget reads the field the widget annotation widgetObj, whose
// dictionary is widget, presents, and reports whether it is a signed
// signature field: /FT is /Sig, read as [Climb] reads it, and /V, the
// widget's or its nearest ancestor's (ISO 32000-1, 12.7.3.1, Table 220: /V is
// inheritable), is a dictionary. With names the field's place is kept, its
// partial names, the /T entries from the topmost node down to the terminal
// field, decoded by names; nil keeps none. It is the one reading of a page's
// signature widget both inventories of a document's signatures make.
func ReadSignedWidget(widgetObj ast.PdfObject, widget ast.PdfDict, resolve func(ast.PdfObject) (ast.PdfDict, error), name func(ast.PdfObject) (ast.PdfName, error), names *Partials) (SignedWidget, bool) {
	chain := Climb(widgetObj, widget, resolve, name)
	objs, dicts := Ancestors(widgetObj, widget, resolve)
	sw := SignedWidget{Deep: chain.Deep}
	if chain.Type != "Sig" {
		return sw, false
	}
	value, has := widget["V"]
	for i := len(dicts) - 1; i >= 0 && !has; i-- {
		value, has = dicts[i]["V"]
	}
	if !has {
		return sw, false
	}
	if sig, err := resolve(value); err != nil || sig == nil {
		return sw, false
	}
	sw.Value = value
	// The terminal field: the widget when it is named or has no parent.
	sw.Terminal = widgetObj
	_, named := widget["T"]
	widgetIsTerminal := named || len(dicts) == 0
	if !widgetIsTerminal {
		sw.Terminal = objs[len(objs)-1]
	}
	if names != nil {
		for i := range dicts {
			sw.Path = sw.Path.Child(names.Of(objs[i], dicts[i]))
		}
		if widgetIsTerminal {
			sw.Path = sw.Path.Child(names.Of(widgetObj, widget))
		}
	}
	return sw, true
}

// HasFieldKid reports whether kids, a field's /Kids, holds a field rather
// than widgets alone: a widget annotation is /Subtype /Widget with no partial
// name of its own, and a kid with one is a field, merged with its widget or
// not (ISO 32000-1, 12.7.3.1 and 12.5.6.19). A field none of whose kids is a
// field is terminal. resolve and name are as for [Climb].
func HasFieldKid(kids ast.PdfArray, resolve func(ast.PdfObject) (ast.PdfDict, error), name func(ast.PdfObject) (ast.PdfName, error)) bool {
	for _, kid := range kids {
		dict, err := resolve(kid)
		if err != nil || dict == nil {
			continue
		}
		subtype, _ := name(dict["Subtype"])
		_, named := dict["T"]
		if subtype != "Widget" || named {
			return true
		}
	}
	return false
}
