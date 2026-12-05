package formcalc

import (
	"context"
	"fmt"
	"math"
	"strings"
)

// The functions below are the part of Acrobat's form library (AForm.js, which
// Acrobat defines for every form) that calculate actions call. Adobe
// documents what they compute only in part, so each follows the open
// implementation of PDF.js (src/scripting_api/aform.js) where Adobe's
// reference is silent, and says where it departs from it.

// installAcrobatForms adds Acrobat's calculation functions to the global
// object through put.
func (in *Interpreter) installAcrobatForms(put func(string, value)) {
	put("AFMakeNumber", native(func(_ context.Context, _ *Interpreter, _ value, args []value) (value, error) {
		if f, ok := makeNumber(arg(args, 0)); ok {
			return f, nil
		}
		return null, nil
	}))
	put("AFMakeArrayFromList", native(func(ctx context.Context, in *Interpreter, _ value, args []value) (value, error) {
		v := arg(args, 0)
		s, ok := v.(string)
		if !ok {
			return v, nil
		}
		parts := splitFieldList(s)
		out, err := in.allocArray(len(parts))
		if err != nil {
			return nil, err
		}
		for _, p := range parts {
			if err := in.step(ctx); err != nil {
				return nil, err
			}
			out.elems = append(out.elems, p)
		}
		return out, nil
	}))
	put("AFSimple", native(func(ctx context.Context, in *Interpreter, _ value, args []value) (value, error) {
		op, err := in.toString(ctx, arg(args, 0))
		if err != nil {
			return nil, err
		}
		a, okA := makeNumber(arg(args, 1))
		b, okB := makeNumber(arg(args, 2))
		if !okA || !okB {
			return nil, in.throwError("Error", "Invalid nValue in AFSimple")
		}
		switch op {
		case "AVG":
			return (a + b) / 2, nil
		case "SUM":
			return a + b, nil
		case "PRD":
			return a * b, nil
		case "MIN":
			return math.Min(a, b), nil
		case "MAX":
			return math.Max(a, b), nil
		}
		return nil, in.throwError("Error", "Invalid cFunction in AFSimple")
	}))
	put("AFSimple_Calculate", native(simpleCalculate))
}

// makeNumber converts v as AFMakeNumber does: a number is itself; a text,
// trimmed, its first comma made a period so that a decimal comma reads, is
// read by parseFloat; anything else, and a text that reads as no finite
// number, is no number. The rule is PDF.js's. Acrobat's own, which Adobe does
// not document, is recalled to join the runs of digits of the text with
// periods, which reads the same numbers for a field holding one.
func makeNumber(v value) (float64, bool) {
	switch v := v.(type) {
	case float64:
		return v, true
	case string:
		f := parseFloat(strings.Replace(strings.TrimFunc(v, isSpace), ",", ".", 1))
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	}
	return 0, false
}

// splitFieldList splits a list of field names as AFMakeArrayFromList does: at
// each comma, with the one space after it, if any (the pattern /, ?/).
func splitFieldList(s string) []string {
	parts := strings.Split(s, ",")
	for i := 1; i < len(parts); i++ {
		parts[i] = strings.TrimPrefix(parts[i], " ")
	}
	return parts
}

// simpleCalculate is AFSimple_Calculate(cFunction, cFields): it sets
// event.value to the sum (SUM), the mean (AVG), the product (PRD), the least
// (MIN) or the greatest (MAX) of the values of the fields cFields names. The
// functions are the ones the Acrobat form builder writes for a field's
// "Value is the ... of the following fields" (JavaScript for Acrobat API
// Reference does not list AFSimple_Calculate; its arguments are as Acrobat
// and PDF.js read them).
//
//   - cFields is an array of names, or a text of names separated by commas
//     ([splitFieldList]). A name that designates a non-terminal field stands
//     for its terminal descendants, as Field.getArray lists them.
//   - Each value counts as AFMakeNumber reads it, an empty field or one
//     holding text as 0.
//   - No value at all gives 0. AVG divides by the number of values.
//   - A sum is exact before it rounds once (Math.sumPrecise, as PDF.js sums),
//     and the result rounds to six decimals, as PDF.js rounds it, which keeps
//     the noise of binary fractions (0.1 + 0.2) out of the value.
//
// A name the form does not hold throws, and the field keeps the value the
// document stores. PDF.js skips such a name; Acrobat's AForm.js, as recalled,
// calls getArray on the null getField returns and throws, and a field whose
// script names a field that does not exist is a form the author never
// calculated.
//
// Every name and every terminal field is a step of the run, and every value it
// reads is charged as a read of the field, so a list of a million names, or a
// parent of a million fields, costs what the budget lets it.
func simpleCalculate(ctx context.Context, in *Interpreter, _ value, args []value) (value, error) {
	op, err := in.toString(ctx, arg(args, 0))
	if err != nil {
		return nil, err
	}
	switch op {
	case "SUM", "AVG", "PRD", "MIN", "MAX":
	default:
		return nil, in.throwError("TypeError", "Invalid function in AFSimple_Calculate")
	}
	var names []value
	switch list := arg(args, 1).(type) {
	case string:
		parts := splitFieldList(list)
		if err := in.charge(len(parts) * costElement); err != nil {
			return nil, err
		}
		names = make([]value, 0, len(parts))
		for _, p := range parts {
			names = append(names, p)
		}
	case *object:
		if list.class != classArray {
			return nil, in.throwError("TypeError", "AFSimple_Calculate: cFields is not a list of fields")
		}
		names = list.elems
	default:
		return nil, in.throwError("TypeError", "AFSimple_Calculate: cFields is not a list of fields")
	}

	var sum preciseSum
	product, least, greatest := 1.0, math.Inf(1), math.Inf(-1)
	count := 0
	for _, nv := range names {
		if err := in.step(ctx); err != nil {
			return nil, err
		}
		name, err := in.toString(ctx, nv)
		if err != nil {
			return nil, err
		}
		kids, ok := in.form.lookup(name)
		if !ok {
			return nil, in.throwError("TypeError", fmt.Sprintf("AFSimple_Calculate: no field %q", shorten(name)))
		}
		for _, k := range kids {
			if err := in.step(ctx); err != nil {
				return nil, err
			}
			if !in.form.terminal[k] {
				continue
			}
			v, err := in.fieldValue(k)
			if err != nil {
				return nil, err
			}
			f, _ := makeNumber(v) //nolint:errcheck // A comma-ok read: no number counts as 0.
			sum.add(f)
			if err := in.stepN(ctx, len(sum.partials)); err != nil {
				return nil, err
			}
			product *= f
			least, greatest = math.Min(least, f), math.Max(greatest, f)
			count++
		}
	}

	var r float64
	switch {
	case count == 0:
		r = 0
	case op == "SUM":
		r = sum.result()
	case op == "AVG":
		r = sum.result() / float64(count)
	case op == "PRD":
		r = product
	case op == "MIN":
		r = least
	default:
		r = greatest
	}
	// Math.round(1e6 * r) / 1e6, the product rounded on its own so that no
	// machine fuses it with the addition jsRound makes.
	r = jsRound(float64(1e6*r)) / 1e6
	ev, ok := in.global.props["event"].(*object)
	if !ok {
		return nil, in.throwError("ReferenceError", "event is not defined")
	}
	return undefined, in.setProp(ev, "value", r)
}

// preciseSum adds numbers exactly and rounds once, as Math.sumPrecise does
// (ECMA-262, 21.3.2.34 in the 2026 edition): Shewchuk's algorithm, as
// Python's math.fsum runs it, over non-overlapping partial sums. The partials
// cover disjoint bits of the about 2100 a double spans, so there are at most
// that many, and a few for real values; the caller counts each add as a step
// a partial.
type preciseSum struct {
	partials []float64
	// special holds the sum of the infinities and NaNs added, which take no
	// part in the exact sum.
	special float64
	// overflow records a partial sum of finite numbers past the largest
	// double, which the result then is, with its sign.
	overflow float64
}

// add adds x.
func (s *preciseSum) add(x float64) {
	if math.IsInf(x, 0) || math.IsNaN(x) {
		s.special += x
		return
	}
	i := 0
	for _, y := range s.partials {
		if math.Abs(x) < math.Abs(y) {
			x, y = y, x
		}
		hi := x + y
		if math.IsInf(hi, 0) {
			s.overflow += hi
			s.partials = s.partials[:0]
			return
		}
		lo := y - (hi - x)
		if lo != 0 {
			s.partials[i] = lo
			i++
		}
		x = hi
	}
	s.partials = append(s.partials[:i], x)
}

// result returns the sum, rounded once.
func (s *preciseSum) result() float64 {
	if s.special != 0 || math.IsNaN(s.special) {
		return s.special + s.overflow
	}
	if s.overflow != 0 {
		return s.overflow
	}
	p := s.partials
	n := len(p)
	if n == 0 {
		return 0
	}
	n--
	hi := p[n]
	lo := 0.0
	for n > 0 {
		x := hi
		n--
		y := p[n]
		hi = x + y
		lo = y - (hi - x)
		if lo != 0 {
			break
		}
	}
	// Round half to even across the partials left below: when the rest
	// pulls lo's way, hi + 2*lo decides.
	if n > 0 && (lo < 0 && p[n-1] < 0 || lo > 0 && p[n-1] > 0) {
		y := lo + lo
		x := hi + y
		if y == x-hi {
			hi = x
		}
	}
	return hi
}
