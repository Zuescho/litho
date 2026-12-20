package plaintext

import (
	"context"
	"fmt"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// tabRuneCost is what one character of a source line that holds a tab costs
// the conversion's memory budget while it is shaped and broken into lines:
// the shaped paragraph's per-character state and the shaper's buffers, as
// text.Fonts.Layout charges a line without one. The glyphs the lines keep
// are charged apart, as glyph runs.
const tabRuneCost = 256

// tabEps is the slack of the tab stop arithmetic, in points: an advance
// that reaches a stop within it lands on the stop.
const tabEps = 1e-6

// space is the space of the conversion's style: its advance, which tab stops
// are counted in, and the glyph run of one space, which marks where a tab
// starts so that the text of a page keeps its columns apart.
type space struct {
	advance float64
	glyph   *typeset.Text
	// measured reports that advance and glyph are set.
	measured bool
}

// measureSpace shapes one space in the conversion's style. The glyph run's
// charge is given back: each copy a tab draws is charged where it is placed.
func (l *layouter) measureSpace(ctx context.Context) error {
	if l.space.measured {
		return nil
	}
	l.space.measured = true
	p, _, err := l.fonts.Shape(ctx, []text.ParagraphRun{{Text: " ", Style: l.style}}, text.ParagraphOptions{})
	if err != nil {
		return fmt.Errorf("measuring a space: %w", err)
	}
	l.space.advance = 0.25 * l.opts.FontSize
	if p.Len() == 1 {
		l.space.advance = p.Advance(0)
	}
	for _, sp := range p.Line(0, p.Len(), false).Spans {
		if sp.Text != nil && len(sp.Text.Glyphs) == 1 {
			l.space.glyph = sp.Text
			l.mem.Release(limits.TextCost(1, 1))
		}
	}
	return nil
}

// tabbed lays s, a piece of one source line that holds a tab, out at the
// line width and places its lines. A tab advances to the next tab stop, a
// multiple of [Options.TabWidth] times the advance of a space counted from
// the start of the line it lands on, the one after when the next lies
// closer than half a space, as CSS Text 3, 4.2 places a preserved tab and
// Chromium prints one of white-space: pre-wrap text; a tab hangs at the end
// of a line, and the line may break after it, as after a space. A tab draws
// the spaces that fit its advance, so that the text a reader extracts keeps
// the columns apart.
//
// Where every character of the piece is a space wide and every tab lands on
// the piece's first line, the stops fall where a terminal's columns do, and
// the piece is laid out as the spaces its tabs expand to, glyph for glyph
// as a monospaced family prints them.
//
// The piece is cut at the forced breaks [text.Preserve] starts a new line
// at, as [text.Fonts.Layout] cuts it.
//
// # Corpus evidence
//
//   - probe, html: the pinned Chromium prints white-space: pre-wrap text
//     of Liberation Serif at 12 points with tab-size 8 with each text after
//     a tab at the next multiple of 24 points from the line's start
//     ("WWW", 34 points, then b at 48), the stop after when the next is
//     closer than 1.5 points (22 x and a W, 143.3 points, then a at 168),
//     and the text of a tab past the line's end at the start of the next
//     line, whose next tab goes to 24 points from that line's start; DejaVu
//     Sans Mono at stops 57.8 points apart, those of a wrapped line counted
//     from its start too.
func (l *layouter) tabbed(ctx context.Context, s string) error {
	for _, part := range splitForced(s) {
		var err error
		if strings.ContainsRune(part, '\t') {
			err = l.tabbedPart(ctx, part)
		} else {
			err = l.paragraph(ctx, part)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// splitForced returns s cut at the forced breaks a source line can hold,
// the breaks left out; a break at the end of s starts no part.
func splitForced(s string) []string {
	var parts []string
	start := 0
	for i, r := range s {
		switch r {
		case '\v', '\u0085', '\u2028', '\u2029':
			parts = append(parts, s[start:i])
			start = i + utf8.RuneLen(r)
		}
	}
	if start < len(s) || len(parts) == 0 {
		parts = append(parts, s[start:])
	}
	return parts
}

// A piece of a source line shapes as at most one run a character, its tabs
// and the text between them: the constant fails the build if a piece can
// hold more runs than text.Fonts.Shape takes.
const _ uint = text.MaxLayoutRuns - maxParagraphRunes

// tabLine is a piece of a source line shaped with its tabs as objects.
type tabLine struct {
	p *text.Paragraph
	// runs are the runs p was shaped from: a tab is an object run.
	runs []text.ParagraphRun
}

// tab reports whether the character at i is a tab.
func (t *tabLine) tab(i int) bool { return t.runs[t.p.RunOf(i)].Object != nil }

// tabbedPart lays out s, a piece of a source line without forced breaks
// that holds a tab, as [layouter.tabbed] says.
func (l *layouter) tabbedPart(ctx context.Context, s string) error {
	if err := l.measureSpace(ctx); err != nil {
		return err
	}
	obj := &text.Object{Tab: true, BreakAs: ' ', Ascent: l.ascent, Descent: l.descent}
	var t tabLine
	chars := 0
	for i, seg := range strings.Split(s, "\t") {
		if i > 0 {
			t.runs = append(t.runs, text.ParagraphRun{Object: obj})
			chars++
		}
		// Control characters draw nothing and take no place, as
		// text.Fonts.Layout drops them.
		seg = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, seg)
		if seg != "" {
			t.runs = append(t.runs, text.ParagraphRun{Text: seg, Style: l.style})
			chars += utf8.RuneCountInString(seg)
		}
	}
	if err := l.mem.ChargeUnits(int64(chars), tabRuneCost, "text being shaped"); err != nil {
		return err
	}
	defer l.mem.Release(int64(chars) * tabRuneCost)
	p, rep, err := l.fonts.Shape(ctx, t.runs, text.ParagraphOptions{})
	if err != nil {
		return fmt.Errorf("laying out a line of text: %w", err)
	}
	defer p.Release()
	t.p = p
	ends := l.breakTabbed(&t)
	if l.columnsAgree(&t, ends) {
		return l.paragraph(ctx, expandTabs(s, l.opts.TabWidth))
	}
	first, start := 0, 0
	for i, end := range ends {
		if err := ctx.Err(); err != nil {
			return err
		}
		var out []*typeset.Text
		for _, sp := range p.Line(start, end, true).Spans {
			switch {
			case sp.Text != nil:
				out = append(out, sp.Text)
			case l.space.glyph != nil && sp.End == sp.Start+1 && t.tab(sp.Start):
				g, err := l.tabSpaces(sp.X, sp.Width)
				if err != nil {
					return err
				}
				out = append(out, g)
			}
		}
		merged := mergeRuns(out)
		// Each run of out is charged as a run ([limits.TextCost]); the
		// page gives back those merged holds ([typeset.TextHeld]).
		l.mem.Release(int64(len(out)-len(merged)) * limits.RunCost)
		if err := l.place(ctx, merged); err != nil {
			return err
		}
		if i == 0 {
			first = l.pages
		}
		start = end
	}
	l.report(rep, first)
	return nil
}

// mergeRuns joins each glyph run of runs, a line's in visual order, to the
// one before it when the two draw alike, so that a line whose tabs part its
// text holds one run, and one marked-content sequence, as a line without a
// tab does.
func mergeRuns(runs []*typeset.Text) []*typeset.Text {
	var out []*typeset.Text
	for _, r := range runs {
		if n := len(out); n > 0 && drawAlike(out[n-1], r) {
			a := out[n-1]
			hs := a.HScale
			if hs == 0 {
				hs = 1
			}
			// The positions are written unscaled: the run's HScale scales
			// them back.
			dx := (r.Origin.X - a.Origin.X) / hs
			at := len(a.Glyphs)
			a.AppendGlyphs(r, 0, len(r.Glyphs))
			for k := at; k < len(a.Glyphs); k++ {
				a.Glyphs[k].X += dx
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

// drawAlike reports whether the glyphs of b draw as they would in a, on
// a's baseline.
func drawAlike(a, b *typeset.Text) bool {
	return a.Face == b.Face && a.Size == b.Size && a.Color == b.Color && a.Origin.Y == b.Origin.Y &&
		a.HScale == b.HScale && a.Skew == b.Skew && a.Stroke == 0 && b.Stroke == 0 &&
		a.Outline == nil && b.Outline == nil && a.Palette == nil && b.Palette == nil &&
		a.Invisible == b.Invisible && a.Upright == b.Upright && a.Combined == b.Combined &&
		a.Mirror == b.Mirror && a.Plain == b.Plain && a.Order == b.Order && a.Parent == b.Parent
}

// tabSpaces returns the spaces a tab of advance w at offset x draws: as many
// as fit its advance, one at least, from its start, so that the text a
// reader extracts holds a run of spaces between the columns, as the spaces
// a terminal expands the tab to. A tab advances at most TabWidth spaces and
// a half ([layouter.tabWidth]), so it draws at most TabWidth + 1.
func (l *layouter) tabSpaces(x, w float64) (*typeset.Text, error) {
	n := 1
	if l.space.advance > tabEps {
		n = int(min(max(math.Floor(w/l.space.advance+tabEps), 1), maxTabWidth+1))
	}
	if err := l.mem.Charge(limits.TextCost(1, int64(n)), "glyph runs"); err != nil {
		return nil, err
	}
	g := *l.space.glyph
	g.Origin = typeset.Point{X: x}
	g.DropGlyphs()
	g.Glyphs = make([]typeset.Glyph, 0, n)
	hs := g.HScale
	if hs == 0 {
		hs = 1
	}
	for i := range n {
		g.AppendGlyphs(l.space.glyph, 0, 1)
		// The positions are written unscaled: the run's HScale scales
		// them back.
		g.Glyphs[i].X = float64(i) * l.space.advance / hs
	}
	return &g, nil
}

// columnsAgree reports whether the tabs of t land where a terminal's
// columns put them: every character other than a tab a space wide, and
// every tab on the first line, whose end is ends[0].
func (l *layouter) columnsAgree(t *tabLine, ends []int) bool {
	for i := range t.p.Len() {
		if t.tab(i) {
			if i >= ends[0] {
				return false
			}
			continue
		}
		if math.Abs(t.p.Advance(i)-l.space.advance) > tabEps {
			return false
		}
	}
	return true
}

// expandTabs returns s with each tab replaced by the spaces that bring it to
// the next multiple of width characters.
func expandTabs(s string, width int) string {
	var b strings.Builder
	col := 0
	for _, r := range s {
		if r == '\t' {
			n := width - col%width
			b.WriteString(strings.Repeat(" ", n))
			col += n
			continue
		}
		b.WriteRune(r)
		col++
	}
	return b.String()
}

// tabWidth returns the advance of a tab at offset x of its line: to the next
// stop, the one after when the next lies closer than half a space.
func (l *layouter) tabWidth(x float64) float64 {
	// The products are rounded on their own, so that no platform fuses
	// them with the sums after them.
	step := float64(float64(l.opts.TabWidth) * l.space.advance)
	if step <= tabEps {
		return 0
	}
	next := float64((math.Floor(x/step+tabEps) + 1) * step)
	if next-x < l.space.advance/2 {
		next += step
	}
	return next - x
}

// breakTabbed sets the advance of each tab of t and returns the end of each
// of its lines, the last at its end: a greedy break at the last opportunity
// that fits the line width, a word wider than the line at a grapheme
// boundary, a grapheme wider than the line alone on its line, and the
// spaces and tabs at a line's end hanging past it, as text.Fonts.Layout
// breaks a line.
func (l *layouter) breakTabbed(t *tabLine) []int {
	n := t.p.Len()
	var ends []int
	for start := 0; start < n; {
		end := l.breakLine(t, start)
		ends = append(ends, end)
		start = end
	}
	if len(ends) == 0 {
		ends = append(ends, n)
	}
	return ends
}

// hangs reports whether the character at i hangs at a line's end: a space
// or a tab.
func (t *tabLine) hangs(i int) bool {
	return t.tab(i) || text.IsHangingSpace(t.p.Rune(i))
}

// breakLine returns the end of the line of t that starts at start, past
// start.
func (l *layouter) breakLine(t *tabLine, start int) int {
	p := t.p
	n := p.Len()
	x := 0.0
	last := -1
	for i := start; i < n; i++ {
		if i > start && p.Break(i) != text.NoBreak {
			last = i
		}
		w := p.Advance(i)
		if t.tab(i) {
			w = l.tabWidth(x)
			p.SetAdvance(i, w)
		}
		if x+w > l.width+tabEps && !t.hangs(i) {
			if last > start {
				return last
			}
			j := i
			for j > start && !p.GraphemeStart(j) {
				j--
			}
			if j == start {
				// Not even the first grapheme fits: it takes the line
				// alone.
				for j = i + 1; j < n && !p.GraphemeStart(j); j++ {
				}
			}
			for j < n && t.hangs(j) {
				j++
			}
			return j
		}
		x += w
	}
	return n
}
