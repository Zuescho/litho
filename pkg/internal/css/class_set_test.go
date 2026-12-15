package css

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestHasClass_LongListMatchesAsScan tests a class attribute past
// scannedClassBytes through its set exactly as a scan of it tests it, in
// quirks mode and out of it.
func TestHasClass_LongListMatchesAsScan(t *testing.T) {
	var b strings.Builder
	seps := []string{" ", "\t", "\n", "  ", "\f", "\r"}
	for i := range 400 {
		fmt.Fprintf(&b, "%sCls%d", seps[i%len(seps)], i)
	}
	list := b.String() + " "
	if len(list) <= scannedClassBytes {
		t.Fatalf("list of %d bytes is not past %d", len(list), scannedClassBytes)
	}
	wants := []string{"Cls0", "cls0", "CLS399", "Cls399", "Cls400", "Cls", "", "Cls12 ", "Cls 12", "x"}
	for _, quirks := range []bool{false, true} {
		m := newMatcher("", maxComputeSteps, quirks, nil)
		n := &html.Node{Type: html.ElementNode, Data: "p", Attr: []html.Attribute{{Key: "class", Val: list}}}
		for _, w := range wants {
			if got, want := m.hasClass(n, list, w), hasWord(list, w, quirks); got != want {
				t.Errorf("quirks %v, class %q: set %v, scan %v", quirks, w, got, want)
			}
		}
	}
}

// TestHasClass_LongListSplitOnce splits a long class attribute into its set
// once, however many classes are tested against it, and charges the set
// to the conversion's budget once: a style sheet naming each of the n
// classes of an element costs n tests of constant time, not n scans of the
// attribute.
func TestHasClass_LongListSplitOnce(t *testing.T) {
	const classes = 4096
	var b strings.Builder
	for i := range classes {
		fmt.Fprintf(&b, "k%d ", i)
	}
	list := b.String()
	_, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 1 << 30})
	defer done()
	m := newMatcher("", maxComputeSteps, false, nil)
	m.mem = mem
	n := &html.Node{Type: html.ElementNode, Data: "p", Attr: []html.Attribute{{Key: "class", Val: list}}}
	for i := range classes {
		if !m.hasClass(n, list, fmt.Sprintf("k%d", i)) {
			t.Fatalf("class k%d not found", i)
		}
	}
	if got, want := mem.Held(), int64(classes*classSetCost); got != want {
		t.Errorf("budget holds %d bytes after %d tests, want %d (one set of %d classes)", got, classes, want, classes)
	}
}
