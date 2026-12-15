package metafile

import (
	"context"
	"fmt"
	"sync/atomic"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// Picture is a played metafile: its natural size and the fragments that
// draw it. It is safe for concurrent use once [Parse] returns it.
type Picture struct {
	// Width and Height are the picture's natural size in points: an EMF's
	// frame, a placeable WMF's box at its units an inch.
	Width, Height float64
	frame         box
	frags         []typeset.Fragment
	warns         []typeset.Warning
	// Held is what [Parse] charged the conversion's budget for frags,
	// which [Picture.Draw] shares between its calls: the holder that
	// counts a drawing of them in full may take it over while it does,
	// and puts it back after.
	Held atomic.Int64
}

// Parse plays the EMF or WMF data into a [Picture]. It fails with an
// error wrapping [ErrUnknownFormat] for data of neither format, one
// wrapping [ErrMalformed] for a header that does not read, and with the
// context's error or the conversion's budget refusal when either ends it.
// A record that does not read ends the picture there, with a warning.
// Bitmaps are charged to the conversion's memory budget and checked
// against its picture cap as other pictures are.
func Parse(ctx context.Context, data []byte, opts Options) (*Picture, error) {
	p := newPlayer(ctx, opts)
	var frame box
	var w, h float64
	var err error
	switch {
	case isEMF(data):
		frame, w, h, err = p.playEMF(data)
	case isWMF(data):
		frame, w, h, err = p.playWMF(data)
	default:
		return nil, ErrUnknownFormat
	}
	if err == nil {
		err = p.fatal
	}
	if err != nil {
		return nil, err
	}
	frame = frame.norm()
	if !(frame.w() > 0) || !(frame.h() > 0) {
		return nil, fmt.Errorf("%w: a picture of no area", ErrMalformed)
	}
	pic := &Picture{Width: w, Height: h, frame: frame, frags: p.out.frags, warns: p.warns}
	pic.Held.Store(p.held)
	return pic, nil
}

// Warnings returns what the picture could not draw as its records ask.
func (pic *Picture) Warnings() []typeset.Warning {
	return append([]typeset.Warning(nil), pic.warns...)
}

// Draw returns the fragments that paint the picture into r: its frame
// scaled onto r, what lies outside the frame clipped. The fragments are
// shared between calls: a caller copies one before changing it.
func (pic *Picture) Draw(_ context.Context, r typeset.Rect) []typeset.Fragment {
	if len(pic.frags) == 0 || !(r.Width > 0) || !(r.Height > 0) {
		return nil
	}
	sx, sy := r.Width/pic.frame.w(), r.Height/pic.frame.h()
	m := typeset.Matrix{A: sx, D: sy, E: r.X - float64(pic.frame.x0*sx), F: r.Y - float64(pic.frame.y0*sy)}
	if !finiteMatrix(m) {
		return nil
	}
	return []typeset.Fragment{&typeset.Group{
		Transform: m,
		Clip:      &typeset.Path{Ops: rectOps(pic.frame), Fill: &typeset.Fill{}},
		Content:   pic.frags,
	}}
}

// Format names the metafile format of data, "EMF" or "WMF", "" for
// neither.
func Format(data []byte) string {
	switch {
	case isEMF(data):
		return "EMF"
	case isWMF(data):
		return "WMF"
	}
	return ""
}

// Label returns the label of the warnings of the metafile data of a
// document, which the part or path name holds, "" for a picture the
// document embeds without a name.
func Label(data []byte, name string) string {
	f := Format(data)
	if name == "" {
		return "in an embedded " + f + " picture: "
	}
	return "in the " + f + " picture " + name + ": "
}
