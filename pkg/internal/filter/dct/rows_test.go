package dct

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
)

// TestRowDecoder_ReadsWhatDecodeReads pins that a JPEG decoded by rows gives
// the rows [Decode] gives, whatever its components and sampling, when its
// scan is cut short, and when its frame declares more lines than the image
// states.
func TestRowDecoder_ReadsWhatDecodeReads(t *testing.T) {
	t.Parallel()

	const w, h = 75, 53
	for _, comps := range []int{1, 3, 4} {
		for _, sub := range []Subsampling{Subsample444, Subsample420} {
			samples := make([]byte, w*h*comps)
			for i := range samples {
				samples[i] = byte(i*7 + i/w*3)
			}
			whole, err := Encode(context.Background(), samples, w, h, comps, EncodeOptions{Quality: 90, Subsampling: sub})
			if err != nil {
				t.Fatal(err)
			}
			sos := bytes.Index(whole, []byte{0xFF, 0xDA})
			tall := bytes.Clone(whole)
			sof := bytes.Index(tall, []byte{0xFF, 0xC0})
			tall[sof+5], tall[sof+6] = 1, 0
			for name, data := range map[string][]byte{"whole": whole, "cut": whole[:sos+(len(whole)-sos)/2], "tall": tall} {
				t.Run(fmt.Sprintf("%d components, sampling %v, %s", comps, sub, name), func(t *testing.T) {
					t.Parallel()
					want, _, _, _, err := Decode(context.Background(), data, -1, h, DefaultMaxSamples)
					if err != nil {
						t.Fatal(err)
					}
					rd, err := NewRowDecoder(context.Background(), data, -1, h)
					if err != nil {
						t.Fatal(err)
					}
					if rd.Width != w || rd.Height != h || rd.Components != comps {
						t.Fatalf("%dx%d of %d components, want %dx%d of %d", rd.Width, rd.Height, rd.Components, w, h, comps)
					}
					var got []byte
					err = rd.Decode(context.Background(), func(y int, row []byte) error {
						if y != len(got)/(w*comps) {
							t.Errorf("row %d after %d bytes", y, len(got))
						}
						got = append(got, row...)
						return nil
					})
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(got, want) {
						t.Errorf("%d bytes by rows differ from the %d of Decode", len(got), len(want))
					}
				})
			}
		}
	}
}

// TestNewRowDecoder_Refuses refuses a progressive frame, whose rows no scan
// codes whole, and a frame of more blocks than its data holds bits, before
// it allocates a row.
func TestNewRowDecoder_Refuses(t *testing.T) {
	t.Parallel()

	data, err := Encode(context.Background(), make([]byte, 64*64), 64, 64, 1, EncodeOptions{Quality: 90})
	if err != nil {
		t.Fatal(err)
	}
	sof := bytes.Index(data, []byte{0xFF, 0xC0})
	progressive := bytes.Clone(data)
	progressive[sof+1] = 0xC2
	if _, err := NewRowDecoder(context.Background(), progressive, -1, 0); !errors.Is(err, ErrRowOrder) {
		t.Errorf("progressive: %v, want ErrRowOrder", err)
	}
	huge := bytes.Clone(data)
	copy(huge[sof+5:], []byte{0xFF, 0xFF, 0xFF, 0xFF})
	if _, err := NewRowDecoder(context.Background(), huge, -1, 0); !errors.Is(err, ErrLimit) {
		t.Errorf("65535 by 65535: %v, want ErrLimit", err)
	}
}

// FuzzRowDecoder feeds the row decoder what a file may hold: it ends, and
// hands on each row of the frame once, in order, or fails.
func FuzzRowDecoder(f *testing.F) {
	for _, comps := range []int{1, 3, 4} {
		data, err := Encode(context.Background(), make([]byte, 24*24*comps), 24, 24, comps, EncodeOptions{Quality: 75, Subsampling: Subsample420})
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		rd, err := NewRowDecoder(context.Background(), data, -1, 0)
		if err != nil {
			return
		}
		rows := 0
		err = rd.Decode(context.Background(), func(y int, row []byte) error {
			if y != rows || len(row) != rd.Width*rd.Components {
				t.Fatalf("row %d of %d bytes, want row %d of %d", y, len(row), rows, rd.Width*rd.Components)
			}
			rows++
			return nil
		})
		if err == nil && rows != rd.Height {
			t.Fatalf("%d rows of %d", rows, rd.Height)
		}
	})
}
