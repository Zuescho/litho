package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

// errCabinet reports a cabinet the reader cannot take.
var errCabinet = errors.New("malformed cabinet")

const (
	// maxCabinetFolderBytes bounds the uncompressed size of one cabinet
	// folder. Anti-DoS guard, not spec-mandated: the largest pinned
	// package unpacks to 1.1 MB.
	maxCabinetFolderBytes = 16 << 20
	// maxCabinetName bounds a file name of a cabinet, with its NUL.
	// [MS-CAB] 2.4 caps szName at 256 bytes.
	maxCabinetName = 256
)

// cabinet header flags, [MS-CAB] 2.1: a set of cabinets and the reserved
// areas.
const (
	cabPrevCabinet    = 0x0001
	cabNextCabinet    = 0x0002
	cabReservePresent = 0x0004
)

// extractCabinet returns the files of the first Microsoft cabinet inside
// data, by name ([MS-CAB]): data is a cabinet, or a self-extracting
// program that holds one. Only cabinets of one folder set are read, stored
// or LZX-compressed; the checksums are not checked, the caller having
// checked the whole file's hash.
func extractCabinet(data []byte) (map[string][]byte, error) {
	cab, err := findCabinet(data)
	if err != nil {
		return nil, err
	}
	r := cabReader{data: cab}
	r.skip(16)
	coffFiles := r.u32()
	r.skip(6)
	nFolders, nFiles, flags := int(r.u16()), int(r.u16()), r.u16()
	r.skip(4)
	if flags&(cabPrevCabinet|cabNextCabinet) != 0 {
		return nil, fmt.Errorf("%w: a cabinet of a set", errCabinet)
	}
	var folderReserve, dataReserve int
	if flags&cabReservePresent != 0 {
		header := int(r.u16())
		folderReserve, dataReserve = int(r.u8()), int(r.u8())
		r.skip(header)
	}
	if nFolders == 0 || nFiles > maxFontFiles {
		return nil, fmt.Errorf("%w: %d folders, %d files", errCabinet, nFolders, nFiles)
	}
	folders := make([][]byte, nFolders)
	for i := range folders {
		start, blocks, kind := r.u32(), int(r.u16()), r.u16()
		r.skip(folderReserve)
		if r.err != nil {
			break
		}
		if folders[i], err = readFolder(cab, int64(start), blocks, kind, dataReserve); err != nil {
			return nil, fmt.Errorf("folder %d: %w", i, err)
		}
	}
	r.pos = int64(coffFiles)
	files := make(map[string][]byte, nFiles)
	for range nFiles {
		size, offset, folder := r.u32(), r.u32(), int(r.u16())
		r.skip(6)
		name := r.cstring()
		if r.err != nil {
			break
		}
		if folder >= nFolders {
			return nil, fmt.Errorf("%w: %s in folder %d of %d", errCabinet, name, folder, nFolders)
		}
		f := folders[folder]
		if int64(offset)+int64(size) > int64(len(f)) {
			return nil, fmt.Errorf("%w: %s past its folder", errCabinet, name)
		}
		files[name] = f[offset : offset+size]
	}
	if r.err != nil {
		return nil, r.err
	}
	return files, nil
}

// findCabinet returns the cabinet at the first "MSCF" of data whose header
// fits: reserved fields zero, and the size it states within data.
func findCabinet(data []byte) ([]byte, error) {
	for at := 0; ; {
		i := bytes.Index(data[at:], []byte("MSCF"))
		if i < 0 {
			return nil, fmt.Errorf("%w: no cabinet header", errCabinet)
		}
		at += i
		if at+36 <= len(data) && binary.LittleEndian.Uint32(data[at+4:]) == 0 {
			size := int64(binary.LittleEndian.Uint32(data[at+8:]))
			if size >= 36 && int64(at)+size <= int64(len(data)) {
				return data[at : int64(at)+size], nil
			}
		}
		at += 4
	}
}

// readFolder reads and decompresses the blocks of a folder ([MS-CAB] 2.2,
// 2.5): kind's low four bits name the method, 0 stored or 3 LZX, whose
// window bits are bits 8 to 12.
func readFolder(cab []byte, start int64, blocks int, kind uint16, reserve int) ([]byte, error) {
	r := cabReader{data: cab, pos: start}
	var packed []byte
	size := 0
	for range blocks {
		r.skip(4)
		n, u := int(r.u16()), int(r.u16())
		r.skip(reserve)
		b := r.bytes(n)
		if r.err != nil {
			return nil, r.err
		}
		if u > lzxFrame || size+u > maxCabinetFolderBytes {
			return nil, fmt.Errorf("%w: a block of %d bytes after %d", errCabinet, u, size)
		}
		size += u
		packed = append(packed, b...)
	}
	switch kind & 0x0f {
	case 0:
		if len(packed) != size {
			return nil, fmt.Errorf("%w: stored blocks of %d bytes for %d", errCabinet, len(packed), size)
		}
		return packed, nil
	case 3:
		return decodeLZX(packed, uint(kind>>8&0x1f), size)
	}
	return nil, fmt.Errorf("%w: compression type %#04x", errCabinet, kind)
}

// cabReader reads the little-endian fields of a cabinet, its first error
// sticking: a read past the end yields zeros.
type cabReader struct {
	data []byte
	pos  int64
	err  error
}

func (r *cabReader) bytes(n int) []byte {
	if r.err == nil && (n < 0 || r.pos < 0 || r.pos+int64(n) > int64(len(r.data))) {
		r.err = fmt.Errorf("%w: a field past the cabinet's end", errCabinet)
	}
	if r.err != nil {
		return nil
	}
	b := r.data[r.pos : r.pos+int64(n)]
	r.pos += int64(n)
	return b
}

func (r *cabReader) skip(n int) { r.bytes(n) }

func (r *cabReader) u8() uint8 {
	if b := r.bytes(1); b != nil {
		return b[0]
	}
	return 0
}

func (r *cabReader) u16() uint16 {
	if b := r.bytes(2); b != nil {
		return binary.LittleEndian.Uint16(b)
	}
	return 0
}

func (r *cabReader) u32() uint32 {
	if b := r.bytes(4); b != nil {
		return binary.LittleEndian.Uint32(b)
	}
	return 0
}

// cstring reads a NUL-terminated name of at most maxCabinetName bytes.
func (r *cabReader) cstring() string {
	if r.err != nil || r.pos < 0 || r.pos > int64(len(r.data)) {
		return ""
	}
	rest := r.data[r.pos:min(int64(len(r.data)), r.pos+maxCabinetName)]
	i := bytes.IndexByte(rest, 0)
	if i < 0 {
		r.err = fmt.Errorf("%w: a file name without its end", errCabinet)
		return ""
	}
	r.pos += int64(i) + 1
	return string(rest[:i])
}
