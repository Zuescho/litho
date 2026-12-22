package slides

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

func TestConvert_Pages(t *testing.T) {
	slide := func(name string, hidden bool) *Slide {
		return &Slide{Name: name, Hidden: hidden, Shapes: []*Shape{box(10, 10, 300, 100, para(name, arial(20)))}, Notes: []Paragraph{para("note "+name, arial(12))}}
	}
	doc := &Document{Width: 960, Height: 540, Slides: []*Slide{slide("A", false), slide("B", true), slide("A", false)}}
	for _, tc := range []struct {
		name    string
		opts    office.Options
		pages   int
		sizes   [][2]float64
		outline []string
	}{
		{"shown", office.Options{}, 2, [][2]float64{{960, 540}, {960, 540}}, []string{"A", "A (2)"}},
		{"hidden", office.Options{HiddenSlides: true}, 3, nil, []string{"A", "B", "A (2)"}},
		{"notes", office.Options{Notes: models.NotesAfterSlides}, 4, [][2]float64{{960, 540}, {960, 540}, {595.276, 841.89}, {595.276, 841.89}}, []string{"A", "A (2)", "A", "A (2)"}},
		{"notes on the default paper", office.Options{Notes: models.NotesAfterSlides, DefaultPageWidth: 612, DefaultPageHeight: 792}, 4, [][2]float64{{960, 540}, {960, 540}, {612, 792}, {612, 792}}, nil},
		{"notes only", office.Options{Notes: models.NotesOnly}, 2, [][2]float64{{595.276, 841.89}, {595.276, 841.89}}, []string{"A", "A (2)"}},
		{"notes only, hidden slides", office.Options{Notes: models.NotesOnly, HiddenSlides: true}, 3, [][2]float64{{595.276, 841.89}, {595.276, 841.89}, {595.276, 841.89}}, []string{"A", "B", "A (2)"}},
		{"paper", office.Options{PageWidth: 595, PageHeight: 842, Landscape: true}, 2, [][2]float64{{842, 595}, {842, 595}}, nil},
		{"no outline", office.Options{OmitOutline: true}, 2, nil, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := convert(t, doc, tc.opts)
			if len(out.Pages) != tc.pages {
				t.Fatalf("%d pages, want %d", len(out.Pages), tc.pages)
			}
			for i, s := range tc.sizes {
				if p := out.Pages[i]; !near(p.Width, s[0], 0.01) || !near(p.Height, s[1], 0.01) {
					t.Errorf("page %d is %v by %v, want %v", i+1, p.Width, p.Height, s)
				}
			}
			if tc.outline != nil {
				var got []string
				for _, o := range out.Outline {
					got = append(got, o.Title)
				}
				if len(got) != len(tc.outline) {
					t.Fatalf("outline %q, want %q", got, tc.outline)
				}
				per := len(got)
				if tc.opts.Notes == models.NotesAfterSlides {
					per /= 2
				}
				for i := range got {
					if got[i] != tc.outline[i] || out.Outline[i].Dest.Page != i%per+1 {
						t.Errorf("outline %d: %q to %d, want %q", i, got[i], out.Outline[i].Dest.Page, tc.outline[i])
					}
					// The entry names its slide's Sect as its structure
					// destination (ISO 14289-2, 8.8).
					if e := out.Outline[i].Dest.Elem; e == nil || e != out.Structure.Kids[i%per] {
						t.Errorf("outline %d names %+v", i, e)
					}
				}
			}
		})
	}
}

// TestConvert_OutlineSections checks that a slide's Bookmark titles its
// entry as is, and that a section is an entry over its slides', leading to
// its first printed slide, a section none of whose slides prints having
// none.
func TestConvert_OutlineSections(t *testing.T) {
	slide := func(bookmark, section string, start, hidden bool) *Slide {
		return &Slide{Name: "same", Bookmark: bookmark, Section: section, SectionStart: start, Hidden: hidden}
	}
	doc := &Document{Width: 960, Height: 540, Slides: []*Slide{
		slide("Slide 1: Intro", "Intro", true, false),
		slide("Slide 2: Hidden", "Body", true, true),
		slide("Slide 3: Body", "Body", false, false),
		slide("Slide 4: Body", "Body", false, false),
		slide("Slide 5: Gone", "Gone", true, true),
		slide("Slide 6: Again", "Intro", true, false),
		slide("", "", false, false),
	}}
	out := convert(t, doc, office.Options{})
	type entry struct {
		title string
		page  int
	}
	var got []entry
	var walk func([]typeset.Outline, string)
	walk = func(list []typeset.Outline, indent string) {
		for _, o := range list {
			got = append(got, entry{indent + o.Title, o.Dest.Page})
			walk(o.Kids, indent+"  ")
		}
	}
	walk(out.Outline, "")
	want := []entry{
		{"Intro", 1},
		{"  Slide 1: Intro", 1},
		{"Body", 2},
		{"  Slide 3: Body", 2},
		{"  Slide 4: Body", 3},
		{"Intro", 4},
		{"  Slide 6: Again", 4},
		{"same (7)", 5},
	}
	if !slices.Equal(got, want) {
		t.Errorf("outline %v, want %v", got, want)
	}
}

// TestConvert_PaperFit checks that a slide is scaled down to fit a page
// and centred, never scaled up.
func TestConvert_PaperFit(t *testing.T) {
	doc := deck(&Slide{Shapes: []*Shape{box(0, 0, 300, 100, para("Fit", arial(20)))}})
	for _, tc := range []struct {
		name       string
		w, h       float64
		x, y, size float64
	}{
		{"down", 360, 540, 0, 135 + 19.44/2, 10},
		{"never up", 1440, 1080, 360, 270 + 19.44, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pg := convert(t, doc, office.Options{PageWidth: tc.w, PageHeight: tc.h}).Pages[0]
			r := find(t, pg, "Fit")
			if !near(r.x, tc.x, 0.3) || !near(r.y, tc.y, 0.3) || !near(r.size, tc.size, 0.01) {
				t.Errorf("Fit at %.2f, %.2f, size %.2f, want %v, %v, %v", r.x, r.y, r.size, tc.x, tc.y, tc.size)
			}
		})
	}
}

// TestConvert_NotesPage checks the default notes page against Impress's
// (deck.pptx's first notes page: the 16:9 slide 527.98 wide at 42.01,
// 60.19 on Letter, the default paper of the measurement).
func TestConvert_NotesPage(t *testing.T) {
	doc := &Document{Width: 960, Height: 540, Slides: []*Slide{{Name: "S", Shapes: []*Shape{box(0, 0, 400, 100, para("Slide", arial(40)))}, Notes: []Paragraph{para("Note", arial(20))}}}}
	pg := convert(t, doc, office.Options{Notes: models.NotesAfterSlides, DefaultPageWidth: 612, DefaultPageHeight: 792}).Pages[1]
	s := find(t, pg, "Slide")
	k := 527.98 / 960
	if !near(s.x, 42.01, 0.1) || !near(s.y, 60.19+38.88*k, 0.2) || !near(s.size, 40*k, 0.05) {
		t.Errorf("slide text at %.2f, %.2f size %.2f", s.x, s.y, s.size)
	}
	n := find(t, pg, "Note")
	if !near(n.x, 61.2+notesInsetX, 0.1) || !near(n.y, 376.2+notesInsetY+19.44, 0.2) {
		t.Errorf("note at %.2f, %.2f", n.x, n.y)
	}
}

// TestConvert_NotesPageStructure locks what a reader hears of a notes page
// printed after the slides: the slide's picture as one Figure, "Slide n"
// and its title, not the slide a second time; the notes' paragraphs; the
// notes master's slide number an artifact. Printed alone, the notes page
// keeps the slide's own structure, the slide printed nowhere else.
func TestConvert_NotesPageStructure(t *testing.T) {
	num := box(305.88, 683.88, 234, 36, Paragraph{Runs: []Run{{Field: FieldSlideNumber, Text: "‹#›", Style: arial(12)}}, Style: arial(12)})
	slide := func(name string) *Slide {
		return &Slide{Name: name, Shapes: []*Shape{box(0, 0, 400, 100, para("Body", arial(20)))}, Notes: []Paragraph{para("Note", arial(20))}}
	}
	doc := &Document{
		Width: 960, Height: 540, NotesWidth: 540, NotesHeight: 720,
		NotesSlideBox: typeset.Rect{X: 90, Y: 54, Width: 360, Height: 270},
		NotesTextBox:  typeset.Rect{X: 54, Y: 342, Width: 432, Height: 324},
		NotesShapes:   []*Shape{num},
		Slides:        []*Slide{slide("Plan"), slide("Slide 2")},
	}
	tree := func(e *typeset.StructElem) string {
		var walk func(e *typeset.StructElem) string
		walk = func(e *typeset.StructElem) string {
			s := e.Role
			if e.Alt != "" {
				s += "(" + e.Alt + ")"
			}
			if len(e.Kids) > 0 {
				parts := make([]string, len(e.Kids))
				for i, k := range e.Kids {
					parts[i] = walk(k)
				}
				s += "[" + strings.Join(parts, " ") + "]"
			}
			return s
		}
		return walk(e)
	}
	out := convert(t, doc, office.Options{Notes: models.NotesAfterSlides})
	want := "[Sect[P] Sect[P] Sect[Figure(Slide 1: Plan) P] Sect[Figure(Slide 2) P]]"
	if got := tree(out.Structure); !strings.HasSuffix(got, want) {
		t.Errorf("after the slides: %s, want %s", got, want)
	}
	for _, pg := range out.Pages[2:] {
		for _, r := range runs(pg) {
			if strings.TrimSpace(r.text) != "" && r.text[0] >= '0' && r.text[0] <= '9' && r.parent != nil {
				t.Errorf("slide number %q hangs from %s, want an artifact", r.text, r.parent.Role)
			}
		}
	}
	out = convert(t, doc, office.Options{Notes: models.NotesOnly})
	if want := "[Sect[P P] Sect[P P]]"; !strings.HasSuffix(tree(out.Structure), want) {
		t.Errorf("notes alone: %s, want %s", tree(out.Structure), want)
	}
}

func TestConvert_Errors(t *testing.T) {
	fonts := pinnedFonts(t)
	ctx := context.Background()
	many := deck(&Slide{}, &Slide{}, &Slide{})
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	for _, tc := range []struct {
		name  string
		ctx   context.Context
		doc   *Document
		fonts *text.Fonts
		opts  office.Options
		want  error
	}{
		{"nil doc", ctx, nil, fonts, office.Options{}, typeset.ErrInvalidOptions},
		{"nil fonts", ctx, many, nil, office.Options{}, typeset.ErrInvalidOptions},
		{"bad options", ctx, many, fonts, office.Options{PageWidth: 10}, typeset.ErrInvalidOptions},
		{"empty index", ctx, many, &text.Fonts{}, office.Options{}, text.ErrNoFonts},
		{"too many pages", ctx, many, fonts, office.Options{MaxPages: 2}, limits.ErrTooManyPages},
		{"cancelled", cancelled, many, fonts, office.Options{}, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Convert(tc.ctx, tc.doc, tc.fonts, tc.opts); !errors.Is(err, tc.want) {
				t.Errorf("err %v, want %v", err, tc.want)
			}
		})
	}
}

// TestConvert_CancelledOnLastSlide checks that a context that ends while
// the last slide is drawn fails the conversion rather than return the
// slide cut short.
func TestConvert_CancelledOnLastSlide(t *testing.T) {
	fonts := pinnedFonts(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stop := &Shape{Kind: KindPicture, Box: typeset.Rect{Width: 10, Height: 10}, Picture: &layout.Picture{Width: 10, Height: 10, Vector: func(context.Context, typeset.Rect) []typeset.Fragment {
		cancel()
		return nil
	}}}
	after := box(0, 0, 100, 100, para("after", arial(12)))
	if _, err := Convert(ctx, deck(&Slide{Shapes: []*Shape{stop, after}}), fonts, office.Options{}); !errors.Is(err, context.Canceled) {
		t.Errorf("err %v, want %v", err, context.Canceled)
	}
}

// TestConvert_Fields checks the fields a slide resolves: its number in the
// show, hidden slides counted, the count, the print date, the names.
func TestConvert_Fields(t *testing.T) {
	field := func(f Field, saved string) Paragraph {
		return Paragraph{Runs: []Run{{Text: saved, Field: f, Style: arial(20)}}, Style: arial(20)}
	}
	formatted := field(FieldDate, "saved")
	formatted.Runs[0].Format = "MMMM D, YYYY"
	body := []Paragraph{field(FieldSlideNumber, "9"), field(FieldSlideCount, "9"), field(FieldDate, "saved"), field(FieldTime, "saved"), formatted, field(FieldSlideName, ""), field(FieldAuthor, "")}
	doc := &Document{Width: 720, Height: 540, Meta: typeset.Metadata{Author: "Ada"}, Slides: []*Slide{{Hidden: true}, {Name: "Second", Shapes: []*Shape{box(0, 0, 400, 500, body...)}}}}
	pg := convert(t, doc, office.Options{PrintDate: time.Date(2026, 11, 8, 9, 30, 0, 0, time.UTC)}).Pages[0]
	var got []string
	for _, r := range runs(pg) {
		got = append(got, r.text)
	}
	want := []string{"2", "2", "11/8/26", "09:30:00 AM", "November 8, 2026", "Second", "Ada"}
	if len(got) != len(want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("field %d: %q, want %q", i, got[i], want[i])
		}
	}
	// A first number numbers the slides on from it, hidden ones counted.
	doc.FirstNumber = 10
	first := runs(convert(t, doc, office.Options{}).Pages[0])
	if len(first) == 0 || first[0].text != "11" {
		t.Errorf("first number 10: second slide numbered %+v, want 11", first)
	}
}

// TestConvert_Structure checks the structure tree: a Sect per slide, the
// paragraphs as P, a picture as a Figure, a table as a Table.
func TestConvert_Structure(t *testing.T) {
	pic := &Shape{Kind: KindPicture, Name: "logo", Box: typeset.Rect{X: 0, Y: 200, Width: 10, Height: 10}, Picture: tinyPicture(t)}
	tbl := &Shape{Kind: KindTable, Box: typeset.Rect{X: 0, Y: 300, Width: 200, Height: 40}, Table: &Table{
		ColumnWidths: []float64{100, 100},
		Rows:         []TableRow{{Height: 20, Cells: []TableCell{{Text: &TextBody{Paragraphs: []Paragraph{para("c1", arial(10))}, Wrap: true}}, {}}}},
	}}
	doc := deck(&Slide{Shapes: []*Shape{box(0, 0, 300, 100, para("one", arial(20)), para("two", arial(20))), pic, tbl}})
	out := convert(t, doc, office.Options{})
	if len(out.Structure.Kids) != 1 || out.Structure.Kids[0].Role != "Sect" {
		t.Fatalf("structure %+v", out.Structure)
	}
	var roles []string
	for _, k := range out.Structure.Kids[0].Kids {
		roles = append(roles, k.Role)
	}
	want := []string{"P", "P", "Figure", "Table"}
	if len(roles) != len(want) {
		t.Fatalf("roles %q, want %q", roles, want)
	}
	for i := range want {
		if roles[i] != want[i] {
			t.Errorf("role %d %q, want %q", i, roles[i], want[i])
		}
	}
}

// TestConvert_TableHeaders locks the header cells of a table whose style
// sets its first row and first column apart: the first row's cells TH
// heading their columns, the first column's below it TH heading their
// rows; a table without the flags keeps TD alone.
func TestConvert_TableHeaders(t *testing.T) {
	cell := func(s string) TableCell {
		return TableCell{Text: &TextBody{Paragraphs: []Paragraph{para(s, arial(10))}, Wrap: true}}
	}
	for _, tc := range []struct {
		name     string
		row, col bool
		want     string
	}{
		{"plain", false, false, "TD TD|TD TD"},
		{"first row", true, false, "TH2 TH2|TD TD"},
		{"first row and column", true, true, "TH2 TH2|TH1 TD"},
	} {
		tbl := &Shape{Kind: KindTable, Box: typeset.Rect{Width: 200, Height: 40}, Table: &Table{
			ColumnWidths: []float64{100, 100}, HeaderRow: tc.row, HeaderColumn: tc.col,
			Rows: []TableRow{{Height: 20, Cells: []TableCell{cell("a"), cell("b")}}, {Height: 20, Cells: []TableCell{cell("c"), cell("d")}}},
		}}
		out := convert(t, deck(&Slide{Shapes: []*Shape{tbl}}), office.Options{})
		var rows []string
		for _, tr := range out.Structure.Kids[0].Kids[0].Kids {
			var cells []string
			for _, c := range tr.Kids {
				s := c.Role
				if c.Scope != typeset.ScopeNone {
					s += strconv.Itoa(int(c.Scope))
				}
				cells = append(cells, s)
			}
			rows = append(rows, strings.Join(cells, " "))
		}
		if got := strings.Join(rows, "|"); got != tc.want {
			t.Errorf("%s: cells %s, want %s", tc.name, got, tc.want)
		}
	}
}

// TestConvert_SlideTitleHeading locks a slide's title as its heading: the
// title placeholder's paragraphs H1, every other text P.
func TestConvert_SlideTitleHeading(t *testing.T) {
	title := box(0, 0, 400, 100, para("Plan", arial(40)))
	title.Text.Heading = true
	out := convert(t, deck(&Slide{Shapes: []*Shape{title, box(0, 200, 400, 100, para("Body", arial(20)))}}), office.Options{})
	var roles []string
	for _, k := range out.Structure.Kids[0].Kids {
		roles = append(roles, k.Role)
	}
	if want := []string{"H1", "P"}; !slices.Equal(roles, want) {
		t.Errorf("roles %q, want %q", roles, want)
	}
}

// TestConvert_NotesMaster checks notes pages laid out by a notes master,
// against deck-notes as Impress prints it: a slide with notes in the
// master's slide box, its notes in the master's text box, its number in
// the master's number shape; a later slide without notes in the default
// layout over the notes size. A PresentationML notes page is the notes
// size; on the notes paper of an OpenDocument deck, Letter, the notes page
// sits at the top of the paper, and the first slide without notes takes
// the whole paper.
func TestConvert_NotesMaster(t *testing.T) {
	num := box(305.88, 683.88, 234, 36, Paragraph{Runs: []Run{{Field: FieldSlideNumber, Text: "‹#›", Style: arial(12)}}, Style: arial(12), Align: css.AlignRight})
	num.Text.Insets = [4]float64{3.6, 7.2, 3.6, 7.2}
	title := func(s string) *Slide {
		return &Slide{Name: s, Shapes: []*Shape{box(0, 0, 960, 100, para(s, arial(40)))}}
	}
	withNotes := title("Second")
	withNotes.Notes = []Paragraph{para("NOTE", arial(20))}
	doc := &Document{
		Width: 960, Height: 540, NotesWidth: 540, NotesHeight: 720,
		NotesSlideBox: typeset.Rect{X: 90, Y: 54, Width: 360, Height: 270},
		NotesTextBox:  typeset.Rect{X: 54, Y: 342, Width: 432, Height: 324},
		NotesShapes:   []*Shape{num},
		Slides:        []*Slide{title("First"), withNotes, title("Third")},
	}
	for _, paper := range []struct{ w, h float64 }{{0, 0}, {612, 792}} {
		testNotesMaster(t, doc, paper.w, paper.h)
	}
}

// TestConvert_NotesMasterAlways checks the notes page of a slide without
// notes in a deck that lays every notes page out on its notes master, as
// Impress prints an OpenDocument one: the slide in the master's slide box,
// the master's empty notes box drawn, alone or after the slides.
//
// # Corpus evidence
//
//   - litho/odp: notes-only's second slide, without notes, prints its
//     picture in the master's thumbnail box and the master's notes frame
//     filled in the standard style, as do the same deck's notes pages
//     after the slides (probe, odp).
func TestConvert_NotesMasterAlways(t *testing.T) {
	frame := box(54, 342, 432, 324)
	frame.Fill = Fill{Kind: FillSolid, Color: css.Color{G: 0.5, A: 1}}
	plain := &Slide{Name: "Plain", Shapes: []*Shape{box(0, 0, 960, 100, para("Plain", arial(40)))}}
	doc := &Document{
		Width: 960, Height: 540, NotesWidth: 540, NotesHeight: 720,
		NotesSlideBox:     typeset.Rect{X: 90, Y: 54, Width: 360, Height: 270},
		NotesTextBox:      typeset.Rect{X: 54, Y: 342, Width: 432, Height: 324},
		NotesFrame:        []*Shape{frame},
		NotesMasterAlways: true,
		Slides:            []*Slide{plain},
	}
	for _, view := range []models.Notes{models.NotesOnly, models.NotesAfterSlides} {
		pages := convert(t, doc, office.Options{Notes: view}).Pages
		pg := pages[len(pages)-1]
		if r := find(t, pg, "Plain"); !near(r.x, 90, 0.1) || !near(r.size, 40*0.375, 0.05) {
			t.Errorf("view %d: slide at %.2f size %.2f, want the master's box", view, r.x, r.size)
		}
		if !hasFill(pg.Content, typeset.Color{G: 0.5, A: 1}) {
			t.Errorf("view %d: the master's notes box is not drawn", view)
		}
	}
	doc.NotesMasterAlways = false
	pg := convert(t, doc, office.Options{Notes: models.NotesOnly}).Pages[0]
	if hasFill(pg.Content, typeset.Color{G: 0.5, A: 1}) {
		t.Error("the default layout draws the master's notes box")
	}
}

// hasFill reports whether frags paint a path filled with c.
func hasFill(frags []typeset.Fragment, c typeset.Color) bool {
	for _, f := range frags {
		switch f := f.(type) {
		case *typeset.Path:
			if f.Fill != nil && f.Fill.Color == c {
				return true
			}
		case *typeset.Group:
			if hasFill(f.Content, c) {
				return true
			}
		}
	}
	return false
}

// testNotesMaster checks the notes pages of doc on the notes paper w by
// h, none for 0.
func testNotesMaster(t *testing.T, doc *Document, w, h float64) {
	t.Helper()
	pages := convert(t, doc, office.Options{Notes: models.NotesAfterSlides, NotesPaperWidth: w, NotesPaperHeight: h}).Pages
	first := struct{ x, y, scale float64 }{30, 720 * 0.076, 0.5}
	pw, ph := 540.0, 720.0
	if w > 0 {
		first.x, first.y, first.scale = 42.01, 60.19, 527.98/960
		pw, ph = w, h
	}
	for i, tc := range []struct {
		page   int
		text   string
		x, y   float64
		scale  float64
		number bool
	}{
		{3, "First", first.x, first.y, first.scale, false},
		{4, "Second", 90, 54 + (270-202.5)/2, 0.375, true},
		{5, "Third", 30, 720 * 0.076, 0.5, false},
	} {
		pg := pages[tc.page]
		if pg.Width != pw || pg.Height != ph {
			t.Errorf("paper %v: notes page %d is %v by %v", w, i+1, pg.Width, pg.Height)
		}
		r := find(t, pg, tc.text)
		// A single spaced Arial 40 line has its baseline 38.88 points below
		// its top under PowerPoint's rules ([powerPointSingleAscent]).
		if !near(r.x, tc.x, 0.1) || !near(r.y, tc.y+38.88*tc.scale, 0.2) || !near(r.size, 40*tc.scale, 0.05) {
			t.Errorf("notes page %d: %s at %.2f, %.2f size %.2f", i+1, tc.text, r.x, r.y, r.size)
		}
		var hasNumber bool
		for _, rr := range runs(pg) {
			if rr.text == "2" && near(rr.x, 526.68, 1) {
				hasNumber = true
			}
		}
		if hasNumber != tc.number {
			t.Errorf("notes page %d: slide number drawn %v, runs %v", i+1, hasNumber, runs(pg))
		}
	}
	if n := find(t, pages[4], "NOTE"); !near(n.x, 61.2, 0.1) || !near(n.y, 365.04, 0.2) {
		t.Errorf("note at %.2f, want 61.2", n.x)
	}
}

// TestConvert_ShapeLinksAreTagged locks that a shape's hyperlink and its
// jump to a slide hang from Link elements of the slide's Sect, the jump
// naming the Sect of its target's page (ISO 14289-1, 7.18.1; ISO 14289-2,
// 8.8).
func TestConvert_ShapeLinksAreTagged(t *testing.T) {
	web := box(10, 10, 300, 100, para("web", arial(20)))
	web.Href = "https://example.com/"
	jump := box(10, 200, 300, 100, para("jump", arial(20)))
	jump.Jump = 2
	doc := deck(&Slide{Shapes: []*Shape{web, jump}}, &Slide{Shapes: []*Shape{box(0, 0, 100, 100, para("two", arial(20)))}})
	out := convert(t, doc, office.Options{})
	links := out.Pages[0].Links
	if len(links) != 2 {
		t.Fatalf("%d links, want 2", len(links))
	}
	for _, l := range links {
		if l.Parent == nil || l.Parent.Role != "Link" || !slices.Contains(out.Structure.Kids[0].Kids, l.Parent) {
			t.Errorf("link %+v hangs from %+v", l, l.Parent)
		}
	}
	if d := links[1].Dest; d == nil || d.Page != 2 || d.Elem != out.Structure.Kids[1] {
		t.Errorf("jump %+v", d)
	}
}

// TestConvert_NotesOnlyLinks locks the links of notes pages printed
// alone: a slide's jump sits on the slide's picture and leads to the
// notes page of its target, naming that page's Sect; notes pages printed
// after the slides carry none.
//
// # Corpus evidence
//
//   - probe, odp: gotenberg/gotenberg:9.10.3 with exportNotesPages and
//     exportOnlyNotesPages writes the jump of slide 4 on its notes page,
//     inside the slide's picture, leading to the notes page of slide 1;
//     with exportNotesPages alone, no notes page carries a link.
func TestConvert_NotesOnlyLinks(t *testing.T) {
	jump := box(10, 200, 300, 100, para("jump", arial(20)))
	jump.Jump = 2
	doc := deck(&Slide{Shapes: []*Shape{jump}, Notes: []Paragraph{para("note", arial(12))}}, &Slide{Shapes: []*Shape{box(0, 0, 100, 100, para("two", arial(20)))}})
	out := convert(t, doc, office.Options{Notes: models.NotesOnly})
	if len(out.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(out.Pages))
	}
	links := out.Pages[0].Links
	if len(links) != 1 {
		t.Fatalf("%d links, want 1", len(links))
	}
	l := links[0]
	if d := l.Dest; d == nil || d.Page != 2 || d.Elem != out.Structure.Kids[1] {
		t.Errorf("jump %+v", d)
	}
	// The slide's picture fills the default notes layout's upper box.
	pg := out.Pages[0]
	if l.Rect.Y < pg.Height*notesSlideY || l.Rect.Y+l.Rect.Height > pg.Height*(notesSlideY+notesSlideH) || l.Rect.Width >= 300 {
		t.Errorf("link at %+v, want inside the slide's picture", l.Rect)
	}
	if l.Parent == nil || !slices.Contains(out.Structure.Kids[0].Kids, l.Parent) {
		t.Errorf("link hangs from %+v", l.Parent)
	}
	after := convert(t, doc, office.Options{Notes: models.NotesAfterSlides})
	if n := len(after.Pages[2].Links); n != 0 {
		t.Errorf("notes page after the slides holds %d links, want 0", n)
	}
	if d := after.Pages[0].Links[0].Dest; d == nil || d.Page != 2 {
		t.Errorf("slide jump %+v, want page 2", d)
	}
}

// TestConvert_TableSpans locks a regular table: a merged cell is one TD
// with its spans, the cells it covers have none, and a row the source
// lists short is padded to the table's columns (ISO 14289-1, 7.2).
func TestConvert_TableSpans(t *testing.T) {
	txt := func(s string) *TextBody { return &TextBody{Paragraphs: []Paragraph{para(s, arial(10))}, Wrap: true} }
	tbl := &Shape{Kind: KindTable, Box: typeset.Rect{X: 0, Y: 0, Width: 300, Height: 60}, Table: &Table{
		ColumnWidths: []float64{100, 100, 100},
		Rows: []TableRow{
			{Height: 20, Cells: []TableCell{{Text: txt("m"), ColSpan: 2, RowSpan: 2}, {Covered: true}, {Text: txt("c")}}},
			{Height: 20, Cells: []TableCell{{Covered: true}, {Covered: true}}},
			{Height: 20, Cells: []TableCell{{Text: txt("x")}}},
		},
	}}
	out := convert(t, deck(&Slide{Shapes: []*Shape{tbl}}), office.Options{})
	tb := out.Structure.Kids[0].Kids[0]
	var got [][3]int
	for _, tr := range tb.Kids {
		got = append(got, [3]int{len(tr.Kids), 0, 0})
		for _, td := range tr.Kids {
			got[len(got)-1][1] += max(td.ColSpan, 1)
			got[len(got)-1][2] = max(got[len(got)-1][2], td.RowSpan)
		}
	}
	want := [][3]int{{2, 3, 2}, {1, 1, 0}, {3, 3, 0}}
	if !slices.Equal(got, want) {
		t.Errorf("rows (cells, columns, rowspan) %v, want %v", got, want)
	}
}

// TestConvert_Describe checks what a reader hears of a slide's drawings: a
// picture's Figure carries its description, a chart's its title when it
// has no description, and a decorative picture is an artifact while its
// link keeps its Link element.
func TestConvert_Describe(t *testing.T) {
	at := func(y float64) typeset.Rect { return typeset.Rect{X: 0, Y: y, Width: 100, Height: 50} }
	pic := &Shape{Kind: KindPicture, Name: "Picture 3", Alt: "A red square", Box: at(0), Picture: tinyPicture(t)}
	deco := &Shape{Kind: KindPicture, Name: "Line", Alt: "ignored", Decorative: true, Href: "https://example.com", Box: at(60), Picture: tinyPicture(t)}
	pie := &chart.Chart{
		Title:  &chart.Title{Text: "Sales\nby  region"},
		Groups: []*chart.Group{{Kind: chart.Pie, Series: []*chart.Series{{Name: "S", Values: chart.Data{Values: []chart.Value{chart.Num(1), chart.Num(2)}, Cached: true}}}}},
	}
	ch := &Shape{Kind: KindChart, Name: "Chart 1", Box: at(120), Chart: pie}
	out := convert(t, deck(&Slide{Shapes: []*Shape{pic, deco, ch}}), office.Options{})
	var got []string
	for _, k := range out.Structure.Kids[0].Kids {
		got = append(got, k.Role+":"+k.Alt)
	}
	want := []string{"Figure:A red square", "Link:", "Figure:Sales by region"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("structure %q, want %q", got, want)
	}
	images := 0
	var walk func([]typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Image:
				images++
				if images == 2 && v.Parent != nil {
					t.Errorf("decorative picture hangs from %q", v.Parent.Role)
				}
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(out.Pages[0].Content)
	if images != 2 {
		t.Errorf("%d pictures drawn, want 2", images)
	}
}

// TestConvert_DescribedGroup holds how a group its author describes is
// tagged: one Figure of all it draws, its pictures in no Figure of their
// own and their links beside it, when its shapes say nothing of their own;
// a Div with the description as its title when they hold text or a
// description, which an Alt would replace (ISO 14289-1, 7.3 and 7.18.1; ISO
// 32000-1, 14.9.3).
func TestConvert_DescribedGroup(t *testing.T) {
	at := func(y float64) typeset.Rect { return typeset.Rect{Y: y, Width: 100, Height: 50} }
	pic := func(alt, href string) *Shape {
		return &Shape{Kind: KindPicture, Alt: alt, Href: href, Box: at(0), Picture: tinyPicture(t)}
	}
	oval := &Shape{Kind: KindGeometry, Box: at(60), Fill: Fill{Kind: FillSolid, Color: css.Color{R: 1, A: 1}}}
	words := box(0, 120, 100, 50, para("words", arial(10)))
	group := func(alt string, kids ...*Shape) *Shape {
		return &Shape{Kind: KindGroup, Alt: alt, Box: typeset.Rect{Width: 100, Height: 200}, Kids: kids}
	}
	var tree func(e *typeset.StructElem) string
	tree = func(e *typeset.StructElem) string {
		s := e.Role
		if e.Alt+e.Title != "" {
			s += "(" + e.Alt + "/" + e.Title + ")"
		}
		if len(e.Kids) > 0 {
			var kids []string
			for _, k := range e.Kids {
				kids = append(kids, tree(k))
			}
			s += "[" + strings.Join(kids, " ") + "]"
		}
		return s
	}
	for _, tc := range []struct {
		name  string
		shape *Shape
		want  string
	}{
		{"shapes", group("told", oval, pic("", "https://example.com")), "Sect[Figure(told/) Link]"},
		{"undescribed", group("", oval, pic("", "")), "Sect[Figure]"},
		{"text", group("told", oval, words), "Sect[Div(/told)[P]]"},
		{"described shape", group("told", oval, pic("own", "")), "Sect[Div(/told)[Figure(own/)]]"},
		{"nested", group("", group("told", oval), oval), "Sect[Figure(told/)]"},
	} {
		out := convert(t, deck(&Slide{Shapes: []*Shape{tc.shape}}), office.Options{})
		if got := tree(out.Structure.Kids[0]); got != tc.want {
			t.Errorf("%s: structure %s, want %s", tc.name, got, tc.want)
		}
	}
}

// TestConvert_PictureDrawingInFigure holds that a picture's Figure encloses
// all it draws: the paths of a vector picture and an image inside the
// clip that crops it, not the top-level images alone, so that no part of
// the picture is an artifact and its Figure is not empty (ISO 14289-1,
// 7.1 and 7.3).
func TestConvert_PictureDrawingInFigure(t *testing.T) {
	img := tinyPicture(t)
	vector := &layout.Picture{Width: 2, Height: 2, Vector: func(_ context.Context, r typeset.Rect) []typeset.Fragment {
		return []typeset.Fragment{
			&typeset.Path{Ops: rectOps(r), Fill: &typeset.Fill{Color: typeset.Color{R: 1, A: 1}}},
			&typeset.Group{Opacity: 1, Clip: &typeset.Path{Ops: rectOps(r)}, Content: []typeset.Fragment{&typeset.Image{Rect: r, Source: img.Source}}},
		}
	}}
	pic := &Shape{Kind: KindPicture, Name: "Logo", Alt: "Company logo", Box: typeset.Rect{Width: 100, Height: 50}, Picture: vector}
	out := convert(t, deck(&Slide{Shapes: []*Shape{pic}}), office.Options{})
	kids := out.Structure.Kids[0].Kids
	if len(kids) != 1 || kids[0].Role != "Figure" || kids[0].Alt != "Company logo" {
		t.Fatalf("structure %v, want one Figure with the picture's description", kids)
	}
	fig := kids[0]
	paths, images := 0, 0
	var walk func([]typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Path:
				paths++
				if v.Parent != fig {
					t.Errorf("a path of the picture hangs from %v, want its Figure", v.Parent)
				}
			case *typeset.Image:
				images++
				if v.Parent != fig {
					t.Errorf("the cropped image hangs from %v, want its Figure", v.Parent)
				}
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(out.Pages[0].Content)
	if paths != 1 || images != 1 {
		t.Errorf("%d paths and %d images drawn, want 1 and 1", paths, images)
	}

	// A soft edge draws a picture of paths alone again as a bitmap,
	// which stays the Figure's content.
	soft := *pic
	soft.SoftEdge = 5
	soft.Picture = &layout.Picture{Width: 2, Height: 2, Vector: func(_ context.Context, r typeset.Rect) []typeset.Fragment {
		return []typeset.Fragment{&typeset.Path{Ops: rectOps(r), Fill: &typeset.Fill{Color: typeset.Color{R: 1, A: 1}}}}
	}}
	d := deck(&Slide{Shapes: []*Shape{&soft}})
	d.Effects = EffectsPowerPoint
	out = convert(t, d, office.Options{})
	fig = out.Structure.Kids[0].Kids[0]
	held := 0
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Image:
				if v.Parent == fig {
					held++
				}
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(out.Pages[0].Content)
	if held == 0 {
		t.Error("no bitmap of the soft-edged picture hangs from its Figure")
	}
}

// TestConvert_PictureGeometryIsFigure holds that a picture drawn as a
// geometry, for the line or the outline of its picture fill, is a Figure
// carrying its description over the picture and its line, not an
// artifact like the fill of a shape (ISO 14289-1, 7.1 and 7.3).
func TestConvert_PictureGeometryIsFigure(t *testing.T) {
	pic := &Shape{
		Kind: KindGeometry, Figure: true, Name: "album1.jpeg", Alt: "Morning",
		Box:  typeset.Rect{X: 10, Y: 10, Width: 100, Height: 75},
		Fill: Fill{Kind: FillPicture, Picture: tinyPicture(t)},
		Line: Line{Width: 6, Color: css.Color{R: 1, G: 1, B: 1, A: 1}},
	}
	shape := &Shape{Kind: KindGeometry, Name: "Frame", Box: typeset.Rect{X: 200, Y: 10, Width: 100, Height: 75}, Fill: Fill{Kind: FillPicture, Picture: tinyPicture(t)}}
	out := convert(t, deck(&Slide{Shapes: []*Shape{pic, shape}}), office.Options{})
	kids := out.Structure.Kids[0].Kids
	if len(kids) != 1 || kids[0].Role != "Figure" || kids[0].Alt != "Morning" {
		t.Fatalf("structure %v, want one Figure carrying the picture's description", kids)
	}
	fig := kids[0]
	var held, free, edges int
	var walk func([]typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Image:
				switch v.Parent {
				case fig:
					held++
				case nil:
					free++
				}
			case *typeset.Path:
				if v.Stroke != nil && v.Parent == fig {
					edges++
				}
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(out.Pages[0].Content)
	if held != 1 || free != 1 || edges != 1 {
		t.Errorf("%d images in the Figure, %d artifacts, %d lines in the Figure; want 1, 1 and 1", held, free, edges)
	}
}

// TestConvert_DescribedShapeIsFigure holds that a shape its source
// describes (PowerPoint's Alt Text, cNvPr descr; Impress's Description,
// svg:desc) and that holds no text is a Figure carrying the description
// over its fill and line, where an undescribed shape stays an artifact, a
// described one with text is read by its text, and a decorative one is
// an artifact whatever it says (ISO 14289-1, 7.1 and 7.3).
func TestConvert_DescribedShapeIsFigure(t *testing.T) {
	at := func(y float64) typeset.Rect { return typeset.Rect{X: 10, Y: y, Width: 100, Height: 40} }
	red := Fill{Kind: FillSolid, Color: css.Color{R: 1, A: 1}}
	arrow := &Shape{Kind: KindGeometry, Name: "Right Arrow 4", Alt: "Next step", Box: at(0), Fill: red}
	plain := &Shape{Kind: KindGeometry, Name: "Rectangle 5", Box: at(50), Fill: red}
	deco := &Shape{Kind: KindGeometry, Name: "Line 6", Alt: "A rule", Decorative: true, Box: at(100), Fill: red}
	worded := &Shape{Kind: KindGeometry, Name: "TextBox 7", Alt: "Said again", Box: at(150), Fill: red, Text: &TextBody{Paragraphs: []Paragraph{para("Hello", arial(12))}}}
	out := convert(t, deck(&Slide{Shapes: []*Shape{arrow, plain, deco, worded}}), office.Options{})
	var got []string
	for _, k := range out.Structure.Kids[0].Kids {
		got = append(got, k.Role+":"+k.Alt)
	}
	if want := "Figure:Next step|P:"; strings.Join(got, "|") != want {
		t.Fatalf("structure %q, want %q", strings.Join(got, "|"), want)
	}
	fig := out.Structure.Kids[0].Kids[0]
	var held, free int
	var walk func([]typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Path:
				switch v.Parent {
				case fig:
					held++
				case nil:
					free++
				}
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(out.Pages[0].Content)
	if held != 1 || free != 3 {
		t.Errorf("%d fills in the Figure, %d artifacts; want 1 and 3", held, free)
	}
}

// TestConvert_DerivedAltText holds what office.Options.DerivedAltText
// changes on a slide: a chart its source does not describe takes the
// description chart.AltText derives, its title first, the Figure stating
// English in a presentation of another language; a described chart and
// a picture are as without the option.
func TestConvert_DerivedAltText(t *testing.T) {
	at := func(y float64) typeset.Rect { return typeset.Rect{X: 0, Y: y, Width: 100, Height: 50} }
	line := func() *chart.Chart {
		return &chart.Chart{
			Title:  &chart.Title{Text: "Chart Title", Auto: true},
			Groups: []*chart.Group{{Kind: chart.Line, Series: []*chart.Series{{Name: "Series1", Unnamed: true, Values: chart.Data{Values: []chart.Value{chart.Num(1), chart.Num(2)}, Cached: true}}}}},
		}
	}
	shapes := func() []*Shape {
		return []*Shape{
			{Kind: KindPicture, Name: "Picture 3", Box: at(0), Picture: tinyPicture(t)},
			{Kind: KindChart, Name: "Chart 1", Box: at(60), Chart: line()},
			{Kind: KindChart, Name: "Chart 2", Alt: "Own", Box: at(120), Chart: line()},
		}
	}
	figures := func(opts office.Options) string {
		d := deck(&Slide{Shapes: shapes()})
		d.Meta.Lang = "ja"
		var got []string
		for _, k := range convert(t, d, opts).Structure.Kids[0].Kids {
			got = append(got, k.Role+":"+k.Alt+":"+k.Lang)
		}
		return strings.Join(got, "|")
	}
	if got, want := figures(office.Options{DerivedAltText: true}), "Figure::|Figure:Line chart, 1 series, 2 categories:en|Figure:Own:"; got != want {
		t.Errorf("structure %q, want %q", got, want)
	}
	if got, want := figures(office.Options{}), "Figure::|Figure:Chart Title:|Figure:Own:"; got != want {
		t.Errorf("structure without the option %q, want %q", got, want)
	}
}
