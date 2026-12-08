package odt

import (
	"math"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/internal/odf"
)

// wfields is what the fields of a document give the names of its table
// formulas, keyed by the name in lower case, as Writer's calculator
// matches names.
type wfields struct {
	// user holds the user fields (ODF 1.3 Part 3, 7.4.7
	// text:user-field-decl) a formula reads, and unread the names of
	// those it does not.
	user   map[string]float64
	unread map[string]bool
	// sequences holds the names of the sequences numbered somewhere in
	// the document, variables those of the declared variables.
	sequences map[string]bool
	variables map[string]bool
	// declared holds the names of declared sequences: a field type of
	// the document, worth 0 until a field sets it.
	declared map[string]bool
}

// calcEnvironment are the names Writer's calculator fills from the
// document's statistics and the user's settings, which litho does not
// know.
var calcEnvironment = map[string]bool{
	"tables": true, "graf": true, "ole": true, "page": true, "para": true, "word": true, "char": true, "graph": true,
}

// name returns the value of name in a formula of table t: Writer's
// constants, the document's user fields, and 0 for a name nothing
// defines, which unknown reports.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, pi*2 prints 6.28,
//     e 2.72, Pi 3.14, true+1 2 and false+1 1; <A1>+uf adds the user
//     field uf, <A1>+ufcase the field UfCase; a user field of value 99
//     and formula 3*4 adds 99, one of value 7 and formula uf*2 adds 7, a
//     string field "42" adds 42; abc + 1, x_1+1, a.b+1 and mean2+1 print
//     1, a declared sequence no field numbers adds 0, a declared
//     variable never set 0; page and tables add the document's page and
//     table counts.
func (tc *tableCalc) name(name string) (wv, bool, wstatus) {
	lower := strings.ToLower(name)
	switch lower {
	case "true", "false":
		return truthValue(lower == "true"), false, wOK
	case "pi":
		return num(math.Pi), false, wOK
	case "e":
		return num(math.E), false, wOK
	}
	if calcEnvironment[lower] || strings.HasPrefix(lower, "user_") {
		return wv{}, false, wRefused
	}
	f := tc.documentFields()
	switch {
	case f.unread[lower]:
		return wv{}, false, wRefused
	case f.sequences[lower] || f.variables[lower]:
		return wv{}, false, wRefused
	}
	if v, ok := f.user[lower]; ok {
		return num(v), false, wOK
	}
	return num(0), !f.declared[lower], wOK
}

// documentFields returns the fields of the document a formula's names
// read, gathered once.
func (tc *tableCalc) documentFields() *wfields {
	if tc.fields != nil {
		return tc.fields
	}
	f := &wfields{user: map[string]float64{}, unread: map[string]bool{}, sequences: map[string]bool{}, variables: map[string]bool{}, declared: map[string]bool{}}
	tc.fields = f
	body := tc.b.body
	if body == nil {
		return f
	}
	dec, _ := numfmt.Separators(office.FieldLocale(tc.b.locale, ""))
	for _, d := range body.Child(odf.NSText, "user-field-decls").All(odf.NSText, "user-field-decl") {
		name := strings.ToLower(d.A(odf.NSText, "name"))
		v, ok := userFieldValue(d, dec)
		_, seen := f.user[name]
		switch {
		case f.unread[name]:
		case !ok || seen && f.user[name] != v:
			// Writer matches names in any case: two fields of one name
			// in different cases name one of them, which litho does not
			// pick.
			f.unread[name] = true
			delete(f.user, name)
		default:
			f.user[name] = v
		}
	}
	for _, d := range body.Child(odf.NSText, "variable-decls").All(odf.NSText, "variable-decl") {
		f.variables[strings.ToLower(d.A(odf.NSText, "name"))] = true
	}
	for _, d := range body.Child(odf.NSText, "sequence-decls").All(odf.NSText, "sequence-decl") {
		f.declared[strings.ToLower(d.A(odf.NSText, "name"))] = true
	}
	var walk func(el *odf.Element, depth int)
	walk = func(el *odf.Element, depth int) {
		if depth > odf.MaxDepth {
			return
		}
		for _, k := range el.Children {
			if k.Name.Space == odf.NSText {
				switch k.Name.Local {
				case "sequence":
					f.sequences[strings.ToLower(k.A(odf.NSText, "name"))] = true
				case "variable-set", "variable-input":
					f.variables[strings.ToLower(k.A(odf.NSText, "name"))] = true
				}
			}
			if len(k.Children) > 0 {
				walk(k, depth+1)
			}
		}
	}
	walk(body, 0)
	return f
}

// userFieldValue returns the value a formula reads from user field d:
// its office:value, whatever its formula says, or its string read as a
// plain number in a locale of decimal separator dec.
func userFieldValue(d *odf.Element, dec string) (float64, bool) {
	switch d.A(odf.NSOffice, "value-type") {
	case "float", "percentage", "currency":
		v, err := strconv.ParseFloat(strings.TrimSpace(d.A(odf.NSOffice, "value")), 64)
		return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
	case "string":
		return plainNumber(d.A(odf.NSOffice, "string-value"), dec)
	}
	return 0, false
}

// plainNumber reads s as a number of digits, a sign before them and a
// fraction after the decimal separator dec.
func plainNumber(s, dec string) (float64, bool) {
	s = strings.TrimSpace(s)
	body := strings.TrimPrefix(s, "-")
	whole, frac, hasFrac := strings.Cut(body, dec)
	if whole == "" || strings.Trim(whole, "0123456789") != "" || hasFrac && (frac == "" || strings.Trim(frac, "0123456789") != "") {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.Replace(s, dec, ".", 1), 64)
	return v, err == nil && !math.IsInf(v, 0)
}
