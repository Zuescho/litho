package pdf

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// encryptedPassword is the user password of the encrypted fixtures below.
const encryptedPassword = "s3cret"

// TestWriter_AnEditOnAnEncryptedSourceKeepsItsEncryption pins the default
// for every edit of a Writer over a source opened with its password: with no
// [Writer.Encrypt], [Writer.RemoveEncryption], [WithEncryption] or
// [WithEncryptionRemoval], the output is encrypted as the source is, under
// the same parameters and file key, and opens with the source's password
// alone. A PDF/A remediation writes in the clear, as its profile requires.
//
// GenerateBookmarks runs with SkipHeaderFooter, PreferStructureTree and
// DetectNumbering set, the choices the removed command made for its callers;
// the zero value of [BookmarkGenerationOptions] leaves them false.
//
// Redact runs on a single page whose text the region covers whole: on a
// document repeating that page, the text left on the other copy makes the
// redaction refuse with [ErrRedactionIncomplete], encrypted or not.
//
// FlattenTransparency runs on a page it flattens. On an opaque document it
// queues no edit, and a Writer with no edit copies its source, encryption
// included; the removed command passed [WithFullRewrite] to rewrite it.
func TestWriter_AnEditOnAnEncryptedSourceKeepsItsEncryption(t *testing.T) {
	t.Parallel()

	doc := encryptBytes(t, threePagePDF(), encryptedPassword)
	if opensWithoutAPassword(t, doc) {
		t.Fatal("precondition: the encrypted fixture opens with no password")
	}
	onePage := encryptBytes(t, untaggedHeadingPDF(), encryptedPassword)
	form := encryptBytes(t, formPDF(), encryptedPassword)
	translucent := encryptBytes(t, translucentCyanPDF(), encryptedPassword)
	png := buildPNG(t, false)

	for _, tc := range []struct {
		name string
		src  []byte
		edit func(ctx context.Context, t *testing.T, w *Writer) error
	}{
		{"AddAttachment", doc, func(_ context.Context, _ *testing.T, w *Writer) error {
			w.AddAttachment("table.csv", []byte("a,b\n1,2\n"), "text/csv")
			return nil
		}},
		{"RemoveAttachment", doc, func(_ context.Context, _ *testing.T, w *Writer) error {
			w.RemoveAttachment("absent.csv")
			return nil
		}},
		{"AutoTag", doc, func(_ context.Context, _ *testing.T, w *Writer) error {
			w.AutoTag()
			return nil
		}},
		{"FlattenForm", form, func(_ context.Context, _ *testing.T, w *Writer) error {
			w.FlattenForm()
			return nil
		}},
		{"GenerateBookmarks", doc, func(_ context.Context, _ *testing.T, w *Writer) error {
			w.GenerateBookmarks(BookmarkGenerationOptions{
				SkipHeaderFooter:    true,
				PreferStructureTree: true,
				DetectNumbering:     true,
			}, models.BookmarkReplace)
			return nil
		}},
		{"SetFormField", form, func(_ context.Context, _ *testing.T, w *Writer) error {
			w.SetFormField("name", "x")
			return nil
		}},
		{"SetMetadata", doc, func(_ context.Context, _ *testing.T, w *Writer) error {
			w.SetMetadata(models.Metadata{Title: "T"})
			return nil
		}},
		{"StampText", doc, func(_ context.Context, _ *testing.T, w *Writer) error {
			return w.StampText(TextStamp{Text: "DRAFT"})
		}},
		{"StampImage", doc, func(_ context.Context, _ *testing.T, w *Writer) error {
			return w.StampImage(ImageStamp{Data: png, MimeType: "image/png"})
		}},
		{"StampPDF", doc, func(_ context.Context, t *testing.T, w *Writer) error {
			return w.StampPDF(PDFStamp{Source: openColorPDF(t, untaggedHeadingPDF())})
		}},
		{"RemediatePDFA", doc, func(ctx context.Context, _ *testing.T, w *Writer) error {
			_, err := w.RemediatePDFA(ctx, models.PDFA2b)
			return err
		}},
		{"Redact", onePage, func(ctx context.Context, _ *testing.T, w *Writer) error {
			_, err := w.Redact(ctx, []models.RedactRegion{{Page: 1, Rect: [4]float64{0, 650, 600, 770}}})
			return err
		}},
		{"FlattenTransparency", translucent, func(ctx context.Context, _ *testing.T, w *Writer) error {
			_, err := w.FlattenTransparency(ctx, WithFlattenDPI(72))
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			w := NewWriter(openColorPDF(t, tc.src, WithPassword(encryptedPassword)))
			t.Cleanup(func() { _ = w.Close() })
			if err := tc.edit(t.Context(), t, w); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			out := writeAll(t, w)
			if tc.name == "RemediatePDFA" {
				if !opensWithoutAPassword(t, out) {
					t.Errorf("the PDF/A output needs a password")
				}
				return
			}
			assertKeepsEncryption(t, tc.src, out, encryptedPassword)
		})
	}
}

// TestPipeline_APageOperationOnAnEncryptedSourceKeepsItsEncryption is the
// pipeline half of [TestWriter_AnEditOnAnEncryptedSourceKeepsItsEncryption]:
// a page operation on one encrypted document keeps its encryption across the
// intermediate files, written in the clear. A merge with an encrypted source
// is refused unless the caller says what the output takes, and so are pages
// an Apply stage copies from an encrypted source.
func TestPipeline_APageOperationOnAnEncryptedSourceKeepsItsEncryption(t *testing.T) {
	t.Parallel()

	enc := encryptBytes(t, threePagePDF(), encryptedPassword)
	for _, tc := range []struct {
		name  string
		build func(t *testing.T, encrypted, plain *Reader) *Pipeline
		opts  []WriteOption
		// kept is true for an output encrypted as the source, false for one
		// in the clear.
		kept bool
		// refused is the error the pipeline returns, nil when it writes.
		refused error
	}{
		{"delete", func(_ *testing.T, encrypted, _ *Reader) *Pipeline {
			return NewPipeline().Open(encrypted).Apply(func(_ context.Context, w *Writer) error { return w.DeletePages(1) })
		}, nil, true, nil},
		{"rotate", func(_ *testing.T, encrypted, _ *Reader) *Pipeline {
			return NewPipeline().Open(encrypted).Apply(func(_ context.Context, w *Writer) error { return w.RotatePages(90) })
		}, nil, true, nil},
		{"split", func(_ *testing.T, encrypted, _ *Reader) *Pipeline {
			return NewPipeline().Open(encrypted).Split([]int{1})
		}, nil, true, nil},
		{"split, then rotate", func(_ *testing.T, encrypted, _ *Reader) *Pipeline {
			return NewPipeline().Open(encrypted).Split([]int{1, 2}).Apply(func(_ context.Context, w *Writer) error { return w.RotatePages(90) })
		}, nil, true, nil},
		{"rotate, then split", func(_ *testing.T, encrypted, _ *Reader) *Pipeline {
			return NewPipeline().Open(encrypted).Apply(func(_ context.Context, w *Writer) error { return w.RotatePages(90) }).Split([]int{2})
		}, nil, true, nil},
		{"split, the removal given to the stage", func(_ *testing.T, encrypted, _ *Reader) *Pipeline {
			return NewPipeline().Open(encrypted).Split([]int{1}, WithEncryptionRemoval()).Apply(func(_ context.Context, w *Writer) error { return w.RotatePages(90) })
		}, nil, false, nil},
		{"rotate, the removal given to the pipeline", func(_ *testing.T, encrypted, _ *Reader) *Pipeline {
			return NewPipeline().Open(encrypted).Apply(func(_ context.Context, w *Writer) error { return w.RotatePages(90) })
		}, []WriteOption{WithEncryptionRemoval()}, false, nil},
		{"merge, only the source is encrypted", func(_ *testing.T, encrypted, plain *Reader) *Pipeline {
			return NewPipeline().Open(plain).Merge([]*Reader{encrypted})
		}, nil, false, ErrEncryptionDropped},
		{"split, then a merge", func(_ *testing.T, encrypted, plain *Reader) *Pipeline {
			return NewPipeline().Open(encrypted).Split([]int{1}).Merge([]*Reader{plain})
		}, nil, false, ErrEncryptionDropped},
		{"merge, the removal given to the stage", func(_ *testing.T, encrypted, plain *Reader) *Pipeline {
			return NewPipeline().Open(plain).Merge([]*Reader{encrypted}, WithEncryptionRemoval())
		}, nil, false, nil},
		{"merge, the removal given to the pipeline", func(_ *testing.T, encrypted, plain *Reader) *Pipeline {
			return NewPipeline().Open(plain).Merge([]*Reader{encrypted}).Apply(func(_ context.Context, w *Writer) error { return w.RotatePages(90) })
		}, []WriteOption{WithEncryptionRemoval()}, false, nil},
		{"merge pipelines", func(_ *testing.T, encrypted, plain *Reader) *Pipeline {
			return NewPipeline().MergePipelines([]*Pipeline{NewPipeline().Open(encrypted).Split([]int{1}), NewPipeline().Open(plain)})
		}, nil, false, ErrEncryptionDropped},
		{"compose", func(_ *testing.T, encrypted, _ *Reader) *Pipeline {
			return NewPipeline().Compose(612, 792, []Placement{{Source: encrypted, Page: 1}})
		}, nil, false, ErrEncryptionDropped},
		{"insert, only the source is encrypted", func(_ *testing.T, encrypted, plain *Reader) *Pipeline {
			return NewPipeline().Open(plain).Apply(func(_ context.Context, w *Writer) error { return w.InsertPages(0, encrypted) })
		}, nil, false, ErrEncryptionDropped},
		{"stamp, only the stamp is encrypted", func(_ *testing.T, encrypted, plain *Reader) *Pipeline {
			return NewPipeline().Open(plain).Apply(func(_ context.Context, w *Writer) error {
				return w.StampPDF(PDFStamp{Source: encrypted})
			})
		}, nil, false, ErrEncryptionDropped},
		{"insert, the removal given to the pipeline", func(_ *testing.T, encrypted, plain *Reader) *Pipeline {
			return NewPipeline().Open(plain).Apply(func(_ context.Context, w *Writer) error { return w.InsertPages(0, encrypted) }).
				Apply(func(_ context.Context, w *Writer) error { return w.RotatePages(90) })
		}, []WriteOption{WithEncryptionRemoval()}, false, nil},
		{"stamp, the removal asked by the stage", func(_ *testing.T, encrypted, plain *Reader) *Pipeline {
			return NewPipeline().Open(plain).Apply(func(_ context.Context, w *Writer) error {
				w.RemoveEncryption()
				return w.StampPDF(PDFStamp{Source: encrypted})
			})
		}, nil, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			p := tc.build(t, openColorPDF(t, enc, WithPassword(encryptedPassword)), openColorPDF(t, untaggedHeadingPDF()))
			if tc.refused != nil {
				var out bytes.Buffer
				if _, err := p.WriteTo(context.Background(), &out, tc.opts...); !errors.Is(err, tc.refused) {
					t.Fatalf("Pipeline.WriteTo = %v, want %v", err, tc.refused)
				}
				if out.Len() != 0 {
					t.Errorf("the refused pipeline wrote %d bytes", out.Len())
				}
				return
			}
			out := runPipeline(t, p, tc.opts...)
			if !tc.kept {
				if !opensWithoutAPassword(t, out) {
					t.Errorf("the output of %s needs a password", tc.name)
				}
				return
			}
			assertKeepsEncryption(t, enc, out, encryptedPassword)
		})
	}
}

// TestPipeline_ACompactingRewriteOfAnEncryptedSourceKeepsItsEncryption pins
// the same default on a pipeline with no stage, written in full with every
// compaction pass: the passes run before the objects are encrypted, under the
// source's handler.
func TestPipeline_ACompactingRewriteOfAnEncryptedSourceKeepsItsEncryption(t *testing.T) {
	t.Parallel()

	src := encryptBytes(t, threePagePDF(), encryptedPassword)
	r := openColorPDF(t, src, WithPassword(encryptedPassword))
	out := runPipeline(t, NewPipeline().Open(r),
		WithFullRewrite(), WithObjectStreams(), WithDedup(), WithImageRecompression(), WithFontSubsetting())
	assertKeepsEncryption(t, src, out, encryptedPassword)
}
