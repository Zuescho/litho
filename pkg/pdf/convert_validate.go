package pdf

import (
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/compliance"
	htmlconv "github.com/gotenberg/litho/pkg/internal/convert/html"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// maxConvertFontSize is the largest font size [WithFontSize] takes, in
// points: the largest the text stack lays out.
const maxConvertFontSize = 1000

// maxConvertLineHeight is the largest multiple [WithLineHeight] takes. Not
// spec-mandated: it keeps the line advance finite, and a multiple past it
// puts one line on a page at any size typesetting uses.
const maxConvertLineHeight = 100

// maxConvertTabWidth is the widest tab stop [WithTabWidth] takes, in
// characters. Anti-DoS guard, not spec-mandated: a tab stop wider than a
// line of any page moves every tab to the next line.
const maxConvertTabWidth = 64

// The range of [WithFirstPageNumber]: the page counter's range in the HTML
// converter, which counts from the value before the first page.
const (
	minFirstPageNumber = htmlconv.MinPageCounterStart + 1
	maxFirstPageNumber = htmlconv.MaxPageCounterStart + 1
)

// maxCSVSeparators bounds the separators [WithCSVSeparators] takes.
// Anti-DoS guard, not spec-mandated: every field boundary is tested against
// each, and a file is written with one separator, rarely two.
const maxCSVSeparators = 8

// maxConvertSheets bounds the sheets [WithSheets] and [WithSheetNumbers]
// name. Anti-DoS guard, not spec-mandated: each name is matched against the
// workbook's sheets, and a workbook of more sheets than this converts past
// [models.Limits.MaxConvertPages] anyway.
const maxConvertSheets = 4096

// validate reports the first option out of range, or the first two options
// that exclude each other, wrapped in [ErrInvalidConvertOptions]; nil when
// the options hold together. The option types let a conversion set only
// the options its format takes, so every field that is set is checked.
func (o *convertConfig) validate() error {
	if o.paperSet {
		if err := checkPaper("paper", o.paper); err != nil {
			return err
		}
	}
	if o.defaultPaperSet {
		if err := checkPaper("default paper", o.defaultPaper); err != nil {
			return err
		}
	}
	if o.orientation < models.OrientationSource || o.orientation > models.OrientationPerPage {
		return fmt.Errorf("%w: orientation %d", ErrInvalidConvertOptions, o.orientation)
	}
	if o.defaultLang != "" && (strings.TrimSpace(o.defaultLang) != o.defaultLang || !compliance.IsValidLangTag(o.defaultLang)) {
		// ISO 32000-1, 14.9.2 takes a language identifier as BCP 47 (RFC
		// 3066) defines it; validators read the tag as written, so
		// surrounding spaces are refused rather than trimmed.
		return fmt.Errorf("%w: default language %q is not a well-formed language tag", ErrInvalidConvertOptions, warn.Shown(o.defaultLang))
	}
	if o.singlePage && o.pageRanges != "" {
		return fmt.Errorf("%w: a single page has no page range to select", ErrInvalidConvertOptions)
	}
	if err := o.validateMargins(); err != nil {
		return err
	}
	if err := o.validateText(); err != nil {
		return err
	}
	if err := o.validateHTML(); err != nil {
		return err
	}
	return o.validateOffice()
}

// checkPaper reports a paper whose sides do not both lie in the page sizes
// ISO 32000-1, Annex C.2, Table C.1 allows, as an error wrapping both
// [ErrInvalidConvertOptions] and [ErrInvalidPageSize].
func checkPaper(name string, p models.Paper) error {
	if err := checkPageSize(p.Width, p.Height); err != nil {
		return fmt.Errorf("%w: %s: %w", ErrInvalidConvertOptions, name, err)
	}
	return nil
}

// validateMargins reports a margin that is not a finite number of points,
// zero or more.
func (o *convertConfig) validateMargins() error {
	for side, name := range [4]string{css.Top: "top", css.Right: "right", css.Bottom: "bottom", css.Left: "left"} {
		if v := o.margins.Points[side]; o.margins.Set[side] && (!finite(v) || v < 0) {
			return fmt.Errorf("%w: %s margin %v is not a finite number of points, zero or more", ErrInvalidConvertOptions, name, v)
		}
	}
	return nil
}

// validateMarginRoom reports margins that leave no room on the paper the
// options name. An Office source has pages and margins of its own: its
// sides no option sets count for nothing here, and without [WithPaper] so
// does its paper. Its converter refuses what the file's own page decides.
func (o *convertConfig) validateMarginRoom(kind convertKind) error {
	if !o.margins.Across() && !o.margins.Down() {
		return nil
	}
	m := o.margins.Apply([4]float64{})
	switch kind {
	case kindText, kindHTML, kindMarkdown:
		m[css.Top], m[css.Right], m[css.Bottom], m[css.Left] = o.pageMargins()
	case kindDOCX, kindODT, kindXLSX, kindODS, kindCSV:
		if !o.paperSet || o.onePagePerSheet {
			return nil
		}
	case kindPPTX, kindODP, kindImage:
		return nil
	}
	w, h := o.turned(o.basePaper())
	if o.orientation == models.OrientationPerPage {
		// Each page decides how the paper turns: only margins that fit
		// neither way are refused here, and the converter refuses the rest.
		w, h = max(w, h), max(w, h)
	}
	if m[css.Left]+m[css.Right] >= w {
		return fmt.Errorf("%w: left and right margins %v and %v leave no room on a page %v points wide", ErrConvertMarginsTooLarge, m[css.Left], m[css.Right], w)
	}
	if m[css.Top]+m[css.Bottom] >= h {
		return fmt.Errorf("%w: top and bottom margins %v and %v leave no room on a page %v points high", ErrConvertMarginsTooLarge, m[css.Top], m[css.Bottom], h)
	}
	return nil
}

// validateText reports a text option out of range.
func (o *convertConfig) validateText() error {
	if o.fontSizeSet && !positiveUpTo(o.fontSize, maxConvertFontSize) {
		return fmt.Errorf("%w: font size %v is not in (0, %d]", ErrInvalidConvertOptions, o.fontSize, maxConvertFontSize)
	}
	if o.lineHeightSet && !positiveUpTo(o.lineHeight, maxConvertLineHeight) {
		return fmt.Errorf("%w: line height %v is not in (0, %d]", ErrInvalidConvertOptions, o.lineHeight, maxConvertLineHeight)
	}
	if o.tabWidthSet && (o.tabWidth < 1 || o.tabWidth > maxConvertTabWidth) {
		return fmt.Errorf("%w: tab width %d is not in [1, %d]", ErrInvalidConvertOptions, o.tabWidth, maxConvertTabWidth)
	}
	return nil
}

// positiveUpTo reports whether v lies in (0, upper]; NaN does not.
func positiveUpTo(v, upper float64) bool {
	return v > 0 && v <= upper
}

// within reports whether v lies in [lo, hi]; NaN does not.
func within(v, lo, hi float64) bool {
	return v >= lo && v <= hi
}

// validateHTML reports an HTML or Markdown option out of range.
func (o *convertConfig) validateHTML() error {
	if o.media != "" && o.media != htmlconv.MediaPrint && o.media != htmlconv.MediaScreen {
		return fmt.Errorf("%w: media type %q is neither %q nor %q", ErrInvalidConvertOptions, warn.Shown(o.media), htmlconv.MediaPrint, htmlconv.MediaScreen)
	}
	if o.scaleSet && !within(o.scale, htmlconv.MinScale, htmlconv.MaxScale) {
		return fmt.Errorf("%w: scale %v is not in [%v, %v]", ErrInvalidConvertOptions, o.scale, htmlconv.MinScale, htmlconv.MaxScale)
	}
	if o.baseURL != "" {
		if u, err := url.Parse(o.baseURL); err != nil || !u.IsAbs() {
			return fmt.Errorf("%w: base URL %q is not an absolute URL", ErrInvalidConvertOptions, warn.Shown(o.baseURL))
		}
	}
	// The names are checked in order, so that of several bad names the
	// error names the same one every time.
	for _, name := range slices.Sorted(maps.Keys(o.mediaFeatures)) {
		if name == "" || name != strings.ToLower(name) {
			return fmt.Errorf("%w: media feature %q is not a lowercase name", ErrInvalidConvertOptions, warn.Shown(name))
		}
	}
	if o.firstPageNumberSet && (o.firstPageNumber < minFirstPageNumber || o.firstPageNumber > maxFirstPageNumber) {
		return fmt.Errorf("%w: first page number %d is not in [%d, %d]", ErrInvalidConvertOptions, o.firstPageNumber, minFirstPageNumber, maxFirstPageNumber)
	}
	if err := o.checkBandPages(); err != nil {
		return err
	}
	if o.markdownTemplateSet && o.markdownTemplate == "" {
		return fmt.Errorf("%w: an empty Markdown template never calls toHTML", ErrInvalidConvertOptions)
	}
	return nil
}

// validateFor reports an option the source's kind does not take, before
// the source is read: margins that leave no room on its paper, and comments
// in the margin, which a spreadsheet and a presentation do not print
// (LibreOffice prints them unchanged, their comments in the margin).
func (o *convertConfig) validateFor(kind convertKind) error {
	if err := o.validateMarginRoom(kind); err != nil {
		return err
	}
	if o.comments != models.CommentsMargin {
		return nil
	}
	switch kind {
	case kindXLSX, kindODS:
		return fmt.Errorf("%w: a spreadsheet prints no comments in the margin", ErrInvalidConvertOptions)
	case kindPPTX, kindODP:
		return fmt.Errorf("%w: a presentation prints no comments in the margin", ErrInvalidConvertOptions)
	case kindHTML, kindMarkdown, kindText, kindDOCX, kindODT, kindCSV, kindImage:
	}
	return nil
}

// validateOffice reports an Office option out of range, or two that exclude
// each other.
func (o *convertConfig) validateOffice() error {
	if o.trackedChanges < models.TrackedChangesAccepted || o.trackedChanges > models.TrackedChangesMarked {
		return fmt.Errorf("%w: tracked changes view %d", ErrInvalidConvertOptions, o.trackedChanges)
	}
	if o.comments < models.CommentsHidden || o.comments > models.CommentsMargin {
		return fmt.Errorf("%w: comments view %d", ErrInvalidConvertOptions, o.comments)
	}
	if o.recalculation < models.RecalculateAsNeeded || o.recalculation > models.RecalculateAlways {
		return fmt.Errorf("%w: recalculation mode %d", ErrInvalidConvertOptions, o.recalculation)
	}
	if o.onePagePerSheet && (o.paperSet || o.orientation != models.OrientationSource) {
		return fmt.Errorf("%w: a sheet laid out on one page takes its content's size, not a paper or an orientation", ErrInvalidConvertOptions)
	}
	if f := o.fitToPages; o.fitSet && (f.Wide < 0 || f.Tall < 0 || f == office.PageFit{}) {
		return fmt.Errorf("%w: a sheet fitted to %d pages across and %d down: each count is 0 or more, one of them at least 1", ErrInvalidConvertOptions, f.Wide, f.Tall)
	}
	if o.fitSet && o.onePagePerSheet {
		return fmt.Errorf("%w: a sheet laid out on one page takes its content's size and is not fitted to pages", ErrInvalidConvertOptions)
	}
	if o.repeatRowsSet && o.repeatRows < 1 {
		return fmt.Errorf("%w: %d repeated rows: at least 1", ErrInvalidConvertOptions, o.repeatRows)
	}
	if o.repeatRowsSet && o.onePagePerSheet {
		return fmt.Errorf("%w: a sheet laid out on one page repeats no row", ErrInvalidConvertOptions)
	}
	if err := o.validateSheets(); err != nil {
		return err
	}
	if o.locale != "" && !numfmt.Known(o.locale) {
		return fmt.Errorf("%w: unknown locale %q: give a language and a region, such as en-US", ErrInvalidConvertOptions, warn.Shown(string(o.locale)))
	}
	if o.csvSeparatorSet {
		if len(o.csvSeparators) == 0 || len(o.csvSeparators) > maxCSVSeparators {
			return fmt.Errorf("%w: %d CSV separators: between 1 and %d", ErrInvalidConvertOptions, len(o.csvSeparators), maxCSVSeparators)
		}
		for _, r := range o.csvSeparators {
			if r == '"' || r == '\n' || r == '\r' || r == utf8.RuneError || !utf8.ValidRune(r) {
				return fmt.Errorf("%w: CSV separator %q", ErrInvalidConvertOptions, r)
			}
		}
	}
	if o.notes < models.NotesHidden || o.notes > models.NotesOnly {
		return fmt.Errorf("%w: notes view %d", ErrInvalidConvertOptions, o.notes)
	}
	switch o.handouts {
	case 0:
	case 1, 2, 3, 4, 6, 9:
		if o.notes != models.NotesHidden {
			return fmt.Errorf("%w: handouts and notes pages exclude each other", ErrInvalidConvertOptions)
		}
	default:
		return fmt.Errorf("%w: %d slides a handout page: 1, 2, 3, 4, 6 or 9", ErrInvalidConvertOptions, o.handouts)
	}
	return nil
}

// validateSheets reports a sheet selection that names nothing, names too
// much, or is given both by name and by number.
func (o *convertConfig) validateSheets() error {
	if o.sheetsSet && o.sheetNumbersSet {
		return fmt.Errorf("%w: sheet names and sheet numbers exclude each other", ErrInvalidConvertOptions)
	}
	if o.sheetsSet && (len(o.sheets) == 0 || len(o.sheets) > maxConvertSheets) {
		return fmt.Errorf("%w: %d sheet names: between 1 and %d", ErrInvalidConvertOptions, len(o.sheets), maxConvertSheets)
	}
	if o.sheetNumbersSet {
		if len(o.sheetNumbers) == 0 || len(o.sheetNumbers) > maxConvertSheets {
			return fmt.Errorf("%w: %d sheet numbers: between 1 and %d", ErrInvalidConvertOptions, len(o.sheetNumbers), maxConvertSheets)
		}
		for _, n := range o.sheetNumbers {
			if n < 1 {
				return fmt.Errorf("%w: sheet number %d: the first sheet is 1", ErrInvalidConvertOptions, n)
			}
		}
	}
	return nil
}
