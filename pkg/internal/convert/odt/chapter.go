package odt

import (
	"sort"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// maxChapterBlocks caps the body paragraphs whose pages the running heads
// of a document follow. Anti-DoS guard, not spec-mandated: a 500-page
// report holds some 20,000 paragraphs; a page past the cap shows the
// chapter its header or footer saved.
const maxChapterBlocks = 200_000

// chapters resolves the text:chapter fields of the headers and footers
// (ODF 1.3, Part 3, 7.3.8): the body's paragraphs in document order, the
// place of each heading among them, and where they landed once the body
// is laid out.
type chapters struct {
	// blocks are the paragraphs and headings of the body, in document
	// order, each with an ID.
	blocks []*layout.Node
	// heads are the headings, in document order, with their place in
	// blocks.
	heads []chapterHead
	// anchors holds where each block landed, by its ID ([pageFlow.placed]);
	// index holds the blocks by page and the headings by level, built from
	// anchors when a field first asks.
	anchors map[string]typeset.Dest
	index   *chapterIndex
}

// chapterIndex is the blocks of a layout by page and the headings by
// level, for the lookups of [chapters.at]: each field of each page asks,
// so that a scan of the blocks a field costs the product of the fields,
// the pages and the blocks.
type chapterIndex struct {
	// reached[i] is the greatest page the blocks up to i landed on;
	// onPage holds the blocks of each page, in document order.
	reached []int
	onPage  map[int][]int
	// upTo holds, for each outline level, the indexes in [chapters.heads]
	// of the headings of that level or a higher one, built when a field
	// first asks.
	upTo map[int][]int
}

// setAnchors records where the body's blocks landed in a layout.
func (ch *chapters) setAnchors(anchors map[string]typeset.Dest) {
	ch.anchors, ch.index = anchors, nil
}

// indexed returns the index of the blocks and headings, building it from
// the anchors.
func (ch *chapters) indexed() *chapterIndex {
	if ch.index != nil {
		return ch.index
	}
	x := &chapterIndex{reached: make([]int, len(ch.blocks)), onPage: map[int][]int{}, upTo: map[int][]int{}}
	top := 0
	for i, n := range ch.blocks {
		if d, ok := ch.anchors[n.ID]; ok {
			top = max(top, d.Page)
			x.onPage[d.Page] = append(x.onPage[d.Page], i)
		}
		x.reached[i] = top
	}
	ch.index = x
	return x
}

// levelHeads returns the indexes in [chapters.heads] of the headings of
// level or a higher level, in document order.
func (ch *chapters) levelHeads(x *chapterIndex, level int) []int {
	if hs, ok := x.upTo[level]; ok {
		return hs
	}
	hs := []int{}
	for i := range ch.heads {
		if ch.heads[i].level <= level {
			hs = append(hs, i)
		}
	}
	x.upTo[level] = hs
	return hs
}

// chapterHead is a heading and its index in [chapters.blocks].
type chapterHead struct {
	heading
	at int
}

// maxRunningHeadPasses caps the layouts the chapter fields of a document
// add: a page whose header or footer grows with the chapter it shows is
// laid out again on a page box that holds it, which may move the
// headings. Anti-DoS guard, not spec-mandated: one more layout settles a
// header that grows on some pages, a second one the pages it moved.
//
// # Corpus evidence
//
//   - probe, odt: LibreOffice of gotenberg/gotenberg:9.10.3 grows the
//     header of a page whose chapter field shows a heading of two lines,
//     where the saved content holds one, by a line, and the body starts
//     a line lower on that page alone.
const maxRunningHeadPasses = 2

// hasChapterField reports whether the styles of the document, its master
// pages' headers and footers, hold a text:chapter field.
func hasChapterField(root *odf.Element) bool {
	if root == nil {
		return false
	}
	stack := []*odf.Element{root}
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if e.Is(odf.NSText, "chapter") {
			return true
		}
		stack = append(stack, e.Children...)
	}
	return false
}

// collectChapters records the paragraphs and headings of the body root in
// document order, giving each an ID, for the running heads of its pages.
// Notes and anchored frames are left out: their pages are their call's
// and their anchor's.
func (b *builder) collectChapters(root *layout.Node) {
	c := &chapters{blocks: bodyBlocks(root)}
	byNode := make(map[*layout.Node]int, len(b.headings))
	for i, h := range b.headings {
		byNode[h.node] = i
	}
	for i, k := range c.blocks {
		if k.ID == "" {
			k.ID = "\x00chap" + strconv.Itoa(i)
		}
		if j, ok := byNode[k]; ok {
			c.heads = append(c.heads, chapterHead{heading: b.headings[j], at: i})
		}
	}
	b.chapters = c
}

// bodyBlocks returns the paragraphs and headings of the body root in
// document order, at most [maxChapterBlocks]: those of the text, its
// lists and sections, not those of tables, notes and anchored frames.
func bodyBlocks(root *layout.Node) []*layout.Node {
	var out []*layout.Node
	var walk func(n *layout.Node, depth int)
	walk = func(n *layout.Node, depth int) {
		if depth > odf.MaxDepth || len(out) >= maxChapterBlocks {
			return
		}
		for _, k := range n.Children {
			if k.Kind != layout.Element || k.Footnote != nil || k.Role == "Table" || k.Style != nil && (k.Style.Float != css.FloatNone || k.Style.Position == css.Absolute) {
				continue
			}
			if k.Role == "P" || strings.HasPrefix(k.Role, "H") && len(k.Role) == 2 {
				out = append(out, k)
				continue
			}
			walk(k, depth+1)
		}
	}
	walk(root, 0)
	return out
}

// placed is the layout's Placed: where the body's blocks landed.
func (f *pageFlow) placed(anchors map[string]typeset.Dest) {
	if f.b.chapters != nil {
		f.b.chapters.setAnchors(anchors)
	}
}

// chapterField builds a text:chapter field (ODF 1.3, Part 3, 7.3.8) of a
// header or footer laid out for a page: the heading of text:outline-level
// or a higher level in effect at the page's first paragraph in a header,
// at its last in a footer; in a header whose page starts before any such
// heading, the first one on the page. Anywhere else, and while a header
// is measured, the field shows the content the document saved.
//
// # Corpus evidence
//
//   - probe, odt: Writer heads a page whose first paragraph follows
//     "Beta" with "Beta" though "Gamma" starts lower on the page, and
//     foots it with "Gamma"; a first page without a heading shows
//     nothing; a page that starts with an empty paragraph before the
//     document's first heading shows that heading; a level 2 field
//     shows the level 1 heading after its last level 2 one.
func (b *builder) chapterField(c *odf.Element, t textState, out *[]*layout.Node, ws *wsState, depth int) {
	ch := b.chapters
	if b.hf == nil || b.hf.page == 0 || ch == nil || ch.anchors == nil {
		b.inline(c, t, out, ws, depth)
		return
	}
	level := 1
	if v, err := intconv.Atoi(c.A(odf.NSText, "outline-level")); err == nil && v >= 1 {
		level = min(v, odf.MaxListLevels)
	}
	h, ok := ch.at(b.hf.page, level, b.hf.footer)
	if !ok {
		ws.space = false
		return
	}
	*out = append(*out, b.run(chapterText(h, c.A(odf.NSText, "display")), t))
	ws.space = false
}

// at returns the heading of level or a higher level in effect on page
// (1-based): at its first block, or with foot at its last; at the start of
// a page before any such heading, the first one on the page.
func (ch *chapters) at(page, level int, foot bool) (heading, bool) {
	x := ch.indexed()
	// The blocks of the page before the first block past it, in document
	// order.
	stop := sort.Search(len(x.reached), func(i int) bool { return x.reached[i] > page })
	on := x.onPage[page]
	on = on[:sort.Search(len(on), func(i int) bool { return on[i] >= stop })]
	if len(on) == 0 {
		return heading{}, false
	}
	first, last := on[0], on[len(on)-1]
	upTo := first
	if foot {
		upTo = last
	}
	hs := ch.levelHeads(x, level)
	k := sort.Search(len(hs), func(k int) bool { return ch.heads[hs[k]].at > upTo })
	switch {
	case k > 0:
		return ch.heads[hs[k-1]].heading, true
	case !foot && k < len(hs) && ch.heads[hs[k]].at <= last:
		return ch.heads[hs[k]].heading, true
	}
	return heading{}, false
}

// chapterText returns what a text:chapter field shows of heading h for
// text:display (ODF 1.3, Part 3, 19.814): its text, its number as drawn
// with the outline level's prefix and suffix, both a space apart, or with
// plain-number the numbers alone, the default number-and-name.
//
// # Corpus evidence
//
//   - probe, odt: Writer prints "Ch 1.", "Ch 1. Alpha", "1" and "1
//     Alpha" for a heading numbered "Ch 1." followed by a tab, "1.a)" and
//     "1.a Alpha sub" for a level of two display levels, suffix ")".
func chapterText(h heading, display string) string {
	number := strings.TrimRight(h.label, "\t \n")
	switch display {
	case "name":
		return h.text
	case "number":
		return number
	case "plain-number":
		return h.plain
	case "plain-number-and-name":
		number = h.plain
	}
	if number == "" {
		return h.text
	}
	return number + " " + h.text
}

// plainOutlineNumber returns the number of the outline label lbl of a
// heading at level without what follows it and without its level's
// prefix and suffix (ODF 1.3, Part 3, 19.502 style:num-prefix, 19.503
// style:num-suffix).
func (b *builder) plainOutlineNumber(level int, lbl string) string {
	s := strings.TrimRight(lbl, "\t \n")
	os := b.styles.Outline
	if os == nil || level < 1 || level > odf.MaxListLevels || os.Levels[level-1] == nil {
		return s
	}
	el := os.Levels[level-1].El
	s = strings.TrimPrefix(s, el.A(odf.NSStyle, "num-prefix"))
	return strings.TrimSpace(strings.TrimSuffix(s, el.A(odf.NSStyle, "num-suffix")))
}
