package html

import (
	"context"
	"fmt"
	"sync"

	dom "golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxForeignDepth bounds the foreign objects nested in the HTML content of
// another foreign object, through the inline SVG drawings it holds.
// Anti-DoS guard, not spec-mandated: each level is a layout run inside the
// drawing of the level above, and a drawing's group nesting leaves room
// for few. A diagram's labels nest none.
const maxForeignDepth = 4

// foreignPageHeight is the height, in points, of the page a foreign
// object's content is laid out on: the tallest a PDF page may be (ISO
// 32000-1, Annex C.2), so that content a visible overflow shows below the
// box stays on the one page. The box itself keeps its height.
const foreignPageHeight = 14400

// maxForeignSizes bounds the sizes one foreign object is laid out at.
// Anti-DoS guard, not spec-mandated: a drawing paints an object once at
// its size, and every marker instance, use and pattern cell that repeats
// it at that size takes the layout already made, so a drawing that asks
// for more sizes than this repeats one object to multiply its layouts.
const maxForeignSizes = 16

// foreignSet is the foreign objects of the inline SVG drawings of one
// document (SVG 2, 5.9): the content of each, built from the document's
// cascade as the tree is built, and laid out at the size a drawing gives
// it. Its per-object mutexes make it safe for the drawings to call from
// any goroutine.
type foreignSet struct {
	// roots holds the layout root of each foreignObject element's
	// content, and locks the mutex its layouts take, both complete before
	// any layout starts.
	roots map[*dom.Node]*layout.Node
	locks map[*dom.Node]*sync.Mutex
	// laid holds the layouts of each object by size, written under the
	// object's lock.
	laid map[*dom.Node]map[[2]float64]foreignLayout

	// opts is what the content lays out with, taken from the document's
	// own options, and fonts its fonts; sink receives the warnings of the
	// layouts.
	opts  layout.Options
	fonts *text.Fonts
	sink  *warnSink
}

// warnSink holds warnings, each message once. Its mutex makes it safe
// for concurrent use; its zero value is empty.
type warnSink struct {
	mu       sync.Mutex
	warnings []typeset.Warning
	warned   map[string]bool
}

// add records a warning unless its message was recorded already.
func (s *warnSink) add(w typeset.Warning) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.warned[w.Message] {
		return
	}
	if s.warned == nil {
		s.warned = map[string]bool{}
	}
	s.warned[w.Message] = true
	s.warnings = append(s.warnings, w)
}

// take returns the warnings recorded since the last take.
func (s *warnSink) take() []typeset.Warning {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.warnings
	s.warnings = nil
	return out
}

// foreignContent builds the content of the foreignObject elements of the
// svg element n, the drawing's own and those of the drawings it holds
// inline: the HTML children of each, styled by the document's cascade,
// under a block that takes the element's inherited properties. The
// headings they hold make no outline entries.
func (b *builder) foreignContent(ctx context.Context, n *dom.Node, depth int) error {
	var walk func(e *dom.Node, d int) error
	walk = func(e *dom.Node, d int) error {
		for c := e.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != dom.ElementNode || c.Namespace != "svg" || d > maxTreeDepth {
				continue
			}
			if c.Data != "foreignObject" {
				if err := walk(c, d+1); err != nil {
					return err
				}
				continue
			}
			if err := b.foreignObject(ctx, c, depth+d); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(n, 1)
}

// foreignObject builds the content of the foreignObject element n at depth
// below the root.
func (b *builder) foreignObject(ctx context.Context, n *dom.Node, depth int) error {
	st := b.computed.Style(n)
	if st == nil {
		return nil
	}
	if b.foreignDepth >= maxForeignDepth {
		b.warnOnce(warn.LimitReached, warn.Omitted, "foreignObject depth", fmt.Sprintf("foreign objects nested deeper than %d levels were left out", maxForeignDepth))
		return nil
	}
	if b.foreign == nil {
		b.foreign = newForeignSet(b.foreignOpts, b.foreignFonts, &b.res.svg.foreign)
	}
	b.foreignDepth++
	headings := len(b.headings)
	kids, err := b.children(ctx, n, st, depth)
	b.headings = b.headings[:headings]
	b.foreignDepth--
	if err != nil {
		return err
	}
	b.foreign.roots[n] = &layout.Node{Kind: layout.Element, Style: foreignStyle(st), Children: kids}
	b.foreign.locks[n] = &sync.Mutex{}
	b.foreign.laid[n] = map[[2]float64]foreignLayout{}
	return nil
}

// foreignStyle returns the style of the block a foreign object's content
// flows in: the element's inherited properties, no edges, and nothing the
// drawing applies itself, its opacity, clip, mask, filter and blending.
func foreignStyle(st *css.Style) *css.Style {
	s := blockStyle(anonInline(st))
	in := css.Initial()
	s.Filter, s.BackdropFilter, s.ClipPath, s.Mask, s.Clip = in.Filter, in.BackdropFilter, in.ClipPath, in.Mask, in.Clip
	s.MixBlendMode, s.Isolation, s.Overflow = in.MixBlendMode, in.Isolation, in.Overflow
	return s
}

// newForeignSet returns the foreign objects of a document laid out with
// fonts and the options opts of the document's own layout, on a page of
// their own, whose warnings go to sink.
func newForeignSet(opts layout.Options, fonts *text.Fonts, sink *warnSink) *foreignSet {
	return &foreignSet{
		roots: map[*dom.Node]*layout.Node{},
		locks: map[*dom.Node]*sync.Mutex{},
		laid:  map[*dom.Node]map[[2]float64]foreignLayout{},
		opts: layout.Options{
			Lang: opts.Lang, Fallback: opts.Fallback, Mode: opts.Mode,
			Image: opts.Image, MaxPages: maxSubLayoutPages,
			PixelFontMetrics: opts.PixelFontMetrics, BrowserRules: opts.BrowserRules,
			FeatureValues: opts.FeatureValues, PaletteValues: opts.PaletteValues,
			ClipSource: opts.ClipSource, FilterSource: opts.FilterSource, MaskSource: opts.MaskSource,
			Logger: opts.Logger, OuterFragments: true,
		},
		fonts: fonts,
		sink:  sink,
	}
}

// layOut lays the content of the foreignObject element n out in a box of
// w by h points, the containing block of its content (SVG 2, 5.9), and
// returns what it paints and its links in points from the box's top left,
// nil when it nests more than room groups or does not lay out. A link to
// a fragment keeps it, for the document around the drawing to resolve. A
// layout that fails draws nothing, with a warning.
func (f *foreignSet) layOut(ctx context.Context, n *dom.Node, w, h float64, room int) ([]typeset.Fragment, []typeset.Link) {
	if f == nil {
		return nil, nil
	}
	root := f.roots[n]
	if root == nil {
		return nil, nil
	}
	// The layouts of one object share its content's nodes: one at a time.
	// The lock is the object's own, since its layout draws the inline
	// drawings of its content, whose foreign objects lay out within it.
	mu := f.locks[n]
	mu.Lock()
	defer mu.Unlock()
	laid := f.laid[n]
	key := [2]float64{w, h}
	l, ok := laid[key]
	if !ok {
		if len(laid) >= maxForeignSizes {
			f.sink.add(typeset.Warning{Code: warn.LimitReached, Effect: warn.Omitted, Message: fmt.Sprintf("a foreign object drawn at more than %d sizes was left out at the others", maxForeignSizes)})
			return nil, nil
		}
		l = f.lay(ctx, root, w, h)
		if ctx.Err() != nil {
			return nil, nil
		}
		laid[key] = l
	}
	if l.content == nil {
		return nil, nil
	}
	if l.depth > room {
		f.sink.add(typeset.Warning{Code: warn.LimitReached, Effect: warn.Omitted, Message: "the content of a foreign object nested in too many groups was left out"})
		return nil, nil
	}
	return l.content, l.links
}

// foreignLayout is a foreign object's content laid out at one size: what
// it paints, nil for nothing, its group nesting and its links.
type foreignLayout struct {
	content []typeset.Fragment
	depth   int
	links   []typeset.Link
}

// lay lays root out in a box of w by h points. The caller holds the
// object's lock.
func (f *foreignSet) lay(ctx context.Context, root *layout.Node, w, h float64) foreignLayout {
	box := *root
	st := *root.Style
	st.Width, st.Height = css.Pts(w), css.Pts(h)
	st.BoxSizing = css.ContentBox
	box.Style = &st
	opts := f.opts
	opts.Page = layout.PageBox{Width: w, Height: max(h, foreignPageHeight)}
	res, err := layout.Layout(ctx, wrapRoot(&box), f.fonts, opts)
	defer res.Release()
	if err != nil {
		if ctx.Err() == nil {
			f.sink.add(typeset.Warning{Code: warningCode(err), Effect: warn.Omitted, Message: fmt.Sprintf("the content of a foreign object was left out: %v", err)})
		}
		return foreignLayout{}
	}
	for _, w := range res.Warnings {
		f.sink.add(w)
	}
	if len(res.Pages) == 0 {
		return foreignLayout{}
	}
	content := res.Pages[0].Content
	return foreignLayout{content: content, depth: depthOf(content), links: res.Pages[0].Links}
}

// depthOf returns the group nesting of frags.
func depthOf(frags []typeset.Fragment) int {
	d := 0
	for _, f := range frags {
		if g, ok := f.(*typeset.Group); ok {
			d = max(d, 1+depthOf(g.Content))
		}
	}
	return d
}

// svgImageOptions returns the options the SVG image read from u, whose
// foreign objects are laid out, is prepared with as a document of its own,
// from o, those of the document that shows it, whose resources res are:
// the same media, fonts and bounds, the image's URL its base, no user
// stylesheets, bands or outline, in no-quirks mode, and no frames loaded.
// Its content loads data: URLs alone: an SVG document used as an image
// loads no external resource (SVG 2, Conformance Criteria, secure static
// mode), and every load it asks for otherwise is left out with one
// warning.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 prints an img SVG whose foreignObject
//     links a stylesheet, imports one, names a web font and an img beside
//     the SVG with none of them, and draws a data: img; its image element
//     of a file beside it draws nothing, one of a data: URL draws, a use of
//     another file draws nothing and a fill of another file's gradient
//     paints its fallback.
func svgImageOptions(o Options, res *resources, u string) Options {
	sealed := res.forFrame()
	sealed.sealed = func() {
		res.svg.foreign.add(typeset.Warning{Code: warn.ContentUnsupported, Effect: warn.Omitted, Message: "an SVG image loads nothing from outside itself: what its foreign objects name outside data: URLs was left out"})
	}
	o.frame = &frameDoc{url: u, base: u, links: u, res: sealed, depth: maxFrameDepth}
	o.UserStylesheets, o.Bands, o.OmitOutline = nil, nil, true
	o.mode, o.shadows = css.NoQuirks, nil
	return o
}
