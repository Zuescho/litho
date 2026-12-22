package svg

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestExpandEntities_AsChromiumShowsTheFile locks how the entities of an
// internal DTD subset expand, case by case as Chromium shows the file.
//
// # Corpus evidence
//
//   - probe, svg: Chromium in gotenberg/gotenberg:9.10.3, each file as an
//     img, a CSS background and a page: the Illustrator header's
//     namespaces, entities in fill, style, d and style element content,
//     in text and as whole elements, nested in content, declared by a
//     parameter entity, after a comment or a processing instruction
//     holding > and ] in the subset, a > and a ] inside a value, and the
//     first of two declarations, all drawn as expanded; a reference in an
//     attribute to an entity holding a reference keeps that reference as
//     text (the fill falls back to black); an external entity draws as
//     nothing, in content and in an attribute; a CDATA section and a
//     comment keep their references.
func TestExpandEntities_AsChromiumShowsTheFile(t *testing.T) {
	const dt = `<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd" [`
	for _, tc := range []struct {
		name, in, want string
	}{
		{
			"illustrator namespaces",
			`<?xml version="1.0"?>` + "\n<!-- Generator: Adobe Illustrator -->\n" + dt + `
	<!ENTITY ns_svg "http://www.w3.org/2000/svg">
	<!ENTITY ns_xlink "http://www.w3.org/1999/xlink">
]>
<svg xmlns="&ns_svg;" xmlns:xlink="&ns_xlink;"/>`,
			`<?xml version="1.0"?>` + "\n<!-- Generator: Adobe Illustrator -->\n" + `
<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"/>`,
		},
		{
			"attribute, style and text",
			dt + `<!ENTITY c "#d00000"><!ENTITY s 'fill:&#35;00a000'>]><svg><style>.b{&s;}</style><rect fill="&c;" style='&s;'/><text>&c; &lt;&#65;&nope;&copy;</text></svg>`,
			`<svg><style>.b{fill:#00a000}</style><rect fill="#d00000" style='fill:#00a000'/><text>#d00000 &lt;&#65;&nope;&copy;</text></svg>`,
		},
		{
			"markup in content, nested",
			dt + `<!ENTITY c "#00a000"><!ENTITY inner "DEEP"><!ENTITY box "<rect fill='&c;'/><text>&inner;</text>">]><svg>&box;</svg>`,
			`<svg><rect fill='#00a000'/><text>DEEP</text></svg>`,
		},
		{
			"attribute keeps a nested reference",
			dt + `<!ENTITY base "#ff8800"><!ENTITY accent "&base;">]><svg><rect fill="&accent;"/><text>&accent;</text></svg>`,
			`<svg><rect fill="&amp;base;"/><text>#ff8800</text></svg>`,
		},
		{
			"quotes in an attribute",
			dt + `<!ENTITY q 'say "hi" &#38; go'>]><svg><title id="&q;">&q;</title></svg>`,
			`<svg><title id="say &#34;hi&#34; &amp; go">say "hi" & go</title></svg>`,
		},
		{
			"cdata, comment and tag",
			dt + `<!ENTITY w "W">]><svg><!-- &w; --><text><![CDATA[&w;]]><?pi &w;?></text></svg>`,
			`<svg><!-- &w; --><text><![CDATA[&w;]]><?pi &w;?></text></svg>`,
		},
		{
			"parameter entity, external entities, first declaration",
			dt + `<!ENTITY % pe "<!ENTITY a '#8000c0'>"> %pe; <!ENTITY % x SYSTEM "x.dtd"> %x; <!ENTITY e SYSTEM "e.txt"><!ENTITY a "#d00000"><!ENTITY lt "&#38;#60;">]><svg fill="&a;" id="&e;"><text>X&e;Y</text></svg>`,
			`<svg fill="#8000c0" id=""><text>XY</text></svg>`,
		},
		{
			"comments, processing instructions and declarations in the subset",
			dt + `<!-- > ] <!ENTITY a "no"> --><?pi > ] ?><!ELEMENT svg ANY><!ATTLIST rect fill CDATA "x>y"><!NOTATION n SYSTEM "n>"><!ENTITY a "yes" >]><svg>&a;</svg>`,
			`<svg>yes</svg>`,
		},
		{
			"greater-than and bracket in a value",
			dt + `<!ENTITY t "A &gt; B ] C > D">]><svg>&t;</svg>`,
			`<svg>A &gt; B ] C > D</svg>`,
		},
		{
			"byte order mark",
			"\xef\xbb\xbf" + dt + `<!ENTITY a "x">]><svg>&a;</svg>`,
			"\xef\xbb\xbf<svg>x</svg>",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := expandEntities([]byte(tc.in))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Errorf("got\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

// TestExpandEntities_LeavesOtherFilesAsTheyAre locks that a file whose
// prolog holds no internal subset, or one that does not read as XML, is
// read as it stands, the same slice.
func TestExpandEntities_LeavesOtherFilesAsTheyAre(t *testing.T) {
	for _, in := range []string{
		`<svg><text>&a;</text></svg>`,
		`<?xml version="1.0"?><!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd"><svg/>`,
		`<svg/><!DOCTYPE svg [<!ENTITY a "x">]>`,
		`<!DOCTYPE svg [<!ENTITY a "x">` + "\n<svg>&a;</svg>",
		`<!DOCTYPE svg [<!ENTITY a "x>]><svg>&a;</svg>`,
		`<!DOCTYPE svg [<!ENTITY a "x" junk>]><svg>&a;</svg>`,
		`<!DOCTYPE svg [<!ENTITY a "100%">]><svg>&a;</svg>`,
		`<!DOCTYPE svg [<!ENTITY a "&#0;">]><svg>&a;</svg>`,
		`<!DOCTYPE svg [%undeclared;]><svg/>`,
		`<!DOCTYPE svg [<!-- unterminated ]><svg/>`,
		`<!DOCTYPE svg "unterminated [<svg/>`,
		`text<!DOCTYPE svg [<!ENTITY a "x">]><svg>&a;</svg>`,
	} {
		got, err := expandEntities([]byte(in))
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if string(got) != in {
			t.Errorf("%q changed to %q", in, got)
		}
	}
}

// TestExpandEntities_RefusesNestingPastTheBrowsers locks the cap of
// [maxEntityExpansions]: a reference that sets off ten expansions is
// read, eleven are refused, and so is an entity that refers to itself or
// to another that refers back.
func TestExpandEntities_RefusesNestingPastTheBrowsers(t *testing.T) {
	ten := `<!DOCTYPE svg [<!ENTITY l0 "L"><!ENTITY l1 "&l0;&l0;&l0;&l0;&l0;&l0;&l0;&l0;&l0;">]><svg>&l1;&l1;</svg>`
	got, err := expandEntities([]byte(ten))
	if err != nil || string(got) != "<svg>"+strings.Repeat("L", 18)+"</svg>" {
		t.Errorf("ten expansions: %q, %v", got, err)
	}
	for _, in := range []string{
		`<!DOCTYPE svg [<!ENTITY l0 "L"><!ENTITY l1 "&l0;&l0;&l0;&l0;&l0;&l0;&l0;&l0;&l0;&l0;">]><svg>&l1;</svg>`,
		`<!DOCTYPE svg [<!ENTITY s "x&s;">]><svg>&s;</svg>`,
		`<!DOCTYPE svg [<!ENTITY a "x&b;"><!ENTITY b "y&a;">]><svg><text>&a;</text></svg>`,
	} {
		if _, err := expandEntities([]byte(in)); !errors.Is(err, ErrEntityNesting) {
			t.Errorf("%q: got %v, want ErrEntityNesting", in, err)
		}
	}
	// An entity that refers to itself and is never referenced is read.
	if _, err := expandEntities([]byte(`<!DOCTYPE svg [<!ENTITY s "&s;">]><svg/>`)); err != nil {
		t.Errorf("unreferenced self-reference: %v", err)
	}
}

// TestExpandEntities_HostileExpansionsAreRefusedAtOnce locks the classic
// attacks of an internal subset: each is refused in milliseconds, before
// the expanded text takes memory, with [ErrTooLarge] or
// [ErrEntityNesting].
func TestExpandEntities_HostileExpansionsAreRefusedAtOnce(t *testing.T) {
	var laughs strings.Builder
	laughs.WriteString(`<!DOCTYPE svg [<!ENTITY l0 "lol">`)
	for i := 1; i <= 10; i++ {
		laughs.WriteString(`<!ENTITY l` + strconv.Itoa(i) + ` "`)
		for range 10 {
			laughs.WriteString(`&l` + strconv.Itoa(i-1) + `;`)
		}
		laughs.WriteString(`">`)
	}
	laughs.WriteString(`]><svg><text>&l10;</text></svg>`)
	big := `<!DOCTYPE svg [<!ENTITY b "` + strings.Repeat("x", 1<<20) + `">]><svg><text>` + strings.Repeat("&b;", 10_000) + `</text></svg>`
	bigAttr := `<!DOCTYPE svg [<!ENTITY b "` + strings.Repeat("x", 1<<20) + `">]><svg>` + strings.Repeat(`<g id="&b;"/>`, 10_000) + `</svg>`
	empty := `<!DOCTYPE svg [<!ENTITY e ""><!ENTITY f "` + strings.Repeat("&e;", 1<<20) + `"><!ENTITY g "&f;&f;&f;&f;&f;&f;&f;&f;&f;&f;">]><svg>` + strings.Repeat("&g;", 100_000) + `</svg>`
	var many strings.Builder
	many.WriteString(`<!DOCTYPE svg [`)
	for i := range 1_000_000 {
		many.WriteString(`<!ENTITY e` + strconv.Itoa(i) + ` "">`)
	}
	many.WriteString(`]><svg/>`)
	pe := `<!DOCTYPE svg [<!ENTITY % w "` + strings.Repeat(" ", 1<<20) + `">` + strings.Repeat("%w;", 1<<20) + `]><svg/>`
	for _, tc := range []struct {
		name, in string
		want     error
	}{
		{"ten levels of ten", laughs.String(), ErrEntityNesting},
		{"one entity of 1 MiB referenced 10,000 times", big, ErrTooLarge},
		{"in attributes", bigAttr, ErrTooLarge},
		{"empty entities", empty, ErrTooLarge},
		{"a million declarations", many.String(), ErrEntityDeclarations},
		{"a parameter entity read a million times", pe, ErrTooLarge},
		{"a reference inside its own value", `<!DOCTYPE svg [<!ENTITY a "&a;&a;">]><svg>&a;</svg>`, ErrEntityNesting},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			_, err := expandEntities([]byte(tc.in))
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if d := time.Since(start); d > testlimit.Duration(2*time.Second) {
				t.Errorf("refused after %s", d)
			}
		})
	}
}

// TestParse_DrawsTheEntitiesOfAnInternalSubset locks the expansion
// through Parse: an Illustrator file draws in the colour its entity names,
// under a budget of 64 MiB, and the attacks are refused before the budget
// is charged.
func TestParse_DrawsTheEntitiesOfAnInternalSubset(t *testing.T) {
	src := `<?xml version="1.0" encoding="utf-8"?>
<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd" [
	<!ENTITY ns_svg "http://www.w3.org/2000/svg">
	<!ENTITY ns_xlink "http://www.w3.org/1999/xlink">
	<!ENTITY green "#00a000">
	<!ENTITY box "<rect width='10' height='10' fill='&green;'/>">
]>
<svg xmlns="&ns_svg;" xmlns:xlink="&ns_xlink;" width="10" height="10">&box;</svg>`
	ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
	defer done()
	d, err := Parse(ctx, []byte(src), Options{})
	if err != nil {
		t.Fatal(err)
	}
	frags := d.Draw(ctx, typeset.Rect{Width: 10, Height: 10})
	var fill *typeset.Fill
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch f := f.(type) {
			case *typeset.Group:
				walk(f.Content)
			case *typeset.Path:
				if f.Fill != nil && fill == nil {
					fill = f.Fill
				}
			}
		}
	}
	walk(frags)
	if fill == nil || fill.Color != (typeset.Color{G: 0xa0 / 255.0, A: 1}) {
		t.Errorf("fill %+v, want #00a000", fill)
	}
	bomb := `<!DOCTYPE svg [<!ENTITY b "` + strings.Repeat("x", 1<<20) + `">]><svg><text>` + strings.Repeat("&b;", 10_000) + `</text></svg>`
	bctx, b, bdone := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
	defer bdone()
	if _, err := Parse(bctx, []byte(bomb), Options{}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("bomb: %v", err)
	}
	if b.Peak() != 0 {
		t.Errorf("bomb charged %d bytes", b.Peak())
	}
}
