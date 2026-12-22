package remediation

import (
	"context"
	"log/slog"
	"slices"
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/graphics"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// invisibleFilter rewrites a content stream so that what paints nothing in it
// is no longer painted, and every other operation stays as it is: the
// graphics state, the path a clip is built from and the text position move as
// they did. A repair that takes away what
// made such content invisible, a constant alpha of 0 set to 1 or the optional
// content configuration removed, then shows nothing that did not show.
//
// With alpha, the paint under a constant alpha of 0, which ISO 32000-1,
// 11.3.7.2 makes paint nothing, is left out: the fill under /ca 0, the stroke
// under /CA 0 (the /ca and /CA of the graphics states gs sets, saved and
// restored by q and Q). With oc, the content optional content hides under the
// document's default configuration is left out: what a BDC tagged /OC hides
// to its EMC ([graphics.OCHides], the reading litho's renderer applies), and
// the XObjects whose /OC is off ([document.OCVisible]).
//
// What is left out, and how:
//
//   - f, F and f* become n, and so do S and s; B, B*, b and b* become the
//     half still painted (S, s, f or f*) or n. A W or W* before them clips
//     as it did, since n ends the path as the painting did (8.5.3.1).
//   - sh, an image's Do and an inline image are removed.
//   - Text under a constant alpha of 0 is shown in the rendering mode that
//     leaves out what paints nothing (3, or 7 for the clipping modes, ISO
//     32000-1, 9.3.6, Table 106), set before the show and put back after it,
//     as flattening does: the text keeps its place, and it advances the text
//     position as before.
//   - Text that optional content hides is removed where the advance of its
//     show matters to nothing visible: no shown text follows it in the same
//     line, before the next line or text object (9.4.2). ' becomes T*, and "
//     becomes its Tw, Tc and T*. A show whose advance places visible text is
//     drawn in rendering mode 3 instead, set before it and put back after.
//   - Every BDC tagged /OC, and its EMC, is removed, what it showed staying
//     (see [invisibleFilter.hiddenOps]).
//
// The paint of a knockout group is left as it is ([invisibleFilter.knockout]).
//
// What is left as it is, and counted as left: a form XObject drawn under a
// constant alpha of 0, whose content may set its own alpha, and, in a form
// before it sets its rendering mode, which it inherits from what draws it,
// text under a constant alpha of 0 and hidden text whose advance places
// visible text.
type invisibleFilter struct {
	// ctx, alloc and doc serve one walk, and the filter does not outlive
	// it.
	ctx   context.Context
	alloc *writer.ObjAllocator
	doc   *document.Document
	alpha bool
	oc    bool
	// knockout reports that the stream filtered paints elements of a
	// knockout group. The filter leaves their alphas alone: an element under
	// a constant alpha of 0 there takes away what the group painted before it
	// (ISO 32000-1, 11.4.6), and dropping it would show that again.
	knockout bool
	// removed counts the operations left out or replaced, and left those
	// that paint nothing and could not be.
	removed, left int
	// unmarked counts the streams that lost the optional content marks of
	// what they show, and marked holds the XObjects drawn that optional
	// content shows, whose /OC [stripHiddenOptionalContent] removes.
	unmarked int
	marked   map[int]ast.PdfIndirectRef
}

// paintState is what [invisibleFilter] tracks of the graphics state: whether
// fills and strokes paint nothing, and the text rendering mode, -1 when it is
// inherited and unknown.
type paintState struct {
	fill0, stroke0 bool
	tr             int
}

// opEditText is what one operation becomes in [invisibleFilter.filter]: its
// replacement, or the operation itself with text before and after it.
type opEditText struct {
	replace        string
	keep           bool
	prefix, suffix string
}

// filter returns data with what paints nothing left out, the resources its
// names resolve in being res, and whether it changed it. form tells that the
// stream is a form XObject, which inherits its graphics state.
func (f *invisibleFilter) filter(data []byte, res ast.PdfDict, form bool) ([]byte, bool) {
	ctx, doc := f.ctx, f.doc
	if res == nil || !f.mayHide(res) {
		return nil, false
	}
	ops, ranges, err := content.ParseStreamDataWithOffsets(ctx, data, content.ForRepair())
	if err != nil || len(ops) != len(ranges) {
		doc.Logger.Debug("remediation: cannot read a content stream to leave out what paints nothing", slog.Any("err", err))
		return nil, false
	}
	var active map[string]bool
	if f.oc {
		active = document.PropertiesOCs(ctx, doc, res)
	}
	hidden, markers := f.hiddenOps(ops, active)
	if slices.Contains(markers, true) {
		f.unmarked++
	}

	st := paintState{tr: 0}
	if form {
		st.tr = -1
	}
	var stack []paintState
	edits := make(map[int]opEditText)
	for i, op := range ops {
		if i%spliceCheckInterval == 0 && ctx.Err() != nil {
			return nil, false
		}
		if markers[i] {
			edits[i] = opEditText{}
			continue
		}
		switch op.Operator {
		case "q":
			stack = append(stack, st)
			continue
		case "Q":
			if n := len(stack); n > 0 {
				st, stack = stack[n-1], stack[:n-1]
			}
			continue
		case "gs":
			if len(op.Operands) == 1 {
				if name, ok := op.Operands[0].(ast.PdfName); ok {
					f.applyState(res, name, &st)
				}
			}
			continue
		case "Tr":
			st.tr = -1
			if len(op.Operands) == 1 {
				if v, ok := document.Number(op.Operands[0]); ok && v >= 0 && v <= 7 && v == float64(int(v)) {
					st.tr = int(v)
				}
			}
			continue
		}
		if hidden[i] {
			if e, ok := f.hiddenEdit(ops, hidden, i, st); ok {
				edits[i] = e
				f.removed++
			} else if paints(op.Operator) {
				f.left++
			}
			continue
		}
		if f.oc && op.Operator == "Do" {
			if ref, dict, ok := f.xobject(res, op); ok {
				if oc, has := dict["OC"]; has {
					if !document.OCVisible(ctx, doc, oc) {
						edits[i] = opEditText{}
						f.removed++
						continue
					}
					if f.marked == nil {
						f.marked = make(map[int]ast.PdfIndirectRef)
					}
					f.marked[ref.ObjectNum] = ref
				}
			}
		}
		if !f.alpha || f.knockout || (!st.fill0 && !st.stroke0) {
			continue
		}
		e, ok, left := f.alphaEdit(res, op, st)
		if ok {
			edits[i] = e
			f.removed++
		} else if left {
			f.left++
		}
	}
	if len(edits) == 0 {
		return nil, false
	}
	out := make([]byte, 0, len(data))
	last := 0
	for i := range ops {
		e, ok := edits[i]
		if !ok {
			continue
		}
		r := ranges[i]
		out = append(out, data[last:r.Start]...)
		switch {
		case e.keep:
			out = append(out, '\n')
			out = append(out, e.prefix...)
			out = append(out, data[r.Start:r.End]...)
			out = append(out, '\n')
			out = append(out, e.suffix...)
		default:
			out = append(out, '\n')
			out = append(out, e.replace...)
		}
		out = append(out, '\n')
		last = r.End
	}
	out = append(out, data[last:]...)
	return out, true
}

// mayHide reports whether res names anything the filter may find invisible:
// a graphics state with a constant alpha of 0, or optional content, in its
// /Properties or on an XObject. A stream whose resources name none paints
// nothing invisible, and is not read.
func (f *invisibleFilter) mayHide(res ast.PdfDict) bool {
	ctx, alloc, doc := f.ctx, f.alloc, f.doc
	if f.alpha {
		for _, gs := range liveDictValue(ctx, alloc, doc, res["ExtGState"]) {
			d := liveDictValue(ctx, alloc, doc, gs)
			if zeroAlpha(ctx, doc, d["ca"]) || zeroAlpha(ctx, doc, d["CA"]) {
				return true
			}
		}
	}
	if f.oc {
		if len(liveDictValue(ctx, alloc, doc, res["Properties"])) > 0 {
			return true
		}
		for _, xo := range liveDictValue(ctx, alloc, doc, res["XObject"]) {
			if _, ok := liveDictValue(ctx, alloc, doc, xo)["OC"]; ok {
				return true
			}
			if ref, isRef := xo.(ast.PdfIndirectRef); isRef {
				if s, ok := liveStream(ctx, alloc, doc, ref); ok {
					if _, ok := s.Dict["OC"]; ok {
						return true
					}
				}
			}
		}
	}
	return false
}

// zeroAlpha reports whether obj, a /ca or /CA value, is a number at or below
// 0.
func zeroAlpha(ctx context.Context, doc *document.Document, obj ast.PdfObject) bool {
	if obj == nil {
		return false
	}
	v, err := document.ResolveObject(ctx, doc, obj)
	if err != nil {
		return false
	}
	n, ok := document.Number(v)
	return ok && n <= 0
}

// applyState sets in st the constant alphas the graphics state res names
// name sets: those it states, the others staying as they were (ISO 32000-1,
// 8.4.5).
func (f *invisibleFilter) applyState(res ast.PdfDict, name ast.PdfName, st *paintState) {
	ctx, alloc, doc := f.ctx, f.alloc, f.doc
	gs := liveDictValue(ctx, alloc, doc, liveDictValue(ctx, alloc, doc, res["ExtGState"])[name])
	if gs == nil {
		return
	}
	if v, ok := gs["ca"]; ok {
		st.fill0 = zeroAlpha(ctx, doc, v)
	}
	if v, ok := gs["CA"]; ok {
		st.stroke0 = zeroAlpha(ctx, doc, v)
	}
}

// hiddenOps returns, for each operation of ops, whether optional content
// hides it, and whether it marks optional content. An operation is hidden
// when it lies in a BDC tagged /OC that active hides, or in a sequence inside
// one, to the EMC that ends it or, when none does, to the end of the stream.
// Every BDC tagged /OC, and its EMC, marks optional content: once
// /OCProperties is removed every group is on, and an expression that a group
// off made true, such as "A and not C", would then hide what it showed
// (ISO 32000-1, 8.11.2.2). A sequence it hid, emptied of what it painted,
// tells nothing either, and with it gone, what is later drawn in its place,
// such as the image flattening composites a region into, shows.
func (f *invisibleFilter) hiddenOps(ops []content.Operation, active map[string]bool) (hidden, markers []bool) {
	hidden = make([]bool, len(ops))
	markers = make([]bool, len(ops))
	if !f.oc {
		return hidden, markers
	}
	type sequence struct{ oc, hides bool }
	var open []sequence
	depth := 0
	for i, op := range ops {
		switch op.Operator {
		case "BMC":
			open = append(open, sequence{})
			continue
		case "BDC":
			var seq sequence
			if len(op.Operands) >= 2 {
				if tag, _ := op.Operands[0].(ast.PdfName); tag == "OC" {
					seq = sequence{oc: true, hides: graphics.OCHides(active, op.Operands[1])}
				}
			}
			open = append(open, seq)
			if seq.hides {
				depth++
			}
			markers[i] = seq.oc
			continue
		case "EMC":
			if n := len(open); n > 0 {
				if open[n-1].hides {
					depth--
				}
				markers[i] = open[n-1].oc
				open = open[:n-1]
			}
			continue
		}
		hidden[i] = depth > 0
	}
	return hidden, markers
}

// paints reports whether operator paints: a path, a shading, an XObject, an
// inline image or text.
func paints(operator string) bool {
	switch operator {
	case "f", "F", "f*", "S", "s", "B", "B*", "b", "b*", "sh", "Do", "BI", "Tj", "TJ", "'", "\"":
		return true
	}
	return false
}

// hiddenEdit returns what the hidden operation ops[i], run in st, becomes,
// and false when it stays: an operation that paints nothing, or a show whose
// advance places visible text in a rendering mode it inherits.
func (f *invisibleFilter) hiddenEdit(ops []content.Operation, hidden []bool, i int, st paintState) (opEditText, bool) {
	op := ops[i]
	switch op.Operator {
	case "f", "F", "f*", "S", "s", "B", "B*", "b", "b*":
		return opEditText{replace: "n"}, true
	case "sh", "Do", "BI":
		return opEditText{}, true
	case "'":
		return opEditText{replace: "T*"}, true
	case "\"":
		if len(op.Operands) != 3 {
			return opEditText{}, false
		}
		aw, ok1 := document.Number(op.Operands[0])
		ac, ok2 := document.Number(op.Operands[1])
		if !ok1 || !ok2 {
			return opEditText{}, false
		}
		return opEditText{replace: number(aw) + " Tw " + number(ac) + " Tc T*"}, true
	case "Tj", "TJ":
		if !advanceMatters(ops, hidden, i) {
			return opEditText{}, true
		}
		if st.tr < 0 {
			return opEditText{}, false
		}
		// Mode 3 adds nothing to the clipping path either, as the hidden
		// show added nothing (8.11.3.3).
		return opEditText{keep: true, prefix: "3 Tr", suffix: strconv.Itoa(st.tr) + " Tr"}, true
	}
	return opEditText{}, false
}

// advanceMatters reports whether a show that is not hidden follows ops[i] in
// the same line: the advance of the show at i places it (ISO 32000-1, 9.4.4).
// A line operator, a show that starts a new line, or the end of the text
// object places what follows anew.
func advanceMatters(ops []content.Operation, hidden []bool, i int) bool {
	for j := i + 1; j < len(ops); j++ {
		switch ops[j].Operator {
		case "Td", "TD", "Tm", "T*", "'", "\"", "ET", "BT":
			return false
		case "Tj", "TJ":
			if !hidden[j] {
				return true
			}
		}
	}
	return false
}

// xobject returns the object and the dictionary of the XObject the Do op
// draws. An XObject /OC optional content hides is not drawn (ISO 32000-1,
// 8.11.3.3).
func (f *invisibleFilter) xobject(res ast.PdfDict, op content.Operation) (ast.PdfIndirectRef, ast.PdfDict, bool) {
	if len(op.Operands) != 1 {
		return ast.PdfIndirectRef{}, nil, false
	}
	name, ok := op.Operands[0].(ast.PdfName)
	if !ok {
		return ast.PdfIndirectRef{}, nil, false
	}
	entry, ok := liveDictValue(f.ctx, f.alloc, f.doc, res["XObject"])[name]
	if !ok {
		return ast.PdfIndirectRef{}, nil, false
	}
	ref, isRef := entry.(ast.PdfIndirectRef)
	if !isRef {
		return ast.PdfIndirectRef{}, nil, false
	}
	s, ok := liveStream(f.ctx, f.alloc, f.doc, ref)
	return ref, s.Dict, ok
}

// alphaEdit returns what op, painting under st where a constant alpha is 0,
// becomes; false when it stays, and left when it paints something of
// nothing that could not be left out.
func (f *invisibleFilter) alphaEdit(res ast.PdfDict, op content.Operation, st paintState) (e opEditText, ok, left bool) {
	switch op.Operator {
	case "f", "F", "f*":
		return opEditText{replace: "n"}, st.fill0, false
	case "S", "s":
		return opEditText{replace: "n"}, st.stroke0, false
	case "B", "B*", "b", "b*":
		switch {
		case st.fill0 && st.stroke0:
			return opEditText{replace: "n"}, true, false
		case st.fill0:
			stroke := "S"
			if op.Operator == "b" || op.Operator == "b*" {
				stroke = "s"
			}
			return opEditText{replace: stroke}, true, false
		default:
			fill := "f"
			if op.Operator == "B*" || op.Operator == "b*" {
				fill = "f*"
			}
			return opEditText{replace: fill}, true, false
		}
	case "sh", "BI":
		return opEditText{}, st.fill0, false
	case "Do":
		_, dict, found := f.xobject(res, op)
		if !found {
			return opEditText{}, false, false
		}
		if subtype, _ := document.ResolveName(f.ctx, f.doc, dict["Subtype"]); subtype == "Image" {
			return opEditText{}, st.fill0, false
		}
		// A form's content may set its own alpha.
		return opEditText{}, false, true
	case "Tj", "TJ", "'", "\"":
		if st.tr < 0 {
			return opEditText{}, false, true
		}
		fill, stroke := textPaints(st.tr)
		visFill, visStroke := fill && !st.fill0, stroke && !st.stroke0
		if visFill == fill && visStroke == stroke {
			return opEditText{}, false, false
		}
		next := 3
		switch {
		case visFill && visStroke:
			next = 2
		case visFill:
			next = 0
		case visStroke:
			next = 1
		}
		if st.tr >= 4 {
			next += 4
		}
		return opEditText{keep: true, prefix: strconv.Itoa(next) + " Tr", suffix: strconv.Itoa(st.tr) + " Tr"}, true, false
	}
	return opEditText{}, false, false
}

// textPaints reports whether the text rendering mode tr fills and strokes
// glyphs (ISO 32000-1, 9.3.6, Table 106).
func textPaints(tr int) (fill, stroke bool) {
	switch tr {
	case 0, 4:
		return true, false
	case 1, 5:
		return false, true
	case 2, 6:
		return true, true
	}
	return false, false
}

// number writes v as a content-stream number.
func number(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// StripHiddenOptionalContent leaves out of every page of doc what optional
// content hides under its default configuration, queuing the edits on alloc
// ([stripHiddenOptionalContent]), and returns what it did for the report. A
// PDF/A-1 remediation runs it before flattening, which composites what a
// region shows into an image drawn where the region began: drawn inside a
// sequence optional content hides, that image would be left out with it. ok
// is false, and nothing queued, when what it hides cannot all be left out.
func StripHiddenOptionalContent(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) (lines []string, ok bool, err error) {
	return stripHiddenOptionalContent(ctx, alloc, doc)
}

// filterInvisible runs f over every content stream the pages of f's document
// draw ([contentStreamWalk]) and returns how many it rewrote.
func filterInvisible(f *invisibleFilter, fixer string) (int, error) {
	w := &contentStreamWalk{alloc: f.alloc, doc: f.doc, fixer: fixer, visited: make(map[int]bool)}
	w.resRepair = func(_ context.Context, data []byte, res *resourceEdit) ([]byte, func()) {
		f.knockout = w.knockout
		out, changed := f.filter(data, res.resources(f.ctx), w.form)
		if !changed {
			return nil, nil
		}
		return out, func() {}
	}
	return w.run(f.ctx)
}

// DropInvisiblePaint leaves out, in every content stream the pages of doc
// draw, the paint under a constant alpha of 0 ([invisibleFilter]), queuing
// the rewritten streams on alloc, and returns how many operations it left out
// or redrew invisible. A PDF/A-1 remediation runs it before it flattens and
// sets opaque the transparency ISO 19005-1, 6.4 forbids: set to 1, that alpha
// would paint what the page never showed, and flattened, the composite would
// redraw what lies under it. What it leaves, the transparency fixer sets
// opaque and reports.
func DropInvisiblePaint(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) (int, error) {
	f := &invisibleFilter{ctx: ctx, alloc: alloc, doc: doc, alpha: true}
	if _, err := filterInvisible(f, "invisible-paint"); err != nil {
		return 0, err
	}
	return f.removed, nil
}
