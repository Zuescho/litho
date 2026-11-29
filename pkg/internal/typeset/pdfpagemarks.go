package typeset

import (
	"bytes"
	"context"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// withoutMCIDs returns the content of the page pg of doc without the
// operators of its marked-content sequences that name an MCID: a BDC whose
// properties, inline or in the page's /Properties resources, hold /MCID,
// and the EMC that ends it (ISO 32000-1, 14.6, 14.7.4.2). What the sequence
// draws stays. An embedded page is one figure of the document that embeds
// it, whose structure owns none of the embedded file's elements: an MCID
// left in the form would name content of the document's page that no
// element owns (ISO 14289-1, 7.1). Other marked content, artifacts and
// optional content included, stays. Content that does not tokenize fails.
func withoutMCIDs(ctx context.Context, doc *document.Document, pg *document.Page, data []byte) ([]byte, error) {
	if !bytes.Contains(data, []byte("BDC")) {
		return data, nil
	}
	ops, ranges, err := content.ParseStreamDataWithOffsets(ctx, data)
	if err != nil {
		return nil, err
	}
	if ops == nil && len(bytes.TrimSpace(data)) > 0 {
		return nil, fmt.Errorf("the content does not tokenize")
	}
	props := pageProperties(ctx, doc, pg)
	var open []bool
	drop := make([]bool, len(ops))
	found := false
	for i, op := range ops {
		switch op.Operator {
		case "BMC":
			open = append(open, false)
		case "BDC":
			d := len(op.Operands) == 2 && namesMCID(ctx, doc, props, op.Operands[1])
			open = append(open, d)
			drop[i] = d
			found = found || d
		case "EMC":
			if n := len(open); n > 0 {
				drop[i] = open[n-1]
				open = open[:n-1]
			}
		}
	}
	if !found {
		return data, nil
	}
	var out bytes.Buffer
	out.Grow(len(data))
	at := 0
	for i, r := range ranges {
		if !drop[i] {
			continue
		}
		out.Write(data[at:r.Start])
		out.WriteByte(' ')
		at = r.End
	}
	out.Write(data[at:])
	return out.Bytes(), nil
}

// pageProperties returns the /Properties resources of pg, nil when it has
// none.
func pageProperties(ctx context.Context, doc *document.Document, pg *document.Page) ast.PdfDict {
	res, err := document.ResolveDict(ctx, doc, writer.PageResourcesEntry(pg.Dict, pg))
	if err != nil || res == nil {
		return nil
	}
	props, err := document.ResolveDict(ctx, doc, res["Properties"])
	if err != nil {
		return nil
	}
	return props
}

// namesMCID reports whether the properties operand of a BDC, a dictionary
// or the name of one in props, holds /MCID.
func namesMCID(ctx context.Context, doc *document.Document, props ast.PdfDict, operand ast.PdfObject) bool {
	var d ast.PdfDict
	switch v := operand.(type) {
	case ast.PdfDict:
		d = v
	case ast.PdfName:
		if props == nil {
			return false
		}
		r, err := document.ResolveDict(ctx, doc, props[v])
		if err != nil {
			return false
		}
		d = r
	default:
		return false
	}
	_, ok := d["MCID"]
	return ok
}
