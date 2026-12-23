package text

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/harfbuzz"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/segmenter"
	"github.com/go-text/typesetting/shaping"
	"golang.org/x/image/math/fixed"
	"golang.org/x/text/unicode/norm"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/typography/colorfont"
)

// MaxLayoutRunes bounds the characters of one [Fonts.Layout] call, counted
// over the text of every run before white space handling. Anti-DoS guard,
// not spec-mandated: shaping and line breaking hold a few hundred bytes per
// character, so the bound keeps one call under a few hundred MiB, and a
// million characters fill some 300 pages; a converter lays a document out
// paragraph by paragraph, far below it.
const MaxLayoutRunes = 1 << 20

// shapeRuneCost is what one character costs the conversion's memory budget
// while a [Fonts.Layout] call shapes it: its normalized copy, the bidi and
// break state, the shaper's buffer and output, and the line state. Layout
// charges it for every character it is given and gives it back as it
// returns; the runs it keeps are charged apart ([limits.TextCost]).
//
// # Corpus evidence
//
//   - probe, text: a paragraph of 65,000 characters laid out in one call
//     holds about 13 MB of live heap in the shaper, the line state, the
//     normalized text and the bidi input at the peak, 200 bytes a
//     character.
const shapeRuneCost = 256

// MaxLayoutRuns bounds the runs of one [Fonts.Layout] call. Anti-DoS guard,
// not spec-mandated: every run costs a face match, and a paragraph changes
// style a few times per sentence, not tens of thousands of times.
const MaxLayoutRuns = 1 << 16

// maxMissingGlyphs bounds [Report.MissingGlyphs]. Anti-DoS guard, not
// spec-mandated: the report tells a caller which scripts lack a font, and a
// few hundred characters name them all; text in an uncovered script would
// otherwise list every distinct character of it.
const maxMissingGlyphs = 256

// maxLineWidth is the widest line [Fonts.Layout] lays out, in points: a
// wider width acts as this one. Overflow guard, not spec-mandated: go-text
// measures lines in 32-bit 26.6 fixed point at up to 64 shaping units per
// point, and a 65536-point line, 23 metres, is wider than any page.
const maxLineWidth = 1 << 16

// maxShapingUnitsPerPoint is the finest scale [Fonts.Layout] shapes at.
// go-text rounds the shaping size up to a whole unit, so text shapes at a
// size of a whole number of 1/64 points when its largest size allows, and
// glyph positions are rescaled to the exact size after shaping.
const maxShapingUnitsPerPoint = 64

// maxWordRunes bounds the characters go-text's line wrapper sees between two
// break opportunities. Complexity guard, not spec-mandated: the wrapper
// rescans the text up to the next opportunity for every line it ends inside
// a word, so a word of n characters costs n squared. A longer word is cut
// into pieces of at most this length, each wrapped on its own, which may end
// a line before it is full; real words, URLs included, are far shorter.
const maxWordRunes = 1024

// tabSize is the number of columns a preserved tab advances to, as CSS
// tab-size: 8 does.
const tabSize = 8

// Whitespace selects how [Fonts.Layout] treats white space.
type Whitespace uint8

const (
	// Collapse folds every sequence of spaces, tabs and line breaks (LF,
	// CR, VT, FF, U+0085, U+2028, U+2029) into one space, and drops the
	// spaces at the start and end of the text, as CSS white-space: normal
	// does. The text forms one paragraph. It is the zero value.
	Collapse Whitespace = iota
	// Preserve keeps every space, expands a tab to the next multiple of 8
	// columns, and starts a new line at every forced break: LF, CR LF, a
	// lone CR, VT, FF, U+0085, U+2028 and U+2029, as CSS white-space:
	// pre-wrap does. A break at the very end of the text ends the last
	// line and starts no new one.
	Preserve
)

// Options tunes a [Fonts.Layout] call.
type Options struct {
	// Whitespace is the white space handling, [Collapse] by default. A
	// value other than [Preserve] acts as [Collapse].
	Whitespace Whitespace
}

// Run is a piece of a paragraph in logical order, drawn in one style.
type Run struct {
	// Text is UTF-8; invalid bytes read as U+FFFD. Control characters
	// other than the white space [Whitespace] handles are dropped.
	Text  string
	Style Style
}

// Line is one laid-out line.
type Line struct {
	// Runs are the line's glyph runs in visual order, left to right. Each
	// Origin is relative to the line's left baseline point: X is the run's
	// offset from the line start, Y is 0. Parent is nil. A blank line has
	// no runs.
	Runs []*typeset.Text
	// Width is the advance of the line, in points, without the spaces
	// that hang at its end.
	Width float64
	// Ascent and Descent are the largest ascent and descent, positive, of
	// the faces on the line at their sizes. A blank line takes those of the
	// face its style matches.
	Ascent, Descent float64
	// LineGap is the largest line gap of the faces on the line.
	LineGap float64
}

// Report records what a [Fonts.Layout] call could not draw faithfully.
type Report struct {
	// MissingGlyphs lists the characters no indexed face covers, drawn as
	// the matched face's .notdef glyph. It is sorted, holds each character
	// once and keeps at most the first 256 distinct characters met.
	MissingGlyphs []rune
	// MissingEmoji lists the emoji no indexed face covers: pictographs,
	// which a colour emoji font draws when one is indexed. They draw
	// blank, the advance of the matched face's .notdef glyph, rather than
	// as a box, and keep their text for extraction. It is sorted and
	// bounded as MissingGlyphs is, and MissingGlyphs leaves them out.
	MissingEmoji []rune
	// DefaultInstances lists the variable faces drawn at their default
	// instance where the text asked for another, by family, with why: font
	// variations litho does not instance ('avar' version 2), tables that do
	// not read, the bound on instances, or an installed face laid out on an
	// index that serves no conversion.
	DefaultInstances []DefaultInstance
}

// DefaultInstance is a variable face drawn at its default instance.
type DefaultInstance struct {
	// Family is the family of the face's @font-face rule, or of the
	// installed face.
	Family string
	// Reason says why it was not instanced.
	Reason string
	// Limit reports that the conversion had created as many instances as
	// litho allows, 128.
	Limit bool
}

// Layout lays runs out into lines no wider than width points.
//
// It splits the text into paragraphs at forced breaks ([Preserve] only),
// takes each paragraph's direction from its first strong character (UAX #9,
// P2 and P3; left to right without one), itemizes it by direction, script,
// style and face, shapes each item with HarfBuzz and breaks the shaped text
// at UAX #14 opportunities. A word wider than the line breaks at a grapheme
// boundary (UAX #29); a single grapheme wider than the line overflows it. A
// word longer than 1024 characters is also cut every 1024 characters, which
// may end a line before it is full.
// Spaces at the end of a line hang: they draw no advance and do not count
// toward [Line.Width].
//
// Within a line, runs are ordered visually by go-text's line wrapper: a
// sequence of runs whose direction differs from the paragraph's is
// reversed as a block. Deeper embedding levels (UAX #9, L2) are not
// reordered further.
//
// When the face [Fonts.Match] picks for a run lacks a character, another
// face that covers it draws it, tried in this order, each family yielding
// its face closest in aspect:
//
//   - the other faces of the matched face's family;
//   - the families the run's style asks for, aliases and generic lists
//     expanded as [Fonts.Match] expands them, or as [Style.Fallback] says;
//   - the families fontconfig prefers for the character's script: the
//     generic list of the rule's generic family for Latin, Greek and
//     Cyrillic (the style's first, sans-serif without one, for
//     [FallbackFontconfig] and [FallbackExcel]); the Noto CJK families for Han, kana, Hangul
//     and Bopomofo, the one of [Style.Lang] first, else Japanese first
//     (Simplified Chinese for [FallbackLibreOffice]); DejaVu Sans, Noto
//     Sans Arabic and Noto Naskh Arabic for Arabic; DejaVu Sans and Noto
//     Sans Hebrew for Hebrew; Noto Sans Devanagari; Noto Sans Thai;
//   - the generic list of the rule's generic family, for
//     [FallbackChromium] and [FallbackLibreOffice];
//   - the sans-serif list, fontconfig's family of last resort;
//   - the face of last resort that drew the run's last character of the
//     same script, when it covers this one;
//   - any indexed face, closest in aspect first, then of the higher font
//     revision, then in index order, with Apple's LastResort placeholder
//     font last.
//
// An emoji sequence (UTS #51, ED-17) is drawn by one face, picked by its
// presentation: a colour face first for an emoji drawn as emoji, and a
// colour face last for a character drawn as text (see
// [layoutState.resolveSeq] and [FontSettings.Emoji]). An emoji no face
// covers draws blank and is listed in [Report.MissingEmoji]; any other
// character no face covers draws the matched face's .notdef glyph and is
// listed in [Report.MissingGlyphs].
//
// A variable document face ([LoadFace], [Fonts.LocalFace]) draws the
// instance its run's style asks for (CSS Fonts 4, 7.2): wght from the
// weight, wdth from the stretch and slnt from the slant, each clamped to
// the face's descriptors, opsz from the size unless
// [FontSettings.NoOpticalSizing], then the descriptors' variations and
// [FontSettings.Variations], each clamped to its axis. The run is shaped
// with the variable font at those coordinates, its glyphs advance by the
// instance's own rounded advances, and its [typeset.Face] is the static
// instance, written once per document and coordinates (see
// [varfont.Font.Instance]).
//
// An installed variable face offers its named instances as faces of its
// family, which match as static faces do but for weight (see
// [instanceWeightRank]). Under [FallbackChromium] the run draws the
// instance matched at its own coordinates, as Chromium draws an installed
// variable font whatever font-stretch, font-optical-sizing and
// font-variation-settings say; under the other rules at those
// coordinates and opsz at the size in points, as LibreOffice does. The
// instance is made on the conversion's first use, on an index
// [Fonts.ForConversion] or [Fonts.WithFaces] returned, and belongs to that
// conversion alone.
//
// A face with CFF2 outlines draws an instance even at its default
// coordinates: its outlines are embedded as CFF. A face whose variations
// litho does not instance, every face past 128 instances in one
// conversion, and an installed face laid out on an index that serves no
// conversion draw at their default instance, listed in
// [Report.DefaultInstances].
//
// Layout parses the font programs of the faces it draws with on first use
// and keeps them in the index's bounded cache.
//
// Layout returns [ErrInvalidWidth] for a width that is not finite and
// positive (a width past 65536 points acts as 65536), [ErrInvalidStyle] for
// a run whose style is out of range, [ErrTooManyRuns] past [MaxLayoutRuns],
// [ErrTextTooLong] past [MaxLayoutRunes], [ErrNoFonts] on an empty index or
// one none of whose faces still loads, an error when a face's file changed
// or vanished since [NewFonts], and ctx's error, checked per line. It never
// truncates text.
//
// Layout does not modify runs. The returned lines share [typeset.Face]
// values with other calls on the same Fonts.
func (f *Fonts) Layout(ctx context.Context, runs []Run, width float64, opts Options) ([]Line, Report, error) {
	if !numeric.PositiveFinite(width) {
		return nil, Report{}, fmt.Errorf("%w: %v", ErrInvalidWidth, width)
	}
	width = min(width, maxLineWidth)
	if len(runs) > MaxLayoutRuns {
		return nil, Report{}, fmt.Errorf("%w: %d runs, at most %d", ErrTooManyRuns, len(runs), MaxLayoutRuns)
	}
	total := 0
	for _, r := range runs {
		total += utf8.RuneCountInString(r.Text)
		if total > MaxLayoutRunes {
			return nil, Report{}, fmt.Errorf("%w: more than %d characters", ErrTextTooLong, MaxLayoutRunes)
		}
	}
	for i, r := range runs {
		if err := r.Style.validate(); err != nil {
			return nil, Report{}, fmt.Errorf("run %d: %w", i, err)
		}
	}
	if len(f.faces) == 0 {
		return nil, Report{}, ErrNoFonts
	}
	if err := ctx.Err(); err != nil {
		return nil, Report{}, fmt.Errorf("laying out text: %w", err)
	}
	st, err := newLayoutState(f, runs, limits.BudgetFrom(ctx))
	if err != nil {
		return nil, Report{}, err
	}
	defer st.release()
	st.layoutRuns, st.tally = limits.LayoutRuns(ctx), limits.RunTallyFrom(ctx)
	// The shaping state lives for the call alone.
	if err := st.mem.ChargeUnits(int64(total), shapeRuneCost, "text being shaped"); err != nil {
		return nil, Report{}, fmt.Errorf("laying out text: %w", err)
	}
	defer st.mem.Release(int64(total) * shapeRuneCost)
	norm := normalize(runs, opts.Whitespace)
	maxWidth := st.toFixed(width)
	var lines []Line
	for _, p := range norm.paras {
		para, styleOf := norm.text[p.start:p.end], norm.style[p.start:p.end]
		dir := paragraphDirection(para)
		start := 0
		for _, end := range st.wrapPieces(para) {
			var err error
			lines, err = st.paragraph(ctx, para[start:end], styleOf[start:end], p.style, dir, maxWidth, lines)
			if err != nil {
				return nil, Report{}, err
			}
			start = end
		}
	}
	return lines, st.report(), nil
}

// layoutState is the state of one [Fonts.Layout] call. It is never shared
// between goroutines: go-text's shaper, segmenter, line wrapper and faces
// keep caches that are not safe for concurrent use.
//
// A call allocates one state, and a spreadsheet lays out a cell a call:
// the state stays within 1024 bytes, a size class of the allocator, since
// a field that takes it past costs every call the next class, 1152
// (TestLayoutState_FitsItsSizeClass).
type layoutState struct {
	fonts  *Fonts
	styles []styleState
	// cluster is the cluster state each split by face starts afresh
	// (see [layoutState.fontmap]).
	cluster clusterFace
	// unit is the number of shaping units per point.
	unit float64

	// kit holds this call's shaper and the go-text face of every face it
	// drew with, parsed the parsed font each one loaded, nil for a face
	// that failed to load, and byFace maps a go-text face back to its
	// face: the index's cache may evict a font this call still uses, and
	// the instances of a variable face share its parsed font.
	kit *shapingKit
	// mem is the conversion's memory budget the glyph runs are charged
	// to, nil for none; layoutRuns leaves them to the layout of the
	// context, which charges those it keeps ([limits.WithLayoutRuns]).
	mem        *limits.Budget
	layoutRuns bool
	// tally counts the glyph runs charged, nil for none
	// ([limits.WithRunTally]).
	tally  *limits.RunTally
	parsed map[*Face]loadedFont
	byFace map[*font.Face]*Face
	cache  map[resolveKey]*Face
	// seqCache holds the faces of the emoji sequences resolved so far.
	seqCache map[seqKey]*Face
	// colorTables holds the colour tables of the programs a palette was
	// resolved for, by key, nil for one whose tables do not read.
	colorTables map[string]*colorfont.Font
	// sticky holds the face of last resort each style and script drew
	// with last, nil until one does.
	sticky  map[stickyKey]*Face
	missing map[rune]struct{}
	// defaultInstances maps the family of each variable face drawn at its
	// default instance against the text's request to why.
	defaultInstances map[string]DefaultInstance
	emoji            map[rune]struct{}
	// runText builds the text of each run [layoutState.line] makes.
	runText typeset.RunText

	wrapper shaping.LineWrapper
	lineSeg segmenter.Segmenter
}

// styleState is a run's style resolved for shaping.
type styleState struct {
	style Style
	req   request
	// families are the keys of the families the style asks for; plan is
	// what a character the primary face lacks tries, set on the first such
	// character: most runs need none.
	families []string
	plan     *fallbackPlan
	// refs is the family list with the document faces of [Fonts.WithFaces]
	// in place, nil when the style names no document family.
	refs    []familyRef
	primary *Face
	// missing is the family the style sets its text in that no face
	// draws, nil when its family draws or the index records none (see
	// [Fonts.Recording]).
	missing *sourceFamily
	size    fixed.Int26_6
	letter  fixed.Int26_6
	word    fixed.Int26_6
	// clone is set when primary is a metric-compatible family of missing,
	// whose coverage stands for the missing family's.
	clone bool
	lang  language.Language
}

// resolveKey identifies one per-character face resolution.
type resolveKey struct {
	style  int
	script language.Script
	r      rune
}

// newLayoutState resolves the styles of runs. The shaping scale is the
// finest power of two, up to [maxShapingUnitsPerPoint], at which the
// largest size stays within [maxFontSize] units.
func newLayoutState(f *Fonts, runs []Run, mem *limits.Budget) (*layoutState, error) {
	largest := 0.0
	for _, r := range runs {
		largest = max(largest, r.Style.Size)
	}
	unit := float64(maxShapingUnitsPerPoint)
	for unit > 1 && largest*unit > maxFontSize {
		unit /= 2
	}
	st := &layoutState{
		fonts:   f,
		mem:     mem,
		styles:  make([]styleState, len(runs)),
		unit:    unit,
		kit:     f.takeKit(),
		parsed:  make(map[*Face]loadedFont),
		byFace:  make(map[*font.Face]*Face),
		cache:   make(map[resolveKey]*Face),
		missing: make(map[rune]struct{}),
		emoji:   make(map[rune]struct{}),
	}
	// Runs that share families, weight, slant and language share a match.
	type matchKey struct {
		families string
		req      request
		lang     string
	}
	// matched holds the index of the first run of each match; a call of
	// one run, most of them, needs none.
	var matched map[matchKey]int
	if len(runs) > 1 {
		matched = make(map[matchKey]int)
	}
	for i, r := range runs {
		s := styleState{
			style:  r.Style,
			req:    requestOf(r.Style),
			size:   st.toFixed(r.Style.Size),
			letter: st.toFixed(r.Style.LetterSpacing),
			word:   st.toFixed(r.Style.WordSpacing),
		}
		if r.Style.Lang != "" {
			s.lang = language.NewLanguage(r.Style.Lang)
		}
		if l, ok := r.Style.languageSystem(); ok {
			s.lang = l
		}
		key := matchKey{families: strings.Join(r.Style.Families, "\x00"), req: s.req, lang: r.Style.Lang}
		if j, ok := matched[key]; ok {
			prev := &st.styles[j]
			s.families, s.primary, s.refs, s.missing, s.clone = prev.families, prev.primary, prev.refs, prev.missing, prev.clone
		} else {
			lists := resolvedFamilies(r.Style, f.office)
			s.families = lists.requested
			if s.refs = f.familyRefs(r.Style); s.refs != nil {
				s.families = indexKeys(s.refs)
				selectRefs(s.refs, s.req)
			}
			primary := f.Match(r.Style)
			if st.font(primary) == nil {
				// Only a face that fails to load takes the state's address:
				// the copy keeps the common case off the heap.
				fails := s
				usable, err := st.usablePrimary(&fails, primary)
				if err != nil {
					return nil, err
				}
				s, primary = fails, usable
			}
			s.primary = primary
			if f.subs != nil {
				s.missing = f.missingFamily(lists.source, &s.style, primary)
				s.clone = s.missing != nil && isClone(primary, s.missing.key)
			}
			if matched != nil {
				matched[key] = i
			}
		}
		st.styles[i] = s
	}
	return st, nil
}

// fallbackPlan is what the fallback of a run tries, after the rule its
// style names: fallback holds the keys of the families tried after the
// primary face's own; generic is the generic family the script
// preferences of a character of a non-CJK script follow and cjkGeneric
// that of a CJK script; region is the Noto CJK variant tried first;
// system holds the keys of generic's list, tried after the script
// preferences, nil when fallback already expands the generic lists.
type fallbackPlan struct {
	fallback, system    []string
	generic, cjkGeneric generic
	region              string
	// languageCJK, under Chromium's rule and in a language written in Han,
	// are the Noto CJK families of the language, which draw a character of
	// no CJK script, a fullwidth punctuation, no other list covers
	// (setFallback).
	languageCJK []string
}

// setFallback sets the plan of the fallback of s, after the rule
// style.Fallback names (see [Fallback]).
//
// # Corpus evidence
//
//   - probe, html: in the gotenberg/gotenberg:9.4.1 image, Chromium prints
//     Armenian and Georgian that name no font in DejaVu Sans, where the
//     serif list would give DejaVu Serif, and Han, kana and Hangul in Noto
//     Sans CJK, JP without a language and the variant of lang="ja",
//     "zh-CN", "zh-TW" or "ko" with one, whether the body is serif or
//     sans-serif.
//   - probe, html: Chromium of the same image prints the fullwidth
//     punctuation of a monospace line under lang="zh-Hans", which neither
//     DejaVu Sans Mono nor the sans-serif list covers, in Noto Sans CJK SC.
//   - probe, odt: LibreOffice in the same image prints Armenian in DejaVu
//     Serif under Liberation Serif and in DejaVu Sans under Liberation
//     Sans, Carlito, Noto Serif and a family the image lacks; Han under an
//     Asian family the image lacks in Noto Sans CJK SC, or JP, KR and TC
//     for style:language-asian ja, ko and zh-TW, and under Liberation Serif
//     or DejaVu Serif named as the Asian family in Noto Serif CJK SC.
//   - libreoffice/odt: odfexport/ruby-position.odt, libreoffice/ods:
//     sc/tdf129940.ods and libreoffice/odp: sd/tdf153161_FlushToSave.odp
//     name Asian families the image lacks and print Han in Noto Sans CJK
//     SC.
func (f *Fonts) setFallback(s *styleState, style Style) {
	p := &fallbackPlan{fallback: s.families, generic: firstGeneric(style), region: cjkRegion(style.Lang)}
	p.cjkGeneric = p.generic
	s.plan = p
	switch style.Fallback.rule() {
	case FallbackChromium:
		p.fallback = f.chromiumFamilies(style.Families)
		p.generic, p.cjkGeneric = genericSansSerif, genericSansSerif
		if p.region != "" {
			p.languageCJK = scriptFamilies(language.Han, p.cjkGeneric, p.region)
		}
	case FallbackLibreOffice:
		p.fallback, p.generic = libreOfficeFamilies(withoutBrowserDefaults(style.Families))
		if g := style.Fallback.generic(); g != genericNone {
			p.generic = g
		}
		p.cjkGeneric = genericSansSerif
		if g := style.Fallback.cjkGeneric(); g != genericNone {
			p.cjkGeneric = g
		}
		if p.region == "" {
			p.region = "SC"
		}
	case FallbackFontconfig, FallbackExcel:
		return
	}
	var l familyList
	l.addGeneric(p.generic, "")
	p.system = l.keys
}

// usablePrimary returns matched when its font loads, else the face that
// draws U+0020 SPACE for s by the fallback order, else the first face that
// loads. Only a face whose file changed or vanished since indexing fails to
// load.
func (st *layoutState) usablePrimary(s *styleState, matched *Face) (*Face, error) {
	if st.font(matched) != nil {
		return matched, nil
	}
	s.primary = matched
	if fc := st.fallback(s, language.Latin, ' ', need{}); fc != nil {
		return fc, nil
	}
	for _, fc := range st.fonts.faces {
		if st.font(fc) != nil {
			return fc, nil
		}
	}
	return nil, fmt.Errorf("%w: no indexed face loads", ErrNoFonts)
}

// toFixed converts points to shaping units in 26.6 fixed point. Callers
// bound v first, so the result fits.
func (st *layoutState) toFixed(v float64) fixed.Int26_6 {
	return fixed.Int26_6(math.Round(v * st.unit * 64))
}

// toPoints converts shaping units in 26.6 fixed point to points.
func (st *layoutState) toPoints(v fixed.Int26_6) float64 {
	return float64(v) / 64 / st.unit
}

// font returns the parsed font of fc, loading it on this call's first use,
// nil when it fails to load.
func (st *layoutState) font(fc *Face) *font.Font {
	if lf, ok := st.parsed[fc]; ok {
		return lf.font
	}
	ft, img, err := st.fonts.loadFont(st.mem, fc)
	if err != nil {
		ft, img = nil, nil
	}
	st.parsed[fc] = loadedFont{ft, img}
	return ft
}

// loadedFont is what [Fonts.loadFont] returned for a face.
type loadedFont struct {
	font *font.Font
	img  *fontImage
}

// face returns this call's own go-text face for fc, whose font loads:
// go-text faces cache glyph lookups and are not safe for concurrent use.
// The kit's face from an earlier call serves while its font is the one
// this call loaded; a font the cache evicted and parsed again since takes
// a new face. The face of an instance of a variable face is set to its
// coordinates.
func (st *layoutState) face(fc *Face) *font.Face {
	ft := st.font(fc)
	kf, ok := st.kit.faces[fc]
	face := kf.Face
	if !ok || face.Font != ft {
		face = font.NewFace(ft)
		if fc.coords != nil {
			face.SetCoords(fc.coords)
		}
		st.kit.faces[fc] = kitFace{face, st.parsed[fc].img}
	}
	st.byFace[face] = fc
	return face
}

// release hands the call's kit back for later calls.
func (st *layoutState) release() {
	st.fonts.releaseKit(st.kit)
	st.kit = nil
}

// resolve returns the face that draws r in the run of style index style.
func (st *layoutState) resolve(style int, script language.Script, r rune) *Face {
	key := resolveKey{style: style, script: script, r: r}
	if fc, ok := st.cache[key]; ok {
		return fc
	}
	s := &st.styles[style]
	if s.refs != nil {
		if fc := st.resolveRefs(s, r, need{}); fc != nil {
			st.cache[key] = fc
			return fc
		}
	}
	fc := s.primary
	if !st.covers(fc, r) {
		if sc := language.LookupScript(r); sc != language.Common && sc != language.Inherited && sc != language.Unknown {
			script = sc
		}
		if alt := st.fallback(s, script, r, need{}); alt != nil {
			fc = alt
		}
	}
	st.cache[key] = fc
	return fc
}

// covers reports whether the parsed font of fc maps r to a glyph. In a
// conversion that draws no colour glyph ([Fonts.WithPlainGlyphs]), a
// colour face covers r only where that glyph has an outline to draw it
// with: a character that draws nothing, a space, a joiner or a selector,
// needs none.
func (st *layoutState) covers(fc *Face, r rune) bool {
	ft := st.font(fc)
	if ft == nil {
		return false
	}
	gid, ok := ft.NominalGlyph(r)
	if !ok || gid == 0 {
		return false
	}
	if !st.fonts.plain || fc.colourTables() == 0 || harfbuzz.IsDefaultIgnorable(r) || unicode.IsSpace(r) {
		return true
	}
	outline, ok := st.face(fc).GlyphDataOutline(gid)
	return ok && len(outline.Segments) > 0
}

// emojiVariant returns the presentation variant the emoji of a run take
// in this call, v being the run's own: text presentation whatever
// selector follows where the conversion draws no colour glyph
// ([Fonts.WithPlainGlyphs]).
func (st *layoutState) emojiVariant(v EmojiVariant) EmojiVariant {
	if st.fonts.plain {
		return emojiTextOnly
	}
	return v
}

// isPrivateUse reports a character of a Private Use Area (Unicode 16.0,
// 23.5): U+E000 to U+F8FF and planes 15 and 16.
func isPrivateUse(r rune) bool {
	return r >= 0xE000 && r <= 0xF8FF || r >= 0xF0000 && r <= 0x10FFFD
}

// namedFamilies returns the keys of the families an author's list names
// that are not generic families, with their metric aliases: the only
// families a Private Use Area character may take, under
// [FallbackChromium] (CSS Fonts 4, 5.4: no installed font fallback for
// such a character; the matched face draws its missing glyph instead).
// families is the list [BrowserFamilies] rewrote.
//
// # Corpus evidence
//
//   - wpt: css/css-fonts/matching/font-unicode-PUA-primary-font: Chromium
//     156 draws ten missing glyph boxes for Private Use Area characters
//     under font-family: Arial, which another installed font covers.
func namedFamilies(families []string) []string {
	var l familyList
	for _, name := range withoutBrowserDefaults(families) {
		if genericOf(name) == genericNone {
			l.addWithAliases(name)
		}
	}
	return l.keys
}

// placeholderFamily is the family key of Apple's LastResort font, which maps
// every character to a placeholder glyph showing its Unicode block: it draws
// a character only when no other face covers it.
const placeholderFamily = "lastresort"

// isPlaceholderFace reports whether fc is a placeholder face. macOS names
// its system-only families with a leading dot, ".LastResort" among them.
func isPlaceholderFace(fc *Face) bool {
	return slices.ContainsFunc(fc.keys, func(k string) bool { return strings.TrimPrefix(k, ".") == placeholderFamily })
}

// fallback returns the face that draws r when the primary face of s lacks
// it, in the order [Fonts.Layout] documents, nil when no face does. A
// candidate is chosen by its footprint, then loaded to check its cmap, at
// most [maxFallbackLoads] times.
func (st *layoutState) fallback(s *styleState, script language.Script, r rune, n need) *Face {
	f := st.fonts
	if s.plan == nil {
		f.setFallback(s, s.style)
	}
	p := s.plan
	tried := make(map[*Face]bool)
	loads := 0
	var found *Face
	try := func(fc *Face) bool {
		if fc == nil || fc == s.primary || tried[fc] {
			return false
		}
		tried[fc] = true
		if loads >= maxFallbackLoads {
			return true
		}
		loads++
		if st.covers(fc, r) && st.draws(fc, n) {
			found = fc
			return true
		}
		return false
	}
	if s.style.Fallback.rule() == FallbackChromium && isPrivateUse(r) {
		for _, key := range namedFamilies(s.style.Families) {
			if try(f.bestInFamily(key, s.req, r)) {
				return found
			}
		}
		return nil
	}
	g := p.generic
	if isCJKScript(script) {
		g = p.cjkGeneric
	}
	lists := [...][]string{s.primary.keys, nil, p.fallback, scriptFamilies(script, g, p.region), p.system, fallbackFamilies, nil}
	switch rule := s.style.Fallback.rule(); {
	case !isCJKScript(script):
		lists[len(lists)-1] = p.languageCJK
	case rule == FallbackExcel && script == language.Hangul:
		lists[1] = hangulFallback(s.style.Families)
	case rule == FallbackFontconfig, rule == FallbackExcel:
		lists[1] = eastAsianFallback(s.style.Families)
	}
	emoji := n.pres == presentEmoji || n.pres == presentDefaultEmoji
	// The colour faces come before the installed fonts' script and
	// generic lists: under Chromium's rule after the families the style
	// names, under the others right after the primary face's family,
	// before the stand-ins an Office converter lists after a run's font.
	colourAt := 1
	if s.style.Fallback.rule() == FallbackChromium {
		colourAt = 3
	}
	for i, keys := range lists {
		if i == colourAt && emoji {
			for _, fc := range f.faces {
				if fc.colourTables() != 0 && fc.covers(r) && try(fc) {
					return found
				}
			}
		}
		for _, key := range keys {
			if try(f.bestInFamily(key, s.req, r)) {
				return found
			}
		}
	}
	sk := stickyKey{s: s, script: script}
	if fc := st.sticky[sk]; fc != nil && fc.covers(r) && try(fc) {
		return found
	}
	var rest []*Face
	for _, fc := range f.faces {
		if fc.covers(r) && !tried[fc] && fc != s.primary {
			rest = append(rest, fc)
		}
	}
	slices.SortFunc(rest, func(a, b *Face) int {
		// A colour face draws a character of text presentation only when
		// no other face covers it.
		if ca, cb := a.colourTables() != 0, b.colourTables() != 0; ca != cb && !emoji {
			if ca {
				return 1
			}
			return -1
		}
		return compareLastResort(s.req, a, b)
	})
	if slices.ContainsFunc(rest, try) {
		if found != nil && found.colourTables() == 0 {
			if st.sticky == nil {
				st.sticky = make(map[stickyKey]*Face)
			}
			st.sticky[sk] = found
		}
		return found
	}
	return nil
}

// stickyKey names the faces of last resort a layout call keeps drawing
// with: one per style and script.
type stickyKey struct {
	s      *styleState
	script language.Script
}

// isCJKScript reports whether script is one of the Chinese, Japanese and
// Korean scripts the Noto CJK families cover.
func isCJKScript(script language.Script) bool {
	switch script { //nolint:exhaustive // only the CJK scripts
	case language.Han, language.Hiragana, language.Katakana, language.Hangul, language.Bopomofo:
		return true
	}
	return false
}

// compareLastResort orders two faces no family list names, both covering
// the character, as fontconfig sorts them once their coverage, family and
// language tie (fcmatch.c, the priorities after PRI_LANG): Apple's
// LastResort placeholder font last, then by aspect, then the higher font
// revision (head fontRevision, fontconfig's fontversion) first, then in
// index order.
//
// A face that drew a character of the same script and style this way
// draws the next one it covers before any other (see [layoutState.fallback]):
// Chromium shapes the rest of a run with the fallback face it found for the
// run's first missing character, and LibreOffice does likewise for the
// characters its glyph fallback collects.
//
// # Corpus evidence
//
//   - probe, html: in the gotenberg/gotenberg:9.4.1 image, Chromium prints
//     Gujarati, Kannada and Sinhala that name no font in Noto Serif
//     Gujarati, Kannada and Sinhala (revision 2.002) over their Noto Sans
//     faces (2.001), Khmer in Noto Sans Khmer alone where Noto Looped Thai,
//     first in index order, covers U+17CB, and Tamil in Noto Sans Tamil
//     alone where Noto Sans Grantha covers U+0BAA and U+0BB5.
//   - probe, odt: LibreOffice in the same image prints the same faces.
func compareLastResort(req request, a, b *Face) int {
	if pa, pb := isPlaceholderFace(a), isPlaceholderFace(b); pa != pb {
		if pa {
			return 1
		}
		return -1
	}
	ra, rb := rankFace(req, a), rankFace(req, b)
	if c := slices.Compare(ra[:5], rb[:5]); c != 0 {
		return c
	}
	if a.revision != b.revision {
		if a.revision > b.revision {
			return -1
		}
		return 1
	}
	return a.order - b.order
}

// styleFontmap resolves faces for one style and script, the
// [shaping.Fontmap] go-text's face splitting asks.
type styleFontmap struct {
	st     *layoutState
	style  int
	script language.Script
	// cluster is the cluster the characters resolved so far end with,
	// nil to resolve each character alone.
	cluster *clusterFace
}

// maxClusterMarks caps the combining marks after one base that cluster
// matching composes: 16. Anti-DoS guard, not spec-mandated: each mark
// normalizes the cluster again, and real text stacks two or three.
const maxClusterMarks = 16

// clusterFace is the cluster a split by face is in: its characters so
// far and the face of its base.
type clusterFace struct {
	text []rune
	face *Face
	// buf backs text, so that a cluster allocates nothing.
	buf [maxClusterMarks + 2]rune
}

// fontmap returns the fontmap of style idx in script, with cluster
// matching from a fresh cluster.
func (st *layoutState) fontmap(idx int, script language.Script) styleFontmap {
	st.cluster.text, st.cluster.face = st.cluster.buf[:0], nil
	return styleFontmap{st: st, style: idx, script: script, cluster: &st.cluster}
}

// ResolveFace returns this call's face for the face that draws r. A
// combining mark the face of its base lacks stays with that face when the
// face holds the character canonically equivalent to the cluster so far
// (CSS Fonts 4, 5.4, cluster matching): HarfBuzz composes the cluster in
// shaping into that character's glyph. Any other character resolves
// alone.
func (m styleFontmap) ResolveFace(r rune) *font.Face {
	cl := m.cluster
	mark := unicode.In(r, unicode.Mn, unicode.Me)
	if cl != nil && mark && cl.face != nil && len(cl.text) > 0 && len(cl.text) <= maxClusterMarks && !m.st.covers(cl.face, r) {
		cl.text = append(cl.text, r)
		composed := norm.NFC.String(string(cl.text))
		if c, n := utf8.DecodeRuneInString(composed); n == len(composed) && m.st.covers(cl.face, c) {
			return m.st.face(cl.face)
		}
		cl.text, cl.face = cl.text[:0], nil
	}
	fc := m.st.resolve(m.style, m.script, r)
	if cl != nil {
		switch {
		case !mark:
			cl.text, cl.face = append(cl.text[:0], r), fc
		case cl.face != nil && len(cl.text) > 0 && len(cl.text) <= maxClusterMarks:
			cl.text = append(cl.text, r)
		}
	}
	return m.st.face(fc)
}

// fixedFontmap resolves every character to one face. Itemizing by
// direction and script runs with it, faces being resolved per style
// afterwards.
type fixedFontmap struct {
	face *font.Face
}

// ResolveFace returns the one face.
func (m fixedFontmap) ResolveFace(rune) *font.Face {
	return m.face
}

// split itemizes in.Text[in.RunStart:in.RunEnd] by direction, script and
// face with go-text's segmenter, in pieces of at most [maxBidiRunes]
// characters cut by [bidiCut], so its bidi algorithm never sees more at
// once. ctx's error stops it between two pieces. The items are the
// caller's.
func (st *layoutState) split(ctx context.Context, in shaping.Input, faces shaping.Fontmap) ([]shaping.Input, error) {
	var items []shaping.Input
	for start, end := in.RunStart, in.RunEnd; start < end; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		piece := in
		piece.RunStart, piece.RunEnd = start, bidiCut(in.Text, start, end)
		items = append(items, st.kit.seg.Split(piece, faces)...)
		start = piece.RunEnd
	}
	joinSuffixConnectors(items)
	return items, nil
}

// MongolianSuffixConnector is the narrow no-break space, which joins a
// Mongolian suffix to its stem and selects the suffix's first letter's
// form (The Unicode Standard 17.0, 13.5): it belongs to the Mongolian
// text after it, though its script is Common (Scripts.txt; its script
// extensions, ScriptExtensions.txt, name Mongolian).
const MongolianSuffixConnector = '\u202F'

// joinSuffixConnectors moves a narrow no-break space that ends an item
// into the Mongolian item after it ([MongolianSuffixConnector]), which the
// segmenter, keeping a Common character with the text before it, puts
// apart: shaped with the suffix, it takes the face of the suffix and the
// suffix's letter the form that follows the connector.
func joinSuffixConnectors(items []shaping.Input) {
	for i := 0; i+1 < len(items); i++ {
		a, b := &items[i], &items[i+1]
		if a.RunEnd-a.RunStart < 2 || b.Script != language.Mongolian || a.RunEnd != b.RunStart || a.Text[a.RunEnd-1] != MongolianSuffixConnector {
			continue
		}
		a.RunEnd--
		b.RunStart--
	}
}

// paragraph lays out one paragraph, or one piece of it [layoutState.wrapPieces]
// cut, para, whose runes come from the runs styleOf names, in the paragraph
// direction dir, and appends its lines to lines. style is the run a blank
// paragraph takes its metrics from.
func (st *layoutState) paragraph(ctx context.Context, para []rune, styleOf []int, style int, dir di.Direction, maxWidth fixed.Int26_6, lines []Line) ([]Line, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("laying out text: %w", err)
	}
	if len(para) == 0 {
		s := st.styles[style]
		m := s.primary.Metrics(s.style.Size)
		return append(lines, Line{Ascent: m.Ascent, Descent: m.Descent, LineGap: m.LineGap}), nil
	}
	first := st.styles[styleOf[0]]
	items, err := st.split(ctx, shaping.Input{
		Text:      para,
		RunStart:  0,
		RunEnd:    len(para),
		Direction: dir,
		Face:      st.face(first.primary),
		Size:      first.size,
		Language:  first.lang,
	}, fixedFontmap{face: st.face(first.primary)})
	if err != nil {
		return nil, fmt.Errorf("laying out text: %w", err)
	}

	seqs := emojiSequences(para,
		func(i int) EmojiVariant { return st.emojiVariant(st.styles[styleOf[i]].style.settings().Emoji) },
		func(i int) bool { return st.primaryDrawsAsText(styleOf[i], para[i]) })
	var outputs []shaping.Output
	for _, item := range items {
		for start := item.RunStart; start < item.RunEnd; {
			end := start + 1
			for end < item.RunEnd && styleOf[end] == styleOf[start] {
				end++
			}
			idx := styleOf[start]
			s := st.styles[idx]
			piece := item
			piece.RunStart, piece.RunEnd = start, end
			// The run's own first face draws its leading spaces, which
			// select no face of their own.
			piece.Face = st.face(s.primary)
			piece.Size = s.size
			if s.lang != "" {
				piece.Language = s.lang
			}
			piece.FontFeatures = s.style.features()
			inputs := st.splitByFace(piece, idx, seqs)
			if r := s.style.Fallback.rule(); r == FallbackChromium || r == FallbackExcel {
				inputs = st.spacesOwnFace(inputs, para, idx)
			}
			for _, in := range inputs {
				st.noteMissing(&s, &in)
				if err := st.instanceInput(ctx, &in, &s.style); err != nil {
					return nil, fmt.Errorf("laying out text: %w", err)
				}
				st.faceInput(&in, &s.style)
				out := st.kit.shape(in)
				rescale(&out, in.Size)
				st.instanceAdvances(&out, in.Size)
				st.collectMissing(&out, para)
				outputs = append(outputs, out)
			}
			start = end
		}
	}
	for i := range outputs {
		s := st.styles[styleOf[outputs[i].Runes.Offset]]
		if s.word != 0 {
			outputs[i].AddWordSpacing(para, s.word)
		}
		if s.letter != 0 {
			outputs[i].AddLetterSpacing(s.letter, i == 0, i == len(outputs)-1)
		}
	}

	st.wrapper.Prepare(shaping.WrapConfig{Direction: dir, BreakPolicy: shaping.WhenNecessary}, para, shaping.NewSliceIterator(outputs))
	// Every line holds at least one grapheme, so a paragraph has at most
	// len(para) lines; the bound only guards against a wrapper that stops
	// advancing.
	for range len(para) {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("laying out text: %w", err)
		}
		wrapped, done := st.wrapper.WrapNextLineF(maxWidth)
		if len(wrapped.Line) > 0 {
			line, err := st.line(ctx, wrapped.Line, para, styleOf, dir)
			if err != nil {
				return nil, err
			}
			lines = append(lines, line)
		}
		if done {
			break
		}
	}
	return lines, nil
}

// spacesOwnFace returns inputs with each space separator moved to the face
// that holds it, for the runes para: one the primary face of style idx
// holds and the face of other characters draws goes to the primary face,
// one the primary face lacks and draws between two characters it draws
// goes to the face its fallback gives. Face splitting keeps a space in the
// face of the text before it; Blink shapes a run in its first available
// font and reshapes with a fallback font only the stretches that font
// lacks, so a space the primary face holds stays in it, and one it lacks
// alone between its characters takes a fallback face (CSS Fonts 4, 5.4:
// each character matches the first font that supports it). A space the
// primary face lacks at the edge of its text stays there: which face
// Chromium gives it beside a fallback stretch is not settled. Excel sets
// a space between East Asian words in the primary face too
// ([FallbackExcel]).
//
// # Corpus evidence
//
//   - probe, html: the pinned Chromium draws the space between two Han
//     words at 100px 25px wide under serif (Liberation Serif) and 60px
//     under monospace (DejaVu Sans Mono), not in the Noto CJK face of the
//     words; the space of css-text segment-break-transformation-rules-011
//     and -012, -020, -021, -031, -034 is Ahem's 1em; the figure space
//     Ahem lacks between two Han characters of
//     trailing-other-space-separators-break-spaces-009 is the Noto CJK
//     face's.
//   - wpt: css/css-fonts/font-synthesis-06: Chromium draws nothing for the
//     space of "JJJ J" in a web font that maps no space, where the face's
//     .notdef glyph is a box.
func (st *layoutState) spacesOwnFace(inputs []shaping.Input, para []rune, idx int) []shaping.Input {
	primary := st.styles[idx].primary
	pf := st.face(primary)
	target := func(in shaping.Input, k int) *font.Face {
		r := para[k]
		if r == '\u1680' || !unicode.Is(unicode.Zs, r) {
			return nil
		}
		switch {
		case st.covers(primary, r):
			if pf != in.Face {
				return pf
			}
		case pf == in.Face && k > in.RunStart && k+1 < in.RunEnd && !unicode.Is(unicode.Zs, para[k-1]) && !unicode.Is(unicode.Zs, para[k+1]):
			if fc := st.resolve(idx, in.Script, r); fc != primary {
				return st.face(fc)
			}
		}
		return nil
	}
	split := false
	for _, in := range inputs {
		for i := in.RunStart; i < in.RunEnd && !split; i++ {
			split = target(in, i) != nil
		}
	}
	if !split {
		return inputs
	}
	out := make([]shaping.Input, 0, len(inputs)+2)
	for _, in := range inputs {
		for start := in.RunStart; start < in.RunEnd; {
			to := target(in, start)
			end := start + 1
			for end < in.RunEnd && target(in, end) == to {
				end++
			}
			piece := in
			piece.RunStart, piece.RunEnd = start, end
			if to != nil {
				piece.Face = to
			}
			out = append(out, piece)
			start = end
		}
	}
	return out
}

// continuesGrapheme reports whether r extends the grapheme before it: a
// combining mark, a joiner or a variation selector (UAX #29, Extend and ZWJ,
// approximated).
func continuesGrapheme(r rune) bool {
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc) || r == '\u200D' || unicode.Is(unicode.Variation_Selector, r)
}

// wrapPieces returns the ends of the pieces para is wrapped in: the whole
// paragraph, unless a word, the text between two UAX #14 break
// opportunities, runs past [maxWordRunes] characters. Such a word is cut
// every [maxWordRunes] characters, before a character that starts a
// grapheme.
func (st *layoutState) wrapPieces(para []rune) []int {
	var ends []int
	st.lineSeg.Init(para)
	it := st.lineSeg.LineIterator()
	for it.Next() {
		line := it.Line()
		pos, end := line.Offset, line.Offset+len(line.Text)
		for end-pos > maxWordRunes {
			cut := pos + maxWordRunes
			for cut > pos+1 && continuesGrapheme(para[cut]) {
				cut--
			}
			ends = append(ends, cut)
			pos = cut
		}
	}
	return append(ends, len(para))
}

// rescale corrects the glyph metrics of out for go-text shaping at the
// whole number of units above size: positions scale linearly with the size,
// since faces shape unhinted.
func rescale(out *shaping.Output, size fixed.Int26_6) {
	shaped := size.Ceil()
	if shaped <= 0 || fixed.I(shaped) == size {
		return
	}
	k := float64(size) / float64(fixed.I(shaped))
	sc := func(v *fixed.Int26_6) { *v = fixed.Int26_6(math.Round(float64(*v) * k)) }
	for i := range out.Glyphs {
		g := &out.Glyphs[i]
		sc(&g.Width)
		sc(&g.Height)
		sc(&g.XBearing)
		sc(&g.YBearing)
		sc(&g.Advance)
		sc(&g.XOffset)
		sc(&g.YOffset)
	}
	sc(&out.LineBounds.Ascent)
	sc(&out.LineBounds.Descent)
	sc(&out.LineBounds.Gap)
	out.RecalculateAll()
}

// collectMissing records the characters out draws as .notdef because its
// face lacks them. In a conversion that draws no colour glyph
// ([Fonts.WithPlainGlyphs]) it also records the characters a colour face
// draws with a glyph that has no outline: the run's own first face draws
// what no other face covers, and such a glyph is blank.
func (st *layoutState) collectMissing(out *shaping.Output, para []rune) {
	var plain *Face
	if fc := st.byFace[out.Face]; st.fonts.plain && fc != nil && fc.colourTables() != 0 {
		plain = fc
	}
	for _, g := range out.Glyphs {
		blank := false
		if g.GlyphID != 0 {
			if plain == nil {
				continue
			}
			if outline, ok := out.Face.GlyphDataOutline(g.GlyphID); ok && len(outline.Segments) > 0 {
				continue
			}
			blank = true
		}
		start, end := clusterRange(g, len(para))
		for _, r := range para[start:end] {
			if harfbuzz.IsDefaultIgnorable(r) {
				continue
			}
			if blank && unicode.IsSpace(r) {
				continue
			}
			if gid, ok := out.Face.NominalGlyph(r); !blank && ok && gid != 0 {
				continue
			}
			set := st.missing
			if isEmoji(r) {
				set = st.emoji
			}
			if _, ok := set[r]; !ok && len(set) < maxMissingGlyphs {
				set[r] = struct{}{}
			}
		}
	}
}

// clusterRange returns the rune range of g's cluster, clamped to n runes.
func clusterRange(g shaping.Glyph, n int) (int, int) {
	start := min(max(g.TextIndex(), 0), n)
	end := min(max(start+g.RunesCount(), start), n)
	return start, end
}

// line converts one wrapped line to a [Line].
func (st *layoutState) line(ctx context.Context, runs shaping.Line, para []rune, styleOf []int, dir di.Direction) (Line, error) {
	hangTrailingSpaces(runs, para, dir)
	order := make([]int, len(runs))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return int(runs[a].VisualIndex) - int(runs[b].VisualIndex) })

	var line Line
	x := 0.0
	for _, i := range order {
		out := &runs[i]
		line.Ascent = max(line.Ascent, st.toPoints(out.LineBounds.Ascent))
		line.Descent = max(line.Descent, -st.toPoints(out.LineBounds.Descent))
		line.LineGap = max(line.LineGap, st.toPoints(out.LineBounds.Gap))
		if len(out.Glyphs) == 0 {
			continue
		}
		fc := st.byFace[out.Face]
		cf, err := fc.Typeset(ctx)
		if err != nil {
			return Line{}, fmt.Errorf("laying out text: %w", err)
		}
		// The run costs its glyphs and its typeset.Text. A converter that
		// hands its pages to a [typeset.PageSink] gives the charge back
		// once a page is handed over ([typeset.TextHeld]); the others hold
		// the lines until the document is written.
		if !st.layoutRuns {
			cost := limits.TextCost(1, int64(len(out.Glyphs)))
			if err := st.mem.Charge(cost, "glyph runs"); err != nil {
				return Line{}, fmt.Errorf("laying out text: %w", err)
			}
			st.tally.Add(cost)
		}
		ss := st.styles[styleOf[out.Runes.Offset]]
		s := ss.style
		t := &typeset.Text{
			Face:   cf,
			Size:   s.Size,
			Color:  s.Color,
			Origin: typeset.Point{X: x},
			Glyphs: make([]typeset.Glyph, len(out.Glyphs)),
		}
		t.Stroke, t.Skew = synthesis(ss.req, fc, s.Size)
		t.Palette = st.palette(fc, cf, &s)
		t.Plain = st.fonts.plain && fc.colourTables() != 0
		pen := 0.0
		cluster := -1
		for k, g := range out.Glyphs {
			gid := glyphID(g.GlyphID)
			if gid == 0 {
				start, end := clusterRange(g, len(para))
				gid = blankEmoji(out.Face, para[start:end])
			}
			var text []rune
			if c := g.TextIndex(); c != cluster {
				cluster = c
				start, end := clusterRange(g, len(para))
				text = para[start:end]
			}
			t.Glyphs[k] = st.runText.GlyphRunes(gid, pen+st.toPoints(g.XOffset), text)
			t.SetGlyphY(k, st.toPoints(-g.YOffset))
			pen += st.toPoints(g.Advance)
		}
		st.runText.Finish(t)
		line.Runs = append(line.Runs, t)
		x += pen
	}
	line.Width = x
	return line, nil
}

// glyphID narrows a go-text glyph index to an sfnt one. sfnt glyph indices
// are 16-bit (ISO/IEC 14496-22, maxp numGlyphs); anything wider is no glyph
// of the face and draws .notdef.
func glyphID(g font.GID) uint16 {
	if g > math.MaxUint16 {
		return 0
	}
	return uint16(g)
}

// hangTrailingSpaces zeroes the advance of every space at the logical end of
// a line, so trailing spaces hang (CSS Text 3, 4.1.3). go-text's wrapper
// trims the last one only.
func hangTrailingSpaces(runs shaping.Line, para []rune, dir di.Direction) {
	for i := len(runs) - 1; i >= 0; i-- {
		out := &runs[i]
		if out.Direction.Progression() != dir.Progression() {
			return
		}
		n := len(out.Glyphs)
		stopped := false
		for k := range n {
			gi := n - 1 - k
			if out.Direction.Progression() == di.TowardTopLeft {
				gi = k
			}
			g := &out.Glyphs[gi]
			start, end := clusterRange(*g, len(para))
			if start == end || !allHanging(para[start:end]) {
				stopped = true
				break
			}
			g.Advance = 0
		}
		out.RecomputeAdvance()
		if stopped {
			return
		}
	}
}

// allHanging reports whether every rune of rs is a space that hangs at the
// end of a line: a space separator other than the no-break spaces.
func allHanging(rs []rune) bool {
	for _, r := range rs {
		switch r {
		case '\u00A0', '\u2007', '\u202F':
			return false
		}
		if !unicode.Is(unicode.Zs, r) {
			return false
		}
	}
	return true
}

// report returns the call's [Report].
func (st *layoutState) report() Report {
	var rep Report
	if len(st.missing) > 0 {
		rep.MissingGlyphs = slices.Sorted(maps.Keys(st.missing))
	}
	if len(st.emoji) > 0 {
		rep.MissingEmoji = slices.Sorted(maps.Keys(st.emoji))
	}
	if len(st.defaultInstances) > 0 {
		for _, name := range slices.Sorted(maps.Keys(st.defaultInstances)) {
			rep.DefaultInstances = append(rep.DefaultInstances, st.defaultInstances[name])
		}
	}
	return rep
}

// blankEmoji returns the glyph that replaces a .notdef glyph of face
// drawing the characters of cluster: the face's space glyph when each of
// them is an emoji or default ignorable, so a missing emoji draws blank
// (see [Report.MissingEmoji]), else 0, the .notdef glyph itself.
func blankEmoji(face *font.Face, cluster []rune) uint16 {
	if face == nil || len(cluster) == 0 {
		return 0
	}
	emoji := false
	for _, r := range cluster {
		switch {
		case isEmoji(r):
			emoji = true
		case harfbuzz.IsDefaultIgnorable(r):
		default:
			return 0
		}
	}
	if !emoji {
		return 0
	}
	if gid, ok := face.NominalGlyph(' '); ok {
		return glyphID(gid)
	}
	return 0
}
