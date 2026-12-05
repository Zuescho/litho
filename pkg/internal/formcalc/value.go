package formcalc

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/dop251/goja/ast"
)

// undefinedType and nullType are the types of the two empty values.
type (
	undefinedType struct{}
	nullType      struct{}
)

var (
	undefined = undefinedType{}
	null      = nullType{}
)

// value is a script value: undefinedType, nullType, bool, float64, string
// (UTF-8 text) or *object.
type value = any

// objectClass tells the kinds of objects apart.
type objectClass uint8

const (
	classPlain objectClass = iota
	classArray
	classFunction
	// classField is a field of the form, as getField hands it out.
	classField
)

// nativeFunc is a function of the library: this is the value it was called
// on, undefined for a plain call.
type nativeFunc func(ctx context.Context, in *Interpreter, this value, args []value) (value, error)

// object is a script object: a plain object, an array or a function. Its own
// properties keep the order they were added in, which for-in and the default
// toString of a script's own object follow.
type object struct {
	class objectClass
	keys  []string
	props map[string]value
	// elems holds the elements of an array.
	elems []value
	// fn is the code of a function the script wrote, native the code of a
	// library function.
	fn     *closure
	native nativeFunc
	// field is the field a field object stands for.
	field *field
}

// closure is a function a script wrote, with the scope it was made in.
type closure struct {
	params []*ast.Binding
	body   ast.ConciseBody
	decls  []*ast.VariableDeclaration
	source string
	scope  *scope
	// arrow functions take this from their scope, and have no arguments.
	arrow bool
	this  value
}

// get returns the own property key of o, or nil when it has none.
func (o *object) get(key string) (value, bool) {
	if o.class == classArray {
		if key == "length" {
			return float64(len(o.elems)), true
		}
		if i, ok := arrayIndex(key); ok {
			if i < len(o.elems) {
				return o.elems[i], true
			}
			return nil, false
		}
	}
	v, ok := o.props[key]
	return v, ok
}

// arrayIndex reports whether key is the canonical text of an array index
// (ECMA-262, 6.1.7), and which.
func arrayIndex(key string) (int, bool) {
	if key == "" || len(key) > 10 || key[0] == '0' && len(key) > 1 {
		return 0, false
	}
	var n int64
	for i := 0; i < len(key); i++ {
		c := key[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int64(c-'0')
	}
	if n >= math.MaxUint32 {
		return 0, false
	}
	// An index past what the memory budget lets an array hold reads as no
	// element and grows no array, whatever its value; capping it keeps it
	// within int on a 32-bit platform.
	return int(min(n, maxElements+1)), true // fits int: at most maxElements+1.
}

// typeOf returns what the typeof operator answers for v.
func typeOf(v value) string {
	switch v := v.(type) {
	case undefinedType:
		return "undefined"
	case nullType:
		return "object"
	case bool:
		return "boolean"
	case float64:
		return "number"
	case string:
		return "string"
	case *object:
		if v.class == classFunction {
			return "function"
		}
	}
	return "object"
}

// toBoolean converts v as ECMA-262, 7.1.2 (ToBoolean) does.
func toBoolean(v value) bool {
	switch v := v.(type) {
	case bool:
		return v
	case float64:
		return v != 0 && !math.IsNaN(v)
	case string:
		return v != ""
	case *object:
		return true
	}
	return false
}

// utf16Length returns the length of s in UTF-16 code units, the length a
// script sees.
func utf16Length(s string) int {
	n := 0
	for i := 0; i < len(s); {
		if s[i] < utf8.RuneSelf {
			n++
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// isASCII reports whether s holds ASCII text alone, whose bytes are its UTF-16
// code units.
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// The helpers below read text by UTF-16 code units, the units a script
// counts, without converting the whole text: a text may be as long as the
// memory budget, and a conversion per call would allocate several times its
// size, uncharged.

// unitsOf returns the UTF-16 code units of r: one, or a surrogate pair.
func unitsOf(r rune) (hi, lo uint16, pair bool) {
	if r < 0x10000 {
		return uint16(r), 0, false //nolint:gosec // A decoded rune is in [0, 0x10000) here.
	}
	h, l := utf16.EncodeRune(r)
	return uint16(h), uint16(l), true //nolint:gosec // Surrogates are in [0xD800, 0xE000).
}

// unitAt returns the code unit at index n of s, n being below its length.
func unitAt(s string, n int) uint16 {
	u := 0
	for _, r := range s {
		hi, lo, pair := unitsOf(r)
		if u == n {
			return hi
		}
		if pair {
			if u+1 == n {
				return lo
			}
			u++
		}
		u++
	}
	return 0
}

// byteOffset returns the offset in bytes of the code unit n of s, n in
// [0, length]; an offset inside a surrogate pair moves to the pair's end.
func byteOffset(s string, n int) int {
	u := 0
	for i, r := range s {
		if u >= n {
			return i
		}
		u++
		if r >= 0x10000 {
			u++
		}
	}
	return len(s)
}

// substring returns the code units [from, to) of s, both in [0, length]. Half
// of a surrogate pair reads as U+FFFD: a text is held as UTF-8, which cannot
// hold a lone surrogate, so two halves taken apart do not join again as they
// do in an engine that holds UTF-16.
func substring(s string, from, to int) string {
	if from >= to {
		return ""
	}
	if isASCII(s) {
		return s[from:to]
	}
	var b strings.Builder
	u := 0
	for _, r := range s {
		if u >= to {
			break
		}
		width := 1
		if r >= 0x10000 {
			width = 2
		}
		switch {
		case u >= from && u+width <= to:
			b.WriteRune(r)
		case u+width > from:
			b.WriteRune(utf8.RuneError)
		}
		u += width
	}
	return b.String()
}

// unitStrings returns each code unit of s as a text of its own, in one pass:
// what split("") yields.
func unitStrings(s string) []string {
	parts := make([]string, 0, len(s))
	for _, r := range s {
		if r >= 0x10000 {
			parts = append(parts, string(utf8.RuneError), string(utf8.RuneError))
			continue
		}
		parts = append(parts, string(r))
	}
	return parts
}

// compareStrings compares a and b by their UTF-16 code units, as the
// relational operators do (ECMA-262, 7.2.13).
func compareStrings(a, b string) int {
	for a != "" && b != "" {
		ra, na := utf8.DecodeRuneInString(a)
		rb, nb := utf8.DecodeRuneInString(b)
		a, b = a[na:], b[nb:]
		if ra == rb {
			continue
		}
		ha, la, _ := unitsOf(ra)
		hb, lb, _ := unitsOf(rb)
		if ha != hb {
			return cmpUnit(ha, hb)
		}
		return cmpUnit(la, lb)
	}
	switch {
	case a != "":
		return 1
	case b != "":
		return -1
	}
	return 0
}

// cmpUnit compares two code units.
func cmpUnit(a, b uint16) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// propertyKey converts a primitive to the key of a property.
func propertyKey(v value) string {
	switch v := v.(type) {
	case string:
		return v
	case float64:
		return numberToString(v)
	case bool:
		return strconv.FormatBool(v)
	case nullType:
		return "null"
	case undefinedType:
		return "undefined"
	}
	return fmt.Sprint(v)
}

// strictEquals compares a and b as === does (ECMA-262, 7.2.16).
func strictEquals(a, b value) bool {
	switch a := a.(type) {
	case undefinedType:
		_, ok := b.(undefinedType)
		return ok
	case nullType:
		_, ok := b.(nullType)
		return ok
	case bool:
		bb, ok := b.(bool)
		return ok && a == bb
	case float64:
		bf, ok := b.(float64)
		return ok && a == bf
	case string:
		bs, ok := b.(string)
		return ok && a == bs
	case *object:
		bo, ok := b.(*object)
		return ok && a == bo
	}
	return false
}
