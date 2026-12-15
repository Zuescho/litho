package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFetchFonts_CaladeaFromItsArchive serves a test archive laid out as
// crosextrafonts-20130214.tar.gz and checks that the fetch installs its
// four faces by their base names into [caladeaDir], and refuses an archive
// of another hash.
func TestFetchFonts_CaladeaFromItsArchive(t *testing.T) {
	t.Parallel()
	faces := map[string]string{
		"Caladea-Regular.ttf": "regular", "Caladea-Bold.ttf": "bold",
		"Caladea-Italic.ttf": "italic", "Caladea-BoldItalic.ttf": "bold italic",
	}
	var raw bytes.Buffer
	zw := gzip.NewWriter(&raw)
	tw := tar.NewWriter(zw)
	if err := tw.WriteHeader(&tar.Header{Name: "crosextrafonts-20130214/", Typeflag: tar.TypeDir, Mode: 0o750}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Caladea-Italic.ttf", "Caladea-Regular.ttf", "Caladea-BoldItalic.ttf", "Caladea-Bold.ttf"} {
		body := faces[name]
		if err := tw.WriteHeader(&tar.Header{Name: "crosextrafonts-20130214/" + name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	archive := raw.Bytes()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/distfiles/crosextrafonts-20130214.tar.gz" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(archive) //nolint:errcheck // the client reports a short body
	}))
	t.Cleanup(srv.Close)

	pins := variableFontPins(nil)
	pins["CALADEA_URL"] = srv.URL + "/distfiles/crosextrafonts-20130214.tar.gz"
	pins["CALADEA_SHA256"] = sha(archive)
	dir := t.TempDir()
	if err := fetchFonts(t.Context(), srv.Client(), pins, dir, []string{caladeaDir}); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, caladeaDir))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if got := strings.Join(names, ","); got != fontPinnedFile+",Caladea-Bold.ttf,Caladea-BoldItalic.ttf,Caladea-Italic.ttf,Caladea-Regular.ttf" {
		t.Errorf("installed %s, want the four faces and the record", got)
	}
	for name, want := range faces {
		if got, err := os.ReadFile(filepath.Join(dir, caladeaDir, name)); err != nil || string(got) != want {
			t.Errorf("%s: %q, %v; want %q", name, got, err, want)
		}
	}

	pins["CALADEA_SHA256"] = strings.Repeat("0", 64)
	other := t.TempDir()
	if err := fetchFonts(t.Context(), srv.Client(), pins, other, []string{caladeaDir}); !errors.Is(err, errHashMismatch) {
		t.Errorf("an archive of another hash: %v", err)
	}
	if _, err := os.Stat(filepath.Join(other, caladeaDir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a release of another hash installed: %v", err)
	}
}
