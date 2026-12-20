package html

import (
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// textColor returns the colour of the first glyph run of pg holding s.
func textColor(t *testing.T, pg *typeset.Page, s string) typeset.Color {
	t.Helper()
	var found *typeset.Text
	var walk func(fs []typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Group:
				walk(v.Content)
			case *typeset.Text:
				var b strings.Builder
				for gi := range v.Glyphs {
					b.WriteString(v.GlyphText(gi))
				}
				if found == nil && strings.Contains(b.String(), s) {
					found = v
				}
			}
		}
	}
	walk(pg.Content)
	if found == nil {
		t.Fatalf("no run holds %q", s)
	}
	return found.Color
}

var (
	textRed  = typeset.Color{R: 1, A: 1}
	textBlue = typeset.Color{B: 1, A: 1}
)

func TestShadow_FlatTree(t *testing.T) {
	t.Parallel()
	// HTML Standard, 13.2.6.4.4; DOM Standard, 4.2.2: a declarative shadow
	// root replaces its host's children by its shadow tree, each slot
	// showing the children its name selects, or its own children when
	// none; a template where none attaches stays a template.
	tests := []struct {
		name, src, want string
	}{
		{"slots by name", `<div><template shadowrootmode="open">[<slot name="t"></slot>|<slot></slot>]</template>B<span slot="t">A</span>C</div>`, "[A|BC]"},
		{"closed alike", `<div><template shadowrootmode="closed">[<slot></slot>]</template>A</div>`, "[A]"},
		{"fallback of an empty slot", `<div><template shadowrootmode="open">[<slot name="x">F</slot>]</template>A</div>`, "[F]"},
		{"first slot of a name", `<div><template shadowrootmode="open">[<slot></slot>|<slot>F</slot>]</template>A</div>`, "[A|F]"},
		{"unassigned child hidden", `<div><template shadowrootmode="open">[<slot name="y"></slot>]</template><b slot="z">A</b></div>`, "[]"},
		{"first template wins", `<div><template shadowrootmode="open">[1]</template><template shadowrootmode="open">[2]</template></div>`, "[1]"},
		{"no valid host", `<table><template shadowrootmode="open">[1]</template></table>`, ""},
		{"no shadowrootmode", `<div><template>[1]</template>A</div>`, "A"},
		{"other mode value", `<div><template shadowrootmode="none">[1]</template>A</div>`, "A"},
		{"custom element", `<x-card><template shadowrootmode="OPEN">[<slot></slot>]</template>A</x-card>`, "[A]"},
		{"invalid custom name", `<xcard><template shadowrootmode="open">[1]</template>A</xcard>`, "A"},
		{"nested roots", `<div><template shadowrootmode="open">[<span><template shadowrootmode="open">(<slot></slot>)</template><slot></slot></span>]</template>A</div>`, "[(A)]"},
		{"plain slot element", `<slot>A</slot>`, "A"},
		{"a light slot unassigned", `<div><template shadowrootmode="open">[<slot></slot>]</template><slot slot="q">L</slot></div>`, "[]"},
		{"a light slot is a plain slottable", `<div><template shadowrootmode="open">[<slot></slot>]</template><slot>L</slot></div>`, "[L]"},
		{"slot in its own fallback", `<div><template shadowrootmode="open">[<slot name="a"><slot name="a">F</slot></slot>]</template>A</div>`, "[F]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			doc := convertDoc(t, `<!DOCTYPE html><body style="margin: 0">`+tt.src, Options{})
			got := strings.ReplaceAll(pageText(doc.Pages[0]), " ", "")
			if got != tt.want {
				t.Errorf("text %q, want %q", got, tt.want)
			}
		})
	}
}

func TestShadow_InheritsThroughTheFlatTree(t *testing.T) {
	t.Parallel()
	// CSS Scoping 1, 2.3: a slotted element inherits from its slot, a
	// top-level node of a shadow tree from its host.
	src := `<!DOCTYPE html><div style="color: blue"><template shadowrootmode="open">TOP<p style="color: red"><slot></slot></p></template><span>SLOTTED</span></div>`
	doc := convertDoc(t, src, Options{})
	if c := textColor(t, doc.Pages[0], "SLOTTED"); c != textRed {
		t.Errorf("slotted text %v, want red from its slot's parent", c)
	}
	if c := textColor(t, doc.Pages[0], "TOP"); c != textBlue {
		t.Errorf("shadow text %v, want blue from its host", c)
	}
}

func TestShadow_Bounded(t *testing.T) {
	t.Parallel()
	// Ten thousand sibling roots attach; ten thousand nested ones stop at
	// the parser's nesting cap.
	var b strings.Builder
	b.WriteString("<!DOCTYPE html>")
	for range 10000 {
		b.WriteString(`<span><template shadowrootmode="open">x<slot></slot></template>y</span>`)
	}
	doc := convertDoc(t, b.String(), Options{})
	if got := strings.Count(pageText(doc.Pages[0]), "x"); got == 0 {
		t.Errorf("no shadow tree drawn")
	}
	b.Reset()
	b.WriteString("<!DOCTYPE html>")
	for range 10000 {
		b.WriteString(`<div><template shadowrootmode="open"><slot></slot>`)
	}
	_, _, _, err := parseDocument([]byte(b.String()))
	if err != nil && !errors.Is(err, ErrTooDeep) {
		t.Errorf("nested roots: %v", err)
	}
}

func TestShadow_CountsTowardTheElementCap(t *testing.T) {
	t.Parallel()
	// The elements of a shadow tree are the document's, detached from its
	// tree: the cap and the budget count them.
	src := `<!DOCTYPE html><div><template shadowrootmode="open"><b></b><b></b><b></b><b></b></template></div>`
	doc, _, shadows, err := parseDocument([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := scanDocument(t.Context(), doc, shadows, documentURL, 7); !errors.Is(err, ErrTooManyElements) {
		t.Errorf("scan under a cap of 7: %v, want ErrTooManyElements", err)
	}
	if _, err := scanDocument(t.Context(), doc, shadows, documentURL, 8); err != nil {
		t.Errorf("scan under a cap of 8: %v", err)
	}
	plain, _ := treeCost(doc)
	charged, err := chargeTree(t.Context(), doc, shadows, len(src))
	if err != nil {
		t.Fatal(err)
	}
	if charged < plain+4*elementCost {
		t.Errorf("charged %d, want the shadow tree's four elements over %d", charged, plain)
	}
}

func TestShadow_TopLevelIsNoRoot(t *testing.T) {
	t.Parallel()
	src := `<!DOCTYPE html><style>:root { color: red }</style><div style="color: blue"><template shadowrootmode="open"><span>IN</span></template></div>`
	doc := convertDoc(t, src, Options{})
	if c := textColor(t, doc.Pages[0], "IN"); c != textBlue {
		t.Errorf("shadow text %v, want blue: its top-level span is no :root", c)
	}
}

func TestShadow_StylesStayInTheirTree(t *testing.T) {
	t.Parallel()
	// CSS Scoping 1, 3.1: a shadow tree's style sheets apply in it alone,
	// and the document's do not reach into it; a slotted element is the
	// document's, styled by the document's sheets.
	src := `<!DOCTYPE html><style>span { color: red }</style>` +
		`<div style="color: blue"><template shadowrootmode="open"><style>b { color: red }</style><span>INNER</span><slot></slot></template>` +
		`<b>BOLD</b></div>`
	doc := convertDoc(t, src, Options{})
	for _, s := range []string{"INNER", "BOLD"} {
		if c := textColor(t, doc.Pages[0], s); c != textBlue {
			t.Errorf("%s: %v, want blue", s, c)
		}
	}
}

func TestShadow_CrossTreeSelectors(t *testing.T) {
	t.Parallel()
	// CSS Scoping 1, 3.2; CSS Shadow Parts 1, 4 and 5; CSS Cascade 5, 6.1.
	// Each case colours the run X blue when the rule reaches it as the
	// clause says, red otherwise.
	host := func(css, inner, light string) string {
		return `<body style="color: red"><div class="h"><template shadowrootmode="open"><style>` + css + `</style>` + inner + `</template>` + light + `</div>`
	}
	tests := []struct {
		name, src string
	}{
		{":host", host(`:host { color: blue }`, `X`, ``)},
		{":host() matches the host's compound", host(`:host(.h) { color: blue } :host(.other) { color: red }`, `X`, ``)},
		{":host-context() reaches the ancestors", `<body style="color: red"><section class="ctx"><div><template shadowrootmode="open"><style>:host-context(.ctx) { color: blue }</style>X</template></div></section>`},
		{"the host is featureless", host(`:host { color: blue } div:host, .h:host, *:host { color: red }`, `X`, ``)},
		{"combinators reach the host", host(`:host > span { color: blue } div > span { color: red }`, `<span>X</span>`, ``)},
		{"::slotted()", host(`::slotted(b) { color: blue } ::slotted(i) { color: red }`, `<slot></slot>`, `<b>X</b>`)},
		{"::slotted() through a slot of a slot", `<body style="color: red"><div><template shadowrootmode="open"><style>::slotted(b) { color: blue }</style><p><template shadowrootmode="open"><slot></slot></template><slot></slot></p></template><b>X</b></div>`},
		{"::part()", `<style>.h::part(a b) { color: blue }</style>` + host(``, `<span part="a b c">X</span>`, ``)},
		{"::part() wants every name", `<style>.h::part(a) { color: blue } .h::part(a z) { color: red }</style>` + host(``, `<span part="a">X</span>`, ``)},
		{"exportparts", `<style>.o::part(outer) { color: blue } .o::part(a) { color: red }</style><body style="color: red"><div class="o"><template shadowrootmode="open"><p exportparts="a: outer"><template shadowrootmode="open"><span part="a">X</span></template></p></template></div>`},
		{"outer normal declarations win", `<style>.h { color: blue }</style>` + host(`:host { color: red }`, `X`, ``)},
		{"inner important declarations win", `<style>div.h { color: red !important }</style>` + host(`:host { color: blue !important }`, `X`, ``)},
		{"slotted loses to the light tree's rules", `<style>b { color: blue }</style>` + host(`::slotted(b) { color: red }`, `<slot></slot>`, `<b>X</b>`)},
		{":defined holds for a built-in host", host(`:host(:defined) { color: blue }`, `X`, ``)},
		{"an unupgraded custom element is undefined", `<style>x-card:not(:defined) { color: blue } x-card:defined { color: red }</style><x-card>X</x-card>`},
		{"so is an element with is", `<style>p:not(:defined) { color: blue }</style><p is="x-p">X</p>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			doc := convertDoc(t, "<!DOCTYPE html>"+tt.src, Options{})
			if c := textColor(t, doc.Pages[0], "X"); c != textBlue {
				t.Errorf("X is %v, want blue", c)
			}
		})
	}
}

func TestShadow_KeyframesNamesAreTreeScoped(t *testing.T) {
	t.Parallel()
	// CSS Scoping 1, 3.5: an animation-name refers to the @keyframes of the
	// tree its declaration comes from, else of the trees around it; the
	// names a shadow tree defines stay inside it. Each case colours the run
	// X blue when the name resolves as the clause says, red otherwise.
	anim := `animation: k 1s both`
	tests := []struct {
		name, src string
	}{
		{"a ::part() rule takes its own tree's", `<style>@keyframes k { from, to { color: blue } } .h::part(p) { ` + anim + ` }</style>` +
			`<div class="h"><template shadowrootmode="open"><style>@keyframes k { from, to { color: red } }</style><span part="p">X</span></template></div>`},
		{"a shadow tree reaches the document's", `<style>@keyframes k { from, to { color: blue } }</style>` +
			`<div><template shadowrootmode="open"><style>span { ` + anim + ` }</style><span>X</span></template></div>`},
		{"a shadow tree's own first", `<style>@keyframes k { from, to { color: red } }</style>` +
			`<div><template shadowrootmode="open"><style>@keyframes k { from, to { color: blue } } span { ` + anim + ` }</style><span>X</span></template></div>`},
		{"the document does not reach inside", `<style>p { color: blue; ` + anim + ` }</style><p>X</p>` +
			`<div><template shadowrootmode="open"><style>@keyframes k { from, to { color: red } }</style></template></div>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			doc := convertDoc(t, "<!DOCTYPE html>"+tt.src, Options{})
			if c := textColor(t, doc.Pages[0], "X"); c != textBlue {
				t.Errorf("X is %v, want blue", c)
			}
		})
	}
}

// TestShadow_CounterStyleNamesAreTreeScoped resolves a counter style name
// from the tree of the declaration that names it, then the trees around
// it (CSS Scoping 1, 3.5): a shadow tree's @counter-style rules serve
// list-style and counter() inside it and inside the trees it holds, and
// its own extends, ahead of the document's of the same name, and the
// document reaches none of them.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1, PDF and
//     screenshot, draws each marker and counter of this test as it
//     expects.
func TestShadow_CounterStyleNamesAreTreeScoped(t *testing.T) {
	t.Parallel()
	src := `<!DOCTYPE html><style>@counter-style base { system: cyclic; symbols: "B"; suffix: " " }` +
		`@counter-style sx { system: cyclic; symbols: "Q"; suffix: " " }</style>` +
		`<div><template shadowrootmode="open"><style>@counter-style sx { system: cyclic; symbols: "X"; suffix: " " }` +
		`@counter-style ext { system: extends sx; suffix: "> " } @counter-style extdoc { system: extends base; suffix: "] " }` +
		`p { counter-increment: c } p::before { content: counter(c, sx) "|" } .e { list-style: ext } .d { list-style: extdoc }</style>` +
		`<p>one</p><ol class="e"><li>two</li></ol><ol class="d"><li>three</li></ol>` +
		`<div><template shadowrootmode="open"><ol style="list-style: sx"><li>four</li></ol></template></div></template></div>` +
		`<ol style="list-style: sx"><li>five</li></ol>`
	doc := convertDoc(t, src, Options{})
	got := strings.Join(strings.Fields(pageText(doc.Pages[0])), " ")
	if want := "X| one X> two B] three X four Q five"; got != want {
		t.Errorf("text %q, want %q", got, want)
	}
}

func TestShadow_FragmentsNameTheDocumentTree(t *testing.T) {
	t.Parallel()
	// HTML Standard, 7.4.6.4: a fragment names an element of the document
	// tree; an ID in a shadow tree is no target, a link inside one goes to
	// the document's.
	src := `<!DOCTYPE html><a href="#s">TO-SHADOW</a> <a href="#d">TO-DOC</a>` +
		`<div><template shadowrootmode="open"><p id="s">S</p><a href="#d">FROM-SHADOW</a></template></div><p id="d">D</p>`
	doc := convertDoc(t, src, Options{})
	internal := 0
	for _, l := range doc.Pages[0].Links {
		if l.Dest != nil {
			internal++
		}
	}
	if internal != 2 {
		t.Errorf("%d internal links, want 2: to #d from the document and from the shadow tree", internal)
	}
	if !hasWarning(doc.Warnings, warn.LinkUnresolved, `"#s"`) {
		t.Errorf("no warning for #s: %+v", doc.Warnings)
	}
}

func TestShadow_LanguageAndDirectionFromTheHost(t *testing.T) {
	t.Parallel()
	// HTML Standard, 3.2.6.2 and 3.2.6.4: a top-level element of a shadow
	// tree takes its language and directionality from the host.
	src := `<!DOCTYPE html><body style="color: red"><div lang="fr" dir="rtl"><template shadowrootmode="open">` +
		`<style>span:lang(fr) { color: blue } b:dir(rtl) { color: blue }</style><span>X</span><b>Y</b></template></div>`
	doc := convertDoc(t, src, Options{})
	for _, s := range []string{"X", "Y"} {
		if c := textColor(t, doc.Pages[0], s); c != textBlue {
			t.Errorf("%s: %v, want blue", s, c)
		}
	}
}

func TestShadow_CountersFollowTheFlatTree(t *testing.T) {
	t.Parallel()
	// CSS Lists 3, 4.5: counters are instantiated and read in the order
	// of the box tree, which is the flat tree.
	src := `<!DOCTYPE html><style>p { counter-increment: n } p::before { content: counter(n) "." }</style>` +
		`<p>A</p><div><template shadowrootmode="open"><slot name="z"></slot><slot></slot></template><p>C</p><p slot="z">B</p></div>`
	doc := convertDoc(t, src, Options{})
	got := strings.ReplaceAll(pageText(doc.Pages[0]), " ", "")
	if got != "1.A2.B3.C" {
		t.Errorf("text %q, want 1.A2.B3.C", got)
	}
}
