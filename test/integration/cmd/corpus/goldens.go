package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// runGoldens derives the goldens of the selected corpora that lack them, in
// the provisioning image, at the versions test/integration/corpus/versions.env
// pins, or their environment overrides. It runs no earlier step: corpus
// prepare does, then this one.
func runGoldens(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("goldens", flag.ExitOnError)
	corpus := fs.String("corpus", "", corpusFlagUsage)
	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(os.Stderr, "parsing flags: %v\n", err)
		return 1
	}
	ms, err := selectManifests(splitCSV(*corpus))
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}
	pins, err := loadPins()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}
	for _, n := range pins.Notices {
		fmt.Printf("versions: %s\n", n)
	}
	for _, m := range ms {
		if err := goldensCorpus(ctx, m, pins); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", m.Name, err)
			return 1
		}
	}
	return 0
}

// goldensCorpus builds the corpus Docker image at the pinned versions and
// runs it with the testdata directory bind-mounted at /output.
//
// An already provisioned corpus is left alone, even when its version record
// disagrees with the pins: deleting goldens is the operator's call, since a
// re-provision can take an hour. The disagreement is reported with the
// command that re-provisions, and run, baseline and check refuse to score it.
// Its image is still built when none of this tree's tag exists, since the
// targets, flatten and redact-render cells run it; a build that fails then
// is a warning, the goldens being there.
//
// The host puts the corpus's PDFs in the testdata first, so the image only
// derives goldens: a corpus that declares a fetch and builds no references (a
// PDF corpus) is fetched, the others get their committed PDFs or their
// references installed (see [installPDFs]).
//
// A corpus whose goldens git versions (see [Manifest.GoldensInSource]) has
// none to derive, and neither has a corpus nothing gives a PDF: no fetch, no
// committed PDFs and no references, as the stress corpus, whose one feature
// reads the documents the build step writes. A corpus whose references are
// not built yet (see [Manifest.References]) is skipped with the command that
// builds them.
func goldensCorpus(ctx context.Context, m *Manifest, pins *resolvedPins) error {
	if m.GoldensInSource || !hasPDFSource(m) {
		return nil
	}
	testdataRoot, err := filepath.Abs(m.TestdataRoot())
	if err != nil {
		return fmt.Errorf("resolve testdata root: %w", err)
	}
	if err := os.MkdirAll(testdataRoot, 0o755); err != nil {
		return fmt.Errorf("mkdir testdata: %w", err)
	}

	if m.References != nil && !hasReferences(testdataRoot, m.References) {
		fmt.Printf("%s: no references under %s (run %s): skipping\n", m.Name, filepath.Join(testdataRoot, m.References.Dir), prepareRemedy(m.Name))
		return nil
	}

	if provisioned(testdataRoot, m) {
		forced := testdataRoot
		if m.References != nil {
			// The testdata root also holds the fetched sources and the
			// references the goldens come from: only what init made goes.
			forced = filepath.Join(testdataRoot, "pdfs") + " and " + filepath.Join(testdataRoot, "goldens")
		}
		fmt.Printf("%s: already provisioned (delete %s to force regeneration)\n", m.Name, forced)
		// The targets, flatten and redact-render cells run the image of
		// this tree, which a tree provisioned before its Dockerfile or pins
		// changed, or provisioned elsewhere, lacks: build it here, the step
		// that builds it, rather than leave those cells pointing at a step
		// that would skip the corpus. Without Docker the goldens still
		// score, so a failure is a warning.
		if _, err := ensureCorpusImage(m.Name, corpusRoot(), pins, hostDocker); err != nil {
			fmt.Printf("warning: %s: corpus image: %v\n", m.Name, err)
		}
		check := checkCorpusVersions(m, m.TestdataRoot(), featuresFromGoldens(m), pins)
		for _, line := range check.Warnings {
			fmt.Printf("warning: %s\n", line)
		}
		for _, line := range check.Refusals {
			fmt.Printf("stale: %s\n", line)
		}
		if check.Remedy != "" {
			fmt.Printf("  re-provision: %s\n", check.Remedy)
		}
		return nil
	}

	if !hasPDF(filepath.Join(testdataRoot, "pdfs")) {
		var err error
		if m.Fetch != nil && m.References == nil {
			err = fetch(ctx, []*Manifest{m}, false, fetchJobs, http.DefaultClient)
		} else {
			err = installPDFs(m, testdataRoot)
		}
		if err != nil {
			return err
		}
	}

	image, err := ensureCorpusImage(m.Name, corpusRoot(), pins, hostDocker)
	if err != nil {
		return err
	}

	// The image runs this CLI's provision subcommand, cross-compiled on the
	// host for the architecture of the image just built and bind-mounted, so
	// the image carries no Go toolchain.
	goarch, err := imageGOARCH(image)
	if err != nil {
		return fmt.Errorf("build the provisioning helper: %w", err)
	}
	binPath, err := buildHelperBinary(goarch)
	if err != nil {
		return fmt.Errorf("build the provisioning helper: %w", err)
	}
	defer os.RemoveAll(filepath.Dir(binPath))

	fmt.Printf("%s: running provisioning container...\n", m.Name)
	args := []string{
		"run", "--rm", "-v", testdataRoot + ":/output", "-v", binPath + ":" + imageHelper + ":ro",
		image,
		m.Source,
		strings.Join(m.Profiles, ","),
		strings.Join(featuresFromGoldens(m), ","),
		m.EffectiveProfileMode(),
	}
	run := exec.Command("docker", args...) //nolint:gosec // paths come from CLI flags / manifest, not untrusted input
	run.Stdout = os.Stdout
	run.Stderr = os.Stderr
	if err := run.Run(); err != nil {
		return fmt.Errorf("docker run: %w", err)
	}
	fmt.Printf("%s: provisioned.\n", m.Name)
	return nil
}

// imageDocker runs the two docker commands [ensureCorpusImage] needs: exists
// reports whether an image of the name is there, build runs docker build
// with the arguments given. [hostDocker] runs the host's docker; a test
// hands in its own.
type imageDocker struct {
	exists func(image string) bool
	build  func(args []string) error
}

// hostDocker runs the docker on the host's PATH, the build's output on the
// command's own.
var hostDocker = imageDocker{
	exists: func(image string) bool {
		return exec.Command("docker", "image", "inspect", image).Run() == nil //nolint:gosec // image is named by the corpus directory's content
	},
	build: func(args []string) error {
		build := exec.Command("docker", args...) //nolint:gosec // build context is the fixed corpus directory, pins are validated by parsePins
		build.Stdout = os.Stdout
		build.Stderr = os.Stderr
		return build.Run()
	},
}

// ensureCorpusImage returns the corpus image of the build context dockerCtx
// at pins ([corpusImageTag]), building it with d when no image of its tag
// exists; corpus names the corpus the lines it prints are about. The tag is
// the content the image is built from, so an image of that tag is this
// tree's, built already.
func ensureCorpusImage(corpus, dockerCtx string, pins *resolvedPins, d imageDocker) (string, error) {
	if dockerCtx == "" || !hasDockerfile(dockerCtx) {
		return "", fmt.Errorf("docker context not found at %q", dockerCtx)
	}
	tag, err := corpusImageTag(dockerCtx, pins.buildArgs())
	if err != nil {
		return "", fmt.Errorf("name the corpus image: %w", err)
	}
	image := corpusImageRepository + ":" + tag
	if d.exists(image) {
		fmt.Printf("%s: corpus image %s already built\n", corpus, image)
		return image, nil
	}
	fmt.Printf("%s: building corpus image (%s)...\n", corpus, image)
	if err := d.build(dockerBuildArgs(image, dockerCtx, pins)); err != nil {
		return "", fmt.Errorf("docker build: %w", err)
	}
	return image, nil
}

// dockerBuildArgs returns the `docker build` argument list for the corpus
// image: every pin as a --build-arg, so the Dockerfile needs no default of
// its own.
func dockerBuildArgs(image, dockerCtx string, pins *resolvedPins) []string {
	pinArgs := pins.buildArgs()
	args := make([]string, 0, 3+len(pinArgs)+1)
	args = append(args, "build", "-t", image)
	args = append(args, pinArgs...)
	return append(args, dockerCtx)
}

// imageGOARCH returns the GOARCH of the architecture image runs.
//
// The helper runs in the final image, whose node base docker build pulls for
// the daemon's own platform: arm64 on an arm64 host. Only the veraPDF stage is
// pinned to linux/amd64, and the image copies jars out of it, so its platform
// says nothing about the one the helper runs on. Asking the built image rather
// than the host keeps the two in step when a caller builds for another
// platform.
func imageGOARCH(image string) (string, error) {
	out, err := exec.Command("docker", "image", "inspect", "--format", "{{.Architecture}}", image).Output() //nolint:gosec // image is named by the corpus directory's content
	if err != nil {
		return "", fmt.Errorf("docker image inspect %s: %w", image, err)
	}
	return helperGOARCH(strings.TrimSpace(string(out)))
}

// imageHelper is where the provisioning image runs this CLI from: its
// entrypoint (corpus/Dockerfile).
const imageHelper = "/work/bin/corpus"

// helperGOARCH maps an image architecture, as Docker names it, to the
// GOARCH the helper is built for. It accepts the architectures the corpus
// Dockerfile builds for, whose JRE and pdfcpu steps refuse any other, so a
// helper built here always has an image to run in.
func helperGOARCH(arch string) (string, error) {
	switch arch {
	case "amd64", "arm64":
		return arch, nil
	default:
		return "", fmt.Errorf("the corpus image has architecture %q, which the Dockerfile does not build", arch)
	}
}

// helperBuildEnv is the environment the helper is built in: the caller's,
// with a static Linux target for goarch appended last, since os/exec keeps the
// last value of a duplicated key.
func helperBuildEnv(goarch string) []string {
	return append(os.Environ(),
		"GOOS=linux",
		"GOARCH="+goarch,
		"CGO_ENABLED=0",
	)
}

// buildHelperBinary cross-compiles this CLI, the provisioning image's helper, for
// linux/goarch and returns the path to the resulting binary. The caller is
// responsible for cleaning up the binary's parent directory.
func buildHelperBinary(goarch string) (string, error) {
	dir, err := os.MkdirTemp("", "litho-corpus-helper-")
	if err != nil {
		return "", fmt.Errorf("tempdir: %w", err)
	}
	binPath := filepath.Join(dir, "corpus")
	cmd := exec.Command("go", "build", "-o", binPath, "./test/integration/cmd/corpus") //nolint:gosec // package path is fixed
	cmd.Env = helperBuildEnv(goarch)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		os.RemoveAll(dir)
		return "", fmt.Errorf("go build: %w", err)
	}
	return binPath, nil
}

// provisioned reports whether the testdata root already carries a
// provisioned corpus. The PDF tree must hold at least one PDF and every
// declared golden directory must exist; a partial run (e.g. download
// succeeded but VeraPDF crashed) returns false so corpus provision resumes
// the missing stages instead of skipping straight to scoring. Empty
// manifests are not considered provisioned.
//
// One golden is legitimately empty. corpus provision buckets PDFs by the
// profile each one claims in XMP, so an auto-mode corpus whose scan found
// no claim at all (claims.csv present, zero rows) gets no VeraPDF report
// and no cell in the baseline. Demanding a non-empty compliance directory
// marked such a corpus unprovisioned forever, and every `make corpus-*`
// shelled out to a multi-minute emulated `docker build` that never needed
// to run.
//
// # Corpus evidence
//
//   - govdocs/pdf: its scan finds no profile claim, so it has no VeraPDF report
//     and no compliance cell.
//   - pdf20: its scan finds no profile claim either, so it is in the same
//     state.
func provisioned(testdataRoot string, m *Manifest) bool {
	if len(m.Goldens) == 0 {
		return false
	}

	pdfRoot := testdataRoot
	if m.PDFRoot != "" {
		pdfRoot = filepath.Join(testdataRoot, m.PDFRoot)
	}
	if !hasPDF(pdfRoot) {
		return false
	}

	claimless := m.EffectiveProfileMode() == ProfileModeAuto && claimsScannedEmpty(testdataRoot)

	for feature, rel := range m.Goldens {
		dir := filepath.Join(testdataRoot, rel)
		if claimless && veraPDFGolden(feature) {
			info, err := os.Stat(dir)
			if err != nil || !info.IsDir() {
				return false
			}
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) == 0 {
			return false
		}
	}
	return true
}

// hasReferences reports whether the host built the corpus's references:
// their manifest is in place. Without it the image has nothing to derive
// goldens from, so the corpus is skipped rather than failing the whole init.
func hasReferences(testdataRoot string, refs *ReferenceSpec) bool {
	info, err := os.Stat(filepath.Join(testdataRoot, filepath.FromSlash(refs.Dir), referenceManifestName))
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

// veraPDFGolden reports whether a feature's golden comes from the
// single VeraPDF stage of corpus provision. Mirrors its guard in
// [provisioner.run]; keep the two in sync.
func veraPDFGolden(feature string) bool {
	switch feature {
	case "compliance", "remediation", "remediation-aggressive":
		return true
	default:
		return false
	}
}

// hasPDF reports whether dir holds at least one PDF at its top level.
// Every corpus lays its PDFs out flat, matching the download stage's own
// `find -maxdepth 1` count.
func hasPDF(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".pdf") {
			return true
		}
	}
	return false
}

// claimsScannedEmpty reports whether an auto-mode claim scan already ran
// and found nothing: claims.csv exists and holds zero rows. A missing
// claims.csv means the scan never ran, which is not provisioned.
func claimsScannedEmpty(testdataRoot string) bool {
	info, err := os.Stat(filepath.Join(testdataRoot, "claims.csv"))
	return err == nil && !info.IsDir() && info.Size() == 0
}

// hasDockerfile reports whether dir contains a Dockerfile.
func hasDockerfile(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "Dockerfile"))
	return err == nil
}

// featuresFromGoldens returns the sorted set of feature names declared
// in the manifest's goldens map. corpus provision uses this
// list to skip golden generators a corpus does not need (e.g. PDF.js
// text/metadata are pointless for the VeraPDF corpus).
func featuresFromGoldens(m *Manifest) []string {
	names := make([]string, 0, len(m.Goldens))
	for k := range m.Goldens {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// popplerJob is one page pdftoppm renders: Page of the PDF at PDF into the PNG
// at PNG plus ".png", both paths relative to the batch directory.
type popplerJob struct {
	PDF  string
	Page int
	PNG  string
	// DPI is the resolution pdftoppm draws the page at, 72 when zero.
	DPI float64
}

// popplerBatchTimeout caps the one container that renders a corpus run's
// pages. Anti-hang guard, not a performance target: pdftoppm draws a page at
// 72 dpi in well under a second, and the script bounds each page with a
// timeout of its own, so half an hour is far above a run of thousands of
// pages.
const popplerBatchTimeout = 30 * time.Minute

// popplerRenderScript renders every line of jobs.tsv, PDF, page, PNG root and
// resolution separated by tabs, with the settings [renderPDFs] draws the
// render goldens with: 72 dpi unless the job says otherwise, the crop box, anti-aliased text and vectors, annotations
// drawn. Keep the two in step. A page pdftoppm cannot render leaves no PNG
// and its message in the root plus ".err"; 120 seconds bound one page, as
// renderTimeout does there.
const popplerRenderScript = `#!/bin/bash
set -eu
pdftoppm -v > /rr/poppler-version.txt 2>&1 || true
render() {
  if ! timeout 120 pdftoppm -r "$4" -cropbox -aa yes -aaVector yes -f "$2" -l "$2" -singlefile -png "/rr/$1" "/rr/$3" 2> "/rr/$3.err"; then
    rm -f "/rr/$3.png"
  fi
}
export -f render
parallel --colsep '\t' -j "$(nproc)" render {1} {2} {3} {4} :::: /rr/jobs.tsv
`

// errPopplerUnavailable reports that the corpus image's poppler could not
// render: no Docker, no image, or a container that failed.
var errPopplerUnavailable = errors.New("poppler unavailable")

// renderWithPoppler renders jobs with the pdftoppm of [corpusImage], in one
// container for the whole batch, dir bind-mounted at /rr, and returns the
// poppler version the image runs. The container runs without a network and as
// the calling user, so the PNGs it writes are the caller's to remove.
func renderWithPoppler(ctx context.Context, dir string, jobs []popplerJob) (string, error) {
	docker, err := exec.LookPath("docker")
	if err != nil {
		return "", fmt.Errorf("%w: docker not on PATH", errPopplerUnavailable)
	}
	image, err := corpusImage()
	if err != nil {
		return "", fmt.Errorf("%w: %w", errPopplerUnavailable, err)
	}
	inspect := exec.CommandContext(ctx, docker, "image", "inspect", "--format", "{{.Id}}", image) //nolint:gosec // docker from LookPath, fixed arguments
	if err := inspect.Run(); err != nil {
		return "", fmt.Errorf("%w: image %s not built (make corpus-prepare): %w", errPopplerUnavailable, image, err)
	}
	var list strings.Builder
	for _, j := range jobs {
		dpi := j.DPI
		if dpi <= 0 {
			dpi = 72
		}
		fmt.Fprintf(&list, "%s\t%d\t%s\t%s\n", j.PDF, j.Page, j.PNG, strconv.FormatFloat(dpi, 'f', -1, 64))
	}
	if err := os.WriteFile(filepath.Join(dir, "jobs.tsv"), []byte(list.String()), 0o600); err != nil {
		return "", fmt.Errorf("write poppler jobs: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "render.sh"), []byte(popplerRenderScript), 0o600); err != nil {
		return "", fmt.Errorf("write poppler script: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, popplerBatchTimeout)
	defer cancel()
	args := []string{"run", "--rm", "--network", "none", "-e", "HOME=/tmp"}
	if uid, gid := os.Getuid(), os.Getgid(); uid >= 0 && gid >= 0 {
		args = append(args, "--user", fmt.Sprintf("%d:%d", uid, gid))
	}
	args = append(args, "-v", dir+":/rr", "--entrypoint", "/bin/bash", image, "/rr/render.sh")
	run := exec.CommandContext(ctx, docker, args...) //nolint:gosec // docker from LookPath, dir is our staging directory
	if out, err := run.CombinedOutput(); err != nil {
		return "", fmt.Errorf("%w: docker run: %w: %s", errPopplerUnavailable, err, firstLine(out))
	}
	out, err := os.ReadFile(filepath.Join(dir, "poppler-version.txt")) //nolint:gosec // our staging directory
	if err != nil {
		return "", fmt.Errorf("%w: no version report: %w", errPopplerUnavailable, err)
	}
	version, _, err := parseDottedVersion(out)
	if err != nil {
		return "", fmt.Errorf("%w: %w", errPopplerUnavailable, err)
	}
	return version, nil
}

// hasPDFSource reports whether something gives the corpus the PDFs the image
// derives goldens from: a fetch, committed PDFs or references.
func hasPDFSource(m *Manifest) bool {
	return m.Fetch != nil || m.CommittedPDFs != "" || m.References != nil
}
