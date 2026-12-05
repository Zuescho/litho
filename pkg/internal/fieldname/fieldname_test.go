package fieldname

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/warn"
)

// joined is the fully qualified name of the fields whose partial names are
// partials, root first, built as ISO 32000-1, 12.7.3.2 describes it: the names
// that are not empty, joined by periods.
func joined(partials []string) string {
	var named []string
	for _, p := range partials {
		if p != "" {
			named = append(named, p)
		}
	}
	return strings.Join(named, ".")
}

// TestCursorFollowsTheBuiltName pins that a cursor answers what the built name
// answers: Equal whether the name is a target, Below whether a field under it
// can be named as one, over random paths drawn from pieces of the targets,
// periods and empty names included.
func TestCursorFollowsTheBuiltName(t *testing.T) {
	t.Parallel()

	rng := rand.New(rand.NewPCG(1, 2))
	pieces := []string{"", "a", "b", "ab", "a.b", ".", "aa", "é", "Signature1"}
	for range 300 {
		var names []string
		for range 1 + rng.IntN(6) {
			var parts []string
			for range rng.IntN(4) {
				parts = append(parts, pieces[rng.IntN(len(pieces))])
			}
			names = append(names, joined(parts))
		}
		targets := NewTargets(names...)
		match := targets.Match()
		for range 50 {
			c, path := targets.Root(), (*Path)(nil)
			var partials []string
			for range rng.IntN(5) {
				p := pieces[rng.IntN(len(pieces))]
				partials = append(partials, p)
				c, path = targets.Child(c, p), path.Child(p)
			}
			name := joined(partials)
			wantEqual := slices.Contains(names, name)
			wantBelow := name == "" || slices.ContainsFunc(names, func(n string) bool { return strings.HasPrefix(n, name+".") })
			if got := targets.Equal(c); got != wantEqual {
				t.Fatalf("targets %q, path %q: Equal = %v, want %v", names, partials, got, wantEqual)
			}
			if got := targets.Below(c); got != wantBelow {
				t.Fatalf("targets %q, path %q: Below = %v, want %v", names, partials, got, wantBelow)
			}
			if got := match.Equal(path); got != wantEqual {
				t.Fatalf("targets %q, path %q: Match.Equal = %v, want %v", names, partials, got, wantEqual)
			}
			if got := path.Build(-1); got != name {
				t.Fatalf("path %q builds %q, want %q", partials, got, name)
			}
			if got := path.Size(); got != len(name) {
				t.Fatalf("path %q: Size = %d, want %d", partials, got, len(name))
			}
		}
	}
}

// TestPathShownBuildsWhatAMessageShows pins that Shown quotes a name as
// warn.Shown does, whatever its length, and Build(limit) its first bytes.
func TestPathShownBuildsWhatAMessageShows(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("é", 400)
	path := (*Path)(nil).Child(long).Child("kid")
	full := long + ".kid"
	if got, want := path.Shown(), warn.Shown(full); got != want {
		t.Errorf("Shown = %q, want %q", got, want)
	}
	if got := path.Build(10); got != full[:10] {
		t.Errorf("Build(10) = %q, want %q", got, full[:10])
	}
	short := (*Path)(nil).Child("a").Child("b")
	if got := short.Shown(); got != "a.b" {
		t.Errorf("Shown = %q, want a.b", got)
	}
}

// TestTextStopsAtItsBound pins that Text hands out names while they fit, and
// that Cut gives the first bytes what is left holds, on a character boundary.
func TestTextStopsAtItsBound(t *testing.T) {
	t.Parallel()

	text := &Text{left: 10}
	p := (*Path)(nil).Child("abcd")
	for range 2 {
		if name, ok := text.Name(p); !ok || name != "abcd" {
			t.Fatalf("Name = %q, %v, want abcd within the bound", name, ok)
		}
	}
	if name, ok := text.Name(p); ok {
		t.Fatalf("Name = %q past the bound", name)
	}
	if got := text.Cut((*Path)(nil).Child("é" + "x")); got != "é" {
		t.Errorf("Cut with 2 bytes left = %q, want é", got)
	}
	text = &Text{left: 3}
	if got := text.Cut((*Path)(nil).Child("aé")); got != "aé" {
		t.Errorf("Cut = %q, want aé", got)
	}
	text = &Text{left: 2}
	if got := text.Cut((*Path)(nil).Child("aé")); got != "a" {
		t.Errorf("Cut = %q, want a, cut before the character it splits", got)
	}
}
