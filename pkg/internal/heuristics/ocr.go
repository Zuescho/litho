package heuristics

import (
	"context"
	"math"

	"github.com/gotenberg/litho/pkg/internal/graphics"
)

// Grid [RequiresOCR] samples the crop box on. Not spec-mandated.
const (
	// ocrGrid is the number of cells along each side of the grid: a cell is
	// one hundredth of the page's width and height, and stands for one ten
	// thousandth of its area.
	ocrGrid = 100
	// ocrScanCells is the number of cells that make a page a scan, 40 % of
	// the grid. A producer often trims a scan's margins and sets what is left
	// on the full sheet, so a page that is all scan can be covered at 40 to
	// 80 %, the short last page of a chapter least of all.
	// The two errors do not cost the same: a scan missed loses its text, while
	// a picture without text sent to the engine costs time alone, and only
	// where the caller set an engine.
	ocrScanCells = ocrGrid * ocrGrid * 40 / 100
	// ocrSeam widens a picture on every side, in cells, so the seam between
	// two strips that a producer's rounding leaves a hair apart does not lose
	// the cells whose centres lie on it.
	ocrSeam = 0.02
	// ocrCancelStride is the number of pictures counted between two looks at
	// the context.
	ocrCancelStride = 1000
)

// RequiresOCR reports whether a page whose own content shows no text is a
// scan: the pictures it draws cover at least 40 % of crop, the crop box
// [x0 y0 x1 y1] a viewer shows. pictures are where the page's content places
// its images, as [graphics.Machine.ImageBoxes] records them.
//
// What counts is the union of the areas the pictures paint, each the
// parallelogram its matrix maps the unit square onto (ISO 32000-1, 8.9.5.2),
// cut to the bounds of the clipping path in force and to crop. So one image
// over the page, the strips or the tiles of one, and stencil masks (8.9.6.2)
// and inline images (8.9.7) all count, and a picture the page lists without
// drawing it, one hidden by optional content, and one beside the crop box do
// not. A page's /Rotate turns the crop box and the pictures together and
// changes nothing.
//
// The union is measured at the centres of a grid of [ocrGrid] cells a side.
// Each picture costs the grid's rows and each cell is marked once, so the
// work grows with the number of pictures alone, however much they overlap.
//
// The only error is a cancelled ctx.
//
// # Corpus evidence
//
//   - pdfjs, pdfcpu, govdocs/pdf, litho/pdf: 2977 pages show no text of their
//     own, and the pictures of 2024 cover 40 % of them or more.
//   - pdfjs issue11230.pdf: a scanned book with its margins trimmed, 119 of
//     whose pages are covered at 56 to 79 %.
//   - govdocs/pdf thread_200_200185.pdf, thread_000_000157.pdf: scans stored as
//     33 strips a page.
//   - pdfjs issue10614.pdf, govdocs/pdf thread_200_200293.pdf: each scan is one
//     inline image.
func RequiresOCR(ctx context.Context, pictures []graphics.ImageBox, crop [4]float64) (bool, error) {
	x0, x1 := math.Min(crop[0], crop[2]), math.Max(crop[0], crop[2])
	y0, y1 := math.Min(crop[1], crop[3]), math.Max(crop[1], crop[3])
	cellW, cellH := (x1-x0)/ocrGrid, (y1-y0)/ocrGrid
	if !(cellW > 0) || !(cellH > 0) || math.IsInf(cellW, 0) || math.IsInf(cellH, 0) {
		return false, nil
	}

	// next links each cell of a row to the first uncovered cell at or after
	// it, ocrGrid when there is none.
	var next [ocrGrid][ocrGrid + 1]uint8
	for r := range next {
		for c := range next[r] {
			next[r][c] = uint8(c) // fits uint8: at most ocrGrid, 100
		}
	}
	covered := 0
	for i := range pictures {
		if i%ocrCancelStride == 0 {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		p := &pictures[i]
		if p.Hidden {
			continue
		}
		left := math.Max(p.MinX, p.Clip.MinX) - float64(ocrSeam*cellW)
		right := math.Min(p.MaxX, p.Clip.MaxX) + float64(ocrSeam*cellW)
		bottom := math.Max(p.MinY, p.Clip.MinY) - float64(ocrSeam*cellH)
		top := math.Min(p.MaxY, p.Clip.MaxY) + float64(ocrSeam*cellH)
		first, end := cellSpan((bottom-y0)/cellH, (top-y0)/cellH)
		for r := first; r < end; r++ {
			lo, hi, ok := rowSpan(p.CTM, y0+float64((float64(r)+0.5)*cellH), float64(ocrSeam*cellW))
			if !ok {
				continue
			}
			c, stop := cellSpan((math.Max(lo, left)-x0)/cellW, (math.Min(hi, right)-x0)/cellW)
			row := &next[r]
			for c = uncovered(row, c); c < stop; c = uncovered(row, c) {
				row[c]++ // An uncovered cell links to itself: link it to the next.
				covered++
			}
		}
		if covered >= ocrScanCells {
			return true, nil
		}
	}
	return false, nil
}

// cellSpan returns the cells whose centres lie between lo and hi, both in
// cells from the grid's edge: the first, and the one after the last. The span
// is empty when they hold no centre or are not numbers.
func cellSpan(lo, hi float64) (first, end int) {
	lo, hi = math.Max(0, math.Ceil(lo-0.5)), math.Min(ocrGrid, math.Floor(hi+0.5))
	if !(lo < hi) {
		return 0, 0
	}
	return int(lo), int(hi)
}

// rowSpan returns the part of the horizontal line at y that the unit square
// covers once ctm maps it onto the page, widened by seam. It reports false
// when the line misses the square or ctm collapses it.
func rowSpan(ctm [6]float64, y, seam float64) (lo, hi float64, ok bool) {
	// The square's sides are u = 0, u = 1, v = 0 and v = 1, and u and v are
	// linear along the line: each keeps the stretch where it lies in [0, 1].
	a, b, c, d := ctm[0], ctm[1], ctm[2], ctm[3]
	det := float64(a*d) - float64(b*c)
	if det == 0 || math.IsNaN(det) || math.IsInf(det, 0) {
		return 0, 0, false
	}
	dy := y - ctm[5]
	lo, hi = math.Inf(-1), math.Inf(1)
	for _, side := range [2][2]float64{{-float64(dy * c), d}, {float64(dy * a), -b}} {
		at, slope := side[0], side[1]
		if slope == 0 {
			// The line runs along this pair of sides. The caller only asks
			// for rows between them.
			continue
		}
		from, to := -at/slope, (det-at)/slope
		lo, hi = math.Max(lo, math.Min(from, to)), math.Min(hi, math.Max(from, to))
	}
	if !(lo <= hi) {
		return 0, 0, false
	}
	return ctm[4] + lo - seam, ctm[4] + hi + seam, true
}

// uncovered returns the first uncovered cell of row at or after c, ocrGrid
// when there is none, and shortens the links it follows.
func uncovered(row *[ocrGrid + 1]uint8, c int) int {
	for int(row[c]) != c {
		row[c] = row[row[c]]
		c = int(row[c])
	}
	return c
}
