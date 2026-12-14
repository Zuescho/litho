package odt

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
)

// TestConvert_Hyphenation maps fo:hyphenate and Writer's limits onto the
// text styles: hyphens: auto with the counts the style sets, Writer's
// defaults (2, 2, 5) for the ones it leaves out, a hyphen-minus at the
// line end; hyphens: manual where hyphenation is off; the ladder count on
// the paragraph.
func TestConvert_Hyphenation(t *testing.T) {
	auto := `<style:style style:name="H" style:family="paragraph"><style:paragraph-properties fo:hyphenation-ladder-count="2"/><style:text-properties fo:hyphenate="true" fo:hyphenation-remain-char-count="3" loext:hyphenation-no-caps="true"/></style:style>` +
		`<style:style style:name="D" style:family="paragraph"><style:text-properties fo:hyphenate="true"/></style:style>` +
		`<style:style style:name="F" style:family="text"><style:text-properties fo:hyphenate="false"/></style:style>`
	b := newTestBuilder(t, doc{contentAuto: auto, body: `<text:p text:style-name="H">set<text:span text:style-name="F">off</text:span></text:p>` +
		`<text:p text:style-name="D">defaults</text:p><text:p>plain</text:p>`})
	root, _ := b.document(odfBody(b))
	got := map[string]*css.Style{}
	var ladders []uint8
	walkNodes(root, func(n *layout.Node) {
		if n.Kind == layout.Text && n.Style != nil {
			got[n.Text] = n.Style
		}
		if n.Kind == layout.Element && n.Style != nil && n.Style.Display == css.Block {
			ladders = append(ladders, n.Style.HyphenateLadder)
		}
	})
	dash := css.HyphenateCharacter{Given: true, Text: "-"}
	for _, c := range []struct {
		text   string
		hy     css.Hyphens
		lim    css.HyphenateLimitChars
		noCaps bool
	}{
		{"set", css.HyphensAuto, css.HyphenateLimitChars{Word: 5, Before: 3, After: 2}, true},
		{"off", css.HyphensManual, css.HyphenateLimitChars{}, false},
		{"defaults", css.HyphensAuto, css.HyphenateLimitChars{Word: 5, Before: 2, After: 2}, false},
		{"plain", css.HyphensManual, css.HyphenateLimitChars{}, false},
	} {
		st := got[c.text]
		if st == nil {
			t.Fatalf("%s: no text node", c.text)
		}
		if st.Hyphens != c.hy || st.HyphenateLimitChars != c.lim || st.HyphenateNoCaps != c.noCaps {
			t.Errorf("%s: hyphens %v, limits %+v, no caps %v; want %v, %+v, %v", c.text, st.Hyphens, st.HyphenateLimitChars, st.HyphenateNoCaps, c.hy, c.lim, c.noCaps)
		}
		if c.hy == css.HyphensAuto && st.HyphenateCharacter != dash {
			t.Errorf("%s: hyphenate-character %+v, want %+v", c.text, st.HyphenateCharacter, dash)
		}
	}
	found := false
	for _, l := range ladders {
		found = found || l == 2
	}
	if !found {
		t.Errorf("no paragraph has the ladder count 2: %v", ladders)
	}
}

// TestConvert_HyphenatesForeignLetters locks that Writer's hyphenation
// breaks an Italian word holding a letter the patterns lack (see
// [hyphenation.Language.Hyphenate] and the layout's wordHyphen).
func TestConvert_HyphenatesForeignLetters(t *testing.T) {
	content := `<style:style style:name="Y" style:family="paragraph"><style:text-properties fo:hyphenate="true" fo:language="it" fo:country="IT"/></style:style>`
	page := `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="2.6cm" fo:page-height="10cm" fo:margin-top="1cm" fo:margin-bottom="1cm" fo:margin-left="0.5cm" fo:margin-right="0.5cm"/></style:page-layout>`
	d := convertDoc(t, doc{autoStyles: page, masters: `<style:master-page style:name="Standard" style:page-layout-name="pm1"/>`, contentAuto: content,
		body: `<text:p text:style-name="Y">responsabilità</text:p>`}.pack(t), office.Options{})
	got := lines(d.Pages[0])
	if len(got) < 2 || !strings.HasSuffix(got[0].text, "-") {
		t.Errorf("lines %+v, want the word hyphenated", got)
	}
}
