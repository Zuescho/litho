package html

import (
	"context"
	"encoding/base64"
	"io/fs"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	dom "golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// colorOf returns the colour of the first text run of doc that holds s.
func colorOf(t *testing.T, doc *typeset.Document, s string) typeset.Color {
	t.Helper()
	for _, tx := range texts(doc) {
		var b strings.Builder
		for gi := range tx.Glyphs {
			b.WriteString(tx.GlyphText(gi))
		}
		if strings.Contains(b.String(), s) {
			return tx.Color
		}
	}
	t.Fatalf("no text run holds %q", s)
	return typeset.Color{}
}

// The HTML content of a foreignObject in an inline SVG is laid out by the
// document's layout in the object's box (SVG 2, 5.9): styled by the
// document's cascade, the drawing's own style element included, and
// making no outline entry of its headings.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 prints a Mermaid-style label centred in a
//     table cell, text wrapped and clipped to its box, a box whose
//     overflow is visible, scaled and turned boxes, and an SVG image's
//     foreign objects in an img and a background, 1,837 of 110,149 and
//     2,392 of 253,487 pixels apart from litho at 110 dpi.
func TestForeignObject_LaidOutByTheDocument(t *testing.T) {
	src := `<!doctype html><style>.lab { color: rgb(0, 0, 255) }</style>` +
		`<svg width="300" height="100"><style>#d .inner { color: rgb(255, 0, 0) }</style><g id="d">` +
		`<foreignObject x="10" y="10" width="200" height="60"><div xmlns="http://www.w3.org/1999/xhtml" class="lab">Bluelabel <span class="inner">Redword</span></div>` +
		`<h2 xmlns="http://www.w3.org/1999/xhtml">Hiddenheading</h2></foreignObject></g></svg><h1>Shown</h1>`
	doc := convertDoc(t, src, Options{OmitOutline: false})
	got := docText(doc)
	for _, w := range []string{"Bluelabel", "Redword", "Hiddenheading", "Shown"} {
		if !strings.Contains(got, w) {
			t.Errorf("text %q lacks %q", got, w)
		}
	}
	if c := colorOf(t, doc, "Bluelabel"); c.B != 1 || c.R != 0 {
		t.Errorf("the label is %+v, want the document's blue", c)
	}
	if c := colorOf(t, doc, "Redword"); c.R != 1 || c.B != 0 {
		t.Errorf("the word is %+v, want the drawing's red", c)
	}
	if len(doc.Outline) != 1 || doc.Outline[0].Title != "Shown" {
		t.Errorf("outline %+v, want the one heading outside the drawing", doc.Outline)
	}
	for _, w := range doc.Warnings {
		if strings.Contains(w.Message, "foreign") {
			t.Errorf("warning %+v", w)
		}
	}
}

// The links of an inline SVG are the document's: an a element of the
// drawing and a link inside a foreign object each make a link, a fragment
// resolved against the document's IDs, with no warning; an SVG image's
// make none.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 writes links for an inline SVG's a
//     elements around shapes and text and for links inside its foreign
//     objects, "#target" among them, within 0.4 point of litho's; for an
//     img of an SVG holding both, it writes none.
func TestForeignObject_LinksAreTheDocuments(t *testing.T) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="300" height="100">` +
		`<foreignObject x="10" y="10" width="200" height="30"><div xmlns="http://www.w3.org/1999/xhtml"><a href="#t">Inner</a> <a href="https://example.com/fo">Outer</a></div></foreignObject>` +
		`<a href="sub/page.html"><rect x="10" y="50" width="40" height="40"/></a></svg>`
	doc := convertDoc(t, `<!doctype html>`+svg+`<p id="t">Target</p>`, Options{BaseURL: "https://example.com/dir/"})
	var uris []string
	dests := 0
	for _, p := range doc.Pages {
		for _, l := range p.Links {
			if l.Dest != nil {
				dests++
			} else {
				uris = append(uris, l.URI)
			}
			if l.Parent == nil || l.Parent.Role != "Link" {
				t.Errorf("link %+v not tagged in a Link element", l)
			}
		}
	}
	if dests != 1 || strings.Join(uris, " ") != "https://example.com/fo https://example.com/dir/sub/page.html" {
		t.Errorf("links to %v and %d destinations, want the foreign object's, the a element's and one destination", uris, dests)
	}
	for _, w := range doc.Warnings {
		t.Errorf("warning %+v", w)
	}
	fsys := fstest.MapFS{"a.svg": {Data: []byte(svg)}}
	img := convertDoc(t, `<!doctype html><img src="a.svg" alt="">`, Options{Resources: fsys})
	for _, p := range img.Pages {
		if len(p.Links) > 0 {
			t.Errorf("an SVG image links %+v, want none", p.Links)
		}
	}
}

// The foreign objects of an SVG image are laid out as Chromium prints
// them, styled by the image's own style element.
func TestForeignObject_InAnSVGImage(t *testing.T) {
	img := `<svg xmlns="http://www.w3.org/2000/svg" width="200" height="80"><style>div { color: rgb(255, 0, 0) }</style>` +
		`<foreignObject width="200" height="80"><div xmlns="http://www.w3.org/1999/xhtml">Imagelabel</div></foreignObject></svg>`
	fsys := fstest.MapFS{"a.svg": {Data: []byte(img)}}
	for _, src := range []string{`<img src="a.svg" alt="">`, `<div style="width:200px;height:80px;background:url(a.svg)"></div>`} {
		doc := convertDoc(t, `<!doctype html>`+src, Options{Resources: fsys})
		if c := colorOf(t, doc, "Imagelabel"); c.R != 1 || c.G != 0 {
			t.Errorf("%s: the label is %+v, want the image's red", src, c)
		}
	}
}

// Foreign objects nested through the inline drawings of their content stop
// at maxForeignDepth, with a warning.
func TestForeignObject_NestingIsBounded(t *testing.T) {
	inner := `<p>Deepest</p>`
	for range maxForeignDepth + 1 {
		inner = `<svg width="100" height="100"><foreignObject width="100" height="100">` + inner + `</foreignObject></svg>`
	}
	doc := convertDoc(t, `<!doctype html>`+inner, Options{})
	if !hasWarning(doc.Warnings, warn.LimitReached, "foreign objects nested deeper") {
		t.Errorf("warnings %+v, want the nesting cap's", doc.Warnings)
	}
}

// openLog is a file system that records every name opened.
type openLog struct {
	fsys   fstest.MapFS
	mu     sync.Mutex
	opened []string
}

func (o *openLog) Open(name string) (fs.File, error) {
	o.mu.Lock()
	o.opened = append(o.opened, name)
	o.mu.Unlock()
	return o.fsys.Open(name)
}

// countImages returns how many pictures doc paints.
func countImages(doc *typeset.Document) int {
	n := 0
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Group:
				walk(v.Content)
			case *typeset.Image:
				n++
			}
		}
	}
	for _, pg := range doc.Pages {
		walk(pg.Content)
	}
	return n
}

// An SVG used as an image loads nothing from outside itself (SVG 2,
// Conformance Criteria, secure static mode): its foreign objects' links,
// imports, web fonts and pictures and its image elements read no file of
// the resources, data: URLs aside, and the refusal is reported. An inline
// SVG keeps the page's resources.
func TestSVGImage_LoadsNothingFromOutside(t *testing.T) {
	data := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes(t, 2, 2))
	img := `<svg xmlns="http://www.w3.org/2000/svg" width="200" height="200"><style>@import url(i.css); @font-face { font-family: W; src: url(w.ttf) }</style>` +
		`<foreignObject width="200" height="100"><div xmlns="http://www.w3.org/1999/xhtml"><link rel="stylesheet" href="s.css"/>` +
		`<p style="font-family: W">Text</p><img src="p.png" width="10" height="10"/><img src="` + data + `" width="10" height="10"/></div></foreignObject>` +
		`<image href="p.png" y="120" width="10" height="10"/><image href="` + data + `" x="20" y="120" width="10" height="10"/></svg>`
	files := &openLog{fsys: fstest.MapFS{
		"a.svg": {Data: []byte(img)}, "p.png": {Data: pngBytes(t, 2, 2)},
		"i.css": {Data: []byte("p { color: red }")}, "s.css": {Data: []byte("p { color: red }")}, "w.ttf": {Data: []byte("x")},
	}}
	doc := convertDoc(t, `<!doctype html><img src="a.svg" alt="">`, Options{Resources: files})
	for _, name := range files.opened {
		if name != "a.svg" {
			t.Errorf("the SVG image read %s", name)
		}
	}
	if n := countImages(doc); n != 2 {
		t.Errorf("%d pictures, want the two data: ones", n)
	}
	if !hasWarning(doc.Warnings, warn.ContentUnsupported, "loads nothing from outside itself") {
		t.Errorf("warnings %+v", doc.Warnings)
	}
	inline := &openLog{fsys: fstest.MapFS{"p.png": {Data: pngBytes(t, 2, 2)}}}
	doc = convertDoc(t, `<!doctype html><svg width="100" height="100"><image href="p.png" width="10" height="10"/></svg>`, Options{Resources: inline})
	if len(inline.opened) != 1 || countImages(doc) != 1 {
		t.Errorf("an inline SVG read %v and painted %d pictures", inline.opened, countImages(doc))
	}
}

// TestForeignObject_NestedAtAnotherSizeEnds converts a foreign object
// whose content holds an inline drawing at a size of its own, with a
// foreign object of its own: the inner layout runs inside the outer one,
// where one lock for every object waited on itself.
func TestForeignObject_NestedAtAnotherSizeEnds(t *testing.T) {
	src := `<!doctype html><svg width="200" height="200"><foreignObject width="200" height="200">` +
		`<svg style="width:40px;height:40px"><foreignObject width="10" height="10"><p>Inner</p></foreignObject></svg>` +
		`</foreignObject></svg>`
	fonts := testFonts(t)
	done := make(chan error, 1)
	go func() {
		_, err := Convert(context.Background(), strings.NewReader(src), fonts, Options{})
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Convert: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the conversion did not end in 20 s")
	}
}

// TestForeignObject_LaidOutOnceASize lays a foreign object out once at a
// size however often a drawing asks for it there, and at no more than
// [maxForeignSizes] sizes, so that a marker or a use repeating one object
// cannot multiply its layouts.
func TestForeignObject_LaidOutOnceASize(t *testing.T) {
	sink := &warnSink{}
	f := newForeignSet(layout.Options{}, testFonts(t), sink)
	n := &dom.Node{Type: dom.ElementNode, Data: "foreignObject"}
	f.roots[n] = &layout.Node{Kind: layout.Element, Style: foreignStyle(css.Initial()), Children: []*layout.Node{{Kind: layout.Text, Style: css.Initial(), Text: "Label"}}}
	f.locks[n] = &sync.Mutex{}
	f.laid[n] = map[[2]float64]foreignLayout{}
	first, _ := f.layOut(t.Context(), n, 100, 50, 10)
	if len(first) == 0 {
		t.Fatal("the object painted nothing")
	}
	for range 100 {
		again, _ := f.layOut(t.Context(), n, 100, 50, 10)
		if len(again) == 0 || again[0] != first[0] {
			t.Fatal("the object was laid out again at the same size")
		}
	}
	for i := 1; i < maxForeignSizes; i++ {
		if got, _ := f.layOut(t.Context(), n, 100+float64(i), 50, 10); len(got) == 0 {
			t.Fatalf("size %d painted nothing", i+1)
		}
	}
	if got, _ := f.layOut(t.Context(), n, 300, 50, 10); got != nil {
		t.Error("the object was laid out at a size past the cap")
	}
	if !hasWarning(sink.take(), warn.LimitReached, "more than") {
		t.Error("no warning names the sizes left out")
	}
}
