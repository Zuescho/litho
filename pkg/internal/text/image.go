package text

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"weak"

	"github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/typography/truetype"
)

// imageGroup names the faces of one font file that are read together: the
// one face of a program, or the faces of a collection that share their
// outlines, which are most of its bytes.
//
// It is safe for concurrent use.
type imageGroup struct {
	src *fontSource
	// indexes and dirs are the faces' positions and table directories in
	// the file.
	indexes []int
	dirs    []int64
	// size is the length of the [fontImage] of the group.
	size int64

	// mu guards live, the image some conversion or cache still holds, and
	// err, why the file no longer reads.
	mu   sync.Mutex
	live weak.Pointer[fontImage]
	err  error
}

// fontImage holds the bytes of the faces of an [imageGroup], read once from
// their file, and the fonts parsed from them, whose tables are slices of
// those bytes. Whatever a conversion does with a face, shape with it, read
// its outlines or embed it, it does with this one copy.
//
// Nothing but its users keeps an image: the group points at it weakly, so
// that every conversion that draws with a face at the same time shares one
// image, and it is freed when the last of them and the index's cache let it
// go. A [typeset.Face] it hands out keeps it. The fonts parsed from it are
// shared and freed the same way, one by one: a conversion that draws with
// one face of a collection does not keep those another one parsed.
type fontImage struct {
	group *imageGroup

	once  sync.Once
	err   error
	faces map[int]*imageFace

	// mu guards parsed, the parsed fonts some conversion or cache still
	// holds, by face index, and kept, those the cache does: every one
	// until the image leaves it, and none once dropped is set.
	mu      sync.Mutex
	parsed  map[int]weak.Pointer[parsedFont]
	kept    []*parsedFont
	dropped bool

	// weight is what the image and the fonts kept weigh in the cache of
	// the index, and cached whether they are in it.
	weight atomic.Int64
	cached atomic.Bool

	// charged is the part of weight the cache counts; it, prev, next and
	// evicted, set once the image left the cache, are guarded by the
	// index's mutex.
	charged    int64
	prev, next *fontImage
	evicted    bool
}

// imageFace is the [typeset.Face] of a face of an image. A pointer to the
// one keeps the other reachable, and through it the image.
type imageFace struct {
	typeset.Face
	img *fontImage
}

// parsedFont is a face of an image parsed with go-text, on the first
// [parsedFont.load].
type parsedFont struct {
	cost int64 // [Face.parsedCost]
	once sync.Once
	font *font.Font
	err  error
}

// groupFaces sets the group of each face of faces, which src holds and
// whose table directories list records, by the face's index: the faces of a
// collection that share their outline table are read together, unless they
// sum past [maxFontFileBytes].
func groupFaces(src *fontSource, faces []*Face, records [][]truetype.TableRecord, size int64) {
	if !src.collection {
		for _, fc := range faces {
			fc.group = &imageGroup{src: src, indexes: []int{fc.index}, dirs: []int64{fc.dir}, size: size}
		}
		return
	}
	type outlines struct{ offset, length uint32 }
	shared := make(map[outlines][]*Face)
	for _, fc := range faces {
		// A face read alone, until its group is known.
		recs := records[fc.index]
		fc.group = &imageGroup{src: src, indexes: []int{fc.index}, dirs: []int64{fc.dir}, size: truetype.SharedSize([][]truetype.TableRecord{recs})}
		if _, ok := findRecord(recs, "head"); !ok {
			continue // a bitmap face with a bhed table, which does not embed
		}
		for _, tag := range []string{"CFF ", "CFF2", "glyf"} {
			if rec, ok := findRecord(recs, tag); ok {
				k := outlines{rec.Offset, rec.Length}
				shared[k] = append(shared[k], fc)
				break
			}
		}
	}
	for _, members := range shared {
		if len(members) < 2 {
			continue
		}
		g := &imageGroup{src: src}
		dirs := make([][]truetype.TableRecord, 0, len(members))
		for _, fc := range members {
			g.indexes, g.dirs = append(g.indexes, fc.index), append(g.dirs, fc.dir)
			dirs = append(dirs, records[fc.index])
		}
		if g.size = truetype.SharedSize(dirs); g.size > maxFontFileBytes {
			continue
		}
		for _, fc := range members {
			fc.group = g
		}
	}
}

// image returns the image of g some user still holds, or a new one, which
// [fontImage.load] reads.
func (g *imageGroup) image() (*fontImage, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.err != nil {
		return nil, g.err
	}
	if img := g.live.Value(); img != nil {
		return img, nil
	}
	img := &fontImage{group: g}
	g.live = weak.Make(img)
	return img, nil
}

// load reads the image's bytes from its file, once. A file that does not
// read fails every later call for the group too, without reading it again.
func (img *fontImage) load() error {
	img.once.Do(func() {
		g := img.group
		data, starts, err := g.read()
		if err != nil {
			img.err = err
			g.mu.Lock()
			g.err = err
			g.mu.Unlock()
			return
		}
		img.faces = make(map[int]*imageFace, len(starts))
		for i, at := range starts {
			index := g.indexes[i]
			img.faces[index] = &imageFace{img: img, Face: typeset.Face{
				Program: data[at:],
				Shared:  g.src.collection,
				Key:     g.src.key(index),
			}}
		}
		img.weight.Add(int64(len(data)))
	})
	return img.err
}

// read returns the bytes of the faces of g and where each starts in them.
func (g *imageGroup) read() ([]byte, []int64, error) {
	if g.src.data != nil && !g.src.collection {
		return g.src.data, []int64{0}, nil
	}
	file, size, err := g.src.openFile()
	if err != nil {
		return nil, nil, err
	}
	defer file.Close() // read-only file: Close reports nothing a read did not
	if g.src.collection {
		if size > maxFontCollectionBytes {
			return nil, nil, fmt.Errorf("collection of %d bytes past the %d-byte bound", size, maxFontCollectionBytes)
		}
		return truetype.ExtractShared(file, size, g.dirs, maxFontFileBytes)
	}
	if size > maxFontFileBytes {
		return nil, nil, fmt.Errorf("program of %d bytes past the %d-byte bound", size, maxFontFileBytes)
	}
	program := make([]byte, size)
	if _, err := file.ReadAt(program, 0); err != nil && !errors.Is(err, io.EOF) {
		return nil, nil, err
	}
	return program, []int64{0}, nil
}

// typeset returns the face of the image at index in its file, nil when the
// image does not hold it.
func (img *fontImage) typeset(index int) *typeset.Face {
	if f := img.faces[index]; f != nil {
		return &f.Face
	}
	return nil
}

// font returns the parsed font of fc, a face of the image, for
// [parsedFont.load] to parse: the one some user still holds, or a new one.
func (img *fontImage) font(fc *Face) *parsedFont {
	img.mu.Lock()
	defer img.mu.Unlock()
	if pf := img.parsed[fc.index].Value(); pf != nil {
		return pf
	}
	pf := &parsedFont{cost: fc.parsedCost}
	if img.parsed == nil {
		img.parsed = make(map[int]weak.Pointer[parsedFont])
	}
	img.parsed[fc.index] = weak.Make(pf)
	if !img.dropped {
		img.kept = append(img.kept, pf)
		img.weight.Add(fc.parsedCost)
	}
	return pf
}

// idle returns what the cache alone keeps of the image: its bytes and the
// fonts parsed from it, less those used names.
func (img *fontImage) idle(used func(key any) bool) int64 {
	img.mu.Lock()
	defer img.mu.Unlock()
	var n int64
	if !used(img) {
		n = img.group.size
	}
	for _, pf := range img.kept {
		if !used(pf) {
			n += pf.cost
		}
	}
	return n
}

// drop lets go of the parsed fonts the image keeps for the cache, which it
// left.
func (img *fontImage) drop() {
	img.mu.Lock()
	defer img.mu.Unlock()
	img.kept, img.dropped = nil, true
}

// load parses the font of the face at index in the file of img, once.
func (pf *parsedFont) load(img *fontImage, index int) (*font.Font, error) {
	pf.once.Do(func() {
		tf := img.typeset(index)
		if tf == nil {
			pf.err = fmt.Errorf("face %d missing from its file", index)
			return
		}
		pf.font, pf.err = parseProgram(tf.Program)
	})
	return pf.font, pf.err
}

// parseProgram parses program with go-text, after checking its table
// directory and the tables go-text would panic on again, since the file may
// have changed since it was indexed. The font reads its tables in program.
func parseProgram(program []byte) (*font.Font, error) {
	records, err := readTableDirectory(bytes.NewReader(program), int64(len(program)), 0)
	if err != nil {
		return nil, err
	}
	if _, err := checkProgram(records); err != nil {
		return nil, err
	}
	ld, err := ot.NewLoader(ot.NewSlicedResource(program))
	if err != nil {
		return nil, err
	}
	tables := make(map[string][]byte, 5)
	for _, t := range []struct {
		tag   string
		limit uint32
	}{{"cmap", maxCmapTableBytes}, {"maxp", maxSmallTableBytes}, {"loca", maxLocaTableBytes}, {"hhea", maxSmallTableBytes}, {"vhea", maxSmallTableBytes}} {
		if tables[t.tag], err = readTable(ld, records, t.tag, t.limit); err != nil {
			return nil, err
		}
	}
	head, err := readHead(ld, records)
	if err != nil {
		return nil, err
	}
	glyf, _ := findRecord(records, "glyf")
	if err := checkGoTextSafe(goTextTables{
		cmap: tables["cmap"], head: head, maxp: tables["maxp"], loca: tables["loca"],
		hhea: tables["hhea"], vhea: tables["vhea"], glyfLen: int64(glyf.Length),
	}); err != nil {
		return nil, err
	}
	return font.NewFont(ld)
}

// What a face costs beside its bytes, for [Face.parsedCost]: the parsed
// tables, the glyph cache of the faces that shape with them, and the
// widths and character maps the PDF writer keeps to embed it. CFF outlines,
// pictures and SVG documents stay slices of the program and cost nothing
// more.
//
// # Corpus evidence
//
//   - probe, the 800 fixture and Debian fonts: the estimate is 1.05 to 1.5
//     times the heap the parsed face takes for the faces past 2 MB (Noto
//     CJK, AR PL UMing, DejaVu Sans), the median 1.2, and half of it for a
//     few faces of a small script and for a font with a large 'gvar' table.
const (
	// parsedGlyphCost is what one glyph costs: a charstring slice, its
	// metrics, its cached extents and its entries in three maps.
	parsedGlyphCost = 120
	// parsedOutlineFactor is what a byte of the 'glyf' table costs, whose
	// glyphs are parsed into points.
	parsedOutlineFactor = 2
	// parsedTableFactor is what a byte of the other tables costs, layout
	// tables most of all.
	parsedTableFactor = 4
)

// parsedCost returns what a face of that many glyphs whose table directory
// lists records costs beside its bytes.
func parsedCost(records []truetype.TableRecord, glyphs int) int64 {
	cost := parsedGlyphCost * int64(glyphs)
	for _, rec := range records {
		switch rec.Tag {
		case "CFF ", "CFF2", "CBDT", "EBDT", "sbix", "SVG ", "DSIG":
		case "glyf":
			cost += parsedOutlineFactor * int64(rec.Length)
		case "cmap", "GSUB", "GPOS", "GDEF", "BASE", "gvar", "kern", "kerx", "morx", "COLR":
			cost += parsedTableFactor * int64(rec.Length)
		}
	}
	return cost
}

// installedFonts is what a refusal and a trace call the fonts a conversion
// draws with.
const installedFonts = "installed fonts"

// hold returns the image of fc, a face of the index, read from its file
// unless a conversion or the cache still holds it, and charges mem for it
// before it is read.
//
// A conversion keeps each image it draws with, and the fonts parsed from
// it, until it ends: its laid-out text names them and its fonts are subset
// when the file is written. It is charged for all of an image, once,
// however many conversions or caches share it ([limits.Budget.ChargeOnce]).
// A conversion the budget cannot hold the font for is refused: no cheaper
// path draws the same glyphs.
//
// mem is nil for a lookup that draws nothing, a metric or a feature read
// from the font: only the bounded cache then holds what it reads.
func (f *Fonts) hold(mem *limits.Budget, fc *Face) (*fontImage, error) {
	img, err := fc.group.image()
	if err != nil {
		return nil, err
	}
	if err := mem.ChargeOnce(img, fc.group.size, installedFonts); err != nil {
		return nil, err
	}
	if err := img.load(); err != nil {
		return nil, err
	}
	f.cache(img)
	return img, nil
}

// loadFont returns the parsed font of fc and the image it reads, nil for an
// instance of a variable face, charging mem as [Fonts.hold] does. A face
// that failed to load fails again without reading its file, so every call
// agrees.
func (f *Fonts) loadFont(mem *limits.Budget, fc *Face) (*font.Font, *fontImage, error) {
	if fc.pinned != nil {
		return fc.pinned, fc.img, nil
	}
	if fc.varBase != nil {
		return f.loadFont(mem, fc.varBase)
	}
	if f.base != nil {
		return f.base.loadFont(mem, fc)
	}
	f.mu.Lock()
	err := fc.loadErr
	f.mu.Unlock()
	if err != nil {
		return nil, nil, err
	}
	img, err := f.hold(mem, fc)
	var pf *parsedFont
	if err == nil {
		pf = img.font(fc)
		err = mem.ChargeOnce(pf, fc.parsedCost, installedFonts)
	}
	if err != nil && mem.Err() != nil {
		return nil, nil, err // the conversion's refusal, no fault of the face
	}
	var ft *font.Font
	if err == nil {
		ft, err = pf.load(img, fc.index)
	}
	if err != nil {
		f.mu.Lock()
		defer f.mu.Unlock()
		if fc.loadErr == nil {
			fc.loadErr = fmt.Errorf("loading face %s: %w", fc.Key(), err)
			f.logger.Debug("font files: a face failed to load", slog.String("face", fc.Key()), slog.Any("error", err))
		}
		return nil, nil, fc.loadErr
	}
	f.cache(img)
	return ft, img, nil
}
