package main

import "testing"

func FuzzExtractCabinet(f *testing.F) {
	packed, want := testLZXStream()
	good := testCabinet(packed, len(want))
	f.Add(good)
	f.Add(good[:len(good)/2])
	f.Fuzz(func(_ *testing.T, data []byte) {
		_, _ = extractCabinet(data) //nolint:errcheck // a malformed cabinet is an error, never a panic
	})
}
