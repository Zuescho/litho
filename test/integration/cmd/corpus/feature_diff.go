package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/gotenberg/litho/pkg/models"
	"github.com/gotenberg/litho/pkg/pdf"
	"github.com/gotenberg/litho/test/integration/fixture"
)

// diffDPI is the resolution both sides of the diff cell are drawn at, that
// of the render goldens: one pixel per point.
const diffDPI = renderDPI

// metricReferenceUndrawn counts the diff fixtures left unscored because
// litho's renderer could not draw a page of their reference. An inventory,
// not gated: each is a finding about the renderer.
const metricReferenceUndrawn = "reference_undrawn"

// metricDeadEnd counts the diff fixtures left unscored because their
// options mark them a dead end (fixture.DeadEnd). An inventory, not gated:
// each is a judgement recorded beside the fixture.
const metricDeadEnd = "dead_end"

// metricMissingFonts counts the diff fixtures whose conversion reports at
// least one missing font family drawn in a family without its advance
// widths ([models.MissingFont]), with the fixture fonts the corpus converts
// with. An inventory, not gated: it says which documents need a face the
// fixture fonts lack, not whether litho converts them right.
const metricMissingFonts = "missing_fonts_incompatible"

// metricDeadEndPasses counts the fixtures marked a dead end whose scores
// clear the bars: the mark is stale, and the fixture fails until it goes.
// A cost metric.
const metricDeadEndPasses = "dead_end_passes"

// The layout score's tolerance of position (see [layoutScore]), in pixels
// at 72 dpi. A page is halved to one pixel per two points, blurred with a box
// of layoutBlur half-pixels each way, cut into bands of layoutBand
// half-pixel rows, and each band compared with the other page shifted by up
// to layoutShiftY rows and layoutShiftX columns. The blur, 12 points each
// way, turns words into blobs, so glyphs placed a pixel or two apart, or
// drawn by another rasterizer, read alike, while a line of other words, a
// missing block or an image out of place does not. The band search, 12
// points up or down and 4 across, absorbs a line pitch a fraction of a
// pixel apart, which drifts by a few pixels over a page, without letting a
// band slide onto the next line of text.
const (
	layoutBlur   = 6
	layoutBand   = 16
	layoutShiftY = 6
	layoutShiftX = 2
)

// diffScoreTolerance is how far a fixture's score may drop below the
// baseline's before corpus check calls it a regression: 0.02, two points of
// text F1 or of layout, a word in a paragraph of a hundred. Litho is
// deterministic, so a drop is a change of the converter, not noise; the
// tolerance lets a change that trades a little layout for a correctness fix
// through without a baseline recapture.
const diffScoreTolerance = 0.02

// The bars a fixture must clear on text and layout to count as matched in
// the cell's count. The baseline gates each score itself; the count reads how
// many fixtures look like Chromium's. Both sit between what Chromium's own
// PDF scores against its goldens, where litho reads a PDF PDF.js reads too
// and draws both sides, and what another document scores: the gap is the
// room a faithful conversion by another engine has.
//
// # Corpus evidence
//
//   - litho/html, gotenberg/html: each Chromium reference converted back through the feature (litho
//     reads and draws the PDF the goldens come from) scores text F1 1 on 11
//     sources and 0.89 on i18n, whose Arabic, Hebrew and Thai litho's text
//     extraction and PDF.js tokenise apart; layout and strict 1, both sides
//     being one drawing.
//   - probe, html: litho's drawing of each reference's first page shifted by 1 or
//     2 pixels both ways, or stretched by 1% down the page (a line pitch a
//     fraction of a pixel apart), scores layout 0.92 to 0.99 against its
//     golden.
//   - litho/html, gotenberg/html: the lists reference scored against the 11 other sources reaches
//     text F1 0.14 and layout 0.05 at most (markdown), and a blank page
//     scores 0 on both.
const (
	diffTextBar   = 0.85
	diffLayoutBar = 0.75
)

// The scores the diff feature records per fixture, each in [0, 1].
const (
	scorePages  = "pages"
	scoreText   = "text_f1"
	scoreLinks  = "link_recall"
	scoreLayout = "layout"
	scoreStrict = "strict"
	// scoreOutline is the share of the reference's outline items, by title
	// and target page, litho's outline holds too; 1 when the reference has
	// no outline. A CSV fixture's items are matched by page alone:
	// LibreOffice names the sheet, and its outline entry, after the
	// upload's file name, a UUID of Gotenberg's.
	scoreOutline = "outline_recall"
)

// diffPageSizeSlack is how far, in points, a page's width or height may lie
// from the reference's before the page counts as another size: 1 point,
// above the rounding of Chromium's media boxes (595.92 for A4's 595.28, a
// 1/300 inch grid) and below any size a print option sets, a landscape page
// or a single page cut to its content differing by tens of points.
const diffPageSizeSlack = 1.0

// metricPagesEqual counts the fixtures whose page count is Chromium's.
const metricPagesEqual = "pages_equal"

// diffFontsTarget is the make target that fetches the fonts the diff feature
// converts with.
const diffFontsTarget = "make corpus-fetch CORPUS=fonts"

// diffLinkGolden is the golden gen-links.mjs writes for one Chromium PDF.
type diffLinkGolden struct {
	ID       string     `json:"id"`
	NumPages int        `json:"numPages"`
	Links    []diffLink `json:"links"`
	Error    string     `json:"error,omitempty"`
}

// diffLink is one Link annotation: its page, rectangle and target.
type diffLink struct {
	Page     int       `json:"page"`
	Rect     []float64 `json:"rect"`
	URI      string    `json:"uri,omitempty"`
	DestPage int       `json:"destPage,omitempty"`
}

// key is what two links must share to count as the same link: the page and
// the target. Rectangles move with any layout difference, so they are not
// compared. A URI is compared normalised (see [normalizeLinkURI]).
func (l diffLink) key() string {
	if l.URI != "" {
		return fmt.Sprintf("%d uri %s", l.Page, normalizeLinkURI(l.URI))
	}
	return fmt.Sprintf("%d page %d", l.Page, l.DestPage)
}

// dead reports a link without a target: no URI, and a destination that
// resolves to no page. Chromium writes one for a fragment link of a framed
// document, naming a destination its PDF never defines, so a reader that
// follows it goes nowhere.
func (l diffLink) dead() bool {
	return l.URI == "" && l.DestPage == 0
}

// normalizeLinkURI writes a URI the way a browser serialises it, so two
// spellings of one target compare equal: the scheme and host lower-cased, and
// an empty path of a URI with a host written "/" (WHATWG URL, the path of a
// special URL is never empty). Chromium writes "https://gotenberg.dev/" for
// the source's "https://gotenberg.dev". A URI that does not parse is
// compared as written.
func normalizeLinkURI(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return s
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	if u.Host != "" && u.Path == "" && u.RawPath == "" {
		u.Path = "/"
	}
	return u.String()
}

// diffGolden is everything the goldens hold for one source.
type diffGolden struct {
	text  *pdfjsReference
	links *diffLinkGolden
	// pdf is the provisioned reference PDF, whose pages [diffFeature.Run]
	// draws with litho's renderer as it draws litho's own.
	pdf string
	// sizes are the reference's page sizes in points, read with litho from
	// the provisioned Chromium PDF; nil skips the page size check.
	sizes []diffPageSize
	// outline is the reference's outline, flattened in outline order.
	outline []diffOutlineItem
	// missingFonts are the faces a Microsoft reference draws that no
	// fixture font draws as it does (see [missingReferenceFaces]): the
	// fixture is then left unscored.
	missingFonts []string
	// widgets are the widgets of the reference's interactive form, push
	// buttons left out, which [scoreFields] scores; formUnread is set for
	// a reference with a form qpdf was not there to read.
	widgets    []diffWidget
	formUnread bool
	// uploaded marks a reference LibreOffice wrote through Gotenberg's
	// route, whose links to files name the folder the route saved the
	// upload in ([statedLink]).
	uploaded bool
}

// diffPageSize is a page's width and height in points, after /Rotate.
type diffPageSize struct {
	W, H float64
}

// matches reports whether two page sizes agree within diffPageSizeSlack.
func (s diffPageSize) matches(o diffPageSize) bool {
	return math.Abs(s.W-o.W) <= diffPageSizeSlack && math.Abs(s.H-o.H) <= diffPageSizeSlack
}

// diffOutlineItem is one outline item: its title and the page it leads to.
type diffOutlineItem struct {
	Title string `json:"title"`
	Page  int    `json:"page"`
}

// key is what two outline items must share to count as the same item: the
// title, NFKC-normalised with its white space collapsed, and the page.
func (o diffOutlineItem) key() string {
	return fmt.Sprintf("%d %s", o.Page, strings.Join(textTokens(o.Title), " "))
}

// flattenOutline lists a bookmark tree depth first, in outline order.
func flattenOutline(marks []models.Bookmark) []diffOutlineItem {
	var out []diffOutlineItem
	var walk func([]models.Bookmark)
	walk = func(bs []models.Bookmark) {
		for _, b := range bs {
			out = append(out, diffOutlineItem{Title: b.Title, Page: b.PageNumber})
			walk(b.Children)
		}
	}
	walk(marks)
	return out
}

// diffFeature scores litho's HTML converter against Chromium, the engine it
// replaces in Gotenberg. Each source of an html corpus is converted by
// litho at the options of its options.json (test/integration/fixture: by default
// print media, A4, Gotenberg's default margins) and compared with the PDF
// Gotenberg's Chromium route wrote from the same source at the same options,
// read at provisioning by PDF.js (text, links), at load by litho (page
// sizes, outline), and drawn by litho's renderer when scored, as litho's
// conversion is ([drawDiffPage]). It scores the Office
// converters against LibreOffice alike: each docx, odt, xlsx, ods, csv,
// pptx or odp corpus source is converted at the LibreOffice route's fields its
// options.json names and compared with the PDF that route wrote, a
// reference the host builds and [diffFeature.Prepare] checks, both sides
// drawn without annotations. Six scores, each in [0, 1], land in the
// baseline per fixture, and a seventh for a reference with form fields:
//
//   - pages: the smaller page count over the larger, times the share of the
//     pages both have whose width and height lie within diffPageSizeSlack of
//     the reference's: 1 when the counts and every size agree.
//   - text_f1: the token F1 of each page's text, litho's extraction of its
//     PDF against PDF.js's of Chromium's, NFKC-normalised and split at
//     whitespace and at every character of the East Asian scripts written
//     without spaces ([textTokens]), averaged over the pages either has. A source whose
//     options name an expected text (fixture.ExpectedTextName) scores the
//     token F1 of litho's text, every page in order, against that file
//     instead, and the reference's text is not read.
//   - link_recall: the share of Chromium's links, by page and target, litho
//     writes too; 1 when Chromium writes none. A link of Chromium's whose
//     destination its PDF does not define is not counted.
//   - layout: how much of the ink of the two pages lies in the same place,
//     blurred and matched band by band within a few pixels (see
//     [layoutScore]), averaged over the pages.
//   - strict: the share of pages the render cell's pixel rule matches.
//   - outline_recall: the share of the reference's outline items, by title
//     and target page, litho's outline holds; 1 when the reference has none.
//   - field_recall, for a reference whose interactive form holds widgets:
//     the share of them litho's output holds by kind, page, place and
//     value (see [scoreFields]).
//
// A missing page scores 0 on every per-page score. Two engines lay text out
// with their own line breaking and font metrics, so strict stays low even
// for a faithful conversion; layout is the number to read, strict the one
// that says a page is right. A conversion error scores 0 everywhere.
type diffFeature struct {
	convert reportConverter

	mu        sync.RWMutex
	goldens   map[string]*diffGolden
	fontDirs  []string
	reportDir string

	// m is the corpus: its references (see [Manifest.References]) and its
	// name, which the commands a stale reference asks for name; testdataRoot
	// is its testdata root. office reads every source as an Office document.
	m            *Manifest
	testdataRoot string
	office       bool
	// pins are the resolved pins the references are checked against; nil
	// reads versions.env.
	pins map[string]string
	// borrowed maps a fixture whose options.json names reference_of to the
	// fixture whose goldens it is scored against, and lithoOnly a fixture
	// that sets litho's own options without one to those options: it has no
	// golden (see [referencePlan]).
	borrowed  map[string]string
	lithoOnly map[string][]string
	// qpdf is the qpdf the forms of the references and of litho's output
	// are read with ([scoreFields]), "" when it is not installed.
	qpdf string
}

func newDiffFeature() *diffFeature {
	f := &diffFeature{convert: convertReporting, goldens: make(map[string]*diffGolden)}
	if p, err := exec.LookPath("qpdf"); err == nil {
		f.qpdf = p
	}
	return f
}

func (f *diffFeature) Name() string { return "diff" }

// GoldenSource names the engine the references come from, the one the
// corpus's manifest names: Chromium for the html corpora, LibreOffice or
// Microsoft for an Office corpus.
func (f *diffFeature) GoldenSource() string {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.m != nil && f.m.References != nil {
		return f.m.References.Engine
	}
	return engineChromium
}

// SetManifest records the corpus whose references the cell checks.
func (f *diffFeature) SetManifest(m *Manifest) {
	f.mu.Lock()
	f.m, f.testdataRoot, f.office = m, m.TestdataRoot(), m.References != nil && m.References.Engine != engineChromium
	f.mu.Unlock()
}

// ScoreTolerance is the drop each recorded score may take.
func (f *diffFeature) ScoreTolerance() float64 { return diffScoreTolerance }

// SetReportDir sets where pages that fail the strict rule are drawn.
func (f *diffFeature) SetReportDir(dir string) {
	f.mu.Lock()
	f.reportDir = dir
	f.mu.Unlock()
}

// LoadGoldens reads the text and link goldens under dir, keyed by reference
// name, the fixture ID with "/" written "__" ([reportName]), and finds each
// one's reference PDF; a source needs all three.
func (f *diffFeature) LoadGoldens(dir string) error {
	f.mu.RLock()
	office := f.office
	checkFonts := f.m != nil && f.m.References != nil && f.m.References.Engine == engineMicrosoft
	libreOffice := f.m != nil && f.m.References != nil && f.m.References.Engine == engineLibreOffice
	f.mu.RUnlock()
	texts := make(map[string]*pdfjsReference)
	var textMu sync.RWMutex
	if err := loadPDFJSReferences(filepath.Join(dir, "text"), texts, &textMu); err != nil {
		return err
	}
	links, err := loadDiffJSON[diffLinkGolden](filepath.Join(dir, "links"))
	if err != nil {
		return err
	}
	// The provisioned Chromium PDFs sit at <testdata>/html/pdfs, two levels
	// above goldens/diff (the manifest's pdf_root).
	pdfsDir := filepath.Join(filepath.Dir(filepath.Dir(dir)), "pdfs")
	fonts, err := fixtureFontDirs(fixtureFontsRoot(), diffFontsTarget)
	if err != nil {
		return err
	}
	var faces *fixtureFaces
	var qpdf string
	if checkFonts {
		// A Microsoft corpus's sources are of the formats converted with the
		// core fonts too ([sourceFontDirs]).
		withCore, err := sourceFontDirs(fonts, fixture.FormatDOCX, nil)
		if err != nil {
			return err
		}
		if faces, err = indexFixtureFaces(context.Background(), withCore); err != nil {
			return fmt.Errorf("index the fixture fonts: %w", err)
		}
		if qpdf, err = exec.LookPath("qpdf"); err != nil {
			fmt.Fprintln(os.Stderr, "diff: qpdf not found; each face of a reference judged by its name alone")
		}
	}
	goldens := make(map[string]*diffGolden, len(texts))
	for id, t := range texts {
		l := links[id]
		if l == nil {
			continue
		}
		ref := filepath.Join(pdfsDir, id+".pdf")
		sizes, outline, err := readReferenceShape(context.Background(), ref)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return fmt.Errorf("diff reference %s: %w", id, err)
		}
		g := &diffGolden{text: t, links: l, pdf: ref, sizes: sizes, outline: outline, uploaded: libreOffice}
		if office {
			f.referenceForm(g, ref)
		}
		if checkFonts {
			missing, err := referenceMissingFaces(context.Background(), qpdf, ref, faces)
			if err != nil {
				fmt.Fprintf(os.Stderr, "diff: reading the fonts of reference %s: %v; scored as it is\n", id, err)
			} else {
				g.missingFonts = missing
			}
		}
		goldens[id] = g
	}
	if len(goldens) == 0 {
		return ErrNoGoldens
	}
	f.mu.Lock()
	f.goldens, f.fontDirs = goldens, fonts
	f.mu.Unlock()
	return nil
}

// readReferenceShape reads the page sizes and the outline of a reference
// PDF with litho.
func readReferenceShape(ctx context.Context, path string) ([]diffPageSize, []diffOutlineItem, error) {
	data, err := os.ReadFile(path) //nolint:gosec // provisioned reference under the corpus testdata root
	if err != nil {
		return nil, nil, err
	}
	r, err := pdf.Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, nil, fmt.Errorf("open: %w", err)
	}
	defer r.Close()
	sizes, err := pageSizes(ctx, r)
	if err != nil {
		return nil, nil, err
	}
	marks, err := r.Bookmarks(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("read the outline: %w", err)
	}
	return sizes, flattenOutline(marks), nil
}

// maxDiffPages bounds the pages the diff feature reads and scores of one
// conversion. Anti-DoS guard, not spec-mandated: a layout bug that loops
// pages would otherwise draw thousands. It is above maxConvertedPages
// because a spreadsheet's print ranges run longer than any web page: the
// longest reference, ods's sc/tdf134332.ods, prints 208 pages, and a
// reference over the cap could never score its page count.
const maxDiffPages = 256

// pageSizes lists the size of each page of r, up to maxDiffPages.
func pageSizes(ctx context.Context, r *pdf.Reader) ([]diffPageSize, error) {
	n, err := r.PageCount(ctx)
	if err != nil {
		return nil, fmt.Errorf("count pages: %w", err)
	}
	n = min(n, maxDiffPages)
	sizes := make([]diffPageSize, 0, n)
	for p := 1; p <= n; p++ {
		pg, err := r.Page(ctx, p)
		if err != nil {
			return nil, fmt.Errorf("read page %d: %w", p, err)
		}
		sizes = append(sizes, diffPageSize{W: pg.Width, H: pg.Height})
	}
	return sizes, nil
}

// loadDiffJSON decodes every JSON file of dir into a map keyed by file name
// without its extension. A missing directory is [ErrNoGoldens].
func loadDiffJSON[T any](dir string) (map[string]*T, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, ErrNoGoldens
	}
	out := make(map[string]*T, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name())) //nolint:gosec // golden under the corpus testdata root
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", e.Name(), err)
		}
		v := new(T)
		if err := json.Unmarshal(data, v); err != nil {
			return nil, fmt.Errorf("decode %s: %w", e.Name(), err)
		}
		out[strings.TrimSuffix(e.Name(), ".json")] = v
	}
	return out, nil
}

func (f *diffFeature) HasGolden(fixtureID string) bool { return f.golden(fixtureID) != nil }

func (f *diffFeature) golden(id string) *diffGolden {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if other, ok := f.borrowed[id]; ok {
		id = other
	}
	if _, ok := f.lithoOnly[id]; ok {
		// A golden left from a reference built before the source set
		// litho's own options is another document's.
		return nil
	}
	return f.goldens[reportName(id)]
}

// CountsSkippedMetrics counts the metrics of the fixtures the cell leaves
// unscored, reference_fonts_missing, reference_undrawn and dead_end.
func (f *diffFeature) CountsSkippedMetrics() {}

// diffOutput is Run's output.
type diffOutput struct {
	Outcome     string             `json:"outcome"`
	Reason      string             `json:"reason,omitempty"`
	Pages       int                `json:"pages"`
	GoldenPages int                `json:"golden_pages"`
	Scores      map[string]float64 `json:"scores"`
	PageResults []diffPageResult   `json:"page_results,omitempty"`
	// ReferenceOf names the fixture whose reference the conversion was
	// scored against, when its options.json borrows one.
	ReferenceOf string `json:"reference_of,omitempty"`
	// MissingFonts are the faces the reference draws that no fixture font
	// draws as it does: the fixture is left unscored.
	MissingFonts []string `json:"reference_fonts_missing,omitempty"`
	// Undrawn says which page of the reference litho's renderer could not
	// draw, and why: the fixture is left unscored.
	Undrawn string `json:"reference_undrawn,omitempty"`
	// PDFSHA256 is the SHA-256 of litho's PDF, in hexadecimal.
	PDFSHA256 string `json:"pdf_sha256,omitempty"`
	// ExpectedText reports a text score against the source's expected
	// text, not the reference's: its page results carry no text score.
	ExpectedText bool `json:"expected_text,omitempty"`
	// DeadEnd is the dead-end mark the source's options carry: the
	// fixture is left unscored, unless its scores clear the bars.
	DeadEnd *fixture.DeadEnd `json:"dead_end,omitempty"`
	// ReplacedFonts are the families litho's conversion report lists as
	// missing and drew in a family without their advance widths, with the
	// fixture fonts the corpus converts with.
	ReplacedFonts []string `json:"replaced_fonts,omitempty"`
}

// replacedFonts returns the families of missing whose replacement is not
// metric-compatible, in the report's order.
func replacedFonts(missing []models.MissingFont) []string {
	var out []string
	for _, m := range missing {
		if !m.Compatible {
			out = append(out, m.Family)
		}
	}
	return out
}

// diffPageResult is the comparison of one page.
type diffPageResult struct {
	Page   int     `json:"page"`
	TextF1 float64 `json:"text_f1"`
	Layout float64 `json:"layout"`
	Strict bool    `json:"strict"`
	Detail string  `json:"detail,omitempty"`
}

// diffLithoPage is what litho's PDF holds on one page.
type diffLithoPage struct {
	text  string
	links []diffLink
	img   image.Image
	size  diffPageSize
}

// diffLithoDoc is what litho's PDF holds: its pages and its outline.
type diffLithoDoc struct {
	pages   []diffLithoPage
	outline []diffOutlineItem
}

// Run converts the source, reads litho's PDF back and scores it against the
// goldens. srcPath is the source directory, or a file in it.
func (f *diffFeature) Run(ctx context.Context, srcPath, fixtureID string) ([]byte, error) {
	g := f.golden(fixtureID)
	if g == nil {
		return json.Marshal(diffOutput{Outcome: outcomeError, Reason: "no golden", Scores: zeroDiffScores()})
	}
	f.mu.RLock()
	fonts, reportDir, office := f.fontDirs, f.reportDir, f.office
	f.mu.RUnlock()
	// Each side has its own time limit: litho converting and drawing its
	// PDF, then the reference's pages drawn ([FixtureTimeout] grants both).
	lctx, cancel := context.WithTimeout(ctx, perFileTimeout)
	defer cancel()
	src, settings, err := sourceSettings(srcPath, office, fonts)
	if err == nil && office {
		err = f.readImportedOptions(srcPath, fixtureID, &settings)
	}
	var ref *pdf.Reader
	defer func() {
		if ref != nil {
			_ = ref.Close()
		}
	}()
	var data []byte
	var missing []models.MissingFont
	if err == nil {
		if settings.Office != nil && settings.Office.Options.Date == "" && settings.Format != fixture.FormatDOCX {
			// An Office source that states no date converts at its
			// reference's; a Word document keeps the results its fields
			// saved, as Word for the web prints them.
			if ref, err = openReference(g.pdf); err != nil {
				return nil, err
			}
			if day, ok := referenceDay(lctx, ref); ok {
				settings.Extra = append(settings.Extra, pdf.WithDate(day))
			}
		}
		data, missing, err = f.convert(lctx, src, settings)
	}
	var doc diffLithoDoc
	if err == nil {
		doc, err = readDiffPages(lctx, data, office)
	}
	if err != nil {
		if lctx.Err() != nil {
			return nil, lctx.Err()
		}
		return json.Marshal(diffOutput{Outcome: outcomeError, Reason: err.Error(), GoldenPages: g.text.NumPages, Scores: zeroDiffScores(), DeadEnd: settings.DeadEnd})
	}
	f.mu.RLock()
	borrowed := f.borrowed[fixtureID]
	f.mu.RUnlock()
	if ref == nil {
		if ref, err = openReference(g.pdf); err != nil {
			return nil, err
		}
	}
	rctx, cancelRef := context.WithTimeout(ctx, referenceDrawTimeout(g.text.NumPages))
	defer cancelRef()
	draw := func(page int) (image.Image, error) { return drawDiffPage(rctx, ref, page, office) }
	out := scoreDiff(g, doc, draw, settings.Format == fixture.FormatCSV, settings.ExpectedText, func(page int, got, want image.Image, d pixelDiff) {
		if reportDir == "" {
			return
		}
		p := filepath.Join(reportDir, fmt.Sprintf("%s.p%d.png", reportName(fixtureID), page))
		if err := writeDiffReport(p, got, want, d, 1); err != nil {
			fmt.Fprintf(os.Stderr, "diff: report for %s page %d: %v\n", fixtureID, page, err)
		}
	})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	out.ReferenceOf, out.MissingFonts, out.DeadEnd = borrowed, g.missingFonts, settings.DeadEnd
	out.ReplacedFonts = replacedFonts(missing)
	sum := sha256.Sum256(data)
	out.PDFSHA256 = hex.EncodeToString(sum[:])
	f.scoreForm(ctx, g, data, &out)
	return json.Marshal(out)
}

// readImportedOptions reads into s the options the corpus keeps for the
// imported document srcPath of the fixture id ([Manifest.ImportedOptions]):
// its expected text and its dead-end mark. A fixture without them keeps s
// as it is.
func (f *diffFeature) readImportedOptions(srcPath, id string, s *htmlSettings) error {
	f.mu.RLock()
	m := f.m
	f.mu.RUnlock()
	if m == nil {
		return nil
	}
	dir := m.ImportedOptions(id)
	if dir == "" {
		return nil
	}
	source, err := fixture.LoadImportedOffice(srcPath, dir)
	if err != nil {
		return fmt.Errorf("read: %w", err)
	}
	s.Office, s.ExpectedText, s.DeadEnd = source, source.ExpectedText, source.Options.DeadEnd
	return nil
}

// FixtureTimeout gives a fixture [perFileTimeout] for litho's side,
// converting the source and drawing its pages, and [referenceDrawTimeout]
// for drawing the reference's (see [diffFeature.Run]). A reference page
// past its share is a page that does not draw, which leaves the fixture
// unscored.
func (f *diffFeature) FixtureTimeout(fixtureID string) time.Duration {
	pages := 0
	if g := f.golden(fixtureID); g != nil {
		pages = g.text.NumPages
	}
	return perFileTimeout + referenceDrawTimeout(pages)
}

// referencePagesPerLimit is the number of reference pages one
// [perFileTimeout] is granted for.
const referencePagesPerLimit = 64

// referenceDrawTimeout returns the time limit for drawing a reference of
// pages pages, of which a fixture scores at most [maxDiffPages]:
// [perFileTimeout] for each started [referencePagesPerLimit] pages. The
// reference is the yardstick, not what the cell judges, so its limit
// grows with its length: a fixed one left a reference of some two hundred
// pages undrawn whenever the machine was loaded, and the fixture scored
// in one run and unscored in the next.
func referenceDrawTimeout(pages int) time.Duration {
	pages = min(max(pages, 1), maxDiffPages)
	return time.Duration((pages+referencePagesPerLimit-1)/referencePagesPerLimit) * perFileTimeout
}

// referenceForm reads the widgets of the reference at path into g, which
// [diffFeature.scoreForm] scores litho's against.
func (f *diffFeature) referenceForm(g *diffGolden, path string) {
	data, err := os.ReadFile(path) //nolint:gosec // provisioned reference under the corpus testdata root
	if err != nil || !bytes.Contains(data, []byte("/AcroForm")) {
		return
	}
	if f.qpdf == "" {
		g.formUnread = true
		return
	}
	widgets, err := readWidgets(context.Background(), f.qpdf, data)
	if err != nil {
		fmt.Fprintf(os.Stderr, "diff: reading the form of reference %s: %v; its fields are not scored\n", path, err)
		return
	}
	g.widgets = widgets
}

// scoreForm adds [scoreFields] to out for a reference with a form: the
// share of its widgets data, litho's output, holds too; 0 when qpdf is not
// there to read the reference.
func (f *diffFeature) scoreForm(ctx context.Context, g *diffGolden, data []byte, out *diffOutput) {
	switch {
	case g.formUnread:
		out.Scores[scoreFields] = 0
		out.Reason = strings.TrimPrefix(out.Reason+"; qpdf is not installed to read the reference's form fields", "; ")
	case len(g.widgets) > 0:
		got, err := readWidgets(ctx, f.qpdf, data)
		if err != nil {
			out.Reason = strings.TrimPrefix(out.Reason+"; "+err.Error(), "; ")
		}
		out.Scores[scoreFields] = fieldRecall(g.widgets, got)
	}
}

// zeroDiffScores is the score set of a fixture litho could not convert.
func zeroDiffScores() map[string]float64 {
	return map[string]float64{scorePages: 0, scoreText: 0, scoreLinks: 0, scoreLayout: 0, scoreStrict: 0, scoreOutline: 0}
}

// readDiffPages reads litho's PDF: each page's text, links, size and
// drawing ([drawDiffPage]), and the outline. A page with no
// text at all reads as empty, as PDF.js reads it.
func readDiffPages(ctx context.Context, data []byte, hideAnnotations bool) (diffLithoDoc, error) {
	r, err := pdf.Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return diffLithoDoc{}, fmt.Errorf("open the conversion: %w", err)
	}
	defer r.Close()
	sizes, err := pageSizes(ctx, r)
	if err != nil {
		return diffLithoDoc{}, err
	}
	marks, err := r.Bookmarks(ctx)
	if err != nil {
		return diffLithoDoc{}, fmt.Errorf("read the outline: %w", err)
	}
	pages := make([]diffLithoPage, 0, len(sizes))
	for i, size := range sizes {
		p := i + 1
		// The goldens hold every word of the page, headers and footers
		// included, which litho writes as pagination artifacts, the text
		// that paints nothing (rendering mode 3, white on white), and the
		// text a clipping path hides, a string a cell or a page edge
		// cuts, which PDF.js keeps: both sides are read alike.
		text, err := r.ExtractText(ctx, p, pdf.WithArtifacts(), pdf.WithInvisibleText(), pdf.WithClipPathText())
		if errors.Is(err, pdf.ErrRequiresOCR) {
			text, err = "", nil
		}
		if err != nil {
			return diffLithoDoc{}, fmt.Errorf("extract text of page %d: %w", p, err)
		}
		annots, err := r.ExtractAnnotations(ctx, p)
		if err != nil {
			return diffLithoDoc{}, fmt.Errorf("read annotations of page %d: %w", p, err)
		}
		var links []diffLink
		for _, a := range annots {
			if a.Subtype == "Link" {
				links = append(links, diffLink{Page: p, Rect: a.Rect[:], URI: a.URI, DestPage: a.DestPage})
			}
		}
		img, err := drawDiffPage(ctx, r, p, hideAnnotations)
		if err != nil {
			return diffLithoDoc{}, fmt.Errorf("render page %d: %w", p, err)
		}
		pages = append(pages, diffLithoPage{text: text, links: links, img: img, size: size})
	}
	return diffLithoDoc{pages: pages, outline: flattenOutline(marks)}, nil
}

// drawDiffPage draws page p of r for the layout and strict scores, litho's
// conversion and the reference alike: with litho's renderer at diffDPI and
// the default limits, without the annotations when hide is set, as the
// Office corpora compare their pages. Both sides come from one renderer, so
// the scores measure the conversion and not how two rasterizers differ:
// poppler places a glyph's origin on a whole pixel vertically, half a pixel
// above its outline on average, and draws Type 3 glyphs about a tenth
// darker, which a reference it drew would carry into every score. The
// reference is drawn when it is scored, so its drawing follows the renderer
// of the tree that runs the cell. The render cell is where litho's renderer
// is judged against poppler.
func drawDiffPage(ctx context.Context, r *pdf.Reader, p int, hide bool) (image.Image, error) {
	opts := []pdf.RenderOption{pdf.WithRenderDPI(diffDPI)}
	if hide {
		opts = append(opts, pdf.WithRenderContent(models.RenderAllContent&^models.RenderAnnotations))
	}
	return r.RenderPage(ctx, p, opts...)
}

// openReference opens the provisioned reference PDF at path for drawing.
// The caller closes it.
func openReference(path string) (*pdf.Reader, error) {
	data, err := os.ReadFile(path) //nolint:gosec // provisioned reference under the corpus testdata root
	if err != nil {
		return nil, fmt.Errorf("read the reference: %w", err)
	}
	r, err := pdf.Open(context.Background(), bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("open the reference: %w", err)
	}
	return r, nil
}

// referenceDay returns the moment the reference ref was built, in UTC,
// read from its creation date: an Office source that states no date
// converts at it, so that a field showing the current date or time shows
// what the reference's shows, which is the day it was built and no
// property of the source. PowerPoint and Excel for the web and
// LibreOffice print such a field at the day they print; Word for the web
// prints the result the document saved, so a Word document converts
// without a date.
func referenceDay(ctx context.Context, ref *pdf.Reader) (time.Time, bool) {
	meta, err := ref.Metadata(ctx)
	if err != nil {
		return time.Time{}, false
	}
	t, ok := parsePDFDate(meta["CreationDate"])
	if !ok {
		return time.Time{}, false
	}
	return t.UTC(), true
}

// scoreDiff scores litho's pages against the goldens. outlineByPage
// matches the outline items by page alone, for a reference whose titles
// no converter can know. expected, when not "", is the text the source's
// options name, which litho's text is scored against whole in place of the
// reference's page by page. draw draws a page of the reference, one at a
// time so a long document holds one of its pages at once. report is called
// for each page the strict rule fails, with litho's drawing, the
// reference's and their comparison.
//
// A reference page draw cannot draw leaves the fixture unscored
// (diffOutput.Undrawn): its layout and strict scores would judge the
// renderer, not the conversion.
func scoreDiff(g *diffGolden, doc diffLithoDoc, draw func(page int) (image.Image, error), outlineByPage bool, expected string, report func(page int, got, want image.Image, d pixelDiff)) diffOutput {
	pages := doc.pages
	out := diffOutput{Pages: len(pages), GoldenPages: g.text.NumPages}
	n := max(len(pages), g.text.NumPages)
	goldenText := make(map[int]string, len(g.text.Pages))
	for _, p := range g.text.Pages {
		goldenText[p.PageNumber] = p.Text
	}
	var textSum, layoutSum, strictSum float64
	sizesCompared, sizesMatched := 0, 0
	var sizeDetail string
	for p := 1; p <= min(n, maxDiffPages); p++ {
		res := diffPageResult{Page: p}
		if p <= len(pages) && p <= len(g.sizes) {
			sizesCompared++
			if got, want := pages[p-1].size, g.sizes[p-1]; got.matches(want) {
				sizesMatched++
			} else if sizeDetail == "" {
				sizeDetail = fmt.Sprintf(", page %d is %.2fx%.2f pt against %.2fx%.2f", p, got.W, got.H, want.W, want.H)
			}
		}
		if p <= len(pages) && p <= g.text.NumPages {
			lp := pages[p-1]
			if expected == "" {
				res.TextF1 = tokenF1(goldenText[p], lp.text)
			}
			if want, err := draw(p); err != nil {
				res.Detail = err.Error()
				if out.Undrawn == "" {
					out.Undrawn = fmt.Sprintf("page %d of the reference does not draw: %v", p, err)
				}
			} else {
				res.Layout = layoutScore(lp.img, want)
				d := comparePixels(lp.img, want, renderPixelRule, renderSizeSlack)
				res.Strict = d.within(renderPixelRule)
				if !res.Strict {
					res.Detail = d.String()
					report(p, lp.img, want, d)
				}
			}
		} else {
			res.Detail = "page missing on one side"
		}
		textSum += res.TextF1
		layoutSum += res.Layout
		if res.Strict {
			strictSum++
		}
		out.PageResults = append(out.PageResults, res)
	}
	pagesScore := pageCountScore(len(pages), g.text.NumPages)
	if sizesCompared > 0 {
		pagesScore *= float64(sizesMatched) / float64(sizesCompared)
	}
	text := meanOver(textSum, n)
	if expected != "" {
		texts := make([]string, len(pages))
		for i, p := range pages {
			texts[i] = p.text
		}
		text, out.ExpectedText = tokenF1(expected, strings.Join(texts, "\n")), true
	}
	out.Scores = map[string]float64{
		scorePages:   pagesScore,
		scoreText:    text,
		scoreLinks:   linkRecall(g.links.Links, pages, g.uploaded),
		scoreLayout:  meanOver(layoutSum, n),
		scoreStrict:  meanOver(strictSum, n),
		scoreOutline: outlineRecall(g.outline, doc.outline, outlineByPage),
	}
	s := out.Scores
	if diffClearsBars(s) {
		out.Outcome = outcomePass
	} else {
		out.Outcome = outcomeFail
		out.Reason = fmt.Sprintf("pages %d against %d%s, text F1 %.3f, link recall %.3f, layout %.3f, strict %.3f, outline recall %.3f",
			len(pages), g.text.NumPages, sizeDetail, s[scoreText], s[scoreLinks], s[scoreLayout], s[scoreStrict], s[scoreOutline])
	}
	return out
}

// diffClearsBars reports whether the scores s of a fixture clear every bar
// of the cell: its page count and sizes, its text, its links, its layout and
// its outline.
func diffClearsBars(s map[string]float64) bool {
	return s[scorePages] == 1 && s[scoreText] >= diffTextBar && s[scoreLinks] == 1 && s[scoreLayout] >= diffLayoutBar && s[scoreOutline] == 1
}

// outlineRecall is the share of the reference's outline items, matched by
// title and page as multisets, or by page alone when byPage is set, that
// litho's outline holds; 1 when the reference has none. An outline litho
// writes and Chromium does not is not penalised: the route writes none
// unless asked (nativeBookmarks), and the fixtures that ask score the
// items Chromium writes.
func outlineRecall(golden, got []diffOutlineItem, byPage bool) float64 {
	if len(golden) == 0 {
		return 1
	}
	key := diffOutlineItem.key
	if byPage {
		key = func(o diffOutlineItem) string { return strconv.Itoa(o.Page) }
	}
	have := make(map[string]int, len(got))
	for _, o := range got {
		have[key(o)]++
	}
	found := 0
	for _, o := range golden {
		if have[key(o)] > 0 {
			have[key(o)]--
			found++
		}
	}
	return float64(found) / float64(len(golden))
}

// meanOver divides sum by n, 0 for no page.
func meanOver(sum float64, n int) float64 {
	if n <= 0 {
		return 0
	}
	return sum / float64(n)
}

// pageCountScore is 1 for equal page counts, else the smaller over the
// larger.
func pageCountScore(got, want int) float64 {
	if got == want {
		return 1
	}
	if got <= 0 || want <= 0 {
		return 0
	}
	return float64(min(got, want)) / float64(max(got, want))
}

// textTokens splits a page's text into the tokens text F1 counts:
// NFKC-normalised, split at whitespace, and every character of a script
// written without spaces between words its own token ([unspacedRune]).
// Such text holds no word boundary an extractor could find, so how one
// groups its characters says how the PDF drew them, not what it reads:
// PDF.js reads each glyph Word or PowerPoint draws alone as a token, where
// litho's extraction reads a column of the same characters as one.
func textTokens(s string) []string {
	fields := strings.Fields(norm.NFKC.String(s))
	out := fields[:0:0]
	for _, f := range fields {
		start := 0
		for i, r := range f {
			if !unspacedRune(r) {
				continue
			}
			if start < i {
				out = append(out, f[start:i])
			}
			start = i + utf8.RuneLen(r)
			out = append(out, f[i:start])
		}
		if start < len(f) {
			out = append(out, f[start:])
		}
	}
	return out
}

// unspacedRune reports whether text F1 counts r, after NFKC, as a token
// of its own: a character of the East Asian scripts written without
// spaces between words, and the punctuation set with them.
//
//   - Han, Hiragana, Katakana, Bopomofo and Hangul (the Unicode Script
//     property): ideographs of every block and extension, the kana and
//     their iteration marks, 々, 〆 and 〇, the Hangul syllables and
//     Jamo. Korean spaces its words, but an extractor that reads a word
//     drawn in pieces as several still parts it at no space.
//   - The CJK Symbols and Punctuation block (U+3001 to U+303F: 、。「」
//     and the rest), and ・ and ー (U+30FB, U+30FC), whose script is
//     Common: they sit between the characters above with no space.
//
// NFKC has already turned the full-width forms of ASCII and the
// half-width kana into ASCII and full-width kana, the vertical
// presentation forms into the horizontal ones and the ideographic space
// into a space, so they need no set of their own.
func unspacedRune(r rune) bool {
	if r >= 0x3001 && r <= 0x303F || r == 0x30FB || r == 0x30FC {
		return true
	}
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Bopomofo, unicode.Hangul)
}

// tokenF1 is the F1 score of the token multisets of two texts: the harmonic
// mean of the share of litho's tokens Chromium's text holds and the share of
// Chromium's litho's holds. Two empty texts score 1, one empty 0.
func tokenF1(golden, got string) float64 {
	want, have := textTokens(golden), textTokens(got)
	if len(want) == 0 && len(have) == 0 {
		return 1
	}
	if len(want) == 0 || len(have) == 0 {
		return 0
	}
	counts := make(map[string]int, len(want))
	for _, t := range want {
		counts[t]++
	}
	common := 0
	for _, t := range have {
		if counts[t] > 0 {
			counts[t]--
			common++
		}
	}
	if common == 0 {
		return 0
	}
	precision := float64(common) / float64(len(have))
	recall := float64(common) / float64(len(want))
	return 2 * precision * recall / (precision + recall)
}

// linkRecall is the share of the golden's links, matched by page and target
// as multisets, that litho's pages carry; 1 when the golden has none. A
// golden link that leads nowhere (see [diffLink.dead]) is not one to carry,
// and the pieces a reference writes one link in count once (see
// [continuesLink]).
// uploaded reads each golden link as the link its source states
// ([statedLink]), for a reference LibreOffice wrote through Gotenberg's
// route.
func linkRecall(golden []diffLink, pages []diffLithoPage, uploaded bool) float64 {
	have := make(map[string]int)
	for _, p := range pages {
		for _, l := range p.links {
			have[l.key()]++
		}
	}
	want, found := 0, 0
	var counted []diffLink
	for _, l := range golden {
		if l.dead() {
			continue
		}
		if uploaded {
			l = statedLink(l)
		}
		if slices.ContainsFunc(counted, l.continuesLink) {
			continue
		}
		counted = append(counted, l)
		want++
		if have[l.key()] > 0 {
			have[l.key()]--
			found++
		}
	}
	if want == 0 {
		return 1
	}
	return float64(found) / float64(want)
}

// continuesLink reports whether l is a further piece of the link o: the
// same page and target, on o's line, and no further from o than the line
// is tall. A reference writes one link of the source in pieces where its
// text changes face, a rectangle a piece, and a converter that writes one
// rectangle over the whole text carries the link all the same.
//
// # Corpus evidence
//
//   - litho/pptx hyperlinks: the run "Jump to slide 3" is one link to slide
//     3; PowerPoint for the web writes it as two annotations, "Jump to
//     slide" and "3", 5.8 pt apart on one line.
func (l diffLink) continuesLink(o diffLink) bool {
	if l.key() != o.key() || len(l.Rect) != 4 || len(o.Rect) != 4 {
		return false
	}
	height := min(l.Rect[3]-l.Rect[1], o.Rect[3]-o.Rect[1])
	shared := min(l.Rect[3], o.Rect[3]) - max(l.Rect[1], o.Rect[1])
	gap := max(l.Rect[0], o.Rect[0]) - min(l.Rect[2], o.Rect[2])
	return height > 0 && shared > height/2 && gap <= height
}

// uploadLinkPattern matches the URI LibreOffice writes for a link that
// leads into the folders Gotenberg's LibreOffice route saves an upload in:
// the route saves it as /tmp/<working folder>/<upload folder>/<file>, the
// folders named by a UUID and the file by a UUID and the document's
// extension. The first group is the working folder's UUID, the second the
// path below it.
var uploadLinkPattern = regexp.MustCompile(`^file:///tmp/(` + uuidPattern + `)/(.+)$`)

// uploadFolderPattern and uploadFilePattern match the name of the upload's
// folder and of the upload itself.
var (
	uploadFolderPattern = regexp.MustCompile(`^` + uuidPattern + `$`)
	uploadFilePattern   = regexp.MustCompile(`^` + uuidPattern + `\.[A-Za-z0-9]+$`)
)

// uuidPattern is a UUID as Gotenberg names its folders and uploads.
const uuidPattern = `[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`

// statedLink returns the link of a LibreOffice reference as its source
// states it. An OpenDocument link to another file is relative to the
// package, the document itself taken as a folder (ODF 1.3, part 3, 19.910
// xlink:href): "../x" names x beside the document.
// LibreOffice resolves such a link against the URL of the file it
// converts, and through Gotenberg's route that file is the upload, so the
// reference's link names the route's folders where litho writes the
// relative path the source states. A target in the upload's folder reads
// as "../" and its path below it, one beside that folder as "../../" and
// its path, and the upload itself as a link inside the document, to its
// first page: the reference links the document itself where its source
// names a place in it LibreOffice cannot resolve. Any other link is
// returned as it is.
//
// The rule does not reach a source link that climbs past the working
// folder ("../../../x" names /tmp/x), one that names a file inside the
// package (no "../"), whose URI LibreOffice was not measured on, nor a
// link to the upload that carries a fragment, which names a place the
// reference does not say: each keeps its URI and finds no match.
//
// # Corpus evidence
//
//   - libreoffice/ods sc/external_hyperlink.ods, sc/fdo79305.ods: the
//     source's "../../Desktop/%23folder/test.ods#Sheet2.B10" and
//     "../../xlsx/databar.xlsx" read file:///tmp/<working>/Desktop/... and
//     file:///tmp/<working>/xlsx/databar.xlsx.
//   - libreoffice/ods sc/rich-text-cells.ods, libreoffice/odp
//     sd/tdf148966-withoutflag.odp: "../universal-content.ods" and
//     "../documentfoundation.org" read file:///tmp/<working>/<upload
//     folder>/universal-content.ods and .../documentfoundation.org.
//   - libreoffice/odp sd/tdf148966-withflag.odp: "../../pptx/documentfoundation.org"
//     reads file:///tmp/<working>/pptx/documentfoundation.org.
//   - libreoffice/ods sc/sheet_name_with_dots.ods: two links to
//     "#'1.1.1.1'.C1" and "#'1.1.1.1'!C2", a sheet whose name holds dots,
//     read file:///tmp/<working>/<upload folder>/<upload>.ods; litho/ods
//     sheet-selection: "#Data.A1", a cell of a hidden sheet, reads the
//     same.
func statedLink(l diffLink) diffLink {
	m := uploadLinkPattern.FindStringSubmatch(l.URI)
	if m == nil {
		return l
	}
	rest := m[2]
	folder, below, ok := strings.Cut(rest, "/")
	switch {
	case ok && uploadFolderPattern.MatchString(folder) && uploadFilePattern.MatchString(below):
		l.URI, l.DestPage = "", 1
	case ok && uploadFolderPattern.MatchString(folder):
		l.URI = "../" + below
	default:
		l.URI = "../../" + rest
	}
	return l
}

// layoutScore compares where two pages put their ink, tolerating a small
// displacement (see layoutBlur and its siblings). Each page's ink, the
// distance of each channel from white, is halved and blurred over the two
// pages' overlap; every band of each page is matched against the other page
// at the shift that fits it best; and the score is one minus the summed
// absolute difference, both ways, over the summed ink of both pages. A blank
// page scores 0 against any page that draws, two pages that put nothing
// where the other inks score 0, an identical page 1, and two blank pages 1.
// Two pages of different sizes compare their common top-left region; the
// pages score reads a page size defect.
//
// Cost: O(w*h*(2*layoutShiftY+1)*(2*layoutShiftX+1)) per page at worst, a
// few tens of milliseconds for an A4 page at 72 dpi.
func layoutScore(got, want image.Image) float64 {
	gb, wb := got.Bounds(), want.Bounds()
	w, h := min(gb.Dx(), wb.Dx()), min(gb.Dy(), wb.Dy())
	if w <= 0 || h <= 0 {
		return 0
	}
	g, hw, hh := layoutInk(flattenOnWhite(got, w, h), w, h)
	wt, _, _ := layoutInk(flattenOnWhite(want, w, h), w, h)
	var ink float64
	for i := range g {
		ink += g[i] + wt[i]
	}
	if ink == 0 {
		return 1
	}
	d := bandShiftDiff(g, wt, hw, hh) + bandShiftDiff(wt, g, hw, hh)
	return max(0, 1-d/ink)
}

// layoutInk turns an RGB image into three planes of ink, 255 minus each
// channel, halved by averaging 2 by 2 pixels and box-blurred by layoutBlur.
// The planes are laid out one after the other, each hw by hh.
func layoutInk(px []uint8, w, h int) ([]float64, int, int) {
	hw, hh := (w+1)/2, (h+1)/2
	n := hw * hh
	out := make([]float64, 3*n)
	counts := make([]float64, n)
	for y := range h {
		for x := range w {
			k := (y/2)*hw + x/2
			i := 3 * (y*w + x)
			for c := range 3 {
				out[c*n+k] += 255 - float64(px[i+c])
			}
			counts[k]++
		}
	}
	for c := range 3 {
		plane := out[c*n : (c+1)*n]
		for k := range plane {
			plane[k] /= counts[k]
		}
		boxBlur(plane, hw, hh, layoutBlur)
	}
	return out, hw, hh
}

// boxBlur blurs a w by h plane in place with a box of radius r, separably,
// averaging over the part of the box inside the plane.
func boxBlur(p []float64, w, h, r int) {
	tmp := make([]float64, len(p))
	for y := range h {
		for x := range w {
			var s float64
			lo, hi := max(0, x-r), min(w-1, x+r)
			for k := lo; k <= hi; k++ {
				s += p[y*w+k]
			}
			tmp[y*w+x] = s / float64(hi-lo+1)
		}
	}
	for y := range h {
		lo, hi := max(0, y-r), min(h-1, y+r)
		for x := range w {
			var s float64
			for k := lo; k <= hi; k++ {
				s += tmp[k*w+x]
			}
			p[y*w+x] = s / float64(hi-lo+1)
		}
	}
}

// bandShiftDiff sums, over the layoutBand-row bands of a's three planes, the
// absolute difference with b at the shift within layoutShiftY rows and
// layoutShiftX columns that makes it smallest. Outside its plane, b reads as
// no ink.
func bandShiftDiff(a, b []float64, w, h int) float64 {
	n := w * h
	var total float64
	for y0 := 0; y0 < h; y0 += layoutBand {
		y1 := min(h, y0+layoutBand)
		best := math.Inf(1)
		for dy := -layoutShiftY; dy <= layoutShiftY; dy++ {
			for dx := -layoutShiftX; dx <= layoutShiftX; dx++ {
				var d float64
				for y := y0; y < y1 && d < best; y++ {
					by := y + dy
					for x := range w {
						bx := x + dx
						inside := by >= 0 && by < h && bx >= 0 && bx < w
						for c := range 3 {
							v := 0.0
							if inside {
								v = b[c*n+by*w+bx]
							}
							d += math.Abs(a[c*n+y*w+x] - v)
						}
					}
				}
				best = min(best, d)
			}
		}
		total += best
	}
	return total
}

// Compare turns Run's scores into a verdict: matched when every bar is
// cleared, scored by the mean of pages, text, links and layout.
func (f *diffFeature) Compare(fixtureID string, output []byte) Verdict {
	var got diffOutput
	if err := json.Unmarshal(output, &got); err != nil {
		return Verdict{
			FixtureID: fixtureID, Outcome: outcomeError, Reason: fmt.Sprintf("decode output: %v", err),
			Scores: zeroDiffScores(), Metrics: map[string]int{metricConvertError: 1, metricPagesEqual: 0, metricReferenceFontsMissing: 0, metricReferenceUndrawn: 0, metricDeadEnd: 0, metricDeadEndPasses: 0, metricMissingFonts: 0},
		}
	}
	if got.Scores == nil {
		got.Scores = zeroDiffScores()
	}
	replaced := 0
	if len(got.ReplacedFonts) > 0 {
		replaced = 1
	}
	if got.ReferenceOf != "" && got.Reason != "" {
		got.Reason = fmt.Sprintf("against the reference of %s: %s", got.ReferenceOf, got.Reason)
	}
	if len(got.MissingFonts) > 0 {
		// Unscored, outside matched and mismatched, the scores kept for a
		// reader: no converter can match the metrics of a face it has no
		// stand-in for.
		reason := "unscored: the reference draws " + strings.Join(got.MissingFonts, ", ") + ", which no fixture font draws as it does"
		if got.Reason != "" {
			reason += "; " + got.Reason
		}
		return Verdict{
			FixtureID: fixtureID, Skipped: true, Outcome: got.Outcome, Reason: reason, Scores: got.Scores,
			Metrics:   map[string]int{metricReferenceFontsMissing: 1, metricReferenceUndrawn: 0, metricDeadEnd: 0, metricMissingFonts: replaced},
			PDFSHA256: got.PDFSHA256,
		}
	}
	if got.Undrawn != "" {
		// Unscored as well: the layout and strict scores of a page the
		// renderer cannot draw on the reference's side say nothing of the
		// conversion.
		return Verdict{
			FixtureID: fixtureID, Skipped: true, Outcome: got.Outcome, Reason: "unscored: " + got.Undrawn, Scores: got.Scores,
			Metrics:   map[string]int{metricReferenceFontsMissing: 0, metricReferenceUndrawn: 1, metricDeadEnd: 0, metricMissingFonts: replaced},
			PDFSHA256: got.PDFSHA256,
		}
	}
	if d := got.DeadEnd; d != nil && got.Outcome != outcomePass {
		// Unscored as well, its scores kept: the fixture's options record
		// why no faithful conversion could clear the bars, or why the
		// difference they score is no fault of litho's.
		return Verdict{
			FixtureID: fixtureID, Skipped: true, Outcome: got.Outcome, Reason: fmt.Sprintf("unscored (dead end, %s): %s", d.Kind, d.Note), Scores: got.Scores,
			Metrics:   map[string]int{metricReferenceFontsMissing: 0, metricReferenceUndrawn: 0, metricDeadEnd: 1, metricMissingFonts: replaced},
			PDFSHA256: got.PDFSHA256,
		}
	}
	v := Verdict{
		FixtureID: fixtureID,
		Outcome:   got.Outcome,
		Reason:    got.Reason,
		Scores:    got.Scores,
		Metrics:   map[string]int{metricConvertError: 0, metricPagesEqual: 0, metricReferenceFontsMissing: 0, metricReferenceUndrawn: 0, metricDeadEnd: 0, metricDeadEndPasses: 0, metricMissingFonts: replaced},
		PDFSHA256: got.PDFSHA256,
	}
	s := got.Scores
	v.Score = (s[scorePages] + s[scoreText] + s[scoreLinks] + s[scoreLayout]) / 4
	switch {
	case got.Outcome == outcomePass && got.DeadEnd != nil:
		// A mark that no longer holds fails the fixture, so it cannot
		// stay on a document litho now converts right.
		v.Outcome, v.Metrics[metricDeadEndPasses] = outcomeFail, 1
		v.Reason = fmt.Sprintf("passes: drop its %s (%s): %s", fixture.DeadEndName, got.DeadEnd.Kind, got.DeadEnd.Note)
	case got.Outcome == outcomePass:
		v.Match = true
	case got.Outcome == outcomeFail:
	default:
		v.Outcome = outcomeError
		v.Metrics[metricConvertError] = 1
	}
	if got.Outcome != outcomeError && s[scorePages] == 1 {
		v.Metrics[metricPagesEqual] = 1
	}
	if data, err := json.Marshal(got.PageResults); err == nil && !v.Match {
		v.Mismatches = []json.RawMessage{data}
	}
	return v
}
