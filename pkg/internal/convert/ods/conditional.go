package ods

import (
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/odf"
)

// nsCalcExt is LibreOffice's Calc extension namespace, which holds the
// conditional formats Calc writes (calcext:conditional-formats) and a
// cell's calcext:value-type.
const nsCalcExt = "urn:org:documentfoundation:names:experimental:calc:xmlns:calcext:1.0"

// maxCondFormats caps the conditional formats of a table, and
// maxCondRules the rules of one. Anti-DoS guard, not spec-mandated: a
// sheet holds a few dozen formats of a few rules each.
const (
	maxCondFormats = 1024
	maxCondRules   = 64
)

// conditionalFormats reads the calcext:conditional-formats element el of
// the table sh into sh.Conditional: each calcext:conditional-format with
// its target ranges and, in document order, which is Calc's evaluation
// order, its conditions (calcext:condition, the style a named cell style
// sets over the cell's), colour scales (calcext:color-scale, the
// thresholds resolved over the range's numbers), data bars
// (calcext:data-bar) and icon sets. A condition whose operand is not a
// constant or a cell of this table, or that tests a formula or a date, is
// kept with its formula, which the builder does not evaluate.
func (r *reader) conditionalFormats(sh *sheet.Sheet, el *odf.Element) {
	for _, cf := range el.Children {
		if len(sh.Conditional) >= maxCondFormats {
			break
		}
		if !cf.Is(nsCalcExt, "conditional-format") {
			continue
		}
		ranges := parseRanges(cf.A(nsCalcExt, "target-range-address"))
		if len(ranges) == 0 {
			continue
		}
		read := func() []sheet.Rule { return r.condRules(sh, cf, ranges) }
		rules, waits := read(), sheet.RangeFormulas(sh, ranges)
		if waits || refersToCell(cf) {
			r.formulaRules = append(r.formulaRules, formulaRules{sh: sh, cond: len(sh.Conditional), read: read})
		}
		if len(rules) > 0 || waits {
			sh.Conditional = append(sh.Conditional, sheet.Conditional{Ranges: ranges, Rules: rules})
		}
	}
}

// condRules reads the entries of the conditional format cf over ranges.
func (r *reader) condRules(sh *sheet.Sheet, cf *odf.Element, ranges []sheet.Range) []sheet.Rule {
	var rules []sheet.Rule
	for _, e := range cf.Children {
		if len(rules) >= maxCondRules {
			break
		}
		if rule, ok := r.condRule(sh, e, ranges); ok {
			rules = append(rules, rule)
		}
	}
	return rules
}

// refersToCell reports a conditional format an operand of which refers to a
// cell.
func refersToCell(cf *odf.Element) bool {
	for _, e := range cf.Children {
		if strings.Contains(e.A(nsCalcExt, "value"), "[") {
			return true
		}
		for _, k := range e.Children {
			if strings.Contains(k.A(nsCalcExt, "value"), "[") {
				return true
			}
		}
	}
	return false
}

// formulaRules are the rules of a conditional format, the one at cond among
// those of sh, that take values from the cells: read reads them again once
// the builder has computed the formulas of the cells
// ([reader.readResults]).
type formulaRules struct {
	sh   *sheet.Sheet
	cond int
	read func() []sheet.Rule
}

// readResults asks for what the reader takes from the cells of the document,
// the rules of the conditional formats and the values of the charts, to be
// read again once the builder has computed the formulas, when it keeps some.
func (r *reader) readResults() {
	rules := r.formulaRules
	r.formulaRules = nil
	if len(rules) == 0 && len(r.linked) == 0 && r.sparks == 0 || !r.doc.HasFormulas() {
		return
	}
	r.doc.Computed = func(results *sheet.Document) {
		r.doc.TakeResults(results)
		r.chartCells, r.chartGrids = nil, nil
		for _, f := range rules {
			f.sh.Conditional[f.cond].Rules = f.read()
		}
	}
}

// condRule reads one entry of a conditional format.
func (r *reader) condRule(sh *sheet.Sheet, e *odf.Element, ranges []sheet.Range) (sheet.Rule, bool) {
	switch {
	case e.Is(nsCalcExt, "condition"):
		rel := &relative{single: len(ranges) == 1 && ranges[0].FirstRow == ranges[0].LastRow && ranges[0].FirstColumn == ranges[0].LastColumn}
		base, based := cellRef(e.A(nsCalcExt, "base-cell-address"))
		if based && rel.single && !base.whole {
			rel.dr, rel.dc = ranges[0].FirstRow-base.row, ranges[0].FirstColumn-base.col
		}
		rule := r.condition(sh, e.A(nsCalcExt, "value"), ranges, rel)
		rule.Style = r.condStyle(e.A(nsCalcExt, "apply-style-name"))
		rule.Base = baseCell(rule, base, based)
		return rule, true
	case e.Is(nsCalcExt, "date-is"):
		return sheet.Rule{Kind: sheet.RuleExpression, Formula: "date-is " + e.A(nsCalcExt, "date"), Style: r.condStyle(e.A(nsCalcExt, "style"))}, true
	case e.Is(nsCalcExt, "color-scale"):
		rule := sheet.Rule{Kind: sheet.RuleColorScale}
		var entries []*odf.Element
		for _, k := range e.Children {
			if k.Is(nsCalcExt, "color-scale-entry") {
				entries = append(entries, k)
				c, ok := color(k.A(nsCalcExt, "color"))
				if !ok {
					c = css.Color{A: 1}
				}
				rule.Scale = append(rule.Scale, c)
			}
		}
		vals, ok := thresholds(sh, entries, ranges)
		if !ok || len(vals) != len(rule.Scale) {
			return sheet.Rule{Kind: sheet.RuleExpression, Formula: "color-scale"}, numbered(sh, ranges)
		}
		rule.Values = vals
		return rule, true
	case e.Is(nsCalcExt, "data-bar"):
		rule := sheet.Rule{Kind: sheet.RuleDataBar}
		if c, ok := color(e.A(nsCalcExt, "positive-color")); ok {
			rule.Bar = c
		}
		var entries []*odf.Element
		for _, k := range e.Children {
			if k.Is(nsCalcExt, "formatting-entry") {
				entries = append(entries, k)
			}
		}
		vals, ok := thresholds(sh, entries, ranges)
		if !ok || len(vals) != 2 {
			return sheet.Rule{Kind: sheet.RuleExpression, Formula: "data-bar"}, numbered(sh, ranges)
		}
		rule.Values = vals
		// The axis, the lengths in percent, the gradient and the
		// negative colour (ODF 1.3 extended by LibreOffice,
		// calcext:data-bar; ScXMLDataBarFormatContext), with
		// ScDataBarFormatData's defaults: automatic, 0 to 100, a
		// gradient, red.
		switch e.A(nsCalcExt, "axis-position") {
		case "middle":
			rule.BarAxis = sheet.BarAxisMiddle
		case "none":
			rule.BarAxis = sheet.BarAxisNone
		}
		rule.BarMinLength, rule.BarMaxLength = 0, 1
		if v, err := strconv.ParseFloat(e.A(nsCalcExt, "min-length"), 64); err == nil {
			rule.BarMinLength = min(max(v, 0), 100) / 100
		}
		if v, err := strconv.ParseFloat(e.A(nsCalcExt, "max-length"), 64); err == nil {
			rule.BarMaxLength = max(min(max(v, 0), 100)/100, minBarMaxLength)
		}
		rule.BarSolid = e.A(nsCalcExt, "gradient") == "false"
		if c, ok := color(e.A(nsCalcExt, "negative-color")); ok {
			rule.BarNegative = c
		}
		return rule, true
	case e.Is(nsCalcExt, "icon-set"):
		// The set, its thresholds and whether each is reached or passed,
		// and the value shown or not (ODF 1.3 extended by LibreOffice,
		// calcext:icon-set; ScXMLIconSetFormatContext).
		rule := sheet.Rule{Kind: sheet.RuleIconSet, Icons: e.A(nsCalcExt, "icon-set-type")}
		if rule.Icons == "" {
			rule.Icons = "3TrafficLights1"
		}
		var entries []*odf.Element
		for _, k := range e.Children {
			if k.Is(nsCalcExt, "formatting-entry") {
				entries = append(entries, k)
				rule.IconsAbove = append(rule.IconsAbove, k.A(nsCalcExt, "greater-equal") == "false")
			}
		}
		vals, ok := thresholds(sh, entries, ranges)
		if !ok {
			return sheet.Rule{Kind: sheet.RuleIconSet}, numbered(sh, ranges)
		}
		rule.Values = vals
		rule.IconsOnly = e.A(nsCalcExt, "show-value") == "false"
		return rule, true
	}
	return sheet.Rule{}, false
}

// numbered reports whether the ranges of sh hold a number: a colour
// scale, a data bar or an icon set whose thresholds do not resolve over
// ranges holding none paints nothing, as it paints numbers alone, and is
// left out without a word.
func numbered(sh *sheet.Sheet, ranges []sheet.Range) bool {
	return len(sheet.RangeNumbers(sh, ranges)) > 0
}

// minBarMaxLength is the shortest a data bar's longest bar is read: 0.1
// percent of the cell, which keeps the bars' scale positive.
const minBarMaxLength = 0.001

// thresholdKinds maps the calcext:type of a colour scale or data bar entry
// (LibreOffice's ScXMLColorScaleFormatEntryContext) to the kinds of
// sheet.Threshold.
var thresholdKinds = map[string]string{
	"minimum": "min", "maximum": "max", "auto-minimum": "autoMin", "auto-maximum": "autoMax",
	"percent": "percent", "percentile": "percentile", "number": "num", "formula": "num",
}

// thresholds resolves the entries of a colour scale or a data bar to
// numbers over the range's numbers, a formula other than a number or a
// cell of this table to "=" and its text for the builder; false for an
// entry it cannot read.
func thresholds(sh *sheet.Sheet, entries []*odf.Element, ranges []sheet.Range) ([]sheet.Value, bool) {
	var nums []float64
	read := false
	var out []sheet.Value
	for _, k := range entries {
		kind, ok := thresholdKinds[k.A(nsCalcExt, "type")]
		if !ok {
			return nil, false
		}
		raw := strings.TrimPrefix(strings.TrimSpace(k.A(nsCalcExt, "value")), "=")
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			if c, ok := operand(sh, raw, nil); ok && c.Kind == sheet.Number {
				v, err = c.Number, nil
			}
		}
		if err != nil && k.A(nsCalcExt, "type") == "formula" && raw != "" {
			// A formula is left for the builder to compute.
			out = append(out, sheet.Value{Kind: sheet.Text, Text: "=" + raw})
			continue
		}
		if err != nil && (kind == "num" || kind == "percent" || kind == "percentile") {
			return nil, false
		}
		if !read && kind != "num" {
			nums, read = sheet.RangeNumbers(sh, ranges), true
		}
		t, ok := sheet.Threshold(kind, v, nums)
		if !ok {
			return nil, false
		}
		out = append(out, sheet.Value{Kind: sheet.Number, Number: t})
	}
	return out, true
}

// conditionOps are the comparison prefixes of a condition's value, the
// longer first, with the operators of sheet.Rule they stand for.
var conditionOps = []struct{ prefix, op string }{
	{"<=", "lessThanOrEqual"},
	{">=", "greaterThanOrEqual"},
	{"!=", "notEqual"},
	{"<", "lessThan"},
	{">", "greaterThan"},
	{"=", "equal"},
}

// conditionFuncs are the functions of a condition's value without
// operands, LibreOffice's ScXMLConditionContext names.
var conditionFuncs = map[string]sheet.RuleKind{
	"duplicate": sheet.RuleDuplicates, "unique": sheet.RuleUniques,
	"above-average": sheet.RuleAboveAverage, "below-average": sheet.RuleBelowAverage,
	"above-equal-average": sheet.RuleAboveAverage, "below-equal-average": sheet.RuleBelowAverage,
}

// condition reads the calcext:value of a calcext:condition (LibreOffice's
// syntax: a comparison "<10", "between(1,2)", a text test
// "contains-text("x")", a rank "top-elements(5)", "duplicate", an average
// test, "formula-is(...)"). The equal-average tests read as the strict
// ones, which the model has no operator for.
func (r *reader) condition(sh *sheet.Sheet, v string, ranges []sheet.Range, rel *relative) sheet.Rule {
	v = strings.TrimSpace(v)
	var rule sheet.Rule
	operands := func(list ...string) {
		for _, a := range list {
			c, ok := operand(sh, a, rel)
			if !ok {
				rule.Formula = a
			}
			rule.Values = append(rule.Values, c)
		}
	}
	// A comparison's operand may be a call, "<TODAY()": the operator
	// comes first.
	for _, o := range conditionOps {
		if rest, ok := strings.CutPrefix(v, o.prefix); ok {
			rule.Kind, rule.Operator = sheet.RuleCellIs, o.op
			operands(rest)
			return rule
		}
	}
	name, args, call := strings.Cut(v, "(")
	if call {
		args = strings.TrimSuffix(args, ")")
	}
	if kind, ok := conditionFuncs[name]; ok {
		return sheet.Rule{Kind: kind}
	}
	switch name {
	case "formula-is":
		// A formula that holds where it gives TRUE or a number other
		// than 0, written for the base cell (ScConditionMode::Direct).
		return sheet.Rule{Kind: sheet.RuleExpression, Formula: args}
	case "between", "not-between":
		rule.Kind, rule.Operator = sheet.RuleCellIs, "between"
		if name == "not-between" {
			rule.Operator = "notBetween"
		}
		parts := splitArgs(args)
		if len(parts) != 2 {
			return sheet.Rule{Kind: sheet.RuleExpression, Formula: v}
		}
		operands(parts...)
		return rule
	case "contains-text", "not-contains-text", "begins-with", "ends-with":
		rule.Kind = sheet.RuleText
		rule.Operator = map[string]string{"contains-text": "containsText", "not-contains-text": "notContains", "begins-with": "beginsWith", "ends-with": "endsWith"}[name]
		operands(args)
		if len(rule.Values) == 1 && rule.Values[0].Kind == sheet.Number {
			rule.Values[0] = sheet.Value{Kind: sheet.Text, Text: strconv.FormatFloat(rule.Values[0].Number, 'g', -1, 64)}
		}
		return rule
	case "top-elements", "bottom-elements", "top-percent", "bottom-percent":
		rule.Kind = sheet.RuleTop
		if strings.HasPrefix(name, "bottom") {
			rule.Kind = sheet.RuleBottom
		}
		n, err := strconv.ParseFloat(strings.TrimSpace(args), 64)
		if err != nil {
			return sheet.Rule{Kind: sheet.RuleExpression, Formula: v}
		}
		if strings.HasSuffix(name, "percent") {
			// The share of the range's values, truncated
			// (ScConditionEntry::IsTopNPercent).
			n = saturatedCount(float64(len(sheet.RangeNumbers(sh, ranges))) * n / 100)
		}
		rule.Values = []sheet.Value{{Kind: sheet.Number, Number: n}}
		return rule
	}
	return sheet.Rule{Kind: sheet.RuleExpression, Formula: v}
}

// baseCell returns the cell the formula of rule is written for, base when
// the file names one (ODF 1.3 Part 3, 19.587 calcext:base-cell-address,
// and the style:base-cell-address of 16.3 style:map), nil for a rule
// without a formula or a base that names no cell.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/tdf121963.ods tests WEEKDAY([.$B15]) over
//     B16:M44 from the base cell B15; sc/tdf112780.ods's ISEVEN(ROW())
//     covers A18:A25 and B6:M26 from the base cell A6.
func baseCell(rule sheet.Rule, base ref, based bool) *sheet.Range {
	if rule.Formula == "" || !based || base.whole {
		return nil
	}
	return &sheet.Range{FirstRow: base.row, LastRow: base.row, FirstColumn: base.col, LastColumn: base.col}
}

// saturatedCount truncates v toward zero, saturated to the int64 range,
// NaN read as 0. A conversion of v to int would leave a value out of
// range to the platform (The Go Programming Language Specification,
// Conversions), and a document's percentage may be any number.
func saturatedCount(v float64) float64 {
	switch {
	case math.IsNaN(v):
		return 0
	case v >= 1<<63:
		return 1 << 63
	case v <= -1<<63:
		return -1 << 63
	}
	return float64(int64(v)) // fits int64: checked above
}

// splitArgs splits a function's arguments at the commas and semicolons
// outside quotes and brackets.
func splitArgs(s string) []string {
	var out []string
	depth, start, quoted := 0, 0, false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			depth--
		case (c == ',' || c == ';') && depth <= 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// relative says how the relative parts of a condition's cell references
// move: by the offset from the condition's base cell to the one cell the
// format covers; a format of several cells has no constant for them.
type relative struct {
	single bool
	dr, dc int
}

// operand reads a constant operand of OpenFormula (ODF 1.3, Part 2): a
// number, a string in double quotes, TRUE or FALSE, or a reference to one
// cell of this table, "[.B1]" or "[$Sheet1.$B$1]", read as that cell's
// value (an empty cell as 0): an absolute reference names its cell, a
// relative one, under rel, the cell as far from the format's cell as it
// is from the base cell (ODF 1.3, Part 3, 19.587 calcext:base-cell-address
// as LibreOffice writes it); false otherwise.
func operand(sh *sheet.Sheet, s string, rel *relative) (sheet.Value, bool) {
	s = strings.TrimSpace(s)
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		return sheet.Value{Kind: sheet.Number, Number: v}, true
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' && !strings.Contains(strings.ReplaceAll(s[1:len(s)-1], `""`, ""), `"`) {
		return sheet.Value{Kind: sheet.Text, Text: strings.ReplaceAll(s[1:len(s)-1], `""`, `"`)}, true
	}
	switch strings.ToUpper(s) {
	case "TRUE", "TRUE()":
		return sheet.Value{Kind: sheet.Number, Number: 1}, true
	case "FALSE", "FALSE()":
		return sheet.Value{Kind: sheet.Number, Number: 0}, true
	}
	if !strings.HasPrefix(s, "[") || !strings.HasSuffix(s, "]") || strings.Contains(s, ":") {
		return sheet.Value{}, false
	}
	addr := s[1 : len(s)-1]
	table, _, _ := strings.Cut(strings.TrimPrefix(addr, "$"), ".")
	if table = strings.Trim(table, "'"); table != "" && table != sh.Name {
		return sheet.Value{}, false
	}
	at, ok := cellRef(addr)
	if !ok || at.whole {
		return sheet.Value{}, false
	}
	if rel != nil {
		local := addr
		if i := strings.LastIndexByte(local, '.'); i >= 0 {
			local = local[i+1:]
		}
		colAbs := strings.HasPrefix(local, "$")
		rowAbs := strings.Contains(strings.TrimPrefix(local, "$"), "$")
		if (!colAbs || !rowAbs) && !rel.single {
			return sheet.Value{}, false
		}
		if !colAbs {
			at.col += rel.dc
		}
		if !rowAbs {
			at.row += rel.dr
		}
		if at.row < 0 || at.col < 0 {
			return sheet.Value{}, false
		}
	}
	v := cellValue(sh, at.row, at.col)
	switch v.Kind {
	case sheet.Number, sheet.Bool:
		return sheet.Value{Kind: sheet.Number, Number: v.Number}, true
	case sheet.Text:
		return sheet.Value{Kind: sheet.Text, Text: v.Text}, true
	case sheet.Error:
		return sheet.Value{}, false
	case sheet.Empty:
	}
	return sheet.Value{Kind: sheet.Number}, true
}

// cellValue returns the value of the cell at row, col of sh, the empty
// value when the sheet lists none there. It halves the rows and the
// row's cells, which the model keeps by rising index and column
// ([sheet.Sheet.Rows], [sheet.Row.Cells]): a table's conditions read
// up to [maxCondFormats] times [maxCondRules] operands, and a scan of
// every row for each would be quadratic in the document.
func cellValue(sh *sheet.Sheet, row, col int) sheet.Value {
	i := sort.Search(len(sh.Rows), func(i int) bool { return sh.Rows[i].Index >= row })
	if i == len(sh.Rows) || sh.Rows[i].Index != row {
		return sheet.Value{}
	}
	cells := sh.Rows[i].Cells
	j := sort.Search(len(cells), func(j int) bool { return cells[j].Column >= col })
	if j == len(cells) || cells[j].Column != col {
		return sheet.Value{}
	}
	return cells[j].Value
}

// condStyle returns the cell style name a condition applies as the
// fields it sets over the cell's: the properties of the style and its
// ancestors up to, not including, Default, which every cell already
// carries (its font colour, weight, slant, underline and strike, its
// background, borders and data style); nil for no style.
func (r *reader) condStyle(name string) *sheet.Style {
	if name == "" || name == defaultStyleName {
		return nil
	}
	if st, ok := r.condSty[name]; ok {
		return st
	}
	key := name
	if r.styles.Style(odf.ScopeContent, odf.FamilyCell, name) == nil {
		name = encodeStyleName(name)
	}
	var chain []*odf.Style
	for _, s := range r.styles.Chain(odf.ScopeContent, odf.FamilyCell, name) {
		if s.Name != defaultStyleName || s.Auto {
			chain = append(chain, s)
		}
	}
	if len(chain) == 0 {
		r.condSty[key] = nil
		return nil
	}
	var cp odf.Props
	var text []odf.Props
	format := ""
	for _, s := range chain {
		cp = cp.Over(s.Props(odf.CellProps))
		if p := s.Props(odf.TextProps); !p.Empty() {
			text = append(text, p)
		}
		if ds, ok := s.El.Lookup(odf.NSStyle, "data-style-name"); ok {
			format = r.dataCode(odf.ScopeContent, ds)
		}
	}
	st := &sheet.Style{Format: format}
	st.Font = r.foldFont(sheet.Font{}, text)
	if c, ok := color(cp.Get("fo:background-color")); ok {
		st.Fill.Color = c
	}
	st.Border, _ = borders(cp)
	r.condSty[key] = st
	return st
}

// encodeStyleName returns a style's display name as its style:name: every
// character an XML name may not hold, and the underscore, written as an
// underscore, its hexadecimal code and an underscore, as LibreOffice
// encodes it (calcext:apply-style-name names the display name; ODF 1.3,
// Part 3, 19.493 style:display-name).
func encodeStyleName(s string) string {
	var b strings.Builder
	for i, c := range s {
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c > 0x7f || i > 0 && (c >= '0' && c <= '9' || c == '-' || c == '.')
		if ok {
			b.WriteRune(c)
			continue
		}
		b.WriteString("_" + strconv.FormatInt(int64(c), 16) + "_")
	}
	return b.String()
}

// maxMapRanges caps the ranges the style maps of one table give their
// conditions. Anti-DoS guard, not spec-mandated: a table holds a few
// hundred cells of conditional styles.
const maxMapRanges = 4096

// styleMaps gives the cells of the table sh whose cell style holds
// style:map conditions (ODF 1.3, Part 3, 16.3 style:map), the columns'
// default cell styles and the cells' own, those conditions, as Calc reads
// a document without calcext:conditional-formats: one conditional format
// per style, over its cells, its conditions in document order.
func (r *reader) styleMaps(sh *sheet.Sheet) {
	names := map[*sheet.Style]string{}
	for name, st := range r.cellSty {
		if st != nil {
			names[st] = name
		}
	}
	var order []string
	ranges := map[string][]sheet.Range{}
	rules := map[string][]sheet.Rule{}
	n := 0
	add := func(st *sheet.Style, rg sheet.Range) {
		name, ok := names[st]
		if !ok || n >= maxMapRanges {
			return
		}
		rs, seen := rules[name]
		if !seen {
			rs = r.mapRules(sh, name)
			rules[name] = rs
			if len(rs) > 0 {
				order = append(order, name)
			}
		}
		if len(rs) > 0 {
			n++
			ranges[name] = append(ranges[name], rg)
		}
	}
	for _, c := range sh.Columns {
		if c.Style != nil {
			add(c.Style, sheet.Range{FirstColumn: c.First, LastColumn: c.Last, LastRow: maxRows - 1})
		}
	}
	for _, rw := range sh.Rows {
		for _, c := range rw.Cells {
			if c.Style != nil {
				add(c.Style, sheet.Range{FirstRow: rw.Index, LastRow: rw.Index, FirstColumn: c.Column, LastColumn: c.Column})
			}
		}
	}
	for _, name := range order {
		if len(sh.Conditional) >= maxCondFormats {
			break
		}
		r.formulaRules = append(r.formulaRules, formulaRules{sh: sh, cond: len(sh.Conditional), read: func() []sheet.Rule { return r.mapRules(sh, name) }})
		sh.Conditional = append(sh.Conditional, sheet.Conditional{Ranges: ranges[name], Rules: rules[name]})
	}
}

// mapRules returns the conditions of the style:map elements of the cell
// style name: "cell-content()" compared with an operand,
// "cell-content-is-between(a,b)" and its negation; any other condition
// is kept with its formula.
func (r *reader) mapRules(sh *sheet.Sheet, name string) []sheet.Rule {
	st := r.styles.Style(odf.ScopeContent, odf.FamilyCell, name)
	if st == nil {
		return nil
	}
	var out []sheet.Rule
	for _, m := range st.El.Children {
		if !m.Is(odf.NSStyle, "map") || len(out) >= maxCondRules {
			continue
		}
		cond := strings.TrimSpace(m.A(odf.NSStyle, "condition"))
		var rule sheet.Rule
		switch {
		case strings.HasPrefix(cond, "cell-content()"):
			rule = r.condition(sh, strings.TrimPrefix(cond, "cell-content()"), nil, &relative{})
		case strings.HasPrefix(cond, "cell-content-is-between("):
			rule = r.condition(sh, "between("+strings.TrimPrefix(cond, "cell-content-is-between("), nil, &relative{})
		case strings.HasPrefix(cond, "cell-content-is-not-between("):
			rule = r.condition(sh, "not-between("+strings.TrimPrefix(cond, "cell-content-is-not-between("), nil, &relative{})
		case strings.HasPrefix(cond, "is-true-formula(") && strings.HasSuffix(cond, ")"):
			// ODF 1.3 Part 3, 16.3 style:map, its condition is-true-formula: the
			// formula holds for the cell.
			rule = sheet.Rule{Kind: sheet.RuleExpression, Formula: cond[len("is-true-formula(") : len(cond)-1]}
		default:
			rule = sheet.Rule{Kind: sheet.RuleExpression, Formula: cond}
		}
		if rule.Kind != sheet.RuleCellIs && !strings.HasPrefix(cond, "is-true-formula(") {
			rule = sheet.Rule{Kind: sheet.RuleExpression, Formula: cond}
		}
		base, based := cellRef(m.A(odf.NSStyle, "base-cell-address"))
		rule.Base = baseCell(rule, base, based)
		rule.Style = r.condStyle(m.A(odf.NSStyle, "apply-style-name"))
		out = append(out, rule)
	}
	return out
}
