package odp

import (
	"bytes"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/odf"
)

// TestReader_FieldBreakLine locks that a presentation adds the empty line
// after a break that follows a wrapped hyperlink unless its settings set
// IgnoreBreakAfterMultilineField true (see ignoresFieldBreak).
func TestReader_FieldBreakLine(t *testing.T) {
	for _, tc := range []struct {
		name, item string
		want       bool
	}{
		{"no settings", "", true},
		{"true", "true", false},
		{"false", "false", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := flat{}.bytes()
			if tc.item != "" {
				settings := `<office:settings xmlns:config="urn:oasis:names:tc:opendocument:xmlns:config:1.0">` +
					`<config:config-item-set config:name="ooo:configuration-settings">` +
					`<config:config-item config:name="IgnoreBreakAfterMultilineField" config:type="boolean">` + tc.item +
					`</config:config-item></config:config-item-set></office:settings>`
				src = bytes.Replace(src, []byte(`</office:meta>`), []byte(`</office:meta>`+settings), 1)
			}
			pkg, err := odf.Open(t.Context(), src, odf.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if got := newReader(t.Context(), pkg, nil).fieldBreakLine; got != tc.want {
				t.Errorf("fieldBreakLine = %v, want %v", got, tc.want)
			}
		})
	}
}
