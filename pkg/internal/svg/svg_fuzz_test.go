package svg

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

func FuzzParse(f *testing.F) {
	f.Add([]byte(`<svg width="100" height="100" viewBox="0 0 10 10"><style>.a{fill:red}</style><defs><linearGradient id="g"><stop offset="0" stop-color="red"/><stop offset="1"/></linearGradient><clipPath id="c"><circle r="5"/></clipPath></defs><g opacity=".5" transform="rotate(10)"><rect class="a" width="5" height="5" rx="1" clip-path="url(#c)"/><use href="#g"/><path d="M0 0A5 5 0 1 1 9 9z" fill="url(#g)" stroke="blue" stroke-dasharray="1 2"/><text x="1 2" y="3">Hi<tspan dx="1">there</tspan></text></g></svg>`))
	f.Add([]byte(`<svg width="10" height="1`))
	f.Add([]byte(`<svg width="100" height="100"><defs><marker id="m" markerWidth="4" markerHeight="4" orient="1e307rad"><foreignObject width="4" height="4"/></marker>` +
		`<path id="p" d="M0 0H90" pathLength="5e-324"/><pattern id="t" width="1e-7" height="1e-7" patternUnits="userSpaceOnUse"><rect width="1" height="1"/></pattern></defs>` +
		`<path d="M0 0L5 5L9 0" stroke="black" marker-mid="url(#m)" fill="url(#t)"/><clipPath id="c"><text><textPath href="#p">X</textPath></text></clipPath><rect width="9" height="9" clip-path="url(#c)"/></svg>`))
	f.Add([]byte(`<svg><use id="a" href="#b"/><use id="b" href="#a"/><symbol id="s" viewBox="0 0 0 0"/><use href="#s"/></svg>`))
	f.Add([]byte(`<s:svg xmlns:s="http://www.w3.org/2000/svg"><s:linearGradient id="g"><s:stop/><s:stop offset="1" stop-color="red"/></s:linearGradient><s:clipPath id="h"><s:rect width="5" height="9"/></s:clipPath><s:clipPath id="c"><s:text x="1" y="8" font-family="Ahem" font-size="8">X</s:text><s:rect width="9" height="3" clip-rule="evenodd" clip-path="url(#h)"/></s:clipPath><s:rect width="9" height="9" opacity=".5" stroke="url(#g)" clip-path="url(#c)"/><s:text y="9" stroke="blue">Y</s:text></s:svg>`))
	fonts := ahem(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := Parse(context.Background(), data, Options{Fonts: fonts})
		if err != nil {
			return
		}
		_ = d.Size()
		frags := d.Draw(context.Background(), typeset.Rect{X: 1, Y: 2, Width: 30, Height: 40})
		doc := &typeset.Document{Pages: []*typeset.Page{{Width: 50, Height: 50, Content: frags}}}
		if err := doc.Validate(t.Context()); err != nil {
			t.Fatalf("invalid drawing: %v", err)
		}
	})
}

func FuzzExpandEntities(f *testing.F) {
	valid := `<?xml version="1.0"?><!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "svg11.dtd" [
	<!ENTITY ns_svg "http://www.w3.org/2000/svg"><!-- a > ] --><?pi ] > ?>
	<!ENTITY % pe "<!ENTITY c '&#35;00a000'>"> %pe; <!ENTITY ext SYSTEM "x"><!ATTLIST rect fill CDATA "x>y">
	<!ENTITY box "<rect fill='&c;' id=&quot;&ext;&quot;/>&#60;">
]><svg xmlns="&ns_svg;"><g fill="&c;">&box;<![CDATA[&box;]]></g></svg>`
	f.Add([]byte(valid))
	f.Add([]byte(valid[:len(valid)/2]))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > maxSourceBytes {
			return
		}
		out, err := expandEntities(data)
		if err != nil {
			if !errors.Is(err, ErrTooLarge) && !errors.Is(err, ErrEntityNesting) && !errors.Is(err, ErrEntityDeclarations) {
				t.Fatalf("unexpected error %v", err)
			}
			return
		}
		if len(out) > maxSourceBytes {
			t.Fatalf("%d bytes past the cap", len(out))
		}
		if _, _, ok := doctypeStart(data); !ok && !bytes.Equal(out, data) {
			t.Fatalf("a file without an internal subset changed")
		}
	})
}

func FuzzPath(f *testing.F) {
	f.Add("M10 20 L30 40 H5 V7 C1 2 3 4 5 6 S1 2 3 4 Q1 2 3 4 T5 6 A5 5 30 1 0 9 9 Z")
	f.Add("m1.5.5-3e2 2 a1 1 0 01")
	f.Fuzz(func(t *testing.T, d string) {
		ops, _ := parsePath(d)
		if len(ops) > maxPathSegments {
			t.Fatalf("%d segments past the cap", len(ops))
		}
		for _, op := range ops {
			for _, p := range op.P {
				if !numeric.Finite(p.X) || !numeric.Finite(p.Y) {
					t.Fatalf("non-finite point %v", p)
				}
			}
		}
	})
}

func FuzzParseOutlineFont(f *testing.F) {
	data, err := os.ReadFile(filepath.Join("..", "layout", "testdata", "Ahem.ttf"))
	if err != nil {
		f.Fatal(err)
	}
	f.Add(data)
	f.Add(data[:len(data)/2])
	f.Fuzz(func(t *testing.T, data []byte) {
		font, err := parseOutlineFont(data)
		if err != nil {
			if !errors.Is(err, errNoOutlines) {
				t.Fatalf("error %v does not wrap errNoOutlines", err)
			}
			return
		}
		// A glyph that does not decode is an error runOutline skips: the
		// target asks only that reading it neither panics nor hangs.
		for gid := range 4 {
			_, _, _ = font.glyph(context.Background(), gid)
		}
	})
}
