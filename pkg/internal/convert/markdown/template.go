package markdown

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"slices"
	"strings"
	"text/template/parse"

	"github.com/gotenberg/litho/pkg/internal/convert/html"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// DefaultTemplate is the template a Markdown document renders into when
// [Options.Template] is empty: a document without a stylesheet whose title
// is the first heading of the source.
const DefaultTemplate = `<!doctype html><html><head><meta charset="utf-8"><title>{{ .Title }}</title></head><body>{{ toHTML }}</body></html>`

// maxTemplateBytes caps the text of a template: 1 MiB. Anti-DoS guard, not
// spec-mandated: the template is caller text parsed in memory, and a page
// template with its stylesheet inlined is a few kilobytes.
const maxTemplateBytes = 1 << 20

// maxTemplateSteps caps the nodes one execution of a template can visit,
// every {{ template }} call expanded: 2^20. Anti-DoS guard, not
// spec-mandated: a template with no loop visits each node of its expansion
// once, and calls that nest can multiply the expansion past any output cap
// while writing nothing, so the bound is checked before execution. A page
// template visits a few hundred nodes.
const maxTemplateSteps = 1 << 20

// maxTemplateFiles caps the distinct files the toHTML calls of a template
// name: 1024. Anti-DoS guard, not spec-mandated: each is opened and
// rendered before the template runs, and a book split into chapters names
// a few dozen.
const maxTemplateFiles = 1024

// templateFunc is the one function a template calls.
const templateFunc = "toHTML"

// templateData is what a template sees as its dot: the title alone.
type templateData struct {
	// Title is the text of the first heading of the Markdown, "" without
	// one (see [Convert]).
	Title string
}

// part is the Markdown one toHTML call inserts: its rendered HTML and the
// length of its Markdown, which the calls spend from [inserts.max].
type part struct {
	html template.HTML
	size int64
}

// inserts is what the toHTML calls of one execution insert.
type inserts struct {
	// source is what {{ toHTML }} inserts.
	source part
	// files is what {{ toHTML "name" }} inserts, by the file's path in the
	// resources.
	files map[string]part
	// max caps the Markdown bytes the calls insert in all, a file or the
	// source counted at every call.
	max int64
}

// pageTemplate is a parsed and checked template, ready to render one
// Markdown document.
type pageTemplate struct {
	t *template.Template
	// files are the paths in the resources of the files the template names,
	// each once, in the order the check meets their first call: the order
	// in which an execution taking every branch would insert them.
	files []string
	// paths maps a name as the template writes it to its path in files.
	paths map[string]string
	// in is what toHTML inserts, set before execution; inserted counts the
	// Markdown bytes the execution inserted so far.
	in       inserts
	inserted int64
	// err is the failure a toHTML call returned, the one Execute reports.
	err error
}

// parseTemplate parses text, [DefaultTemplate] when empty, and checks it
// (see [checkTemplate]). An error wraps [typeset.ErrInvalidOptions].
func parseTemplate(text string) (*pageTemplate, error) {
	if text == "" {
		text = DefaultTemplate
	}
	if len(text) > maxTemplateBytes {
		return nil, fmt.Errorf("%w: the template is longer than %d bytes", typeset.ErrInvalidOptions, maxTemplateBytes)
	}
	p := &pageTemplate{paths: map[string]string{}}
	t, err := template.New("markdown").Funcs(template.FuncMap{templateFunc: p.insert}).Parse(text)
	if err != nil {
		return nil, fmt.Errorf("%w: parsing the template: %w", typeset.ErrInvalidOptions, err)
	}
	if err := checkTemplate(t, p); err != nil {
		return nil, fmt.Errorf("%w: the template: %w", typeset.ErrInvalidOptions, err)
	}
	p.t = t
	return p, nil
}

// insert is toHTML: the source's HTML without a name, the named file's
// with one. It fails once the calls insert more than [inserts.max] bytes of
// Markdown, so a template calling a large file many times stops at the cap
// rather than at the end of its output.
func (p *pageTemplate) insert(name ...string) (template.HTML, error) {
	in := p.in.source
	if len(name) > 0 {
		// The check admits one string literal, which it mapped.
		in = p.in.files[p.paths[name[0]]]
	}
	p.inserted += in.size
	if p.inserted > p.in.max {
		p.err = fmt.Errorf("%w: the template inserts more than %d bytes of Markdown", limits.ErrInputTooLarge, p.in.max)
		return "", p.err
	}
	return in.html, nil
}

// render executes the template on in and title, into at most maxBytes
// bytes it charges to the budget of ctx. The caller releases the
// returned charge once it lets the document go. Past maxBytes, or past
// in.max bytes of Markdown inserted, it fails with an error wrapping
// [limits.ErrInputTooLarge]; it stops at the first write after ctx ends.
// An execution error wraps [typeset.ErrInvalidOptions].
func (p *pageTemplate) render(ctx context.Context, in inserts, title string, maxBytes int64) (doc []byte, charged int64, err error) {
	p.in, p.inserted, p.err = in, 0, nil
	w := &cappedWriter{stopped: ctx.Err, mem: limits.BudgetFrom(ctx), max: maxBytes}
	w.buf.Grow(len(in.source.html) + len(DefaultTemplate))
	err = p.t.Execute(w, templateData{Title: title})
	switch {
	case err == nil:
		return w.buf.Bytes(), w.charged, nil
	case w.err != nil:
		w.release()
		return nil, 0, w.err
	case p.err != nil:
		w.release()
		return nil, 0, p.err
	default:
		w.release()
		return nil, 0, fmt.Errorf("%w: executing the template: %w", typeset.ErrInvalidOptions, err)
	}
}

// cappedWriter collects the rendered document, failing past max bytes,
// once the conversion's context ends, or once the budget refuses the
// bytes.
type cappedWriter struct {
	// stopped is the Err method of the conversion's context, checked on
	// every write: html/template takes an io.Writer, not a context.
	stopped func() error
	mem     *limits.Budget
	max     int64
	buf     bytes.Buffer
	charged int64
	// err is the failure the writer returned, the one Execute reports.
	err error
}

func (w *cappedWriter) Write(b []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	if err := w.stopped(); err != nil {
		w.err = err
		return 0, err
	}
	if int64(w.buf.Len())+int64(len(b)) > w.max {
		w.err = fmt.Errorf("%w: the template renders past %d bytes", limits.ErrInputTooLarge, w.max)
		return 0, w.err
	}
	if err := w.mem.Charge(int64(len(b)), "rendered Markdown"); err != nil {
		w.err = err
		return 0, err
	}
	w.charged += int64(len(b))
	return w.buf.Write(b)
}

func (w *cappedWriter) release() {
	w.mem.Release(w.charged)
	w.charged = 0
}

// errTemplateRefused marks a construct the template language allows and a
// Markdown template does not take.
var errTemplateRefused = errors.New("not supported")

// checkTemplate refuses a template in which no toHTML call is reachable
// from the top-level template, or whose execution is not bounded, and
// records in p the files its toHTML calls name.
//
// The walk starts at the top-level template and follows {{ template }}
// calls, {{ block }} included, so a {{ define }} nothing calls does not
// count; both branches of an {{ if }} or a {{ with }} count, a call inside
// one is reachable. The template sees one function, toHTML, and one field,
// .Title: a builtin function, another field, a {{ range }} (there is
// nothing to range over), a template that calls itself or one that does
// not exist, and an expansion past [maxTemplateSteps] nodes are refused.
// Without loops or recursion each node runs at most as often as the
// expansion counts it, so the count bounds the execution.
//
// A toHTML call takes no argument, or one string literal naming a file of
// the resources by the path rules of a relative URL ([html.ResourcePath]);
// a name in a variable, a field or a pipeline, a second argument and a
// name those rules refuse are refused, so every file an execution can read
// is known before the source is.
func checkTemplate(t *template.Template, p *pageTemplate) error {
	if t.Tree == nil || t.Tree.Root == nil {
		return errors.New("the template never calls toHTML: it is empty")
	}
	c := &templateChecker{t: t, p: p, cost: map[string]int64{}, visiting: map[string]bool{}}
	steps, err := c.list(t.Tree.Root)
	if err != nil {
		return err
	}
	if steps > maxTemplateSteps {
		return fmt.Errorf("%w: the template expands past %d nodes", errTemplateRefused, maxTemplateSteps)
	}
	if !c.callsBody {
		return errors.New("the template never calls toHTML: the source would not print")
	}
	return nil
}

// templateChecker walks the parse trees of a template.
type templateChecker struct {
	t *template.Template
	// p receives the files the toHTML calls name.
	p *pageTemplate
	// cost memoises the expanded node count of each named template.
	cost map[string]int64
	// visiting holds the named templates being expanded, to find a cycle.
	visiting  map[string]bool
	callsBody bool
}

// add sums two counts, saturating past [maxTemplateSteps].
func add(a, b int64) int64 {
	return min(a+b, maxTemplateSteps+1)
}

func (c *templateChecker) list(l *parse.ListNode) (int64, error) {
	if l == nil {
		return 0, nil
	}
	var steps int64
	for _, n := range l.Nodes {
		s, err := c.node(n)
		if err != nil {
			return 0, err
		}
		steps = add(steps, s)
	}
	return steps, nil
}

func (c *templateChecker) node(n parse.Node) (int64, error) {
	switch n := n.(type) {
	case *parse.TextNode, *parse.CommentNode:
		return 1, nil
	case *parse.ActionNode:
		s, err := c.pipe(n.Pipe)
		return add(s, 1), err
	case *parse.IfNode:
		return c.branch(&n.BranchNode)
	case *parse.WithNode:
		return c.branch(&n.BranchNode)
	case *parse.RangeNode:
		return 0, fmt.Errorf("%w: range at %s: the template data holds no list", errTemplateRefused, c.position(n))
	case *parse.TemplateNode:
		s, err := c.pipe(n.Pipe)
		if err != nil {
			return 0, err
		}
		called, err := c.named(n.Name, n)
		return add(add(s, called), 1), err
	default:
		return 0, fmt.Errorf("%w: %s at %s", errTemplateRefused, warn.Shown(n.String()), c.position(n))
	}
}

func (c *templateChecker) branch(b *parse.BranchNode) (int64, error) {
	s, err := c.pipe(b.Pipe)
	if err != nil {
		return 0, err
	}
	then, err := c.list(b.List)
	if err != nil {
		return 0, err
	}
	els, err := c.list(b.ElseList)
	if err != nil {
		return 0, err
	}
	return add(add(add(s, then), els), 1), nil
}

// named returns the expanded count of the template called name.
func (c *templateChecker) named(name string, at parse.Node) (int64, error) {
	if s, ok := c.cost[name]; ok {
		return s, nil
	}
	if c.visiting[name] {
		return 0, fmt.Errorf("%w: template %q calls itself at %s", errTemplateRefused, warn.Shown(name), c.position(at))
	}
	called := c.t.Lookup(name)
	if called == nil || called.Tree == nil {
		return 0, fmt.Errorf("%w: template %q at %s is not defined", errTemplateRefused, warn.Shown(name), c.position(at))
	}
	c.visiting[name] = true
	s, err := c.list(called.Tree.Root)
	delete(c.visiting, name)
	if err != nil {
		return 0, err
	}
	c.cost[name] = s
	return s, nil
}

func (c *templateChecker) pipe(p *parse.PipeNode) (int64, error) {
	if p == nil {
		return 0, nil
	}
	var steps int64 = 1
	for i, cmd := range p.Cmds {
		if id, ok := cmd.Args[0].(*parse.IdentifierNode); ok && id.Ident == templateFunc {
			if err := c.call(cmd, i > 0); err != nil {
				return 0, err
			}
			steps = add(steps, int64(len(cmd.Args)))
			continue
		}
		for _, arg := range cmd.Args {
			s, err := c.arg(arg)
			if err != nil {
				return 0, err
			}
			steps = add(steps, s)
		}
	}
	return steps, nil
}

func (c *templateChecker) arg(n parse.Node) (int64, error) {
	switch n := n.(type) {
	case *parse.IdentifierNode:
		if n.Ident != templateFunc {
			return 0, fmt.Errorf("%w: function %q at %s: the template calls toHTML alone", errTemplateRefused, warn.Shown(n.Ident), c.position(n))
		}
		return 0, fmt.Errorf("%w: toHTML at %s as an argument: call it on its own", errTemplateRefused, c.position(n))
	case *parse.FieldNode:
		if len(n.Ident) != 1 || n.Ident[0] != "Title" {
			return 0, fmt.Errorf("%w: field %s at %s: the template data holds .Title alone", errTemplateRefused, warn.Shown(n.String()), c.position(n))
		}
		return 1, nil
	case *parse.VariableNode:
		if len(n.Ident) > 2 || len(n.Ident) == 2 && n.Ident[1] != "Title" {
			return 0, fmt.Errorf("%w: field %s at %s: the template data holds .Title alone", errTemplateRefused, warn.Shown(n.String()), c.position(n))
		}
		return 1, nil
	case *parse.PipeNode:
		return c.pipe(n)
	case *parse.DotNode, *parse.StringNode, *parse.NumberNode, *parse.BoolNode, *parse.NilNode:
		return 1, nil
	default:
		return 0, fmt.Errorf("%w: %s at %s", errTemplateRefused, warn.Shown(n.String()), c.position(n))
	}
}

// call checks the toHTML call cmd, piped when a command before it hands
// it its result, and records the file it names.
func (c *templateChecker) call(cmd *parse.CommandNode, piped bool) error {
	if piped {
		return fmt.Errorf("%w: toHTML at %s takes a piped argument: name the file with a string literal", errTemplateRefused, c.position(cmd))
	}
	c.callsBody = true
	switch len(cmd.Args) {
	case 1:
		return nil
	case 2:
	default:
		return fmt.Errorf("%w: toHTML at %s takes %d arguments: want none or one file name", errTemplateRefused, c.position(cmd), len(cmd.Args)-1)
	}
	lit, ok := cmd.Args[1].(*parse.StringNode)
	if !ok {
		return fmt.Errorf("%w: toHTML at %s names its file with %s: want a string literal", errTemplateRefused, c.position(cmd), warn.Shown(cmd.Args[1].String()))
	}
	if strings.TrimSpace(lit.Text) == "" {
		// An empty reference names the document itself (RFC 3986, 5.2.2).
		return fmt.Errorf("%w: toHTML at %s names no file", errTemplateRefused, c.position(cmd))
	}
	if _, ok := c.p.paths[lit.Text]; ok {
		return nil
	}
	path, err := html.ResourcePath(lit.Text)
	if err != nil {
		return fmt.Errorf("toHTML at %s names %q: %w", c.position(cmd), warn.Shown(lit.Text), err)
	}
	if !slices.Contains(c.p.files, path) {
		if len(c.p.files) >= maxTemplateFiles {
			return fmt.Errorf("%w: the template names more than %d files", errTemplateRefused, maxTemplateFiles)
		}
		c.p.files = append(c.p.files, path)
	}
	c.p.paths[lit.Text] = path
	return nil
}

// position names where n is in the template text: the template's name,
// line and column. ErrorContext reads n's own tree, whichever tree it is
// called on.
func (c *templateChecker) position(n parse.Node) string {
	loc, _ := c.t.Tree.ErrorContext(n)
	return loc
}
