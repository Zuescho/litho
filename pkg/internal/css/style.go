package css

import (
	"math"
	"math/bits"
)

// This file is the contract between the CSS cascade and the layout engine:
// every field of [Style] is a computed value (CSS 2.1, 6.1.2) in the units
// the layout engine works in. A new field never changes the meaning of one
// that exists.

// Pt converts a CSS pixel count to points: 1px is 1/96 in and 1pt is 1/72
// in (CSS Values 4, 6.2).
const Pt = 0.75

// DimKind says what a [Dimension] holds.
type DimKind uint8

// The kinds of [Dimension]. Each property says which of them it takes.
const (
	// Auto is the auto keyword.
	Auto DimKind = iota
	// Points is an absolute length, resolved from any absolute or
	// font-relative unit.
	Points
	// Percent is a percentage of a reference the property names, kept as
	// written because the reference is a used value.
	Percent
	// None is the none keyword (max-width, max-height).
	None
	// Normal is the normal keyword (line-height, letter-spacing,
	// word-spacing).
	Normal
	// Number is a unitless number (line-height, tab-size).
	Number
	// FlexContent is the content keyword of flex-basis (CSS Flexbox 1,
	// 7.3.3).
	FlexContent
	// MinContent, MaxContent and FitContent are the intrinsic sizing
	// keywords min-content, max-content and fit-content of width, height
	// and their minimums and maximums (CSS Sizing 3, 3.1 and 3.2), and
	// Stretch the stretch keyword (CSS Sizing 4, 3.1), which fills the
	// containing block less the box's margins.
	MinContent
	MaxContent
	FitContent
	Stretch
	// Calc is a calculation of a length and a percentage, which only
	// resolves once the reference is known (CSS Values 4, 10.8): Value
	// points plus Fraction of the reference for a sum, calc(10% + 100px)
	// being {Calc, 75, 0.1}, or a function of the reference such as
	// min(100%, 300px), which [Dimension.Resolve] evaluates.
	Calc
	// FitContentOf is fit-content(<length-percentage>) on width, height
	// and their minimums and maximums (CSS Sizing 4, 3.2): the fit-content
	// size with the argument, read with [Dimension.FitLimit], in place of
	// the available space.
	FitContentOf
)

// Dimension is a computed length, percentage, number or keyword.
type Dimension struct {
	Kind DimKind
	// Value is the length in points for Points, the fraction of the
	// reference for Percent (0.5 for 50%), the number for Number, and 0
	// otherwise. For Calc it is the length part in points.
	Value float64
	// Fraction is the percentage part of a Calc as a fraction of the
	// reference (0.1 for 10%), 0 for every other kind.
	Fraction float64
	// expr is the calculation of a Calc that is not a sum, its lengths
	// in points, nil otherwise. It is shared and never mutated.
	expr *calcNode
}

// Pts is the Dimension of an absolute length in points.
func Pts(v float64) Dimension { return Dimension{Kind: Points, Value: v} }

// Color is an sRGB colour with straight alpha, every channel from 0 to 1.
// The zero value is transparent: it paints nothing. currentColor is already
// resolved to the element's colour.
type Color struct {
	R, G, B, A float64
}

// Transparent paints nothing.
var Transparent = Color{}

// Display is the display property (CSS 2.1, 9.2.4). flex and inline-flex
// are laid out (CSS Flexbox 1, 3), grid and inline-grid too (CSS Grid 1,
// 5.1), and contents (CSS Display 3, 2.5); the other CSS 3 values compute
// to Block, as litho does not lay them out.
type Display uint8

// The display values.
const (
	Inline Display = iota
	Block
	InlineBlock
	ListItem
	Table
	InlineTable
	TableRowGroup
	TableHeaderGroup
	TableFooterGroup
	TableRow
	TableColumnGroup
	TableColumn
	TableCell
	TableCaption
	// DisplayNone generates no box.
	DisplayNone
	// InlineListItem is display: inline list-item, an inline box with a
	// marker (CSS Display 3, 2 and CSS Lists 3, 2). Its marker is
	// always inside. Blockified, it becomes ListItem.
	InlineListItem
	// FlowRoot is a block box that establishes a block formatting context
	// for its content (CSS Display 3, 2.3).
	FlowRoot
	// Flex is a block-level flex container and InlineFlex an inline-level
	// one (CSS Flexbox 1, 3). Blockified, InlineFlex becomes Flex. The
	// children of a flex container are blockified (CSS Display 3, 2.7).
	Flex
	InlineFlex
	// Grid is a block-level grid container and InlineGrid an
	// inline-level one (CSS Grid 1, 5.1). Blockified, InlineGrid becomes
	// Grid. The children of a grid container are blockified (CSS Display
	// 3, 2.7).
	Grid
	InlineGrid
	// Ruby is an inline-level ruby container, BlockRuby a block box that
	// holds one, and RubyText a ruby annotation box (CSS Ruby 1, 2.1).
	// Blockified, Ruby becomes BlockRuby and RubyText Block. The
	// block-level children of a ruby container or annotation are
	// inlinified (CSS Display 3, 2.7). Chromium parses no ruby-base and
	// no container values, and neither does litho: a ruby's runs of other
	// children are its bases (CSS Ruby 1, 2.2).
	Ruby
	BlockRuby
	RubyText
	// Contents generates no box: the element's children and
	// pseudo-elements take its place in the box tree, and it still passes
	// its inherited properties down (CSS Display 3, 2.5). It is never
	// blockified (2.7) and computes to Block on the root (2.8).
	Contents
)

// Position is the position property (CSS 2.1, 9.3.1; CSS Position 3,
// 2). A sticky box is laid out as a relative one and offset at the
// initial scroll position, which is the one paged output prints.
type Position uint8

// The position values.
const (
	Static Position = iota
	Relative
	Absolute
	Fixed
	Sticky
)

// ZIndex is the z-index property (CSS 2.1, 9.9.1): auto, or the integer
// stack level of a positioned box's stacking context.
type ZIndex struct {
	// Auto reports z-index: auto, which creates no stacking context.
	Auto bool
	// Level is the stack level when Auto is false.
	Level int
}

// TransformKind says what a [TransformFunc] is (CSS Transforms 1, 13).
type TransformKind uint8

// The transform functions.
const (
	// TransformMatrix is matrix(a, b, c, d, e, f): V holds a to f, e and f
	// in points.
	TransformMatrix TransformKind = iota
	// TransformTranslate is translate(X, Y), translateX, translateY,
	// translate3d and translateZ: V[0] holds the z offset in points.
	TransformTranslate
	// TransformScale is scale(V[0], V[1]), scaleX and scaleY.
	TransformScale
	// TransformRotate is rotate(V[0]), V[0] in radians, clockwise on the
	// page.
	TransformRotate
	// TransformSkew is skew(V[0], V[1]), skewX and skewY, in radians.
	TransformSkew
	// TransformMatrix3D is a 3D function held as the 4x4 matrix M (CSS
	// Transforms 2, 12): matrix3d, scale3d, scaleZ, rotate3d, rotateX and
	// rotateY.
	TransformMatrix3D
	// TransformPerspective is perspective(V[0]), V[0] the distance in
	// points, at least 1px (CSS Transforms 2, 12).
	TransformPerspective
)

// TransformFunc is one function of a transform list (CSS Transforms 1, 13).
type TransformFunc struct {
	Kind TransformKind
	// X and Y are the offsets of a translation, Points or Percent of the
	// border box's width and height (CSS Transforms 1, 13.1).
	X, Y Dimension
	// V holds the numbers of the other functions.
	V [6]float64
	// M is the matrix of a TransformMatrix3D, row by row for column
	// vectors, its translation in points; nil for the other kinds.
	// Shared and never mutated.
	M *[16]float64
}

// TransformBox is the transform-box property of a CSS box (CSS Transforms
// 1, 8), which knows two reference boxes.
type TransformBox uint8

// The transform-box values of a CSS box.
const (
	// TransformBorderBox is the border box: border-box, view-box and
	// stroke-box.
	TransformBorderBox TransformBox = iota
	// TransformContentBox is the content box: content-box and fill-box.
	TransformContentBox
)

// Float is the float property (CSS 2.1, 9.5.1).
type Float uint8

// The float values.
const (
	FloatNone Float = iota
	FloatLeft
	FloatRight
)

// Clear is the clear property (CSS 2.1, 9.5.2).
type Clear uint8

// The clear values.
const (
	ClearNone Clear = iota
	ClearLeft
	ClearRight
	ClearBoth
)

// Visibility is the visibility property (CSS 2.1, 11.2). Collapse behaves
// as Hidden outside tables.
type Visibility uint8

// The visibility values.
const (
	Visible Visibility = iota
	Hidden
	VisibilityCollapse
)

// Overflow is whether a box clips its overflow in either axis (CSS
// Overflow 3, 3.1): OverflowHidden when overflow-x or overflow-y is other
// than visible. On paged output a scroll container prints at its initial
// scroll position, clipped, so scroll and auto clip as hidden does. A
// style the cascade computes keeps each axis apart: read them through
// [Style.ClipsX], [Style.ClipsY], [Style.ClipOnly] and
// [Style.ScrollContainer].
type Overflow uint8

// The overflow values.
const (
	OverflowVisible Overflow = iota
	OverflowHidden
)

// BoxSizing is the box-sizing property (CSS UI 3, 4.1).
type BoxSizing uint8

// The box-sizing values.
const (
	ContentBox BoxSizing = iota
	BorderBox
)

// BoxEdge names an edge of the box model (CSS Backgrounds 3, 3.7 and 3.8).
type BoxEdge uint8

// The box edges.
const (
	BorderEdge BoxEdge = iota
	PaddingEdge
	ContentEdge
)

// Side indexes the four sides of a box in the order CSS shorthands list
// them.
type Side uint8

// The sides.
const (
	Top Side = iota
	Right
	Bottom
	Left
)

// Corner indexes the four corners of a box in the order border-radius lists
// them.
type Corner uint8

// The corners.
const (
	TopLeft Corner = iota
	TopRight
	BottomRight
	BottomLeft
)

// BorderStyle is a border-*-style value (CSS 2.1, 8.5.3).
type BorderStyle uint8

// The border styles.
const (
	BorderNone BorderStyle = iota
	BorderHidden
	Dotted
	Dashed
	Solid
	Double
	Groove
	Ridge
	Inset
	Outset
)

// Border is one side's border.
type Border struct {
	// Width is the computed width in points, snapped as a border width
	// (CSS Values 4, 6.1.1): a width under 1px rounds up to 1px, a wider one
	// down to a whole pixel. It keeps the specified length whatever Style
	// is, as Blink, Gecko and WebKit do (CSS Backgrounds 3, 4.3); the
	// used width is 0 when Style is BorderNone or BorderHidden, and the
	// layout engine applies that.
	Width float64
	Style BorderStyle
	// Dash, when not DashAuto, is the pattern a dashed or dotted border
	// draws in place of the one the layout picks for its Style.
	Dash BorderDash
	// Lines, when its Kind is not LinesNone, is the bands a word
	// processor's border of several lines or of 3-D shades draws in place
	// of the rule its Style picks.
	Lines BorderLines
	Color Color
}

// BorderLines is a word processor's border of several lines, or of three
// shaded bands (ECMA-376 Part 1, 17.18.2 ST_Border): its kind and the
// width its sz gives, in eighths of a point. ST_Border names the lines
// and leaves their widths to the application; [BorderLines.Bands] gives
// the widths Word prints. Writer's kinds state their bands instead, in
// Twips, from the box's outer edge in.
type BorderLines struct {
	Kind    LinesKind
	Eighths uint8
	Twips   [3]uint8
}

// LinesKind is the kind of a [BorderLines]: Word's compound and 3-D
// border styles (ECMA-376 Part 1, 17.18.2 ST_Border).
type LinesKind uint8

// The kinds of [BorderLines]: double, triple, the thin and thick lines
// with a small, medium or large gap, threeDEmboss and threeDEngrave.
const (
	LinesNone LinesKind = iota
	LinesDouble
	LinesTriple
	LinesThinThickSmall
	LinesThickThinSmall
	LinesThinThickThinSmall
	LinesThinThickMedium
	LinesThickThinMedium
	LinesThinThickThinMedium
	LinesThinThickLarge
	LinesThickThinLarge
	LinesThinThickThinLarge
	LinesEmboss
	LinesEngrave
	// Word's wave and doubleWave borders: one or two zigzag lines across
	// the bands [BorderLines.Bands] gives, drawn as [BorderLines.Wave]
	// says.
	LinesWave
	LinesDoubleWave
	// Writer's double line, groove, ridge, inset and outset borders
	// (ODF 1.3, Part 3, 20.183 fo:border and 20.252
	// style:border-line-width): three bands of [BorderLines.Twips] from
	// the outer edge of the box on every side. A double line draws its
	// first and last bands in the border's colour; a groove and a ridge
	// draw three shades of it, dark to light and light to dark; an inset
	// draws its first band in the colour and its last in its dark shade,
	// an outset the other way round, the middle band a gap.
	LinesWriterDouble
	LinesWriterGroove
	LinesWriterRidge
	LinesWriterInset
	LinesWriterOutset
)

// Writer reports a kind of Writer's, whose bands lie from the outer edge
// of the box in on every side.
func (k LinesKind) Writer() bool { return k >= LinesWriterDouble }

// Bands returns the widths of the bands of l in points, from the top of a
// horizontal side and from the left of a vertical one, whichever side of
// the box it is, or from the box's outer edge for a [LinesKind.Writer]
// kind; n of them, at most five. The bands at even indexes are
// lines and those at odd ones gaps, but for a 3-D border (shaded), whose
// three bands are all drawn: light, middle and dark from the top or left
// for threeDEmboss, dark, middle and light for threeDEngrave; Writer's
// shaded kinds draw as [LinesWriterGroove] says. They sum to the width
// the border takes.
//
// Word draws, of w the sz width: a double line as two lines of w a gap
// of w apart, a triple one as three; the thick line of a thin-thick or
// thin-thick-thin border w wide, with thin lines and gaps of 0.75 points
// for a small gap, of half of w down to a quarter point, at least 0.25,
// for a medium gap, and a 0.75-point thin line, a gap of w and a thick line
// of 1.5 points for a large gap; a 3-D line w wide between two bands of
// 0.75 points, 1.5 from 3 points up. The thick line of a thin-thick
// border lies on the top or the left of the thin one on every side of the
// box, that of a thick-thin border on the bottom or the right.
//
// # Corpus evidence
//
//   - litho/docx para-borders-shading: Word prints paragraph borders of
//     1.5 points, thin-thick small gaps of a 1.5 line above or left of a
//     0.75 gap and a 0.75 line on all four sides, thick-thin ones the
//     thin line above or left, thin-thick medium gaps of 1.5, 0.75 and
//     0.75, large gaps of 1.5, 1.5 and 0.75.
//   - libreoffice/docx ooxmlexport/all_gaps_word.docx: Word prints table
//     top borders of thick-thin medium gaps of a thin line and a gap of
//     0.25 up to w of 0.75, then 0.75, 1, 1.5, 2.25 and 3 for w of 1.5,
//     2.25, 3, 4.5 and 6, above the thick line; large gaps of a 0.75 thin
//     line, a gap of w and a 1.5 thick line; 3-D lines between bands of
//     0.75 up to w of 2.25 and 1.5 from 3.
//   - litho/docx para-borders-shading: at 1.5 points, a triple border of
//     3 points draws five bands of 3, a thin-thick-thin small gap 0.75,
//     0.75, 1.5, 0.75 and 0.75.
//   - libreoffice/docx ooxmlexport/fdo67013.docx: a thick-thin small gap
//     of 3 points draws 0.75, 0.75 and 3.
//   - probe, docx: paragraph borders of 0.75, 2.25 and 4.5 points print
//     thin-thick-thin small gaps of w + 3, medium gaps of thin lines and
//     gaps of 0.25, 1 and 2.25, large gaps of 0.75, w, 1.5, w, 0.75,
//     thick-thin medium and large gaps as the thin-thick ones, and 3-D
//     emboss bands of 0.75, 0.75 and 1.5; threeDEmboss and threeDEngrave
//     of sz 24 print three bands of 1.5, 3 and 1.5 points.
func (l BorderLines) Bands() (bands [5]float64, n int, shaded bool) {
	w := float64(l.Eighths) / 8
	half := max(math.Floor(float64(l.Eighths)/4)/4, 0.25)
	bd := 0.75
	if w >= 3 {
		bd = 1.5
	}
	set := func(b ...float64) {
		n = copy(bands[:], b)
	}
	switch l.Kind {
	case LinesDouble:
		set(w, w, w)
	case LinesTriple:
		set(w, w, w, w, w)
	case LinesThinThickSmall:
		set(w, 0.75, 0.75)
	case LinesThickThinSmall:
		set(0.75, 0.75, w)
	case LinesThinThickThinSmall:
		set(0.75, 0.75, w, 0.75, 0.75)
	case LinesThinThickMedium:
		set(w, half, half)
	case LinesThickThinMedium:
		set(half, half, w)
	case LinesThinThickThinMedium:
		set(half, half, w, half, half)
	case LinesThinThickLarge:
		set(1.5, w, 0.75)
	case LinesThickThinLarge:
		set(0.75, w, 1.5)
	case LinesThinThickThinLarge:
		set(0.75, w, 1.5, w, 0.75)
	case LinesEmboss, LinesEngrave:
		set(bd, w, bd)
		shaded = true
	case LinesWave:
		_, h := l.waveTile()
		set(h)
	case LinesDoubleWave:
		set(doubleWaveBand, 0, doubleWaveBand)
	case LinesWriterDouble, LinesWriterGroove, LinesWriterRidge, LinesWriterInset, LinesWriterOutset:
		set(float64(l.Twips[0])/20, float64(l.Twips[1])/20, float64(l.Twips[2])/20)
		shaded = l.Kind != LinesWriterDouble
	case LinesNone:
	}
	return bands, n, shaded
}

// Wave reports lines drawn as zigzags, and the length of one zigzag
// along the side, in points.
//
// Word draws a wave border as a zigzag 3 points high of a 6-point period,
// but at sz 12, where it draws one 3.75 points high of a 7.5-point
// period, and a doubleWave border as two zigzags of a 6-point period
// 5.25 points high in all, whatever their sz, the text spaced from the
// zigzags' outer edge.
//
// # Corpus evidence
//
//   - probe, docx: wave borders of sz 6 and 24 print a 3-point tile of a
//     6-point period, of sz 12 one of 3.75 points and 7.5; doubleWave
//     borders a 5.25-point tile at sz 6, 12 and 24; paragraphs take that
//     room plus their space.
//   - litho/docx para-borders-shading: wave and doubleWave borders of sz
//     24 print zigzags 0.4 points thick, 3 and 5.25 points high.
func (l BorderLines) Wave() (bool, float64) {
	if l.Kind == LinesWave {
		period, _ := l.waveTile()
		return true, period
	}
	if l.Kind == LinesDoubleWave {
		return true, wavePeriod
	}
	return false, 0
}

// waveTile returns the period and the height, in points, of the zigzag
// of a wave border of l's sz ([BorderLines.Wave]).
func (l BorderLines) waveTile() (period, height float64) {
	if l.Eighths == wideWaveEighths {
		return wideWavePeriod, wideWaveBand
	}
	return wavePeriod, waveBand
}

// waveBand, doubleWaveBand and wavePeriod are the height of Word's wave
// zigzag, of each zigzag of a doubleWave border, and their period;
// wideWaveBand and wideWavePeriod those of a wave border of sz
// wideWaveEighths ([BorderLines.Wave]).
const (
	waveBand        = 3.0
	doubleWaveBand  = 2.625
	wavePeriod      = 6.0
	wideWaveEighths = 12
	wideWaveBand    = 3.75
	wideWavePeriod  = 7.5
)

// Width returns the width the border of l takes, its bands summed.
func (l BorderLines) Width() float64 {
	b, n, _ := l.Bands()
	sum := 0.0
	for _, v := range b[:n] {
		sum += v
	}
	return sum
}

// BorderDash is the dash pattern of a word processor's dashed or dotted
// border ([Border.Dash]): dashes and gaps in multiples of the border's
// width, or in points for Writer's ([BorderDash.Absolute]), stroked from
// the start of each side with butt caps, never stretched to fit the side.
type BorderDash uint8

// The border dash patterns: Word's dotted, dashed, dashSmallGap, dotDash
// and dotDotDash borders (ECMA-376 Part 1, 17.18.2 ST_Border), and
// Writer's dotted, dashed, fine-dashed, dash-dot and dash-dot-dot borders
// (ODF 1.3, Part 3, 20.183 fo:border and LibreOffice's extensions).
const (
	// DashAuto draws the pattern the layout picks for the style.
	DashAuto BorderDash = iota
	// DashWordDotted is dots one width long a width apart.
	DashWordDotted
	// DashWordDashed is dashes three widths long a width apart.
	DashWordDashed
	// DashWordSmallGap is dashes four widths long a width apart.
	DashWordSmallGap
	// DashWordDotDash is a dash three widths long, then a dot, each a
	// width apart.
	DashWordDotDash
	// DashWordDotDotDash is a dash three widths long, then two dots, each
	// a width apart.
	DashWordDotDotDash
	// DashWriterDotted is dots half a point long a point apart.
	DashWriterDotted
	// DashWriterDashed is dashes 8 points long 2.5 points apart.
	DashWriterDashed
	// DashWriterFineDashed is dashes 3 points long a point apart.
	DashWriterFineDashed
	// DashWriterDashDot is a dash 8 points long, then a dash of 2.5, each
	// 2.5 points apart.
	DashWriterDashDot
	// DashWriterDashDotDot is a dash 8 points long, then two of 2.5, each
	// 2.5 points apart.
	DashWriterDashDotDot
)

// Pattern returns the lengths of the dashes and gaps of d in turn, in
// multiples of the border's width, or in points when d is
// [BorderDash.Absolute]; nil for DashAuto.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.4.1 and 9.10.3, Writer
//     strokes character and paragraph borders of 0.5 to 4 points with the
//     dash arrays [8 2.5] (dashed), [3 1] (fine-dashed), [0.5 1] (dotted),
//     [8 2.5 2.5 2.5] (dash-dot) and [8 2.5 2.5 2.5 2.5 2.5]
//     (dash-dot-dot), whatever the width.
func (d BorderDash) Pattern() []float64 {
	switch d {
	case DashWriterDotted:
		return []float64{0.5, 1}
	case DashWriterDashed:
		return []float64{8, 2.5}
	case DashWriterFineDashed:
		return []float64{3, 1}
	case DashWriterDashDot:
		return []float64{8, 2.5, 2.5, 2.5}
	case DashWriterDashDotDot:
		return []float64{8, 2.5, 2.5, 2.5, 2.5, 2.5}
	case DashWordDotted:
		return []float64{1, 1}
	case DashWordDashed:
		return []float64{3, 1}
	case DashWordSmallGap:
		return []float64{4, 1}
	case DashWordDotDash:
		return []float64{3, 1, 1, 1}
	case DashWordDotDotDash:
		return []float64{3, 1, 1, 1, 1, 1}
	case DashAuto:
	}
	return nil
}

// Absolute reports a pattern of lengths in points, Writer's, whose dashes
// keep their lengths whatever the border's width.
func (d BorderDash) Absolute() bool {
	return d >= DashWriterDotted && d <= DashWriterDashDotDot
}

// Radius is one corner's border-radius: the horizontal and vertical radii,
// each Points or Percent of the border box's width and height respectively.
type Radius struct {
	H, V Dimension
}

// Repeat is one axis of background-repeat (CSS Backgrounds 3, 3.4).
type Repeat uint8

// The repeat values.
const (
	RepeatRepeat Repeat = iota
	RepeatNoRepeat
	RepeatSpace
	RepeatRound
)

// GradientKind is the shape of a [Gradient].
type GradientKind uint8

// The gradient shapes (CSS Images 3, 3.1 and 3.2; CSS Images 4, 3.3).
const (
	LinearGradient GradientKind = iota
	RadialGradient
	ConicGradient
)

// RadialSize is the size of a radial gradient's ending shape (CSS Images
// 3, 3.2.1, <radial-extent>), or RadialExplicit for a size given as
// lengths.
type RadialSize uint8

// The radial sizes. The zero value is the default, farthest-corner.
const (
	FarthestCorner RadialSize = iota
	ClosestSide
	ClosestCorner
	FarthestSide
	// RadialExplicit takes the size from Gradient.Radius.
	RadialExplicit
)

// GradientStop is one colour stop or transition hint of a gradient's
// colour stop list (CSS Images 3, 3.4; transition hints from CSS Images
// 4, 3.5.3), in the order written. A stop written with two positions is
// two stops of one colour.
type GradientStop struct {
	// Color is the stop's colour, currentColor resolved. A hint has none.
	Color Color
	// Position is Auto for a stop written without one, else Points or
	// Percent of the gradient line's length for a linear gradient, of
	// the ending shape's horizontal radius for a radial one, and Percent
	// of a full turn for a conic one. The fixup of
	// CSS Images 3, 3.4.3 is left to the layout engine, which knows the
	// length.
	Position Dimension
	// Hint marks a transition hint: Position is set and Color unused.
	Hint bool
	// sc is Color in its own space, which [Gradient.Mix] interpolates.
	sc spaceColor
}

// Gradient is a computed <gradient> (CSS Images 3, 3; CSS Images 4, 3):
// a linear, radial or conic one, repeating or not.
type Gradient struct {
	Kind      GradientKind
	Repeating bool
	// Angle is the direction of a linear gradient in degrees, clockwise
	// from toward the top (CSS Images 3, 3.1.1), when Corner is zero. "to
	// bottom", the default, is 180. For a conic gradient it is the from
	// angle, where its turn starts, clockwise from the top (CSS Images 4,
	// 3.3.1), in [0, 360).
	Angle float64
	// Corner points a linear gradient at a corner of its box, horizontal
	// then vertical, -1 for left or top and +1 for right or bottom; zero
	// otherwise. Its angle depends on the box, so it stays a keyword.
	Corner [2]int8
	// Diagonal runs a Corner gradient's line from the opposite corner to
	// Corner, as Chromium draws a prefixed legacy gradient; otherwise the
	// line is perpendicular to the other diagonal (CSS Images 3, 3.1.1).
	Diagonal bool
	// Circle selects a circular ending shape over an elliptical one.
	Circle bool
	Size   RadialSize
	// Radius is an explicit size: a circle's radius in Radius[0], Points;
	// an ellipse's horizontal then vertical radius, Points or Percent of
	// the box's width and height.
	Radius [2]Dimension
	// Center is the centre of a radial or conic gradient, horizontal then vertical,
	// Points or Percent of the box's width and height from its top-left
	// corner (CSS Images 3, 3.2.1, the at <position> clause).
	Center [2]Dimension
	// Stops holds at least one colour stop, hints only between two stops.
	Stops []GradientStop
	// Points, when set, places a gradient of the legacy -webkit-gradient()
	// syntax by points of its box, in place of Angle, Corner, Center,
	// Size and Radius.
	Points *GradientPoints
	// space and hue are the colour interpolation method (CSS Color 4,
	// 13), and interpolated is set unless it is sRGB on stops with no
	// missing component, where the colours interpolate as Color does. The
	// zero value interpolates in sRGB.
	space        colorSpace
	hue          hueMethod
	interpolated bool
}

// Interpolated reports whether the colours between two stops interpolate
// in a space other than sRGB, or with a missing component: [Gradient.Mix]
// then gives them, a curve in sRGB. Otherwise they interpolate as their
// sRGB colours, premultiplied (CSS Images 3, 3.4.3).
func (g *Gradient) Interpolated() bool { return g.interpolated }

// Mix returns the colour between the stops a and b at t, 0 at a and 1 at
// b, interpolated in the gradient's colour space with premultiplied alpha
// (CSS Images 4, 3.5.2; CSS Color 4, 13.4 to 13.6), clipped to sRGB.
func (g *Gradient) Mix(a, b int, t float64) Color {
	if a < 0 || b < 0 || a >= len(g.Stops) || b >= len(g.Stops) {
		return Color{}
	}
	return interpolate(g.Stops[a].sc, g.Stops[b].sc, t, g.space, g.hue).paint()
}

// SizeKind says what a [BackgroundSize] holds.
type SizeKind uint8

// The background-size kinds.
const (
	// SizeExplicit uses Width and Height, each Auto, Points or Percent of
	// the background positioning area.
	SizeExplicit SizeKind = iota
	SizeCover
	SizeContain
)

// BackgroundSize is the background-size property (CSS Backgrounds 3, 3.9).
type BackgroundSize struct {
	Kind          SizeKind
	Width, Height Dimension
}

// Shadow is one shadow of box-shadow (CSS Backgrounds 3, 7.1).
type Shadow struct {
	// X and Y are the horizontal and vertical offsets, Blur the blur
	// radius, at least 0, and Spread the spread distance, all in points.
	X, Y, Blur, Spread float64
	Color              Color
	// Inset casts the shadow inside the padding box instead of outside
	// the border box.
	Inset bool
	// Painted draws a text shadow's copy as the outlines of the run's
	// glyphs, paint that holds no text, so a reader reads the run once.
	// The copy is text otherwise, as a browser prints it.
	Painted bool
	// current records a colour given as currentColor, resolved again by
	// an element that inherits the shadow explicitly (CSS Color 4, 4.4).
	current bool
}

// ObjectFit is the object-fit property (CSS Images 3, 5.5).
type ObjectFit uint8

// The object-fit values.
const (
	FitFill ObjectFit = iota
	FitContain
	FitCover
	FitNone
	FitScaleDown
)

// Containment is the contain property's bit set (CSS Containment 2, 2).
type Containment uint8

// The containment bits. strict and content set several of them.
const (
	ContainSize Containment = 1 << iota
	ContainInlineSize
	ContainLayout
	ContainStyle
	ContainPaint
)

// FontStyle is the font-style property (CSS Fonts 4, 2.4). Oblique
// matches as italic does, its angle in [Style.FontObliqueAngle].
type FontStyle uint8

// The font-style values.
const (
	FontNormal FontStyle = iota
	FontItalic
	FontOblique
)

// FontVariant is the font-variant-caps property (CSS Fonts 4, 6.6), which
// the font-variant and font shorthands set.
type FontVariant uint8

// The font-variant-caps values.
const (
	VariantNormal FontVariant = iota
	SmallCaps
	AllSmallCaps
	PetiteCaps
	AllPetiteCaps
	Unicase
	TitlingCaps
)

// FontKerning is the font-kerning property (CSS Fonts 4, 6.3): whether
// the shaper applies the font's kerning (the OpenType kern feature, and
// the kern table it stands for). It is inherited.
type FontKerning uint8

// The font-kerning values.
const (
	// KerningAuto lets the shaper decide, which litho reads as normal.
	KerningAuto FontKerning = iota
	// KerningNormal applies the font's kerning.
	KerningNormal
	// KerningNone shapes without kerning: Writer's rendering of a
	// WordprocessingML run without w:kern (ECMA-376 Part 1, 17.3.2.19) and
	// of ODF text without style:letter-kerning (ODF 1.3 Part 3, 20.316).
	KerningNone
)

// TextAlign is the text-align property (CSS Text 3, 6.1). Start is the
// initial value: left in a left-to-right block, right in a right-to-left
// one.
type TextAlign uint8

// The text-align values.
const (
	AlignStart TextAlign = iota
	AlignEnd
	AlignLeft
	AlignRight
	AlignCenter
	AlignJustify
	// AlignJustifyAll justifies every line, the last one and the ones
	// before a forced break included (CSS Text 3, 6.1, justify-all).
	AlignJustifyAll
	// AlignAuto is text-align-last's initial value: the last line takes
	// text-align, start for justify (CSS Text 3, 6.3). text-align never
	// computes to it.
	AlignAuto
)

// TextDecoration is the text-decoration-line bit set (CSS Text Decoration
// 3, 2.1). It is not inherited; the layout engine propagates it to inline
// descendants as CSS 2.1, 16.3.1 asks.
type TextDecoration uint8

// The text-decoration-line bits.
const (
	Underline TextDecoration = 1 << iota
	Overline
	LineThrough
)

// DecorationStyle is the text-decoration-style property (CSS Text
// Decoration 3, 2.3).
type DecorationStyle uint8

// The text-decoration-style values.
const (
	DecorationSolid DecorationStyle = iota
	DecorationDouble
	DecorationDotted
	DecorationDashed
	DecorationWavy
)

// SkipInk is the text-decoration-skip-ink property (CSS Text Decoration
// 4, 2.7).
type SkipInk uint8

// The text-decoration-skip-ink values.
const (
	// SkipInkAuto interrupts underlines and overlines where they would
	// cross a glyph, except the glyphs of ideographic scripts.
	SkipInkAuto SkipInk = iota
	// SkipInkNone draws them through every glyph.
	SkipInkNone
	// SkipInkAll interrupts them at every glyph.
	SkipInkAll
)

// UnderlinePosition is the text-underline-position property (CSS Text
// Decoration 4, 2.7): zero for auto, else a set of the bits below.
type UnderlinePosition uint8

// The text-underline-position bits.
const (
	// UnderFromFont places the underline at the face's underline position.
	UnderFromFont UnderlinePosition = 1 << iota
	// UnderUnder places it under the text's descent.
	UnderUnder
	// UnderLeft and UnderRight place it on the left or right of vertical
	// text; horizontal text takes them as auto.
	UnderLeft
	UnderRight
)

// TextTransform is the text-transform property (CSS Text 3, 2.1).
type TextTransform uint8

// The text-transform values.
const (
	TransformNone TextTransform = iota
	Capitalize
	Uppercase
	Lowercase
	// MathAuto draws a text of one character found in the italic
	// mappings of MathML Core, C.1 as its mathematical italic form
	// (MathML Core, 4.2).
	MathAuto
)

// WhiteSpace is the white-space property (CSS Text 3, 3).
type WhiteSpace uint8

// The white-space values.
const (
	WhiteSpaceNormal WhiteSpace = iota
	Pre
	Nowrap
	PreWrap
	PreLine
	// BreakSpaces preserves white space like pre-wrap, but preserved
	// spaces never hang and a soft wrap opportunity follows each one
	// (CSS Text 3, 3).
	BreakSpaces
	// PreLineNowrap is white-space: preserve-breaks nowrap: spaces
	// collapse, segment breaks are kept, and lines do not wrap (CSS Text
	// 4, 3.4).
	PreLineNowrap
	// BreakSpacesNowrap is white-space: break-spaces nowrap, which lays
	// out as pre.
	BreakSpacesNowrap
)

// TextWrapStyle is the text-wrap-style property (CSS Text 4, 6.2).
type TextWrapStyle uint8

// The text-wrap-style values.
const (
	// WrapStyleAuto breaks each line as late as it fits.
	WrapStyleAuto TextWrapStyle = iota
	// WrapStyleBalance balances the lengths of the lines of a short
	// block.
	WrapStyleBalance
	// WrapStyleStable breaks as auto does.
	WrapStyleStable
	// WrapStylePretty breaks as auto does, but for the last lines of a
	// paragraph whose last line would hold one word.
	WrapStylePretty
)

// WordSpaceTransform is the word-space-transform property (CSS Text 4,
// 4.3).
type WordSpaceTransform uint8

// The word-space-transform values.
const (
	WordSpaceNone WordSpaceTransform = iota
	// WordSpaceSpace turns ideographic spaces and the word boundaries
	// marked by zero width spaces into spaces.
	WordSpaceSpace
	// WordSpaceIdeographic turns spaces and those word boundaries into
	// ideographic spaces.
	WordSpaceIdeographic
)

// LineBreak is the line-break property (CSS Text 3, 5.3).
type LineBreak uint8

// The line-break values. litho breaks loose and strict as auto.
const (
	LineBreakAuto LineBreak = iota
	LineBreakLoose
	LineBreakNormal
	LineBreakStrict
	// LineBreakAnywhere puts a soft wrap opportunity around every
	// typographic character unit, spaces and punctuation included.
	LineBreakAnywhere
)

// WordBreak is the word-break property (CSS Text 3, 5.2).
type WordBreak uint8

// The word-break values.
const (
	WordBreakNormal WordBreak = iota
	BreakAll
	KeepAll
	// WordBreakManual finds no word boundary in text written without
	// spaces between its words, where breaks come from a word list (CSS
	// Text 4, 5.2): such text breaks only where it shows a break, as at
	// a zero width space.
	WordBreakManual
)

// OverflowWrap is the overflow-wrap property (CSS Text 3, 5.5). word-wrap
// is an alias.
type OverflowWrap uint8

// The overflow-wrap values.
const (
	OverflowWrapNormal OverflowWrap = iota
	BreakWord
	Anywhere
)

// AlignKind says what a [VerticalAlign] holds.
type AlignKind uint8

// The vertical-align keywords (CSS 2.1, 10.8.1) and the length form.
const (
	Baseline AlignKind = iota
	Sub
	Super
	AlignTop
	TextTop
	Middle
	AlignBottom
	TextBottom
	// AlignLength raises the box by Length, Points or Percent of the
	// element's line-height.
	AlignLength
)

// VerticalAlign is the vertical-align property.
type VerticalAlign struct {
	Kind   AlignKind
	Length Dimension
}

// Direction is the direction property (CSS Writing Modes 4, 2.1).
type Direction uint8

// The direction values.
const (
	LTR Direction = iota
	RTL
)

// UnicodeBidi is the unicode-bidi property (CSS Writing Modes 4, 2.2).
type UnicodeBidi uint8

// The unicode-bidi values.
const (
	BidiNormal UnicodeBidi = iota
	Embed
	Isolate
	BidiOverride
	IsolateOverride
	Plaintext
)

// ListStyleType is the list-style-type property (CSS 2.1, 12.5.1).
type ListStyleType uint8

// The list-style-type values.
const (
	Disc ListStyleType = iota
	Circle
	Square
	Decimal
	DecimalLeadingZero
	LowerRoman
	UpperRoman
	LowerAlpha
	UpperAlpha
	LowerGreek
	Armenian
	Georgian
	ListNone
	// ListString draws Style.ListStyleString as the marker, as written,
	// without a suffix (CSS Lists 3, 3.1, <string>).
	ListString
	// ListNamed draws the marker in the counter style
	// Style.ListStyleString names (CSS Counter Styles 3): a predefined
	// style the values above do not cover, one an @counter-style rule
	// defines, or the anonymous style of symbols(), which a
	// [CounterStyles] spells.
	ListNamed
	// DisclosureOpen and DisclosureClosed are the disclosure triangles of
	// CSS Counter Styles 3, 6.2, pointing down and toward the inline end.
	DisclosureOpen
	DisclosureClosed
)

// ListStylePosition is the list-style-position property (CSS 2.1, 12.5.1).
type ListStylePosition uint8

// The list-style-position values.
const (
	Outside ListStylePosition = iota
	Inside
)

// ContentKind says what a [Content] value is.
type ContentKind uint8

// The content keywords and the list form (CSS Generated Content 3, 1.1).
const (
	// ContentNormal is the initial value: none on ::before and ::after,
	// the default marker on ::marker.
	ContentNormal ContentKind = iota
	// ContentNone generates no box for the pseudo-element.
	ContentNone
	// ContentList generates the items of Content.Items.
	ContentList
)

// ContentItemKind says what a [ContentItem] is.
type ContentItemKind uint8

// The content items (CSS 2.1, 12.2 and CSS Generated Content 3, 1.1).
const (
	// ItemString is Text as written, escapes resolved.
	ItemString ContentItemKind = iota
	// ItemAttr is the value of the originating element's attribute named
	// Text, Fallback when it has none (CSS Values 5, 7.7).
	ItemAttr
	// ItemCounter is the innermost counter named Text in the counter style
	// Style (CSS Lists 3, 4.8, counter()).
	ItemCounter
	// ItemCounters is every counter named Text in scope, outermost first,
	// joined by Separator, each in the counter style Style (counters()).
	ItemCounters
	// ItemOpenQuote and ItemCloseQuote draw the quote of the current depth
	// and change it; ItemNoOpenQuote and ItemNoCloseQuote change it alone
	// (CSS Generated Content 3, 2).
	ItemOpenQuote
	ItemCloseQuote
	ItemNoOpenQuote
	ItemNoCloseQuote
	// ItemImage is the image at the resolved URL Text (url()), or the
	// gradient Gradient, an image with no natural size or ratio.
	ItemImage
	// ItemLeader is a leader, Text its string repeated to fill the line
	// (CSS Generated Content 3, leader(); CSS GCPM 3, 5 moved it there).
	ItemLeader
	// ItemNamedString is the value of the named string Text on the page,
	// the assignment Pick selects (CSS GCPM 3, 2.1.2, string()); it
	// generates text in a page-margin box alone.
	ItemNamedString
	// ItemElement is a copy of the running element Text, the one Pick
	// selects on the page (CSS GCPM 3, 2.2.2, element()); it generates
	// content in a page-margin box alone.
	ItemElement
	// ItemContent is the text of the element a string-set sits on, Text
	// naming the part: "text", "before", "after" or "first-letter" (CSS
	// GCPM 3, 2.1.1.1, content()). It appears in Style.StringSet alone.
	ItemContent
	// ItemTargetCounter is the counter named Text, in the counter style
	// Style, as counter() reads it at the element Target names (CSS
	// Generated Content 3, 6.1, target-counter()).
	ItemTargetCounter
	// ItemTargetCounters is every counter named Text at the element Target
	// names, joined by Separator, as counters() reads them there (CSS
	// Generated Content 3, 6.2, target-counters()).
	ItemTargetCounters
	// ItemTargetText is the text of the element Target names, Text naming
	// the part as content() does: "content", "before", "after" or
	// "first-letter" (CSS Generated Content 3, 6.3, target-text()).
	ItemTargetText
)

// ContentItem is one item of a content list.
type ContentItem struct {
	Kind ContentItemKind
	// Text is the string, the attribute name, the counter name or the
	// image URL, as Kind says.
	Text string
	// Fallback is the text of an ItemAttr whose attribute is absent.
	Fallback string
	// Separator joins the counters of an ItemCounters.
	Separator string
	// Style is the counter style of an ItemCounter or ItemCounters,
	// decimal by default; ListNone draws nothing and ListString is not
	// used. ListNamed names the style in StyleName.
	Style ListStyleType
	// StyleName is the counter style name of a ListNamed Style.
	StyleName string
	// Pick selects the assignment of an ItemNamedString or ItemElement
	// on the page (CSS GCPM 3, 2.1.2), PickFirst by default.
	Pick PagePick
	// Target is the URL of the element an ItemTargetCounter,
	// ItemTargetCounters or ItemTargetText reads, as written, or, with
	// TargetAttr, the name of the attribute of the originating element
	// that holds it (attr()).
	Target     string
	TargetAttr bool
	// Gradient is the gradient an ItemImage paints, nil for a url(). It
	// is shared and never mutated.
	Gradient *Gradient
	// gradient is the specified gradient of an ItemImage, which the
	// cascade computes into Gradient.
	gradient *gradientSpec
}

// Content is the content property (CSS Generated Content 3, 1.1). It is
// not inherited; litho reads a content list on ::before, ::after and
// ::marker, and one image alone on an element, which it replaces (CSS
// Generated Content 3, 1.1, <content-replacement>).
type Content struct {
	Kind ContentKind
	// Items are the items of a ContentList, at least one.
	Items []ContentItem
	// Alt is the alternative text after the slash, "" for none.
	Alt string
}

// CounterOp is one counter of counter-reset, counter-increment or
// counter-set (CSS Lists 3, 4.1 to 4.3): its name and value.
type CounterOp struct {
	Name  string
	Value int
	// Reversed marks a counter-reset of reversed(name): Value is then
	// unused and the counter counts down from the number of items
	// (CSS Lists 3, 4.1).
	Reversed bool
	// Implicit marks a reversed counter written without a value.
	Implicit bool
}

// Quotes is the quotes property (CSS Generated Content 3, 2.1). The zero
// value is auto: the quotes of the content language.
type Quotes struct {
	// None reports quotes: none, which draws no quote.
	None bool
	// Pairs holds the open and close quote of each nesting level,
	// outermost first; nil for auto or none.
	Pairs [][2]string
}

// BorderCollapse is the border-collapse property (CSS 2.1, 17.6).
type BorderCollapse uint8

// The border-collapse values.
const (
	SeparateBorders BorderCollapse = iota
	CollapseBorders
)

// CaptionSide is the caption-side property (CSS Tables 3, 3.5.3): top or
// bottom.
type CaptionSide uint8

// The caption-side values.
const (
	CaptionTop CaptionSide = iota
	CaptionBottom
)

// EmptyCells is the empty-cells property (CSS 2.1, 17.6.1.1).
type EmptyCells uint8

// The empty-cells values.
const (
	Show EmptyCells = iota
	Hide
)

// TableLayout is the table-layout property (CSS 2.1, 17.5.2).
type TableLayout uint8

// The table-layout values.
const (
	TableAuto TableLayout = iota
	TableFixed
)

// Break is a break-before or break-after value (CSS Fragmentation 3, 3.1).
// The page-break-* properties map onto it: always to Page.
type Break uint8

// The break-before and break-after values.
const (
	BreakAuto Break = iota
	BreakAvoid
	BreakAvoidPage
	Page
	LeftPage
	RightPage
)

// FieldSizing is the field-sizing property (CSS Form Control Styling 1,
// 7.1).
type FieldSizing uint8

// The field-sizing values.
const (
	// FieldFixed gives a form control its default size, the one its
	// cols, rows or size attribute asks.
	FieldFixed FieldSizing = iota
	// FieldContent sizes a form control to fit its content, or its
	// placeholder when it has none.
	FieldContent
)

// BreakInside is the break-inside value (CSS Fragmentation 3, 3.2).
type BreakInside uint8

// The break-inside values.
const (
	InsideAuto BreakInside = iota
	InsideAvoid
	InsideAvoidPage
)

// Style is the computed style of one element. The zero value is not a
// valid style: start from [Initial].
type Style struct {
	Display    Display
	Position   Position
	Float      Float
	Clear      Clear
	Visibility Visibility
	Overflow   Overflow
	// overflowX and overflowY are the computed overflow-x and overflow-y
	// (see [overflowAxis]); both visible beside an Overflow of
	// OverflowHidden, as a style built without the cascade holds them,
	// mean hidden in both axes.
	overflowX, overflowY overflowAxis
	BoxSizing            BoxSizing
	// OverflowClipMargin is how far past which edge a box that clips its
	// overflow, and is not a scroll container, clips it (CSS Overflow 4,
	// 3.2); the zero value clips at the padding box.
	OverflowClipMargin ClipMargin
	// Opacity runs from 0 to 1 (CSS Color 3, 3.2).
	Opacity float64
	// MixBlendMode is how the element composites with its stacking
	// context's backdrop, and Isolation whether it forms an isolated
	// group (CSS Compositing 1, 3.2 and 3.3).
	MixBlendMode BlendMode
	Isolation    Isolation
	// Filter is the element's filter list, applied to it and its
	// descendants as one image, and BackdropFilter the list applied to
	// what lies behind it; nil for none (Filter Effects 1, 6; Filter
	// Effects 2, 3).
	Filter         []Filter
	BackdropFilter []Filter
	// ClipPath clips the element and its content (CSS Masking 1, 5.1).
	ClipPath ClipPath
	// ShapeOutside is the float area of a float (CSS Shapes 1, 6), nil for
	// none with no shape-margin or shape-image-threshold set.
	ShapeOutside *ShapeOutside
	// BaselineSource picks the line an inline-level box with several
	// aligns by (CSS Inline 3, 4.3).
	BaselineSource BaselineSource
	// TextBoxTrim and TextBoxEdge trim a block container's first and
	// last lines to a metric of their text (CSS Inline 3, 5).
	TextBoxTrim TextBoxTrim
	TextBoxEdge TextBoxEdge
	// MarginTrim truncates the margins of a block container's children
	// at its edges (CSS Box 4, 3.3).
	MarginTrim MarginTrim
	// ObjectViewBox is the part of a replaced element's picture that
	// stands for the whole (CSS Images 5, 4.1), an inset, nil for none.
	ObjectViewBox *Shape
	// PrintColorAdjust lets a converter that drops backgrounds to save
	// ink drop the element's (CSS Color Adjust 1, 3.1).
	PrintColorAdjust PrintColorAdjust
	// ContentVisibility hidden skips the element's contents (CSS Contain
	// 2, 4).
	ContentVisibility ContentVisibility
	// Clip clips an absolutely positioned element and its content (CSS
	// 2.2, 11.1.2).
	Clip ClipRect
	// Mask masks the element and its content (CSS Masking 1, 6).
	Mask Mask
	// ZIndex is the stack level of a positioned box (CSS 2.1, 9.9.1).
	ZIndex ZIndex
	// Transform is the transform list, nil for none (CSS Transforms 1,
	// 5; CSS Transforms 2, 12); TransformOrigin holds its horizontal then vertical origin, each
	// Points or Percent of the border box (CSS Transforms 1, 6).
	Transform       []TransformFunc
	TransformOrigin [2]Dimension
	// Translate, Rotate and Scale are the individual transform
	// properties, each one function or nil for none; they apply before
	// Transform, in that order (CSS Transforms 2, 5 and 6).
	Translate, Rotate, Scale []TransformFunc
	// TransformBox is the reference box of the transform and its origin
	// (CSS Transforms 1, 8).
	TransformBox TransformBox
	// Space3D holds the 3D rendering longhands (CSS Transforms 2), nil
	// while every one is initial. Shared and never mutated.
	Space3D *Space3D
	// MotionPath holds the offset longhands (CSS Motion Path 1), nil
	// while every one is initial. Shared and never mutated.
	MotionPath *MotionPath
	// GlyphPaint holds the text stroke and fill colour longhands and
	// paint-order, nil while every one is initial; read it with
	// [Style.TextStroke] and [Style.TextFill]. Shared and never mutated.
	GlyphPaint *GlyphPaint
	// FieldSizing sizes a form control by its content or by its default
	// size (CSS Form Control Styling 1, 7.1).
	FieldSizing FieldSizing
	// Appearance says whether a form control is drawn as its widget (CSS
	// Basic User Interface 4, 7.2).
	Appearance Appearance
	// AuthorBorder and AuthorBackground report that an author's or a
	// user's declaration set the element's border (its widths, styles,
	// colours, radii or image) or its background: a form control drawn as
	// its widget is then drawn as its CSS box, as Chromium draws it. Not
	// inherited.
	AuthorBorder, AuthorBackground bool
	// AuthorMarginTop and AuthorMarginBottom report that an author's or a
	// user's declaration set the element's top or bottom margin: a margin
	// the user agent sheet sets is a quirky one in quirks mode for some
	// elements (Quirks Mode Standard and HTML Standard, 15.3.3). Not
	// inherited.
	AuthorMarginTop, AuthorMarginBottom bool
	// Resize says whether the box can be resized, which a textarea's
	// resize grip shows (CSS Basic User Interface 4, 5.1).
	Resize Resize
	// AccentColor is the accent-color of a form control's widget (CSS
	// Basic User Interface 4, 6.2), nil for auto. Shared and never
	// mutated.
	AccentColor *Color
	// OuterInline reports a box whose display was inline-level before CSS
	// 2.1, 9.7 blockified it: an absolutely positioned box's static
	// position is then where its inline box would have sat on the line
	// (CSS Position 3, 4.1).
	OuterInline bool

	// Box dimensions. Width and Height take Auto, Points or Percent;
	// MinWidth and MinHeight take Points or Percent; MaxWidth and MaxHeight
	// take None, Points or Percent. Top, Right, Bottom and Left are the
	// offsets of a positioned box, Auto, Points or Percent.

	Width, Height       Dimension
	MinWidth, MinHeight Dimension
	MaxWidth, MaxHeight Dimension
	Top, Right          Dimension
	Bottom, Left        Dimension
	// AspectRatio is the box's preferred aspect ratio (CSS Sizing 4,
	// 4.1), which an automatic width or height follows.
	AspectRatio AspectRatio
	// ContainIntrinsic is the size a box under size containment takes in
	// place of its content's (CSS Sizing 4, 5.1), nil for none.
	ContainIntrinsic *IntrinsicSize
	// Animation holds the animation longhands and the timeline names the
	// element declares (CSS Animations 1, 4), nil while every one is
	// initial. The cascade applies the animations: the other fields hold
	// their animated values.
	Animation *Animations
	// Anchor holds the anchor positioning longhands (CSS Anchor
	// Positioning 1), nil while every one is initial; read it with
	// [Style.AnchorPositioning].
	Anchor *AnchorPos

	// Margin takes Auto, Points or Percent a side; Padding takes Points or
	// Percent. Both are indexed by [Side].
	Margin  [4]Dimension
	Padding [4]Dimension
	// Border is indexed by [Side].
	Border [4]Border
	// BorderRadius is indexed by [Corner].
	BorderRadius [4]Radius
	// BorderImage is the border-image drawn in place of the border styles
	// when it names an image (CSS Backgrounds 3, 6).
	BorderImage BorderImage
	// MaskBorder is the mask-border (CSS Masking 1, 7).
	MaskBorder BorderImage

	// Background (CSS Backgrounds 3). The fields from BackgroundImage
	// to BackgroundAttachment hold the first entry of each longhand's
	// list, the top layer of a background of one; BackgroundRest holds
	// the rest. Read the layers with [Style.BackgroundLayer].

	BackgroundColor Color
	// BackgroundImage is the resolved URL of the image, "" for none. A
	// gradient computes to "" and sets BackgroundGradient instead.
	BackgroundImage string
	// BackgroundGradient is the gradient the image is, nil for none, a
	// URL or a gradient litho does not paint (a conic one, reported by
	// the cascade as a warning). It is shared and never mutated.
	BackgroundGradient *Gradient
	// BackgroundRepeat holds the horizontal then the vertical repeat.
	BackgroundRepeat [2]Repeat
	// BackgroundPosition holds the horizontal then the vertical offset,
	// each Points or Percent: a percentage p puts the image's p point over
	// the area's p point (CSS Backgrounds 3, 3.6).
	BackgroundPosition [2]Dimension
	BackgroundSize     BackgroundSize
	BackgroundOrigin   BoxEdge
	BackgroundClip     BoxEdge
	// BackgroundBlendMode is how the image composites with the layers
	// and the colour beneath it (CSS Compositing 1, 9.1).
	BackgroundBlendMode BlendMode
	// BackgroundAttachment fixes the background to the viewport, the
	// element or its contents (CSS Backgrounds 3, 3.5).
	BackgroundAttachment Attachment
	// BackgroundRest holds the entries after the first of each
	// background list, nil when each list holds one: the value of almost
	// every style. Shared and never modified.
	BackgroundRest *BackgroundLists

	// BoxShadow lists the shadows in the order written, the first painted
	// on top; nil for none (CSS Backgrounds 3, 7.1).
	BoxShadow []Shadow
	// Outline is the outline's width, style and colour (CSS UI 3, 5): the
	// width computed as a border width is, the style auto computed to
	// Solid. The used width is 0 when the style is BorderNone.
	Outline Border
	// OutlineOffset is the outline-offset in points (CSS UI 3, 5.5).
	OutlineOffset float64
	// Contain is the contain property (CSS Containment 2, 2). The engine
	// reads ContainPaint, which stops the body's background reaching the
	// canvas (CSS Backgrounds 3, 2.11.2). [Style.Containment] adds what
	// ContainerType applies.
	Contain Containment
	// ContainerType is the container-type property (CSS Conditional 5,
	// 5.1), zero for normal.
	ContainerType ContainerType
	// ContainerNames is the container-name property (CSS Conditional 5,
	// 5.2), nil for none.
	ContainerNames []string
	// WillChange is what the will-change property makes of the box (CSS
	// Will Change 1, 3), zero for auto.
	WillChange WillChange
	// DarkScheme reports a dark used colour scheme, the one color-scheme
	// selects (CSS Color Adjustment 1, 2.1): light-dark() and the system
	// colours resolve under it, and the canvas of a dark root is painted
	// in the dark Canvas colour (2.2).
	DarkScheme bool

	// ObjectFit sizes a replaced element's picture in its content box
	// (CSS Images 3, 5.5).
	ObjectFit ObjectFit
	// ObjectPosition places the picture in the content box, as
	// BackgroundPosition places a background (CSS Images 3, 5.6).
	ObjectPosition [2]Dimension

	Color Color
	// FontFamilies is the family list as written, generic names included;
	// the text stack resolves them. A quoted name that spells a generic
	// keyword keeps its double quotes: it names a family, not the generic.
	//
	// nil is the initial value, which no declaration set. CSS Fonts 4, 2.1
	// leaves it to the user agent, and Chromium draws it with its standard
	// font, which is its serif family in most languages and another in
	// some ([text.BrowserFamilies]). An author's font-family: serif is the
	// list of that one name: the two are different values, and styles that
	// differ in that alone are not shared ([Styles.Share]).
	FontFamilies []string
	// FontSize is the computed size in points.
	FontSize float64
	// fontSizeKeyword and fontSizeAbsolute carry what the font size was
	// derived from, inherited with it: the absolute-size keyword it comes
	// from, 1 for xx-small to 8 for xxx-large, 0 for none, and whether a
	// length other than a font-relative one set it. The monospace size
	// rule of [fixMonospaceSize] reads them.
	fontSizeKeyword  int8
	fontSizeAbsolute bool
	// FontWeight is the numeric weight, 100 to 900.
	FontWeight  int
	FontStyle   FontStyle
	FontVariant FontVariant
	FontKerning FontKerning
	// FontVariantLigatures, FontVariantNumeric, FontVariantEastAsian,
	// FontVariantPosition, FontVariantAlternates and FontVariantEmoji are
	// the font-variant longhands other than font-variant-caps (CSS Fonts
	// 4, 6.4 to 6.13), zero for normal; FontVariantAlternates is nil for
	// normal and shared, never modified.
	FontVariantLigatures  Ligatures
	FontVariantNumeric    NumericVariant
	FontVariantEastAsian  EastAsianVariant
	FontVariantPosition   VariantPosition
	FontVariantAlternates *Alternates
	FontVariantEmoji      VariantEmoji
	// FontPalette is font-palette (CSS Fonts 4, 9.1), nil for normal;
	// shared and never modified.
	FontPalette *FontPalette
	// FontFeatureSettings is font-feature-settings (CSS Fonts 4, 6.12),
	// nil for normal; the slice is shared and never modified.
	FontFeatureSettings []FeatureSetting
	// FontVariationSettings is font-variation-settings (CSS Fonts 4,
	// 8.2), nil for normal, each tag once; the slice is shared and never
	// modified.
	FontVariationSettings []VariationSetting
	// FontOpticalSizing is font-optical-sizing (CSS Fonts 4, 8.1).
	FontOpticalSizing OpticalSizing
	// FontLanguageOverride is font-language-override (CSS Fonts 4, 6.14),
	// the OpenType language system tag that shapes the text, "" for
	// normal.
	FontLanguageOverride string
	// FontSizeAdjust is font-size-adjust (CSS Fonts 5, 2.6), which
	// changes the used font size and leaves the computed one.
	FontSizeAdjust FontSizeAdjust
	// NoSynthesizeSmallCaps is font-synthesis-small-caps: none, small
	// capitals a face lacks are not synthesised (CSS Fonts 4, 5.5).
	NoSynthesizeSmallCaps bool
	// FontObliqueAngle is the angle of font-style: oblique in degrees,
	// 14 for a bare oblique, 0 for normal and italic (CSS Fonts 4, 2.4).
	FontObliqueAngle float64
	// FontStretch is font-stretch in percent of the normal width, 0
	// standing for normal, 100% (CSS Fonts 4, 2.3).
	FontStretch float64
	// NoSynthesizeWeight and NoSynthesizeStyle are font-synthesis without
	// weight and without style: the bold and the slant a face lacks are
	// not synthesised (CSS Fonts 4, 5.5).
	NoSynthesizeWeight, NoSynthesizeStyle bool
	// LineHeight takes Normal, Points or Number (CSS 2.1, 10.8.1): a
	// percentage has become Points, a number stays a factor of the
	// font size of each descendant.
	LineHeight Dimension

	TextAlign      TextAlign
	TextDecoration TextDecoration
	// TextAlignLast aligns the last line of a block and every line before
	// a forced break (CSS Text 3, 6.3), AlignAuto by default.
	TextAlignLast TextAlign
	// TextDecorationColor is the colour of the decoration lines, the
	// element's color for currentColor (CSS Text Decoration 3, 2.2).
	TextDecorationColor Color
	// TextDecorationStyle is the style of the decoration lines.
	TextDecorationStyle DecorationStyle
	// TextDecorationSkipInk says where underlines and overlines skip the
	// glyphs they cross (CSS Text Decoration 4, 2.7), SkipInkAuto by
	// default.
	TextDecorationSkipInk SkipInk
	// TextWrapStyle is how lines that wrap are broken (CSS Text 4, 6.2),
	// WrapStyleAuto by default.
	TextWrapStyle TextWrapStyle
	// Hyphens says whether a word breaks at its soft hyphens or, under
	// HyphensAuto, also where its language's patterns allow (CSS Text 3,
	// 5.4), HyphensManual by default.
	Hyphens Hyphens
	// HyphenateLimitChars bounds the words automatic hyphenation breaks
	// (CSS Text 4, 6.2), 0 for auto in each field.
	HyphenateLimitChars HyphenateLimitChars
	// HyphenateCharacter is what a line that ends at a soft hyphen ends
	// with (CSS Text 4, 5.5).
	HyphenateCharacter HyphenateCharacter
	// RubyPosition, RubyAlign and RubyOverhang place a ruby annotation
	// and the content of a ruby column (CSS Ruby 1, 4.1 to 4.3).
	RubyPosition RubyPosition
	RubyAlign    RubyAlign
	RubyOverhang RubyOverhang
	// TextEmphasisMark is the emphasis mark drawn over each character
	// that takes one, "" for none (CSS Text Decoration 3, 3.1), in
	// TextEmphasisColor (3.2) on the side TextEmphasisPosition gives
	// (3.4).
	TextEmphasisMark     string
	TextEmphasisColor    Color
	TextEmphasisPosition EmphasisPosition
	// InitialLetter makes a ::first-letter an initial letter, the size of
	// several lines, sunk into them (CSS Inline 3, 4.3).
	InitialLetter InitialLetter
	// TextUnderlinePosition says where underlines lie (CSS Text Decoration
	// 4, 2.7), zero for auto.
	TextUnderlinePosition UnderlinePosition
	// TextDecorationThickness takes Auto, Normal for from-font, Points or
	// Percent of the font size (CSS Text Decoration 4, 2.6).
	TextDecorationThickness Dimension
	// TextUnderlineOffset takes Auto, Points or Percent of the font size:
	// the distance from the alphabetic baseline down to the underline
	// (CSS Text Decoration 4, 3.3).
	TextUnderlineOffset Dimension
	// LineThroughOffset is the distance, in points, from the alphabetic
	// baseline up to the top of the line-through, and LineThroughThickness
	// its thickness, where an application sets them apart from the
	// underline's; a double line-through adds its second line a thickness
	// above. A thickness of 0 keeps the user agent's place and the
	// decoration's thickness. No CSS property sets them (CSS Text
	// Decoration 3, 2.1 leaves the line-through's position to the user
	// agent). They are float32 to keep a Style in its allocation class.
	LineThroughOffset    float32
	LineThroughThickness float32
	// TextIndent takes Points, Percent or Calc of the containing block's
	// width; TextIndentHanging inverts the lines it indents, and
	// TextIndentEachLine indents the first line after each forced break as
	// well as the first (CSS Text 3, 8.1).
	TextIndent         Dimension
	TextIndentHanging  bool
	TextIndentEachLine bool
	TextTransform      TextTransform
	// MathStyle, MathShift and MathDepth are math-style, math-shift and
	// the computed math-depth (MathML Core, 4.3 to 4.5).
	MathStyle MathStyle
	MathShift MathShift
	MathDepth int32
	// Zoom is the effective zoom (CSS Viewport 1, 4), 0 standing for 1:
	// read it with [Style.UsedZoom].
	Zoom float64
	// LetterSpacing and WordSpacing take Normal, Points, or Percent or
	// Calc of the element's own font size, which [Dimension.Resolve]
	// against FontSize gives.
	LetterSpacing Dimension
	WordSpacing   Dimension
	WhiteSpace    WhiteSpace
	WordBreak     WordBreak
	OverflowWrap  OverflowWrap
	LineBreak     LineBreak
	// WordSpaceTransform turns word separators into another one.
	WordSpaceTransform WordSpaceTransform
	// TextJustify is the justification method (CSS Text 3, 7.4).
	TextJustify TextJustify
	// TextAutospace is the spacing between ideographs and other scripts
	// (CSS Text 4, 8.2).
	TextAutospace TextAutospace
	// TextAutospaceSize is the space text-autospace adds, in ems, 0
	// standing for the default 1/8 (Chromium's text-autospace-size).
	TextAutospaceSize float64
	// TextShadow lists the shadows of the text in the order written, the
	// first painted on top; nil for none (CSS Text Decoration 3, 4).
	TextShadow []Shadow
	// NoSpacingTrim is text-spacing-trim: space-all, which keeps adjacent
	// fullwidth punctuation full width (CSS Text 4, 8.3).
	NoSpacingTrim bool
	// TabSize takes Number (a count of spaces) or Points.
	TabSize Dimension
	// TabStops are the tab stops of a block container, in increasing Pos,
	// which a tab character in its lines advances to before the TabSize
	// multiples (WordprocessingML tabs, ODF style:tab-stops). No CSS
	// property sets them: an Office converter fills them; see [TabStop].
	// Non-nil, even empty, it also lays the container's tabs out as the
	// Office formats do rather than as CSS Text 3, 4.2 does: see [TabStop].
	TabStops []TabStop
	// MinLineHeight is the least height of a line box, in points, 0 for
	// none: the line is at least this tall and grows with its content
	// (WordprocessingML spacing lineRule atLeast, ODF
	// fo:line-height-at-least). No CSS property sets it.
	MinLineHeight float64
	// LineRule says how a block container's LineHeight sizes its line
	// boxes and where it puts their baseline: CSS half-leading, or an
	// Office rule. No CSS property sets it; see [LineRule].
	LineRule LineRule
	// PageAnchor makes an absolutely positioned box's containing block the
	// page box, margins included, of the page its static position falls
	// on, as Word and Writer anchor a frame to the page (ECMA-376 Part 1,
	// 20.4.3.4 relativeFrom page; ODF 1.3 Part 3, 20.298 style:vertical-rel
	// page): it paints on that page alone, over its margins too. No CSS
	// property sets it; it applies to Position Absolute alone.
	PageAnchor bool
	// AnchorPage is the page, counted from 1, whose page box a
	// page-anchored box sits in, 0 for the page its static position falls
	// on (ODF 1.3 Part 3, 19.758 text:anchor-page-number); see
	// [Style.PageAnchor]. No CSS property sets it.
	AnchorPage int
	// PageClamp keeps a float, or an absolutely positioned box that is not
	// page-anchored, on the page its anchor falls on, the float's place in
	// the flow or the box's static position: laid out as any other, it
	// moves whole onto that page's page box, down to its top edge when it starts above it, else up
	// until its bottom edge meets the page box's, the top edge winning for
	// a box taller than the page; it paints on that page alone, over the
	// margins too, and adds no page; the text beside a float wraps around
	// its part over the page area. Writer keeps an object anchored to a
	// paragraph or a character inside its page so (ODF 1.3 Part 3, 20.267
	// style:flow-with-text false, LibreOffice's default for ODF and
	// WordprocessingML alike). No CSS property sets it.
	PageClamp bool
	// JustifyShrink is the share of its width a word separator of a
	// justified line may give up, 0 for none: a justified block container
	// takes one more word on a line when it fits once the separators the
	// line holds, and the one before it, are that much narrower and two
	// thirds of the word and its separator fit before them, and
	// justification shrinks them to fit, as Word lays out
	// WordprocessingML of Word 2013's compatibility mode and later
	// (MS-DOCX, 2.3.4 compatibilityMode 15). Under [Office.WriterLines]
	// Writer's weighing of the narrowing against the widening decides
	// instead of the two thirds, as Writer lays out ODF text under its
	// JustifyLinesWithShrinking setting. A line holding a tab does not
	// shrink. No CSS property sets it.
	JustifyShrink float64
	// WordRules lays a block container out by Word's rules where they
	// differ from Writer's and CSS's, as Word lays out WordprocessingML of
	// that compatibility mode (MS-DOCX, 2.3.4 compatibilityMode), 0 for
	// none. Under an Office line rule, single spacing included, a line's
	// height comes from the glyph runs it holds and rounds to a twentieth
	// of a point; the container's own font, its paragraph mark's, counts
	// only on an empty line and, from mode 15, on a line of pictures
	// alone, whose bottoms then sit at its descent, where an earlier mode
	// sizes such a line by its pictures. A paragraph that cannot leave
	// Orphans lines before a page break and Widows after it moves whole to
	// the next page. At 0 the container's font is a strut every line is at
	// least as tall as, and a paragraph too short to honour both keeps its
	// orphans, as Chromium lays out. No CSS property sets it.
	WordRules int
	// TextScale scales the glyphs of the text horizontally, 1 for the
	// natural width, 0 for 1 (WordprocessingML w, ODF style:text-scale). No
	// CSS property sets it; the engine writes it as typeset.Text.HScale.
	TextScale     float64
	VerticalAlign VerticalAlign
	Direction     Direction
	UnicodeBidi   UnicodeBidi
	// WritingMode is the writing-mode property (CSS Writing Modes 4, 3.1,
	// writing.go).
	WritingMode WritingMode
	// TextOrientation is the text-orientation property (CSS Writing
	// Modes 4, 5.1, writing.go).
	TextOrientation TextOrientation
	// TextCombineUpright is the text-combine-upright property (CSS
	// Writing Modes 4, 9.1, writing.go).
	TextCombineUpright TextCombine
	// TextOverflow is the mark a line of a block container whose overflow
	// is not visible shows where its content overflows the end edge (CSS
	// Overflow 4, 5.1).
	TextOverflow OverflowMark
	// LineClamp is max-lines, line-clamp: auto, continue, block-ellipsis
	// and the legacy -webkit-line-clamp (CSS Overflow 4, 6).
	LineClamp LineClamp
	// legacyBox is the legacy flexible box of display: -webkit-box
	// (webkitbox.go), which the cascade maps onto the flex properties.
	legacyBox legacyBox

	ListStyleType     ListStyleType
	ListStylePosition ListStylePosition
	// ListStyleImage is the resolved URL of the marker image, "" for none.
	ListStyleImage string
	// ListStyleString is the marker string when ListStyleType is
	// ListString, the counter style name when it is ListNamed.
	ListStyleString string

	// Generated content (CSS Generated Content 3 and CSS Lists 3, 4).

	// Content is the content of a pseudo-element; the converter reads
	// it on the style [Computed.Pseudo] returns.
	Content Content
	// CounterReset, CounterIncrement and CounterSet list the counters
	// each property names in the order written, nil for none. They are
	// not inherited.
	CounterReset     []CounterOp
	CounterIncrement []CounterOp
	CounterSet       []CounterOp
	// Quotes is inherited.
	Quotes Quotes

	BorderCollapse BorderCollapse
	// BorderSpacing holds the horizontal then the vertical spacing in
	// points.
	BorderSpacing [2]float64
	CaptionSide   CaptionSide
	EmptyCells    EmptyCells
	TableLayout   TableLayout

	// Fragmentation (CSS Fragmentation 3).

	BreakBefore Break
	BreakAfter  Break
	BreakInside BreakInside
	// Orphans and Widows are the minimum line counts, at least 1.
	Orphans int
	Widows  int
	// Page is the page type name a box asks to be laid out on, "" for
	// auto (CSS Page 3, 4.1, the page property). It is not inherited: the
	// layout resolves auto against the nearest ancestor with a name.
	Page string

	// Flexible box layout (CSS Flexbox 1) and the box alignment of flex
	// containers and items (CSS Box Alignment 3). None is inherited.

	// FlexDirection and FlexWrap are a flex container's main axis and
	// line wrapping (CSS Flexbox 1, 5.1 and 5.2).
	FlexDirection FlexDirection
	FlexWrap      FlexWrap
	// Order places a flex item in order-modified document order (CSS
	// Flexbox 1, 5.4).
	Order int
	// FlexGrow and FlexShrink are a flex item's flex factors, finite and
	// non-negative (CSS Flexbox 1, 7.3).
	FlexGrow, FlexShrink float64
	// FlexBasis takes Auto, FlexContent, Points, or Percent of the flex
	// container's inner main size (CSS Flexbox 1, 7.3.3).
	FlexBasis Dimension
	// JustifyContent and AlignContent distribute a flex container's
	// items along its main axis and its lines along its cross axis;
	// AlignItems is the default AlignSelf of its items, which aligns an
	// item in its line's cross axis (CSS Box Alignment 3, 5 and 6).
	// AlignSelf alone takes BoxAuto.
	JustifyContent BoxAlign
	AlignContent   BoxAlign
	AlignItems     BoxAlign
	AlignSelf      BoxAlign
	// RowGap and ColumnGap are the gutters between a flex container's
	// lines and items: Normal, Points, or Percent of the container's
	// content box in the gap's axis (CSS Box Alignment 3, 8).
	RowGap, ColumnGap Dimension
	// Columns is the multi-column style (CSS Multicol 1, multicol.go).
	Columns Columns
	// BoxDecorationBreak says whether a box broken across fragmentainers
	// is sliced or cloned at the breaks (CSS Fragmentation 3, 5.4).
	BoxDecorationBreak BoxDecorationBreak
	// MinWidthAuto and MinHeightAuto report a min-width or min-height of
	// auto, the initial value (CSS Sizing 3, 4.4): MinWidth or MinHeight
	// then holds Pts(0), its used value on a box that is not a flex item,
	// and a flex item takes its automatic minimum size in its main axis
	// instead (CSS Flexbox 1, 4.5).
	MinWidthAuto, MinHeightAuto bool

	// Grid layout (CSS Grid 1) and the box alignment of grid items (CSS
	// Box Alignment 3). None is inherited.

	// GridTemplateRows and GridTemplateColumns are the explicit grid's
	// track lists (CSS Grid 1, 7.2); the zero value is none.
	GridTemplateRows, GridTemplateColumns TrackList
	// GridTemplateAreas names the explicit grid's areas (CSS Grid 1,
	// 7.3), nil for none.
	GridTemplateAreas *GridAreas
	// GridAutoRows and GridAutoColumns size the implicit tracks, cycled
	// (CSS Grid 1, 7.6); empty is a single auto track.
	GridAutoRows, GridAutoColumns []TrackSize
	// GridAutoFlow is the auto-placement algorithm's direction and
	// packing (CSS Grid 1, 7.7).
	GridAutoFlow GridAutoFlow
	// GridRowStart, GridRowEnd, GridColumnStart and GridColumnEnd place a
	// grid item (CSS Grid 1, 8.3); the zero value is auto.
	GridRowStart, GridRowEnd, GridColumnStart, GridColumnEnd GridLine
	// JustifyItems is the default JustifySelf of a grid container's items,
	// and JustifySelf aligns a grid item in its area's inline axis (CSS
	// Box Alignment 3, 6.1 and 6.2); legacy computes to BoxNormal, and
	// JustifySelf alone takes BoxAuto. Flex layout ignores both.
	JustifyItems, JustifySelf BoxAlign
	// Paged media extras (CSS Generated Content for Paged Media 3). None
	// is inherited.

	// StringSet lists the named strings the element sets, in declaration
	// order, nil for none (CSS GCPM 3, 2.1.1, string-set).
	StringSet []NamedString
	// Running is the name of the running element the element becomes, ""
	// for none (CSS GCPM 3, 2.2.1, position: running()): it leaves the
	// flow and element() copies it into the page-margin boxes. Position
	// computes to static.
	Running string
	// Note is the name of the note the element becomes, "" for none
	// (position: note(), the notes WeasyPrint draws): it leaves the flow,
	// its ::note-call stays in it, and the element, between its
	// ::note-marker and its ::note-callback, moves to the note area of
	// the page the call lands on ([PageStyle.NoteArea]). Position
	// computes to static.
	Note string
	// Footnote reports float: footnote (CSS GCPM 3, 3.2): the element
	// becomes a footnote element, its call stays in the flow and its body
	// moves to the footnote area. Float computes to none.
	Footnote bool
	// FootnoteDisplay and FootnotePolicy are footnote-display and
	// footnote-policy (CSS GCPM 3, 3.3 and 3.8).
	FootnoteDisplay FootnoteDisplay
	FootnotePolicy  FootnotePolicy
	// BookmarkLevel is bookmark-level (CSS Generated Content 3, 8.1): the
	// level of the outline entry the element makes, 1 at the top, 0 for
	// none.
	BookmarkLevel int
	// BookmarkLabel is bookmark-label (CSS Generated Content 3, 8.2): the
	// items the entry's title is built from, as string-set takes them; nil
	// for the initial content(text).
	BookmarkLabel []ContentItem
	// BookmarkClosed is bookmark-state: closed (CSS Generated Content 3,
	// 8.3): the entry starts with its children hidden.
	BookmarkClosed bool

	// Office holds the fields the Office converters fill for frames,
	// chains of linked boxes and borders (office.go). None is inherited.
	Office

	// currentColor records the colour longhands whose computed value is
	// the currentColor keyword (CSS Color 4, 4.4): the exported field
	// holds it resolved, and an element that inherits it explicitly
	// resolves it again against its own color.
	currentColor colorSlots
	// colorExprs holds, for each colour longhand of currentColor, the
	// colour function its value resolves against color, such as
	// color-mix(in srgb, currentColor, red), nil for the currentColor
	// keyword itself (CSS Color 5, 3 and 4). It is shared between styles
	// and copied before a write.
	colorExprs *[numColorSlots]*token
	// flexOrGrid records a flex or grid container laid out as a block in
	// this version, a grid container or a prefixed flex one the layout
	// does not know: the page property does not apply to its children,
	// which are flex or grid items (CSS Page 3, 4.1), any more than to
	// those of a flex container it lays out.
	flexOrGrid bool
	// ListItemRoot marks a list item that establishes a block formatting
	// context (CSS Display 3, 2.3): a ListItem of display: flow-root
	// list-item, or an InlineBlock of display: inline flow-root list-item,
	// an inline-level block container with a marker (see
	// [Style.MakesListItem]).
	ListItemRoot bool
	// WideLetterSpacing adds the letter spacing twice after a character
	// of East Asian Width wide or fullwidth, as Word spaces the characters
	// of a run (see text.Style.WideLetterSpacing). It applies to the
	// characters of the inline box that sets it. No CSS property sets it.
	WideLetterSpacing bool
	// OverflowPunctuation lets a fullwidth or ideographic comma or full
	// stop, or a fullwidth colon or semicolon, that ends a line and does
	// not fit on it hang past the line's end, drawn but neither fitted nor
	// aligned, as Word lets the punctuation of a paragraph of
	// w:overflowPunct hang (ECMA-376 Part 1, 17.3.1.21). It applies to the
	// lines of a block container. No CSS property sets it.
	OverflowPunctuation bool
	// CompressPunctuation lets a line take more text by narrowing the
	// fullwidth closing punctuation before its end, by up to half an em in
	// all, as Word compresses punctuation under
	// w:characterSpacingControl compressPunctuation (ECMA-376 Part 1,
	// 17.15.1.18). It applies to the lines of a block container that do
	// not end its paragraph. No CSS property sets it.
	CompressPunctuation bool
}

// MakesListItem reports a style whose box is a list item, which has a
// marker and counts in the list-item counter (CSS Lists 3, 2): display
// list-item in any of its forms.
func (s *Style) MakesListItem() bool {
	return s.Display == ListItem || s.Display == InlineListItem || s.Display == InlineBlock && s.ListItemRoot
}

// colorSlots is a bit set of the colour longhands other than color.
type colorSlots uint8

// The colour longhands that can hold currentColor.
const (
	slotBackground colorSlots = 1 << iota
	slotBorderTop
	slotBorderRight
	slotBorderBottom
	slotBorderLeft
	slotOutline
	slotTextDecoration
	slotTextEmphasis
	numColorSlots = 8
)

// slotIndex returns the index of the one bit of slot.
func slotIndex(slot colorSlots) int { return bits.TrailingZeros8(uint8(slot)) }

// slotValue returns the specified value of the colour longhand slot of
// s, which holds currentColor or a colour function of it.
func (s *Style) slotValue(slot colorSlots) colorValue {
	if s.colorExprs != nil {
		if e := s.colorExprs[slotIndex(slot)]; e != nil {
			return colorValue{expr: e}
		}
	}
	return colorValue{current: true}
}

// setColorExpr records e as the colour function of slot, nil for none.
func (s *Style) setColorExpr(slot colorSlots, e *token) {
	i := slotIndex(slot)
	switch {
	case s.colorExprs == nil && e == nil, s.colorExprs != nil && s.colorExprs[i] == e:
		return
	case s.colorExprs == nil:
		s.colorExprs = new([numColorSlots]*token)
	default:
		cp := *s.colorExprs
		s.colorExprs = &cp
	}
	s.colorExprs[i] = e
	if *s.colorExprs == ([numColorSlots]*token{}) {
		s.colorExprs = nil
	}
}

// Initial returns the initial value of every property (CSS 2.1, appendix
// F), with the root's font size at medium, 16px.
func Initial() *Style {
	st := InitialValue()
	return &st
}

// InitialValue is [Initial] as a value, for a style built on the stack
// and then shared ([Styles.ShareCopy]).
func InitialValue() Style {
	return Style{
		Opacity:            1,
		ZIndex:             ZIndex{Auto: true},
		TransformOrigin:    [2]Dimension{{Kind: Percent, Value: 0.5}, {Kind: Percent, Value: 0.5}},
		MinWidth:           Pts(0),
		MinHeight:          Pts(0),
		MaxWidth:           Dimension{Kind: None},
		MaxHeight:          Dimension{Kind: None},
		Margin:             [4]Dimension{Pts(0), Pts(0), Pts(0), Pts(0)},
		Padding:            [4]Dimension{Pts(0), Pts(0), Pts(0), Pts(0)},
		BackgroundPosition: [2]Dimension{{Kind: Percent}, {Kind: Percent}},
		BackgroundOrigin:   PaddingEdge,
		ObjectPosition:     [2]Dimension{{Kind: Percent, Value: 0.5}, {Kind: Percent, Value: 0.5}},
		Color:              Color{A: 1},
		// text-emphasis-color is inherited and starts as currentColor,
		// which an element without a value resolves against its own
		// color (CSS Text Decoration 3, 3.2).
		TextEmphasisColor:   Color{A: 1},
		currentColor:        slotTextEmphasis,
		FontSize:            16 * Pt,
		fontSizeKeyword:     mediumKeyword,
		FontWeight:          400,
		LineHeight:          Dimension{Kind: Normal},
		TextIndent:          Pts(0),
		LetterSpacing:       Dimension{Kind: Normal},
		WordSpacing:         Dimension{Kind: Normal},
		TabSize:             Dimension{Kind: Number, Value: 8},
		TextAlignLast:       AlignAuto,
		TextDecorationColor: Color{A: 1},
		Orphans:             2,
		Widows:              2,
		FlexShrink:          1,
		AlignSelf:           BoxAuto,
		JustifySelf:         BoxAuto,
		RowGap:              Dimension{Kind: Normal},
		ColumnGap:           Dimension{Kind: Normal},
		MinWidthAuto:        true,
		MinHeightAuto:       true,
	}
}

// FlexDirection is the flex-direction property (CSS Flexbox 1, 5.1).
type FlexDirection uint8

// The flex-direction values.
const (
	FlexRow FlexDirection = iota
	FlexRowReverse
	FlexColumn
	FlexColumnReverse
)

// FlexWrap is the flex-wrap property (CSS Flexbox 1, 5.2).
type FlexWrap uint8

// The flex-wrap values.
const (
	NoWrap FlexWrap = iota
	Wrap
	WrapReverse
)

// BoxAlign is a value of justify-content, align-content, align-items or
// align-self (CSS Box Alignment 3, 4): a keyword, with the safe overflow
// position as the [BoxSafe] bit. unsafe and no overflow position compute
// alike, the alignment honoured whatever overflows, but in align-self and
// justify-self, where an absolutely positioned box's default overflow
// alignment differs from unsafe (4.4.1.2): there unsafe is the
// [BoxUnsafe] bit.
type BoxAlign uint8

// The alignment keywords. first baseline computes to BoxBaseline.
const (
	BoxNormal BoxAlign = iota
	BoxAuto
	BoxStretch
	BoxBaseline
	BoxLastBaseline
	BoxCenter
	BoxStart
	BoxEnd
	BoxFlexStart
	BoxFlexEnd
	BoxSelfStart
	BoxSelfEnd
	BoxLeft
	BoxRight
	BoxSpaceBetween
	BoxSpaceAround
	BoxSpaceEvenly
	// BoxAnchorCenter centres an absolutely positioned box on its default
	// anchor box (CSS Anchor Positioning 1, 4.2); elsewhere it is
	// BoxCenter.
	BoxAnchorCenter
)

// BoxSafe is the bit of the safe overflow position: an alignment that
// would overflow the alignment container falls back to start (CSS Box
// Alignment 3, 4.4).
const BoxSafe BoxAlign = 0x80

// BoxUnsafe is the bit of the unsafe overflow position of align-self and
// justify-self: the box keeps its alignment whatever overflows, where an
// absolutely positioned box would otherwise shift (CSS Box Alignment 3,
// 4.4 and 4.4.1.2).
const BoxUnsafe BoxAlign = 0x40

// Keyword returns a with the overflow position bits cleared.
func (a BoxAlign) Keyword() BoxAlign { return a &^ (BoxSafe | BoxUnsafe) }

// Unsafe reports the unsafe overflow position of a self-alignment value.
func (a BoxAlign) Unsafe() bool { return a&BoxUnsafe != 0 }

// Safe reports the safe overflow position.
func (a BoxAlign) Safe() bool { return a&BoxSafe != 0 }

// Orientation is the orientation part of the @page size descriptor (CSS
// Page 3, 5.1).
type Orientation uint8

// The orientation values.
const (
	OrientationAuto Orientation = iota
	Portrait
	Landscape
)

// PageStyle is the computed style of a page box (CSS Page 3).
type PageStyle struct {
	// Width and Height are the page size in points from the size
	// descriptor, both 0 when it is auto: the caller's paper applies.
	Width, Height float64
	// Orientation flips the caller's paper when Width and Height are 0.
	Orientation Orientation
	// Margin is indexed by [Side], Auto for a side the rules leave to the
	// caller, Points or Percent of the page size otherwise.
	Margin [4]Dimension
	// Background is the page box's background (CSS Page 3, page
	// backgrounds and painting order): a style whose Background fields
	// hold what the @page rules set, every other field initial. nil when
	// no rule sets a background property.
	Background *Style
	// MarginBoxes holds the generated page-margin boxes (CSS Page 3, 5),
	// filled by [Resolver.PageIn] alone: each box's computed style, its
	// content in Content. A box absent generates nothing.
	MarginBoxes map[MarginBox]*Style
	// Footnote is the computed style of the page's footnote area, the
	// @footnote rule (CSS GCPM 3, 3.4), filled by [Resolver.PageIn]: nil
	// when no rule styles it, which leaves the area unstyled.
	Footnote *Style
	// NoteArea is the computed style of the page's note area, the
	// @note-area rule, filled by [Resolver.PageIn]: nil when no rule
	// styles it. Its content names the notes it shows with element(), its
	// display, float and position place it on the page.
	NoteArea *Style
	// Bleed is the bleed descriptor, Auto or Points (CSS Page 3, 7.2):
	// how far the page background paints past the trim, Auto computing
	// to 6pt with crop marks and 0 otherwise ([PageStyle.UsedBleed]).
	Bleed Dimension
	// Marks are the page marks drawn outside the trim (CSS Page 3, 7.1).
	Marks Marks
	// Turn is the page-orientation descriptor (CSS Page 3, 7.3): how the
	// page is turned on its sheet once laid out.
	Turn PageTurn
	// AreaWidth and AreaHeight are the width and height of the page
	// context, Auto or Points: a length sizes the page area, and the page
	// box grows or shrinks around it with its margins, over the size
	// descriptor (CSS Page 3, 3.2, the page area).
	AreaWidth, AreaHeight Dimension
	// CounterReset, CounterIncrement and CounterSet are the counter
	// properties of the page context (CSS Page 3, 6.1), filled by
	// [Resolver.PageIn] when a page-margin box exists.
	CounterReset, CounterIncrement, CounterSet []CounterOp
}
