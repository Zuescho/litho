package office

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestReadSource_HoldsOrSpools pins where a source lies: in memory, charged
// to the budget, up to its hold; past it in a temp file that costs the
// budget nothing and is removed on Close. Both read the same bytes.
func TestReadSource_HoldsOrSpools(t *testing.T) {
	t.Parallel()
	data := []byte(strings.Repeat("a package's bytes ", 1000))
	for _, tc := range []struct {
		hold     int64
		inMemory bool
	}{
		{0, true}, {int64(len(data)), true}, {int64(len(data)) - 1, false}, {1, false},
	} {
		ctx, mem, end := limits.WithBudget(context.Background(), models.Limits{})
		dir := t.TempDir()
		s, err := ReadSource(ctx, bytes.NewReader(data), SourceOptions{Hold: tc.hold, Dir: dir})
		if err != nil {
			t.Fatalf("hold %d: %v", tc.hold, err)
		}
		if s.InMemory() != tc.inMemory || s.Size() != int64(len(data)) {
			t.Errorf("hold %d: in memory %v, %d bytes; want %v, %d", tc.hold, s.InMemory(), s.Size(), tc.inMemory, len(data))
		}
		want := int64(0)
		if tc.inMemory {
			want = int64(len(data))
		}
		if mem.Held() != want {
			t.Errorf("hold %d: the budget holds %d bytes, want %d", tc.hold, mem.Held(), want)
		}
		got := make([]byte, len(data)-3)
		if _, err := s.ReadAt(got, 3); err != nil || !bytes.Equal(got, data[3:]) {
			t.Errorf("hold %d: ReadAt: %v, or other bytes", tc.hold, err)
		}
		if whole, err := s.Bytes(ctx); err != nil || !bytes.Equal(whole, data) {
			t.Errorf("hold %d: Bytes: %v, or other bytes", tc.hold, err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if mem.Held() != 0 {
			t.Errorf("hold %d: the budget holds %d bytes after Close", tc.hold, mem.Held())
		}
		if left, _ := os.ReadDir(dir); len(left) != 0 {
			t.Errorf("hold %d: Close left %d files", tc.hold, len(left))
		}
		end()
	}
}

// TestReadSource_RefusesPastItsCap pins the cap on a source: one byte past
// MaxBytes fails with limits.ErrInputTooLarge in memory and in a temp
// file alike, and leaves no file behind.
func TestReadSource_RefusesPastItsCap(t *testing.T) {
	t.Parallel()
	data := bytes.Repeat([]byte{7}, 4096)
	for _, hold := range []int64{0, 100} {
		dir := t.TempDir()
		_, err := ReadSource(context.Background(), bytes.NewReader(data), SourceOptions{MaxBytes: int64(len(data)) - 1, Hold: hold, Dir: dir})
		if !errors.Is(err, limits.ErrInputTooLarge) {
			t.Errorf("hold %d: %v, want ErrInputTooLarge", hold, err)
		}
		if left, _ := os.ReadDir(dir); len(left) != 0 {
			t.Errorf("hold %d: the refusal left %d files", hold, len(left))
		}
		s, err := ReadSource(context.Background(), bytes.NewReader(data), SourceOptions{MaxBytes: int64(len(data)), Hold: hold, Dir: dir})
		if err != nil {
			t.Errorf("hold %d, at the cap: %v", hold, err)
		}
		_ = s.Close() // the temp directory goes with the test
	}
}

// TestCheckParsedBytes pins the count of the parsed parts: pictures,
// fonts and embedded objects are left out of it.
func TestCheckParsedBytes(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{
		"word/document.xml": true, "_rels/.rels": true, "mimetype": true, "word/vmlDrawing1.vml": true,
		"word/media/image1.JPEG": false, "Pictures/a.png": false, "word/fonts/font1.odttf": false, "word/embeddings/oleObject1.bin": false,
	} {
		if got := ParsedPart(name); got != want {
			t.Errorf("ParsedPart(%q) = %v, want %v", name, got, want)
		}
	}
}
