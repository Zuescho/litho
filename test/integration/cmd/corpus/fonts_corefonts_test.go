package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// TestFetchFonts_CoreFontsFromTheirPackages serves two test packages under
// the names of the corefonts release and checks that the fetch installs
// each package whole with the members of its cabinet, refuses a member of
// another hash, and sends Go's default User-Agent.
func TestFetchFonts_CoreFontsFromTheirPackages(t *testing.T) {
	t.Parallel()
	packed, want := testLZXStream()
	courier := testCabinet(packed, len(want), "cour.ttf", "courbd.ttf", "courbi.ttf", "couri.ttf", "fontinst.exe")
	webdings := testCabinet(packed, len(want), "Webdings.TTF", "Licen.TXT", "fontinst.inf")
	var (
		mu     sync.Mutex
		agents []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		agents = append(agents, r.UserAgent())
		mu.Unlock()
		switch r.URL.Path {
		case "/corefonts/courie32.exe":
			_, _ = w.Write(courier) //nolint:errcheck // the client reports a short body
		case "/corefonts/webdin32.exe":
			_, _ = w.Write(webdings) //nolint:errcheck // the client reports a short body
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	pins := variableFontPins(nil)
	pins["COREFONTS_URL"] = srv.URL + "/corefonts/"
	pins["COREFONTS_COURIER_SHA256"], pins["COREFONTS_WEBDINGS_SHA256"] = sha(courier), sha(webdings)
	for key, i := range map[string]int{
		"COREFONTS_COUR_SHA256": 0, "COREFONTS_COURBD_SHA256": 1, "COREFONTS_COURBI_SHA256": 2, "COREFONTS_COURI_SHA256": 3,
		"COREFONTS_WEBDINGS_TTF_SHA256": 0, "COREFONTS_LICENSE_SHA256": 1,
	} {
		pins[key] = sha(want[1000*i : 1000*i+1000])
	}

	dir := t.TempDir()
	if err := fetchFonts(t.Context(), srv.Client(), pins, dir, []string{coreFontsDir}); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"courie32.exe": courier, "webdin32.exe": webdings,
		"cour.ttf": want[:1000], "couri.ttf": want[3000:4000], "Webdings.TTF": want[:1000], "Licen.TXT": want[1000:2000],
	} {
		if got, err := os.ReadFile(filepath.Join(dir, coreFontsDir, name)); err != nil || string(got) != string(data) {
			t.Errorf("%s: %d bytes, %v", name, len(got), err)
		}
	}
	for _, unlisted := range []string{"fontinst.exe", "fontinst.inf"} {
		if _, err := os.Stat(filepath.Join(dir, coreFontsDir, unlisted)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s, which the release does not list, installed: %v", unlisted, err)
		}
	}
	for _, a := range agents {
		if !strings.HasPrefix(a, "Go-http-client/") {
			t.Errorf("User-Agent %q, want Go's default", a)
		}
	}

	pins["COREFONTS_COURBI_SHA256"] = strings.Repeat("0", 64)
	other := t.TempDir()
	if err := fetchFonts(t.Context(), srv.Client(), pins, other, []string{coreFontsDir}); !errors.Is(err, errHashMismatch) || !strings.Contains(err.Error(), "courbi.ttf") {
		t.Errorf("a member of another hash: %v", err)
	}
	if _, err := os.Stat(filepath.Join(other, coreFontsDir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a release with a member of another hash installed: %v", err)
	}
}
