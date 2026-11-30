package main

import (
	"bytes"
	"testing"
)

// TestPrintFailing_ListsTheWorkOfABaseline checks the work list: each
// corpus with a diff cell, its fixtures under a bar with those scores alone,
// then its unscored fixtures with their reasons; a fixture that clears every
// bar and a corpus the patterns leave out are not printed.
func TestPrintFailing_ListsTheWorkOfABaseline(t *testing.T) {
	t.Parallel()

	pass := map[string]float64{scorePages: 1, scoreText: 0.9, scoreLinks: 1, scoreLayout: 0.8, scoreStrict: 0, scoreOutline: 1}
	fail := map[string]float64{scorePages: 1, scoreText: 0.5, scoreLinks: 1, scoreLayout: 0.6, scoreStrict: 1, scoreOutline: 1}
	bl := &Baseline{Corpora: map[string]baselineCorpus{
		"libreoffice/odp": {Features: map[string]baselineFeature{"diff": {
			Matched: 1, Mismatched: 1, Skipped: 2,
			Metrics:  map[string]int{metricDeadEnd: 1, metricReferenceFontsMissing: 1},
			Scores:   map[string]map[string]float64{"sd/a.odp": pass, "sd/b.odp": fail},
			Unscored: map[string]string{"sd/c.odp": "unscored (dead end, reference): one tile", "sd/d.odp": "unscored: the reference draws Aptos"},
		}}},
		"litho/odp": {Features: map[string]baselineFeature{"diff": {Scores: map[string]map[string]float64{"deck": fail}}}},
		"pdfjs":     {Features: map[string]baselineFeature{"text": {Matched: 3}}},
	}}
	var buf bytes.Buffer
	printFailing(&buf, bl, []string{"libreoffice"})
	want := "libreoffice/odp: 1 failing, 2 unscored (1 dead ends, 1 for fonts, 0 undrawn)\n" +
		"  fail  sd/b.odp  text_f1=0.500 layout=0.600\n" +
		"  skip  sd/c.odp  unscored (dead end, reference): one tile\n" +
		"  skip  sd/d.odp  unscored: the reference draws Aptos\n"
	if buf.String() != want {
		t.Errorf("printed\n%s\nwant\n%s", buf.String(), want)
	}
	buf.Reset()
	printFailing(&buf, bl, nil)
	if got := buf.String(); !bytes.Contains([]byte(got), []byte("litho/odp: 1 failing")) || bytes.Contains([]byte(got), []byte("pdfjs")) {
		t.Errorf("every corpus with a diff cell, and those alone:\n%s", got)
	}
}

// TestRecordPerFixture_KeepsTheReasonOfAnUnscoredFixture checks that a cell
// recording scores keeps each skipped fixture's reason and no score for it.
func TestRecordPerFixture_KeepsTheReasonOfAnUnscoredFixture(t *testing.T) {
	t.Parallel()

	fr := &FeatureReport{ScoreTolerance: diffScoreTolerance, Verdicts: []Verdict{
		{FixtureID: "a", Scores: map[string]float64{scoreText: 1}},
		{FixtureID: "b", Skipped: true, Reason: "unscored (dead end, rig): n", Scores: map[string]float64{scoreText: 0.2}},
	}}
	var bf baselineFeature
	recordPerFixture(&bf, fr)
	if _, ok := bf.Scores["b"]; ok || bf.Scores["a"] == nil {
		t.Errorf("scores %v", bf.Scores)
	}
	if bf.Unscored["b"] != "unscored (dead end, rig): n" || len(bf.Unscored) != 1 {
		t.Errorf("unscored %v", bf.Unscored)
	}
}
