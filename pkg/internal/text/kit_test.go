package text

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/shaping"
	"golang.org/x/image/math/fixed"
)

// A kit shaping text in more languages than maxKitPlans keeps no more
// plans than the cap, and shapes each run as a new shaper does.
func TestShapingKit_PlansBounded(t *testing.T) {
	face, err := font.ParseTTF(bytes.NewReader(testSans("Regular", 400, false, 100)))
	if err != nil {
		t.Fatal(err)
	}
	k := &shapingKit{faces: map[*Face]*font.Face{}}
	runes := []rune("abc")
	for i := range 3 * maxKitPlans {
		in := shaping.Input{
			Text: runes, RunEnd: len(runes), Direction: di.DirectionLTR, Face: face, Size: fixed.I(10),
			Script: language.Latin, Language: language.NewLanguage(fmt.Sprintf("en-x-%d", i)),
			FontFeatures: []shaping.FontFeature{{Tag: kernOff[0].Tag, Value: uint32(i % 2)}},
		}
		got := k.shape(in)
		if len(k.plans) > maxKitPlans {
			t.Fatalf("after %d languages the kit holds %d plans, want at most %d", i+1, len(k.plans), maxKitPlans)
		}
		var fresh shaping.HarfbuzzShaper
		want := fresh.Shape(in)
		if got.Advance != want.Advance || len(got.Glyphs) != len(want.Glyphs) {
			t.Fatalf("language %d: advance %v of %d glyphs, a new shaper %v of %d", i, got.Advance, len(got.Glyphs), want.Advance, len(want.Glyphs))
		}
	}
}
