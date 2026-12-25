package mutations

import (
	"context"
	"log/slog"

	"github.com/gotenberg/litho/pkg/internal/bookmarks"
	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/models"
)

// resolveSplitBookmarks computes the final bookmark tree to write for a [Split]
// operation. The keptPages slice contains the source page numbers in the
// order they were kept.
func resolveSplitBookmarks(
	ctx context.Context,
	doc *document.Document,
	src *SplitSource,
	keptPages []int,
	cfg BookmarkConfig,
) ([]OutlineItem, error) {
	if cfg.Handling == models.BookmarkNone {
		return nil, nil
	}

	// Build oldPage → newPage mapping (1-based positions in keptPages).
	oldToNew := make(map[int]int, len(keptPages))
	kept := make(map[int]bool, len(keptPages))
	for i, p := range keptPages {
		// First occurrence wins (duplicates rare in split).
		if _, exists := oldToNew[p]; !exists {
			oldToNew[p] = i + 1
			kept[p] = true
		}
	}
	newPageNum := func(old int) int { return oldToNew[old] }

	switch cfg.Handling {
	case models.BookmarkUpdate:
		existing, _, err := src.outlineOn(ctx, kept, cfg.OrphanPolicy)
		if err != nil {
			return nil, err
		}
		return FilterAndRemap(existing, newPageNum, cfg.OrphanPolicy, cfg.PromoteOrphanChildren, keptPages), nil

	case models.BookmarkReconstruct:
		return reconstructFromKeptPages(ctx, doc, src.pages, keptPages, cfg)

	case models.BookmarkMixed:
		existing, outlined, err := src.outlineOn(ctx, kept, cfg.OrphanPolicy)
		if err != nil {
			return nil, err
		}
		if outlined {
			return FilterAndRemap(existing, newPageNum, cfg.OrphanPolicy, cfg.PromoteOrphanChildren, keptPages), nil
		}
		return reconstructFromKeptPages(ctx, doc, src.pages, keptPages, cfg)
	case models.BookmarkNone:
		return nil, nil
	}
	return nil, nil
}

// reconstructFromKeptPages auto-generates bookmarks from the kept pages of a
// single source.
func reconstructFromKeptPages(
	ctx context.Context,
	doc *document.Document,
	allPages []*document.Page,
	keptPages []int,
	cfg BookmarkConfig,
) ([]OutlineItem, error) {
	if cfg.TextElements == nil {
		return nil, nil
	}

	pageRefToNum := make(map[ast.PdfIndirectRef]int, len(keptPages))
	numbered := make([]int, 0, len(keptPages)) // the new number of each page kept

	for newIdx, oldPage := range keptPages {
		newPageNum := newIdx + 1
		if oldPage < 1 || oldPage > len(allPages) {
			doc.Logger.Debug("skipping out-of-range kept page during reconstruct",
				slog.Int("page", oldPage),
				slog.Int("total", len(allPages)),
			)
			continue
		}
		srcPage := allPages[oldPage-1]
		pageRefToNum[srcPage.Ref] = newPageNum
		numbered = append(numbered, newPageNum)
	}

	generated, err := bookmarks.Generate(ctx, bookmarks.Input{
		Doc:          doc,
		PageRefToNum: pageRefToNum,
		Pages: func(yield func(bookmarks.PageTextElements) bool) {
			for _, num := range numbered {
				oldPage := keptPages[num-1]
				elements, err := cfg.TextElements(ctx, 0, oldPage)
				if err != nil {
					doc.Logger.Debug("extracting text elements for reconstruct failed",
						slog.Int("page", oldPage),
						slog.Any("err", err),
					)
					continue
				}
				if !yield(bookmarks.PageTextElements{PageNum: num, Elements: elements}) {
					return
				}
			}
		},
	}, cfg.Generation)
	return outlineItems(generated), err
}

// resolveMergeBookmarks computes the final bookmark tree for a [Merge]
// operation. cumulativeOffsets[i] is the page count BEFORE source i.
func resolveMergeBookmarks(
	ctx context.Context,
	sources []MergeSource,
	cumulativeOffsets []int,
	cfg BookmarkConfig,
) []OutlineItem {
	if cfg.Handling == models.BookmarkNone {
		return nil
	}

	perSource := make([][]OutlineItem, len(sources))
	firstPageOfSource := make([]int, len(sources))

	for i, src := range sources {
		offset := cumulativeOffsets[i]
		firstPageOfSource[i] = offset + 1

		switch cfg.Handling {
		case models.BookmarkUpdate:
			existing, err := sourceOutline(ctx, src.Doc, src.Pages, i)
			if err != nil {
				src.Doc.Logger.Debug("reading source outline for merge failed",
					slog.Int("source", i),
					slog.Any("err", err),
				)
			}
			perSource[i] = OffsetPages(existing, offset)

		case models.BookmarkReconstruct:
			generated, err := generateForMergeSource(ctx, src, i, offset, cfg)
			if err != nil {
				src.Doc.Logger.Debug("generating bookmarks for merge source failed",
					slog.Int("source", i),
					slog.Any("err", err),
				)
			}
			perSource[i] = generated

		case models.BookmarkMixed:
			existing, err := sourceOutline(ctx, src.Doc, src.Pages, i)
			if err != nil {
				src.Doc.Logger.Debug("reading source outline for mixed merge failed",
					slog.Int("source", i),
					slog.Any("err", err),
				)
			}
			if len(existing) > 0 {
				perSource[i] = OffsetPages(existing, offset)
			} else {
				generated, genErr := generateForMergeSource(ctx, src, i, offset, cfg)
				if genErr != nil {
					src.Doc.Logger.Debug("mixed-fallback reconstruct failed",
						slog.Int("source", i),
						slog.Any("err", genErr),
					)
				}
				perSource[i] = generated
			}
		case models.BookmarkNone:
			// nothing
		}
	}

	// Apply per-source wrapping if requested.
	if cfg.WrapEachSource {
		var wrapped []OutlineItem
		for i, bms := range perSource {
			label := DefaultSourceLabel(i)
			if i < len(cfg.SourceLabels) && cfg.SourceLabels[i] != "" {
				label = cfg.SourceLabels[i]
			}
			wrapped = append(wrapped, WrapInRoot(bms, label, firstPageOfSource[i]))
		}
		return wrapped
	}

	// Otherwise concatenate.
	var all []OutlineItem
	for _, bms := range perSource {
		all = append(all, bms...)
	}
	return all
}

// generateForMergeSource auto-generates bookmarks for one source in a [Merge]
// operation, with page numbers offset by the cumulative count.
func generateForMergeSource(
	ctx context.Context,
	src MergeSource,
	sourceIdx int,
	offset int,
	cfg BookmarkConfig,
) ([]OutlineItem, error) {
	if cfg.TextElements == nil {
		return nil, nil
	}

	pageRefToNum := make(map[ast.PdfIndirectRef]int, len(src.Pages))
	for i, p := range src.Pages {
		pageRefToNum[p.Ref] = offset + i + 1
	}

	generated, err := bookmarks.Generate(ctx, bookmarks.Input{
		Doc:          src.Doc,
		PageRefToNum: pageRefToNum,
		Pages: func(yield func(bookmarks.PageTextElements) bool) {
			for i := range src.Pages {
				elements, err := cfg.TextElements(ctx, sourceIdx, i+1)
				if err != nil {
					src.Doc.Logger.Debug("extracting text elements for merge source failed",
						slog.Int("source", sourceIdx),
						slog.Int("page", i+1),
						slog.Any("err", err),
					)
					continue
				}
				if !yield(bookmarks.PageTextElements{PageNum: offset + i + 1, Elements: elements}) {
					return
				}
			}
		},
	}, cfg.Generation)
	return outlineItems(generated), err
}
