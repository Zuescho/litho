package pdf

import (
	"context"
	"fmt"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/mutations"
	"github.com/gotenberg/litho/pkg/models"
)

// WithDroppedSignatures stores in *dst, once the output is written, the
// signatures of the inputs that the output does not carry (see
// [models.DroppedSignature]). It applies to [Split], [Merge], [Writer.WriteTo]
// and [Pipeline.WriteTo]. A write that fails leaves *dst as it was.
//
// [Split] and [Merge] build a new file, so they drop every signature of every
// source. [Writer.WriteTo] reports what [Writer.DroppedSignatures] reports, and
// [Pipeline.WriteTo] what [models.PipelineResult.DroppedSignatures] holds.
// The list is whole: a write whose list could not be made whole fails with
// [ErrFormTooLarge] (see [Writer.DroppedSignatures]) and leaves *dst as it
// was.
func WithDroppedSignatures(dst *[]models.DroppedSignature) WriteOption {
	return func(o *writeOpts) {
		o.droppedSignatures = dst
	}
}

// WithSignatureRemoval allows an output to leave out the signatures of its
// inputs, as [models.DroppedSignature] describes. Without it, [Writer.WriteTo],
// [Split], [Merge], [Compose] and [Pipeline.WriteTo] return
// [ErrSignaturesDropped] rather than write an output that drops one. Given to
// [Pipeline.WriteTo], it allows every stage of the pipeline and of the
// pipelines a [Pipeline.MergePipelines] stage merges; given to
// [Pipeline.Split], [Pipeline.Merge] or [Pipeline.Compose], that stage only;
// given to [Pipeline.MergePipelines], that stage and every stage of the
// pipelines it merges.
func WithSignatureRemoval() WriteOption {
	return func(o *writeOpts) {
		o.signatureRemoval = true
	}
}

// withDroppedDeferred marks a write to a scratch file, which is not the
// caller's output: a list of the signatures it drops that cannot be made
// whole is recorded rather than failing it, and the write of the output fails
// on it (see [Writer.DroppedSignatures]).
func withDroppedDeferred() WriteOption {
	return func(o *writeOpts) {
		o.droppedDeferred = true
	}
}

// refuseDropping decides on dropped, the signatures an output leaves out,
// before a byte of the output is written. A scratch write refuses nothing: the
// write of the output decides. Otherwise:
//
//   - An output that drops a signature the walk found returns
//     [ErrSignaturesDropped] unless cfg allows it, whether or not the list is
//     whole, and the error of a list that could not be made whole,
//     [ErrFormTooLarge], when cfg allows it.
//   - An output of a form the walk could not read whole, in which it found no
//     signature, returns [ErrFormTooLarge] with or without
//     [WithSignatureRemoval]: the walk has not shown that the form holds no
//     signature, so neither "dropped" nor a whole list can be stated, and a
//     signature it did not see would leave unasked.
func (cfg writeOpts) refuseDropping(dropped droppedRecord) error {
	switch {
	case cfg.droppedDeferred || (len(dropped.list) == 0 && dropped.err == nil):
		return nil
	case dropped.err != nil && !dropped.found:
		return dropped.err
	case !cfg.signatureRemoval && dropped.err != nil:
		return fmt.Errorf("%w: signatures of a form past its bounds; pass WithSignatureRemoval to drop them", ErrSignaturesDropped)
	case !cfg.signatureRemoval:
		return fmt.Errorf("%w: %s; pass WithSignatureRemoval to drop them", ErrSignaturesDropped, describeDropped(dropped.list))
	}
	return dropped.err
}

// describeDropped counts the signatures of list, each listed once, and says when
// one is the usage rights signature: no field shows it, and its reader would
// look for a person who signed. It has a viewer that trusts it enable features
// for the document (ISO 32000-1, 12.8.2.3).
func describeDropped(list []models.DroppedSignature) string {
	const usageRights = "a usage rights signature (catalog /Perms /UR3), which enables viewer features and is not a person's"
	count := fmt.Sprintf("%d signature(s)", len(list))
	switch {
	case !slices.Contains(list, models.DroppedSignature{Perms: "UR3"}):
		return count
	case len(list) == 1:
		return count + ", " + usageRights
	}
	return count + ", one of them " + usageRights
}

// droppedRecord is what the writes behind an output dropped: the signatures,
// and, when one document's list of them could not be made whole, the error
// that stands for that list ([ErrFormTooLarge]) and fails the write of the
// output.
type droppedRecord struct {
	list []models.DroppedSignature
	err  error
	// found reports that a walk found a signature, whole list or not.
	found bool
}

// clone returns a copy of r that shares nothing with it.
func (r droppedRecord) clone() droppedRecord {
	return droppedRecord{list: slices.Clone(r.list), err: r.err, found: r.found}
}

// add adds to r what other dropped, each signature once, keeping r's error
// first.
func (r *droppedRecord) add(other droppedRecord) {
	r.list = appendDroppedSignatures(r.list, other.list...)
	if r.err == nil {
		r.err = other.err
	}
	r.found = r.found || other.found
}

// DroppedSignatures returns the signatures the output of [Writer.WriteTo]
// does not carry: those of the document the Writer edits, and of each
// document [Writer.InsertPages] took pages from, when the output is a full
// rewrite. It returns nil before WriteTo has written the output, and for an
// output written as an incremental update, which keeps every signature.
//
// The edits that force a full rewrite are listed on [Writer.WriteTo]:
// [Writer.DeletePages], [Writer.InsertPages], [Writer.FlattenForm],
// [Writer.Encrypt], [Writer.RemoveEncryption], [Writer.Redact],
// [WithFullRewrite], a remediation whose repairs need one, and any edit to a
// source litho repaired on reading or an encrypted one. Each signed signature
// widget's appearance is drawn into its page, in a tagged document under the
// structure element that enclosed the widget, and the field leaves the form
// (see [models.DroppedSignature]). A Writer that also signs ([Writer.Sign])
// keeps the signature it adds.
//
// Entries come in the order of the Writer's document, then of the inserted
// documents: the signed fields its form lists, those only a page presents,
// then the signatures /Perms names that no field holds. An entry repeated
// across documents is listed once.
//
// The list is whole. The field names of one document's entries count against
// the bound [Reader.ExtractSignatures] states, and its field tree is read as
// deep as that call reads it. A full rewrite that drops the signatures of a
// document whose list cannot be made whole within those bounds fails WriteTo
// with [ErrFormTooLarge] before a byte of the output is written, when
// [WithSignatureRemoval] allows the drop; without it, WriteTo returns
// [ErrSignaturesDropped] first, as for any signed document. A full rewrite of
// a form whose field tree or a widget's /Parent chain goes deeper than that
// walk reads, in which no signature was seen, fails with [ErrFormTooLarge]
// with or without [WithSignatureRemoval]: the walk has not shown the form
// holds none, and a signature below would leave unasked. A write that keeps
// the signatures, an incremental update, and a document with no signature
// whose form was read whole do not fail on it.
func (w *Writer) DroppedSignatures() []models.DroppedSignature {
	if !w.consumed {
		return nil
	}
	return slices.Clone(w.droppedSignatures.list)
}

// droppedSignaturesOf returns the signatures of docs, in order, each listed
// once: what an output built from them drops, with the error of a document
// whose list could not be made whole (see [mutations.SignedSignatures]).
func droppedSignaturesOf(ctx context.Context, docs ...*document.Document) droppedRecord {
	var found droppedRecord
	for _, doc := range docs {
		sigs, seen, err := mutations.SignedSignatures(ctx, doc)
		if err != nil && found.err == nil {
			found.err = err
		}
		found.found = found.found || seen
		for _, sig := range sigs {
			found.list = append(found.list, models.DroppedSignature{Field: sig.Field, Perms: sig.Perms})
		}
	}
	found.list = appendDroppedSignatures(nil, found.list...)
	return found
}

// appendDroppedSignatures appends to list each of add it does not hold yet.
// It looks each up in a set rather than in list: fields named alike over a
// long common beginning made a scan of list cost the length of a name per
// entry, for every entry added.
func appendDroppedSignatures(list []models.DroppedSignature, add ...models.DroppedSignature) []models.DroppedSignature {
	if len(add) == 0 {
		return list
	}
	held := make(map[models.DroppedSignature]bool, len(list)+len(add))
	for _, sig := range list {
		held[sig] = true
	}
	for _, sig := range add {
		if !held[sig] {
			held[sig] = true
			list = append(list, sig)
		}
	}
	return list
}
