package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

// runFailing prints the work list a baseline holds: for each corpus whose
// diff cell it records, the fixtures that do not clear the bars, each with
// the scores that fail, then the fixtures the cell left unscored, each with
// its reason. It scores nothing: it reads the file corpus baseline wrote.
func runFailing(args []string) int {
	fs := flag.NewFlagSet("failing", flag.ExitOnError)
	corpus := fs.String("corpus", "", corpusFlagUsage)
	baselinePath := fs.String("baseline", defaultBaselinePath(), "Baseline file to read")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(os.Stderr, "parsing flags: %v\n", err)
		return 1
	}
	bl, err := loadBaseline(*baselinePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load baseline %s: %v\n", *baselinePath, err)
		return 1
	}
	printFailing(os.Stdout, bl, splitCSV(*corpus))
	return 0
}

// printFailing writes the work list of bl to w (see [runFailing]), for the
// corpora patterns select, every corpus when there is none, in name order.
// A corpus's line counts its failing fixtures and its unscored ones, by
// reason; a
// failing fixture lists the scores under their bars, an unscored one the
// reason the cell gave. A cell recorded before reasons were kept lists its
// unscored fixtures by count alone.
func printFailing(w io.Writer, bl *Baseline, patterns []string) {
	names := make([]string, 0, len(bl.Corpora))
	for name, c := range bl.Corpora {
		if _, ok := c.Features["diff"]; !ok {
			continue
		}
		if len(patterns) > 0 && !selectedBy(patterns, name) {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		cell := bl.Corpora[name].Features["diff"]
		var failing []string
		for id, s := range cell.Scores {
			if !diffClearsBars(s) {
				failing = append(failing, id)
			}
		}
		sort.Strings(failing)
		unscored := make([]string, 0, len(cell.Unscored))
		for id := range cell.Unscored {
			unscored = append(unscored, id)
		}
		sort.Strings(unscored)
		fmt.Fprintf(w, "%s: %d failing, %d unscored (%d dead ends, %d for fonts, %d undrawn)\n", name, len(failing), cell.Skipped,
			cell.Metrics[metricDeadEnd], cell.Metrics[metricReferenceFontsMissing], cell.Metrics[metricReferenceUndrawn])
		for _, id := range failing {
			fmt.Fprintf(w, "  fail  %s  %s\n", id, failingScores(cell.Scores[id]))
		}
		for _, id := range unscored {
			fmt.Fprintf(w, "  skip  %s  %s\n", id, cell.Unscored[id])
		}
	}
}

// selectedBy reports whether one of patterns selects the corpus name
// ([corpusMatches]).
func selectedBy(patterns []string, name string) bool {
	for _, p := range patterns {
		if corpusMatches(p, name) {
			return true
		}
	}
	return false
}

// failingScores names the scores of s under their bars, in the order the
// cell reads them: the page count and sizes, the text, the links, the
// layout and the outline.
func failingScores(s map[string]float64) string {
	var out []string
	for _, b := range []struct {
		name string
		bar  float64
	}{
		{scorePages, 1}, {scoreText, diffTextBar}, {scoreLinks, 1}, {scoreLayout, diffLayoutBar}, {scoreOutline, 1},
	} {
		if v := s[b.name]; v < b.bar {
			out = append(out, fmt.Sprintf("%s=%.3f", b.name, v))
		}
	}
	return strings.Join(out, " ")
}
