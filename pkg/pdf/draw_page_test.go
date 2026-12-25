package pdf

import (
	"context"
	"image"

	"github.com/gotenberg/litho/pkg/models"
)

// drawPage returns the image [Reader.RenderPage] draws, nil when it fails.
func drawPage(ctx context.Context, r *Reader, pageNum int, opts ...RenderOption) (image.Image, error) {
	var img image.Image
	err := r.RenderPage(ctx, pageNum, func(drawn image.Image) error {
		img = drawn
		return nil
	}, opts...)
	return img, err
}

// drawPageReport is [drawPage] with [Reader.RenderPageReport].
func drawPageReport(ctx context.Context, r *Reader, pageNum int, opts ...RenderOption) (image.Image, models.RenderReport, error) {
	var img image.Image
	rep, err := r.RenderPageReport(ctx, pageNum, func(drawn image.Image) error {
		img = drawn
		return nil
	}, opts...)
	return img, rep, err
}
