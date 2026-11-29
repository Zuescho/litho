package css

import "testing"

// TestBorderImage_LegacyShorthands checks -webkit-border-image and
// -webkit-mask-box-image, which slice with fill whether the value says it
// or not, as Chromium reads them, and the -webkit-mask-box-image
// longhands, aliases of mask-border's that keep the value as written.
func TestBorderImage_LegacyShorthands(t *testing.T) {
	t.Parallel()
	s := styleOf(t, "-webkit-border-image: url(a.png) 20 / 15px round")
	if b := s.BorderImage; b.Source != "a.png" || !b.Fill || b.Slice[0] != num(20) || b.Width[0] != pts(11.25) || b.Repeat[0] != ImageRound {
		t.Errorf("-webkit-border-image = %+v", b)
	}
	if b := styleOf(t, "-webkit-border-image: url(a.png)").BorderImage; !b.Fill || b.Slice[0] != pct(1) {
		t.Errorf("-webkit-border-image without a slice = %+v", b)
	}
	if b := styleOf(t, "-webkit-mask-box-image: url(a.png) 20").MaskBorder; b.Source != "a.png" || !b.Fill || b.Slice[0] != num(20) {
		t.Errorf("-webkit-mask-box-image = %+v", b)
	}
	if b := styleOf(t, "-webkit-mask-box-image-source: url(a.png); -webkit-mask-box-image-slice: 20").MaskBorder; b.Source != "a.png" || b.Fill || b.Slice[0] != num(20) {
		t.Errorf("-webkit-mask-box-image longhands = %+v", b)
	}
}
