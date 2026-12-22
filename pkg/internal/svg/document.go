package svg

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// Errors [Parse] and [FromNode] return.
var (
	// ErrNotSVG reports a source without an svg root element.
	ErrNotSVG = errors.New("svg: no svg root element")
	// ErrTooLarge reports a source past the size cap.
	ErrTooLarge = fmt.Errorf("svg: source larger than %d bytes", maxSourceBytes)
)

// Raster is a decoded raster picture an image element draws.
type Raster struct {
	Source *typeset.ImageSource
	// Width and Height are the picture's size in CSS pixels, both
	// positive.
	Width, Height float64
}

// Context is what an SVG drawing inherits from the document that embeds
// it: the root element's inherited properties start from these values
// instead of the initial ones (SVG 1.1, 6.15).
type Context struct {
	// Color is the value of color, what currentColor paints. The zero
	// value means black.
	Color typeset.Color
	// Families is the font-family list, empty for the default sans-serif.
	Families []string
	// FontSize is the font size in CSS pixels, 16 when zero.
	FontSize float64
	// Weight is the font weight, 400 when zero.
	Weight int
	// Italic asks for an italic face.
	Italic bool
	// Lang is the BCP 47 language of the text, "" for unknown.
	Lang string
}

// Options parametrises [Parse] and [FromNode].
type Options struct {
	// Fonts shapes the text elements; nil leaves text out with a warning.
	Fonts *text.Fonts
	// Fallback is the font fallback rule the text follows, fontconfig's
	// by default. Under [text.FallbackChromium] a generic family also
	// resolves in the language of the text ([text.BrowserFamilies]), as
	// Chromium draws it.
	Fallback text.Fallback
	// Image loads the raster picture an image element names by its href,
	// as written in the document: the caller resolves it against the
	// document's URL. nil leaves every image element out with a warning.
	// It is called while parsing, at most once per distinct href.
	Image func(ctx context.Context, href string) (*Raster, error)
	// Context is the inherited state of the embedding document.
	Context Context
	// Sheets are style sheets that apply to the drawing before its own
	// style elements: the style sheets of the HTML document an inline SVG
	// sits in, parsed once for all its drawings by [ParseStyleSheet]. A
	// sheet read from a style element inside the drawing's tree is left
	// out: the drawing reads its own.
	Sheets []*StyleSheet
	// Logger receives diagnostics, nil for none.
	Logger *slog.Logger
	// Foreign lays out the content of the foreignObject element n in a
	// box of w by h points (SVG 2, 5.9): it returns the fragments that
	// paint it in points, the origin at the box's top left, whose group
	// nesting is at most room, nil for nothing. The drawing places them
	// under the element's transform and clips them to the box unless the
	// element's overflow is visible. It is called while drawing, from
	// any goroutine, with the context of the drawing. nil leaves every
	// foreignObject out with a warning, and a switch then chooses the
	// element after it.
	// Its links are regions in the same points, their URI resolved, a
	// link to a fragment written "#name"; the drawing keeps them under the
	// same transform and clip when Link is set, and drops them otherwise.
	Foreign func(ctx context.Context, n *html.Node, w, h float64, room int) ([]typeset.Fragment, []typeset.Link)
	// Link resolves the href of an a element as the document that shows
	// the drawing resolves its links, "" for none: the a element then
	// covers the bounding box of what it draws with a link to that target
	// ([Document.Links]). nil keeps no link: an a element draws as a
	// group.
	Link func(href string) string
}

// Size is the natural size of a drawing (CSS Images 3, 4.1), from the
// width, height and viewBox of its root element (SVG 2, 8.2).
type Size struct {
	// Width and Height are the natural width and height in points, valid
	// when HasWidth and HasHeight are set. A percentage or a missing
	// attribute gives none.
	Width, Height       float64
	HasWidth, HasHeight bool
	// Ratio is the natural aspect ratio, width over height, from the
	// viewBox or from both dimensions; 0 for none.
	Ratio float64
}

// Document is a parsed SVG drawing, ready to be drawn at any size. It is
// safe for concurrent use.
type Document struct {
	root *html.Node
	opts Options
	ids  map[string]*html.Node
	// rules holds the rules of the drawing's own style elements, which
	// apply after the outer rules of [Options.Sheets]; outer counts
	// those, and own holds the style elements of the drawing's tree,
	// whose sheets the outer rules leave out, nil for none. Both hold at
	// most [maxStyleRules] rules together.
	rules []rule
	outer int
	own   map[*html.Node]bool
	size  Size
	// viewBox is the root's viewBox, ok false for none.
	viewBox viewBox
	par     aspect
	// transform is the root's transform, applied in the viewport after
	// the viewBox mapping (SVG 2, 8.5); background its background colour;
	// disabled marks a root that draws nothing.
	transform  typeset.Matrix
	background typeset.Color
	disabled   bool
	images     map[string]*Raster

	mu       sync.Mutex
	decls    map[*html.Node][]declaration
	domStyle map[*html.Node]*style
	matcher  *matcherState
	cache    map[[2]float64]rendering
	warns    []typeset.Warning
	warned   map[string]bool
}

// Parse parses a standalone SVG document. The text is read with the HTML
// parser's foreign content rules (HTML Standard, 13.2.6.5), which keep SVG
// element and attribute names in their case, honour self-closing tags and
// CDATA sections, and put xlink:href in the xlink namespace. An XML
// declaration is skipped. The entities an internal DTD subset declares
// are expanded first, as a browser reads the file as XML (see
// [expandEntities]); external entities are never fetched, and other
// references are read as HTML reads them. An undeclared reference, an
// HTML-only name and a subset that is not well-formed XML, which a
// browser refuses the file for, are drawn as HTML reads them: the drawing
// serves the reader better than nothing, and none of them expands.
//
// Parse charges the conversion's memory budget on ctx what the drawing's
// tree holds for as long as the Document lives ([treeCost]), before it
// builds the tree. It returns [ErrTooLarge] past 16 MiB, the source's or
// its entities expanded, [ErrEntityNesting] for entity references that
// nest past what a browser expands or in a loop, [ErrEntityDeclarations]
// for a subset of too many declarations, [ErrNotSVG] when no svg
// element is found, the budget's error, and ctx's error.
func Parse(ctx context.Context, data []byte, opts Options) (*Document, error) {
	if len(data) > maxSourceBytes {
		return nil, ErrTooLarge
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := expandEntities(decodeXML(data))
	if err != nil {
		return nil, err
	}
	data = unprefixSVG(data)
	if err := limits.BudgetFrom(ctx).Charge(treeCost(data), "the SVG tree"); err != nil {
		return nil, err
	}
	doc, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("parsing the SVG: %w", err)
	}
	root := findSVG(doc, 0)
	if root == nil {
		return nil, ErrNotSVG
	}
	d, err := newDocument(ctx, root, opts, true)
	if err != nil {
		return nil, err
	}
	for c := doc.FirstChild; c != nil; c = c.NextSibling {
		// The HTML parser reads a processing instruction as a comment
		// (HTML Standard, 13.2.5.6).
		if c.Type == html.CommentNode && strings.HasPrefix(c.Data, "?xml-stylesheet") {
			if m := pseudoHref.FindStringSubmatch(c.Data); m != nil && namesOutside(m[1]+m[2]) {
				d.warn(warn.ContentUnsupported, warn.Omitted, "an xml-stylesheet instruction of an SVG drawing was left out: the style sheet it names is not loaded")
			}
		}
	}
	return d, nil
}

// pseudoHref matches the href pseudo-attribute of an xml-stylesheet
// processing instruction (Associating Style Sheets with XML documents
// 1.0, 3).
var pseudoHref = regexp.MustCompile(`\shref\s*=\s*(?:"([^"]*)"|'([^']*)')`)

// decodeXML returns data in UTF-8: as it is, unless its XML declaration
// names another encoding the WHATWG Encoding Standard knows (XML 1.0,
// 4.3.3), which decodes it. A byte order mark decides first.
func decodeXML(data []byte) []byte {
	if bytes.HasPrefix(data, []byte("\xef\xbb\xbf")) || !bytes.HasPrefix(data, []byte("<?xml")) {
		return data
	}
	before, _, ok := bytes.Cut(data, []byte("?>"))
	if !ok {
		return data
	}
	m := xmlEncoding.FindSubmatch(before)
	if m == nil {
		return data
	}
	enc, name := charset.Lookup(string(m[1]))
	if enc == nil || name == "utf-8" {
		return data
	}
	out, err := enc.NewDecoder().Bytes(data)
	if err != nil {
		// A decoder replaces what it cannot map; it fails on nothing.
		return data
	}
	return out
}

// xmlEncoding matches the encoding declaration of an XML declaration.
var xmlEncoding = regexp.MustCompile(`encoding\s*=\s*["']([A-Za-z0-9._:-]+)["']`)

// svgPrefixDecl matches a namespace declaration binding a prefix to the
// SVG namespace (Namespaces in XML 1.0, 3).
var svgPrefixDecl = regexp.MustCompile(`xmlns:([A-Za-z_][A-Za-z0-9._-]*)\s*=\s*["']http://www\.w3\.org/2000/svg["']`)

// unprefixSVG returns data with the tags of the SVG elements written with
// a namespace prefix, such as svg:rect under xmlns:svg, written without
// it: the HTML parser reads a prefixed name as an unknown HTML element,
// where an XML parser reads the SVG element the prefix names (Namespaces
// in XML 1.0, 4). A document that declares no such prefix is returned as
// it is. Only the first declared prefix is honoured, as real documents
// declare one.
func unprefixSVG(data []byte) []byte {
	m := svgPrefixDecl.FindSubmatch(data)
	if m == nil {
		return data
	}
	p := m[1]
	out := bytes.ReplaceAll(data, append([]byte("</"), append(p, ':')...), []byte("</"))
	return bytes.ReplaceAll(out, append([]byte("<"), append(p, ':')...), []byte("<"))
}

// FromNode builds a drawing from an svg element of an already parsed
// HTML document: inline SVG (HTML Standard, 4.8.16). The tree is read,
// never modified, and must not change while the Document is used.
// Selectors of [Options.Sheets] match through the HTML ancestors too.
func FromNode(ctx context.Context, n *html.Node, opts Options) (*Document, error) {
	if n == nil || n.Type != html.ElementNode || n.Namespace != "svg" || n.Data != "svg" {
		return nil, ErrNotSVG
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return newDocument(ctx, n, opts, false)
}

// findSVG returns the first svg element of the SVG namespace in n's
// subtree, in document order.
func findSVG(n *html.Node, depth int) *html.Node {
	if depth > maxDepth {
		return nil
	}
	if n.Type == html.ElementNode && n.Namespace == "svg" && n.Data == "svg" {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if r := findSVG(c, depth+1); r != nil {
			return r
		}
	}
	return nil
}

// newDocument indexes the drawing under root and draws it once at its
// default size, which loads its images and records its warnings. An image
// (image set) without a viewBox but with a natural width and height
// stretches its content over its viewport as if its viewBox were 0 0
// width height with preserveAspectRatio none, as Chromium draws such an
// SVG image at another size; inline SVG keeps its user units, its
// viewport growing around them.
func newDocument(ctx context.Context, root *html.Node, opts Options, image bool) (*Document, error) {
	d := &Document{
		root: root, opts: opts, ids: map[string]*html.Node{}, images: map[string]*Raster{},
		decls: map[*html.Node][]declaration{}, domStyle: map[*html.Node]*style{},
		cache: map[[2]float64]rendering{}, warned: map[string]bool{},
	}
	var sheets []string
	count := 0
	var walk func(n *html.Node, depth int)
	walk = func(n *html.Node, depth int) {
		if depth > maxDepth || count > maxElements {
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != html.ElementNode || c.Namespace != "svg" {
				continue
			}
			count++
			if id := attrOf(c, "id"); id != "" {
				if _, ok := d.ids[id]; !ok {
					d.ids[id] = c
				}
			}
			if c.Data == "style" {
				if t := strings.ToLower(strings.TrimSpace(attrOf(c, "type"))); t == "" || t == "text/css" {
					sheets = append(sheets, styleText(c))
				}
				continue
			}
			walk(c, depth+1)
		}
	}
	if id := attrOf(root, "id"); id != "" {
		d.ids[id] = root
	}
	walk(root, 0)
	if count > maxElements {
		d.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("the drawing holds more than %d elements; the rest were left out", maxElements))
	}
	if len(opts.Sheets) > 0 {
		if own := stylesWithin(root); len(own) > 0 {
			d.own = own
		}
	}
	d.eachOuter(func(rs []rule) { d.outer += len(rs) })
	room := maxStyleRules - d.outer
	var dropped func(name string)
	if image {
		// The at-rules of inline SVG are the HTML document's, which reads
		// them.
		dropped = d.droppedRule
	}
	for _, s := range sheets {
		if room <= 0 {
			break
		}
		rs := parseSheet(s, room, dropped)
		d.rules = append(d.rules, rs...)
		room -= len(rs)
	}
	d.matcher = newMatcherState()
	d.size, d.viewBox, d.par, d.disabled = rootGeometry(root)
	d.transform = identity
	if t, ok := attrOK(root, "transform"); ok {
		if m, good := parseTransform(t); good {
			d.transform = m
		}
	}
	d.background = d.computeStyle(root, initialStyle(opts.Context)).background
	if s := d.size; image && !d.viewBox.ok && s.HasWidth && s.HasHeight && s.Width > 0 && s.Height > 0 {
		d.viewBox = viewBox{w: s.Width / ptPerPx, h: s.Height / ptPerPx, ok: true}
		d.par = aspect{none: true}
	}
	w, h := d.defaultViewport()
	if _, err := d.render(ctx, w, h); err != nil {
		return nil, err
	}
	return d, nil
}

// Size returns the drawing's natural size.
func (d *Document) Size() Size { return d.size }

// Warnings returns what the drawing holds that is not drawn as the source
// means it, in the order met. The slice is a copy.
func (d *Document) Warnings() []typeset.Warning {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]typeset.Warning(nil), d.warns...)
}

// defaultViewport returns the viewport, in CSS pixels, the drawing takes
// when nothing sizes it: its natural size, the missing dimension from the
// ratio, else 300 by 150 (CSS Images 3, 4.3, the default object size).
func (d *Document) defaultViewport() (float64, float64) {
	s := d.size
	w, h := 300.0, 150.0
	switch {
	case s.HasWidth && s.HasHeight:
		w, h = s.Width/ptPerPx, s.Height/ptPerPx
	case s.HasWidth:
		w = s.Width / ptPerPx
		if s.Ratio > 0 {
			h = w / s.Ratio
		}
	case s.HasHeight:
		h = s.Height / ptPerPx
		if s.Ratio > 0 {
			w = h * s.Ratio
		}
	case s.Ratio > 0:
		h = w / s.Ratio
	}
	return w, h
}

// ptPerPx is the size of a CSS pixel in points (CSS Values 3, 6.2).
const ptPerPx = 0.75

// Draw returns the drawing placed in the viewport r, in the caller's
// coordinates in points: the root's viewBox maps onto r as its
// preserveAspectRatio asks (SVG 1.1, 7.8), and what falls outside r is
// clipped. The result is one group whose nesting is at most
// [MaxGroupDepth]. The fragments may be shared between calls: the caller
// copies one before changing it. An empty viewport, or one whose content
// cannot be drawn, yields nil.
func (d *Document) Draw(ctx context.Context, r typeset.Rect) []typeset.Fragment {
	rd, m, w, h, ok := d.placed(ctx, r)
	if !ok || len(rd.content) == 0 && d.background.A <= 0 {
		return nil
	}
	// The clip and the background are in the group's coordinates, the
	// root's user space: the viewport maps back through the inverse.
	inv, ok := invert(m)
	if !ok {
		return nil
	}
	content := rd.content
	clip := transformOps(rectOps(0, 0, w, h), inv)
	if d.background.A > 0 {
		content = append([]typeset.Fragment{&typeset.Path{Ops: clip, Fill: &typeset.Fill{Color: d.background}}}, content...)
	}
	return []typeset.Fragment{&typeset.Group{
		Transform: mul(mul(translate(r.X, r.Y), scale(ptPerPx, ptPerPx)), m),
		Clip:      &typeset.Path{Ops: clip, Fill: &typeset.Fill{}},
		Opacity:   1,
		Content:   content,
	}}
}

// Links returns the links of the drawing placed in the viewport r as
// [Document.Draw] places it, in the same coordinates: one for each a
// element whose href [Options.Link] resolves, over the bounding box of
// what it draws, and one for each link of a foreign object's content,
// over its region, each through the transforms around it and cut to r.
// A region under a rotation or a skew is the box around its turned
// corners. Nothing is kept without [Options.Link], nor inside markers,
// patterns and masks. A link's Parent is nil.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 writes a link for an a element around a
//     rectangle, a circle, a text and a rotated square, each over the
//     box of what it draws (the rotated square's 45 degrees give a box
//     1.41 times its side), and for links inside foreign objects under
//     translate, scale and rotate, over the box of their turned corners;
//     a link a foreign object's hidden overflow cuts away gets none.
func (d *Document) Links(ctx context.Context, r typeset.Rect) []typeset.Link {
	rd, m, w, h, ok := d.placed(ctx, r)
	if !ok || len(rd.links) == 0 || !numeric.Positive(w) || !numeric.Positive(h) {
		return nil
	}
	return placeLinks(rd.links, mul(mul(translate(r.X, r.Y), scale(ptPerPx, ptPerPx)), m), r)
}

// placed returns the rendering of the drawing for the viewport r, the
// transform from the root's user space to the viewport's CSS pixels, and
// the viewport's size in CSS pixels; false when r is empty or the drawing
// draws nothing there.
func (d *Document) placed(ctx context.Context, r typeset.Rect) (rendering, typeset.Matrix, float64, float64, bool) {
	if d.disabled || !numeric.PositiveFinite(r.Width) || !numeric.PositiveFinite(r.Height) || !numeric.Finite(r.X) || !numeric.Finite(r.Y) {
		return rendering{}, identity, 0, 0, false
	}
	w, h := r.Width/ptPerPx, r.Height/ptPerPx
	rd, err := d.render(ctx, w, h)
	if err != nil {
		return rendering{}, identity, 0, 0, false
	}
	// The root's transform turns about the centre of its viewport, the
	// initial transform-origin of an element with a CSS layout box (CSS
	// Transforms 1, 6).
	m := mul(translate(w/2, h/2), mul(d.transform, translate(-w/2, -h/2)))
	if d.viewBox.ok {
		vbm, ok := viewBoxTransform(d.viewBox, d.par, w, h)
		if !ok {
			return rendering{}, identity, 0, 0, false
		}
		m = mul(m, vbm)
	}
	return rd, m, w, h, true
}

// MaxGroupDepth is the deepest group nesting [Document.Draw] returns, its
// outer group included: a caller nesting the drawing under its own groups
// keeps the total within the typeset model's bound.
const MaxGroupDepth = maxGroupNesting + 2

// rendering is what the drawing draws for one viewport size, in user
// units: its content and the regions of its links.
type rendering struct {
	content []typeset.Fragment
	links   []*region
}

// render returns the drawing's rendering for a viewport of w by h CSS
// pixels, in user units, from the cache when the content does not depend
// on the viewport's size.
func (d *Document) render(ctx context.Context, w, h float64) (rendering, error) {
	key, shared := [2]float64{w, h}, [2]float64{-1, -1}
	vb := d.viewBox
	d.mu.Lock()
	c, ok := d.cache[key]
	if !ok && vb.ok {
		c, ok = d.cache[shared]
	}
	d.mu.Unlock()
	if ok {
		return c, nil
	}
	vw, vh := w, h
	host := identity
	if vb.ok {
		vw, vh = vb.w, vb.h
		if m, ok := viewBoxTransform(vb, d.par, w, h); ok {
			host = m
		}
	}
	r := newRenderer(ctx, d, vw, vh, host)
	rd := rendering{content: r.root(), links: r.links}
	if err := ctx.Err(); err != nil {
		return rendering{}, err
	}
	if vb.ok && !r.hostUsed {
		// The user space does not depend on the viewport's size, and no
		// stroke was drawn in the viewport's own pixels.
		key = shared
	}
	d.mu.Lock()
	if len(d.cache) < maxDrawCache {
		d.cache[key] = rd
	}
	d.mu.Unlock()
	return rd, nil
}

// droppedRule warns of the at-rule name of the drawing's style sheets when
// it names a resource: a drawing loads none.
func (d *Document) droppedRule(name string) {
	switch name {
	case "@import":
		d.warn(warn.ContentUnsupported, warn.Omitted, "an @import rule of an SVG drawing was left out: the style sheet it names is not loaded")
	case "@font-face":
		d.warn(warn.ContentUnsupported, warn.Approximated, "an @font-face rule of an SVG drawing was left out: the font it names is not loaded")
	}
}

// warn records a warning once per effect and message.
func (d *Document) warn(code warn.Code, effect warn.Effect, msg string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	k := effect.String() + "\x00" + msg
	if d.warned[k] || len(d.warns) >= maxWarnings {
		return
	}
	d.warned[k] = true
	d.warns = append(d.warns, typeset.Warning{Code: code, Effect: effect, Message: msg})
}

// attrOf returns the value of n's attribute key with no namespace.
func attrOf(n *html.Node, key string) string {
	v, _ := attrOK(n, key)
	return v
}

// attrOK returns the value of n's attribute key with no namespace and
// whether it is present.
func attrOK(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

// href returns n's reference: href, or xlink:href when href is absent
// (SVG 2, 16.1.5).
func href(n *html.Node) string {
	if v, ok := attrOK(n, "href"); ok {
		return v
	}
	for _, a := range n.Attr {
		if a.Namespace == "xlink" && a.Key == "href" {
			return a.Val
		}
	}
	return ""
}

// rectOps returns the path of the rectangle at (x, y) of size w by h.
func rectOps(x, y, w, h float64) []typeset.PathOp {
	return []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: x, Y: y}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x + w, Y: y}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x + w, Y: y + h}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x, Y: y + h}}},
		{Kind: typeset.ClosePath},
	}
}
