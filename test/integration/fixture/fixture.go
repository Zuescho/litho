package fixture

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/models"
	"github.com/gotenberg/litho/pkg/pdf"
)

// The page a source is converted on when its options leave the paper and
// the margins out, in points: what Chromium lays out for the A4 paper
// corpus references asks for (paperWidth=210mm, paperHeight=297mm) with the
// Chromium route's default margins of 0.39 inch. Chromium's references carry
// a 595.92 by 841.92 point media box and a text column 27.75 points in (37
// CSS pixels, see [Source.Margins]), measured on the committed PDFs; converting on the exact A4 of 595.276 by 841.89
// points with 28.08 point margins wraps some paragraphs one line longer and
// shifts every page break after.
const (
	DefaultPaperWidth  = 595.92
	DefaultPaperHeight = 841.92
	DefaultMargin      = 27.75
)

// DefaultMediaType is the media type a source is converted for when its
// options name none: print, as a printer reports.
const DefaultMediaType = "print"

// OptionsFile is the name of the options file of a source directory.
const OptionsFile = "options.json"

// The documents a source directory holds, one of the two: an HTML page,
// posted to the route's /forms/chromium/convert/html, or a Markdown page,
// which corpus references wraps in [MarkdownWrapper] and posts to
// /forms/chromium/convert/markdown. An index.html beside a .md file is the
// page of the Markdown route itself (see [Source.MarkdownPage]).
const (
	HTMLDocument     = "index.html"
	MarkdownDocument = "index.md"
)

// MarkdownWrapper is the index.html corpus references posts beside a Markdown
// source: the document litho's Markdown converter writes around the
// rendered Markdown, so the two engines lay out the same tree.
const MarkdownWrapper = `<!doctype html><html><head><meta charset="utf-8"><title></title></head><body>{{ toHTML "index.md" }}</body></html>`

// Format names the format a fixture's document converts from, by the
// constructor of package pdf that reads it, or, for a format litho does
// not read, by its file extension.
type Format string

// The formats litho converts from, one per constructor of package pdf.
const (
	FormatText     Format = "text"
	FormatHTML     Format = "html"
	FormatMarkdown Format = "markdown"
	FormatDOCX     Format = "docx"
	FormatODT      Format = "odt"
	FormatXLSX     Format = "xlsx"
	FormatODS      Format = "ods"
	FormatCSV      Format = "csv"
	FormatPPTX     Format = "pptx"
	FormatODP      Format = "odp"
	FormatImage    Format = "image"
)

// ErrUnsupportedFormat reports a document of a format litho does not
// convert from.
var ErrUnsupportedFormat = errors.New("unsupported input format")

// optionsAs returns opts as the option type of one constructor, which every
// option of opts implements: a [pdf.ConvertOption] implements every option
// type, a [pdf.OfficeOption] those of the Office formats, and a
// [pdf.SheetOption] those of the sheet formats.
func optionsAs[T, O any](opts []O) []T {
	out := make([]T, len(opts))
	for i, o := range opts {
		out[i] = any(o).(T)
	}
	return out
}

// maxTemplateBytes bounds a file an option names in a source directory: a
// header or footer template, a band's HTML or CSS, a stylesheet. Anti-DoS
// guard, not spec-mandated: the files of the corpus are a few kilobytes,
// and a committed file is trusted, so the cap only stops a mistake such as
// naming the wrong file.
const maxTemplateBytes = 64 << 10

// Options are the Chromium route's form fields a source is converted with,
// as options.json spells them. A field left out keeps the corpus default,
// which is what every source without the file is converted with; the
// defaults are not the route's own (A4, backgrounds printed and the CSS page
// size preferred, where the route defaults to Letter, no backgrounds and the
// paper size).
type Options struct {
	// PaperWidth and PaperHeight are the paper size in inches. Left out:
	// A4, posted as 210mm by 297mm, which Chromium lays out on a 595.92 by
	// 841.92 point page.
	PaperWidth  *float64 `json:"paperWidth,omitempty"`
	PaperHeight *float64 `json:"paperHeight,omitempty"`
	// MarginTop, MarginRight, MarginBottom and MarginLeft are the margins in
	// inches. Left out: the route's 0.39 inch, which Chromium lays out as
	// 27.75 points.
	MarginTop    *float64 `json:"marginTop,omitempty"`
	MarginRight  *float64 `json:"marginRight,omitempty"`
	MarginBottom *float64 `json:"marginBottom,omitempty"`
	MarginLeft   *float64 `json:"marginLeft,omitempty"`
	// Landscape swaps the paper's sides. Default false.
	Landscape bool `json:"landscape,omitempty"`
	// Scale scales the content, in [0.1, 2]. Default 1.
	Scale *float64 `json:"scale,omitempty"`
	// SinglePage lays the document out on one page as tall as its content.
	// Default false.
	SinglePage bool `json:"singlePage,omitempty"`
	// NativePages selects the pages written, as "1-5, 8". Default every
	// page.
	NativePages string `json:"nativePages,omitempty"`
	// PreferCSSPageSize lets @page size set the page. Default true: litho
	// honoured @page size before the option existed, and the references of
	// the first sources were built so.
	PreferCSSPageSize *bool `json:"preferCssPageSize,omitempty"`
	// PrintBackground prints background colours and images. Default true:
	// a document converter paints them.
	PrintBackground *bool `json:"printBackground,omitempty"`
	// NativeBookmarks writes the headings as the document outline. Default
	// false, the route's default.
	NativeBookmarks bool `json:"nativeBookmarks,omitempty"`
	// EmulatedMediaType is the media type, print or screen. Default print.
	EmulatedMediaType string `json:"emulatedMediaType,omitempty"`
	// EmulatedMediaFeatures are the media features, such as
	// {"prefers-color-scheme": "dark"}. Default none.
	EmulatedMediaFeatures map[string]string `json:"emulatedMediaFeatures,omitempty"`
	// Header and Footer name a file of the source directory posted as the
	// route's header.html and footer.html, the templates Chromium draws in
	// the top and bottom margins. litho draws no template: a source that
	// sets one sets Bands too, the bands that stand for it. Default none.
	Header string `json:"header,omitempty"`
	Footer string `json:"footer,omitempty"`
	// UserStylesheets name files of the source directory litho takes as
	// user stylesheets, in order. It is litho's own option, no route field:
	// Chromium prints the source without them, so a source that sets it
	// names ReferenceOf. Default none.
	UserStylesheets []string `json:"userStylesheets,omitempty"`
	// MarkdownTemplate names a file of the source directory litho renders a
	// Markdown document into. It is litho's own option, no route field: a
	// source that sets it names ReferenceOf. Default litho's template.
	MarkdownTemplate string `json:"markdownTemplate,omitempty"`
	// Bands are litho's headers and footers, pdf.WithHeader and
	// pdf.WithFooter, in order. It is litho's own option, no route field:
	// a source that sets it names ReferenceOf, or posts the Chromium
	// templates of Header and Footer that it stands for. Default none.
	Bands []BandOptions `json:"bands,omitempty"`
	// ReferenceOf names another fixture of the same corpus, by its ID,
	// whose reference stands for this source's (see
	// [OfficeOptions.ReferenceOf]). It is no route field. Default none.
	ReferenceOf string `json:"reference_of,omitempty"`
	// InstalledFonts names directories of the fixture fonts, beside the
	// Gotenberg image's, that the source is converted with as installed
	// fonts: litho reads them as font directories, and corpus references
	// installs them in the Gotenberg container before Chromium starts. It
	// is no route field. Default none.
	InstalledFonts []string `json:"installedFonts,omitempty"`
	// ExpectedText names a text file of the source directory holding the
	// page's text in reading order, written by hand from the source, line
	// breaks counting as spaces: the diff feature scores litho's text
	// against it and never reads the reference's text, for a page whose
	// reference engine writes its text wrong. It is no route field and no
	// litho option: no reference depends on it. Default none.
	ExpectedText string `json:"expectedText,omitempty"`
	// DerivedAltText converts with pdf.WithDerivedAltText. Default false.
	// It is litho's own option, but it draws nothing, so the reference of
	// the source as written stands for it ([DerivedAltTextName]).
	DerivedAltText bool `json:"derivedAltText,omitempty"`
	// DeadEnd marks a source whose diff scores say nothing litho can act
	// on ([DeadEnd]). Default none.
	DeadEnd *DeadEnd `json:"deadEnd,omitempty"`
}

// BandOptions are one band of [Options.Bands].
type BandOptions struct {
	// Edge is "header" or "footer".
	Edge string `json:"edge"`
	// HTML and CSS name files of the source directory: the band's
	// models.PageBand.HTML and CSS. Left out, the band's HTML is empty, which
	// removes a band from the pages it selects.
	HTML string `json:"html,omitempty"`
	CSS  string `json:"css,omitempty"`
	// Pages are the page set's terms, joined by models.PageSet.Or: "first",
	// "last", "left", "right", "blank", "N-M" (models.PageRange), "N-"
	// (models.PagesFrom), "page:NAME" (models.NamedPages). Left out, every
	// page.
	Pages []string `json:"pages,omitempty"`
	// Room is "margin", the default, or "content", which sets
	// models.PageBand.GrowMargin.
	Room string `json:"room,omitempty"`
	// Isolated sets models.PageBand.IgnoreDocumentStyles.
	Isolated bool `json:"isolated,omitempty"`
}

// pageSet returns the page set of the terms of b.
func (b BandOptions) pageSet() (models.PageSet, error) {
	var set models.PageSet
	for i, term := range b.Pages {
		var t models.PageSet
		switch {
		case term == "first":
			t = models.FirstPage()
		case term == "last":
			t = models.LastPage()
		case term == "left":
			t = models.LeftPages()
		case term == "right":
			t = models.RightPages()
		case term == "blank":
			t = models.BlankPages()
		case strings.HasPrefix(term, "page:") && len(term) > len("page:"):
			t = models.NamedPages(strings.TrimPrefix(term, "page:"))
		default:
			from, to, ok := strings.Cut(term, "-")
			f, err := strconv.Atoi(from)
			l := 0
			if ok && to != "" {
				l, err = strconv.Atoi(to)
			}
			if !ok || err != nil || f < 1 || l != 0 && l < f {
				return models.PageSet{}, fmt.Errorf("band pages %q: want first, last, left, right, blank, N-M, N- or page:NAME", term)
			}
			if l == 0 {
				t = models.PagesFrom(f)
			} else {
				t = models.PageRange(f, l)
			}
		}
		if i == 0 {
			set = t
		} else {
			set = set.Or(t)
		}
	}
	return set, nil
}

// SourceBand is a band of a source, read.
type SourceBand struct {
	Footer bool
	Band   models.PageBand
}

// Source is one source directory, read.
type Source struct {
	// Dir is the source directory.
	Dir string
	// Document is the path of the document converted, Dir's index.html or,
	// when there is none, its index.md.
	Document string
	// Format is the format the document is converted from, FormatHTML or
	// FormatMarkdown.
	Format Format
	// MarkdownPage is set when the document is an index.html beside at least
	// one .md file, the two parts the Markdown route requires: the route
	// takes the directory's files as they are, the index.html replacing each
	// {{ toHTML "<file>" }} action by that file's HTML, and litho converts an
	// empty Markdown source into the index.html as its template, the files of
	// the directory its resources. Format is FormatMarkdown and
	// MarkdownTemplate the index.html.
	MarkdownPage bool
	// Options are the options read from options.json, zero when there is
	// none.
	Options Options
	// Bands are the bands of Options.Bands, their files read.
	Bands []SourceBand
	// UserStylesheets are the contents of the files
	// Options.UserStylesheets names, in order.
	UserStylesheets []string
	// MarkdownTemplate is the content of the file Options.MarkdownTemplate
	// names, "" for litho's template.
	MarkdownTemplate string
	// ExpectedText is the content of the file Options.ExpectedText names,
	// "" when it names none.
	ExpectedText string
}

// ErrNoDocument reports a source directory with neither index.html nor
// index.md.
var ErrNoDocument = errors.New("no index.html or index.md")

// Load reads the source directory dir: its document and its options file,
// when there is one, and the templates the options name. An options file
// that names an unknown field, a template outside the directory or a value
// out of the route's range fails the load.
func Load(dir string) (*Source, error) {
	s := &Source{Dir: dir}
	switch {
	case isFile(filepath.Join(dir, HTMLDocument)):
		s.Document, s.Format = filepath.Join(dir, HTMLDocument), FormatHTML
		page, err := holdsMarkdown(dir)
		if err != nil {
			return nil, err
		}
		if page {
			s.Format, s.MarkdownPage = FormatMarkdown, true
			if s.MarkdownTemplate, err = readTemplate(dir, HTMLDocument); err != nil {
				return nil, err
			}
		}
	case isFile(filepath.Join(dir, MarkdownDocument)):
		s.Document, s.Format = filepath.Join(dir, MarkdownDocument), FormatMarkdown
	default:
		return nil, fmt.Errorf("%s: %w", dir, ErrNoDocument)
	}
	data, err := os.ReadFile(filepath.Join(dir, OptionsFile)) //nolint:gosec // committed corpus source
	switch {
	case errors.Is(err, os.ErrNotExist):
		return s, nil
	case err != nil:
		return nil, fmt.Errorf("reading %s: %w", OptionsFile, err)
	}
	opts, err := ParseOptions(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, OptionsFile), err)
	}
	s.Options = opts
	for _, name := range []string{opts.Header, opts.Footer} {
		// The templates are posted to the route alone: they must be
		// there and in bounds.
		if _, err := readTemplate(dir, name); err != nil {
			return nil, err
		}
	}
	for _, b := range opts.Bands {
		pages, err := b.pageSet()
		if err != nil {
			return nil, err
		}
		sb := SourceBand{Footer: b.Edge == "footer", Band: models.PageBand{Pages: pages, IgnoreDocumentStyles: b.Isolated}}
		if b.Room == "content" {
			sb.Band.GrowMargin = true
		}
		if sb.Band.HTML, err = readTemplate(dir, b.HTML); err != nil {
			return nil, err
		}
		if sb.Band.CSS, err = readTemplate(dir, b.CSS); err != nil {
			return nil, err
		}
		s.Bands = append(s.Bands, sb)
	}
	for _, name := range opts.UserStylesheets {
		css, err := readTemplate(dir, name)
		if err != nil {
			return nil, err
		}
		s.UserStylesheets = append(s.UserStylesheets, css)
	}
	switch {
	case s.MarkdownPage && opts.MarkdownTemplate != "":
		return nil, fmt.Errorf("%s: markdownTemplate: the index.html beside the .md files is the template", dir)
	case !s.MarkdownPage:
		if s.MarkdownTemplate, err = readTemplate(dir, opts.MarkdownTemplate); err != nil {
			return nil, err
		}
	}
	if s.ExpectedText, err = readTemplate(dir, opts.ExpectedText); err != nil {
		return nil, err
	}
	if opts.ExpectedText != "" && strings.TrimSpace(s.ExpectedText) == "" {
		return nil, fmt.Errorf("%s %s: the file holds no text", ExpectedTextName, opts.ExpectedText)
	}
	return s, nil
}

// ParseOptions decodes an options file strictly: an unknown field, trailing
// data or a value the route refuses is an error, so a misspelt key cannot
// leave a fixture on the defaults unnoticed.
func ParseOptions(data []byte) (Options, error) {
	var o Options
	names := append(slices.Clone(OptionNames), LithoOptionNames...)
	if err := decodeStrict(data, append(names, ReferenceOfName, InstalledFontsName, ExpectedTextName, DerivedAltTextName, DeadEndName), &o); err != nil {
		return Options{}, err
	}
	return o, o.validate()
}

// decodeStrict decodes the JSON object data into v, refusing trailing data
// and any key outside names.
func decodeStrict(data []byte, names []string, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	var fields map[string]json.RawMessage
	if err := dec.Decode(&fields); err != nil {
		return fmt.Errorf("decoding: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("decoding: data after the object")
	}
	// encoding/json matches field names regardless of case, jq does not:
	// a key must be spelt as the route spells it for both readers to see it.
	for name := range fields {
		if !slices.Contains(names, name) {
			return fmt.Errorf("decoding: unknown field %q", name)
		}
	}
	// A nested object, such as a band, refuses an unknown field too.
	strict := json.NewDecoder(bytes.NewReader(data))
	strict.DisallowUnknownFields()
	if err := strict.Decode(v); err != nil {
		return fmt.Errorf("decoding: %w", err)
	}
	return nil
}

// OptionNames are the keys of an options file, the JSON names of [Options].
var OptionNames = []string{
	"paperWidth", "paperHeight", "marginTop", "marginRight", "marginBottom", "marginLeft",
	"landscape", "scale", "singlePage", "nativePages", "preferCssPageSize", "printBackground",
	"nativeBookmarks", "emulatedMediaType", "emulatedMediaFeatures", "header", "footer",
}

// LithoOptionNames are the keys of an options file that are litho's own
// options: the route has no such field and never receives them.
var LithoOptionNames = []string{"userStylesheets", "markdownTemplate", "bands"}

// validate checks the values against the ranges the Chromium route accepts.
func (o Options) validate() error {
	for name, v := range map[string]*float64{
		"paperWidth": o.PaperWidth, "paperHeight": o.PaperHeight,
	} {
		if v != nil && (*v <= 0 || math.IsInf(*v, 0) || math.IsNaN(*v)) {
			return fmt.Errorf("%s %v: want a positive size in inches", name, *v)
		}
	}
	for name, v := range map[string]*float64{
		"marginTop": o.MarginTop, "marginRight": o.MarginRight, "marginBottom": o.MarginBottom, "marginLeft": o.MarginLeft,
	} {
		if v != nil && (*v < 0 || math.IsInf(*v, 0) || math.IsNaN(*v)) {
			return fmt.Errorf("%s %v: want a margin of zero or more inches", name, *v)
		}
	}
	if o.Scale != nil && (*o.Scale < 0.1 || *o.Scale > 2) {
		return fmt.Errorf("scale %v: want a value in [0.1, 2]", *o.Scale)
	}
	switch o.EmulatedMediaType {
	case "", "print", "screen":
	default:
		return fmt.Errorf("emulatedMediaType %q: want print or screen", o.EmulatedMediaType)
	}
	files := append([]string{o.Header, o.Footer, o.MarkdownTemplate}, o.UserStylesheets...)
	for _, b := range o.Bands {
		switch {
		case b.Edge != "header" && b.Edge != "footer":
			return fmt.Errorf("band edge %q: want header or footer", b.Edge)
		case b.Room != "" && b.Room != "margin" && b.Room != "content":
			return fmt.Errorf("band room %q: want margin or content", b.Room)
		}
		if _, err := b.pageSet(); err != nil {
			return err
		}
		files = append(files, b.HTML, b.CSS)
	}
	for _, name := range files {
		if name != "" && (name != filepath.Base(name) || strings.ContainsAny(name, `/\`) || name == "." || name == "..") {
			return fmt.Errorf("template %q: want a file name of the source directory", name)
		}
	}
	if (o.Header != "" || o.Footer != "") && len(o.Bands) == 0 {
		return errors.New("header or footer: litho draws no template, want the bands that stand for it")
	}
	if slices.Contains(o.UserStylesheets, "") {
		return errors.New("userStylesheets: want file names of the source directory")
	}
	if name := o.ExpectedText; name != "" && (name != filepath.Base(name) || strings.ContainsAny(name, `/\`) || name == "." || name == ".." ||
		name == OptionsFile || name == HTMLDocument || name == MarkdownDocument) {
		return fmt.Errorf("%s %q: want a text file of the source directory", ExpectedTextName, name)
	}
	if o.ReferenceOf != strings.TrimSpace(o.ReferenceOf) || strings.Contains(o.ReferenceOf, "\x00") {
		return fmt.Errorf("%s %q: want a fixture ID", ReferenceOfName, o.ReferenceOf)
	}
	if err := o.DeadEnd.validate(); err != nil {
		return err
	}
	return validateInstalledFonts(o.InstalledFonts)
}

// DeadEnd marks a source whose diff scores say nothing litho can act on:
// its reference, or the source itself, is such that no converter faithful
// to the application's page could clear the bars, or the difference it
// scores is one no reader of the page sees. The diff feature then leaves
// the source unscored, its scores kept and its reason printed, so a
// failing list holds what litho gets wrong alone; a marked source whose
// scores clear the bars fails until the mark goes. The key is no route
// field and no litho option: no reference depends on it.
type DeadEnd struct {
	// Kind is why the scores say nothing, one of [DeadEndKinds]:
	//
	//   - reference: the reference engine prints the page wrong, against
	//     what the application shows;
	//   - web: a behaviour of the web print, or a rule of litho's, the
	//     project does not copy (a dead link, a description printed as
	//     text);
	//   - invisible: a difference no reader of the page sees;
	//   - rig: an artefact of how the rig reads or draws the two PDFs;
	//   - font: a face no fixture font supplies, which the face check of
	//     the references cannot see;
	//   - malformed: a source the application refuses, or one whose parts
	//     contradict each other;
	//   - other: anything else, said in the note.
	Kind string `json:"kind"`
	// Note says in a line what the reference or the document does.
	Note string `json:"note"`
}

// DeadEndName is the key of an options file, HTML or Office, imported
// Office documents included, that marks a source a dead end ([DeadEnd]).
// The rig alone reads it: a reference is built and checked without it.
const DeadEndName = "deadEnd"

// DeadEndKinds are the kinds a [DeadEnd] may name.
var DeadEndKinds = []string{"reference", "web", "invisible", "rig", "font", "malformed", "other"}

// validate checks that d names a kind of [DeadEndKinds] and a note of one
// line; a nil d marks nothing.
func (d *DeadEnd) validate() error {
	if d == nil {
		return nil
	}
	if !slices.Contains(DeadEndKinds, d.Kind) {
		return fmt.Errorf("%s kind %q: want one of %s", DeadEndName, d.Kind, strings.Join(DeadEndKinds, ", "))
	}
	if strings.TrimSpace(d.Note) == "" || strings.ContainsAny(d.Note, "\r\n") {
		return fmt.Errorf("%s note %q: want a line saying what the reference or the document does", DeadEndName, d.Note)
	}
	return nil
}

// ExpectedTextName is the key of an options file that names the text file
// the diff feature judges a source's text against ([Options.ExpectedText]).
// It is no route field and no litho option: the rig alone reads it, and a
// reference is built and checked without it, the file it names included.
const ExpectedTextName = "expectedText"

// DerivedAltTextName is the key of an options file, HTML or Office, that
// converts a source with pdf.WithDerivedAltText ([Options.DerivedAltText],
// [OfficeOptions.DerivedAltText]). It is litho's own option and no route
// field, but unlike [LithoOptionNames] it changes no page: it writes
// descriptions into the structure tree and draws nothing. So no reference
// depends on it: the reference builders post neither it nor ask for a
// twin, the digest a reference records leaves it out, and the diff cell
// scores the source against the reference of the source as written, its
// own or the one its reference_of names.
const DerivedAltTextName = "derivedAltText"

// CommentsName is the key of an Office options file that converts a DOCX
// or ODT source with pdf.WithComments ([OfficeOptions.Comments]). Like
// [DerivedAltTextName] it is litho's own option that changes no page: the
// comments are annotations that draw nothing, and the diff cell draws the
// Office pages without their annotations anyway. No reference depends on
// it: the reference builders post neither it nor ask for a twin, the
// digest a reference records leaves it out, and the diff cell scores the
// source against the reference of the source as written.
const CommentsName = "comments"

// InstalledFontsName is the key of an options file, HTML or Office, that
// names the fixture font directories a source is converted with as
// installed fonts ([Options.InstalledFonts], [OfficeOptions.InstalledFonts]).
// It is no route field and no litho option: it sets up the machine both
// converters run on.
const InstalledFontsName = "installedFonts"

// validateInstalledFonts checks that names lists directory names of the
// fixture fonts, each once: no path, and not [ImageFontsDir], which every
// source is converted with.
func validateInstalledFonts(names []string) error {
	for i, name := range names {
		switch {
		case name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\:`) || strings.TrimSpace(name) != name:
			return fmt.Errorf("%s %q: want a directory name of the fixture fonts", InstalledFontsName, name)
		case name == ImageFontsDir:
			return fmt.Errorf("%s %q: every source is converted with the Gotenberg image's fonts", InstalledFontsName, name)
		case slices.Contains(names[:i], name):
			return fmt.Errorf("%s %q: named twice", InstalledFontsName, name)
		}
	}
	return nil
}

// InstalledFontDirs returns the directories under root, the fixture fonts
// directory, that names lists, in order.
func InstalledFontDirs(root string, names []string) []string {
	dirs := make([]string, 0, len(names))
	for _, name := range names {
		dirs = append(dirs, filepath.Join(root, name))
	}
	return dirs
}

// readTemplate reads the template file name of dir; "" reads as no template.
func readTemplate(dir, name string) (string, error) {
	if name == "" {
		return "", nil
	}
	f, err := os.Open(filepath.Join(dir, name)) //nolint:gosec // validated file name of a committed corpus source
	if err != nil {
		return "", fmt.Errorf("reading template: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxTemplateBytes+1))
	if err != nil {
		return "", fmt.Errorf("reading template %s: %w", name, err)
	}
	if len(data) > maxTemplateBytes {
		return "", fmt.Errorf("template %s exceeds %d bytes", name, maxTemplateBytes)
	}
	return string(data), nil
}

// holdsMarkdown reports a regular file of dir whose extension is .md in any
// case, as the Markdown route matches the files it requires.
func holdsMarkdown(dir string) (bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", dir, err)
	}
	for _, e := range entries {
		if e.Type().IsRegular() && strings.EqualFold(filepath.Ext(e.Name()), ".md") {
			return true, nil
		}
	}
	return false, nil
}

func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

// Paper returns the paper size in points, before landscape swaps it: the
// measured A4 when the options leave a side out, else the inches at 72
// points each.
func (s *Source) Paper() (width, height float64) {
	width, height = DefaultPaperWidth, DefaultPaperHeight
	if v := s.Options.PaperWidth; v != nil {
		width = *v * 72
	}
	if v := s.Options.PaperHeight; v != nil {
		height = *v * 72
	}
	return width, height
}

// Margins returns the margins in points: 27.75 for a side the options leave
// out, else what Chromium lays out for the inches: printToPDF keeps the
// margins in whole points, truncating the inches times 72 (printing's
// PageMargins holds integers), and Blink then lays the page out in whole
// CSS pixels, rounding those points times 4/3 to the nearest; the margin is
// that many pixels at 0.75 point each. A whole number of points times 4/3
// never ends in a half, so the rounding has no tie.
//
// # Corpus evidence
//
//   - probe, html: margins of 0.0104, 0.1, 0.2, 0.3, 0.35, 0.37, 0.42917 and 0.6
//     inch put the content box of Chromium's page at 0, 6.75, 14.25, 21,
//     24.75, 26.25, 30 and 42.75 points; rounding the inches to whole
//     pixels instead gives 0.75, 7.5, 14.25, 21.75, 25.5, 27, 30.75 and 43.5,
//     and truncating them to whole pixels 30.75 at 0.42917.
func (s *Source) Margins() (top, right, bottom, left float64) {
	m := func(v *float64) float64 {
		if v == nil {
			return DefaultMargin
		}
		return chromiumMargin(*v)
	}
	o := s.Options
	return m(o.MarginTop), m(o.MarginRight), m(o.MarginBottom), m(o.MarginLeft)
}

// chromiumMargin returns the margin in points Chromium lays out for a
// margin of inches (see [Source.Margins]).
func chromiumMargin(inches float64) float64 {
	return math.Round(math.Trunc(inches*72)*4/3) * 0.75
}

// MediaType returns the media type the stylesheets are evaluated for.
func (s *Source) MediaType() string {
	if s.Options.EmulatedMediaType == "" {
		return DefaultMediaType
	}
	return s.Options.EmulatedMediaType
}

// PreferCSSPageSize reports whether @page size sets the page: true unless
// the options say false.
func (s *Source) PreferCSSPageSize() bool {
	return s.Options.PreferCSSPageSize == nil || *s.Options.PreferCSSPageSize
}

// PrintOptions returns the litho options of the route's print fields, every
// one but the paper, the margins, the media type and the CSS page size,
// which the callers pass themselves: landscape, scale, page ranges, single
// page, backgrounds, outline and media features; then the bands that stand
// for the header and footer templates, and the user stylesheets. A field the options leave out maps to its corpus default. A
// single page sets the page ranges aside: one page has none to select, and
// a conversion refuses the pair.
func (s *Source) PrintOptions() []pdf.HTMLOption {
	o := s.Options
	opts := []pdf.HTMLOption{
		pdf.WithSinglePage(o.SinglePage),
		pdf.WithCanvasBackground(o.PrintBackground == nil || *o.PrintBackground),
		pdf.WithOutline(o.NativeBookmarks),
	}
	if o.Landscape {
		opts = append(opts, pdf.WithOrientation(models.OrientationLandscape))
	}
	if o.Scale != nil {
		opts = append(opts, pdf.WithScale(*o.Scale))
	}
	if o.NativePages != "" && !o.SinglePage {
		opts = append(opts, pdf.WithPageRanges(o.NativePages))
	}
	for _, b := range s.Bands {
		if b.Footer {
			opts = append(opts, pdf.WithFooter(b.Band))
		} else {
			opts = append(opts, pdf.WithHeader(b.Band))
		}
	}
	if len(o.EmulatedMediaFeatures) > 0 {
		opts = append(opts, pdf.WithMediaFeatures(o.EmulatedMediaFeatures))
	}
	for _, css := range s.UserStylesheets {
		opts = append(opts, pdf.WithUserStylesheet(css))
	}
	if o.DerivedAltText {
		opts = append(opts, pdf.WithDerivedAltText(true))
	}
	return opts
}

// LithoOptions returns the keys of [LithoOptionNames] the source's
// conversion applies, in that list's order: userStylesheets when it names a
// stylesheet, markdownTemplate when it names a template and the document is
// Markdown, the only format that renders into one, bands when it names
// bands and no Chromium template stands for them. A source that names none
// converts as Chromium prints it.
func (s *Source) LithoOptions() []string {
	var keys []string
	if len(s.Options.UserStylesheets) > 0 {
		keys = append(keys, "userStylesheets")
	}
	if s.Options.MarkdownTemplate != "" && s.Format == FormatMarkdown {
		keys = append(keys, "markdownTemplate")
	}
	if len(s.Options.Bands) > 0 && s.Options.Header == "" && s.Options.Footer == "" {
		keys = append(keys, "bands")
	}
	return keys
}

// ConvertMemoryBytes, when positive, is the memory budget
// ([models.Limits.MaxConvertMemoryBytes]) of every conversion [Conversion]
// and [Office.Conversion] make: `corpus run --convert-memory` sets it
// before the run starts, to check that a document converting under a
// small budget writes the bytes it writes under the default one.
var ConvertMemoryBytes int64

// Conversion returns the conversion of src, a document of format, an HTML
// or a Markdown one, with opts. A Markdown document renders into template,
// litho's own when it is "".
func Conversion(format Format, src io.Reader, template string, opts ...pdf.HTMLOption) *pdf.Conversion {
	if ConvertMemoryBytes > 0 {
		opts = append(opts, pdf.WithConvertLimits(models.Limits{MaxConvertMemoryBytes: ConvertMemoryBytes}))
	}
	if format == FormatMarkdown {
		all := optionsAs[pdf.MarkdownOption](opts)
		if template != "" {
			all = append(all, pdf.WithMarkdownTemplate(template))
		}
		return pdf.FromMarkdown(src, all...)
	}
	return pdf.FromHTML(src, opts...)
}

// ImageFontsDir is the directory under the fonts root that
// `corpus fetch --corpus=fonts` copies the font files of the pinned Gotenberg
// image into, the fonts every converter oracle draws text with: the files
// the reference engines drew with. The fonts root also holds test fonts
// (Ahem, the WeasyPrint test font, resvg's Noto faces), which only the
// oracles written for them read, and the fonts the litho/text builder
// converts with.
const ImageFontsDir = "gotenberg"
