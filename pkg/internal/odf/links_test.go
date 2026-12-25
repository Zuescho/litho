package odf

import "testing"

// TestPackage_LinkTarget checks that a link of a package loses the one step
// that leaves the package, that any other link stays as written, and that a
// flat document keeps all of them.
func TestPackage_LinkTarget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ href, want string }{
		{"../other.docx", "other.docx"},
		{"../sub/a%20b.docx?q=../x#s", "sub/a%20b.docx?q=../x#s"},
		{"../../up.docx", "../up.docx"},
		{"../../../up.docx", "../../up.docx"},
		{"./../other.docx", "other.docx"},
		{"../.hidden", ".hidden"},
		{"../a:b.docx", "./a:b.docx"},
		{"../a/b:c.docx", "a/b:c.docx"},
		{"..//host/x", ".//host/x"},
		{"../", "./"},
		{"../#s", "./#s"},
		{"..", "."},
		{"..#s", ".#s"},
		{"..?q", ".?q"},
		{"..other.docx", "..other.docx"},
		{"other.docx", "other.docx"},
		{"./other.docx", "./other.docx"},
		{"sub/../../other.docx", "sub/../../other.docx"},
		{"", ""},
		{"#Sheet2.A1", "#Sheet2.A1"},
		{"#../x", "#../x"},
		{"?q", "?q"},
		{"/abs/x.docx", "/abs/x.docx"},
		{"//host/../x", "//host/../x"},
		{"https://example.com/../x", "https://example.com/../x"},
		{"file:///C:/x.docx", "file:///C:/x.docx"},
		{"mailto:a@example.com", "mailto:a@example.com"},
	} {
		if got := (&Package{}).LinkTarget(tc.href); got != tc.want {
			t.Errorf("package: %q gives %q, want %q", tc.href, got, tc.want)
		}
		if got := (&Package{Flat: true}).LinkTarget(tc.href); got != tc.href {
			t.Errorf("flat: %q gives %q, want it unchanged", tc.href, got)
		}
	}
}
