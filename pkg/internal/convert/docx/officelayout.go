package docx

import "github.com/gotenberg/litho/pkg/internal/css"

// This file holds the mappings of the layout engine's Office fields that
// no WordprocessingML property maps onto one to one: columns of
// different widths (css.Columns.Tracks), vertical text in cells and
// text boxes (css.Style.WritingMode), and the wrap, chains and stroked
// borders of css.Office.

// columnTrack is one column of a section of columns of different widths
// (ECMA-376 Part 1, 17.6.3 col): its width w and the space after it, in
// points. It maps one to one onto css.ColumnTrack{Width: w, Gap: space}.
type columnTrack struct {
	w, space float64
}

// setColumnTracks gives a section's block the columns of different
// widths tracks lists (17.6.4 cols with equalWidth false): each track's
// Width is its share of the content width less the gaps, its Gap the
// room after it, as [css.ColumnTrack] holds them.
func setColumnTracks(st *css.Style, tracks []columnTrack) {
	st.Columns.Tracks = make([]css.ColumnTrack, len(tracks))
	for i, t := range tracks {
		st.Columns.Tracks[i] = css.ColumnTrack{Width: t.w, Gap: t.space}
	}
}

// setWritingMode turns a table cell's or a text box's content by its
// text direction, dir in the names of 17.18.93 ST_TextDirection (the
// DrawingML bodyPr vert and the VML layout-flow are mapped onto them by
// [textDirection]): btLr reads bottom to top, tbRl top to bottom, a
// quarter turn of horizontal lines, its East Asian characters upright,
// vert the same with every character turned ([bodyVert]), and tbLrV top
// to bottom with its lines flowing left to right. Any other value keeps
// them horizontal.
func setWritingMode(st *css.Style, dir string) {
	switch dir {
	case "btLr":
		st.WritingMode = css.SidewaysLR
	case "vert":
		st.WritingMode = css.SidewaysRL
	case "tbRl":
		st.WritingMode = css.VerticalRL
	case "tbLrV":
		st.WritingMode = css.VerticalLR
	}
}

// setFrameWrap sets how the text wraps around the absolutely positioned
// drawing st by the name of its anchor's wrap element, wrap, and that
// element's wrapText (ECMA-376 Part 1, 20.4.2.15 to 20.4.2.19, 20.4.3.7
// ST_WrapText), as [css.FrameWrap] maps them: square, tight and through
// wrapping leave the text on the sides wrapText says, both by default;
// top and bottom keeps it above and below; no wrapping lets it run
// through.
func setFrameWrap(st *css.Style, wrap, wrapText string) {
	switch wrap {
	case "wrapSquare", "wrapTight", "wrapThrough":
		switch wrapText {
		case "left":
			st.FrameWrap = css.FrameWrapLeft
		case "right":
			st.FrameWrap = css.FrameWrapRight
		case "largest":
			st.FrameWrap = css.FrameWrapLargest
		default:
			st.FrameWrap = css.FrameWrapParallel
		}
	case "wrapTopAndBottom":
		st.FrameWrap = css.FrameWrapNone
	default:
		st.FrameWrap = css.FrameWrapThrough
	}
}

// setWrapGap sets the room the text keeps from the wrapped drawing st,
// its anchor's distT, distR, distB and distL in points (20.4.2.3), in
// the order of [css.Side].
func setWrapGap(st *css.Style, dist [4]float64) {
	st.WrapGap = dist
}

// setChain makes the text box st the link seq of the chain of linked
// text boxes id (MS-ODRAWXML, 2.3.4: wps:txbx id holds the chain's
// content, link 0; wps:linkedTxbx id and seq name the others). A link
// is h tall, its content never growing it, as Writer imports a linked
// box, and cuts the text that overflows it ([cutAtInsets]), as Word
// prints the last link of a chain.
func setChain(st *css.Style, id string, seq int, h float64) {
	st.Chain = id
	st.ChainIndex = max(seq, 0)
	st.Height = css.Pts(max(h, 0))
	st.MinHeight = css.Pts(0)
	cutAtInsets(st)
}

// cutAtInsets makes the text box st cut the text it has no room for at
// its top and bottom insets and at its sides' borders, as Word prints a
// text box of a fixed height.
//
// # Corpus evidence
//
//   - openxmlsdk/docx O15Conformance/WD/CommentExTest/.../Comment042.docx:
//     Word cuts the dozen lines of a text box from 99.01 to 155.26
//     points, of insets 3.6 points at its top and bottom and 7.2 at its
//     sides and a 0.75-point outline, between 102.77 and 151.55, and
//     at 112.05 where the box starts at 111.75.
//   - probe, docx: Word cuts the text a chain of three linked 100-point
//     boxes of 20-point bottom insets cannot hold at 172.05 points in the
//     last link, which runs from 92.5 to 192.5, a 14-point line from
//     165.8 drawn in part above the cut.
func cutAtInsets(st *css.Style) {
	st.SetClipOnly()
	st.OverflowClipMargin = css.ClipMargin{Box: css.ClipContentTopBottom}
}

// strokeBorders paints the borders of st as Writer prints them, each
// side a stroked line at least [css.MinBorderStroke] wide
// ([css.Office.StrokeBorders]).
func strokeBorders(st *css.Style) {
	st.StrokeBorders = true
}

// setPageTop starts the floating table st, positioned y points below its
// page's top edge (17.4.58 tblpPr vertAnchor page, tblpY), at least that
// low on its page, as Writer places it, the flow before it ending higher
// ([css.Office.PageTop]). A y of 0 or less sets none.
func setPageTop(st *css.Style, y float64) {
	if y > 0 {
		st.PageTop = y
	}
}

// setExactHeight makes the table row st exactly as tall as its Height
// when exact, a trHeight of hRule exact (ECMA-376 Part 1, 17.4.81), its
// cells' content past its top and bottom clipped and the content past
// its cells' sides drawn ([css.Office.ExactHeight],
// [css.Office.ExactOpenSides]).
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/fdo59273.docx: Word prints the "D" of
//     a cell 1 twip wide, in a row of an exact height, right of the cell.
func setExactHeight(st *css.Style, exact bool) {
	st.ExactHeight = exact && st.Height.Kind == css.Points
	st.ExactOpenSides = st.ExactHeight
}
