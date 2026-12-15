package layout

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// vec returns a vector picture of natural size w by h px that paints its
// left half red and its right half blue, changed by mods.
func vec(w, h float64, mods ...func(*Picture)) *Picture {
	p := &Picture{Width: px(w), Height: px(h), Vector: func(_ context.Context, r typeset.Rect) []typeset.Fragment {
		half := r.Width / 2
		return []typeset.Fragment{&typeset.Group{Opacity: 1, Content: []typeset.Fragment{
			&typeset.Path{Ops: rectOps(typeset.Rect{X: r.X, Y: r.Y, Width: half, Height: r.Height}), Fill: &typeset.Fill{Color: typeset.Color{R: 1, A: 1}}},
			&typeset.Path{Ops: rectOps(typeset.Rect{X: r.X + half, Y: r.Y, Width: half, Height: r.Height}), Fill: &typeset.Fill{Color: typeset.Color{B: 1, A: 1}}},
		}}}
	}}
	for _, m := range mods {
		m(p)
	}
	return p
}

func noSize(p *Picture) { p.NoNaturalWidth, p.NoNaturalHeight = true, true }

func TestVector_Draws(t *testing.T) {
	root := doc(&Node{Kind: Replaced, Style: sty(margin(1)), Picture: vec(4, 2)})
	assertPixels(t, run(t, root, page(6, 4)), 1, `
		______
		_RRBB_
		_RRBB_
		______`)
}

func TestVector_Sizing(t *testing.T) {
	tests := []struct {
		name string
		pic  *Picture
		mods []func(*css.Style)
		want [2]float64
	}{
		{"natural", vec(40, 20), nil, [2]float64{40, 20}},
		{"ratio only fills the containing block", vec(300, 75, noSize), nil, [2]float64{100, 25}},
		{"ratio only with a height", vec(300, 75, noSize), []func(*css.Style){height(10)}, [2]float64{40, 10}},
		{"no size no ratio", vec(300, 150, noSize, func(p *Picture) { p.NoRatio = true }), nil, [2]float64{300, 150}},
		{"no ratio with a width", vec(300, 150, noSize, func(p *Picture) { p.NoRatio = true }), []func(*css.Style){width(50)}, [2]float64{50, 150}},
		{"width only", vec(40, 150, func(p *Picture) { p.NoNaturalHeight, p.NoRatio = true, true }), nil, [2]float64{40, 150}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rb := boxes(t, doc(&Node{Kind: Replaced, Style: sty(tt.mods...), Picture: tt.pic}), page(100, 400))
			b := kid(t, rb, 0, 0)
			if got := [2]float64{b.w / css.Pt, b.h / css.Pt}; !near(got[0], tt.want[0]) || !near(got[1], tt.want[1]) {
				t.Errorf("size %v, want %v", got, tt.want)
			}
		})
	}
}

func TestVector_RatioOnlyShrinksToZero(t *testing.T) {
	// In a shrink-to-fit container a picture without natural size takes
	// no width, as Chromium sizes it.
	pic := &Node{Kind: Replaced, Style: sty(), Picture: vec(300, 75, noSize)}
	rb := boxes(t, doc(el(sty(float(css.FloatLeft)), pic)), page(100, 100))
	if b := kid(t, rb, 0, 0); b.borderW() != 0 {
		t.Errorf("float %v wide, want 0", b.borderW()/css.Pt)
	}
}

func TestVector_ObjectFit(t *testing.T) {
	contain := func(s *css.Style) { s.ObjectFit = css.FitContain }
	root := doc(&Node{Kind: Replaced, Style: sty(width(4), height(4), contain), Picture: vec(4, 2)})
	assertPixels(t, run(t, root, page(4, 4)), 1, `
		____
		RRBB
		RRBB
		____`)
}

func TestVector_Background(t *testing.T) {
	loader := func(_ context.Context, _ string) (*Picture, error) { return vec(2, 1), nil }
	root := doc(el(sty(width(6), height(2), func(s *css.Style) { s.BackgroundImage = "i.svg" })))
	res, err := Layout(context.Background(), root, ahem(t), Options{Page: page(6, 2), Image: loader})
	if err != nil {
		t.Fatal(err)
	}
	assertPixels(t, res, 1, "RBRBRB\nRBRBRB")
}

func TestVector_BackgroundWithoutSizeCovers(t *testing.T) {
	loader := func(_ context.Context, _ string) (*Picture, error) {
		return vec(300, 150, noSize, func(p *Picture) { p.NoRatio = true }), nil
	}
	root := doc(el(sty(width(6), height(2), func(s *css.Style) { s.BackgroundImage = "i.svg" })))
	res, err := Layout(context.Background(), root, ahem(t), Options{Page: page(6, 2), Image: loader})
	if err != nil {
		t.Fatal(err)
	}
	assertPixels(t, res, 1, "RRRBBB\nRRRBBB")
}

func TestVector_DeepGroupsLeftOut(t *testing.T) {
	deep := vec(4, 2)
	inner := deep.Vector
	deep.Vector = func(ctx context.Context, r typeset.Rect) []typeset.Fragment {
		f := inner(ctx, r)
		for range MaxVectorDepth + 1 {
			f = []typeset.Fragment{&typeset.Group{Opacity: 1, Content: f}}
		}
		return f
	}
	res := run(t, doc(&Node{Kind: Replaced, Style: sty(), Picture: deep}), page(6, 4))
	for _, pg := range res.Pages {
		if depthOf(pg.Content) > typesetGroupDepth {
			t.Errorf("depth %d", depthOf(pg.Content))
		}
	}
}

// TestPicture_DecorativeIsAnArtifact locks that a picture its node marks
// decorative paints with no structure parent, an artifact (ISO 32000-1,
// 14.8.2.2.2), where another hangs from its element.
func TestPicture_DecorativeIsAnArtifact(t *testing.T) {
	for _, decorative := range []bool{false, true} {
		pic := &Node{Kind: Replaced, Style: sty(), Picture: vec(4, 2), Decorative: decorative}
		res := run(t, doc(role("P", el(sty(), pic))), page(6, 4))
		var parents []*typeset.StructElem
		var walk func([]typeset.Fragment)
		walk = func(fs []typeset.Fragment) {
			for _, f := range fs {
				switch v := f.(type) {
				case *typeset.Path:
					if v.Fill != nil && v.Fill.Color.A > 0 {
						parents = append(parents, v.Parent)
					}
				case *typeset.Group:
					walk(v.Content)
				}
			}
		}
		walk(res.Pages[0].Content)
		if len(parents) != 2 {
			t.Fatalf("decorative %v: %d painted paths, want 2", decorative, len(parents))
		}
		for _, p := range parents {
			if (p == nil) != decorative {
				t.Errorf("decorative %v: a path hangs from %v", decorative, p)
			}
		}
	}
}

// The links of a vector picture land on the page where the picture is
// drawn, cut to the box's content box, each tagged in a Link element of
// its own under the box's element (ISO 14289-1, 7.18.5); a link to a
// fragment resolves against the document's IDs.
func TestVector_LinksArePlacedAndTagged(t *testing.T) {
	pic := vec(4, 2, func(p *Picture) {
		p.Links = func(_ context.Context, r typeset.Rect) []typeset.Link {
			return []typeset.Link{
				{Rect: typeset.Rect{X: r.X + px(1), Y: r.Y, Width: px(10), Height: px(1)}, URI: "https://example.com/a", Contents: "a"},
				{Rect: typeset.Rect{X: r.X, Y: r.Y + px(1), Width: px(1), Height: px(1)}, URI: "#t"},
				{Rect: typeset.Rect{X: r.X + px(20), Y: r.Y, Width: px(1), Height: px(1)}, URI: "https://example.com/out"},
			}
		}
	})
	fig := &Node{Kind: Replaced, Style: sty(func(s *css.Style) { s.Display = css.Block }, margin(1)), Picture: pic, Role: "Figure", Alt: "chart"}
	target := el(sty(), &Node{Kind: Text, Style: sty(), Text: "x"})
	target.ID = "t"
	res := run(t, doc(fig, target), page(20, 20))
	links := res.Pages[0].Links
	if len(links) != 2 {
		t.Fatalf("%d links, want 2: %+v", len(links), links)
	}
	a, frag := links[0], links[1]
	if a.URI != "https://example.com/a" || !near(a.Rect.X, px(2)) || !near(a.Rect.Width, px(3)) || a.Contents != "a" {
		t.Errorf("link %+v, want example.com/a cut to the content box at x 2 px, 3 px wide", a)
	}
	if frag.Dest == nil || frag.URI != "" {
		t.Errorf("link %+v, want a destination in the document", frag)
	}
	for _, l := range links {
		if l.Parent == nil || l.Parent.Role != "Link" {
			t.Fatalf("link %+v not tagged in a Link element", l)
		}
	}
	var figure *typeset.StructElem
	var walk func(*typeset.StructElem)
	walk = func(e *typeset.StructElem) {
		if e.Role == "Figure" {
			figure = e
		}
		for _, k := range e.Kids {
			walk(k)
		}
	}
	walk(res.Structure)
	if figure == nil || len(figure.Kids) != 2 || figure.Kids[0] != a.Parent || figure.Kids[1] != frag.Parent {
		t.Errorf("Figure %+v, want the two Link elements as its kids", figure)
	}
}

// OuterFragments keeps a link to a fragment for the layout around: its
// URI holds the fragment, no ID is looked up, and nothing is warned.
func TestLayout_OuterFragmentsKeepTheFragment(t *testing.T) {
	a := el(sty(), &Node{Kind: Text, Style: sty(), Text: "x"})
	a.Href, a.Role = "#elsewhere", "Link"
	res := runWith(t, doc(a), Options{Page: page(20, 20), OuterFragments: true})
	links := res.Pages[0].Links
	if len(links) != 1 || links[0].URI != "#elsewhere" || links[0].Dest != nil {
		t.Errorf("links %+v, want one to #elsewhere", links)
	}
	if len(res.Warnings) != 0 {
		t.Errorf("warnings %v, want none", res.Warnings)
	}
}

// TestVector_TakesOverTheMakersCharge checks that a vector picture whose
// maker charged its shared fragments is charged once throughout: the
// layout whose display list counts a placement of them takes the maker's
// charge over in place of charging them again, and puts it back when it
// gives the display list back.
func TestVector_TakesOverTheMakersCharge(t *testing.T) {
	frags := make([]typeset.Fragment, 10_000)
	for i := range frags {
		frags[i] = &typeset.Path{Ops: rectOps(typeset.Rect{X: float64(i % 100), Y: float64(i / 100), Width: 1, Height: 1}), Fill: &typeset.Fill{Color: typeset.Color{R: 1, A: 1}}}
	}
	made := typeset.ContentCost(frags)
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	if err := mem.Charge(made, "the picture"); err != nil {
		t.Fatal(err)
	}
	pic := &Picture{Width: px(100), Height: px(100), Held: new(atomic.Int64),
		Vector: func(_ context.Context, r typeset.Rect) []typeset.Fragment {
			return []typeset.Fragment{&typeset.Group{Opacity: 1, Transform: typeset.Matrix{A: r.Width / 100, D: r.Height / 100, E: r.X, F: r.Y}, Content: frags}}
		},
	}
	pic.Held.Store(made)
	res, err := Layout(ctx, doc(&Node{Kind: Replaced, Style: sty(), Picture: pic}), ahem(t), Options{Page: page(200, 200), MaxPages: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer res.Release()
	if peak := mem.Peak(); peak >= 2*made {
		t.Errorf("the layout peaked at %d bytes charged, the picture's %d counted twice", peak, made)
	}
	if got := pic.Held.Load(); got != made {
		t.Errorf("the picture holds %d bytes of its charge after the layout, want its %d back", got, made)
	}
	if got := mem.Held(); got < made {
		t.Errorf("%d bytes stay charged after the layout, under the picture's %d", got, made)
	}
}

// TestVector_ChargesItsCopies checks that a layout charges the copies it
// makes of a picture's shared fragments, which live beside the picture's.
func TestVector_ChargesItsCopies(t *testing.T) {
	frags := make([]typeset.Fragment, 10_000)
	for i := range frags {
		frags[i] = &typeset.Path{Ops: rectOps(typeset.Rect{X: float64(i % 100), Y: float64(i / 100), Width: 1, Height: 1}), Fill: &typeset.Fill{Color: typeset.Color{R: 1, A: 1}}}
	}
	made := typeset.ContentCost(frags)
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	if err := mem.Charge(made, "the picture"); err != nil {
		t.Fatal(err)
	}
	pic := &Picture{Width: px(100), Height: px(100), Held: new(atomic.Int64),
		Vector: func(context.Context, typeset.Rect) []typeset.Fragment { return frags },
	}
	pic.Held.Store(made)
	res, err := Layout(ctx, doc(&Node{Kind: Replaced, Style: sty(), Picture: pic}), ahem(t), Options{Page: page(200, 200), MaxPages: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer res.Release()
	if want := made + adoptedCost(frags); mem.Peak() < want {
		t.Errorf("the layout peaked at %d bytes charged, under the %d the picture and its copies hold", mem.Peak(), want)
	}
}

// TestVector_CopiesALeafOnce checks that a picture's leaves are copied
// once a placement, to hang them from the picture's element and to set
// their place in document order together: a second copy of each would
// double what a picture of many leaves holds.
func TestVector_CopiesALeafOnce(t *testing.T) {
	const leaves = 10_000
	frags := make([]typeset.Fragment, leaves)
	for i := range frags {
		frags[i] = &typeset.Path{Ops: rectOps(typeset.Rect{X: float64(i % 100), Y: float64(i / 100), Width: 1, Height: 1}), Fill: &typeset.Fill{Color: typeset.Color{R: 1, A: 1}}}
	}
	pic := &Picture{Width: px(100), Height: px(100),
		Vector: func(context.Context, typeset.Rect) []typeset.Fragment { return frags },
	}
	fonts := ahem(t)
	var res *Result
	allocs := testing.AllocsPerRun(1, func() {
		var err error
		res, err = Layout(context.Background(), doc(el(sty(), txt(sty(), "a")), &Node{Kind: Replaced, Style: sty(), Picture: pic, Role: "Figure"}), fonts, Options{Page: page(200, 200), MaxPages: 10})
		if err != nil {
			t.Fatal(err)
		}
	})
	defer res.Release()
	if allocs > 1.5*leaves {
		t.Errorf("laying out a picture of %d leaves made %.0f allocations, want about one a leaf", leaves, allocs)
	}
	var seen int
	var walk func(fs []typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Group:
				walk(v.Content)
			case *typeset.Path:
				if v.Parent != nil && v.Parent.Role == "Figure" {
					seen++
					if v.Order == 0 {
						t.Fatal("a leaf of the picture has no place in document order")
					}
				}
			}
		}
	}
	for _, pg := range res.Pages {
		walk(pg.Content)
	}
	if seen != leaves {
		t.Errorf("%d leaves hang from the figure, want %d", seen, leaves)
	}
}
