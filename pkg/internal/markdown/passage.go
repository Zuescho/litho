package markdown

import (
	"cmp"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/models"
)

// passage is the text of a block, read as one line. The structure names its
// content before a page is read ([writer.passage]), each page adds what it
// holds of it ([writer.readPage]), and [passage.inline] puts it together.
type passage struct {
	pieces []piece
	done   bool
	text   string
	page   int
}

// piece is what a page holds of a passage between two other pages: a run of
// glyphs, assembled as text extraction assembles them.
type piece struct {
	page int
	// at is the place in the passage of the first content of the piece.
	at     int
	glyphs int
	text   string
	marks  []markPiece
	links  []linkPiece
}

// markPiece is the part of a piece an inline element holds, [from, to) in the
// glyphs of the piece.
type markPiece struct {
	mark     *inlineMark
	from, to int
	text     string
}

// linkPiece is the part of a piece that sits inside a link to a URI.
type linkPiece struct {
	link     Link
	from, to int
	text     string
}

// inlineMark is an inline element of a passage that Markdown writes with a
// delimiter.
type inlineMark struct {
	mark
	// outer is the one that holds it, nil when none does.
	outer *inlineMark
	// order places it among those of its passage: after those it holds.
	order int
}

// visit asks a page for content.
type visit struct {
	content *pageContent
	// passage takes the content. nil leaves it out: its glyphs count as
	// written, so that they are not kept as text the structure does not
	// reach.
	passage *passage
	// at is the place of the content in the passage.
	at int
	// inner is the innermost mark that holds the content, nil when none does.
	inner *inlineMark
}

// ask adds v to what its page is asked for.
func (w *writer) ask(v visit) {
	w.visits[v.content.page] = append(w.visits[v.content.page], v)
}

// passage asks the pages for the content of n.
func (w *writer) passage(n *node) *passage {
	p := new(passage)
	at, order := 0, 0
	var walk func(n *node, outer *inlineMark)
	walk = func(n *node, outer *inlineMark) {
		if n.content != nil {
			w.ask(visit{content: n.content, passage: p, at: at, inner: outer})
			at++
		}
		inner := outer
		if m, ok := inlineMarks[n.role]; ok {
			inner = &inlineMark{mark: m, outer: outer}
		}
		for _, kid := range n.kids {
			walk(kid, inner)
		}
		if inner != outer {
			inner.order = order
			order++
		}
	}
	walk(n, nil)
	return p
}

// leaveOut has the pages leave the content of n out.
func (w *writer) leaveOut(n *node) {
	if n.content != nil {
		w.ask(visit{content: n.content})
	}
	for _, kid := range n.kids {
		w.leaveOut(kid)
	}
}

// readPage reads the page at index i, gives the passages what it holds of
// them, and keeps the text no block holds. It reports whether the structure
// reaches a glyph of the page.
func (w *writer) readPage(i int, read Reader) (bool, error) {
	if err := w.ctx.Err(); err != nil {
		return false, err
	}
	page, err := read(w.ctx, i)
	if err != nil {
		return false, err
	}
	glyphs := newGlyphIndex(page)
	used := make([]bool, len(page.Shown.Elements))
	reached := false
	// take returns the glyphs of the content v asks for that no visit before
	// it took.
	take := func(v visit) []int {
		all := glyphs.of(v.content)
		v.content.shows = len(all) > 0
		reached = reached || v.content.shows
		var free []int
		for _, k := range all {
			if !used[k] {
				used[k] = true
				free = append(free, k)
			}
		}
		return free
	}
	visits := w.visits[i]
	w.visits[i] = nil
	for k := 0; k < len(visits); {
		p := visits[k].passage
		if p == nil {
			take(visits[k])
			k++
			continue
		}
		run := pieceRun{w: w, page: page, piece: piece{page: i, at: visits[k].at}}
		for next := visits[k].at; k < len(visits) && visits[k].passage == p && visits[k].at == next; next++ {
			run.add(take(visits[k]), visits[k].inner)
			k++
		}
		if len(run.indices) > 0 {
			p.pieces = append(p.pieces, run.end())
		}
	}
	w.left[i] = w.leftovers(i, page, used)
	return reached, nil
}

// pieceRun gathers the glyphs of one piece.
type pieceRun struct {
	w       *writer
	page    Content
	piece   piece
	indices []int
	// at is the place in piece.marks of each mark met.
	at map[*inlineMark]int
}

// add appends the glyphs of a content that inner holds.
func (r *pieceRun) add(glyphs []int, inner *inlineMark) {
	if len(glyphs) == 0 {
		return
	}
	from := len(r.indices)
	r.indices = append(r.indices, glyphs...)
	for m := inner; m != nil; m = m.outer {
		k, met := r.at[m]
		if !met {
			if r.at == nil {
				r.at = make(map[*inlineMark]int)
			}
			k = len(r.piece.marks)
			r.at[m] = k
			r.piece.marks = append(r.piece.marks, markPiece{mark: m, from: from})
		}
		r.piece.marks[k].to = len(r.indices)
	}
}

// end returns the piece, its texts assembled.
func (r *pieceRun) end() piece {
	p := &r.piece
	p.glyphs = len(r.indices)
	p.text = r.text(0, p.glyphs)
	for k := range p.marks {
		m := &p.marks[k]
		m.text = r.text(m.from, m.to)
	}
	p.links = linkRuns(r.page, r.indices)
	for k := range p.links {
		l := &p.links[k]
		l.text = r.text(l.from, l.to)
	}
	return *p
}

// text assembles the glyphs [from, to) of the piece into one line, line breaks
// read as spaces.
func (r *pieceRun) text(from, to int) string {
	if r.piece.text != "" && from == 0 && to == len(r.indices) {
		return r.piece.text
	}
	return collapse(r.page.Shown.TextOf(r.w.ctx, r.indices[from:to]))
}

// inline returns the passage as one line of Markdown, and the page of its
// first glyph, -1 when it reads as no text.
func (p *passage) inline() (string, int) {
	if !p.done {
		p.done = true
		p.text, p.page = p.assemble()
		p.pieces = nil
	}
	return p.text, p.page
}

// spanText is a span with the text it reads as.
type spanText struct {
	span
	text string
}

// join adds text to s, which then ends at glyph to.
func (s *spanText) join(text string, to int) {
	s.to = to
	s.text = joinText(s.text, text)
}

func joinText(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	return a + " " + b
}

// assemble is [passage.inline] without what it remembers.
func (p *passage) assemble() (string, int) {
	if len(p.pieces) == 0 {
		return "", -1
	}
	// The pages came in their order, and the passage may read them in another.
	slices.SortFunc(p.pieces, func(a, b piece) int { return cmp.Compare(a.at, b.at) })

	texts := make([]string, 0, len(p.pieces))
	marks := make(map[*inlineMark]*spanText)
	var links []*spanText
	var open *Link // the link the last glyph so far sits in
	base := 0
	for i := range p.pieces {
		piece := &p.pieces[i]
		if piece.text != "" {
			texts = append(texts, piece.text)
		}
		for _, m := range piece.marks {
			s, met := marks[m.mark]
			if !met {
				s = &spanText{span: span{from: base + m.from, mark: m.mark.mark}}
				marks[m.mark] = s
			}
			s.join(m.text, base+m.to)
		}
		if len(piece.links) == 0 || piece.links[0].from > 0 {
			open = nil
		}
		for k := range piece.links {
			l := &piece.links[k]
			if open == nil || k > 0 || *open != l.link {
				links = append(links, &spanText{span: span{from: base + l.from, mark: linkMark(l.link)}})
			}
			links[len(links)-1].join(l.text, base+l.to)
			open = nil
			if l.to == piece.glyphs {
				open = &l.link
			}
		}
		base += piece.glyphs
	}
	text := strings.Join(texts, " ")
	if text == "" {
		return "", -1
	}

	ordered := make([]*inlineMark, 0, len(marks))
	for m := range marks {
		ordered = append(ordered, m)
	}
	slices.SortFunc(ordered, func(a, b *inlineMark) int { return cmp.Compare(a.order, b.order) })
	spans := make([]*spanText, 0, len(marks)+len(links))
	for _, m := range ordered {
		spans = append(spans, marks[m])
	}
	return render(text, place(text, append(spans, links...))), p.pieces[0].page
}

// place finds where spans sit in text, and returns those that nest.
func place(text string, spans []*spanText) []interval {
	sort.SliceStable(spans, func(a, b int) bool {
		if spans[a].from != spans[b].from {
			return spans[a].from < spans[b].from
		}
		return spans[a].to > spans[b].to
	})
	var placed []interval
	cursor := 0
	for _, s := range spans {
		if s.text == "" {
			continue
		}
		at := strings.Index(text[cursor:], s.text)
		if at < 0 {
			continue
		}
		iv := interval{start: cursor + at, end: cursor + at + len(s.text), mark: s.mark}
		cursor = iv.start
		if nests(placed, iv) {
			placed = append(placed, iv)
		}
	}
	return placed
}

// linkRuns returns the runs of the glyphs at indices that sit inside a link
// to a URI, without their text.
func linkRuns(page Content, indices []int) []linkPiece {
	if len(page.Links) == 0 {
		return nil
	}
	var runs []linkPiece
	for i, k := range indices {
		link, ok := linkAt(page.Links, page.Shown.Elements[k])
		if !ok {
			continue
		}
		if n := len(runs); n > 0 && runs[n-1].to == i && runs[n-1].link == link {
			runs[n-1].to++
			continue
		}
		runs = append(runs, linkPiece{link: link, from: i, to: i + 1})
	}
	return runs
}

// linkAt returns the link whose rectangle holds the middle of the glyph el.
func linkAt(links []Link, el models.TextElement) (Link, bool) {
	x := el.X + float64(detmath.Cos(el.Angle)*el.Width/2)
	y := el.Y + float64(detmath.Sin(el.Angle)*el.Width/2) + float64(math.Abs(el.FontSize)*0.3)
	for _, link := range links {
		r := link.Rect
		x0, x1 := min(r[0], r[2]), max(r[0], r[2])
		y0, y1 := min(r[1], r[3]), max(r[1], r[3])
		if x >= x0 && x <= x1 && y >= y0 && y <= y1 {
			return link, true
		}
	}
	return Link{}, false
}

// linkMark returns the delimiters of link.
func linkMark(link Link) mark {
	return mark{open: "[", close: "](" + linkDestination(link.URI) + ")"}
}

// glyphIndex finds the glyphs of a page by marked-content identifier or by
// the content bytes that drew them.
type glyphIndex struct {
	byMCID map[int][]int
	// byOffset holds the glyphs that sit at a byte offset of the content,
	// sorted by that offset and then by index.
	byOffset []offsetGlyph
}

type offsetGlyph struct {
	offset, index int
}

func newGlyphIndex(page Content) *glyphIndex {
	g := &glyphIndex{byMCID: make(map[int][]int)}
	for i, el := range page.Shown.Elements {
		if el.MCID >= 0 {
			g.byMCID[el.MCID] = append(g.byMCID[el.MCID], i)
		}
		if op := page.Shown.PageOps[i]; op >= 0 && op < len(page.Ranges) {
			g.byOffset = append(g.byOffset, offsetGlyph{page.Ranges[op].Start, i})
		}
	}
	sort.SliceStable(g.byOffset, func(a, b int) bool { return g.byOffset[a].offset < g.byOffset[b].offset })
	return g
}

// of returns the glyphs c names, in content order.
func (g *glyphIndex) of(c *pageContent) []int {
	if c.mcid >= 0 {
		return g.byMCID[c.mcid]
	}
	lo := sort.Search(len(g.byOffset), func(i int) bool { return g.byOffset[i].offset >= c.start })
	var indices []int
	for _, o := range g.byOffset[lo:] {
		if o.offset >= c.end {
			break
		}
		indices = append(indices, o.index)
	}
	slices.Sort(indices)
	return indices
}
