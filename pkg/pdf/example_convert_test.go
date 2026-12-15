package pdf_test

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log"
	"strings"

	"github.com/gotenberg/litho/pkg/models"
	"github.com/gotenberg/litho/pkg/pdf"
)

// ExampleFromCSV lays a CSV file out as LibreOffice Calc prints it, on
// Letter paper, and reads what the conversion reports.
func ExampleFromCSV() {
	src := "Item,Quantity,Price\nPaper,500,4.99\nToner,2,79.50\n"
	var out bytes.Buffer
	report, err := pdf.FromCSV(strings.NewReader(src),
		pdf.WithConvertFontDirs("testdata/fonts"),
		pdf.WithDefaultPaper(models.PaperLetter),
	).WriteTo(context.Background(), &out)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(report.Pages, "page")
	// Output:
	// 1 page
}

// ExampleFromImage makes a PDF of a PNG picture: one page of the picture's
// size, 96 pixels an inch when the file states no resolution, scaled down
// to fit A4 paper when the caller asks for one.
func ExampleFromImage() {
	var picture bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 1200, 600))
	for y := range 600 {
		for x := range 1200 {
			img.Set(x, y, color.RGBA{R: uint8(x / 5), G: 90, B: uint8(y / 3), A: 255})
		}
	}
	if err := png.Encode(&picture, img); err != nil {
		log.Fatal(err)
	}

	var out bytes.Buffer
	report, err := pdf.FromImage(bytes.NewReader(picture.Bytes()),
		pdf.WithConvertFontDirs("testdata/fonts"),
		pdf.WithPaper(models.PaperA4),
	).WriteTo(context.Background(), &out)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(report.Pages, "page,", len(report.Warnings), "warnings")
	// Output:
	// 1 page, 0 warnings
}

// ExampleFromDOCX converts a DOCX document set in Calibri where no face of
// Calibri, nor Carlito, its metric-compatible family, is installed: the
// text prints in another family, and the report names the family it
// lacked. Install Calibri or Carlito, or name the directory that holds it,
// and the entry goes away.
func ExampleFromDOCX() {
	docx := minimalDOCX(`<w:p><w:r><w:rPr><w:rFonts w:ascii="Calibri" w:hAnsi="Calibri"/></w:rPr><w:t>Quarterly report</w:t></w:r></w:p>`)
	var out bytes.Buffer
	report, err := pdf.FromDOCX(bytes.NewReader(docx),
		pdf.WithConvertFontDirs("testdata/fonts"),
	).WriteTo(context.Background(), &out)
	if err != nil {
		log.Fatal(err)
	}
	for _, f := range report.MissingFonts {
		fmt.Printf("%s drawn in another family, same widths: %v\n", f.Family, f.Compatible)
	}
	// Output:
	// Calibri drawn in another family, same widths: false
}

// ExampleConversion_WriteTo tells the kinds of refusal apart: the memory
// budget and the output bound, which a larger bound lets through, a cap on
// the source, and a failure of the host, which is no fault of the input.
func ExampleConversion_WriteTo() {
	explain := func(err error) {
		switch {
		case err == nil:
			fmt.Println("converted")
		case errors.Is(err, pdf.ErrConvertMemoryBudget):
			fmt.Println("refused by the memory budget")
		case errors.Is(err, pdf.ErrConvertOutputTooLarge):
			fmt.Println("refused by the output bound")
		case pdf.IsInvalidInput(err):
			fmt.Println("refused: the input is at fault")
		default:
			fmt.Println("failed: the host is at fault")
		}
	}
	page := "<p>" + strings.Repeat("A paragraph of words. ", 40) + "</p>"
	src := strings.Repeat(page, 2000)
	fonts := pdf.WithConvertFontDirs("testdata/fonts")

	_, err := pdf.FromHTML(strings.NewReader(src), fonts,
		pdf.WithConvertLimits(models.Limits{MaxConvertMemoryBytes: 8 << 20}),
	).WriteTo(context.Background(), io.Discard)
	explain(err)

	_, err = pdf.FromHTML(strings.NewReader(page), fonts,
		pdf.WithConvertLimits(models.Limits{MaxConvertOutputBytes: 1 << 10}),
	).WriteTo(context.Background(), io.Discard)
	explain(err)

	_, err = pdf.FromHTML(strings.NewReader(src), fonts,
		pdf.WithConvertLimits(models.Limits{MaxConvertInputBytes: 64 << 10}),
	).WriteTo(context.Background(), io.Discard)
	explain(err)

	_, err = pdf.FromHTML(strings.NewReader(page), fonts).WriteTo(context.Background(), failingWriter{})
	explain(err)

	_, err = pdf.FromHTML(strings.NewReader(page), fonts).WriteTo(context.Background(), io.Discard)
	explain(err)
	// Output:
	// refused by the memory budget
	// refused by the output bound
	// refused: the input is at fault
	// failed: the host is at fault
	// converted
}

// failingWriter is a destination that refuses every write, as a full disk
// does.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("no space left on device") }

// minimalDOCX returns a DOCX package whose body holds body.
func minimalDOCX(body string) []byte {
	parts := []struct{ name, data string }{
		{"[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`},
		{"_rels/.rels", `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/document.xml", `<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body + `</w:body></w:document>`},
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, p := range parts {
		w, err := zw.Create(p.name)
		if err != nil {
			log.Fatal(err)
		}
		if _, err := w.Write([]byte(p.data)); err != nil {
			log.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		log.Fatal(err)
	}
	return buf.Bytes()
}
