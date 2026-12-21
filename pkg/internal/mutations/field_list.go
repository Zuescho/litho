package mutations

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// listSelectionColour is the fill Acrobat marks a selected list box row
// with. Not a spec value: ISO 32000-1, 12.7.4.4 leaves the look of a
// selection to the viewer.
const listSelectionColour = "0.600006 0.756866 0.854904 rg"

// choiceOption is one item of a choice field's /Opt: the export value its
// /V names and the text it shows (ISO 32000-1, Table 231).
type choiceOption struct {
	export, display string
}

// choiceOptions reads the /Opt of the field the widget annotDict belongs to:
// each item a text string, both its export value and its display text, or a
// pair of them.
func choiceOptions(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, annotDict ast.PdfDict) []choiceOption {
	obj, ok := inheritedEntry(ctx, doc, alloc, annotDict, "Opt")
	if !ok {
		return nil
	}
	arr, err := document.ResolveArray(ctx, doc, obj)
	if err != nil {
		return nil
	}
	var out []choiceOption
	for _, entry := range arr {
		res, err := document.ResolveObject(ctx, doc, entry)
		if err != nil {
			continue
		}
		switch v := res.(type) {
		case ast.PdfString:
			text := document.DecodePdfString(v)
			out = append(out, choiceOption{export: text, display: text})
		case ast.PdfArray:
			if len(v) != 2 {
				continue
			}
			export, err1 := document.ResolveString(ctx, doc, v[0])
			display, err2 := document.ResolveString(ctx, doc, v[1])
			if err1 == nil && err2 == nil {
				out = append(out, choiceOption{export: document.DecodePdfString(export), display: document.DecodePdfString(display)})
			}
		}
	}
	return out
}

// listSelection returns which of opts the list box annotDict, holding value,
// has selected: the items /I lists (ISO 32000-1, Table 231), which tell
// apart items sharing an export value, when each of them is one /V names,
// or else every item whose export value /V names.
func listSelection(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, annotDict ast.PdfDict, opts []choiceOption, value ast.PdfObject) []bool {
	var values []string
	switch v := value.(type) {
	case ast.PdfString:
		values = []string{document.DecodePdfString(v)}
	case ast.PdfArray:
		for _, item := range v {
			if s, err := document.ResolveString(ctx, doc, item); err == nil {
				values = append(values, document.DecodePdfString(s))
			}
		}
	}
	selected := make([]bool, len(opts))
	if obj, ok := inheritedEntry(ctx, doc, alloc, annotDict, "I"); ok {
		if indices, err := document.ResolveArray(ctx, doc, obj); err == nil && len(indices) > 0 {
			consistent := true
			for _, o := range indices {
				i, ok := intEntry(ctx, doc, o)
				if !ok || i < 0 || i >= len(opts) || !slices.Contains(values, opts[i].export) {
					consistent = false
					break
				}
				selected[i] = true
			}
			if consistent {
				return selected
			}
			clear(selected)
		}
	}
	for i, o := range opts {
		selected[i] = slices.Contains(values, o.export)
	}
	return selected
}

// listBoxAppearance draws a list box as Acrobat draws it: its items' display
// texts one a row from the top index /TI (ISO 32000-1, Table 231), each row
// a line of the /DA font, and each selected row filled with
// [listSelectionColour] under its text, over the box /MK paints. An auto
// size (0 Tf) draws at 12 points. Rows start at the clip's top; the text
// sits as a single-line value does, 1 point inside the clip, its baseline
// the font's descent above the row's bottom.
//
// # Corpus evidence
//
//   - pdfjs listbox_actions.pdf, evaljs.pdf, resetform.pdf, bug1675139.pdf:
//     Acrobat-written list boxes under /Helv 12 Tf set rows 13.872 apart from
//     1 point below the top, the selected row filled
//     0.600006 0.756866 0.854904 rg across the clip.
func listBoxAppearance(
	ctx context.Context,
	doc *document.Document,
	alloc *writer.ObjAllocator,
	catalogDict ast.PdfDict,
	annotDict ast.PdfDict,
	inheritedDA ast.PdfObject,
	fonts *textFonts,
	box widgetBox,
	value ast.PdfObject,
	width, height float64,
) (ast.PdfStream, bool, error) {
	opts := choiceOptions(ctx, doc, alloc, annotDict)
	if len(opts) == 0 {
		if box.ops == "" {
			return ast.PdfStream{}, false, nil
		}
		return formXObject(box.ops, nil, width, height), true, nil
	}
	fontName, size, colourOps := parseDefaultAppearance(widgetDefaultAppearance(ctx, doc, alloc, annotDict, inheritedDA))
	if colourOps == "" {
		colourOps = "0 g"
	}
	if size <= 0 {
		size = multilineAutoSize
	}
	var all strings.Builder
	for _, o := range opts {
		all.WriteString(o.display)
	}
	font, err := valueFont(ctx, doc, alloc, catalogDict, fonts, fontName, all.String())
	if err != nil {
		return ast.PdfStream{}, false, err
	}
	selected := listSelection(ctx, doc, alloc, annotDict, opts, value)
	top, _ := inheritedIntEntry(ctx, doc, alloc, annotDict, "TI")
	top = max(min(top, len(opts)-1), 0)

	layout := fieldBox{width: width, height: height, inset: max(box.border, 1), size: size}
	lead := font.lineOf(size)
	descent := float64(font.descent*size) / 1000
	var (
		under strings.Builder
		runs  []textRun
	)
	for i := top; i < len(opts); i++ {
		bottom := layout.height - layout.inset - float64(float64(i-top+1)*lead)
		if bottom+lead <= layout.inset {
			break
		}
		if selected[i] {
			if under.Len() == 0 {
				under.WriteString(listSelectionColour + "\n")
			}
			fmt.Fprintf(&under, "%s %s %s %s re\nf\n", formatFloat(layout.inset), formatFloat(bottom),
				formatFloat(max(width-2*layout.inset, 0)), formatFloat(lead))
		}
		runs = append(runs, textRun{x: layout.inset + fieldTextPadding, y: bottom + descent, text: opts[i].display})
	}
	body, err := fieldTextBody(box.ops, under.String(), colourOps, font, layout, size, runs)
	if err != nil {
		return ast.PdfStream{}, false, err
	}
	return formXObject(body, font.res, width, height), true, nil
}
