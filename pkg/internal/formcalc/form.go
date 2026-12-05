package formcalc

import (
	"context"
	"math"
	"slices"
	"sort"
	"strings"
)

// Form is the interactive form the scripts of a run read and write: its
// fields by fully qualified name (ISO 32000-1, 12.7.3.2), and their values.
type Form struct {
	values map[string]string
	// names holds every field name sorted, terminal ones and the ones a
	// value names, so that the terminal fields under a name are one run of it.
	names []string
	// terminal marks the names of terminal fields.
	terminal map[string]bool
}

// NewForm returns the form whose terminal fields are terminals and whose
// fields hold values. A name values holds that is not among terminals names a
// field too: a non-terminal one when another name extends it, a terminal one
// otherwise. The form keeps values: the values scripts assign are written into
// it.
func NewForm(terminals []string, values map[string]string) *Form {
	f := &Form{values: values, terminal: make(map[string]bool, len(terminals))}
	f.names = make([]string, 0, len(terminals)+len(values))
	for _, n := range terminals {
		if !f.terminal[n] {
			f.terminal[n] = true
			f.names = append(f.names, n)
		}
	}
	for n := range values {
		if !f.terminal[n] {
			f.names = append(f.names, n)
		}
	}
	slices.Sort(f.names)
	f.names = slices.Compact(f.names)
	for n := range values {
		if f.terminal[n] {
			continue
		}
		prefix := n + "."
		if i := sort.SearchStrings(f.names, prefix); i == len(f.names) || !strings.HasPrefix(f.names[i], prefix) {
			f.terminal[n] = true
		}
	}
	return f
}

// lookup reports whether name designates a field of the form, and returns
// the run of names the terminal fields it stands for are among: itself when it
// is terminal, every name under it otherwise, of which the terminal ones are
// its terminal descendants, as Acrobat's getArray lists them. A caller skips
// the names that are not terminal, a step each. The slice aliases the form's:
// the lookup costs a binary search, whatever the number of descendants.
func (f *Form) lookup(name string) ([]string, bool) {
	if f.terminal[name] {
		i := sort.SearchStrings(f.names, name)
		return f.names[i : i+1], true
	}
	// Every name that extends name with a "." sorts between name+"." and
	// name+"/", "/" being the byte after ".".
	lo := sort.SearchStrings(f.names, name+".")
	hi := sort.SearchStrings(f.names, name+"/")
	if lo < hi {
		return f.names[lo:hi], true
	}
	_, valued := f.values[name]
	return nil, valued
}

// field is the field a script holds, as getField hands it out.
type field struct {
	name string
}

// newField makes the object a script holds for the field name.
func (in *Interpreter) newField(name string) (*object, error) {
	if err := in.charge(costObject + costString + len(name)); err != nil {
		return nil, err
	}
	return &object{class: classField, field: &field{name: name}}, nil
}

// fieldText returns the text the field name holds, charged as a read.
func (in *Interpreter) fieldText(name string) (string, error) {
	v := in.form.values[name]
	return v, in.chargeString(len(v))
}

// fieldValue returns the value of the field name as a script reads it: a
// number when the text reads as one, the text otherwise. Acrobat documents
// the value of a field as a String or a Number "depending on its format"
// (JavaScript for Acrobat API Reference, Field properties, value); the rule
// is PDF.js's (src/scripting_api/field.js, the value setter): the text,
// trimmed and with its first comma made a period, read by parseFloat when
// Number reads it whole. Text of white space alone stays text, where PDF.js
// makes it NaN.
func (in *Interpreter) fieldValue(name string) (value, error) {
	s, err := in.fieldText(name)
	if err != nil {
		return nil, err
	}
	if f, ok := fieldNumber(s); ok {
		return f, nil
	}
	return s, nil
}

// fieldNumber reads the text of a field as a number by the rule of
// [Interpreter.fieldValue], and reports whether it is one.
func fieldNumber(s string) (float64, bool) {
	t := strings.Replace(strings.TrimFunc(s, isSpace), ",", ".", 1)
	if t == "" || math.IsNaN(stringToNumber(t)) {
		return 0, false
	}
	return parseFloat(t), true
}

// fieldProperty reads the property key of the field object o.
func (in *Interpreter) fieldProperty(o *object, key string) (value, error) {
	switch key {
	case "value":
		return in.fieldValue(o.field.name)
	case "valueAsString":
		return in.fieldText(o.field.name)
	case "name":
		return o.field.name, nil
	case "getArray":
		return in.fieldMethods["getArray"], nil
	}
	if v, ok := o.props[key]; ok {
		return v, nil
	}
	if m, ok := in.objectMethods[key]; ok {
		return m, nil
	}
	return undefined, nil
}

// setFieldValue assigns v to the field object o, as a script assigning its
// value does: the field holds v converted to text.
func (in *Interpreter) setFieldValue(ctx context.Context, o *object, v value) error {
	s, err := in.toString(ctx, v)
	if err != nil {
		return err
	}
	if err := in.chargeString(len(s)); err != nil {
		return err
	}
	in.form.values[o.field.name] = s
	return nil
}

// fieldLibrary returns the methods of a field object.
func (in *Interpreter) fieldLibrary() map[string]*object {
	return map[string]*object{
		// getArray returns the terminal fields a field stands for (JavaScript
		// for Acrobat API Reference, Field methods, getArray).
		"getArray": native(func(ctx context.Context, in *Interpreter, this value, _ []value) (value, error) {
			o, ok := this.(*object)
			if !ok || o.class != classField {
				return nil, in.throwError("TypeError", "getArray called on a non-field")
			}
			kids, _ := in.form.lookup(o.field.name)
			out, err := in.allocArray(len(kids))
			if err != nil {
				return nil, err
			}
			for _, k := range kids {
				if err := in.step(ctx); err != nil {
					return nil, err
				}
				if !in.form.terminal[k] {
					continue
				}
				f, err := in.newField(k)
				if err != nil {
					return nil, err
				}
				out.elems = append(out.elems, f)
			}
			return out, nil
		}),
	}
}
