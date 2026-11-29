package odt

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// withSettings returns the flat document data with a set of compatibility
// options holding items, config:config-item elements; no set at all when
// items is nil.
func withSettings(data []byte, items *string) []byte {
	if items == nil {
		return data
	}
	return []byte(strings.Replace(string(data), "<office:font-face-decls>", `<office:settings xmlns:config="urn:oasis:names:tc:opendocument:xmlns:config:1.0">`+
		`<config:config-item-set config:name="ooo:configuration-settings">`+*items+`</config:config-item-set></office:settings><office:font-face-decls>`, 1))
}

// configItem returns a boolean config:config-item.
func configItem(name string, v bool) string {
	val := "false"
	if v {
		val = "true"
	}
	return `<config:config-item config:name="` + name + `" config:type="boolean">` + val + `</config:config-item>`
}

// TestConvert_ExternalLeading spaces Liberation Serif lines by the face's
// ascent, descent and line gap, the line gap left out when the document's
// compatibility options state AddExternalLeading false or leave it out.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, 12-point Liberation
//     Serif lines print 13.8 points apart without settings or under
//     AddExternalLeading true, 13.3 under false or a set of options that
//     leaves it out.
func TestConvert_ExternalLeading(t *testing.T) {
	body := `<text:p>one</text:p><text:p>two</text:p><text:p>three</text:p>`
	other := configItem("PrintTables", true)
	on, off := configItem("AddExternalLeading", true), configItem("AddExternalLeading", false)
	cases := []struct {
		name  string
		items *string
		pitch float64
	}{
		{"no settings", nil, 13.79},
		{"option on", &on, 13.79},
		{"option off", &off, 13.28},
		{"option left out", &other, 13.28},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := convertDoc(t, withSettings(doc{body: body}.flat(), tc.items), office.Options{})
			ls := lines(res.Pages[0])
			if len(ls) != 3 || !near(ls[1].y-ls[0].y, tc.pitch, 0.05) || !near(ls[2].y-ls[1].y, tc.pitch, 0.05) {
				t.Errorf("lines = %+v, want them %.2f apart", ls, tc.pitch)
			}
		})
	}
}
