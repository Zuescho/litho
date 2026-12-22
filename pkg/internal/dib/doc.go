// Package dib decodes the device-independent bitmaps of Windows and OS/2:
// the picture of a BMP file, and the one a metafile's record carries. It
// reads a header, a colour table and pixels of 1, 4, 8, 16, 24 or 32 bits,
// uncompressed, run-length encoded or under channel masks.
//
// Every size a header states is bounded before it is used. The pixels are
// allocated by the header's width and height, which the caller checks
// against its pixel cap and charges to its budget before it decodes.
package dib
