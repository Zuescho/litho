package compliance

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// unstated stands for an argument value litho cannot state as veraPDF
// does: a violation carrying one has no message.
type unstated struct{}

// withValues sets values as the message argument values of each of vs, and
// returns vs.
func withValues(vs []Violation, values ...any) []Violation {
	for i := range vs {
		vs[i].values = values
	}
	return vs
}

// locatedAt sets where as what each of vs shows of its Context once its
// message is filled, and returns vs. where is the place the violation is,
// in the words and the order of Context, with anything else Context says
// that neither the message nor the rule's description states; it leaves out
// the values the message states. A check calls it only where it knows the
// message states those values as Context writes them: one whose Context
// writes a value in another form, or one the message leaves out, does not.
func locatedAt(vs []Violation, where string) []Violation {
	for i := range vs {
		vs[i].where, vs[i].located = where, true
	}
	return vs
}

// printedAs reports whether a message writes value, one of its arguments,
// as printed, the text a context gives the same value. An empty printed
// text stands for an absent value, which a message writes null, and for the
// empty string, which it writes "".
func printedAs(value any, printed string) bool {
	t, ok := argumentText(value)
	if !ok {
		return false
	}
	return t == printed || printed == "" && (t == "null" || t == `""`)
}

// quotesPlainly reports whether %q writes s as s between quotation marks,
// with no escape: a context that quotes a value with an escape states a text
// the message, which writes the value as it is, does not.
func quotesPlainly(s string) bool {
	return strconv.Quote(s) == `"`+s+`"`
}

// shownContext returns the context a caller reads of v, whose message is
// msg: where alone when a check set it ([locatedAt]) and msg is filled,
// Context otherwise. A context so says only where the violation is once the
// message states what was found there, and keeps what the check found when
// there is no message to state it.
func (v Violation) shownContext(msg string) string {
	if v.located && msg != "" {
		return v.where
	}
	return v.Context
}

// dictionaryValue is a dictionary as a message argument value, which
// veraPDF writes by its entry count alone.
type dictionaryValue struct{ size int }

// directDictValue returns obj as a message argument value: a dictionary
// written in place, or a value [argumentText] refuses for anything else,
// an indirect reference to a dictionary included, which no veraPDF report
// shows.
func directDictValue(obj ast.PdfObject) any {
	if d, ok := obj.(ast.PdfDict); ok {
		return dictionaryValue{size: len(d)}
	}
	return unstated{}
}

// nameEntryValue returns the entry key of d as a message argument value:
// null when absent, the name when it is one written in place, and a value
// [argumentText] refuses otherwise, which no veraPDF report shows.
func nameEntryValue(d ast.PdfDict, key ast.PdfName) any {
	obj, ok := d[key]
	if !ok {
		return nil
	}
	if name, ok := obj.(ast.PdfName); ok {
		return name
	}
	return unstated{}
}

// directNumberValue returns obj as a message argument value when it is a
// number written in place, and a value [argumentText] refuses otherwise.
func directNumberValue(obj ast.PdfObject) any {
	switch v := obj.(type) {
	case ast.PdfInt:
		return int64(v)
	case ast.PdfReal:
		return float64(v)
	}
	return unstated{}
}

// argumentCount returns how many values a message of arguments takes.
func argumentCount(arguments [maxMessageArguments]string) int {
	n := 0
	for n < len(arguments) && arguments[n] != "" {
		n++
	}
	return n
}

// message returns what v failed in the words of its rule's veraPDF profile:
// the rule's message, with the values v carries written in place of %1,
// %2... It returns "" for a rule without a message, and for a rule whose
// message takes values when v does not carry one for each argument, or
// carries one [argumentText] cannot write as veraPDF does: a message never
// shows an unfilled placeholder or a value litho did not find.
func (v Violation) message() string {
	msg, arguments := v.Rule.Message, v.Rule.Arguments
	if msg == "" {
		own, ok := flavourMessages[v.Rule][v.flavour]
		if !ok {
			return ""
		}
		msg, arguments = own.Message, own.Arguments
	}
	n := argumentCount(arguments)
	if n == 0 {
		return msg
	}
	if len(v.values) != n {
		return ""
	}
	texts := make([]string, n)
	for i, x := range v.values {
		t, ok := argumentText(x)
		if !ok {
			return ""
		}
		texts[i] = t
	}
	return fillMessage(msg, texts)
}

// fillMessage writes texts[i] in place of each %<i+1> of msg. A placeholder
// is a percent sign and one digit from 1 to len(texts); any other percent
// sign stays, such as the one of "%PDF-1.n".
func fillMessage(msg string, texts []string) string {
	var b strings.Builder
	for i := 0; i < len(msg); i++ {
		if msg[i] == '%' && i+1 < len(msg) {
			if d := int(msg[i+1]) - '0'; d >= 1 && d <= len(texts) {
				b.WriteString(texts[d-1])
				i++
				continue
			}
		}
		b.WriteByte(msg[i])
	}
	return b.String()
}

// argumentText writes a value of a message argument as veraPDF's reports
// do, and reports false for a value it cannot: veraPDF evaluates each
// argument as a JavaScript expression and prints the result as JavaScript
// does.
//
//   - nil, an absent value, is null.
//   - A bool is true or false.
//   - An integer is written in decimal.
//   - A float64 is written as JavaScript writes a number: no fraction for an
//     integral value, the shortest decimal that reads back otherwise.
//     Exponent forms, NaN and the infinities are refused.
//   - A string is written as it is, and the empty string as "" (two quotation
//     marks). A string that is not valid UTF-8 is refused.
//   - An [ast.PdfName] is written as the string of its bytes, without the
//     solidus.
//   - A dictionary is written as "dictionary(size = n)", n its entry count.
//
// # Corpus evidence
//
//   - verapdf: absent values print null (pdfaid:rev, MarkInfo, Tabs);
//     booleans true and false (containsDifferences); integral reals without
//     a fraction (Real value 60000), others as written (0.399994,
//     277.83203125); names without the solidus (Link, JavaScript); every
//     empty string argument as "" (Keywords, Lang, pdfaid:conformance);
//     a /MarkInfo or /ViewerPreferences dictionary as "dictionary(size =
//     0)" or "dictionary(size = 1)".
func argumentText(x any) (string, bool) {
	switch v := x.(type) {
	case nil:
		return "null", true
	case bool:
		return strconv.FormatBool(v), true
	case int:
		return strconv.Itoa(v), true
	case int64:
		return strconv.FormatInt(v, 10), true
	case float64:
		return numberText(v)
	case string:
		return stringText(v)
	case ast.PdfName:
		return stringText(string(v))
	case dictionaryValue:
		return "dictionary(size = " + strconv.Itoa(v.size) + ")", true
	}
	return "", false
}

// numberText writes f as JavaScript's Number::toString does in the range
// it uses no exponent, from 1e-6 up to 1e21, and refuses the rest.
func numberText(f float64) (string, bool) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "", false
	}
	a := math.Abs(f)
	if a != 0 && (a < 1e-6 || a >= 1e21) {
		return "", false
	}
	if f == 0 {
		return "0", true
	}
	return strconv.FormatFloat(f, 'f', -1, 64), true
}

// stringText writes s as veraPDF prints a string value.
func stringText(s string) (string, bool) {
	if !utf8.ValidString(s) {
		return "", false
	}
	if s == "" {
		return `""`, true
	}
	return s, true
}
