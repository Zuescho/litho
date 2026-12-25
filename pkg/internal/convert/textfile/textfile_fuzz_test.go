package textfile_test

import (
	"bytes"
	"context"
	"io"
	"testing"
	"testing/iotest"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/textfile"
	"github.com/gotenberg/litho/pkg/models"
)

// FuzzDecode reads arbitrary bytes under each kind of locale: the text is
// UTF-8, and the same whole and in pieces.
func FuzzDecode(f *testing.F) {
	f.Add([]byte("\xff\xfea\x00\xe9\x00"), "")
	f.Add([]byte("\xff\xfea\x00\xe9"), "")
	f.Add([]byte("caf\xe9 \x93\xfa"), "ja-JP")
	f.Add([]byte("\x81\x30\x81"), "zh-CN")
	f.Add([]byte("\xcf\xf0"), "ru-RU")
	f.Fuzz(func(t *testing.T, data []byte, locale string) {
		whole, _, err := textfile.Decode(context.Background(), data, models.Locale(locale))
		if err != nil {
			t.Fatal(err)
		}
		if !utf8.ValidString(whole) {
			t.Fatalf("not UTF-8: %q", whole)
		}
		text, err := textfile.Open(context.Background(), pipe{iotest.HalfReader(bytes.NewReader(data))}, models.Locale(locale), office.SourceOptions{})
		if err != nil {
			t.Fatal(err)
		}
		pieces, err := io.ReadAll(text)
		if err != nil {
			t.Fatal(err)
		}
		if got := bytes.ToValidUTF8(pieces, []byte("\uFFFD")); string(got) != whole {
			t.Fatalf("in pieces %q, whole %q", got, whole)
		}
	})
}
