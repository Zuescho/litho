package odp

import (
	"context"
	"fmt"
	"io"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/svg"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// notesPaper returns the paper an OpenDocument notes page prints on: the
// default paper of the conversion, else A4. Impress prints a notes page
// on the paper it falls back to for a document that names none, whatever
// page layout the notes master names, the notes page at its top-left
// corner.
//
// # Corpus evidence
//
//   - probe, odp: a deck whose notes master is A4, A5, 540 by 720 or A4
//     landscape prints its notes pages 595.276 by 841.89 through the
//     route of gotenberg/gotenberg:9.4.1 and through soffice in 9.0.0 and
//     9.4.1, and 612 by 792 through the route of 9.0.0, whose LibreOffice
//     ran in the en-US locale.
func notesPaper(opts office.Options) (float64, float64) {
	return opts.DefaultPage(a4Width, a4Height)
}

// Convert reads the ODP package, or the flat FODP document, src holds and
// lays it out as a paged document, with the fonts of the index fonts. It
// returns ctx's error when ctx ends first, and the errors office.Options
// documents: typeset.ErrInvalidOptions for options out of range or a nil
// fonts, text.ErrNoFonts for an index without faces, office.ErrEncrypted
// for an encrypted package opts.Password does not open, office.ErrMalformed
// for a document that is not an OpenDocument presentation,
// limits.ErrInputTooLarge past a size cap and limits.ErrTooManyPages past
// the page cap. The output depends on src, fonts' index and opts alone.
func Convert(ctx context.Context, src io.Reader, fonts *text.Fonts, opts office.Options) (*typeset.Document, error) {
	// The instances of variable fonts the conversion draws belong to it.
	fonts = fonts.ForConversion()
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if fonts == nil {
		return nil, fmt.Errorf("%w: no font index", typeset.ErrInvalidOptions)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if fonts.Len() == 0 {
		return nil, text.ErrNoFonts
	}
	// The readers add the SVG pictures they parse to the collector; laying
	// the pages out draws them, which may add warnings the reader never saw.
	ctx, drawings := svg.WithCollector(ctx)
	in, err := office.ReadSource(ctx, src, opts.Source())
	if err != nil {
		return nil, err
	}
	defer in.Close() //nolint:errcheck // a temp file left behind is the host's to clean; the conversion's result stands
	doc, warnings, err := readDocument(ctx, in, fonts, opts)
	if err != nil {
		return nil, err
	}
	opts.NotesPaperWidth, opts.NotesPaperHeight = notesPaper(opts)
	doc.Fallback = text.FallbackLibreOffice
	doc.Effects = slides.EffectsImpress
	doc.ImpressBullets = true
	out, err := slides.Convert(ctx, doc, fonts, opts)
	if err != nil {
		return nil, err
	}
	out.Warnings = append(warnings, out.Warnings...)
	out.Warnings = append(out.Warnings, drawings.Take()...)
	return out, nil
}

// Read reads the ODP package, or the flat FODP document, data into the
// presentation model, with the warnings for the constructs it does not
// read: the master pages, their placeholders and presentation styles
// resolved into every shape (ODF 1.3, Part 3, 10.2 and 16.9). fonts,
// which may be nil, parses the text of SVG pictures; password opens an
// encrypted package. It fails as [Convert] does.
func Read(ctx context.Context, data []byte, fonts *text.Fonts, password string) (*slides.Document, []typeset.Warning, error) {
	return readDocument(ctx, office.NewSource(data), fonts, office.Options{Password: password})
}

// readDocument reads in as [Read] reads data, opened with opts.Password, the
// handout master too when opts asks for handouts, and the comments of the
// slides when it writes them.
func readDocument(ctx context.Context, in *office.Source, fonts *text.Fonts, opts office.Options) (*slides.Document, []typeset.Warning, error) {
	pkg, err := odf.OpenSource(ctx, in, odf.Options{Password: opts.Password, MaxParsed: opts.MaxParsedBytes})
	if err != nil {
		return nil, nil, fmt.Errorf("opening the package: %w", err)
	}
	switch pkg.MimeType {
	case "", odf.MimePresentation, odf.MimePresentationTemplate:
	default:
		return nil, nil, fmt.Errorf("%w: the document is %q, not a presentation", office.ErrMalformed, warn.Shown(pkg.MimeType))
	}
	body := odf.Section(pkg.Content, "body").Child(odf.NSOffice, "presentation")
	if body == nil {
		return nil, nil, fmt.Errorf("%w: the document has no office:presentation body", office.ErrMalformed)
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	r := newReader(ctx, pkg, fonts)
	r.annotate = opts.Comments == models.CommentsAnnotations
	r.formFields = opts.FormFields
	r.locale = opts.Locale
	r.sourceFileName = opts.SourceFileName
	doc := r.document(body)
	if opts.Handouts > 0 && r.err == nil {
		r.handoutMaster(doc)
	}
	if r.err != nil {
		return nil, nil, r.err
	}
	return doc, r.warnings, nil
}
