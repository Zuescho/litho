package pdf

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// TestReader_DroppedContentStreamsListsThePartsLeftOut pins the record of
// the content parts a page's reads leave out: a /Contents element naming an
// object the file lacks, one that is no stream, and a stream that does not
// decode, while the part that reads still gives the page its text.
func TestReader_DroppedContentStreamsListsThePartsLeftOut(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const text = "BT /F1 12 Tf 10 10 Td (kept) Tj ET"
	data := buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /Font << /F1 7 0 R >> >> /Contents [4 0 R 9 0 R 5 0 R 6 0 R] >>",
		"<< /Length 34 >>\nstream\n" + text + "\nendstream",
		"(not a stream)",
		"<< /Filter /FlateDecode /Length 8 >>\nstream\nnot zlib\nendstream",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	})
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	if got, err := r.ExtractText(ctx, 1); err != nil || got == "" {
		t.Fatalf("ExtractText = %q, %v; want the kept part's text", got, err)
	}
	dropped, err := r.droppedContentStreams(ctx)
	if err != nil {
		t.Fatalf("droppedContentStreams: %v", err)
	}
	parts := dropped[1]
	if len(dropped) != 1 || len(parts) != 3 || parts[0].Object != 9 || parts[1].Object != 5 || parts[2].Object != 6 {
		t.Fatalf("dropped %+v, want objects 9, 5 and 6 of page 1", dropped)
	}
	for _, p := range parts {
		if p.Err == nil {
			t.Errorf("object %d dropped without a reason", p.Object)
		}
	}
}

// droppedContentStreams returns, by 1-based page number, the parts of each
// page's content that [Reader.ExtractText] and the other reads of the page's
// operations leave out: a /Contents element that is no stream or does not
// resolve, and a stream that does not decode. A page with none is not
// listed, nor is a page whose content fails as a whole, which those reads
// report. It decodes the content of every page.
func (r *Reader) droppedContentStreams(ctx context.Context) (map[int][]content.DroppedPart, error) {
	pages, err := r.resolvePages(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[int][]content.DroppedPart)
	for i, pg := range pages {
		parts, err := content.DroppedParts(ctx, r.doc, pg.Dict, content.SplitGluedOperators())
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if err != nil {
			r.logger().Debug("dropped content streams: page content does not read", slog.Int("page", i+1), slog.Any("err", err))
			continue
		}
		if len(parts) > 0 {
			out[i+1] = parts
		}
	}
	return out, nil
}
