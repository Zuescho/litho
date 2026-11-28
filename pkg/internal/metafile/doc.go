// Package metafile draws Windows metafiles, the EMF ([MS-EMF]) and WMF
// ([MS-WMF]) pictures Office and LibreOffice documents hold, as vector
// fragments of package typeset: paths stay paths and text stays text,
// shaped in the conversion's fonts.
//
// One device-context model ([MS-EMF] 3.1, [MS-WMF] 3.1.5) serves both
// formats: the 32-bit records of an EMF and the 16-bit records of a WMF
// are two readers over it. A WMF that carries an EMF in its comment
// records ([MS-WMF] 2.3.6.2) draws that EMF, as LibreOffice and Word do.
//
// The records drawn are the ones Office pictures use: the header and its
// frame, the mapping modes, window, viewport and world transforms, pens,
// brushes (solid, hatched, pattern) and fonts in the object table, lines,
// polylines, polygons, poly-polygons, rectangles, ellipses, arcs, chords,
// pies, rounded rectangles, Bézier curves, paths, text, device-independent
// bitmaps under the common raster operations, gradient fills, and clipping
// by rectangles, regions and paths with the saved device contexts. EMF+
// records ([MS-EMFPLUS]) are not read: a dual file draws through its EMF
// records, which carry the same picture, and a file with EMF+ records
// alone draws nothing, with a warning.
//
// Every length, count and offset a record states is checked against the
// bytes present; record counts, the object table, path points, the saved
// contexts, bitmap pixels and text lengths are capped. A malformed record
// ends the picture with a warning, keeping what was drawn before it.
package metafile
