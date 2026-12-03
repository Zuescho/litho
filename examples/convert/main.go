// Command convert lays a plain text or HTML file out as a tagged PDF, in the
// fonts of the operating system. An HTML file reads its stylesheets and
// images from its own directory.
//
//	go run ./examples/convert out.pdf input.txt
//	go run ./examples/convert out.pdf page.html
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/gotenberg/litho/pkg/models"
	"github.com/gotenberg/litho/pkg/pdf"
)

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) != 2 {
		return errors.New("usage: convert out.pdf input.txt|input.html")
	}

	in, err := os.Open(args[1]) //nolint:gosec // The input path is the example's own argument.
	if err != nil {
		return err
	}
	defer in.Close()

	var conversion *pdf.Conversion
	switch strings.ToLower(filepath.Ext(args[1])) {
	case ".html", ".htm":
		root, err := os.OpenRoot(filepath.Dir(args[1]))
		if err != nil {
			return err
		}
		defer root.Close()
		conversion = pdf.FromHTML(in, pdf.WithPaper(models.PaperLetter), pdf.WithResources(root.FS()), pdf.WithMediaType("print"))
	default:
		conversion = pdf.FromText(in, pdf.WithPaper(models.PaperLetter), pdf.WithFontSize(11))
	}

	out, err := os.Create(args[0]) //nolint:gosec // The output path is the example's own argument.
	if err != nil {
		return err
	}
	report, err := conversion.WriteTo(ctx, out)
	if err = errors.Join(err, out.Close()); err != nil {
		return err
	}

	fmt.Printf("%d page(s)\n", report.Pages)
	omitted := 0
	for _, w := range report.Warnings {
		fmt.Printf("page %d: %s (%s): %s\n", w.Page, w.Code, w.Effect, w.Message)
		if w.Effect == models.EffectOmitted {
			omitted++
		}
	}
	if omitted > 0 {
		fmt.Printf("%d warning(s) left content of the source out of the PDF\n", omitted)
	}
	for _, f := range report.MissingFonts {
		widths := "other widths"
		if f.Compatible {
			widths = "the same widths"
		}
		fmt.Printf("no face of %s: drawn in %s, %s\n", f.Family, f.Replacement, widths)
	}
	return nil
}
