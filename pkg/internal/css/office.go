package css

// The fields of [Style] that no CSS property sets, which the Office
// converters fill from their document models and the layout engine
// honours: [Style.TabStops], [Style.MinLineHeight], [Style.TextScale],
// [Columns.Tracks] and the fields of [Office].

// TabStop is one tab stop of a block container (ECMA-376 Part 1,
// 17.3.1.37; ODF 1.3 Part 3, 17.8): a tab character in a line of the
// container advances to the next stop past the line's current position.
//
// A container whose [Style.TabStops] is not nil lays every tab out as
// LibreOffice does for WordprocessingML and ODF:
//
//   - The tab goes to the first stop, bar stops aside, whose Pos lies
//     past the tab's position, measured from the start edge of the
//     container's content box (its end edge in a right-to-left
//     container), however close; past the last stop, to the next
//     multiple of [Style.TabSize] past both, a left stop.
//   - The text after the tab, up to the next tab or the paragraph's end,
//     is aligned on the stop as Align says. Text too wide to align that
//     way starts where the tab started: the tab takes no room.
//   - A stop past the line's end makes the tab fill the rest of the line;
//     what follows goes to the next line.
//   - When the first word after the tab does not fit on the line beside
//     it, the line breaks before the tab, which advances again on the
//     next line, unless it starts the line.
//   - A justified line stretches only its text after its last tab.
//
// The tab characters must survive white space processing: the container
// sets a [WhiteSpace] that preserves them, pre-wrap as the Office formats
// keep every space.
type TabStop struct {
	// Pos is the stop's position in points from the start edge of the
	// containing block's content box, the edge the paragraph's indent is
	// measured from. It is finite and at least 0.
	Pos float64
	// Align says what the text after the tab, up to the next tab or the
	// end of the line, aligns on the stop.
	Align TabAlign
	// Leader fills the room the tab leaves, from the tab's start to the
	// stop, with the leader's character repeated.
	Leader TabLeader
}

// TabAlign is the alignment of a [TabStop].
type TabAlign uint8

// The tab stop alignments.
const (
	// TabLeft starts the text at the stop.
	TabLeft TabAlign = iota
	// TabCenter centres the text on the stop.
	TabCenter
	// TabRight ends the text at the stop.
	TabRight
	// TabDecimal puts the first decimal separator of the text, else its
	// end, at the stop.
	TabDecimal
	// TabBar draws a vertical rule at the stop across every line box of
	// the container, in the container's colour; no tab advances to it.
	TabBar
)

// TabLeader is the fill of a [TabStop].
type TabLeader uint8

// The tab leaders.
const (
	// TabLeaderNone leaves the room blank.
	TabLeaderNone TabLeader = iota
	// TabLeaderDots fills it with full stops.
	TabLeaderDots
	// TabLeaderHyphens fills it with hyphens.
	TabLeaderHyphens
	// TabLeaderUnderscore fills it with low lines.
	TabLeaderUnderscore
	// TabLeaderMiddleDots fills it with middle dots.
	TabLeaderMiddleDots
)

// RunAlign is how the glyph runs of different sizes on one line of a
// block container of [Style.WordRules] lie against its tallest run, as
// Word aligns them (ECMA-376 Part 1, 17.3.1.39 textAlignment): on its
// baseline, their tops at its top, their middles on its middle, or lower
// towards its bottom. That run keeps its baseline.
type RunAlign uint8

// The alignments of [RunAlign].
const (
	// RunAlignBaseline sets every run on the line's baseline.
	RunAlignBaseline RunAlign = iota
	// RunAlignTop raises each run by the difference of its ascent from
	// the tallest run's.
	RunAlignTop
	// RunAlignCenter raises each run by half the difference of its
	// ascent less its descent from the tallest run's.
	RunAlignCenter
	// RunAlignBottom lowers each run by half the difference of its
	// descent from the deepest run's.
	RunAlignBottom
)

// AbsoluteTab is a tab that goes to a place of its own on the line, not to
// the container's tab stops: Word's absolute position tab (ECMA-376 Part
// 1, 17.3.3.23 ptab). Its place is the start edge, the middle or the end
// edge of the box it is relative to, as Align says (left, centre, right,
// in a left-to-right container): the content box of the block container
// (the paragraph's indents), or, Margin set, its containing block (the
// margins). The text after it, up to the next tab or the paragraph's
// end, aligns on that place, and Leader fills the room it leaves. A tab
// that starts past its place goes to that place on the next line.
type AbsoluteTab struct {
	// Set marks a tab character that is an absolute tab. The zero value
	// is an ordinary tab.
	Set bool
	// Margin measures the place from the containing block of the block
	// container, false from its content box.
	Margin bool
	// Align is TabLeft, TabCenter or TabRight.
	Align TabAlign
	// Leader fills the room the tab leaves.
	Leader TabLeader
}

// LineRule selects how the line height of a block container sizes its
// line boxes and places their baseline. The Office formats space lines
// differently from CSS: [LineRuleCSS] is CSS's rule, the others are
// Writer's, which LibreOffice applies to WordprocessingML and ODF alike
// (ECMA-376 Part 1, 17.3.1.33 spacing lineRule; ODF 1.3 Part 3, 20.315
// fo:line-height). The rule is the block container's; the inline boxes of
// its lines share one baseline under an Office rule, whatever their own
// line-height.
type LineRule uint8

// The line rules.
const (
	// LineRuleCSS sizes each inline box by its line-height with the
	// leading split above and below its glyphs (CSS 2.1, 10.8.1).
	LineRuleCSS LineRule = iota
	// LineRuleExact makes every line box exactly LineHeight tall, a
	// length (WordprocessingML lineRule exact, ODF fo:line-height as a
	// length): the baseline sits four fifths of the height below the line
	// top, whatever the glyphs, which overflow a line too short for them.
	LineRuleExact
	// LineRuleMultiple spaces the line boxes by LineHeight, a number, a
	// multiple of their natural height (WordprocessingML lineRule auto, ODF
	// fo:line-height as a percentage). The natural height is the tallest
	// ascent plus line gap over the line's glyph runs and atomic inlines
	// above the shared baseline, plus the deepest descent below it, the
	// container's font counting as one more glyph run unless
	// [Office.WriterLines] or [Style.WordRules] says otherwise. At 1
	// and above the baseline keeps its natural place and the room added
	// goes below the glyphs, LineHeight less 1 times the natural height of
	// the glyph runs alone: an atomic inline taller than the text, an
	// as-character picture, adds its own height unscaled, as Writer sizes
	// such a line. Below 1 the whole natural height shrinks and the
	// baseline sits four fifths of it below the line top.
	LineRuleMultiple
	// LineRuleCentred makes every line box LineHeight tall, a length, as
	// LineRuleExact does, with the glyphs centred in it: the room the
	// line's natural height (as LineRuleMultiple measures it) leaves is
	// split equally above and below, as Word places the lines of a
	// document grid (ECMA-376 Part 1, 17.6.5 docGrid). With a
	// [Office.GridPitch], a line whose natural height passes LineHeight
	// takes the whole pitches it needs.
	LineRuleCentred
	// LineRuleExactFields sizes lines as LineRuleExact does, except a line
	// that begins inside an inline box with a link begun on an earlier
	// line, a text field that wrapped: that line is the box's own
	// LineHeight tall, a length, its baseline as far above its bottom as
	// on the other lines, so that it stands that far below the line
	// before. Impress advances the lines of a wrapped field by the line's
	// ascent alone (ODF 1.3 Part 3, 6.6 text fields; LibreOffice's
	// EditEngine).
	LineRuleExactFields
	// LineRuleExactFieldsBreak sizes lines as LineRuleExactFields does,
	// and a line that a forced break ends right after a field that wrapped
	// grows by LineHeight below its glyphs: Impress adds an empty line
	// there to the documents that do not set
	// IgnoreBreakAfterMultilineField.
	LineRuleExactFieldsBreak
)

// RunLine is the line box a glyph run takes in a block container of
// [Office.RunLine], its paragraph's spacing applied to the run's own
// face and size: Height tall, its baseline Ascent below its top. A line
// of such a container is as tall as the tallest RunLine of the runs on
// it, its baseline as far above its bottom as the deepest of them reaches
// below their baselines (Height less Ascent), so that an exact spacing
// keeps every line at its height and sets the glyphs of the line on its
// deepest run, a proportional or "at least" one puts its room above the
// glyphs; the atomic inlines of the line grow it by their own extent. A
// line that a forced break ends with nothing else on it takes the
// RunLine of the break's box, which carries the attributes of the
// break's run (ODF 1.3 Part 3, 6.1.5 text:line-break; ECMA-376 Part 1,
// 21.1.2.2.1 br).
type RunLine struct {
	// Ascent is the baseline's distance below the top of the line box,
	// in points.
	Ascent float64
	// Height is the height of the line box in points; 0 sets none.
	Height float64
}

// DecorationCloneAll gives each fragment of a box its own borders,
// padding, radii, shadows and background at every break, page breaks
// included, as Writer draws a bordered paragraph across a page break: the
// lines leave room for the bottom edges before each cut and start below
// the top edges after it. A table cell that clones so draws its borders
// whole on every page a split row reaches, its content clear of them,
// as Writer draws a split row; in the collapsing border model the table
// box's value decides for every cell. [DecorationClone] clones at page
// breaks by the CSS rule, its fragment's bottom edges at the page's foot,
// as Chromium prints. No CSS value sets it.
const DecorationCloneAll = DecorationClone + 1

// ColumnTrack is one column of a row of columns of different widths, as
// WordprocessingML lists them (ECMA-376 Part 1, 17.6.4 cols with
// w:equalWidth="0", each 17.6.3 col giving w:w and w:space) and ODF
// gives them (ODF 1.3 Part 3, 17.13 style:columns, each style:column with
// style:rel-width, fo:start-indent and fo:end-indent).
//
// The columns of a container whose [Columns.Tracks] is not empty sit side
// by side, the first at the start edge of its content box: each Gap after
// its column but the last's, and the content width less those gaps shared
// out between the columns in proportion to their Width. Column rules sit
// in the middle of the gaps. Content flowing from one column into a
// narrower or wider one breaks its lines at that column's width; a block
// keeps the width of the widest column, so its background and borders do.
//
// A WordprocessingML col maps to Width w:w and Gap w:space, in points
// both. An ODF style:column of rel-width r with indents s and e on a
// content width W maps to Width r/R*W - s - e, R the sum of the
// rel-widths, and Gap e plus the next column's s; the first column's s and
// the last one's e are the container's padding.
type ColumnTrack struct {
	// Width is the column's share of the room the gaps leave, finite and
	// greater than 0; the shares are relative to their sum.
	Width float64
	// Gap is the room after the column in points, finite and at least 0;
	// the last column's is ignored.
	Gap float64
}

// ColumnSeparator is a column rule as ODF draws its style:column-sep
// (ODF 1.3 Part 3, 17.14): between every two columns of a row, those
// that hold no content too, Share of the row's columns' height, Place of
// the height it leaves above it. The zero value is
// the CSS column rule (CSS Multicol 1, 4.5), between the columns that
// hold content and as tall as them.
type ColumnSeparator struct {
	// Every draws the rule between every two columns of a row.
	Every bool
	// Page runs each row's rule to the end of the page or column that
	// holds the row, as a separator of the columns of a page runs the
	// whole height of the page's body.
	Page bool
	// Share is the rule's height over the row's, in (0, 1]; 0 reads as 1.
	Share float64
	// Place is the share of the height a rule shorter than its row leaves
	// that lies above it, in [0, 1]: 0 at the row's top, 0.5 its middle,
	// 1 its bottom.
	Place float64
}

// Office holds the fields of [Style] no CSS property sets that the Office
// converters fill for the frames, chains and borders of their documents,
// as LibreOffice's Writer lays WordprocessingML and ODF out. [Style]
// embeds it: the zero value changes nothing, and none is inherited.
type Office struct {
	// FrameWrap is how the flow wraps around an absolutely positioned box
	// that is page-anchored ([Style.PageAnchor]) or page-clamped
	// ([Style.PageClamp]), Writer's wrap of a frame or a drawing
	// (ODF 1.3 Part 3, 20.393 style:wrap; ECMA-376 Part 1, 20.4.2.15 to
	// 20.4.2.19, the wrap elements of an anchor): the lines of every
	// block formatting context the box's border box, grown by
	// [Office.WrapGap], overlaps on its page leave its band as a float
	// would, before and after the box's anchor alike. The zero value,
	// [FrameWrapThrough], lets the text run under or over the box, the
	// box taking no room. See [FrameWrap] for the modes.
	FrameWrap FrameWrap
	// OfficeUnderline draws the underline of the inline box that sets it
	// in the geometry an Office application gives the kind it names,
	// where [Style.TextDecorationStyle] otherwise takes the user agent's.
	// The underline keeps its place and thickness; the zero value draws
	// it by its decoration style.
	OfficeUnderline OfficeUnderline
	// OfficeUnderlineLine joins the underline of the inline box that sets
	// it to the underlines of the glyph runs beside it on its line into one
	// line, as the Office application it names draws them
	// ([OfficeUnderlineLine]); the zero value draws each glyph run's own.
	OfficeUnderlineLine OfficeUnderlineLine
	// OfficeUnderlineUnit is the length, in points, the kinds of
	// OfficeUnderline that PowerPoint measures in its single underline's
	// thickness are measured in. It is positive and finite for those
	// kinds; 0 takes the decoration's thickness.
	OfficeUnderlineUnit float32
	// WrapGap is the room the text keeps from the border box of a
	// wrapped box ([Office.FrameWrap]), in points, indexed by [Side],
	// each finite and at least 0: the frame's fo:margin (ODF 1.3 Part 3,
	// 20.199 to 20.204, the spacing to the text), the anchor's distT,
	// distR, distB and distL (ECMA-376 Part 1, 20.4.2.3). It moves the box
	// none: the insets place the border box.
	WrapGap [4]float64
	// WordAnchor, when its Set is true, places a float where Word places
	// an anchored drawing that wraps the text (ECMA-376 Part 1, 20.4.2.3
	// anchor), in place of the rules of CSS 2.1, 9.5.1: see
	// [WordAnchor]. It applies to a float of a block formatting context
	// other than a table cell's alone.
	WordAnchor WordAnchor
	// FloatOverflows leaves a float out of the auto height of the root of
	// its block formatting context, which it may then reach past: Writer
	// sizes a table cell by its text alone, the lines beside an object
	// anchored in it wrapping as they do, and the object, when it does
	// not follow the text flow (ODF 1.3 Part 3, 20.267
	// style:flow-with-text false), standing where its offsets put it.
	FloatOverflows bool
	// GridSpace is the room, in points, added after every character of a
	// run set on a document grid of lines and characters, once, whatever
	// the character's width or size (ECMA-376 Part 1, 17.6.5 docGrid,
	// 17.18.14 ST_DocGrid linesAndChars), 0 for none. It may be negative.
	// No CSS property sets it. It is a float32, placed in the padding
	// after FloatOverflows, to keep Style in its size class.
	GridSpace float32
	// WrapPolygon is the contour the text wraps along beside a box of
	// [Office.WordAnchor] (ECMA-376 Part 1, 20.4.2.16 wrapPolygon, the
	// contour of wrapTight and wrapThrough), its points in fractions of
	// the box's border box, from its top-left corner: a line beside it
	// keeps [Office.WrapGap] from the part of the contour over its band
	// grown by the top and bottom gaps. Nil, or fewer than three points,
	// wraps along the border box.
	WrapPolygon []WrapPoint
	// GridPitch is the line pitch, in points, of the document grid the
	// lines of a block container of [LineRuleCentred] lie on, 0 for none:
	// a line whose natural height passes its LineHeight takes the whole
	// pitches that height needs (ECMA-376 Part 1, 17.6.5 docGrid).
	GridPitch float64
	// LabelAscent is the ascent, in ems of its font size, of the face an
	// outside list label set in another face stands for, 0 for none: under
	// [Style.WordRules] the label's line takes it above its baseline in
	// place of the ascent and line gap of the face that draws the label,
	// as Word measures a Symbol or Wingdings bullet a substitute draws by
	// the face the document names. No CSS property sets it.
	LabelAscent float64
	// RunLine is the line box the text of the box that sets it takes on a
	// line under [LineRuleExact] and the field rules built on it, as
	// Impress and PowerPoint size each line of a paragraph by the text on
	// that line alone: set on a block container, a Height greater than 0,
	// it sizes each of its lines by the RunLine of the inline boxes of the
	// glyph runs on it, a box that sets none taking the container's. See
	// [RunLine]. The zero value sizes every line at the container's
	// LineHeight.
	RunLine RunLine
	// Chain names the chain of linked boxes the box is a link of, "" for
	// none (ODF 1.3 Part 3, 19.112 draw:chain-next-name; ECMA-376 Part 1,
	// 20.4.2.18 wps:linkedTxbx id): the chain's content flows from one
	// link into the next as the pages' content flows from page to page.
	// The first link, [Office.ChainIndex] 0, holds the content of the
	// whole chain as its children; the converter leaves the other links
	// without children, and the engine ignores any they have. The content
	// is laid out at the content width of the first link and cut at its
	// content height; what does not fit continues at the top of the next
	// link in ChainIndex order, laid out at that link's width, wherever
	// the link sits, on another page included, and so on; what the last
	// link has no room for is not painted. A link's height is its own,
	// definite from its style, its content never growing it (Writer
	// disables the automatic height of a linked frame); a link without a
	// definite height grows to hold all the content left, and the links
	// after it stay empty. Links of one chain
	// share a name; two links with the same name and index keep the
	// first in tree order, the later one empty.
	Chain string
	// ChainIndex is the box's place in its chain ([Office.Chain]), from 0
	// for the first link: the ODF reader counts the draw:chain-next-name
	// links from the frame no other names, the WordprocessingML one takes
	// wps:linkedTxbx seq. Indexes need not be consecutive: the links
	// follow in increasing index.
	ChainIndex int
	// StrokeBorders paints the box's solid borders as Writer prints them:
	// each side a line stroked along the middle of the side at the side's
	// width, its ends meeting the adjacent sides', and at least
	// [MinBorderStroke] wide, where a CSS border is a filled band. The
	// band of a border thinner than a device pixel averages to grey on a
	// raster; a stroked line is drawn at least a pixel wide. A width of 0
	// draws no border. The other border styles and the radii paint as CSS
	// paints them.
	StrokeBorders bool
	// PageCut keeps an absolutely positioned box of [Style.PageClamp]
	// where its offsets put it: it lies on its anchor's page whole and
	// paints there alone, adding no page, and the page box's edges cut
	// what reaches past them, where PageClamp alone moves it onto the page
	// box. Word places a drawing that does not wrap the text so (ECMA-376
	// Part 1, 20.4.2.3 anchor with 20.4.2.15 wrapNone).
	PageCut bool
	// GridCell is the width, in points, of a cell of a document grid that
	// snaps characters to it (17.18.14 ST_DocGrid snapToChars), 0 for
	// none: every wide or fullwidth character of the run takes the whole
	// cells its advance needs, its glyph centred in them. No CSS property
	// sets it. It is a float32, placed in the padding after PageCut, to
	// keep Style in its size class.
	GridCell float32
	// PageTop, when greater than 0, is how far below the top edge of its
	// page's page box an in-flow table, or any block-level box that
	// starts a block formatting context, starts at the least, in points:
	// the box moves down to it when the flow before it ends higher, and
	// breaks across pages as the flow does, as Writer places a floating
	// table positioned vertically from the page (ECMA-376 Part 1, 17.4.58
	// tblpPr with vertAnchor page and tblpY) and continues it on the next
	// page. The box is placed no higher than the flow before it: content
	// above PageTop on its page stays where it is. Margins included in
	// the flow before it collapse as usual; the box's own top margin
	// adds to PageTop none.
	PageTop float64
	// ExactHeight makes a table row exactly as tall as its Height, a
	// length, whatever its cells hold: the cells' content past the row
	// is clipped, as Writer prints a row of an exact height
	// (ECMA-376 Part 1, 17.4.81 trHeight with hRule exact; ODF 1.3 Part
	// 3, 17.17 style:row-height without style:use-optimal-row-height
	// true). A row-spanning cell grows none of the exact rows it spans
	// and is clipped at their bottom when they all are exact. It applies
	// to a table row whose Height is in points alone.
	ExactHeight bool
	// ExactOpenSides makes the cells of a row of ExactHeight clip their
	// content at its top and bottom alone, their text running past their
	// sides, as Word prints a row of an exact height.
	ExactOpenSides bool
	// RubyRaised, set on a ruby container, places its annotations as Word
	// places a phonetic guide (ECMA-376 Part 1, 17.3.3 hpsRaise): the
	// annotation's baseline [Office.RubyRaise] points above the base's, on
	// it at 0, and the column counting in its line's height as a glyph run
	// raised so far would, the annotation's ascent above that baseline,
	// the base's glyph runs below it, where a line of Word's rules is
	// spaced in proportion to it. False places the annotations by the CSS
	// rules. No CSS property sets it; it sits in the padding after
	// ExactOpenSides, to keep Style in its size class.
	RubyRaised bool
	// RubyRaise is the raise of [Office.RubyRaised] in points. It is a
	// float32, placed in the padding after ExactOpenSides, to keep Style
	// in its size class.
	RubyRaise float32
	// BreakBorders are the top and bottom borders, index 0 and 1, a table
	// cell takes where a page break between rows cuts its table: Word
	// repeats a table's outer borders at the break, the bottom one under
	// the last row of the page and the top one over the first row of the
	// next, each with its room, the borders the cell would take as a cell
	// of the table's last or first row (ECMA-376 Part 1, 17.4.38
	// tblBorders, 17.4.66 tcBorders). It applies to a cell of a table in
	// the collapsing border model under [Style.WordRules], where the zero
	// value draws no border at the break.
	BreakBorders [2]Border
	// WriterLines sizes the line boxes of a block container under
	// [LineRuleMultiple] as Writer sizes the lines of a paragraph, where
	// the container's font is otherwise a strut every line is at least as
	// tall as: a line holding a glyph run, a space included, takes its
	// natural height from its glyph runs and atomic inlines alone; a line
	// of atomic inlines alone is as tall as they are, the container's font
	// sizing only the room a proportional spacing above 1 adds below them;
	// an empty line is a line of the container's font. A container too
	// short to leave its orphans before a page break and its widows after
	// it moves whole to the next page, as Writer moves such a paragraph.
	// It applies to a block container whose [Style.WordRules] is 0.
	//
	// # Corpus evidence
	//
	//   - libreoffice/odt: odfexport/DUMMY2.odt prints the three lines of
	//     "Integer sodales tincidunt tristique..." at the top of page 3,
	//     page 2 being a picture, where two of them fit at the foot of
	//     page 1; widows and orphans are 2.
	//   - probe, odt: through gotenberg/gotenberg:9.4.1, a paragraph of 3
	//     lines with room for 2 at the page's foot prints whole on the next
	//     page at widows and orphans 2, and 1 then 2 lines at orphans 1; one
	//     of 4 lines prints 2 then 2 at widows 2, whole on the next page at
	//     widows 3.
	WriterLines bool
	// FrameLines clamps the lines of a box of a fixed height as Writer
	// lays out the text of a text frame of a fixed height: the box keeps
	// its lines up to the first that does not fit its content height, that
	// one included, and discards the lines and the blocks that follow (CSS
	// Overflow 4, 6, with the clamp point one line on). A line's fit leaves
	// out the room a proportional line spacing adds below its glyphs. It
	// applies to a box of a definite height that establishes a block
	// formatting context.
	//
	// # Corpus evidence
	//
	//   - libreoffice/odt: layout/tdf123898.odt prints the first two lines
	//     of its 0.48 cm frame, lines 18.95 pt apart at 150 % of which
	//     12.65 pt is glyphs, the second clipped, and none of the twenty
	//     after them.
	//   - probe, odt: through gotenberg/gotenberg:9.10.3, lines 13.8 pt
	//     apart in frames of 0.3 to 2.0 cm, paragraph-anchored with 0.5 pt
	//     borders and as-char without, holding one long paragraph or
	//     several at orphans 0, 2 and 3: a 1.0 cm frame of 27.35 pt inside
	//     its borders prints 2 lines (the second ending at 27.6), one of
	//     28.35 pt without borders 3, a 2.0 cm one 5, a 0.3 cm one 1;
	//     tdf123898's frame at 1.2 cm prints 3 lines, at 100 % spacing 2.
	FrameLines bool
	// WriterIndents measures the lines of a block container beside the
	// exclusions of [Office.FrameWrap] and [Office.WordAnchor] boxes as
	// Writer measures a paragraph's lines beside its frames: the band a
	// line takes is cut from the column, the content box of the root of
	// its block formatting context, whatever the container's indents, and
	// the container's start and end indents then count from the edges of
	// that band, so that a line starting past a frame starts its indent
	// past the frame's edge. A line no exclusion narrows keeps the
	// container's content box. It applies to a block container whose
	// lines no float without those fields narrows.
	WriterIndents bool
	// TabOverMargin takes the tabs of a block container of
	// [Style.TabStops] to their stops past the line's end, where a stop
	// past the line's end otherwise makes the tab fill the rest of the
	// line, and runs the text after such a tab on along the line unbroken,
	// past the line's end, as Writer lays a tab out under its
	// TabOverMargin compatibility setting. It applies to the lines of a
	// block container.
	TabOverMargin bool
	// RunAlign aligns the glyph runs of each line of the block container
	// that sets it against the line's tallest run, under
	// [Style.WordRules] and a line rule other than [LineRuleExact] (see
	// [RunAlign]). No CSS property sets it.
	RunAlign RunAlign
	// AbsoluteTab makes the tab characters of the text that sets it
	// absolute tabs. It applies to the tabs of a block container of
	// [Style.TabStops].
	AbsoluteTab AbsoluteTab
	// HangPunctuation lets an ideographic comma or full stop, or their
	// fullwidth forms, that ends a line and does not fit on it hang past
	// the line's end, drawn but neither fitted nor aligned, as Writer
	// hangs the punctuation of a paragraph of style:punctuation-wrap
	// hanging (ODF 1.3, Part 3, 20.335; CSS Text 4, 10.1,
	// hanging-punctuation: allow-end). It applies to the lines of a block
	// container.
	HangPunctuation bool
	// KeepHangul keeps two Hangul syllables or jamo next to each other on
	// one line, so that Korean text breaks at its spaces alone, as
	// LibreOffice breaks it whatever the text's language, where UAX #14
	// breaks between any two syllables (class H2, H3, LB31). It applies
	// to the characters of the inline box that sets it.
	KeepHangul bool
	// OfficeEmoji lays out the emoji a colour face draws in the inline
	// box that sets it as Word and PowerPoint lay out Segoe UI Emoji, the
	// face they draw emoji in: at its advance, and, under
	// [Style.WordRules], with its ascent and descent for the line (see
	// text.Style.OfficeEmoji). No CSS property sets it.
	OfficeEmoji bool
	// KeepEmoji keeps an emoji on one line with the emoji, letters and
	// digits next to it, as Word and PowerPoint break a run, where UAX #14
	// breaks before and after any emoji (classes ID, EB and EM, LB31): a
	// line breaks next to an emoji only at another opportunity, a space
	// (see text.EmojiJoins). It applies to the characters of the inline
	// box that sets it.
	KeepEmoji bool
	// KeepInWord keeps a closing parenthesis, square or curly bracket, a
	// solidus, a question mark, an exclamation mark or a horizontal
	// ellipsis on one line with the character after it unless that is a
	// space, as PowerPoint breaks a run, where UAX #14 breaks after a
	// closing punctuation (classes CP and CL) before a prefix, an opening
	// punctuation or a symbol, after a solidus (SY) or an exclamation (EX)
	// before a letter, and after an ellipsis (IN) (LB31): a line
	// breaks there only at another opportunity, a space or a hyphen, or
	// where the line ends. It applies to the characters of the inline box
	// that sets it.
	KeepInWord bool
	// ClusterAlone sets a grapheme cluster too wide for its line, with
	// nothing before it there, alone on the line under overflow-wrap
	// break-word or anywhere, as CSS Text 3, 5.5 and PowerPoint set it,
	// where Word and Writer let the line overflow to the next opportunity.
	// It applies to the characters of the inline box that sets it.
	ClusterAlone bool
	// NonNegativeAdvance floors at zero each glyph's advance once the
	// letter spacing is added, as PowerPoint sets a run whose negative
	// spacing outweighs a glyph's width: the glyph after it starts where
	// that glyph does, never to its left. It applies to the characters of
	// the inline box that sets it.
	NonNegativeAdvance bool
	// Stacked stacks the upright glyphs of the inline box that sets it as
	// PowerPoint stacks the letters of wordArtVert text (ECMA-376 Part 1,
	// 20.1.10.83): each glyph of a vertical line in a cell of its face's
	// ascent and descent and a fifth of an em, where an upright glyph
	// otherwise advances by its vertical metrics (see text.Style.Stacked).
	// No CSS property sets it.
	Stacked bool
	// ZigzagWave draws a wavy underline as PowerPoint does: a filled strip
	// as tall as a unit, the face's underline thickness on PowerPoint's
	// grid of a hundredth of an inch, zigzagging down and up by that unit
	// at 45 degrees from the face's underline position, where a wave
	// otherwise strokes a zigzag over twice the decoration's thickness. It
	// applies to the decorations the inline box that sets it draws.
	ZigzagWave bool
	// BaselineAtBottom gives the inline-level block container that sets
	// it its bottom margin edge as its baseline, whatever lines it holds,
	// as Word sits an inline drawing on the line by its bottom edge
	// (ECMA-376 Part 1, 20.4.2.8 inline): a text box among them, where
	// CSS takes the baseline of its last line (CSS 2.1, 10.8.1).
	BaselineAtBottom bool
	// CharacterBox makes the atomic inline that sets it a character of
	// its line under Word's rules (css.Style.WordRules): the line takes
	// the ascent and descent of the box's face as it takes a glyph run's,
	// and not the box's own height, as Word measures a legacy form
	// field's check box, where a line of pictures alone is otherwise as
	// tall as its pictures. No CSS property sets it.
	CharacterBox bool
	// WordSmallCaps draws the synthesised small capitals of the inline box
	// that sets it at 0.8 of its font size rounded to the nearest half
	// point, as Word draws the lowercase letters of a smallCaps run
	// (ECMA-376 Part 1, 17.3.2.33), where CSS draws them at 0.7 em.
	WordSmallCaps bool
	// HyphenateNoCaps keeps a word written in capitals alone whole under
	// automatic hyphenation, as Writer's loext:hyphenation-no-caps, an
	// extension of LibreOffice's, asks.
	HyphenateNoCaps bool
	// HyphenateNoLastWord keeps the last word of a paragraph whole under
	// automatic hyphenation, as Writer's loext:hyphenation-no-last-word
	// asks.
	HyphenateNoLastWord bool
	// HyphenateLadder is the most lines in a row of the block container
	// that sets it that end with a hyphen, 0 for no limit: Writer's
	// fo:hyphenation-ladder-count, which ODF takes from XSL 1.1. A line
	// that would pass it breaks at a space instead.
	HyphenateLadder uint8
	// TextEffects are the effects drawn around the glyphs of the inline
	// box that sets it, nil for none: the glow, shadow and reflection of
	// a WordprocessingML run (MS-DOCX, 2.6.1 rPr extensions w14:glow,
	// w14:shadow, w14:reflection) or of a DrawingML one (ECMA-376 Part 1,
	// 21.1.2.3.9 rPr holding 20.1.8.26 effectLst), drawn by the rules
	// its Rules names. The glyphs stay text above them. See
	// [OfficeEffects].
	TextEffects *OfficeEffects
	// TextPaint paints the glyphs of the inline box that sets it otherwise
	// than in its colour, nil for none: unfilled, a gradient, an outline.
	// See [OfficeTextPaint].
	TextPaint *OfficeTextPaint
}

// WordAnchor places a float of [Office.WordAnchor] at a fixed offset, as
// Word positions an anchored drawing (ECMA-376 Part 1, 20.4.2.10
// positionH, 20.4.2.11 positionV): its border box's left edge X points
// right of the start edge of the content box of the root of its block
// formatting context, the column, whatever its paragraph's indents; its top
// edge Y points below the top of the first line of its paragraph, or,
// with FromPage, below the top of the page area of the page that line
// lies on. Its margins are ignored. Floats of WordAnchor overlap one
// another and the other floats freely; the lines beside them keep the
// float's [Office.WrapGap] and take the sides its [Office.FrameWrap]
// says. A float whose wrap gap reaches above the top of its paragraph's
// first line wraps the lines before its paragraph on its page too,
// staying where it was placed when its paragraph moves. With
// NoOverlap, a replaced float that would overlap the border box of an
// earlier float of WordAnchor moves right of it, or below it when the
// containing block has no room there. The float is laid out whole on
// its anchor's page, moved up to end inside the page box when it reaches
// past it; one without [Office.PageClamp] that is taller than its page
// box, a floating table (17.4.58), breaks across the pages it reaches
// instead, and the box in flow after it starts no higher than the top of
// the last of those pages. With BreakPastArea, such a float also breaks
// when it starts inside its page's area and ends below it. A float that
// breaks keeps on its first page the rows that fit above the area's
// bottom, raised by as far as the float stands above where it is in the
// flow; its first row stays there whatever its height.
//
// AlignX and AlignY move the float left and up by those fractions of its
// own border box's width and height, laid out: 1 sets its right or bottom
// edge at X or Y, 0.5 its middle, for a float aligned in an area the
// converter knows and of a size it does not (ECMA-376 Part 1, 17.4.58
// tblpXSpec and tblpYSpec of a table, which its content sizes).
//
// Writer places the float as Writer places a frame anchored to a
// paragraph (ODF 1.3 Part 3, 20.290 to 20.300): Y counts from the top of
// the paragraph's area, Rise points above its first line's top (the
// paragraph's top margin, border and padding) and never above the top of
// the page area of the page that line lies on; the float wraps the lines
// before its paragraph only when it reaches above that area; a line beside
// it is measured against it over the line's whole height; and a float that
// ends below its page's area leaves its paragraph on its page.
//
// FromFirstColumn counts X from the start edge of the first column of the
// multi-column container that is the root of the float's formatting
// context, whatever column the float lands in, where X otherwise counts
// from the column it lands in: a drawing or a text frame positioned from
// the page or its margins in a section of several columns (ECMA-376 Part
// 1, 20.4.3.4 ST_RelFromH; 17.3.1.11 framePr hAnchor), where a position
// from the column counts from its own column.
//
// Mirror sets the float, on a left-hand page, where a mirror about the
// vertical line MirrorX, counted as X is, puts its place on a right-hand
// page: a float aligned inside or outside (17.18.107 ST_XAlign; 20.4.3.1
// ST_AlignH), which X and AlignX place on a right-hand page.
type WordAnchor struct {
	Set             bool
	X, Y            float64
	AlignX, AlignY  float64
	FromPage        bool
	NoOverlap       bool
	Writer          bool
	Rise            float64
	FromFirstColumn bool
	Mirror          bool
	BreakPastArea   bool
	MirrorX         float64
}

// WrapPoint is a point of an [Office.WrapPolygon], in fractions of the
// border box's width and height.
type WrapPoint struct{ X, Y float64 }

// MinBorderStroke is the least width, in points, at which a border of
// [Office.StrokeBorders] is stroked: LibreOffice strokes a border of one
// twip (0.05 pt), Writer's hairline, two twips wide, and wider borders at
// their width.
const MinBorderStroke = 0.1

// FrameWrap is how the flow wraps around a page-anchored or page-clamped
// box ([Office.FrameWrap]), Writer's wrap modes (ODF 1.3 Part 3, 20.393
// style:wrap). WordprocessingML's wrapSquare, wrapTight and wrapThrough
// with wrapText bothSides map to [FrameWrapParallel], left and right to
// [FrameWrapLeft] and [FrameWrapRight], largest to [FrameWrapLargest];
// wrapTopAndBottom to [FrameWrapNone]; wrapNone to [FrameWrapThrough]
// (ECMA-376 Part 1, 20.4.2.15 to 20.4.2.19, 20.4.3.7 ST_WrapText).
type FrameWrap uint8

// The frame wrap modes.
const (
	// FrameWrapThrough lets the text run through the box, which paints
	// in front of it or behind it by its z-index (style:wrap run-through).
	FrameWrapThrough FrameWrap = iota
	// FrameWrapNone keeps the text above and below the box, none beside
	// it (style:wrap none): a line overlapping its band moves below it.
	FrameWrapNone
	// FrameWrapParallel lets the text beside the box on both sides
	// (style:wrap parallel).
	FrameWrapParallel
	// FrameWrapLeft lets the text on the box's left alone (style:wrap
	// left).
	FrameWrapLeft
	// FrameWrapRight lets the text on the box's right alone (style:wrap
	// right).
	FrameWrapRight
	// FrameWrapDynamic lets the text on each side wide enough for it, as
	// Writer's optimal wrap decides per line (style:wrap dynamic): a side
	// narrower than Writer's least text width takes no text.
	FrameWrapDynamic
	// FrameWrapLargest lets the text on the side with more room alone
	// (style:wrap biggest, wrapText largest).
	FrameWrapLargest
	// FrameWrapBoth lets the text on both sides of the box on one line,
	// the side before it filled first, as Word wraps a drawing of
	// wrapText bothSides (ECMA-376 Part 1, 20.4.3.7 ST_WrapText): a line
	// beside the box breaks into a piece on each side.
	FrameWrapBoth
)

// OfficeUnderlineLine is how an Office application joins the underlines
// of the glyph runs that touch on a line ([Office.OfficeUnderlineLine]):
// the runs of one Office underline kind, colour and baseline, each set by
// the same rule, draw one line, whose dash or zigzag pattern runs on from
// the first run's start across the others.
type OfficeUnderlineLine uint8

// The Office underline joins.
const (
	// OfficeLineNone draws each glyph run's own underline.
	OfficeLineNone OfficeUnderlineLine = iota
	// OfficeLineJoined joins the runs that draw their underline at one
	// place and thickness.
	OfficeLineJoined
	// OfficeLineWord also joins the runs of one face whatever their
	// underline's place and thickness, as Word does under runs of several
	// sizes: the line lies at the mean of their tops and thicknesses, each
	// run counting by its width, rounded to Word's quarter-point grid.
	OfficeLineWord
	// OfficeLinePowerPoint also joins the runs of one face whatever their
	// underline's place and thickness, as PowerPoint does under runs of
	// several sizes: the line's unit ([Office.OfficeUnderlineUnit]) is the
	// mean of their units, and its top the mean of their tops, each run
	// counting by its width, rounded to PowerPoint's grid of 0.72 points;
	// the line is a unit thick.
	OfficeLinePowerPoint
	// OfficeLinePowerPointHeavy joins as [OfficeLinePowerPoint] the runs
	// of a heavy underline, which lies a unit above the single
	// underline's top, one and a half units thick, rounded up for a solid
	// line and down for a dotted or dashed one.
	OfficeLinePowerPointHeavy
)

// OfficeUnderline is an underline kind of an Office application
// ([Office.OfficeUnderline]), named by the application and the kind:
// Word's ST_Underline (ECMA-376 Part 1, 17.18.99) and PowerPoint's
// ST_TextUnderlineType (20.1.10.82) share names whose geometry differs.
type OfficeUnderline uint8

// The Office underline kinds.
const (
	// OfficeUnderlineNone draws the underline by its decoration style.
	OfficeUnderlineNone OfficeUnderline = iota
	// WordDotted is Word's dotted and dottedHeavy: dots and gaps of a
	// point and a half, whatever the size.
	WordDotted
	// PowerPointDotted is PowerPoint's dotted and dottedHeavy: dots and
	// gaps of one unit ([Office.OfficeUnderlineUnit]).
	PowerPointDotted
	// WordDash is Word's dash and dashedHeavy: dashes of four points
	// and gaps of two, whatever the size.
	WordDash
	// PowerPointDash is PowerPoint's dash and dashHeavy: dashes of three
	// units and gaps of two.
	PowerPointDash
	// WordDashLong is Word's dashLong and dashLongHeavy: dashes of
	// eight points and gaps of four.
	WordDashLong
	// PowerPointDashLong is PowerPoint's dashLong and dashLongHeavy:
	// dashes of seven units and gaps of four.
	PowerPointDashLong
	// WordDotDash is Word's dotDash and dashDotHeavy: a dash of three
	// points, then a dot of one, each followed by a gap of one.
	WordDotDash
	// PowerPointDotDash is PowerPoint's dotDash and dotDashHeavy: a dash
	// of three units, then a dot of one, each followed by a gap of two.
	PowerPointDotDash
	// WordDotDotDash is Word's dotDotDash and dashDotDotHeavy: a dash of
	// 2.25 points, then two dots of 0.75, each followed by a gap of 0.75.
	WordDotDotDash
	// PowerPointDotDotDash is PowerPoint's dotDotDash and
	// dotDotDashHeavy: a dash of three units, then two dots of one, each
	// followed by a gap of two.
	PowerPointDotDotDash
	// PowerPointWavyDouble is PowerPoint's wavyDbl: two zigzag strips
	// one grid step of 0.72 points thick, each zigzagging down and up by
	// the unit less a step, at least a step, at 45 degrees; the lower
	// strip's top at the underline's top, the upper one a strip's height
	// above it. It applies to a wavy underline.
	PowerPointWavyDouble
	// PowerPointWavy is PowerPoint's wavy: a zigzag strip one grid step
	// of 0.72 points thick zigzagging down and up by two units less a
	// step at 45 degrees, over a band of two units whose top lies half a
	// unit, rounded up to the grid, above the underline's top. It applies
	// to a wavy underline.
	PowerPointWavy
	// PowerPointWavyHeavy is PowerPoint's wavyHeavy: a zigzag strip of
	// half a unit, at least two grid steps, zigzagging at 45 degrees over
	// a band of two units, at least a step taller than the strip, which
	// starts where [PowerPointWavy]'s does. It applies to a wavy underline.
	PowerPointWavyHeavy
)
