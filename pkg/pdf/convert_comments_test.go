package pdf

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// commentsODT is a flat ODT with a comment on a range, its reply and a
// resolved comment on a point.
func commentsODT() string {
	ann := func(name, who, text, extra string) string {
		n := ""
		if name != "" {
			n = ` office:name="` + name + `"`
		}
		return `<office:annotation` + n + extra + `><dc:creator>` + who + `</dc:creator><dc:date>2026-03-01T10:30:00</dc:date><text:p>` + text + `</text:p></office:annotation>`
	}
	return wordODT("", `<text:p>Revenue `+ann("c", "Ada", "Is this right?", "")+ann("r", "Grace", "Yes.", ` loext:parent-name="c"`)+
		`grew<office:annotation-end office:name="c"/> twelve`+ann("", "Alan", "Done.", ` loext:resolved="true"`)+` percent.</text:p>`)
}

// TestConvert_Comments checks that WithComments writes the comments of an
// ODT source as Text annotations, with the reply and the resolved state
// of their threads, and that without it, the default, the PDF holds none.
func TestConvert_Comments(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	src := strings.Replace(commentsODT(), `office:version="1.3"`, `xmlns:loext="urn:org:documentfoundation:names:experimental:office:xmlns:loext:1.0" office:version="1.3"`, 1)
	for _, tc := range []struct {
		name string
		c    *Conversion
		want []string
	}{
		{"annotations", FromODT(strings.NewReader(src), fonts, WithComments(models.CommentsAnnotations)), []string{"Text Is this right?", "Text Yes.", "Text Done.", "Text Completed"}},
		{"hidden", FromODT(strings.NewReader(src), fonts, WithComments(models.CommentsHidden)), nil},
		{"default", FromODT(strings.NewReader(src), fonts), nil},
	} {
		ctx := context.Background()
		var out bytes.Buffer
		if _, err := tc.c.WriteTo(ctx, &out); err != nil {
			t.Fatalf("%s: WriteTo: %v", tc.name, err)
		}
		r, err := Open(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()))
		if err != nil {
			t.Fatalf("%s: Open: %v", tc.name, err)
		}
		annots, err := r.ExtractAnnotations(ctx, 1)
		r.Close()
		if err != nil {
			t.Fatalf("%s: ExtractAnnotations: %v", tc.name, err)
		}
		var got []string
		for _, a := range annots {
			got = append(got, a.Subtype+" "+a.Contents)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: annotations %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestConvert_CommentsRemediate checks that a conversion with comments
// remediates to PDF/A-2b and PDF/UA-1 with nothing left.
func TestConvert_CommentsRemediate(t *testing.T) {
	t.Parallel()
	src := strings.Replace(commentsODT(), `office:version="1.3"`, `xmlns:loext="urn:org:documentfoundation:names:experimental:office:xmlns:loext:1.0" office:version="1.3"`, 1)
	c := FromODT(strings.NewReader(src), WithConvertFontDirs(convertFontDir(t)), WithComments(models.CommentsAnnotations), WithDefaultLanguage("en"))
	out, report, err := convertAndRemediate(context.Background(), c, "1.7", models.PDFA2b, models.PDFUA1, "en", "Comments")
	if err != nil {
		t.Fatalf("remediating: %v", err)
	}
	for _, v := range report.ResidualViolations() {
		t.Errorf("residual: %s %s: %s", v.Specification, v.Clause, v.Description)
	}
	r, err := Open(context.Background(), bytes.NewReader(out), int64(len(out)))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if annots, err := r.ExtractAnnotations(context.Background(), 1); err != nil || len(annots) != 4 {
		t.Errorf("remediated output: %d annotations, %v", len(annots), err)
	}
}

// commentsODS is a flat ODS whose cell A1 holds a note.
func commentsODS() string {
	return `<?xml version="1.0" encoding="UTF-8"?><office:document xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" ` +
		`xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" ` +
		`xmlns:dc="http://purl.org/dc/elements/1.1/" office:version="1.3" office:mimetype="application/vnd.oasis.opendocument.spreadsheet">` +
		`<office:body><office:spreadsheet><table:table table:name="S"><table:table-row><table:table-cell office:value-type="string">` +
		`<office:annotation><dc:creator>Ada</dc:creator><dc:date>2026-03-01T10:30:00</dc:date><text:p>Check this.</text:p></office:annotation>` +
		`<text:p>Revenue</text:p></table:table-cell></table:table-row></table:table></office:spreadsheet></office:body></office:document>`
}

// TestConvert_SheetCommentsRemediate checks that WithComments writes the
// note of a sheet's cell as a Text annotation, and that the file
// remediates to PDF/A-2b and PDF/UA-1 with nothing left.
func TestConvert_SheetCommentsRemediate(t *testing.T) {
	t.Parallel()
	c := FromODS(strings.NewReader(commentsODS()), WithConvertFontDirs(convertFontDir(t)), WithComments(models.CommentsAnnotations), WithDefaultLanguage("en"))
	out, report, err := convertAndRemediate(context.Background(), c, "1.7", models.PDFA2b, models.PDFUA1, "en", "Notes")
	if err != nil {
		t.Fatalf("remediating: %v", err)
	}
	for _, v := range report.ResidualViolations() {
		t.Errorf("residual: %s %s: %s", v.Specification, v.Clause, v.Description)
	}
	r, err := Open(context.Background(), bytes.NewReader(out), int64(len(out)))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	annots, err := r.ExtractAnnotations(context.Background(), 1)
	if err != nil || len(annots) != 1 || annots[0].Subtype != "Text" || annots[0].Contents != "Check this." {
		t.Errorf("remediated output: annotations %+v, %v", annots, err)
	}
}

// TestConvert_CommentsMarginRemediate checks that WithComments prints the
// comments of an ODT source in the margin as text of the page, with no
// annotation, and that the file remediates to PDF/A-2b and PDF/UA-1 with
// nothing left; and that a spreadsheet refuses the margin.
func TestConvert_CommentsMarginRemediate(t *testing.T) {
	t.Parallel()
	src := strings.Replace(commentsODT(), `office:version="1.3"`, `xmlns:loext="urn:org:documentfoundation:names:experimental:office:xmlns:loext:1.0" office:version="1.3"`, 1)
	c := FromODT(strings.NewReader(src), WithConvertFontDirs(convertFontDir(t)), WithComments(models.CommentsMargin), WithDefaultLanguage("en"))
	out, report, err := convertAndRemediate(context.Background(), c, "1.7", models.PDFA2b, models.PDFUA1, "en", "Comments")
	if err != nil {
		t.Fatalf("remediating: %v", err)
	}
	for _, v := range report.ResidualViolations() {
		t.Errorf("residual: %s %s: %s", v.Specification, v.Clause, v.Description)
	}
	r, err := Open(context.Background(), bytes.NewReader(out), int64(len(out)))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if annots, err := r.ExtractAnnotations(context.Background(), 1); err != nil || len(annots) != 0 {
		t.Errorf("annotations %+v, %v: want none", annots, err)
	}
	txt, err := r.ExtractText(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Is this right?", "Yes.", "Done.", "Ada", "Grace"} {
		if !strings.Contains(txt, want) {
			t.Errorf("page text lacks %q: %q", want, txt)
		}
	}
	_, err = FromODS(strings.NewReader(commentsODS()), WithConvertFontDirs(convertFontDir(t)), WithComments(models.CommentsMargin)).WriteTo(context.Background(), &bytes.Buffer{})
	if !errors.Is(err, ErrInvalidConvertOptions) {
		t.Errorf("a spreadsheet in the margin: %v, want ErrInvalidConvertOptions", err)
	}
}

// TestConvert_CommentsMarginRefusedBeforeTheSource checks that comments in
// the margin, which a spreadsheet and a presentation do not print, are
// refused as the caller's option before the source is read: a source that
// is no package at all fails on the option, not on its bytes.
func TestConvert_CommentsMarginRefusedBeforeTheSource(t *testing.T) {
	t.Parallel()
	margin := WithComments(models.CommentsMargin)
	for name, c := range map[string]*Conversion{
		"XLSX": FromXLSX(strings.NewReader("not a zip"), margin),
		"ODS":  FromODS(strings.NewReader("not a zip"), margin),
		"PPTX": FromPPTX(strings.NewReader("not a zip"), margin),
		"ODP":  FromODP(strings.NewReader("not a zip"), margin),
	} {
		_, err := c.WriteTo(context.Background(), &bytes.Buffer{})
		if !errors.Is(err, ErrInvalidConvertOptions) || !strings.Contains(err.Error(), "comments in the margin") {
			t.Errorf("%s: %v, want the option refused", name, err)
		}
	}
}
