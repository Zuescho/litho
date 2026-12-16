package main

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFetchFonts_ArchiveMembersAlone serves a zip archive laid out as
// Comic Relief's release and checks that the fetch installs the members
// the release names, by their base names, and nothing else of the
// archive, and refuses an archive that lacks one of them.
func TestFetchFonts_ArchiveMembersAlone(t *testing.T) {
	t.Parallel()
	build := func(names ...string) []byte {
		var raw bytes.Buffer
		zw := zip.NewWriter(&raw)
		for _, name := range names {
			w, err := zw.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write([]byte("body of " + name)); err != nil {
				t.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return raw.Bytes()
	}
	whole := build("Comic-Relief-v1.300/DESCRIPTION.en_us.html", "Comic-Relief-v1.300/fonts/webfonts/ComicRelief-Regular.woff2",
		"Comic-Relief-v1.300/fonts/ttf/ComicRelief-Bold.ttf", "Comic-Relief-v1.300/fonts/ttf/ComicRelief-Regular.ttf", "Comic-Relief-v1.300/OFL.txt")
	short := build("Comic-Relief-v1.300/fonts/ttf/ComicRelief-Regular.ttf", "Comic-Relief-v1.300/OFL.txt")
	serve := map[string][]byte{"/whole.zip": whole, "/short.zip": short}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := serve[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(body) //nolint:errcheck // the client reports a short body
	}))
	t.Cleanup(srv.Close)

	pins := variableFontPins(nil)
	pins["COMIC_RELIEF_URL"] = srv.URL + "/whole.zip"
	pins["COMIC_RELIEF_SHA256"] = sha(whole)
	dir := t.TempDir()
	if err := fetchFonts(t.Context(), srv.Client(), pins, dir, []string{"comic-relief"}); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "comic-relief"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if got := strings.Join(names, ","); got != fontPinnedFile+",ComicRelief-Bold.ttf,ComicRelief-Regular.ttf,OFL.txt" {
		t.Errorf("installed %s, want the two faces, the licence and the record", got)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "comic-relief", "OFL.txt")); err != nil || string(got) != "body of Comic-Relief-v1.300/OFL.txt" {
		t.Errorf("OFL.txt: %q, %v", got, err)
	}

	pins["COMIC_RELIEF_URL"] = srv.URL + "/short.zip"
	pins["COMIC_RELIEF_SHA256"] = sha(short)
	other := t.TempDir()
	if err := fetchFonts(t.Context(), srv.Client(), pins, other, []string{"comic-relief"}); err == nil || !strings.Contains(err.Error(), "ComicRelief-Bold.ttf") {
		t.Errorf("an archive without a member: %v, want the member named", err)
	}
	if _, err := os.Stat(filepath.Join(other, "comic-relief")); err == nil {
		t.Error("a release without a member installed")
	}
}
