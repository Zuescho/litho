package markdown

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	md "github.com/gomarkdown/markdown"

	"github.com/gotenberg/litho/pkg/internal/convert/html"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

var (
	ahemOnce  sync.Once
	ahemFonts *text.Fonts
	errAhem   error
)

// ahem returns an index of the Ahem font, the one font in git.
func ahem(t testing.TB) *text.Fonts {
	t.Helper()
	ahemOnce.Do(func() {
		ahemFonts, errAhem = text.NewFonts(context.Background(), nil, []string{"../../layout/testdata"})
	})
	if errAhem != nil {
		t.Fatalf("indexing Ahem: %v", errAhem)
	}
	return ahemFonts
}

// samples are Markdown documents covering the common extensions.
var samples = []string{
	"",
	"# Title\n\nSome *emphasis* and **strong** text.\n",
	"Setext\n======\n\n- a\n- b\n\n1. one\n2. two\n",
	"| a | b |\n|---|---|\n| 1 | 2 |\n",
	"```go\nfunc main() {}\n```\n\n> quote\n\n---\n\n~~gone~~ https://example.com\n",
	"Term\n: Definition\n\nNote[^1].\n\n[^1]: The note.\n",
	"<div style=\"color: red\">raw <b>HTML</b></div>\n\n![alt](img.png \"t\") [link](page.html)\n",
}

// toHTML renders src into the default template, as Convert does.
func toHTML(t testing.TB, src []byte) []byte {
	t.Helper()
	tmpl, err := parseTemplate("")
	if err != nil {
		t.Fatal(err)
	}
	body, title := mustRender(t, src)
	page, _, err := tmpl.render(context.Background(), sourceOnly(body), title, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	return page
}

func TestDefaultTemplate_WrapsTheRendererOutput(t *testing.T) {
	t.Parallel()
	for _, src := range samples {
		got := toHTML(t, []byte(src))
		body := md.ToHTML([]byte(src), nil, nil)
		head, rest, ok := bytes.Cut(got, []byte("<body>"))
		if !ok || !bytes.HasPrefix(head, []byte(`<!doctype html><html><head><meta charset="utf-8"><title>`)) {
			t.Errorf("%q: wrapper %q", src, head)
			continue
		}
		if want := append(append([]byte{}, body...), "</body></html>"...); !bytes.Equal(rest, want) {
			t.Errorf("%q: body\n%s\nwant\n%s", src, rest, want)
		}
	}
}

func TestFirstHeading(t *testing.T) {
	t.Parallel()
	for src, want := range map[string]string{
		"":                         "",
		"no heading\n":             "",
		"# A *b* `c`\n## second\n": "A b c",
		// Raw HTML is markup, not text.
		"para\n\nSetext <x> & y\n---\n":  "Setext & y",
		"#   spaced    out   \n":         "spaced out",
		"## [Link](u) title\n# later\n":  "Link title",
		"# " + strings.Repeat("x", 9000): strings.Repeat("x", maxTitleBytes),
		"# caf\xc3\xa9 \xff\n":           "café �",
	} {
		if got := firstHeading(md.Parse([]byte(src), nil)); got != want {
			t.Errorf("firstHeading(%.40q) = %.40q, want %.40q", src, got, want)
		}
	}
	if got := toHTML(t, []byte("# 1 < 2 & \"3\"\n")); !bytes.Contains(got, []byte("<title>1 &lt; 2 &amp; &#34;3&#34;</title>")) {
		t.Errorf("title not escaped: %s", got)
	}
}

func TestConvert_LaysOutTheMarkdown(t *testing.T) {
	t.Parallel()
	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewGray(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{"img/a.png": {Data: pic.Bytes()}}
	src := "# Report\n\nText with ![a picture](img/a.png) and [a link](https://example.com/x).\n\n## Next\n"
	doc, err := Convert(context.Background(), strings.NewReader(src), ahem(t), Options{HTML: html.Options{Resources: fsys}})
	if err != nil {
		t.Fatal(err)
	}
	if doc.Metadata.Title != "Report" {
		t.Errorf("title %q", doc.Metadata.Title)
	}
	if len(doc.Warnings) != 0 {
		t.Errorf("warnings %+v", doc.Warnings)
	}
	images, links := 0, 0
	for _, p := range doc.Pages {
		links += len(p.Links)
		var walk func([]typeset.Fragment)
		walk = func(fs []typeset.Fragment) {
			for _, f := range fs {
				switch f := f.(type) {
				case *typeset.Image:
					images++
				case *typeset.Group:
					walk(f.Content)
				}
			}
		}
		walk(p.Content)
	}
	if images != 1 || links != 1 {
		t.Errorf("%d images and %d links, want 1 and 1", images, links)
	}
	if len(doc.Outline) != 1 || doc.Outline[0].Title != "Report" || len(doc.Outline[0].Kids) != 1 {
		t.Errorf("outline %+v", doc.Outline)
	}
}

func TestConvert_Caps(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	if _, err := Convert(ctx, strings.NewReader("# 12345"), ahem(t), Options{HTML: html.Options{MaxInputBytes: 4}}); !errors.Is(err, limits.ErrInputTooLarge) {
		t.Errorf("past the cap: %v", err)
	}
	if _, err := Convert(ctx, strings.NewReader("x"), ahem(t), Options{HTML: html.Options{MaxInputBytes: -1}}); !errors.Is(err, typeset.ErrInvalidOptions) {
		t.Errorf("negative cap: %v", err)
	}
	// The rendered HTML is larger than the Markdown under its own cap.
	if _, err := Convert(ctx, strings.NewReader("* a\n* b\n"), ahem(t), Options{HTML: html.Options{MaxInputBytes: 8}}); err != nil {
		t.Errorf("rendered past the Markdown cap: %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := Convert(cctx, strings.NewReader("x"), ahem(t), Options{}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	if _, err := Convert(ctx, strings.NewReader("x"), ahem(t), Options{HTML: html.Options{Scale: 9}}); !errors.Is(err, typeset.ErrInvalidOptions) {
		t.Errorf("bad options: %v", err)
	}
}

// pageText returns the text a document draws, its glyphs' text in order.
func pageText(doc *typeset.Document) string {
	var b strings.Builder
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch f := f.(type) {
			case *typeset.Text:
				for gi := range f.Glyphs {
					b.WriteString(f.GlyphText(gi))
				}
				b.WriteByte(' ')
			case *typeset.Group:
				walk(f.Content)
			}
		}
	}
	for _, p := range doc.Pages {
		walk(p.Content)
	}
	return b.String()
}

// roles returns the roles of the structure tree under e, depth first.
func roles(e *typeset.StructElem) []string {
	if e == nil {
		return nil
	}
	out := []string{e.Role}
	for _, k := range e.Kids {
		out = append(out, roles(k)...)
	}
	return out
}

func TestConvert_TablesAreTagged(t *testing.T) {
	t.Parallel()
	// GitHub's table: a header row, the delimiter row's alignments, an
	// escaped pipe and inline content in the cells, a short body row.
	src := "| Name | Mark \\| Note | Sum |\n|:--|:-:|--:|\n| **a** | [b](https://example.com) | `c` |\n| d |\n"
	doc, err := Convert(context.Background(), strings.NewReader(src), ahem(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(roles(doc.Structure), " ")
	want := "Document Table THead TR TH TH TH TBody TR TD Span TD Link TD Code TR TD TD TD"
	if got != want {
		t.Errorf("structure %q, want %q", got, want)
	}
	if text := pageText(doc); !strings.Contains(strings.ReplaceAll(text, " ", ""), "Mark|Note") {
		t.Errorf("text %q: want the escaped pipe inside its cell", text)
	}
}

func TestConvert_NamedFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fsys := fstest.MapFS{
		"README.md":       {Data: []byte("# Readme\n\nAlpha.\n")},
		"docs/changes.md": {Data: []byte("## Changes\n\nBravo.\n")},
	}
	// The index.html of Gotenberg's Markdown route: an empty source, every
	// file named.
	page := `<!doctype html><html><head><title>{{ .Title }}</title></head><body>{{ toHTML "README.md" }}<hr>{{ toHTML "docs/changes.md" }}</body></html>`
	doc, err := Convert(ctx, strings.NewReader(""), ahem(t), Options{HTML: html.Options{Resources: fsys}, Template: page})
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(pageText(doc), " ", "")
	if a, b := strings.Index(text, "Alpha"), strings.Index(text, "Bravo"); a < 0 || b < a {
		t.Errorf("text %q: want Alpha then Bravo", text)
	}
	if doc.Metadata.Title != "Readme" {
		t.Errorf("title %q, want the first file's heading", doc.Metadata.Title)
	}
	// The source's heading titles the document before a file's does.
	doc, err = Convert(ctx, strings.NewReader("# Cover\n"), ahem(t), Options{HTML: html.Options{Resources: fsys}, Template: `<title>{{ .Title }}</title>{{ toHTML }}{{ toHTML "README.md" }}`})
	if err != nil || doc.Metadata.Title != "Cover" {
		t.Errorf("title %q, %v", doc.Metadata.Title, err)
	}
	// A file named in no executed branch is still read and must exist.
	for name, o := range map[string]Options{
		"missing":      {HTML: html.Options{Resources: fsys}, Template: `{{ toHTML "README.md" }}{{ if false }}{{ toHTML "gone.md" }}{{ end }}`},
		"no resources": {Template: `{{ toHTML "README.md" }}`},
		"a directory":  {HTML: html.Options{Resources: fsys}, Template: `{{ toHTML "docs" }}`},
	} {
		if _, err := Convert(ctx, strings.NewReader(""), ahem(t), o); !errors.Is(err, html.ErrResourceUnavailable) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A path the template may not name fails before the source is read.
	if _, err := Convert(ctx, failingReader{}, ahem(t), Options{HTML: html.Options{Resources: fsys}, Template: `{{ toHTML "../README.md" }}`}); !errors.Is(err, typeset.ErrInvalidOptions) {
		t.Errorf("outside the root: %v", err)
	}
}

func TestConvert_NamedFilesCaps(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	big := bytes.Repeat([]byte("word "), 13<<10) // 65 KiB
	fsys := fstest.MapFS{"big.md": {Data: big}, "small.md": {Data: []byte("x\n")}}
	// A thousand calls of one file insert 65 MB of Markdown: refused by the
	// input cap at the call that passes it, long before the output cap.
	hostile := strings.Repeat(`{{ toHTML "big.md" }}`, 1000)
	if _, err := Convert(ctx, strings.NewReader(""), ahem(t), Options{HTML: html.Options{Resources: fsys}, Template: hostile}); !errors.Is(err, limits.ErrInputTooLarge) || !strings.Contains(err.Error(), "inserts more than") {
		t.Errorf("a thousand calls: %v", err)
	}
	// The source and the files read share the input cap.
	o := Options{HTML: html.Options{Resources: fsys, MaxInputBytes: int64(len(big)) + 4}, Template: `{{ toHTML }}{{ toHTML "big.md" }}`}
	if _, err := Convert(ctx, strings.NewReader("12345"), ahem(t), o); !errors.Is(err, limits.ErrInputTooLarge) || !strings.Contains(err.Error(), "big.md") {
		t.Errorf("source and file past the cap: %v", err)
	}
	// A bare call and a call of the file insert each once: at the cap.
	if _, err := Convert(ctx, strings.NewReader("1234"), ahem(t), o); err != nil {
		t.Errorf("at the cap: %v", err)
	}
	// What the files hold is charged to the budget.
	bctx, budget, done := limits.WithBudget(ctx, models.Limits{MaxConvertMemoryBytes: 32 << 10})
	defer done()
	if _, err := Convert(bctx, strings.NewReader(""), ahem(t), Options{HTML: html.Options{Resources: fsys}, Template: `{{ toHTML "big.md" }}`}); !errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("past the budget: %v", err)
	}
	if budget.Held() != 0 {
		t.Errorf("held %d after a refusal", budget.Held())
	}
}

func FuzzConvert(f *testing.F) {
	for _, s := range samples {
		f.Add([]byte(s))
	}
	// Quotes and lists nested past freeNesting.
	f.Add([]byte("> > > > > > > > x\n" + strings.Repeat("  ", 8) + "- y\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		page := toHTML(t, data)
		if !bytes.HasPrefix(page, []byte("<!doctype html>")) || !bytes.HasSuffix(page, []byte("</body></html>")) {
			t.Fatalf("wrapper broken: %q", page)
		}
		_, err := Convert(context.Background(), bytes.NewReader(data), ahem(t), Options{HTML: html.Options{MaxInputBytes: 1 << 12, MaxPages: 8}})
		if err != nil && !errors.Is(err, limits.ErrInputTooLarge) && !errors.Is(err, limits.ErrTooManyPages) &&
			!errors.Is(err, html.ErrTooManyElements) && !errors.Is(err, html.ErrTooDeep) {
			t.Fatalf("Convert: %v", err)
		}
	})
}
