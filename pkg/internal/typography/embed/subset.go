package embed

import (
	"context"
	"encoding/binary"
	"hash/fnv"
	"log/slog"
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/typography/cff"
	"github.com/gotenberg/litho/pkg/internal/typography/truetype"
)

// Subset accumulates the glyphs drawn with one [Font] and writes the Type0
// font that draws them, subset to them.
//
// A TrueType program's codes are assigned in the order [Subset.Code] first
// sees each (glyph, text) pair, 1 upwards, and a CIDToGIDMap stream maps
// each to the glyph the renumbered subset holds, so two codes may share a
// glyph and still extract as different text. A CFF program's codes are the
// CIDs of its charset, or its glyph IDs, which an in-place subset keeps: one
// code per glyph, so its ToUnicode entry names the first non-empty text the
// glyph was drawn for.
//
// A Subset is not safe for concurrent use.
type Subset struct {
	font *Font
	// keep holds every glyph recorded, .notdef included at write time.
	keep map[uint16]bool
	// codes maps a (glyph, text) pair to its code, and entries lists the
	// pair of each code from 1, for a TrueType program.
	codes   map[glyphText]uint16
	entries []glyphText
	// texts holds the text each glyph of a CFF program was first drawn for,
	// and differing the later texts that ToUnicode cannot name, at most one
	// per glyph, in the order they were met.
	texts     map[uint16]string
	differing []glyphText
	// vertical holds the vertical advance, in thousandths of an em, of
	// each code a column has set ([Subset.VerticalAdvance]), the default
	// em included.
	vertical map[uint16]int
}

// glyphText is a glyph and the text one drawing of it stands for.
type glyphText struct {
	gid  uint16
	text string
}

// NewSubset returns an empty subset of f.
func (f *Font) NewSubset() *Subset {
	return &Subset{
		font:  f,
		keep:  make(map[uint16]bool),
		codes: make(map[glyphText]uint16),
		texts: make(map[uint16]string),
	}
}

// Code records that glyph gid is drawn for text, the characters it stands
// for ("" for none, as on a glyph continuing a cluster), and returns the
// 2-byte code a string written in the font selects it by. The same (gid,
// text) always returns the same code.
//
// A TrueType program takes at most 65535 distinct pairs; past that Code
// returns 0, .notdef. Text longer than 256 UTF-16 code units is cut at a
// character boundary before it is recorded.
func (s *Subset) Code(gid uint16, text string) uint16 {
	text = clampText(text)
	s.keep[gid] = true
	if s.font.isCFF() {
		if text != "" {
			first, seen := s.texts[gid]
			switch {
			case !seen:
				s.texts[gid] = text
			case first != text && !s.hasDiffering(gid):
				s.differing = append(s.differing, glyphText{gid, text})
			}
		}
		return s.font.cid(gid)
	}
	key := glyphText{gid, text}
	if c, ok := s.codes[key]; ok {
		return c
	}
	if len(s.entries) >= math.MaxUint16 {
		return 0
	}
	s.entries = append(s.entries, key)
	c := uint16(len(s.entries)) //nolint:gosec // at most math.MaxUint16, bounded above
	s.codes[key] = c
	return c
}

// maxVerticalAdvance bounds a vertical advance VerticalAdvance records,
// in ems. Anti-DoS guard, not spec-mandated: a glyph of a column is set a
// few ems apart at most, and the bound keeps the thousandths written in an
// int32 whatever a caller passes.
const maxVerticalAdvance = 1000

// VerticalAdvance records em, in ems, as the advance of code down a column
// in the vertical writing mode, the first time a code is given one, and
// returns the advance the code takes, rounded to the thousandths of an em
// its W2 entry is written in (ISO 32000-1, 9.7.4.3): a code given another
// advance before keeps that one, and the caller moves the glyph by the
// difference. One W2 entry serves every column the code stands in, so the
// default em is recorded too: a column that sets the code at an em keeps
// it there when a later column steps by more. em is held to [0,
// maxVerticalAdvance].
func (s *Subset) VerticalAdvance(code uint16, em float64) float64 {
	if v, ok := s.vertical[code]; ok {
		return float64(v) / 1000
	}
	v := int(math.Round(min(max(em, 0), maxVerticalAdvance) * 1000))
	if s.vertical == nil {
		s.vertical = make(map[uint16]int)
	}
	s.vertical[code] = v
	return float64(v) / 1000
}

// hasDiffering reports whether a differing text is already noted for gid.
func (s *Subset) hasDiffering(gid uint16) bool {
	for _, d := range s.differing {
		if d.gid == gid {
			return true
		}
	}
	return false
}

// subsetTag returns the six uppercase letters a subset's BaseFont starts
// with (ISO 32000-1, 9.6.4), derived from the glyphs kept so that the same
// subset of the same program gets the same tag.
func subsetTag(keep []uint16) string {
	h := fnv.New32a()
	for _, gid := range keep {
		// A hash.Hash's Write never returns an error.
		_, _ = h.Write(binary.BigEndian.AppendUint16(nil, gid))
	}
	v := h.Sum32()
	tag := make([]byte, 6)
	for i := range tag {
		tag[i] = 'A' + byte(v%26)
		v /= 26
	}
	return string(tag)
}

// Write writes the Type0 font at ref, an object the caller allocated for
// it, and the objects it reaches, subset to the glyphs recorded plus
// .notdef. ref may be handed to content streams before Write runs.
//
// A program with glyf outlines is embedded as a CIDFontType2 over a subset
// renumbered to the glyphs kept, whose CIDToGIDMap stream maps each code to
// its glyph (ISO 32000-1, 9.7.4.2); one with CFF outlines as a CIDFontType0
// over the CFF table subset in place, whose codes are its CIDs (9.9, Table
// 126). Both take the Identity-H encoding and a ToUnicode CMap naming the
// text of each code. A subset that fails leaves the program whole, which
// logger reports at Debug: the output is then larger, never wrong.
//
// vertical, when it is not the zero reference, is a second object the
// caller allocated: Write writes there a Type0 font over the same
// descendant and ToUnicode CMap with the Identity-V encoding, which draws
// the same codes in the vertical writing mode (ISO 32000-1, 9.7.4.3). The
// program is embedded once for both. The descendant states no vertical
// metrics: every glyph takes the default DW2, [880 -1000], a vertical
// origin half its width across and 0.88 em above its horizontal origin
// and an advance of one em down, and a content stream that places a glyph
// elsewhere moves it there.
//
// d compresses the program and the CIDToGIDMap; a nil d gives Write one
// of its own. A nil logger discards. Write reads s and leaves it unchanged,
// so calling it twice writes the same objects twice.
//
// A program that does not subset is embedded whole, except when ctx ends
// while it subsets: Write then writes nothing and returns ctx's error,
// rather than compress the whole program for a file nobody waits for.
func (s *Subset) Write(ctx context.Context, alloc *writer.ObjAllocator, d *writer.Deflater, logger *slog.Logger, ref, vertical ast.PdfIndirectRef) error {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	if d == nil {
		d = new(writer.Deflater)
	}
	f := s.font
	gids := make([]uint16, 0, len(s.keep)+1)
	for gid := range s.keep {
		gids = append(gids, gid)
	}
	if !s.keep[0] {
		gids = append(gids, 0)
	}
	slices.Sort(gids)
	name := subsetTag(gids) + "+" + f.postScriptName

	if f.isCFF() {
		for _, d := range s.differing {
			logger.Debug("text font: a glyph drawn for differing text keeps the first in its ToUnicode entry",
				"gid", d.gid, "first", s.texts[d.gid], "later", d.text)
		}
		// The /W array and the ToUnicode CMap list the glyphs kept alone.
		widths := make(map[uint16]uint16, len(gids))
		toUnicode := make(map[uint16]string, len(gids))
		for _, gid := range gids {
			if w, ok := f.widths[gid]; ok {
				widths[f.cid(gid)] = w
			}
			if text, ok := s.texts[gid]; ok {
				toUnicode[f.cid(gid)] = text
			}
		}
		program := f.cff
		subset, err := cff.SubsetInPlace(ctx, f.cff, gids)
		switch {
		case err == nil:
			program = subset
		case ctx.Err() != nil:
			return ctx.Err()
		default:
			logger.Debug("text font: subsetting the CFF program failed, embedding it whole", "err", err)
		}
		f.writeCFF(alloc, d, name, program, widths, toUnicode, s.vertical, ref, vertical)
		return nil
	}

	// The glyphs of the codes, renumbered by the subset; the identity when
	// the program is embedded whole.
	var program []byte
	remap := make(map[uint16]uint16, len(gids))
	for _, gid := range gids {
		remap[gid] = gid
	}
	subset, m, err := truetype.Subset(ctx, f.raw, gids)
	switch {
	case err == nil:
		program, remap = subset, m
	case ctx.Err() != nil:
		return ctx.Err()
	default:
		logger.Debug("text font: subsetting the TrueType program failed, embedding it whole", "err", err)
		if program, err = f.whole(); err != nil {
			return err
		}
	}
	cidToGID := make([]uint16, len(s.entries)+1)
	widths := make(map[uint16]uint16, len(s.entries))
	toUnicode := make(map[uint16]string, len(s.entries))
	for i, e := range s.entries {
		cid := uint16(i + 1) // at most math.MaxUint16 entries, bounded by Subset.Code
		cidToGID[cid] = remap[e.gid]
		if w, ok := f.widths[e.gid]; ok {
			widths[cid] = w
		}
		if e.text != "" {
			toUnicode[cid] = e.text
		}
	}
	f.writeTrueType(alloc, d, name, program, cidToGID, widths, toUnicode, s.vertical, ref, vertical)
	return nil
}

// writeTrueType writes the objects of a CIDFontType2 font named name over
// program, a TrueType program, and the Type0 font at ref, and at vertical,
// unless it is zero, its vertical twin. Codes are the CIDs cidToGID maps to
// the program's glyphs, so the /W array and the ToUnicode CMap are keyed by
// code.
func (f *Font) writeTrueType(alloc *writer.ObjAllocator, d *writer.Deflater, name string, program []byte, cidToGID []uint16, widths map[uint16]uint16, toUnicode map[uint16]string, vadvances map[uint16]int, ref, vertical ast.PdfIndirectRef) {
	fontFileRef := alloc.Alloc(flateStream(d, ast.PdfDict{"Length1": ast.PdfInt(len(program))}, program))
	upe, _ := f.scaler()
	descriptorRef := f.writeDescriptor(alloc, name, "FontFile2", fontFileRef)
	// A CIDToGIDMap stream holds the glyph of each CID as two bytes, in CID
	// order (ISO 32000-1, 9.7.4.2).
	mapping := make([]byte, 2*len(cidToGID))
	for cid, gid := range cidToGID {
		binary.BigEndian.PutUint16(mapping[2*cid:], gid)
	}
	cidToGIDRef := alloc.Alloc(flateStream(d, ast.PdfDict{}, mapping))
	cid := ast.PdfDict{
		"Type":           ast.PdfName("Font"),
		"Subtype":        ast.PdfName("CIDFontType2"),
		"BaseFont":       ast.PdfName(name),
		"CIDSystemInfo":  identitySystemInfo(),
		"FontDescriptor": descriptorRef,
		"CIDToGIDMap":    cidToGIDRef,
		"W":              cidWidthArray(widths, upe),
	}
	if vertical.ObjectNum != 0 {
		if w2 := cidVerticalArray(vadvances, widths, upe); len(w2) > 0 {
			cid["W2"] = w2
		}
	}
	cidFontRef := alloc.Alloc(cid)
	cmapRef := alloc.Alloc(toUnicodeCMap(toUnicode))
	writeType0(alloc, ref, name, cidFontRef, cmapRef)
	if vertical.ObjectNum != 0 {
		writeType0Encoded(alloc, vertical, name, "Identity-V", cidFontRef, cmapRef)
	}
}

// writeCFF writes the objects of a CIDFontType0 font named name over
// program, the CFF table of f, and the Type0 font at ref, and at vertical,
// unless it is zero, its vertical twin. widths and toUnicode are keyed by
// code: the CIDs of the charset, or the glyph IDs of a name-keyed program.
func (f *Font) writeCFF(alloc *writer.ObjAllocator, d *writer.Deflater, name string, program []byte, widths map[uint16]uint16, toUnicode map[uint16]string, vadvances map[uint16]int, ref, vertical ast.PdfIndirectRef) {
	fontFileRef := alloc.Alloc(flateStream(d, ast.PdfDict{"Subtype": ast.PdfName("CIDFontType0C")}, program))
	upe, _ := f.scaler()
	descriptorRef := f.writeDescriptor(alloc, name, "FontFile3", fontFileRef)
	cid := ast.PdfDict{
		"Type":           ast.PdfName("Font"),
		"Subtype":        ast.PdfName("CIDFontType0"),
		"BaseFont":       ast.PdfName(name),
		"CIDSystemInfo":  identitySystemInfo(),
		"FontDescriptor": descriptorRef,
		"W":              cidWidthArray(widths, upe),
	}
	if vertical.ObjectNum != 0 {
		if w2 := cidVerticalArray(vadvances, widths, upe); len(w2) > 0 {
			cid["W2"] = w2
		}
	}
	cidFontRef := alloc.Alloc(cid)
	cmapRef := alloc.Alloc(toUnicodeCMap(toUnicode))
	writeType0(alloc, ref, name, cidFontRef, cmapRef)
	if vertical.ObjectNum != 0 {
		writeType0Encoded(alloc, vertical, name, "Identity-V", cidFontRef, cmapRef)
	}
}
