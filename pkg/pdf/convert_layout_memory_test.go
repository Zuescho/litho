package pdf

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// spacedTable returns an HTML table of rows rows of two cells, its tags on
// lines of their own: white space between every two table boxes, which
// the table fix-up drops (CSS 2.1, 17.2.1).
func spacedTable(rows int) string {
	var b strings.Builder
	b.WriteString("<table>\n")
	for r := range rows {
		fmt.Fprintf(&b, "<tr>\n  <td>%d</td>\n  <td>cell</td>\n</tr>\n", r)
	}
	b.WriteString("</table>\n")
	return b.String()
}

// TestConvert_DroppedTableSpacesLeaveTheBudget pins that the white space
// boxes the table fix-up drops give their charge back: a table whose tags
// stand on lines of their own converts under a budget that holding the
// dropped boxes would pass, to the bytes the default budget writes.
func TestConvert_DroppedTableSpacesLeaveTheBudget(t *testing.T) {
	if raceEnabled {
		t.Skip("measures the memory account, not races: the account is the same without the detector")
	}
	t.Parallel()
	dir := convertFontDir(t)
	src := []byte(spacedTable(3000))
	want, full, err := convertPeak(t, formatHTML, src, WithConvertFontDirs(dir))
	if err != nil {
		t.Fatal(err)
	}
	// The dropped boxes held, the table peaks at 74.7 MB; given back, at
	// 50.9 MB.
	const limit = 60 << 20
	got, low, err := convertPeak(t, formatHTML, src, WithConvertFontDirs(dir), WithConvertLimits(models.Limits{MaxConvertMemoryBytes: limit}))
	t.Logf("peak %d bytes under the default budget, %d under %d: %v", full, low, limit, err)
	if err != nil {
		t.Fatalf("under %d bytes: %v", limit, err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("under %d bytes: %d bytes of PDF, not the %d the default budget writes", limit, len(got), len(want))
	}
}

// TestConvert_GlyphsCostWhatTheyHold pins that a laid-out glyph costs the
// budget what it holds: a document of 1,000 paragraphs of 1,080 Latin
// characters converts under a budget that charging each glyph its old 48
// bytes would pass, to the bytes the default budget writes.
func TestConvert_GlyphsCostWhatTheyHold(t *testing.T) {
	if raceEnabled {
		t.Skip("measures the memory account, not races: the account is the same without the detector")
	}
	t.Parallel()
	dir := convertFontDir(t)
	src := []byte(strings.Repeat("<p>"+strings.Repeat("lorem ipsum dolor sit amet ", 40)+"</p>\n", 1000))
	want, full, err := convertPeak(t, formatHTML, src, WithConvertFontDirs(dir))
	if err != nil {
		t.Fatal(err)
	}
	// At 48 bytes a glyph, the document peaks at 73.3 MB; at what a glyph
	// holds, at 57 MB.
	const limit = 64 << 20
	got, low, err := convertPeak(t, formatHTML, src, WithConvertFontDirs(dir), WithConvertLimits(models.Limits{MaxConvertMemoryBytes: limit}))
	t.Logf("peak %d bytes under the default budget, %d under %d: %v", full, low, limit, err)
	if err != nil {
		t.Fatalf("under %d bytes: %v", limit, err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("under %d bytes: %d bytes of PDF, not the %d the default budget writes", limit, len(got), len(want))
	}
}
