package pdf

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"runtime"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/crypto"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// Pipeline chains write operations against a single PDF state that
// evolves from stage to stage. [Pipeline.Open] seeds the state, or
// [Pipeline.Compose], [Pipeline.Convert] or [Pipeline.MergePipelines] in its
// place, [Pipeline.Apply] queues mutations through a [Writer] closure,
// [Pipeline.Split], [Pipeline.Merge] and [Pipeline.MergePipelines]
// restructure the document, and [Pipeline.WriteTo] executes the pipeline.
//
// Restructuring stages materialize the current state to an intermediate
// temp file and reopen it as a new [Reader]. A temp file is removed as soon
// as the next one replaces it as the current state, and every one left, the
// output of a remediation no stage wrote included, is removed before
// [Pipeline.WriteTo] returns, on success and failure alike.
//
// [Pipeline.Apply] receives a [Writer] bound to the current document.
// The closure can call any [Writer] method, including
// [Writer.RemediatePDFA]. Results are captured by the caller through
// variables in the enclosing scope. The pipeline does not inspect
// closure contents; incompatible-operation checks (e.g., Sign +
// encryption) are enforced by [Writer.WriteTo] at execution time.
//
// Every intermediate file is written in the clear, and the pipeline's output
// keeps the encryption of the document it was made from, as an edit on one
// [Writer] does (see [Writer.WriteTo]): a Split or an Apply stage carries it
// on. A Merge or Compose stage, or [Pipeline.MergePipelines], with an
// encrypted source fails with [ErrEncryptionDropped] unless the stage, or
// [Pipeline.WriteTo], gives [WithEncryptionRemoval] or [WithEncryption].
// [WithEncryptionRemoval] given to a stage writes the stage's output in the
// clear, and given to Pipeline.WriteTo, the pipeline's.
//
// The encryption a stage asks for, [Writer.Encrypt] in an Apply stage or [WithEncryption] on a Split
// or Merge, goes on the pipeline's output instead. The [Writer] of each later
// Apply stage starts with it, as if the stage had called [Writer.Encrypt]
// first, so a later [Writer.Sign] or PDF/A remediation is refused as it is on
// one Writer. A later request replaces it: [Writer.Encrypt] in a later stage,
// or [WithEncryption] on a later Split or Merge or on [Pipeline.WriteTo].
//
// A Split or Merge stage reopens its output in the clear, and that document
// still counts as encrypted when a [Reader] it was made from was: the source,
// a Reader merged into it, or an earlier stage's output made from one. A
// [Writer.Sign] after a Split signs the output under the source's encryption,
// as it signs the encrypted source itself. After a Merge of an encrypted
// document, whose output keeps no single source's encryption, it fails with
// [ErrSignFullRewriteIncompatible]. To sign that result, write the pipeline,
// reopen its output and sign that.
//
// A remediation is the last edit, as on any [Writer]: an Apply stage after
// the one that remediates may only call [Writer.Sign], and a Split or Merge
// stage after it is refused with [ErrEditAfterRemediation] before it runs.
// Nothing is written then.
// Pipeline values must not be modified after being passed to [Pipeline.WriteTo].
//
// A Pipeline is not safe for concurrent use. Every stage method appends to the
// same slice, so building one from several goroutines races; declare the
// pipeline on one goroutine and hand the finished value to [Pipeline.WriteTo].
// [models.PipelineResult] carries the same requirement.
type Pipeline struct {
	stages []stage
}

// NewPipeline creates an empty [Pipeline]. Seed it with [Pipeline.Open],
// [Pipeline.Compose], [Pipeline.Convert] or [Pipeline.MergePipelines].
func NewPipeline() *Pipeline { return &Pipeline{} }

func (p *Pipeline) add(s stage) *Pipeline {
	p.stages = append(p.stages, s)
	return p
}

// Open sets the initial source document. Must be the first stage.
func (p *Pipeline) Open(src *Reader) *Pipeline {
	return p.add(&openStage{src: src})
}

// Split keeps the given 1-based pages as the new current document.
// Honors [WithBookmarks] on the stage itself.
func (p *Pipeline) Split(pages []int, opts ...WriteOption) *Pipeline {
	cp := append([]int(nil), pages...)
	return p.add(&splitStage{pages: cp, opts: opts})
}

// Merge appends others to the current document. At least one other
// source is required. Honors [WithBookmarks] on the stage itself. An
// encrypted Reader among others makes the merged document one a later
// [Writer.Sign] refuses (see [Pipeline]).
func (p *Pipeline) Merge(others []*Reader, opts ...WriteOption) *Pipeline {
	cp := append([]*Reader(nil), others...)
	return p.add(&mergeStage{others: cp, opts: opts})
}

// Apply queues a mutation closure that runs against the current
// [Writer]. The closure can call any Writer method (SetMetadata,
// Encrypt, RemediatePDFA, Sign, etc.). Errors returned from the
// closure surface as [PipelineStageError] from [Pipeline.WriteTo].
//
// The [context.Context] passed to the closure is the one the caller
// provided to [Pipeline.WriteTo].
//
// Most Writer methods queue an edit that a later stage applies, when it
// writes the document. An edit that fails then surfaces in that stage's
// [PipelineStageError], and the [EditError] it holds names the method that
// queued the edit and the label [WithEditLabel] gave this stage.
func (p *Pipeline) Apply(fn func(ctx context.Context, w *Writer) error, opts ...ApplyOption) *Pipeline {
	var o applyOpts
	for _, opt := range opts {
		opt(&o)
	}
	return p.add(&applyStage{fn: fn, label: o.label})
}

// ApplyOption configures a [Pipeline.Apply] stage.
type ApplyOption func(*applyOpts)

// applyOpts holds what the [ApplyOption] values of a [Pipeline.Apply] stage
// set.
type applyOpts struct {
	label string
}

// WithEditLabel labels a [Pipeline.Apply] stage. The stage's [Writer] labels
// every edit the closure queues, as [Writer.SetEditLabel] does, so an
// [EditError] for one of them carries the label wherever the edit fails, and
// a [PipelineStageError] for the stage itself carries it in Label. The label
// covers the closure alone: the next stage starts with none unless it is given
// one. An empty label labels nothing.
func WithEditLabel(label string) ApplyOption {
	return func(o *applyOpts) { o.label = label }
}

// Validate runs build-time structural checks without executing the
// pipeline. It catches empty pipelines, a stage before the one that seeds
// the pipeline, empty page lists, empty merge sources, a [Pipeline.Compose]
// with no placements or after another stage, a nil [Conversion] or one
// given to two stages, and the pipelines a [Pipeline.MergePipelines] cannot
// run, with what each one's own validation finds. Cross-stage compatibility
// (Sign combined with encryption, a stage after a remediation) depends on
// what the Apply closures call, and is enforced at execution time: it does
// not appear here.
func (p *Pipeline) Validate() error {
	return errors.Join(p.buildValidationErrors(map[*Conversion]bool{})...)
}

// buildValidationErrors returns what is wrong with p's declaration. converts
// holds the Conversions the stages checked so far were given, p's and those
// of the pipelines it merges: a Conversion given twice is refused, since it
// reads its source once.
func (p *Pipeline) buildValidationErrors(converts map[*Conversion]bool) []error {
	var errs []error
	if len(p.stages) == 0 {
		return append(errs, &PipelineStageError{
			Index: 0, Name: stageNamePipeline, Err: ErrPipelineEmpty,
		})
	}

	hasSource := false
	// The pipelines the MergePipelines stages of p were given, each once
	// across every stage: running one twice would read its sources twice.
	merged := map[*Pipeline]bool{p: true}
	for i, s := range p.stages {
		if s.kind() == kindOpen {
			if i != 0 {
				err := ErrPipelineNoSource
				if _, ok := s.(*composeStage); ok {
					err = fmt.Errorf("%w: compose opens the pipeline, so it must be the first stage, in place of open", ErrPipelineNoSource)
				}
				errs = append(errs, &PipelineStageError{
					Index: i, Name: s.name(), Err: err,
				})
			}
			hasSource = true
		} else if _, ok := s.(*mergePipelinesStage); ok && i == 0 {
			// The merge of the pipelines is the source.
			hasSource = true
		} else if !hasSource {
			errs = append(errs, &PipelineStageError{
				Index: i, Name: s.name(), Label: stageLabel(s), Err: ErrPipelineNoSource,
			})
		}

		switch st := s.(type) {
		case *splitStage:
			if len(st.pages) == 0 {
				errs = append(errs, &PipelineStageError{
					Index: i, Name: s.name(), Err: ErrPipelineEmptyPageList,
				})
			}
		case *mergeStage:
			if len(st.others) == 0 {
				errs = append(errs, &PipelineStageError{
					Index: i, Name: s.name(), Err: ErrPipelineNothingToMerge,
				})
			}
		case *composeStage:
			if len(st.placements) == 0 {
				errs = append(errs, &PipelineStageError{
					Index: i, Name: s.name(), Err: fmt.Errorf("%w: no placements", ErrInvalidPlacement),
				})
			}
		case *convertStage:
			switch {
			case st.c == nil:
				errs = append(errs, &PipelineStageError{
					Index: i, Name: s.name(), Err: fmt.Errorf("nil conversion: %w", ErrNilSource),
				})
			case converts[st.c]:
				errs = append(errs, &PipelineStageError{
					Index: i, Name: s.name(), Err: ErrPipelineConversionShared,
				})
			default:
				converts[st.c] = true
			}
		case *mergePipelinesStage:
			for _, err := range p.mergedPipelineErrors(st, merged, converts) {
				errs = append(errs, &PipelineStageError{Index: i, Name: s.name(), Err: err})
			}
		}
	}
	return errs
}

// mergedPipelineErrors returns what is wrong with the pipelines a
// [Pipeline.MergePipelines] stage of p was given: none, a nil one, p itself
// or one given twice, in this stage or an earlier one (seen holds those), one
// that merges pipelines itself, and what each one's own validation finds,
// a Conversion converts holds included, each named by its position.
func (p *Pipeline) mergedPipelineErrors(st *mergePipelinesStage, seen map[*Pipeline]bool, converts map[*Conversion]bool) []error {
	if len(st.pipelines) == 0 {
		return []error{ErrPipelineNoPipelines}
	}
	var errs []error
	for i, sub := range st.pipelines {
		switch {
		case sub == nil:
			errs = append(errs, fmt.Errorf("pipeline %d: %w: nil pipeline", i, ErrPipelineNoPipelines))
			continue
		case seen[sub]:
			errs = append(errs, fmt.Errorf("pipeline %d: %w", i, ErrPipelineShared))
			continue
		}
		seen[sub] = true
		nested := false
		for _, s := range sub.stages {
			if _, ok := s.(*mergePipelinesStage); ok {
				nested = true
			}
		}
		if nested {
			errs = append(errs, fmt.Errorf("pipeline %d: %w", i, ErrPipelineNested))
			continue
		}
		for _, err := range sub.buildValidationErrors(converts) {
			errs = append(errs, fmt.Errorf("pipeline %d: %w", i, err))
		}
	}
	return errs
}

// WriteTo executes the pipeline and writes the final document to dst.
// Pass [WithWriteLogger] for structured debug logs; pass [WithTempDir] or
// [WithPipelineTempDir] to redirect intermediate temp files.
//
// The options reach the final write as they reach [Writer.WriteTo], which
// refuses [WithEncryption] after a PDF/A remediation with
// [ErrPDFAForbidsEncryption], and after a PDF/UA-1 remediation, when its
// permissions bar extraction for accessibility, with
// [ErrPDFUAForbidsBarringAccessibility]. It refuses [WithObjectStreams] and
// [WithXRefStream] after a PDF/A-1 remediation with
// [ErrPDFA1ForbidsObjectStreams]. A stage after a remediation fails with
// [ErrEditAfterRemediation] (see [Pipeline]).
//
// [WithObjectStreams], [WithDedup], [WithImageRecompression],
// [WithStreamCompression], [WithFontSubsetting], [WithImageQuality],
// [WithMaxImageDPI] and [WithVersion] reach the output after a Split or a
// Merge too: when a later stage edits the file a Split or a Merge wrote, the
// output is a full rewrite of it, and a signature goes on top of that
// rewrite. On the source itself they apply only when the write rewrites it
// in full, as on [Writer.WriteTo].
func (p *Pipeline) WriteTo(ctx context.Context, dst io.Writer, opts ...WriteOption) (_ *models.PipelineResult, err error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}

	cfg := writeOpts{}
	for _, o := range opts {
		o(&cfg)
	}
	logger := cfg.logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	defer recoverToError(logger, "Pipeline.WriteTo", &err)
	if cfg.pageSizeErr != nil {
		return nil, cfg.pageSizeErr
	}
	if cfg.concurrencyErr != nil {
		return nil, cfg.concurrencyErr
	}

	concurrency := cfg.concurrency
	if concurrency == 0 {
		concurrency = min(runtime.GOMAXPROCS(0), defaultPipelineConcurrency)
	}
	ex := &executor{
		concurrency:       concurrency,
		tempDir:           cfg.tempDir,
		pageSize:          cfg.pageSize,
		finalOpts:         opts,
		signatureRemoval:  cfg.signatureRemoval,
		encryptionRemoval: cfg.encryptionRemoval,
		finalDst:          dst,
		totalStages:       len(p.stages),
		logger:            logger,
		result:            &models.PipelineResult{},
	}
	defer ex.cleanup()

	logger.Debug("pipeline started",
		slog.Int("stages", len(p.stages)),
	)
	if err := ex.run(ctx, p.stages); err != nil {
		return nil, err
	}
	if cfg.droppedSignatures != nil {
		*cfg.droppedSignatures = slices.Clone(ex.result.DroppedSignatures)
	}

	logger.Debug("pipeline completed",
		slog.Int("stages_executed", len(ex.result.Stages)),
	)
	return ex.result, nil
}

// run applies stages in order, then writes the document they leave to
// ex.finalDst unless the last one wrote it. A failure is a
// [PipelineStageError] naming the stage.
func (ex *executor) run(ctx context.Context, stages []stage) error {
	// The stages take one turn in a memory pool together.
	ctx = limits.ContextWithPlace(ctx, new(limits.Place))
	for i, s := range stages {
		if err := ctx.Err(); err != nil {
			return &PipelineStageError{Index: i, Name: s.name(), Label: stageLabel(s), Err: err}
		}
		ex.stageIdx = i
		if err := s.apply(ctx, ex); err != nil {
			ex.logger.Debug("stage failed",
				slog.Int("stage", i),
				slog.String("name", s.name()),
				slog.String("label", stageLabel(s)),
				slog.Any("err", err),
			)
			return &PipelineStageError{Index: i, Name: s.name(), Label: stageLabel(s), Err: err}
		}
	}
	if ex.dstWritten {
		return nil
	}
	// Terminal flush.
	ex.ensureWriter()
	ex.outputFrom = []*Reader{ex.cur}
	if err := ex.writer.WriteTo(ctx, ex.finalDst, ex.terminalOptions()...); err != nil {
		return &PipelineStageError{Index: len(stages) - 1, Name: stageNameWrite, Err: err}
	}
	ex.recordDropped(ex.writer.DroppedSignatures()...)
	return nil
}

// terminalOptions returns the options the Writer of the last stage writes
// the pipeline's output with: those of [Pipeline.WriteTo]. A merged
// pipeline's output is an intermediate file of the pipeline that merges it,
// written in the clear: the encryption the Writer was asked for is carried
// to the merging pipeline's output instead (see [executor.carryEncryption]),
// and an encrypted source the Writer would otherwise copy as the ciphertext
// it is gets rewritten in full, decrypted, since no password reopens it.
func (ex *executor) terminalOptions() []WriteOption {
	if !ex.merged {
		return ex.finalOpts
	}
	var encrypt *models.EncryptConfig
	if ex.writer.encryptCfg != nil {
		cfg := *ex.writer.encryptCfg
		encrypt = &cfg
	}
	opts := append(slices.Clone(ex.finalOpts), ex.carryEncryption(encrypt))
	if ex.cur.doc.IsEncrypted {
		opts = append(opts, WithFullRewrite())
	}
	return opts
}

const (
	stageNamePipeline = "pipeline"
	stageNameWrite    = "write"
	stageNameOpen     = "open"
	stageNameCompose  = "compose"
	stageNameConvert  = "convert"
	// stageNameMergePipelines names a [Pipeline.MergePipelines] stage.
	stageNameMergePipelines = "merge-pipelines"
	stageNameSplit          = "split"
	stageNameMerge          = "merge"
	stageNameApply          = "apply"
)

type stageKind int

const (
	kindOpen stageKind = iota
	kindSplit
	kindMerge
	kindApply
)

type stage interface {
	kind() stageKind
	name() string
	apply(ctx context.Context, ex *executor) error
}

// stageLabel returns the label [WithEditLabel] gave s, "" when s is not an
// Apply stage or has none.
func stageLabel(s stage) string {
	if a, ok := s.(*applyStage); ok {
		return a.label
	}
	return ""
}

// executor drives the sequential execution of pipeline stages.
type executor struct {
	cur      *Reader
	curOwned bool
	// curFile is the intermediate temp file cur reads, nil while cur is the
	// caller's source.
	curFile  *os.File
	writer   *Writer
	tmpFiles []*os.File
	tempDir  string
	// concurrency is how many pipelines a [Pipeline.MergePipelines] stage
	// runs at once (see [WithPipelineConcurrency]).
	concurrency int
	// pageSize is the default page size the options of [Pipeline.WriteTo]
	// name (see [WithDefaultPageSize]), nil for none. Every stage writes
	// with it, not only the last: an intermediate file that gave a page a
	// media box gave it for good.
	pageSize    ast.PdfArray
	finalOpts   []WriteOption
	finalDst    io.Writer
	dstWritten  bool
	stageIdx    int
	totalStages int
	logger      *slog.Logger
	result      *models.PipelineResult
	// merged is true while the executor runs a pipeline a
	// [Pipeline.MergePipelines] stage merges: its output is an intermediate
	// file of the merging pipeline, written in the clear (see
	// [executor.terminalOptions]).
	merged bool
	// outputFrom holds the documents the pipeline's output was written from,
	// set once the output is written: the current document, or the sources
	// of the Split, Merge or Compose that wrote it.
	outputFrom []*Reader
	// encrypt is the encryption an earlier stage asked for, which the
	// pipeline's output owes the caller although every intermediate file is
	// written in the clear (see [executor.carryEncryption]). nil when none did.
	encrypt *models.EncryptConfig
	// signatureRemoval tells that every stage may drop signatures (see
	// [WithSignatureRemoval]), which the intermediate files carry over: the
	// options of [Pipeline.WriteTo] allow it, or, for a merged pipeline,
	// those of the MergePipelines stage that runs it.
	signatureRemoval bool
	// encryptionRemoval tells that every stage may write an encrypted
	// document's output in the clear (see [WithEncryptionRemoval]), scoped as
	// signatureRemoval is.
	encryptionRemoval bool
}

func (ex *executor) isLastStage() bool { return ex.stageIdx == ex.totalStages-1 }

// ensureWriter binds a Writer to the current document, placing its temp
// files where the pipeline places its own. The Writer is asked for the
// encryption an earlier stage asked for, as if the stage that binds it had
// called [Writer.Encrypt] first (see [executor.carryEncryption]). A Writer
// over an intermediate file knows it, so the compaction and the version the
// output asks for rewrite that file rather than update it (see
// [Writer.rewritesForOptions]).
func (ex *executor) ensureWriter() {
	if ex.writer == nil {
		ex.writer = NewWriter(ex.cur)
		ex.writer.tempDir = ex.tempDir
		ex.writer.intermediate = ex.curFile != nil
		ex.writer.defaults.pageSize = ex.pageSize
		if ex.encrypt != nil {
			ex.writer.Encrypt(*ex.encrypt)
		}
	}
}

// carryEncryption records cfg, the encryption a stage asked for its output,
// as the one the pipeline's output owes the caller, and returns the option
// that writes the stage's output, an intermediate file, in the clear.
//
// An intermediate file is reopened as the next stage's document, and the
// pipeline holds no password to reopen an encrypted one with. Written under
// the encryption an Apply stage asked for, it failed to reopen as soon as that
// encryption set a user password, and under an owner password alone it
// reopened, and the Split or Merge after it wrote the output in the clear.
// The caller asked for an encrypted output either way, so the encryption waits
// for the write that produces it: [executor.ensureWriter] asks each later
// Writer for it, and a Split or Merge that is the last stage writes with it.
// A later request replaces it, as [WithEncryption] on [Writer.WriteTo]
// replaces [Writer.Encrypt]. The remediation writes its temp files in the
// clear for the same reason (see [Writer.writeTempFile]).
func (ex *executor) carryEncryption(cfg *models.EncryptConfig) WriteOption {
	if cfg != nil {
		carried := *cfg
		ex.encrypt = &carried
	}
	return inTheClear()
}

// releaseWriter closes the current Writer, removing the remediation output
// it holds when no stage wrote it, and forgets it.
func (ex *executor) releaseWriter() {
	if ex.writer == nil {
		return
	}
	if err := ex.writer.Close(); err != nil {
		ex.logger.Debug("closing writer failed", slog.Any("err", err))
	}
	ex.writer = nil
}

// flushToTempFile writes the current Writer to an intermediate file and makes
// that file the current document, before stage, a split or a merge, restructures
// it. A remediated Writer is refused: restructuring its output would leave the
// remediation's report describing a document that is not the one written.
func (ex *executor) flushToTempFile(ctx context.Context, stage string) error {
	if ex.writer == nil {
		return nil
	}
	if ex.writer.remediation != "" {
		return fmt.Errorf("%w: a %s stage after Writer.%s", ErrEditAfterRemediation, stage, ex.writer.remediation)
	}
	f, err := os.CreateTemp(ex.tempDir, "litho-pipeline-*.pdf")
	if err != nil {
		return fmt.Errorf("creating intermediate temp file: %w", err)
	}
	ex.tmpFiles = append(ex.tmpFiles, f)
	var encrypt *models.EncryptConfig
	if ex.writer.encryptCfg != nil {
		cfg := *ex.writer.encryptCfg
		encrypt = &cfg
	}
	// The encryption the Writer's output would keep is carried to the
	// pipeline's output, as a requested one is.
	keep := ex.writer.keptEncryption(writeOpts{})
	if err := ex.writer.WriteTo(ctx, f, ex.intermediateOptions(ex.carryEncryption(encrypt))...); err != nil {
		return fmt.Errorf("flushing pending mutations: %w", err)
	}
	ex.recordDropped(ex.writer.DroppedSignatures()...)
	return ex.reopenAsCurrent(ctx, f, []*Reader{ex.cur}, keep)
}

// recordDropped adds to the result the signatures a stage's output does not
// carry, each once.
func (ex *executor) recordDropped(sigs ...models.DroppedSignature) {
	ex.result.DroppedSignatures = appendDroppedSignatures(ex.result.DroppedSignatures, sigs...)
}

// recordRestructured records the signatures of sources, the documents a Split
// or a Merge read, which the new file it builds drops. The Split or Merge that
// wrote the file decided on the same lists first, and fails on one that cannot
// be made whole, so each list here is whole.
func (ex *executor) recordRestructured(ctx context.Context, sources ...*Reader) {
	for _, src := range sources {
		ex.recordDropped(droppedSignaturesOf(ctx, src.doc).list...)
	}
}

// restructureOptions returns the options a Split or a Merge stage writes with,
// given the ones the stage carries. The last stage writes the pipeline's
// output: the encryption an earlier stage asked for, then the options of
// [Pipeline.WriteTo], then the stage's own, so a later request wins; a merged
// pipeline writes it in the clear and carries that encryption to the merging
// pipeline's output (see [executor.terminalOptions]). Any other
// writes an intermediate file, in the clear, and an encryption among its
// options is carried to the output (see [executor.carryEncryption]).
func (ex *executor) restructureOptions(stageOpts []WriteOption) []WriteOption {
	var opts []WriteOption
	if ex.isLastStage() {
		if ex.encrypt != nil {
			opts = append(opts, WithEncryption(*ex.encrypt))
		}
		opts = append(opts, ex.finalOpts...)
		opts = append(opts, stageOpts...)
		if ex.merged {
			cfg := writeOpts{}
			for _, o := range opts {
				o(&cfg)
			}
			opts = append(opts, ex.carryEncryption(cfg.encrypt))
		}
		return opts
	}
	cfg := writeOpts{}
	for _, o := range stageOpts {
		o(&cfg)
	}
	if ex.pageSize != nil {
		pageSize := ex.pageSize
		opts = append(opts, func(o *writeOpts) { o.pageSize = pageSize })
	}
	opts = append(opts, stageOpts...)
	return ex.intermediateOptions(append(opts, ex.carryEncryption(cfg.encrypt))...)
}

// intermediateOptions returns opts, the options of an intermediate file, with
// the signature removal the options of [Pipeline.WriteTo] allow, and the
// encryption removal they allow or an encryption a stage asked for makes
// moot: the pipeline's output is then written under that encryption, so a
// Merge or a Compose of an encrypted document drops none.
func (ex *executor) intermediateOptions(opts ...WriteOption) []WriteOption {
	if ex.signatureRemoval {
		opts = append(opts, WithSignatureRemoval())
	}
	if ex.encryptionRemoval || ex.encrypt != nil {
		opts = append(opts, WithEncryptionRemoval())
	}
	return opts
}

// reopenAsCurrent makes f, an intermediate file the pipeline wrote from the
// documents of from, the current document. keep is the security handler of
// the encrypted document f was written from in the clear, whose encryption
// the pipeline's output keeps, nil for none: a Split or an Apply stage carries
// its document's, and a Merge or a Compose, which may not keep one, none.
//
// The Reader over f counts as encrypted when a document it was written from
// was (see [Reader.derivesFromEncrypted]), although f is written in the clear
// (see [executor.carryEncryption]): [Writer.WriteTo] refuses to sign an
// encrypted document, and a signature asked for after a Split or a Merge of
// one would otherwise go on a decrypted copy the caller never asked for, where
// the same Writer on the source refuses it.
// A Merge brings the pages of every Reader it is given into f, so each of them
// counts.
//
// # Corpus evidence
//
//   - All corpora: litho opens 86 encrypted files. A pipeline signing after a
//     Split of one signed 84 of them, and one signing after a Merge of one
//     into a plaintext document signed 84. Both refuse all 84 now.
//   - pdfjs issue19484_1.pdf, issue19484_2.pdf: neither splits nor merges, on
//     an object stream that does not inflate.
func (ex *executor) reopenAsCurrent(ctx context.Context, f *os.File, from []*Reader, keep *crypto.Handler) error {
	stat, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat intermediate file: %w", err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("seeking intermediate file: %w", err)
	}
	next, err := Open(ctx, f, stat.Size(), ex.cur.reopenOptions()...)
	if err != nil {
		return fmt.Errorf("reopening intermediate file: %w", err)
	}
	next.adoptConfiguration(ex.cur)
	next.encryptedOrigin = slices.ContainsFunc(from, (*Reader).derivesFromEncrypted)
	next.originCrypto = keep
	if ex.curOwned && ex.cur != nil {
		if closeErr := ex.cur.Close(); closeErr != nil {
			ex.logger.Debug("closing previous reader failed", slog.Any("err", closeErr))
		}
	}
	// Nothing reads the previous intermediate file any more: its Reader is
	// closed and its Writer was written into f.
	if ex.curFile != nil {
		ex.removeTempFile(ex.curFile)
	}
	ex.cur = next
	ex.curOwned = true
	ex.curFile = f
	ex.releaseWriter()
	return nil
}

func (ex *executor) newTempFile() (*os.File, error) {
	f, err := os.CreateTemp(ex.tempDir, "litho-pipeline-*.pdf")
	if err != nil {
		return nil, fmt.Errorf("creating intermediate temp file: %w", err)
	}
	ex.tmpFiles = append(ex.tmpFiles, f)
	return f, nil
}

// removeTempFile closes and removes f, one of the intermediate files, and
// drops it from the ones cleanup removes.
func (ex *executor) removeTempFile(f *os.File) {
	name := f.Name()
	if err := f.Close(); err != nil {
		ex.logger.Debug("closing temp file failed", slog.String("path", name), slog.Any("err", err))
	}
	if err := os.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		ex.logger.Debug("removing temp file failed", slog.String("path", name), slog.Any("err", err))
	}
	ex.tmpFiles = slices.DeleteFunc(ex.tmpFiles, func(g *os.File) bool { return g == f })
}

func (ex *executor) cleanup() {
	// A Writer a failed or cancelled pipeline never wrote may hold the output
	// of a remediation.
	ex.releaseWriter()
	if ex.curOwned && ex.cur != nil {
		if err := ex.cur.Close(); err != nil {
			ex.logger.Debug("closing current reader failed", slog.Any("err", err))
		}
	}
	for len(ex.tmpFiles) > 0 {
		ex.removeTempFile(ex.tmpFiles[0])
	}
}

func (ex *executor) recordStage(name string, materialized bool, bytesOut int64) {
	ex.result.Stages = append(ex.result.Stages, models.StageReport{
		Index: ex.stageIdx, Name: name, Materialized: materialized, BytesOut: bytesOut,
	})
}

type openStage struct{ src *Reader }

func (s *openStage) kind() stageKind { return kindOpen }
func (s *openStage) name() string    { return stageNameOpen }
func (s *openStage) apply(_ context.Context, ex *executor) error {
	ex.cur = s.src
	ex.curOwned = false
	ex.releaseWriter()
	ex.recordStage(s.name(), false, 0)
	return nil
}

type splitStage struct {
	pages []int
	opts  []WriteOption
}

func (s *splitStage) kind() stageKind { return kindSplit }
func (s *splitStage) name() string    { return stageNameSplit }
func (s *splitStage) apply(ctx context.Context, ex *executor) error {
	if err := ex.flushToTempFile(ctx, s.name()); err != nil {
		return err
	}
	opts := ex.restructureOptions(s.opts)

	if ex.isLastStage() {
		if err := Split(ctx, ex.cur, s.pages, ex.finalDst, opts...); err != nil {
			return err
		}
		ex.outputFrom = []*Reader{ex.cur}
		ex.recordRestructured(ctx, ex.cur)
		ex.dstWritten = true
		ex.recordStage(s.name(), true, 0)
		return nil
	}
	f, err := ex.newTempFile()
	if err != nil {
		return err
	}
	if err := Split(ctx, ex.cur, s.pages, f, opts...); err != nil {
		return err
	}
	ex.recordRestructured(ctx, ex.cur)
	stageCfg := writeOpts{}
	for _, o := range s.opts {
		o(&stageCfg)
	}
	var keep *crypto.Handler
	if !stageCfg.encryptionRemoval {
		keep = ex.cur.keptEncryption()
	}
	if err := ex.reopenAsCurrent(ctx, f, []*Reader{ex.cur}, keep); err != nil {
		return err
	}
	var size int64
	if stat, statErr := f.Stat(); statErr == nil {
		size = stat.Size()
	}
	ex.recordStage(s.name(), true, size)
	return nil
}

type mergeStage struct {
	others []*Reader
	opts   []WriteOption
}

func (s *mergeStage) kind() stageKind { return kindMerge }
func (s *mergeStage) name() string    { return stageNameMerge }
func (s *mergeStage) apply(ctx context.Context, ex *executor) error {
	if err := ex.flushToTempFile(ctx, s.name()); err != nil {
		return err
	}
	sources := make([]*Reader, 0, len(s.others)+1)
	sources = append(sources, ex.cur)
	sources = append(sources, s.others...)

	opts := ex.restructureOptions(s.opts)

	if ex.isLastStage() {
		if err := Merge(ctx, sources, ex.finalDst, opts...); err != nil {
			return err
		}
		ex.outputFrom = sources
		ex.recordRestructured(ctx, sources...)
		ex.dstWritten = true
		ex.recordStage(s.name(), true, 0)
		return nil
	}
	f, err := ex.newTempFile()
	if err != nil {
		return err
	}
	if err := Merge(ctx, sources, f, opts...); err != nil {
		return err
	}
	ex.recordRestructured(ctx, sources...)
	if err := ex.reopenAsCurrent(ctx, f, sources, nil); err != nil {
		return err
	}
	var size int64
	if stat, statErr := f.Stat(); statErr == nil {
		size = stat.Size()
	}
	ex.recordStage(s.name(), true, size)
	return nil
}

type applyStage struct {
	fn    func(ctx context.Context, w *Writer) error
	label string
}

func (s *applyStage) kind() stageKind { return kindApply }
func (s *applyStage) name() string    { return stageNameApply }

// apply runs the closure with the Writer's label set to the stage's, and
// clears it after, so no label reaches the edits of a later stage that shares
// the Writer.
func (s *applyStage) apply(ctx context.Context, ex *executor) error {
	ex.ensureWriter()
	w := ex.writer
	w.SetEditLabel(s.label)
	defer w.SetEditLabel("")
	if err := s.fn(ctx, w); err != nil {
		return err
	}
	ex.recordStage(s.name(), false, 0)
	return nil
}
