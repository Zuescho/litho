package mutations

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/typography"
)

// Layout of a drawn field value. ISO 32000-1, 12.7.3.3 leaves the layout of
// a variable-text field to the viewer, so these are Acrobat's, read off the
// appearances it writes (see [layoutFieldText] for the rule they make).
//
// # Corpus evidence
//
//   - pdfjs, 30 text and choice fields Acrobat wrote under /Helv 12 Tf (among
//     them bug1844576, issue16473, widget_hidden_print, issue18561): the
//     value starts 2 points in from the box's left edge, and the clip is the
//     box less 1 point all round.
//   - pdfjs pr12828.pdf: the auto-sized "Hello World" of a field 37.446 high
//     is drawn at 26.267 points; (37.446 − 2)/1.35 is 26.256.
//   - All corpora: no Acrobat-written auto-sized field is shrunk to its
//     width, so the floor [autoFontSizeMin] is not measured.
const (
	// fieldTextPadding is the space between the clip and the value.
	fieldTextPadding = 1.0
	// autoSizeLineFactor divides the height inside the clip into the size
	// of an auto-sized single line.
	autoSizeLineFactor = 1.35
	// multilineAutoSize is the size an auto-sized multiline value starts
	// at, shrunk by multilineAutoSizeStep until its lines fit.
	multilineAutoSize     = 12.0
	multilineAutoSizeStep = 0.25
	// autoFontSizeMin is the smallest size an auto-sized value shrinks to.
	autoFontSizeMin = 4.0
)

// Field flags of a text field (ISO 32000-1, Table 228), bit n of /Ff being
// 1<<(n-1).
const (
	textFlagMultiline  = 1 << 12
	textFlagFileSelect = 1 << 20
	textFlagComb       = 1 << 24
)

// fieldTextHelvetica is the standard font whose metrics stand in for a font
// litho cannot read, and helveticaEmFallback its advance for a character
// WinAnsiEncoding does not hold, its widest lowercase letter's.
const (
	fieldTextHelvetica  = "Helvetica"
	helveticaEmFallback = 556
)

// fieldFont is the font a generated appearance draws a value with: how Tf
// selects it, the resources that hold it, and its metrics in thousandths of
// an em.
type fieldFont struct {
	operand string
	res     ast.PdfDict
	// advance returns the advance width of r.
	advance func(r rune) float64
	// show returns the string operand that draws s.
	show func(s string) (string, error)
	// lineHeight is the height of the font's bounding box, and descent how
	// far its descender lies below the baseline.
	lineHeight, descent float64
}

// width returns the advance width of s, in thousandths of an em.
func (f *fieldFont) width(s string) float64 {
	total := 0.0
	for _, r := range s {
		total += f.advance(r)
	}
	return total
}

// fieldBox is the box a value is laid out in and the entries of the field
// that lay it out.
type fieldBox struct {
	width, height float64
	// inset is the clip's distance from the box's edges: the border's
	// width, at least 1.
	inset float64
	// quadding is /Q: 0 left, 1 centred, 2 right (ISO 32000-1, Table 222).
	quadding  int
	multiline bool
	// comb is the number of cells of a comb field, 0 for another.
	comb int
	// size is the /DA size, 0 for an auto size.
	size float64
}

// textRun is one string a value is drawn as, at its baseline origin.
type textRun struct {
	x, y float64
	text string
}

// layoutFieldText lays text out in box, drawn with f, as Acrobat lays out a
// field's value, and returns the size and the strings to draw. A line of the
// font is its bounding box's height L, its baseline the font's descent d
// above the line's bottom:
//
//   - a single line sits in the middle of the box, its baseline at (h − L)/2 +
//     d, and starts [fieldTextPadding] inside the clip, or is centred or
//     ends that far inside it by /Q;
//   - a comb field draws one character a cell, each centred in its cell
//     (ISO 32000-1, Table 228);
//   - a multiline value breaks at its line ends and wraps at spaces inside
//     the padding, a word longer than the line broken between characters,
//     its first baseline L below the padding and each line L below the last;
//   - an auto size (0 Tf, 12.7.3.3) fits a single line to the height inside
//     the clip and shrinks it to fit the width, and starts a multiline value
//     at [multilineAutoSize] and shrinks it until its lines, the last one's
//     descent included, fit inside the padding, neither below
//     [autoFontSizeMin].
//
// What runs past the box is cut by the clip the caller draws, as Acrobat cuts
// a value that scrolls.
func layoutFieldText(text string, f *fieldFont, box fieldBox) (float64, []textRun) {
	pad := box.inset + fieldTextPadding
	inner := box.width - 2*pad
	if box.multiline {
		size := box.size
		var lines []string
		if size > 0 {
			lines = wrapFieldText(text, f, inner*1000/size)
		} else {
			for size = multilineAutoSize; ; size -= multilineAutoSizeStep {
				lines = wrapFieldText(text, f, inner*1000/size)
				if (float64(float64(len(lines))*f.lineHeight)+f.descent)*size/1000 <= box.height-2*pad || size-multilineAutoSizeStep < autoFontSizeMin {
					break
				}
			}
		}
		lead := f.lineHeight * size / 1000
		runs := make([]textRun, 0, len(lines))
		for i, line := range lines {
			x := alignedX(box, pad, f.width(line)*size/1000)
			runs = append(runs, textRun{x: x, y: box.height - pad - lead - float64(float64(i)*lead), text: line})
		}
		return size, runs
	}

	text = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(text)
	if box.comb > 0 && utf8.RuneCountInString(text) > box.comb {
		text = string([]rune(text)[:box.comb])
	}
	size := box.size
	if size <= 0 {
		size = (box.height - 2*box.inset) / autoSizeLineFactor
		if em := f.width(text) / 1000; em > 0 && em*size > inner {
			size = inner / em
		}
		size = max(size, autoFontSizeMin)
	}
	baseline := float64((box.height-float64(f.lineHeight*size)/1000)/2) + float64(f.descent*size)/1000
	if box.comb > 0 {
		cell := box.width / float64(box.comb)
		runs := make([]textRun, 0, utf8.RuneCountInString(text))
		i := 0
		for _, r := range text {
			x := float64(float64(i)*cell) + float64((cell-float64(f.advance(r)*size)/1000)/2)
			runs = append(runs, textRun{x: x, y: baseline, text: string(r)})
			i++
		}
		return size, runs
	}
	return size, []textRun{{x: alignedX(box, pad, f.width(text)*size/1000), y: baseline, text: text}}
}

// alignedX returns where a line width wide starts in box under its /Q, pad
// inside the box's edges.
func alignedX(box fieldBox, pad, width float64) float64 {
	switch box.quadding {
	case 1:
		return (box.width - width) / 2
	case 2:
		return box.width - pad - width
	}
	return pad
}

// wrapFieldText breaks text into the lines a multiline field shows: at each
// line end (CR, LF or CR LF), and between words where a line would pass
// limit, in thousandths of an em. A word wider than limit is broken between
// characters. White space ending a line is left out of it.
func wrapFieldText(text string, f *fieldFont, limit float64) []string {
	var lines []string
	for _, para := range strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text), "\n") {
		var (
			line  strings.Builder
			lineW float64
		)
		flush := func() {
			lines = append(lines, strings.TrimRight(line.String(), " "))
			line.Reset()
			lineW = 0
		}
		for _, word := range splitAfterSpaces(para) {
			bare := strings.TrimRight(word, " ")
			if line.Len() > 0 && lineW+f.width(bare) > limit {
				flush()
			}
			if line.Len() == 0 && f.width(bare) > limit {
				for _, r := range word {
					w := f.advance(r)
					if line.Len() > 0 && r != ' ' && lineW+w > limit {
						flush()
					}
					line.WriteRune(r)
					lineW += w
				}
				continue
			}
			line.WriteString(word)
			lineW += f.width(word)
		}
		flush()
	}
	return lines
}

// splitAfterSpaces splits s into words, each keeping the spaces that follow
// it.
func splitAfterSpaces(s string) []string {
	var out []string
	start := 0
	for i := 1; i < len(s); i++ {
		if s[i] != ' ' && s[i-1] == ' ' {
			out = append(out, s[start:i])
			start = i
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

// fieldTextBody writes the content that draws runs at size with f, in the
// colour colourOps sets, clipped to box less its inset, after boxOps, inside
// the /Tx marked content a viewer replaces when it edits the value (ISO
// 32000-1, 12.7.3.3). underOps paints inside the clip, under the text.
func fieldTextBody(boxOps, underOps, colourOps string, f *fieldFont, box fieldBox, size float64, runs []textRun) (string, error) {
	var b strings.Builder
	b.WriteString(boxOps)
	fmt.Fprintf(&b, "/Tx BMC\nq\n%s %s %s %s re\nW\nn\n%sBT\n%s\n%s %s Tf\n",
		formatFloat(box.inset), formatFloat(box.inset),
		formatFloat(max(box.width-2*box.inset, 0)), formatFloat(max(box.height-2*box.inset, 0)),
		underOps, colourOps, f.operand, formatFloat(size))
	x, y := 0.0, 0.0
	for _, r := range runs {
		shown, err := f.show(r.text)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "%s %s Td\n%s Tj\n", formatFloat(r.x-x), formatFloat(r.y-y), shown)
		x, y = r.x, r.y
	}
	b.WriteString("ET\nQ\nEMC\n")
	return b.String(), nil
}

// layoutBox reads the entries of the widget annotDict that lay its value
// out in a box width by height whose border is borderWidth wide: /Q, from
// the field or else the form (ISO 32000-1, Table 218 and 12.7.3.3), and the
// multiline and comb flags with /MaxLen (Table 228). A comb applies only to
// a field that is not multiline, a password or a file selection.
func layoutBox(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, catalogDict, annotDict ast.PdfDict, fieldType ast.PdfName, width, height, borderWidth, size float64) fieldBox {
	box := fieldBox{width: width, height: height, inset: max(borderWidth, 1), size: size}
	if q, ok := inheritedIntEntry(ctx, doc, alloc, annotDict, "Q"); ok {
		box.quadding = q
	} else if acroForm, err := resolveDictAllocFirst(ctx, alloc, doc, catalogDict["AcroForm"]); err == nil && acroForm != nil {
		if q, ok := intEntry(ctx, doc, acroForm["Q"]); ok {
			box.quadding = q
		}
	}
	if fieldType != "Tx" {
		return box
	}
	flags := inheritedFieldFlags(ctx, doc, alloc, annotDict)
	box.multiline = flags&textFlagMultiline != 0
	if flags&textFlagComb != 0 && flags&(textFlagMultiline|fieldFlagPassword|textFlagFileSelect) == 0 {
		if n, ok := inheritedIntEntry(ctx, doc, alloc, annotDict, "MaxLen"); ok && n > 0 {
			box.comb = n
		}
	}
	return box
}

// inheritedIntEntry reads the integer entry key of the widget annotDict or
// of the nearest ancestor field that states it (ISO 32000-1, 12.7.3.1).
func inheritedIntEntry(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, annotDict ast.PdfDict, key ast.PdfName) (int, bool) {
	obj, ok := inheritedEntry(ctx, doc, alloc, annotDict, key)
	if !ok {
		return 0, false
	}
	return intEntry(ctx, doc, obj)
}

// inheritedEntry returns the entry key of the widget annotDict or of the
// nearest ancestor field that states it (ISO 32000-1, 12.7.3.1).
func inheritedEntry(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, annotDict ast.PdfDict, key ast.PdfName) (ast.PdfObject, bool) {
	dict := annotDict
	seen := make(map[int]bool)
	for depth := 0; depth < maxFieldAncestorDepth && dict != nil; depth++ {
		if v, ok := dict[key]; ok {
			return v, true
		}
		_, parent, ok := fieldParentAllocFirst(ctx, alloc, doc, dict, seen)
		if !ok {
			break
		}
		dict = parent
	}
	return nil, false
}

// winAnsiFieldFont returns the font that draws a value WinAnsiEncoding
// expresses: fontObj, reached as resourceName, its widths read as text
// extraction reads them and its line from its descriptor (see
// [fontLineMetrics]). standard names the standard 14 font whose metrics
// stand in for a font litho cannot read.
func winAnsiFieldFont(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, fonts *textFonts, fontObj ast.PdfObject, resourceName, standard string) (*fieldFont, error) {
	var operand bytes.Buffer
	if _, err := writer.SerializeName(&operand, ast.PdfName(resourceName)); err != nil {
		return nil, fmt.Errorf("the /DA names a font with no PDF spelling: %w", err)
	}
	f := &fieldFont{
		operand: operand.String(),
		res:     ast.PdfDict{ast.PdfName(resourceName): fontObj},
		show: func(s string) (string, error) {
			encoded, ok := winAnsiEncode(s)
			if !ok {
				return "", fmt.Errorf("%w: the value is not in WinAnsiEncoding", ErrNoFontCovers)
			}
			return escapePdfString(encoded), nil
		},
	}
	var metrics *typography.Font
	dict, err := resolveDictAllocFirst(ctx, alloc, doc, fontObj)
	if err == nil && dict != nil && standard == "" {
		metrics = fonts.metrics(ctx, doc, fontObj, dict)
	}
	if standard == "" {
		standard = fieldTextHelvetica
	}
	f.advance = func(r rune) float64 {
		encoded, ok := winAnsiEncode(string(r))
		if !ok || len(encoded) != 1 {
			return helveticaEmFallback
		}
		if metrics != nil {
			if w := metrics.GlyphWidth(int(encoded[0])); w > 0 {
				return w
			}
		}
		if w, ok := typography.Standard14Width(standard, typography.Standard14CodeGlyph(standard, encoded[0])); ok {
			return w
		}
		return 0
	}
	f.lineHeight, f.descent = fontLineMetrics(ctx, doc, alloc, dict, standard)
	return f, nil
}

// fontLineMetrics returns the line of the font dict, in thousandths of an
// em: the height of the /FontBBox its descriptor states and how far its
// /Descent lies below the baseline, the bounding box's bottom when it states
// no descent (ISO 32000-1, Table 122). A font with no descriptor, a standard
// one, takes its AFM metrics ([typography.Standard14LineMetrics]); any other
// takes standard's.
func fontLineMetrics(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, dict ast.PdfDict, standard string) (lineHeight, descent float64) {
	if dict != nil {
		if desc, err := resolveDictAllocFirst(ctx, alloc, doc, dict["FontDescriptor"]); err == nil && desc != nil {
			if bbox, err := document.ResolveArray(ctx, doc, desc["FontBBox"]); err == nil && len(bbox) == 4 {
				bottom, top := document.Float(bbox[1]), document.Float(bbox[3])
				if top < bottom {
					bottom, top = top, bottom
				}
				if h := top - bottom; h > 0 && h < 10000 {
					d := -bottom
					if v, ok := document.Number(desc["Descent"]); ok && v < 0 && -v < h {
						d = -v
					}
					return h, d
				}
			}
		}
		if base, err := document.ResolveName(ctx, doc, dict["BaseFont"]); err == nil && typography.IsStandard14(string(base)) {
			standard = string(base)
		}
	}
	h, d, ok := typography.Standard14LineMetrics(standard)
	if !ok {
		h, d, _ = typography.Standard14LineMetrics(fieldTextHelvetica)
	}
	return h, d
}

// embeddedFieldFont returns the font that draws a value WinAnsiEncoding
// cannot express, a program fonts offers matched to standard ([textFonts.draw]),
// with the program's own metrics.
func embeddedFieldFont(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, fonts *textFonts, standard, text string) (*fieldFont, error) {
	drawn, err := fonts.draw(ctx, alloc, doc, TextFontRequest{StandardFont: standard, Text: text})
	if err != nil {
		return nil, err
	}
	program := drawn.font
	upem := float64(program.UnitsPerEm())
	if upem <= 0 {
		upem = 1000
	}
	f := &fieldFont{
		operand: "/" + drawn.resName,
		res:     ast.PdfDict{ast.PdfName(drawn.resName): drawn.ref},
		advance: func(r rune) float64 {
			gid, ok := program.GID(r)
			if !ok {
				return 0
			}
			w, _ := program.Width(gid)
			return float64(w) * 1000 / upem
		},
		show: func(s string) (string, error) {
			d, err := fonts.draw(ctx, alloc, doc, TextFontRequest{StandardFont: standard, Text: s})
			if err != nil {
				return "", err
			}
			return d.encoded, nil
		},
		lineHeight: (float64(program.Ascent()) - float64(program.Descent())) * 1000 / upem,
		descent:    -float64(program.Descent()) * 1000 / upem,
	}
	if f.lineHeight <= 0 {
		f.lineHeight, f.descent = fontLineMetrics(ctx, doc, alloc, nil, standard)
	}
	return f, nil
}

// lineOf returns the height in points of a line of f at size.
func (f *fieldFont) lineOf(size float64) float64 { return float64(f.lineHeight*size) / 1000 }
