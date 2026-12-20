package formcalc

import (
	"context"
	"math"

	"github.com/dop251/goja/ast"
	"github.com/dop251/goja/token"
)

// eval evaluates one expression.
func (in *Interpreter) eval(ctx context.Context, e env, x ast.Expression) (value, error) {
	if err := in.step(ctx); err != nil {
		return nil, err
	}
	switch x := x.(type) {
	case *ast.NumberLiteral:
		f, ok := literalNumber(x)
		if !ok {
			return nil, ErrUnsupported
		}
		return f, nil
	case *ast.StringLiteral:
		s := x.Value.String()
		return s, in.chargeString(len(s))
	case *ast.BooleanLiteral:
		return x.Value, nil
	case *ast.NullLiteral:
		return null, nil
	case *ast.TemplateLiteral:
		return in.evalTemplate(ctx, e, x)
	case *ast.Identifier:
		name := x.Name.String()
		v, ok := in.lookup(e.scope, name)
		if !ok {
			return nil, in.throwError("ReferenceError", shorten(name)+" is not defined")
		}
		return v, nil
	case *ast.ThisExpression:
		return e.this, nil
	case *ast.ArrayLiteral:
		if err := in.charge(len(x.Value) * costElement); err != nil {
			return nil, err
		}
		elems := make([]value, 0, len(x.Value))
		for _, item := range x.Value {
			if item == nil {
				elems = append(elems, undefined)
				continue
			}
			v, err := in.eval(ctx, e, item)
			if err != nil {
				return nil, err
			}
			elems = append(elems, v)
		}
		return in.newArray(elems)
	case *ast.ObjectLiteral:
		return in.evalObject(ctx, e, x)
	case *ast.FunctionLiteral:
		return in.makeFunction(x, e.scope, nil)
	case *ast.ArrowFunctionLiteral:
		return in.makeArrow(x, e)
	case *ast.DotExpression:
		base, err := in.eval(ctx, e, x.Left)
		if err != nil {
			return nil, err
		}
		return in.getProperty(base, x.Identifier.Name.String())
	case *ast.BracketExpression:
		base, key, err := in.evalMember(ctx, e, x.Left, x.Member)
		if err != nil {
			return nil, err
		}
		return in.getProperty(base, key)
	case *ast.CallExpression:
		return in.evalCall(ctx, e, x)
	case *ast.NewExpression:
		callee, err := in.eval(ctx, e, x.Callee)
		if err != nil {
			return nil, err
		}
		args, err := in.evalArgs(ctx, e, x.ArgumentList)
		if err != nil {
			return nil, err
		}
		return in.construct(ctx, callee, args)
	case *ast.AssignExpression:
		return in.evalAssign(ctx, e, x)
	case *ast.UnaryExpression:
		return in.evalUnary(ctx, e, x)
	case *ast.BinaryExpression:
		return in.evalBinary(ctx, e, x)
	case *ast.ConditionalExpression:
		test, err := in.eval(ctx, e, x.Test)
		if err != nil {
			return nil, err
		}
		if toBoolean(test) {
			return in.eval(ctx, e, x.Consequent)
		}
		return in.eval(ctx, e, x.Alternate)
	case *ast.SequenceExpression:
		var last value = undefined
		for _, item := range x.Sequence {
			v, err := in.eval(ctx, e, item)
			if err != nil {
				return nil, err
			}
			last = v
		}
		return last, nil
	}
	return nil, ErrUnsupported
}

// evalMember evaluates the base and the key of base[member].
func (in *Interpreter) evalMember(ctx context.Context, e env, left, member ast.Expression) (value, string, error) {
	base, err := in.eval(ctx, e, left)
	if err != nil {
		return nil, "", err
	}
	k, err := in.eval(ctx, e, member)
	if err != nil {
		return nil, "", err
	}
	key, err := in.toPropertyKey(ctx, k)
	return base, key, err
}

// toPropertyKey converts a value to the key of a property.
func (in *Interpreter) toPropertyKey(ctx context.Context, v value) (string, error) {
	if _, ok := v.(*object); ok {
		return in.toString(ctx, v)
	}
	key := propertyKey(v)
	if _, ok := v.(float64); ok {
		return key, in.chargeString(len(key))
	}
	// A key is hashed whole to find its property.
	return key, in.scan(len(key))
}

// evalArgs evaluates the arguments of a call.
func (in *Interpreter) evalArgs(ctx context.Context, e env, list []ast.Expression) ([]value, error) {
	if err := in.charge(len(list) * costElement); err != nil {
		return nil, err
	}
	args := make([]value, 0, len(list))
	for _, a := range list {
		v, err := in.eval(ctx, e, a)
		if err != nil {
			return nil, err
		}
		args = append(args, v)
	}
	return args, nil
}

// evalCall evaluates a call: a method call passes its base as this.
func (in *Interpreter) evalCall(ctx context.Context, e env, x *ast.CallExpression) (value, error) {
	var fn value
	var this value = undefined
	var err error
	// callee names the function in the error of a call of a non-function,
	// which a viewer's method litho does not provide (this.resetForm) is.
	callee := ""
	switch c := x.Callee.(type) {
	case *ast.DotExpression:
		if this, err = in.eval(ctx, e, c.Left); err != nil {
			return nil, err
		}
		callee = c.Identifier.Name.String()
		fn, err = in.getProperty(this, callee)
	case *ast.BracketExpression:
		if this, callee, err = in.evalMember(ctx, e, c.Left, c.Member); err != nil {
			return nil, err
		}
		fn, err = in.getProperty(this, callee)
	case *ast.Identifier:
		callee = c.Name.String()
		fn, err = in.eval(ctx, e, x.Callee)
	default:
		fn, err = in.eval(ctx, e, x.Callee)
	}
	if err != nil {
		return nil, err
	}
	args, err := in.evalArgs(ctx, e, x.ArgumentList)
	if err != nil {
		return nil, err
	}
	if o, ok := fn.(*object); callee != "" && (!ok || o.class != classFunction) {
		return nil, in.throwError("TypeError", shorten(callee)+" is not a function")
	}
	return in.call(ctx, fn, this, args)
}

// evalObject evaluates an object literal.
func (in *Interpreter) evalObject(ctx context.Context, e env, x *ast.ObjectLiteral) (value, error) {
	o, err := in.newObject()
	if err != nil {
		return nil, err
	}
	for _, p := range x.Value {
		var key string
		var v value
		switch p := p.(type) {
		case *ast.PropertyShort:
			key = p.Name.Name.String()
			if v, err = in.eval(ctx, e, &p.Name); err != nil {
				return nil, err
			}
		case *ast.PropertyKeyed:
			if p.Computed {
				k, err := in.eval(ctx, e, p.Key)
				if err != nil {
					return nil, err
				}
				if key, err = in.toPropertyKey(ctx, k); err != nil {
					return nil, err
				}
			} else {
				switch k := p.Key.(type) {
				case *ast.StringLiteral:
					key = k.Value.String()
				case *ast.NumberLiteral:
					f, _ := literalNumber(k) //nolint:errcheck // A comma-ok read: checkProgram refused a BigInt key.
					key = numberToString(f)
				case *ast.Identifier:
					key = k.Name.String()
				default:
					return nil, ErrUnsupported
				}
			}
			if v, err = in.eval(ctx, e, p.Value); err != nil {
				return nil, err
			}
		default:
			return nil, ErrUnsupported
		}
		if err := in.setProp(o, key, v); err != nil {
			return nil, err
		}
	}
	return o, nil
}

// evalTemplate evaluates an untagged template literal.
func (in *Interpreter) evalTemplate(ctx context.Context, e env, x *ast.TemplateLiteral) (value, error) {
	out := ""
	for i, el := range x.Elements {
		var err error
		if out, err = in.concat(out, el.Parsed.String()); err != nil {
			return nil, err
		}
		if i < len(x.Expressions) {
			v, err := in.eval(ctx, e, x.Expressions[i])
			if err != nil {
				return nil, err
			}
			s, err := in.toString(ctx, v)
			if err != nil {
				return nil, err
			}
			if out, err = in.concat(out, s); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// reference is where an assignment writes: a variable, or a property of a
// base value.
type reference struct {
	name string
	base value
	key  string
	prop bool
}

// resolve evaluates the target of an assignment or an update.
func (in *Interpreter) resolve(ctx context.Context, e env, x ast.Expression) (reference, error) {
	switch t := x.(type) {
	case *ast.Identifier:
		return reference{name: t.Name.String()}, nil
	case *ast.DotExpression:
		base, err := in.eval(ctx, e, t.Left)
		return reference{base: base, key: t.Identifier.Name.String(), prop: true}, err
	case *ast.BracketExpression:
		base, key, err := in.evalMember(ctx, e, t.Left, t.Member)
		return reference{base: base, key: key, prop: true}, err
	}
	return reference{}, ErrUnsupported
}

// read returns the value at ref.
func (in *Interpreter) read(e env, ref reference) (value, error) {
	if ref.prop {
		return in.getProperty(ref.base, ref.key)
	}
	v, ok := in.lookup(e.scope, ref.name)
	if !ok {
		return nil, in.throwError("ReferenceError", shorten(ref.name)+" is not defined")
	}
	return v, nil
}

// write stores v at ref.
func (in *Interpreter) write(ctx context.Context, e env, ref reference, v value) error {
	if !ref.prop {
		return in.assign(e.scope, ref.name, v)
	}
	switch b := ref.base.(type) {
	case *object:
		if b.class == classField && ref.key == "value" {
			return in.setFieldValue(ctx, b, v)
		}
		return in.setProp(b, ref.key, v)
	case undefinedType, nullType:
		return in.throwError("TypeError", "Cannot set property "+shorten(ref.key)+" of "+propertyKey(b))
	}
	// A property set on a primitive is lost, as in a sloppy-mode script.
	return nil
}

// assignTo assigns v to the target x.
func (in *Interpreter) assignTo(ctx context.Context, e env, x ast.Expression, v value) error {
	ref, err := in.resolve(ctx, e, x)
	if err != nil {
		return err
	}
	return in.write(ctx, e, ref, v)
}

// evalAssign evaluates an assignment, plain or compound.
func (in *Interpreter) evalAssign(ctx context.Context, e env, x *ast.AssignExpression) (value, error) {
	ref, err := in.resolve(ctx, e, x.Left)
	if err != nil {
		return nil, err
	}
	var v value
	switch x.Operator { //nolint:exhaustive // An operator this expression does not take falls through to the code after.
	case token.ASSIGN:
		if v, err = in.eval(ctx, e, x.Right); err != nil {
			return nil, err
		}
	case token.LOGICAL_AND, token.LOGICAL_OR, token.COALESCE:
		cur, err := in.read(e, ref)
		if err != nil {
			return nil, err
		}
		keep := toBoolean(cur)
		switch x.Operator { //nolint:exhaustive // An operator this expression does not take falls through to the code after.
		case token.LOGICAL_AND:
			keep = !keep
		case token.COALESCE:
			keep = !isNullish(cur)
		}
		if keep {
			return cur, nil
		}
		if v, err = in.eval(ctx, e, x.Right); err != nil {
			return nil, err
		}
	default:
		cur, err := in.read(e, ref)
		if err != nil {
			return nil, err
		}
		right, err := in.eval(ctx, e, x.Right)
		if err != nil {
			return nil, err
		}
		if v, err = in.binary(ctx, x.Operator, cur, right); err != nil {
			return nil, err
		}
	}
	return v, in.write(ctx, e, ref, v)
}

// evalUnary evaluates a unary operator, increments and decrements included.
func (in *Interpreter) evalUnary(ctx context.Context, e env, x *ast.UnaryExpression) (value, error) {
	switch x.Operator { //nolint:exhaustive // An operator this expression does not take falls through to the code after.
	case token.INCREMENT, token.DECREMENT:
		ref, err := in.resolve(ctx, e, x.Operand)
		if err != nil {
			return nil, err
		}
		cur, err := in.read(e, ref)
		if err != nil {
			return nil, err
		}
		old, err := in.toNumber(ctx, cur)
		if err != nil {
			return nil, err
		}
		next := old + 1
		if x.Operator == token.DECREMENT {
			next = old - 1
		}
		if err := in.write(ctx, e, ref, next); err != nil {
			return nil, err
		}
		if x.Postfix {
			return old, nil
		}
		return next, nil
	case token.TYPEOF:
		if id, ok := x.Operand.(*ast.Identifier); ok {
			v, ok := in.lookup(e.scope, id.Name.String())
			if !ok {
				return "undefined", nil
			}
			return typeOf(v), nil
		}
		v, err := in.eval(ctx, e, x.Operand)
		if err != nil {
			return nil, err
		}
		return typeOf(v), nil
	case token.DELETE:
		switch t := x.Operand.(type) {
		case *ast.DotExpression, *ast.BracketExpression:
			ref, err := in.resolve(ctx, e, t)
			if err != nil {
				return nil, err
			}
			if o, ok := ref.base.(*object); ok {
				in.deleteProp(o, ref.key)
			}
			return true, nil
		}
		return false, nil
	}
	v, err := in.eval(ctx, e, x.Operand)
	if err != nil {
		return nil, err
	}
	switch x.Operator { //nolint:exhaustive // An operator this expression does not take falls through to the code after.
	case token.NOT:
		return !toBoolean(v), nil
	case token.VOID:
		return undefined, nil
	}
	f, err := in.toNumber(ctx, v)
	if err != nil {
		return nil, err
	}
	switch x.Operator { //nolint:exhaustive // An operator this expression does not take falls through to the code after.
	case token.MINUS:
		return -f, nil
	case token.PLUS:
		return f, nil
	case token.BITWISE_NOT:
		return float64(^toInt32(f)), nil
	}
	return nil, ErrUnsupported
}

// evalBinary evaluates a binary operator, the logical ones short-circuiting.
func (in *Interpreter) evalBinary(ctx context.Context, e env, x *ast.BinaryExpression) (value, error) {
	left, err := in.eval(ctx, e, x.Left)
	if err != nil {
		return nil, err
	}
	switch x.Operator { //nolint:exhaustive // An operator this expression does not take falls through to the code after.
	case token.LOGICAL_AND:
		if !toBoolean(left) {
			return left, nil
		}
		return in.eval(ctx, e, x.Right)
	case token.LOGICAL_OR:
		if toBoolean(left) {
			return left, nil
		}
		return in.eval(ctx, e, x.Right)
	case token.COALESCE:
		if !isNullish(left) {
			return left, nil
		}
		return in.eval(ctx, e, x.Right)
	}
	right, err := in.eval(ctx, e, x.Right)
	if err != nil {
		return nil, err
	}
	return in.binary(ctx, x.Operator, left, right)
}

// binary applies a binary operator to two values.
func (in *Interpreter) binary(ctx context.Context, op token.Token, a, b value) (value, error) {
	switch op { //nolint:exhaustive // An operator this expression does not take falls through to the code after.
	case token.PLUS:
		pa, err := in.toPrimitive(ctx, a, false)
		if err != nil {
			return nil, err
		}
		pb, err := in.toPrimitive(ctx, b, false)
		if err != nil {
			return nil, err
		}
		_, sa := pa.(string)
		_, sb := pb.(string)
		if sa || sb {
			ta, err := in.toString(ctx, pa)
			if err != nil {
				return nil, err
			}
			tb, err := in.toString(ctx, pb)
			if err != nil {
				return nil, err
			}
			return in.concat(ta, tb)
		}
		fa, err := in.toNumber(ctx, pa)
		if err != nil {
			return nil, err
		}
		fb, err := in.toNumber(ctx, pb)
		if err != nil {
			return nil, err
		}
		return fa + fb, nil
	case token.EQUAL, token.NOT_EQUAL:
		eq, err := in.looseEquals(ctx, a, b)
		return eq == (op == token.EQUAL), err
	case token.STRICT_EQUAL:
		return in.strictEquals(a, b)
	case token.STRICT_NOT_EQUAL:
		eq, err := in.strictEquals(a, b)
		return !eq, err
	case token.LESS, token.GREATER, token.LESS_OR_EQUAL, token.GREATER_OR_EQUAL:
		return in.compare(ctx, op, a, b)
	case token.IN:
		o, ok := b.(*object)
		if !ok {
			return nil, in.throwError("TypeError", "Cannot use 'in' operator on a primitive")
		}
		key, err := in.toPropertyKey(ctx, a)
		if err != nil {
			return nil, err
		}
		_, has := o.get(key)
		return has, nil
	}
	fa, err := in.toNumber(ctx, a)
	if err != nil {
		return nil, err
	}
	fb, err := in.toNumber(ctx, b)
	if err != nil {
		return nil, err
	}
	return binaryNumeric(op, fa, fb), nil
}

// compare applies a relational operator (ECMA-262, 7.2.13).
func (in *Interpreter) compare(ctx context.Context, op token.Token, a, b value) (value, error) {
	pa, err := in.toPrimitive(ctx, a, false)
	if err != nil {
		return nil, err
	}
	pb, err := in.toPrimitive(ctx, b, false)
	if err != nil {
		return nil, err
	}
	sa, aText := pa.(string)
	sb, bText := pb.(string)
	if aText && bText {
		if err := in.scan(min(len(sa), len(sb))); err != nil {
			return nil, err
		}
		c := compareStrings(sa, sb)
		switch op { //nolint:exhaustive // An operator this expression does not take falls through to the code after.
		case token.LESS:
			return c < 0, nil
		case token.GREATER:
			return c > 0, nil
		case token.LESS_OR_EQUAL:
			return c <= 0, nil
		}
		return c >= 0, nil
	}
	fa, err := in.toNumber(ctx, pa)
	if err != nil {
		return nil, err
	}
	fb, err := in.toNumber(ctx, pb)
	if err != nil {
		return nil, err
	}
	if math.IsNaN(fa) || math.IsNaN(fb) {
		return false, nil
	}
	switch op { //nolint:exhaustive // An operator this expression does not take falls through to the code after.
	case token.LESS:
		return fa < fb, nil
	case token.GREATER:
		return fa > fb, nil
	case token.LESS_OR_EQUAL:
		return fa <= fb, nil
	}
	return fa >= fb, nil
}
