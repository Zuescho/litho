package docx

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

func TestPageBackground(t *testing.T) {
	t.Parallel()
	d := build(t, `<w:p/>`, nil).d
	parse := func(x string) *ooxml.Element {
		t.Helper()
		e, err := ooxml.Parse(context.Background(), []byte(`<w:document `+nsDecl+`>`+x+`</w:document>`), nil)
		if err != nil {
			t.Fatal(err)
		}
		return e.Child(w, "background")
	}
	green := css.Color{R: 0x92 / 255.0, G: 0xD0 / 255.0, B: 0x50 / 255.0, A: 1}
	if st := d.pageBackground(parse(`<w:background w:color="92D050"/>`)); st == nil || st.BackgroundColor != green || st.BackgroundGradient != nil {
		t.Errorf("solid background %+v", st)
	}
	for _, x := range []string{``, `<w:background w:color="FFFFFF"/>`, `<w:background w:color="auto"/>`} {
		if st := d.pageBackground(parse(x)); st != nil {
			t.Errorf("%q paints a background", x)
		}
	}
	st := d.pageBackground(parse(`<w:background w:color="FFF2CC"><v:background fillcolor="#fff2cc"><v:fill color2="#deeaf6" type="gradient"/></v:background></w:background>`))
	if st == nil || st.BackgroundGradient == nil || len(st.BackgroundGradient.Stops) != 3 || st.BackgroundSize.Height != css.Pts(gradientTile) || st.BackgroundAttachment != css.AttachFixed {
		t.Fatalf("gradient background %+v", st)
	}
	if c := st.BackgroundGradient.Stops[1].Color; c.B < c.R {
		t.Errorf("the gradient's middle stop is %+v, want color2", c)
	}
	files := pkgFiles(`<w:p><w:r><w:t>x</w:t></w:r></w:p>`, nil)
	files["word/document.xml"] = strings.Replace(files["word/document.xml"], `<w:body>`, `<w:background w:color="92D050"/><w:body>`, 1)
	doc := convertBytes(t, zipFiles(t, files), office.Options{})
	pg := doc.Pages[0]
	p, ok := pg.Content[0].(*typeset.Path)
	if !ok || p.Fill == nil {
		t.Fatalf("the page's first fragment is %T, want the background", pg.Content[0])
	}
}

// TestPageBackground_Tile tiles the picture of a VML tile fill at the
// picture's own size, from the resolution it states, else at 96 pixels an
// inch, from the page's top-left corner.
func TestPageBackground_Tile(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		png  string
		want float64
	}{
		{"no resolution", pngData(t, 16, 16), 12},
		{"72 an inch", withPHYs(t, pngData(t, 16, 16), 2835), 16 * 72 / (2835 * 0.0254)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := build(t, `<w:p/>`, map[string]string{"word/media/a.png": tt.png}).d
			e, err := ooxml.Parse(context.Background(), []byte(`<w:document `+nsDecl+`><w:background w:color="F0E6C8"><v:background><v:fill r:id="rIda" type="tile"/></v:background></w:background></w:document>`), nil)
			if err != nil {
				t.Fatal(err)
			}
			st := d.pageBackground(e.Child(w, "background"))
			if st == nil || st.BackgroundImage == "" || st.BackgroundRepeat != [2]css.Repeat{css.RepeatRepeat, css.RepeatRepeat} || st.BackgroundAttachment != css.AttachFixed {
				t.Fatalf("tile background %+v", st)
			}
			if got := st.BackgroundSize.Width.Value; got < tt.want-0.01 || got > tt.want+0.01 || st.BackgroundSize.Height.Value != got {
				t.Errorf("tile %v by %v points, want %v", got, st.BackgroundSize.Height.Value, tt.want)
			}
			if pic, err := d.loadShade(context.Background(), st.BackgroundImage); err != nil || pic == nil {
				t.Errorf("the tile does not load: %v", err)
			}
		})
	}
}

// withPHYs returns the PNG data with a pHYs chunk of ppm pixels a metre on
// both axes after its IHDR chunk (PNG 3rd edition, 11.3.5.3).
func withPHYs(t testing.TB, data string, ppm uint32) string {
	t.Helper()
	const ihdrEnd = 8 + 4 + 4 + 13 + 4
	if len(data) < ihdrEnd {
		t.Fatal("short PNG")
	}
	body := make([]byte, 0, 13)
	body = append(body, "pHYs"...)
	body = binary.BigEndian.AppendUint32(body, ppm)
	body = binary.BigEndian.AppendUint32(body, ppm)
	body = append(body, 1)
	var chunk bytes.Buffer
	chunk.Write(binary.BigEndian.AppendUint32(nil, 9))
	chunk.Write(body)
	chunk.Write(binary.BigEndian.AppendUint32(nil, crc32.ChecksumIEEE(body)))
	return data[:ihdrEnd] + chunk.String() + data[ihdrEnd:]
}
