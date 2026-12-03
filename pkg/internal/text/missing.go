package text

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/go-text/typesetting/harfbuzz"
	"github.com/go-text/typesetting/shaping"

	"github.com/gotenberg/litho/pkg/internal/symbolfont"
)

// maxSubstitutions caps the families a [Substitutions] holds. Memory
// guard, not spec-mandated: a document sets its text in a few dozen
// families, and one that names more keeps the families whose keys sort
// first, whatever the order its text is laid out in, so the list a
// conversion reports does not depend on which layout ran first.
const maxSubstitutions = 256

// maxSubstitutionFaces caps the families a [Substitutions] counts as
// drawing one missing family. Memory guard, not spec-mandated: the text of
// a family draws in its stand-in and, for the scripts the stand-in lacks,
// in a face or two more; past the cap the families whose names sort first
// are kept.
const maxSubstitutionFaces = 16

// maxSubstitutionNameBytes caps the bytes of a family name a
// [Substitutions] keeps, cut on a character boundary. Memory guard, not
// spec-mandated: a family name of real use is a few dozen bytes, and the
// list must not keep a document's kilobytes of name alive.
const maxSubstitutionNameBytes = 256

// Substitution is a family the text of one conversion was set in that no
// face of the family drew.
type Substitution struct {
	// Family is the family as the source names it.
	Family string
	// Replacement is the family of the face that drew most of its
	// printed characters; between two that drew as many, the one whose
	// name sorts first.
	Replacement string
	// Compatible reports that Replacement is one of Family's
	// metric-compatible families (see [Fonts.Match]).
	Compatible bool
}

// Substitutions records, for one conversion, the families its text was set
// in that no face drew, and the faces that drew them instead. An index
// [Fonts.Recording] returns writes into it as it lays text out. The zero
// value is empty and ready; it is safe for concurrent use.
type Substitutions struct {
	mu sync.Mutex
	// keys holds the family keys recorded, sorted; byKey their entries.
	keys  []string
	byKey map[string]*substitution
}

// substitution is one family of a [Substitutions].
type substitution struct {
	// name is the spelling of the family that sorts first of those met.
	name string
	// drawn counts the printed characters of the family each replacement
	// family drew, by its name.
	drawn map[string]int
}

// sourceFamily is a concrete family of a list as the source names it:
// its name without quotes, and its key.
type sourceFamily struct {
	name, key string
}

// systemKeywords are the keys of the names a CSS font-family list gives
// the system's own face or a generic family litho does not resolve as
// one: the system-ui aliases of WebKit and Blink, and the generic families
// of CSS Fonts 4, 2.1.1 that [genericOf] does not know. They name no
// family a document could install, and are never reported missing.
var systemKeywords = map[string]bool{
	"-apple-system": true, "blinkmacsystemfont": true,
	"ui-serif": true, "ui-sans-serif": true, "ui-monospace": true, "ui-rounded": true,
	"emoji": true, "fangsong": true,
}

// sourceFamilies returns the concrete families of families, a list
// [BrowserFamilies] may have rewritten, as the source named them: without
// the families [BrowserFamilies] inserts and the [systemKeywords], up to
// the first generic family, past which no family of the list is reached.
// [chromiumMathFamily], which [BrowserFamilies] puts in the place of the
// math generic family, counts as that generic family: a list cannot tell
// it from the family named by itself.
func sourceFamilies(families []string) []sourceFamily {
	var out []sourceFamily
	for _, name := range withoutBrowserDefaults(families) {
		if genericOf(name) != genericNone {
			break
		}
		key := familyKey(name)
		if key == mathFamilyKey {
			break
		}
		if key == "" || systemKeywords[key] {
			continue
		}
		name = strings.TrimSpace(name)
		if len(name) >= 2 && name[0] == '"' && name[len(name)-1] == '"' {
			name = strings.TrimSpace(name[1 : len(name)-1])
		}
		out = append(out, sourceFamily{name: strings.Clone(name), key: key})
	}
	return slices.Clip(out)
}

// Recording returns an index for one conversion that matches and lays out
// as f, and records in s each family the text it lays out was set in that
// no face drew (see [Substitutions]). The overlays made from it record
// into s too. f is not modified; with s nil, or on nil, it returns f.
func (f *Fonts) Recording(s *Substitutions) *Fonts {
	if f == nil || s == nil {
		return f
	}
	o := f.overlayWith(f.set, f.plain, f.inst)
	o.subs = s
	return o
}

// Unrecorded returns an index that matches and lays out as f and records
// nothing, for the text a converter shapes to measure a unit or a default
// face rather than to print it: the advance of "0" that the CSS ch unit
// stands for, the digits that size a spreadsheet's columns. It returns f
// when f records nothing.
func (f *Fonts) Unrecorded() *Fonts {
	if f == nil || f.subs == nil {
		return f
	}
	o := f.overlayWith(f.set, f.plain, f.inst)
	o.subs = nil
	return o
}

// present reports whether a face of the family of key draws for f: an
// indexed face, or a document face of [Fonts.WithFaces].
func (f *Fonts) present(key string) bool {
	if len(f.byFamily[key]) > 0 {
		return true
	}
	if f.set != nil {
		if _, ok := f.set.families[key]; ok {
			return true
		}
	}
	return false
}

// missingFamily returns the family of src, the source families of style,
// that no face of f draws and whose text the conversion reports as set in
// a missing family, nil for none.
//
// Under [FallbackChromium] the list is CSS's (CSS Fonts 4, 5): its text
// draws in the first available family, so none is missing while one family
// of the list is available; else the first family whose metric-compatible
// family is installed is missing, the fontconfig alias Chromium draws it
// with; else the first family, which a generic family or the default
// font draws. Under the other rules the source sets a run in its first
// family alone, the rest of the list being the converter's stand-ins: that
// family is missing when it is not available. A symbol font that a
// converter draws in OpenSymbol, which it puts before the symbol font, is
// that symbol font.
func (f *Fonts) missingFamily(src []sourceFamily, style *Style, primary *Face) *sourceFamily {
	if len(src) == 0 || primary == nil || primary.doc != nil {
		return nil
	}
	if style.Fallback.rule() != FallbackChromium {
		first := &src[0]
		if len(src) > 1 && first.key == openSymbolKey && symbolfont.Recodes(src[1].name) {
			first = &src[1]
		}
		if f.present(first.key) {
			return nil
		}
		return first
	}
	for i := range src {
		if f.present(src[i].key) {
			return nil
		}
	}
	for i := range src {
		for _, alias := range metricAliases[src[i].key] {
			if f.present(alias) {
				return &src[i]
			}
		}
	}
	return &src[0]
}

// mathFamilyKey is the key of [chromiumMathFamily].
var mathFamilyKey = familyKey(chromiumMathFamily)

// openSymbolKey is the key of OpenSymbol, the face converters draw a
// symbol font's codes in when the font is missing.
var openSymbolKey = familyKey("OpenSymbol")

// printed returns the characters of text that print: neither white space
// nor default ignorable.
func printed(text []rune) int {
	n := 0
	for _, r := range text {
		if !unicode.IsSpace(r) && !harfbuzz.IsDefaultIgnorable(r) {
			n++
		}
	}
	return n
}

// add records n printed characters of the family src drawn by a face of
// the family replacement.
func (s *Substitutions) add(src *sourceFamily, replacement string, n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.byKey[src.key]
	if e == nil {
		i, _ := slices.BinarySearch(s.keys, src.key)
		if len(s.keys) >= maxSubstitutions {
			if i >= len(s.keys) {
				return
			}
			last := s.keys[len(s.keys)-1]
			delete(s.byKey, last)
			s.keys = s.keys[:len(s.keys)-1]
		}
		if s.byKey == nil {
			s.byKey = make(map[string]*substitution)
		}
		e = &substitution{name: cutName(src.name), drawn: make(map[string]int)}
		s.byKey[src.key] = e
		s.keys = slices.Insert(s.keys, i, src.key)
	} else if src.name < e.name {
		e.name = cutName(src.name)
	}
	if _, ok := e.drawn[replacement]; !ok && len(e.drawn) >= maxSubstitutionFaces {
		largest := ""
		for name := range e.drawn {
			largest = max(largest, name)
		}
		if replacement > largest {
			return
		}
		delete(e.drawn, largest)
	}
	e.drawn[replacement] += n
}

// cutName returns name cut to [maxSubstitutionNameBytes] on a character
// boundary, a copy.
func cutName(name string) string {
	if len(name) > maxSubstitutionNameBytes {
		n := maxSubstitutionNameBytes
		for n > 0 && !utf8.RuneStart(name[n]) {
			n--
		}
		name = name[:n]
	}
	return strings.Clone(name)
}

// List returns the families recorded, sorted by name, then by key.
func (s *Substitutions) List() []Substitution {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Substitution, 0, len(s.keys))
	for _, key := range s.keys {
		e := s.byKey[key]
		best, most := "", -1
		for name, n := range e.drawn {
			if n > most || n == most && name < best {
				best, most = name, n
			}
		}
		out = append(out, Substitution{Family: e.name, Replacement: best, Compatible: slices.Contains(metricAliases[key], familyKey(best))})
	}
	slices.SortStableFunc(out, func(a, b Substitution) int { return cmp.Compare(a.Family, b.Family) })
	return out
}

// isClone reports whether fc is a face of a metric-compatible family of
// the family of key.
func isClone(fc *Face, key string) bool {
	for _, alias := range metricAliases[key] {
		if slices.Contains(fc.keys, alias) {
			return true
		}
	}
	return false
}

// noteMissing records the printed characters of in, an item of the run of
// s, when s sets its text in a missing family: the family of the face that
// draws in (see [Substitutions]). Where a metric-compatible family stands
// in for the missing one, a character it lacks, which another face draws,
// is not counted: it is taken for one the original lacks too, as a present
// family lacks a character its fallback draws. A clone can cover less than
// its original (Liberation Sans has no Arabic, Arial has), and such text
// goes unrecorded.
func (st *layoutState) noteMissing(s *styleState, in *shaping.Input) {
	if s.missing == nil || st.fonts.subs == nil {
		return
	}
	fc := st.byFace[in.Face]
	if fc == nil || s.clone && fc != s.primary {
		return
	}
	if n := printed(in.Text[in.RunStart:in.RunEnd]); n > 0 {
		st.fonts.subs.add(s.missing, fc.Family(), n)
	}
}
