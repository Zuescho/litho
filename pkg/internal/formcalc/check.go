package formcalc

import (
	"fmt"
	"strings"

	"github.com/dop251/goja/ast"
	"github.com/dop251/goja/token"
)

// bracketDepth returns how deeply the brackets of src nest, outside its
// string and template literals and its comments. It runs before the parser,
// whose recursion follows the brackets: the parser stops at a nesting of
// 10,000, after some 24 MiB of goroutine stack, where this stops at
// maxNestingDepth for the cost of one pass over the text. A regular
// expression literal is read as code, which can only count more brackets,
// and refuses a script the checker refuses anyway.
func bracketDepth(src string) int {
	depth, deepest := 0, 0
	for i := 0; i < len(src); i++ {
		switch c := src[i]; c {
		case '(', '[', '{':
			depth++
			deepest = max(deepest, depth)
		case ')', ']', '}':
			depth = max(depth-1, 0)
		case '\'', '"', '`':
			for i++; i < len(src) && src[i] != c; i++ {
				if src[i] == '\\' {
					i++
				}
			}
		case '/':
			if i+1 < len(src) && src[i+1] == '/' {
				for i < len(src) && src[i] != '\n' {
					i++
				}
			} else if i+1 < len(src) && src[i+1] == '*' {
				end := strings.Index(src[i+2:], "*/")
				if end < 0 {
					return deepest
				}
				i += end + 3
			}
		}
	}
	return deepest
}

// checkProgram refuses a script that uses what the interpreter does not run,
// or that nests deeper than maxNestingDepth, before any of it runs. The walk
// stops at the depth bound, so it recurses no deeper than the interpreter
// would.
func checkProgram(prog *ast.Program) error {
	c := checker{}
	for _, st := range prog.Body {
		c.stmt(st, 1)
	}
	return c.err
}

// checker walks a syntax tree and keeps the first refusal.
type checker struct {
	err error
}

// refuse records why the script cannot run.
func (c *checker) refuse(what string) {
	if c.err == nil {
		c.err = fmt.Errorf("%w: %s", ErrUnsupported, what)
	}
}

// deep reports, and records, a node past maxNestingDepth.
func (c *checker) deep(depth int) bool {
	if c.err != nil {
		return true
	}
	if depth > maxNestingDepth {
		c.refuse(fmt.Sprintf("syntax nested past %d", maxNestingDepth))
		return true
	}
	return false
}

func (c *checker) stmts(list []ast.Statement, depth int) {
	for _, st := range list {
		c.stmt(st, depth)
	}
}

func (c *checker) bindings(list []*ast.Binding, depth int) {
	for _, b := range list {
		if _, ok := b.Target.(*ast.Identifier); !ok {
			c.refuse("destructuring")
			return
		}
		c.expr(b.Initializer, depth)
	}
}

func (c *checker) stmt(st ast.Statement, depth int) {
	if c.deep(depth) {
		return
	}
	d := depth + 1
	switch s := st.(type) {
	case nil, *ast.EmptyStatement:
	case *ast.ExpressionStatement:
		c.expr(s.Expression, d)
	case *ast.VariableStatement:
		c.bindings(s.List, d)
	case *ast.LexicalDeclaration:
		c.bindings(s.List, d)
	case *ast.FunctionDeclaration:
		c.function(s.Function, d)
	case *ast.BlockStatement:
		c.stmts(s.List, d)
	case *ast.IfStatement:
		c.expr(s.Test, d)
		c.stmt(s.Consequent, d)
		c.stmt(s.Alternate, d)
	case *ast.ForStatement:
		switch init := s.Initializer.(type) {
		case nil:
		case *ast.ForLoopInitializerExpression:
			c.expr(init.Expression, d)
		case *ast.ForLoopInitializerVarDeclList:
			c.bindings(init.List, d)
		case *ast.ForLoopInitializerLexicalDecl:
			c.bindings(init.LexicalDeclaration.List, d)
		default:
			c.refuse("for initializer")
		}
		c.expr(s.Test, d)
		c.expr(s.Update, d)
		c.stmt(s.Body, d)
	case *ast.ForInStatement:
		c.into(s.Into, d)
		c.expr(s.Source, d)
		c.stmt(s.Body, d)
	case *ast.ForOfStatement:
		if s.Await {
			c.refuse("for await")
		}
		c.into(s.Into, d)
		c.expr(s.Source, d)
		c.stmt(s.Body, d)
	case *ast.WhileStatement:
		c.expr(s.Test, d)
		c.stmt(s.Body, d)
	case *ast.DoWhileStatement:
		c.stmt(s.Body, d)
		c.expr(s.Test, d)
	case *ast.BranchStatement:
		if s.Label != nil {
			c.refuse("label")
		}
	case *ast.ReturnStatement:
		c.expr(s.Argument, d)
	case *ast.ThrowStatement:
		c.expr(s.Argument, d)
	case *ast.TryStatement:
		c.stmt(s.Body, d)
		if s.Catch != nil {
			if _, ok := s.Catch.Parameter.(*ast.Identifier); s.Catch.Parameter != nil && !ok {
				c.refuse("destructuring")
			}
			c.stmt(s.Catch.Body, d)
		}
		if s.Finally != nil {
			c.stmt(s.Finally, d)
		}
	case *ast.SwitchStatement:
		c.expr(s.Discriminant, d)
		for _, cs := range s.Body {
			c.expr(cs.Test, d)
			c.stmts(cs.Consequent, d)
		}
	default:
		c.refuse(fmt.Sprintf("statement %T", st))
	}
}

func (c *checker) into(into ast.ForInto, depth int) {
	switch t := into.(type) {
	case *ast.ForIntoVar:
		c.bindings([]*ast.Binding{t.Binding}, depth)
	case *ast.ForDeclaration:
		if _, ok := t.Target.(*ast.Identifier); !ok {
			c.refuse("destructuring")
		}
	case *ast.ForIntoExpression:
		c.target(t.Expression, depth)
	default:
		c.refuse("for-in target")
	}
}

// target checks the left side of an assignment.
func (c *checker) target(x ast.Expression, depth int) {
	switch x.(type) {
	case *ast.Identifier, *ast.DotExpression, *ast.BracketExpression:
		c.expr(x, depth)
	default:
		c.refuse("assignment target")
	}
}

func (c *checker) function(f *ast.FunctionLiteral, depth int) {
	if f.Async || f.Generator {
		c.refuse("async or generator function")
		return
	}
	c.params(f.ParameterList, depth)
	c.stmt(f.Body, depth)
}

func (c *checker) params(p *ast.ParameterList, depth int) {
	if p == nil {
		return
	}
	if p.Rest != nil {
		c.refuse("rest parameter")
	}
	c.bindings(p.List, depth)
}

func (c *checker) exprs(list []ast.Expression, depth int) {
	for _, x := range list {
		c.expr(x, depth)
	}
}

func (c *checker) expr(x ast.Expression, depth int) {
	if x == nil || c.deep(depth) {
		return
	}
	d := depth + 1
	switch x := x.(type) {
	case *ast.Identifier, *ast.ThisExpression, *ast.BooleanLiteral, *ast.NullLiteral, *ast.StringLiteral:
	case *ast.NumberLiteral:
		if _, ok := literalNumber(x); !ok {
			c.refuse("BigInt")
		}
	case *ast.TemplateLiteral:
		if x.Tag != nil {
			c.refuse("tagged template")
		}
		for _, el := range x.Elements {
			if !el.Valid {
				c.refuse("template escape")
			}
		}
		c.exprs(x.Expressions, d)
	case *ast.ArrayLiteral:
		for _, item := range x.Value {
			if _, ok := item.(*ast.SpreadElement); ok {
				c.refuse("spread")
			}
			c.expr(item, d)
		}
	case *ast.ObjectLiteral:
		for _, p := range x.Value {
			switch p := p.(type) {
			case *ast.PropertyShort:
				if p.Initializer != nil {
					c.refuse("destructuring")
				}
			case *ast.PropertyKeyed:
				if p.Kind != ast.PropertyKindValue && p.Kind != ast.PropertyKindMethod {
					c.refuse("getter or setter")
				}
				if p.Computed {
					c.expr(p.Key, d)
				} else if n, ok := p.Key.(*ast.NumberLiteral); ok {
					c.expr(n, d)
				}
				c.expr(p.Value, d)
			default:
				c.refuse("spread")
			}
		}
	case *ast.FunctionLiteral:
		c.function(x, d)
	case *ast.ArrowFunctionLiteral:
		if x.Async {
			c.refuse("async function")
		}
		c.params(x.ParameterList, d)
		switch body := x.Body.(type) {
		case *ast.ExpressionBody:
			c.expr(body.Expression, d)
		case *ast.BlockStatement:
			c.stmt(body, d)
		}
	case *ast.DotExpression:
		c.expr(x.Left, d)
	case *ast.BracketExpression:
		c.expr(x.Left, d)
		c.expr(x.Member, d)
	case *ast.CallExpression:
		c.expr(x.Callee, d)
		c.args(x.ArgumentList, d)
	case *ast.NewExpression:
		c.expr(x.Callee, d)
		c.args(x.ArgumentList, d)
	case *ast.AssignExpression:
		c.target(x.Left, d)
		c.expr(x.Right, d)
	case *ast.UnaryExpression:
		switch x.Operator { //nolint:exhaustive // An operator this expression does not take falls through to the code after.
		case token.INCREMENT, token.DECREMENT:
			c.target(x.Operand, d)
		default:
			c.expr(x.Operand, d)
		}
	case *ast.BinaryExpression:
		if x.Operator == token.INSTANCEOF {
			c.refuse("instanceof")
		}
		c.expr(x.Left, d)
		c.expr(x.Right, d)
	case *ast.ConditionalExpression:
		c.expr(x.Test, d)
		c.expr(x.Consequent, d)
		c.expr(x.Alternate, d)
	case *ast.SequenceExpression:
		c.exprs(x.Sequence, d)
	case *ast.RegExpLiteral:
		c.refuse("regular expression")
	default:
		c.refuse(fmt.Sprintf("expression %T", x))
	}
}

func (c *checker) args(list []ast.Expression, depth int) {
	for _, a := range list {
		if _, ok := a.(*ast.SpreadElement); ok {
			c.refuse("spread")
		}
		c.expr(a, depth)
	}
}
