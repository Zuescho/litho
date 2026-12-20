package layout

import "github.com/gotenberg/litho/pkg/internal/limits"

// MaxBoxes bounds the boxes one [Layout] call generates; past it Layout
// fails with [ErrTooManyBoxes]. Anti-DoS guard, not spec-mandated: a box
// costs a few hundred bytes and some layout work, and a long book generates
// a few hundred thousand boxes at most, one per element and text run.
const MaxBoxes = 1 << 20

// boxCost is what one generated box costs the conversion's memory budget:
// the box, 640 bytes on a 64-bit platform, and what the layout builds
// around it, its inline formatting state. The style it holds is charged
// apart, once whatever the number of boxes holding it
// ([limits.StyleCost]), and so are its shaped text ([paraRuneCost]), its
// line boxes ([lineCost]), their glyph runs ([limits.TextCost]) and what
// it paints ([ditemCost]). A layout
// pass holds its boxes until the next pass or the end of the layout, which
// then release them; the white space boxes the table fix-up drops are
// given back as it drops them ([engine.dropBoxes]).
//
// # Corpus evidence
//
//   - probe, html: after block flow, 10,000 empty blocks hold 714 bytes
//     of live heap a box, 20,000 paragraphs of a word and their text
//     boxes 1,609, 22,500 bordered table cells, rows and text boxes 2,017
//     with 150 of it charged apart (TestBoxCostCoversABox).
//   - probe, html: 104,000 boxes of a 174-page table hold 2.2 KB of live
//     heap a box at the end of block flow, their glyphs and shaped text
//     included.
const boxCost = 2 << 10

// lineCost is what one line box a layout keeps costs the conversion's
// memory budget: the [lineBox], 280 bytes on a 64-bit platform in an
// allocation of 288; each of its items adds [lineItemCost] and each of its
// inline box fragments [lineFragCost]. Its glyph runs are charged apart
// ([limits.TextCost]). A line of one short word holds more in its line box
// than in its text; the lines live as long as the layout.
//
// # Corpus evidence
//
//   - probe, html: 461,000 one-word lines of a column 3pt wide hold
//     126.5 MB of line boxes, 288 bytes a line, and 61 MB of items, 144
//     bytes an item, at the end of block flow.
const lineCost = 288

// lineItemCost is one item of a line box, a [lineItem] of 144 bytes, and
// its slot in the line's items.
const lineItemCost = 152

// lineFragCost is one inline box fragment of a line box, an [inlineFrag]
// of 56 bytes in an allocation of 64, and its slot in the line's
// fragments.
const lineFragCost = 72

// lineHeld returns what the line box l costs the conversion's budget.
func lineHeld(l *lineBox) int64 {
	return lineCost + int64(len(l.items))*lineItemCost + int64(len(l.frags))*lineFragCost
}

// linesPerBox is how many line boxes of a block container [boxCost]
// covers for each box of its inline formatting context, the container
// included: the 2 KiB a box is charged hold a line box of a few runs
// beside the box itself, so a paragraph of a line or two costs its
// boxes alone.
const linesPerBox = 1

// chargeLine charges the line box l, which the layout keeps, past the
// line boxes the boxes of its formatting context cover ([linesPerBox]):
// a long paragraph of short lines holds far more in its line boxes than
// in its boxes. The glyph runs of its items are charged in every case
// ([limits.TextCost]): the text stack leaves them to the layout
// ([limits.WithLayoutRuns]).
func (s *inlineState) chargeLine(l *lineBox) {
	var runs, glyphs int64
	for _, it := range l.items {
		if it.text != nil && len(it.text.Glyphs) > 0 {
			runs++
			glyphs += int64(len(it.text.Glyphs))
		}
	}
	if n := limits.TextCost(runs, glyphs); n > 0 {
		s.e.charge(n, "glyph runs")
	}
	if len(s.lines) > linesPerBox*(len(s.d.boxes)+1) {
		s.e.charge(lineHeld(l), "line boxes")
	}
}

// paraRuneCost is what one character of a shaped paragraph costs the
// conversion's memory budget: its shaped glyphs, advances, breaks and
// levels, which the layout holds until block flow releases them
// (release.go) or the engine is dropped.
//
// # Corpus evidence
//
//   - probe, html: 1 MiB of paragraphs shapes into about 1 million
//     characters whose paragraphs hold 64 MiB of live heap, 64 bytes a
//     character.
const paraRuneCost = 64

// maxTreeDepth bounds the nesting of the boxes the engine generates: a node
// deeper than this is left out with a warning. Recursion guard, not
// spec-mandated: box generation, layout and painting recurse once per
// level, and real documents nest a few dozen levels deep.
const maxTreeDepth = 512

// ctxCheckEvery is how many boxes the engine generates or lays out
// between two checks of its context, beside the check at every new page:
// a document of many boxes on one page reaches no new page.
const ctxCheckEvery = 1024

// maxStructDepth bounds the depth of the structure tree: a role deeper than
// this does not start an element, its fragments hang from the deepest one.
// It stays below the typeset model's own bound of 256 levels. Anti-DoS
// guard, not spec-mandated: a tagged document nests a dozen roles.
const maxStructDepth = 200

// maxLinesPerBlock bounds the line boxes of one block container: the text
// past it is left out with a warning. Anti-DoS guard, not spec-mandated:
// 100000 lines fill some two thousand pages, far more than one paragraph or
// pre block of a real document.
const maxLinesPerBlock = 100_000

// maxFloats bounds the floats one block formatting context tracks at once:
// a float past it is laid out where it stands, without excluding the
// content beside it, with a warning. Anti-DoS guard, not spec-mandated:
// placing a float scans the floats tracked, and pages hold a handful.
const maxFloats = 1024

// maxGlyphsPerLine bounds the glyphs one line box draws: the glyphs past it
// are left out with a warning. Anti-DoS guard, not spec-mandated: a line of
// text fills a page width with a few hundred glyphs, and a line that never
// wraps runs off the page anyway.
const maxGlyphsPerLine = 1 << 16

// maxRelayouts bounds the extra layout passes of one Layout call: the
// shrink-to-fit fitting of a box beside floats, the second pass of a float
// at its final place, and the passes that honour break-inside: avoid,
// orphans, widows and break-after: avoid. Past it the engine keeps the
// first pass with a warning. Anti-DoS guard, not spec-mandated: nested
// boxes that each avoid breaks would otherwise double the work per level.
const maxRelayouts = 10_000

// maxFitPasses bounds the attempts to fit one block formatting context root
// beside floats (CSS 2.1, 9.5) before it is placed below them. Anti-DoS
// guard, not spec-mandated: each attempt moves past one float, and a page
// rarely holds more than a few beside each other.
const maxFitPasses = 16

// maxFragmentationPasses bounds the passes one inline formatting context
// takes to honour orphans and widows. Anti-DoS guard, not spec-mandated:
// each pass fixes the page breaks the previous one found, and two settle
// every real paragraph.
const maxFragmentationPasses = 4

// maxBackgroundTiles bounds the tiles of a border image and of a
// background drawn one by one: past it a border image is cut short with a
// warning and a gradient, whose tiles are then a fraction of a pixel
// each, draws as its average colour. A repeated background image draws as
// one tiling pattern whatever its count ([engine.patternTiles]).
// Anti-DoS guard, not spec-mandated: a page-sized box tiled with a 4 by 4
// point image takes some 6000 tiles.
const maxBackgroundTiles = 10_000

// maxGroupDepth bounds the groups, for opacity and clipping, nested on a
// page: deeper ones paint their content without the group, with a warning.
// It is [limits.MaxSourceGroupDepth], which says why.
const maxGroupDepth = limits.MaxSourceGroupDepth

// maxLength bounds every length the engine reads from a style, in points:
// a longer one acts as this one. Overflow guard, not spec-mandated: sums of
// such lengths stay far from overflow, and 2^20 points, 370 metres, is
// beyond any page.
const maxLength = 1 << 20

// maxFontSize bounds the font size the engine lays text out at, in
// points: a larger one is laid out at this one, with a warning. Overflow
// guard, not spec-mandated: the text stack scales glyph outlines and
// advances by the size, and 1000 points, 35 centimetres, is taller than a
// letter page.
const maxFontSize = 1000

// maxSpacing bounds letter-spacing and word-spacing, in points, either
// way: a longer one acts as this one. Overflow guard, not spec-mandated:
// it is added once a character, and 1000 points is wider than any page.
const maxSpacing = 1000

// maxFontStretch bounds font-stretch, in percent of the normal width: a
// wider one acts as this one. Overflow guard, not spec-mandated: CSS Fonts
// 4, 2.3 sets no maximum, and the widest OpenType width class is twice
// the normal width.
const maxFontStretch = 1000

// maxPageFragments bounds the fragments, groups included, one page holds:
// the rest of the page is left out with a warning. It stays below the
// typeset model's bound of a million. Anti-DoS guard, not
// spec-mandated: a dense page holds a few thousand.
const maxPageFragments = 500_000

// maxTableColumns bounds the columns of one table: cells and columns past
// it are left out with a warning. It is the bound HTML puts on colspan.
// Anti-DoS guard, not spec-mandated: a page shows a few dozen columns.
const maxTableColumns = 1000

// maxTableRows bounds the rows of one table: rows past it are left out
// with a warning. It is the bound HTML puts on rowspan. Anti-DoS guard,
// not spec-mandated: 65534 rows fill over a thousand pages.
const maxTableRows = 65_534

// maxTableCells bounds the cells of one table: cells past it are left out
// with a warning. Anti-DoS guard, not spec-mandated: the largest tables of
// real documents, reports of tens of thousands of rows, hold a few hundred
// thousand cells, and every cell is a box counted against [MaxBoxes] too.
const maxTableCells = 1 << 19

// maxTableSlots bounds the grid of one table, rows times columns, which is
// also the total area the cells span: the rows past it are left out with a
// warning. The engine keeps a few words per slot for the grid and the
// collapsed borders. Anti-DoS guard, not spec-mandated: 2^21 slots are
// 50000 rows of 40 columns.
const maxTableSlots = 1 << 21
