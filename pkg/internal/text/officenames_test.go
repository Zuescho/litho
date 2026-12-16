package text

import "testing"

// TestWithOfficeFamilies checks that under Office's names a family no face
// answers to, ending in a weight, resolves to the face of that style of
// its family or of the family's metric alias, a bold run to it too, that
// a family of the exact name wins, and that the index without Office's
// names resolves none of them so.
func TestWithOfficeFamilies(t *testing.T) {
	t.Parallel()
	plain := newTestFonts(t,
		fontFile{name: "selawik.ttf", data: familyFace("Selawik", "Regular", 400, false)},
		fontFile{name: "selawkl.ttf", data: familyFace("Selawik", "Light", 300, false)},
		fontFile{name: "selawksb.ttf", data: familyFace("Selawik", "Semibold", 600, false)},
		fontFile{name: "work.ttf", data: familyFace("Work", "Light", 300, false)},
		fontFile{name: "worklight.ttf", data: familyFace("Work Light", "Regular", 400, false)},
	)
	office := plain.WithOfficeFamilies()
	for _, tc := range []struct {
		family     string
		weight     int
		want       string
		wantWeight int
	}{
		{"Segoe UI Light", 400, "Selawik", 300},
		{"Segoe UI Light", 700, "Selawik", 300},
		{"Segoe UI Semibold", 400, "Selawik", 600},
		{"Selawik Light", 400, "Selawik", 300},
		{"Work Light", 400, "Work Light", 400},
	} {
		st := style()
		st.Families = []string{tc.family}
		st.Weight = tc.weight
		fc := office.Match(st)
		if fc.Family() != tc.want || fc.weight != tc.wantWeight {
			t.Errorf("%s %d: %s at %d, want %s at %d", tc.family, tc.weight, fc.Family(), fc.weight, tc.want, tc.wantWeight)
		}
		if tc.family != "Work Light" {
			if fc := plain.Match(st); fc.weight == tc.wantWeight && fc.Family() == tc.want && tc.wantWeight != 400 {
				t.Errorf("%s %d without Office's names: %s at %d", tc.family, tc.weight, fc.Family(), fc.weight)
			}
		}
	}
	if office.WithOfficeFamilies() != office || plain.ForConversion().WithOfficeFamilies() == nil {
		t.Errorf("WithOfficeFamilies on an Office index returns another")
	}
}

// TestOfficeStyleKey checks the legacy family a face answers to: its
// family and its style past regular, bold and italic.
func TestOfficeStyleKey(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ family, sub, want string }{
		{"Selawik", "Light", officeKeyPrefix + "selawiklight"},
		{"Work Sans", "Light Italic", officeKeyPrefix + "worksanslight"},
		{"Work Sans", "SemiBold", officeKeyPrefix + "worksanssemibold"},
		{"Arial", "Bold Italic", ""},
		{"Arial", "Regular", ""},
		{"Noto Sans", "Display", ""},
	} {
		if got := officeStyleKey(tc.family, tc.sub); got != tc.want {
			t.Errorf("%s %s: %q, want %q", tc.family, tc.sub, got, tc.want)
		}
	}
}
