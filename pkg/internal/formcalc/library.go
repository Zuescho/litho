package formcalc

import (
	"context"
	"math"
	"strings"
	"unicode/utf16"

	"github.com/dop251/goja/ftoa"
	"github.com/dop251/goja/token"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"

	"github.com/gotenberg/litho/pkg/internal/detmath"
)

// native makes a library function.
func native(f nativeFunc) *object {
	return &object{class: classFunction, native: f}
}

// arg returns args[i], or undefined past the end.
func arg(args []value, i int) value {
	if i < len(args) {
		return args[i]
	}
	return undefined
}

// installLibrary gives the global object and the methods of each type the
// library a calculation uses. Its own values are not charged: they are the
// same for every run.
func (in *Interpreter) installLibrary() {
	g := in.global
	put := func(name string, v value) {
		g.props[name] = v
		g.keys = append(g.keys, name)
	}
	put("undefined", undefined)
	put("NaN", math.NaN())
	put("Infinity", math.Inf(1))
	// getField returns the field a fully qualified name designates, or null
	// when the form has none (JavaScript for Acrobat API Reference, Doc
	// methods, getField). A script calls it as this.getField, this being the
	// global object, which stands for the document.
	put("getField", native(func(ctx context.Context, in *Interpreter, _ value, args []value) (value, error) {
		if len(args) == 0 {
			return null, nil
		}
		name, err := in.toString(ctx, args[0])
		if err != nil {
			return nil, err
		}
		if _, ok := in.form.lookup(name); !ok {
			if in.missing == "" {
				// A copy of the cut: the name a script built may be long,
				// and the error must not keep it.
				in.missing = strings.Clone(shorten(name))
			}
			return null, nil
		}
		return in.newField(name)
	}))
	in.installAcrobatForms(put)
	put("Number", native(func(ctx context.Context, in *Interpreter, _ value, args []value) (value, error) {
		if len(args) == 0 {
			return 0.0, nil
		}
		return in.toNumber(ctx, args[0])
	}))
	put("String", native(func(ctx context.Context, in *Interpreter, _ value, args []value) (value, error) {
		if len(args) == 0 {
			return "", nil
		}
		return in.toString(ctx, args[0])
	}))
	put("Boolean", native(func(_ context.Context, _ *Interpreter, _ value, args []value) (value, error) {
		return toBoolean(arg(args, 0)), nil
	}))
	put("parseInt", native(func(ctx context.Context, in *Interpreter, _ value, args []value) (value, error) {
		s, err := in.toString(ctx, arg(args, 0))
		if err != nil {
			return nil, err
		}
		r, err := in.toNumber(ctx, arg(args, 1))
		if err != nil {
			return nil, err
		}
		return parseInt(s, int(toInt32(r))), nil
	}))
	put("parseFloat", native(func(ctx context.Context, in *Interpreter, _ value, args []value) (value, error) {
		s, err := in.toString(ctx, arg(args, 0))
		if err != nil {
			return nil, err
		}
		return parseFloat(s), nil
	}))
	put("isNaN", native(func(ctx context.Context, in *Interpreter, _ value, args []value) (value, error) {
		f, err := in.toNumber(ctx, arg(args, 0))
		return math.IsNaN(f), err
	}))
	put("isFinite", native(func(ctx context.Context, in *Interpreter, _ value, args []value) (value, error) {
		f, err := in.toNumber(ctx, arg(args, 0))
		return !math.IsNaN(f) && !math.IsInf(f, 0), err
	}))
	put("Object", native(func(_ context.Context, in *Interpreter, _ value, args []value) (value, error) {
		if o, ok := arg(args, 0).(*object); ok {
			return o, nil
		}
		return in.newObject()
	}))
	put("Array", native(func(ctx context.Context, in *Interpreter, _ value, args []value) (value, error) {
		if len(args) == 1 {
			if f, ok := args[0].(float64); ok {
				if f < 0 || f != math.Trunc(f) || f >= math.MaxUint32 {
					return nil, in.throwError("RangeError", "Invalid array length")
				}
				a, err := in.newArray(nil)
				if err != nil {
					return nil, err
				}
				return a, in.setLength(a, f)
			}
		}
		a, err := in.allocArray(len(args))
		if err != nil {
			return nil, err
		}
		a.elems = append(a.elems, args...)
		return a, nil
	}))
	for _, name := range []string{"Error", "TypeError", "RangeError", "ReferenceError", "SyntaxError"} {
		put(name, native(func(ctx context.Context, in *Interpreter, _ value, args []value) (value, error) {
			msg := ""
			if m := arg(args, 0); !isNullish(m) {
				var err error
				if msg, err = in.toString(ctx, m); err != nil {
					return nil, err
				}
			}
			o, err := in.newObject()
			if err != nil {
				return nil, err
			}
			if err := in.setProp(o, "name", name); err != nil {
				return nil, err
			}
			return o, in.setProp(o, "message", msg)
		}))
	}
	put("Math", in.mathObject())

	in.stringMethods = in.stringLibrary()
	in.numberMethods = map[string]*object{
		"toFixed": native(func(ctx context.Context, in *Interpreter, this value, args []value) (value, error) {
			f, err := in.toNumber(ctx, this)
			if err != nil {
				return nil, err
			}
			d, err := in.toNumber(ctx, arg(args, 0))
			if err != nil {
				return nil, err
			}
			d = toInteger(d)
			if d < 0 || d > 100 {
				return nil, in.throwError("RangeError", "toFixed() digits argument must be between 0 and 100")
			}
			s := numberToFixed(f, int(d)) // fits int: in [0, 100].
			return s, in.chargeString(len(s))
		}),
		"toString": native(func(ctx context.Context, in *Interpreter, this value, args []value) (value, error) {
			f, err := in.toNumber(ctx, this)
			if err != nil {
				return nil, err
			}
			radix := 10.0
			if r := arg(args, 0); !isNullish(r) {
				if radix, err = in.toNumber(ctx, r); err != nil {
					return nil, err
				}
				radix = toInteger(radix)
			}
			if radix < 2 || radix > 36 {
				return nil, in.throwError("RangeError", "toString() radix must be between 2 and 36")
			}
			s := numberToString(f)
			if radix != 10 && !math.IsNaN(f) && !math.IsInf(f, 0) {
				s = ftoa.FToBaseStr(f, int(radix)) // fits int: in [2, 36].
			}
			return s, in.chargeString(len(s))
		}),
		"valueOf": native(func(ctx context.Context, in *Interpreter, this value, _ []value) (value, error) {
			return in.toNumber(ctx, this)
		}),
	}
	in.booleanMethods = map[string]*object{
		"toString": native(func(_ context.Context, _ *Interpreter, this value, _ []value) (value, error) {
			return propertyKey(this), nil
		}),
		"valueOf": native(func(_ context.Context, _ *Interpreter, this value, _ []value) (value, error) {
			return this, nil
		}),
	}
	in.arrayMethods = in.arrayLibrary()
	in.fieldMethods = in.fieldLibrary()
	in.objectMethods = map[string]*object{
		"toString": native(func(ctx context.Context, in *Interpreter, this value, _ []value) (value, error) {
			o, ok := this.(*object)
			if !ok {
				return in.toString(ctx, this)
			}
			switch {
			case o.class == classArray:
				return in.joinArray(ctx, o, ",")
			case o.class == classFunction && o.fn != nil:
				return o.fn.source, nil
			case o.class == classFunction:
				return "function () { [native code] }", nil
			}
			if m, ok := o.props["message"].(string); ok {
				if n, ok := o.props["name"].(string); ok {
					return in.concat(n+": ", m)
				}
			}
			return "[object Object]", nil
		}),
		"valueOf": native(func(_ context.Context, _ *Interpreter, this value, _ []value) (value, error) {
			return this, nil
		}),
		"hasOwnProperty": native(func(ctx context.Context, in *Interpreter, this value, args []value) (value, error) {
			key, err := in.toPropertyKey(ctx, arg(args, 0))
			if err != nil {
				return nil, err
			}
			o, ok := this.(*object)
			if !ok {
				return false, nil
			}
			_, has := o.get(key)
			return has, nil
		}),
	}
}

// mathObject returns the Math object.
func (in *Interpreter) mathObject() *object {
	m := &object{props: map[string]value{}}
	put := func(name string, v value) {
		m.props[name] = v
		m.keys = append(m.keys, name)
	}
	constants := []struct {
		name string
		v    float64
	}{
		{"PI", math.Pi},
		{"E", math.E},
		{"LN2", math.Ln2},
		{"LN10", math.Ln10},
		{"LOG2E", math.Log2E},
		{"LOG10E", math.Log10E},
		{"SQRT2", math.Sqrt2},
		{"SQRT1_2", math.Sqrt2 / 2},
	}
	for _, c := range constants {
		put(c.name, c.v)
	}
	unary := []struct {
		name string
		f    func(float64) float64
	}{
		{"abs", math.Abs},
		{"ceil", math.Ceil},
		{"floor", math.Floor},
		{"trunc", math.Trunc},
		{"sqrt", math.Sqrt},
		{"exp", detmath.Exp},
		{"log", detmath.Log},
		{"sin", detmath.Sin},
		{"cos", detmath.Cos},
		{"tan", detmath.Tan},
		{"atan", detmath.Atan},
		{"asin", detmath.Asin},
		{"acos", detmath.Acos},
		{"round", jsRound},
		{"sign", jsSign},
	}
	for _, u := range unary {
		put(u.name, native(func(ctx context.Context, in *Interpreter, _ value, args []value) (value, error) {
			x, err := in.toNumber(ctx, arg(args, 0))
			return u.f(x), err
		}))
	}
	put("pow", native(func(ctx context.Context, in *Interpreter, _ value, args []value) (value, error) {
		x, err := in.toNumber(ctx, arg(args, 0))
		if err != nil {
			return nil, err
		}
		y, err := in.toNumber(ctx, arg(args, 1))
		return binaryNumeric(token.EXPONENT, x, y), err
	}))
	put("atan2", native(func(ctx context.Context, in *Interpreter, _ value, args []value) (value, error) {
		y, err := in.toNumber(ctx, arg(args, 0))
		if err != nil {
			return nil, err
		}
		x, err := in.toNumber(ctx, arg(args, 1))
		return detmath.Atan2(y, x), err
	}))
	for _, name := range []string{"max", "min"} {
		isMax := name == "max"
		put(name, native(func(ctx context.Context, in *Interpreter, _ value, args []value) (value, error) {
			r := math.Inf(1)
			if isMax {
				r = math.Inf(-1)
			}
			nan := false
			for _, a := range args {
				x, err := in.toNumber(ctx, a)
				if err != nil {
					return nil, err
				}
				switch {
				case math.IsNaN(x):
					nan = true
				case isMax:
					r = math.Max(r, x)
				default:
					r = math.Min(r, x)
				}
			}
			if nan {
				return math.NaN(), nil
			}
			return r, nil
		}))
	}
	return m
}

// jsRound rounds as Math.round does: half up, toward positive infinity.
func jsRound(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) || x == math.Trunc(x) {
		return x
	}
	if x < 0 && x >= -0.5 {
		return math.Copysign(0, -1)
	}
	return math.Floor(x + 0.5)
}

// jsSign returns the sign of x as Math.sign does.
func jsSign(x float64) float64 {
	switch {
	case x > 0:
		return 1
	case x < 0:
		return -1
	}
	return x
}

// thisString converts the this of a string method to text, refusing
// undefined and null as ECMA-262, 22.1.3 does.
func (in *Interpreter) thisString(ctx context.Context, this value) (string, error) {
	if isNullish(this) {
		return "", in.throwError("TypeError", "String.prototype method called on null or undefined")
	}
	return in.toString(ctx, this)
}

// stringLibrary returns the methods of a text.
func (in *Interpreter) stringLibrary() map[string]*object {
	textArg := func(ctx context.Context, in *Interpreter, args []value, i int) (string, error) {
		return in.toString(ctx, arg(args, i))
	}
	numArg := func(ctx context.Context, in *Interpreter, args []value, i int, def float64) (float64, error) {
		v := arg(args, i)
		if _, ok := v.(undefinedType); ok {
			return def, nil
		}
		return in.toNumber(ctx, v)
	}
	lib := map[string]*object{}
	method := func(name string, f func(ctx context.Context, in *Interpreter, s string, args []value) (value, error)) {
		lib[name] = native(func(ctx context.Context, in *Interpreter, this value, args []value) (value, error) {
			s, err := in.thisString(ctx, this)
			if err != nil {
				return nil, err
			}
			return f(ctx, in, s, args)
		})
	}
	charged := func(in *Interpreter, s string) (value, error) {
		return s, in.chargeString(len(s))
	}
	method("toString", func(_ context.Context, _ *Interpreter, s string, _ []value) (value, error) { return s, nil })
	method("valueOf", func(_ context.Context, _ *Interpreter, s string, _ []value) (value, error) { return s, nil })
	method("charAt", func(ctx context.Context, in *Interpreter, s string, args []value) (value, error) {
		i, err := numArg(ctx, in, args, 0, 0)
		if err != nil {
			return nil, err
		}
		i = toInteger(i)
		if i < 0 || i >= float64(utf16Length(s)) {
			return "", nil
		}
		n := int(i) // fits int: below the length of s.
		return charged(in, substring(s, n, n+1))
	})
	method("charCodeAt", func(ctx context.Context, in *Interpreter, s string, args []value) (value, error) {
		i, err := numArg(ctx, in, args, 0, 0)
		if err != nil {
			return nil, err
		}
		i = toInteger(i)
		if i < 0 || i >= float64(utf16Length(s)) {
			return math.NaN(), nil
		}
		n := int(i) // fits int: below the length of s.
		if isASCII(s) {
			return float64(s[n]), nil
		}
		return float64(unitAt(s, n)), nil
	})
	indexOf := func(last bool) func(ctx context.Context, in *Interpreter, s string, args []value) (value, error) {
		return func(ctx context.Context, in *Interpreter, s string, args []value) (value, error) {
			sub, err := textArg(ctx, in, args, 0)
			if err != nil {
				return nil, err
			}
			// The search runs on bytes: UTF-8 is self-synchronising, so a
			// match of bytes is a match of characters, and the offsets
			// convert to and from code units.
			if last {
				i := strings.LastIndex(s, sub)
				if i < 0 {
					return -1.0, nil
				}
				return float64(utf16Length(s[:i])), nil
			}
			from, err := numArg(ctx, in, args, 1, 0)
			if err != nil {
				return nil, err
			}
			start := byteOffset(s, clampIndex(math.Max(toInteger(from), 0), utf16Length(s)))
			i := strings.Index(s[start:], sub)
			if i < 0 {
				return -1.0, nil
			}
			return float64(utf16Length(s[:start+i])), nil
		}
	}
	method("indexOf", indexOf(false))
	method("lastIndexOf", indexOf(true))
	method("includes", func(ctx context.Context, in *Interpreter, s string, args []value) (value, error) {
		sub, err := textArg(ctx, in, args, 0)
		return strings.Contains(s, sub), err
	})
	method("startsWith", func(ctx context.Context, in *Interpreter, s string, args []value) (value, error) {
		sub, err := textArg(ctx, in, args, 0)
		return strings.HasPrefix(s, sub), err
	})
	method("endsWith", func(ctx context.Context, in *Interpreter, s string, args []value) (value, error) {
		sub, err := textArg(ctx, in, args, 0)
		return strings.HasSuffix(s, sub), err
	})
	method("substring", func(ctx context.Context, in *Interpreter, s string, args []value) (value, error) {
		n := utf16Length(s)
		a, err := numArg(ctx, in, args, 0, 0)
		if err != nil {
			return nil, err
		}
		b, err := numArg(ctx, in, args, 1, float64(n))
		if err != nil {
			return nil, err
		}
		from, to := clampIndex(math.Max(toInteger(a), 0), n), clampIndex(math.Max(toInteger(b), 0), n)
		if from > to {
			from, to = to, from
		}
		return charged(in, substring(s, from, to))
	})
	method("slice", func(ctx context.Context, in *Interpreter, s string, args []value) (value, error) {
		n := utf16Length(s)
		a, err := numArg(ctx, in, args, 0, 0)
		if err != nil {
			return nil, err
		}
		b, err := numArg(ctx, in, args, 1, float64(n))
		if err != nil {
			return nil, err
		}
		return charged(in, substring(s, clampIndex(a, n), clampIndex(b, n)))
	})
	method("substr", func(ctx context.Context, in *Interpreter, s string, args []value) (value, error) {
		n := utf16Length(s)
		a, err := numArg(ctx, in, args, 0, 0)
		if err != nil {
			return nil, err
		}
		l, err := numArg(ctx, in, args, 1, float64(n))
		if err != nil {
			return nil, err
		}
		from := clampIndex(a, n)
		to := clampIndex(float64(from)+math.Max(toInteger(l), 0), n)
		return charged(in, substring(s, from, to))
	})
	method("toUpperCase", func(_ context.Context, in *Interpreter, s string, _ []value) (value, error) {
		if err := in.chargeString(5 * len(s)); err != nil {
			return nil, err
		}
		// The full case mapping of Unicode's SpecialCasing, as ECMA-262,
		// 22.1.3.30 asks: ß upper-cases to SS.
		return cases.Upper(language.Und).String(s), nil
	})
	method("toLowerCase", func(_ context.Context, in *Interpreter, s string, _ []value) (value, error) {
		if err := in.chargeString(5 * len(s)); err != nil {
			return nil, err
		}
		return cases.Lower(language.Und).String(s), nil
	})
	method("trim", func(_ context.Context, in *Interpreter, s string, _ []value) (value, error) {
		return strings.TrimFunc(s, isSpace), nil
	})
	method("concat", func(ctx context.Context, in *Interpreter, s string, args []value) (value, error) {
		for _, a := range args {
			t, err := in.toString(ctx, a)
			if err != nil {
				return nil, err
			}
			if s, err = in.concat(s, t); err != nil {
				return nil, err
			}
		}
		return s, nil
	})
	method("repeat", func(ctx context.Context, in *Interpreter, s string, args []value) (value, error) {
		c, err := numArg(ctx, in, args, 0, 0)
		if err != nil {
			return nil, err
		}
		c = toInteger(c)
		if c < 0 || math.IsInf(c, 0) {
			return nil, in.throwError("RangeError", "Invalid count value")
		}
		if s == "" || c == 0 {
			return "", nil
		}
		if c*float64(len(s)) > MaxMemory {
			return nil, in.charge(-1)
		}
		count := int(c) // fits int: count*len(s) is at most MaxMemory, checked above.
		if err := in.chargeString(count * len(s)); err != nil {
			return nil, err
		}
		return strings.Repeat(s, count), nil
	})
	pad := func(start bool) func(ctx context.Context, in *Interpreter, s string, args []value) (value, error) {
		return func(ctx context.Context, in *Interpreter, s string, args []value) (value, error) {
			l, err := numArg(ctx, in, args, 0, 0)
			if err != nil {
				return nil, err
			}
			filler := " "
			if f := arg(args, 1); !isNullish(f) {
				if filler, err = in.toString(ctx, f); err != nil {
					return nil, err
				}
			}
			n := utf16Length(s)
			l = toInteger(l)
			if l <= float64(n) || filler == "" {
				return s, nil
			}
			if l > MaxMemory {
				return nil, in.charge(-1)
			}
			want := int(l) - n // fits int: l is at most MaxMemory, checked above.
			if err := in.chargeString(len(s) + 10*want); err != nil {
				return nil, err
			}
			if err := in.charge(6 * len(filler)); err != nil {
				return nil, err
			}
			fu := utf16.Encode([]rune(filler))
			fill := make([]uint16, 0, want)
			for len(fill) < want {
				fill = append(fill, fu[:min(len(fu), want-len(fill))]...)
			}
			if start {
				return string(utf16.Decode(fill)) + s, nil
			}
			return s + string(utf16.Decode(fill)), nil
		}
	}
	method("padStart", pad(true))
	method("padEnd", pad(false))
	method("split", func(ctx context.Context, in *Interpreter, s string, args []value) (value, error) {
		limit := math.MaxUint32 - 1.0
		if l := arg(args, 1); !isNullish(l) {
			f, err := in.toNumber(ctx, l)
			if err != nil {
				return nil, err
			}
			limit = float64(toUint32(f))
		}
		sepv := arg(args, 0)
		var parts []string
		switch {
		case limit == 0:
		case isNullish(sepv):
			parts = []string{s}
		default:
			sep, err := in.toString(ctx, sepv)
			if err != nil {
				return nil, err
			}
			if sep == "" {
				n := utf16Length(s)
				if err := in.charge(n * (costElement + costString + 4)); err != nil {
					return nil, err
				}
				parts = unitStrings(s)
			} else {
				if err := in.charge(len(s) + (strings.Count(s, sep)+1)*(costElement+costString)); err != nil {
					return nil, err
				}
				parts = strings.Split(s, sep)
			}
		}
		if float64(len(parts)) > limit {
			parts = parts[:int(limit)] // fits int: below len(parts).
		}
		out, err := in.allocArray(len(parts))
		if err != nil {
			return nil, err
		}
		for _, p := range parts {
			out.elems = append(out.elems, p)
		}
		return out, nil
	})
	method("replace", func(ctx context.Context, in *Interpreter, s string, args []value) (value, error) {
		pat, err := textArg(ctx, in, args, 0)
		if err != nil {
			return nil, err
		}
		i := strings.Index(s, pat)
		if i < 0 {
			return s, nil
		}
		before, after := s[:i], s[i+len(pat):]
		if f, ok := arg(args, 1).(*object); ok && f.class == classFunction {
			off := float64(utf16Length(before))
			r, err := in.call(ctx, f, undefined, []value{pat, off, s})
			if err != nil {
				return nil, err
			}
			rep, err := in.toString(ctx, r)
			if err != nil {
				return nil, err
			}
			if err := in.chargeString(len(s) - len(pat) + len(rep)); err != nil {
				return nil, err
			}
			return before + rep + after, nil
		}
		rep, err := textArg(ctx, in, args, 1)
		if err != nil {
			return nil, err
		}
		// The size of the result is charged before the result is built: a
		// short replacement of many $` or $' expands to many copies of the
		// text.
		n := replacedLength(rep, pat, before, after)
		if n > MaxMemory {
			return nil, in.charge(-1)
		}
		if err := in.chargeString(int(n)); err != nil { // fits int: at most MaxMemory, checked above.
			return nil, err
		}
		var b strings.Builder
		b.Grow(int(n)) // fits int: at most MaxMemory, checked above.
		b.WriteString(before)
		expandReplacement(&b, rep, pat, before, after)
		b.WriteString(after)
		return b.String(), nil
	})
	return lib
}

// replacedLength returns the length of before + the expansion of rep (see
// [expandReplacement]) + after, counted in 64 bits: rep and the texts are
// each at most [MaxMemory], so the count cannot overflow.
func replacedLength(rep, match, before, after string) int64 {
	n := int64(len(before)) + int64(len(after))
	for i := 0; i < len(rep); i++ {
		if rep[i] != '$' || i+1 == len(rep) {
			n++
			continue
		}
		switch rep[i+1] {
		case '$':
			n++
		case '&':
			n += int64(len(match))
		case '`':
			n += int64(len(before))
		case '\'':
			n += int64(len(after))
		default:
			n++
			continue
		}
		i++
	}
	return n
}

// expandReplacement writes to b the expansion of the $ patterns of a
// replacement text (ECMA-262, 22.1.3.19.1, GetSubstitution) for a match of
// a text pattern.
func expandReplacement(b *strings.Builder, rep, match, before, after string) {
	for i := 0; i < len(rep); i++ {
		if rep[i] != '$' || i+1 == len(rep) {
			b.WriteByte(rep[i])
			continue
		}
		switch rep[i+1] {
		case '$':
			b.WriteByte('$')
		case '&':
			b.WriteString(match)
		case '`':
			b.WriteString(before)
		case '\'':
			b.WriteString(after)
		default:
			b.WriteByte('$')
			continue
		}
		i++
	}
}

// thisArray returns the array a method was called on.
func (in *Interpreter) thisArray(this value) (*object, error) {
	o, ok := this.(*object)
	if !ok || o.class != classArray {
		return nil, in.throwError("TypeError", "Array.prototype method called on a non-array")
	}
	return o, nil
}

// arrayLibrary returns the methods of an array.
func (in *Interpreter) arrayLibrary() map[string]*object {
	lib := map[string]*object{}
	method := func(name string, f func(ctx context.Context, in *Interpreter, a *object, args []value) (value, error)) {
		lib[name] = native(func(ctx context.Context, in *Interpreter, this value, args []value) (value, error) {
			a, err := in.thisArray(this)
			if err != nil {
				return nil, err
			}
			return f(ctx, in, a, args)
		})
	}
	method("push", func(_ context.Context, in *Interpreter, a *object, args []value) (value, error) {
		if err := in.charge(len(args) * costElement); err != nil {
			return nil, err
		}
		a.elems = append(a.elems, args...)
		return float64(len(a.elems)), nil
	})
	method("pop", func(_ context.Context, _ *Interpreter, a *object, _ []value) (value, error) {
		if len(a.elems) == 0 {
			return undefined, nil
		}
		v := a.elems[len(a.elems)-1]
		a.elems[len(a.elems)-1] = nil
		a.elems = a.elems[:len(a.elems)-1]
		return v, nil
	})
	method("join", func(ctx context.Context, in *Interpreter, a *object, args []value) (value, error) {
		sep := ","
		if s := arg(args, 0); !isNullish(s) {
			var err error
			if sep, err = in.toString(ctx, s); err != nil {
				return nil, err
			}
		}
		return in.joinArray(ctx, a, sep)
	})
	method("toString", func(ctx context.Context, in *Interpreter, a *object, _ []value) (value, error) {
		return in.joinArray(ctx, a, ",")
	})
	method("indexOf", func(ctx context.Context, in *Interpreter, a *object, args []value) (value, error) {
		want := arg(args, 0)
		for i, v := range a.elems {
			if err := in.step(ctx); err != nil {
				return nil, err
			}
			eq, err := in.strictEquals(v, want)
			if err != nil {
				return nil, err
			}
			if eq {
				return float64(i), nil
			}
		}
		return -1.0, nil
	})
	method("slice", func(ctx context.Context, in *Interpreter, a *object, args []value) (value, error) {
		n := len(a.elems)
		from, to := 0, n
		if v := arg(args, 0); !isNullish(v) {
			f, err := in.toNumber(ctx, v)
			if err != nil {
				return nil, err
			}
			from = clampIndex(f, n)
		}
		if v := arg(args, 1); !isNullish(v) {
			f, err := in.toNumber(ctx, v)
			if err != nil {
				return nil, err
			}
			to = clampIndex(f, n)
		}
		if from > to {
			to = from
		}
		out, err := in.allocArray(to - from)
		if err != nil {
			return nil, err
		}
		out.elems = append(out.elems, a.elems[from:to]...)
		return out, nil
	})
	method("concat", func(_ context.Context, in *Interpreter, a *object, args []value) (value, error) {
		n := len(a.elems)
		for _, v := range args {
			if o, ok := v.(*object); ok && o.class == classArray {
				n += len(o.elems)
			} else {
				n++
			}
		}
		out, err := in.allocArray(n)
		if err != nil {
			return nil, err
		}
		out.elems = append(out.elems, a.elems...)
		for _, v := range args {
			if o, ok := v.(*object); ok && o.class == classArray {
				out.elems = append(out.elems, o.elems...)
				continue
			}
			out.elems = append(out.elems, v)
		}
		return out, nil
	})
	return lib
}
