package office

import "testing"

// TestFileName checks that a path of any system gives its file name alone,
// without what does not print, and the name without its extension.
func TestFileName(t *testing.T) {
	t.Parallel()
	for in, want := range map[string][2]string{
		"budget.xlsx":                 {"budget.xlsx", "budget"},
		"/tmp/9f1c/budget.v2.xlsx":    {"budget.v2.xlsx", "budget.v2"},
		`C:\\Users\\bob\\budget.xlsx`: {"budget.xlsx", "budget"},
		"Résumé 1.docx":               {"Résumé 1.docx", "Résumé 1"},
		"a\x00\nb\xff.csv":            {"ab.csv", "ab"},
		"budget":                      {"budget", "budget"},
		".csv":                        {".csv", ".csv"},
		"folder/":                     {"", ""},
		"":                            {"", ""},
	} {
		name := FileName(in)
		if stem := FileStem(name); name != want[0] || stem != want[1] {
			t.Errorf("%q: %q and %q, want %q", in, name, stem, want)
		}
	}
}
