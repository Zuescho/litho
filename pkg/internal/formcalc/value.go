package formcalc

import (
	"context"
	"fmt"
	"math"
	"strconv"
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

// units returns the UTF-16 code units of s.
func units(s string) []uint16 {
	return utf16.Encode([]rune(s))
}

// fromUnits returns the text of UTF-16 code units, a lone surrogate replaced.
func fromUnits(u []uint16) string {
	return string(utf16.Decode(u))
}

// substring returns the code units [from, to) of s, both in [0, length].
func substring(s string, from, to int) string {
	if from >= to {
		return ""
	}
	if isASCII(s) {
		return s[from:to]
	}
	return fromUnits(units(s)[from:to])
}

// compareStrings compares a and b by their UTF-16 code units, as the
// relational operators do (ECMA-262, 7.2.13).
func compareStrings(a, b string) int {
	if isASCII(a) && isASCII(b) {
		switch {
		case a < b:
			return -1
		case a > b:
			return 1
		}
		return 0
	}
	ua, ub := units(a), units(b)
	for i := 0; i < len(ua) && i < len(ub); i++ {
		if ua[i] != ub[i] {
			if ua[i] < ub[i] {
				return -1
			}
			return 1
		}
	}
	return len(ua) - len(ub)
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
