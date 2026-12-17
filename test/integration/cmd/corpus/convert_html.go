package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/models"
	"github.com/gotenberg/litho/pkg/pdf"
	"github.com/gotenberg/litho/test/integration/fixture"
)

// htmlSettings are the options one converter feature converts its sources
// with.
type htmlSettings struct {
	// Media is the media type the stylesheets are evaluated for.
	Media string
	// Width and Height are the paper size in points; both zero keep the
	// converter's default.
	Width, Height float64
	// Top, Right, Bottom and Left are the page margins in points.
	Top, Right, Bottom, Left float64
	// Resources is the file system relative URLs resolve in.
	Resources fs.FS
	// FontDirs are the font directories, in preference order.
	FontDirs []string
	// PreferCSSPageSize lets an @page size descriptor set the page: the
	// paper above is then the default paper of a page that names none.
	PreferCSSPageSize bool
	// Format is the source's format; empty converts HTML.
	Format fixture.Format
	// MarkdownTemplate is the template a Markdown source renders into, ""
	// for litho's own.
	MarkdownTemplate string
	// Print are the remaining print options of an HTML or Markdown source,
	// after the ones above: landscape, scale, page ranges, single page,
	// backgrounds, outline, media features, bands and user stylesheets
	// (see fixture.Source.PrintOptions in test/integration/fixture).
	Print []pdf.HTMLOption
	// Office is an Office source, nil for an HTML or Markdown one. It
	// converts at FontDirs, Extra and the options of its options.json alone
	// (fixture.Office.Conversion): an Office document carries its own page
	// setup and styles.
	Office *fixture.Office
	// Extra are options every format takes, after all the others: the
	// version an output target asks for.
	Extra []pdf.ConvertOption
	// ExpectedText is no conversion setting: the text the source's options
	// name under expectedText (fixture.Source.ExpectedText), which the diff
	// feature scores litho's text against in place of the reference's; ""
	// scores against the reference.
	ExpectedText string
	// DeadEnd is no conversion setting either: the dead-end mark the
	// source's options carry (fixture.DeadEnd), which the diff feature
	// leaves the source unscored by; nil scores it.
	DeadEnd *fixture.DeadEnd
}

// htmlConverter converts an HTML source to a PDF. It is [convertHTML]
// outside tests; a test hands in a stub to drive the features without the
// converter.
type htmlConverter func(ctx context.Context, src []byte, s htmlSettings) ([]byte, error)

// convertHTML converts src with litho's HTML converter at the given
// settings and returns the PDF bytes, or, for an Office source, with the
// Office converter at its own options. The report's warnings are not an
// error: the oracles score what was drawn.
func convertHTML(ctx context.Context, src []byte, s htmlSettings) ([]byte, error) {
	c, err := conversion(src, s)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if _, err := c.WriteTo(ctx, &buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// reportConverter converts a source to a PDF as [htmlConverter] does, and
// returns the families its report lists as missing. It is
// [convertReporting] outside tests.
type reportConverter func(ctx context.Context, src []byte, s htmlSettings) ([]byte, []models.MissingFont, error)

// convertReporting is [convertHTML] that also returns the families the
// conversion's report lists as missing.
func convertReporting(ctx context.Context, src []byte, s htmlSettings) ([]byte, []models.MissingFont, error) {
	c, err := conversion(src, s)
	if err != nil {
		return nil, nil, err
	}
	var buf bytes.Buffer
	rep, err := c.WriteTo(ctx, &buf)
	if err != nil {
		return nil, nil, err
	}
	return buf.Bytes(), rep.MissingFonts, nil
}

// conversion returns the conversion of src at s.
func conversion(src []byte, s htmlSettings) (*pdf.Conversion, error) {
	if s.Office != nil {
		opts := make([]pdf.ConvertOption, 0, 1+len(s.Extra))
		if len(s.FontDirs) > 0 {
			opts = append(opts, pdf.WithConvertFontDirs(s.FontDirs...))
		}
		return s.Office.Conversion(bytes.NewReader(src), append(opts, s.Extra...)...)
	}
	opts := []pdf.HTMLOption{
		pdf.WithMediaType(s.Media),
		pdf.WithMargins(s.Top, s.Right, s.Bottom, s.Left),
	}
	if s.Width > 0 && s.Height > 0 {
		paper := models.Paper{Width: s.Width, Height: s.Height}
		if s.PreferCSSPageSize {
			opts = append(opts, pdf.WithDefaultPaper(paper))
		} else {
			opts = append(opts, pdf.WithPaper(paper))
		}
	}
	if s.Resources != nil {
		opts = append(opts, pdf.WithResources(s.Resources))
	}
	if len(s.FontDirs) > 0 {
		opts = append(opts, pdf.WithConvertFontDirs(s.FontDirs...))
	}
	opts = append(opts, s.Print...)
	for _, o := range s.Extra {
		opts = append(opts, o)
	}
	format := s.Format
	if format == "" {
		format = fixture.FormatHTML
	}
	return fixture.Conversion(format, bytes.NewReader(src), s.MarkdownTemplate, opts...), nil
}

// sourceSettings reads a converter corpus source, a source directory or an
// Office document, and returns its document's bytes with the settings the
// diff and targets cells convert it at: the options its options.json names,
// and the font directories fonts, followed by those its format and its
// installedFonts add when fonts is not nil (see [sourceFontDirs]).
// office reads it as an Office source.
func sourceSettings(srcPath string, office bool, fonts []string) ([]byte, htmlSettings, error) {
	if office {
		source, err := fixture.LoadOffice(srcPath)
		if err != nil {
			return nil, htmlSettings{}, fmt.Errorf("read: %w", err)
		}
		src, err := os.ReadFile(source.Document)
		if err != nil {
			return nil, htmlSettings{}, fmt.Errorf("read: %w", err)
		}
		if fonts, err = sourceFontDirs(fonts, source.Format, source.Options.InstalledFonts); err != nil {
			return nil, htmlSettings{}, err
		}
		return src, htmlSettings{FontDirs: fonts, Format: source.Format, Office: source, ExpectedText: source.ExpectedText, DeadEnd: source.Options.DeadEnd}, nil
	}
	dir := srcPath
	if info, err := os.Stat(srcPath); err == nil && !info.IsDir() {
		dir = filepath.Dir(srcPath)
	}
	source, err := fixture.Load(dir)
	if err != nil {
		return nil, htmlSettings{}, fmt.Errorf("read: %w", err)
	}
	src, err := os.ReadFile(source.Document)
	if err != nil {
		return nil, htmlSettings{}, fmt.Errorf("read: %w", err)
	}
	if source.MarkdownPage {
		// The page is the template; every file it prints it names.
		src = nil
	}
	if fonts, err = sourceFontDirs(fonts, source.Format, source.Options.InstalledFonts); err != nil {
		return nil, htmlSettings{}, err
	}
	width, height := source.Paper()
	top, right, bottom, left := source.Margins()
	return src, htmlSettings{
		Media:             source.MediaType(),
		Width:             width,
		Height:            height,
		Top:               top,
		Right:             right,
		Bottom:            bottom,
		Left:              left,
		Resources:         os.DirFS(dir),
		FontDirs:          fonts,
		PreferCSSPageSize: source.PreferCSSPageSize(),
		Format:            source.Format,
		MarkdownTemplate:  source.MarkdownTemplate,
		Print:             source.PrintOptions(),
		ExpectedText:      source.ExpectedText,
		DeadEnd:           source.Options.DeadEnd,
	}, nil
}

// fixtureFontsRoot returns the directory the fixture fonts are fetched into:
// test/integration/testdata/fonts from the repository root.
func fixtureFontsRoot() string {
	for _, c := range []string{
		filepath.Join("test", "integration", "testdata", "fonts"),
		filepath.Join("testdata", "fonts"),
		filepath.Join("..", "..", "testdata", "fonts"),
	} {
		if info, err := os.Stat(c); err == nil && info.IsDir() {
			return c
		}
	}
	return filepath.Join("test", "integration", "testdata", "fonts")
}

// fontPins returns the pins of the corpus whose testdata holds the fixture
// fonts root: the versions file of test/integration/corpus beside
// test/integration/testdata/fonts, so that a test run from its package
// directory reads the same pins as the rig run from the repository's root;
// the pins [loadPins] finds when root has no such neighbour.
func fontPins(root string) (*resolvedPins, error) {
	p := filepath.Join(root, "..", "..", "corpus", versionsFileName)
	if _, err := os.Stat(p); err == nil {
		return loadPinsFrom(p)
	}
	return loadPins()
}

// errFontsMissing reports a font directory a converter feature needs and
// the testdata lacks.
var errFontsMissing = errors.New("fixture fonts missing")

// fixtureFontDirs returns the font directories under root a converter
// feature converts with: the Gotenberg image's fonts
// (fixture.ImageFontsDir), then each extra directory (a test font). It
// fails, naming the make target that fetches them, when one is missing or
// when the image's fonts are not those of the pinned GOTENBERG_IMAGE
// ([checkImageFonts]).
func fixtureFontDirs(root, target string, extra ...string) ([]string, error) {
	pins, err := fontPins(root)
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, name := range append([]string{fixture.ImageFontsDir}, extra...) {
		p := filepath.Join(root, name)
		if info, err := os.Stat(p); err != nil || !info.IsDir() {
			fetch := target
			if name == fixture.ImageFontsDir {
				fetch = diffFontsTarget
			}
			return nil, fmt.Errorf("%w: no %s directory under %s (run %s)", errFontsMissing, name, root, fetch)
		}
		if name == fixture.ImageFontsDir {
			if err := checkImageFonts(p, pins.Values["GOTENBERG_IMAGE"]); err != nil {
				return nil, err
			}
		}
		dirs = append(dirs, p)
	}
	return dirs, nil
}

// sourceFontDirs returns, in a new slice, the font directories a source of
// format is converted with: fonts, the directories every fixture is
// converted with, then, when Microsoft Office judges the format
// ([judgedByMicrosoft]), [coreFontsDir] and [officeEquivalentDirs], then
// the fixture font directories installed lists
// ([fixture.Options.InstalledFonts]), the source's own. A nil fonts
// converts with the system's fonts (corpus system-fonts) and is returned as
// it is. It fails, naming the command that fetches it, when a directory is
// missing.
func sourceFontDirs(fonts []string, format fixture.Format, installed []string) ([]string, error) {
	if fonts == nil {
		return nil, nil
	}
	var names []string
	if judgedByMicrosoft(format) {
		names = append(append(names, coreFontsDir), officeEquivalentDirs...)
	}
	names = append(names, installed...)
	if len(names) == 0 {
		return fonts, nil
	}
	root := fixtureFontsRoot()
	dirs := fixture.InstalledFontDirs(root, names)
	for i, d := range dirs {
		if info, err := os.Stat(d); err != nil || !info.IsDir() {
			return nil, fmt.Errorf("%w: no %s directory under %s (run go run ./test/integration/cmd/corpus fetch --corpus=fonts/%s)", errFontsMissing, names[i], root, names[i])
		}
	}
	return slices.Concat(fonts, dirs), nil
}

// judgedByMicrosoft reports whether Microsoft Office prints the references
// of a format: DOCX, XLSX and PPTX (see "The application a conversion is
// judged against" in test/integration/README.md). Those are converted with
// the faces Office has and the Gotenberg image lacks, [coreFontsDir], with
// and with free faces that carry the advances of others,
// [officeEquivalentDirs]; the others are judged by engines of the image,
// which draw with its fonts alone.
func judgedByMicrosoft(format fixture.Format) bool {
	return format == fixture.FormatDOCX || format == fixture.FormatXLSX || format == fixture.FormatPPTX
}

// maxConvertedPages bounds the pages a converter feature renders of one
// conversion. Anti-DoS guard, not spec-mandated: a layout bug that loops
// pages would otherwise draw thousands. The longest source, the html
// corpus's article, runs to 6 pages in Chromium.
const maxConvertedPages = 64

// renderPDF opens a PDF held in memory and renders its first pages, at most
// maxPages and maxConvertedPages, at dpi over white. It returns the page
// count beside the images.
func renderPDF(ctx context.Context, data []byte, dpi float64, maxPages int) ([]image.Image, int, error) {
	r, err := pdf.Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, 0, fmt.Errorf("open the conversion: %w", err)
	}
	defer r.Close()
	n, err := r.PageCount(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("count pages: %w", err)
	}
	last := min(n, maxConvertedPages)
	if maxPages > 0 {
		last = min(last, maxPages)
	}
	pages := make([]image.Image, 0, last)
	for p := 1; p <= last; p++ {
		img, err := r.RenderPage(ctx, p, pdf.WithRenderDPI(dpi))
		if err != nil {
			return nil, 0, fmt.Errorf("render page %d: %w", p, err)
		}
		pages = append(pages, img)
	}
	return pages, n, nil
}

// reportName turns a fixture ID into a file name: path separators become
// double underscores, so the reports of one cell sit in one directory.
func reportName(id string) string {
	return strings.ReplaceAll(id, "/", "__")
}
