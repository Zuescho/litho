package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"

	"github.com/gotenberg/litho/test/integration/fixture"
)

// TestChromiumFieldsCoverTheOptions pins that the Chromium references post
// every key of an options.json as the route's field of the same name, but
// header and footer, which name the templates posted as files.
func TestChromiumFieldsCoverTheOptions(t *testing.T) {
	t.Parallel()

	got := []string{"header", "footer"}
	for _, d := range chromiumDefaults {
		got = append(got, d[0])
	}
	got = append(got, chromiumOptional...)
	want := slices.Clone(fixture.OptionNames)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("posted fields %v, options %v", got, want)
	}
}

// TestFormValue pins how an options.json value becomes a form field value:
// a string as itself, an object as compact JSON, anything else as its JSON.
func TestFormValue(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		`"1-3"`:                               "1-3",
		`8.5`:                                 "8.5",
		`true`:                                "true",
		`false`:                               "false",
		`{ "prefers-color-scheme" : "dark" }`: `{"prefers-color-scheme":"dark"}`,
	} {
		if got := formValue(json.RawMessage(in)); got != want {
			t.Errorf("formValue(%s) = %q, want %q", in, got, want)
		}
	}
}

// TestConvert_PostsAMarkdownPageAsItIs pins how a Markdown source reaches
// the Markdown route: an index.md with the index.html litho's converter
// writes around it, and an index.html beside .md files with nothing added.
func TestConvert_PostsAMarkdownPageAsItIs(t *testing.T) {
	t.Parallel()
	type post struct {
		route string
		files map[string]string
	}
	var got []post
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
			return
		}
		p := post{route: r.URL.Path, files: map[string]string{}}
		for _, fh := range r.MultipartForm.File["files"] {
			f, err := fh.Open()
			if err != nil {
				t.Error(err)
				return
			}
			data, err := io.ReadAll(f)
			f.Close()
			if err != nil {
				t.Error(err)
				return
			}
			p.files[fh.Filename] = string(data)
		}
		got = append(got, p)
		if _, err := w.Write([]byte("%PDF-1.4")); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	g := &gotenberg{url: srv.URL, client: srv.Client()}

	page := t.TempDir()
	index := `<body>{{ toHTML "a.md" }}{{ toHTML "b.md" }}</body>`
	writeFiles(t, page, map[string]string{"index.html": index, "a.md": "# A", "b.md": "B"})
	single := t.TempDir()
	writeFiles(t, single, map[string]string{"index.md": "# M"})
	for _, dir := range []string{page, single} {
		if _, _, err := g.convert(t.Context(), engineChromium, referenceJob{name: "x", path: dir}); err != nil {
			t.Fatal(err)
		}
	}
	want := []post{
		{"/forms/chromium/convert/markdown", map[string]string{"index.html": index, "a.md": "# A", "b.md": "B"}},
		{"/forms/chromium/convert/markdown", map[string]string{"index.md": "# M", "index.html": fixture.MarkdownWrapper}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("posts %+v, want %+v", got, want)
	}
}
