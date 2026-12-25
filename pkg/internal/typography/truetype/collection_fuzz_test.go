package truetype

import (
	"bytes"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
)

// FuzzCollection feeds arbitrary bytes to [Faces], [ReadInfoAt],
// [ExtractFace] and [ExtractShared], which read the font files of the
// machine. The contract is crash-freedom, an extracted face reads as a
// program, and faces extracted together are the ones extracted alone.
func FuzzCollection(f *testing.F) {
	valid := fontbuild.Collection(testProgram(0), collectionFace("TestSans", "Regular", 600))
	f.Add(valid)
	f.Add(valid[:len(valid)/2])
	f.Add(minimalSfnt())
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			return
		}
		r, size := bytes.NewReader(data), int64(len(data))
		dirs, err := Faces(r, size)
		if err != nil {
			return
		}
		if shared, starts, err := ExtractShared(r, size, dirs, 1<<20); err == nil {
			for i, at := range starts {
				program := shared[at:]
				alone, err := ExtractFace(r, size, dirs[i], 1<<20)
				if err != nil {
					continue // a face past the bound with padding alone
				}
				again, err := ExtractFace(bytes.NewReader(program), int64(len(program)), 0, 1<<20)
				if err != nil || !bytes.Equal(again, alone) {
					t.Errorf("the face at %d extracted with the others is not the one extracted alone: %v", dirs[i], err)
				}
			}
		}
		for _, dir := range dirs {
			if info, err := ReadInfoAt(r, size, dir); err == nil {
				_ = info.EmbeddingRestricted()
			}
			if program, err := ExtractFace(r, size, dir, 1<<20); err == nil && !IsSfnt(program) {
				t.Errorf("extracted face at %d is no sfnt program", dir)
			}
		}
	})
}
