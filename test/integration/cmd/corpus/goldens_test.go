package main

import (
	"errors"
	"testing"
)

// TestGoldensCorpus_SkipsACorpusNothingGivesAPDF checks that the goldens step
// leaves a corpus without a fetch, committed PDFs or references alone: the
// image has no PDF to derive a golden from, and the corpus's features read
// what the build step wrote.
func TestGoldensCorpus_SkipsACorpusNothingGivesAPDF(t *testing.T) {
	t.Parallel()

	m := &Manifest{Name: "litho/stress", Inputs: &InputSpec{}}
	if hasPDFSource(m) {
		t.Fatal("hasPDFSource = true for a corpus with no fetch, committed PDFs or references")
	}
	if err := goldensCorpus(t.Context(), m, nil); err != nil {
		t.Errorf("goldensCorpus = %v, want nil: there is nothing to derive", err)
	}
	for name, with := range map[string]*Manifest{
		"committed PDFs": {CommittedPDFs: "pdfs"},
		"references":     {References: &ReferenceSpec{Dir: "references"}},
		"a fetch":        {Fetch: &FetchSpec{}},
	} {
		if !hasPDFSource(with) {
			t.Errorf("hasPDFSource = false for a corpus with %s", name)
		}
	}
}

// TestEnsureCorpusImage_BuildsAMissingImageOnce checks that the corpus image
// is built when no image of the tree's tag exists, named by that tag, and
// left alone when one does.
func TestEnsureCorpusImage_BuildsAMissingImageOnce(t *testing.T) {
	t.Parallel()

	built := map[string]bool{}
	d := imageDocker{
		exists: func(image string) bool { return built[image] },
		build: func(args []string) error {
			for i, a := range args {
				if a == "-t" && i+1 < len(args) {
					built[args[i+1]] = true
				}
			}
			return nil
		},
	}
	pins := &resolvedPins{Values: map[string]string{}}
	image, err := ensureCorpusImage("litho/odp", corpusSourceDir, pins, d)
	if err != nil {
		t.Fatal(err)
	}
	tag, err := corpusImageTag(corpusSourceDir, pins.buildArgs())
	if err != nil {
		t.Fatal(err)
	}
	if image != corpusImageRepository+":"+tag || !built[image] {
		t.Errorf("image %q, built %v", image, built)
	}
	d.build = func([]string) error { t.Error("built an image that exists"); return nil }
	if again, err := ensureCorpusImage("litho/odp", corpusSourceDir, pins, d); err != nil || again != image {
		t.Errorf("second call: %q, %v", again, err)
	}
	d.exists = func(string) bool { return false }
	d.build = func([]string) error { return errors.New("no docker") }
	if _, err := ensureCorpusImage("litho/odp", corpusSourceDir, pins, d); err == nil {
		t.Error("a failed build returned an image")
	}
}
