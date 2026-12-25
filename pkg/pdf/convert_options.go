package pdf

import (
	"io/fs"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// convertConfig collects what the options of a [Conversion] set.
type convertConfig struct {
	logger   *slog.Logger
	fontDirs []string
	limits   models.Limits
	tempDir  string
	// strictLimits fails a picture past a limit instead of reading it
	// reduced ([WithStrictLimits]).
	strictLimits bool

	paper           models.Paper
	paperSet        bool
	defaultPaper    models.Paper
	defaultPaperSet bool
	orientation     models.Orientation
	pageRanges      string
	omitOutline     bool
	plainGlyphs     bool
	derivedAltText  bool
	date            time.Time
	sourceFileName  string
	defaultLang     string
	version         string

	margins    office.PageMargins
	fitToPages office.PageFit
	fitSet     bool

	families      []string
	fontSize      float64
	fontSizeSet   bool
	lineHeight    float64
	lineHeightSet bool
	tabWidth      int
	tabWidthSet   bool

	media                 string
	resources             fs.FS
	baseURL               string
	httpClient            *http.Client
	mediaFeatures         map[string]string
	scale                 float64
	scaleSet              bool
	noShrinkToFit         bool
	finishedAnimations    bool
	requiredResources     bool
	omitCanvasBackground  bool
	bands                 []configBand
	firstPageNumber       int
	firstPageNumberSet    bool
	singlePage            bool
	fractionalFontMetrics bool
	userStylesheets       []string

	markdownTemplate    string
	markdownTemplateSet bool

	password        string
	trackedChanges  models.TrackedChanges
	comments        models.Comments
	formFields      bool
	updateIndexes   bool
	skipBlankPages  bool
	onePagePerSheet bool
	repeatRows      int
	repeatRowsSet   bool
	// gridLines and headings are nil for what each sheet asks.
	gridLines, headings *bool
	sheets              []string
	sheetsSet           bool
	sheetNumbers        []int
	sheetNumbersSet     bool
	hiddenSheets        bool
	recalculation       models.Recalculation
	csvSeparators       []rune
	csvSeparatorSet     bool
	csvKeepText         bool
	locale              models.Locale
	hiddenSlides        bool
	notes               models.Notes
	handouts            int

	// spool is typeset.Options.Spool and the hold of the conversion's
	// typeset.PictureStore: zero in every public use, set by tests to
	// force the spool files on or off.
	spool int64
	// structElems is typeset.Options.MaxStructElems, 0 in every public use;
	// tests lower it.
	structElems int
	// budgetHook, nil in every public use, is given the conversion's
	// budget before anything is charged: tests trace the account with it.
	budgetHook func(*limits.Budget)
}

// TextOption tunes a conversion [FromText] makes. Every [ConvertOption] and
// every [MarginOption] is one too.
type TextOption interface {
	applyConvert(c *convertConfig)
	textOption()
}

// MarkdownOption tunes a conversion [FromMarkdown] makes. Every
// [ConvertOption], every [MarginOption] and every [HTMLOption] is one too:
// a Markdown source is laid out as the HTML it renders to.
type MarkdownOption interface {
	applyConvert(c *convertConfig)
	markdownOption()
}

// HTMLOption tunes a conversion [FromHTML] or [FromMarkdown] makes. Every
// [ConvertOption] and every [MarginOption] is one too.
type HTMLOption interface {
	MarkdownOption
	htmlOption()
}

// MarginOption is an option of the sources whose pages have margins:
// [FromText], [FromHTML], [FromMarkdown], [FromDOCX], [FromODT], [FromXLSX],
// [FromODS] and [FromCSV] take it. A presentation and an image have none.
type MarginOption interface {
	TextOption
	HTMLOption
	WordProcessingOption
	SheetOption
}

// SinglePageOption is an option of the sources litho can write on one page
// sized to their content: [FromHTML], [FromMarkdown], [FromDOCX] and
// [FromODT] take it.
type SinglePageOption interface {
	HTMLOption
	WordProcessingOption
}

// WordProcessingOption tunes a conversion [FromDOCX] or [FromODT] makes.
// Every [ConvertOption], every [MarginOption] and every [OfficeOption] is
// one too.
type WordProcessingOption interface {
	applyConvert(c *convertConfig)
	wordProcessingOption()
}

// SpreadsheetOption tunes a conversion [FromXLSX] or [FromODS] makes. Every
// [ConvertOption], every [MarginOption], every [OfficeOption] and every
// [SheetOption] is one too.
type SpreadsheetOption interface {
	applyConvert(c *convertConfig)
	spreadsheetOption()
}

// CSVOption tunes a conversion [FromCSV] makes. Every [ConvertOption],
// every [MarginOption] and every [SheetOption] is one too.
type CSVOption interface {
	applyConvert(c *convertConfig)
	csvOption()
}

// SheetOption is an option of the sources laid out as sheets: [FromXLSX],
// [FromODS] and [FromCSV] take it.
type SheetOption interface {
	SpreadsheetOption
	CSVOption
}

// LocaleOption is an option of the sources whose values print in a
// locale or whose encoding it may tell: [FromDOCX], [FromODT], [FromXLSX],
// [FromODS], [FromCSV], [FromPPTX], [FromODP] and [FromText] take it.
type LocaleOption interface {
	OfficeOption
	CSVOption
	TextOption
}

// PresentationOption tunes a conversion [FromPPTX] or [FromODP] makes.
// Every [ConvertOption] and every [OfficeOption] is one too.
type PresentationOption interface {
	applyConvert(c *convertConfig)
	presentationOption()
}

// OfficeOption is an option of the sources that are Office packages:
// [FromDOCX], [FromODT], [FromXLSX], [FromODS], [FromPPTX] and [FromODP]
// take it.
type OfficeOption interface {
	WordProcessingOption
	SpreadsheetOption
	PresentationOption
}

// ImageOption tunes a conversion [FromImage] makes. Every [ConvertOption]
// is one too.
type ImageOption interface {
	applyConvert(c *convertConfig)
	imageOption()
}

// ConvertOption is an option every conversion takes: each of [FromText],
// [FromHTML], [FromMarkdown], [FromDOCX], [FromODT], [FromXLSX], [FromODS],
// [FromCSV], [FromPPTX], [FromODP] and [FromImage] accepts it.
type ConvertOption interface {
	MarginOption
	OfficeOption
	ImageOption
}

// The option values, one type per set of sources that take it. Each is the
// function that sets its fields; the marker methods name the sources.
type (
	convertOption        func(*convertConfig)
	marginOption         func(*convertConfig)
	textOption           func(*convertConfig)
	htmlOption           func(*convertConfig)
	markdownOption       func(*convertConfig)
	singlePageOption     func(*convertConfig)
	officeOption         func(*convertConfig)
	wordProcessingOption func(*convertConfig)
	sheetOption          func(*convertConfig)
	spreadsheetOption    func(*convertConfig)
	csvOption            func(*convertConfig)
	presentationOption   func(*convertConfig)
	localeOption         func(*convertConfig)
)

func (f convertOption) applyConvert(c *convertConfig) { f(c) }
func (convertOption) textOption()                     {}
func (convertOption) htmlOption()                     {}
func (convertOption) markdownOption()                 {}
func (convertOption) wordProcessingOption()           {}
func (convertOption) spreadsheetOption()              {}
func (convertOption) csvOption()                      {}
func (convertOption) presentationOption()             {}
func (convertOption) imageOption()                    {}

func (f marginOption) applyConvert(c *convertConfig) { f(c) }
func (marginOption) textOption()                     {}
func (marginOption) htmlOption()                     {}
func (marginOption) markdownOption()                 {}
func (marginOption) wordProcessingOption()           {}
func (marginOption) spreadsheetOption()              {}
func (marginOption) csvOption()                      {}

func (f textOption) applyConvert(c *convertConfig) { f(c) }
func (textOption) textOption()                     {}

func (f htmlOption) applyConvert(c *convertConfig) { f(c) }
func (htmlOption) htmlOption()                     {}
func (htmlOption) markdownOption()                 {}

func (f markdownOption) applyConvert(c *convertConfig) { f(c) }
func (markdownOption) markdownOption()                 {}

func (f singlePageOption) applyConvert(c *convertConfig) { f(c) }
func (singlePageOption) htmlOption()                     {}
func (singlePageOption) markdownOption()                 {}
func (singlePageOption) wordProcessingOption()           {}

func (f officeOption) applyConvert(c *convertConfig) { f(c) }
func (officeOption) wordProcessingOption()           {}
func (officeOption) spreadsheetOption()              {}
func (officeOption) presentationOption()             {}

func (f wordProcessingOption) applyConvert(c *convertConfig) { f(c) }
func (wordProcessingOption) wordProcessingOption()           {}

func (f sheetOption) applyConvert(c *convertConfig) { f(c) }
func (sheetOption) spreadsheetOption()              {}
func (sheetOption) csvOption()                      {}

func (f spreadsheetOption) applyConvert(c *convertConfig) { f(c) }
func (spreadsheetOption) spreadsheetOption()              {}

func (f csvOption) applyConvert(c *convertConfig) { f(c) }
func (csvOption) csvOption()                      {}

func (f presentationOption) applyConvert(c *convertConfig) { f(c) }
func (presentationOption) presentationOption()             {}

func (f localeOption) applyConvert(c *convertConfig) { f(c) }
func (localeOption) wordProcessingOption()           {}
func (localeOption) spreadsheetOption()              {}
func (localeOption) csvOption()                      {}
func (localeOption) presentationOption()             {}
func (localeOption) textOption()                     {}

// WithPaper lays every page out on paper, whatever the source names: the
// paper replaces the size and the orientation of an HTML document's @page
// rules, of each section of a text document, of each sheet, and
// [WithOrientation] then turns it, to each page's own orientation with
// [models.OrientationPerPage]. Each side must lie between 3 and 14,400
// points, the page sizes ISO 32000-1, Annex C.2 allows, or the conversion
// fails with [ErrInvalidConvertOptions], which also wraps
// [ErrInvalidPageSize].
//
//   - [FromHTML], [FromMarkdown]: a page whose @page size differs is laid
//     out at that size and drawn scaled down to fit the paper, centred, the
//     paper turned to the page's orientation.
//   - [FromDOCX], [FromODT], [FromXLSX], [FromODS], [FromCSV]: every section
//     or sheet is laid out again on the paper. A sheet fitted to a page
//     count is fitted to the new paper.
//   - [FromPPTX], [FromODP]: each slide, notes page and handout page is
//     scaled down to fit the paper, never up, and centred on it. A handout
//     page takes the paper's orientation first (see [WithHandouts]).
//   - [FromImage]: each picture is scaled down to fit the paper, never up,
//     and centred on it.
//
// Without it the source's own size applies, and [WithDefaultPaper] where
// the source names none.
func WithPaper(paper models.Paper) ConvertOption {
	return convertOption(func(c *convertConfig) { c.paper, c.paperSet = paper, true })
}

// WithDefaultPaper sets the paper of a source that names none: a text or
// Markdown file, an HTML document without an @page size, a section or a sheet
// without a page setup, a CSV file. Without it that paper is [models.PaperA4].
// It never replaces a size the source names, which [WithPaper] does: a
// presentation always names its slide size, and an image its own. Each side
// must lie between 3 and 14,400 points, as [WithPaper] asks, or the conversion
// fails with [ErrInvalidConvertOptions], which also wraps
// [ErrInvalidPageSize].
func WithDefaultPaper(paper models.Paper) ConvertOption {
	return convertOption(func(c *convertConfig) { c.defaultPaper, c.defaultPaperSet = paper, true })
}

// WithOrientation turns the pages of the conversion:
// [models.OrientationPortrait] turns every page that is wider than it is high,
// [models.OrientationLandscape] every page that is higher than it is wide,
// whatever named the page's size. [models.OrientationPerPage] turns the
// paper [WithPaper] names to the orientation of each page it replaces: a
// document of portrait and landscape pages keeps both, on that paper. A
// square page, and a page of a source that has no orientation, a text or a
// CSV file, takes the paper portrait. Without [WithPaper] it turns none, and
// so does [models.OrientationSource], the default. Any other value fails the
// conversion with [ErrInvalidConvertOptions].
//
// In an HTML or Markdown source the paper turns before the @page rules see
// it, and an @page size that applies keeps its own orientation (CSS Paged
// Media 3, 7.1). There [models.OrientationPerPage] is the same as
// [models.OrientationSource]: [WithPaper] turns to each page already.
func WithOrientation(orientation models.Orientation) ConvertOption {
	return convertOption(func(c *convertConfig) { c.orientation = orientation })
}

// WithPageRanges selects the pages written, by the page range specification
// [ParsePageRanges] reads, resolved against the pages the source lays out
// on, less the blank pages [WithBlankPages] leaves out; empty, the
// default, writes every page. The pages come out in the
// order the specification lists them, each page once, at the position
// where the specification first names it. A
// specification [ParsePageRanges] refuses, a page past the last one
// included, fails the conversion with [ErrInvalidConvertOptions], which
// also wraps [ErrInvalidPageRange].
//
// The selection happens after layout: page counters count the whole
// document, a link to a page left out is dropped, and an outline entry on
// one is replaced by its entries.
//
// A text source and an image file write each page as it is laid out, and
// a selection keeps it so: a page it leaves out leaves memory at once, and
// a page it writes is held only until the pages it lists before it are
// written. "3,1" holds page 1 until page 3 is written, "3-,1" until the
// end; "last" and "!last" hold the latest page until the next one comes.
// A page past the last, or a selection of no page, fails the conversion
// once the page count is known. Every other source counts its pages
// before it writes them.
func WithPageRanges(spec string) ConvertOption {
	return convertOption(func(c *convertConfig) { c.pageRanges = spec })
}

// WithOutline sets whether the conversion writes a document outline: the
// headings of an HTML or Markdown source, the paragraphs of a DOCX or ODT
// source whose style has an outline level, the sheets of a spreadsheet, the
// slides of a presentation. true is the default. A text source and an
// image have no outline either way.
func WithOutline(outline bool) ConvertOption {
	return convertOption(func(c *convertConfig) { c.omitOutline = !outline })
}

// WithColorGlyphs sets whether the conversion draws the colour glyphs of
// its fonts: the bitmaps and the layered glyphs of an emoji font. true is
// the default.
//
// With false, every glyph is drawn from an outline in the colour of its
// text, and the file holds no picture of a glyph:
//
//   - An emoji takes a font without colour glyphs where one covers it,
//     whatever variation selector follows it in the source.
//   - A colour font draws a character only where it holds an outline for
//     it. A font of bitmaps alone draws none.
//   - A character left without a font is reported as
//     [models.WarningMissingGlyph] and drawn as any character no font covers, an
//     emoji blank. Install a font with emoji outlines to keep them.
//
// The file is smaller where the source holds many emoji: a bitmap glyph
// is an image in the file.
func WithColorGlyphs(color bool) ConvertOption {
	return convertOption(func(c *convertConfig) { c.plainGlyphs = !color })
}

// WithDerivedAltText sets whether a figure the source does not describe
// takes a description derived from what the source states of it. false is
// the default.
//
// A PDF/UA file needs a description on every figure (ISO 14289-1, 7.3;
// ISO 14289-2, 8.2.5.28.2). With true, a figure without one takes:
//
//   - A chart: a sentence in English of its kind, its title, its series,
//     its categories and its axis titles, as the source names them, such
//     as "Sales. Clustered column chart, 2 series (North and South), 4
//     categories (Q1 to Q4)". Its structure element declares English
//     where the document's language is another or unknown.
//   - A picture: its caption, where the source ties one to it beyond
//     doubt: a Word caption paragraph beside the paragraph that holds the
//     picture alone, an OpenDocument caption in the frame that holds the
//     picture alone, the caption of an HTML figure the image alone fills.
//     An inline SVG image also takes its desc element. A spreadsheet or a
//     presentation gives a picture no caption: its pictures take none.
//
// An HTML image's own name is its description whatever this option says:
// the text of the elements its aria-labelledby names, else its
// aria-label, else its alt, else its title (an svg element's title), as
// the accessible name computation gives it; alt="", role="presentation"
// or "none", and aria-hidden="true" make it an artifact.
//
// It never invents a description: a picture without a caption, and a file
// name or a name the application generates, give none, and such a figure
// stays without one. It never replaces or extends a description the
// source gives, never describes what the source marks decorative, and
// draws nothing: every page looks the same either way. For a fixed text
// on the figures that still lack one, remediate with [WithFigureAltText].
func WithDerivedAltText(derived bool) ConvertOption {
	return convertOption(func(c *convertConfig) { c.derivedAltText = derived })
}

// WithDate sets the one date of the conversion, which the fields of the
// source that show the current date or time take: the date and time fields
// of a spreadsheet's headers and footers and of a slide, and in a text
// document the fields of the current date, the current time and the print
// date that the file neither fixes nor locks. An HTML or Markdown source
// has no such field: a band of [WithHeader] shows a date written in its
// HTML. A field of the date a document was created or
// saved keeps what the file stores. The zero time, the default, leaves
// every field showing what its file stored, or nothing where the file
// stores none. The output never depends on the clock.
func WithDate(t time.Time) ConvertOption {
	return convertOption(func(c *convertConfig) { c.date = t })
}

// WithSourceFileName sets the name of the file src holds, such as
// "budget.xlsx", which the fields of an Office or OpenDocument source that
// show the name of their document take: src gives bytes alone. What precedes
// the last slash or backslash is left out, so a path gives its file name and
// never prints itself.
//
//   - XLSX: &F and &Z&F in a header or footer, and the function
//     CELL("filename") where a formula is computed
//     ([WithFormulaRecalculation]), which gives "[budget.xlsx]Sheet1".
//   - ODS: the file name fields of a header or footer, and CELL("filename"),
//     which gives "'budget.ods'#$Sheet1", as LibreOffice Calc writes it.
//   - DOCX: the FILENAME fields that are not locked.
//   - ODT and ODP: the file name fields that are not fixed.
//   - CSV: the name of the sheet, "budget", which the outline shows.
//
// No field shows a folder the source does not store. In a text document or a
// presentation, a field that shows the folder, with the file name or without
// it, keeps the path the source stores, which its last application wrote. A
// workbook stores none: &Z&F shows the name alone, and &Z nothing.
//
// Empty, the default, leaves every field showing what the source stores, or
// nothing where it stores nothing, which
// [models.ConvertReport.Warnings] reports for a header or a footer. The name
// never becomes the title of the PDF, which stays the one the source states.
// Other sources ignore it.
func WithSourceFileName(name string) ConvertOption {
	return convertOption(func(c *convertConfig) { c.sourceFileName = office.FileName(name) })
}

// WithDefaultLanguage sets the natural language of a source that names
// none, as a BCP 47 tag such as "en-US" or "ja": the language the file
// declares for its text (ISO 32000-1, 14.9.2), the one that chooses
// between the regional faces of a font family for Han characters, and, in
// an HTML or Markdown source, the one whose patterns hyphenate the text
// under hyphens: auto that no lang attribute covers (see Hyphenation in
// [Conversion]). Empty,
// the default, leaves the language unset. It never replaces a language the
// source names. A tag that is not well formed fails the conversion with
// [ErrInvalidConvertOptions].
func WithDefaultLanguage(lang string) ConvertOption {
	return convertOption(func(c *convertConfig) { c.defaultLang = lang })
}

// WithConvertVersion sets the PDF version the conversion writes: "1.4",
// "1.5", "1.6", "1.7", the default, or "2.0". The header declares it, and
// the file holds no construct a later version defines: what the source
// asks for that the version lacks is written as the nearest thing the
// version has. Any other value fails the conversion with
// [ErrInvalidConvertOptions].
//
// A conversion claims no conformance. To conform to a PDF/A or PDF/UA
// profile, convert at a version the profile builds on and remediate the
// result, as a stage after [Pipeline.Convert]: "1.4" for PDF/A-1; "1.4" to
// "1.7" for PDF/A-2, PDF/A-3 and PDF/UA-1; "2.0" for PDF/A-4 and PDF/UA-2.
func WithConvertVersion(version string) ConvertOption {
	return convertOption(func(c *convertConfig) { c.version = version })
}

// WithConvertFontDirs sets the directories the conversion reads fonts from,
// searched recursively for .ttf, .otf, .ttc and .otc files, in the order
// given: the order decides between faces that match equally. A directory
// that does not exist or does not read adds no face; a conversion whose
// directories hold no usable font fails with [ErrConvertNoFonts]. Without
// it, or with no directory, the conversion reads the operating system's
// font directories, the ones [WithSystemFonts] reads, and its output then
// depends on the fonts installed where litho runs.
//
// A variable font among them, with TrueType or CFF2 outlines, offers each of
// its named instances as a face of its family: a run draws the one its
// weight and style select, embedded at that instance's coordinates. A
// conversion makes at most 128 instances, the fonts its style sheets load
// included; past them a variable font draws its default instance, and the
// conversion reports a warning.
//
// The faces of a list of directories are indexed once per process and kept
// for later conversions with the same list, so a font added to a directory
// after its first conversion is not seen. A few lists are kept at a time; a
// conversion with a new list past them drops the oldest. Indexing the
// system directories of a desktop takes seconds. An index keeps about a
// kilobyte a face, and the fonts conversions drew with: up to 256 MiB of
// font programs and their parsed forms, the least recently used leaving
// first, and sooner when a [MemoryPool] needs the room. A conversion holds
// the fonts it draws with until it ends, those that left the index too, and
// its memory budget is charged for them
// ([models.Limits.MaxConvertMemoryBytes]).
func WithConvertFontDirs(dirs ...string) ConvertOption {
	dirs = slices.Clone(dirs)
	return convertOption(func(c *convertConfig) { c.fontDirs = dirs })
}

// WithConvertLimits sets the resource budgets of the conversion. It reads
// [models.Limits.MaxConvertInputBytes], [models.Limits.MaxConvertPages],
// [models.Limits.MaxConvertMemoryBytes], [models.Limits.MaxConvertOutputBytes]
// and [models.Limits.MaxImagePixels]; a zero field keeps its default, and a
// field out of range fails the conversion with [ErrInvalidLimits] before it
// reads the source.
func WithConvertLimits(l models.Limits) ConvertOption {
	return convertOption(func(c *convertConfig) { c.limits = l })
}

// WithStrictLimits makes the conversion fail rather than trade a picture's
// content or the document's tags for a limit. Without it, a PNG or JPEG past
// [models.Limits.MaxImagePixels], or whose decoded pixels alone pass
// [models.Limits.MaxConvertMemoryBytes], is drawn reduced, and a picture
// past the pixel cap that cannot be read reduced is left out, each with a
// warning of code [models.WarningLimitReached]; and a document that needs
// more than 1,000,000 structure elements, or a spreadsheet whose structure
// elements do not fit MaxConvertMemoryBytes, is written without tags, with
// the same warning (see [Conversion]).
//
// Under it, a picture past MaxImagePixels fails the conversion with an
// error wrapping [ErrConvertInputTooLarge] and [ErrImageTooLarge] that names
// the picture's size and the limit, and a picture whose decoded pixels pass
// MaxConvertMemoryBytes is decoded whole, so the budget refuses it with
// [ErrConvertMemoryBudget]. A document past the structure elements fails
// with an error wrapping [ErrConvertInputTooLarge], a spreadsheet mostly
// before it is laid out, and a spreadsheet whose structure elements do not
// fit the budget with [ErrConvertMemoryBudget]. Nothing is written. A source within the limits
// converts to the same bytes with or without it.
//
// The fixed anti-abuse caps that also warn limit-reached, such as the
// segments of an SVG path, the records of a metafile or the depth of a
// formula, keep warning under it.
func WithStrictLimits() ConvertOption {
	return convertOption(func(c *convertConfig) { c.strictLimits = true })
}

// WithConvertLogger injects a structured logger for the diagnostics of the
// conversion: font files skipped while indexing, a font program embedded
// whole, a recovered panic, and, at Debug, the most memory the conversion's
// budget held ([models.Limits.MaxConvertMemoryBytes]), the record "convert:
// memory account" with its peak in bytes, which sizes the budget for a
// caller's own documents. A nil logger discards them, the default. A
// conversion that runs in a [Pipeline] without one logs to the pipeline's.
func WithConvertLogger(logger *slog.Logger) ConvertOption {
	return convertOption(func(c *convertConfig) { c.logger = logger })
}

// WithConvertTempDir sets the directory the conversion writes its
// intermediate files in, removed before it returns, on success and on
// failure. Empty, the default, is the operating system's temporary
// directory, or the pipeline's when the conversion runs in a [Pipeline].
//
// A conversion whose output passes a few MiB keeps the page contents and
// font programs it writes there until the file is complete, instead of in
// memory, and one whose pictures pass 8 MiB, compressed as the file stores
// them, keeps the rest of them there from the moment it reads them. Both
// count against [models.Limits.MaxConvertOutputBytes], so these files hold
// no more than it together. A DOCX, XLSX, PPTX, ODT, ODS or ODP source past
// a sixty-fourth of [models.Limits.MaxConvertMemoryBytes] is copied there
// whole as it is read, within [models.Limits.MaxConvertOutputBytes] and 1
// GiB, and read from there.
func WithConvertTempDir(dir string) ConvertOption {
	return convertOption(func(c *convertConfig) { c.tempDir = dir })
}

// WithMargins sets the page margins in points, zero for none: the distance
// from each edge of the page to its content. [WithMarginTop],
// [WithMarginRight], [WithMarginBottom] and [WithMarginLeft] set one side
// alone, and of several options of a side the last wins. A margin must be
// finite and zero or more, or the conversion fails with
// [ErrInvalidConvertOptions]. The margins must leave room on the paper and on
// every page of an Office source, or it fails with
// [ErrConvertMarginsTooLarge].
//
//   - [FromText], [FromHTML], [FromMarkdown]: a side no option sets is
//     56.693 points, 2 cm. An @page margin of the source wins on its side,
//     and an @page size the margins leave no room on prints without any,
//     which [models.ConvertReport.Warnings] reports.
//   - [FromDOCX], [FromODT]: the margins replace those of every section or
//     page style, a gutter included on the left. In a document of mirrored
//     margins the left one is the inside margin, the right one the outside.
//   - [FromXLSX], [FromODS], [FromCSV]: the margins replace those of every
//     sheet that prints, whatever its scale. A sheet fitted to pages is
//     fitted to the room they leave. With [WithOnePagePerSheet], the
//     margins the options set go around the cells, and the page grows.
//
// A side no option sets keeps the margin of an Office source or, in a CSV
// file, the 2 cm of LibreOffice.
//
// The header and the footer of an Office source or a CSV file keep their
// own distance from the edge while the margin holds them there. Under a
// smaller one they move toward the edge, and the content starts past them,
// further in than a margin they are taller than. A picture of a workbook's
// header that lies under the cells in the file, a watermark, stays under
// them.
//
// The margins apply after [WithPaper] and [WithOrientation]. A presentation
// and an image have no page margins, and take none of these options.
func WithMargins(top, right, bottom, left float64) MarginOption {
	return marginOption(func(c *convertConfig) {
		c.margins = office.PageMargins{Points: [4]float64{top, right, bottom, left}, Set: [4]bool{true, true, true, true}}
	})
}

// WithMarginTop sets the top page margin alone, in points, zero for none.
// The other sides keep what [WithMargins], the source or the default gives
// them (see [WithMargins]).
func WithMarginTop(points float64) MarginOption { return withMargin(css.Top, points) }

// WithMarginRight sets the right page margin alone, as [WithMarginTop] sets
// the top one: in a document of mirrored margins, the outside one.
func WithMarginRight(points float64) MarginOption { return withMargin(css.Right, points) }

// WithMarginBottom sets the bottom page margin alone, as [WithMarginTop]
// sets the top one.
func WithMarginBottom(points float64) MarginOption { return withMargin(css.Bottom, points) }

// WithMarginLeft sets the left page margin alone, as [WithMarginTop] sets
// the top one: in a document of mirrored margins, the inside one.
func WithMarginLeft(points float64) MarginOption { return withMargin(css.Left, points) }

// withMargin sets the page margin of side.
func withMargin(side css.Side, points float64) MarginOption {
	return marginOption(func(c *convertConfig) {
		c.margins.Points[side], c.margins.Set[side] = points, true
	})
}

// WithFontFamilies sets the font families a text source is drawn in, in
// preference order, matched without regard to case or spaces. The generic
// families serif, sans-serif, monospace, cursive, fantasy and system-ui
// expand to common families of their kind. The default is Liberation Mono,
// the family LibreOffice prints a text file in, then monospace; no family
// keeps it. A character the chosen face lacks is drawn from another face
// that covers it.
func WithFontFamilies(families ...string) TextOption {
	families = slices.Clone(families)
	return textOption(func(c *convertConfig) { c.families = families })
}

// WithFontSize sets the font size of a text source in points, 10 by
// default. It must be finite, positive and at most 1000, or the conversion
// fails with [ErrInvalidConvertOptions].
func WithFontSize(size float64) TextOption {
	return textOption(func(c *convertConfig) { c.fontSize, c.fontSizeSet = size, true })
}

// WithLineHeight sets how far apart the lines of a text source sit, as a
// multiple of the font size: 1.15 by default, the single spacing of a word
// processor. It must be finite, positive and at most 100, or the conversion
// fails with [ErrInvalidConvertOptions].
func WithLineHeight(factor float64) TextOption {
	return textOption(func(c *convertConfig) { c.lineHeight, c.lineHeightSet = factor, true })
}

// WithTabWidth sets the distance between the tab stops of a text source, in
// spaces: 8 by default. A tab moves the text after it to the next stop, a
// multiple of that many times the advance of a space counted from the start
// of the line, the stop after when the next is closer than half a space, as
// CSS tab-size places a tab of white-space: pre text and Chromium prints
// it. In a monospaced font, such as the default Liberation Mono, a tab lands
// where a terminal's columns put it; in a proportional one
// ([WithFontFamilies]) the text after a tab lines up in columns where the
// text before it stays short of the stop. The text of the page holds spaces where a
// tab moved its line. It must be in [1, 64], or the conversion fails with
// [ErrInvalidConvertOptions].
func WithTabWidth(columns int) TextOption {
	return textOption(func(c *convertConfig) { c.tabWidth, c.tabWidthSet = columns, true })
}

// WithResources gives an HTML or Markdown source the files its relative
// URLs name: stylesheets, images and fonts, read from fsys with the URL
// path as the file path, the document sitting at the root, and the
// Markdown files a template of [WithMarkdownTemplate] names. Without it, and
// for every root-relative path or path that leaves the root, the reference
// is left out and reported as a warning. data: URLs need no resources; http
// and https URLs are fetched through [WithHTTPClient], file: URLs never.
//
// Only regular files are read: where fsys can stat a file without opening
// it ([fs.StatFS]), a path naming a directory, a named pipe or a device is
// refused. fsys decides what its paths reach: an
// [os.DirFS] follows symbolic links out of its directory, an [os.Root]'s
// FS does not.
//
// A conversion reads at most 32 MiB a file and 256 MiB of files in all, and
// decodes at most 4096 distinct images, each within
// [models.Limits.MaxImagePixels]; a resource past a cap is left out with a
// warning, but for a PNG or JPEG image past the pixel cap, which is drawn
// reduced with one, and an image past it under [WithStrictLimits], which
// fails the conversion. An image costs [models.Limits.MaxConvertMemoryBytes] 4
// bytes a pixel (8 for 16 bits a channel) while it is decoded, then its
// compressed samples for as long as the conversion holds it; a JPEG written
// as it is costs its file, and a PNG or JPEG image whose pixels alone pass
// the budget is drawn reduced, unless [WithStrictLimits] is given. A
// document whose images the budget cannot hold fails with
// [ErrConvertInputTooLarge].
func WithResources(fsys fs.FS) HTMLOption {
	return htmlOption(func(c *convertConfig) { c.resources = fsys })
}

// WithBaseURL sets the URL of an HTML or Markdown source: what the url
// class of a header or footer template shows, and, for an http or https
// URL, what relative references resolve against, fetched through
// [WithHTTPClient]. Empty, the default, resolves relative references in
// [WithResources]. A URL that is not absolute fails the conversion with
// [ErrInvalidConvertOptions].
func WithBaseURL(u string) HTMLOption {
	return htmlOption(func(c *convertConfig) { c.baseURL = u })
}

// WithHTTPClient fetches the http and https resources an HTML or Markdown
// source names, stylesheets, images and fonts, through client, each read up
// to the caps of [WithResources]. The caller's client decides what the
// document may reach: its transport, its timeouts and its redirects. nil,
// the default, leaves every such reference out with a warning. Each URL is
// fetched once a conversion, and again when a [MemoryPool] stops the
// conversion to start it again.
func WithHTTPClient(client *http.Client) HTMLOption {
	return htmlOption(func(c *convertConfig) { c.httpClient = client })
}

// WithRequiredResources sets whether a resource an HTML or Markdown source
// names that does not load fails the conversion. false, the default,
// leaves such a resource out and reports it as a warning; true ends the
// conversion at the first one with an error wrapping
// [ErrConvertResourceUnavailable] that names the resource and why it did
// not load, and writes nothing.
//
// A resource is a stylesheet a link element names, an @import, a picture (an
// img, a video's poster, a CSS image, an image of an SVG drawing), the
// document of a frame (an iframe, a frame, an object or an embed that names
// an HTML document), and the file of a font when none of its @font-face
// rule's sources loads. An object whose document does not load fails the
// conversion too: its fallback content shows only when this option is false.
//
// A resource does not load when its bytes never arrive whole: a URL the
// options refuse or give no way to read ([WithResources], [WithHTTPClient]),
// a file that does not exist or does not read, a request that fails, an
// answer outside 2xx, a stylesheet served as another type than text/css, a
// data: URL that does not decode, a resource past the caps of
// [WithResources] on what a conversion reads. Those
// are the resources [models.WarningResourceRefused],
// [models.WarningResourceNoNetwork], [models.WarningResourceHTTPStatus] and
// [models.WarningResourceFailed] report, the fonts of
// [models.WarningFontNotLoaded] whose file did not arrive, and the resources
// of [models.WarningLimitReached] past a cap on the bytes or the requests.
//
// A resource that arrives whole has loaded, whatever litho makes of it: a
// picture that does not decode, in a format litho does not read or past
// [models.Limits.MaxImagePixels], a font program that does not parse keep their
// warnings. Every resource litho reads counts: the font of every
// @font-face rule, whether text uses it or not, and every stylesheet,
// whatever medium it is for.
//
// The client of [WithHTTPClient] still decides what the document may
// reach: to fail on some statuses alone, set this option and let the
// client's transport answer the others with an empty 200 response, which
// loads and draws nothing.
func WithRequiredResources(required bool) HTMLOption {
	return htmlOption(func(c *convertConfig) { c.requiredResources = required })
}

// WithMediaType sets the media type the stylesheets of an HTML or Markdown
// source are evaluated for: "print", the default, or "screen". Any other
// value fails the conversion with [ErrInvalidConvertOptions].
func WithMediaType(media string) HTMLOption {
	return htmlOption(func(c *convertConfig) { c.media = media })
}

// WithMediaFeatures sets the discrete media features the @media rules of an
// HTML or Markdown source evaluate against, by lowercase name, such as
// "prefers-color-scheme": "dark" (Media Queries 5, 2.4). A feature absent
// keeps its default, what a browser reports when it prints: a light colour
// scheme, no preference for motion, contrast or transparency, no hover, no
// pointer, no scripting, no forced colours, the sRGB gamut, a standard
// dynamic range, the browser display mode. Three follow [WithMediaType]:
// overflow-block is paged, overflow-inline and update are none for print,
// and scroll, scroll and fast for screen. A name that is not lowercase
// fails the conversion with [ErrInvalidConvertOptions]. The map is read
// when the conversion runs and must not change until then.
func WithMediaFeatures(features map[string]string) HTMLOption {
	return htmlOption(func(c *convertConfig) { c.mediaFeatures = features })
}

// WithScale scales the content of an HTML or Markdown source: 1, the
// default, draws it as laid out; a scale in [0.1, 2] lays the content out
// in the page area divided by it and draws it at that scale, the page
// keeping its size and margins. Any other value, 0 included, fails the
// conversion with [ErrInvalidConvertOptions].
func WithScale(scale float64) HTMLOption {
	return htmlOption(func(c *convertConfig) { c.scale, c.scaleSet = scale, true })
}

// WithShrinkToFit sets whether an HTML or Markdown source wider than its
// page area is shrunk to fit it. true, the default, lays it out at its
// content's width, at most 1.5 times the area's, and draws it scaled down
// to the area, as browsers print a wide document; false lays it out at the
// area's width and lets the page clip what overflows.
func WithShrinkToFit(shrink bool) HTMLOption {
	return htmlOption(func(c *convertConfig) { c.noShrinkToFit = !shrink })
}

// WithCanvasBackground sets whether the canvas background of an HTML or
// Markdown source prints. true, the default, prints every background; false
// drops the background colours and images of the html and body elements,
// which paint the canvas (CSS Backgrounds 3, 2.11.1), and of every element
// whose print-color-adjust computes to economy because it or an ancestor
// below the root says so (CSS Color Adjust 1, 3.1); those elements keep
// their borders and shadows. Every other element keeps its background, so
// the page is white behind content whose own colours stay exact.
func WithCanvasBackground(print bool) HTMLOption {
	return htmlOption(func(c *convertConfig) { c.omitCanvasBackground = !print })
}

// WithFinishedAnimations sets the moment the CSS animations of an HTML or
// Markdown source print at. false, the default, prints each at time zero,
// its first keyframe or its fill before a delay, as a browser prints a
// page that has just loaded; true prints each as it stands once finished:
// its last keyframe by direction and iteration count where its fill mode
// keeps it, the element's own style where it does not, and the end of the
// first iteration of an animation that repeats forever. A paused
// animation, and one on a scroll or a view timeline or on none, prints the
// same either way. No transition runs either way.
func WithFinishedAnimations(finished bool) HTMLOption {
	return htmlOption(func(c *convertConfig) { c.finishedAnimations = finished })
}

// WithHeader draws band in the top margin of the pages of an HTML or Markdown
// source that band.Pages selects, in the place of the page-margin boxes of
// that margin (CSS Paged Media 3, 5). Several apply in order: on a page two
// select, the later one draws, and one whose HTML is empty leaves the page to
// the document's own boxes. None, the default, draws the margins as the
// document's style sheets do. See [models.PageBand] for what the band holds
// and how it is laid out. Past 64 headers and footers together, a band whose
// HTML and CSS pass 1 MiB together, or a band out of range, the conversion
// fails with [ErrInvalidConvertOptions].
//
// A band on every page but the first:
//
//	pdf.WithHeader(models.PageBand{HTML: header, Pages: models.PagesFrom(2)}),
//
// In a Markdown source, a band shows the title, its first heading, with
// string(document-title), and the current section once a user stylesheet
// names it:
//
//	pdf.FromMarkdown(src,
//		pdf.WithUserStylesheet(`h2 { string-set: section content(text) }`),
//		pdf.WithHeader(models.PageBand{
//			HTML: `<span class="t"></span><span class="s"></span>`,
//			CSS:  `.t::after { content: string(document-title) } .s::before { content: " | " string(section) }`,
//		}),
//	)
func WithHeader(band models.PageBand) HTMLOption {
	return htmlOption(func(c *convertConfig) { c.bands = append(c.bands, configBand{band: band}) })
}

// WithFooter draws band in the bottom margin of the pages of an HTML or
// Markdown source that band.Pages selects, as [WithHeader] draws one in the
// top margin. Headers and footers are chosen apart: a footer never takes
// the place of a header.
func WithFooter(band models.PageBand) HTMLOption {
	return htmlOption(func(c *convertConfig) { c.bands = append(c.bands, configBand{band: band, footer: true}) })
}

// WithFirstPageNumber numbers the first page of an HTML or Markdown source n,
// and the pages after it on from there: the page counter that counter(page)
// shows in a [models.PageBand] and in a page-margin box starts at n (CSS Paged
// Media 3, 6.1). 1 is the default. counter(pages) stays the page count (CSS
// Paged Media 3, 6.1), and counter(last-page) of a band is the number of the
// last page: three pages numbered from 11 read "11/13" with it, "11/3"
// without. The document's @page rules that reset, increment or set the page
// counter apply on top of it. n lies in [0, 2^30]; any other value fails the
// conversion with [ErrInvalidConvertOptions]. It numbers nothing else:
// [WithPageRanges], the Pages and the PageRanges of a [models.PageBand] count
// pages from 1 whatever their number.
func WithFirstPageNumber(n int) HTMLOption {
	return htmlOption(func(c *convertConfig) { c.firstPageNumber, c.firstPageNumberSet = n, true })
}

// WithSinglePage writes the source on one page sized to its content: the
// document laid out as it prints, at the width of the page area, in one
// column the page grows with. false, the default, writes the pages the
// source lays out on. With [WithPageRanges] the conversion fails with
// [ErrInvalidConvertOptions]: one page has no range to select.
//
// # Page size
//
// The page is as tall as the content, past the 14,400 points ISO 32000-1,
// Annex C.2 lists when the content is taller: that annex is informative,
// ISO 32000-2 sets no page size limit, and PDFium, poppler, pdf.js and
// Apple's PDFKit show such a page at its true size. The page carries no
// /UserUnit. It stops at 1,048,576
// points (2^20, about 370 metres), and at 32,767 points under
// [WithConvertVersion] "1.4", whose real numbers stop there (PDF Reference
// 1.4, Appendix C): the content past it is left out, and the conversion
// reports a warning. A conversion's memory limit,
// [models.Limits.MaxConvertMemoryBytes], may stop a long document first,
// as it stops a paged one.
//
// PDF/A-2 and PDF/A-3 keep the 14,400 units (ISO 19005-2, 6.1.13): their
// remediation writes a taller page in larger units, its /UserUnit a power
// of two, at the size it had. PDFium, poppler and PDFKit ignore /UserUnit
// and show such a page 1/UserUnit as large; pdf.js shows it at its size.
// PDF/A-4 and PDF/UA take the tall page as it is, and PDF/A-1 up to its
// 32,767 points (ISO 19005-1, 6.1.12).
//
// # HTML and Markdown
//
// The page is as wide as the paper in its orientation, or as an @page
// size, and as tall as the document laid out on it, in one column at the
// width of its page area, plus the top and bottom margins: nothing is left
// out for wrapping, and a short document makes a short page. An @page size
// sets the page as it does without the option: [WithPaper] overrides it,
// [WithDefaultPaper] gives way to it. A page it sets is never shorter than
// that size, and grows when the content is taller. [WithScale]
// and the shrink to fit of a document wider than its page area apply as
// they do on the pages, and the height follows the content they lay out.
// Below a scale of 1 the content is laid out within the page size limit,
// so the page stops at that limit times the scale. A browser's own
// single-page print can leave the end of such a document out, since it
// takes the height from a screen wider than the page area.
//
// A document whose root, or body, is in a vertical writing mode grows
// along its block axis, which is horizontal (CSS Writing Modes 4, 3.1 and
// 8): the page keeps the paper's height, along which its lines run and
// wrap, and is as wide as its content plus the left and right margins,
// read right to left in vertical-rl and left to right in vertical-lr as
// its pages would follow one another. The page size limit then bounds the
// width.
//
// No page break of the source ends the page: a forced break, to any page,
// breaks nothing, and a box that avoids a page break has none to avoid
// (CSS Fragmentation 3, 3.1). A column break inside a multi-column
// container still ends its column. The page takes the box and margins of
// the first page, its @page :first rules and the page name the document
// starts with included; a later named page, a :left or a :right rule
// changes nothing. A [models.PageBand] draws once, the one band.Pages
// selects for the first page, with counter(page) at the first page number
// and counter(pages) at 1.
//
// The initial containing block, the viewport units and the media features
// measure the page area of the paper as the pages have it (CSS 2.1, 10.1;
// CSS Paged Media 3, 3.1): a root of height 100%, a box absolutely
// positioned at its bottom or a block 100vh tall makes the page as tall as
// the paper. A fixed box is placed in the page area of the single page
// itself, the containing block of a fixed box in paged media (CSS 2.1,
// 10.1, item 3): a footer at bottom 0 sits at the bottom of the page,
// short or tall, over the content where the document leaves it no room,
// and a fixed box never makes the page taller.
//
// # DOCX and ODT
//
// The page takes the first section's or master page's width and its side
// and top margins, the last one's bottom margin, and is as tall as the
// content between them. [WithPaper] and [WithOrientation] set that width
// as they set a section's: a text document has no content wider than its
// text area to measure. No page, section or column break of the source
// ends the page: the content follows on, and keep-with-next, widow and
// orphan rules have nothing to split. A section of several columns keeps
// them, balanced. A section or master page of another width lays its
// content out in the first one's width, and the conversion reports a
// warning that names it.
//
// The header of the first page draws once at the top, and the footer of
// the last section or master page, as a page after its first shows it,
// once at the bottom: the end of the document is where its last footer
// belongs, where an HTML band shows the first page's. Both number the
// page as the source numbers its first page, and count one page.
// Footnotes follow the body, in order, under the source's separator;
// endnotes stay where the pages put them. A picture, frame or text box
// placed from the page or its margins is placed on the single page: one
// aligned to the bottom of the page sits at the bottom of the single page,
// one centred on the page at its middle, one at an offset from the top
// stays at that offset. The fields litho computes, page numbers and counts
// in headers and footers and the page numbers of an index
// [WithUpdatedIndexes] rebuilds, show the single page's; a field that
// shows the result the file stores, an index the option leaves as stored
// among them, shows it still.
// [WithTrackedChanges], [WithFormFields], [WithComments] and [WithOutline]
// work as on the pages, every field, comment and outline entry on the one
// page.
func WithSinglePage(single bool) SinglePageOption {
	return singlePageOption(func(c *convertConfig) { c.singlePage = single })
}

// WithFractionalFontMetrics sets whether the lines of an HTML or Markdown
// source use the fonts' fractional ascent, descent and line gap. false, the
// default, rounds them to whole CSS pixels first, as browsers do for
// document text, so lines of line-height: normal sit where a browser puts
// them; true keeps the fractions, as print formatters do.
func WithFractionalFontMetrics(fractional bool) HTMLOption {
	return htmlOption(func(c *convertConfig) { c.fractionalFontMetrics = fractional })
}

// WithUserStylesheet adds the stylesheet css to an HTML or Markdown source
// as a user stylesheet: its declarations cascade above the defaults of the
// engine and below the document's own, and its !important declarations
// above the document's (CSS Cascading 4, 6.2). It sets what the caller
// wants of any document without editing it: an @page size or margin, a
// page-margin box, a font, a rule hiding an element. Several stylesheets
// apply in the order given. Its relative URLs resolve as the document's do.
// It styles the bands of [WithHeader] and [WithFooter] too, unless they set
// IgnoreDocumentStyles.
//
// A stylesheet counts against the caps of [WithResources], and a construct
// of it the engine does not support is reported as a warning, as one of the
// document's is.
func WithUserStylesheet(css string) HTMLOption {
	return htmlOption(func(c *convertConfig) { c.userStylesheets = append(c.userStylesheets, css) })
}

// DefaultMarkdownTemplate is the template a Markdown source renders into
// without [WithMarkdownTemplate]: a document without a stylesheet, whose
// title is the first heading of the source.
const DefaultMarkdownTemplate = `<!doctype html><html><head><meta charset="utf-8"><title>{{ .Title }}</title></head><body>{{ toHTML }}</body></html>`

// WithMarkdownTemplate sets the HTML document a Markdown source renders
// into, as a template of html/template. {{ toHTML }} is replaced by the
// HTML the source renders to, {{ toHTML "name.md" }} by the HTML the
// Markdown file name.md of [WithResources] renders to, and {{ .Title }} by
// the text of the first heading of the source, or, when the source holds
// none, of the first file the template names that holds one, in the order
// of the template; empty without one. The result is laid out as [FromHTML]
// lays an HTML document out, so the template carries the stylesheet, the
// fonts and the page rules of the output. Without it the template is
// [DefaultMarkdownTemplate].
//
// A template whose every toHTML call names a file prints no source: give
// it an empty one, such as strings.NewReader(""). The index.html of
// Gotenberg's Markdown route, holding {{ toHTML "README.md" }}, converts
// unchanged with the files it names in [WithResources].
//
// A file name is a string literal, read as a relative URL of a document at
// the root of [WithResources], as a stylesheet's or a picture's is: a
// root-relative path, a path that leaves the root, an absolute URL or a
// name in a variable fails the conversion with [ErrInvalidConvertOptions]
// before the source is read. Every file the template names is read, in a
// branch that does not run too, never through [WithHTTPClient], each once:
// a file that does not load fails the conversion with
// [ErrConvertResourceUnavailable], whatever [WithRequiredResources] says.
// The relative URLs inside a file resolve against the root, as the
// template's do, not against the file's folder. A template names at most
// 1024 files.
//
// [models.Limits.MaxConvertInputBytes] caps the source and the files read
// together, and caps again the Markdown the calls insert, each file or the
// source counted at every call that inserts it: a template that calls a
// large file a thousand times fails with [ErrConvertInputTooLarge]. The
// files count against the 256 MiB of resources of [WithResources] as a
// picture does.
//
// A template that does not parse, or in which no toHTML call can be
// reached, fails the conversion with [ErrInvalidConvertOptions]: the source
// would not be printed. The template sees the function toHTML and the field
// .Title alone: a builtin function, another field, a range, a template that
// calls itself or one that is not defined, or one that expands past 2^20
// nodes fails the same way, as does an error while executing it. Each
// toHTML call inserts the same HTML, so a second call prints the source or
// the file twice. A template longer than 1 MiB is refused, and one that renders past
// [models.Limits.MaxConvertInputBytes]'s ceiling fails with
// [ErrConvertInputTooLarge].
func WithMarkdownTemplate(tmpl string) MarkdownOption {
	return markdownOption(func(c *convertConfig) { c.markdownTemplate, c.markdownTemplateSet = tmpl, true })
}

// WithOfficePassword opens an encrypted DOCX, ODT, XLSX, ODS, PPTX or ODP
// source with password. Without it, or with a wrong one, an encrypted
// source fails with [ErrConvertEncrypted]. A source that is not encrypted
// ignores it.
func WithOfficePassword(password string) OfficeOption {
	return officeOption(func(c *convertConfig) { c.password = password })
}

// WithTrackedChanges sets how the changes a DOCX or ODT source tracks are
// printed: [models.TrackedChangesAccepted], the default,
// [models.TrackedChangesRejected] or [models.TrackedChangesMarked]. A source
// that tracks no change prints the same under each. Any other value fails the
// conversion with [ErrInvalidConvertOptions].
//
// The view covers inserted and deleted text, paragraphs and table rows. A
// tracked change of formatting prints with the new formatting under every
// view, and [models.TrackedChangesMarked] marks it.
func WithTrackedChanges(view models.TrackedChanges) WordProcessingOption {
	return wordProcessingOption(func(c *convertConfig) { c.trackedChanges = view })
}

// WithComments sets how the comments of an Office source are written:
// [models.CommentsHidden], the default, leaves them out;
// [models.CommentsAnnotations] writes them as annotations (ISO 32000-1,
// 12.5.6); [models.CommentsMargin] prints those of a DOCX or ODT source
// beside its pages. Any other value, and [models.CommentsMargin] for a
// spreadsheet or a presentation, which LibreOffice prints unchanged with
// its comments in the margin, fails the conversion with
// [ErrInvalidConvertOptions].
//
// Under [models.CommentsAnnotations], a comment is a Text annotation (ISO
// 32000-1, 12.5.6.4). Each carries the comment's author, its date as the
// source records it, and its text as plain text, a line a paragraph. A
// reply is a Text annotation in reply to its comment, on the comment's
// first page, and a resolved thread carries the Completed state of the
// Review model (12.5.6.3); a PDF 1.4 file, whose version has neither,
// writes a reply as a comment of its own at its thread's place and no
// state. A comment without text and reply is left out. The annotations
// draw nothing: every page shows what it shows without them, in a viewer
// and in print, and a viewer lists them and opens one where the pointer
// rests on its place. In a tagged PDF each annotation belongs to an Annot
// structure element, and every PDF/A and PDF/UA profile accepts them.
//
// Where a comment sits:
//
//   - DOCX and ODT: over the lines of the text it covers, one annotation
//     on each page that text reaches, or at its point for a comment on a
//     point or on an empty range. Its Annot element holds the text it
//     covers. The comments of the body, its tables, footnotes and text
//     boxes are written; not written: comments in headers and footers,
//     and a comment no text of the document anchors.
//   - XLSX and ODS: a cell's note (a comment of an XLSX sheet, an
//     office:annotation of an ODS cell) at the top right corner of its
//     cell, on the page that prints the cell, as LibreOffice exports the
//     notes of a sheet; a note of a hidden row or column, or of a sheet
//     that does not print, is left out. An XLSX note's text is the one
//     the file stores, the author's name Excel writes into it included,
//     and has no date. An Excel threaded comment is written with its
//     author, date, replies and resolved state in place of the note Excel
//     keeps for older versions. A sheet that prints its notes at its end
//     or as displayed prints them as before.
//   - PPTX and ODP: a slide's comment at the place the file gives it on
//     the slide's page, a box of the size of the marker LibreOffice draws,
//     moved onto the slide when the file places it past an edge: a PPTX
//     comment (with its thread, PowerPoint 2013's replies included) and a
//     modern comment of PowerPoint 365 (placed from the shape it is
//     anchored to, with its replies and resolved state), an ODP page's
//     office:annotation. Handout and notes pages write no comment.
//
// Under [models.CommentsMargin], each page prints as LibreOffice Writer
// prints it with its comments in the margin: its content at three
// quarters of its size, from the paper's left edge and centred on its
// height, on paper of the same size, and right of it a column of boxes,
// one a comment and one a reply, in its author's colour: the comment's
// text, cut with "..." when it does not fit, then its author and date.
// Each box stands as near the text it comments as the others leave it,
// as Writer arranges them, a dashed line in the author's colour leading
// to it from a mark under the end of that text, which is shaded; a reply
// stands under its comment, a resolved comment says so. A comment prints
// on the page where its text ends, one in a text box at the top of the
// column, one in a header or a footer once, on the last page that shows
// it; boxes that do not fit their page's height shrink, and past a least
// height run off its bottom. The boxes are part of the page, their text
// real text a reader selects and searches, tagged as a Note beside the
// text it comments (a header's or a footer's as an artifact): no
// annotation is written. Links, form fields and destinations move with
// the content they lead to or cover.
//
// Not written: the formatting and pictures of a comment's text. A
// document that holds no comment converts the same under every value.
// Each annotation costs about a kilobyte of the output and holds its text
// in memory until the file is written. A document writes at most 10,000
// comments, replies included, and a page at most 2,048: the rest write no
// annotation, or print no box in the margin, with a warning that says
// which.
func WithComments(view models.Comments) OfficeOption {
	return officeOption(func(c *convertConfig) { c.comments = view })
}

// WithFormFields writes the form controls of an Office source as
// interactive form fields (ISO 32000-1, 12.7), which a reader fills in a
// PDF viewer. false, the default, prints each control as it shows, with
// nothing to fill in.
//
// In a DOCX source, an inline content control (ECMA-376 Part 1, 17.5.2)
// becomes a field: a plain or rich text control or a date picker a text
// field, a drop-down list a combo box, a combo box an editable combo box,
// an Office 2010 check box a check box; and so does a legacy form field,
// FORMTEXT a text field, FORMDROPDOWN a combo box, FORMCHECKBOX a check
// box. In an ODT source, a form control drawn by a draw:control (ODF 1.3,
// Part 3, 13) becomes a field: a text, text area, formatted, date, time or
// number field a text field, a check box a check box, the radio buttons
// of one name one radio button group, a list box a list box, a drop-down
// list box or a combo box a combo box. In an ODS or ODP source, a
// draw:control of a sheet or a page becomes a field of the same kinds. In
// an XLSX source, a form control of a sheet's legacy drawing (ECMA-376
// Part 4, 14.4) becomes a field: a check box a check box, the option
// buttons from one that starts a group to the next one radio button
// group, a drop-down a combo box and a list a list box of the cells of
// their range; its name is its caption, else Excel's ("Drop Down 4"). A
// PPTX source's controls are ActiveX controls, which PowerPoint prints as
// their picture: the option leaves a presentation unchanged.
//
// A field holds the value its control shows, the items of a list, and its
// control's state: checked, read-only (a locked or disabled control),
// required, its maximum length. Its name is the control's tag, else its
// alias, for a content control, the w:name of a legacy field, the
// form:name of an ODT control, "Field" for none; a name an earlier field
// took gets the suffix "_2", "_3" and so on, but for the radio buttons of
// one name, which stay one group. Its description, the tooltip a viewer
// shows and a screen reader speaks, is the alias, the help text or the
// form:title, else the name.
//
// With or without the option, every control prints what it shows, as
// LibreOffice prints a document without its form fields: the text of a
// content control or a legacy field, a legacy check box as a square,
// crossed when checked; an ODT control's value in its frame, a check
// box's square and cross, a radio button's ring and dot, a list box's
// items with the selected ones white on black. With the option the page
// looks the same: what a control shows moves from the page into its
// field's appearance, which every viewer draws and prints, in the same
// place, the frame and a list's highlight staying on the page, so a
// viewer that does not fill forms shows the same page.
//
// An XLSX check box or option button keeps its caption on the page, its
// field's widget being its square or circle; a drop-down's or a list's
// widget is the whole control.
//
// A sheet of an ODS source prints its push buttons and check boxes as
// Calc prints them, and nothing of its other controls; a page of an ODP
// source prints none of its controls. With the option, each control of
// either prints as LibreOffice prints it with its fields: on the page,
// the frame of a text, list or combo control, a check box's square or a
// radio button's circle with its label, a push button's grey box with its
// label; in the field, the value of a text, list or combo control inside
// its frame, the mark of a check box or a radio button on its square or
// circle. A date field holds the date its control shows, where
// LibreOffice writes it empty. A control a page cuts, one turned, or one
// of a sheet laid out from the right prints whole, without its field,
// with a [models.WarningFormFieldOmitted].
//
// A page writes at most 4,096 fields and a document 100,000. The controls
// past them print as they show, without their fields, with a
// [models.WarningLimitReached]. A field's name, description, value and
// each option are cut at 16 KiB, and its options at 8,191, with the same
// warning.
//
// A control a field does not take prints as it shows: a DOCX content
// control around paragraphs or table rows, a picture, building block,
// citation, equation or repeating section control, a control inside
// another; an ODT push button, as a grey box with its label, a hidden,
// image, grid, file or password control, as its empty frame; any control
// in a header or a footer, and one whose content breaks across two
// pages, which [models.ConvertReport.Warnings] reports as a
// [models.WarningFormFieldOmitted]. An ODT control in a header or a footer, or
// one that does not print, prints nothing.
//
// Each field costs a widget annotation and an appearance stream, two for
// a check box or a radio button, about a kilobyte. The appearances draw
// with the document's embedded fonts, whose subsets hold only the glyphs
// the document draws, so the text a reader types into a text or choice
// field is set in Helvetica, which the form's default resources name and
// do not embed: every reader holds it, its encoding (WinAnsiEncoding)
// covers Latin text alone, and PDF 2.0 deprecates a font left unembedded.
// No field asks the reader to draw its appearance (/NeedAppearances), and
// in a tagged document each widget hangs from a Form structure element,
// so a file with fields remediates to PDF/A and PDF/UA as it does
// without them: the Helvetica of the default resources draws in no
// content stream.
//
// Not supported: push buttons, an XLSX sheet's labels, group boxes,
// spinners, scroll bars and ActiveX controls, signature fields, actions,
// scripts and calculations (a legacy field's macros, a date field's
// format), a list box's highlight, which does not follow a selection a
// reader changes, an ODT check box's or radio button's form:label, which
// LibreOffice draws under an empty clip, and export values: the items of
// a list are written by the text they show. The border and background of
// a DOCX or ODT field stay on the page.
func WithFormFields(fields bool) OfficeOption {
	return officeOption(func(c *convertConfig) { c.formFields = fields })
}

// WithUpdatedIndexes rebuilds every table of contents and index of a DOCX
// or ODT source from the document before printing it, as Word and
// LibreOffice do when asked to update all indexes. false, the default,
// prints each index as the file stores it: the entries and page numbers
// the application last wrote, which may name headings since renamed,
// removed or moved.
//
// An updated index takes its entries from the document and its page
// numbers from the pages the conversion lays their sources out on, each
// number in the page number format of its page. The entries take the
// paragraph styles the index names for each level, with their indents
// and tab stops, and lose any formatting added to the stored entries by
// hand. The text before and after the index, the headings and the PDF
// outline are unchanged.
//
// In a DOCX source, a TOC field (ECMA-376 Part 1, 17.16.5.68) of the body,
// inside a content control or not, is rebuilt by its switches: \o from the
// paragraphs whose style sets an outline level in its range, \u from those
// whose own properties set one, \t from the paragraphs of the styles it
// names at the levels it gives, \f and \l from TC fields, \c and \a from
// the captions a SEQ field of its identifier numbers, \b from the part of
// the document a bookmark marks. \h links each entry to its source, \n
// leaves the page numbers of its levels out, \p separates entry and page
// number by its character, \w and \x keep the tabs and line breaks of an
// entry's text. A field that names no source takes the heading levels.
// An entry takes the style "toc 1" to "toc 9" of its level, "table of
// figures" for captions, the list label of its heading and the character
// formatting of the heading's runs, and its page number stands at a right
// tab stop with a dot leader at the column's end unless its style sets
// one. Not supported: \s and \d, a chapter number before the page number;
// a TOC field inside a table, a text box, a header, a footer or a note,
// which prints as stored. \z, which only Web layout view reads, changes
// nothing printed. A field that does not end in the body prints as stored.
//
// In an ODT source, a text:table-of-content (ODF 1.3, Part 3, 8.3) is
// rebuilt from its source: the headings of its outline levels, the table
// of contents marks unless text:use-index-marks is false, and the
// paragraphs of its additional styles, each by the entry template of its
// level; a text:illustration-index or text:table-index (8.4, 8.5) from the
// captions its sequence numbers, in the caption format it names. An
// alphabetical index or a bibliography prints its title alone when the
// document holds no mark of its kind, as LibreOffice prints it, and as
// stored otherwise. Object and user-defined indexes print as stored.
//
// Not every index is rebuilt in a document of many: past 32 the indexes
// print as stored, and past 10,000 entries in all the rest are left out,
// each cut reported once as a [models.WarningLimitReached]. Rebuilt entries can move
// the headings they number, as a longer table pushes the text down: the
// conversion lays the document out again until the numbers settle, three
// layouts at most. With an index to rebuild, a conversion takes up to
// three times the layout time of the same document without the option,
// and its memory peak grows by the entries alone. A document that holds
// no index converts the same under both values.
func WithUpdatedIndexes(update bool) WordProcessingOption {
	return wordProcessingOption(func(c *convertConfig) { c.updateIndexes = update })
}

// WithBlankPages sets whether a DOCX source writes the blank pages Word
// inserts so that a section starts on a right-hand (odd) or a left-hand
// (even) page: a section of type oddPage or evenPage (ECMA-376 Part 1,
// 17.6.22) where the page before it already has that parity. true, the
// default, writes them empty, as Word prints them. false leaves them
// out, as LibreOffice's PDF export does by default ("skip empty pages"):
//
//   - Page numbers: the pages written keep their numbers, and a page count
//     counts the pages left out, so a document may read "Page 3 of 7" on
//     its second page.
//   - [WithPageRanges]: a range counts the pages written, the blank pages
//     already left out, as LibreOffice's page range does.
//   - Outline and links: a blank page holds no heading and no target, so
//     every entry and link keeps its target.
//
// An ODT source writes the same pages under both values. Writer inserts
// a blank page before a page whose master page lays out right or left
// pages only (ODF 1.3 Part 3, 19.505 style:page-usage), and before a page
// number that restarts on the other side; the pages count it and no
// page is written for it, as LibreOffice's PDF export prints the
// document. A paragraph that breaks to an even or an odd page (ODF 1.3
// Part 3, 20.191 fo:break-before even-page, odd-page) breaks the page
// and inserts none, as Writer prints it.
//
// Cost: with false the blank pages are known once the document is laid
// out, so every page of a DOCX source is held until the file is written,
// charged to the conversion's budget, where by default each page leaves
// memory once written.
func WithBlankPages(keep bool) WordProcessingOption {
	return wordProcessingOption(func(c *convertConfig) { c.skipBlankPages = !keep })
}

// WithOnePagePerSheet lays each sheet of an XLSX, ODS or CSV source out on
// one page the size of its content: the sheet's paper, scale and page
// breaks are set aside. false, the default, cuts each sheet into pages by
// its page setup. The page has no header or footer, and no margins but those
// of [WithMargins] and its one-sided forms, which make it larger. It passes
// the 14,400 points of ISO 32000-1, Annex C.2 when the content does, as the
// page of [WithSinglePage]: the rows and the columns past the longest single
// page are left out, and the conversion reports a warning. With
// [WithPaper], [WithOrientation] or [WithFitToPages] the conversion fails
// with [ErrInvalidConvertOptions]: the page takes its content's size.
func WithOnePagePerSheet(one bool) SheetOption {
	return sheetOption(func(c *convertConfig) { c.onePagePerSheet = one })
}

// WithFitToPages shrinks each sheet of an XLSX, ODS or CSV source until it
// prints on at most wide pages across and tall pages down, 0 for as many as
// it needs that way. It replaces the scale and the fit the file states, and
// never enlarges a sheet past 100%. With both counts the smaller scale
// applies. A negative count, both counts 0, or [WithOnePagePerSheet] fail
// the conversion with [ErrInvalidConvertOptions].
//
// The sheet is fitted to what the paper, the margins, the repeated rows and
// columns and the headings leave of each page.
//
//   - A manual page break is set aside in a direction that has a count,
//     and starts a page in the other.
//   - Each print range is fitted on its own and starts a page. Those of an
//     XLSX sheet print at one scale, the smallest any of them needs.
//   - A column wider than the page shrinks a sheet fitted across, and a row
//     taller than it one fitted down. LibreOffice Calc, which fits the count
//     of pages alone, cuts them at the edge of the page.
//
// No sheet prints below a scale of 10%, the least of both applications. One
// that would need less takes more pages than asked for, or is cut at the edge
// of the page, which [models.ConvertReport.Warnings] reports.
func WithFitToPages(wide, tall int) SheetOption {
	return sheetOption(func(c *convertConfig) {
		c.fitToPages, c.fitSet = office.PageFit{Wide: wide, Tall: tall}, true
	})
}

// WithRepeatedRows repeats the first count rows of each sheet of an XLSX, ODS
// or CSV source at the top of every page the sheet prints on, in place of the
// rows the source repeats: 1 for a sheet whose first row names its columns.
// The rows are the first of the sheet, those of a print range that starts
// lower too, and the hidden ones among them count and do not print. They are
// tagged as the headers of their columns.
//
// Without it a sheet repeats the rows its source names, and a CSV source
// none. count must be 1 or more, without [WithOnePagePerSheet], and the rows
// must leave room for another one on a page, or the conversion fails with
// [ErrInvalidConvertOptions].
func WithRepeatedRows(count int) SheetOption {
	return sheetOption(func(c *convertConfig) { c.repeatRows, c.repeatRowsSet = count, true })
}

// WithGridLines sets whether the grid between the cells of an XLSX, ODS or
// CSV source prints, whatever its sheets ask. Without the option each sheet
// prints it as its source asks, and a CSV source has none. The lines are
// those Excel prints for an XLSX source and LibreOffice Calc for the others.
func WithGridLines(show bool) SheetOption {
	return sheetOption(func(c *convertConfig) { c.gridLines = &show })
}

// WithRowAndColumnHeadings sets whether the row numbers and the column letters
// of an XLSX, ODS or CSV source print beside its cells, whatever its sheets
// ask. Without the option each sheet prints them as its source asks, and a CSV
// source has none. They take the room Excel gives them for an XLSX source
// and LibreOffice Calc for the others.
func WithRowAndColumnHeadings(show bool) SheetOption {
	return sheetOption(func(c *convertConfig) { c.headings = &show })
}

// WithLocale formats the values of an Office source under locale, one of
// the models Locale constants, each a locale LibreOffice ships: what the
// file leaves to the system it is printed on. The values print as
// LibreOffice prints them under that locale, and in a PPTX source as
// PowerPoint prints a run of that language.
//
// In an XLSX, ODS or CSV source it decides the General format, the
// decimal and thousands separators and the digit grouping, month and day
// names, AM and PM, the boolean words, the system long date and time
// ([$-F800], [$-F400]), every built-in format an XLSX file names by
// number, what an ODS data style that names no language leaves open (the
// order of an automatic date, the decimal places of a currency, the
// default form of a number), and how the numbers, currency amounts,
// booleans, dates and times of a CSV source read under type detection and
// the formats they take.
//
// In a DOCX, ODT, PPTX or ODP source that states no language of its own,
// it is the language of the date and time fields:
//
//   - DOCX: a DATE field without a \@ picture prints the locale's short
//     date, a TIME field hours, minutes and seconds on a 24-hour clock, and
//     a picture's day and month names and AM and PM are the locale's.
//   - ODT: a text:date or text:time without a data style prints the
//     locale's short date or its hours, minutes and seconds; a data style
//     that names no language, of a field or of a table cell's value, takes
//     the locale's names, separators and the order of an automatic date.
//   - PPTX: a date or time field (datetime1 to datetime13) of a run that
//     states no language prints as in a run of the locale's language,
//     with its names, whatever language the presentation's text styles
//     state, as PowerPoint prints such a run in its own language.
//   - ODP: a date or time field takes Impress's format of the same kind in
//     the locale, with its names, and one without a data style the
//     locale's short date or default time.
//
// In a CSV or a plain text source that has no byte order mark and is not
// UTF-8, the language of the locale tells the Windows code page the text is
// read in: 1251 for ru-RU, 1250 for pl-PL, Shift_JIS for ja-JP ([FromText]).
//
// In a text document or a presentation it changes only fields that print the conversion date ([WithDate]):
// without it they print the result the file saved. A DOCX, ODT or ODP
// document whose styles state a language, a run or a data style that
// names its own, and a field's own format keep theirs. A locale of an Asian or a
// right-to-left or Indic script (zh, ja, ko, ar, he, hi, th and the like)
// changes nothing in a text document or a presentation, as LibreOffice
// gives it to their text of those scripts alone. Page numbers and page
// counts, which print in the section's numbering, the paper of a source
// that names none ([WithDefaultPaper]) and the text's declared language
// ([WithDefaultLanguage]) do not follow it. Number fields and formulas of
// a text document are not computed again, so they keep their saved text.
//
// It never overrides what the file states: a format code's own locale
// tag ([$-407]), an ODS data style's language and country, a currency
// symbol, a format's separators and literals. It does not change the
// characters that separate a CSV source's fields ([WithCSVSeparators]),
// the page, the fonts or the text's language ([WithDefaultLanguage]).
// Calendars other than the Gregorian one, such as fa-IR's Persian
// calendar, era years such as ja-JP's, and a locale's native digits are
// not followed: dates print in the Gregorian calendar with Western
// digits. Excel's own print of an XLSX source under a locale other than
// en-US is not followed: it was not measured.
//
// The default is [models.LocaleEnUS]; the zero Locale means it too, and
// without the option no conversion writes another byte. A value that is
// not one of the constants fails the conversion with
// [ErrInvalidConvertOptions].
func WithLocale(locale models.Locale) LocaleOption {
	return localeOption(func(c *convertConfig) { c.locale = locale })
}

// WithSheets prints the sheets of an XLSX or ODS source that names lists,
// by sheet name, matched exactly, in book order, a hidden sheet included
// when named. Without it every sheet that is not hidden prints. A name the
// workbook has no sheet for, an empty list, or [WithSheetNumbers] beside
// it, fails the conversion with [ErrInvalidConvertOptions].
func WithSheets(names ...string) SpreadsheetOption {
	names = slices.Clone(names)
	return spreadsheetOption(func(c *convertConfig) { c.sheets, c.sheetsSet = names, true })
}

// WithSheetNumbers prints the sheets of an XLSX or ODS source that numbers
// lists, by position in the book, the first sheet being 1 and hidden sheets
// counted, in book order, a hidden sheet included when listed. Without it
// every sheet that is not hidden prints. A number the workbook has no sheet
// for, an empty list, or [WithSheets] beside it, fails the conversion with
// [ErrInvalidConvertOptions].
func WithSheetNumbers(numbers ...int) SpreadsheetOption {
	numbers = slices.Clone(numbers)
	return spreadsheetOption(func(c *convertConfig) { c.sheetNumbers, c.sheetNumbersSet = numbers, true })
}

// WithHiddenSheets sets whether the sheets an XLSX or ODS source hides are
// printed. false, the default, leaves them out, as a workbook is printed;
// true prints every sheet, in book order, the sheets an XLSX source hides
// from its own list of hidden sheets and those an ODS source marks as not
// printed included. A workbook that hides every sheet prints its first
// either way.
func WithHiddenSheets(include bool) SpreadsheetOption {
	return spreadsheetOption(func(c *convertConfig) { c.hiddenSheets = include })
}

// WithFormulaRecalculation sets when the formulas of an XLSX or ODS source are
// computed again: [models.RecalculateAsNeeded], the default,
// [models.RecalculateNever] or [models.RecalculateAlways]. Any other value
// fails the conversion with [ErrInvalidConvertOptions].
//
// A computed value depends on nothing outside the file but the date of
// [WithDate], which TODAY and NOW read, and the name of
// [WithSourceFileName], which CELL("filename") reads: without them, and for
// a formula that reads a random number or another workbook, the stored value
// stands. litho
// computes the operators and the common functions, not all those of Excel: a
// warning names the ones it met and left, whose cells keep their stored
// values. Use [models.RecalculateNever] to print exactly what the file's last
// application saved.
func WithFormulaRecalculation(mode models.Recalculation) SpreadsheetOption {
	return spreadsheetOption(func(c *convertConfig) { c.recalculation = mode })
}

// WithCSVSeparators sets the characters that separate the fields of a CSV
// source, any of which ends a field. Without the option the separator is the
// comma, the semicolon, the tab or the bar the first 64 KiB of the file
// show: a comma (RFC 4180, 2) unless another one splits more of the records
// into as many fields, or splits them where the only commas are decimal
// commas, as in "Foo;1,50;3". A first line that names the separator and
// holds nothing else, as in sep=; which Excel reads and hides, wins over what
// the records show and never prints, with this option or without: the
// separators given here win over it. Name the separator of a file the first records
// tell little of, or several for a file that mixes them. A separator
// inside a quoted field is text. At most 8 separators, none of them a
// double quote, a line break or U+FFFD, or the conversion fails with
// [ErrInvalidConvertOptions].
func WithCSVSeparators(separators ...rune) CSVOption {
	separators = slices.Clone(separators)
	return csvOption(func(c *convertConfig) { c.csvSeparators, c.csvSeparatorSet = separators, true })
}

// WithCSVTypeDetection sets whether the fields of a CSV source that read as
// numbers, dates and times are laid out as such: right-aligned, in the
// form a spreadsheet shows them, "007" as 7. true is the default. false
// lays every field out as the text the file holds.
func WithCSVTypeDetection(detect bool) CSVOption {
	return csvOption(func(c *convertConfig) { c.csvKeepText = !detect })
}

// WithHiddenSlides sets whether the slides a PPTX or ODP source hides from
// its show are written. false, the default, leaves them out, as a show is
// printed; true writes every slide. Slide numbers count the slides written.
func WithHiddenSlides(include bool) PresentationOption {
	return presentationOption(func(c *convertConfig) { c.hiddenSlides = include })
}

// WithNotes sets which pages a PPTX or ODP source writes: its slides, its
// notes pages, or both. A notes page shows a slide drawn in its box and the
// slide's speaker notes below it; a slide without notes gets a notes page
// too, its box empty. [models.NotesHidden], the default, writes the slides
// alone. [models.NotesAfterSlides] writes the slides, then one notes page
// per slide written, in the same order. [models.NotesOnly] writes the notes
// pages alone, one per slide that would be written, as LibreOffice exports
// notes pages only. Any other value fails the conversion with
// [ErrInvalidConvertOptions].
//
// The notes pages follow the slides' rules: a slide [WithHiddenSlides]
// leaves out has no notes page, and slide numbers count as they do on the
// slides. A PPTX notes page is the notes size the presentation names; an
// ODP notes page prints on the default paper ([WithDefaultPaper], A4
// without it), the notes page at its top-left corner, whatever size the
// presentation gives it. With [WithPaper] the notes page is scaled down to
// fit the paper and centred.
//
//   - Outline: with [models.NotesAfterSlides] the entries of the slides
//     come twice, both times leading to the slide pages, as LibreOffice
//     writes them; with [models.NotesOnly] each entry leads to its slide's
//     notes page.
//   - Links: a link to a slide leads to the slide's page, and, with
//     [models.NotesOnly], to its notes page.
//   - Structure: each notes page is a Sect holding the slide's content and
//     its notes.
//   - Pages: [models.NotesAfterSlides] doubles the pages a deck writes,
//     and the page cap of [models.Limits] counts them.
//
// [WithHandouts] beside a value other than [models.NotesHidden] fails the
// conversion with [ErrInvalidConvertOptions].
func WithNotes(view models.Notes) PresentationOption {
	return presentationOption(func(c *convertConfig) { c.notes = view })
}

// WithHandouts writes a PPTX or ODP source as handout pages in place of
// its slide pages: slidesPerPage slides drawn small on each page, in show
// order row by row, with the header, footer, date and page number of the
// presentation's handout master. slidesPerPage is 1, 2, 3, 4, 6 or 9; 0,
// the default, writes the slides, one a page. Any other value, or
// [WithNotes] other than [models.NotesHidden] beside it, fails the
// conversion with
// [ErrInvalidConvertOptions].
//
// The page is the handout page of the presentation: the page of an ODP
// handout master, the notes size of a PPTX, the default paper
// ([WithDefaultPaper]) when the source names neither. The slides are laid
// out on it as LibreOffice lays a handout
// out, those of a PPTX too. Three a page, the slides take one column of a
// portrait page or one row of a landscape page, each with seven lines
// ruled beside it for notes.
//
// The handout page takes the orientation of the page it prints on.
// [WithOrientation], or a [WithPaper] of the other orientation, turns it:
// the slides are laid out again on the turned page, six a page in two rows
// of three where they stood in three rows of two, and the header, footer,
// date and page number keep their place in proportion to the page. Another
// shape of the handout master keeps its size. [WithPaper] then scales the
// handout page down to fit the paper, never up, and centres it.
func WithHandouts(slidesPerPage int) PresentationOption {
	return presentationOption(func(c *convertConfig) { c.handouts = slidesPerPage })
}
