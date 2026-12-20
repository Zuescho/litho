package ooxml

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"runtime"
	"testing"
)

// tiledTIFF returns a 64 by 64 gray TIFF of one Deflate tile of tw by th
// pixels whose stream inflates to n zero bytes.
func tiledTIFF(t *testing.T, tw, th uint32, n int) []byte {
	t.Helper()
	var z bytes.Buffer
	zw, err := zlib.NewWriterLevel(&z, zlib.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	zero := make([]byte, 1<<16)
	for written := 0; written < n; written += len(zero) {
		if _, err := zw.Write(zero); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	le := binary.LittleEndian
	entries := [][3]uint32{{256, 4, 64}, {257, 4, 64}, {258, 3, 8}, {259, 3, 8}, {262, 3, 1}, {277, 3, 1}, {322, 4, tw}, {323, 4, th}, {324, 4, 0}, {325, 4, uint32(z.Len())}} //nolint:gosec // a few kilobytes
	data := le.AppendUint32([]byte("II*\x00"), 8)
	data = le.AppendUint16(data, uint16(len(entries))) //nolint:gosec // ten entries
	tile := uint32(8 + 2 + 12*len(entries) + 4)        //nolint:gosec // past the IFD
	for _, e := range entries {
		v := e[2]
		if e[0] == 324 {
			v = tile
		}
		data = le.AppendUint16(data, uint16(e[0])) //nolint:gosec // TIFF tags
		data = le.AppendUint16(data, uint16(e[1])) //nolint:gosec // TIFF types
		data = le.AppendUint32(data, 1)
		if e[1] == 3 {
			data = le.AppendUint32(data, v&0xFFFF)
		} else {
			data = le.AppendUint32(data, v)
		}
	}
	data = append(data, 0, 0, 0, 0)
	return append(data, z.Bytes()...)
}

// TestDecodePicture_RefusesATIFFTileFarPastItsPage locks that a TIFF
// picture's tile, which golang.org/x/image/tiff inflates up to eight bytes
// a pixel of the tile, may not be far larger than its page: a 64 by 64
// page of one tile of 65,520 by 65,520 pixels would inflate its stream
// whole, gigabytes from the input cap, charged to nothing.
func TestDecodePicture_RefusesATIFFTileFarPastItsPage(t *testing.T) {
	data := tiledTIFF(t, 65520, 65520, 32<<20)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, _, err := DecodePicture(context.Background(), data, nil, "p")
	runtime.ReadMemStats(&after)
	if err == nil {
		t.Error("a tile far past its page decodes")
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 8<<20 {
		t.Errorf("decoding allocated %d bytes", grew)
	}
}
