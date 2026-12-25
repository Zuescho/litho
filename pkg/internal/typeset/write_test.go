package typeset_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/typography/embed"
	"github.com/gotenberg/litho/pkg/models"
	"github.com/gotenberg/litho/pkg/pdf"
)

func TestWriteTextExtracts(t *testing.T) {
	t.Parallel()
	doc := &typeset.Document{Pages: []*typeset.Page{
		{Width: 300, Height: 200, Content: []typeset.Fragment{
			run(t, sans, 12, typeset.Point{X: 20, Y: 40}, "Hello, World!"),
			run(t, sans, 12, typeset.Point{X: 20, Y: 60}, "Second line (with parens) \\ ok"),
		}},
	}}
	r := open(t, write(t, doc))
	ctx := context.Background()
	if n, err := r.PageCount(ctx); err != nil || n != 1 {
		t.Fatalf("PageCount = %d, %v; want 1", n, err)
	}
	page, err := r.Page(ctx, 1)
	if err != nil {
		t.Fatalf("Page: %v", err)
	}
	if page.Width != 300 || page.Height != 200 {
		t.Errorf("page size = %v by %v, want 300 by 200", page.Width, page.Height)
	}
	text, err := r.ExtractText(ctx, 1)
	if err != nil {
		t.Fatalf("ExtractText: %v", err)
	}
	for _, want := range []string{"Hello, World!", "Second line (with parens) \\ ok"} {
		if !strings.Contains(text, want) {
			t.Errorf("ExtractText = %q, want it to hold %q", text, want)
		}
	}
	if strings.Index(text, "Hello") > strings.Index(text, "Second") {
		t.Errorf("ExtractText = %q, lines out of order", text)
	}
}

func TestWriteTwoFacesOnAPage(t *testing.T) {
	t.Parallel()
	doc := &typeset.Document{Pages: []*typeset.Page{letter(
		run(t, sans, 12, typeset.Point{X: 20, Y: 40}, "Sans text"),
		run(t, serif, 14, typeset.Point{X: 20, Y: 80}, "Serif text"),
	)}}
	out := write(t, doc)
	if n := bytes.Count(objects(t, out), []byte("/FontFile2")); n != 2 {
		t.Errorf("%d font programs, want 2", n)
	}
	text, err := open(t, out).ExtractText(context.Background(), 1)
	if err != nil {
		t.Fatalf("ExtractText: %v", err)
	}
	if !strings.Contains(text, "Sans text") || !strings.Contains(text, "Serif text") {
		t.Errorf("ExtractText = %q", text)
	}
}

func TestWriteSharesAFaceAcrossPages(t *testing.T) {
	t.Parallel()
	doc := &typeset.Document{Pages: []*typeset.Page{
		letter(run(t, sans, 12, typeset.Point{X: 20, Y: 40}, "Page one")),
		letter(run(t, sans, 12, typeset.Point{X: 20, Y: 40}, "Page two")),
	}}
	out := write(t, doc)
	if n := bytes.Count(objects(t, out), []byte("/FontFile2")); n != 1 {
		t.Errorf("%d font programs, want 1", n)
	}
	r := open(t, out)
	for i, want := range []string{"Page one", "Page two"} {
		text, err := r.ExtractText(context.Background(), i+1)
		if err != nil || !strings.Contains(text, want) {
			t.Errorf("page %d: ExtractText = %q, %v; want %q", i+1, text, err, want)
		}
	}
}

// TestWriteKerningKeepsPositions spreads and tightens glyphs away from
// their natural advances, and moves the last ones to a second baseline,
// then checks that every extracted element starts where the model put its
// first glyph and that every glyph's rectangle inks its own box.
func TestWriteKerningKeepsPositions(t *testing.T) {
	t.Parallel()
	const size = 20
	txt := run(t, sans, size, typeset.Point{X: 50, Y: 100}, "AVATARkerned")
	f, err := embed.Load(t.Context(), sans.Program)
	if err != nil {
		t.Fatalf("embed.Load: %v", err)
	}
	for i := range txt.Glyphs {
		txt.Glyphs[i].X += float64(5*i) + 0.37
		if i%3 == 2 {
			txt.Glyphs[i].X -= 2.25
		}
		if i >= 7 {
			txt.SetGlyphY(i, 30)
		}
	}
	page := &typeset.Page{Width: 600, Height: 300, Content: []typeset.Fragment{txt}}
	r := open(t, write(t, &typeset.Document{Pages: []*typeset.Page{page}}))
	elems, err := r.ExtractTextElements(context.Background(), 1)
	if err != nil {
		t.Fatalf("ExtractTextElements: %v", err)
	}
	next := 0
	for _, e := range elems {
		if next >= len(txt.Glyphs) {
			t.Fatalf("more text extracted than drawn: %+v", elems)
		}
		g := txt.Glyphs[next]
		wantX, wantY := txt.Origin.X+g.X, page.Height-(txt.Origin.Y+txt.GlyphY(next))
		if math.Abs(e.X-wantX) > 0.5 || math.Abs(e.Y-wantY) > 0.5 {
			t.Errorf("element %q at (%.3f, %.3f), want (%.3f, %.3f)", e.Text, e.X, e.Y, wantX, wantY)
		}
		next += len([]rune(e.Text))
	}
	if next != len(txt.Glyphs) {
		t.Errorf("%d glyphs extracted, want %d", next, len(txt.Glyphs))
	}

	img := render(t, r, 1)
	for i, g := range txt.Glyphs {
		w, _ := f.Width(g.GID)
		x0 := txt.Origin.X + g.X
		x1 := x0 + float64(w)*size/1000
		base := txt.Origin.Y + txt.GlyphY(i)
		// Rectangles reach 500 units up: 10 points at this size.
		inner := inkIn(img, int(math.Ceil(x0))+1, int(base-10)+1, int(math.Floor(x1))-1, int(base)-1)
		area := (int(math.Floor(x1)) - 1 - int(math.Ceil(x0)) - 1) * 8
		if inner < area*9/10 {
			t.Errorf("glyph %d %q: %d of %d pixels inked inside its box", i, txt.GlyphText(i), inner, area)
		}
		if i+1 < len(txt.Glyphs) && txt.GlyphY(i+1) == txt.GlyphY(i) {
			gap := int(math.Round((x1 + txt.Origin.X + txt.Glyphs[i+1].X) / 2))
			if n := inkIn(img, gap, int(base-10)+1, gap+1, int(base)-1); n != 0 {
				t.Errorf("glyph %d %q: %d pixels inked in the gap after it", i, txt.GlyphText(i), n)
			}
		}
	}
}

// TestWriteTextStandsUpright renders a glyph and checks its ink sits above
// the baseline, where the model puts it, and not below, where a mirrored
// glyph would land.
func TestWriteTextStandsUpright(t *testing.T) {
	t.Parallel()
	// fontbuild glyphs are rectangles from the baseline up to 500 units:
	// at 40 points, 20 points tall.
	txt := run(t, sans, 40, typeset.Point{X: 50, Y: 100}, "H")
	page := &typeset.Page{Width: 200, Height: 200, Content: []typeset.Fragment{txt}}
	r := open(t, write(t, &typeset.Document{Pages: []*typeset.Page{page}}))
	img := render(t, r, 1)
	if n := inkIn(img, 52, 82, 60, 98); n < 8*16*9/10 {
		t.Errorf("%d dark pixels inside the glyph box, want it filled", n)
	}
	if n := inkIn(img, 40, 102, 100, 130); n != 0 {
		t.Errorf("%d dark pixels below the baseline, where a mirrored glyph lands", n)
	}
	if n := inkIn(img, 40, 40, 100, 78); n != 0 {
		t.Errorf("%d dark pixels above the glyph", n)
	}
	text, err := r.ExtractText(context.Background(), 1)
	if err != nil || !strings.Contains(text, "H") {
		t.Errorf("ExtractText = %q, %v", text, err)
	}
}

func TestWriteImageWithAlpha(t *testing.T) {
	t.Parallel()
	// Top half red, bottom half blue, right column transparent.
	pic := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			c := color.NRGBA{R: 255, A: 255}
			if y >= 2 {
				c = color.NRGBA{B: 255, A: 255}
			}
			if x == 3 {
				c.A = 0
			}
			pic.SetNRGBA(x, y, c)
		}
	}
	src := encode(t, pic)
	page := &typeset.Page{Width: 200, Height: 200, Content: []typeset.Fragment{
		&typeset.Image{Rect: typeset.Rect{X: 40, Y: 60, Width: 80, Height: 80}, Source: src},
		&typeset.Image{Rect: typeset.Rect{X: 140, Y: 10, Width: 20, Height: 20}, Source: src},
	}}
	out := write(t, &typeset.Document{Pages: []*typeset.Page{page}})
	if n := bytes.Count(objects(t, out), []byte("/SMask")); n != 1 {
		t.Errorf("%d soft masks, want 1 for a source placed twice", n)
	}
	img := render(t, open(t, out), 1)
	red := color.NRGBA{R: 255, A: 255}
	blue := color.NRGBA{B: 255, A: 255}
	white := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	for _, c := range []struct {
		x, y int
		want color.NRGBA
		what string
	}{
		{50, 70, red, "top-left"},
		{50, 130, blue, "bottom-left"},
		{110, 70, white, "transparent column"},
		{20, 70, white, "outside"},
		{145, 15, red, "second placement"},
	} {
		if !near(img, c.x, c.y, c.want, 40) {
			t.Errorf("%s pixel (%d, %d) = %v, want %v", c.what, c.x, c.y, img.At(c.x, c.y), c.want)
		}
	}
}

func TestWriteJPEGPassesThrough(t *testing.T) {
	t.Parallel()
	pic := image.NewRGBA(image.Rect(0, 0, 16, 8))
	for y := range 8 {
		for x := range 16 {
			pic.Set(x, y, color.RGBA{R: 0, G: 200, B: 0, A: 255})
		}
	}
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, pic, nil); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	page := &typeset.Page{Width: 100, Height: 100, Content: []typeset.Fragment{
		&typeset.Image{Rect: typeset.Rect{X: 10, Y: 10, Width: 32, Height: 16}, Source: jpegSource(t, jpg.Bytes())},
	}}
	out := write(t, &typeset.Document{Pages: []*typeset.Page{page}})
	start := bytes.Index(out, []byte("/DCTDecode"))
	if start < 0 {
		t.Fatal("no DCTDecode stream")
	}
	body := out[bytes.Index(out[start:], []byte("stream\r\n"))+start+len("stream\r\n"):]
	if !bytes.HasPrefix(body, jpg.Bytes()) {
		t.Error("the DCT stream does not hold the JPEG bytes unchanged")
	}
	if !bytes.Contains(objects(t, out), []byte("/Width 16")) || !bytes.Contains(objects(t, out), []byte("/DeviceRGB")) {
		t.Error("the image dictionary does not carry the JPEG's size and colour space")
	}
	img := render(t, open(t, out), 1)
	if !near(img, 25, 18, color.NRGBA{G: 200, A: 255}, 40) {
		t.Errorf("pixel inside the JPEG = %v, want green", img.At(25, 18))
	}
}

func TestWritePathsFillAndStroke(t *testing.T) {
	t.Parallel()
	ring := append(rect(100, 10, 60, 60), rect(115, 25, 30, 30)...)
	page := &typeset.Page{Width: 200, Height: 200, Content: []typeset.Fragment{
		&typeset.Path{Ops: rect(10, 10, 50, 50), Fill: &typeset.Fill{Color: typeset.Color{B: 1, A: 1}}},
		&typeset.Path{Ops: ring, Fill: &typeset.Fill{Color: typeset.Color{R: 1, A: 1}, Rule: typeset.EvenOdd}},
		&typeset.Path{
			Ops: []typeset.PathOp{
				{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: 10, Y: 150}}},
				{Kind: typeset.LineTo, P: [3]typeset.Point{{X: 190, Y: 150}}},
			},
			Stroke: &typeset.Stroke{Color: typeset.Color{G: 1, A: 1}, Width: 6, Dash: []float64{20, 10}},
		},
		&typeset.Path{
			Ops:    rect(10, 100, 30, 30),
			Fill:   &typeset.Fill{Color: typeset.Color{R: 1, G: 1, A: 1}},
			Stroke: &typeset.Stroke{Color: typeset.Black, Width: 4, Join: typeset.RoundJoin},
		},
		&typeset.Path{Ops: rect(150, 150, 10, 10)}, // paints nothing
	}}
	img := render(t, open(t, write(t, &typeset.Document{Pages: []*typeset.Page{page}})), 1)
	for _, c := range []struct {
		x, y int
		want color.NRGBA
		what string
	}{
		{30, 30, color.NRGBA{B: 255}, "filled square"},
		{105, 40, color.NRGBA{R: 255}, "even-odd ring"},
		{130, 40, color.NRGBA{R: 255, G: 255, B: 255}, "even-odd hole"},
		{15, 150, color.NRGBA{G: 255}, "dash on"},
		{35, 150, color.NRGBA{R: 255, G: 255, B: 255}, "dash off"},
		{25, 115, color.NRGBA{R: 255, G: 255}, "fill inside stroke"},
		{10, 115, color.NRGBA{}, "stroke"},
	} {
		if !near(img, c.x, c.y, c.want, 60) {
			t.Errorf("%s pixel (%d, %d) = %v, want %v", c.what, c.x, c.y, img.At(c.x, c.y), c.want)
		}
	}
}

func TestWriteGroupTransformsClipsAndFades(t *testing.T) {
	t.Parallel()
	blue := &typeset.Fill{Color: typeset.Color{B: 1, A: 1}}
	page := &typeset.Page{Width: 300, Height: 200, Content: []typeset.Fragment{
		&typeset.Group{
			Transform: typeset.Matrix{A: 1, D: 1, E: 200, F: 20},
			Content:   []typeset.Fragment{&typeset.Path{Ops: rect(0, 0, 50, 50), Fill: blue}},
		},
		&typeset.Group{
			Clip:    &typeset.Path{Ops: rect(10, 10, 20, 20)},
			Content: []typeset.Fragment{&typeset.Path{Ops: rect(0, 0, 60, 60), Fill: blue}},
		},
		&typeset.Group{
			Opacity: 0.5,
			Content: []typeset.Fragment{
				&typeset.Group{Content: []typeset.Fragment{
					&typeset.Path{Ops: rect(100, 100, 40, 40), Fill: &typeset.Fill{Color: typeset.Black}},
				}},
				&typeset.Path{Ops: rect(100, 150, 40, 40), Fill: &typeset.Fill{Color: typeset.Color{A: 0.5}}},
			},
		},
		&typeset.Path{Ops: rect(160, 100, 40, 40), Fill: &typeset.Fill{Color: typeset.Black}},
	}}
	img := render(t, open(t, write(t, &typeset.Document{Pages: []*typeset.Page{page}})), 1)
	for _, c := range []struct {
		x, y int
		want color.NRGBA
		what string
	}{
		{225, 45, color.NRGBA{B: 255}, "translated square"},
		{25, 45, color.NRGBA{R: 255, G: 255, B: 255}, "translation origin"},
		{20, 20, color.NRGBA{B: 255}, "inside the clip"},
		{40, 40, color.NRGBA{R: 255, G: 255, B: 255}, "outside the clip"},
		{120, 120, color.NRGBA{R: 128, G: 128, B: 128}, "half opacity"},
		{120, 170, color.NRGBA{R: 191, G: 191, B: 191}, "quarter opacity"},
		{180, 120, color.NRGBA{}, "opaque after the group"},
	} {
		if !near(img, c.x, c.y, c.want, 20) {
			t.Errorf("%s pixel (%d, %d) = %v, want %v", c.what, c.x, c.y, img.At(c.x, c.y), c.want)
		}
	}
}

func TestWriteLinks(t *testing.T) {
	t.Parallel()
	doc := &typeset.Document{Pages: []*typeset.Page{
		{Width: 400, Height: 500, Links: []typeset.Link{
			{Rect: typeset.Rect{X: 10, Y: 20, Width: 100, Height: 30}, URI: "https://example.com/a b/é"},
			{Rect: typeset.Rect{X: 10, Y: 100, Width: 50, Height: 10}, Dest: &typeset.Dest{Page: 2, X: 0, Y: 100}},
		}},
		{Width: 400, Height: 600},
	}}
	out := write(t, doc)
	annots, err := open(t, out).ExtractAnnotations(context.Background(), 1)
	if err != nil {
		t.Fatalf("ExtractAnnotations: %v", err)
	}
	if len(annots) != 2 {
		t.Fatalf("%d annotations, want 2", len(annots))
	}
	if a := annots[0]; a.Subtype != "Link" || a.URI != "https://example.com/a%20b/%C3%A9" || a.Rect != [4]float64{10, 450, 110, 480} {
		t.Errorf("URI link = %+v", a)
	}
	if a := annots[1]; a.DestPage != 2 || a.Rect != [4]float64{10, 390, 60, 400} {
		t.Errorf("Dest link = %+v", a)
	}
	// The destination's y is flipped against page 2's height.
	if !bytes.Contains(objects(t, out), []byte("/XYZ 0 500 null")) {
		t.Error("destination not written as [page /XYZ 0 500 null]")
	}
}

func TestWriteOutline(t *testing.T) {
	t.Parallel()
	doc := &typeset.Document{
		Pages: []*typeset.Page{letter(), letter(), letter()},
		Outline: []typeset.Outline{
			{Title: "Chapter 1", Dest: typeset.Dest{Page: 1}, Kids: []typeset.Outline{
				{Title: "Section 1.1", Dest: typeset.Dest{Page: 2}},
				{Title: "Résumé ✓", Dest: typeset.Dest{Page: 2, Y: 300}},
			}},
			{Title: "Chapter 2", Dest: typeset.Dest{Page: 3}},
		},
	}
	got, err := open(t, write(t, doc)).Bookmarks(context.Background())
	if err != nil {
		t.Fatalf("Bookmarks: %v", err)
	}
	want := []models.Bookmark{
		{Title: "Chapter 1", PageNumber: 1, Children: []models.Bookmark{
			{Title: "Section 1.1", PageNumber: 2},
			{Title: "Résumé ✓", PageNumber: 2},
		}},
		{Title: "Chapter 2", PageNumber: 3},
	}
	if !equalBookmarks(got, want) {
		t.Errorf("Bookmarks = %+v, want %+v", got, want)
	}
}

// TestWriteOutline_Closed locks the /Count of a closed entry (ISO
// 32000-1, 12.3.3, Table 153): negative, its descendants left out of the
// count of the entries shown.
func TestWriteOutline_Closed(t *testing.T) {
	t.Parallel()
	doc := &typeset.Document{
		Pages: []*typeset.Page{letter(), letter()},
		Outline: []typeset.Outline{
			{Title: "Chapter 1", Dest: typeset.Dest{Page: 1}, Closed: true, Kids: []typeset.Outline{
				{Title: "Section 1.1", Dest: typeset.Dest{Page: 1}},
				{Title: "Section 1.2", Dest: typeset.Dest{Page: 2}},
			}},
			{Title: "Chapter 2", Dest: typeset.Dest{Page: 2}},
		},
	}
	out := write(t, doc)
	data := string(objects(t, out))
	if !strings.Contains(data, "/Count -2") {
		t.Errorf("no /Count -2 for the closed entry")
	}
	if !strings.Contains(data, "/Count 2") {
		t.Errorf("the root does not count the two entries shown")
	}
	got, err := open(t, out).Bookmarks(context.Background())
	if err != nil || len(got) != 2 || len(got[0].Children) != 2 {
		t.Errorf("Bookmarks = %+v, %v", got, err)
	}
}

func equalBookmarks(a, b []models.Bookmark) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Title != b[i].Title || a[i].PageNumber != b[i].PageNumber || !equalBookmarks(a[i].Children, b[i].Children) {
			return false
		}
	}
	return true
}

// taggedDoc is a two-page structured document: one P element spans both
// pages, a Figure holds an image, a Link element a link, and a decoration
// rule is an artifact.
func taggedDoc(t *testing.T) *typeset.Document {
	t.Helper()
	p := &typeset.StructElem{Role: "P"}
	h := &typeset.StructElem{Role: "H1"}
	fig := &typeset.StructElem{Role: "Figure", Alt: "A red square"}
	link := &typeset.StructElem{Role: "Link", Alt: "Example site"}
	root := &typeset.StructElem{Role: "Document", Lang: "en-US", Kids: []*typeset.StructElem{h, p, fig, link}}
	pic := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := range pic.Pix {
		pic.Pix[i] = 0xFF
	}
	heading := run(t, sans, 18, typeset.Point{X: 40, Y: 60}, "Title")
	heading.Parent = h
	l1 := run(t, sans, 12, typeset.Point{X: 40, Y: 100}, "A paragraph that")
	l1.Parent = p
	l2 := run(t, sans, 12, typeset.Point{X: 40, Y: 60}, "goes on here")
	l2.Parent = p
	label := run(t, sans, 12, typeset.Point{X: 40, Y: 200}, "Visit")
	label.Parent = link
	return &typeset.Document{
		Metadata:  typeset.Metadata{Title: "Tagged", Lang: "en-US"},
		Structure: root,
		Pages: []*typeset.Page{
			letter(heading,
				&typeset.Group{Clip: &typeset.Path{Ops: rect(0, 80, 612, 40)}, Opacity: 0.9, Content: []typeset.Fragment{
					l1,
					&typeset.Path{Ops: rect(40, 110, 200, 1), Fill: &typeset.Fill{Color: typeset.Black}},
				}}),
			{Width: 612, Height: 792, Content: []typeset.Fragment{
				l2,
				&typeset.Image{Rect: typeset.Rect{X: 40, Y: 100, Width: 50, Height: 50}, Source: encode(t, pic), Parent: fig},
				label,
			}, Links: []typeset.Link{{Rect: typeset.Rect{X: 40, Y: 188, Width: 40, Height: 14}, URI: "https://example.com", Parent: link}}},
		},
	}
}

func TestWriteStructureTree(t *testing.T) {
	t.Parallel()
	out := write(t, taggedDoc(t))
	r := open(t, out)
	ctx := context.Background()
	if tagged, err := r.IsTagged(ctx); err != nil || !tagged {
		t.Fatalf("IsTagged = %v, %v", tagged, err)
	}
	for page, want := range map[int]string{1: "A paragraph that", 2: "goes on here"} {
		elems, err := r.ExtractTextElements(ctx, page)
		if err != nil {
			t.Fatalf("ExtractTextElements(%d): %v", page, err)
		}
		for _, e := range elems {
			if e.MCID < 0 {
				t.Errorf("page %d: %q outside marked content", page, e.Text)
			}
		}
		text, err := r.ExtractText(ctx, page)
		if err != nil || !strings.Contains(text, want) {
			t.Errorf("page %d: ExtractText = %q, %v", page, text, err)
		}
	}
	// P owns MCID 1 of page 1 and, through a marked-content reference,
	// MCID 0 of page 2.
	for _, want := range []string{"/MCR", "/OBJR", "/Artifact BMC", "/StructParent 2", "/Tabs /S", "/Marked true"} {
		if !bytes.Contains(objects(t, out), []byte(want)) && !bytes.Contains(inflated(t, out), []byte(want)) {
			t.Errorf("output lacks %s", want)
		}
	}
	violations, err := r.ValidatePDFUAReport(ctx, models.PDFUA1)
	if err != nil {
		t.Fatalf("ValidatePDFUAReport: %v", err)
	}
	for _, v := range violations {
		t.Logf("PDF/UA-1 before remediation: %v", v)
	}
}

func TestWriteIsDeterministic(t *testing.T) {
	t.Parallel()
	a := write(t, taggedDoc(t))
	b := write(t, taggedDoc(t))
	if !bytes.Equal(a, b) {
		t.Error("two writes of one document differ")
	}
	other := taggedDoc(t)
	other.Metadata.Title = "Other"
	if c := write(t, other); bytes.Equal(fileID(a), fileID(c)) {
		t.Error("documents with different Info share an /ID")
	}
}

// fileID returns the bytes of the trailer's /ID entry.
func fileID(out []byte) []byte {
	i := bytes.LastIndex(out, []byte("/ID"))
	if i < 0 {
		return nil
	}
	j := bytes.IndexByte(out[i:], ']')
	return out[i : i+j]
}

func TestWriteCanceled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var buf bytes.Buffer
	err := typeset.Write(ctx, &typeset.Document{Pages: []*typeset.Page{letter()}}, &buf, typeset.Options{})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Write = %v, want it to wrap context.Canceled", err)
	}
	if buf.Len() != 0 {
		t.Errorf("%d bytes written on a canceled context", buf.Len())
	}
}

func TestWriteRefusesABadFace(t *testing.T) {
	t.Parallel()
	bad := &typeset.Face{Program: []byte("not a font"), Key: "broken-face"}
	doc := &typeset.Document{Pages: []*typeset.Page{letter(&typeset.Text{Face: bad, Size: 12, Color: typeset.Black, Glyphs: []typeset.Glyph{{GID: 1}}})}}
	err := typeset.Write(context.Background(), doc, &bytes.Buffer{}, typeset.Options{})
	if !errors.Is(err, typeset.ErrInvalidFont) || !strings.Contains(err.Error(), "broken-face") {
		t.Errorf("Write = %v, want ErrInvalidFont naming the face", err)
	}
	missing := &typeset.Text{Face: sans, Size: 12, Color: typeset.Black, Glyphs: []typeset.Glyph{{GID: 60000}}}
	err = typeset.Write(context.Background(), &typeset.Document{Pages: []*typeset.Page{letter(missing)}}, &bytes.Buffer{}, typeset.Options{})
	if !errors.Is(err, typeset.ErrInvalidFont) {
		t.Errorf("Write with a missing glyph = %v, want ErrInvalidFont", err)
	}
}

func TestWriteInfo(t *testing.T) {
	t.Parallel()
	doc := &typeset.Document{
		Pages:    []*typeset.Page{letter()},
		Metadata: typeset.Metadata{Title: "Le titre é", Author: "A. Author", Subject: "S", Keywords: "k1, k2", Creator: "conv", Lang: "fr-FR"},
	}
	var buf bytes.Buffer
	if err := typeset.Write(context.Background(), doc, &buf, typeset.Options{Producer: "test-producer"}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	meta, err := open(t, buf.Bytes()).Metadata(context.Background())
	if err != nil {
		t.Fatalf("Metadata: %v", err)
	}
	for k, want := range map[string]string{"Title": "Le titre é", "Author": "A. Author", "Producer": "test-producer", "Creator": "conv", "Keywords": "k1, k2"} {
		if meta[k] != want {
			t.Errorf("Metadata[%s] = %q, want %q (all: %v)", k, meta[k], want, meta)
		}
	}
	if !bytes.HasPrefix(buf.Bytes(), []byte("%PDF-1.7")) {
		t.Error("header is not PDF 1.7")
	}
	if !bytes.Contains(objects(t, buf.Bytes()), []byte("/Lang (fr-FR)")) {
		t.Error("catalog lacks /Lang")
	}
	if bytes.Contains(objects(t, buf.Bytes()), []byte("/CreationDate")) || bytes.Contains(objects(t, buf.Bytes()), []byte("/ModDate")) {
		t.Error("Info carries a date")
	}
}

// TestWriteInvisibleText checks that an invisible run is written in text
// rendering mode 3 with no colour, paints no ink, and still extracts when
// invisible text is asked for.
func TestWriteInvisibleText(t *testing.T) {
	t.Parallel()
	txt := run(t, sans, 40, typeset.Point{X: 50, Y: 100}, "Hi")
	txt.Invisible = true
	txt.Color = typeset.Color{R: 1, A: 1}
	page := &typeset.Page{Width: 200, Height: 200, Content: []typeset.Fragment{txt}}
	out := write(t, &typeset.Document{Pages: []*typeset.Page{page}})
	content := inflated(t, out)
	for _, op := range []string{"3 Tr", "0 Tr\nET"} {
		if !bytes.Contains(content, []byte(op)) {
			t.Errorf("content lacks %q:\n%s", op, content)
		}
	}
	if bytes.Contains(content, []byte(" rg")) {
		t.Errorf("invisible run sets a colour:\n%s", content)
	}
	r := open(t, out)
	if n := inkIn(render(t, r, 1), 0, 0, 200, 200); n != 0 {
		t.Errorf("invisible run paints %d pixels, want none", n)
	}
	text, err := r.ExtractText(context.Background(), 1, pdf.WithInvisibleText())
	if err != nil || !strings.Contains(text, "Hi") {
		t.Errorf("ExtractText = %q, %v, want the run's text", text, err)
	}
	stroked := *txt
	stroked.Stroke = 1
	doc := &typeset.Document{Pages: []*typeset.Page{{Width: 200, Height: 200, Content: []typeset.Fragment{&stroked}}}}
	if err := doc.Validate(context.Background()); !errors.Is(err, typeset.ErrInvalidText) {
		t.Errorf("Validate of a stroked invisible run = %v, want ErrInvalidText", err)
	}
}

// TestWriteUprightRun turns each glyph of an upright run a quarter turn
// counter-clockwise about its origin (ISO 32000-1, 9.4.2): a glyph of a
// vertical line set upright (CSS Writing Modes 4, 5.1) reaches up and left
// of its origin. The run is a piece of a column, written in the vertical
// writing mode of its font (9.7.4.3): one Type 0 font over the same
// descendant with the Identity-V encoding, one text matrix at the first
// glyph's vertical origin, the next glyph where the default advance of one
// em leaves the pen; a combined run of the same glyphs is written in the
// horizontal mode, a text matrix a glyph, and paints the same ink.
func TestWriteUprightRun(t *testing.T) {
	t.Parallel()
	column := func(combined bool) ([]byte, []byte) {
		txt := run(t, sans, 40, typeset.Point{X: 100, Y: 100}, "HH")
		txt.Glyphs[1].X = 40
		txt.SetGlyphY(1, 0)
		txt.Upright, txt.Combined = true, combined
		page := &typeset.Page{Width: 200, Height: 200, Content: []typeset.Fragment{txt}}
		out := write(t, &typeset.Document{Pages: []*typeset.Page{page}})
		return out, inflated(t, out)
	}
	out, content := column(false)
	// The vertical origin: 0.88 em above the horizontal one, 100 - 35.2,
	// and half the glyph's width, 0.5 em, across it, 100 - 10.
	if !bytes.Contains(content, []byte("0 -40 -40 0 64.8 90 Tm")) || bytes.Count(content, []byte(" Tm")) != 1 {
		t.Errorf("content does not set the column once at its vertical origin:\n%s", content)
	}
	if !bytes.Contains(objects(t, out), []byte("/Identity-V")) || !bytes.Contains(objects(t, out), []byte("/Identity-H")) {
		t.Error("the face is not written in both writing modes")
	}
	combinedOut, combinedContent := column(true)
	if bytes.Contains(objects(t, combinedOut), []byte("/Identity-V")) || bytes.Count(combinedContent, []byte(" Tm")) != 2 {
		t.Errorf("combined run not written a glyph a matrix in the horizontal mode:\n%s", combinedContent)
	}
	img, combinedImg := render(t, open(t, out), 1), render(t, open(t, combinedOut), 1)
	if n := inkIn(img, 60, 60, 100, 100); n == 0 {
		t.Error("no ink up and left of the first glyph's origin")
	}
	if n := inkIn(img, 0, 101, 200, 200); n != 0 {
		t.Errorf("%d pixels of ink below the origins", n)
	}
	for y := 0; y < 200; y++ {
		for x := 0; x < 200; x++ {
			if dark(img.At(x, y)) != dark(combinedImg.At(x, y)) {
				t.Fatalf("the column's ink differs from the glyphs set one by one at (%d, %d)", x, y)
			}
		}
	}
}

// TestWriteColumnReadsAsLine writes a column of upright glyphs as a page
// turned a quarter turn lays it out (CSS Writing Modes 4, 7.3) and reads
// it back as one line, the glyphs in order: a glyph off the default
// advance takes a TJ adjustment, one across the column's axis a text
// matrix of its own.
func TestWriteColumnReadsAsLine(t *testing.T) {
	t.Parallel()
	txt := run(t, sans, 20, typeset.Point{X: 10, Y: 100}, "ABCD")
	// The glyphs are 0.5, 0.55, 0.6 and 0.65 em wide: each is set half its
	// width across from the column's axis, as a shaper centres it.
	for i := range txt.Glyphs {
		txt.Glyphs[i].X = float64(i * 20)
		txt.SetGlyphY(i, 5+float64(i)/2)
	}
	txt.Glyphs[2].X++
	txt.Glyphs[3].X++
	txt.SetGlyphY(3, txt.GlyphY(3)+1)
	txt.Upright = true
	turned := &typeset.Group{Transform: typeset.Matrix{A: 0, B: 1, C: -1, D: 0, E: 200, F: 0}, Content: []typeset.Fragment{txt}}
	out := write(t, &typeset.Document{Pages: []*typeset.Page{{Width: 200, Height: 200, Content: []typeset.Fragment{turned}}}})
	content := inflated(t, out)
	if !bytes.Contains(content, []byte("> 50 <")) || bytes.Count(content, []byte(" Tm")) != 2 {
		t.Errorf("content does not move the third glyph down by 1 point and set the fourth apart:\n%s", content)
	}
	text, err := open(t, out).ExtractText(context.Background(), 1)
	if err != nil || strings.TrimSpace(text) != "ABCD" {
		t.Errorf("ExtractText = %q, %v, want the column as one line", text, err)
	}
}

// TestWriteStackedColumn writes a column whose glyphs step down by more
// than an em, as stacked letters are set: each code takes that advance in
// a W2 entry of the descendant (ISO 32000-1, 9.7.4.3), so the column needs
// no adjustment and reads back as one word with no gap in it.
func TestWriteStackedColumn(t *testing.T) {
	t.Parallel()
	txt := run(t, sans, 20, typeset.Point{X: 10, Y: 100}, "ABAB")
	for i := range txt.Glyphs {
		txt.Glyphs[i].X = float64(i) * 28.4
		txt.SetGlyphY(i, 5+float64(i%2)/2)
	}
	txt.Upright = true
	turned := &typeset.Group{Transform: typeset.Matrix{A: 0, B: 1, C: -1, D: 0, E: 200, F: 0}, Content: []typeset.Fragment{txt}}
	out := write(t, &typeset.Document{Pages: []*typeset.Page{{Width: 200, Height: 200, Content: []typeset.Fragment{turned}}}})
	content := inflated(t, out)
	if !bytes.Contains(content, []byte("[<00010002> <00010002>] TJ")) && !bytes.Contains(content, []byte("[<0001000200010002>] TJ")) {
		t.Errorf("content adjusts the stacked column:\n%s", content)
	}
	if !bytes.Contains(objects(t, out), []byte("/W2 [1 [-1420 250 880] 2 [-1420 275 880]]")) {
		t.Errorf("no W2 entry of 1.42 em for each code")
	}
	text, err := open(t, out).ExtractText(context.Background(), 1)
	if err != nil || strings.TrimSpace(text) != "ABAB" {
		t.Errorf("ExtractText = %q, %v, want one word", text, err)
	}
}

// TestWriteColumnsShareAdvances writes on one page a column whose glyphs
// step down by an em and a stacked one of the same codes, in both orders:
// one W2 entry serves every column a code stands in (ISO 32000-1,
// 9.7.4.3), so the code keeps the advance the first column gave it and the
// other column moves its glyphs by the difference, each column drawing
// its glyphs where it set them.
//
// # Corpus evidence
//
//   - litho/pptx: text-vertical sets an eaVert body before a wordArtVert
//     one, of the same characters: the stacked advance written for every
//     code drew the eaVert column's ideographs 1.64 em apart, overlapping
//     the text after them.
func TestWriteColumnsShareAdvances(t *testing.T) {
	t.Parallel()
	column := func(x, step float64) *typeset.Text {
		txt := run(t, sans, 20, typeset.Point{X: x, Y: 100}, "AB")
		for i := range txt.Glyphs {
			txt.Glyphs[i].X = float64(i) * step
			txt.SetGlyphY(i, 5+float64(i)/2)
		}
		txt.Upright = true
		return txt
	}
	for _, stackedFirst := range []bool{false, true} {
		em, stacked := column(10, 20), column(110, 28.4)
		first, second := em, stacked
		adj := "> 420 <"
		if stackedFirst {
			first, second = stacked, em
			adj = "> -420 <"
		}
		turned := &typeset.Group{Transform: typeset.Matrix{A: 0, B: 1, C: -1, D: 0, E: 200, F: 0}, Content: []typeset.Fragment{first, second}}
		out := write(t, &typeset.Document{Pages: []*typeset.Page{{Width: 200, Height: 200, Content: []typeset.Fragment{turned}}}})
		content := inflated(t, out)
		if !bytes.Contains(content, []byte(adj)) || bytes.Count(content, []byte(" Tm")) != 2 {
			t.Errorf("stacked first %v: the second column does not move its glyph by the difference (%s):\n%s", stackedFirst, adj, content)
		}
		if w2 := bytes.Contains(objects(t, out), []byte("/W2")); w2 != stackedFirst {
			t.Errorf("stacked first %v: W2 written %v, want only when the stacked column sets the codes", stackedFirst, w2)
		}
	}
}

// TestWriteMirroredRun reflects the glyphs of a mirrored run across its
// baseline: the y components of its text matrix are negated, so a glyph
// reaches below its origin.
func TestWriteMirroredRun(t *testing.T) {
	t.Parallel()
	txt := run(t, sans, 40, typeset.Point{X: 50, Y: 100}, "H")
	txt.Mirror = true
	page := &typeset.Page{Width: 200, Height: 200, Content: []typeset.Fragment{txt}}
	out := write(t, &typeset.Document{Pages: []*typeset.Page{page}})
	if content := inflated(t, out); !bytes.Contains(content, []byte("40 0 0 40 50 100 Tm")) {
		t.Errorf("content lacks the mirrored text matrix:\n%s", content)
	}
	img := render(t, open(t, out), 1)
	if n := inkIn(img, 0, 0, 200, 99); n != 0 {
		t.Errorf("%d pixels of ink above the origin", n)
	}
	if n := inkIn(img, 50, 101, 100, 140); n == 0 {
		t.Error("no ink below the origin")
	}
}

// TestWriteSyntheticBoldAndItalic draws a glyph stroked and skewed, as a
// converter synthesises bold and italic, and checks the operators and the
// ink: the stroke widens the glyph, the skew moves its top right.
func TestWriteSyntheticBoldAndItalic(t *testing.T) {
	t.Parallel()
	plain := run(t, sans, 40, typeset.Point{X: 50, Y: 100}, "H")
	bold := run(t, sans, 40, typeset.Point{X: 50, Y: 100}, "H")
	bold.Stroke = 4
	italic := run(t, sans, 40, typeset.Point{X: 50, Y: 100}, "H")
	italic.Skew = 0.25
	ink := func(txt *typeset.Text) (image.Image, []byte) {
		page := &typeset.Page{Width: 200, Height: 200, Content: []typeset.Fragment{txt}}
		out := write(t, &typeset.Document{Pages: []*typeset.Page{page}})
		return render(t, open(t, out), 1), inflated(t, out)
	}
	plainImg, plainContent := ink(plain)
	boldImg, boldContent := ink(bold)
	italicImg, italicContent := ink(italic)
	if bytes.Contains(plainContent, []byte(" Tr")) || !bytes.Contains(plainContent, []byte("40 0 0 -40 50 100 Tm")) {
		t.Errorf("plain run content:\n%s", plainContent)
	}
	for _, op := range []string{"4 w", "2 Tr", "0 Tr\nET"} {
		if !bytes.Contains(boldContent, []byte(op)) {
			t.Errorf("bold run content lacks %q:\n%s", op, boldContent)
		}
	}
	if !bytes.Contains(italicContent, []byte("40 0 10 -40 50 100 Tm")) {
		t.Errorf("italic run content:\n%s", italicContent)
	}
	if p, b := inkIn(plainImg, 0, 0, 200, 200), inkIn(boldImg, 0, 0, 200, 200); b <= p {
		t.Errorf("bold ink %d, plain %d: want more", b, p)
	}
	// The glyph is 20 points tall: skewed by 0.25, its top moves 5 points
	// right of its bottom.
	left := func(img image.Image, y int) int {
		for x := range 200 {
			if dark(img.At(x, y)) {
				return x
			}
		}
		return -1
	}
	if top, bottom := left(italicImg, 82), left(italicImg, 98); top-bottom < 3 {
		t.Errorf("skewed glyph starts at %d on top, %d at the bottom: want the top right", top, bottom)
	}
	if top, bottom := left(plainImg, 82), left(plainImg, 98); top != bottom {
		t.Errorf("upright glyph starts at %d on top, %d at the bottom", top, bottom)
	}
}

// TestWriteTextOutline strokes a run's glyph outlines with a pen of its own
// (ISO 32000-1, 9.3.6): fill then stroke in mode 2, its colour, width,
// join and miter limit set and the dash cleared; stroke alone in mode 1
// when the fill is transparent; one text object, so the text extracts
// once; and the ink of the stroked glyph spreading past the filled one.
func TestWriteTextOutline(t *testing.T) {
	t.Parallel()
	red := typeset.Color{R: 1, A: 1}
	plain := run(t, sans, 40, typeset.Point{X: 50, Y: 100}, "H")
	outlined := run(t, sans, 40, typeset.Point{X: 50, Y: 100}, "H")
	outlined.Outline = &typeset.Stroke{Color: typeset.Color{A: 1}, Width: 6, Join: typeset.MiterJoin, Miter: 4}
	hollow := run(t, sans, 40, typeset.Point{X: 50, Y: 100}, "H")
	hollow.Color = typeset.Color{}
	hollow.Outline = &typeset.Stroke{Color: red, Width: 2}
	write1 := func(txt *typeset.Text) (image.Image, []byte, *pdf.Reader) {
		page := &typeset.Page{Width: 200, Height: 200, Content: []typeset.Fragment{txt}}
		out := write(t, &typeset.Document{Pages: []*typeset.Page{page}})
		r := open(t, out)
		return render(t, r, 1), inflated(t, out), r
	}
	plainImg, _, _ := write1(plain)
	img, content, r := write1(outlined)
	for _, op := range []string{"0 0 0 RG", "6 w 0 j 4 M [] 0 d", "2 Tr", "0 Tr\nET"} {
		if !bytes.Contains(content, []byte(op)) {
			t.Errorf("outlined run content lacks %q:\n%s", op, content)
		}
	}
	if n := bytes.Count(content, []byte("BT")); n != 1 {
		t.Errorf("outlined run writes %d text objects, want 1", n)
	}
	if got, err := r.ExtractText(t.Context(), 1); err != nil || strings.TrimSpace(got) != "H" {
		t.Errorf("text %q (%v), want H once", got, err)
	}
	if p, o := inkIn(plainImg, 0, 0, 200, 200), inkIn(img, 0, 0, 200, 200); o <= p {
		t.Errorf("outlined ink %d, plain %d: want more", o, p)
	}
	_, hollowContent, _ := write1(hollow)
	if !bytes.Contains(hollowContent, []byte("1 Tr")) || bytes.Contains(hollowContent, []byte(" rg")) {
		t.Errorf("hollow run content:\n%s", hollowContent)
	}
}

func TestWritePageBoxes(t *testing.T) {
	page := &typeset.Page{Width: 100, Height: 200, TrimBox: &typeset.Rect{X: 10, Y: 20, Width: 80, Height: 160}, BleedBox: &typeset.Rect{Width: 100, Height: 200}}
	r := open(t, write(t, &typeset.Document{Pages: []*typeset.Page{page}}))
	p, err := r.Page(context.Background(), 1)
	if err != nil {
		t.Fatalf("Page: %v", err)
	}
	if want := [4]float64{10, 20, 90, 180}; p.TrimBox != want {
		t.Errorf("TrimBox = %v, want %v", p.TrimBox, want)
	}
	if want := [4]float64{0, 0, 100, 200}; p.BleedBox != want {
		t.Errorf("BleedBox = %v, want %v", p.BleedBox, want)
	}
}

// TestWriteHorizontalScaling writes a run with a horizontal scale under
// Tz (ISO 32000-1, 9.3.4): its unscaled positions land scaled, extraction
// reads the scaled advances, and the glyphs draw narrower or wider.
func TestWriteHorizontalScaling(t *testing.T) {
	t.Parallel()
	f, err := embed.Load(t.Context(), sans.Program)
	if err != nil {
		t.Fatalf("embed.Load: %v", err)
	}
	for _, hs := range []float64{0.5, 2} {
		t.Run(fmt.Sprint(hs), func(t *testing.T) {
			t.Parallel()
			txt := run(t, sans, 20, typeset.Point{X: 40, Y: 100}, "HHAB")
			txt.Glyphs[2].X += 3
			txt.HScale = hs
			page := &typeset.Page{Width: 400, Height: 200, Content: []typeset.Fragment{txt, run(t, sans, 20, typeset.Point{X: 40, Y: 150}, "H")}}
			out := write(t, &typeset.Document{Pages: []*typeset.Page{page}})
			content := inflated(t, out)
			if !bytes.Contains(content, []byte(fmt.Sprintf("BT\n/F1 1 Tf\n%g Tz\n", hs*100))) || !bytes.Contains(content, []byte("100 Tz\nET")) {
				t.Errorf("content lacks the scaling or its reset:\n%s", content)
			}
			r := open(t, out)
			elems, err := r.ExtractTextElements(context.Background(), 1)
			if err != nil {
				t.Fatalf("ExtractTextElements: %v", err)
			}
			next := 0
			for _, e := range elems {
				if e.Y < page.Height-110 {
					break
				}
				g := txt.Glyphs[next]
				if wantX := txt.Origin.X + g.X*hs; math.Abs(e.X-wantX) > 0.5 {
					t.Errorf("element %q at x %.3f, want %.3f", e.Text, e.X, wantX)
				}
				next += len([]rune(e.Text))
			}
			if next != len(txt.Glyphs) {
				t.Errorf("%d glyphs extracted, want %d", next, len(txt.Glyphs))
			}
			img := render(t, r, 1)
			w, _ := f.Width(txt.Glyphs[0].GID)
			natural := float64(w) * 20 / 1000
			// The second H starts where the first, scaled, ends.
			if n := inkIn(img, int(40+natural*hs)+1, 91, int(40+natural*hs)+2, 99); n == 0 && hs < 1 {
				t.Errorf("no ink where the scaled second H starts")
			}
			if n := inkIn(img, int(40+natural)+1, 141, int(40+natural)+3, 149); n != 0 {
				t.Errorf("the unscaled run after the scaled one is not at its width: ink past its H")
			}
		})
	}
}
