package formcalc

import (
	"context"

	"github.com/dop251/goja/ast"
	"github.com/dop251/goja/token"
)

// control is how a statement completes.
type control uint8

const (
	ctlNormal control = iota
	ctlReturn
	ctlBreak
	ctlContinue
)

// execList runs a list of statements.
func (in *Interpreter) execList(ctx context.Context, e env, list []ast.Statement) (control, value, error) {
	for _, st := range list {
		ctl, v, err := in.exec(ctx, e, st)
		if err != nil || ctl != ctlNormal {
			return ctl, v, err
		}
	}
	return ctlNormal, nil, nil
}

// blockScope returns the scope a block runs in: a new one when it declares
// with let, const or function, e's otherwise.
func (in *Interpreter) blockScope(e env, list []ast.Statement) (env, error) {
	for _, st := range list {
		switch st.(type) {
		case *ast.LexicalDeclaration, *ast.FunctionDeclaration:
			if err := in.charge(costScope); err != nil {
				return e, err
			}
			inner := e
			inner.scope = &scope{vars: map[string]value{}, parent: e.scope}
			return inner, in.hoistFunctions(inner.scope, list)
		}
	}
	return e, nil
}

// exec runs one statement.
func (in *Interpreter) exec(ctx context.Context, e env, st ast.Statement) (control, value, error) {
	if err := in.step(ctx); err != nil {
		return ctlNormal, nil, err
	}
	switch s := st.(type) {
	case *ast.ExpressionStatement:
		_, err := in.eval(ctx, e, s.Expression)
		return ctlNormal, nil, err
	case *ast.VariableStatement:
		return ctlNormal, nil, in.bindAll(ctx, e, s.List, false, false)
	case *ast.LexicalDeclaration:
		return ctlNormal, nil, in.bindAll(ctx, e, s.List, true, s.Token == token.CONST)
	case *ast.FunctionDeclaration, *ast.EmptyStatement:
		return ctlNormal, nil, nil
	case *ast.BlockStatement:
		inner, err := in.blockScope(e, s.List)
		if err != nil {
			return ctlNormal, nil, err
		}
		return in.execList(ctx, inner, s.List)
	case *ast.IfStatement:
		test, err := in.eval(ctx, e, s.Test)
		if err != nil {
			return ctlNormal, nil, err
		}
		if toBoolean(test) {
			return in.exec(ctx, e, s.Consequent)
		}
		if s.Alternate != nil {
			return in.exec(ctx, e, s.Alternate)
		}
		return ctlNormal, nil, nil
	case *ast.ForStatement:
		return in.execFor(ctx, e, s)
	case *ast.ForInStatement:
		return in.execForIn(ctx, e, s.Into, s.Source, s.Body, false)
	case *ast.ForOfStatement:
		return in.execForIn(ctx, e, s.Into, s.Source, s.Body, true)
	case *ast.WhileStatement:
		for {
			test, err := in.eval(ctx, e, s.Test)
			if err != nil || !toBoolean(test) {
				return ctlNormal, nil, err
			}
			ctl, v, err := in.exec(ctx, e, s.Body)
			if done, rctl, rv, rerr := loopControl(ctl, v, err); done {
				return rctl, rv, rerr
			}
		}
	case *ast.DoWhileStatement:
		for {
			ctl, v, err := in.exec(ctx, e, s.Body)
			if done, rctl, rv, rerr := loopControl(ctl, v, err); done {
				return rctl, rv, rerr
			}
			test, err := in.eval(ctx, e, s.Test)
			if err != nil || !toBoolean(test) {
				return ctlNormal, nil, err
			}
		}
	case *ast.BranchStatement:
		if s.Token == token.CONTINUE {
			return ctlContinue, nil, nil
		}
		return ctlBreak, nil, nil
	case *ast.ReturnStatement:
		if s.Argument == nil {
			return ctlReturn, undefined, nil
		}
		v, err := in.eval(ctx, e, s.Argument)
		return ctlReturn, v, err
	case *ast.ThrowStatement:
		v, err := in.eval(ctx, e, s.Argument)
		if err != nil {
			return ctlNormal, nil, err
		}
		return ctlNormal, nil, &ScriptError{value: v}
	case *ast.TryStatement:
		return in.execTry(ctx, e, s)
	case *ast.SwitchStatement:
		return in.execSwitch(ctx, e, s)
	}
	return ctlNormal, nil, ErrUnsupported
}

// loopControl decides what a loop does after its body completed with ctl:
// done reports that the loop ends, with what it returns.
func loopControl(ctl control, v value, err error) (done bool, _ control, _ value, _ error) {
	switch {
	case err != nil:
		return true, ctlNormal, nil, err
	case ctl == ctlBreak:
		return true, ctlNormal, nil, nil
	case ctl == ctlReturn:
		return true, ctlReturn, v, nil
	}
	return false, ctlNormal, nil, nil
}

// bindAll runs the bindings of a declaration: var ones assign the variables
// hoisting declared, let and const ones declare in e's scope.
func (in *Interpreter) bindAll(ctx context.Context, e env, list []*ast.Binding, lexical, constant bool) error {
	for _, b := range list {
		id, ok := b.Target.(*ast.Identifier)
		if !ok {
			return ErrUnsupported
		}
		name := id.Name.String()
		var v value = undefined
		if b.Initializer != nil {
			var err error
			if v, err = in.eval(ctx, e, b.Initializer); err != nil {
				return err
			}
		} else if !lexical {
			continue
		}
		if !lexical {
			if err := in.assign(e.scope, name, v); err != nil {
				return err
			}
			continue
		}
		if err := in.charge(costProperty + len(name)); err != nil {
			return err
		}
		e.scope.vars[name] = v
		if constant {
			if e.scope.consts == nil {
				e.scope.consts = map[string]bool{}
			}
			e.scope.consts[name] = true
		}
	}
	return nil
}

// execFor runs a for statement.
func (in *Interpreter) execFor(ctx context.Context, e env, s *ast.ForStatement) (control, value, error) {
	switch init := s.Initializer.(type) {
	case nil:
	case *ast.ForLoopInitializerExpression:
		if _, err := in.eval(ctx, e, init.Expression); err != nil {
			return ctlNormal, nil, err
		}
	case *ast.ForLoopInitializerVarDeclList:
		if err := in.bindAll(ctx, e, init.List, false, false); err != nil {
			return ctlNormal, nil, err
		}
	case *ast.ForLoopInitializerLexicalDecl:
		if err := in.charge(costScope); err != nil {
			return ctlNormal, nil, err
		}
		e.scope = &scope{vars: map[string]value{}, parent: e.scope}
		decl := init.LexicalDeclaration
		if err := in.bindAll(ctx, e, decl.List, true, decl.Token == token.CONST); err != nil {
			return ctlNormal, nil, err
		}
	default:
		return ctlNormal, nil, ErrUnsupported
	}
	for {
		if s.Test != nil {
			test, err := in.eval(ctx, e, s.Test)
			if err != nil || !toBoolean(test) {
				return ctlNormal, nil, err
			}
		}
		ctl, v, err := in.exec(ctx, e, s.Body)
		if done, rctl, rv, rerr := loopControl(ctl, v, err); done {
			return rctl, rv, rerr
		}
		if s.Update != nil {
			if _, err := in.eval(ctx, e, s.Update); err != nil {
				return ctlNormal, nil, err
			}
		}
		if err := in.step(ctx); err != nil {
			return ctlNormal, nil, err
		}
	}
}

// execForIn runs a for-in statement, over the keys of source, or with of, a
// for-of statement over the elements of an array or the characters of a text.
func (in *Interpreter) execForIn(ctx context.Context, e env, into ast.ForInto, source ast.Expression, body ast.Statement, of bool) (control, value, error) {
	src, err := in.eval(ctx, e, source)
	if err != nil {
		return ctlNormal, nil, err
	}
	items, err := in.iterationItems(src, of)
	if err != nil {
		return ctlNormal, nil, err
	}
	loop := e
	if d, ok := into.(*ast.ForDeclaration); ok {
		if err := in.charge(costScope); err != nil {
			return ctlNormal, nil, err
		}
		loop.scope = &scope{vars: map[string]value{}, parent: e.scope}
		if _, ok := d.Target.(*ast.Identifier); !ok {
			return ctlNormal, nil, ErrUnsupported
		}
	}
	for _, item := range items {
		if err := in.step(ctx); err != nil {
			return ctlNormal, nil, err
		}
		switch t := into.(type) {
		case *ast.ForIntoVar:
			id, ok := t.Binding.Target.(*ast.Identifier)
			if !ok {
				return ctlNormal, nil, ErrUnsupported
			}
			err = in.assign(loop.scope, id.Name.String(), item)
		case *ast.ForDeclaration:
			id, _ := t.Target.(*ast.Identifier) //nolint:errcheck // A type assertion, checked before the loop.
			loop.scope.vars[id.Name.String()] = item
		case *ast.ForIntoExpression:
			err = in.assignTo(ctx, loop, t.Expression, item)
		default:
			err = ErrUnsupported
		}
		if err != nil {
			return ctlNormal, nil, err
		}
		ctl, v, err := in.exec(ctx, loop, body)
		if done, rctl, rv, rerr := loopControl(ctl, v, err); done {
			return rctl, rv, rerr
		}
	}
	return ctlNormal, nil, nil
}

// iterationItems returns what a for-in loop visits in v, its keys, or with
// of, what a for-of loop visits, its elements.
func (in *Interpreter) iterationItems(v value, of bool) ([]value, error) {
	switch v := v.(type) {
	case string:
		n := utf16Length(v)
		if err := in.charge(n * (costElement + costString)); err != nil {
			return nil, err
		}
		items := make([]value, 0, n)
		if of {
			// A for-of loop visits a text by code points (ECMA-262,
			// 22.1.5.1), a surrogate pair as one.
			for _, r := range v {
				items = append(items, string(r))
			}
			return items, nil
		}
		for i := range n {
			items = append(items, numberToString(float64(i)))
		}
		return items, nil
	case *object:
		if of {
			if v.class != classArray {
				return nil, in.throwError("TypeError", "object is not iterable")
			}
			if err := in.charge(len(v.elems) * costElement); err != nil {
				return nil, err
			}
			return append([]value(nil), v.elems...), nil
		}
		if err := in.charge((len(v.elems) + len(v.keys)) * (costElement + costString)); err != nil {
			return nil, err
		}
		items := make([]value, 0, len(v.elems)+len(v.keys))
		for i := range v.elems {
			items = append(items, numberToString(float64(i)))
		}
		for _, k := range v.keys {
			items = append(items, k)
		}
		return items, nil
	case undefinedType, nullType:
		if of {
			return nil, in.throwError("TypeError", "value is not iterable")
		}
	}
	return nil, nil
}

// execTry runs a try statement. Only a script error reaches the catch clause:
// a done context or a spent budget ends the run, finally clauses unrun.
func (in *Interpreter) execTry(ctx context.Context, e env, s *ast.TryStatement) (control, value, error) {
	ctl, v, err := in.exec(ctx, e, s.Body)
	if err != nil && s.Catch != nil {
		thrown, ok := errorsAsThrown(err)
		if !ok {
			return ctlNormal, nil, err
		}
		inner := e
		if err := in.charge(costScope); err != nil {
			return ctlNormal, nil, err
		}
		inner.scope = &scope{vars: map[string]value{}, parent: e.scope}
		if id, ok := s.Catch.Parameter.(*ast.Identifier); ok {
			inner.scope.vars[id.Name.String()] = thrown.value
		}
		ctl, v, err = in.exec(ctx, inner, s.Catch.Body)
	}
	if err != nil {
		if _, ok := errorsAsThrown(err); !ok {
			return ctlNormal, nil, err
		}
	}
	if s.Finally != nil {
		fctl, fv, ferr := in.exec(ctx, e, s.Finally)
		if ferr != nil || fctl != ctlNormal {
			return fctl, fv, ferr
		}
	}
	return ctl, v, err
}

// execSwitch runs a switch statement.
func (in *Interpreter) execSwitch(ctx context.Context, e env, s *ast.SwitchStatement) (control, value, error) {
	d, err := in.eval(ctx, e, s.Discriminant)
	if err != nil {
		return ctlNormal, nil, err
	}
	start := -1
	for i, c := range s.Body {
		if c.Test == nil {
			continue
		}
		t, err := in.eval(ctx, e, c.Test)
		if err != nil {
			return ctlNormal, nil, err
		}
		eq, err := in.strictEquals(d, t)
		if err != nil {
			return ctlNormal, nil, err
		}
		if eq {
			start = i
			break
		}
	}
	if start < 0 {
		start = s.Default
	}
	if start < 0 {
		return ctlNormal, nil, nil
	}
	for _, c := range s.Body[start:] {
		ctl, v, err := in.execList(ctx, e, c.Consequent)
		if err != nil {
			return ctlNormal, nil, err
		}
		switch ctl { //nolint:exhaustive // A normal completion runs the next case.
		case ctlBreak:
			return ctlNormal, nil, nil
		case ctlReturn, ctlContinue:
			return ctl, v, nil
		}
	}
	return ctlNormal, nil, nil
}
