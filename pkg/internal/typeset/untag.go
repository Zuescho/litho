package typeset

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// structElemsError is what a structure tree of more elements than its value
// fails with, told from the other caps because a [Stream] has a cheaper
// path for it: the same pages without tags. It wraps [ErrLimitExceeded].
type structElemsError int

func (e structElemsError) Error() string {
	return fmt.Sprintf("%v: more than %d structure elements", ErrLimitExceeded, int(e))
}

func (structElemsError) Unwrap() error { return ErrLimitExceeded }

// tooManyElems reports whether err is a [structElemsError].
func tooManyElems(err error) bool {
	_, ok := errors.AsType[structElemsError](err)
	return ok
}

// CountElems returns the elements of the trees under roots, the roots
// included, for [PageSink.Elements]. No element may hold itself.
func CountElems(roots ...*StructElem) int64 {
	n := int64(0)
	stack := slices.Clone(roots)
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if e == nil {
			continue
		}
		n++
		stack = append(stack, e.Kids...)
	}
	return n
}

// Elements implements [PageSink].
func (s *Stream) Elements(ctx context.Context, n int64) (bool, error) {
	switch {
	case s.err != nil:
		return false, s.err
	case s.w.st == nil:
		return false, nil
	case s.w.mem.TagsRefused():
	case n <= int64(s.maxElems):
		return true, nil
	case s.resolve != nil || s.ord != nil || s.sel != nil && s.sel.dropped:
		// The elements the dropped pages alone hold leave the tree: what is
		// left of it is known at the end.
		return true, nil
	}
	if err := s.untag(ctx); err != nil {
		return false, s.fail(err)
	}
	return false, nil
}

// untag makes the file an untagged one (ISO 32000-1, 14.8 makes tagging a
// property of the whole file): the pages written lose their marked content
// and their keys in the parent tree, and those to come get none. What the
// pages draw, their links and the outline stay. It fails with the cap's
// refusal when the conversion's limits are strict, under which the budget
// gives up no tags.
func (s *Stream) untag(ctx context.Context) error {
	if s.w.mem.Strict() {
		return structElemsError(s.maxElems)
	}
	s.v.untagged, s.v.parents, s.v.order = true, nil, nil
	return s.w.untag(ctx)
}

// dropTree leaves tail as the end of an untagged file, with a warning that
// says why it has no tags. The warning comes first: a report that keeps
// the first warnings alone keeps it.
func (s *Stream) dropTree(tail *Document) {
	why := fmt.Sprintf("the document needs more than %d structure elements", s.maxElems)
	if s.w.mem.TagsRefused() {
		why = fmt.Sprintf("the document's structure elements do not fit the memory budget of %d bytes", s.w.mem.Limits().MaxConvertMemoryBytes)
	}
	tail.Structure = nil
	tail.Warnings = append([]Warning{{
		Code:    warn.LimitReached,
		Effect:  warn.Approximated,
		Message: why + "; the PDF is written without tags",
	}}, tail.Warnings...)
}

// untag takes the structure out of what the writer has written so far, and
// makes it write none. It gives the tags' charge back.
func (w *docWriter) untag(ctx context.Context) error {
	w.mem.ReleaseTags()
	st := w.st
	w.st, w.untagged = nil, true
	var buf bytes.Buffer
	for i := range w.heights {
		dict, _ := w.reserved[pageRef(i).ObjectNum].(ast.PdfDict) // page queued a dictionary
		delete(dict, "StructParents")
		// The tab order of the structure tree (ISO 32000-1, Table 30).
		delete(dict, "Tabs")
		ref, _ := dict["Contents"].(ast.PdfIndirectRef) // and its content a stream
		if err := w.unmark(ctx, &buf, ref.ObjectNum); err != nil {
			return fmt.Errorf("page %d: writing it without tags: %w", i+1, err)
		}
	}
	for _, f := range st.forms {
		if err := w.unmark(ctx, &buf, f.ref.ObjectNum); err != nil {
			return fmt.Errorf("page %d: writing it without tags: %w", f.page+1, err)
		}
	}
	for i := range w.links {
		w.links[i].annot = -1
		w.links[i].link = untaggedLink(w.links[i].link)
	}
	for i := range w.comment {
		w.comment[i].annot = -1
	}
	for i := range w.form.widgets {
		w.form.widgets[i].annot = -1
	}
	return nil
}

// untaggedLink returns l without the elements it names, which an untagged
// file has no use for and whose trees a link would hold until the end. The
// description it takes from its element stays ([docWriter.linkDict]).
func untaggedLink(l Link) Link {
	if l.Parent != nil && l.Contents == "" {
		l.Contents = l.Parent.Alt
	}
	l.Parent = nil
	if l.Dest != nil {
		d := *l.Dest
		d.Elem = nil
		l.Dest = &d
	}
	return l
}

// unmark writes the content stream at num, one the writer made, again
// without the marked content that tags it. buf holds the content between
// calls.
func (w *docWriter) unmark(ctx context.Context, buf *bytes.Buffer, num int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s, ok := w.alloc.Pending()[num].(ast.PdfStream)
	if !ok {
		return nil
	}
	data, err := s.Bytes(ctx)
	if err != nil {
		return err
	}
	held, err := w.inflate(buf, data)
	defer w.mem.Release(held)
	if err != nil {
		return err
	}
	z, err := w.flateStream(s.Dict, withoutTags(buf.Bytes()))
	if err != nil {
		return err
	}
	if _, spooled := s.Reader(); spooled {
		z2, err := z.Bytes(ctx)
		if err != nil {
			return err
		}
		if z, err = w.spool.Rewrite(s, z2); err != nil {
			return err
		}
	} else {
		// The stream takes the place of the one kept in memory.
		if err := w.mem.ChargeUnits(z.DataSize(), 1, "the output streams"); err != nil {
			return err
		}
		w.charged += z.DataSize() - int64(cap(data))
		w.mem.Release(int64(cap(data)))
	}
	w.alloc.AllocAt(num, z)
	return nil
}

// inflate reads data, a stream the writer compressed, into buf, emptied
// first, and returns what the budget holds for it, for the caller to
// release: past [pageContentAllowance] each byte costs one, as when the
// stream was written.
func (w *docWriter) inflate(buf *bytes.Buffer, data []byte) (int64, error) {
	buf.Reset()
	r, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	var held int64
	for {
		_, err := io.CopyN(buf, r, pageContentAllowance)
		if errors.Is(err, io.EOF) {
			return held, nil
		}
		if err != nil {
			return held, err
		}
		if n := max(int64(buf.Cap()), 2*int64(buf.Len())) - pageContentAllowance - held; n > 0 {
			if err := w.mem.Charge(n, "the content of the page being written"); err != nil {
				return held, err
			}
			held += n
		}
	}
}

// withoutTags removes from data, a content stream [pageWriter] wrote, the
// marked content [pageWriter.mark] opens and [pageWriter.endMark] closes:
// the sequences with an MCID and the artifacts. The ActualText spans stay.
// It works in place and returns what is left of data.
//
// The writer ends every operator with a line feed, and writes strings in
// hexadecimal and names escaped, so a line holding a marked-content
// operator holds nothing else.
func withoutTags(data []byte) []byte {
	out := data[:0]
	// open holds, for each sequence open, whether it is removed.
	var open []bool
	for len(data) > 0 {
		n := bytes.IndexByte(data, '\n') + 1
		if n == 0 {
			n = len(data)
		}
		line := data[:n]
		data = data[n:]
		drop := false
		switch op := bytes.TrimSuffix(line, []byte("\n")); {
		case bytes.HasSuffix(op, []byte(" BMC")):
			drop = bytes.Equal(op, []byte("/Artifact BMC"))
			open = append(open, drop)
		case bytes.HasSuffix(op, []byte(" BDC")):
			drop = bytes.Contains(op, []byte(" <</MCID "))
			open = append(open, drop)
		case bytes.Equal(op, []byte("EMC")) && len(open) > 0:
			drop = open[len(open)-1]
			open = slices.Delete(open, len(open)-1, len(open))
		}
		if !drop {
			out = append(out, line...)
		}
	}
	return out
}
