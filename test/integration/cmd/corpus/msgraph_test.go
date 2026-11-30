package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// Not parallel: it sets the token's environment variable.
func TestMSGraphCall_AnExpiredStaticTokenStopsTheRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	t.Setenv(msGraphTokenEnv, "Bearer tok")
	g, err := newMSGraph(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := g.call(t.Context(), http.MethodGet, srv.URL, nil); !errors.Is(err, errMSGraphSignIn) {
		t.Errorf("call error %v, want errMSGraphSignIn", err)
	}
}

func TestDocumentFromTemplate_RenamesTheMainPart(t *testing.T) {
	t.Parallel()

	tpl := msGraphTemplates[".potx"]
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string]string{
		"[Content_Types].xml":  `<Override PartName="/ppt/presentation.xml" ContentType="` + tpl.template + `"/>`,
		"ppt/presentation.xml": "<p:presentation/>",
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	out, err := documentFromTemplate(buf.Bytes(), tpl)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(out), int64(len(out)))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		got[f.Name] = string(b)
	}
	if !strings.Contains(got["[Content_Types].xml"], tpl.document) || strings.Contains(got["[Content_Types].xml"], tpl.template) {
		t.Errorf("content types %q", got["[Content_Types].xml"])
	}
	if got["ppt/presentation.xml"] != "<p:presentation/>" {
		t.Errorf("presentation %q", got["ppt/presentation.xml"])
	}
	// A package whose content types name no template is refused.
	if _, err := documentFromTemplate(out, tpl); err == nil {
		t.Error("a document converted again")
	}
}

func TestWithLetterPageSetup_PlacesItWhereTheSchemaDoes(t *testing.T) {
	t.Parallel()

	const letter = `<pageSetup paperSize="1"/>`
	for name, tc := range map[string]struct{ in, want string }{
		"after pageMargins": {
			`<worksheet><sheetData/><pageMargins left="1"/><drawing r:id="a"/></worksheet>`,
			`<worksheet><sheetData/><pageMargins left="1"/>` + letter + `<drawing r:id="a"/></worksheet>`,
		},
		"before a later child, not a nested extLst": {
			`<worksheet><sheetData/><conditionalFormatting><extLst/></conditionalFormatting><headerFooter/></worksheet>`,
			`<worksheet><sheetData/><conditionalFormatting><extLst/></conditionalFormatting>` + letter + `<headerFooter/></worksheet>`,
		},
		"at the end, with the root's prefix": {
			`<x:worksheet xmlns:x="u"><x:sheetData/></x:worksheet>`,
			`<x:worksheet xmlns:x="u"><x:sheetData/><x:pageSetup paperSize="1"/></x:worksheet>`,
		},
		"an existing pageSetup is kept": {
			`<worksheet><pageMargins/><pageSetup orientation="landscape"/></worksheet>`,
			`<worksheet><pageMargins/><pageSetup orientation="landscape"/></worksheet>`,
		},
	} {
		got, err := withLetterPageSetup([]byte(tc.in))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if string(got) != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, tc.want)
		}
	}
}

// stubGraph sends every request of a client to the stub server srv.
type stubGraph struct{ srv *httptest.Server }

func (s stubGraph) RoundTrip(r *http.Request) (*http.Response, error) {
	u, err := url.Parse(s.srv.URL)
	if err != nil {
		return nil, err
	}
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host = u.Scheme, u.Host
	return http.DefaultTransport.RoundTrip(r)
}

// Not parallel: it changes the working directory, where the corpus and
// its testdata are found.
func TestBuildReferences_AnExpiredSignInFailsTheRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"code":"InvalidAuthenticationToken"}}`)) //nolint:errcheck // the test reads the status
	}))
	defer srv.Close()
	dir := t.TempDir()
	src := filepath.Join(dir, "test", "integration", "corpus", "stub", "docx", "sources", "doc")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "doc.docx"), []byte("PK"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "test", "integration", "testdata", "stub", "docx"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	g := &msGraph{client: &http.Client{Transport: stubGraph{srv}}, static: true, token: msGraphToken{AccessToken: "expired"}}
	m := &Manifest{Name: "stub/docx", Source: "stub/docx", References: &ReferenceSpec{Dir: "references", Engine: engineMicrosoft}}
	err := buildReferences(t.Context(), func(context.Context, []string) (referenceConverter, error) { return g, nil }, m, &resolvedPins{Values: map[string]string{}}, nil)
	if !errors.Is(err, errMSGraphSignIn) {
		t.Fatalf("error %v, want the refused sign-in", err)
	}
	if msg := err.Error(); !strings.Contains(msg, "HTTP 401") || !strings.Contains(msg, "0 of 1 references built") {
		t.Errorf("error %q, want the status and the count of references built", msg)
	}
}

// TestMSGraphConvert_AsksForASourceThatNamesAnExpectedText pins that an
// options file naming only an expected text asks Office for the web for
// the reference as if the source had none, where a route field gets none.
func TestMSGraphConvert_AsksForASourceThatNamesAnExpectedText(t *testing.T) {
	t.Parallel()

	var uploads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			uploads.Add(1)
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	g := &msGraph{client: &http.Client{Transport: stubGraph{srv}}, static: true, token: msGraphToken{AccessToken: "token"}}
	for name, tc := range map[string]struct {
		options string
		asked   bool
	}{
		"expected text": {`{"expectedText": "expected-text.txt"}`, true},
		"route field":   {`{"expectedText": "expected-text.txt", "landscape": true}`, false},
	} {
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{"deck.pptx": "PK", "expected-text.txt": "Hello!", "options.json": tc.options})
		before := uploads.Load()
		status, body, err := g.convert(t.Context(), engineMicrosoft, referenceJob{name: "deck", path: dir, options: filepath.Join(dir, "options.json")})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if asked := uploads.Load() > before; asked != tc.asked {
			t.Errorf("%s: asked Office %v, want %v (status %d, %s)", name, asked, tc.asked, status, body)
		}
	}
}

// TestLetterPaper_ReadsAPackageWithEmptyDeflatedEntries checks that a
// workbook whose folders are entries marked deflated with no byte in them,
// which a flate reader refuses, still gets its Letter page setup, the
// folders copied as stored: Excel refuses a workbook whose folder entries
// hold an empty deflate stream.
func TestLetterPaper_ReadsAPackageWithEmptyDeflatedEntries(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if _, err := zw.CreateRaw(&zip.FileHeader{Name: "xl", Method: zip.Deflate}); err != nil {
		t.Fatal(err)
	}
	w, err := zw.Create("xl/worksheets/sheet1.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(`<worksheet><sheetData/></worksheet>`)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	out, err := letterPaper(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(out), int64(len(out)))
	if err != nil {
		t.Fatal(err)
	}
	parts := map[string]string{}
	for _, f := range zr.File {
		if f.Name == "xl" {
			if f.CompressedSize64 != 0 || f.UncompressedSize64 != 0 {
				t.Errorf("xl stores %d bytes for %d, want none", f.CompressedSize64, f.UncompressedSize64)
			}
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		parts[f.Name] = string(data)
	}
	if _, ok := parts["xl"]; ok || len(zr.File) != 2 || parts["xl/worksheets/sheet1.xml"] != `<worksheet><sheetData/><pageSetup paperSize="1"/></worksheet>` {
		t.Errorf("parts %q", parts)
	}
}
