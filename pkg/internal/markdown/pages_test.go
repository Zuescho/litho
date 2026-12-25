package markdown

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"weak"

	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/internal/typography"
	"github.com/gotenberg/litho/pkg/models"
)

// alternating returns a tree of paragraphs, each set in the words of the pages
// in turn, and the function that reads the pages: page i shows each paragraph's
// word i.
func alternating(pages, paragraphs int) (*node, func(i int) Content, string) {
	const width = 4 // the glyphs of a word
	root := el("Document")
	var want strings.Builder
	for p := range paragraphs {
		para := el("P")
		var words []string
		for i := range pages {
			para.kids = append(para.kids, leaf(i, []int{p * width, p*width + width - 1}))
			words = append(words, fmt.Sprintf("%c%03d", 'a'+i, p))
		}
		root.kids = append(root.kids, para)
		want.WriteString(strings.Join(words, " "))
		want.WriteString("\n")
		if p < paragraphs-1 {
			want.WriteString("\n")
		}
	}
	return root, func(i int) Content {
		var c Content
		for p := range paragraphs {
			line(&c.Shown, fmt.Sprintf("%c%03d", 'a'+i, p), 72, 700-float64(p)*20)
		}
		for k := range c.Shown.Elements {
			c.Ranges = append(c.Ranges, content.ByteRange{Start: k, End: k + 1})
		}
		return c
	}, want.String()
}

// TestWriteHoldsOnePage pins that a structure that goes back and forth between
// the pages has each of them read once, in order, and that the glyphs of a page
// are gone by the time the next is read.
func TestWriteHoldsOnePage(t *testing.T) {
	t.Parallel()
	const pages = 12
	root, extract, want := alternating(pages, 30)
	var read []int
	var earlier []weak.Pointer[models.TextElement]
	text, reached, err := writeTree(t.Context(), pages, root, func(_ context.Context, i int) (Content, error) {
		runtime.GC()
		for k, glyphs := range earlier {
			if glyphs.Value() != nil {
				t.Errorf("page %d: the glyphs of page %d are still held", i+1, k+1)
			}
		}
		read = append(read, i)
		page := extract(i)
		earlier = append(earlier, weak.Make(&page.Shown.Elements[0]))
		return page, nil
	}, Options{})
	if err != nil || !reached {
		t.Fatalf("writeTree: reached %v, err %v", reached, err)
	}
	if text != want {
		t.Errorf("got\n%s\nwant\n%s", text, want)
	}
	if got := fmt.Sprint(read); got != "[0 1 2 3 4 5 6 7 8 9 10 11]" {
		t.Errorf("pages read: %s, want each once, in order", got)
	}
}

// TestWriteReturnsTheReadError pins that an error met reading any page is
// returned as it is, with no text, and that no page is read after it.
func TestWriteReturnsTheReadError(t *testing.T) {
	t.Parallel()
	root, extract, _ := alternating(4, 3)
	broken := errors.New("broken page")
	reads := 0
	text, _, err := writeTree(t.Context(), 4, root, func(_ context.Context, i int) (Content, error) {
		reads++
		if i == 2 {
			return Content{}, broken
		}
		return extract(i), nil
	}, Options{})
	if !errors.Is(err, broken) || text != "" || reads != 3 {
		t.Errorf("got %q, err %v after %d pages, want the error of page 3", text, err, reads)
	}
}

// TestWriteStopsWhenCancelled pins that a context that ends between two pages
// ends the reading there.
func TestWriteStopsWhenCancelled(t *testing.T) {
	t.Parallel()
	root, extract, _ := alternating(4, 3)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reads := 0
	text, _, err := writeTree(ctx, 4, root, func(_ context.Context, i int) (Content, error) {
		if reads++; reads == 2 {
			cancel()
		}
		return extract(i), nil
	}, Options{})
	if !errors.Is(err, context.Canceled) || text != "" || reads != 2 {
		t.Errorf("got %q, err %v after %d pages, want context.Canceled after 2", text, err, reads)
	}
}

// TestWriteMarksReachOverPages pins that a mark and a link whose text continues
// on the next page are each written once around the whole.
func TestWriteMarksReachOverPages(t *testing.T) {
	t.Parallel()
	link := Link{Rect: [4]float64{0, 0, 612, 792}, URI: "https://go.dev"}
	var first, second typography.ShownText
	a := line(&first, "read the", 72, 20)
	b := line(&second, "manual now", 72, 700)
	root := el("P", leaf(0, a[:5]), el("Strong", leaf(0, a[5:]), leaf(1, b[:6])), leaf(1, b[6:]))
	if got, want := rendered(t, []Content{{Shown: first}, {Shown: second}}, root, Options{}), "read **the manual** now\n"; got != want {
		t.Errorf("strong: got %q, want %q", got, want)
	}
	root = el("P", leaf(0, a), leaf(1, b))
	if got, want := rendered(t, []Content{{Shown: first, Links: []Link{link}}, {Shown: second, Links: []Link{link}}}, root, Options{}), "[read the manual now](https://go.dev)\n"; got != want {
		t.Errorf("link: got %q, want %q", got, want)
	}
}

// TestWriteTableOverPages pins that the rows of a table that continues on the
// next page are one table, under the header row of the first.
func TestWriteTableOverPages(t *testing.T) {
	t.Parallel()
	var first, second typography.ShownText
	name, value := line(&first, "Name", 72, 40), line(&first, "Value", 200, 40)
	x, y := line(&second, "x", 72, 700), line(&second, "1", 200, 700)
	root := el("Table",
		el("TR", el("TH", leaf(0, name)), el("TH", leaf(0, value))),
		el("TR", el("TD", leaf(1, x)), el("TD", leaf(1, y))))
	if got, want := rendered(t, []Content{{Shown: first}, {Shown: second}}, root, Options{}), "| Name | Value |\n| --- | --- |\n| x | 1 |\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
