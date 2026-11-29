package layout

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// call returns a footnote call drawing label in red whose body is a block
// of text in blue.
func call(label, body string) *Node {
	cs := inlineSty(font(2), fg(red))
	bs := sty(font(2), fg(blue))
	n := el(cs, txt(cs, label))
	n.Footnote = el(bs, txt(bs, body))
	return n
}

func TestFootnote_Draw(t *testing.T) {
	t.Parallel()
	red2 := sty(font(2), fg(red))
	area := sty(font(2), func(s *css.Style) { s.MaxHeight = css.Pts(px(2)) })
	tests := []struct {
		name string
		root *Node
		pb   PageBox
		want string
	}{
		{"area at the bottom", doc(el(red2, txt(red2, "X"), call("X", "XX"))), PageBox{Width: px(6), Height: px(6)}, `
			RRRR__
			RRRR__
			______
			______
			BBBB__
			BBBB__`},
		{"the page shrinks for the area", doc(el(red2, txt(red2, "X"), call("X", "XX")), el(red2, txt(red2, "XX")), el(red2, txt(red2, "X"))), PageBox{Width: px(6), Height: px(6)}, `
			RRRR__
			RRRR__
			RRRR__
			RRRR__
			BBBB__
			BBBB__
			RR____
			RR____
			______
			______
			______
			______`},
		{"max-height moves a body on", doc(el(red2, call("X", "X"), call("X", "XX"))), PageBox{Width: px(6), Height: px(4), Footnote: area}, `
			RRRR__
			RRRR__
			BB____
			BB____
			______
			______
			BBBB__
			BBBB__`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res := run(t, tt.root, tt.pb)
			var rows string
			for i := range res.Pages {
				rows += "\n" + strings.Join(grid(render(t, res, i+1)), "\n")
			}
			if want := normalize(tt.want); rows[1:] != want {
				t.Errorf("pixels:\n%s\nwant:\n%s", rows[1:], want)
			}
		})
	}
}

// normalize returns the rows of a pixel grid literal, trimmed, one a line.
func normalize(want string) string {
	var rows []string
	for l := range strings.SplitSeq(want, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			rows = append(rows, l)
		}
	}
	return strings.Join(rows, "\n")
}

func TestFootnote_OffTheCutsFollowsTheFlow(t *testing.T) {
	t.Parallel()
	red2 := sty(font(2), fg(red))
	ib := sty(font(2), fg(red), display(css.InlineBlock))
	root := doc(el(red2, txt(red2, "X"), el(ib, call("X", "XX"))))
	assertPixels(t, run(t, root, PageBox{Width: px(6), Height: px(4)}), 2, `
		______
		______
		BBBB__
		BBBB__`)
}

func TestFootnote_InColumns(t *testing.T) {
	t.Parallel()
	// Three columns of one line each, the call in the third: its body
	// takes the bottom of the call's page, which leaves the columns one
	// line, and the rest balances on the next page.
	red2 := sty(font(2), fg(red))
	mc := sty(font(2), fg(red), func(s *css.Style) {
		s.Columns.Count, s.ColumnGap = 3, css.Pts(px(1))
	})
	root := doc(el(mc, txt(red2, "XX XX X"), call("X", "XXXX"), txt(red2, " XX XX")))
	res := run(t, root, PageBox{Width: px(14), Height: px(5)})
	var rows string
	for i := range res.Pages {
		rows += "\n" + strings.Join(grid(render(t, res, i+1)), "\n")
	}
	want := normalize(`
		RRRR_RRRR_RRRR
		RRRR_RRRR_RRRR
		______________
		BBBBBBBB______
		BBBBBBBB______
		RRRR_RRRR_____
		RRRR_RRRR_____
		______________
		______________
		______________`)
	if rows[1:] != want {
		t.Errorf("pixels:\n%s\nwant:\n%s", rows[1:], want)
	}
}

func TestFootnote_TableCellCallGoesToItsPage(t *testing.T) {
	t.Parallel()
	red2 := sty(font(2), fg(red))
	cell := part(css.TableCell, mods(font(2), fg(red)), txt(red2, "X"), call("X", "XX"))
	tests := []struct {
		name string
		root *Node
		want string
	}{
		{"the body joins the call's page", doc(table(nil, tr(nil, cell))), `
			RRRR__
			RRRR__
			______
			______
			BBBB__
			BBBB__`},
		{"the row breaks above the area", doc(el(red2, txt(red2, "X")), table(nil, tr(nil, part(css.TableCell, mods(font(2), fg(red)), txt(red2, "X"), call("X", "XX"), el(red2, txt(red2, "X")))))), `
			RR____
			RR____
			RRRR__
			RRRR__
			BBBB__
			BBBB__
			RR____
			RR____
			______
			______
			______
			______`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res := run(t, tt.root, PageBox{Width: px(6), Height: px(6)})
			var rows string
			for i := range res.Pages {
				rows += "\n" + strings.Join(grid(render(t, res, i+1)), "\n")
			}
			if want := normalize(tt.want); rows[1:] != want {
				t.Errorf("pixels:\n%s\nwant:\n%s", rows[1:], want)
			}
		})
	}
}

func TestFootnote_LinksBetweenCallAndBody(t *testing.T) {
	t.Parallel()
	red2 := sty(font(2), fg(red))
	c := call("X", "")
	c.ID, c.Href = "call", "#note"
	num := el(inlineSty(font(2), fg(blue)), txt(sty(font(2), fg(blue)), "X"))
	num.ID, num.Href = "note", "#call"
	c.Footnote.Children = []*Node{num}
	res := run(t, doc(el(red2, txt(red2, "XX"), c)), PageBox{Width: px(6), Height: px(6)})
	if len(res.Pages) != 1 {
		t.Fatalf("got %d pages, want 1", len(res.Pages))
	}
	d, ok := res.Anchors["note"]
	if !ok || d.Page != 1 || d.Y < px(4)-1e-6 {
		t.Errorf("note anchor = %+v, %v; want page 1 at the area, y >= %v", d, ok, px(4))
	}
	links := res.Pages[0].Links
	if len(links) != 2 {
		t.Fatalf("got %d links, want 2: %+v", len(links), links)
	}
	for _, l := range links {
		if l.Dest == nil || l.Dest.Page != 1 {
			t.Errorf("link %+v: want a destination on page 1", l)
		}
	}
	if y := links[1].Rect.Y; y < px(4)-1e-6 {
		t.Errorf("the body's link sits at y %v, want the footnote area, at %v or below", y, px(4))
	}
}

// TestFootnote_Split breaks a body too tall for the room its call's page
// leaves when the page's separator lets it (FootnoteRule.Split): its first
// lines end that page's area, the rest opens the next page's, and no line
// shows twice.
func TestFootnote_Split(t *testing.T) {
	t.Parallel()
	red2 := sty(font(2), fg(red))
	root := doc(el(red2, txt(red2, "X"), call("X", "XX XX XX")), el(red2, txt(red2, "X")))
	res := run(t, root, PageBox{Width: px(6), Height: px(6), FootnoteRule: &FootnoteRule{Split: true}})
	var rows string
	for i := range res.Pages {
		rows += "\n" + strings.Join(grid(render(t, res, i+1)), "\n")
	}
	want := normalize(`
		RRRR__
		RRRR__
		BBBB__
		BBBB__
		BBBB__
		BBBB__
		RR____
		RR____
		______
		______
		BBBB__
		BBBB__`)
	if rows[1:] != want {
		t.Errorf("pixels:\n%s\nwant:\n%s", rows[1:], want)
	}
	var all strings.Builder
	for i := range res.Pages {
		for _, r := range texts(res, i+1) {
			all.WriteString(r.text + " ")
		}
	}
	if got := strings.Count(all.String(), "XX"); got != 3 {
		t.Errorf("text %q holds %d XX, want the body's three lines", all.String(), got)
	}
}

// TestFootnote_SplitNotice ends the area of a page whose last body
// continues on the next with the separator's notice (FootnoteRule.Notice),
// which takes its height from that body's lines on the page.
func TestFootnote_SplitNotice(t *testing.T) {
	t.Parallel()
	red2 := sty(font(2), fg(red))
	root := doc(el(red2, txt(red2, "X"), call("X", "XX XX XX")), el(red2, txt(red2, "X")))
	lime := &typeset.Path{Ops: rectOps(typeset.Rect{Width: px(2), Height: px(2)}), Fill: &typeset.Fill{Color: typeset.Color{G: 1, A: 1}}}
	rule := &FootnoteRule{Split: true, Notice: &FootnoteNotice{Height: px(2), Content: []typeset.Fragment{lime}}}
	res := run(t, root, PageBox{Width: px(6), Height: px(6), FootnoteRule: rule})
	var rows string
	for i := range res.Pages {
		rows += "\n" + strings.Join(grid(render(t, res, i+1)), "\n")
	}
	want := normalize(`
		RRRR__
		RRRR__
		BBBB__
		BBBB__
		GG____
		GG____
		RR____
		RR____
		BBBB__
		BBBB__
		BBBB__
		BBBB__`)
	if rows[1:] != want {
		t.Errorf("pixels:\n%s\nwant:\n%s", rows[1:], want)
	}
}
