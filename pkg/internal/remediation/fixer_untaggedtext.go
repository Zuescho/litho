package remediation

import (
	"cmp"
	"context"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/compliance"
	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/graphics"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/internal/heuristics"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/typography"
	"github.com/gotenberg/litho/pkg/models"
)

// untaggedFurnitureTol is how far, in points, the repeats of a running header
// or footer may sit from one distance to the page edge. It is auto-tagging's
// tolerance, a tuning constant, not spec-mandated: a producer sets a running
// head at one position on every page.
const untaggedFurnitureTol = 4.0

// maxFurnitureRunes caps the text of a run weighed as furniture. A tuning
// constant, not spec-mandated: a running head or a page number is a line, and
// a run longer than this is body text however often it repeats.
const maxFurnitureRunes = 256

// readingLineTol is how far apart, in points, two baselines may sit and still
// read as one line when a block is placed by its position on the page. A
// tuning constant, not spec-mandated: it absorbs a superscript or a rounding,
// never a line feed.
const readingLineTol = 2.0

// blockLineGap is how many font sizes a run's baseline may sit from the one
// before it and still continue its block. A tuning constant, not
// spec-mandated: 1.5 holds a paragraph's line spacing and breaks at a blank
// line between paragraphs.
const blockLineGap = 1.5

// uprightAngle is the largest angle, in radians, of a glyph read as set
// upright for the margin bands.
const uprightAngle = 0.05

// maxAnchorClimb bounds how many /P links [untaggedTree.kidOf] follows from an
// element to the container. Anti-DoS guard, not spec-mandated: a structure
// tree is a tree (ISO 32000-1, 14.7.2), and a chain past it reads as no
// anchor, so the block goes at the end of the container.
const maxAnchorClimb = 64

// maxAnchorWalk bounds how many structure elements [untaggedTree.kidByMCID]
// reads to find which kid of the container holds a page's tagged content.
// Anti-DoS guard, not spec-mandated: past it the rest of the tree reads as
// holding no anchor, so a block whose anchor is beyond goes at the end of the
// container.
const maxAnchorWalk = 1 << 16

// pageRun is one unmarked run of a tagged page, with what its text reads.
type pageRun struct {
	// start and end are the bytes of the run's operations.
	start, end int
	kind       runKind
	joins      bool
	segment    int
	anchor     int
	next       int
	mark       runMark
	mcid       int
	// text holds the run's characters, whitespace dropped, up to
	// maxFurnitureRunes; long reports that more followed.
	text string
	long bool
	// drawn counts the glyphs the page draws before its first.
	drawn int
	// minY and maxY bound its baselines, x and maxX its glyphs across, firstY
	// and lastY the baselines of its first and last glyphs, size its largest
	// font size, all in default user space.
	minY, maxY, x, maxX, firstY, lastY, size float64
	upright                                  bool
	edge                                     heuristics.Edge
	offset                                   float64
}

// mcidPlace is where the tagged text of one /MCID sits on its page: y is its
// highest baseline and x its leftmost origin, where it starts in reading order,
// minY its lowest baseline and maxX the right end of its glyphs. drawn counts
// the glyphs the page draws before its first.
type mcidPlace struct {
	mcid       int
	y, x       float64
	minY, maxX float64
	drawn      int
}

// untaggedPage is a tagged page [fixContentArtifact] repairs.
type untaggedPage struct {
	index       int
	page        *document.Page
	dict        ast.PdfDict
	shared      bool
	contentsNum int
	runs        []pageRun
	maxMCID     int
	firstMCID   int
	showsText   bool
	// places lists the page's tagged text in reading order, and placeOf
	// indexes it by /MCID.
	places  []mcidPlace
	placeOf map[int]int
	// key is the page's /StructParents, slots its /ParentTree array, nil
	// when the page has none.
	key   int
	slots ast.PdfArray
	// unregistered reports a page the /ParentTree holds no entry for yet:
	// [placeUntaggedBlocks] gives it one, from the elements' /Pg and /K.
	unregistered bool
	// band holds the lines the page sets in its margin bands outside its
	// untagged runs, its tagged and artifact text ([marginLines]).
	band []heuristics.Line
}

// marginPage is a page that shows text and holds nothing to repair: the lines
// it sets in its margin bands count among the repeats of a running head.
type marginPage struct {
	index int
	lines []heuristics.Line
}

// readUntaggedPage reads the text of the runs scan found on page, and where
// the page's tagged text sits, through the extraction a reader uses, and
// marks each run with what it paints: a graphics run, or a text run that shows
// no character, is an artifact; a text run whose glyphs all map to no
// character stays as it is; any other text run is tagged, until the furniture
// and block passes read it.
func readUntaggedPage(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, page *document.Page, pi int, scan *unmarkedScan) *untaggedPage {
	up := &untaggedPage{index: pi, page: page, maxMCID: scan.maxMCID, firstMCID: scan.firstMCID, key: -1}
	runOf := func(r unmarkedRun, first, last int) pageRun {
		return pageRun{
			start: scan.ranges[first].Start, end: scan.ranges[last].End,
			kind: r.kind, joins: r.joins, segment: r.segment, anchor: r.anchor, next: r.next, mcid: -1,
		}
	}

	elements, attr, err := typography.ExtractElementsAttributed(ctx, doc, untaggedMachine(alloc, page), page, scan.ops)
	if err != nil || len(attr.PageOps) != len(elements) {
		// What the runs show cannot be read, so none of them can be told
		// from decoration: the text runs stay as they are.
		for _, r := range scan.runs {
			pr := runOf(r, r.first, r.last)
			if r.kind != runGraphics {
				pr.mark = markNone
			}
			up.runs = append(up.runs, pr)
		}
		return up
	}

	// A text run is cut where its lines break into paragraphs, at a show
	// operator set more than blockLineGap font sizes from the one before, so
	// each piece is one paragraph, or one column's part of it. The operators
	// between two pieces, a text positioning one among them, paint nothing
	// and stay outside both.
	type opLine struct{ firstY, lastY, size float64 }
	lines := make(map[int]*opLine)
	for k, el := range elements {
		op := attr.PageOps[k]
		if el.MCID >= 0 || op < 0 || op >= len(scan.ops) {
			continue
		}
		l, ok := lines[op]
		if !ok {
			l = &opLine{firstY: el.Y}
			lines[op] = l
		}
		l.lastY, l.size = el.Y, math.Max(l.size, el.FontSize)
	}
	opRun := make([]int, len(scan.ops))
	for i := range opRun {
		opRun[i] = -1
	}
	for _, r := range scan.runs {
		if r.kind != runText {
			if r.kind == runForm {
				opRun[r.first] = len(up.runs)
			}
			up.runs = append(up.runs, runOf(r, r.first, r.last))
			continue
		}
		start, prevOp := r.first, -1
		for k := r.first; k <= r.last; k++ {
			l, ok := lines[k]
			if !ok {
				continue
			}
			if prevOp >= 0 {
				p := lines[prevOp]
				if math.Abs(l.firstY-p.lastY) > blockLineGap*math.Max(p.size, l.size) {
					piece := runOf(r, start, prevOp)
					for j := start; j <= prevOp; j++ {
						opRun[j] = len(up.runs)
					}
					up.runs = append(up.runs, piece)
					start = k
					r.joins = false
				}
			}
			prevOp = k
		}
		for j := start; j <= r.last; j++ {
			opRun[j] = len(up.runs)
		}
		up.runs = append(up.runs, runOf(r, start, r.last))
	}

	type runText struct {
		b                 strings.Builder
		runes             int
		valued, unvalued  bool
		seen              bool
		upright           bool
		minY, maxY, minX  float64
		maxX              float64
		firstY, lastY, sz float64
		drawn             int
	}
	acc := make([]runText, len(up.runs))
	places := make(map[int]*mcidPlace)
	for k, el := range elements {
		if k%spliceCheckInterval == 0 && ctx.Err() != nil {
			return up
		}
		up.showsText = true
		op := attr.PageOps[k]
		if op < 0 || op >= len(opRun) {
			continue
		}
		if el.MCID >= 0 {
			// Only the page's own sequences: a form numbers its marked
			// content under a /StructParents of its own.
			if scan.ops[op].Operator == "Do" {
				continue
			}
			pl, ok := places[el.MCID]
			if !ok {
				pl = &mcidPlace{mcid: el.MCID, y: el.Y, x: el.X, minY: el.Y, maxX: el.X, drawn: k}
				places[el.MCID] = pl
			}
			pl.y, pl.x = math.Max(pl.y, el.Y), math.Min(pl.x, el.X)
			pl.minY, pl.maxX = math.Min(pl.minY, el.Y), math.Max(pl.maxX, math.Max(el.X, el.X+el.Width))
			continue
		}
		ri := opRun[op]
		if ri < 0 {
			continue
		}
		a := &acc[ri]
		if !a.seen {
			a.seen, a.upright = true, true
			a.minY, a.maxY, a.minX, a.firstY = el.Y, el.Y, el.X, el.Y
			a.maxX, a.drawn = el.X, k
		}
		a.maxX = math.Max(a.maxX, math.Max(el.X, el.X+el.Width))
		a.minY, a.maxY, a.minX = math.Min(a.minY, el.Y), math.Max(a.maxY, el.Y), math.Min(a.minX, el.X)
		a.lastY, a.sz = el.Y, math.Max(a.sz, el.FontSize)
		if el.Vertical || math.Abs(el.Angle) > uprightAngle {
			a.upright = false
		}
		for _, r := range el.Text {
			switch {
			case unicode.IsSpace(r):
				continue
			case r == unicode.ReplacementChar:
				a.unvalued = true
			default:
				a.valued = true
			}
			if a.runes < maxFurnitureRunes {
				a.b.WriteRune(r)
			}
			a.runes++
		}
	}
	up.band = marginLines(elements, page, func(k int) bool {
		op := attr.PageOps[k]
		return elements[k].MCID >= 0 || op < 0 || op >= len(opRun) || opRun[op] < 0
	})
	for _, pl := range places {
		up.places = append(up.places, *pl)
	}
	slices.SortFunc(up.places, func(a, b mcidPlace) int {
		if c := readingCompare(a.y, a.x, b.y, b.x); c != 0 {
			return c
		}
		return cmp.Compare(a.mcid, b.mcid)
	})
	up.placeOf = make(map[int]int, len(up.places))
	for i, pl := range up.places {
		up.placeOf[pl.mcid] = i
	}

	bottom, top, boxOK := cropYRange(page)
	for ri := range up.runs {
		r := &up.runs[ri]
		a := &acc[ri]
		switch {
		case r.kind == runGraphics, !a.seen, !a.valued && !a.unvalued:
			// Decoration, a form that paints no text, or text that shows
			// no character: nothing a reader is given.
			r.mark = markArtifact
			continue
		case !a.valued:
			r.mark = markNone
			continue
		}
		r.mark = markTag
		r.text, r.long = a.b.String(), a.runes > maxFurnitureRunes
		r.minY, r.maxY, r.x, r.maxX, r.firstY, r.lastY, r.size = a.minY, a.maxY, a.minX, a.maxX, a.firstY, a.lastY, a.sz
		r.upright, r.drawn = a.upright, a.drawn
		if boxOK && page.Rotate == 0 && r.upright {
			r.edge, r.offset = heuristics.MarginEdge(r.minY, r.maxY, bottom, top)
		}
	}
	return up
}

// untaggedMachine returns the graphics machine the untagged-text reads run
// page through: its viewed box clips, optional content is read whether shown
// or not, and the objects alloc stages are read as staged.
func untaggedMachine(alloc *writer.ObjAllocator, page *document.Page) *graphics.Machine {
	x0, y0, x1, y1 := pageBoxCorners(page.ViewedBox())
	machine := graphics.NewMachine([4]float64{x0, y0, x1, y1})
	machine.IgnoreOCVisibility = true
	machine.Staged = alloc.Pending()
	return machine
}

// marginLines returns the lines of text the elements keep picks set wholly in
// the top or bottom margin band of an upright, unrotated page, by
// [heuristics.MarginEdge]: glyphs whose baselines sit within readingLineTol of
// each other share a line, its text joined from left to right, whitespace
// dropped. A line longer than maxFurnitureRunes is body text and is left out.
func marginLines(elements []models.TextElement, page *document.Page, keep func(k int) bool) []heuristics.Line {
	bottom, top, boxOK := cropYRange(page)
	if !boxOK || page.Rotate != 0 {
		return nil
	}
	type part struct {
		x    float64
		text string
	}
	type line struct {
		l     heuristics.Line
		y     float64
		parts []part
		runes int
	}
	var lines []line
	for k, el := range elements {
		if !keep(k) || el.Vertical || math.Abs(el.Angle) > uprightAngle {
			continue
		}
		edge, offset := heuristics.MarginEdge(el.Y, el.Y, bottom, top)
		if edge == heuristics.EdgeNone {
			continue
		}
		text := strings.Join(strings.Fields(el.Text), "")
		if text == "" {
			continue
		}
		li := slices.IndexFunc(lines, func(l line) bool {
			return l.l.Edge == edge && math.Abs(l.y-el.Y) <= readingLineTol
		})
		if li < 0 {
			lines = append(lines, line{l: heuristics.Line{Edge: edge, Offset: offset}, y: el.Y})
			li = len(lines) - 1
		}
		l := &lines[li]
		if l.runes += utf8.RuneCountInString(text); l.runes <= maxFurnitureRunes {
			l.parts = append(l.parts, part{el.X, text})
		}
	}
	out := make([]heuristics.Line, 0, len(lines))
	for _, l := range lines {
		if l.runes > maxFurnitureRunes {
			continue
		}
		slices.SortStableFunc(l.parts, func(a, b part) int { return cmp.Compare(a.x, b.x) })
		var b strings.Builder
		for _, p := range l.parts {
			b.WriteString(p.text)
		}
		l.l.Text = b.String()
		out = append(out, l.l)
	}
	return out
}

// readMarginPage reads the margin lines of a page that holds nothing to
// repair, and reports whether it shows text.
func readMarginPage(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, page *document.Page, pageDict ast.PdfDict, pi int) (marginPage, bool) {
	mp := marginPage{index: pi}
	data, err := liveContentBytes(ctx, alloc, doc, pageDict["Contents"])
	if err != nil || len(data) == 0 {
		return mp, false
	}
	ops, err := content.ParseStreamData(ctx, data, content.ForRepair())
	if err != nil {
		return mp, false
	}
	elements, err := typography.ExtractElements(ctx, doc, untaggedMachine(alloc, page), page, ops)
	if err != nil || len(elements) == 0 {
		return mp, false
	}
	mp.lines = marginLines(elements, page, func(int) bool { return true })
	for i := range mp.lines {
		mp.lines[i].Page = pi
	}
	return mp, true
}

// hasFurnitureCandidate reports whether a run of pages could be furniture: a
// text run to tag set in a margin band.
func hasFurnitureCandidate(pages []*untaggedPage) bool {
	for _, up := range pages {
		for _, r := range up.runs {
			if r.mark == markTag && r.edge != heuristics.EdgeNone && !r.long {
				return true
			}
		}
	}
	return false
}

// untaggedFurniture marks as running headers and footers the text runs that
// are page furniture, by auto-tagging's rule (see [tagging.AutoTag]): a run
// set wholly in the top or bottom margin band of an upright page
// ([heuristics.MarginEdge]) whose text, digits compared as equal, repeats
// within untaggedFurnitureTol points of one distance from that edge on a
// strict majority of the document's pages that show text, or of those of its
// hand, the left-hand or the right-hand pages, or that reads as its page's own
// number ([heuristics.IsPageNumber]). Taking content for furniture hides it
// from assistive technology, so a line that repeats elsewhere on the page, or
// only on some pages, stays content.
//
// A repeat counts wherever the line shows, tagged, an artifact or untagged:
// others holds the margin lines of the pages that show text and hold nothing
// to repair, and each page read adds those it sets outside its untagged runs.
// So a title left untagged on a few pages and shown on no other stays
// content, and a running footer the producer tagged as content on some pages
// is furniture where it left it untagged. What the producer tagged stays
// tagged.
//
// Repetition and position decide, not the producer: Chromium's header and
// footer templates repeat at one place on every page and its page number
// reads as one, while the untagged body of a page does neither.
func untaggedFurniture(pages []*untaggedPage, others []marginPage) {
	var lines []heuristics.Line
	type at struct{ page, run int }
	// members holds, per line, the runs it gathers: a template sets a line
	// in several runs, the page number apart from the words around it.
	var members [][]at
	textPages := len(others)
	var textPagesOf [2]int
	for _, mp := range others {
		textPagesOf[mp.index%2]++
		for _, l := range mp.lines {
			lines = append(lines, l)
			members = append(members, nil)
		}
	}
	for pi, up := range pages {
		if up.showsText {
			textPages++
			textPagesOf[up.index%2]++
		}
		first := len(lines)
		for ri, r := range up.runs {
			if r.mark != markTag || r.edge == heuristics.EdgeNone || r.long {
				continue
			}
			li := -1
			for k := first; k < len(lines); k++ {
				m := pages[members[k][0].page].runs[members[k][0].run]
				if lines[k].Edge == r.edge && math.Abs(m.maxY-r.maxY) <= readingLineTol {
					li = k
					break
				}
			}
			if li < 0 {
				lines = append(lines, heuristics.Line{Page: up.index, Edge: r.edge, Offset: r.offset})
				members = append(members, nil)
				li = len(lines) - 1
			}
			members[li] = append(members[li], at{pi, ri})
		}
		for k := first; k < len(lines); k++ {
			slices.SortStableFunc(members[k], func(a, b at) int {
				return cmp.Compare(up.runs[a.run].x, up.runs[b.run].x)
			})
			var b strings.Builder
			for _, m := range members[k] {
				b.WriteString(up.runs[m.run].text)
			}
			lines[k].Text = b.String()
		}
		// The page's tagged and artifact margin lines repeat what other
		// pages leave untagged, but for the line an untagged run shares.
		runLines := lines[first:]
		for _, l := range up.band {
			if slices.ContainsFunc(runLines, func(rl heuristics.Line) bool {
				return rl.Edge == l.Edge && math.Abs(rl.Offset-l.Offset) <= readingLineTol
			}) {
				continue
			}
			l.Page = up.index
			lines = append(lines, l)
			members = append(members, nil)
		}
	}
	if len(lines) == 0 {
		return
	}
	running := make([]bool, len(lines))
	if textPages >= 2 {
		running = heuristics.RunningLines(lines, heuristics.RunningOptions{
			MinPages: textPages/2 + 1, PositionTolerance: untaggedFurnitureTol, FoldDigits: true,
		})
		for hand := range 2 {
			if textPagesOf[hand] < 2 {
				continue
			}
			var idx []int
			var sub []heuristics.Line
			for i, l := range lines {
				if l.Page%2 == hand {
					idx = append(idx, i)
					sub = append(sub, l)
				}
			}
			handRunning := heuristics.RunningLines(sub, heuristics.RunningOptions{
				MinPages: textPagesOf[hand]/2 + 1, PositionTolerance: untaggedFurnitureTol, FoldDigits: true,
			})
			for k, i := range idx {
				running[i] = running[i] || handRunning[k]
			}
		}
	}
	for i, l := range lines {
		if !running[i] && !heuristics.IsPageNumber(l.Text, l.Page+1) {
			continue
		}
		mark := markFooter
		if l.Edge == heuristics.EdgeTop {
			mark = markHeader
		}
		for _, m := range members[i] {
			pages[m.page].runs[m.run].mark = mark
		}
	}
}

// untaggedBlock is the runs of one block of untagged text, which one /P
// element takes, and where it goes in the tree.
type untaggedBlock struct {
	page *untaggedPage
	runs []int
	// y and x are where the block starts in reading order, its highest
	// baseline and its leftmost origin, minY its lowest baseline and maxX the
	// right end of its glyphs.
	y, x, minY, maxX float64
	// drawn counts the glyphs the page draws before the block's first.
	drawn int
	// after and next are the /MCID of the tagged sequences drawn last before
	// the block and first after it, -1 when none is.
	after, next int
	// container is the element the block goes in, and anchor the kid of it
	// the block goes next to, before it when before is set; an anchor of
	// object number 0 puts the block at the container's start when before is
	// set and at its end otherwise.
	container, anchor ast.PdfIndirectRef
	before            bool
	// inContent reports a block placed in content order, as it is drawn.
	inContent bool
	seq       int
}

// untaggedBlocks gives each run of real text an /MCID past those its page
// uses, and gathers the runs into blocks: consecutive runs, in content order,
// with no tagged content and no other text between them, each set within
// blockLineGap font sizes of the line before. A run on a page that cannot take
// a new /MCID, its content stream shared by other pages or no /ParentTree
// array of its own to extend, stays as it is.
//
// Each block is anchored as it is drawn when the page draws it in the flow of
// its tagged text ([untaggedBlock.fitsDrawingOrder]), each block of its pass,
// the blocks drawn between the same two tagged sequences, included: after the
// kid of the container holding the tagged sequence drawn last before it, or
// before the kid holding the one drawn first after it. A producer draws a
// page in reading order, column by column, so this keeps the text that ends
// one column ahead of the text that starts the next. A page whose tagged
// content shows no text is read so too. Any other block is anchored by its
// position on the page: after the kid holding the tagged text it follows in
// reading order (top to bottom, then left to right, in default user space),
// or before the kid that holds the page's first tagged text when it comes
// ahead of all of it.
func untaggedBlocks(ctx context.Context, pages []*untaggedPage, tree *untaggedTree) []*untaggedBlock {
	var blocks []*untaggedBlock
	for _, up := range pages {
		if ctx.Err() != nil {
			return nil
		}
		if up.shared || (up.slots == nil && !up.unregistered) || !tree.ok {
			for i := range up.runs {
				if up.runs[i].mark == markTag {
					up.runs[i].mark = markNone
				}
			}
			continue
		}
		next := max(up.maxMCID, len(up.slots)-1) + 1
		var cur *untaggedBlock
		prev := -1
		for ri := range up.runs {
			r := &up.runs[ri]
			switch {
			case r.mark == markTag:
			case r.kind != runGraphics && r.mark != markArtifact:
				// Furniture or text left as it is ends the block.
				cur = nil
				continue
			default:
				continue
			}
			if next > maxParentTreeMCID {
				r.mark = markNone
				continue
			}
			r.mcid = next
			next++
			if cur != nil && prev >= 0 {
				p := up.runs[prev]
				gap := blockLineGap * math.Max(p.size, r.size)
				if p.segment != r.segment || math.Abs(r.firstY-p.lastY) > gap {
					cur = nil
				}
			}
			if cur == nil {
				cur = &untaggedBlock{page: up, y: r.maxY, x: r.x, minY: r.minY, maxX: r.maxX, drawn: r.drawn, after: r.anchor, seq: len(blocks)}
				blocks = append(blocks, cur)
			}
			cur.runs = append(cur.runs, ri)
			cur.y, cur.minY, cur.maxX = math.Max(cur.y, r.maxY), math.Min(cur.minY, r.minY), math.Max(cur.maxX, r.maxX)
			cur.next = r.next
			prev = ri
		}
	}
	// The blocks a page draws between the same two tagged sequences make one
	// pass, which is in the flow of the tagged text when each of its blocks
	// is.
	type pass struct {
		page        *untaggedPage
		after, next int
	}
	inFlow := make(map[pass]bool)
	for _, b := range blocks {
		k := pass{b.page, b.after, b.next}
		fits, seen := inFlow[k]
		inFlow[k] = (!seen || fits) && b.fitsDrawingOrder()
	}
	for _, b := range blocks {
		sp, before, inContent := tree.anchorOf(ctx, b, inFlow[pass{b.page, b.after, b.next}])
		b.container, b.anchor, b.before = tree.home(sp, before)
		b.inContent = inContent
	}
	return blocks
}

// anchorOf returns where in the tree the tagged content block goes next to
// sits, whether it goes before it, and whether it is placed as it is drawn
// ([untaggedBlocks]).
func (t *untaggedTree) anchorOf(ctx context.Context, b *untaggedBlock, inFlow bool) (treeSpot, bool, bool) {
	up := b.page
	if len(up.places) == 0 || inFlow {
		if sp := t.kidOfMCID(ctx, up, b.after); sp.kid.ObjectNum != 0 {
			return sp, false, true
		}
		if sp := t.kidOfMCID(ctx, up, b.next); sp.kid.ObjectNum != 0 {
			return sp, true, true
		}
		if sp := t.kidOfMCID(ctx, up, up.firstMCID); sp.kid.ObjectNum != 0 {
			return sp, true, true
		}
		if len(up.places) == 0 {
			return treeSpot{}, false, true
		}
	}
	sp, before := t.positionAnchor(ctx, b)
	return sp, before, false
}

// positionAnchor returns the kid of the container block goes next to by its
// position on the page, and whether it goes before it: after the kid holding
// the tagged text it follows in reading order, or before the kid holding the
// page's first tagged text when it comes ahead of all of it.
func (t *untaggedTree) positionAnchor(ctx context.Context, b *untaggedBlock) (treeSpot, bool) {
	up := b.page
	for i := len(up.places) - 1; i >= 0; i-- {
		pl := up.places[i]
		if readingCompare(pl.y, pl.x, b.y, b.x) >= 0 {
			continue
		}
		if sp := t.kidOfMCID(ctx, up, pl.mcid); sp.kid.ObjectNum != 0 {
			return sp, false
		}
	}
	for _, pl := range up.places {
		if sp := t.kidOfMCID(ctx, up, pl.mcid); sp.kid.ObjectNum != 0 {
			return sp, true
		}
	}
	return treeSpot{}, false
}

// kidOfMCID returns where the element holding the tagged content /MCID mcid
// of page up sits in the tree, or the zero spot.
func (t *untaggedTree) kidOfMCID(ctx context.Context, up *untaggedPage, mcid int) treeSpot {
	if mcid < 0 {
		return treeSpot{}
	}
	if up.unregistered {
		own := t.ownerOf(ctx, up.page.Ref.ObjectNum, mcid)
		return treeSpot{kid: own.kid, sub: own.sub}
	}
	if mcid >= len(up.slots) {
		return treeSpot{}
	}
	ref, ok := up.slots[mcid].(ast.PdfIndirectRef)
	if !ok {
		return treeSpot{}
	}
	return t.kidOf(ctx, ref)
}

// fitsDrawingOrder reports whether the page draws the block in the flow of
// its tagged text, so that its place in the content is its place in reading
// order. The text drawn next to it must say so: the tagged text drawn last
// before it lies above it, or the tagged text drawn first after it lies below
// it, in the block's column, the two overlapping across. And nothing may say
// otherwise: no tagged text of its column lies wholly above it and is drawn
// after it, or wholly below it and is drawn before it, as with a running head
// drawn after the body, a footer drawn before it, or untagged text drawn in a
// pass of its own. Tagged text of another column does not count, so the text
// that ends one column of a two-column page and the text that starts the next
// follow each other as they are drawn.
func (b *untaggedBlock) fitsDrawingOrder() bool {
	up := b.page
	across := func(pl mcidPlace) bool { return b.x < pl.maxX && pl.x < b.maxX }
	above := func(pl mcidPlace) bool { return pl.minY > b.y+readingLineTol }
	below := func(pl mcidPlace) bool { return pl.y < b.minY-readingLineTol }
	witnessed := false
	if i, ok := up.placeOf[b.after]; ok && across(up.places[i]) && !below(up.places[i]) {
		witnessed = true
	}
	if i, ok := up.placeOf[b.next]; ok && across(up.places[i]) && !above(up.places[i]) {
		witnessed = true
	}
	if !witnessed {
		return false
	}
	for _, pl := range up.places {
		if !across(pl) {
			continue
		}
		if (above(pl) && pl.drawn > b.drawn) || (below(pl) && pl.drawn < b.drawn) {
			return false
		}
	}
	return true
}

// readingCompare orders two positions on a page in reading order: the higher
// baseline first, and on one line, within readingLineTol, the one further left.
func readingCompare(ay, ax, by, bx float64) int {
	if math.Abs(ay-by) > readingLineTol {
		return cmp.Compare(by, ay)
	}
	return cmp.Compare(ax, bx)
}

// placeUntaggedBlocks writes a /P structure element for each block, in the
// /K of the element it goes in at its anchor ([untaggedTree.home]), blocks that share one page by page, as they
// are drawn when each was anchored so and in reading order otherwise, and
// registers its /MCID values in the page's /ParentTree array (ISO
// 32000-1, 14.7.4.4). It returns how many it wrote. When the tree cannot be
// written, it writes none and leaves their runs as they are.
func placeUntaggedBlocks(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, tree *untaggedTree, blocks []*untaggedBlock) int {
	if len(blocks) == 0 {
		return 0
	}
	snap := alloc.Snapshot()
	abandon := func() int {
		alloc.Restore(snap)
		for _, b := range blocks {
			for _, ri := range b.runs {
				b.page.runs[ri].mark = markNone
			}
		}
		return 0
	}
	slots := make(map[int]map[int]ast.PdfIndirectRef)
	refs := make([]ast.PdfIndirectRef, len(blocks))
	for i, b := range blocks {
		kids := make(ast.PdfArray, 0, len(b.runs))
		for _, ri := range b.runs {
			kids = append(kids, ast.PdfInt(b.page.runs[ri].mcid))
		}
		var k ast.PdfObject = kids
		if len(kids) == 1 {
			k = kids[0]
		}
		refs[i] = alloc.Alloc(ast.PdfDict{
			"Type": ast.PdfName("StructElem"),
			"S":    ast.PdfName("P"),
			"P":    b.container,
			"Pg":   b.page.page.Ref,
			"K":    k,
		})
		if b.page.unregistered {
			continue
		}
		if slots[b.page.key] == nil {
			slots[b.page.key] = make(map[int]ast.PdfIndirectRef)
		}
		for _, ri := range b.runs {
			slots[b.page.key][b.page.runs[ri].mcid] = refs[i]
		}
	}

	order := make([]int, len(blocks))
	for i := range order {
		order[i] = i
	}
	type spot struct {
		page, container, kid int
		before               bool
	}
	spotOf := func(b *untaggedBlock) spot {
		return spot{b.page.index, b.container.ObjectNum, b.anchor.ObjectNum, b.before}
	}
	asDrawn := make(map[spot]bool)
	for _, b := range blocks {
		k := spotOf(b)
		if d, seen := asDrawn[k]; !seen || d {
			asDrawn[k] = b.inContent
		}
	}
	slices.SortStableFunc(order, func(i, j int) int {
		a, b := blocks[i], blocks[j]
		ka, kb := spotOf(a), spotOf(b)
		if c := cmp.Compare(ka.page, kb.page); c != 0 {
			return c
		}
		if c := cmp.Compare(ka.container, kb.container); c != 0 {
			return c
		}
		if c := cmp.Compare(ka.kid, kb.kid); c != 0 {
			return c
		}
		if ka.before != kb.before {
			if ka.before {
				return -1
			}
			return 1
		}
		if asDrawn[ka] {
			return cmp.Compare(a.seq, b.seq)
		}
		return readingCompare(a.y, a.x, b.y, b.x)
	})
	var containers []ast.PdfIndirectRef
	for _, i := range order {
		if c := blocks[i].container; !slices.Contains(containers, c) {
			containers = append(containers, c)
		}
	}
	for _, c := range containers {
		if !insertBlocks(ctx, alloc, doc, c, blocks, refs, order) {
			return abandon()
		}
	}

	ed := &emptyFigures{alloc: alloc, doc: doc}
	written := 0
	edit := func(ctx context.Context, key int, value ast.PdfObject) (ast.PdfObject, bool) {
		add, has := slots[key]
		if !has {
			return value, false
		}
		obj, _ := ed.lookup(ctx, value)
		arr, isArr := obj.(ast.PdfArray)
		if !isArr {
			return value, false
		}
		delete(slots, key)
		written++
		patched := patchParentTreeSlots(arr, add)
		if ref, isRef := value.(ast.PdfIndirectRef); isRef {
			alloc.AllocAt(ref.ObjectNum, patched)
			return value, false
		}
		return patched, true
	}
	root := resolveFromAllocOrDoc(ctx, alloc, doc, tree.stRef)
	if root == nil {
		return abandon()
	}
	ptree, replace, ok := ed.editParentTree(ctx, root["ParentTree"], edit, make(map[int]bool), 0)
	if !ok || len(slots) > 0 {
		return abandon()
	}
	if replace {
		root = resolveFromAllocOrDoc(ctx, alloc, doc, tree.stRef)
		updated := maps.Clone(root)
		updated["ParentTree"] = ptree
		alloc.AllocAt(tree.stRef.ObjectNum, updated)
	}
	if !tree.registerPages(ctx, blocks, refs) {
		return abandon()
	}
	return len(blocks)
}

// insertBlocks writes into the /K of container the elements refs of the
// blocks that go in it, in order: each next to its anchor, at the start or the
// end for no anchor, and at the end for an anchor the container no longer
// lists. It reports false when the container cannot be read.
func insertBlocks(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, container ast.PdfIndirectRef, blocks []*untaggedBlock, refs []ast.PdfIndirectRef, order []int) bool {
	dict := resolveFromAllocOrDoc(ctx, alloc, doc, container)
	if dict == nil {
		return false
	}
	before := make(map[int][]ast.PdfObject)
	after := make(map[int][]ast.PdfObject)
	var head, tail []ast.PdfObject
	for _, i := range order {
		b := blocks[i]
		switch {
		case b.container != container:
		case b.anchor.ObjectNum == 0 && b.before:
			head = append(head, refs[i])
		case b.anchor.ObjectNum == 0:
			tail = append(tail, refs[i])
		case b.before:
			before[b.anchor.ObjectNum] = append(before[b.anchor.ObjectNum], refs[i])
		default:
			after[b.anchor.ObjectNum] = append(after[b.anchor.ObjectNum], refs[i])
		}
	}
	kObj := dict["K"]
	var kids ast.PdfArray
	switch v := kObj.(type) {
	case nil:
	case ast.PdfArray:
		kids = v
	case ast.PdfIndirectRef:
		if arr := liveArray(ctx, alloc, doc, v); arr != nil {
			kids = arr
		} else {
			kids = ast.PdfArray{v}
		}
	default:
		kids = ast.PdfArray{v}
	}
	newKids := make(ast.PdfArray, 0, len(head)+len(kids)+len(before)+len(after)+len(tail))
	newKids = append(newKids, head...)
	for _, kid := range kids {
		ref, isRef := kid.(ast.PdfIndirectRef)
		if isRef {
			newKids = append(newKids, before[ref.ObjectNum]...)
		}
		newKids = append(newKids, kid)
		if isRef {
			newKids = append(newKids, after[ref.ObjectNum]...)
			delete(before, ref.ObjectNum)
			delete(after, ref.ObjectNum)
		}
	}
	// An anchor the container no longer lists goes with the end.
	for _, i := range order {
		b := blocks[i]
		if b.container != container || b.anchor.ObjectNum == 0 {
			continue
		}
		_, leftBefore := before[b.anchor.ObjectNum]
		_, leftAfter := after[b.anchor.ObjectNum]
		if leftBefore || leftAfter {
			tail = append(tail, refs[i])
		}
	}
	newKids = append(newKids, tail...)
	if ref, isRef := kObj.(ast.PdfIndirectRef); isRef && liveArray(ctx, alloc, doc, ref) != nil {
		alloc.AllocAt(ref.ObjectNum, newKids)
		return true
	}
	updated := maps.Clone(dict)
	updated["K"] = newKids
	alloc.AllocAt(container.ObjectNum, updated)
	return true
}

// registerPages gives each unregistered page that blocks tag a /ParentTree
// entry, under its /StructParents key or a new one: the element holding each
// /MCID of the page, read from the elements' /Pg and /K, and refs for the
// blocks' own. It reports false when the /ParentTree cannot take them.
func (t *untaggedTree) registerPages(ctx context.Context, blocks []*untaggedBlock, refs []ast.PdfIndirectRef) bool {
	var pages []*untaggedPage
	own := make(map[*untaggedPage]map[int]ast.PdfIndirectRef)
	for i, b := range blocks {
		up := b.page
		if !up.unregistered {
			continue
		}
		if own[up] == nil {
			own[up] = make(map[int]ast.PdfIndirectRef)
			pages = append(pages, up)
		}
		for _, ri := range b.runs {
			own[up][up.runs[ri].mcid] = refs[i]
		}
	}
	if len(pages) == 0 {
		return true
	}
	root := resolveFromAllocOrDoc(ctx, t.alloc, t.doc, t.stRef)
	if root == nil {
		return false
	}
	nums, nextKey, flat := existingParentTreeNums(ctx, t.alloc, t.doc, root)
	if !flat {
		return false
	}
	if k, err := document.ResolveInt(ctx, t.doc, root["ParentTreeNextKey"]); err == nil {
		nextKey = max(nextKey, intconv.Clamp(k))
	}
	for _, up := range pages {
		key, err := document.ResolveInt(ctx, t.doc, up.dict["StructParents"])
		if err != nil || key < 0 {
			key = ast.PdfInt(nextKey)
			updated := maps.Clone(up.dict)
			updated["StructParents"] = key
			up.dict = updated
			t.alloc.AllocAt(up.page.Ref.ObjectNum, updated)
		}
		nextKey = max(nextKey, intconv.Clamp(key)+1)
		last := max(up.maxMCID, maxKey(own[up]))
		slots := make(ast.PdfArray, 0, last+1)
		for mcid := 0; mcid <= last; mcid++ {
			ref, ok := own[up][mcid]
			if !ok {
				ref = t.ownerOf(ctx, up.page.Ref.ObjectNum, mcid).elem
			}
			if ref.ObjectNum == 0 {
				slots = append(slots, ast.PdfNull{})
				continue
			}
			slots = append(slots, ref)
		}
		nums = append(nums, key, slots)
	}
	updated := maps.Clone(root)
	pt := ast.PdfDict{"Nums": nums}
	if ref, isRef := root["ParentTree"].(ast.PdfIndirectRef); isRef {
		t.alloc.AllocAt(ref.ObjectNum, pt)
	} else {
		updated["ParentTree"] = pt
	}
	updated["ParentTreeNextKey"] = ast.PdfInt(nextKey)
	t.alloc.AllocAt(t.stRef.ObjectNum, updated)
	return true
}

// maxKey returns the largest key of m, -1 when it is empty.
func maxKey(m map[int]ast.PdfIndirectRef) int {
	top := -1
	for k := range m {
		top = max(top, k)
	}
	return top
}

// untaggedTree is the structure tree [fixContentArtifact] adds to: the
// container whose kids anchor the new elements, the root's single element when
// it has one and the root otherwise, and the /ParentTree values by key.
type untaggedTree struct {
	alloc     *writer.ObjAllocator
	doc       *document.Document
	stRef     ast.PdfIndirectRef
	container ast.PdfIndirectRef
	// rootKids lists the kids of a root that holds several, their roles in
	// roles, and document is the first that stands for a Document, the
	// zero reference when none does.
	rootKids []ast.PdfIndirectRef
	roles    map[int]ast.PdfName
	document ast.PdfIndirectRef
	values   map[int]ast.PdfObject
	kids     map[int]treeSpot
	// byPage maps a page's object number and an /MCID to the element that
	// holds it, read once for the unregistered pages.
	byPage map[int]map[int]mcidOwner
	ok     bool
	// flat reports a /ParentTree whose /Nums can take a new entry.
	flat bool
}

// readUntaggedTree reads the structure tree as alloc stages it. ok is false
// when the root or its /ParentTree cannot be read or written in place: no
// text is tagged then.
func readUntaggedTree(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) *untaggedTree {
	t := &untaggedTree{alloc: alloc, doc: doc, values: make(map[int]ast.PdfObject), kids: make(map[int]treeSpot)}
	catalogRef, ok := catalogRefForFixer(ctx, doc)
	if !ok {
		return t
	}
	catalog := resolveFromAllocOrDoc(ctx, alloc, doc, catalogRef)
	stRef, isRef := catalog["StructTreeRoot"].(ast.PdfIndirectRef)
	if !isRef {
		return t
	}
	root := resolveFromAllocOrDoc(ctx, alloc, doc, stRef)
	if root == nil {
		return t
	}
	t.stRef, t.container = stRef, stRef
	kids := liveArray(ctx, alloc, doc, root["K"])
	if kids == nil {
		if ref, isKidRef := root["K"].(ast.PdfIndirectRef); isKidRef {
			kids = ast.PdfArray{ref}
		}
	}
	if len(kids) == 1 {
		if ref, isKidRef := kids[0].(ast.PdfIndirectRef); isKidRef {
			if elem := resolveFromAllocOrDoc(ctx, alloc, doc, ref); elem != nil {
				if _, isElem := elem["S"]; isElem {
					t.container = ref
				}
			}
		}
	} else {
		roleMap := compliance.LoadRoleMap(ctx, doc, root)
		t.roles = make(map[int]ast.PdfName)
		for _, kid := range kids {
			ref, isKidRef := kid.(ast.PdfIndirectRef)
			if !isKidRef {
				continue
			}
			elem := resolveFromAllocOrDoc(ctx, alloc, doc, ref)
			if _, isElem := elem["S"]; !isElem {
				continue
			}
			t.rootKids = append(t.rootKids, ref)
			role := resolvedStructType(ctx, doc, elem, roleMap)
			t.roles[ref.ObjectNum] = role
			if role == "Document" && t.document.ObjectNum == 0 {
				t.document = ref
			}
		}
	}
	ed := &emptyFigures{alloc: alloc, doc: doc}
	record := func(_ context.Context, key int, value ast.PdfObject) (ast.PdfObject, bool) {
		if _, seen := t.values[key]; !seen {
			t.values[key] = value
		}
		return value, false
	}
	if _, _, ok := ed.editParentTree(ctx, root["ParentTree"], record, make(map[int]bool), 0); !ok {
		return t
	}
	t.ok = true
	_, _, t.flat = existingParentTreeNums(ctx, alloc, doc, root)
	return t
}

// registered reports whether the /ParentTree holds an entry for the page
// dictionary's /StructParents key.
func (t *untaggedTree) registered(ctx context.Context, doc *document.Document, pageDict ast.PdfDict) bool {
	key, err := document.ResolveInt(ctx, doc, pageDict["StructParents"])
	if err != nil || key < 0 {
		return false
	}
	_, ok := t.values[intconv.Clamp(key)]
	return ok
}

// mcidOwner is the structure element that holds a marked-content item, the
// kid of the container whose subtree holds that element, and the kid of that
// kid on the way to it, the zero reference when the kid holds it itself.
type mcidOwner struct {
	elem, kid, sub ast.PdfIndirectRef
}

// ownerOf returns which element holds the content item /MCID mcid of page
// pageNum, read from the elements' /K and /Pg (ISO 32000-1, 14.7.4.2), or the
// zero owner.
func (t *untaggedTree) ownerOf(ctx context.Context, pageNum, mcid int) mcidOwner {
	if t.byPage == nil {
		t.byPage = make(map[int]map[int]mcidOwner)
		container := resolveFromAllocOrDoc(ctx, t.alloc, t.doc, t.container)
		seen := make(map[int]bool)
		budget := maxAnchorWalk
		var walk func(owner mcidOwner, obj ast.PdfObject, pg ast.PdfObject)
		walk = func(owner mcidOwner, obj ast.PdfObject, pg ast.PdfObject) {
			var d ast.PdfDict
			switch v := obj.(type) {
			case ast.PdfInt:
				if ref, isRef := pg.(ast.PdfIndirectRef); isRef && v >= 0 && v <= maxParentTreeMCID {
					if t.byPage[ref.ObjectNum] == nil {
						t.byPage[ref.ObjectNum] = make(map[int]mcidOwner)
					}
					if _, dup := t.byPage[ref.ObjectNum][intconv.Clamp(v)]; !dup {
						t.byPage[ref.ObjectNum][intconv.Clamp(v)] = owner
					}
				}
				return
			case ast.PdfIndirectRef:
				if seen[v.ObjectNum] || budget <= 0 {
					return
				}
				seen[v.ObjectNum] = true
				budget--
				d = resolveFromAllocOrDoc(ctx, t.alloc, t.doc, v)
				if _, isElem := d["S"]; isElem {
					owner.elem = v
					switch {
					case owner.kid.ObjectNum == 0:
						owner.kid = v
					case owner.sub.ObjectNum == 0:
						owner.sub = v
					}
				}
			case ast.PdfDict:
				d = v
			default:
				return
			}
			if d == nil {
				return
			}
			if own, has := d["Pg"]; has {
				pg = own
			}
			if typ, _ := document.ResolveName(ctx, t.doc, d["Type"]); typ == "MCR" {
				walk(owner, d["MCID"], pg)
				return
			}
			if _, isElem := d["S"]; !isElem {
				return
			}
			k := d["K"]
			if arr := liveArray(ctx, t.alloc, t.doc, k); arr != nil {
				for _, item := range arr {
					walk(owner, item, pg)
				}
				return
			}
			walk(owner, k, pg)
		}
		if container != nil {
			kids := liveArray(ctx, t.alloc, t.doc, container["K"])
			if kids == nil {
				kids = ast.PdfArray{container["K"]}
			}
			for _, item := range kids {
				if ref, isRef := item.(ast.PdfIndirectRef); isRef {
					walk(mcidOwner{}, ref, nil)
				}
			}
		}
	}
	return t.byPage[pageNum][mcid]
}

// pageSlots returns the /StructParents key of the page dictionary and the
// /ParentTree array it names, nil when it names none.
func (t *untaggedTree) pageSlots(ctx context.Context, doc *document.Document, pageDict ast.PdfDict) (int, ast.PdfArray) {
	key, err := document.ResolveInt(ctx, doc, pageDict["StructParents"])
	if err != nil || key < 0 {
		return -1, nil
	}
	value, ok := t.values[intconv.Clamp(key)]
	if !ok {
		return -1, nil
	}
	ed := &emptyFigures{alloc: t.alloc, doc: t.doc}
	obj, _ := ed.lookup(ctx, value)
	arr, _ := obj.(ast.PdfArray)
	return intconv.Clamp(key), arr
}

// treeSpot is where an element sits in the tree: the kid of the container
// whose subtree holds it, and the kid of that kid on the way to it, the zero
// reference when it is the container's kid itself.
type treeSpot struct {
	kid, sub ast.PdfIndirectRef
}

// kidOf returns where the element ref names sits under the container,
// following its /P links, or the zero spot when they do not reach the
// container.
func (t *untaggedTree) kidOf(ctx context.Context, ref ast.PdfIndirectRef) treeSpot {
	if sp, done := t.kids[ref.ObjectNum]; done {
		return sp
	}
	cur := ref
	var sp treeSpot
	var below ast.PdfIndirectRef
	for range maxAnchorClimb {
		if cur.ObjectNum == t.container.ObjectNum {
			break
		}
		elem := resolveFromAllocOrDoc(ctx, t.alloc, t.doc, cur)
		parent, isRef := elem["P"].(ast.PdfIndirectRef)
		if !isRef {
			break
		}
		if parent.ObjectNum == t.container.ObjectNum {
			sp = treeSpot{kid: cur, sub: below}
			break
		}
		below, cur = cur, parent
	}
	t.kids[ref.ObjectNum] = sp
	return sp
}

// home returns the element a block anchored next to the content at sp goes
// in, the kid of it the block goes next to, the zero reference for its start
// when before is set and its end otherwise, and before as it then reads. A
// root with one element keeps the blocks in it. A root with several puts a
// block in the kid holding its anchor when that kid groups content (ISO
// 32000-1, 14.8.4.2, Table 333), next to the kid of it on the way to the
// anchor; else in the root's first Document, at the start or the end by
// whether the anchor's kid comes before or after it, since a root holds a
// single Document and nothing beside it (ISO 14289-2, 8.2.5.2); and in the
// root only when the root holds no Document.
func (t *untaggedTree) home(sp treeSpot, before bool) (container, kid ast.PdfIndirectRef, atBefore bool) {
	if len(t.rootKids) == 0 {
		return t.container, sp.kid, before
	}
	if sp.kid.ObjectNum != 0 && groupingRole(t.roles[sp.kid.ObjectNum]) {
		return sp.kid, sp.sub, before
	}
	if t.document.ObjectNum == 0 {
		return t.container, sp.kid, before
	}
	if sp.kid.ObjectNum == 0 {
		return t.document, ast.PdfIndirectRef{}, false
	}
	for _, k := range t.rootKids {
		switch k.ObjectNum {
		case sp.kid.ObjectNum:
			return t.document, ast.PdfIndirectRef{}, true
		case t.document.ObjectNum:
			return t.document, ast.PdfIndirectRef{}, false
		}
	}
	return t.document, ast.PdfIndirectRef{}, false
}

// groupingRole reports whether role is a grouping element that holds
// paragraphs (ISO 32000-1, 14.8.4.2; ISO 32000-2, 14.8.4.4).
func groupingRole(role ast.PdfName) bool {
	switch role {
	case "Document", "DocumentFragment", "Part", "Art", "Sect", "Div":
		return true
	}
	return false
}

// pageBoxCorners returns the corners of a page box, lower left first, or zeros
// when it is not a usable rectangle, which [graphics.NewMachine] reads as no
// clip.
func pageBoxCorners(box ast.PdfArray) (x0, y0, x1, y1 float64) {
	if !document.UsableBox(box) {
		return 0, 0, 0, 0
	}
	a, _ := document.Number(box[0])
	b, _ := document.Number(box[1])
	c, _ := document.Number(box[2])
	d, _ := document.Number(box[3])
	return math.Min(a, c), math.Min(b, d), math.Max(a, c), math.Max(b, d)
}

// cropYRange returns the bottom and top of the page's crop box, the margin
// bands' frame, as auto-tagging reads them.
func cropYRange(page *document.Page) (bottom, top float64, ok bool) {
	box := page.CropBox
	if !document.UsableBox(box) {
		return 0, 0, false
	}
	y0, _ := document.Number(box[1])
	y1, _ := document.Number(box[3])
	return math.Min(y0, y1), math.Max(y0, y1), true
}
