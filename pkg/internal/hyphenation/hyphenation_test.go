package hyphenation

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
)

// hyphenated returns word with a hyphen at each point l finds.
func hyphenated(l *Language, word string, left, right int, s *Scratch) string {
	w := []rune(word)
	pts := l.Hyphenate(nil, w, left, right, false, s)
	var b strings.Builder
	k := 0
	for i, r := range w {
		if k < len(pts) && pts[k] == i {
			b.WriteByte('-')
			k++
		}
		b.WriteRune(r)
	}
	return b.String()
}

// TestHyphenate_KnownWords checks words of each language against the
// breaks its spelling rules give: syllables, compounds split at their
// parts, double consonants divided, and the minimums kept.
func TestHyphenate_KnownWords(t *testing.T) {
	cases := map[string][]string{
		"en-US": {"al-go-rithm", "in-for-ma-tion", "lan-guage", "beau-ti-ful", "com-mu-ni-ca-tion", "un-der-stand-ing", "type-set-ting", "hy-phen-ation", "every-thing", "rhythm"},
		"en-GB": {"or-gan-isa-tion", "be-ha-viour", "pro-gramme", "how-ever", "some-thing", "through-out", "ma-nu-script", "uni-ver-sity"},
		"de":    {"Recht-schrei-bung", "Wör-ter-buch", "Zu-sam-men-ar-beit", "Stra-ße", "Schiff-fahrt", "Kin-der-gar-ten", "Ge-schwin-dig-keit", "Uni-ver-si-tät", "Fuß-ball-welt-meis-ter-schaft", "Ver-ant-wor-tung", "Ge-sell-schaft"},
		"fr":    {"gou-ver-ne-ment", "dé-ve-lop-pe-ment", "pho-to-gra-phie", "an-ti-cons-ti-tu-tion-nel-le-ment", "élec-tri-ci-té", "or-di-na-teur", "trans-port", "œuvre"},
		"es":    {"mur-cié-la-go", "in-for-ma-ción", "de-sa-rro-llo", "fe-rro-ca-rril", "lle-ga-da", "pe-rro", "cons-ti-tu-ción", "cho-co-la-te", "ae-ro-puer-to", "gui-ta-rra"},
		"it":    {"bi-blio-te-ca", "in-for-ma-zio-ne", "svi-lup-po", "gnoc-chi", "piz-ze-ria", "gior-na-le", "zuc-che-ro", "cap-pel-lo", "ac-qua", "scien-za"},
		"pt":    {"in-for-ma-ção", "com-pu-ta-dor", "pás-saro", "por-tu-guês", "co-ra-ção", "ex-tra-or-di-ná-rio", "nas-cer", "carro"},
		"nl":    {"woor-den-boek", "ont-wik-ke-ling", "in-for-ma-tie", "ge-meen-te-raad", "zie-ken-huis", "ver-ant-woor-de-lijk-heid", "kin-de-ren", "po-li-tie", "cho-co-la-de"},
	}
	var s Scratch
	for tag, words := range cases {
		l := For(tag)
		if l == nil {
			t.Fatalf("For(%q) = nil", tag)
		}
		for _, want := range words {
			if got := hyphenated(l, strings.ReplaceAll(want, "-", ""), 0, 0, &s); got != want {
				t.Errorf("%s: %s, want %s", tag, got, want)
			}
		}
	}
}

// TestHyphenate_Exceptions checks that a word of the exception list
// breaks where the list says, not where the patterns would.
func TestHyphenate_Exceptions(t *testing.T) {
	var s Scratch
	for _, c := range []struct{ tag, want string }{
		{"en-US", "present"}, {"en-US", "project"}, {"en-US", "as-so-ciate"}, {"en-US", "ta-ble"},
		{"en-GB", "uni-ver-sity"}, {"pt", "hard-ware"}, {"pt", "soft-ware"},
		{"nl", "meest-al"}, {"nl", "spie-gel-ei"},
	} {
		if got := hyphenated(For(c.tag), strings.ReplaceAll(c.want, "-", ""), 0, 0, &s); got != c.want {
			t.Errorf("%s: %s, want %s", c.tag, got, c.want)
		}
	}
}

// TestHyphenate_Refuses checks the words left whole: a digit or a
// character outside the alphabet, a word longer than MaxWord, a word
// shorter than the minimums.
func TestHyphenate_Refuses(t *testing.T) {
	var s Scratch
	en := For("en")
	for _, w := range []string{"informa7ion", "informaçion", "infor.mation", "inforḿation", "a", "", strings.Repeat("information", 12)} {
		if pts := en.Hyphenate(nil, []rune(w), 0, 0, false, &s); len(pts) > 0 {
			t.Errorf("%q: %v, want none", w, pts)
		}
	}
	if pts := For("es").Hyphenate(nil, []rune("pingüino"), 0, 0, false, &s); len(pts) > 0 {
		t.Errorf("pingüino: %v: ü is outside the Spanish patterns' alphabet", pts)
	}
}

// TestHyphenate_ForeignLetters checks that a letter outside the
// alphabet, read as foreign, counts as one no pattern holds, the patterns
// around it breaking the word, where a digit still keeps it whole.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, Writer breaks
//     Italian and Spanish words of letters the hyph-utf8 patterns lack
//     at the points the patterns give around them: "respon-sabilità",
//     "opportu-nità", "universi-tà", "possibili-tà", "mercole-dì",
//     "vergüen-za", "antigüe-dad", "lingüísti-ca", "ambigüe-dad",
//     "paragüe-ro", "nicara-güense", "pedigüe-ño", "halagüe-ño".
func TestHyphenate_ForeignLetters(t *testing.T) {
	var s Scratch
	for _, tc := range []struct{ tag, word, want string }{
		{"it", "responsabilità", "re-spon-sa-bi-li-tà"},
		{"it", "mercoledì", "mer-co-le-dì"},
		{"es", "vergüenza", "ver-güen-za"},
		{"es", "nicaragüense", "ni-ca-ra-güen-se"},
	} {
		l := For(tc.tag)
		w := []rune(tc.word)
		if pts := l.Hyphenate(nil, w, 0, 0, false, &s); len(pts) > 0 {
			t.Errorf("%s not foreign: %v, want none", tc.word, pts)
		}
		pts := l.Hyphenate(nil, w, 0, 0, true, &s)
		var b strings.Builder
		k := 0
		for i, r := range w {
			if k < len(pts) && pts[k] == i {
				b.WriteByte('-')
				k++
			}
			b.WriteRune(r)
		}
		if b.String() != tc.want {
			t.Errorf("%s foreign: %s, want %s", tc.word, b.String(), tc.want)
		}
	}
	if pts := For("it").Hyphenate(nil, []rune("responsabilità7"), 0, 0, true, &s); len(pts) > 0 {
		t.Errorf("a digit: %v, want none", pts)
	}
}

// TestHyphenate_CaseAndMinimums checks that letters compare case-folded
// and that the caller's minimums replace the language's.
func TestHyphenate_CaseAndMinimums(t *testing.T) {
	var s Scratch
	en := For("en-US")
	if got := hyphenated(en, "INFORMATION", 0, 0, &s); got != "IN-FOR-MA-TION" {
		t.Errorf("upper case: %s", got)
	}
	if got := hyphenated(For("de"), "STRASSE", 0, 0, &s); got != "STRAS-SE" {
		t.Errorf("German upper case: %s", got)
	}
	if got := hyphenated(en, "information", 3, 5, &s); got != "infor-mation" {
		t.Errorf("minimums 3, 5: %s", got)
	}
	if l, r := en.Minimums(); l != 2 || r != 3 {
		t.Errorf("en-us minimums %d, %d, want 2, 3", l, r)
	}
	if l, r := For("fr").Minimums(); l != 2 || r != 2 {
		t.Errorf("fr minimums %d, %d, want 2, 2", l, r)
	}
}

// TestFor checks the tags each language answers.
func TestFor(t *testing.T) {
	for tag, want := range map[string]string{
		"en": "en-us", "en-US": "en-us", "EN_us": "en-us", "en-Latn-US": "en-us", "en-AU": "en-gb", "en-GB": "en-gb", "en-gb-oxendict": "en-gb", "en-CA": "en-gb",
		"de": "de-1996", "de-DE": "de-1996", "de-AT": "de-1996", "de-CH": "de-1996", "de-DE-1901": "de-1996", "fr-CA": "fr", "es-419": "es",
		"it-IT": "it", "pt-BR": "pt", "pt-PT": "pt", "nl-BE": "nl",
	} {
		l := For(tag)
		if l == nil || l.Name() != want {
			t.Errorf("For(%q) = %v, want %s", tag, l, want)
		}
	}
	for _, tag := range []string{"", "x", "da", "sv-SE", "eng", "english"} {
		if l := For(tag); l != nil {
			t.Errorf("For(%q) = %s, want nil", tag, l.Name())
		}
	}
}

// TestHyphenate_NoAllocation checks that a loaded language hyphenates a
// word without allocating.
func TestHyphenate_NoAllocation(t *testing.T) {
	var s Scratch
	de := For("de")
	w := []rune("Fußballweltmeisterschaft")
	dst := make([]int, 0, 16)
	if n := testing.AllocsPerRun(100, func() { dst = de.Hyphenate(dst[:0], w, 0, 0, false, &s) }); n != 0 {
		t.Errorf("%v allocations a word", n)
	}
}

// TestHyphenate_Concurrent loads and reads every language from several
// goroutines at once: run under -race.
func TestHyphenate_Concurrent(t *testing.T) {
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			var s Scratch
			for _, tag := range []string{"en-US", "en-GB", "de", "fr", "es", "it", "pt", "nl"} {
				For(tag).Hyphenate(nil, []rune("information"), 0, 0, false, &s)
			}
		})
	}
	wg.Wait()
}

// liang hyphenates word by the pattern list itself, read with no trie:
// the reference the packed form must agree with.
type liang struct {
	pats  map[string][]byte
	maxLn int
}

var digits = regexp.MustCompile(`[0-9]`)

func readLiang(t *testing.T, name string) *liang {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("patterns", name))
	if err != nil {
		t.Fatal(err)
	}
	l := &liang{pats: map[string][]byte{}}
	for _, f := range strings.Fields(string(data)) {
		var vec []byte
		pending := byte(0)
		for _, r := range f {
			if r >= '0' && r <= '9' {
				pending = byte(r - '0')
				continue
			}
			vec = append(vec, pending)
			pending = 0
		}
		vec = append(vec, pending)
		key := digits.ReplaceAllString(f, "")
		l.pats[key] = vec
		l.maxLn = max(l.maxLn, len([]rune(key)))
	}
	return l
}

func (l *liang) points(word string, left, right int) []int {
	w := []rune("." + strings.ToLower(word) + ".")
	lv := make([]byte, len(w)+1)
	for i := range w {
		for j := i + 1; j <= len(w) && j-i <= l.maxLn; j++ {
			if vec, ok := l.pats[string(w[i:j])]; ok {
				for t, v := range vec {
					lv[i+t] = max(lv[i+t], v)
				}
			}
		}
	}
	var pts []int
	n := len(w) - 2
	for k := left; k <= n-right; k++ {
		if lv[k+1]&1 == 1 {
			pts = append(pts, k)
		}
	}
	return pts
}

// TestPacked_AgreesWithSources checks the packed trie of each language
// against its pattern list read directly, on every pattern's letters
// taken as a word and on those letters doubled: the packed form is the
// sources' and nothing else.
func TestPacked_AgreesWithSources(t *testing.T) {
	var s Scratch
	for _, tag := range []string{"en-us", "en-gb", "de-1996", "fr", "es", "it", "pt", "nl"} {
		l := For(tag)
		ref := readLiang(t, "hyph-"+tag+".pat.txt")
		left, right := l.Minimums()
		excs := map[string]bool{}
		if data, err := os.ReadFile(filepath.Join("patterns", "hyph-"+tag+".hyp.txt")); err == nil {
			for _, e := range strings.Fields(string(data)) {
				excs[strings.ReplaceAll(e, "-", "")] = true
			}
		}
		words := 0
		for key := range ref.pats {
			w := strings.Trim(key, ".")
			if strings.ContainsAny(w, ".-") || len([]rune(w)) < 2 {
				continue
			}
			for _, word := range []string{w, w + w} {
				if excs[word] {
					continue
				}
				got := l.Hyphenate(nil, []rune(word), 0, 0, false, &s)
				if want := ref.points(word, left, right); !slices.Equal(got, want) {
					t.Errorf("%s %q: %v, want %v", tag, word, got, want)
				}
				words++
			}
		}
		if words < 100 {
			t.Errorf("%s: %d words checked", tag, words)
		}
	}
}

// TestParse_RefusesDamagedData checks that every prefix of a packed trie
// is refused rather than read past its end.
func TestParse_RefusesDamagedData(t *testing.T) {
	for _, data := range []string{packedIT, packedPT} {
		for n := range len(data) {
			l := &Language{name: "damaged", data: data[:n]}
			if l.load() {
				t.Fatalf("a prefix of %d bytes loads", n)
			}
			var s Scratch
			if pts := l.Hyphenate(nil, []rune("information"), 0, 0, false, &s); len(pts) > 0 {
				t.Fatalf("a prefix of %d bytes hyphenates", n)
			}
		}
	}
}
