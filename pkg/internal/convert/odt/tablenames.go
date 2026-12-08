// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This file is derived in part from the LibreOffice project's
// sw/source/core/bastyp/calc.cxx, which incorporates work covered by
// the following license notice:
//
// Licensed to the Apache Software Foundation (ASF) under one or more
// contributor license agreements. See the NOTICE file distributed
// with this work for additional information regarding copyright
// ownership. The ASF licenses this file to you under the Apache
// License, Version 2.0 (the "License"); you may not use this file
// except in compliance with the License. You may obtain a copy of
// the License at http://www.apache.org/licenses/LICENSE-2.0 .

package odt

import (
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxVariableSets caps the variable fields (text:variable-set) whose
// formulas the table formulas of one document compute. Anti-DoS guard,
// not spec-mandated: a document sets a variable a few times, and each
// set's formula, at most [maxTableFormulaLen] characters, is computed
// once; past the cap a formula naming a variable keeps the value the
// file stores.
const maxVariableSets = 10_000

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
	// the document, variables those of the declared or set variables.
	sequences map[string]bool
	variables map[string]bool
	// declared holds the names of declared sequences: a field type of
	// the document, worth 0 until a field sets it.
	declared map[string]bool
	// sets holds, by variable, the values its sets give, in the order of
	// the document's text, which places numbers, a table's place in it
	// being before its cells. unplaced holds the variables set where
	// litho does not know that order; tooMany is set past
	// [maxVariableSets].
	sets     map[string][]wset
	places   map[*odf.Element]int
	unplaced map[string]bool
	tooMany  bool
}

// wset is the value a variable field gives its variable from its place
// in the document's text on.
type wset struct {
	place int
	v     float64
	st    wstatus
}

// calcEnvironment are the names Writer's calculator fills from the
// document's statistics and the user's settings, which litho does not
// know.
var calcEnvironment = map[string]bool{
	"tables": true, "graf": true, "ole": true, "page": true, "para": true, "word": true, "char": true, "graph": true,
}

// name returns the value of name in a formula of table t: Writer's
// constants, the document's user fields and variables, and 0 for a name
// nothing defines, which unknown reports.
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
func (tc *tableCalc) name(t *odf.Element, name string) (wv, bool, wstatus) {
	lower := strings.ToLower(name)
	if v, st, ok := fixedName(lower); ok {
		return v, false, st
	}
	f := tc.documentFields()
	if f.variables[lower] {
		place, ok := f.places[t]
		if !ok {
			return wv{}, false, wRefused
		}
		return f.variable(lower, place)
	}
	return f.other(lower)
}

// fixedName returns the value of a name that means the same in every
// document: Writer's constants, and its names of statistics and user
// settings, which litho does not read. ok is false for other names.
func fixedName(lower string) (v wv, st wstatus, ok bool) {
	switch lower {
	case "true", "false":
		return truthValue(lower == "true"), wOK, true
	case "pi":
		return num(math.Pi), wOK, true
	case "e":
		return num(math.E), wOK, true
	}
	if calcEnvironment[lower] || strings.HasPrefix(lower, "user_") {
		return wv{}, wRefused, true
	}
	return wv{}, wOK, false
}

// other returns the value of a name that is no variable: a user field,
// or 0, unknown unless a declared sequence.
func (f *wfields) other(lower string) (wv, bool, wstatus) {
	switch {
	case f.unread[lower], f.sequences[lower]:
		return wv{}, false, wRefused
	}
	if v, ok := f.user[lower]; ok {
		return num(v), false, wOK
	}
	return num(0), !f.declared[lower], wOK
}

// variable returns the value of variable lower at place: the value its
// last set before place gives, 0 when none.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, myvar set to 100
//     before a table and to 200 after it and before the next: <A1>+myvar
//     adds 100 in the first, 200 in the second, and so does <A1>+MYVAR;
//     a variable set only after the table adds 0, one set to 10 before
//     and 20 after adds 10, one set in a cell of the formula's own table
//     0; a set of formula myvar*2 adds 400 where myvar is 200, one of
//     formula 7 and value 5 adds 7, a string variable "42" 42, one set
//     in a frame anchored to a paragraph before the table 9.
func (f *wfields) variable(lower string, place int) (wv, bool, wstatus) {
	if f.unplaced[lower] || f.tooMany {
		return wv{}, false, wRefused
	}
	sets := f.sets[lower]
	i := sort.Search(len(sets), func(i int) bool { return sets[i].place >= place }) - 1
	if i < 0 {
		return num(0), false, wOK
	}
	if sets[i].st != wOK {
		return wv{}, false, wRefused
	}
	return num(sets[i].v), false, wOK
}

// documentFields returns the fields of the document a formula's names
// read, gathered once.
func (tc *tableCalc) documentFields() *wfields {
	if tc.fields != nil {
		return tc.fields
	}
	f := &wfields{
		user: map[string]float64{}, unread: map[string]bool{}, sequences: map[string]bool{}, variables: map[string]bool{},
		declared: map[string]bool{}, sets: map[string][]wset{}, places: map[*odf.Element]int{}, unplaced: map[string]bool{},
	}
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
	f.gather(body)
	if !f.tooMany {
		current := map[string]wset{}
		place := 0
		f.place(body, 0, &place, current, dec)
	}
	if f.tooMany {
		tc.b.warn("table-formula-variables", warn.LimitReached, warn.Approximated, "table formulas naming a variable of a document past the cap on variable fields show the values the file stores")
	}
	return f
}

// hiddenPlace reports an element whose content lies outside the order of
// the document's text as litho reads it: notes, comments, recorded
// changes, the content of drawings other than a frame anchored to its
// paragraph.
func hiddenPlace(el *odf.Element) bool {
	switch {
	case el.Is(odf.NSText, "note"), el.Is(odf.NSOffice, "annotation"), el.Is(odf.NSText, "tracked-changes"):
		return true
	case el.Is(odf.NSDraw, "frame"):
		return el.A(odf.NSText, "anchor-type") != "paragraph"
	}
	return el.Name.Space == odf.NSDraw && !el.Is(odf.NSDraw, "text-box")
}

// gather records the sequences numbered and the variables set or input
// under el, the variables set in a hidden place as unplaced, and counts
// the sets against [maxVariableSets].
func (f *wfields) gather(el *odf.Element) {
	sets := 0
	var walk func(el *odf.Element, depth int, hidden bool)
	walk = func(el *odf.Element, depth int, hidden bool) {
		if depth > odf.MaxDepth {
			return
		}
		for _, k := range el.Children {
			if k.Name.Space == odf.NSText {
				name := strings.ToLower(k.A(odf.NSText, "name"))
				switch k.Name.Local {
				case "sequence":
					f.sequences[name] = true
				case "variable-input":
					f.variables[name] = true
					f.unplaced[name] = true
				case "variable-set":
					f.variables[name] = true
					if hidden {
						f.unplaced[name] = true
					}
					if sets++; sets > maxVariableSets {
						f.tooMany = true
						return
					}
				}
			}
			if len(k.Children) > 0 {
				walk(k, depth+1, hidden || hiddenPlace(k))
			}
		}
	}
	walk(el, 0, false)
}

// place walks el in the order of the document's text, giving each table
// and each variable set outside a hidden place the next place, and
// computes each set's formula with the variables as they stand there.
func (f *wfields) place(el *odf.Element, depth int, place *int, current map[string]wset, dec string) {
	if depth > odf.MaxDepth {
		return
	}
	for _, k := range el.Children {
		if hiddenPlace(k) {
			continue
		}
		switch {
		case k.Is(odf.NSTable, "table"):
			f.places[k] = *place
			*place++
		case k.Is(odf.NSText, "variable-set"):
			name := strings.ToLower(k.A(odf.NSText, "name"))
			s := wset{place: *place}
			s.v, s.st = f.setValue(k, current, dec)
			*place++
			current[name] = s
			f.sets[name] = append(f.sets[name], s)
		}
		if len(k.Children) > 0 {
			f.place(k, depth+1, place, current, dec)
		}
	}
}

// setValue returns the value variable field k gives its variable: its
// formula's, computed with the variables as current holds them, for a
// number; its text read as a plain number, for a string.
func (f *wfields) setValue(k *odf.Element, current map[string]wset, dec string) (float64, wstatus) {
	switch k.A(odf.NSOffice, "value-type") {
	case "string":
		s, ok := k.Lookup(odf.NSOffice, "string-value")
		if !ok {
			s = flatText(k, 0)
		}
		if v, ok := plainNumber(s, dec); ok {
			return v, wOK
		}
		return 0, wRefused
	case "float", "percentage", "currency":
	default:
		return 0, wRefused
	}
	formula := k.A(odf.NSText, "formula")
	if pre, rest, ok := strings.Cut(formula, ":"); ok && isPrefix(pre) {
		if pre != "ooow" {
			return 0, wRefused
		}
		formula = rest
	}
	if strings.TrimSpace(formula) == "" || len(formula) > maxTableFormulaLen || strings.Contains(formula, "<") {
		return 0, wRefused
	}
	c := &wcalc{src: &wsource{parts: []wpart{{text: formula}}}, names: func(name string) (wv, bool, wstatus) {
		lower := strings.ToLower(name)
		if v, st, ok := fixedName(lower); ok {
			return v, false, st
		}
		if f.variables[lower] {
			if f.unplaced[lower] {
				return wv{}, false, wRefused
			}
			s, ok := current[lower]
			if !ok {
				return num(0), false, wOK
			}
			if s.st != wOK {
				return wv{}, false, wRefused
			}
			return num(s.v), false, wOK
		}
		return f.other(lower)
	}}
	v, st := c.calculate()
	if st != wOK || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, wRefused
	}
	return v, wOK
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
