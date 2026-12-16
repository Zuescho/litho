package officeface

import (
	"math"
	"strings"
)

// face is what Microsoft Office reads from a face it prints a family
// with, where the faces litho draws the family in record otherwise or not
// at all. family is the family's lower-case name.
//
// line and typo split PowerPoint's line: line is the share of the face's
// ascent in its ascent plus descent as DirectWrite reads them, the OS/2
// typographic ascender and descender for a face that sets
// USE_TYPO_METRICS, else its win ascent and descent; typo is the share of
// its typographic ascender in its ascender plus descender. Both are 0 for
// a face whose line was not measured. ascent is that ascent in ems,
// where PowerPoint puts the baseline of a line whose font alignment is
// not the baseline.
//
// ulTop and ulThick are the face's single underline, the post table's
// underlinePosition and underlineThickness (OpenType, post) in ems, and
// boldTop and boldThick its bold face's, where Word draws them: Word
// draws Calibri Light's bold in its regular face, and Courier New Bold's
// line higher than that face's post table puts it. ulThick is 0 for a
// face whose underline was not measured.
//
// stTop and stThick are the face's strikeout, the OS/2 table's
// yStrikeoutPosition and yStrikeoutSize in ems, and boldStTop and
// boldStThick its bold face's. stThick is 0 for a face whose strikeout
// was not measured.
type face struct {
	family                                 string
	ascent, line, typo                     float64
	ulTop, ulThick, boldTop, boldThick     float64
	stTop, stThick, boldStTop, boldStThick float64
}

// faces holds the Microsoft faces Office prints: their metrics read from
// the programs the prints embed, in units of 2048, which the stand-ins
// record otherwise. Carlito records Calibri's win metrics as its hhea
// ones, the line a face takes in litho, but a real Calibri records others
// there, and its underline 103 and 194 units, where Calibri records 232
// and 134; Liberation Sans records Arial's underline 67 and 150 units,
// Liberation Serif Times New Roman's 123 and 100. Helvetica prints in
// Arial. Italic faces draw their upright face's underline: the measured
// ones record the same values but Georgia's, whose line lies within a
// hundredth of an em.
//
// # Corpus evidence
//
//   - litho/pptx, libreoffice/pptx, openxmlsdk/pptx, poi/pptx: the
//     references embed Calibri and Calibri Light (win 1950 and 550, typo
//     1536 and -512 of 2048), Arial (1854, 434; 1491, -431), Times New
//     Roman (1825, 443; 1420, -442), Aptos (USE_TYPO_METRICS, typo 1923
//     and -577), Cambria (1946, 455; 1593, -455), Century Gothic (1989,
//     451; 1536, -426), Constantia (1950, 550; 1538, -510), Corbel (1950,
//     550; 1523, -525), Georgia (1878, 449; 1549, -444), Gill Sans MT
//     (1903, 472; 1415, -471), Trebuchet MS (1923, 455; 1510, -420), Tw
//     Cen MT (1753, 477; 1413, -387) and Verdana (2059, 430; 1566, -423);
//     libreoffice/pptx sd/slide-sections.pptx prints Helvetica in a
//     program of Arial's metrics. With these shares the first baselines
//     of single spaced boxes fall on PowerPoint's: Aptos 261 of 261 (with
//     its win metrics 252), Cambria 23 of 23, Century Gothic 9 of 9,
//     Constantia 23 of 23, Corbel 37 of 37, Georgia 13 of 13, Gill Sans MT
//     7 of 7, Trebuchet MS 30 of 30, Tw Cen MT 41 of 41, Verdana 36 of 36,
//     Times New Roman 26 of 26.
//   - libreoffice/pptx, openxmlsdk/pptx, poi/pptx: the references embed
//     the faces PowerPoint prints these families with, which litho draws
//     in Noto Sans: Arial Black (win 2254 and 634, typo 1466 and -434),
//     Courier New (1705, 615; 1255, -386), Lucida Sans Unicode (2246,
//     901; 1604, -419), Rockwell (1937, 468; 1419, -456), Segoe UI and
//     Segoe UI Light (2210, 514; 1491, -431), Tahoma (2049, 423; 1566,
//     -423), DengXian (1659, 475, typo the same) and Poppins
//     (USE_TYPO_METRICS, typo 1050 and -350 of 1000); they print Liberation
//     Sans in Arial (three decks) and DejaVu Sans Mono in Verdana
//     (sd/tdf119118.pptx). With these, the 23 single spaced boxes of
//     these families fall on PowerPoint's first baselines: Lucida Sans
//     Unicode 27 at 32 steps (8 boxes), Arial Black 24 at 31 (3), Tahoma
//     18 and 11 at 25 and 15, Segoe UI Light 55 at 74, Rockwell 32 at 43,
//     Courier New 18 at 22, DejaVu Sans Mono 28 at 39, Poppins 8 at 10,
//     DengXian 18 at 23, Liberation Sans 18 at 24; the faces litho draws
//     them in put 9 of them there, the size as the baseline 3.
//   - litho/docx, libreoffice/docx, openxmlsdk/docx, poi/docx: of 1,380
//     underlines of the 876 Word references that start at a glyph run
//     and end inside its line, 1,272 lie at exactly the face's underline
//     top and thickness rounded to a quarter point: Times New Roman 8 to
//     18, 987 of 1,010, Calibri 6.5 to 36, 126 of 159, Arial 6 to 12, 61
//     of 81, Georgia 11 and 14, 78 of 80, Palatino Linotype 12, 11 of 11,
//     Candara 9 and 16, 6 of 6, Trebuchet MS 10, 2 of 2, regular and bold.
//     The rest are table and paragraph borders under text, Word's thick
//     and double kinds, and lines under runs of several sizes.
//   - probe, docx: d59-docx-underline-metrics, single underlines of eight
//     faces at 8 to 28 points, regular and bold, printed by Word for the
//     web: Cambria (post 125 and 116, bold 105 and 156), Calibri Light
//     (261 and 104) and Courier New (477 and 84) lie at the face's values
//     rounded to a quarter point, 60 of 60 lines (Courier New 12 regular
//     0.03 off); Calibri Light bold prints in the regular face and its
//     line; Courier New Bold's line is as thick as its post table says
//     (205 units) but its top lies 418 units below the baseline, not 477
//     (9 of 10 sizes; 12 points 2.28 where 418 gives 2.5). Calibri,
//     Arial, Times New Roman, Georgia and Verdana fit their entries, 100
//     of 100.
//   - probe, docx: d59b-docx-underline-kinds, single and double strikes
//     in Calibri, Times New Roman and Arial at 8 to 28 points, regular
//     and bold, printed by Word for the web: the strike's top lies the
//     face's yStrikeoutPosition above the baseline and it is
//     yStrikeoutSize thick, each rounded to a quarter point, 42 of 42
//     lines (Calibri 512 and 134, bold 186 thick; Arial and Times New
//     Roman 530 and 102); a double strike draws two lines of that
//     thickness, one just above the single line's place and one just
//     below it, 42 of 42. Liberation Serif records 420 units, Carlito
//     Bold 134 thick.
//   - litho/pptx, libreoffice/pptx, openxmlsdk/pptx, poi/pptx: PowerPoint
//     rounds the same underlines to its 0.72-point grid: Calibri 6.5 to
//     44, Tahoma 10.8, Verdana bold 24, Arial bold 18 (litho/pptx
//     hyperlinks: Calibri 24 2.88 below the baseline, 1.44 thick).
//   - litho/xlsx, libreoffice/xlsx, openxmlsdk/xlsx, poi/xlsx: Excel
//     rounds them to its printer's 600 dots an inch: 165 of 194 cell
//     underlines, Calibri 8 to 18, Arial 7.5 to 11, Times New Roman 10,
//     Verdana 10, regular and bold (Calibri 8 0.96 below the baseline,
//     0.48 thick).
//   - probe, pptx: line-pitch-powerpoint, text boxes of five single
//     spaced paragraphs at 12, 18 and 24 points without insets, printed by
//     PowerPoint, which embeds Comic Sans MS (win 2257 and 597, typo 1638
//     and -564 of 2048), Century and Century Schoolbook (2019, 442; 1516,
//     -399), Bookman Old Style (1831, 473; 1467, -461), Arial Narrow
//     (1888, 431; 1491, -431), Lucida Sans Typewriter (1900, 420; 1579 and
//     a descender recorded as +420), Microsoft JhengHei (2203, 521; 1823,
//     -225), Yu Gothic (2017, 619; 1802, -246), MS Mincho and MS Gothic
//     (220 and 36 of 256, typo the same) and PMingLiU (820 and 204 of
//     1024, typo the same): with these shares the first baselines of the
//     33 boxes fall on PowerPoint's, where the faces litho draws them in
//     put 24 of them one to four 0.72-point steps off (Comic Relief, C059,
//     URW Bookman, Nimbus Sans Narrow, DejaVu Sans Mono, IPAMincho, Noto
//     Sans Mono CJK JP, and Noto Sans for Microsoft JhengHei, Yu Gothic
//     and PMingLiU). Each family is also listed by the name Windows gives it
//     in its own script.
var faces = [...]face{
	{family: "calibri", ascent: 1950.0 / 2048, line: 1950.0 / 2500, typo: 1536.0 / 2048, ulTop: 232.0 / 2048, ulThick: 134.0 / 2048, boldTop: 232.0 / 2048, boldThick: 134.0 / 2048, stTop: 512.0 / 2048, stThick: 134.0 / 2048, boldStTop: 512.0 / 2048, boldStThick: 186.0 / 2048},
	{family: "calibri light", ascent: 1950.0 / 2048, line: 1950.0 / 2500, typo: 1536.0 / 2048, ulTop: 261.0 / 2048, ulThick: 104.0 / 2048, boldTop: 261.0 / 2048, boldThick: 104.0 / 2048},
	{family: "arial", ascent: 1854.0 / 2048, line: 1854.0 / 2288, typo: 1491.0 / 1922, ulTop: 217.0 / 2048, ulThick: 150.0 / 2048, boldTop: 217.0 / 2048, boldThick: 215.0 / 2048, stTop: 530.0 / 2048, stThick: 102.0 / 2048, boldStTop: 530.0 / 2048, boldStThick: 102.0 / 2048},
	{family: "helvetica", ascent: 1854.0 / 2048, line: 1854.0 / 2288, typo: 1491.0 / 1922},
	{family: "times new roman", ascent: 1825.0 / 2048, line: 1825.0 / 2268, typo: 1420.0 / 1862, ulTop: 223.0 / 2048, ulThick: 100.0 / 2048, boldTop: 223.0 / 2048, boldThick: 195.0 / 2048, stTop: 530.0 / 2048, stThick: 102.0 / 2048, boldStTop: 530.0 / 2048, boldStThick: 102.0 / 2048},
	{family: "aptos", ascent: 1923.0 / 2048, line: 1923.0 / 2500, typo: 1923.0 / 2500},
	{family: "cambria", ascent: 1946.0 / 2048, line: 1946.0 / 2401, typo: 1593.0 / 2048, ulTop: 125.0 / 2048, ulThick: 116.0 / 2048, boldTop: 105.0 / 2048, boldThick: 156.0 / 2048},
	{family: "candara", ulTop: 133.0 / 2048, ulThick: 20.0 / 2048, boldTop: 133.0 / 2048, boldThick: 20.0 / 2048},
	{family: "century gothic", ascent: 1989.0 / 2048, line: 1989.0 / 2440, typo: 1536.0 / 1962},
	{family: "constantia", ascent: 1950.0 / 2048, line: 1950.0 / 2500, typo: 1538.0 / 2048},
	{family: "corbel", ascent: 1950.0 / 2048, line: 1950.0 / 2500, typo: 1523.0 / 2048},
	{family: "georgia", ascent: 1878.0 / 2048, line: 1878.0 / 2327, typo: 1549.0 / 1993, ulTop: 181.0 / 2048, ulThick: 101.0 / 2048, boldTop: 180.0 / 2048, boldThick: 122.0 / 2048},
	{family: "gill sans mt", ascent: 1903.0 / 2048, line: 1903.0 / 2375, typo: 1415.0 / 1886},
	{family: "palatino linotype", ulTop: 208.0 / 2048, ulThick: 120.0 / 2048, boldTop: 208.0 / 2048, boldThick: 120.0 / 2048},
	{family: "tahoma", ascent: 2049.0 / 2048, line: 2049.0 / 2472, typo: 1566.0 / 1989, ulTop: 170.0 / 2048, ulThick: 130.0 / 2048, boldTop: 144.0 / 2048, boldThick: 201.0 / 2048},
	{family: "trebuchet ms", ascent: 1923.0 / 2048, line: 1923.0 / 2378, typo: 1510.0 / 1930, ulTop: 261.0 / 2048, ulThick: 127.0 / 2048, boldTop: 261.0 / 2048, boldThick: 200.0 / 2048},
	{family: "tw cen mt", ascent: 1753.0 / 2048, line: 1753.0 / 2230, typo: 1413.0 / 1800},
	{family: "verdana", ascent: 2059.0 / 2048, line: 2059.0 / 2489, typo: 1566.0 / 1989, ulTop: 180.0 / 2048, ulThick: 120.0 / 2048, boldTop: 139.0 / 2048, boldThick: 211.0 / 2048},
	{family: "arial black", ascent: 2254.0 / 2048, line: 2254.0 / 2888, typo: 1466.0 / 1900},
	{family: "courier new", ascent: 1705.0 / 2048, line: 1705.0 / 2320, typo: 1255.0 / 1641, ulTop: 477.0 / 2048, ulThick: 84.0 / 2048, boldTop: 418.0 / 2048, boldThick: 205.0 / 2048},
	{family: "lucida sans unicode", ascent: 2246.0 / 2048, line: 2246.0 / 3147, typo: 1604.0 / 2023},
	{family: "rockwell", ascent: 1937.0 / 2048, line: 1937.0 / 2405, typo: 1419.0 / 1875},
	{family: "segoe ui", ascent: 2210.0 / 2048, line: 2210.0 / 2724, typo: 1491.0 / 1922},
	{family: "segoe ui light", ascent: 2210.0 / 2048, line: 2210.0 / 2724, typo: 1491.0 / 1922},
	{family: "dengxian", ascent: 1659.0 / 2048, line: 1659.0 / 2134, typo: 1659.0 / 2134},
	{family: "等线", ascent: 1659.0 / 2048, line: 1659.0 / 2134, typo: 1659.0 / 2134},
	{family: "poppins", ascent: 1050.0 / 1000, line: 1050.0 / 1400, typo: 1050.0 / 1400},
	{family: "liberation sans", ascent: 1854.0 / 2048, line: 1854.0 / 2288, typo: 1491.0 / 1922},
	{family: "dejavu sans mono", ascent: 2059.0 / 2048, line: 2059.0 / 2489, typo: 1566.0 / 1989},
	{family: "comic sans ms", ascent: 2257.0 / 2048, line: 2257.0 / 2854, typo: 1638.0 / 2202},
	{family: "century", ascent: 2019.0 / 2048, line: 2019.0 / 2461, typo: 1516.0 / 1915},
	{family: "century schoolbook", ascent: 2019.0 / 2048, line: 2019.0 / 2461, typo: 1516.0 / 1915},
	{family: "bookman old style", ascent: 1831.0 / 2048, line: 1831.0 / 2304, typo: 1467.0 / 1928},
	{family: "arial narrow", ascent: 1888.0 / 2048, line: 1888.0 / 2319, typo: 1491.0 / 1922},
	{family: "lucida sans typewriter", ascent: 1900.0 / 2048, line: 1900.0 / 2320, typo: 1579.0 / 1999},
	{family: "microsoft jhenghei", ascent: 2203.0 / 2048, line: 2203.0 / 2724, typo: 1823.0 / 2048},
	{family: "微軟正黑體", ascent: 2203.0 / 2048, line: 2203.0 / 2724, typo: 1823.0 / 2048},
	{family: "yu gothic", ascent: 2017.0 / 2048, line: 2017.0 / 2636, typo: 1802.0 / 2048},
	{family: "游ゴシック", ascent: 2017.0 / 2048, line: 2017.0 / 2636, typo: 1802.0 / 2048},
	{family: "ms mincho", ascent: 220.0 / 256, line: 220.0 / 256, typo: 220.0 / 256},
	{family: "ｍｓ 明朝", ascent: 220.0 / 256, line: 220.0 / 256, typo: 220.0 / 256},
	{family: "ms gothic", ascent: 220.0 / 256, line: 220.0 / 256, typo: 220.0 / 256},
	{family: "ｍｓ ゴシック", ascent: 220.0 / 256, line: 220.0 / 256, typo: 220.0 / 256},
	{family: "pmingliu", ascent: 820.0 / 1024, line: 820.0 / 1024, typo: 820.0 / 1024},
	{family: "新細明體", ascent: 820.0 / 1024, line: 820.0 / 1024, typo: 820.0 / 1024},
}

// faceOf returns the entry of family in [faces], nil for none.
func faceOf(family string) *face {
	for i := range faces {
		if strings.EqualFold(faces[i].family, family) {
			return &faces[i]
		}
	}
	return nil
}

// LineShares returns how the Microsoft face PowerPoint prints family with
// splits a line: line, the share of its ascent in its ascent plus descent
// as DirectWrite reads them, and typo, the share of its typographic
// ascender in its ascender plus descender. ok is false for a family whose
// line was not measured.
func LineShares(family string) (line, typo float64, ok bool) {
	if f := faceOf(family); f != nil && f.line > 0 {
		return f.line, f.typo, true
	}
	return 0, 0, false
}

// Ascent returns the ascent, in ems, of the Microsoft face PowerPoint
// prints family with, as DirectWrite reads it (see [LineShares]). ok is
// false for a family whose line was not measured.
func Ascent(family string) (em float64, ok bool) {
	if f := faceOf(family); f != nil && f.ascent > 0 {
		return f.ascent, true
	}
	return 0, false
}

// Underline returns where Microsoft Office draws the single underline of
// text in family at size points, bold or not: the top of the line below
// the baseline and its thickness, in points, each rounded to grid points
// and at least one grid step thick. The application sets the grid: a
// quarter point for Word, 0.72 point for PowerPoint, a 600th of an inch
// for Excel. ok is false for a family whose underline was not measured,
// which keeps its face's own metrics, and for a size or grid that is not
// positive and finite.
func Underline(family string, bold bool, size, grid float64) (top, thick float64, ok bool) {
	if !(size > 0) || !(grid > 0) || math.IsInf(size, 0) || math.IsInf(grid, 0) {
		return 0, 0, false
	}
	f := faceOf(family)
	if f == nil || f.ulThick <= 0 {
		return 0, 0, false
	}
	t, k := f.ulTop, f.ulThick
	if bold {
		t, k = f.boldTop, f.boldThick
	}
	snap := func(v float64) float64 { return math.Round(v/grid) * grid }
	return snap(t * size), max(snap(k*size), grid), true
}

// Strike returns where Word draws the strikeout of text in family at size
// points, bold or not: the top of the line above the baseline and its
// thickness, in points, each rounded to grid points and at least one grid
// step thick. ok is false for a family whose strikeout was not measured,
// which keeps its face's own metrics, and for a size or grid that is not
// positive and finite.
func Strike(family string, bold bool, size, grid float64) (top, thick float64, ok bool) {
	if !(size > 0) || !(grid > 0) || math.IsInf(size, 0) || math.IsInf(grid, 0) {
		return 0, 0, false
	}
	f := faceOf(family)
	if f == nil || f.stThick <= 0 {
		return 0, 0, false
	}
	t, k := f.stTop, f.stThick
	if bold {
		t, k = f.boldStTop, f.boldStThick
	}
	snap := func(v float64) float64 { return math.Round(v/grid) * grid }
	return snap(t * size), max(snap(k*size), grid), true
}
