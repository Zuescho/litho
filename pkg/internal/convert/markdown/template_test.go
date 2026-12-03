package markdown

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/html"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

func TestParseTemplate_Check(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		tmpl string
		want string // "" accepts; else a fragment of the error
	}{
		"default":               {"", ""},
		"minimal":               {"{{ toHTML }}", ""},
		"title and stylesheet":  {"<style>p{color:red}</style><h1>{{ .Title }}</h1>{{ toHTML }}", ""},
		"inside a branch":       {"{{ if .Title }}{{ toHTML }}{{ else }}none{{ end }}", ""},
		"inside with":           {"{{ with .Title }}{{ . }}{{ end }}{{ with $t := toHTML }}{{ $t }}{{ end }}", ""},
		"through define":        {`{{ define "b" }}{{ toHTML }}{{ end }}<body>{{ template "b" . }}</body>`, ""},
		"through block":         {`<main>{{ block "main" . }}{{ toHTML }}{{ end }}</main>`, ""},
		"nested defines":        {`{{ define "a" }}{{ template "b" }}{{ end }}{{ define "b" }}{{ toHTML }}{{ end }}{{ template "a" }}`, ""},
		"twice":                 {"{{ toHTML }}{{ toHTML }}", ""},
		"root variable":         {"{{ $.Title }}{{ toHTML }}", ""},
		"comment":               {"{{/* c */}}{{ toHTML }}", ""},
		"does not parse":        {"{{ toHTML ", "parsing"},
		"unknown function":      {"{{ toPDF }}", "parsing"},
		"no toHTML":             {"<p>{{ .Title }}</p>", "never calls toHTML"},
		"only in unused define": {`{{ define "x" }}{{ toHTML }}{{ end }}<p>x</p>`, "never calls toHTML"},
		"only defines":          {`{{ define "x" }}{{ toHTML }}{{ end }}`, "never calls toHTML"},
		"whitespace":            {"  ", "never calls toHTML"},
		"builtin":               {`{{ printf "%s" .Title }}{{ toHTML }}`, `function "printf"`},
		"builtin in arg":        {`{{ toHTML | len }}`, `function "len"`},
		"other field":           {"{{ .Body }}{{ toHTML }}", "field .Body"},
		"deep field":            {"{{ .Title.X }}{{ toHTML }}", "field .Title.X"},
		"variable field":        {"{{ $.Other }}{{ toHTML }}", "field $.Other"},
		"range":                 {"{{ range 3 }}{{ toHTML }}{{ end }}", "range"},
		"recursion":             {`{{ define "r" }}{{ template "r" }}{{ end }}{{ template "r" }}{{ toHTML }}`, "calls itself"},
		"undefined template":    {`{{ template "nope" }}{{ toHTML }}`, "not defined"},
		"too long":              {strings.Repeat(" ", maxTemplateBytes) + "{{ toHTML }}", "longer than"},
		"named file":            {`<body>{{ toHTML "README.md" }}</body>`, ""},
		"named and source":      {`{{ toHTML }}{{ toHTML "a.md" }}`, ""},
		"named in a folder":     {`{{ toHTML "docs/a b.md" }}`, ""},
		"named twice":           {`{{ toHTML "a.md" }}{{ toHTML "./a.md" }}`, ""},
		"named in a branch":     {`{{ if .Title }}{{ toHTML "a.md" }}{{ end }}`, ""},
		"named in with":         {`{{ with $t := toHTML "a.md" }}{{ $t }}{{ end }}`, ""},
		"leaves the root":       {`{{ toHTML "../a.md" }}`, "leaves the resources root"},
		"root-relative":         {`{{ toHTML "/a.md" }}`, "leaves the resources root"},
		"absolute URL":          {`{{ toHTML "https://example.com/a.md" }}`, "absolute URLs"},
		"data URL":              {`{{ toHTML "data:,x" }}`, "absolute URLs"},
		"empty name":            {`{{ toHTML " " }}`, "names no file"},
		"bad escape":            {`{{ toHTML "100%.md" }}`, "does not parse"},
		"name in a field":       {`{{ toHTML .Title }}`, "want a string literal"},
		"name in a variable":    {`{{ $n := "a.md" }}{{ toHTML $n }}`, "want a string literal"},
		"piped name":            {`{{ "a.md" | toHTML }}`, "piped"},
		"two names":             {`{{ toHTML "a.md" "b.md" }}`, "2 arguments"},
		"toHTML as argument":    {`{{ toHTML toHTML }}`, "want a string literal"},
	} {
		_, err := parseTemplate(tc.tmpl)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case tc.want != "" && (!errors.Is(err, typeset.ErrInvalidOptions) || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: %v, want an invalid option naming %q", name, err, tc.want)
		}
	}
}

func TestParseTemplate_Files(t *testing.T) {
	t.Parallel()
	// The files are those an execution taking every branch meets, in that
	// order, each once: a define nothing calls names none.
	tmpl, err := parseTemplate(`{{ define "unused" }}{{ toHTML "u.md" }}{{ end }}` +
		`{{ define "tail" }}{{ toHTML "c.md" }}{{ toHTML "b.md" }}{{ end }}` +
		`{{ toHTML "b.md" }}{{ if .Title }}{{ toHTML "./docs/a.md" }}{{ else }}{{ toHTML "docs/../c.md" }}{{ end }}{{ template "tail" }}{{ toHTML "docs/a.md?v=2#top" }}`)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"b.md", "docs/a.md", "c.md"}; !slices.Equal(tmpl.files, want) {
		t.Errorf("files %q, want %q", tmpl.files, want)
	}
	var b strings.Builder
	for i := range maxTemplateFiles + 1 {
		fmt.Fprintf(&b, `{{ toHTML "f%d.md" }}`, i)
	}
	if _, err := parseTemplate(b.String()); !errors.Is(err, typeset.ErrInvalidOptions) || !strings.Contains(err.Error(), "more than") {
		t.Errorf("past the files cap: %v", err)
	}
}

func TestRender_Files(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmpl, err := parseTemplate(`{{ toHTML "a.md" }}|{{ toHTML }}|{{ toHTML "./a.md" }}|{{ toHTML "b.md" }}`)
	if err != nil {
		t.Fatal(err)
	}
	in := inserts{
		source: part{html: "S", size: 10},
		files:  map[string]part{"a.md": {html: "<p>A</p>", size: 20}, "b.md": {html: "B", size: 30}},
		max:    80,
	}
	got, _, err := tmpl.render(ctx, in, "", 1<<20)
	if err != nil || string(got) != "<p>A</p>|S|<p>A</p>|B" {
		t.Errorf("%q, %v", got, err)
	}
	// A file counts at each call: 20 + 10 + 20 + 30 passes 79.
	in.max = 79
	if _, _, err := tmpl.render(ctx, in, "", 1<<20); !errors.Is(err, limits.ErrInputTooLarge) || !strings.Contains(err.Error(), "inserts more than 79") {
		t.Errorf("past the Markdown cap: %v", err)
	}
	// The count starts again at each execution.
	in.max = 80
	if _, _, err := tmpl.render(ctx, in, "", 1<<20); err != nil {
		t.Errorf("second execution: %v", err)
	}
}

func TestParseTemplate_ExpansionBound(t *testing.T) {
	t.Parallel()
	// 24 levels each calling the next twice expand to 2^24 calls: refused
	// before execution, which would otherwise run them all.
	var b strings.Builder
	for i := range 24 {
		b.WriteString(`{{ define "l` + string(rune('a'+i)) + `" }}{{ template "l` + string(rune('b'+i)) + `" }}{{ template "l` + string(rune('b'+i)) + `" }}{{ end }}`)
	}
	b.WriteString(`{{ define "l` + string(rune('a'+24)) + `" }}x{{ end }}{{ template "la" }}{{ toHTML }}`)
	if _, err := parseTemplate(b.String()); !errors.Is(err, typeset.ErrInvalidOptions) || !strings.Contains(err.Error(), "expands past") {
		t.Errorf("exponential expansion: %v", err)
	}
}

func TestRender(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	body, title := mustRender(t, []byte("# A <b>&\n\ntext\n"))
	for name, tc := range map[string]struct{ tmpl, want string }{
		"title escaped":      {"<title>{{ .Title }}</title>{{ toHTML }}", "<title>A &amp;</title><h1>A <b>&amp;</h1>\n\n<p>text</p>\n"},
		"twice":              {"{{ toHTML }}|{{ toHTML }}", "<h1>A <b>&amp;</h1>\n\n<p>text</p>\n|<h1>A <b>&amp;</h1>\n\n<p>text</p>\n"},
		"in an attribute":    {`<p title="{{ toHTML }}"></p>`, "<p title=\"A &amp;\n\ntext\n\"></p>"},
		"title in attribute": {`<meta name="t" content="{{ .Title }}">{{ toHTML }}`, `<meta name="t" content="A &amp;"><h1>`},
	} {
		tmpl, err := parseTemplate(tc.tmpl)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, _, err := tmpl.render(ctx, sourceOnly(body), title, 1<<20)
		if err != nil || !strings.HasPrefix(string(got), tc.want) {
			t.Errorf("%s: %q, %v; want %q", name, got, err, tc.want)
		}
	}
}

func TestRender_Fails(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	body, title := mustRender(t, []byte(strings.Repeat("word ", 100)))
	tmpl, err := parseTemplate("{{ toHTML }}{{ toHTML }}")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := tmpl.render(ctx, sourceOnly(body), title, int64(len(body))+10); !errors.Is(err, limits.ErrInputTooLarge) {
		t.Errorf("past the cap: %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := tmpl.render(cctx, sourceOnly(body), title, 1<<20); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	// An escaping error is the caller's: a branch ends in another context.
	bad, err := parseTemplate(`{{ if .Title }}<a href="{{ end }}{{ toHTML }}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := bad.render(ctx, sourceOnly(body), title, 1<<20); !errors.Is(err, typeset.ErrInvalidOptions) {
		t.Errorf("escaping error: %v", err)
	}
}

func TestRender_ChargesTheBudget(t *testing.T) {
	t.Parallel()
	ctx, budget, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64})
	defer done()
	body, title := mustRender(t, []byte(strings.Repeat("word ", 100)))
	tmpl, err := parseTemplate("")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := tmpl.render(ctx, sourceOnly(body), title, 1<<20); !errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("past the budget: %v", err)
	}
	if budget.Held() != 0 {
		t.Errorf("held %d after a refusal", budget.Held())
	}
}

func TestConvert_Template(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	src := "# Report\n\nText.\n"
	doc, err := Convert(ctx, strings.NewReader(src), ahem(t), Options{
		HTML:     html.Options{PreferCSSPageSize: true},
		Template: `<!doctype html><html><head><title>Book: {{ .Title }}</title><style>@page { size: 200pt 300pt }</style></head><body>{{ toHTML }}</body></html>`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if doc.Metadata.Title != "Book: Report" {
		t.Errorf("title %q", doc.Metadata.Title)
	}
	if len(doc.Pages) != 1 || doc.Pages[0].Width != 200 || doc.Pages[0].Height != 300 {
		t.Errorf("pages %d, first %vx%v", len(doc.Pages), doc.Pages[0].Width, doc.Pages[0].Height)
	}
	// The template is checked before the source is read.
	if _, err := Convert(ctx, failingReader{}, ahem(t), Options{Template: "<p></p>"}); !errors.Is(err, typeset.ErrInvalidOptions) {
		t.Errorf("no toHTML: %v", err)
	}
}

// failingReader fails every read.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("read") }

func FuzzTemplate(f *testing.F) {
	f.Add(DefaultTemplate)
	f.Add(DefaultTemplate[:len(DefaultTemplate)/2])
	body, title := mustRender(f, []byte("# T\n\ntext\n"))
	f.Fuzz(func(t *testing.T, text string) {
		tmpl, err := parseTemplate(text)
		if err != nil {
			if !errors.Is(err, typeset.ErrInvalidOptions) {
				t.Fatalf("parse: %v", err)
			}
			return
		}
		_, _, err = tmpl.render(context.Background(), sourceOnly(body), title, 1<<16)
		if err != nil && !errors.Is(err, typeset.ErrInvalidOptions) && !errors.Is(err, limits.ErrInputTooLarge) {
			t.Fatalf("render: %v", err)
		}
	})
}
