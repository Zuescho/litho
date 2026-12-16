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

// TestFetchFonts_CoreFontsFromTheirPackages serves test packages under
// the names of the corefonts release and checks that the fetch installs
// each package whole with the members of its cabinet, refuses a member of
// another hash, and sends Go's default User-Agent.
func TestFetchFonts_CoreFontsFromTheirPackages(t *testing.T) {
	t.Parallel()
	packed, want := testLZXStream()
	// Each package's members by the pins of their hashes, in cabinet order:
	// member i holds want's ith thousand bytes.
	type member struct{ name, pin string }
	packages := []struct {
		name, pin string
		members   []member
		extra     string
	}{
		{"courie32.exe", "COREFONTS_COURIER_SHA256", []member{
			{"cour.ttf", "COREFONTS_COUR_SHA256"}, {"courbd.ttf", "COREFONTS_COURBD_SHA256"},
			{"courbi.ttf", "COREFONTS_COURBI_SHA256"}, {"couri.ttf", "COREFONTS_COURI_SHA256"},
		}, "fontinst.exe"},
		{"webdin32.exe", "COREFONTS_WEBDINGS_SHA256", []member{
			{"Webdings.TTF", "COREFONTS_WEBDINGS_TTF_SHA256"}, {"Licen.TXT", "COREFONTS_LICENSE_SHA256"},
		}, "fontinst.inf"},
		{"verdan32.exe", "COREFONTS_VERDANA_SHA256", []member{
			{"Verdana.TTF", "COREFONTS_VERDANA_TTF_SHA256"}, {"Verdanab.TTF", "COREFONTS_VERDANAB_SHA256"},
			{"Verdanai.TTF", "COREFONTS_VERDANAI_SHA256"}, {"Verdanaz.TTF", "COREFONTS_VERDANAZ_SHA256"},
		}, "fontinst.exe"},
		{"arialb32.exe", "COREFONTS_ARIALBLACK_SHA256", []member{
			{"AriBlk.TTF", "COREFONTS_ARIBLK_SHA256"},
		}, "fontinst.exe"},
		{"trebuc32.exe", "COREFONTS_TREBUCHET_SHA256", []member{
			{"trebuc.ttf", "COREFONTS_TREBUC_SHA256"}, {"Trebucbd.ttf", "COREFONTS_TREBUCBD_SHA256"},
			{"trebucbi.ttf", "COREFONTS_TREBUCBI_SHA256"}, {"trebucit.ttf", "COREFONTS_TREBUCIT_SHA256"},
		}, "fontinst.exe"},
	}
	pins := variableFontPins(nil)
	served := map[string][]byte{}
	installed := map[string][]byte{}
	for _, p := range packages {
		var names []string
		for i, m := range p.members {
			names = append(names, m.name)
			pins[m.pin] = sha(want[1000*i : 1000*i+1000])
			installed[m.name] = want[1000*i : 1000*i+1000]
		}
		cab := testCabinet(packed, len(want), append(names, p.extra)...)
		served["/corefonts/"+p.name], installed[p.name] = cab, cab
		pins[p.pin] = sha(cab)
	}
	var (
		mu     sync.Mutex
		agents []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		agents = append(agents, r.UserAgent())
		mu.Unlock()
		data, ok := served[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data) //nolint:errcheck // the client reports a short body
	}))
	t.Cleanup(srv.Close)
	pins["COREFONTS_URL"] = srv.URL + "/corefonts/"

	dir := t.TempDir()
	if err := fetchFonts(t.Context(), srv.Client(), pins, dir, []string{coreFontsDir}); err != nil {
		t.Fatal(err)
	}
	for name, data := range installed {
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
