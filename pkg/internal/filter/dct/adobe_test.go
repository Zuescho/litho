package dct_test

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/filter/dct"
)

// TestAdobeMarked checks the marker is found among other segments before the
// first scan alone, whatever its transform, and that a segment too short to
// be one, as [dct.Decode] reads it, or cut by the end of the data is not.
func TestAdobeMarked(t *testing.T) {
	t.Parallel()
	const (
		soi   = "\xFF\xD8"
		app0  = "\xFF\xE0\x00\x04ab"
		cmyk  = "\xFF\xEE\x00\x0EAdobe\x00\x64\x00\x00\x00\x00\x00"
		ycck  = "\xFF\xEE\x00\x0EAdobe\x00\x64\x00\x00\x00\x00\x02"
		short = "\xFF\xEE\x00\x07Adobe"
		scan  = "\xFF\xDA\x00\x02"
	)
	for _, tc := range []struct {
		name, data string
		want       bool
	}{
		{"CMYK", soi + cmyk, true},
		{"YCCK after another segment and a fill byte", soi + app0 + "\xFF" + ycck, true},
		{"none", soi + app0 + scan, false},
		{"after the scan", soi + scan + cmyk, false},
		{"too short", soi + short + scan, false},
		{"cut", soi + cmyk[:10], false},
		{"no JPEG", cmyk, false},
		{"empty", "", false},
	} {
		if got := dct.AdobeMarked([]byte(tc.data)); got != tc.want {
			t.Errorf("%s: %t, want %t", tc.name, got, tc.want)
		}
	}
}
