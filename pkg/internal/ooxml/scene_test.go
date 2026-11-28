package ooxml

import (
	"testing"
)

// TestParseScene3D_ReadsBevels checks that a top bevel is read with its
// defaults of 6 points and the circle profile (ECMA-376 Part 1, 20.1.5.2),
// a bottom bevel is reported, and that a drawing without a scene of its
// own takes its theme effect style's.
func TestParseScene3D_ReadsBevels(t *testing.T) {
	t.Parallel()
	const ns = ` xmlns:a="` + NSA + `"`
	sc, ok := ParseScene3D(mustParse(t, `<a:spPr`+ns+`><a:scene3d><a:camera prst="orthographicFront"/><a:lightRig rig="threePt" dir="t"/></a:scene3d><a:sp3d><a:bevelT/><a:bevelB prst="angle"/></a:sp3d></a:spPr>`))
	if !ok || sc.Scene.Top == nil || sc.Scene.Top.Width != 6 || sc.Scene.Top.Height != 6 || sc.Scene.Top.Preset != "" || !sc.BottomBevel {
		t.Errorf("scene %+v, top %+v: want a 6-point circle bevel and a bottom bevel", sc, sc.Scene.Top)
	}
	sc, _ = ParseScene3D(mustParse(t, `<a:spPr`+ns+`><a:sp3d><a:bevelT w="190500" h="50800" prst="softRound"/></a:sp3d></a:spPr>`))
	if b := sc.Scene.Top; b == nil || b.Width != 15 || b.Height != 4 || b.Preset != "softRound" {
		t.Errorf("top %+v, want softRound 15 by 4 points", b)
	}
	theme := &Theme{EffectStyles: []*Element{
		mustParse(t, `<a:effectStyle`+ns+`><a:effectLst/></a:effectStyle>`),
		mustParse(t, `<a:effectStyle`+ns+`><a:effectLst/><a:scene3d><a:camera prst="orthographicFront"/><a:lightRig rig="threePt" dir="t"/></a:scene3d><a:sp3d><a:bevelT w="63500" h="25400"/></a:sp3d></a:effectStyle>`),
	}}
	style := mustParse(t, `<a:style`+ns+`><a:effectRef idx="2"/></a:style>`)
	sc, ok = ParseStyledScene3D(mustParse(t, `<a:spPr`+ns+`/>`), style, theme)
	if !ok || sc.Scene.Top == nil || sc.Scene.Top.Width != 5 || sc.Scene.Top.Height != 2 {
		t.Errorf("styled scene %+v, want the effect style's 5 by 2 point bevel", sc)
	}
	if _, ok := ParseStyledScene3D(mustParse(t, `<a:spPr`+ns+`/>`), mustParse(t, `<a:style`+ns+`><a:effectRef idx="1"/></a:style>`), theme); ok {
		t.Error("an effect style without a scene gives one")
	}
}
