package formcalc

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/dop251/goja/ast"
	"github.com/dop251/goja/parser"
	"github.com/dop251/goja/token"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// MaxMemory is what the scripts of one run may allocate, every value they
// create counted when it is made and never given back. It is an anti-DoS
// guard, not spec-mandated: a script is a program, and without a bound one
// that doubles a string or grows an array exhausts the host's memory within a
// second. A real calculation reads a few fields and writes one number, a few
// kilobytes at most, so 32 MiB is far above any form's.
const MaxMemory = 32 << 20

// MaxScriptLength is the longest script the interpreter runs, in bytes; a
// longer one fails. It is an anti-DoS guard, not spec-mandated: parsing costs
// memory in proportion to the text, and [parseCost] times 64 KiB is 8 MiB of
// the budget. The longest calculation script of the forms surveyed is under
// 5 KB, so 64 KiB leaves more than ten times that.
const MaxScriptLength = 64 << 10

// maxCallDepth bounds how deep script functions call each other, and how
// deeply a value's conversion to text nests. It is an anti-DoS guard, not
// spec-mandated: the interpreter recurses in Go for each call, and no
// recover catches a Go stack overflow. Real scripts call two or three
// functions deep.
const maxCallDepth = 64

// maxNestingDepth bounds how deeply a script's syntax nests, statements and
// expressions together. It is an anti-DoS guard, not spec-mandated: the
// interpreter walks the syntax tree recursively. Real scripts nest less than
// twenty deep.
const maxNestingDepth = 128

// parseCost is what parsing charges [MaxMemory] for each byte of a script,
// before the parser runs: a syntax tree takes many times its text, and the
// interpreter keeps the tree of a script whose functions outlive it. The
// parser was measured to allocate at most 110 bytes a byte of text, on a
// script of nothing but syntax errors, and 70 on valid text.
const parseCost = 128

// pollEvery is how many steps the interpreter takes between two looks at the
// context and the deadline.
const pollEvery = 256

// ErrBudget reports that a run spent its time or its memory budget.
var ErrBudget = errors.New("form calculation budget spent")

// ErrUnsupported reports a script that uses what the interpreter does not run,
// or that is too long or nested too deeply to run.
var ErrUnsupported = errors.New("form calculation script uses an unsupported construct")

var (
	errTime   = fmt.Errorf("%w: time", ErrBudget)
	errMemory = fmt.Errorf("%w: memory", ErrBudget)
)

// ScriptError is the error of a script that threw a value, or that failed the way
// a script error does (a missing variable, a call of a non-function).
type ScriptError struct {
	value value
	// missing is the first name the failed script asked getField for that
	// the form does not hold, "" for none: the null getField returned is the
	// likely cause of the failure, and the thrown error does not name it.
	missing string
}

// Error returns the text of the thrown value, and the name of a field the
// script asked for that the form does not hold. It reads the thrown value's
// own text alone, a text or the name and message an error object holds,
// and never converts the value the way a script would: a conversion runs
// script code, which runs only within the budget of a run. Each text it
// quotes is cut by [warn.Shown], so the error is at most a few kilobytes,
// whatever the script threw.
func (t *ScriptError) Error() string {
	msg := "script threw a value"
	switch v := t.value.(type) {
	case string:
		msg = "script threw " + warn.Shown(v)
	case float64:
		msg = "script threw " + numberToString(v)
	case *object:
		if m, ok := v.props["message"].(string); ok {
			if name, ok := v.props["name"].(string); ok && name != "" {
				msg = "script threw " + warn.Shown(name) + ": " + warn.Shown(m)
			} else {
				msg = "script threw " + warn.Shown(m)
			}
		}
	}
	if t.missing != "" {
		msg += fmt.Sprintf("; the form holds no field %q", t.missing)
	}
	return msg
}

// Interpreter runs calculation scripts one after another over one global
// scope, so a function a document-level script declares serves the
// calculations after it. It is not safe for concurrent use.
type Interpreter struct {
	deadline time.Time
	spent    int64
	steps    uint
	depth    int
	global   *object
	// joining holds the arrays whose conversion to text is under way, which
	// a cyclic array turns into an empty text, as ECMA-262 implementations do.
	joining map[*object]bool

	// form holds the fields getField reads and assignments write.
	form *Form
	// missing is the first name getField was asked for, in the script that
	// runs, that the form does not hold (see [ScriptError]).
	missing string

	stringMethods, numberMethods, booleanMethods, arrayMethods, objectMethods, fieldMethods map[string]*object
}

// New returns an interpreter whose scripts stop at deadline and read and
// write the fields of form. A nil form has no field.
func New(deadline time.Time, form *Form) *Interpreter {
	if form == nil {
		form = NewForm(nil, map[string]string{})
	}
	in := &Interpreter{deadline: deadline, joining: map[*object]bool{}, form: form}
	in.global = &object{props: map[string]value{}}
	in.installLibrary()
	return in
}

// Spent returns the memory the scripts of in have been charged, in bytes.
func (in *Interpreter) Spent() int64 {
	return in.spent
}

// SetEvent gives the scripts a fresh event object, whose value is empty.
func (in *Interpreter) SetEvent() error {
	ev, err := in.newObject()
	if err != nil {
		return err
	}
	if err := in.setProp(ev, "value", ""); err != nil {
		return err
	}
	return in.setProp(in.global, "event", ev)
}

// SetEventTarget gives the event object of [Interpreter.SetEvent] the field
// name as its target, the field whose calculation runs (JavaScript for
// Acrobat API Reference, Event object, Field/Calculate). A name the form does
// not hold leaves the target undefined.
func (in *Interpreter) SetEventTarget(name string) error {
	ev, ok := in.global.props["event"].(*object)
	if !ok {
		return in.throwError("ReferenceError", "event is not defined")
	}
	if _, ok := in.form.lookup(name); !ok {
		return nil
	}
	f, err := in.newField(name)
	if err != nil {
		return err
	}
	return in.setProp(ev, "target", f)
}

// EventValueSet reports whether event.value holds a value a calculation
// sets: not undefined, and not null, which AFMakeNumber returns for an empty
// field. PDF.js leaves the field as it is for both (src/scripting_api/event.js,
// runCalculate).
func (in *Interpreter) EventValueSet() bool {
	ev, ok := in.global.props["event"].(*object)
	if !ok {
		return false
	}
	v, ok := ev.props["value"]
	return ok && !isNullish(v)
}

// EventValue returns event.value converted to text, as String(event.value)
// would.
func (in *Interpreter) EventValue(ctx context.Context) (string, error) {
	ev, ok := in.global.props["event"]
	if !ok {
		return "", in.throwError("ReferenceError", "event is not defined")
	}
	v, err := in.getProperty(ev, "value")
	if err != nil {
		return "", err
	}
	return in.toString(ctx, v)
}

// Run parses and runs one script. It returns nil when the script ends, an
// error wrapping ctx's when ctx is done, [ErrBudget] when the deadline passed
// or the memory budget is spent, and any other error when the script failed:
// it threw, or uses what the interpreter does not run.
func (in *Interpreter) Run(ctx context.Context, src string) error {
	in.missing = ""
	err := in.run(ctx, src)
	if t, ok := errorsAsThrown(err); ok && in.missing != "" {
		t.missing = in.missing
	}
	return err
}

// run is [Interpreter.Run] before the error names a missing field.
func (in *Interpreter) run(ctx context.Context, src string) error {
	if err := in.poll(ctx); err != nil {
		return err
	}
	if len(src) > MaxScriptLength {
		return fmt.Errorf("%w: a script of %d bytes, past %d", ErrUnsupported, len(src), MaxScriptLength)
	}
	if d := bracketDepth(src); d > maxNestingDepth {
		return fmt.Errorf("%w: brackets nested %d deep, past %d", ErrUnsupported, d, maxNestingDepth)
	}
	if err := in.charge(len(src) * parseCost); err != nil {
		return err
	}
	prog, err := parser.ParseFile(nil, "", src, 0)
	if err != nil {
		return &ScriptError{value: "SyntaxError: " + err.Error()}
	}
	if err := checkProgram(prog); err != nil {
		return err
	}
	if err := in.declareVars(nil, prog.DeclarationList); err != nil {
		return err
	}
	sc := &scope{vars: map[string]value{}}
	if err := in.hoistFunctions(sc, prog.Body); err != nil {
		return err
	}
	_, _, err = in.execList(ctx, env{scope: sc, this: in.global}, prog.Body)
	return err
}

// poll returns the error that stops the run once ctx is done or the deadline
// has passed.
func (in *Interpreter) poll(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("running form calculations: %w", err)
	}
	if !time.Now().Before(in.deadline) {
		return errTime
	}
	return nil
}

// step counts one step of a script, and polls every pollEvery steps.
func (in *Interpreter) step(ctx context.Context) error {
	in.steps++
	if in.steps%pollEvery == 0 {
		return in.poll(ctx)
	}
	return nil
}

// stepN counts n steps of a native function at once, and polls when they
// cross a multiple of pollEvery.
func (in *Interpreter) stepN(ctx context.Context, n int) error {
	if n <= 0 {
		return nil
	}
	before := in.steps / pollEvery
	in.steps += uint(n)
	if in.steps/pollEvery != before {
		return in.poll(ctx)
	}
	return nil
}

// charge counts n bytes against [MaxMemory] before they are allocated.
func (in *Interpreter) charge(n int) error {
	if n < 0 || in.spent+int64(n) > MaxMemory {
		in.spent = MaxMemory
		return errMemory
	}
	in.spent += int64(n)
	return nil
}

// Costs charged for the values a script makes, rounded up from what the Go
// runtime allocates for each on a 64-bit platform: an element counts the
// slack and the copies of a slice that grows by doubling, a property its share
// of a growing map.
const (
	costObject   = 128
	costProperty = 128
	costElement  = 48
	costScope    = 128
	costString   = 32
)

// maxElements is the most elements the memory budget lets one array hold.
const maxElements = MaxMemory / costElement

// chargeString charges a text of n bytes.
func (in *Interpreter) chargeString(n int) error {
	if n < 0 || n > MaxMemory {
		return in.charge(-1)
	}
	return in.charge(n + costString)
}

// newObject makes an empty plain object.
func (in *Interpreter) newObject() (*object, error) {
	if err := in.charge(costObject); err != nil {
		return nil, err
	}
	return &object{}, nil
}

// allocArray makes an empty array with room for n elements, charged before
// the room is allocated.
func (in *Interpreter) allocArray(n int) (*object, error) {
	if n < 0 || n > maxElements {
		return nil, in.charge(-1)
	}
	if err := in.charge(costObject + n*costElement); err != nil {
		return nil, err
	}
	return &object{class: classArray, elems: make([]value, 0, n)}, nil
}

// newArray makes an array holding elems, which the caller allocated after
// charging them.
func (in *Interpreter) newArray(elems []value) (*object, error) {
	if err := in.charge(costObject); err != nil {
		return nil, err
	}
	return &object{class: classArray, elems: elems}, nil
}

// throwError returns a thrown error object of the given name.
func (in *Interpreter) throwError(name, message string) error {
	o := &object{props: map[string]value{"name": name, "message": message}, keys: []string{"name", "message"}}
	return &ScriptError{value: o}
}

// setProp sets the own property key of o, charging a new one.
func (in *Interpreter) setProp(o *object, key string, v value) error {
	if o.class == classArray {
		if key == "length" {
			return in.setLength(o, v)
		}
		if i, ok := arrayIndex(key); ok {
			if i < len(o.elems) {
				o.elems[i] = v
				return nil
			}
			grow := i + 1 - len(o.elems)
			if grow > maxElements {
				return in.charge(-1)
			}
			if err := in.charge(grow * costElement); err != nil {
				return err
			}
			for len(o.elems) < i {
				o.elems = append(o.elems, undefined)
			}
			o.elems = append(o.elems, v)
			return nil
		}
	}
	if _, ok := o.props[key]; !ok {
		if err := in.charge(costProperty + len(key)); err != nil {
			return err
		}
		if o.props == nil {
			o.props = map[string]value{}
		}
		o.keys = append(o.keys, key)
	}
	o.props[key] = v
	return nil
}

// setLength sets the length of an array, as assigning it does.
func (in *Interpreter) setLength(o *object, v value) error {
	f, ok := v.(float64)
	if !ok || f < 0 || f != math.Trunc(f) || f >= math.MaxUint32 {
		return in.throwError("RangeError", "Invalid array length")
	}
	if f > float64(maxElements) {
		return in.charge(-1)
	}
	n := int(f) // fits int: at most maxElements, checked above.
	if n <= len(o.elems) {
		clear(o.elems[n:])
		o.elems = o.elems[:n]
		return nil
	}
	if err := in.charge((n - len(o.elems)) * costElement); err != nil {
		return err
	}
	for len(o.elems) < n {
		o.elems = append(o.elems, undefined)
	}
	return nil
}

// deleteProp removes the own property key of o.
func (in *Interpreter) deleteProp(o *object, key string) {
	if o.class == classArray {
		if i, ok := arrayIndex(key); ok {
			if i < len(o.elems) {
				o.elems[i] = undefined
			}
			return
		}
	}
	if _, ok := o.props[key]; !ok {
		return
	}
	delete(o.props, key)
	for i, k := range o.keys {
		if k == key {
			o.keys = append(o.keys[:i], o.keys[i+1:]...)
			break
		}
	}
}

// getProperty reads base[key], base being any value.
func (in *Interpreter) getProperty(base value, key string) (value, error) {
	switch b := base.(type) {
	case undefinedType, nullType:
		return nil, in.throwError("TypeError", fmt.Sprintf("Cannot read property %q of %s", shorten(key), propertyKey(b)))
	case string:
		if key == "length" {
			return float64(utf16Length(b)), nil
		}
		if i, ok := arrayIndex(key); ok {
			if i >= utf16Length(b) {
				return undefined, nil
			}
			s := substring(b, i, i+1)
			return s, in.chargeString(len(s))
		}
		if m, ok := in.stringMethods[key]; ok {
			return m, nil
		}
		return undefined, nil
	case float64:
		if m, ok := in.numberMethods[key]; ok {
			return m, nil
		}
		return undefined, nil
	case bool:
		if m, ok := in.booleanMethods[key]; ok {
			return m, nil
		}
		return undefined, nil
	case *object:
		if b.class == classField {
			return in.fieldProperty(b, key)
		}
		if v, ok := b.get(key); ok {
			return v, nil
		}
		if b.class == classArray {
			if m, ok := in.arrayMethods[key]; ok {
				return m, nil
			}
		}
		if m, ok := in.objectMethods[key]; ok {
			return m, nil
		}
		return undefined, nil
	}
	return undefined, nil
}

// shorten cuts a name quoted in an error message, on a character boundary.
func shorten(s string) string {
	return warn.Shown(s)
}

// scope holds the variables of a function, a block or a script; the global
// scope is the global object, past the last scope.
type scope struct {
	vars   map[string]value
	consts map[string]bool
	parent *scope
	// function marks the scope of a function body, where var declares.
	function bool
}

// env is where code runs: its scope and its this.
type env struct {
	scope *scope
	this  value
}

// lookup returns the variable name.
func (in *Interpreter) lookup(sc *scope, name string) (value, bool) {
	for s := sc; s != nil; s = s.parent {
		if v, ok := s.vars[name]; ok {
			return v, true
		}
	}
	v, ok := in.global.props[name]
	return v, ok
}

// assign sets the variable name, a global one when no scope declares it, as
// a sloppy-mode script does.
func (in *Interpreter) assign(sc *scope, name string, v value) error {
	for s := sc; s != nil; s = s.parent {
		if _, ok := s.vars[name]; ok {
			if s.consts[name] {
				return in.throwError("TypeError", "Assignment to constant variable.")
			}
			s.vars[name] = v
			return nil
		}
	}
	return in.setProp(in.global, name, v)
}

// declare adds the variable name to sc, or to the global object when sc is
// nil, keeping a value it already holds.
func (in *Interpreter) declare(sc *scope, name string) error {
	if sc == nil {
		if _, ok := in.global.props[name]; ok {
			return nil
		}
		return in.setProp(in.global, name, undefined)
	}
	if _, ok := sc.vars[name]; ok {
		return nil
	}
	if err := in.charge(costProperty + len(name)); err != nil {
		return err
	}
	sc.vars[name] = undefined
	return nil
}

// declareVars declares the var names of a function body or a script.
func (in *Interpreter) declareVars(sc *scope, decls []*ast.VariableDeclaration) error {
	for _, d := range decls {
		for _, b := range d.List {
			if id, ok := b.Target.(*ast.Identifier); ok {
				if err := in.declare(sc, id.Name.String()); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// hoistFunctions declares the functions a statement list declares at its own
// level, before the list runs.
func (in *Interpreter) hoistFunctions(sc *scope, list []ast.Statement) error {
	for _, st := range list {
		fd, ok := st.(*ast.FunctionDeclaration)
		if !ok || fd.Function == nil || fd.Function.Name == nil {
			continue
		}
		fn, err := in.makeFunction(fd.Function, sc, nil)
		if err != nil {
			return err
		}
		name := fd.Function.Name.Name.String()
		if sc.function || sc.parent != nil {
			if err := in.charge(costProperty + len(name)); err != nil {
				return err
			}
			sc.vars[name] = fn
			continue
		}
		if err := in.setProp(in.global, name, fn); err != nil {
			return err
		}
	}
	return nil
}

// makeFunction makes the function lit, closing over sc.
func (in *Interpreter) makeFunction(lit *ast.FunctionLiteral, sc *scope, _ value) (*object, error) {
	if err := in.charge(costObject + costScope); err != nil {
		return nil, err
	}
	return &object{class: classFunction, fn: &closure{
		params: paramList(lit.ParameterList),
		body:   lit.Body,
		decls:  lit.DeclarationList,
		source: lit.Source,
		scope:  sc,
	}}, nil
}

// paramList returns the parameters of a function, none for a nil list.
func paramList(p *ast.ParameterList) []*ast.Binding {
	if p == nil {
		return nil
	}
	return p.List
}

// makeArrow makes the arrow function lit, closing over e.
func (in *Interpreter) makeArrow(lit *ast.ArrowFunctionLiteral, e env) (*object, error) {
	if err := in.charge(costObject + costScope); err != nil {
		return nil, err
	}
	return &object{class: classFunction, fn: &closure{
		params: paramList(lit.ParameterList),
		body:   lit.Body,
		decls:  lit.DeclarationList,
		source: lit.Source,
		scope:  e.scope,
		arrow:  true,
		this:   e.this,
	}}, nil
}

// call calls fn with this and args.
func (in *Interpreter) call(ctx context.Context, fn value, this value, args []value) (value, error) {
	o, ok := fn.(*object)
	if !ok || o.class != classFunction {
		return nil, in.throwError("TypeError", "not a function")
	}
	if in.depth >= maxCallDepth {
		return nil, in.throwError("RangeError", "Maximum call stack size exceeded")
	}
	in.depth++
	defer func() { in.depth-- }()
	if o.native != nil {
		return o.native(ctx, in, this, args)
	}
	c := o.fn
	if err := in.charge(costScope + len(c.params)*costProperty); err != nil {
		return nil, err
	}
	sc := &scope{vars: map[string]value{}, parent: c.scope, function: true}
	e := env{scope: sc, this: this}
	if c.arrow {
		e.this = c.this
	} else {
		if _, isUndefined := this.(undefinedType); isUndefined || this == nil {
			e.this = in.global
		}
		arguments, err := in.allocArray(len(args))
		if err != nil {
			return nil, err
		}
		arguments.elems = append(arguments.elems, args...)
		sc.vars["arguments"] = arguments
	}
	for i, p := range c.params {
		id, ok := p.Target.(*ast.Identifier)
		if !ok {
			return nil, ErrUnsupported
		}
		var v value = undefined
		if i < len(args) {
			v = args[i]
		}
		if _, isUndefined := v.(undefinedType); isUndefined && p.Initializer != nil {
			var err error
			if v, err = in.eval(ctx, e, p.Initializer); err != nil {
				return nil, err
			}
		}
		sc.vars[id.Name.String()] = v
	}
	if err := in.declareVars(sc, c.decls); err != nil {
		return nil, err
	}
	switch body := c.body.(type) {
	case *ast.ExpressionBody:
		return in.eval(ctx, e, body.Expression)
	case *ast.BlockStatement:
		if err := in.hoistFunctions(sc, body.List); err != nil {
			return nil, err
		}
		ctl, v, err := in.execList(ctx, e, body.List)
		if err != nil {
			return nil, err
		}
		if ctl == ctlReturn {
			return v, nil
		}
	}
	return undefined, nil
}

// construct runs new fn(args).
func (in *Interpreter) construct(ctx context.Context, fn value, args []value) (value, error) {
	o, ok := fn.(*object)
	if !ok || o.class != classFunction || o.fn != nil && o.fn.arrow {
		return nil, in.throwError("TypeError", "not a constructor")
	}
	if o.native != nil {
		return in.call(ctx, o, constructing{}, args)
	}
	this, err := in.newObject()
	if err != nil {
		return nil, err
	}
	v, err := in.call(ctx, o, this, args)
	if err != nil {
		return nil, err
	}
	if r, ok := v.(*object); ok {
		return r, nil
	}
	return this, nil
}

// constructing is the this a library constructor is called with by new.
type constructing struct{}

// toPrimitive converts v as ECMA-262, 7.1.1 (ToPrimitive) does: an object
// through its valueOf and toString methods, in the order hint asks.
func (in *Interpreter) toPrimitive(ctx context.Context, v value, hintString bool) (value, error) {
	o, ok := v.(*object)
	if !ok {
		return v, nil
	}
	order := [2]string{"valueOf", "toString"}
	if hintString {
		order = [2]string{"toString", "valueOf"}
	}
	for _, name := range order {
		m, err := in.getProperty(o, name)
		if err != nil {
			return nil, err
		}
		if f, ok := m.(*object); ok && f.class == classFunction {
			r, err := in.call(ctx, f, o, nil)
			if err != nil {
				return nil, err
			}
			if _, isObject := r.(*object); !isObject {
				return r, nil
			}
		}
	}
	return nil, in.throwError("TypeError", "Cannot convert object to primitive value")
}

// toString converts v to text, as String(v) does.
func (in *Interpreter) toString(ctx context.Context, v value) (string, error) {
	p, err := in.toPrimitive(ctx, v, true)
	if err != nil {
		return "", err
	}
	switch p := p.(type) {
	case string:
		return p, nil
	case float64:
		s := numberToString(p)
		return s, in.chargeString(len(s))
	}
	return propertyKey(p), nil
}

// toNumber converts v to a number, as Number(v) does.
func (in *Interpreter) toNumber(ctx context.Context, v value) (float64, error) {
	p, err := in.toPrimitive(ctx, v, false)
	if err != nil {
		return 0, err
	}
	switch p := p.(type) {
	case float64:
		return p, nil
	case string:
		return stringToNumber(p), nil
	case bool:
		if p {
			return 1, nil
		}
		return 0, nil
	case nullType:
		return 0, nil
	}
	return math.NaN(), nil
}

// looseEquals compares a and b as == does (ECMA-262, 7.2.15).
func (in *Interpreter) looseEquals(ctx context.Context, a, b value) (bool, error) {
	for range 4 {
		if typeOf(a) == typeOf(b) && !isNullish(a) || isNullish(a) && isNullish(b) {
			return strictEquals(a, b) || isNullish(a) && isNullish(b), nil
		}
		if isNullish(a) || isNullish(b) {
			return false, nil
		}
		switch av := a.(type) {
		case float64:
			if bs, ok := b.(string); ok {
				return av == stringToNumber(bs), nil
			}
		case string:
			if bf, ok := b.(float64); ok {
				return stringToNumber(av) == bf, nil
			}
		}
		if ab, ok := a.(bool); ok {
			a = boolNumber(ab)
			continue
		}
		if bb, ok := b.(bool); ok {
			b = boolNumber(bb)
			continue
		}
		_, aObj := a.(*object)
		_, bObj := b.(*object)
		var err error
		switch {
		case aObj && !bObj:
			a, err = in.toPrimitive(ctx, a, false)
		case bObj && !aObj:
			b, err = in.toPrimitive(ctx, b, false)
		default:
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	return false, nil
}

// isNullish reports whether v is undefined or null.
func isNullish(v value) bool {
	switch v.(type) {
	case undefinedType, nullType:
		return true
	}
	return false
}

// boolNumber converts a boolean to a number.
func boolNumber(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// joinArray converts an array to text, its elements separated by sep.
func (in *Interpreter) joinArray(ctx context.Context, o *object, sep string) (string, error) {
	if in.joining[o] {
		return "", nil
	}
	if in.depth >= maxCallDepth {
		return "", in.throwError("RangeError", "Maximum call stack size exceeded")
	}
	in.depth++
	in.joining[o] = true
	defer func() {
		in.depth--
		delete(in.joining, o)
	}()
	var b strings.Builder
	for i := 0; i < len(o.elems); i++ {
		if err := in.step(ctx); err != nil {
			return "", err
		}
		if i > 0 {
			if err := in.chargeString(len(sep)); err != nil {
				return "", err
			}
			b.WriteString(sep)
		}
		v := o.elems[i]
		if isNullish(v) {
			continue
		}
		s, err := in.toString(ctx, v)
		if err != nil {
			return "", err
		}
		if err := in.chargeString(len(s)); err != nil {
			return "", err
		}
		b.WriteString(s)
	}
	out := b.String()
	return out, in.chargeString(len(out))
}

// concat joins two texts, charging the result.
func (in *Interpreter) concat(a, b string) (string, error) {
	if err := in.chargeString(len(a) + len(b)); err != nil {
		return "", err
	}
	return a + b, nil
}

// errorsAsThrown reports whether err is a script error a catch clause sees.
func errorsAsThrown(err error) (*ScriptError, bool) {
	var t *ScriptError
	if errors.As(err, &t) {
		return t, true
	}
	return nil, false
}

// literalNumber returns the value of a number literal.
func literalNumber(lit *ast.NumberLiteral) (float64, bool) {
	switch v := lit.Value.(type) {
	case float64:
		return v, true
	case int64:
		return float64(v), true
	}
	return 0, false
}

// binaryNumeric applies an arithmetic or bitwise operator to two numbers.
func binaryNumeric(op token.Token, a, b float64) float64 {
	switch op { //nolint:exhaustive // An operator this expression does not take falls through to the code after.
	case token.MINUS:
		return a - b
	case token.MULTIPLY:
		return a * b
	case token.SLASH:
		return a / b
	case token.REMAINDER:
		if math.IsInf(b, 0) && !math.IsInf(a, 0) && !math.IsNaN(a) {
			return a
		}
		return math.Mod(a, b)
	case token.EXPONENT:
		if math.IsNaN(b) || (a == 1 || a == -1) && math.IsInf(b, 0) {
			return math.NaN()
		}
		return detmath.Pow(a, b)
	case token.AND:
		return float64(toInt32(a) & toInt32(b))
	case token.OR:
		return float64(toInt32(a) | toInt32(b))
	case token.EXCLUSIVE_OR:
		return float64(toInt32(a) ^ toInt32(b))
	case token.SHIFT_LEFT:
		return float64(toInt32(a) << (toUint32(b) & 31))
	case token.SHIFT_RIGHT:
		return float64(toInt32(a) >> (toUint32(b) & 31))
	case token.UNSIGNED_SHIFT_RIGHT:
		return float64(toUint32(a) >> (toUint32(b) & 31))
	}
	return math.NaN()
}
