package typography

import (
	"context"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/models"
)

// formXObjectName is the name the synthetic resource dictionary of
// [ExtractFormText] gives the form, so [handleDoOp] draws it.
const formXObjectName ast.PdfName = "LithoForm"

// ExtractFormText returns the text the form XObject form draws, its glyphs'
// text in the order its content shows them, the forms it paints included
// down to the document's MaxFormDepth (ISO 32000-1, 8.10). A form without
// /Resources looks names up in resources, as an annotation's appearance
// looks them up in its page's (ISO 32000-1, 7.8.3). Content in optional
// content that is off draws nothing and gives no text. A form whose content
// does not read gives no text and no error; only a done ctx fails the call.
func ExtractFormText(ctx context.Context, doc *document.Document, form ast.PdfStream, resources ast.PdfDict) (string, error) {
	machine := graphics.NewMachine([4]float64{})
	res := make(ast.PdfDict, len(resources)+1)
	for k, v := range resources {
		res[k] = v
	}
	res["XObject"] = ast.PdfDict{formXObjectName: form}
	var elements []models.TextElement
	do := content.Operation{Operator: "Do", Operands: ast.PdfArray{formXObjectName}}
	if err := handleDoOp(ctx, doc, machine, res, do, &elements, make(map[int]bool), 0, nil, nil); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		return "", nil //nolint:nilerr // a form that does not read draws no text, as extraction reads it everywhere else
	}
	var b strings.Builder
	for _, e := range elements {
		b.WriteString(e.Text)
	}
	return b.String(), ctx.Err()
}
