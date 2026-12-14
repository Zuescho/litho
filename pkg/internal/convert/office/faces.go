package office

import "strings"

// face is what Microsoft Office reads from a face it prints a family
// with, where the faces litho draws the family in record otherwise or not
// at all. family is the family's lower-case name.
//
// line and typo split PowerPoint's line: line is the share of the face's
// ascent in its ascent plus descent as DirectWrite reads them, the OS/2
// typographic ascender and descender for a face that sets
// USE_TYPO_METRICS, else its win ascent and descent; typo is the share of
// its typographic ascender in its ascender plus descender.
type face struct {
	family     string
	line, typo float64
}

// faces holds the Microsoft faces Office prints: their metrics read from
// the programs the prints embed, in units of 2048, which the stand-ins
// record otherwise. Carlito records Calibri's win metrics as its hhea
// ones, the line a face takes in litho, but a real Calibri records others
// there. Helvetica prints in Arial.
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
var faces = [...]face{
	{family: "calibri", line: 1950.0 / 2500, typo: 1536.0 / 2048},
	{family: "calibri light", line: 1950.0 / 2500, typo: 1536.0 / 2048},
	{family: "arial", line: 1854.0 / 2288, typo: 1491.0 / 1922},
	{family: "helvetica", line: 1854.0 / 2288, typo: 1491.0 / 1922},
	{family: "times new roman", line: 1825.0 / 2268, typo: 1420.0 / 1862},
	{family: "aptos", line: 1923.0 / 2500, typo: 1923.0 / 2500},
	{family: "cambria", line: 1946.0 / 2401, typo: 1593.0 / 2048},
	{family: "century gothic", line: 1989.0 / 2440, typo: 1536.0 / 1962},
	{family: "constantia", line: 1950.0 / 2500, typo: 1538.0 / 2048},
	{family: "corbel", line: 1950.0 / 2500, typo: 1523.0 / 2048},
	{family: "georgia", line: 1878.0 / 2327, typo: 1549.0 / 1993},
	{family: "gill sans mt", line: 1903.0 / 2375, typo: 1415.0 / 1886},
	{family: "trebuchet ms", line: 1923.0 / 2378, typo: 1510.0 / 1930},
	{family: "tw cen mt", line: 1753.0 / 2230, typo: 1413.0 / 1800},
	{family: "verdana", line: 2059.0 / 2489, typo: 1566.0 / 1989},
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
	if f := faceOf(family); f != nil {
		return f.line, f.typo, true
	}
	return 0, 0, false
}
