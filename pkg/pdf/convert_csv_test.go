package pdf

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestConvert_CSVSeparators checks that the fields of a CSV source end at
// the separators asked for, at the one the text uses by default, and that
// a separator inside quotes is text.
func TestConvert_CSVSeparators(t *testing.T) {
	t.Parallel()
	dir := convertFontDir(t)
	src := "a;b,c\n\"x;y\";z\n"
	tests := []struct {
		name string
		opts []CSVOption
		// want are the fields of the page's text, the footer an
		// artifact.
		want []string
	}{
		// The quote that a semicolon follows does not close the field
		// under a comma alone: it is text, and so is the opening one.
		{"comma", []CSVOption{WithCSVSeparators(',')}, []string{"a;b", "c", "\"x;y\";z"}},
		{"default", nil, []string{"a", "b,c", "x;y", "z"}},
		{"semicolon", []CSVOption{WithCSVSeparators(';')}, []string{"a", "b,c", "x;y", "z"}},
		{"both", []CSVOption{WithCSVSeparators(',', ';')}, []string{"a", "b", "c", "x;y", "z"}},
	}
	for _, tt := range tests {
		pages, _ := convertedPages(t, FromCSV(strings.NewReader(src), append([]CSVOption{WithConvertFontDirs(dir)}, tt.opts...)...))
		if len(pages) != 1 || strings.Join(tt.want, " ") != pages[0] {
			t.Errorf("%s: %q, want %q", tt.name, pages, tt.want)
		}
	}
	for _, r := range []rune{'"', '\n', '\r', '�'} {
		_, err := FromCSV(strings.NewReader(src), WithConvertFontDirs(dir), WithCSVSeparators(r)).WriteTo(context.Background(), &bytes.Buffer{})
		if !errors.Is(err, ErrInvalidConvertOptions) {
			t.Errorf("separator %q: err = %v, want ErrInvalidConvertOptions", r, err)
		}
	}
}

// TestConvert_CSVTypeDetection checks that a field that reads as a number
// is laid out as one by default and as the file's text without detection.
func TestConvert_CSVTypeDetection(t *testing.T) {
	t.Parallel()
	dir := convertFontDir(t)
	src := "zip,code\n007,1e3\n"
	for detect, want := range map[bool]string{true: "zip code 7 1.00E+03", false: "zip code 007 1e3"} {
		pages, _ := convertedPages(t, FromCSV(strings.NewReader(src), WithConvertFontDirs(dir), WithCSVTypeDetection(detect)))
		if len(pages) != 1 || pages[0] != want {
			t.Errorf("detection %v: %q, want %q", detect, pages, want)
		}
	}
}

// TestConvert_CSVLocale checks that WithLocale reads and shows a CSV
// source's values in the locale's syntax, that the default and en-US
// write the same bytes as no option, and that a value outside the Locale
// constants fails the conversion.
func TestConvert_CSVLocale(t *testing.T) {
	t.Parallel()
	dir := convertFontDir(t)
	src := "n,d\n\"1.234,5\",13.01.2026\n"
	pages, _ := convertedPages(t, FromCSV(strings.NewReader(src), WithConvertFontDirs(dir), WithLocale(models.LocaleDeDE)))
	if want := "n d 1234,5 13.01.26"; len(pages) != 1 || pages[0] != want {
		t.Errorf("de-DE: %q, want %q", pages, want)
	}
	write := func(opts ...CSVOption) []byte {
		var b bytes.Buffer
		if _, err := FromCSV(strings.NewReader(src), append([]CSVOption{WithConvertFontDirs(dir)}, opts...)...).WriteTo(context.Background(), &b); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	plain := write()
	for _, loc := range []models.Locale{"", models.LocaleEnUS} {
		if !bytes.Equal(write(WithLocale(loc)), plain) {
			t.Errorf("locale %q writes other bytes than no option", loc)
		}
	}
	for _, loc := range []models.Locale{"de", "de_DE", "xx-YY", "de-de"} {
		_, err := FromCSV(strings.NewReader(src), WithConvertFontDirs(dir), WithLocale(loc)).WriteTo(context.Background(), &bytes.Buffer{})
		if !errors.Is(err, ErrInvalidConvertOptions) {
			t.Errorf("locale %q: err = %v, want ErrInvalidConvertOptions", loc, err)
		}
	}
}

// TestConvert_LocaleRefusalQuotesACutTag refuses a locale tag of a
// megabyte with an error that quotes its first bytes alone: an error
// message does not grow with the caller's argument.
func TestConvert_LocaleRefusalQuotesACutTag(t *testing.T) {
	t.Parallel()
	tag := models.Locale(strings.Repeat("x", 1<<20))
	_, err := FromCSV(strings.NewReader("a\n"), WithLocale(tag)).WriteTo(context.Background(), &bytes.Buffer{})
	if !errors.Is(err, ErrInvalidConvertOptions) {
		t.Fatalf("err = %v, want ErrInvalidConvertOptions", err)
	}
	if n := len(err.Error()); n > 1<<10 {
		t.Errorf("the refusal is %d bytes long", n)
	}
}

// TestConvert_TextEncodings checks how the characters of a text and of a
// CSV source are read: the byte order mark, then UTF-8, then the code page
// of the locale's language, else Windows-1252 with a warning.
func TestConvert_TextEncodings(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	for _, tc := range []struct {
		name, src string
		locale    models.Locale
		want      string
		warned    bool
	}{
		{"UTF-8", "caf\u00e9", "", "caf\u00e9", false},
		{"UTF-8 under a locale", "caf\u00e9", "pl-PL", "caf\u00e9", false},
		{"UTF-16", "\xff\xfec\x00a\x00f\x00\xe9\x00", "", "caf\u00e9", false},
		{"Windows-1252", "caf\xe9", "", "caf\u00e9", true},
		{"Windows-1252 under fr-FR", "caf\xe9", "fr-FR", "caf\u00e9", true},
		{"Windows-1254 under tr-TR", "\xfd\xfe", "tr-TR", "\u0131\u015f", false},
	} {
		var optsText []TextOption
		var optsCSV []CSVOption
		if tc.locale != "" {
			optsText, optsCSV = append(optsText, WithLocale(tc.locale)), append(optsCSV, WithLocale(tc.locale))
		}
		for kind, c := range map[string]*Conversion{
			"text": FromText(strings.NewReader(tc.src), append(optsText, fonts)...),
			"csv":  FromCSV(strings.NewReader(tc.src), append(optsCSV, fonts)...),
		} {
			var out bytes.Buffer
			rep, err := c.WriteTo(context.Background(), &out)
			if err != nil {
				t.Errorf("%s, %s: %v", tc.name, kind, err)
				continue
			}
			warned := false
			for _, w := range rep.Warnings {
				warned = warned || w.Code == models.WarningEncodingGuessed
			}
			if warned != tc.warned {
				t.Errorf("%s, %s: warned %v, want %v: %+v", tc.name, kind, warned, tc.warned, rep.Warnings)
			}
			r, err := Open(context.Background(), bytes.NewReader(out.Bytes()), int64(out.Len()))
			if err != nil {
				t.Fatal(err)
			}
			text, err := r.ExtractText(context.Background(), 1)
			if err != nil || !strings.Contains(text, tc.want) {
				t.Errorf("%s, %s: text %q, %v, want %q", tc.name, kind, text, err, tc.want)
			}
			r.Close()
		}
	}
}
