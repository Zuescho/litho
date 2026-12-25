package csv

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/css"
	budget "github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

func TestParse_Records(t *testing.T) {
	tests := []struct {
		name, in string
		want     []record
	}{
		{"separators", "a,b;c\td\n", []record{{"a", "b", "c", "d"}}},
		{"quotes", "\"a,b\",\"say \"\"hi\"\"\",c\"d\n", []record{{"a,b", `say "hi"`, `c"d`}}},
		{"line ends", "a\r\nb\rc\nd", []record{{"a"}, {"b"}, {"c"}, {"d"}}},
		{"quoted newline", "\"x\ny\",z\n", []record{{"x\ny", "z"}}},
		{"quoted CR", "\"a\r\rb\",\"c\r\nd\"\r\n", []record{{"a\n\nb", "c\nd"}}},
		{"ragged", "a,b,c\n1\n,,\n", []record{{"a", "b", "c"}, {"1"}, {"", "", ""}}},
		{"empty line", "a\n\nb\n", []record{{"a"}, {""}, {"b"}}},
		{"spaces kept", " a , b \n", []record{{" a ", " b "}}},
		{"quote inside quoted", "\"ab\"cd\",e\n", []record{{`ab"cd`, "e"}}},
		{"unterminated", "\"abc,d\nx", []record{{`"abc`, "d"}, {"x"}}},
		{"blanks before quote", `a, "b, c" ,d`, []record{{"a", "b, c ", "d"}}},
		{"control", "a\x16b\n", []record{{"ab"}}},
		{"broken quotes", `"abc" d "ef",x`, []record{{`abc" d "ef`, "x"}}},
		{"a stray quote ends the line", "a,\"de\"b,c\n\"x\",y", []record{{"a", `"de"b`, "c"}, {"x", "y"}}},
		{"a doubled quote keeps the line", "\"a\"\"b\nc\",d", []record{{"a\"b\nc", "d"}}},
		{"empty quoted", "\"\",x", []record{{"", "x"}}},
	}
	for _, tt := range tests {
		got, _, err := parse(context.Background(), tt.in, legacy)
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: parse(%q) = %q, %v, want %q", tt.name, tt.in, got, err, tt.want)
		}
	}
}

// legacy are the separators the integration references were made with:
// the comma, the semicolon and the tab together.
var legacy = newSeparators([]rune{',', ';', '\t'})

// TestParse_Separators checks that a field ends at the separators asked
// for and at no other, outside quotes alone.
func TestParse_Separators(t *testing.T) {
	tests := []struct {
		name string
		seps []rune
		in   string
		want []record
	}{
		{"comma", []rune{','}, "a,b;c\td\n", []record{{"a", "b;c\td"}}},
		{"semicolon", []rune{';'}, "1,5;2,5;\"x;y\"\n", []record{{"1,5", "2,5", "x;y"}}},
		{"tab", []rune{'\t'}, "a b\t\"c\td\"\te,f\n", []record{{"a b", "c\td", "e,f"}}},
		{"pipe and comma", []rune{'|', ','}, "a|b,c;d\n", []record{{"a", "b", "c;d"}}},
		{"beyond ASCII", []rune{'§'}, "a§b,c§\"d§e\"\n", []record{{"a", "b,c", "d§e"}}},
		{"space", []rune{' '}, "a b  \"c d\" e\n", []record{{"a", "b", "", "c d", "e"}}},
		{"blanks kept with a comma", []rune{','}, "a, \"b\" ,c\n", []record{{"a", "b ", "c"}}},
	}
	for _, tt := range tests {
		got, _, err := parse(context.Background(), tt.in, newSeparators(tt.seps))
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: parse(%q) = %q, %v, want %q", tt.name, tt.in, got, err, tt.want)
		}
	}
}

// TestRead_Options checks the separators and the type detection Read
// takes, and the separators it refuses.
func TestRead_Options(t *testing.T) {
	in := []byte("id;amount;when\n007;1,5;2026-01-10\n")
	doc, _, err := Read(context.Background(), in, nil, office.Options{CSVSeparators: []rune{';'}})
	if err != nil {
		t.Fatal(err)
	}
	r := doc.Sheets[0].Rows[1].Cells
	// en-US detection: "007" is 7, "1,5" is text (a group separator takes
	// three digits), the ISO date a date.
	if len(r) != 3 || r[0].Value != (sheet.Value{Kind: sheet.Number, Number: 7}) || r[1].Value != (sheet.Value{Kind: sheet.Text, Text: "1,5"}) || r[2].Style == nil || r[2].Style.Format != "yyyy-mm-dd" {
		t.Errorf("detected row = %+v", r)
	}
	doc, _, err = Read(context.Background(), in, nil, office.Options{CSVSeparators: []rune{';'}, CSVKeepText: true})
	if err != nil {
		t.Fatal(err)
	}
	r = doc.Sheets[0].Rows[1].Cells
	for i, want := range []string{"007", "1,5", "2026-01-10"} {
		if r[i].Value != (sheet.Value{Kind: sheet.Text, Text: want}) || r[i].Style != nil {
			t.Errorf("text cell %d = %+v, want %q", i, r[i], want)
		}
	}
	if _, w, _ := Read(context.Background(), []byte("1/10,TRUE\n"), nil, office.Options{CSVKeepText: true}); len(w) != 0 {
		t.Errorf("text warnings = %+v", w)
	}
	for _, r := range []rune{'"', '\n', '\r', utf8.RuneError, -1} {
		if _, _, err := Read(context.Background(), in, nil, office.Options{CSVSeparators: []rune{r}}); !errors.Is(err, typeset.ErrInvalidOptions) {
			t.Errorf("separator %q: err = %v", r, err)
		}
	}
}

// TestRead_Encoding checks that the encoding is read before the separator:
// UTF-16 text of tabs, and a Cyrillic file its locale names.
func TestRead_Encoding(t *testing.T) {
	first := func(data string, opts office.Options) ([]string, int) {
		doc, w, err := Read(context.Background(), []byte(data), nil, opts)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range doc.Sheets[0].Rows[0].Cells {
			out = append(out, c.Value.Text)
		}
		return out, len(w)
	}
	if got, w := first("\xff\xfea\x00\t\x00\xe9\x00\n\x00", office.Options{}); !slices.Equal(got, []string{"a", "é"}) || w != 0 {
		t.Errorf("UTF-16: %q, %d warnings", got, w)
	}
	if got, w := first("\xc8\xec\xff;x\n", office.Options{Locale: models.LocaleRuRU}); !slices.Equal(got, []string{"Имя", "x"}) || w != 0 {
		t.Errorf("Windows-1251: %q, %d warnings", got, w)
	}
	if got, w := first("caf\xe9,\x80\n", office.Options{}); !slices.Equal(got, []string{"café", "€"}) || w != 1 {
		t.Errorf("Windows-1252: %q, %d warnings", got, w)
	}
}

// TestDetectSeparator checks the separator found in a file, the comma for one
// that shows none clearly.
func TestDetectSeparator(t *testing.T) {
	for _, tt := range []struct {
		name, in string
		want     rune
	}{
		{"commas", "a,b,c\n1,2,3\n", ','},
		{"numbers and commas", "1,2\n3,4\n", ','},
		{"no separator", "hello\nworld\n", ','},
		{"empty", "", ','},
		{"prose", "Hello, world; this is it.\nAnother line, here.\nFine\n", ','},
		{"semicolons in a comma file", "id,tags\n1,x;y\n2,z;w\n", ','},
		{"semicolons in every row of a comma file", "x;y,1\nz;w,2\n", ','},
		{"bars in a comma file", "5,1|2|3\n6,7|8\n", ','},
		{"semicolons in quotes", "a,b\n\"x;y;z\",1\n\"p;q;r\",2\n", ','},
		{"names, unclear without a header", "Smith, John;42\nDoe, Jane;17\n", ','},
		{"names under a header", "Name;Age\nSmith, John;42\nDoe, Jane;17\n", ';'},
		{"a decimal comma", "Foo;1,50;3", ';'},
		{"decimal commas in every row", "Foo;1,50;3\nBar;2,10;4\n", ';'},
		{"as many decimal commas", "1,5;2,5\n3,5;4,5\n", ';'},
		{"more decimal commas than semicolons", "Foo;1,50;2,75;3,10\nBar;2,5;1,5;8,5", ';'},
		{"thousands", "a;b\n1.234,50;2\n", ';'},
		{"commas in quotes", "\"a\";\"b,c\"\n\"d\";\"e,f\"\n", ';'},
		{"a title", "Report 2026\n\nName;Price\nFoo;1,5\n", ';'},
		{"a statement", "Account;123\nHolder;Foo\n\nDate;Label;Debit;Credit\n1;x;1,50;2,50\n2;y;2,50;3,50\n3;z;2,50;2,50\n", ';'},
		{"tabs", "a\tb\r\n1\t2,5\r\n", '\t'},
		{"bars", "a|b|c\n1|2|3\n", '|'},
		{"a quote without an end", "\"a;b;c\nd;e;f\n", ';'},
		{"past the sample", strings.Repeat("a;b\n", maxSampleBytes/4) + strings.Repeat("a,b\n", 1<<16), ';'},
		{"one record past the sample", strings.Repeat("a;", maxSampleBytes), ';'},
	} {
		if got := detectSeparator(tt.in); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

// TestParse_QuoteScanCap checks that a line of quotes that close no field is
// read in bounded time.
func TestParse_QuoteScanCap(t *testing.T) {
	recs, lim, err := parse(context.Background(), strings.Repeat("\"a\"b,", 1<<17)+"\nx,\"y\"\n", newSeparators([]rune{','}))
	if err != nil || !lim.quotes || recs[0][0] != `"a"b` || !slices.Equal(recs[1], record{"x", `"y"`}) {
		t.Errorf("%+v, %v, last record %q", lim, err, recs[len(recs)-1])
	}
}

func TestParse_Caps(t *testing.T) {
	recs, lim, err := parse(context.Background(), strings.Repeat("x,", maxColumns+5)+"\n\""+strings.Repeat("y", maxFieldBytes+10), legacy)
	if err != nil || !lim.columns || !lim.bytes || len(recs[0]) != maxColumns || len(recs[1][0]) != maxFieldBytes {
		t.Errorf("caps = %+v, %v, %d", lim, err, len(recs))
	}
}

// TestDetect follows what the image prints for each field; see [kind].
func TestDetect(t *testing.T) {
	date := func(y, m, d int) float64 {
		v, _ := serial(y, m, d)
		return v
	}
	tests := []struct {
		in   string
		kind kind
		v    float64
	}{
		{"123", kGeneral, 123},
		{"-1.5", kGeneral, -1.5},
		{"+3", kGeneral, 3},
		{"007", kGeneral, 7},
		{"1,234.56", kGeneral, 1234.56},
		{"12,34", kText, 0},
		{".5", kGeneral, 0.5},
		{"(5)", kGeneral, -5},
		{"5-", kGeneral, -5},
		{"1.5E+03", kScientific, 1500},
		{"1e5", kScientific, 1e5},
		{"15%", kPercent, 0.15},
		{"5 %", kPercent, 0.05},
		{"-5%", kPercent, -0.05},
		{"$1234.50", kCurrency, 1234.5},
		{"$1,234.50", kCurrency, 1234.5},
		{"-$5", kCurrency, -5},
		{"$-5", kCurrency, -5},
		{"2026-01-10", kDateISO, date(2026, 1, 10)},
		{"2026-1-5", kDateISO, date(2026, 1, 5)},
		{"2026-01-10 13:45", kDateTimeISO, date(2026, 1, 10) + (13*60+45)/1440.0},
		{"2026-01-10T13:45:30", kDateTimeISOT, date(2026, 1, 10) + (13*3600+45*60+30)/86400.0},
		{"1/10/2026", kDateUS, date(2026, 1, 10)},
		{"01/10/26", kDateUS, date(2026, 1, 10)},
		{"1/10", kDateUS, date(2030, 1, 10)},
		{"Jan 10, 2026", kDateUS, date(2026, 1, 10)},
		{"January 10, 2026", kDateUS, date(2026, 1, 10)},
		{"10-Jan-2026", kDateUS, date(2026, 1, 10)},
		{"Jan 2026", kDateUS, date(2026, 1, 1)},
		{"12/31/2026 10:00", kDateTimeUS, date(2026, 12, 31) + 10/24.0},
		{"12:30", kTime, 12.5 / 24},
		{"13:45", kTime, 13.75 / 24},
		{"1:30 PM", kTime, 13.5 / 24},
		{"1:30 am", kTime, 1.5 / 24},
		{"25:10", kElapsed, (25 + 10/60.0) / 24},
		{"12:30:45.5", kTimeFraction, (12*3600 + 30*60 + 45.5) / 86400},
		{"TRUE", kBool, 1},
		{"false", kBool, 0},
		{" 12 ", kGeneral, 12},
		{"2026/01/10", kText, 0},
		{"10.01.2026", kText, 0},
		{"31/12/2026", kText, 0},
		{"1-Jan", kText, 0},
		{"€5", kText, 0},
		{"0x10", kText, 0},
		{"Infinity", kText, 0},
		{"NaN", kText, 0},
		{"Monday", kText, 0},
		{"-(5)", kText, 0},
		{"1 000", kText, 0},
		{"$", kText, 0},
	}
	for _, tt := range tests {
		got := detect(tt.in, 2030)
		if got.kind != tt.kind || math.Abs(got.value-tt.v) > 1e-9 {
			t.Errorf("detect(%q) = %+v, want %v %v", tt.in, got, tt.kind, tt.v)
		}
	}
}

func TestDisplay(t *testing.T) {
	tests := []struct {
		k    kind
		v    float64
		want string
	}{
		{kGeneral, 1234.56, "1234.56"},
		{kGeneral, 12345678901234567890, "1.23456789012346E+019"},
		{kPercent, 0.15, "15.00%"},
		{kCurrency, 1234567, "$1,234,567.00"},
		{kCurrency, -5, "-$5.00"},
		{kScientific, 1500, "1.50E+03"},
		{kDateUS, 46032, "01/10/26"},
		{kDateISO, 46032, "2026-01-10"},
		{kDateTimeUS, 46387 + 10/24.0, "12/31/26 10:00 AM"},
		{kTime, 0.5208333333, "12:30:00 PM"},
		{kElapsed, (25 + 10/60.0) / 24, "25:10:00"},
		{kTimeFraction, (12*3600 + 30*60 + 45.5) / 86400, "12:30:45.50"},
		{kDateTimeISOT, 46032 + 0.5, "2026-01-10T12:00:00"},
		{kBool, 1, "TRUE"},
	}
	for _, tt := range tests {
		if got := display(tt.k, tt.v); got != tt.want {
			t.Errorf("display(%v, %v) = %q, want %q", tt.k, tt.v, got, tt.want)
		}
	}
}

var (
	fontsOnce sync.Once
	fontsIdx  *text.Fonts
)

// fixtureFonts returns the pinned fixture fonts, skipping when absent.
func fixtureFonts(t testing.TB) *text.Fonts {
	t.Helper()
	dir := "../../../../test/integration/testdata/fonts/liberation-2.1.5"
	if _, err := os.Stat(dir); err != nil {
		t.Skipf("fixture fonts not present: %v", err)
	}
	fontsOnce.Do(func() {
		f, err := text.NewFonts(context.Background(), nil, []string{dir})
		if err == nil {
			fontsIdx = f
		}
	})
	if fontsIdx == nil {
		t.Skip("fixture fonts do not index")
	}
	return fontsIdx
}

// TestRead_Widths checks the column widths Calc gives an import; see
// the constants of widths.go.
func TestRead_Widths(t *testing.T) {
	fonts := fixtureFonts(t)
	in := "a,," + strings.Repeat("a", 12) + ",Northwind Traders,id\n,,,,25\n"
	in += "x,,,2026-01-10,1\nh,,,,\n"
	doc, _, err := Read(context.Background(), []byte(in), fonts, office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := map[int]float64{0: 14.08, 2: 73.58, 3: 89.78, 4: 16.44}
	cols := doc.Sheets[0].Columns
	if len(cols) != len(want) {
		t.Fatalf("columns = %+v", cols)
	}
	for _, c := range cols {
		if w, ok := want[c.First]; !ok || math.Abs(c.Width-w) > 0.05 || c.Last != c.First {
			t.Errorf("column %d = %v, want %v", c.First, c.Width, w)
		}
	}
	// A column typed in its second row is measured with that row's
	// format: the longest string is the currency of 1234567.
	doc, _, err = Read(context.Background(), []byte("value\n-$5\n1234567\n12/31/2026 10:00\n"), fonts, office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if c := doc.Sheets[0].Columns; len(c) != 1 || math.Abs(c[0].Width-72.03) > 0.05 {
		t.Errorf("typed column = %+v", c)
	}
}

func TestRead_Model(t *testing.T) {
	doc, w, err := Read(context.Background(), []byte("Name,Amount,When\nAlice,100,1/10\nBob,15%,TRUE\n"), nil, office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	sh := doc.Sheets[0]
	if sh.Name != "Sheet1" || len(sh.Rows) != 3 || sh.Page.Width != sheet.FallbackWidth || sh.Page.Height != sheet.FallbackHeight || math.Abs(sh.Page.Margin[css.Top]-margin) > 1e-9 ||
		math.Abs(sh.Page.Margin[css.Bottom]-margin-footerHeight) > 1e-9 || sh.Page.Scale != 100 || sh.DefaultRowHeight != 12.8 || sh.DefaultColumnWidth != 64 {
		t.Errorf("sheet = %+v", sh)
	}
	hf := sh.HeaderFooter
	if len(hf.Odd.Header[1]) != 0 || len(hf.Odd.Footer[1]) != 2 || hf.Odd.Footer[1][0].Text != "Page " || hf.Odd.Footer[1][1].Field != sheet.FieldPage {
		t.Errorf("header and footer = %+v", hf)
	}
	r1 := sh.Rows[1].Cells
	if r1[0].Value != (sheet.Value{Kind: sheet.Text, Text: "Alice"}) || r1[1].Value.Number != 100 || r1[1].Style != nil || r1[2].Style.Format != "mm/dd/yy" {
		t.Errorf("row 1 = %+v", r1)
	}
	r2 := sh.Rows[2].Cells
	if r2[1].Style.Format != "0.00%" || r2[2].Value.Kind != sheet.Bool {
		t.Errorf("row 2 = %+v", r2)
	}
	if d := doc.Default; d.Font.Families[0] != "Liberation Sans" || d.Font.Size != 10 || d.Padding != [4]float64{1, 1, 1, 1} {
		t.Errorf("default = %+v", d)
	}
	if len(w) != 1 || w[0].Code != warn.ContentUnsupported {
		t.Errorf("warnings = %+v", w)
	}
	if _, w, _ := Read(context.Background(), []byte("1/10\n"), nil, office.Options{PrintDate: time.Date(2024, 5, 1, 0, 0, 0, 0, time.UTC)}); len(w) != 0 {
		t.Errorf("print-dated warnings = %+v", w)
	}
}

// corpusSources holds Gotenberg's test CSV files (MIT).
const corpusSources = "testdata/gotenberg"

// TestParity_Gotenberg reads Gotenberg's sales.csv and sheet.csv.
//
// # Corpus evidence
//
//   - gotenberg/csv: sales prints one page of 26 rows, the dates as ISO
//     dates, the quoted comments with their commas, "Page 1" in the
//     footer; sheet prints Alice and no header.
func TestParity_Gotenberg(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(corpusSources, "sales", "sales.csv"))
	if err != nil {
		t.Skipf("corpus source not present: %v", err)
	}
	doc, _, err := Read(context.Background(), data, nil, office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	sh := doc.Sheets[0]
	if len(sh.Rows) != 26 {
		t.Fatalf("rows = %d", len(sh.Rows))
	}
	r := sh.Rows[3].Cells
	if r[1].Style == nil || r[1].Style.Format != "yyyy-mm-dd" || r[2].Value.Text != "Northwind Traders" || r[5].Value.Number != 14.1 || r[7].Value.Text != "Note, with comma #3" {
		t.Errorf("row 3 = %+v", r)
	}
	data, err = os.ReadFile(filepath.Join(corpusSources, "sheet", "sheet.csv"))
	if err != nil {
		t.Skipf("corpus source not present: %v", err)
	}
	doc, _, err = Read(context.Background(), data, nil, office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if c := doc.Sheets[0].Rows[1].Cells; c[0].Value.Text != "Alice" || c[1].Value.Number != 100 {
		t.Errorf("sheet.csv = %+v", c)
	}
}

// TestShape_GivesBackTheItems checks that measuring a cell's text keeps
// no charge for the shaped paragraph it drops: text whose script changes
// at every character holds an item a character or so, charged past those
// its characters pay for. The fonts it draws with stay charged, once.
func TestShape_GivesBackTheItems(t *testing.T) {
	fonts := fixtureFonts(t)
	ctx, mem, done := budget.WithBudget(context.Background(), models.Limits{})
	defer done()
	if _, ok := shape(ctx, fonts, "a中1あ", screenPPEM); !ok {
		t.Fatal("the text did not shape")
	}
	faces := mem.Held()
	if _, ok := shape(ctx, fonts, strings.Repeat("a中1あ", 200), screenPPEM); !ok {
		t.Fatal("the text did not shape")
	}
	if held := mem.Held(); held != faces {
		t.Errorf("measuring the text left %d bytes charged past the fonts' %d", held-faces, faces)
	}
}

// TestConvert_MixedScriptsStayWithinTheirMeasure checks that a sheet of
// cells whose script changes at every character keeps no charge for
// the text its measures shape and drop: 500 rows of 200 such characters
// convert within 32 MiB, peaking at 25 MB, where the shaped text the
// measures dropped stayed charged past it.
func TestConvert_MixedScriptsStayWithinTheirMeasure(t *testing.T) {
	var b strings.Builder
	for i := range 500 {
		b.WriteString(strconv.Itoa(i) + strings.Repeat("a中1あ", 50) + "\n")
	}
	ctx, mem, done := budget.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 32 << 20})
	defer done()
	if _, err := Convert(ctx, strings.NewReader(b.String()), fixtureFonts(t), office.Options{}); err != nil {
		t.Fatalf("converting: %v (peak %d)", err, mem.Peak())
	}
}

// TestStatedSeparator checks which first lines name the separator of a CSV,
// and that any other stays a record.
func TestStatedSeparator(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, in string
		want     rune
		rest     string
	}{
		{"semicolon", "sep=;\r\na;b\r\n", ';', "a;b\r\n"},
		{"line feed", "sep=,\na,b", ',', "a,b"},
		{"carriage return", "sep=|\ra|b", '|', "a|b"},
		{"tab", "sep=\t\na\tb", '\t', "a\tb"},
		{"quotes", "\"sep=;\"\na;b", ';', "a;b"},
		{"upper case", "SEP=;\na;b", ';', "a;b"},
		{"beyond ASCII", "\"sep=𝄞\"\na", '𝄞', "a"},
		{"nothing after it", "sep=;", ';', ""},
		{"an empty line after it", "sep=;\n\na", ';', "\na"},
		{"empty", "", 0, ""},
		{"no separator", "sep=\na;b", 0, "sep=\na;b"},
		{"a value", "sep=1\na;b", 0, "sep=1\na;b"},
		{"a word", "sep=x\na", 0, "sep=x\na"},
		{"a second field", "sep=;x\na;b", 0, "sep=;x\na;b"},
		{"more separators", "sep=;;;\na;b", 0, "sep=;;;\na;b"},
		{"a space before it", "sep= ;\na;b", 0, "sep= ;\na;b"},
		{"a control character", "sep=\x01\na", 0, "sep=\x01\na"},
		{"broken UTF-8", "sep=\xff\na", 0, "sep=\xff\na"},
		{"a quote", "sep=\"\na", 0, "sep=\"\na"},
		{"a later line", "a;b\nsep=;\n", 0, "a;b\nsep=;\n"},
		{"a long line", "sep=;" + strings.Repeat("x", 100), 0, "sep=;" + strings.Repeat("x", 100)},
	} {
		if got, rest := statedSeparator(tc.in); got != tc.want || rest != tc.rest {
			t.Errorf("%s: %q and %q, want %q and %q", tc.name, got, rest, tc.want, tc.rest)
		}
	}
}

// TestRead_StatedSeparator checks that the line that names the separator is
// read in every encoding and prints in none, that the separators asked for
// win over it, and that a file of that line alone is an empty sheet.
func TestRead_StatedSeparator(t *testing.T) {
	t.Parallel()
	const src = "sep=#\r\nname#amount\r\nA,1#5\r\n"
	utf16LE := []byte{0xFF, 0xFE}
	for _, r := range src {
		utf16LE = append(utf16LE, byte(r), 0)
	}
	for _, tc := range []struct {
		name string
		data []byte
		seps []rune
		want string
	}{
		{"UTF-8", []byte(src), nil, "name|amount/A,1|5"},
		{"a byte order mark", []byte("\uFEFF" + src), nil, "name|amount/A,1|5"},
		{"UTF-16", utf16LE, nil, "name|amount/A,1|5"},
		{"the separators asked for", []byte(src), []rune{','}, "name#amount/A|1#5"},
		{"the line alone", []byte("sep=;\n"), nil, ""},
	} {
		doc, _, err := Read(context.Background(), tc.data, nil, office.Options{CSVSeparators: tc.seps, CSVKeepText: true, SourceFileName: "week 12.v2.csv"})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		var rows []string
		for _, r := range doc.Sheets[0].Rows {
			var cells []string
			for _, c := range r.Cells {
				cells = append(cells, c.Value.Text)
			}
			rows = append(rows, strings.Join(cells, "|"))
		}
		if got := strings.Join(rows, "/"); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
		if got := doc.Sheets[0].Name; got != "week 12.v2" {
			t.Errorf("%s: sheet %q, want the file's name without its extension", tc.name, got)
		}
	}
}
