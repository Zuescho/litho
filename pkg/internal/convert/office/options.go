package office

import (
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// MaxPageSide is the longest page side in points (ISO 32000-1, Annex
// C.2).
const MaxPageSide = 14400

// Options parametrises an Office conversion. The document's own page
// setup, sections or sheets, margins, headers and footers apply; the
// options override or select among them.
type Options struct {
	// PageWidth and PageHeight, both positive, replace the page size of
	// every section, sheet or notes page with this one, in points, its
	// orientation included: a landscape section takes a portrait paper
	// portrait, as LibreOffice applies a paper format to a document. A
	// slide is scaled to fit the paper. Both zero, the default, keep each
	// section's own. Each side lies in (0, MaxPageSide].
	PageWidth, PageHeight float64
	// DefaultPageWidth and DefaultPageHeight, both positive, are the page
	// size of a section or sheet whose file names none, in points; both
	// zero, the converter's own default. Each side lies in (0,
	// MaxPageSide].
	DefaultPageWidth, DefaultPageHeight float64
	// NotesPaperWidth and NotesPaperHeight, both positive, are the paper
	// a notes page prints on when PageWidth is zero, the notes page drawn
	// at its top-left corner at the notes size the file names; both zero,
	// the default, print a notes page on its own size. The ODP converter
	// sets them to the default paper: Impress prints an OpenDocument notes
	// page on the paper it falls back to.
	NotesPaperWidth, NotesPaperHeight float64
	// Landscape lays every section out in landscape: a portrait section's
	// width and height are swapped, a landscape one is kept.
	Landscape bool
	// Portrait lays every section out in portrait: a landscape section's
	// width and height are swapped, a portrait one is kept. The caller sets
	// at most one of Landscape and Portrait.
	Portrait bool
	// KeepOrientation turns the paper of PageWidth and PageHeight to the
	// orientation of the page it replaces, a square page counting as
	// portrait. Without a paper it changes nothing.
	KeepOrientation bool
	// Margins replaces the page margins of every section of a text document
	// and of every sheet that prints, side by side. A presentation, which
	// has none, ignores it.
	Margins PageMargins
	// FitToPages, when not zero, replaces the scale and the fit of every
	// sheet of a spreadsheet: a sheet is shrunk, never enlarged, until its
	// pages fit. Other documents ignore it.
	FitToPages PageFit
	// RepeatRows, when positive, repeats that many rows from the top of
	// every sheet of a spreadsheet on each of its pages, in place of the
	// rows the sheet repeats. It has no meaning with SinglePageSheets. Other
	// documents ignore it.
	RepeatRows int
	// GridLines and Headings, when not nil, print the grid between the cells
	// of every sheet, and its row numbers and column letters, or leave them
	// out, in place of what the sheet asks. Other documents ignore them.
	GridLines, Headings *bool
	// Password opens an encrypted document (MS-OFFCRYPTO for OOXML; ODF
	// 1.3 Part 2, 3.4 for OpenDocument). Empty refuses an encrypted document
	// with ErrEncrypted; so does a wrong password.
	Password string
	// OmitOutline leaves the document outline out; otherwise the headings
	// (the outline levels of the paragraph styles) become it, or the sheets
	// of a spreadsheet.
	OmitOutline bool
	// SinglePageSheets lays each sheet of a spreadsheet out on one page the
	// size of its content, as LibreOffice's SinglePageSheets export does;
	// the sheet's paper, scale and page breaks are then ignored, and the
	// page size options above too. A text document ignores it.
	SinglePageSheets bool
	// SinglePage lays a text document out on one page as tall as its
	// content, at most FittedLimit (see the text converters). Other
	// documents ignore it.
	SinglePage bool
	// FittedLimit is the largest side, in points, of a page sized from
	// its content, a single page's: [typeset.FittedPageLimit] of the
	// version the file is written at. Zero takes that of PDF 1.7.
	FittedLimit float64
	// PrintDate is what the date and time fields of a spreadsheet's headers
	// and footers, of a presentation's slides and of a text document show;
	// the zero time shows nothing for a spreadsheet and the text the file
	// saved for a presentation or a text document. It is the only date of a
	// conversion: the output never depends on the clock.
	PrintDate time.Time
	// SourceFileName is the name of the source's file, extension included and
	// folders left out ([FileName]), which the fields that show it take and
	// the sheet of a CSV file is named after. Empty, each field shows what
	// the file stores, or nothing where it stores nothing.
	SourceFileName string
	// TrackedChanges is how a text document prints the changes it tracks.
	// Other documents ignore it.
	TrackedChanges models.TrackedChanges
	// Comments is how a document writes its comments: those of a text
	// document's text, the notes of a spreadsheet's cells, the comments of
	// a presentation's slides.
	Comments models.Comments
	// Sheets, when not nil, are the names of the sheets of a spreadsheet
	// that print, matched exactly, in book order, hidden ones included; a
	// name the book has no sheet for fails with typeset.ErrInvalidOptions. The
	// caller sets at most one of Sheets and SheetNumbers. Other documents
	// ignore both.
	Sheets []string
	// SheetNumbers, when not nil, are the 1-based positions in the book of
	// the sheets that print, hidden sheets counted, in book order, hidden
	// ones included; a number the book has no sheet for fails with
	// typeset.ErrInvalidOptions.
	SheetNumbers []int
	// HiddenSheets prints the sheets a spreadsheet hides too; off, the
	// default, they are left out. Other documents ignore it.
	HiddenSheets bool
	// Recalculation is when the formulas of a spreadsheet are computed
	// again. Other documents ignore it.
	Recalculation models.Recalculation
	// CSVSeparators are the characters that end a field of a CSV file, any
	// of them; nil finds the separator in the file. Other documents ignore
	// it.
	CSVSeparators []rune
	// CSVKeepText lays every field of a CSV file out as the text the file
	// holds; off, the default, a field that reads as a number, a date or a
	// time is laid out as one. Other documents ignore it.
	CSVKeepText bool
	// Locale is the locale a spreadsheet or a CSV file is formatted under,
	// what the file leaves to the system: the General format, the built-in
	// formats, separators, names and the system formats, and how a CSV
	// file's numbers and dates read, and the code page of one that is not
	// UTF-8. A format or a data style that names
	// its own locale keeps it. "" formats under en-US. In a text document
	// or a presentation that states no language, the date and time fields
	// and the table values that name no language of their own format in
	// it ([FieldLocale]).
	Locale models.Locale
	// Handouts, when positive, prints a presentation as handout pages in
	// place of its slide pages, that many slides a page: 1, 2, 3, 4, 6 or
	// 9. Zero, the default, prints the slides. Other documents ignore it.
	Handouts int
	// HiddenSlides prints the slides a presentation hides from its show
	// too; off, the default, they are left out, as Impress prints a show.
	// Other documents ignore it.
	HiddenSlides bool
	// Notes is which pages a presentation prints: its slides alone, the
	// default, its slides then one notes page per printed slide, or the
	// notes pages alone. A notes page shows the slide at the top and its
	// notes below, on the notes page size. Other documents ignore it.
	Notes models.Notes
	// FormFields writes the form controls of a text document as
	// interactive form fields, which a reader fills in; off, the default,
	// they print as they show. Other documents ignore it.
	FormFields bool
	// UpdateIndexes rebuilds the tables of contents and the other indexes
	// of a text document from the document before printing, as the
	// application's update of every index does; off, the default, each
	// index prints as the file stores it. Other documents ignore it.
	UpdateIndexes bool
	// MaxInputBytes caps the source read, 0 for the converter's default.
	MaxInputBytes int64
	// MaxParsedBytes caps the compressed bytes of the parts of a package
	// the converter parses ([ParsedPart]), read from its central
	// directory when it opens, 0 for no cap but MaxInputBytes.
	MaxParsedBytes int64
	// SourceHold is the most bytes of a package source held in memory;
	// past it the source lies in a temp file in TempDir while it is read
	// ([ReadSource]). Zero or less holds every byte.
	SourceHold int64
	// TempDir is the directory of the conversion's temp files, the
	// operating system's temporary directory when empty.
	TempDir string
	// MaxPages caps the pages laid out, 0 for the layout engine's default.
	MaxPages int
	// Logger receives diagnostics, nil for none.
	Logger *slog.Logger
	// DefaultLang is the document language, a BCP 47 tag, when the
	// document names none, "" to leave it unknown. The caller validates
	// it.
	DefaultLang string
	// DerivedAltText gives a chart or a picture whose source describes it
	// not a description derived from what the source states of it: a
	// chart's kind, title, series, categories and axis titles
	// (chart.AltText), a picture's caption. false, the default, leaves
	// such a figure without one.
	DerivedAltText bool
	// Sink, when set, takes the pages of a converter that hands them over
	// as it lays them out, and the document it returns holds no page: a
	// page leaves memory once it is written. A converter that does not
	// hand its pages over returns them in the document as without it.
	Sink typeset.PageSink
}

// PageMargins are the page margins a caller asks for, in points, by
// [css.Side]: the distance from the page's edge to the content, the cells
// of a sheet or the body of a text document. Set tells the sides asked for,
// zero being a value; the others keep the file's.
//
// A header or a footer keeps its own distance from the edge while it fits
// in the margin, moves toward the edge when it does not, to the edge at
// most, and the content then starts past it ([Band]).
type PageMargins struct {
	Points [4]float64
	Set    [4]bool
}

// Apply returns the margins m with the sides p asks for in their place.
func (p PageMargins) Apply(m [4]float64) [4]float64 {
	for i, set := range p.Set {
		if set {
			m[i] = p.Points[i]
		}
	}
	return m
}

// Across reports a left or a right margin asked for.
func (p PageMargins) Across() bool { return p.Set[css.Left] || p.Set[css.Right] }

// Down reports a top or a bottom margin asked for.
func (p PageMargins) Down() bool { return p.Set[css.Top] || p.Set[css.Bottom] }

// Band returns how far from the page's edge a header or a footer lies that
// needs height points and whose own distance is edge, and how far the
// content starts, under the margin of margin points a caller asks for on
// its side.
func Band(margin, edge, height float64) (at, content float64) {
	content = max(margin, height)
	return min(edge, content-height), content
}

// NoRoomError returns the error of margins a caller asks for that leave no
// room on a page, of a size only the file tells: the page named where, size
// points on the axis the margins before and after share, header and footer
// included. It wraps [typeset.ErrMarginsTooLarge].
func NoRoomError(where string, across bool, before, after, size float64) error {
	if across {
		return fmt.Errorf("%w: left and right margins %.2f and %.2f leave no room on a page %.2f points wide: %s", typeset.ErrMarginsTooLarge, before, after, size, where)
	}
	return fmt.Errorf("%w: top and bottom margins %.2f and %.2f, headers and footers included, leave no room on a page %.2f points high: %s", typeset.ErrMarginsTooLarge, before, after, size, where)
}

// PageFit is how many pages at most a sheet prints on across and down, 0
// for as many as it needs that way; the zero value asks for no fit.
type PageFit struct {
	Wide, Tall int
}

// DefaultPage returns the page size of a section or sheet whose file
// names none: DefaultPageWidth and DefaultPageHeight when set, else w by
// h, the converter's own default.
func (o Options) DefaultPage(w, h float64) (float64, float64) {
	if o.DefaultPageWidth > 0 && o.DefaultPageHeight > 0 {
		return o.DefaultPageWidth, o.DefaultPageHeight
	}
	return w, h
}

// Paper returns the page a section or sheet of size w by h prints on:
// PageWidth by PageHeight when set, the section's orientation replaced
// by the paper's unless KeepOrientation turns the paper to it, else its
// own size; then turned to landscape when
// Landscape asks and the page is portrait, or to portrait when Portrait
// asks and the page is landscape.
//
// # Corpus evidence
//
//   - probe, docx: Letter asked of a landscape Letter section prints
//     portrait Letter in LibreOffice, and A5 asked of a document of a
//     portrait, a landscape and an A5 section prints three portrait A5
//     sections.
//   - probe, odt: the same documents print the same pages.
func (o Options) Paper(w, h float64) (float64, float64) {
	if o.PageWidth > 0 && o.PageHeight > 0 {
		landscape := w > h
		w, h = o.PageWidth, o.PageHeight
		if o.KeepOrientation && landscape != (w > h) {
			w, h = h, w
		}
	}
	if o.Landscape && w < h || o.Portrait && w > h {
		w, h = h, w
	}
	return w, h
}

// Validate reports the first option out of range, wrapped in
// [typeset.ErrInvalidOptions], nil when every option is in range.
func (o Options) Validate() error {
	for _, p := range []struct {
		name string
		w, h float64
	}{{"page", o.PageWidth, o.PageHeight}, {"default page", o.DefaultPageWidth, o.DefaultPageHeight}, {"notes paper", o.NotesPaperWidth, o.NotesPaperHeight}} {
		if (p.w == 0) != (p.h == 0) {
			return fmt.Errorf("%w: %s width and height come together", typeset.ErrInvalidOptions, p.name)
		}
		for _, v := range []float64{p.w, p.h} {
			if v != 0 && (math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 || v > MaxPageSide) {
				return fmt.Errorf("%w: %s side %v is not in (0, %d]", typeset.ErrInvalidOptions, p.name, v, MaxPageSide)
			}
		}
	}
	if o.Landscape && o.Portrait {
		return fmt.Errorf("%w: landscape and portrait exclude each other", typeset.ErrInvalidOptions)
	}
	for i, set := range o.Margins.Set {
		if v := o.Margins.Points[i]; set && (!numeric.NonNegative(v) || math.IsInf(v, 1)) {
			return fmt.Errorf("%w: page margin %v is not a finite number of points, zero or more", typeset.ErrInvalidOptions, v)
		}
	}
	if f := o.FitToPages; f.Wide < 0 || f.Tall < 0 {
		return fmt.Errorf("%w: a sheet fitted to %d pages across and %d down", typeset.ErrInvalidOptions, f.Wide, f.Tall)
	}
	if o.SinglePageSheets && o.FitToPages != (PageFit{}) {
		return fmt.Errorf("%w: a sheet on one page the size of its content is not fitted to pages", typeset.ErrInvalidOptions)
	}
	if o.RepeatRows < 0 || o.RepeatRows > 0 && o.SinglePageSheets {
		return fmt.Errorf("%w: %d repeated rows, on one page a sheet: %t", typeset.ErrInvalidOptions, o.RepeatRows, o.SinglePageSheets)
	}
	if o.TrackedChanges < models.TrackedChangesAccepted || o.TrackedChanges > models.TrackedChangesMarked {
		return fmt.Errorf("%w: tracked changes view %d", typeset.ErrInvalidOptions, o.TrackedChanges)
	}
	if o.Comments < models.CommentsHidden || o.Comments > models.CommentsMargin {
		return fmt.Errorf("%w: comments view %d", typeset.ErrInvalidOptions, o.Comments)
	}
	if o.Notes < models.NotesHidden || o.Notes > models.NotesOnly {
		return fmt.Errorf("%w: notes view %d", typeset.ErrInvalidOptions, o.Notes)
	}
	if o.Recalculation < models.RecalculateAsNeeded || o.Recalculation > models.RecalculateAlways {
		return fmt.Errorf("%w: recalculation mode %d", typeset.ErrInvalidOptions, o.Recalculation)
	}
	if o.Locale != "" && !numfmt.Known(o.Locale) {
		return fmt.Errorf("%w: locale %q", typeset.ErrInvalidOptions, warn.Shown(string(o.Locale)))
	}
	if o.Sheets != nil && o.SheetNumbers != nil {
		return fmt.Errorf("%w: sheet names and sheet numbers exclude each other", typeset.ErrInvalidOptions)
	}
	if o.MaxInputBytes < 0 {
		return fmt.Errorf("%w: max input bytes %d is negative", typeset.ErrInvalidOptions, o.MaxInputBytes)
	}
	if o.MaxParsedBytes < 0 {
		return fmt.Errorf("%w: max parsed bytes %d is negative", typeset.ErrInvalidOptions, o.MaxParsedBytes)
	}
	if o.MaxPages < 0 {
		return fmt.Errorf("%w: max pages %d is negative", typeset.ErrInvalidOptions, o.MaxPages)
	}
	return nil
}

// Source returns how a package converter reads its source under o.
func (o Options) Source() SourceOptions {
	return SourceOptions{MaxBytes: o.MaxInputBytes, Hold: o.SourceHold, Dir: o.TempDir}
}

// FittedPageLimit returns the largest side of a page sized from its
// content (see [Options.FittedLimit]).
func (o Options) FittedPageLimit() float64 {
	if o.FittedLimit > 0 {
		return o.FittedLimit
	}
	return typeset.FittedPageLimit(typeset.Version17)
}
