package slides

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/formula"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// Document is a presentation as its reader found it. A reader fills every
// field a file gives a value for, resolving masters, layouts and
// placeholders into each shape, and leaves the rest zero; the builder
// reads the model and never changes it.
type Document struct {
	// Meta is the document information written to the PDF.
	Meta typeset.Metadata
	// Fallback is the font fallback rule of the program the presentation
	// is printed as: the zero value, fontconfig's, for PowerPoint;
	// LibreOffice's for Impress.
	Fallback text.Fallback
	// Effects says whose rules draw the shapes' shadows, glows and soft
	// edges: the zero value, PowerPoint's; Impress's.
	Effects EffectRules
	// ImpressBullets sets a character bullet as Impress prints it,
	// centred on its line's text and a symbol font's code written as its
	// private-use code; false sets it as PowerPoint does, on its line's
	// baseline at the advance Office's font gives it, and writes the
	// Unicode character PowerPoint writes for it where Office's table
	// names one.
	ImpressBullets bool
	// Width and Height are the slide size in points (ECMA-376 Part 1,
	// 19.2.1.36 sldSz; ODF fo:page-width and fo:page-height of the master
	// pages' page layout), both positive.
	Width, Height float64
	// NotesWidth and NotesHeight are the notes page size in points
	// (19.2.1.22 notesSz; the notes master's page layout), both positive
	// when the file has one, else 0 for the builder's default.
	NotesWidth, NotesHeight float64
	// NotesSlideBox and NotesTextBox are the boxes of the notes master
	// (19.3.1.27 notesMaster, the sldImg and body placeholders; ODF
	// presentation:notes with its page-thumbnail and notes frames) the
	// slide picture and the notes text take on a notes page, in notes page
	// points; both zero for the builder's default layout.
	NotesSlideBox, NotesTextBox typeset.Rect
	// NotesShapes are the notes master's other shapes, drawn on every
	// notes page: the slide number, date and footer placeholders when they
	// show, and its decorations.
	NotesShapes []*Shape
	// NotesMasterAlways lays the notes page of a slide without notes out
	// on the notes master's boxes and shapes too, as Impress prints an
	// OpenDocument presentation; off, such a page takes Impress's default
	// notes layout, as it prints a PresentationML one.
	NotesMasterAlways bool
	// NotesFrame is the notes master's notes box as a shape, which a
	// notes page laid out on the master draws for a slide without notes,
	// nil for none.
	NotesFrame []*Shape
	// HandoutWidth and HandoutHeight are the handout page size in points,
	// both positive when the file gives one, else 0 for the notes page
	// size: the notes size of a PresentationML presentation, which its
	// handout master's placeholders span (ECMA-376 Part 1, 19.2.1.22
	// notesSz and 19.3.1.24 handoutMaster); the page layout of an
	// OpenDocument handout master (ODF 1.3 Part 3, 10.2.1
	// style:handout-master).
	HandoutWidth, HandoutHeight float64
	// HandoutMargins are the handout page's margins in points, indexed by
	// css.Top, css.Right, css.Bottom and css.Left (the fo:margin-*
	// properties of the handout master's page layout; zero for a
	// PresentationML presentation, whose handout master names none).
	HandoutMargins [4]float64
	// HandoutBackground paints every handout page first: the handout
	// master's background.
	HandoutBackground Fill
	// HandoutShapes are the handout master's shapes drawn on every handout
	// page over the slides: its header, footer, date and page number
	// placeholders as they show, and its decorations. A page number field
	// among them shows the handout page's number.
	HandoutShapes []*Shape
	// FirstNumber is the number of the first slide, the slides after it
	// numbered on from it, hidden ones counted, on their slide number
	// fields and notes pages (ECMA-376 Part 1, 19.2.1.26 presentation
	// firstSlideNum); 0 numbers from 1.
	FirstNumber int
	// KeepHangulWords keeps a word of Hangul syllables on one line, as
	// Impress wraps Korean at its spaces alone ([css.Office.KeepHangul]).
	KeepHangulWords bool
	// Slides lists the slides in show order. A hidden slide is listed and
	// not printed unless the options ask for it.
	Slides []*Slide
}

// EffectRules names the program whose rules draw the shadows, glows and
// soft edges of a presentation's shapes.
type EffectRules uint8

const (
	// EffectsPowerPoint draws them as PowerPoint prints a PresentationML
	// presentation: each effect once, blurred by a Gaussian, at the
	// resolution the effect engine's rule gives the blur.
	EffectsPowerPoint EffectRules = iota
	// EffectsImpress draws them as Impress prints a presentation: the glow
	// and the soft edge of a rectangle twice, blurred by a tent, at the
	// resolution the effect engine's rule gives the tent's deviation.
	EffectsImpress
)

// Slide is one slide (ECMA-376 Part 1, 19.3.1.38 sld; ODF 1.3 Part 3, 10.2.4
// draw:page).
type Slide struct {
	// Name is what the slide's outline entry shows, as Impress writes the
	// bookmarks of the format: the title placeholder's text of a
	// PresentationML slide, the draw:name of an OpenDocument page; "Slide
	// 3" when the file gives none.
	Name string
	// Bookmark, when not "", is the slide's outline entry as the format's
	// own printer names it, written as is: "Slide 3: Results" for a
	// PresentationML slide, as PowerPoint writes it. "" takes Name, made
	// unique as Impress keeps its page names unique.
	Bookmark string
	// Section is the name of the section the slide belongs to, "" for
	// none (PowerPoint 2010's p14:sectionLst); SectionStart marks the
	// section's first slide in show order. The outline lists a section as
	// an entry of its name leading to its first printed slide, its slides'
	// entries under it.
	Section      string
	SectionStart bool
	// Title is the text of the slide's title placeholder, "" for none: the
	// slide's heading for the structure tree and the fields.
	Title string
	// Hidden marks a slide the show skips (19.3.1.38 show false; ODF
	// presentation:visibility hidden).
	Hidden bool
	// Background paints the whole slide first: the slide's own, or the
	// layout's or the master's the reader resolved.
	Background Fill
	// Shapes are the shapes drawn on the slide in stacking order, the
	// master's and the layout's shapes that show through first, as the
	// reader merged them.
	Shapes []*Shape
	// Notes is the text of the slide's notes, by paragraph, for a notes
	// page; nil for none.
	Notes []Paragraph
	// HasNotes says the file holds a notes page for the slide, even one
	// whose text is empty (19.3.1.26 notes; ODF presentation:notes): a
	// notes-pages printout prints that page with its boxes where a slide
	// without one prints the slide alone.
	HasNotes bool
	// NotesFill and NotesLine paint and stroke the box of the notes text
	// on the slide's notes page, as the file styles the notes frame (ODF
	// 1.3 Part 3, 16.19 presentation:notes, its frame of class notes);
	// zero for none.
	NotesFill Fill
	NotesLine Line
	// Comments are the comments of the slide that its page writes as
	// annotations, in the order the file lists them; nil when the
	// conversion writes none.
	Comments []Comment
	// Fields are the form controls of the slide, over its shapes: those
	// with a Face are written as interactive form fields, the others print
	// their Page alone.
	Fields []FormField
}

// FormField is a form control of a slide, made a form field when it has a
// Face.
type FormField struct {
	// Box is the control's frame in slide points.
	Box typeset.Rect
	// Field is the field's kind, name, value and flags; its Rect,
	// appearances and Parent are set when the page is built.
	Field typeset.Field
	// Face returns what the widget draws in box, on and, for a check box
	// or a radio button, off, and the widget's rectangle; nil for a
	// control that becomes no field and only prints: a push button, and
	// any control when the conversion writes no form fields.
	Face func(ctx context.Context, box typeset.Rect) (r typeset.Rect, on, off []typeset.Fragment)
	// Page draws what the control prints on the page under its widget, in
	// box; nil for nothing.
	Page func(ctx context.Context, box typeset.Rect) []typeset.Fragment
}

// Comment is a comment on a slide (ECMA-376 Part 1, 19.4 comments;
// MS-PPTX CT_Comment of the modern comments; ODF 1.3 Part 3, 14.1 office:annotation
// on a draw:page).
type Comment struct {
	// At is the box of the comment's marker in slide points: its top-left
	// corner is where the file places the comment.
	At typeset.Rect
	// Comment is what the annotation writes: author, date, text, thread.
	Comment *typeset.Comment
}

// Shape is one shape of a slide. Kind says which fields apply; Box,
// Rotation, FlipH, FlipV, Name and Href apply to every kind.
type Shape struct {
	Kind Kind
	// Box is the shape's bounding box in slide points, before Rotation and
	// the flips, which turn the shape about the box's centre (ECMA-376
	// Part 1, 20.1.7.6 xfrm; ODF svg:x, svg:y, svg:width, svg:height and
	// draw:transform, resolved by the reader to a box and an angle).
	Box typeset.Rect
	// Rotation turns the shape clockwise by this many degrees about the
	// box's centre; FlipH and FlipV mirror it about the centre first.
	Rotation     float64
	FlipH, FlipV bool
	// SkewX shears the shape about the box's centre by this many degrees,
	// the top edge moving right for a positive angle, before Rotation
	// (ODF 1.3 Part 3, 19.228 draw:transform skewX); 0 for none.
	SkewX float64
	// Scene is the shape's 3-D scene, nil for none (ECMA-376 Part 1,
	// 20.1.4.1.26 scene3d, 20.1.5.12 sp3d): its parallel camera maps the
	// shape, Rotation and the flips included, its rig lights the front,
	// and its depth extrudes a geometry shape's outline into walls of the
	// scene's Side colour. The reader sets it only for a parallel camera.
	Scene *shape.Scene
	// Shadow is the shape's shadow, nil for none; Glow its glow, nil for
	// none; SoftEdge the radius in points over which its edge fades to
	// transparent, 0 for a hard edge (ECMA-376 Part 1, 20.1.8.45 outerShdw,
	// 20.1.8.32 glow, 20.1.8.53 softEdge; ODF 1.3 Part 3, 20.158
	// draw:shadow and LibreOffice's loext:shadow-blur, loext:glow-radius,
	// loext:softedge-radius).
	Shadow   *Shadow
	Glow     *Glow
	SoftEdge float64
	// ShadowUnder is a second hard shadow painted under a hard Shadow, nil
	// for none: the far copy of a preset shadow (ECMA-376 Part 1, 20.1.8.49
	// prstShdw).
	ShadowUnder *Shadow
	// InnerShadow is the shadow cast inside the shape's fill, over it and
	// under its line, nil for none (ECMA-376 Part 1, 20.1.8.40 innerShdw):
	// its offsets say where the shadow falls, toward the edges it darkens;
	// its scale is not read. Impress's rules draw none.
	InnerShadow *Shadow
	// Reflection is the shape's reflection, painted under it, nil for none
	// (ECMA-376 Part 1, 20.1.8.50 reflection). Impress's rules draw none.
	Reflection *Reflection
	// Blur blurs what the shape paints, nil for none (ECMA-376 Part 1,
	// 20.1.8.15 blur); FillOverlay blends a colour over it, nil for none
	// (20.1.8.29 fillOverlay). The shape is then drawn as a bitmap, its
	// text kept as text above. Impress's rules draw neither.
	Blur        *Blur
	FillOverlay *FillOverlay
	// Geometry is the outline of a KindGeometry shape, nil for a
	// rectangle.
	Geometry *shape.Geometry
	// Fill paints the inside of a KindGeometry shape; Line strokes its
	// outline. A connector is a KindGeometry shape of a line preset with
	// Line set.
	Fill Fill
	Line Line
	// Text is the text body of a KindGeometry shape, nil for none.
	Text *TextBody
	// Picture is the picture of a KindPicture shape.
	Picture *layout.Picture
	// Chart is the chart of a KindChart shape.
	Chart *chart.Chart
	// Table is the table of a KindTable shape.
	Table *Table
	// Sphere is the lit sphere of a KindSphere shape.
	Sphere *Sphere
	// Kids are the shapes of a KindGroup, in stacking order, with boxes in the
	// group's child coordinate space, which Child maps onto Box
	// (20.1.7.6 chOff and chExt); a zero Child is Box itself.
	Kids  []*Shape
	Child typeset.Rect
	// Href is the hyperlink the shape carries, "" for none.
	Href string
	// Jump is the 1-based show position of the slide the shape links to
	// (ECMA-376 Part 1, 19.3.1.19 hlinkClick with the ppaction://hlinkshowjump
	// and hlinksldjump actions; ODF presentation:event-listener), 0 for
	// none: the builder writes a link to that slide's page.
	Jump int
	// Name is the shape's name, for warnings.
	Name string
	// Alt describes the shape for a reader who cannot see it, as the source
	// states it (ECMA-376 Part 1, 19.3.1.12 cNvPr descr, else title; ODF
	// 1.3 Part 3, 10.3.17 svg:desc, else 10.3.16 svg:title), "" when it
	// states nothing. A picture or a chart with an Alt is a Figure that
	// carries it; one without stays a Figure without a description, which
	// only the source's author can give. A geometry with an Alt and no
	// text is a Figure that carries it; one with text is read by its text.
	Alt string
	// Formula marks a KindPicture shape that draws a formula: its
	// structure element is a Formula over every fragment it draws, with
	// Alt as its alternate description (ISO 32000-1, 14.8.4.5).
	Formula bool
	// Figure marks a KindGeometry shape that is a picture of the source,
	// drawn as a geometry for the outline, the line or the tiling of its
	// picture fill: its structure element is a Figure over its fill and
	// its line, with Alt as its alternate description (ISO 32000-1,
	// 14.8.4.5; ISO 14289-1, 7.3), as a KindPicture shape's is.
	Figure bool
	// Decorative marks a shape the source says carries no meaning (the
	// decorative flag of Office 2019, adec:decorative): it is drawn as an
	// artifact, outside the structure tree.
	Decorative bool
}

// Shadow is a shape's drop shadow: a copy of the shape's silhouette,
// pictures and text included, painted under it in Color at Opacity,
// moved by OffsetX and OffsetY, scaled about the shape's centre by ScaleX
// and ScaleY, and blurred over Blur (ECMA-376 Part 1, 20.1.8.45 outerShdw;
// ODF 1.3 Part 3, 20.158 to 20.161 draw:shadow, draw:shadow-offset-x,
// draw:shadow-offset-y, draw:shadow-color, draw:shadow-opacity and
// LibreOffice's loext:shadow-blur). The reader resolves dist and dir
// into the offsets, in slide points.
type Shadow struct {
	// Color is the shadow's colour; Opacity its opacity as a fraction of
	// 1, 1 for opaque.
	Color   css.Color
	Opacity float64
	// OffsetX and OffsetY move the shadow in slide points, positive to
	// the right and down.
	OffsetX, OffsetY float64
	// ScaleX and ScaleY scale the silhouette, 1 or 0 for none.
	ScaleX, ScaleY float64
	// SkewX and SkewY then shear it, in degrees within (-90, 90): x moves
	// by y times the tangent of SkewX, y by x times the tangent of SkewY,
	// about the shape's centre; 0 for none.
	SkewX, SkewY float64
	// Blur is the blur radius in points, 0 for a hard shadow.
	Blur float64
	// RotateWithShape turns the offsets with the shape's rotation
	// (ECMA-376 Part 1, 20.1.8.45 outerShdw rotWithShape).
	RotateWithShape bool
	// ShapeOnly leaves the shape's text out of a hard shadow, which then
	// copies the fill, the line and the pictures alone: the copies of
	// most preset shadows (20.1.8.49 prstShdw).
	ShapeOnly bool
	// KeepAlpha gives a hard shadow's copy of each fill, line and text
	// that part's own alpha under Opacity, where a copy is otherwise
	// opaque under it: the copies of a preset shadow.
	KeepAlpha bool
}

// Reflection is a mirrored copy of what a shape paints, its fill, line and
// text, under the shape, faded along a direction (ECMA-376 Part 1,
// 20.1.8.50 reflection). The reader resolves its scale, alignment,
// distance and direction into a scale about the shape's centre and
// offsets, as for a [Shadow].
type Reflection struct {
	// ScaleX and ScaleY scale the copy about the shape's centre, -1 on Y
	// for the usual mirror below; OffsetX and OffsetY then move it, in
	// slide points.
	ScaleX, ScaleY   float64
	OffsetX, OffsetY float64
	// Blur is the blur radius in points, 0 for none.
	Blur float64
	// StartOpacity at StartPos and EndOpacity at EndPos, fractions of 1,
	// fade the copy linearly along FadeDir, degrees clockwise from the x
	// axis, the positions fractions of the copy's extent that way.
	StartOpacity, EndOpacity float64
	StartPos, EndPos         float64
	FadeDir                  float64
}

// Blur is a blur of what a shape paints over Radius points (ECMA-376
// Part 1, 20.1.8.15 blur); Grow lets the blur reach past the shape's
// bounds, which otherwise cut it.
type Blur struct {
	Radius float64
	Grow   bool
}

// FillOverlay is a colour blended over what a shape paints, where it
// paints (ECMA-376 Part 1, 20.1.8.29 fillOverlay): Color at Opacity by
// Mode.
type FillOverlay struct {
	Color   css.Color
	Opacity float64
	Mode    css.OfficeBlend
}

// Glow is a shape's glow: a blurred halo of Radius points around the
// shape's silhouette in Color at Opacity (ECMA-376 Part 1, 20.1.8.32 glow;
// LibreOffice's loext:glow-radius, loext:glow-color and
// loext:glow-transparency).
type Glow struct {
	Color   css.Color
	Opacity float64
	Radius  float64
}

// Kind is the kind of a shape.
type Kind uint8

// The shape kinds.
const (
	// KindGeometry is a shape drawn from its geometry with its fill and
	// line, with a text body when it has one: an autoshape, a text box, a
	// placeholder, a line or a connector.
	KindGeometry Kind = iota
	// KindPicture is a raster or vector picture, cropped by the reader.
	KindPicture
	// KindChart is a chart the chart package draws.
	KindChart
	// KindTable is a table of text cells.
	KindTable
	// KindGroup is a group of shapes.
	KindGroup
	// KindSphere is a sphere of a 3-D scene, lit by the scene's lights.
	KindSphere
)

// Sphere is a sphere of an Impress 3-D scene (ODF 1.3 Part 3, 10.5.5
// dr3d:sphere, in a 10.5.1 dr3d:scene), seen square on: its outline is
// the ellipse inscribed in its shape's box, and each point of its face is
// lit by the scene's lights as its normal faces them.
type Sphere struct {
	// Color is the sphere's material colour, its fill.
	Color css.Color
	// Ambient lights every point alike (10.5.1 dr3d:ambient-color).
	Ambient css.Color
	// Lights are the scene's enabled lights (10.5.2 dr3d:light).
	Lights []SceneLight
	// Specular and Shininess are the colour and Phong exponent of the
	// highlights of the lights that make them (dr3d:specular-color,
	// dr3d:specular-intensity).
	Specular  css.Color
	Shininess float64
}

// SceneLight is one light of a 3-D scene: the direction toward it in
// the viewer's space (x right, y up, z toward the viewer), a unit
// vector, its colour, and whether it makes a highlight.
type SceneLight struct {
	Dir      [3]float64
	Color    css.Color
	Specular bool
}

// Fill is how an area is painted (ECMA-376 Part 1, 20.1.8 the fill
// properties; ODF 1.3 Part 3, 20.182 draw:fill).
type Fill struct {
	// Kind says which fields apply; FillNone paints nothing.
	Kind FillKind
	// Color is the colour of a FillSolid, and the foreground of a
	// FillPattern.
	Color css.Color
	// Gradient is the gradient of a FillGradient.
	Gradient *Gradient
	// Picture is the picture of a FillPicture, stretched over the area
	// unless Tile is set.
	Picture *layout.Picture
	// Tile repeats a FillPicture at its natural size instead of
	// stretching it, from the area's top-left corner unless TileRule
	// says otherwise.
	Tile bool
	// TileRule scales and places the tiles of a Tile fill
	// (ECMA-376 Part 1, 20.1.8.58 tile); nil for natural-size tiles from
	// the top-left corner.
	TileRule *TileRule
	// Background is the background colour of a FillPattern.
	Background css.Color
	// Pattern names a FillPattern's preset (20.1.10.51 ST_PresetPatternVal:
	// "pct50", "dkUpDiag", ...; ODF draw:hatch styles mapped onto one).
	Pattern string
	// PatternTile draws a FillPattern as Office draws its preset, the 8 by
	// 8 tile at 96 pixels to the inch in the foreground colour over the
	// background, as PowerPoint prints a PresentationML pattern; false
	// draws the hatch Impress maps the preset to.
	PatternTile bool
}

// TileRule is how a picture fill's tiles are laid (ECMA-376 Part 1,
// 20.1.8.58 tile).
type TileRule struct {
	// ScaleX and ScaleY scale the picture's natural size, positive.
	ScaleX, ScaleY float64
	// AlignX and AlignY place the first tile in the area, fractions from
	// its left and top edges: 0 aligns the tile's left or top edge with
	// the area's, 1 its right or bottom edge, 0.5 its middle (algn).
	AlignX, AlignY float64
	// OffsetX and OffsetY move the tiles from there, in points (tx, ty).
	OffsetX, OffsetY float64
}

// FillKind is the kind of a fill.
type FillKind uint8

// The fill kinds.
const (
	FillNone FillKind = iota
	FillSolid
	FillGradient
	FillPicture
	FillPattern
)

// Gradient is a gradient fill (ECMA-376 Part 1, 20.1.8.33 gradFill; ODF
// 1.3 Part 3, 16.40.1 draw:gradient).
type Gradient struct {
	// Stops are the colour stops by rising Position, at least two, as the
	// document gives them.
	Stops []Stop
	// Blend, when not nil, holds the stops that paint the gradient: Stops
	// blended as the document's application blends them, by rising
	// Position. A table's background and a fill's first colour read
	// Stops.
	Blend []Stop
	// Angle is the direction of a linear gradient in degrees, clockwise,
	// 0 pointing right (20.1.8.41 lin ang); Radial makes it a radial
	// gradient instead, Angle ignored.
	Angle  float64
	Radial bool
	// CenterX and CenterY are the centre of a radial gradient as fractions
	// of the box's width and height (20.1.8.46 path with fillToRect; ODF
	// draw:cx and draw:cy), 0.5 each for the middle: the reader resolves
	// them. Border is the share of the gradient's run, in [0, 1), painted
	// in the first stop's colour before the stops begin (ODF draw:border);
	// 0 for none.
	CenterX, CenterY float64
	Border           float64
	// Rect draws a radial gradient along rectangles instead: from the
	// box's centre, stop 0, to its edges, stop 1, the contours the box
	// scaled about its centre (20.1.10.67 ST_PathShadeType rect and
	// shape). Circle draws it as a circle centred on the tile rectangle,
	// through its corners, CenterX and CenterY ignored (20.1.10.67
	// circle, as PowerPoint prints it). Neither keeps the ellipse through
	// the box's corners that Impress draws.
	Rect, Circle bool
	// Tile is the tile rectangle a Circle gradient is fitted to: its
	// insets from the box's left, top, right and bottom edges as
	// fractions of the box's width and height, a negative one past the
	// box (20.1.8.59 tileRect). The zero value is the box.
	Tile [4]float64
}

// Stop is one colour stop of a gradient.
type Stop struct {
	// Position is the stop's place in [0, 1].
	Position float64
	Color    css.Color
}

// Line is how an outline is stroked (ECMA-376 Part 1, 20.1.2.2.24 ln; ODF
// 1.3 Part 3, 20.187 draw:stroke and the svg:stroke-* properties). A zero
// Width strokes nothing.
type Line struct {
	// Width is the stroke width in points.
	Width float64
	// Hairline draws the thinnest line the output allows, whatever Width
	// says (ODF svg:stroke-width 0; a DrawingML line of width 0): a PDF
	// zero-width line.
	Hairline bool
	// Color is the stroke colour. Paint, when not nil, paints the stroke
	// instead: a gradient or a pattern line (ECMA-376 Part 1, 20.1.2.2.24
	// ln with a gradFill or a pattFill), the stroke's outline filled with
	// it over the outline's bounds, Color its first colour.
	Paint *Fill
	Color css.Color
	// Dash is the dash pattern in points, dash then gap, repeated; nil for
	// a solid line. The reader resolves a dash to the lengths its judging
	// engine strokes at Width under Cap: Impress for ODP, PowerPoint for
	// PPTX (a preset of 20.1.10.48 ST_PresetLineDashVal, with the change a
	// round cap makes).
	Dash []float64
	// Cap is the line cap; Join the join.
	Cap  Cap
	Join Join
	// Head and Tail are the arrowheads at the line's start and end.
	Head, Tail Arrow
	// Compound draws a solid line as parallel bands (ECMA-376 Part 1,
	// 20.1.10.15 ST_CompoundLine), single by default.
	Compound shape.Compound
}

// Cap is a line cap (ECMA-376 Part 1, 20.1.10.31 ST_LineCap).
type Cap uint8

// The line caps.
const (
	CapFlat Cap = iota
	CapRound
	CapSquare
)

// Join is a line join (ECMA-376 Part 1, 20.1.8.52 to 20.1.8.54).
type Join uint8

// The line joins.
const (
	JoinRound Join = iota
	JoinBevel
	JoinMiter
)

// Arrow is an arrowhead (ECMA-376 Part 1, 20.1.8.37 headEnd and 20.1.8.57
// tailEnd; ODF draw:marker-start and draw:marker-end mapped onto the
// DrawingML kinds).
type Arrow struct {
	// Kind is the arrowhead kind (20.1.10.33 ST_LineEndType), ArrowNone
	// for none.
	Kind ArrowKind
	// Width and Length are the arrowhead's size relative to the line
	// width: 1 for the medium size, 0.5 small, 2 large (20.1.10.32 and
	// 20.1.10.34).
	Width, Length float64
}

// ArrowKind is an arrowhead kind.
type ArrowKind uint8

// The arrowhead kinds.
const (
	ArrowNone ArrowKind = iota
	ArrowTriangle
	ArrowStealth
	ArrowDiamond
	ArrowOval
	ArrowOpen
)

// TextBody is the text of a shape and how it sits in the shape (ECMA-376
// Part 1, 21.1.2.1.1 bodyPr; ODF 1.3 Part 3, 20.300 fo:padding, 20.386
// draw:textarea-vertical-align and the related properties).
type TextBody struct {
	// Paragraphs are the paragraphs, in order; an empty paragraph keeps
	// its line.
	Paragraphs []Paragraph
	// Heading marks the text of a slide's title placeholder, whose
	// paragraphs are the slide's heading.
	Heading bool
	// Insets are the distances from the text rectangle to the text,
	// indexed by [css.Side].
	Insets [4]float64
	// Anchor places the text vertically in the text rectangle;
	// HorizontalAnchor places the block of lines horizontally in it, each
	// line keeping its own alignment (21.1.2.1.1 bodyPr anchorCtr; ODF
	// 1.3 Part 3, 20.385 draw:textarea-horizontal-align).
	Anchor           Anchor
	HorizontalAnchor HorizontalAnchor
	// Wrap wraps the lines at the text rectangle's width; false lets them
	// run on, the box growing as Autofit says.
	Wrap bool
	// Rotation turns the text clockwise by this many degrees about the
	// centre of its text rectangle, inside the shape (21.1.2.1.1 bodyPr
	// rot); 0 for none.
	Rotation float64
	// Upright keeps the text of a turned shape level (21.1.2.1.1 bodyPr
	// upright): see [uprightRect].
	Upright bool
	// Scene is the text's own 3-D scene, nil for none (21.1.2.1.1 bodyPr
	// scene3d, sp3d): its parallel camera maps the text alone, the shape
	// staying as it is, its top bevel raises the edges of the glyphs, and
	// its depth extrudes the glyphs into walls of the scene's Side colour.
	// The reader sets it only for a parallel camera.
	Scene *shape.Scene
	// ShrinkGroup, when not 0, ties the body to every other body of the
	// slide with the same value: an AutofitShrink body of the group takes
	// the smallest scale any of them needs, as Impress fits the text of a
	// SmartArt diagram with one scale (ECMA-376 Part 1, 21.4.2.14 lnSpcPct
	// and the diagram's shared autofit); 0 fits the body alone.
	ShrinkGroup int
	// Autofit says what happens when the text does not fit the box.
	Autofit Autofit
	// Clip cuts the text at the text rectangle instead of letting it
	// overflow (ODF loext:overflow-behavior clip); false lets it run past.
	Clip bool
	// FontScale and SpacingReduction are what a file saved for
	// AutofitShrink (21.1.2.1.2 normAutofit fontScale and lnSpcReduction),
	// as fractions of 1: 0.8 and 0.2; 0 when the file saved none, and the
	// builder computes the fit itself.
	FontScale, SpacingReduction float64
	// SavedFit lays an AutofitShrink body out at the FontScale and
	// SpacingReduction the file saved, 0 reading as none, as PowerPoint
	// prints a PresentationML body; false computes the fit again, as
	// Impress does whatever the file saved.
	SavedFit bool
	// Columns is the number of text columns, 1 or 0 for one; ColumnGap
	// the space between them in points.
	Columns   int
	ColumnGap float64
	// Vertical lays the text out vertically (21.1.2.1.1 vert: "vert",
	// "vert270", "eaVert"; ODF style:writing-mode tb-rl), as
	// css.WritingMode names the modes.
	Vertical css.WritingMode
	// Stacked sets every character of a vertical body upright, one above
	// the other in cells of the face's height ([stackedGap]), its lines
	// columns from the right in [css.VerticalRL] and from the left in
	// [css.VerticalLR] (21.1.10.83 wordArtVertRtl and wordArtVert).
	Stacked bool
	// RightToLeft is the body's base direction.
	RightToLeft bool
	// ColumnsRightToLeft orders the body's columns from the right and
	// leaves each paragraph its own direction (ECMA-376 Part 1, 21.1.2.1.1
	// bodyPr rtlCol: "whether columns are used in a right-to-left or
	// left-to-right order").
	ColumnsRightToLeft bool
	// FontLineSpacing makes a line as tall as its faces' ascent plus
	// descent, as Impress lays an OpenDocument text out unless the
	// paragraph's style:font-independent-line-spacing is true (ODF 1.3
	// Part 3, 20.330); false, the default, makes every line 1.2 times its
	// largest size tall with the baseline the size below the line's top,
	// whatever the face, as Impress lays a PresentationML text out.
	FontLineSpacing bool
	// MaxParagraphSpacing makes the space between two paragraphs the
	// larger of the first's SpaceAfter and the second's SpaceBefore, as
	// Impress stacks OpenDocument paragraphs; false, the default, adds the
	// two, as it stacks PresentationML paragraphs. It also sets the lines a
	// wrapped hyperlink continues on its ascent apart, as Impress sets the
	// lines of a field.
	MaxParagraphSpacing bool
	// FieldBreakLine, with MaxParagraphSpacing, adds an empty line after a
	// line break that follows a hyperlink that wrapped, as Impress lays out
	// a document whose settings do not set IgnoreBreakAfterMultilineField.
	FieldBreakLine bool
	// Warp, when not nil, warps the laid-out text to a shape fitted to the
	// shape's box (ECMA-376 Part 1, 20.1.9.19 prstTxWarp; ODF 1.3 Part 3, 19.224
	// draw:text-path), as officefx.WarpText draws it.
	Warp *shape.TextWarp
	// WarpFit scales the lines that follow a path of Warp to span it
	// (21.1.2.1.1 bodyPr fromWordArt).
	WarpFit bool
	// WarpFill, when not nil, paints the glyphs Warp bends to an envelope
	// with a fill fitted to the shape's box, a gradient, picture or
	// pattern seen through them, and WarpLine, when not nil, strokes
	// their outlines: Impress draws a Fontwork text as the shape's
	// geometry, with the shape's area and line (ODF 1.3 Part 3, 19.224).
	WarpFill *Fill
	WarpLine *Line
	// ShapeGlyphs marks glyphs that are the shape: their outlines are
	// what the shape's shadow and glow are cast from, as Impress casts
	// them from a Fontwork text drawn as its shape's geometry.
	ShapeGlyphs bool
}

// Anchor is the vertical placement of a text body (ECMA-376 Part 1,
// 20.1.10.60 ST_TextAnchoringType).
type Anchor uint8

// The anchors.
const (
	AnchorTop Anchor = iota
	AnchorMiddle
	AnchorBottom
)

// HorizontalAnchor is the horizontal placement of the block of lines of a
// text body in its text rectangle (ODF 1.3 Part 3, 20.385
// draw:textarea-horizontal-align; ECMA-376 Part 1, 21.1.2.1.1 anchorCtr,
// which is HorizontalCenter).
type HorizontalAnchor uint8

// The horizontal anchors.
const (
	// HorizontalStart puts the block at the start edge: the block is as
	// wide as the text rectangle, and each line's Align places it.
	HorizontalStart HorizontalAnchor = iota
	// HorizontalCenter centres a block as wide as its widest line.
	HorizontalCenter
	// HorizontalEnd puts a block as wide as its widest line at the end
	// edge.
	HorizontalEnd
)

// Autofit is what a text body does with text that does not fit (ECMA-376
// Part 1, 21.1.2.1.2 normAutofit, 21.1.2.1.3 noAutofit, 21.1.2.1.4
// spAutoFit; ODF draw:fit-to-size and draw:auto-grow-height).
type Autofit uint8

// The autofit kinds.
const (
	// AutofitNone lets the text overflow the box.
	AutofitNone Autofit = iota
	// AutofitShrink shrinks the text until it fits, as Impress scales the
	// font size and the spacing down.
	AutofitShrink
	// AutofitGrow grows the box's height to the text.
	AutofitGrow
	// AutofitStretch scales the text to fill the box in both directions,
	// the font size to the height and the glyphs' width to the width, as
	// Impress draws an OpenDocument frame with draw:fit-to-size true
	// (ODF 1.3 Part 3, 20.130).
	AutofitStretch
)

// Paragraph is one paragraph of a text body (ECMA-376 Part 1, 21.1.2.2.6 p
// with 21.1.2.2.7 pPr; ODF text:p with its paragraph style).
type Paragraph struct {
	// Runs are the paragraph's runs, in order; an empty slice is an empty
	// paragraph, whose line takes Style's size.
	Runs []Run
	// Style is the run style an empty paragraph's line and the bullet
	// default to (21.1.2.2.3 endParaRPr).
	Style RunStyle
	// Align is the horizontal alignment; Justify the method a justified
	// line spreads its free space by, css.JustifyAuto by default.
	Align   css.TextAlign
	Justify css.TextJustify
	// FontAlign is how the runs of a line align across it (ECMA-376 Part
	// 1, 21.1.2.2.7 pPr fontAlgn), FontAlignAuto by default.
	FontAlign FontAlign
	// Level is the list level, 0 for the first.
	Level int
	// MarginLeft is the indent of the paragraph from the text rectangle's
	// left edge in points; Indent is the first line's offset from it,
	// negative for a hanging indent where the bullet sits (21.1.2.2.7
	// marL and indent).
	MarginLeft, Indent float64
	// LabelWidth, when positive, is the width of the box the bullet sits
	// in, which ends where the first line starts, at Indent (ODF 1.3 Part
	// 3, 19.880 text:min-label-width); 0 hangs the bullet at Indent, the
	// first line starting at MarginLeft.
	LabelWidth float64
	// MarginRight is the indent from the right edge in points.
	MarginRight float64
	// Bullet is the paragraph's bullet or number, nil for none.
	Bullet *Bullet
	// LineSpacing is the line spacing as a fraction of the single spacing
	// (1 for single) when LineSpacingPoints is 0, else LineSpacingPoints
	// is the exact spacing in points (21.1.2.2.5 lnSpc with spcPct or
	// spcPts).
	LineSpacing       float64
	LineSpacingPoints float64
	// LineSpacingAtLeast is a floor in points under every line's height,
	// 0 for none (ODF 1.3 Part 3, 20.327 style:line-height-at-least): a
	// line shorter than it grows to it, a taller one keeps its height.
	LineSpacingAtLeast float64
	// SpaceBefore and SpaceAfter are the spacing around the paragraph in
	// points; SpaceBeforePct and SpaceAfterPct their percentage forms when
	// a file gives those instead, as fractions of 1 of a single line of the
	// paragraph's largest size.
	SpaceBefore, SpaceAfter       float64
	SpaceBeforePct, SpaceAfterPct float64
	// RightToLeft is the paragraph's base direction.
	RightToLeft bool
	// TabStops are the paragraph's tab stop positions in points from the
	// text rectangle's left edge; DefaultTab is the interval of the tab
	// stops past the last of them, in points (21.1.2.2.7 defTabSz; ODF
	// style:tab-stop-distance), 0 for the builder's default.
	TabStops   []float64
	DefaultTab float64
}

// FontAlign is the font alignment of a paragraph's lines (ECMA-376 Part
// 1, 21.1.2.2.7 pPr fontAlgn: auto, base, t, ctr, b).
type FontAlign uint8

// The font alignments.
const (
	// FontAlignAuto aligns the runs on their baselines, as FontAlignBase.
	FontAlignAuto FontAlign = iota
	FontAlignBase
	FontAlignTop
	FontAlignCenter
	FontAlignBottom
)

// Bullet is a paragraph's bullet or number (ECMA-376 Part 1, 21.1.2.4 the
// bullet properties; ODF 1.3 Part 3, 16.31 text:list-level-style-bullet
// and 16.32 text:list-level-style-number).
type Bullet struct {
	// Kind says which fields apply.
	Kind BulletKind
	// Char is the bullet character of a BulletChar, with Families the
	// typefaces it draws in (empty: the paragraph's first run's).
	Char     string
	Families []string
	// Format is the number format of a BulletNumber (21.1.10.62
	// ST_TextAutonumberScheme: "arabicPeriod", "alphaLcParenR",
	// "romanUcPeriod", ...; an ODF style:num-format with its prefix and
	// suffix mapped onto one). StartAt, when not 0, restarts the level's
	// count at that number for this paragraph, as Impress numbers a
	// paragraph whose file states a start (21.1.2.4.1 buAutoNum startAt);
	// 0 continues the count.
	Format  string
	StartAt int
	// Picture is the picture of a BulletPicture.
	Picture *layout.Picture
	// Color is the bullet colour; the zero Color takes the text's.
	Color css.Color
	// Scale is the bullet size as a fraction of the text size, 1 when 0;
	// Points the bullet size in points when a file sets that instead.
	Scale  float64
	Points float64
}

// BulletKind is a bullet kind.
type BulletKind uint8

// The bullet kinds.
const (
	BulletNone BulletKind = iota
	BulletChar
	BulletNumber
	BulletPicture
)

// Run is a span of text with one style (ECMA-376 Part 1, 21.1.2.3.8 r,
// 21.1.2.3.1 br, 21.1.2.3.6 fld; ODF text:span and the text fields).
type Run struct {
	// Text is the run's text; a Break run has none.
	Text string
	// Style is the run's style.
	Style RunStyle
	// Break ends the line (21.1.2.3.1 br; ODF text:line-break).
	Break bool
	// Field, when not FieldNone, is what the run shows, Text being the
	// text the file saved for it.
	Field Field
	// Format is the number format code (SpreadsheetML syntax, as numfmt
	// reads it) a FieldDate or FieldTime run shows the print date in, ""
	// for the format Impress gives a field of that kind by default.
	Format string
	// Locale is the locale whose names and words a FieldDate or FieldTime
	// run writes, set by a reader whose application formats a field in
	// the language of its text; "" writes those of [office.FieldLocale]
	// of the conversion's locale and the run's language.
	Locale models.Locale
	// Embedding, when not EmbedNone, sets the direction the run's text
	// reads in, whatever the direction of its paragraph.
	Embedding Embedding
	// Href is the run's hyperlink, "" for none; Jump the 1-based show
	// position of the slide the run links to, 0 for none, as [Shape.Jump]
	// reads for a shape.
	Href string
	Jump int
	// Formula, when not nil, is the formula the run draws in place of
	// its text, Text then holding the formula's text for the fit of the
	// body; Style is the style of its first run.
	Formula Formula
}

// Formula is a formula a run draws: an Office equation (ECMA-376 Part 1,
// 22.1).
type Formula interface {
	// Style returns the style of the formula's root.
	Style() formula.Style
	// Layout lays the formula out with s in st, its Style or one the
	// builder scales. It may size parts of the formula it measures, so
	// two calls do not run at once.
	Layout(ctx context.Context, s *formula.Setter, st formula.Style) (*formula.Box, error)
	// AltText returns the formula's alternate description.
	AltText() string
}

// RunStyle is the style of a run (ECMA-376 Part 1, 21.1.2.3.9 rPr; ODF
// 1.3 Part 3, 16.29.x text properties), resolved by the reader through
// the placeholder's, the layout's, the master's and the theme's styles.
type RunStyle struct {
	// Families lists the typefaces in order of preference: the Latin,
	// then the East Asian and complex script faces, theme fonts resolved.
	// EastAsian and ComplexScript are one more than the index in Families
	// of the East Asian and the complex script face, 0 when the run names
	// none.
	Families      []string
	EastAsian     uint8
	ComplexScript uint8
	// Size is the font size in points, positive.
	Size float64
	// Bold and Italic select the face.
	Bold, Italic bool
	// Underline and Strike decorate the text. UnderlineStyle is the
	// underline's line, solid by default, and UnderlineHeavy draws it
	// twice as thick; DoubleStrike draws the strike as two lines.
	Underline      bool
	UnderlineStyle css.DecorationStyle
	UnderlineHeavy bool
	// UnderlineOffice is the PowerPoint kind the underline is drawn in
	// under PowerPoint's rules ([css.Office.OfficeUnderline]), none for
	// the geometry of its style.
	UnderlineOffice css.OfficeUnderline
	// UnderlineColor fills the underline apart from the text, a zero
	// alpha for the text's colour (ECMA-376 Part 1, 21.1.2.3 uFill);
	// UnderlineWidth and UnderlineLineColor are the line drawn around it,
	// 0 and a zero alpha for none (uLn).
	UnderlineColor     css.Color
	UnderlineWidth     float64
	UnderlineLineColor css.Color
	Strike             bool
	DoubleStrike       bool
	// Color is the text colour, black when zero.
	Color css.Color
	// Highlight paints the run's text box behind its glyphs, the zero
	// colour painting nothing (ECMA-376 Part 1, 21.1.2.3.9 rPr holding
	// highlight).
	Highlight css.Color
	// Spacing is the extra space between characters in points.
	Spacing float64
	// NoKerning sets the run without the font's pair kerning; the
	// default kerns.
	NoKerning bool
	// Script raises or lowers the text, Baseline for neither; Rise is the
	// shift as a fraction of the size, positive up, when the file gives
	// one (21.1.2.3.9 baseline; ODF style:text-position), 0 for the
	// builder's shift for Script.
	Script Script
	Rise   float64
	// Caps draws the text in capitals: CapsAll or CapsSmall.
	Caps Caps
	// Lang is the run's language as a BCP 47 tag, "" for the document's.
	Lang string
	// Effects are the run's effects drawn from its glyphs, nil for none
	// (ECMA-376 Part 1, 21.1.2.3.9 rPr holding 20.1.8.26 effectLst): the
	// builder draws them by the rules of [Document.Effects], whatever
	// their Rules say, and Impress's draw none.
	Effects *css.OfficeEffects
	// Paint paints the run's glyphs otherwise than filled in Color, nil
	// for none: unfilled, a gradient, an outline (ECMA-376 Part 1,
	// 21.1.2.3.9 rPr holding 20.1.8.44 noFill, 20.1.8.33 gradFill or
	// 20.1.2.2.24 ln). The builder paints it by PowerPoint's rules alone,
	// as it draws Effects.
	Paint *css.OfficeTextPaint
}

// Script is a vertical text position.
type Script uint8

// The vertical text positions.
const (
	Baseline Script = iota
	Superscript
	Subscript
)

// Caps is a capitals transform (ECMA-376 Part 1, 20.1.10.64
// ST_TextCapsType).
type Caps uint8

// The capitals transforms.
const (
	CapsNone Caps = iota
	CapsAll
	CapsSmall
)

// Field is a text field (ECMA-376 Part 1, 21.1.2.3.6 fld type; ODF 1.3
// Part 3, 7.3 and 10.9.2 the presentation fields). FieldDate and FieldTime
// show office.Options.PrintDate when it is set, else the text the file
// saved.
type Field uint8

// The fields.
const (
	FieldNone Field = iota
	// FieldSlideNumber is the slide's number in the show.
	FieldSlideNumber
	// FieldSlideCount is the number of slides printed.
	FieldSlideCount
	// FieldDate is the date; FieldTime the time.
	FieldDate
	FieldTime
	// FieldSlideName is the slide's name; FieldTitle the document title;
	// FieldAuthor the author.
	FieldSlideName
	FieldTitle
	FieldAuthor
)

// Embedding is the direction of the embedding a run's text is laid in.
type Embedding uint8

// The embeddings.
const (
	// EmbedNone lays the run in its paragraph's bidirectional context.
	EmbedNone Embedding = iota
	// EmbedRightToLeft lays the run in a right-to-left isolate (UAX #9,
	// X5a; CSS Writing Modes 4, 2.2 unicode-bidi: isolate): right-to-left
	// runs next to each other read as one isolate, each run an isolate in
	// it that resolves its numbers and neutrals on its own, and the
	// paragraph orders the row as one neutral character, so that the
	// text beside it resolves as if the row were not there.
	EmbedRightToLeft
	// EmbedLeftToRight lays the run, with the EmbedLeftToRight runs
	// next to it, in one left-to-right isolate (UAX #9, X5a; CSS Writing
	// Modes 4, 2.2 unicode-bidi: isolate): the paragraph orders the row
	// as one neutral character, and the row's ends take the
	// left-to-right direction.
	EmbedLeftToRight
)

// Table is a table shape (ECMA-376 Part 1, 21.1.3.13 tbl; ODF 1.3 Part 3,
// 9.1.2 table:table in a draw:frame).
type Table struct {
	// ColumnWidths are the column widths in points.
	ColumnWidths []float64
	// Rows are the rows, each with its height in points and its cells, one
	// per column: a cell a span covers is listed with Covered set.
	Rows []TableRow
	// VerticalFitsRow lays the lines of a vertical cell out as long as its
	// row is tall, stacked from the side its turn starts them at, the row
	// not grown for them, as PowerPoint prints a PresentationML table
	// (ECMA-376 Part 1, 21.1.3.17 tcPr vert); false lays them out as long
	// as the cell is wide, grows the row to them, and puts a clockwise
	// cell's top-anchored text at its left edge, as Impress prints it.
	VerticalFitsRow bool
	// SharedEdgesFromBefore strokes an edge two cells share as
	// PowerPoint prints a PresentationML table: the cell after the edge,
	// right of a column edge or below a row edge, adds its border only
	// when neither cell states its own on the edge ([TableCell.Stated]),
	// so that the cell before decides it; false strokes the four borders
	// of every cell, a later cell's over an earlier one's.
	SharedEdgesFromBefore bool
	// Background, when not nil, paints the whole table under its cells'
	// fills (ECMA-376 Part 1, 20.1.4.2.25 tblBg), a translucent cell
	// fill showing it through.
	Background *Fill
	// HeaderRow makes the first row's cells header cells heading their
	// columns, and HeaderColumn the first column's cells below it header
	// cells heading their rows (ECMA-376 Part 1, 21.1.3.15 tblPr firstRow
	// and firstCol).
	HeaderRow, HeaderColumn bool
}

// TableRow is one row of a table.
type TableRow struct {
	Height float64
	Cells  []TableCell
}

// TableCell is one cell of a table (ECMA-376 Part 1, 21.1.3.16 tc; ODF
// table:table-cell).
type TableCell struct {
	// Text is the cell's text, nil for an empty cell.
	Text *TextBody
	// Fill paints the cell; Borders stroke its sides, indexed by
	// [css.Side], a zero Width for none.
	Fill    Fill
	Borders [4]Line
	// Diagonals stroke the cell's diagonals, from its top left to its
	// bottom right and from its bottom left to its top right, a zero
	// Width for none (ECMA-376 Part 1, lnTlToBr and lnBlToTr of 21.1.3.17
	// tcPr).
	Diagonals [2]Line
	// Stated marks the sides whose border the cell states itself, not
	// taken from a table style (ECMA-376 Part 1, lnL, lnR, lnT and lnB of
	// 21.1.3.17 tcPr), indexed by [css.Side]; see
	// [Table.SharedEdgesFromBefore].
	Stated [4]bool
	// ColSpan and RowSpan are the cells the cell spans, 1 for its own
	// alone; Covered marks a cell another cell's span covers.
	ColSpan, RowSpan int
	Covered          bool
}
