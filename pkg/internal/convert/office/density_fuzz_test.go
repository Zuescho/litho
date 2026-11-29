package office

import "testing"

func FuzzDensity(f *testing.F) {
	f.Add(pngWith(f, 11811, 1))
	f.Add(pngWith(f, 11811, 1)[:40])
	f.Add([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 16, 'J', 'F', 'I', 'F', 0, 1, 2, 1, 0, 72, 0, 72, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		x, y, ok := Density(data)
		if ok && (x < minDensity || y < minDensity || x > maxDensity || y > maxDensity) {
			t.Fatalf("density %v, %v out of range", x, y)
		}
	})
}
