package remediation

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// invisibleRenderingMode is PDF text rendering mode 3 ("Neither fill nor
// stroke text (invisible)", ISO 32000-1, 9.3.6, Table 106).
const invisibleRenderingMode = 3

// maxUnsafeResourceDepth caps recursion inside [cffNotdefWalk.markResourceTreeUnsafe]
// when poisoning nested resource dictionaries. Anti-DoS guard, not
// spec-mandated: real PDF resource hierarchies (pages, Form XObjects,
// patterns, Type 3 fonts, soft masks) nest fewer than 10 levels deep.
// Exceeding 64 levels sets abortAll so the fixer fails closed and mutates no
// font.
const maxUnsafeResourceDepth = 64

// maxNotdefStreamWalks caps total child, Type 3, and appearance stream walks
// across one document. Anti-DoS guard, not spec-mandated: real documents with
// hundreds of pages and forms stay well below 10,000 walks, while a crafted
// resourceless DAG could otherwise trigger exponential re-walks. Exceeding the
// cap sets abortAll so the fixer fails closed.
const maxNotdefStreamWalks = 10_000

// maxNotdefAppearanceStates caps the appearance states walked for one
// annotation /AP entry (/N, /R, or /D). Anti-DoS guard matching compliance's
// maxAppearanceStateFonts: real widget annotations define a small set of
// states (such as On/Off), never more than 256. Exceeding the cap sets
// abortAll so the fixer fails closed.
const maxNotdefAppearanceStates = 256

// maxAcroFormFieldDepth caps recursion through /AcroForm /Fields and /Kids.
// Anti-DoS guard, not spec-mandated: real AcroForm field trees nest fewer than
// 10 levels deep. Exceeding 64 sets abortAll so the fixer fails closed.
const maxAcroFormFieldDepth = 64

// maxSharingASTDepth caps direct container nesting while sweeping every live
// indirect object for /FontFile3 sharing. Anti-DoS guard, not spec-mandated:
// real PDF object graphs rarely nest direct containers past 10 levels.
// Exceeding 64 fails closed by clearing all candidate groups.
const maxSharingASTDepth = 64

// streamVisit keys a content stream visit by object number, starting rendering
// mode (3 Tr vs visible), effective resource chain, and any inherited Tf font.
type streamVisit struct {
	objNum       int
	modeIs3      bool
	resKey       string
	inheritedKey string
}

// resFrame pairs one /Resources dictionary with its owner and a canonical key
// identifying that resource frame inside an inheritance chain.
type resFrame struct {
	res   ast.PdfDict
	owner resourcesOwner
	key   string
}

// inheritedFontRef carries the resolved Tf font active at a Do operator into
// the invoked Form XObject (ISO 32000-1, 8.10.1 and 9.3.1).
type inheritedFontRef struct {
	entry ast.PdfObject
	owner resourcesOwner
	name  ast.PdfName
	key   string
}

// trState is the text font and rendering mode tracked through one stream.
type trState struct {
	font     string
	mode     int
	hasOwnTf bool
}

// shownType0Font records every string shown through one Type0 font dictionary
// (indirect when objNum > 0, inline when objNum == 0) and whether any show
// operator drew it visibly (rendering mode != 3).
type shownType0Font struct {
	objNum     int
	inlinePath string
	dict       ast.PdfDict
	shown      []ast.PdfString
	shownAt    map[ast.PdfString]bool
	visible    bool
}

// type0Chain holds the resolved chain from a Type0 font down to its bare CFF
// /FontFile3 stream (/Subtype /CIDFontType0C).
type type0Chain struct {
	cidFont   ast.PdfDict
	cidRef    ast.PdfIndirectRef
	fd        ast.PdfDict
	fdRef     ast.PdfIndirectRef
	ff3Ref    ast.PdfIndirectRef
	ff3Stream ast.PdfStream
}

// ff3Member pairs one proven invisible-only Type0 font with its resolved chain.
type ff3Member struct {
	font  *shownType0Font
	chain type0Chain
}

// ff3Group gathers every invisible-only Type0 font that shares one /FontFile3
// stream object.
type ff3Group struct {
	stream  ast.PdfStream
	members []ff3Member
}

// cffNotdefWalk proves whole-document invisibility for Type0 fonts, failing
// closed on any undecodable, incomplete, unparseable, glued-operator, or
// depth-capped content stream, on /AcroForm /DR and /Fields, on ExtGState
// /Font and /SMask /G, and on any resource or stream budget overflow.
type cffNotdefWalk struct {
	alloc *writer.ObjAllocator
	doc   *document.Document

	visited       map[streamVisit]bool
	callStack     map[int]bool
	unsafeVisited map[int]bool
	streamWalks   int
	abortAll      bool

	indirectFonts map[int]*shownType0Font
	inlineByKey   map[string]*shownType0Font
	inlineOrder   []*shownType0Font

	unsafeFonts map[int]bool
	unsafeFF3   map[int]bool
}

// newCFFNotdefWalk initializes a document-wide visibility walker.
func newCFFNotdefWalk(alloc *writer.ObjAllocator, doc *document.Document) *cffNotdefWalk {
	return &cffNotdefWalk{
		alloc:         alloc,
		doc:           doc,
		visited:       make(map[streamVisit]bool),
		callStack:     make(map[int]bool),
		unsafeVisited: make(map[int]bool),
		indirectFonts: make(map[int]*shownType0Font),
		inlineByKey:   make(map[string]*shownType0Font),
		unsafeFonts:   make(map[int]bool),
		unsafeFF3:     make(map[int]bool),
	}
}

// consumeWalkBudget increments the total stream walk counter and aborts the
// entire fixer (fail closed) once [maxNotdefStreamWalks] is exceeded.
func (w *cffNotdefWalk) consumeWalkBudget() bool {
	w.streamWalks++
	if w.streamWalks > maxNotdefStreamWalks {
		if !w.abortAll {
			w.doc.Logger.Debug("remediation: invisible-cff-notdef: stream walk budget exceeded, aborting",
				slog.Int("walks", w.streamWalks))
			w.abortAll = true
		}
		return false
	}
	return true
}

// pushResFrame prepends res onto chain when res is non-nil; otherwise it
// returns chain unchanged so lookups inherit from the enclosing scope.
func pushResFrame(chain []resFrame, res ast.PdfDict, owner resourcesOwner, key string) []resFrame {
	if res == nil {
		return chain
	}
	next := make([]resFrame, 0, len(chain)+1)
	next = append(next, resFrame{res: res, owner: owner, key: key})
	next = append(next, chain...)
	return next
}

// chainKey builds a canonical key for a resource inheritance chain. Returns
// "" when any frame has no stable key, signaling callers to skip memoization.
func chainKey(chain []resFrame) string {
	if len(chain) == 0 {
		return "none"
	}
	var b strings.Builder
	for i, f := range chain {
		if f.key == "" {
			return ""
		}
		if i > 0 {
			b.WriteByte('|')
		}
		b.WriteString(f.key)
	}
	return b.String()
}

// resFrameKey computes a stable key for one resource dictionary frame.
func resFrameKey(ownerDict ast.PdfDict, owner resourcesOwner) string {
	if ownerDict != nil {
		if resRef, ok := ownerDict["Resources"].(ast.PdfIndirectRef); ok && resRef.ObjectNum > 0 {
			return fmt.Sprintf("R%d", resRef.ObjectNum)
		}
	}
	k := owner.key()
	if k == "O0" {
		return ""
	}
	return k
}

// lookupResource searches chain from innermost to outermost /Resources
// dictionary for cat[name], supporting partial /Resources inheritance across
// Form XObjects, tiling patterns, and Type 3 glyph procedures.
func (w *cffNotdefWalk) lookupResource(ctx context.Context, chain []resFrame, cat, name ast.PdfName) (ast.PdfObject, resourcesOwner, bool) {
	for _, f := range chain {
		catDict := liveDictValue(ctx, w.alloc, w.doc, f.res[cat])
		if entry, ok := catDict[name]; ok {
			return entry, f.owner, true
		}
	}
	return nil, resourcesOwner{}, false
}

// markChainUnsafe poisons every /Resources frame in chain, starting each
// unsafe walk at depth 0 so caller form depth never truncates poisoning.
func (w *cffNotdefWalk) markChainUnsafe(ctx context.Context, chain []resFrame) {
	for _, f := range chain {
		w.markResourceTreeUnsafe(ctx, f.res, 0)
	}
}

// walkOps scans one content stream starting in initialMode, recording every
// Type0 font show and descending into Form XObjects, tiling patterns, soft
// masks, and Type 3 glyph procedures.
func (w *cffNotdefWalk) walkOps(ctx context.Context, ops []content.Operation, resChain []resFrame, inherited *inheritedFontRef, initialMode, depth int) {
	if ctx.Err() != nil || w.abortAll {
		return
	}

	cur := trState{mode: initialMode}
	var saved []trState

	type type3Call struct {
		entry ast.PdfObject
		modes [2]bool
	}
	var type3Shown map[string]*type3Call

	recordType3 := func(key string, entry ast.PdfObject, isVisible bool) {
		if type3Shown == nil {
			type3Shown = make(map[string]*type3Call)
		}
		c := type3Shown[key]
		if c == nil {
			c = &type3Call{entry: entry}
			type3Shown[key] = c
		}
		if isVisible {
			c.modes[0] = true
		} else {
			c.modes[1] = true
		}
	}

	resolveCurrentFont := func() (entry ast.PdfObject, owner resourcesOwner, name ast.PdfName, ok bool) {
		if cur.font != "" {
			name = ast.PdfName(cur.font)
			entry, owner, ok = w.lookupResource(ctx, resChain, "Font", name)
			return entry, owner, name, ok
		}
		if !cur.hasOwnTf && inherited != nil {
			return inherited.entry, inherited.owner, inherited.name, true
		}
		return nil, resourcesOwner{}, "", false
	}

	for i, op := range ops {
		if i%500 == 0 && ctx.Err() != nil {
			return
		}
		if w.abortAll {
			return
		}
		switch op.Operator {
		case "q":
			saved = append(saved, cur)
		case "Q":
			if n := len(saved); n > 0 {
				cur = saved[n-1]
				saved = saved[:n-1]
			}
		case "Tf":
			cur.hasOwnTf = true
			if len(op.Operands) >= 2 {
				if name, ok := op.Operands[len(op.Operands)-2].(ast.PdfName); ok {
					cur.font = string(name)
					continue
				}
			}
			// Malformed Tf: clear the active font and fail closed on the
			// active resource chain so subsequent shows cannot be misclassified.
			cur.font = ""
			w.markChainUnsafe(ctx, resChain)
		case "Tr":
			// ISO 32000-1, 9.3.6: fail closed to visible mode 0 unless the
			// top operand is numerically equal to 3.
			cur.mode = 0
			if len(op.Operands) >= 1 {
				if mode, ok := document.Number(op.Operands[len(op.Operands)-1]); ok && mode == invisibleRenderingMode {
					cur.mode = invisibleRenderingMode
				}
			}
		case "gs":
			// ISO 32000-1, 8.4.5, Table 58: ExtGState /Font selects a font
			// without Tf, and /SMask /G paints a transparency group Form
			// XObject in mode 0 (11.6.5.2, Table 144).
			if name, ok := lastName(op); ok {
				if gsObj, _, found := w.lookupResource(ctx, resChain, "ExtGState", name); found {
					if gs := liveDictValue(ctx, w.alloc, w.doc, gsObj); gs != nil {
						if fObj, hasFont := gs["Font"]; hasFont && !isNullOrNilObj(fObj) {
							liveFObj, ferr := resolveLiveObject(ctx, w.alloc, w.doc, fObj)
							if ferr != nil {
								w.doc.Logger.Debug("remediation: invisible-cff-notdef: failing closed on unreadable ExtGState /Font",
									slog.String("gs", string(name)), slog.Any("err", ferr))
								w.markChainUnsafe(ctx, resChain)
								cur.font = ""
								cur.hasOwnTf = true
							} else if !isNullOrNilObj(liveFObj) {
								if fArr := liveArray(ctx, w.alloc, w.doc, liveFObj); len(fArr) >= 1 {
									if w.markFontAndType3Unsafe(ctx, fArr[0], 0) {
										// A Type 3 font without its own /Resources
										// inherits resChain when its /CharProcs run.
										w.markChainUnsafe(ctx, resChain)
									}
								} else {
									w.markChainUnsafe(ctx, resChain)
								}
								cur.font = ""
								cur.hasOwnTf = true
							}
						}
						if smask := liveDictValue(ctx, w.alloc, w.doc, gs["SMask"]); smask != nil {
							if gObj, hasG := smask["G"]; hasG && !isNullOrNilObj(gObj) {
								w.walkChildStream(ctx, gObj, anyStream, resChain, nil, 0, depth)
							}
						}
					}
				}
			}
		case "Tj", "TJ", "'", "\"":
			entry, owner, fontName, found := resolveCurrentFont()
			if !found {
				continue
			}
			isVisible := cur.mode != invisibleRenderingMode
			strs := shownStringsOf(op)
			isType3 := w.recordFontShow(ctx, owner, fontName, entry, strs, isVisible)
			if isType3 {
				key := fontEntryKey(ctx, w.alloc, w.doc, owner, fontName, entry)
				if key == "" {
					key = fmt.Sprintf("T3:%d:%s", len(type3Shown), string(fontName))
				}
				recordType3(key, entry, isVisible)
			}
		case "Do":
			if name, ok := lastName(op); ok {
				if xObj, _, found := w.lookupResource(ctx, resChain, "XObject", name); found {
					// ISO 32000-1, 8.10.1 and 9.3.1: a Form XObject inherits
					// both the rendering mode and the active Tf font.
					var childInh *inheritedFontRef
					if fEntry, fOwner, fName, hasF := resolveCurrentFont(); hasF {
						childInh = &inheritedFontRef{
							entry: fEntry,
							owner: fOwner,
							name:  fName,
							key:   fontEntryKey(ctx, w.alloc, w.doc, fOwner, fName, fEntry),
						}
					}
					w.walkChildStream(ctx, xObj, isFormXObject, resChain, childInh, cur.mode, depth)
				}
			}
		case "scn", "SCN":
			if name, ok := lastName(op); ok {
				if patObj, _, found := w.lookupResource(ctx, resChain, "Pattern", name); found {
					// ISO 32000-1, 8.7.2: a tiling pattern cell executes in the
					// initial graphics state of its parent page (mode 0, no Tf).
					w.walkChildStream(ctx, patObj, isTilingPattern, resChain, nil, 0, depth)
				}
			}
		default:
			if isUnsafeUnknownOperator(op.Operator) {
				w.doc.Logger.Debug("remediation: invisible-cff-notdef: failing closed on glued operator",
					slog.String("operator", op.Operator))
				w.markChainUnsafe(ctx, resChain)
			}
		}
	}

	for _, key := range slices.Sorted(maps.Keys(type3Shown)) {
		if w.abortAll {
			return
		}
		call := type3Shown[key]
		if call.modes[0] {
			w.walkType3(ctx, call.entry, resChain, 0, depth)
		}
		if call.modes[1] {
			w.walkType3(ctx, call.entry, resChain, invisibleRenderingMode, depth)
		}
	}
}

// isUnsafeUnknownOperator reports whether unknown content-stream keyword op
// could be split by a lenient parser into glued operators or a state/drawing
// operator glued to a numeric token (such as "0Tr" or "BT0Tr").
func isUnsafeUnknownOperator(op string) bool {
	if content.IsOperator(op) {
		return false
	}
	if content.GluedOperators(op) != nil {
		return true
	}
	parts := strings.FieldsFunc(op, func(r rune) bool {
		return (r >= '0' && r <= '9') || r == '+' || r == '-' || r == '.'
	})
	for _, part := range parts {
		if part == op {
			continue
		}
		switch part {
		case "q", "Q", "Tr", "Tf", "Do", "gs", "scn", "SCN", "Tj", "TJ", "'", "\"":
			return true
		}
		if content.GluedOperators(part) != nil {
			return true
		}
	}
	return false
}

// anyStream accepts any stream dictionary; used for /ExtGState /SMask /G
// transparency groups so a stream missing /Subtype /Form is still walked.
func anyStream(_ context.Context, _ *document.Document, _ ast.PdfDict) bool {
	return true
}

// fontEntryKey returns a stable key identifying a resolved font entry for
// memoization and Type 3 deduplication, or "" when unkeyable.
func fontEntryKey(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, owner resourcesOwner, name ast.PdfName, entry ast.PdfObject) string {
	if ref, ok := entry.(ast.PdfIndirectRef); ok && ref.ObjectNum > 0 {
		return fmt.Sprintf("F%d", ref.ObjectNum)
	}
	return inlineFontPath(ctx, alloc, doc, inlineFontSite{owner: owner, name: name})
}

// recordFontShow records strs and visibility for one font shown by a text
// operator, returning true when the font's /Subtype is Type3.
func (w *cffNotdefWalk) recordFontShow(ctx context.Context, owner resourcesOwner, name ast.PdfName, entry ast.PdfObject, strs []ast.PdfString, isVisible bool) bool {
	if ref, isRef := entry.(ast.PdfIndirectRef); isRef && ref.ObjectNum > 0 {
		dict := resolveFromAllocOrDoc(ctx, w.alloc, w.doc, ref)
		if dict == nil {
			if isVisible {
				w.unsafeFonts[ref.ObjectNum] = true
			}
			return false
		}
		sub, _ := document.ResolveName(ctx, w.doc, dict["Subtype"])
		if sub == "Type3" {
			return true
		}
		if isVisible {
			w.unsafeFonts[ref.ObjectNum] = true
			w.markFontUnsafe(ctx, entry)
		}
		if sub != "Type0" {
			return false
		}
		f := w.indirectFonts[ref.ObjectNum]
		if f == nil {
			f = &shownType0Font{objNum: ref.ObjectNum, dict: dict, shownAt: make(map[ast.PdfString]bool)}
			w.indirectFonts[ref.ObjectNum] = f
		}
		if isVisible {
			f.visible = true
		}
		appendDistinctStrings(f, strs)
		return false
	}

	dict, ok := entry.(ast.PdfDict)
	if !ok {
		return false
	}
	sub, _ := document.ResolveName(ctx, w.doc, dict["Subtype"])
	if sub == "Type3" {
		return true
	}
	if isVisible {
		w.markFontUnsafe(ctx, dict)
	}
	if sub != "Type0" {
		return false
	}
	site := inlineFontSite{owner: owner, name: name}
	path := inlineFontPath(ctx, w.alloc, w.doc, site)
	key := path
	if key == "" {
		key = fmt.Sprintf("?%d", len(w.inlineOrder))
	}
	f := w.inlineByKey[key]
	if f == nil {
		f = &shownType0Font{inlinePath: path, dict: dict, shownAt: make(map[ast.PdfString]bool)}
		w.inlineByKey[key] = f
		w.inlineOrder = append(w.inlineOrder, f)
	}
	if isVisible {
		f.visible = true
	}
	appendDistinctStrings(f, strs)
	return false
}

// walkChildStream walks a Form XObject, soft-mask group, or tiling pattern
// stream in mode, failing closed on depth limit, cycles, incomplete decodes,
// parse errors, or stream-walk budget exhaustion.
func (w *cffNotdefWalk) walkChildStream(ctx context.Context, entry ast.PdfObject, keep func(context.Context, *document.Document, ast.PdfDict) bool, parentChain []resFrame, inherited *inheritedFontRef, mode, depth int) {
	if entry == nil || ctx.Err() != nil || w.abortAll {
		return
	}
	ref, _ := entry.(ast.PdfIndirectRef)
	stream, ok := liveStreamObject(ctx, w.alloc, w.doc, entry)
	if !ok || !keep(ctx, w.doc, stream.Dict) {
		return
	}

	ownRes := liveDictValue(ctx, w.alloc, w.doc, stream.Dict["Resources"])
	childOwner := resourcesOwner{ref: ref, stream: true}
	childChain := pushResFrame(parentChain, ownRes, childOwner, resFrameKey(stream.Dict, childOwner))

	if depth >= w.doc.Limits().MaxFormDepth {
		w.doc.Logger.Debug("remediation: invisible-cff-notdef: failing closed on form nesting limit",
			slog.Int("obj", ref.ObjectNum), slog.Int("depth", depth))
		w.markChainUnsafe(ctx, childChain)
		return
	}

	if ref.ObjectNum > 0 {
		if w.callStack[ref.ObjectNum] {
			w.doc.Logger.Debug("remediation: invisible-cff-notdef: failing closed on cyclic child stream",
				slog.Int("obj", ref.ObjectNum))
			w.markChainUnsafe(ctx, childChain)
			return
		}
		if rKey := chainKey(childChain); rKey != "" && (inherited == nil || inherited.key != "") {
			inhKey := ""
			if inherited != nil {
				inhKey = inherited.key
			}
			visit := streamVisit{
				objNum:       ref.ObjectNum,
				modeIs3:      mode == invisibleRenderingMode,
				resKey:       rKey,
				inheritedKey: inhKey,
			}
			if w.visited[visit] {
				return
			}
			w.visited[visit] = true
		}
		w.callStack[ref.ObjectNum] = true
		defer delete(w.callStack, ref.ObjectNum)
	}

	if !w.consumeWalkBudget() {
		return
	}

	data, err := decodeCompleteStream(ctx, w.doc, stream)
	if err != nil {
		w.doc.Logger.Debug("remediation: invisible-cff-notdef: failing closed on unreadable child stream",
			slog.Int("obj", ref.ObjectNum), slog.Any("err", err))
		w.markChainUnsafe(ctx, childChain)
		return
	}
	ops, err := content.ParseStreamData(ctx, data, content.ForRepair())
	if err != nil {
		w.doc.Logger.Debug("remediation: invisible-cff-notdef: failing closed on unparseable child stream",
			slog.Int("obj", ref.ObjectNum), slog.Any("err", err))
		w.markChainUnsafe(ctx, childChain)
		return
	}
	w.walkOps(ctx, ops, childChain, inherited, mode, depth+1)
}

// walkType3 walks every glyph procedure in a shown Type 3 font's /CharProcs in
// the rendering mode in which the Type 3 font was shown.
func (w *cffNotdefWalk) walkType3(ctx context.Context, entry ast.PdfObject, parentChain []resFrame, mode, depth int) {
	if entry == nil || ctx.Err() != nil || w.abortAll {
		return
	}
	font := liveDictValue(ctx, w.alloc, w.doc, entry)
	if font == nil {
		return
	}
	if sub, _ := document.ResolveName(ctx, w.doc, font["Subtype"]); sub != "Type3" {
		return
	}

	ownRes := liveDictValue(ctx, w.alloc, w.doc, font["Resources"])
	var t3Owner resourcesOwner
	if ref, ok := entry.(ast.PdfIndirectRef); ok {
		t3Owner.ref = ref
	}
	t3Chain := pushResFrame(parentChain, ownRes, t3Owner, resFrameKey(font, t3Owner))

	if depth >= w.doc.Limits().MaxFormDepth {
		w.doc.Logger.Debug("remediation: invisible-cff-notdef: failing closed on Type 3 nesting limit",
			slog.Int("obj", t3Owner.ref.ObjectNum), slog.Int("depth", depth))
		w.markChainUnsafe(ctx, t3Chain)
		return
	}

	procs := liveDictValue(ctx, w.alloc, w.doc, font["CharProcs"])
	for _, glyph := range slices.Sorted(maps.Keys(procs)) {
		if ctx.Err() != nil || w.abortAll {
			return
		}
		procObj := procs[glyph]
		ref, _ := procObj.(ast.PdfIndirectRef)
		stream, ok := liveStreamObject(ctx, w.alloc, w.doc, procObj)
		if !ok {
			w.doc.Logger.Debug("remediation: invisible-cff-notdef: failing closed on non-stream Type 3 CharProc",
				slog.String("glyph", string(glyph)))
			w.markChainUnsafe(ctx, t3Chain)
			continue
		}
		procOwner := resourcesOwner{ref: ref, stream: true}
		procOwnRes := liveDictValue(ctx, w.alloc, w.doc, stream.Dict["Resources"])
		procChain := pushResFrame(t3Chain, procOwnRes, procOwner, resFrameKey(stream.Dict, procOwner))

		if ref.ObjectNum > 0 {
			if w.callStack[ref.ObjectNum] {
				w.doc.Logger.Debug("remediation: invisible-cff-notdef: failing closed on cyclic Type 3 CharProc",
					slog.Int("obj", ref.ObjectNum))
				w.markChainUnsafe(ctx, procChain)
				continue
			}
			if rKey := chainKey(procChain); rKey != "" {
				visit := streamVisit{objNum: ref.ObjectNum, modeIs3: mode == invisibleRenderingMode, resKey: rKey}
				if w.visited[visit] {
					continue
				}
				w.visited[visit] = true
			}
		}
		if !w.consumeWalkBudget() {
			return
		}
		data, err := decodeCompleteStream(ctx, w.doc, stream)
		if err != nil {
			w.doc.Logger.Debug("remediation: invisible-cff-notdef: failing closed on unreadable Type 3 CharProc",
				slog.Int("obj", ref.ObjectNum), slog.Any("err", err))
			w.markChainUnsafe(ctx, procChain)
			continue
		}
		ops, err := content.ParseStreamData(ctx, data, content.ForRepair())
		if err != nil {
			w.doc.Logger.Debug("remediation: invisible-cff-notdef: failing closed on unparseable Type 3 CharProc",
				slog.Int("obj", ref.ObjectNum), slog.Any("err", err))
			w.markChainUnsafe(ctx, procChain)
			continue
		}
		if ref.ObjectNum > 0 {
			w.callStack[ref.ObjectNum] = true
		}
		w.walkOps(ctx, ops, procChain, nil, mode, depth+1)
		if ref.ObjectNum > 0 {
			delete(w.callStack, ref.ObjectNum)
		}
	}
}

// walkAnnotations walks every appearance stream (/AP /N, /R, /D) of every
// annotation on pageDict in visible rendering mode (mode 0), and marks any
// annotation-level /DR unsafe.
func (w *cffNotdefWalk) walkAnnotations(ctx context.Context, pageDict ast.PdfDict) {
	for _, annotObj := range liveArray(ctx, w.alloc, w.doc, pageDict["Annots"]) {
		if ctx.Err() != nil || w.abortAll {
			return
		}
		annot := liveAnnotation(ctx, w.alloc, w.doc, annotObj)
		if annot == nil {
			continue
		}
		w.walkAnnotDict(ctx, annot)
	}
}

// walkAnnotDict marks any /DR on annot unsafe and walks all /AP appearance
// streams in visible rendering mode (mode 0).
func (w *cffNotdefWalk) walkAnnotDict(ctx context.Context, annot ast.PdfDict) {
	if dr := liveDictValue(ctx, w.alloc, w.doc, annot["DR"]); dr != nil {
		w.markResourceTreeUnsafe(ctx, dr, 0)
	}
	ap := liveDictValue(ctx, w.alloc, w.doc, annot["AP"])
	for _, key := range []ast.PdfName{"N", "R", "D"} {
		if ctx.Err() != nil || w.abortAll {
			return
		}
		entry, ok := ap[key]
		if !ok {
			continue
		}
		streams := appearanceStreams(ctx, w.alloc, w.doc, entry)
		if len(streams) > maxNotdefAppearanceStates {
			w.doc.Logger.Debug("remediation: invisible-cff-notdef: annotation /AP state count exceeded cap, aborting",
				slog.String("entry", string(key)), slog.Int("states", len(streams)))
			w.abortAll = true
			return
		}
		for _, streamObj := range streams {
			w.walkAppearance(ctx, streamObj)
		}
	}
}

// walkAppearance walks one annotation appearance stream starting at mode 0.
func (w *cffNotdefWalk) walkAppearance(ctx context.Context, streamObj ast.PdfObject) {
	if streamObj == nil || ctx.Err() != nil || w.abortAll {
		return
	}
	ref, _ := streamObj.(ast.PdfIndirectRef)
	stream, ok := liveStreamObject(ctx, w.alloc, w.doc, streamObj)
	if !ok {
		return
	}
	apOwner := resourcesOwner{ref: ref, stream: true}
	apRes := liveDictValue(ctx, w.alloc, w.doc, stream.Dict["Resources"])
	apChain := pushResFrame(nil, apRes, apOwner, resFrameKey(stream.Dict, apOwner))

	if ref.ObjectNum > 0 {
		visit := streamVisit{objNum: ref.ObjectNum, modeIs3: false, resKey: chainKey(apChain)}
		if w.visited[visit] {
			return
		}
		w.visited[visit] = true
		w.callStack[ref.ObjectNum] = true
		defer delete(w.callStack, ref.ObjectNum)
	}
	if !w.consumeWalkBudget() {
		return
	}
	data, err := decodeCompleteStream(ctx, w.doc, stream)
	if err != nil {
		w.doc.Logger.Debug("remediation: invisible-cff-notdef: failing closed on unreadable appearance stream",
			slog.Int("obj", ref.ObjectNum), slog.Any("err", err))
		w.markChainUnsafe(ctx, apChain)
		return
	}
	ops, err := content.ParseStreamData(ctx, data, content.ForRepair())
	if err != nil {
		w.doc.Logger.Debug("remediation: invisible-cff-notdef: failing closed on unparseable appearance stream",
			slog.Int("obj", ref.ObjectNum), slog.Any("err", err))
		w.markChainUnsafe(ctx, apChain)
		return
	}
	w.walkOps(ctx, ops, apChain, nil, 0, 1)
}

// walkAcroForm marks every font reachable from /AcroForm /DR and from
// /AcroForm /Fields (and their /Kids) unsafe, and walks any widget /AP streams
// attached to fields that may not appear in any page's /Annots.
func (w *cffNotdefWalk) walkAcroForm(ctx context.Context, catalogDict ast.PdfDict) {
	form := liveDictValue(ctx, w.alloc, w.doc, catalogDict["AcroForm"])
	if form == nil {
		return
	}
	if dr := liveDictValue(ctx, w.alloc, w.doc, form["DR"]); dr != nil {
		w.markResourceTreeUnsafe(ctx, dr, 0)
	}
	w.walkFieldList(ctx, form["Fields"], make(map[int]bool), 0)
}

// walkFieldList recursively walks an /AcroForm /Fields or field /Kids array,
// poisoning field-level /DR dictionaries and walking any /AP appearances.
func (w *cffNotdefWalk) walkFieldList(ctx context.Context, listObj ast.PdfObject, seen map[int]bool, depth int) {
	if listObj == nil || ctx.Err() != nil || w.abortAll {
		return
	}
	if depth > maxAcroFormFieldDepth {
		w.doc.Logger.Debug("remediation: invisible-cff-notdef: AcroForm /Fields nesting exceeded cap, aborting",
			slog.Int("depth", depth))
		w.abortAll = true
		return
	}
	for _, fieldObj := range liveArray(ctx, w.alloc, w.doc, listObj) {
		if ctx.Err() != nil || w.abortAll {
			return
		}
		if ref, ok := fieldObj.(ast.PdfIndirectRef); ok && ref.ObjectNum > 0 {
			if seen[ref.ObjectNum] {
				continue
			}
			seen[ref.ObjectNum] = true
		}
		field := liveAnnotation(ctx, w.alloc, w.doc, fieldObj)
		if field == nil {
			continue
		}
		w.walkAnnotDict(ctx, field)
		if kids, ok := field["Kids"]; ok {
			w.walkFieldList(ctx, kids, seen, depth+1)
		}
	}
}

// markResourceTreeUnsafe fails closed by marking every font in res (and
// nested Form XObjects, tiling patterns, Type 3 /Resources and /CharProcs,
// ExtGState /Font entries, and ExtGState /SMask /G groups) unsafe so none of
// their /FontFile3 streams can be mutated.
func (w *cffNotdefWalk) markResourceTreeUnsafe(ctx context.Context, res ast.PdfDict, depth int) {
	if res == nil || ctx.Err() != nil || w.abortAll {
		return
	}
	if depth > maxUnsafeResourceDepth {
		w.doc.Logger.Debug("remediation: invisible-cff-notdef: unsafe resource tree depth exceeded, aborting",
			slog.Int("depth", depth))
		w.abortAll = true
		return
	}
	fonts := liveDictValue(ctx, w.alloc, w.doc, res["Font"])
	for _, name := range slices.Sorted(maps.Keys(fonts)) {
		if ctx.Err() != nil || w.abortAll {
			return
		}
		w.markFontAndType3Unsafe(ctx, fonts[name], depth)
	}
	extGStates := liveDictValue(ctx, w.alloc, w.doc, res["ExtGState"])
	for _, name := range slices.Sorted(maps.Keys(extGStates)) {
		if ctx.Err() != nil || w.abortAll {
			return
		}
		gs := liveDictValue(ctx, w.alloc, w.doc, extGStates[name])
		if fArr := liveArray(ctx, w.alloc, w.doc, gs["Font"]); len(fArr) >= 1 {
			w.markFontAndType3Unsafe(ctx, fArr[0], depth)
		}
		if smask := liveDictValue(ctx, w.alloc, w.doc, gs["SMask"]); smask != nil {
			if gObj, hasG := smask["G"]; hasG && !isNullOrNilObj(gObj) {
				if ref, ok := gObj.(ast.PdfIndirectRef); ok && ref.ObjectNum > 0 {
					if w.unsafeVisited[ref.ObjectNum] {
						continue
					}
					w.unsafeVisited[ref.ObjectNum] = true
				}
				if gStream, ok := liveStreamObject(ctx, w.alloc, w.doc, gObj); ok {
					w.markResourceTreeUnsafe(ctx, liveDictValue(ctx, w.alloc, w.doc, gStream.Dict["Resources"]), depth+1)
				}
			}
		}
	}
	for _, cat := range []ast.PdfName{"XObject", "Pattern"} {
		entries := liveDictValue(ctx, w.alloc, w.doc, res[cat])
		for _, name := range slices.Sorted(maps.Keys(entries)) {
			if ctx.Err() != nil || w.abortAll {
				return
			}
			entry := entries[name]
			if ref, ok := entry.(ast.PdfIndirectRef); ok && ref.ObjectNum > 0 {
				if w.unsafeVisited[ref.ObjectNum] {
					continue
				}
				w.unsafeVisited[ref.ObjectNum] = true
			}
			stream, ok := liveStreamObject(ctx, w.alloc, w.doc, entry)
			if !ok {
				continue
			}
			if cat == "XObject" && !isFormXObject(ctx, w.doc, stream.Dict) {
				continue
			}
			if cat == "Pattern" && !isTilingPattern(ctx, w.doc, stream.Dict) {
				continue
			}
			w.markResourceTreeUnsafe(ctx, liveDictValue(ctx, w.alloc, w.doc, stream.Dict["Resources"]), depth+1)
		}
	}
}

// markFontAndType3Unsafe poisons entry and, when entry resolves to a Type 3
// font, recurses into the font's /Resources and every /CharProcs stream's
// /Resources. It reports whether entry resolved to a Type 3 font.
func (w *cffNotdefWalk) markFontAndType3Unsafe(ctx context.Context, entry ast.PdfObject, depth int) bool {
	w.markFontUnsafe(ctx, entry)
	dict := liveDictValue(ctx, w.alloc, w.doc, entry)
	if dict == nil {
		return false
	}
	if sub, _ := document.ResolveName(ctx, w.doc, dict["Subtype"]); sub != "Type3" {
		return false
	}
	if ref, ok := entry.(ast.PdfIndirectRef); ok && ref.ObjectNum > 0 {
		if w.unsafeVisited[ref.ObjectNum] {
			return true
		}
		w.unsafeVisited[ref.ObjectNum] = true
	}
	w.markResourceTreeUnsafe(ctx, liveDictValue(ctx, w.alloc, w.doc, dict["Resources"]), depth+1)
	procs := liveDictValue(ctx, w.alloc, w.doc, dict["CharProcs"])
	for _, glyph := range slices.Sorted(maps.Keys(procs)) {
		if ctx.Err() != nil || w.abortAll {
			return true
		}
		procObj := procs[glyph]
		if ref, ok := procObj.(ast.PdfIndirectRef); ok && ref.ObjectNum > 0 {
			if w.unsafeVisited[ref.ObjectNum] {
				continue
			}
			w.unsafeVisited[ref.ObjectNum] = true
		}
		if stream, ok := liveStreamObject(ctx, w.alloc, w.doc, procObj); ok {
			w.markResourceTreeUnsafe(ctx, liveDictValue(ctx, w.alloc, w.doc, stream.Dict["Resources"]), depth+1)
		}
	}
	return true
}

// markFontUnsafe poisons entry's indirect font number and any /FontFile3
// stream reachable through its /FontDescriptor or /DescendantFonts.
func (w *cffNotdefWalk) markFontUnsafe(ctx context.Context, entry ast.PdfObject) {
	if ref, ok := entry.(ast.PdfIndirectRef); ok && ref.ObjectNum > 0 {
		w.unsafeFonts[ref.ObjectNum] = true
	}
	dict := liveDictValue(ctx, w.alloc, w.doc, entry)
	if dict == nil {
		return
	}
	markFD := func(fdObj ast.PdfObject) {
		fd := liveDictValue(ctx, w.alloc, w.doc, fdObj)
		if fd == nil {
			return
		}
		for _, key := range []ast.PdfName{"FontFile3", "FontFile2", "FontFile"} {
			if ref, ok := fd[key].(ast.PdfIndirectRef); ok && ref.ObjectNum > 0 {
				w.unsafeFF3[ref.ObjectNum] = true
			}
		}
	}
	if fdObj, ok := dict["FontDescriptor"]; ok {
		markFD(fdObj)
	}
	for _, desc := range liveArray(ctx, w.alloc, w.doc, dict["DescendantFonts"]) {
		if cidFont := liveDictValue(ctx, w.alloc, w.doc, desc); cidFont != nil {
			markFD(cidFont["FontDescriptor"])
		}
	}
}

// candidateGroups groups every observed invisible-only Type0 font by its
// /FontFile3 stream object number, excluding any stream poisoned during the
// visibility walk, and returns maps of proven indirect Type0 font object
// numbers and proven inline Type0 AST paths to their /FontFile3 object number.
func (w *cffNotdefWalk) candidateGroups(ctx context.Context) (groups map[int]*ff3Group, provenIndirect map[int]int, provenInline map[string]int) {
	groups = make(map[int]*ff3Group)
	provenIndirect = make(map[int]int)
	provenInline = make(map[string]int)

	addFont := func(f *shownType0Font) {
		if f.visible || (f.objNum > 0 && w.unsafeFonts[f.objNum]) {
			w.markFontUnsafe(ctx, f.dict)
			return
		}
		if len(f.shown) == 0 {
			return
		}
		chain, ok := resolveType0Chain(ctx, w.alloc, w.doc, f.dict)
		if !ok {
			return
		}
		ff3ObjNum := chain.ff3Ref.ObjectNum
		if w.unsafeFF3[ff3ObjNum] {
			return
		}
		g := groups[ff3ObjNum]
		if g == nil {
			g = &ff3Group{stream: chain.ff3Stream}
			groups[ff3ObjNum] = g
		}
		g.members = append(g.members, ff3Member{font: f, chain: chain})
		if f.objNum > 0 {
			provenIndirect[f.objNum] = ff3ObjNum
		} else if f.inlinePath != "" {
			provenInline[f.inlinePath] = ff3ObjNum
		}
	}

	for _, objNum := range slices.Sorted(maps.Keys(w.indirectFonts)) {
		addFont(w.indirectFonts[objNum])
	}
	for _, f := range w.inlineOrder {
		addFont(f)
	}
	for ff3ObjNum := range w.unsafeFF3 {
		delete(groups, ff3ObjNum)
	}
	return groups, provenIndirect, provenInline
}

// resolveType0Chain resolves a Type0 font dictionary to its single descendant
// CIDFontType0, its FontDescriptor, and its indirect /FontFile3 stream with
// /Subtype /CIDFontType0C.
func resolveType0Chain(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, fontDict ast.PdfDict) (type0Chain, bool) {
	if sub, _ := document.ResolveName(ctx, doc, fontDict["Subtype"]); sub != "Type0" {
		return type0Chain{}, false
	}
	descs := liveArray(ctx, alloc, doc, fontDict["DescendantFonts"])
	if len(descs) != 1 {
		return type0Chain{}, false
	}
	cidRef, _ := descs[0].(ast.PdfIndirectRef)
	cidFont := liveDictValue(ctx, alloc, doc, descs[0])
	if cidFont == nil {
		return type0Chain{}, false
	}
	if cidSub, _ := document.ResolveName(ctx, doc, cidFont["Subtype"]); cidSub != "CIDFontType0" {
		return type0Chain{}, false
	}
	fdObj, ok := cidFont["FontDescriptor"]
	if !ok {
		return type0Chain{}, false
	}
	fdRef, _ := fdObj.(ast.PdfIndirectRef)
	fd := liveDictValue(ctx, alloc, doc, fdObj)
	if fd == nil {
		return type0Chain{}, false
	}
	ff3Ref, ok := fd["FontFile3"].(ast.PdfIndirectRef)
	if !ok || ff3Ref.ObjectNum <= 0 {
		return type0Chain{}, false
	}
	ff3Stream, ok := liveStream(ctx, alloc, doc, ff3Ref)
	if !ok {
		return type0Chain{}, false
	}
	if streamSub, _ := document.ResolveName(ctx, doc, ff3Stream.Dict["Subtype"]); streamSub != "CIDFontType0C" {
		return type0Chain{}, false
	}
	return type0Chain{
		cidFont:   cidFont,
		cidRef:    cidRef,
		fd:        fd,
		fdRef:     fdRef,
		ff3Ref:    ff3Ref,
		ff3Stream: ff3Stream,
	}, true
}

// astDictNode records one dictionary encountered during the whole-document AST
// sharing sweep, together with its enclosing indirect object number and exact
// container path inside that object.
type astDictNode struct {
	rootObjNum int
	isTopLevel bool
	path       string
	dict       ast.PdfDict
}

// pruneUnsafeSharedFF3 sweeps the full AST of every live indirect object in
// the document (reading alloc-first) and removes from groups any candidate
// /FontFile3 stream reachable through a non-CIDFontType0 font, an unwalked or
// unproven indirect or inline font, an unclaimed CIDFont or FontDescriptor, or
// any non-FontFile3 reference. Any object resolution error or AST depth overflow
// fails closed by clearing groups.
func pruneUnsafeSharedFF3(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, groups map[int]*ff3Group, provenIndirect map[int]int, provenInline map[string]int) error {
	poison := make(map[int]bool)
	fdToFF3 := make(map[int]int)
	fdsOfFF3 := make(map[int]map[int]bool)
	inlineFDNodes := make(map[string]int)
	var withFD []astDictNode
	var withDesc []astDictNode
	astOverflow := false

	var walkAST func(rootObjNum int, isTopLevel bool, path string, obj ast.PdfObject, depth int)
	walkAST = func(rootObjNum int, isTopLevel bool, path string, obj ast.PdfObject, depth int) {
		if astOverflow {
			return
		}
		if depth > maxSharingASTDepth {
			astOverflow = true
			return
		}
		switch v := obj.(type) {
		case ast.PdfDict:
			node := astDictNode{
				rootObjNum: rootObjNum,
				isTopLevel: isTopLevel,
				path:       path,
				dict:       v,
			}
			for _, k := range slices.Sorted(maps.Keys(v)) {
				val := v[k]
				if ref, ok := val.(ast.PdfIndirectRef); ok && groups[ref.ObjectNum] != nil && k != "FontFile3" {
					poison[ref.ObjectNum] = true
				}
				childPath := path + "\x00" + string(k)
				walkAST(rootObjNum, false, childPath, val, depth+1)
				if astOverflow {
					return
				}
			}
			if ref, ok := v["FontFile3"].(ast.PdfIndirectRef); ok && groups[ref.ObjectNum] != nil {
				if isTopLevel {
					fdToFF3[rootObjNum] = ref.ObjectNum
					set := fdsOfFF3[ref.ObjectNum]
					if set == nil {
						set = make(map[int]bool)
						fdsOfFF3[ref.ObjectNum] = set
					}
					set[rootObjNum] = true
				} else {
					inlineFDNodes[path] = ref.ObjectNum
				}
			}
			if _, hasFD := v["FontDescriptor"]; hasFD {
				withFD = append(withFD, node)
			}
			if _, hasDesc := v["DescendantFonts"]; hasDesc {
				withDesc = append(withDesc, node)
			}
		case ast.PdfArray:
			for i, elem := range v {
				if ref, ok := elem.(ast.PdfIndirectRef); ok && groups[ref.ObjectNum] != nil {
					poison[ref.ObjectNum] = true
				}
				childPath := fmt.Sprintf("%s\x00[%d]", path, i)
				walkAST(rootObjNum, false, childPath, elem, depth+1)
				if astOverflow {
					return
				}
			}
		case ast.PdfStream:
			// A stream's dictionary is never a top-level font or descriptor;
			// walking it with isTopLevel=false still catches inline fonts
			// nested inside /Resources or stray references on the stream dict.
			if v.Dict != nil {
				walkAST(rootObjNum, false, path, v.Dict, depth)
			}
		}
	}

	seenObj := make(map[int]bool)
	for objNum, entry := range sweptObjects(ctx, doc) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.Free || objNum == 0 {
			continue
		}
		seenObj[objNum] = true
		obj, err := resolveLiveObject(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: objNum, GenNum: entry.Generation})
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			doc.Logger.Debug("remediation: invisible-cff-notdef: failing closed on unresolvable object during sharing proof",
				slog.Int("obj", objNum), slog.Any("err", err))
			clear(groups)
			return nil //nolint:nilerr // Unresolvable object fails closed by clearing candidate groups instead of aborting remediation.
		}
		walkAST(objNum, true, fmt.Sprintf("%d", objNum), obj, 0)
		if astOverflow {
			doc.Logger.Debug("remediation: invisible-cff-notdef: AST depth exceeded during sharing proof, failing closed",
				slog.Int("obj", objNum))
			clear(groups)
			return nil
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, objNum := range slices.Sorted(maps.Keys(alloc.Pending())) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if objNum <= 0 || seenObj[objNum] {
			continue
		}
		walkAST(objNum, true, fmt.Sprintf("%d", objNum), alloc.Pending()[objNum], 0)
		if astOverflow {
			doc.Logger.Debug("remediation: invisible-cff-notdef: AST depth exceeded during sharing proof, failing closed",
				slog.Int("obj", objNum))
			clear(groups)
			return nil
		}
	}

	cidToFF3 := make(map[int]int)
	cidsOfFF3 := make(map[int]map[int]bool)
	inlineCIDNodes := make(map[string]int)
	claimedFD := make(map[int]bool)
	claimedInlineFD := make(map[string]bool)
	claimedCID := make(map[int]bool)
	claimedInlineCID := make(map[string]bool)

	for i, n := range withFD {
		if i%500 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		var ff3ObjNum int
		fdObj := n.dict["FontDescriptor"]
		switch v := fdObj.(type) {
		case ast.PdfIndirectRef:
			if s, hit := fdToFF3[v.ObjectNum]; hit {
				ff3ObjNum = s
				claimedFD[v.ObjectNum] = true
			}
		case ast.PdfDict:
			fdPath := n.path + "\x00FontDescriptor"
			if s, hit := inlineFDNodes[fdPath]; hit {
				ff3ObjNum = s
				claimedInlineFD[fdPath] = true
			}
		}
		if ff3ObjNum == 0 {
			continue
		}
		if sub, _ := document.ResolveName(ctx, doc, n.dict["Subtype"]); sub != "CIDFontType0" {
			poison[ff3ObjNum] = true
			continue
		}
		if n.isTopLevel {
			cidToFF3[n.rootObjNum] = ff3ObjNum
			set := cidsOfFF3[ff3ObjNum]
			if set == nil {
				set = make(map[int]bool)
				cidsOfFF3[ff3ObjNum] = set
			}
			set[n.rootObjNum] = true
		} else {
			inlineCIDNodes[n.path] = ff3ObjNum
		}
	}

	checkProvenOwner := func(n astDictNode, ff3ObjNum int) {
		if n.isTopLevel {
			if provenIndirect[n.rootObjNum] != ff3ObjNum {
				poison[ff3ObjNum] = true
			}
			return
		}
		if provenInline[n.path] != ff3ObjNum {
			poison[ff3ObjNum] = true
		}
	}

	for i, n := range withDesc {
		if i%500 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		descObj := n.dict["DescendantFonts"]
		arrPrefix := n.path + "\x00DescendantFonts"
		if arrRef, ok := descObj.(ast.PdfIndirectRef); ok && arrRef.ObjectNum > 0 {
			arrPrefix = fmt.Sprintf("%d", arrRef.ObjectNum)
		}
		for idx, desc := range liveArray(ctx, alloc, doc, descObj) {
			if cidRef, ok := desc.(ast.PdfIndirectRef); ok && cidRef.ObjectNum > 0 {
				if ff3ObjNum, hit := cidToFF3[cidRef.ObjectNum]; hit {
					claimedCID[cidRef.ObjectNum] = true
					checkProvenOwner(n, ff3ObjNum)
				}
				continue
			}
			if _, ok := desc.(ast.PdfDict); ok {
				elemPath := fmt.Sprintf("%s\x00[%d]", arrPrefix, idx)
				if ff3ObjNum, hit := inlineCIDNodes[elemPath]; hit {
					claimedInlineCID[elemPath] = true
					checkProvenOwner(n, ff3ObjNum)
				}
			}
		}
	}

	for ff3ObjNum := range groups {
		for fdObjNum := range fdsOfFF3[ff3ObjNum] {
			if !claimedFD[fdObjNum] {
				poison[ff3ObjNum] = true
			}
		}
		for cidObjNum := range cidsOfFF3[ff3ObjNum] {
			if !claimedCID[cidObjNum] {
				poison[ff3ObjNum] = true
			}
		}
	}
	for path, ff3ObjNum := range inlineFDNodes {
		if !claimedInlineFD[path] {
			poison[ff3ObjNum] = true
		}
	}
	for path, ff3ObjNum := range inlineCIDNodes {
		if !claimedInlineCID[path] {
			poison[ff3ObjNum] = true
		}
	}

	for ff3ObjNum := range poison {
		delete(groups, ff3ObjNum)
	}
	return nil
}

// inlineFontPath returns the exact AST container path matching the walk in
// [pruneUnsafeSharedFF3] for an inline font dictionary at site, or "" when no
// enclosing indirect object can be determined.
func inlineFontPath(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, site inlineFontSite) string {
	owner := site.owner.dict(ctx, alloc, doc)
	if owner == nil {
		return ""
	}
	resObj, hasRes := owner["Resources"]
	if !hasRes {
		return ""
	}
	res := liveDictValue(ctx, alloc, doc, resObj)
	if res == nil {
		return ""
	}
	if fontsRef, ok := res["Font"].(ast.PdfIndirectRef); ok && fontsRef.ObjectNum > 0 {
		return fmt.Sprintf("%d\x00%s", fontsRef.ObjectNum, string(site.name))
	}
	if resRef, ok := resObj.(ast.PdfIndirectRef); ok && resRef.ObjectNum > 0 {
		return fmt.Sprintf("%d\x00Font\x00%s", resRef.ObjectNum, string(site.name))
	}
	prefix := ownerASTPrefix(ctx, alloc, doc, site.owner)
	if prefix == "" {
		return ""
	}
	return prefix + "\x00Resources\x00Font\x00" + string(site.name)
}

// ownerASTPrefix returns the AST path prefix for o up to its nearest enclosing
// indirect object, or "" when none exists.
func ownerASTPrefix(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, o resourcesOwner) string {
	if o.node == nil {
		if o.ref.ObjectNum <= 0 {
			return ""
		}
		return fmt.Sprintf("%d", o.ref.ObjectNum)
	}
	return pageNodeASTPrefix(ctx, alloc, doc, *o.node)
}

// pageNodeASTPrefix returns the AST path prefix for page tree node n up to its
// nearest enclosing indirect object.
func pageNodeASTPrefix(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, n annotPageEntry) string {
	if n.ref.ObjectNum > 0 {
		return fmt.Sprintf("%d", n.ref.ObjectNum)
	}
	if n.parent == nil {
		return ""
	}
	parentDict := liveTreeNode(ctx, alloc, doc, *n.parent)
	if kidsRef, ok := parentDict["Kids"].(ast.PdfIndirectRef); ok && kidsRef.ObjectNum > 0 {
		return fmt.Sprintf("%d\x00[%d]", kidsRef.ObjectNum, n.kid)
	}
	parentPrefix := pageNodeASTPrefix(ctx, alloc, doc, *n.parent)
	if parentPrefix == "" {
		return ""
	}
	return fmt.Sprintf("%s\x00Kids\x00[%d]", parentPrefix, n.kid)
}

// strictPageContentData reads and concatenates a page's /Contents stream or
// stream array alloc-first, returning an error if any referenced stream fails
// to resolve, fails to decode, decodes incompletely, exceeds
// [maxContentIndirectionDepth], or exceeds [limits.MaxPageContentBytes].
func strictPageContentData(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, pageDict ast.PdfDict) ([]byte, error) {
	contentsObj, ok := pageDict["Contents"]
	if !ok || contentsObj == nil {
		return nil, nil
	}
	return strictContentBytesAt(ctx, alloc, doc, contentsObj, 0, false)
}

// strictContentBytesAt resolves a /Contents entry (or, when streamOnly is
// true, one element of a /Contents array) alloc-first with bounded indirection
// and cumulative byte budget enforcement.
func strictContentBytesAt(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, contentsObj ast.PdfObject, depth int, streamOnly bool) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if depth > maxContentIndirectionDepth {
		return nil, fmt.Errorf("/Contents indirection exceeds %d levels", maxContentIndirectionDepth)
	}
	if ref, ok := contentsObj.(ast.PdfIndirectRef); ok {
		if ref.ObjectNum <= 0 {
			if streamOnly {
				return nil, fmt.Errorf("invalid indirect reference %d in /Contents array", ref.ObjectNum)
			}
			return nil, nil
		}
		if pending, ok := alloc.Pending()[ref.ObjectNum]; ok {
			return strictContentBytesAt(ctx, alloc, doc, pending, depth+1, streamOnly)
		}
	}
	resolved, err := document.ResolveObject(ctx, doc, contentsObj)
	if err != nil {
		return nil, fmt.Errorf("resolving /Contents: %w", err)
	}
	limit := limits.MaxPageContentBytes(doc.Limits())
	switch v := resolved.(type) {
	case nil, ast.PdfNull:
		if streamOnly {
			return nil, fmt.Errorf("null element in /Contents array")
		}
		return nil, nil
	case ast.PdfStream:
		data, err := decodeCompleteStream(ctx, doc, v)
		if err != nil {
			return nil, err
		}
		if int64(len(data)) > limit {
			return nil, fmt.Errorf("%w of %d bytes", limits.ErrPageContentTooLarge, limit)
		}
		return data, nil
	case ast.PdfArray:
		if streamOnly {
			return nil, fmt.Errorf("nested array in /Contents array")
		}
		if len(v) == 0 {
			return nil, nil
		}
		var combined []byte
		for _, elem := range v {
			chunk, err := strictContentBytesAt(ctx, alloc, doc, elem, depth+1, true)
			if err != nil {
				return nil, err
			}
			sep := int64(0)
			if len(combined) > 0 && len(chunk) > 0 {
				sep = 1
			}
			if int64(len(combined))+sep+int64(len(chunk)) > limit {
				return nil, fmt.Errorf("%w of %d bytes", limits.ErrPageContentTooLarge, limit)
			}
			if sep > 0 {
				combined = append(combined, '\n')
			}
			combined = append(combined, chunk...)
		}
		return combined, nil
	default:
		return nil, fmt.Errorf("unexpected /Contents object type %T", resolved)
	}
}

// shownStringsOf returns the PdfString operands of a text-showing operator
// (Tj, TJ, ', or "; ISO 32000-1, 9.4.3, Table 109), reading from the top of
// the operand stack.
func shownStringsOf(op content.Operation) []ast.PdfString {
	if len(op.Operands) == 0 {
		return nil
	}
	operand := op.Operands[len(op.Operands)-1]
	switch v := operand.(type) {
	case ast.PdfString:
		return []ast.PdfString{v}
	case ast.PdfArray:
		var out []ast.PdfString
		for _, item := range v {
			if s, ok := item.(ast.PdfString); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// appendDistinctStrings appends each string in strs not yet seen on f.
func appendDistinctStrings(f *shownType0Font, strs []ast.PdfString) {
	for _, s := range strs {
		if !f.shownAt[s] {
			f.shownAt[s] = true
			f.shown = append(f.shown, s)
		}
	}
}

// isNullOrNilObj reports whether obj is nil or an explicit [ast.PdfNull].
func isNullOrNilObj(obj ast.PdfObject) bool {
	if obj == nil {
		return true
	}
	_, isNull := obj.(ast.PdfNull)
	return isNull
}
