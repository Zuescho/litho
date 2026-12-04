package css

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestGCPM_Properties(t *testing.T) {
	t.Parallel()
	tests := []struct {
		decls string
		check func(*Style) bool
	}{
		{`position: running(header)`, func(s *Style) bool { return s.Running == "header" && s.Position == Static }},
		{`position: running(header); position: absolute`, func(s *Style) bool { return s.Running == "" && s.Position == Absolute }},
		{`position: running()`, func(s *Style) bool { return s.Running == "" && s.Position == Static }},
		{`position: note(side)`, func(s *Style) bool { return s.Note == "side" && s.Running == "" && s.Position == Static }},
		{`position: note(side); position: relative`, func(s *Style) bool { return s.Note == "" && s.Position == Relative }},
		{`position: note(a b)`, func(s *Style) bool { return s.Note == "" && s.Position == Static }},
		{`float: footnote`, func(s *Style) bool { return s.Footnote && s.Float == FloatNone }},
		{`float: footnote; float: left`, func(s *Style) bool { return !s.Footnote && s.Float == FloatLeft }},
		{`footnote-display: inline; footnote-policy: line`, func(s *Style) bool {
			return s.FootnoteDisplay == FootnoteInline && s.FootnotePolicy == PolicyLine
		}},
		{`footnote-display: compact; footnote-policy: block`, func(s *Style) bool {
			return s.FootnoteDisplay == FootnoteCompact && s.FootnotePolicy == PolicyBlock
		}},
		{`string-set: title content(), page "p" counter(page) content(before) attr(x)`, func(s *Style) bool {
			return reflect.DeepEqual(s.StringSet, []NamedString{
				{Name: "title", Items: []ContentItem{{Kind: ItemContent, Text: "text"}}},
				{Name: "page", Items: []ContentItem{{Kind: ItemString, Text: "p"}, {Kind: ItemCounter, Text: "page", Style: Decimal}, {Kind: ItemContent, Text: "before"}, {Kind: ItemAttr, Text: "x"}}},
			})
		}},
		{`string-set: none`, func(s *Style) bool { return s.StringSet == nil }},
		{`string-set: title content(bogus)`, func(s *Style) bool { return s.StringSet == nil }},
		{`string-set: title`, func(s *Style) bool { return s.StringSet == nil }},
		{`string-set: title url(a.png)`, func(s *Style) bool { return s.StringSet == nil }},
	}
	for _, tt := range tests {
		if st := styleOf(t, tt.decls); !tt.check(st) {
			t.Errorf("%s: Running %q Position %v Footnote %v StringSet %+v", tt.decls, st.Running, st.Position, st.Footnote, st.StringSet)
		}
	}
}

func TestGCPM_UsedBleed(t *testing.T) {
	t.Parallel()
	tests := []struct {
		ps   PageStyle
		want float64
	}{
		{PageStyle{}, 0},
		{PageStyle{Marks: MarksCross}, 0},
		{PageStyle{Marks: MarksCrop}, 6},
		{PageStyle{Marks: MarksCrop, Bleed: Pts(2)}, 2},
		{PageStyle{Bleed: Pts(3)}, 3},
	}
	for _, tt := range tests {
		if got := tt.ps.UsedBleed(); got != tt.want {
			t.Errorf("%+v: %v, want %v", tt.ps, got, tt.want)
		}
	}
}

func TestGCPM_PageBleedAndMarks(t *testing.T) {
	t.Parallel()
	tests := []struct {
		css   string
		bleed Dimension
		marks Marks
		fixed bool
	}{
		{`@page { bleed: 3pt; marks: crop cross }`, Pts(3), MarksCrop | MarksCross, false},
		{`@page { marks: cross crop; marks: none }`, Dimension{}, 0, false},
		{`@page { bleed: auto; marks: crop crop }`, Dimension{Kind: Auto}, 0, false},
		{`@page { bleed: 1px 2px; background: red fixed }`, Dimension{}, 0, true},
		{`@page { bleed: 50%; background-attachment: fixed }`, Dimension{}, 0, true},
	}
	for _, tt := range tests {
		r := NewResolver(a4, []Sheet{{Sheet: mustParse(t, tt.css), Origin: Author}})
		ps := r.pageOf(t, PageSelector{First: true, Right: true})
		fixed := ps.Background != nil && ps.Background.BackgroundAttachment == AttachFixed
		if ps.Bleed != tt.bleed || ps.Marks != tt.marks || fixed != tt.fixed {
			t.Errorf("%s: bleed %+v marks %v fixed %v", tt.css, ps.Bleed, ps.Marks, fixed)
		}
	}
}

func TestNesting_AmpersandRules(t *testing.T) {
	t.Parallel()
	tests := []struct {
		sheet string
		want  Color
	}{
		{`div.f { color: blue; &.f { color: lime } }`, Color{G: 1, A: 1}},
		{`div, p { color: blue; & + p { color: lime } }`, Color{B: 1, A: 1}},
		{`.f { color: blue; &.g { color: red } }`, Color{B: 1, A: 1}},
		{`.f { & { &.f { color: lime } } }`, Color{G: 1, A: 1}},
		{`.f { color: blue; &:bogus { color: lime } color: red }`, Color{R: 1, A: 1}},
	}
	for _, tt := range tests {
		c := compute(t, `<div class=f id=t>x</div>`, tt.sheet)
		if got := c.of("t").Color; got != tt.want {
			t.Errorf("%s: color %+v, want %+v", tt.sheet, got, tt.want)
		}
	}
}

func TestPage_AreaWidthAndHeight(t *testing.T) {
	t.Parallel()
	r := NewResolver(a4, []Sheet{{Sheet: mustParse(t, `@page { width: 200px; height: auto } @page :first { height: 30pt; width: -1px }`), Origin: Author}})
	ps := r.pageOf(t, PageSelector{First: true, Right: true})
	if ps.AreaWidth != Pts(150) || ps.AreaHeight != Pts(30) {
		t.Errorf("area %+v by %+v", ps.AreaWidth, ps.AreaHeight)
	}
}

func TestResolver_TargetUse(t *testing.T) {
	t.Parallel()
	u := resolverOf(t, `a::after { content: target-counter(attr(href), page) target-counters(attr(href), section, ".") }
		b::before { content: target-text("#x") }
		@page { @bottom-center { content: target-counter("#end", chapter) } }`).TargetUse()
	if !u.Any || !reflect.DeepEqual(u.Counters, []string{"chapter", "section"}) {
		t.Errorf("TargetUse %+v, want any and chapter, section", u)
	}
	if u := resolverOf(t, `a::after { content: counter(x) }`).TargetUse(); u.Any || u.Counters != nil {
		t.Errorf("TargetUse %+v without a cross-reference", u)
	}
}

func TestStringSet_RefusesCrossReferences(t *testing.T) {
	t.Parallel()
	ds := ParseDeclarations(`string-set: t target-text("#x")`, ParseOptions{})
	if len(ds) != 1 || len(ds[0].entries) != 0 {
		t.Errorf("string-set with target-text() parsed as %+v, want invalid", ds)
	}
}

func TestBookmarkProperties(t *testing.T) {
	t.Parallel()
	c := compute(t, `<h2 id=h>x</h2><div id=a>y</div><h1 id=b>z</h1><p id=c>w</p>`,
		`#a { bookmark-level: 3; bookmark-label: "Note " attr(id) content(before); bookmark-state: closed }
		 #b { bookmark-level: none; bookmark-label: content(text) }
		 #c { bookmark-level: 0; bookmark-state: shut }`)
	if h := c.of("h"); h.BookmarkLevel != 2 || h.BookmarkLabel != nil || h.BookmarkClosed {
		t.Errorf("h2: level %d label %+v closed %v, want 2 from the user agent sheet", h.BookmarkLevel, h.BookmarkLabel, h.BookmarkClosed)
	}
	a := c.of("a")
	want := []ContentItem{{Kind: ItemString, Text: "Note "}, {Kind: ItemAttr, Text: "id"}, {Kind: ItemContent, Text: "before"}}
	if a.BookmarkLevel != 3 || !reflect.DeepEqual(a.BookmarkLabel, want) || !a.BookmarkClosed {
		t.Errorf("div: level %d label %+v closed %v", a.BookmarkLevel, a.BookmarkLabel, a.BookmarkClosed)
	}
	if b := c.of("b"); b.BookmarkLevel != 0 || b.BookmarkLabel != nil {
		t.Errorf("h1 with none: level %d label %+v", b.BookmarkLevel, b.BookmarkLabel)
	}
	if p := c.of("c"); p.BookmarkLevel != 0 || p.BookmarkClosed {
		t.Errorf("invalid values kept: %+v", p.BookmarkLevel)
	}
}

// TestCompute_FootnotePseudosOnNotesAlone computes the pseudo-elements of
// footnotes and notes on the elements that are footnotes or notes alone:
// a run of spans each of its own colour holds one style a span, where the
// user agent's rules for the four pseudo-elements gave each span four
// styles more.
func TestCompute_FootnotePseudosOnNotesAlone(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><p><span id=f style="float: footnote">note</span><span id=n style="position: note(side)">n</span>`)
	for i := range 1000 {
		fmt.Fprintf(&b, `<span style="color: #%06x">w%d </span>`, i*7919%0xffffff, i)
	}
	root := parseHTML(t, b.String())
	r := NewResolver(a4, []Sheet{{Sheet: HTMLUserAgent(), Origin: UserAgent}})
	c, err := r.Compute(context.Background(), root, ComputeOptions{Hints: HTMLHints})
	if err != nil {
		t.Fatal(err)
	}
	if n := c.table.Len(); n > 1100 {
		t.Errorf("%d styles for 1,000 spans of a colour each", n)
	}
	f, n := byID(root, "f"), byID(root, "n")
	if c.Pseudo(f, PseudoFootnoteCall) == nil || c.Pseudo(f, PseudoFootnoteMarker) == nil {
		t.Error("the footnote has no ::footnote-call or ::footnote-marker")
	}
	if c.Pseudo(n, PseudoNoteCall) == nil || c.Pseudo(n, PseudoNoteMarker) == nil {
		t.Error("the note has no ::note-call or ::note-marker")
	}
	if c.Pseudo(f.Parent, PseudoFootnoteCall) != nil || c.Pseudo(f.Parent, PseudoNoteCall) != nil {
		t.Error("a paragraph has the pseudo-elements of a footnote or a note")
	}
}
