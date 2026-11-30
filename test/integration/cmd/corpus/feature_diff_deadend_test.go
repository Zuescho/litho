package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotenberg/litho/test/integration/fixture"
)

// TestDiffCompare_LeavesADeadEndUnscored checks that a fixture whose options
// mark it a dead end is skipped with its kind and note as the reason, its
// scores kept, and counted in dead_end; that one whose scores clear the bars
// fails, naming the mark to drop, and counts in dead_end_passes; and that an
// unmarked fixture counts 0 in both, so the baseline records them.
func TestDiffCompare_LeavesADeadEndUnscored(t *testing.T) {
	t.Parallel()

	f := newDiffFeature()
	const mark = `"dead_end":{"kind":"reference","note":"LibreOffice prints one tile, off the page"}`
	v := f.Compare("deck", []byte(`{"outcome":"fail","scores":{"pages":1,"text_f1":1,"link_recall":1,"layout":0.5,"strict":0,"outline_recall":1},`+mark+`}`))
	if !v.Skipped || v.Match || v.Metrics[metricDeadEnd] != 1 || v.Scores[scoreLayout] != 0.5 || v.Outcome != outcomeFail {
		t.Errorf("verdict %+v, want skipped with its scores and the metric", v)
	}
	if want := "unscored (dead end, reference): LibreOffice prints one tile, off the page"; v.Reason != want {
		t.Errorf("reason %q, want %q", v.Reason, want)
	}
	v = f.Compare("deck", []byte(`{"outcome":"error","reason":"refused","scores":{"pages":0,"text_f1":0,"link_recall":0,"layout":0,"strict":0,"outline_recall":0},`+mark+`}`))
	if !v.Skipped || v.Metrics[metricDeadEnd] != 1 {
		t.Errorf("a marked fixture that does not convert: %+v, want skipped", v)
	}

	v = f.Compare("deck", []byte(`{"outcome":"pass","scores":{"pages":1,"text_f1":0.9,"link_recall":1,"layout":0.8,"strict":0,"outline_recall":1},`+mark+`}`))
	if v.Skipped || v.Match || v.Outcome != outcomeFail || v.Metrics[metricDeadEndPasses] != 1 || v.Metrics[metricDeadEnd] != 0 {
		t.Errorf("verdict %+v, want a failure counted in dead_end_passes", v)
	}
	if !strings.HasPrefix(v.Reason, "passes: drop its deadEnd (reference)") {
		t.Errorf("reason %q", v.Reason)
	}

	v = f.Compare("deck", []byte(`{"outcome":"fail","scores":{"pages":1,"text_f1":1,"link_recall":1,"layout":0.5,"strict":0,"outline_recall":1}}`))
	if v.Skipped || v.Match {
		t.Errorf("an unmarked failure: %+v", v)
	}
	for _, name := range []string{metricDeadEnd, metricDeadEndPasses} {
		if n, ok := v.Metrics[name]; !ok || n != 0 {
			t.Errorf("%s %d, %v, want 0", name, n, ok)
		}
	}
	if !costMetrics[metricDeadEndPasses] || !uncomparedMetrics[metricDeadEnd] || costMetrics[metricDeadEnd] {
		t.Error("dead_end_passes must be gated as a cost and dead_end left ungated")
	}
}

// TestDiffRun_CarriesTheDeadEnd checks that the mark reaches Run's output
// from the options of a source directory and from the options a list
// corpus keeps for an imported document, and that a mark naming a
// fixture the list no longer holds fails the corpus's load.
func TestDiffRun_CarriesTheDeadEnd(t *testing.T) {
	t.Parallel()

	const mark = `{"deadEnd": {"kind": "malformed", "note": "three w:body elements"}}`
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"memo.docx": "PK", "options.json": mark})
	_, s, err := sourceSettings(dir, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.DeadEnd == nil || s.DeadEnd.Kind != "malformed" {
		t.Errorf("office source: %+v", s.DeadEnd)
	}
	html := t.TempDir()
	writeFiles(t, html, map[string]string{"index.html": "<p>x</p>", "options.json": mark})
	if _, s, err = sourceSettings(html, false, nil); err != nil || s.DeadEnd == nil {
		t.Errorf("html source: %+v, %v", s.DeadEnd, err)
	}

	src, root := t.TempDir(), t.TempDir()
	writeFiles(t, src, map[string]string{
		"documents.json":                    `[{"id": "sd/tdf1.odp"}]`,
		"options/sd__tdf1.odp/options.json": mark,
		"options/sd__tdf9.odp/options.json": mark,
	})
	writeFiles(t, root, map[string]string{"sources/sd/tdf1.odp": "PK"})
	m := &Manifest{Name: "office/odp", Source: src, Inputs: &InputSpec{List: "documents.json", ListRoot: "sources"}}
	listed, err := listInputFixtures(filepath.Join(src, m.Inputs.List), filepath.Join(root, m.Inputs.ListRoot), "make corpus-fetch")
	if err != nil {
		t.Fatal(err)
	}
	f := newDiffFeature()
	f.m = m
	var imported htmlSettings
	if err := f.readImportedOptions(listed[0].PDFPath, listed[0].ID, &imported); err != nil {
		t.Fatal(err)
	}
	if imported.DeadEnd == nil || imported.DeadEnd.Note != "three w:body elements" || imported.ExpectedText != "" {
		t.Errorf("imported: %+v", imported)
	}
	if err := checkImportedOptions(m, listed); err == nil || !strings.Contains(err.Error(), "sd__tdf9.odp") {
		t.Errorf("a mark on a fixture the list drops: %v", err)
	}

	out, err := json.Marshal(diffOutput{Outcome: outcomeFail, Scores: zeroDiffScores(), DeadEnd: &fixture.DeadEnd{Kind: "rig", Note: "n"}})
	if err != nil {
		t.Fatal(err)
	}
	if v := f.Compare("x", out); !v.Skipped {
		t.Errorf("the mark does not survive the output: %+v", v)
	}
}
