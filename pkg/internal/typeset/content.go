package typeset

import (
	"bytes"
	"context"
	"fmt"
	"math"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// maxTJElements bounds the elements of one TJ array: ISO 32000-1, Annex
// C.2, Table C.1 bounds an array at 8191 elements, so a longer run is shown
// through several TJ operators, which continue where the last one left the
// text matrix (9.4.3). It is the implementation limit halved, not a guard.
const maxTJElements = 4096

// maxStringGlyphs bounds the glyphs of one string in a TJ array: Annex C.2,
// Table C.1 bounds a string at 32767 bytes, and each glyph takes a 2-byte
// code.
const maxStringGlyphs = 8192

// ctxCheckInterval is how many fragments, glyphs or path operators the
// content writer emits between two checks of the context.
const ctxCheckInterval = 128

// alphaState is the constant alpha in force, fill (ca) and stroke (CA),
// as the ExtGState operator gs last set it (ISO 32000-1, 8.4.5, Table 58).
type alphaState struct {
	fill, stroke float64
}

// gsKey is what an ExtGState of constant alpha sets: the alpha and, when
// withBlend is set, the blend mode (ISO 32000-1, 8.4.5, Table 58, BM).
type gsKey struct {
	alpha     alphaState
	blend     BlendMode
	withBlend bool
}

// gsUse is one ExtGState a page's resources name.
type gsUse struct {
	name string
	gsKey
}

// xobjUse is one image XObject a page's resources name.
type xobjUse struct {
	name string
	ref  ast.PdfIndirectRef
}

// pageWriter builds the content stream and the resources of one page. It
// is used by one goroutine, for one page.
type pageWriter struct {
	w      *docWriter
	index  int
	width  float64
	height float64
	buf    bytes.Buffer
	// bufCharged is what the budget holds for buf past
	// pageContentAllowance, for a page's own stream (pageBuf set).
	bufCharged int64
	pageBuf    bool

	fonts     []ast.PdfIndirectRef
	fontNames map[ast.PdfIndirectRef]string
	xobjs     []xobjUse
	xobjNames map[*ImageSource]string
	gstates   []gsUse
	gsNames   map[gsKey]string
	shadings  []shUse
	masks     []maskUse
	// alpha is a stack mirroring q/Q: its top is the alpha in force.
	alpha []alphaState
	// blend is the blend mode in force, which the group writer saves and
	// restores around its q/Q.
	blend BlendMode
	// ctm maps the coordinates written at the current level to the
	// model's page coordinates, so a transparency group knows what of it
	// lies on the page (see [pageWriter.groupBox]).
	ctm Matrix
	// local maps the coordinates written at the current level to the
	// default coordinates of the stream being written, which a pattern's
	// matrix maps its space to (ISO 32000-1, 8.7.2): the page's, or a
	// form's at the moment it is painted.
	local Matrix
	// patterns are the patterns the stream names.
	patterns []xobjUse
	// forms counts the form XObjects the stream names.
	forms int
	// form is the index of the transparency group form whose content the
	// writer writes among the structure state's forms, -1 for a page or
	// an appearance (see [structState.openForm]).
	form int
	// off is the translation of the groups folded into the coordinates
	// written: a point of the model's current space is written at its
	// coordinates plus off (see [pageWriter.group]).
	off Point

	// bare writes no marked content: the stream is a widget's
	// appearance, whose content the structure tree names through the
	// annotation (see [docWriter.appearance]).
	bare bool

	// Marked content: whether a sequence is open, for which element (nil
	// for an artifact), and the greatest Order of its content.
	marked      bool
	markedElem  *StructElem
	markedOrder int
	nextMCID    int

	steps int
}

func newPageWriter(w *docWriter, index int, page *Page) *pageWriter {
	return &pageWriter{
		w:         w,
		index:     index,
		width:     page.Width,
		height:    page.Height,
		fontNames: make(map[ast.PdfIndirectRef]string),
		xobjNames: make(map[*ImageSource]string),
		gsNames:   make(map[gsKey]string),
		alpha:     []alphaState{{fill: 1, stroke: 1}},
		ctm:       Identity,
		local:     Identity,
		form:      -1,
	}
}

// step counts one fragment, glyph or path operator and checks ctx every
// [ctxCheckInterval] of them.
func (p *pageWriter) step(ctx context.Context) error {
	if p.pageBuf {
		// The buffer doubles as it grows: what it holds next is charged
		// before the growth takes it.
		if n := max(int64(p.buf.Cap()), 2*int64(p.buf.Len())) - pageContentAllowance - p.bufCharged; n > 0 {
			if err := p.w.mem.Charge(n, "the content of the page being written"); err != nil {
				return fmt.Errorf("writing page %d: %w", p.index+1, err)
			}
			p.bufCharged += n
		}
	}
	p.steps++
	if p.steps%ctxCheckInterval == 0 {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("writing page %d: %w", p.index+1, err)
		}
	}
	return nil
}

// pageContentAllowance is how much of the buffer a page's content stream
// grows in, as it is written, goes uncharged: 8 MiB, past the stream of
// any page of text or drawings a document lays out. Past it each byte
// costs one, so a page whose fills multiply into a stream of hundreds of
// megabytes is refused as it is written.
const pageContentAllowance = 8 << 20

// releaseContent gives back what the budget holds for the page's content
// buffer once the stream is compressed.
func (p *pageWriter) releaseContent() {
	p.w.mem.Release(p.bufCharged)
	p.bufCharged = 0
}

// content writes the page's content stream: the flip to the model's
// top-left, y-down coordinates, then every fragment in paint order.
func (p *pageWriter) content(ctx context.Context, content []Fragment) error {
	// The model's origin is the top-left corner with y down; PDF user space
	// has it bottom-left with y up (ISO 32000-1, 8.3.2.3). One cm maps the
	// first onto the second for the whole stream.
	fmt.Fprintf(&p.buf, "1 0 0 -1 0 %s cm\n", num(p.height))
	p.local = Matrix{A: 1, D: -1, F: round(p.height)}
	if err := p.fragments(ctx, content, 1); err != nil {
		return err
	}
	p.endMark()
	return nil
}

func (p *pageWriter) fragments(ctx context.Context, content []Fragment, opacity float64) error {
	for _, f := range content {
		if err := p.step(ctx); err != nil {
			return err
		}
		if err := p.measure(ctx, f); err != nil {
			return err
		}
		var err error
		switch f := f.(type) {
		case *Text:
			if k := p.fitScale(p.extent(f)); k != 1 {
				c := scaledText(f, p.off, k)
				err = p.fitted(k, f.Parent, f.Order, func() error { return p.text(ctx, c, opacity) })
			} else {
				err = p.text(ctx, f, opacity)
			}
		case *Image:
			if k := p.fitScale(p.extent(f)); k != 1 {
				c := scaledImage(f, p.off, k)
				err = p.fitted(k, f.Parent, f.Order, func() error { return p.image(ctx, c, opacity) })
			} else {
				err = p.image(ctx, f, opacity)
			}
		case *Path:
			if k := p.fitScale(p.extent(f)); k != 1 {
				c := scaledPath(f, p.off, k)
				err = p.fitted(k, f.Parent, f.Order, func() error { return p.path(ctx, c, opacity) })
			} else {
				err = p.path(ctx, f, opacity)
			}
		case *Group:
			err = p.group(ctx, f, opacity)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// onPage reports whether a translation by (x, y) keeps the origin within
// the page's size of the page's origin.
func (p *pageWriter) onPage(x, y float64) bool {
	return math.Abs(x) <= p.width && math.Abs(y) <= p.height
}

// extent returns the largest magnitude of the numbers f writes, the
// folded translation included, when the version bounds them, and 0
// otherwise, so a later version spends no pass on it.
func (p *pageWriter) extent(f Fragment) float64 {
	if !p.limited() {
		return 0
	}
	switch f := f.(type) {
	case *Text:
		return textExtent(f, p.off)
	case *Image:
		return imageExtent(f, p.off)
	case *Path:
		return pathExtent(f, p.off)
	}
	return 0
}

// mark opens the marked-content sequence a fragment with parent and order
// belongs to, reusing the open one when it is the same element's and order
// does not go back: a fragment painted after content it precedes in
// logical order starts a sequence of its own, which the structure tree
// then lists first (see [Text.Order]). In a tagged document (ISO
// 32000-1, 14.8) content with a parent is a sequence tagged with the
// element's role and an MCID (14.7.4.2), and content without one is an
// /Artifact (14.8.2.2). An untagged document marks nothing.
func (p *pageWriter) mark(parent *StructElem, order int) {
	st := p.w.st
	if st == nil || p.bare {
		return
	}
	if p.marked && p.markedElem == parent && (parent == nil || order >= p.markedOrder) {
		p.markedOrder = max(p.markedOrder, order)
		return
	}
	p.endMark()
	p.marked, p.markedElem, p.markedOrder = true, parent, order
	if parent == nil {
		p.buf.WriteString("/Artifact BMC\n")
		return
	}
	mcid := p.nextMCID
	p.nextMCID++
	if p.form >= 0 {
		st.addFormMCID(p.form, parent, order)
	} else {
		st.addMCID(p.index, parent, order)
	}
	// The tag is the element's role (14.7.4.2), escaped as a name.
	// SerializeName fails only on a NUL byte, which Validate refuses in a
	// role, and a bytes.Buffer write never fails.
	if _, err := writer.SerializeName(&p.buf, ast.PdfName(parent.Role)); err != nil {
		p.w.logger.Debug("typeset: structure role not a PDF name", "role", parent.Role, "error", err)
	}
	fmt.Fprintf(&p.buf, " <</MCID %d>> BDC\n", mcid)
}

// endMark closes the open marked-content sequence, if any. Sequences never
// straddle a q/Q pair: the group writer closes them on both sides.
func (p *pageWriter) endMark() {
	if p.marked {
		p.buf.WriteString("EMC\n")
		p.marked, p.markedElem = false, nil
	}
}

// setAlpha selects the constant alpha a, through an ExtGState when it
// differs from the one in force (ISO 32000-1, 8.4.5, Table 58: ca for
// filling, CA for stroking).
func (p *pageWriter) setAlpha(a alphaState) {
	p.setState(a, p.blend)
}

// setState selects the constant alpha a and the blend mode b through one
// ExtGState when either differs from the one in force (ISO 32000-1, 8.4.5,
// Table 58). The state names BM only when the blend mode changes: a gs
// operator leaves the parameters its dictionary omits as they are.
func (p *pageWriter) setState(a alphaState, b BlendMode) {
	a = alphaState{fill: round(a.fill), stroke: round(a.stroke)}
	top := &p.alpha[len(p.alpha)-1]
	if *top == a && p.blend == b {
		return
	}
	key := gsKey{alpha: a}
	if b != p.blend {
		key.blend, key.withBlend = b, true
	}
	name, ok := p.gsNames[key]
	if !ok {
		name = fmt.Sprintf("GS%d", len(p.gstates)+1)
		p.gsNames[key] = name
		p.gstates = append(p.gstates, gsUse{name: name, gsKey: key})
	}
	fmt.Fprintf(&p.buf, "/%s gs\n", name)
	*top = a
	p.blend = b
}

func (p *pageWriter) currentAlpha() alphaState {
	return p.alpha[len(p.alpha)-1]
}

// operator writes the operator op after its operands, each as [num]
// formats it, in place: a page of cells writes several for each cell.
func (p *pageWriter) operator(op string, operands ...float64) {
	b := p.buf.AvailableBuffer()
	for _, f := range operands {
		b = append(appendNum(b, f), ' ')
	}
	b = append(b, op...)
	p.buf.Write(append(b, '\n'))
}

func (p *pageWriter) color(c Color, op string) {
	p.operator(op, c.R, c.G, c.B)
}

// text writes a run as one text object (ISO 32000-1, 9.4). The font is
// selected at size 1 and the text matrix carries the size, with d negated
// so the glyphs stand upright under the page's flip, and the skew as c:
// [size 0 size*skew -size x y]. A run with a stroke or an outline is drawn
// in text rendering mode 2 (9.3.6) with that pen, a transparent run with
// an outline in mode 1, stroked alone, an invisible run in mode 3 with no
// colour set, a run with a horizontal scale under Tz (9.3.4).
// Glyphs on one baseline share TJ arrays, a glyph away from where the
// previous one's advance leaves the pen taking a TJ adjustment in
// thousandths of text space (9.4.3); a change of baseline sets a new text
// matrix. A run in a colour font switches to the Type 3 font of its
// colour glyphs and back (see [docWriter.colorCode]), filling those
// glyphs in mode 0: their descriptions paint, they have no outline to
// stroke.
func (p *pageWriter) text(ctx context.Context, t *Text, opacity float64) error {
	if len(t.Glyphs) == 0 {
		return nil
	}
	fe, err := p.w.font(ctx, t.Face)
	if err != nil {
		return err
	}
	p.mark(t.Parent, t.Order)
	o := t.Outline
	hollow := o != nil && t.Color.A <= 0
	if !t.Invisible {
		cur := p.currentAlpha()
		fill, stroke := t.Color.A*opacity, cur.stroke
		switch {
		case o != nil:
			stroke = o.Color.A * opacity
			if hollow {
				fill = cur.fill
			}
		case t.Stroke > 0:
			stroke = t.Color.A * opacity
		}
		p.setAlpha(alphaState{fill: fill, stroke: stroke})
		if !hollow {
			p.color(t.Color, "rg")
		}
	}
	switch {
	case o != nil:
		// The outline's own pen: its colour, width, join and miter limit
		// (8.4.3), the line centred on the glyph outlines (9.3.6).
		p.color(o.Color, "RG")
		miter := o.Miter
		if miter == 0 {
			miter = 10
		}
		// A dash an earlier path set would dash the outline: it is
		// cleared (8.4.3.6).
		fmt.Fprintf(&p.buf, "%s w %d j %s M [] 0 d\n", num(o.Width), o.Join, num(miter))
	case t.Stroke > 0:
		// Synthetic bold: the outline is stroked in the fill colour with
		// round joins, so no miter spikes at sharp corners (8.4.3.4).
		p.color(t.Color, "RG")
		fmt.Fprintf(&p.buf, "%s w 1 j\n", num(t.Stroke))
	}
	p.buf.WriteString("BT\n")
	mode := 0
	switch {
	case t.Invisible:
		mode = 3
	case hollow:
		mode = 1
	case o != nil, t.Stroke > 0:
		mode = 2
	}
	hs := 1.0
	if t.HScale > 0 && t.HScale != 1 {
		// Horizontal scaling (9.3.4) scales the glyphs and every advance
		// and adjustment along the baseline, so the pen moves by hs times
		// the unscaled positions the run records. It is set after the
		// first font and rendering mode.
		hs = t.HScale
	}
	var set *type3Set
	if fe.color != nil {
		set = fe.color.set(t.Palette, t.Invisible, t.Plain)
	}

	size := t.Size
	// A mirrored run negates the y components of its text matrices.
	mirror := 1.0
	if t.Mirror {
		mirror = -1
	}
	// A column of upright glyphs is written in the vertical writing mode
	// of its font, unless a horizontal scale narrows its glyphs, which
	// scales the position vector too (9.4.4).
	column := t.Upright && !t.Combined && hs == 1
	// A column whose glyphs step down by other than an em, a stacked or a
	// spaced one, gives its glyphs that advance in the font's vertical
	// metrics (9.7.4.3, W2), so a reader measures no gap between them.
	var step float64
	if column {
		step = columnStep(t.Glyphs, size)
	}
	tj := tjWriter{buf: &p.buf}
	var started bool
	var penX, baseline float64
	vadvance := 1.0
	curFont, curMode := "", 0
	gt := clusterTexts(fe.font, t)
	spans := gt.spans
	for i, g := range t.Glyphs {
		if err := p.step(ctx); err != nil {
			return err
		}
		var tc type3Code
		colour := false
		if set != nil {
			if tc, colour, err = p.w.colorCode(ctx, fe, set, g.GID, size, gt.texts[i]); err != nil {
				return err
			}
		}
		var advance float64
		var name string
		glyphMode := mode
		if colour {
			name = p.fontName(tc.font.ref)
			advance = tc.font.procs[tc.code].width / fe.color.upem
			if mode == 1 || mode == 2 {
				glyphMode = 0
			}
		} else {
			a, ok := fe.advance(g.GID)
			if !ok {
				return fmt.Errorf("%w: glyph %d not in face %q", ErrInvalidFont, g.GID, t.Face.Key)
			}
			advance = a
			if column {
				name = p.fontName(p.w.verticalRef(fe))
			} else {
				name = p.fontName(p.w.type0Ref(fe))
			}
		}
		if name != curFont || glyphMode != curMode {
			tj.end()
			if name != curFont {
				fmt.Fprintf(&p.buf, "/%s 1 Tf\n", name)
			}
			if glyphMode != curMode {
				fmt.Fprintf(&p.buf, "%d Tr\n", glyphMode)
			}
			if !started && hs != 1 {
				fmt.Fprintf(&p.buf, "%s Tz\n", num(hs*100))
			}
			curFont, curMode = name, glyphMode
		}
		if len(spans) > 0 && spans[0].start == i {
			// Marked content may sit inside a text object (ISO 32000-1,
			// 8.2, Figure 9); a TJ array may not hold it, so the array
			// ends and the next continues where it left the pen.
			tj.end()
			writeActualText(&p.buf, spans[0].text)
		}
		x, y := t.Origin.X+float64(g.X*hs), t.Origin.Y+t.GlyphY(i)
		inColumn := column && !colour
		if inColumn {
			// The glyph's vertical origin, the text position of the
			// vertical writing mode (9.7.4.3): the default position vector
			// of DW2 sets it half the glyph's width across and 0.88 em
			// above its horizontal origin, which X and Y place, in the
			// glyph's space turned as below. The pen moves down the column
			// by the default advance of one em; a glyph elsewhere along
			// the column takes a TJ adjustment, which in this mode moves
			// the next glyph down by adj/1000 of the text space unit
			// (9.4.3), and one across it a text matrix of its own.
			x = t.Origin.X + g.X
			// Every glyph asks its code's advance, an em one included:
			// one W2 entry serves each column the code stands in.
			vadvance = fe.subset.VerticalAdvance(fe.subset.Code(g.GID, gt.texts[i]), float64((size+step)/size))
			ox, oy := float64(x-float64(size*columnOriginY)), float64(y-float64(size*mirror*advance/2))
			if !started || round(oy) != round(baseline) {
				tj.end()
				fmt.Fprintf(&p.buf, "0 %s %s 0 %s %s Tm\n", num(-size*mirror), num(-size), num(ox+p.off.X), num(oy+p.off.Y))
				started, penX, baseline = true, ox, oy
			} else if adj := round((ox - penX) / size * 1000); adj != 0 {
				tj.number(adj)
				penX += float64(adj / 1000 * size)
			}
		} else if t.Upright {
			// The glyph's space turned a quarter turn counter-clockwise:
			// its x axis points up the page and its y axis left (9.4.2).
			// The horizontal scaling, which applies in text space before
			// the text matrix (9.4.4), narrows the glyph along its x axis;
			// its position is unscaled.
			x = t.Origin.X + g.X
			tj.end()
			fmt.Fprintf(&p.buf, "0 %s %s 0 %s %s Tm\n", num(-size*mirror), num(-size), num(x+p.off.X), num(y+p.off.Y))
			// A colour glyph of a column leaves the pen at its own
			// origin: the next glyph of the column sets its matrix.
			started, penX, baseline = !column, x, y
		} else if !started || round(y) != round(baseline) {
			tj.end()
			// Written in place: a text object sets a matrix for each line.
			b := appendNum(p.buf.AvailableBuffer(), size)
			b = append(b, " 0 "...)
			b = appendNum(b, size*t.Skew)
			b = append(b, ' ')
			b = appendNum(b, -size*mirror)
			b = append(b, ' ')
			b = appendNum(b, x+p.off.X)
			b = append(b, ' ')
			b = appendNum(b, y+p.off.Y)
			p.buf.Write(append(b, " Tm\n"...))
			started, penX, baseline = true, x, y
		} else if adj := round((penX - x) / (size * hs) * 1000); adj != 0 {
			// A positive adjustment moves the next glyph left (9.4.3, the
			// TJ operator), by adj/1000 of the text space unit, which the
			// text matrix scales to size points and the horizontal
			// scaling by hs.
			tj.number(adj)
			penX -= float64(adj / 1000 * size * hs)
		}
		if colour {
			tj.code(uint16(tc.code), 1)
		} else {
			tj.code(fe.subset.Code(g.GID, gt.texts[i]), 2)
		}
		if inColumn {
			penX += float64(size * vadvance)
		} else {
			penX += float64(advance * size * hs)
		}
		if len(spans) > 0 && spans[0].end == i+1 {
			tj.end()
			p.buf.WriteString("EMC\n")
			spans = spans[1:]
		}
	}
	tj.end()
	if curMode != 0 {
		// The rendering mode is graphics state that outlives the text
		// object (9.3.1): later runs fill only.
		p.buf.WriteString("0 Tr\n")
	}
	if hs != 1 {
		// So is the horizontal scaling: later runs draw at their width.
		p.buf.WriteString("100 Tz\n")
	}
	p.buf.WriteString("ET\n")
	return nil
}

// columnStep returns how much more than size most glyphs of a column step
// down from the glyph before them: the step of more than half the pairs,
// found by a majority vote in one pass and counted in a second, 0 when no
// step is.
func columnStep(glyphs []Glyph, size float64) float64 {
	pairs := len(glyphs) - 1
	if pairs < 1 {
		return 0
	}
	step := func(i int) float64 { return round(glyphs[i].X - glyphs[i-1].X - size) }
	best, votes := 0.0, 0
	for i := 1; i < len(glyphs); i++ {
		switch d := step(i); {
		case votes == 0:
			best, votes = d, 1
		case d == best:
			votes++
		default:
			votes--
		}
	}
	count := 0
	for i := 1; i < len(glyphs); i++ {
		if step(i) == best {
			count++
		}
	}
	if count*2 <= pairs {
		return 0
	}
	return best
}

// columnOriginY is the distance, in ems, from a glyph's horizontal origin
// up to its vertical origin, the second number of the default DW2 array
// of a CIDFont, [880 -1000] (ISO 32000-1, 9.7.4.3), which the fonts litho
// writes keep, and of every W2 entry they write.
const columnOriginY = 0.88

// tjWriter writes TJ arrays of hex strings and adjustments, closing an
// array at [maxTJElements] and a string at [maxStringGlyphs].
type tjWriter struct {
	buf      *bytes.Buffer
	open     bool
	inString bool
	elements int
	glyphs   int
}

func (t *tjWriter) begin() {
	if !t.open {
		t.buf.WriteByte('[')
		t.open, t.elements = true, 0
	}
}

func (t *tjWriter) closeString() {
	if t.inString {
		t.buf.WriteByte('>')
		t.inString = false
		t.elements++
	}
}

// code writes c as a code of width bytes: 2 for a Type 0 font's
// Identity-H codes, 1 for a simple font's.
func (t *tjWriter) code(c uint16, width int) {
	t.begin()
	if !t.inString {
		t.buf.WriteByte('<')
		t.inString, t.glyphs = true, 0
	}
	if width == 1 {
		fmt.Fprintf(t.buf, "%02X", c)
	} else {
		fmt.Fprintf(t.buf, "%04X", c)
	}
	t.glyphs++
	if t.glyphs >= maxStringGlyphs {
		t.closeString()
	}
	if t.elements >= maxTJElements {
		t.end()
	}
}

func (t *tjWriter) number(adj float64) {
	t.begin()
	t.closeString()
	if t.elements > 0 {
		t.buf.WriteByte(' ')
	}
	t.buf.Write(writer.AppendReal(t.buf.AvailableBuffer(), adj))
	t.buf.WriteByte(' ')
	t.elements++
	if t.elements >= maxTJElements {
		t.end()
	}
}

func (t *tjWriter) end() {
	if !t.open {
		return
	}
	t.closeString()
	t.buf.WriteString("] TJ\n")
	t.open = false
}

// fontName returns the page's resource name of the font object at ref,
// naming it on first use.
func (p *pageWriter) fontName(ref ast.PdfIndirectRef) string {
	if name, ok := p.fontNames[ref]; ok {
		return name
	}
	name := fmt.Sprintf("F%d", len(p.fonts)+1)
	p.fontNames[ref] = name
	p.fonts = append(p.fonts, ref)
	return name
}

// image places an image XObject filling the fragment's rectangle (ISO
// 32000-1, 8.9.4: an image fills the unit square of the CTM in force). The
// image's first row maps to the top of the unit square, so under the
// page's flip the matrix [w 0 0 -h x y+h] stands it upright with its top
// edge at y.
func (p *pageWriter) image(ctx context.Context, img *Image, opacity float64) error {
	r := img.Rect
	if round(r.Width) == 0 || round(r.Height) == 0 {
		// A degenerate rectangle paints nothing, and its singular matrix
		// trips some viewers.
		return nil
	}
	ref, err := p.w.image(ctx, img.Source)
	if err != nil {
		return err
	}
	name, ok := p.xobjNames[img.Source]
	if !ok {
		name = fmt.Sprintf("Im%d", len(p.xobjs)+1)
		p.xobjNames[img.Source] = name
		p.xobjs = append(p.xobjs, xobjUse{name: name, ref: ref})
	}
	p.mark(img.Parent, img.Order)
	cur := p.currentAlpha()
	p.setAlpha(alphaState{fill: opacity, stroke: cur.stroke})
	fmt.Fprintf(&p.buf, "q %s 0 0 %s %s %s cm /%s Do Q\n",
		num(r.Width), num(-r.Height), num(r.X+p.off.X), num(r.Y+r.Height+p.off.Y), name)
	return nil
}

// path writes a path object (ISO 32000-1, 8.5): its line parameters
// (8.4.3), colours (8.6.8), construction operators (8.5.2) and the
// painting operator its fill and stroke select (8.5.3, Table 60).
func (p *pageWriter) path(ctx context.Context, pa *Path, opacity float64) error {
	if len(pa.Ops) == 0 || (pa.Fill == nil && pa.Stroke == nil) {
		return nil
	}
	if pa.Fill != nil && (pa.Fill.Shading != nil || pa.Fill.Tiling != nil) {
		var err error
		if pa.Fill.Shading != nil {
			err = p.shadingFill(ctx, pa, opacity)
		} else {
			err = p.tilingFill(ctx, pa, opacity)
		}
		if err != nil {
			return err
		}
		if pa.Stroke == nil {
			return nil
		}
		pa = &Path{Ops: pa.Ops, Stroke: pa.Stroke, Parent: pa.Parent, Order: pa.Order}
	}
	p.mark(pa.Parent, pa.Order)
	a := p.currentAlpha()
	if pa.Fill != nil {
		a.fill = pa.Fill.Color.A * opacity
	}
	if pa.Stroke != nil {
		a.stroke = pa.Stroke.Color.A * opacity
	}
	p.setAlpha(a)
	if pa.Fill != nil {
		p.color(pa.Fill.Color, "rg")
	}
	if s := pa.Stroke; s != nil {
		p.color(s.Color, "RG")
		miter := s.Miter
		if miter == 0 {
			miter = 10
		}
		fmt.Fprintf(&p.buf, "%s w %d J %d j %s M [", num(s.Width), s.Cap, s.Join, num(miter))
		for i, d := range s.Dash {
			if i > 0 {
				p.buf.WriteByte(' ')
			}
			p.buf.WriteString(num(d))
		}
		fmt.Fprintf(&p.buf, "] %s d\n", num(s.DashPhase))
	}
	if err := p.ops(ctx, pa.Ops); err != nil {
		return err
	}
	evenOdd := pa.Fill != nil && pa.Fill.Rule == EvenOdd
	switch {
	case pa.Fill != nil && pa.Stroke != nil && evenOdd:
		p.buf.WriteString("B*\n")
	case pa.Fill != nil && pa.Stroke != nil:
		p.buf.WriteString("B\n")
	case evenOdd:
		p.buf.WriteString("f*\n")
	case pa.Fill != nil:
		p.buf.WriteString("f\n")
	default:
		p.buf.WriteString("S\n")
	}
	return nil
}

// ops writes path construction operators: m, l, c and h (ISO 32000-1,
// 8.5.2.1, Table 59), each point moved by the folded translation.
func (p *pageWriter) ops(ctx context.Context, ops []PathOp) error {
	ox, oy := p.off.X, p.off.Y
	for _, op := range ops {
		if err := p.step(ctx); err != nil {
			return err
		}
		switch op.Kind {
		case MoveTo:
			p.operator("m", op.P[0].X+ox, op.P[0].Y+oy)
		case LineTo:
			p.operator("l", op.P[0].X+ox, op.P[0].Y+oy)
		case CurveTo:
			p.operator("c", op.P[0].X+ox, op.P[0].Y+oy, op.P[1].X+ox, op.P[1].Y+oy, op.P[2].X+ox, op.P[2].Y+oy)
		case ClosePath:
			p.buf.WriteString("h\n")
		}
	}
	return nil
}

// group writes q, the group's transform as cm, its clip as W n or W* n
// (ISO 32000-1, 8.5.4), its opacity as an ExtGState, its content, then Q
// (8.4.2).
//
// A translation that moves the group's origin off the page is not written
// as cm: it is folded into the coordinates of what the group holds, text
// origins, path points, image rectangles, clips and shading placements
// alike, and a transform that also scales, rotates or skews takes the
// folded translation into its own cm. Content is so written near the
// page's coordinates whatever the translation the producer laid it out
// under: the engines place a page's slice of a long flow under a
// translation that grows with the page, and PDF 1.4 readers hold real
// numbers within +/-32767 (PDF Reference 1.4, Appendix C, Table C.1), a
// limit PDF/A-1 makes a rule (ISO 19005-1, 6.1.12). The sum is exact to
// the precision every number is written at. A translation within the page
// stays a cm: what the group holds is then near its own origin, and its
// numbers are shorter as they are.
//
// Without Transparency, the opacity is a constant alpha (11.6.4.4), not a
// transparency group (11.4.7): it multiplies into every child's own alpha,
// so the children blend with the backdrop one by one and two overlapping
// children show through each other. The blend mode is the graphics state's
// (11.3.5), in force for every child; BlendNormal leaves the enclosing
// group's in force, as an opacity of 1 leaves its alpha. With
// Transparency, the content is a form XObject the group paints once (see
// [pageWriter.transparencyGroup]).
//
// # Corpus evidence
//
//   - probe, html: an 87-page document of paragraphs wrote
//     1 0 0 1 56.693 -62594.7 cm on its last page and numbers past 32767
//     from page 45 on, which failed veraPDF at PDF/A-1b. Folded, its largest
//     number is 1513.7 and it passes.
//   - libreoffice/odt layout/many-paragraphs-per-page-in-6-columns.odt: wrote
//     text matrices past 32767 from page 8 on. Folded, its largest number is
//     1122.48, and the file is 2.1% smaller.
//   - libreoffice/xlsx sc/forum-mso-en4-134670.xlsx: folding every
//     translation, those within the page included, made the file 0.25%
//     larger; keeping those as cm leaves it byte for byte as it was.
func (p *pageWriter) group(ctx context.Context, g *Group, opacity float64) error {
	p.endMark()
	p.buf.WriteString("q\n")
	p.alpha = append(p.alpha, p.currentAlpha())
	saved, savedCTM, savedLocal, savedBlend := p.off, p.ctm, p.local, p.blend
	m := g.Transform
	e, f := m.E+p.off.X, m.F+p.off.Y
	det := float64(m.A*m.D) - float64(m.B*m.C)
	switch {
	case m == (Matrix{}) || m == Identity:
	case m.A == 1 && m.B == 0 && m.C == 0 && m.D == 1 && !p.onPage(e, f):
		p.off = Point{X: e, Y: f}
	case p.limited() && max(math.Abs(e), math.Abs(f)) > realLimit && det != 0 && numeric.Finite(det):
		// The translation passes what PDF 1.4 holds: the cm keeps the
		// linear part alone, and the translation, mapped back through
		// its inverse, folds into the content, which writes the numbers
		// it still cannot hold under a scale of their own.
		p.operator("cm", m.A, m.B, m.C, m.D, 0, 0)
		p.off = Point{X: (float64(m.D*e) - float64(m.C*f)) / det, Y: (float64(m.A*f) - float64(m.B*e)) / det}
		p.ctm = multiply(Matrix{A: round(m.A), B: round(m.B), C: round(m.C), D: round(m.D)}, p.ctm)
		p.local = multiply(Matrix{A: round(m.A), B: round(m.B), C: round(m.C), D: round(m.D)}, p.local)
	default:
		p.operator("cm", m.A, m.B, m.C, m.D, e, f)
		p.off = Point{}
		p.ctm = multiply(Matrix{A: round(m.A), B: round(m.B), C: round(m.C), D: round(m.D), E: round(e), F: round(f)}, p.ctm)
		p.local = multiply(Matrix{A: round(m.A), B: round(m.B), C: round(m.C), D: round(m.D), E: round(e), F: round(f)}, p.local)
	}
	if g.Clip != nil {
		if err := p.clip(ctx, g.Clip); err != nil {
			return err
		}
	}
	eff := opacity * groupOpacity(g)
	blend := p.blend
	if g.Blend != BlendNormal {
		blend = g.Blend
	}
	if g.Transparency != nil {
		if err := p.transparencyGroup(ctx, g, eff, blend); err != nil {
			return err
		}
	} else {
		switch {
		case blend != p.blend && eff < 1:
			p.setState(alphaState{fill: eff, stroke: eff}, blend)
		case blend != p.blend:
			p.setState(p.currentAlpha(), blend)
		case eff < 1:
			p.setAlpha(alphaState{fill: eff, stroke: eff})
		}
		if err := p.fragments(ctx, g.Content, eff); err != nil {
			return err
		}
	}
	p.endMark()
	p.buf.WriteString("Q\n")
	p.alpha = p.alpha[:len(p.alpha)-1]
	p.off, p.ctm, p.local, p.blend = saved, savedCTM, savedLocal, savedBlend
	return nil
}

// resources returns the page's resource dictionary (ISO 32000-1, 7.8.3).
func (p *pageWriter) resources() ast.PdfDict {
	res := ast.PdfDict{}
	if len(p.fonts) > 0 {
		fonts := ast.PdfDict{}
		for _, ref := range p.fonts {
			fonts[ast.PdfName(p.fontNames[ref])] = ref
		}
		res["Font"] = fonts
	}
	if len(p.xobjs) > 0 {
		xobjs := ast.PdfDict{}
		for _, x := range p.xobjs {
			xobjs[ast.PdfName(x.name)] = x.ref
		}
		res["XObject"] = xobjs
	}
	if len(p.gstates) > 0 || len(p.masks) > 0 {
		gs := ast.PdfDict{}
		for _, g := range p.gstates {
			d := ast.PdfDict{
				"Type": ast.PdfName("ExtGState"),
				"ca":   pdfReal(g.alpha.fill),
				"CA":   pdfReal(g.alpha.stroke),
			}
			if g.withBlend {
				d["BM"] = ast.PdfName(blendNames[g.blend])
			}
			gs[ast.PdfName(g.name)] = d
		}
		for _, m := range p.masks {
			d := ast.PdfDict{
				"Type":  ast.PdfName("ExtGState"),
				"ca":    pdfReal(m.alpha.fill),
				"CA":    pdfReal(m.alpha.stroke),
				"SMask": m.smask,
			}
			if m.withBlend {
				d["BM"] = ast.PdfName(blendNames[m.blend])
			}
			gs[ast.PdfName(m.name)] = d
		}
		res["ExtGState"] = gs
	}
	if len(p.shadings) > 0 {
		sh := ast.PdfDict{}
		for _, s := range p.shadings {
			sh[ast.PdfName(s.name)] = s.ref
		}
		res["Shading"] = sh
	}
	if len(p.patterns) > 0 {
		pats := ast.PdfDict{}
		for _, pt := range p.patterns {
			pats[ast.PdfName(pt.name)] = pt.ref
		}
		res["Pattern"] = pats
	}
	return res
}
