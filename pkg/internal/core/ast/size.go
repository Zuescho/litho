package ast

import "unsafe"

// The sizes the memory a parsed value holds adds up: an interface slot, a
// string's and a slice's header, the box of a reference, of a number and of a
// stream beside its dictionary.
const (
	// SlotBytes is what one interface slot holding a value takes: an array
	// element, a dictionary value, a cached object.
	SlotBytes      = int64(unsafe.Sizeof(PdfObject(nil)))
	stringBytes    = int64(unsafe.Sizeof(""))
	sliceBytes     = int64(unsafe.Sizeof(PdfArray(nil)))
	referenceBytes = int64(unsafe.Sizeof(PdfIndirectRef{}))
	// scalarBytes is the box of an integer or a real: 8 bytes, allocated
	// with the bytes the lexer read it from, which then live as long.
	scalarBytes = 16
	// unboxedInts is the count of integers from 0 an interface holds with no
	// box: the Go runtime keeps one value of each.
	unboxedInts = 256
	// StreamBytes is what a parsed stream holds beside its dictionary and
	// its data: its value and the state of its loader.
	StreamBytes = 160
)

// The sizes [DictBytes] adds up: the map's header; the slots of one group,
// which a map of at most smallDictEntries entries holds; the bytes of each
// slot of a larger table, whose slots number a power of two the entries fill
// at most to seven eighths; and the bytes an entry takes, on average, once the
// map spreads over several tables of tableSlots slots.
const (
	mapHeaderBytes   = 48
	smallDictBytes   = 336
	smallDictEntries = 8
	mapSlotBytes     = 38
	tableSlots       = 1024
	spreadEntryBytes = 61
)

// LeafBytes returns what a value that holds no other value keeps beside the
// slot that holds it: a name's or a string's header and bytes, the box of a
// number or a reference, nothing for null and the booleans. It returns 0 for
// an array, a dictionary or a stream, whose parts [ArrayBytes], [DictBytes]
// and [StreamBytes] count.
//
// These sizes, [ArrayBytes] and [DictBytes] are the one definition of what a
// parsed value holds: the parser charges each value it builds by them, and a
// document's object cache counts what it keeps by them. They are what the Go
// runtime allocates, measured against the live heap of parsed objects: within
// a tenth of it for dictionaries, arrays and numbers, above it for strings.
func LeafBytes(o PdfObject) int64 {
	switch v := o.(type) {
	case PdfInt:
		if v >= 0 && v < unboxedInts {
			return 0
		}
		return scalarBytes
	case PdfReal:
		return scalarBytes
	case PdfIndirectRef:
		return referenceBytes
	case PdfName:
		return stringBytes + int64(len(v))
	case PdfString:
		return stringBytes + int64(len(v))
	}
	return 0
}

// ArrayBytes returns what an array of n elements takes beside its elements'
// values: its header and n slots.
func ArrayBytes(n int) int64 {
	return sliceBytes + int64(n)*SlotBytes
}

// DictBytes returns what the table of a dictionary of n entries takes, beside
// its keys' bytes and its values.
func DictBytes(n int) int64 {
	switch {
	case n <= 0:
		return mapHeaderBytes
	case n <= smallDictEntries:
		return smallDictBytes
	case n <= tableSlots*7/8:
		slots := 2 * smallDictEntries
		for slots*7/8 < n {
			slots *= 2
		}
		return mapHeaderBytes + int64(slots)*mapSlotBytes
	}
	return mapHeaderBytes + int64(n)*spreadEntryBytes
}

// ValueBytes returns what the value o holds beside the slot that holds it:
// [LeafBytes] for a leaf, and for a container its table or its slots and
// everything its values hold in turn, a key's bytes included. A stream counts
// its dictionary and [StreamBytes], not its data, which [PdfStream.DataSize]
// gives. The walk descends as deeply as the parser nests values, which it
// bounds.
func ValueBytes(o PdfObject) int64 {
	switch v := o.(type) {
	case PdfArray:
		n := ArrayBytes(len(v))
		for _, e := range v {
			n += ValueBytes(e)
		}
		return n
	case PdfDict:
		return dictValueBytes(v)
	case PdfStream:
		return StreamBytes + dictValueBytes(v.Dict)
	}
	return LeafBytes(o)
}

// dictValueBytes returns what the dictionary d holds: its table and each
// entry's key bytes and value.
func dictValueBytes(d PdfDict) int64 {
	n := DictBytes(len(d))
	for k, e := range d {
		n += int64(len(k)) + ValueBytes(e)
	}
	return n
}
