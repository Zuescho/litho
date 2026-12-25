package xlsx

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxHeaderRunes caps the characters of one header or footer text.
// Anti-DoS guard, not spec-mandated: ECMA-376 sets no length, and Excel,
// which holds 255 characters a text (MS-OI29500, 2.1.619), refuses a
// workbook whose header is longer, so no Excel page holds one; litho
// prints such a text whole, as the standard reads it, up to the guard.
//
// # Corpus evidence
//
//   - probe, xlsx: a header of 303 characters makes Excel for the web
//     refuse the workbook as corrupt (XLSCorruptFile).
const maxHeaderRunes = 4096

// headerFooter reads a headerFooter element (ECMA-376 Part 1, 18.3.1.46):
// the odd, even and first page texts, each parsed into its left, centre
// and right parts. As LibreOffice imports it, differentOddEven and
// differentFirst give the even and first pages their own texts even when
// those are empty, which then print nothing; scaleWithDoc, true when
// absent, says whether they print at the sheet's scale.
// A picture a text places (&G) is the shape of the sheet's
// legacyDrawingHF part its part names (pics, [sheetReader.headerPictures]);
// a picture code without one is reported. However tall the text, the cells keep
// the page margins, as Excel prints them: the header and footer heights
// LibreOffice's import makes dynamic (PageSettingsConverter) are not
// given.
//
// # Corpus evidence
//
//   - probe, xlsx: a sheet with differentFirst, an odd header and footer
//     and a first header alone prints, in LibreOffice 26.8.2.2, its first
//     page with the first header and no footer.
//   - litho/xlsx headers_footers_offsets: a header at 123 points under a
//     1-inch top margin and a 0.3-inch header margin; Excel prints the
//     first cell's text from y 75.12, as under the 11-point header of
//     headers_footers_codes, and 48 rows on the page, the rows the
//     margins hold.
func (r *reader) headerFooter(e *ooxml.Element, printed bool, pics map[string]*sheet.HeaderPicture) sheet.HeaderFooter {
	base := r.normal().Font
	missing := false
	parse := func(name, kind, variant string) [3][]sheet.Span {
		parts, _ := parseHeaderFooter(textOf(e.Child(nsMain, name)), base, r.theme)
		for i := range parts {
			for k := range parts[i] {
				sp := &parts[i][k]
				if sp.Picture == nil {
					continue
				}
				sp.Picture = pics["LCR"[i:i+1]+kind+variant]
				missing = missing || sp.Picture == nil
			}
		}
		return parts
	}
	margins := func(header, footer, variant string) sheet.Margins {
		return sheet.Margins{Header: parse(header, "H", variant), Footer: parse(footer, "F", variant)}
	}
	v, has := e.Attr("scaleWithDoc")
	hf := sheet.HeaderFooter{Odd: margins("oddHeader", "oddFooter", ""), ScaleWithDoc: ooxml.OnOff(v, has)}
	if boolAttr(e, "differentOddEven") {
		hf.DifferentOddEven = true
		hf.Even = margins("evenHeader", "evenFooter", "EVEN")
	}
	if boolAttr(e, "differentFirst") {
		hf.DifferentFirst = true
		hf.First = margins("firstHeader", "firstFooter", "FIRST")
	}
	if missing && printed {
		r.warn(warn.ContentUnsupported, warn.Omitted, "a header or footer picture the sheet's header drawing lacks is left out")
	}
	return hf
}

// maxHeaderPictures caps the shapes of a header drawing read. Anti-DoS
// guard, not spec-mandated: a sheet's headers and footers name at most 18
// pictures, three parts of a header and a footer for three page kinds.
const maxHeaderPictures = 64

// headerPictures reads the pictures of the sheet's header and footer
// drawing (ECMA-376 Part 1, 18.3.1.50 legacyDrawingHF): each VML shape
// whose id names a part (LH, CH, RH for the header's left, centre and
// right, LF, CF, RF for the footer's, EVEN or FIRST after them for those
// pages) and whose v:imagedata names a picture, by that id. Excel prints
// a picture whose shape is w by h points at w and h screen pixels of 96
// to the inch scaled as the sheet's columns and rows print: the width by
// the Normal font's digit in printer pixels over its digit on the screen,
// the height by the standard row in printer pixels over its screen
// pixels, each rounded to a printer pixel, and at most a page side.
//
// # Corpus evidence
//
//   - litho/xlsx: header_footer_images, under Calibri 11 (a digit of 47
//     printer pixels and 7 screen pixels, a row of 121 and 20), prints a
//     120 by 45 point picture at 128.88 by 43.56 points (1,074 by 363
//     printer pixels) and a 90 by 22.5 point one at 96.72 by 21.84 (806
//     by 182).
func (w *sheetReader) headerPictures(root *ooxml.Element) map[string]*sheet.HeaderPicture {
	r := w.r
	d := root.Child(nsMain, "legacyDrawingHF")
	if d == nil || !w.printed {
		return nil
	}
	id, _ := d.AttrNS(ooxml.NSR, "id")
	rel, ok := r.pkg.RelationshipByID(r.ctx, w.part, id)
	if !ok || rel.External || rel.Type != relVMLDrawing || !r.pkg.Has(rel.Target) {
		return nil
	}
	vml, err := r.pkg.ParseXML(r.ctx, rel.Target, understood)
	if err != nil {
		if !r.stop(err) {
			r.warn(warn.PartMalformed, warn.Omitted, fmt.Sprintf("the header drawing of sheet %q does not parse: %v", warn.Shown(w.sh.Name), err))
		}
		return nil
	}
	pics := map[string]*sheet.HeaderPicture{}
	n := 0
	for _, sp := range vml.Kids() {
		if !sp.Is(ooxml.NSV, "shape") || n >= maxHeaderPictures {
			continue
		}
		n++
		name := strings.ToUpper(attr(sp, "id"))
		if !headerShapes[name] {
			continue
		}
		relID, _ := sp.Child(ooxml.NSV, "imagedata").AttrNS(ooxml.NSO, "relid")
		if relID == "" {
			continue
		}
		vs := ooxml.ParseVMLStyle(attr(sp, "style"))
		wPt, okW := vs.Length("width", 0.75)
		hPt, okH := vs.Length("height", 0.75)
		if !okW || !okH || !numeric.Positive(wPt) || !numeric.Positive(hPt) {
			continue
		}
		pic := r.loadPicture(rel.Target, relID)
		if pic == nil {
			continue
		}
		width, height := r.headerPictureSize(wPt, hPt)
		pics[name] = &sheet.HeaderPicture{Picture: pic, Width: width, Height: height}
	}
	return pics
}

// headerPictureSize returns the size a header picture of w by h points
// prints at ([sheetReader.headerPictures]).
func (r *reader) headerPictureSize(w, h float64) (float64, float64) {
	px := float64(screenPixelsPerPoint)
	width := printerPixels(float64(min(w, office.MaxPageSide)*px) * r.digitWidth / max(r.screenDigit, 1))
	height := printerPixels(float64(min(h, office.MaxPageSide)*px) * r.standardPrinted * printerPixel / max(r.standardScreen, 1))
	return min(width, office.MaxPageSide), min(height, office.MaxPageSide)
}

// headerShapes are the ids of the shapes of a header drawing that hold a
// part's picture.
var headerShapes = func() map[string]bool {
	m := map[string]bool{}
	for _, side := range []string{"L", "C", "R"} {
		for _, kind := range []string{"H", "F"} {
			for _, variant := range []string{"", "EVEN", "FIRST"} {
				m[side+kind+variant] = true
			}
		}
	}
	return m
}()

// The sizes a font size code reads, in points: a size past them prints at
// the nearer one, as Excel prints it.
//
// # Corpus evidence
//
//   - probe, xlsx: Excel for the web prints "&12345x" and "&500w" at 409
//     points, the "45" not printed, "&0123y" at 123 points and "&0z" at 1
//     point (Calibri drawn at 409.01, 123.02 and 0.96), where MS-OI29500,
//     2.1.619 gives a size of one to three digits.
const (
	minHeaderSize = 1
	maxHeaderSize = 409
)

// hfParser is the state of one header or footer text's parsing.
type hfParser struct {
	base  sheet.Font
	theme *ooxml.Theme
	font  sheet.Font
	part  int
	parts [3][]sheet.Span
	buf   strings.Builder
	// opened marks the parts a code started.
	opened [3]bool
	// picture reports a picture code (&G) read.
	picture bool
}

// parseHeaderFooter parses a header or footer text (ECMA-376 Part 1,
// 18.3.1.46, the formatting codes) into its left, centre and right
// parts, as LibreOffice's import reads it where Excel prints the same:
// &L, &C and &R start a part
// (the centre one when the text starts with none), each part starting
// from base, the Normal style's font; &P, &N, &A, &F, &Z, &D and &T are
// the page, the page count, the sheet, the file name, the folder, the
// date and the time (&Z&F reads as one path), a page number or
// count followed by a sign and digits moved by that number as Excel
// prints it ([hfParser.counted]); &B, &I, &U, &E, &S,
// &X and &Y toggle bold, italic, single and double underline, strike,
// superscript and subscript; &"font,style" sets the face and its bold or
// italic style ("-" and "+" the theme's body and heading faces), &nn
// the size in points, every digit read and the size held between
// minHeaderSize and maxHeaderSize,
// &Krrggbb or &Kttsnnn the colour (a theme index with a tint percent);
// && is an ampersand and a line break stays in the text; &G places the
// part's picture, a span whose Picture the caller resolves. Other codes,
// &O and &H (outline and shadow) and any other character after an
// ampersand, are dropped with their character, as Office reads an
// unknown code (MS-OI29500, 2.1.619, emptytoken). Every text span carries
// the font it draws with; picture reports a picture code read.
//
// # Corpus evidence
//
//   - probe, xlsx: Excel for the web prints "&p/&n &a" as "1/2 Probe", the
//     codes read in any case, "&bbold&b" in bold, "&Q|&O|&H|&é|&J" as
//     "||||" and "&&&&" as "&&".
//   - probe, xlsx: "&Lab&"Arial cd&Cef" prints "ab" alone: an unclosed
//     font name takes the rest of the text with it.
func parseHeaderFooter(s string, base sheet.Font, theme *ooxml.Theme) (parts [3][]sheet.Span, picture bool) {
	p := &hfParser{base: base, theme: theme, font: copyFont(base), part: 1}
	if utf8.RuneCountInString(s) > maxHeaderRunes {
		s = string([]rune(s)[:maxHeaderRunes])
	}
	s = decodeXString(s)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '&' {
			p.buf.WriteByte(c)
			continue
		}
		if i+1 >= len(s) {
			break
		}
		i++
		code := s[i]
		if code >= 'a' && code <= 'z' {
			code -= 'a' - 'A'
		}
		switch code {
		case '&':
			p.buf.WriteByte('&')
		case 'L':
			p.newPart(0)
		case 'C':
			p.newPart(1)
		case 'R':
			p.newPart(2)
		case 'P':
			i = p.counted(sheet.FieldPage, s, i)
		case 'N':
			i = p.counted(sheet.FieldPages, s, i)
		case 'A':
			p.field(sheet.FieldSheet)
		case 'F':
			p.field(sheet.FieldFile)
		case 'Z':
			if i+2 < len(s) && s[i+1] == '&' && (s[i+2] == 'F' || s[i+2] == 'f') {
				p.field(sheet.FieldPath)
				i += 2
				break
			}
			p.field(sheet.FieldFolder)
		case 'D':
			p.field(sheet.FieldDate)
		case 'T':
			p.field(sheet.FieldTime)
		case 'G':
			p.flush()
			p.picture = true
			p.parts[p.part] = append(p.parts[p.part], sheet.Span{Picture: &sheet.HeaderPicture{}})
		case 'B':
			p.flush()
			p.font.Bold = !p.font.Bold
		case 'I':
			p.flush()
			p.font.Italic = !p.font.Italic
		case 'U':
			p.flush()
			p.font.Underline = toggle(p.font.Underline, sheet.Single)
		case 'E':
			p.flush()
			p.font.Underline = toggle(p.font.Underline, sheet.Double)
		case 'S':
			p.flush()
			p.font.Strike = !p.font.Strike
		case 'X':
			p.flush()
			p.font.Script = toggleScript(p.font.Script, sheet.Superscript)
		case 'Y':
			p.flush()
			p.font.Script = toggleScript(p.font.Script, sheet.Subscript)
		case 'K':
			if i+6 < len(s) && ascii(s[i+1:i+7]) {
				p.flush()
				p.color(s[i+1 : i+7])
				i += 6
			}
		case '"':
			end := strings.IndexByte(s[i+1:], '"')
			if end < 0 {
				i = len(s)
				break
			}
			p.flush()
			p.fontName(s[i+1 : i+1+end])
			i += end + 1
		default:
			if code >= utf8.RuneSelf {
				// An unknown code renders nothing (MS-OI29500, 2.1.619,
				// emptytoken = "&" *1UNICHAR): its whole character goes,
				// not its first byte.
				_, n := utf8.DecodeRuneInString(s[i:])
				i += n - 1
			}
			if code >= '0' && code <= '9' {
				// Every digit is the size's; past the largest size the
				// rest cannot move it, so the sum stops there.
				n, j := 0, i
				for ; j < len(s) && s[j] >= '0' && s[j] <= '9'; j++ {
					n = min(n*10+int(s[j]-'0'), maxHeaderSize)
				}
				p.flush()
				p.font.Size = float64(max(n, minHeaderSize))
				i = j - 1
			}
		}
	}
	p.flush()
	return p.parts, p.picture
}

// ascii reports s holds ASCII bytes alone.
func ascii(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// copyFont returns f with its own family slice.
func copyFont(f sheet.Font) sheet.Font {
	f.Families = append([]string(nil), f.Families...)
	return f
}

// flush ends the text span being collected.
func (p *hfParser) flush() {
	if p.buf.Len() == 0 {
		return
	}
	f := copyFont(p.font)
	p.parts[p.part] = append(p.parts[p.part], sheet.Span{Text: p.buf.String(), Font: &f})
	p.buf.Reset()
}

// field adds a field span.
func (p *hfParser) field(f sheet.Field) {
	p.flush()
	font := copyFont(p.font)
	p.parts[p.part] = append(p.parts[p.part], sheet.Span{Field: f, Font: &font})
}

// counted adds the field f, the page number or the page count, whose code
// letter is s[i], with the offset a sign and digits after it give, and
// returns the index of the last byte read. Office reads a sign and digits
// after &N (MS-OI29500, 2.1.619, pagetotal = "&N" 0*1(("-" / "+")
// *DIGIT)), and Excel after &P too, as Excel prints them: the number ends
// at the first byte that is no digit, a space included; a sign no digit
// follows is read as an offset of 0; the digits, however many, add up in
// 32-bit two's complement ([sheet.Wrap32]), as the sum with the page
// number does, which bounds the offset whatever the text holds.
//
// # Corpus evidence
//
//   - litho/xlsx headers_footers_codes: "&P/&N &P+1" in a footer prints
//     "1/3 2" and "2/3 3" on the two pages of its sheet in Excel's print,
//     where LibreOffice's import prints "1/3 1+1".
//   - probe, xlsx: Excel for the web prints "&P+ 1", "&P-" and "&P+" on
//     page 1 as "1 1", "1" and "1", the sign read and no offset; "&N+ 1"
//     of two pages as "2 1".
//   - probe, xlsx: "&P+2147483647" prints -2147483648 on page 1 and
//     "&P+99999999999999999999" 1661992960, the digits and the sum
//     wrapped in 32 bits.
//   - probe, xlsx: where the digits end the header text, Excel for the web
//     prints the number times ten plus the offset ("&R&P-0" as 10 and 20,
//     "&R&N+1" of two pages as 21), and the plain sum wherever anything
//     follows ("&L&N+1|" as 3). Microsoft documents &P+number as the page
//     number plus the number, with no word of its place, so the sum is
//     kept at the end of the text too.
func (p *hfParser) counted(f sheet.Field, s string, i int) int {
	p.field(f)
	if i+1 >= len(s) || (s[i+1] != '+' && s[i+1] != '-') {
		return i
	}
	n := int64(0)
	j := i + 2
	for j < len(s) && s[j] >= '0' && s[j] <= '9' {
		n = int64(sheet.Wrap32(n*10 + int64(s[j]-'0')))
		j++
	}
	if s[i+1] == '-' {
		n = -n
	}
	p.parts[p.part][len(p.parts[p.part])-1].Offset = sheet.Wrap32(n)
	return j - 1
}

// newPart starts the part i, its font reset to the base font: no face,
// size or colour carries from one part into the next, as Excel prints
// them. A part's code that comes again, after text a code of that part
// opened, starts the part over (sheet.FieldRestart), its font reset too: Excel draws the
// text after it from the part's origin, over the text before it, where
// MS-OI29500, 2.1.619 concatenates the two.
//
// # Corpus evidence
//
//   - litho/xlsx headers_footers_codes: after "&L&"Arial,Bold"&14Left &A",
//     Excel prints "&C&"Times New Roman,Italic"Centre" in Times New Roman
//     Italic at 11 points and "&R&K0070C0Right" in Calibri 11, the Normal
//     font: words 12.2 and 11.0 points tall where "Left" is 15.7.
//   - probe, xlsx: "&L&B&I&UBoldItalicUnder&CCentre&RRight&LLeftAgain"
//     prints Centre, Right and LeftAgain in Calibri regular, LeftAgain
//     from x 51.36 on the baseline of BoldItalicUnder, over it.
func (p *hfParser) newPart(i int) {
	p.flush()
	again := p.opened[i] && len(p.parts[i]) > 0
	p.opened[i] = true
	if i != p.part || again {
		p.part = i
		p.font = copyFont(p.base)
	}
	if again {
		p.field(sheet.FieldRestart)
	}
}

// fontName applies a &"name,style" code. The style is Bold, Italic or
// Bold Italic in any case, as Excel reads it; any other style, a
// localized name or the words in another order among them, is regular.
// The
// names "-" and "+" are the theme's body and heading fonts, as Excel
// names them (Microsoft, "Formatting and VBA codes for headers and
// footers"), the Normal font's face when the theme names none.
//
// # Corpus evidence
//
//   - probe, xlsx: under a theme of Calibri body and Cambria headings, a
//     Normal font named Arial with the minor scheme, Excel for the web
//     prints "&"-,Regular"" in Calibri, "&"+,Regular"" in Cambria and
//     "&"+,Bold"" in Cambria Bold.
//   - probe, xlsx: Excel for the web prints the styles Fett, Gras,
//     Nonsense, Bold Oblique and Italic Bold of Arial in Arial regular.
//   - poi/xlsx: spreadsheet/47737.xlsx, "&"Arial,bold"", prints in Arial
//     Bold; litho/xlsx headers_footers_codes prints "Bold Italic" of
//     Calibri in Calibri Bold Italic.
func (p *hfParser) fontName(spec string) {
	name, style, hasStyle := strings.Cut(spec, ",")
	name = strings.TrimSpace(name)
	switch {
	case name == "-":
		p.font.Families = copyFont(p.base).Families
		if p.theme != nil && p.theme.Minor.Latin != "" {
			p.font.Families = []string{p.theme.Minor.Latin}
		}
	case name == "+":
		p.font.Families = copyFont(p.base).Families
		if p.theme != nil && p.theme.Major.Latin != "" {
			p.font.Families = []string{p.theme.Major.Latin}
		}
	case name != "":
		p.font.Families = []string{name}
	}
	if !hasStyle {
		return
	}
	switch strings.Join(strings.Fields(strings.ToLower(style)), " ") {
	case "bold":
		p.font.Bold, p.font.Italic = true, false
	case "italic":
		p.font.Bold, p.font.Italic = false, true
	case "bold italic":
		p.font.Bold, p.font.Italic = true, true
	default:
		p.font.Bold, p.font.Italic = false, false
	}
}

// color applies a &K code's six characters: RRGGBB, or TTSNNN, a theme
// colour index with a signed tint percent. As Excel prints them, an index
// past the last colour takes the last, and a tint of 0 or past 100
// percent either way leaves the colour as the theme states it.
//
// # Corpus evidence
//
//   - probe, xlsx: under the Office theme, Excel for the web prints
//     "&K00+000" white (lt1), "&K11+000" and "&K12+000" 954F72 (folHlink),
//     "&K04+150" and "&K04-150" 4472C4 (accent1 untinted) and "&K04-050"
//     203764.
//   - litho/xlsx headers_footers_codes: "&K04+000" prints 4472C4, the
//     theme's accent1 exactly.
func (p *hfParser) color(code string) {
	if code[2] == '+' || code[2] == '-' {
		idx, err1 := intconv.Atoi(code[:2])
		pct, err2 := intconv.Atoi(code[2:])
		if err1 != nil || err2 != nil || idx < 0 {
			return
		}
		idx = min(idx, len(themeColorNames)-1)
		if pct < -100 || pct > 100 {
			pct = 0
		}
		if c, ok := p.theme.Color(themeColorNames[idx]); ok {
			p.font.Color = c
			if pct != 0 {
				// A tint of 0 keeps the colour as stated: the round trip
				// through Windows' HLS levels would move a channel.
				p.font.Color = tint(c, float64(pct)/100)
			}
		}
		return
	}
	if c, ok := ooxml.HexColor(code); ok {
		p.font.Color = c
	}
}

// toggle switches underline u to kind, or off when it is kind already.
func toggle(u, kind sheet.Underline) sheet.Underline {
	if u == kind {
		return sheet.NoUnderline
	}
	return kind
}

// toggleScript switches the script s to kind, or to the baseline when it
// is kind already: a subscript code while superscript is on switches to
// subscript, as Excel prints it, where MS-OI29500, 2.1.619 applies the
// first of the two.
//
// # Corpus evidence
//
//   - probe, xlsx: "x&Xa&Yb&Yc&Xd" prints a raised, b lowered, c on the
//     baseline and d raised, each script at 7.32 points under Calibri 11.
func toggleScript(s, kind sheet.Script) sheet.Script {
	if s == kind {
		return sheet.Baseline
	}
	return kind
}
