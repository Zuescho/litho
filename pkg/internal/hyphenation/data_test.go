package hyphenation

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestSources_Unmodified checks that the files under patterns are the
// upstream files the generator pinned, and no others.
func TestSources_Unmodified(t *testing.T) {
	entries, err := os.ReadDir("patterns")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	var want []string
	for _, d := range sourceDigests {
		want = append(want, d.name)
		data, err := os.ReadFile(filepath.Join("patterns", d.name))
		if err != nil {
			t.Fatal(err)
		}
		if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != d.sha256 {
			t.Errorf("%s differs from the upstream file", d.name)
		}
	}
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Errorf("patterns holds %v, want %v", names, want)
	}
}
