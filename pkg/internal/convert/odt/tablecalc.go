// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This file is derived in part from the LibreOffice project's
// sw/source/core/bastyp/calc.cxx and
// sw/source/core/fields/cellfml.cxx, which incorporate work covered by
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
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/detmath"
)

// This file reads a table formula as Writer's calculator reads it, once
// its references stand for the values they name (see [wsource]): one
// token at a time, with Writer's precedence and its quirks kept, since
// a document prints what Writer computes.
//
// The grammar, from the calculator's tokens up:
//
//   - a formula is a run of expressions; each expression stops at the
//     first token it cannot take, that token is skipped, and the last
//     expression is the value;
//   - an expression is terms joined by + and - (add, sub);
//   - a term is primaries joined by * / (mul, div), the comparisons, the
//     logical words, round, and the operator a list function gives to |;
//   - a primary is a number (with % or phd), a name, a parenthesised
//     expression, a function and its operand, or one negated, raised
//     by ^ (pow), which binds tightest and from the right.

// wtok is a token of Writer's calculator.
type wtok uint8

// The calculator's tokens. wtBar is | before the parser reads it as the
// operator of the list function last named.
const (
	wtEnd wtok = iota
	wtNumber
	wtName
	wtPlus
	wtMinus
	wtMul
	wtDiv
	wtPow
	wtPhd
	wtLP
	wtRP
	wtBar
	wtPrint
	wtAssign
	wtAnd
	wtOr
	wtXor
	wtNot
	wtEq
	wtNeq
	wtLeq
	wtGeq
	wtLes
	wtGre
	wtSum
	wtMean
	wtAverage
	wtCount
	wtMin
	wtMax
	wtMod
	wtProduct
	wtDate
	wtSqrt
	wtRound
	wtSin
	wtCos
	wtTan
	wtAsin
	wtAcos
	wtAtan
	wtAbs
	wtSign
	wtInt
	wtMinIn
	wtMaxIn
	wtModIn
	// wtError is a character Writer's calculator rejects; wtUnread one
	// litho does not read.
	wtError
	wtUnread
)

// calcWords are the words of Writer's calculator, matched without
// regard to case (LibreOffice sw/source/core/bastyp/calc.cxx,
// aOpTable).
var calcWords = map[string]wtok{
	"abs": wtAbs, "acos": wtAcos, "add": wtPlus, "and": wtAnd, "asin": wtAsin, "atan": wtAtan,
	"average": wtAverage, "cos": wtCos, "count": wtCount, "date": wtDate, "div": wtDiv, "eq": wtEq,
	"g": wtGre, "geq": wtGeq, "int": wtInt, "l": wtLes, "leq": wtLeq, "max": wtMax, "mean": wtMean,
	"min": wtMin, "mod": wtMod, "mul": wtMul, "neq": wtNeq, "not": wtNot, "or": wtOr, "phd": wtPhd,
	"pow": wtPow, "product": wtProduct, "round": wtRound, "sign": wtSign, "sin": wtSin, "sqrt": wtSqrt,
	"sub": wtMinus, "sum": wtSum, "tan": wtTan, "xor": wtXor,
}

// errorChars are the characters measured to make Writer's calculator
// fail where a token starts. Other punctuation is not read.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, 2#3, 2 & 3 and
//     <T1.A1>:<T1.C1> print "** Expression is faulty **".
const errorChars = "#&:"

// lexToken reads the token of s at pos, past blanks, and returns it with
// the position after it. A name's text is s[start:end]. At the end of s
// it returns wtEnd.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, .5+1 prints 1.5,
//     1e3+2 1002, 2 < 3 and 3 > 2 and 2 >= 2 print 1, 2 <> 3 is an
//     error, 1;2 prints 2, Pi and PI are pi.
func lexToken(s string, pos int) (t wtok, n float64, start, end int) {
	for pos < len(s) && (s[pos] == ' ' || s[pos] == '\t') {
		pos++
	}
	if pos >= len(s) {
		return wtEnd, 0, pos, pos
	}
	c := s[pos]
	switch {
	case c >= '0' && c <= '9' || c == '.' && pos+1 < len(s) && s[pos+1] >= '0' && s[pos+1] <= '9':
		i := pos
		for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.') {
			i++
		}
		if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
			j := i + 1
			if j < len(s) && (s[j] == '+' || s[j] == '-') {
				j++
			}
			if j >= len(s) || s[j] < '0' || s[j] > '9' {
				return wtUnread, 0, pos, i
			}
			for j < len(s) && s[j] >= '0' && s[j] <= '9' {
				j++
			}
			i = j
		}
		// A letter, a comma or a second point right after a number is a
		// reading of the locale's number parser litho does not make.
		if i < len(s) && (isLetter(s[i]) || s[i] == '_' || s[i] == ',' || s[i] == '.') {
			return wtUnread, 0, pos, i
		}
		v, err := strconv.ParseFloat(s[pos:i], 64)
		if err != nil || math.IsInf(v, 0) {
			return wtUnread, 0, pos, i
		}
		return wtNumber, v, pos, i
	case isLetter(c) || c == '_':
		i := pos + 1
		for i < len(s) && (isLetter(s[i]) || s[i] == '_' || s[i] == '.' || s[i] >= '0' && s[i] <= '9') {
			i++
		}
		if i < len(s) && s[i] >= 0x80 {
			return wtUnread, 0, pos, i
		}
		if w, ok := calcWords[strings.ToLower(s[pos:i])]; ok {
			return w, 0, pos, i
		}
		return wtName, 0, pos, i
	}
	two := pos+1 < len(s) && s[pos+1] == '='
	switch c {
	case '+':
		return wtPlus, 0, pos, pos + 1
	case '-':
		return wtMinus, 0, pos, pos + 1
	case '*':
		return wtMul, 0, pos, pos + 1
	case '/':
		return wtDiv, 0, pos, pos + 1
	case '^':
		return wtPow, 0, pos, pos + 1
	case '%':
		return wtPhd, 0, pos, pos + 1
	case '(':
		return wtLP, 0, pos, pos + 1
	case ')':
		return wtRP, 0, pos, pos + 1
	case '|':
		return wtBar, 0, pos, pos + 1
	case ';':
		return wtPrint, 0, pos, pos + 1
	case '=':
		if two {
			return wtEq, 0, pos, pos + 2
		}
		return wtAssign, 0, pos, pos + 1
	case '!':
		if two {
			return wtNeq, 0, pos, pos + 2
		}
		return wtNot, 0, pos, pos + 1
	case '<', '>':
		if two {
			if c == '<' {
				return wtLeq, 0, pos, pos + 2
			}
			return wtGeq, 0, pos, pos + 2
		}
		if pos+1 < len(s) && (s[pos+1] == '<' || s[pos+1] == '>') {
			if c == '<' && s[pos+1] == '>' {
				return wtError, 0, pos, pos + 2
			}
			return wtUnread, 0, pos, pos + 2
		}
		if c == '<' {
			return wtLes, 0, pos, pos + 1
		}
		return wtGre, 0, pos, pos + 1
	}
	if strings.IndexByte(errorChars, c) >= 0 {
		return wtError, 0, pos, pos + 1
	}
	return wtUnread, 0, pos, pos + 1
}

// wpart is a stretch of a formula's text and the reference after it: the
// values the reference stands for, written in parentheses and joined by
// | when group is set, nothing when not (the reference is a covered
// cell, or the stretch is the formula's last).
type wpart struct {
	text  string
	vals  []float64
	group bool
}

// wsource hands the tokens of a formula whose references stand for
// their values, as Writer writes them into the formula before it reads
// it (LibreOffice sw/source/core/fields/cellfml.cxx,
// SwTableFormula::MakeFormula_): a reference is " (v) ", a range
// " (v1|v2|...) ", a negative value a minus and its number.
type wsource struct {
	parts []wpart
	// i is the part read, pos the byte of its text; inRef is set while
	// its values are read, k being the value and step 0 for the | before
	// it, 1 for its minus, 2 for its number.
	i, pos  int
	inRef   bool
	k, step int
}

// next returns the next token, the number of a wtNumber and the text of
// a wtName.
func (s *wsource) next() (wtok, float64, string) {
	for s.i < len(s.parts) {
		p := &s.parts[s.i]
		if !s.inRef {
			t, n, start, end := lexToken(p.text, s.pos)
			if t != wtEnd {
				s.pos = end
				return t, n, p.text[start:end]
			}
			if !p.group {
				s.i, s.pos = s.i+1, 0
				continue
			}
			s.inRef, s.k, s.step = true, -1, 0
		}
		if s.k < 0 {
			s.k = 0
			return wtLP, 0, ""
		}
		if s.k == len(p.vals) {
			s.inRef = false
			s.i, s.pos = s.i+1, 0
			return wtRP, 0, ""
		}
		v := p.vals[s.k]
		switch s.step {
		case 0:
			s.step = 1
			if s.k > 0 {
				return wtBar, 0, ""
			}
			fallthrough
		case 1:
			s.step = 2
			if v < 0 {
				return wtMinus, 0, ""
			}
			fallthrough
		default:
			s.k, s.step = s.k+1, 0
			return wtNumber, math.Abs(v), ""
		}
	}
	return wtEnd, 0, ""
}

// wkind is the kind of a value of the calculator.
type wkind uint8

// The kinds of a value: a number; a truth, which reads as 1 or 0 in
// arithmetic and as -1 or 0 in a comparison; empty, what a missing
// operand gives, which reads as 0.
const (
	wkNumber wkind = iota
	wkTruth
	wkEmpty
)

// wv is a value of the calculator.
type wv struct {
	n float64
	k wkind
}

// num returns the number n.
func num(n float64) wv { return wv{n: n} }

// truthValue returns the truth t.
func truthValue(t bool) wv { return wv{n: truth(t), k: wkTruth} }

// dbl returns v as a number: a truth 1 or 0, empty 0.
func (v wv) dbl() float64 {
	if v.k == wkEmpty {
		return 0
	}
	return v.n
}

// arith returns v as an operand of + - * /: a truth turned into its
// number, as SwSbxValue::MakeDouble does.
func (v wv) arith() wv {
	if v.k == wkTruth {
		return num(v.n)
	}
	return v
}

// boolean returns v as a truth: a number other than 0.
func (v wv) boolean() bool { return v.k != wkEmpty && v.n != 0 }

// compared returns v as an operand of a comparison: a truth reads -1
// when true, as Basic's own truth.
func (v wv) compared() float64 {
	if v.k == wkTruth && v.n != 0 {
		return -1
	}
	return v.n
}

// wnames resolves the names of a formula: their value, whether the name
// is unknown (an unknown name is 0, but an error before a parenthesis),
// and the status of the lookup.
type wnames func(name string) (v wv, unknown bool, st wstatus)

// wcalc reads one formula as Writer's calculator, LibreOffice's
// SwCalc::Calculate, does. It does not outlive the formula.
type wcalc struct {
	src   *wsource
	names wnames
	cur   wtok
	// number is the value of the last number read, which a number
	// directly after another replaces.
	number float64
	name   string
	// listOp is the operator | stands for: the one of the list function
	// last read.
	listOp wtok
	// listPor counts the items mean, average and count divide by: one,
	// and one for each + read since.
	listPor   int
	hasNumber bool
	depth     int
	st        wstatus
}

// calculate returns the value of the formula of src: the last of its
// expressions, each read to the first token it cannot take, which is
// skipped.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, 1 2 prints 2,
//     2 3 + 1 is an error, (2) 3 prints 2, 2 (3) prints 3, 1;2 prints 2,
//     7 mod 3 + 1 prints 4, <A1> phd + 1 is an error, (50)% prints 50.
func (c *wcalc) calculate() (float64, wstatus) {
	c.listOp = wtPlus
	r := num(0)
	for {
		c.next()
		if c.cur == wtEnd || c.st != wOK {
			break
		}
		r = c.expr()
	}
	if c.st != wOK {
		return 0, c.st
	}
	return r.dbl(), wOK
}

// next reads the next token. A list function's name sets what | stands
// for; a number replaces the last number read.
func (c *wcalc) next() {
	t, n, s := c.src.next()
	switch t { //nolint:exhaustive // A token that changes no state of the calculator is read as it is.
	case wtSum, wtMean, wtAverage, wtCount:
		c.listOp = wtPlus
	case wtMin:
		c.listOp = wtMinIn
	case wtMax:
		c.listOp = wtMaxIn
	case wtMod:
		c.listOp = wtModIn
	case wtProduct:
		c.listOp = wtMul
	case wtBar:
		t = c.listOp
	case wtNumber:
		c.number = n
	case wtName:
		c.name = s
	case wtError:
		c.fail(wFaulty)
		t = wtPrint
	case wtUnread:
		c.fail(wRefused)
		t = wtPrint
	}
	c.cur = t
}

// fail ends the computation with st, the first failure holding.
func (c *wcalc) fail(st wstatus) wv {
	if c.st == wOK {
		c.st = st
	}
	return wv{}
}

// expr reads terms joined by + and -. Each + counts one more item for
// mean, average and count.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, mean <A1:C1>+1
//     prints 2.75 and mean <A1:C1>-1 3 for a mean of 3.33; 1+mean(<A1:C1>)+1
//     prints 3.75; count <A1:C1>+1 prints 4 and count <A1:C1>-1 3.
func (c *wcalc) expr() wv {
	left := c.term()
	for c.st == wOK {
		op := c.cur
		if op != wtPlus && op != wtMinus {
			return left
		}
		c.next()
		l, r := left.arith(), c.term().arith()
		if op == wtPlus {
			left = c.finite(l.dbl() + r.dbl())
			c.listPor++
		} else {
			left = c.finite(l.dbl() - r.dbl())
		}
	}
	return left
}

// finite returns n, refusing a result past the range of a number, which
// Writer prints as INF.
func (c *wcalc) finite(n float64) wv {
	if math.IsInf(n, 0) || math.IsNaN(n) {
		return c.fail(wRefused)
	}
	return num(n)
}

// term reads primaries joined by the operators of a term, left to
// right.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, 3 EQ 1+2 prints 2,
//     2 G 1 + 0 prints 1, 1 EQ 1 EQ 1 prints 0 and 1 EQ 1 EQ (0-1) 1, 2 G 1
//     L 0 prints 1, true EQ 1 prints 0, (2 G 1)*5 prints 5; min 4|9 + 1|2
//     prints 5 and sum 1|2 * 3 7.
func (c *wcalc) term() wv {
	left := c.prim()
	for c.st == wOK {
		op := c.cur
		switch op { //nolint:exhaustive // A token that ends a term returns it.
		case wtAnd, wtOr, wtXor:
			c.next()
			b := c.prim().boolean()
			switch op { //nolint:exhaustive // Xor is the operator left.
			case wtAnd:
				left = truthValue(left.boolean() && b)
			case wtOr:
				left = truthValue(left.boolean() || b)
			default:
				left = truthValue(left.boolean() != b)
			}
		case wtEq, wtNeq, wtLeq, wtGeq, wtGre, wtLes:
			c.next()
			r := c.prim()
			if left.k == wkEmpty || r.k == wkEmpty {
				return c.fail(wRefused)
			}
			left = truthValue(compare(op, left.compared(), r.compared()))
		case wtMul, wtDiv:
			c.next()
			r := c.prim().arith()
			if op == wtDiv {
				if r.dbl() == 0 {
					return c.fail(wFaulty)
				}
				left = c.finite(left.arith().dbl() / r.dbl())
			} else {
				left = c.finite(left.arith().dbl() * r.dbl())
			}
		case wtMinIn, wtMaxIn:
			c.next()
			e := c.prim()
			if op == wtMinIn && !(left.dbl() < e.dbl()) || op == wtMaxIn && !(left.dbl() > e.dbl()) {
				left = e
			}
		case wtModIn:
			c.next()
			left = c.modulo(left, c.prim())
		case wtRound:
			c.next()
			left = c.round(left, c.prim())
		case wtDate:
			return c.fail(wRefused)
		default:
			return left
		}
	}
	return left
}

// compare applies the comparison op to x and y.
func compare(op wtok, x, y float64) bool {
	switch op { //nolint:exhaustive // The comparison less than is the case after the switch.
	case wtEq:
		return x == y
	case wtNeq:
		return x != y
	case wtLeq:
		return x <= y
	case wtGeq:
		return x >= y
	case wtGre:
		return x > y
	}
	return x < y
}

// modulo returns the remainder of a by b, both rounded to whole numbers
// as Basic's GetLong rounds, half away from zero, the sign of a's.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, mod 7.5|2 prints
//     0, mod 7.4|2 1, mod 6.5|4 3, mod (0-7)|2 -1, mod 7|3|2 1,
//     mod 3000000000|7 1 (the dividend held at 2147483647), mod 7|0 is an
//     error; mod 7|0.4 prints 7, a remainder by zero litho does not
//     copy.
func (c *wcalc) modulo(a, b wv) wv {
	if b.dbl() == 0 {
		return c.fail(wFaulty)
	}
	if a.k != wkNumber || b.k != wkNumber {
		return c.fail(wRefused)
	}
	x, okx := basicLong(a.n)
	y, oky := basicLong(b.n)
	if !okx || !oky || y == 0 {
		return c.fail(wRefused)
	}
	return num(float64(x % y))
}

// basicLong rounds x to a 32-bit integer as Basic does, half away from
// zero, a number past the largest held at it. ok is false below the
// smallest, which no probe measured.
func basicLong(x float64) (int64, bool) {
	r := math.Round(x)
	switch {
	case math.IsNaN(r) || r < math.MinInt32:
		return 0, false
	case r > math.MaxInt32:
		return math.MaxInt32, true
	}
	return int64(r), true // fits int64: within the 32-bit range, checked above
}

// roundBias is LibreOffice's correction to rounding by the order of
// magnitude of a number (calc.cxx, nRoundVal).
var roundBias = [...]float64{
	5.0e+0, 0.5e+0, 0.5e-1, 0.5e-2, 0.5e-3, 0.5e-4, 0.5e-5, 0.5e-6,
	0.5e-7, 0.5e-8, 0.5e-9, 0.5e-10, 0.5e-11, 0.5e-12, 0.5e-13, 0.5e-14,
	0.5e-15, 0.5e-16,
}

// round rounds a to the whole number of decimals b floors to, as Writer
// rounds: half away from zero, with a bias by the number's order of
// magnitude that rounds 2.345 up; past 20 decimals either way is an
// error.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, 2.345 round 2
//     prints 2.35, 2.355 round 2 2.36, 1.005 round 2 1.01, 1234 round
//     (0-2) 1200, 2.5 round 0.7 3, (0-1.5) round 0 -2, 5 round 20 5 and
//     5 round 21 an error.
func (c *wcalc) round(a, b wv) wv {
	f := math.Floor(b.dbl())
	if f < -20 || f > 20 {
		return c.fail(wFaulty)
	}
	dec := int(f) // fits int: within [-20, 20], checked above
	fac := 1.0
	for range max(dec, -dec) {
		if dec > 0 {
			fac = float64(fac * 10)
		} else {
			fac = float64(fac / 10)
		}
	}
	v := float64(a.dbl() * fac)
	if math.IsInf(v, 0) {
		return c.fail(wRefused)
	}
	neg := v < 0
	if neg {
		v = -v
	}
	exp := 0
	if m := v; m > 0 {
		for m < 1 {
			m = float64(m * 10)
			exp--
		}
		for m >= 10 {
			m = float64(m / 10)
			exp++
		}
	}
	exp = 15 - exp
	switch {
	case exp > 15:
		exp = 15
	case exp <= 1:
		exp = 0
	}
	v = math.Floor(float64(float64(v+0.5) + roundBias[exp]))
	if neg {
		v = -v
	}
	return c.finite(v / fac)
}

// prim reads a primary and the power after it.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, 2^3^2 prints 512,
//     -2^2 -4, sqrt 9^2 9, (0-2)^3 -8, 0^0 1, while (0-2)^0.5, 0^(0-1)
//     and 10^400 are errors.
func (c *wcalc) prim() wv {
	if c.depth++; c.depth > maxTableFormulaDepth {
		return c.fail(wRefused)
	}
	defer func() { c.depth-- }()
	v, chk := c.primFunc()
	if !chk || c.cur != wtPow || c.st != wOK {
		return v
	}
	x := v.dbl()
	c.next()
	y := c.prim().dbl()
	if c.st != wOK {
		return v
	}
	if x < 0 && y != math.Trunc(y) || x == 0 && y < 0 {
		return c.fail(wFaulty)
	}
	p := detmath.Pow(x, y)
	if math.IsInf(p, 1) {
		return c.fail(wFaulty)
	}
	return c.finite(p)
}

// primFunc reads a primary without its power and reports whether a
// power may follow.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, sin 0.5 prints
//     0.48, atan(0-1) -0.79, asin 0.5 0.52 while asin(0-1), acos 1 and
//     asin 2 are errors; int(0-2.7) prints -2, (2+) 2, () 0, not twice
//     before 0 prints 0; zzz(1) is an error while abc + 1, a.b+1 and
//     ln 10 print as if the name were 0; +5 and round(2.567) are errors; average <D1>|<D2>
//     over two text cells is an error, count <D1:D2> 0, mean <D1> 0.
func (c *wcalc) primFunc() (wv, bool) {
	switch op := c.cur; op { //nolint:exhaustive // A token that starts no primary is an error, after the switch.
	case wtSin, wtCos, wtTan, wtAtan, wtAsin, wtAcos, wtAbs, wtSign, wtSqrt, wtInt:
		c.next()
		x := c.prim().dbl()
		if c.st != wOK {
			return wv{}, false
		}
		return c.function(op, x), false
	case wtNot:
		c.next()
		v := c.prim()
		switch v.k { //nolint:exhaustive // A number is the case after the switch.
		case wkTruth:
			return truthValue(v.n == 0), false
		case wkEmpty:
			return c.fail(wRefused), false
		}
		return num(truth(v.n == 0)), false
	case wtNumber:
		c.hasNumber = true
		n := c.number
		c.next()
		switch c.cur { //nolint:exhaustive // Any other token after a number leaves it as it is.
		case wtPhd:
			c.next()
			return num(float64(n * 0.01)), false
		case wtName:
			return c.fail(wFaulty), false
		}
		return num(c.number), true
	case wtName:
		name := c.name
		c.next()
		if c.cur == wtAssign {
			return c.fail(wRefused), false
		}
		v, unknown, st := c.names(name)
		if st != wOK {
			return c.fail(st), false
		}
		if unknown && c.cur == wtLP {
			return c.fail(wFaulty), false
		}
		return v, true
	case wtMinus:
		c.next()
		return num(-c.prim().dbl()), false
	case wtLP:
		c.next()
		v := c.expr()
		if c.cur != wtRP {
			return c.fail(wFaulty), false
		}
		c.next()
		return v, true
	case wtRP:
		return num(0), false
	case wtMean, wtAverage:
		c.listPor, c.hasNumber = 1, op == wtMean
		c.next()
		v := c.expr()
		if !c.hasNumber {
			return c.fail(wFaulty), false
		}
		return num(v.dbl() / float64(c.listPor)), false
	case wtCount:
		c.listPor, c.hasNumber = 1, false
		c.next()
		c.expr()
		if !c.hasNumber {
			return num(0), false
		}
		return num(float64(c.listPor)), false
	case wtSum, wtProduct, wtMin, wtMax, wtMod:
		c.next()
		return c.expr(), false
	case wtEnd:
		return wv{k: wkEmpty}, false
	case wtDate:
		return c.fail(wRefused), false
	}
	return c.fail(wFaulty), false
}

// function applies the function op of one operand to x.
func (c *wcalc) function(op wtok, x float64) wv {
	switch op { //nolint:exhaustive // Int is the case after the switch.
	case wtSin:
		return num(detmath.Sin(x))
	case wtCos:
		return num(detmath.Cos(x))
	case wtTan:
		return c.finite(detmath.Tan(x))
	case wtAtan:
		return num(detmath.Atan(x))
	case wtAsin, wtAcos:
		// Writer takes the arc sine and cosine strictly inside -1 and 1.
		if !(x > -1 && x < 1) {
			return c.fail(wFaulty)
		}
		if op == wtAsin {
			return num(detmath.Asin(x))
		}
		return num(detmath.Acos(x))
	case wtAbs:
		return num(math.Abs(x))
	case wtSign:
		return num(sign(x))
	case wtSqrt:
		if x < 0 {
			return c.fail(wFaulty)
		}
		return num(math.Sqrt(x))
	}
	// int casts to a 32-bit integer, whose overflow differs by machine.
	if !(x > math.MinInt32-1 && x < math.MaxInt32+1) {
		return c.fail(wRefused)
	}
	return num(math.Trunc(x))
}

// sign returns -1, 0 or 1 by the sign of x.
func sign(x float64) float64 {
	switch {
	case x > 0:
		return 1
	case x < 0:
		return -1
	}
	return 0
}

// truth returns 1 for true, 0 for false.
func truth(t bool) float64 {
	if t {
		return 1
	}
	return 0
}
