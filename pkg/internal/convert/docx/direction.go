package docx

import (
	"slices"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
)

// runDirection sets the direction of the style st of a run of properties
// r in a paragraph whose style st starts from: a run without w:rtl in a
// right-to-left paragraph reads left to right (ECMA-376 Part 1, 17.3.2.30
// rtl), its box edges included. The run is ordered among its neighbours
// by the row of runs it belongs to ([document.directionRows]), not by an
// embedding of its own.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/fdo43093b.docx: in paragraphs of
//     w:bidi, runs without w:rtl ending "in M$" print the dollar sign
//     right of the M.
func runDirection(st *css.Style, r runProps) {
	if st.Direction == css.RTL && !boolOf(r.rtl) {
		st.Direction = css.LTR
	}
}

// markRun records the direction of el, an element holding the content of
// a run of properties r in a paragraph of style ps, for
// [document.directionRows]: every run of a right-to-left paragraph, and
// in a left-to-right one every run from the first of w:rtl on. A
// left-to-right paragraph without a run of w:rtl records nothing.
func (k *inlineSink) markRun(el *layout.Node, r runProps, ps *css.Style) {
	rtl := boolOf(r.rtl)
	if !rtl && ps.Direction != css.RTL && k.runRTL == nil {
		return
	}
	if k.runRTL == nil {
		k.runRTL = make(map[*layout.Node]bool)
	}
	k.runRTL[el] = rtl
}

// The directions of a node of a paragraph, for [document.directionRows].
const (
	dirNone  = iota // no run: a bookmark, a field's frame of nothing
	dirLTR          // runs without w:rtl only
	dirRTL          // runs of w:rtl only
	dirMixed        // runs of both
)

// directionRows returns nodes, the top-level content of a paragraph of
// style ps whose runs k marked ([inlineSink.markRun]), with each row of
// runs that reads against the paragraph's direction wrapped in one
// isolate of its own direction (UAX #9, X5a and X5b; CSS Writing Modes 4,
// 2.2 unicode-bidi: isolate): the runs without w:rtl next to each other
// in a right-to-left paragraph, the runs of w:rtl next to each other in a
// left-to-right one (ECMA-376 Part 1, 17.3.2.30 rtl). The row reads in its
// own direction whatever the paragraph's, and the paragraph orders it as
// one neutral character, so that a number at the end of a run of w:rtl
// stays apart from the left-to-right text after it. The runs of the
// paragraph's own direction stay in its context. A node holding no run
// (a bookmark) neither starts nor ends a row; a hyperlink or a content
// control holding runs of both directions keeps its place and has its own
// content wrapped.
//
// # Corpus evidence
//
//   - probe, docx: wordbidi1-runs.docx and wordbidi2-runs.docx, printed by
//     Word for the web at 06:54 and 06:56 UTC on 8 December 2026, lay a
//     run of w:rtl "שלום 123 abc" in a left-to-right paragraph as "abc",
//     "123", then the Hebrew word from the left; "123 abc" as "abc 123";
//     "abc." as ".abc"; the runs "abc ", a Hebrew word of w:rtl and
//     " 2026" as "abc", the word, "2026"; two Hebrew words of w:rtl that
//     a run "," or " " parts in their order from the left. In w:bidi
//     paragraphs they lay "abc ", "שלום 2026" of w:rtl and " def" from
//     the left as " def", "2026", the Hebrew word, "abc "; the runs "abc
//     ", a Hebrew word and " 2026" without w:rtl as "abc 2026" and the
//     word, as one run lays them; a Hebrew word without w:rtl and " 2026"
//     of w:rtl as "2026" left of the word.
func (d *document) directionRows(nodes []*layout.Node, k *inlineSink, ps *css.Style) []*layout.Node {
	if len(k.runRTL) == 0 {
		return nodes
	}
	against := dirRTL
	if ps.Direction == css.RTL {
		against = dirLTR
	}
	out := make([]*layout.Node, 0, len(nodes))
	// The row runs from nodes[first] to nodes[last]; the nodes of no run
	// after its last run join it when a run of its direction follows.
	first, last := -1, -1
	var rowStyle *css.Style
	end := func(i int) {
		if first >= 0 {
			if rowStyle == nil {
				st := inlineOf(ps)
				st.Direction, st.UnicodeBidi = css.LTR, css.Isolate
				if against == dirRTL {
					st.Direction = css.RTL
				}
				rowStyle = d.share(&st)
			}
			out = append(out, &layout.Node{Kind: layout.Element, Style: rowStyle, Children: slices.Clone(nodes[first : last+1])})
			out = append(out, nodes[last+1:i]...)
		}
		first, last = -1, -1
	}
	for i, n := range nodes {
		switch dir := k.direction(n); {
		case dir == against:
			if first < 0 {
				first = i
			}
			last = i
		case dir == dirNone && first >= 0:
		case dir == dirMixed:
			end(i)
			n.Children = d.directionRows(n.Children, k, ps)
			out = append(out, n)
		default:
			end(i)
			out = append(out, n)
		}
	}
	end(len(nodes))
	return out
}

// direction returns the direction of n by the runs it holds
// ([inlineSink.markRun]).
func (k *inlineSink) direction(n *layout.Node) int {
	if rtl, ok := k.runRTL[n]; ok {
		if rtl {
			return dirRTL
		}
		return dirLTR
	}
	if n.Kind != layout.Element || (n.Style != nil && n.Style.Display != css.Inline) {
		return dirNone
	}
	dir := dirNone
	for _, c := range n.Children {
		switch cd := k.direction(c); {
		case cd == dirNone:
		case dir == dirNone:
			dir = cd
		case cd != dir:
			return dirMixed
		}
	}
	return dir
}
