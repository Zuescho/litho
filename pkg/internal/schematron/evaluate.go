package schematron

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/antchfx/xmlquery"
	"github.com/antchfx/xpath"
)

// SkippedRule captures one assertion or report that could not be
// evaluated. The evaluator silently skips such rules so an
// unsupported XPath construct in one rule does not abort the whole
// pass; this surface lets callers audit coverage instead of guessing
// from missing violations.
type SkippedRule struct {
	RuleID  string
	Context string
	Reason  string
}

// Violation is one Schematron assertion firing on a context node.
// RuleID and Flag/Role come from the source schema; Path locates
// the context node in the document for diagnostics.
//
//nolint:errname // mirrors the compliance.Violation precedent; "ViolationError" would read redundantly.
type Violation struct {
	RuleID  string
	Flag    string
	Role    string
	Path    string
	Message string
	// Negate reflects the source kind: false for sch:assert, true
	// for sch:report. Useful when callers want to render the two
	// shapes with different prefixes.
	Negate bool
}

// Error implements the error interface so callers can return
// Violations alongside other errors.
func (v Violation) Error() string {
	kind := "assert"
	if v.Negate {
		kind = "report"
	}
	if v.Path != "" {
		return fmt.Sprintf("schematron %s %s at %s: %s", kind, v.RuleID, v.Path, v.Message)
	}
	return fmt.Sprintf("schematron %s %s: %s", kind, v.RuleID, v.Message)
}

// EvalOption configures [Validate]. Closures must be safe to call
// from any goroutine.
type EvalOption func(*evalOpts)

type evalOpts struct {
	phase     string
	overrides map[string]RuleOverride
}

// RuleOverride is a Go implementation of one Schematron assertion or
// report test. It receives the matched context node and returns the
// boolean that the rule's XPath test expression would have produced:
//
//   - For sch:assert: true means the rule passes (no violation).
//   - For sch:report: true means the rule fires (one violation).
//
// Overrides exist so callers can handle rules whose XPath uses
// XPath 2.0 constructs the bundled engine does not implement
// (for/return, if/then/else, string-to-codepoints). The evaluator
// consults the override map before attempting XPath compilation; a
// registered override always takes precedence. When an override
// returns an error, the rule lands in the skipped slice with the
// error's message as the reason, matching the shape of an XPath skip.
//
// Implementations must be safe to call from any goroutine; [Validate]
// may invoke the same override concurrently against different context
// nodes when patterns share a rule id.
type RuleOverride func(ctx context.Context, node *xmlquery.Node) (bool, error)

// WithPhase restricts evaluation to the patterns activated by the
// named phase. When the option is absent, [Validate] runs every
// pattern in source order.
func WithPhase(id string) EvalOption {
	return func(o *evalOpts) { o.phase = id }
}

// WithRuleOverrides registers per-assertion Go evaluators that take
// precedence over the bundled XPath engine. The map key is the
// assertion's id attribute (e.g. "BR-DE-19"); the value is the
// Go function that decides whether the rule passes for a given
// context node. Unknown ids in the map are ignored.
//
// Use this to handle rules whose XPath the engine cannot compile or
// evaluate. The companion package cii_schematron ships
// cii_schematron.BuiltinRuleOverrides with overrides for known
// holes in the EN 16931 / XRechnung rule sets.
func WithRuleOverrides(overrides map[string]RuleOverride) EvalOption {
	return func(o *evalOpts) { o.overrides = overrides }
}

// Validate parses payload, walks schema's active patterns, and
// returns one Violation per assertion that fired on a context match.
// Rule selection follows the Schematron convention: within a
// pattern, the first rule whose context matches a node wins for
// that node; later rules in the same pattern skip that node.
//
// The skipped return lists every assertion or report whose XPath
// could not compile or evaluate. The evaluator silently drops these
// so a single unsupported construct does not abort the pass; the
// list lets callers audit the coverage gap.
//
// payload must be well-formed XML. A parse error surfaces as the
// third return value distinct from violations so callers can tell
// "ran-but-failed-rules" apart from "could-not-run". So does
// [ErrPayloadTooDeep].
func Validate(ctx context.Context, schema *Schema, payload []byte, opts ...EvalOption) ([]Violation, []SkippedRule, error) {
	cfg := evalOpts{}
	for _, o := range opts {
		o(&cfg)
	}
	if schema == nil {
		return nil, nil, fmt.Errorf("schematron: schema is nil")
	}
	doc, err := xmlquery.Parse(bytes.NewReader(payload))
	if err != nil {
		return nil, nil, fmt.Errorf("schematron: parsing payload: %w", err)
	}

	active, err := selectPatterns(schema, cfg.phase)
	if err != nil {
		return nil, nil, err
	}

	ns := namespaceMap(schema)
	if !adoptPrefixes(doc, ns) {
		return nil, nil, ErrPayloadTooDeep
	}
	cache := newExprCache(ns)

	// Schema-level lets resolve once and stay constant for every
	// pattern below. Their XPath text substitutes into pattern lets,
	// rule contexts, and assertion tests before XPath compilation
	// (see [resolveLevelLets]).
	//
	// XRechnung and similar schemas adopt a "variable-pattern"
	// convention: declare constants in a dedicated pattern whose
	// lets are referenced by every other pattern. Strict
	// per-pattern scoping would break that idiom, so the schema's
	// pattern lets fold into the shared map up front, in source
	// order so a later pattern can reference an earlier one.
	schemaVars := resolveRootLets(schema.Lets, nil, doc, cache)
	// ISO/IEC 19757-3:2016, 5.4.6: a let declared in a phase binds for
	// the patterns that phase activates. It folds in after the schema
	// lets it may reference and before the pattern lets that may
	// reference it. selectPatterns has already rejected an unknown
	// phase, so the lookup only misses when no phase is selected.
	if ph := schema.Phases[cfg.phase]; cfg.phase != "" && ph != nil {
		schemaVars = resolveRootLets(ph.Lets, schemaVars, doc, cache)
	}
	for _, pid := range schema.PatternOrder {
		pat := schema.Patterns[pid]
		if pat == nil {
			continue
		}
		schemaVars = resolveRootLets(pat.Lets, schemaVars, doc, cache)
	}

	var (
		out     []Violation
		skipped []SkippedRule
	)
	for _, pid := range active {
		if err := ctx.Err(); err != nil {
			return out, skipped, err
		}
		pat := schema.Patterns[pid]
		if pat == nil {
			continue
		}
		v, s := evaluatePattern(ctx, doc, pat, cache, schemaVars, cfg.overrides)
		out = append(out, v...)
		skipped = append(skipped, s...)
	}
	return out, skipped, nil
}

// resolveLevelLets folds a list of let bindings into a textual
// substitution map. Bindings are processed in source order so a
// later let may reference an earlier one. Each let's value is
// kept as its source XPath (with prior $vars already substituted)
// rather than evaluated to a literal: path-valued lets, e.g.
// "rsm:.../ram:IBANID", must remain XPath subexpressions so the
// references they participate in (boolean coercion, sequence
// membership) evaluate correctly against the live document. A
// literal-evaluated path collapses to an empty string and flips
// the verdict.
//
// Parentheses wrap each substituted value so the precedence of
// surrounding operators does not chop the let body in half.
func resolveLevelLets(lets []Let, inherited map[string]string) map[string]string {
	out := make(map[string]string, len(inherited)+len(lets))
	maps.Copy(out, inherited)
	for _, lt := range lets {
		out[lt.Name] = "(" + substituteLets(lt.Value, out) + ")"
	}
	return out
}

// resolveRootLets is [resolveLevelLets] for the lets of a schema, a phase or a
// pattern. Only a let inside a rule is calculated in the context of the node
// the rule matched; any other is calculated in that of the document root
// (ISO/IEC 19757-3:2016, 5.4.6). Its relative paths are therefore written
// from the root: the text replaces a variable in rule contexts and
// assertions, inside predicates included, where a relative path would start
// at another node.
//
// XRechnung's isCVD is such a let, and its rule contexts
// /rsm:CrossIndustryInvoice[$isCVD]/... match nothing without this.
//
// Such a value is also the same for every node, so a conditional one is
// reduced to the branch the document takes ([chooseBranch]): XPath 1.0 has no
// conditional expression.
func resolveRootLets(lets []Let, inherited map[string]string, doc *xmlquery.Node, cache *exprCache) map[string]string {
	out := make(map[string]string, len(inherited)+len(lets))
	maps.Copy(out, inherited)
	for _, lt := range lets {
		value := substituteLets(anchorPaths(lt.Value, ""), out)
		out[lt.Name] = "(" + chooseBranch(value, doc, cache) + ")"
	}
	return out
}

// chooseBranch returns the branch of a conditional expression that doc takes,
// "if (C) then A else B" (XPath 2.0, 3.8), following a chain of "else if".
// Any other expression comes back as it is, and so does one whose condition
// cannot be evaluated: the rule that uses it then fails to compile and is
// reported as skipped.
func chooseBranch(expr string, doc *xmlquery.Node, cache *exprCache) string {
	chosen := expr
	for {
		cond, then, otherwise, ok := splitConditional(chosen)
		if !ok {
			return chosen
		}
		holds, err := evalBoolean(cond, doc, cache)
		if err != nil {
			return expr
		}
		if holds {
			chosen = then
		} else {
			chosen = otherwise
		}
	}
}

// selectPatterns returns the ordered pattern ids that the requested
// phase activates. When phase is empty, returns every pattern in
// source order. An unknown phase surfaces as an error so misconfigured
// callers fail fast.
func selectPatterns(s *Schema, phase string) ([]string, error) {
	if phase == "" {
		out := make([]string, len(s.PatternOrder))
		copy(out, s.PatternOrder)
		return out, nil
	}
	ph, ok := s.Phases[phase]
	if !ok {
		return nil, fmt.Errorf("schematron: phase %q not declared in schema", phase)
	}
	return ph.Active, nil
}

// evaluatePattern walks every rule in pat against doc. The standard
// Schematron rule-selection semantics applies: within a pattern, the
// first rule whose context matches a node "claims" that node, and
// later rules skip nodes already claimed. Rules whose context XPath
// fails to compile or evaluate silently skip; the second return
// reports them so callers can audit Schematron coverage.
func evaluatePattern(ctx context.Context, doc *xmlquery.Node, pat *Pattern, cache *exprCache, schemaVars map[string]string, overrides map[string]RuleOverride) ([]Violation, []SkippedRule) {
	claimed := make(map[*xmlquery.Node]bool)
	var (
		out     []Violation
		skipped []SkippedRule
	)
	patternVars := resolveRootLets(pat.Lets, schemaVars, doc, cache)
	for _, rule := range pat.Rules {
		if err := ctx.Err(); err != nil {
			return out, skipped
		}
		// Apply schema + pattern lets to the rule context. Rule-scoped
		// lets evaluate per context match inside evaluateRule because
		// they may depend on the matched node.
		contextExpr := substituteLets(rule.Context, patternVars)
		// ISO Schematron 5.4.3: a rule's context is shorthand for
		// "//<context>" so the rule fires on every descendant of the
		// document that matches. A bare relative path like
		// "ram:URIUniversalCommunication/ram:URIID" would otherwise
		// resolve to children of the document node and silently miss
		// every actual match.
		contextExpr = anchorRuleContext(contextExpr)
		nodes, err := selectNodes(doc, contextExpr, cache)
		if err != nil {
			// Whole rule unevaluable: record one SkippedRule per
			// assertion the rule would have run, since each
			// assertion identity matters for coverage tallies.
			for _, a := range rule.Asserts {
				skipped = append(skipped, SkippedRule{
					RuleID: a.ID, Context: rule.Context,
					Reason: fmt.Sprintf("context xpath: %v", err),
				})
			}
			for _, r := range rule.Reports {
				skipped = append(skipped, SkippedRule{
					RuleID: r.ID, Context: rule.Context,
					Reason: fmt.Sprintf("context xpath: %v", err),
				})
			}
			continue
		}
		// Rule lets stack on top of the inherited schema + pattern lets.
		// They are text, the same for every node the rule matches.
		vars := resolveLevelLets(rule.Lets, patternVars)
		for _, n := range nodes {
			if claimed[n] {
				continue
			}
			claimed[n] = true
			v, s := evaluateRule(ctx, rule, n, cache, vars, overrides)
			out = append(out, v...)
			skipped = append(skipped, s...)
		}
	}
	return out, skipped
}

// evaluateRule applies every assertion in rule against the single
// context node n. Let bindings declared on the rule are substituted
// textually into each assertion's test expression before
// compilation; assertions whose test expression fails to compile or
// evaluate get silently skipped so a single unsupported XPath
// construct does not abort the whole pass.
//
// The silent-skip behaviour exists because real-world Schematron
// schemas (EN 16931, XRechnung) lean on XPath 2.0 functions and
// xsl:function helpers that antchfx/xpath does not implement. A
// per-rule abort would leave most documents producing zero
// violations, which is worse than no Schematron at all. The second
// return lists the skipped rules so callers can audit coverage.
func evaluateRule(ctx context.Context, rule *Rule, n *xmlquery.Node, cache *exprCache, vars map[string]string, overrides map[string]RuleOverride) ([]Violation, []SkippedRule) {
	out := make([]Violation, 0, len(rule.Asserts)+len(rule.Reports))
	var skipped []SkippedRule
	for _, a := range rule.Asserts {
		fired, err := runAssertion(ctx, a, n, vars, cache, overrides)
		if err != nil {
			skipped = append(skipped, SkippedRule{
				RuleID: a.ID, Context: rule.Context,
				Reason: err.Error(),
			})
			continue
		}
		if !fired {
			out = append(out, makeViolation(rule, a, n))
		}
	}
	for _, r := range rule.Reports {
		fired, err := runAssertion(ctx, r, n, vars, cache, overrides)
		if err != nil {
			skipped = append(skipped, SkippedRule{
				RuleID: r.ID, Context: rule.Context,
				Reason: err.Error(),
			})
			continue
		}
		if fired {
			out = append(out, makeViolation(rule, r, n))
		}
	}
	return out, skipped
}

// runAssertion evaluates a single assertion: a registered override
// wins over the XPath engine, otherwise the test compiles and runs
// against the bundled antchfx/xpath, with one wrinkle: a top-level
// XPath 2.0 quantifier (every / some) is peeled off and evaluated in
// Go before handing the body to antchfx. antchfx misparses bare
// quantifiers (the resulting iterator is always empty) and the
// textual "not(PATH[not(BODY)])" rewrite trips an antchfx bug where
// absolute paths inside the predicate context resolve to nothing.
// Looping in Go and substituting the bound variable as a string
// literal lets the body run in the original rule context.
//
// n is the root of the navigator the test runs on: see [anchorPaths].
//
// The boolean returned matches the test expression's verdict;
// callers translate that into pass/fire per assertion kind.
func runAssertion(ctx context.Context, a *Assertion, n *xmlquery.Node, vars map[string]string, cache *exprCache, overrides map[string]RuleOverride) (bool, error) {
	if a.ID != "" {
		if fn, ok := overrides[a.ID]; ok {
			return fn(ctx, n)
		}
	}
	climb := climbToRoot(n)
	return evalBooleanWithQuantifier(cache.anchored(a, vars, climb), n, climb, cache)
}

// evalBooleanWithQuantifier peels a top-level XPath 2.0 quantifier
// off expr and evaluates its bindings in Go, then recurses on the
// substituted body. When expr is not a quantifier it falls straight
// through to [evalBoolean] against antchfx.
func evalBooleanWithQuantifier(expr string, n *xmlquery.Node, climb string, cache *exprCache) (bool, error) {
	// XPath 2.0 "for $V in ... return ..." let-list expressions
	// compile cleanly under antchfx but evaluate as garbled name
	// references, silently producing false on perfectly valid
	// invoices. Skipping the rule surfaces the coverage gap via the
	// SkippedRule slice rather than firing a spurious violation.
	// Detection is conservative: only top-level "for $name in"
	// triggers the skip; nested forms inside parentheses fall through
	// to the regular compile path.
	if hasLeadingForBinding(expr) {
		return false, fmt.Errorf("xpath 2.0 'for $var in ... return ...' let-list not supported")
	}
	kind, varName, path, body, ok := peelQuantifier(expr)
	if !ok {
		return evalBoolean(expr, n, cache)
	}
	if member, ok := codeListMembership(kind, varName, path, body); ok {
		return evalBoolean(member, n, cache)
	}
	bindings, err := selectBindings(n, path, climb, cache)
	if err != nil {
		return false, fmt.Errorf("quantifier path: %w", err)
	}
	isEvery := kind == "every"
	if len(bindings) == 0 {
		// XPath 2.0 vacuous truth: "every" on an empty sequence is
		// true; "some" on an empty sequence is false.
		return isEvery, nil
	}
	for _, b := range bindings {
		substituted := substituteBinding(body, varName, b)
		fired, err := evalBooleanWithQuantifier(substituted, n, climb, cache)
		if err != nil {
			return false, err
		}
		if isEvery && !fired {
			return false, nil
		}
		if !isEvery && fired {
			return true, nil
		}
	}
	return isEvery, nil
}

// quantifierBinding is one item a quantifier's range variable takes:
// the absolute path that selects it, empty when the item is not an
// element, and its string value as an XPath literal.
type quantifierBinding struct {
	path    string
	literal string
}

// bindingOf reads one item of a quantifier's binding sequence. It
// reads the navigator rather than its node: on an attribute,
// xmlquery's Current() returns the owner element, whose string value
// is not the attribute's.
func bindingOf(nav *xmlquery.NodeNavigator, climb string) quantifierBinding {
	b := quantifierBinding{literal: opaqueStringLiteral(nav.Value())}
	if nav.NodeType() == xpath.ElementNode {
		if p := positionalXPath(nav.Current()); p != "" {
			b.path = "(" + climb + p + ")"
		}
	}
	return b
}

// substituteBinding replaces every "$name" reference in body with the
// item b. XPath 2.0, 3.9 binds the range variable to each item of the
// sequence, so an element keeps its identity: where the reference
// starts a path ("$line/ram:X") outside any predicate, it becomes the
// absolute path that selects the item, and the step reaches its
// children. Everywhere else the item's string value stands in, which
// is what a comparison, an arithmetic operand or a string function
// atomizes a node to (XPath 2.0, 2.4.2). A predicate keeps the literal
// because antchfx/xpath v1.3.6 resolves an absolute path inside a
// predicate wrongly once a function or an operator takes it:
// "count(//a[b - number(/r[1]) < 1])" counts as if /r[1] were empty.
// A "$v/step" left inside a predicate fails to compile and skips the
// rule, as it did before.
func substituteBinding(body, name string, b quantifierBinding) string {
	target := "$" + name
	if !strings.Contains(body, target) {
		return body
	}
	var out strings.Builder
	out.Grow(len(body))
	depth := 0
	var quote byte
	for i := 0; i < len(body); {
		c := body[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '[':
			depth++
		case c == ']':
			depth--
		case strings.HasPrefix(body[i:], target):
			tail := i + len(target)
			if tail < len(body) && isXPathNameChar(body[tail]) {
				break
			}
			rest := strings.TrimLeft(body[tail:], " \t\n\r")
			if b.path != "" && depth == 0 && strings.HasPrefix(rest, "/") {
				out.WriteString(b.path)
			} else {
				out.WriteString(b.literal)
			}
			i = tail
			continue
		}
		out.WriteByte(c)
		i++
	}
	return out.String()
}

// opaqueStringLiteral renders s as an XPath expression whose value is
// s and that no rewrite in rewriteXPath2 can match. The rewriter is
// textual and does not skip string literals, so payload text spliced in
// as one literal is open to it: "inv:*" turns into a namespace-wildcard
// predicate that closes the literal early, and " eq " into "=". Every
// rewrite pattern joins a name to punctuation or space, so splitting
// the text into runs of letters and digits, with each other character a
// literal of its own, under concat(), leaves nothing to match.
func opaqueStringLiteral(s string) string {
	var parts []string
	start := 0
	flush := func(end int) {
		if end > start {
			parts = append(parts, xpathStringLiteral(s[start:end]))
		}
	}
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			i += size
			continue
		}
		flush(i)
		parts = append(parts, xpathStringLiteral(s[i:i+size]))
		i += size
		start = i
	}
	flush(len(s))
	switch len(parts) {
	case 0:
		return "''"
	case 1:
		return parts[0]
	}
	return "concat(" + strings.Join(parts, ",") + ")"
}

// selectBindings evaluates a quantifier's binding sequence against node n
// and returns its items. Panic recovery mirrors [selectNodes].
func selectBindings(n *xmlquery.Node, expr, climb string, cache *exprCache) (out []quantifierBinding, err error) {
	compiled, err := cache.compile(expr)
	if err != nil {
		return nil, err
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("xpath evaluator panic on quantifier path: %v", r)
			out = nil
		}
	}()
	iter := compiled.Select(xmlquery.CreateXPathNavigator(n))
	for iter.MoveNext() {
		nav, ok := iter.Current().(*xmlquery.NodeNavigator)
		if !ok {
			continue
		}
		out = append(out, bindingOf(nav, climb))
	}
	return out, nil
}

// hasLeadingForBinding reports whether expr begins with an XPath 2.0
// "for $V in ..." let-list. The check is whitespace-tolerant and
// uses the same boundary rules as [peelQuantifier]: the "for" keyword
// must not run into another name character, and the next non-space
// byte must be the dollar sign that introduces the bound variable.
func hasLeadingForBinding(expr string) bool {
	const ws = " \t\n\r"
	s := strings.TrimLeft(expr, ws)
	if !strings.HasPrefix(s, "for") {
		return false
	}
	after := s[3:]
	if after == "" || isXPathNameChar(after[0]) {
		return false
	}
	after = strings.TrimLeft(after, ws)
	return strings.HasPrefix(after, "$")
}

// peelQuantifier matches a top-level "every $V in PATH satisfies
// BODY" or "some $V in PATH satisfies BODY" prefix on expr. Returns
// ok=false when expr does not start with a quantifier or the syntax
// is malformed.
//
// Top-level only: the parser does not recurse into parenthesised
// groups or boolean disjunctions, which means
// "(every $V ...) or X" stays opaque to it. The bundled EN 16931
// rule set keeps every quantifier at the top of its assertion test,
// so the narrow scope matches the in-the-wild usage.
func peelQuantifier(expr string) (kind, varName, path, body string, ok bool) {
	// Trim every form of XPath whitespace (space, tab, LF, CR): the
	// bundled Factur-X profile schematrons ship with CRLF line endings
	// inside test attributes, and missing CR from the trim leaves an
	// orphan carriage return between the variable name and the "in"
	// keyword, which silently breaks peelQuantifier on every "every $V
	// in ..." rule.
	const ws = " \t\n\r"
	s := strings.TrimLeft(expr, ws)
	for _, kw := range []string{"every", "some"} {
		if !strings.HasPrefix(s, kw) {
			continue
		}
		after := s[len(kw):]
		if after == "" || isXPathNameChar(after[0]) {
			continue
		}
		after = strings.TrimLeft(after, ws)
		if !strings.HasPrefix(after, "$") {
			continue
		}
		nameEnd := 1
		for nameEnd < len(after) && isXPathNameChar(after[nameEnd]) {
			nameEnd++
		}
		if nameEnd == 1 {
			continue
		}
		v := after[1:nameEnd]
		afterName := strings.TrimLeft(after[nameEnd:], ws)
		if !strings.HasPrefix(afterName, "in") || len(afterName) < 3 || isXPathNameChar(afterName[2]) {
			continue
		}
		afterIn := strings.TrimLeft(afterName[2:], ws)
		// Find the matching " satisfies " keyword at depth 0
		// relative to afterIn so a nested satisfies inside the path
		// does not get picked up.
		satStart, satEnd := indexSatisfies(afterIn, 0)
		if satStart < 0 {
			continue
		}
		path := strings.TrimSpace(afterIn[:satStart])
		body := strings.TrimSpace(afterIn[satEnd:])
		return kw, v, path, body, true
	}
	return "", "", "", "", false
}

// anchorRuleContext prefixes the rule context expression with "//"
// when it starts with a name token, matching the ISO Schematron
// implicit-descendant semantics. Absolute paths ("/abs" or "//abs"),
// expressions wrapped in parens, predicates, or already-prefixed
// forms pass through unchanged.
func anchorRuleContext(expr string) string {
	if i := topLevelIndex(expr, '|'); i >= 0 {
		return anchorRuleContext(expr[:i]) + "|" + anchorRuleContext(expr[i+1:])
	}
	s := strings.TrimLeft(expr, " \t\r\n")
	if s == "" {
		return expr
	}
	switch s[0] {
	case '/', '(', '$', '.', '*':
		return expr
	}
	if isNameStart(s[0]) {
		return "//" + s
	}
	return expr
}

// positionalXPath builds a document-root-anchored XPath that
// resolves uniquely to n. The path uses each ancestor's element
// name plus a 1-based positional predicate among siblings sharing
// the same name, e.g. "/rsm:CrossIndustryInvoice/rsm:SupplyChain
// TradeTransaction/ram:IncludedSupplyChainTradeLineItem[2]".
// Returns the empty string when n is the document node or nil so
// callers can skip the rewrite.
//
// [bindingOf] uses it to name the element a quantifier binds, which
// need not be under the node the rule matched.
func positionalXPath(n *xmlquery.Node) string {
	if n == nil || n.Parent == nil {
		return ""
	}
	var parts []string
	for cur := n; cur != nil && cur.Parent != nil; cur = cur.Parent {
		if cur.Type != xmlquery.ElementNode {
			continue
		}
		name := cur.Data
		if cur.Prefix != "" {
			name = cur.Prefix + ":" + cur.Data
		}
		pos := 1
		for sib := cur.PrevSibling; sib != nil; sib = sib.PrevSibling {
			if sib.Type != xmlquery.ElementNode {
				continue
			}
			sibName := sib.Data
			if sib.Prefix != "" {
				sibName = sib.Prefix + ":" + sib.Data
			}
			if sibName == name {
				pos++
			}
		}
		parts = append([]string{fmt.Sprintf("%s[%d]", name, pos)}, parts...)
	}
	return "/" + strings.Join(parts, "/")
}

// anchorPaths rewrites the paths of expr to start at the root of the
// navigator that evaluates it, which is the context node: the relative path
// a/b becomes /a/b, and /a/b becomes climb/a/b, climb being the path from the
// context node to the document node ([climbToRoot]). With an empty climb the
// context node is the document node.
//
// Two faults of antchfx/xpath make this necessary. An absolute path resolves
// to nothing when the navigator is not on its root, and an operand of a
// comparison moves the context a relative path of the next operand starts
// from. A path from the root of the navigator meets neither, and its text is
// the same for every node at one depth, so that it is compiled once.
//
// Variables ("$var"), string literals, numeric literals and function names
// are left alone, and so are the relative paths of a predicate "[...]" or of
// a function called as a step: they start at the step, not at the context
// node.
//
// The rewriter recognises path-starts at:
//
//   - The beginning of the expression.
//   - Immediately after "(", "[", or "," (function args, predicates,
//     grouping).
//   - Immediately after an arithmetic / comparison / boolean operator
//     keyword.
//
// At a path-start, a name-character or "." or "@" introduces a
// relative path step. A name immediately followed by "(" is a
// function call; the rewriter looks inside the function arguments
// for its own path-starts but leaves the function name alone. The node
// type tests, such as text(), share that shape but are path steps.
//
// XPath 1.0 is regular enough that a hand-rolled tokenizer is
// reliable for the constructs Schematron rules use; a full parser is
// not necessary for the bundled rule sets.
//
// A function that reads the context node when it is given no argument
// ([readsContextNode]) is given that node, for antchfx/xpath reads none in
// string-length() and number().
func anchorPaths(expr, climb string) string {
	var b strings.Builder
	b.Grow(len(expr) + 32)

	bracketDepth := 0
	inStr := byte(0)
	pathStart := true
	// stepFuncStack tracks, per open paren, whether the paren
	// introduces the argument list of a path-step function call
	// (the "/xs:decimal(...)" shape). When the top of the stack is
	// true, paths inside resolve against the path step's context,
	// not the rule context, so the prefix must not be applied.
	stepFuncStack := []bool{}

	for i := 0; i < len(expr); {
		c := expr[i]
		if inStr != 0 {
			b.WriteByte(c)
			if c == inStr {
				inStr = 0
			}
			i++
			continue
		}
		switch c {
		case '\'', '"':
			b.WriteByte(c)
			inStr = c
			i++
			continue
		case '[':
			bracketDepth++
			b.WriteByte(c)
			i++
			pathStart = true
			continue
		case ']':
			bracketDepth--
			b.WriteByte(c)
			i++
			pathStart = false
			continue
		case '(':
			// Push the path-step flag for whatever this paren
			// opens. Determined by what's been written so far: if
			// a name token immediately precedes "(", it's a
			// function call; if the byte before the name is "/",
			// the function's result is consumed as a path step
			// and its arguments resolve in the step's context
			// rather than the rule context.
			stepFuncStack = append(stepFuncStack, isFollowingPathStepFuncCall(&b))
			b.WriteByte(c)
			i++
			pathStart = true
			continue
		case ',':
			b.WriteByte(c)
			i++
			pathStart = true
			continue
		case ')':
			if len(stepFuncStack) > 0 {
				stepFuncStack = stepFuncStack[:len(stepFuncStack)-1]
			}
			b.WriteByte(c)
			i++
			pathStart = false
			continue
		case ' ', '\t', '\n':
			b.WriteByte(c)
			i++
			continue
		}
		if op, opLen := matchInfixOperator(expr, i); op != "" {
			b.WriteString(expr[i : i+opLen])
			i += opLen
			pathStart = true
			continue
		}
		if kwLen := matchClauseKeyword(expr, i); kwLen > 0 {
			b.WriteString(expr[i : i+kwLen])
			i += kwLen
			pathStart = true
			continue
		}
		if !pathStart {
			b.WriteByte(c)
			i++
			continue
		}
		if c == '/' {
			b.WriteString(climb)
			if climb == "" || i+1 < len(expr) && (isNameStart(expr[i+1]) || strings.IndexByte("/*@.", expr[i+1]) >= 0) {
				b.WriteByte(c)
			}
			i++
			pathStart = false
			continue
		}
		if bracketDepth > 0 {
			b.WriteByte(c)
			i++
			pathStart = false
			continue
		}
		if len(stepFuncStack) > 0 && stepFuncStack[len(stepFuncStack)-1] {
			// Inside a path-step function call's arg list; the
			// arg is relative to the step's iterated context, not
			// the rule context. Emit the byte as-is and let later
			// path bytes follow.
			b.WriteByte(c)
			i++
			pathStart = false
			continue
		}
		switch {
		case c == '$':
			b.WriteByte(c)
			i++
		case c >= '0' && c <= '9':
			b.WriteByte(c)
			i++
		case c == '.':
			b.WriteByte('/')
			b.WriteByte(c)
			i++
		case c == '@':
			b.WriteByte('/')
			b.WriteByte(c)
			i++
		case isNameStart(c):
			nameEnd := scanQName(expr, i)
			name := expr[i:nameEnd]
			j := nameEnd
			for j < len(expr) && (expr[j] == ' ' || expr[j] == '\t' || expr[j] == '\n') {
				j++
			}
			if j < len(expr) && expr[j] == '(' && !isNodeTypeTest(name) {
				// Function call at path-start: write the name
				// without prefixing it. The "(" branch below
				// handles the stack push uniformly when the byte
				// arrives in its own iteration.
				b.WriteString(name)
				i = nameEnd
				pathStart = false
				if end := emptyArguments(expr, j); end > 0 && readsContextNode(name) {
					b.WriteString("(/.)")
					i = end
				}
				continue
			}
			if isXPathKeyword(name) {
				b.WriteString(name)
				i = nameEnd
				continue
			}
			b.WriteByte('/')
			b.WriteString(name)
			i = nameEnd
		default:
			b.WriteByte(c)
			i++
		}
		pathStart = false
	}
	return b.String()
}

// readsContextNode reports whether the function name reads the context node
// when it is called with no argument (XQuery 1.0 and XPath 2.0 Functions and
// Operators, 2.3, 7.4.4, 7.4.5 and 14.1 to 14.4).
func readsContextNode(name string) bool {
	switch name {
	case "string", "normalize-space", "string-length", "number", "name", "local-name", "namespace-uri":
		return true
	}
	return false
}

// emptyArguments returns the offset just past the argument list that opens at
// expr[open], or 0 when the list holds an argument.
func emptyArguments(expr string, open int) int {
	for i := open + 1; i < len(expr); i++ {
		switch expr[i] {
		case ' ', '\t', '\n', '\r':
			continue
		case ')':
			return i + 1
		}
		return 0
	}
	return 0
}

// isNodeTypeTest reports whether name, followed by "(", is one of the
// node type tests of XPath 1.0, 2.3 and 3.7, with or without an axis:
// a path step, never a function call.
func isNodeTypeTest(name string) bool {
	if i := strings.LastIndex(name, "::"); i >= 0 {
		name = name[i+2:]
	}
	switch name {
	case "text", "node", "comment", "processing-instruction":
		return true
	}
	return false
}

// isFollowingPathStepFuncCall reports whether the "(" about to be
// emitted into b opens the argument list of a path-step function
// call. The check looks at what has already been written: a name
// token directly preceding "(" plus a "/" before that name means
// the function's result feeds back into a path step
// (e.g. ".../xs:decimal(child)"), and its arguments resolve in the
// step's iterated context rather than the rule context.
func isFollowingPathStepFuncCall(b *strings.Builder) bool {
	s := b.String()
	end := len(s)
	for end > 0 && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n') {
		end--
	}
	if end == 0 || (!isXPathNameChar(s[end-1]) && s[end-1] != ':') {
		return false
	}
	for end > 0 && (isXPathNameChar(s[end-1]) || s[end-1] == ':') {
		end--
	}
	for end > 0 && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n') {
		end--
	}
	return end > 0 && s[end-1] == '/'
}

// matchInfixOperator detects an XPath infix operator starting at
// position i in expr. Returns the operator text and its byte length,
// or ("", 0) when no operator starts at i. Both punctuation
// operators (=, !=, <, <=, >, >=, +, -, *, |) and keyword operators
// (and, or, mod, div) are recognised; keyword operators require a
// preceding whitespace and a trailing non-name character so a
// substring like "land" or "more" is not mistaken for one.
func matchInfixOperator(expr string, i int) (string, int) {
	switch expr[i] {
	case '=':
		return "=", 1
	case '!':
		if i+1 < len(expr) && expr[i+1] == '=' {
			return "!=", 2
		}
	case '<':
		if i+1 < len(expr) && expr[i+1] == '=' {
			return "<=", 2
		}
		return "<", 1
	case '>':
		if i+1 < len(expr) && expr[i+1] == '=' {
			return ">=", 2
		}
		return ">", 1
	case '+', '*', '|':
		return string(expr[i]), 1
	case '-':
		if i > 0 && isXPathNameChar(expr[i-1]) {
			return "", 0
		}
		return "-", 1
	}
	for _, kw := range []string{"and", "or", "mod", "div"} {
		if !strings.HasPrefix(expr[i:], kw) {
			continue
		}
		if i > 0 && isXPathNameChar(expr[i-1]) {
			continue
		}
		end := i + len(kw)
		if end < len(expr) && isXPathNameChar(expr[end]) {
			continue
		}
		return kw, len(kw)
	}
	return "", 0
}

// matchClauseKeyword returns the length of an XPath 2.0 clause keyword
// starting at i, or 0. "in" (3.9 quantified and 3.7 for expressions),
// "satisfies", "return", "then" and "else" (3.8 conditionals) each
// open an ExprSingle, whose relative paths resolve against the
// context item, the rule context here. The keyword must stand alone:
// whitespace, a closing bracket or a literal before it, and no name
// character after it, so a step named "in" ("ram:in", "/in") or a
// variable "$in" is not read as one.
func matchClauseKeyword(expr string, i int) int {
	if i == 0 {
		return 0
	}
	switch expr[i-1] {
	case ' ', '\t', '\n', '\r', ')', ']', '\'', '"':
	default:
		return 0
	}
	for _, kw := range []string{"in", "satisfies", "return", "then", "else"} {
		if !strings.HasPrefix(expr[i:], kw) {
			continue
		}
		end := i + len(kw)
		if end < len(expr) && (isXPathNameChar(expr[end]) || expr[end] == ':' || expr[end] == '(') {
			continue
		}
		return len(kw)
	}
	return 0
}

// scanQName walks one qualified XPath name (optional prefix + local
// name) starting at i and returns the index just past it. Returns i
// when no name starts at that position.
func scanQName(expr string, i int) int {
	if i >= len(expr) || !isNameStart(expr[i]) {
		return i
	}
	j := i + 1
	for j < len(expr) && (isXPathNameChar(expr[j]) || expr[j] == ':') {
		j++
	}
	return j
}

// isXPathKeyword reports whether name is an XPath / XPath 2.0
// keyword that should not be prefixed as a path step. The list
// covers the keywords the bundled Schematron rules use; missing
// entries surface as path-prefix errors immediately, so the set is
// easy to extend.
func isXPathKeyword(name string) bool {
	switch name {
	case "every", "some", "in", "satisfies", "for", "return",
		"if", "then", "else", "to", "and", "or", "mod", "div",
		"true", "false":
		return true
	}
	return false
}

// isNameStart reports whether c can begin an XPath QName. XPath
// names start with a letter or underscore; subsequent characters
// also allow digit, hyphen, period, and colon (for ns prefixes).
func isNameStart(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z':
		return true
	case c >= 'A' && c <= 'Z':
		return true
	case c == '_':
		return true
	}
	return false
}

// xpathStringLiteral wraps s as an XPath string literal. Apostrophes
// in s flip the delimiter to double quotes; when both are present the
// literal is constructed via concat() so neither needs escaping in
// the source.
func xpathStringLiteral(s string) string {
	hasApos := strings.Contains(s, "'")
	hasQuot := strings.Contains(s, `"`)
	switch {
	case !hasApos:
		return "'" + s + "'"
	case !hasQuot:
		return `"` + s + `"`
	default:
		var parts []string
		for p := range strings.SplitSeq(s, "'") {
			parts = append(parts, "'"+p+"'")
		}
		return "concat(" + strings.Join(parts, `,"'",`) + ")"
	}
}

// substituteLets replaces XPath variable references ($name) in expr
// with the literal values captured in vars. Variable name matching
// honours XPath's name-character rules: alpha/digit/underscore/hyphen
// after the leading $; everything else terminates the name.
func substituteLets(expr string, vars map[string]string) string {
	if len(vars) == 0 || !strings.ContainsRune(expr, '$') {
		return expr
	}
	var b strings.Builder
	b.Grow(len(expr))
	for i := 0; i < len(expr); i++ {
		if expr[i] != '$' {
			b.WriteByte(expr[i])
			continue
		}
		// Collect the variable name following $.
		j := i + 1
		for j < len(expr) && isXPathNameChar(expr[j]) {
			j++
		}
		name := expr[i+1 : j]
		if lit, ok := vars[name]; ok {
			b.WriteString(lit)
		} else {
			b.WriteString(expr[i:j])
		}
		i = j - 1
	}
	return b.String()
}

func isXPathNameChar(b byte) bool {
	switch {
	case b >= 'a' && b <= 'z':
		return true
	case b >= 'A' && b <= 'Z':
		return true
	case b >= '0' && b <= '9':
		return true
	case b == '_' || b == '-' || b == '.':
		return true
	}
	return false
}

func makeViolation(_ *Rule, a *Assertion, n *xmlquery.Node) Violation {
	return Violation{
		RuleID:  a.ID,
		Flag:    a.Flag,
		Role:    a.Role,
		Path:    nodePath(n),
		Message: a.Message,
		Negate:  a.Negate,
	}
}

// nodePath renders the path from doc root to n as a slash-joined
// list of local names. Namespace prefixes are dropped for
// readability; CII keeps local names unambiguous.
func nodePath(n *xmlquery.Node) string {
	if n == nil {
		return ""
	}
	var parts []string
	for cur := n; cur != nil && cur.Type == xmlquery.ElementNode; cur = cur.Parent {
		parts = append([]string{cur.Data}, parts...)
	}
	return "/" + strings.Join(parts, "/")
}

// selectNodes evaluates a context XPath against doc and returns
// every element node it matches. Panic recovery mirrors the
// evalBoolean guard: an antchfx/xpath panic surfaces as an error
// so the caller skips the rule rather than crashing the host.
func selectNodes(doc *xmlquery.Node, expr string, cache *exprCache) (out []*xmlquery.Node, err error) {
	compiled, err := cache.compile(expr)
	if err != nil {
		return nil, err
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("xpath evaluator panic on context: %v", r)
			out = nil
		}
	}()
	iter := compiled.Select(xmlquery.CreateXPathNavigator(doc))
	for iter.MoveNext() {
		nav, ok := iter.Current().(*xmlquery.NodeNavigator)
		if !ok {
			continue
		}
		out = append(out, nav.Current())
	}
	return out, nil
}

// evalBoolean compiles expr and evaluates it against node n with
// the boolean semantics Schematron expects. Let-binding substitution
// has already happened at the caller; this function just compiles
// and runs the (possibly XPath 2.0) test expression.
//
// Panic recovery guards against upstream evaluator bugs in
// antchfx/xpath: a malformed query graph has been observed to deref
// a nil node deep inside the evaluator on real EN 16931 / XRechnung
// payloads, an undeclared variable does the same, and replace(),
// sum(), contains() and starts-with() report a bad argument by
// panicking (func.go). The
// library signals these errors only by panic, so this recover, and
// the one in selectNodes, is the deliberate exception to litho's
// rule that internal code does not recover: it converts a
// third-party error channel, not a panic of litho's own. A recovered
// panic surfaces as an error so the caller logs the rule as skipped
// rather than ignoring the gap.
func evalBoolean(expr string, n *xmlquery.Node, cache *exprCache) (result bool, err error) {
	compiled, err := cache.compile(expr)
	if err != nil {
		return false, err
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("xpath evaluator panic: %v", r)
		}
	}()
	nav := xmlquery.CreateXPathNavigator(n)
	return xpathBoolean(compiled.Evaluate(nav)), nil
}

// xpathBoolean coerces an XPath evaluation result to its effective
// boolean value, XPath 2.0 2.4.3 (XPath 1.0 4.3 boolean() for the
// kinds the two share):
//
//   - bool: returned as-is.
//   - float64: true for non-zero non-NaN.
//   - int: true for non-zero. antchfx/xpath v1.3.6 returns round() as
//     a Go int (func_go110.go), and a round() the rewriter misses
//     reaches here as one.
//   - string: true when non-empty.
//   - *xpath.NodeIterator: true when the node set is non-empty, which
//     is XPath 2.0's "first item is a node" rule.
//
// Any other type returns false; antchfx/xpath does not emit anything
// outside those kinds. XPath 2.0 raises FORG0006 on a sequence of two
// or more atomic values; the rewriter turns the sequence literals the
// bundled rules use into disjunctions of node tests before evaluation
// (see rewriteBareSequenceAsDisjunction), so no such sequence reaches
// here.
func xpathBoolean(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case int:
		return t != 0
	case float64:
		return t != 0 && !math.IsNaN(t)
	case string:
		return t != ""
	case *xpath.NodeIterator:
		return t.MoveNext()
	}
	return false
}

// namespaceMap collapses the schema's NS list into a prefix → URI
// map suitable for the antchfx/xpath compiler.
func namespaceMap(s *Schema) map[string]string {
	out := make(map[string]string, len(s.Namespaces))
	for _, ns := range s.Namespaces {
		out[ns.Prefix] = ns.URI
	}
	return out
}

// adoptPrefixes gives each element of doc the prefix the schema binds to its
// namespace, ns mapping prefixes to URIs. A prefix is the author's choice
// (Namespaces in XML 1.0, 3), and an invoice may write ns2:ID or declare a
// default namespace where the schema writes ram:ID. The positional path of a
// node ([positionalXPath]) is compiled with the prefixes of the schema, and
// XRechnung compares name() with a prefixed name.
//
// An element of a namespace the schema does not bind keeps its own prefix.
//
// It reports whether doc nests at most MaxPayloadDepth elements.
func adoptPrefixes(doc *xmlquery.Node, ns map[string]string) bool {
	prefixes := make(map[string]string, len(ns))
	for _, prefix := range slices.Sorted(maps.Keys(ns)) {
		if _, taken := prefixes[ns[prefix]]; !taken {
			prefixes[ns[prefix]] = prefix
		}
	}
	depth := 0
	for n := doc; n != nil; {
		if n.Type == xmlquery.ElementNode {
			if depth > MaxPayloadDepth {
				return false
			}
			if prefix, ok := prefixes[n.NamespaceURI]; ok {
				n.Prefix = prefix
			}
		}
		var step int
		n, step = nextNode(n, doc)
		depth += step
	}
	return true
}

// MaxPayloadDepth caps how deep the elements of a payload nest. The path of a
// node to the document node has one step per ancestor, and is compiled for each
// depth and test, so the cost grows with the cube of the depth. Anti-DoS guard,
// not spec-mandated: the CII D16B schema nests an invoice about ten deep.
const MaxPayloadDepth = 64

// nextNode returns the node after n in document order below root, or nil past
// the last one, and how much deeper than n it is. It follows links rather than
// recursing: the depth of the document is the author's choice.
func nextNode(n, root *xmlquery.Node) (*xmlquery.Node, int) {
	if n.FirstChild != nil {
		return n.FirstChild, 1
	}
	step := 0
	for n != root {
		if n.NextSibling != nil {
			return n.NextSibling, step
		}
		n = n.Parent
		step--
	}
	return nil, 0
}

// exprCache memoises compiled XPath expressions across rules so a
// pattern with N context-matching nodes pays the compile cost once
// per unique expression rather than N times.
type exprCache struct {
	ns       map[string]string
	compiled map[string]*xpath.Expr
	tests    map[anchoredTest]string
}

// anchoredTest identifies the test of an assertion as [anchorPaths] rewrites
// it for the nodes at one depth.
type anchoredTest struct {
	assertion *Assertion
	climb     string
}

// anchored returns the test of a with the variables of vars, which are the
// same for every node of its rule, and its paths anchored.
func (c *exprCache) anchored(a *Assertion, vars map[string]string, climb string) string {
	key := anchoredTest{a, climb}
	expr, ok := c.tests[key]
	if !ok {
		expr = anchorPaths(substituteLets(a.Test, vars), climb)
		c.tests[key] = expr
	}
	return expr
}

// climbToRoot returns the path from n to the document node, "/.." for each of
// its ancestors. It is what an absolute path starts with when n is the root
// of the navigator.
func climbToRoot(n *xmlquery.Node) string {
	depth := 0
	for p := n.Parent; p != nil; p = p.Parent {
		depth++
	}
	return strings.Repeat("/..", depth)
}

func newExprCache(ns map[string]string) *exprCache {
	return &exprCache{ns: ns, compiled: make(map[string]*xpath.Expr), tests: make(map[anchoredTest]string)}
}

func (c *exprCache) compile(expr string) (*xpath.Expr, error) {
	if cached, ok := c.compiled[expr]; ok {
		return cached, nil
	}
	// Rewrite XPath 2.0 constructs antchfx/xpath does not support
	// (xs:decimal casts, upper-case/lower-case) into the closest
	// XPath 1.0 equivalents before compilation. Lossy by design; see
	// rewriteXPath2 for the accepted approximations.
	rewritten := rewriteXPath2(expr)
	// antchfx/xpath returns an empty node-set for "ns:*" wildcard
	// steps and the same step nested in a predicate, regardless of
	// what the document actually contains. Replace "ns:*" with
	// "*[namespace-uri()='URI']" using the schema's prefix map; the
	// namespace-uri predicate evaluates correctly and matches the
	// same element set the XPath 1.0 spec defines for "ns:*".
	rewritten = rewriteNamespaceWildcard(rewritten, c.ns)
	// No recover here: antchfx's parser panics on a malformed
	// expression but build() recovers it and returns an error, so the
	// call cannot panic out. TestExprCache_UpstreamPanicsBecomeErrors
	// pins that contract.
	compiled, err := xpath.CompileWithNS(rewritten, c.ns)
	if err != nil {
		return nil, fmt.Errorf("compiling xpath %q: %w", expr, err)
	}
	c.compiled[expr] = compiled
	return compiled, nil
}

// rewriteNamespaceWildcard converts "prefix:*" wildcard steps into
// the "*[namespace-uri()='URI']" form. The substitution looks up the
// prefix in ns; unknown prefixes pass through unchanged so a typo or
// a prefix referenced before its declaration surfaces as a regular
// XPath compile error instead of a silent rewrite.
//
// "*" is only replaced when it occupies a path-step position, never
// as the multiplication operator. The walker recognises a path-step
// "*" when it follows ":" (after a name prefix), or when the
// preceding character is "/", or start-of-input. Anywhere else the
// "*" stays as the arithmetic operator.
func rewriteNamespaceWildcard(expr string, ns map[string]string) string {
	if !strings.Contains(expr, ":*") || len(ns) == 0 {
		return expr
	}
	var b strings.Builder
	b.Grow(len(expr) + 64)
	for i := 0; i < len(expr); {
		c := expr[i]
		if !isNameStart(c) {
			b.WriteByte(c)
			i++
			continue
		}
		// Scan a name token.
		j := i + 1
		for j < len(expr) && isXPathNameChar(expr[j]) {
			j++
		}
		// Need the form "name:*" with no other characters between.
		if j+1 < len(expr) && expr[j] == ':' && expr[j+1] == '*' {
			// Confirm "*" is not followed by a name char (e.g. avoid
			// matching "foo:*bar" which is invalid XPath but defensive).
			after := j + 2
			if after >= len(expr) || !isXPathNameChar(expr[after]) {
				prefix := expr[i:j]
				if uri, ok := ns[prefix]; ok {
					b.WriteString("*[namespace-uri()='")
					b.WriteString(uri)
					b.WriteString("']")
					i = after
					continue
				}
			}
		}
		b.WriteString(expr[i:j])
		i = j
	}
	return b.String()
}
