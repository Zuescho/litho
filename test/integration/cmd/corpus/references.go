package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gotenberg/litho/test/integration/fixture"
)

// referenceJobsAtOnce is how many sources are converted at once: the
// LibreOffice route converts one document per LibreOffice instance and
// queues the rest, so more only waits longer.
const referenceJobsAtOnce = 4

// referenceAttempts is how many times a source is posted before its answer
// counts: a container under load can drop a connection or answer 503.
const referenceAttempts = 3

// gotenbergStartTimeout bounds the wait for the Gotenberg container's health
// route: Chromium and LibreOffice start lazily.
const gotenbergStartTimeout = 60 * time.Second

// referenceTimeout bounds one conversion. Anti-hang guard for test tooling:
// the route's own timeout is 30 seconds.
const referenceTimeout = 5 * time.Minute

// maxReferenceAnswer is how much of a refusal's body the reference manifest
// keeps.
const maxReferenceAnswer = 300

// runReferences builds the reference PDFs of the selected corpora into each
// corpus's testdata (see [ReferenceSpec]): the LibreOffice and Chromium
// ones with the Gotenberg image versions.env pins (GOTENBERG_IMAGE), started
// on a free loopback port, the Microsoft ones with Office for the web
// through Microsoft Graph, with the access token LITHO_CORPUS_MSGRAPH_TOKEN
// holds or signed in through the app registration
// LITHO_CORPUS_MSGRAPH_CLIENT_ID names (see [newMSGraph]).
//
//	corpus references [--corpus=litho/html,poi/*] [--fixtures=a,b]
//
// --fixtures restricts the run to those references, keeping the others; a
// corpus holding none of them is left as it is.
func runReferences(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("references", flag.ExitOnError)
	corpus := fs.String("corpus", "", corpusFlagUsage)
	fixtures := fs.String("fixtures", "", "Comma- or space-separated references to build (empty = all)")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(os.Stderr, "parsing flags: %v\n", err)
		return 1
	}
	ms, err := selectManifests(splitCSV(*corpus))
	if err != nil {
		fmt.Fprintf(os.Stderr, "references: %v\n", err)
		return 1
	}
	if err := references(ctx, ms, strings.FieldsFunc(*fixtures, func(r rune) bool { return r == ',' || r == ' ' })); err != nil {
		fmt.Fprintf(os.Stderr, "references: %v\n", err)
		return 1
	}
	return 0
}

// references builds the references of every corpus of ms that has some,
// the ones only names when set.
func references(ctx context.Context, ms []*Manifest, only []string) error {
	var corpora []*Manifest
	for _, m := range ms {
		if m.References != nil {
			corpora = append(corpora, m)
		}
	}
	if len(corpora) == 0 {
		fmt.Println("references: no selected corpus has references")
		return nil
	}
	pins, err := loadPins()
	if err != nil {
		return fmt.Errorf("loading the pins: %w", err)
	}
	b := &referenceBuilders{pins: pins}
	defer b.close()
	for _, m := range corpora {
		if err := b.build(ctx, m, only); err != nil {
			return fmt.Errorf("%s: %w", m.Name, err)
		}
	}
	return nil
}

// referenceConverter converts one source into its reference PDF: a
// Gotenberg container for the LibreOffice and Chromium references, Microsoft
// Graph for the Microsoft ones.
type referenceConverter interface {
	// convert returns the status and body of the conversion of j with the
	// route engine names.
	convert(ctx context.Context, engine string, j referenceJob) (int, []byte, error)
	// builder is what each reference records as having built it, the
	// value [checkReference] expects (see [referenceBuilder]).
	builder() string
	// version is the converting application's version, "" when unknown.
	version(ctx context.Context, engine string) string
	close()
}

// referenceBuilder is the builder a reference of engine must record: the
// pinned image, or [microsoftRenderer].
func referenceBuilder(engine string, pins map[string]string) string {
	if engine == engineMicrosoft {
		return microsoftRenderer
	}
	return pins["GOTENBERG_IMAGE"]
}

// referenceBuilders starts each converter the first time a corpus needs
// it, and keeps it for the next ones: one Gotenberg container per set of
// installed fixture fonts, the stock image for a source that names none.
type referenceBuilders struct {
	pins *resolvedPins
	g    map[string]*gotenberg
	ms   *msGraph
}

// build builds the references of m, the ones only names when set.
func (b *referenceBuilders) build(ctx context.Context, m *Manifest, only []string) error {
	return buildReferences(ctx, func(ctx context.Context, fonts []string) (referenceConverter, error) {
		return b.converter(ctx, m.References.Engine, fonts)
	}, m, b.pins, only)
}

// converter returns the converter of engine with the fixture font
// directories fonts installed, started the first time a corpus asks for
// it. Office for the web installs no font: a source of its corpora that
// names some is never converted (see [fixture.Office.LithoOptions]).
func (b *referenceBuilders) converter(ctx context.Context, engine string, fonts []string) (referenceConverter, error) {
	if engine == engineMicrosoft {
		if b.ms == nil {
			ms, err := newMSGraph(ctx)
			if err != nil {
				return nil, err
			}
			b.ms = ms
		}
		return b.ms, nil
	}
	key := strings.Join(fonts, "\n")
	if g, ok := b.g[key]; ok {
		return g, nil
	}
	image := b.pins.Values["GOTENBERG_IMAGE"]
	if image == "" {
		return nil, errors.New("GOTENBERG_IMAGE is not pinned")
	}
	g, err := startGotenberg(ctx, image, fonts)
	if err != nil {
		return nil, fmt.Errorf("starting %s: %w", image, err)
	}
	if b.g == nil {
		b.g = map[string]*gotenberg{}
	}
	b.g[key] = g
	return g, nil
}

func (b *referenceBuilders) close() {
	for _, g := range b.g {
		g.close()
	}
	if b.ms != nil {
		b.ms.close()
	}
}

// gotenberg is a running Gotenberg container.
type gotenberg struct {
	image, id, url string
	client         *http.Client
}

// gotenbergFontsDir is where the Gotenberg container finds the fixture
// font directories a source installs, one directory each, read-only: the
// image's fontconfig reads /usr/local/share/fonts beside /usr/share/fonts
// (its /etc/fonts/fonts.conf names both). The image caches no font list for
// it, so fontconfig reads the directory when Chromium or LibreOffice
// starts, and writes its cache under the home directory of the container's
// user.
//
// # Corpus evidence
//
//   - probe, fonts: fc-list in gotenberg/gotenberg:9.4.1 with Roboto Flex and
//     Source Sans 3 mounted there lists their 28 faces and named instances;
//     its first run takes 11 ms against 8 ms without them, later runs 4 ms.
const gotenbergFontsDir = "/usr/local/share/fonts"

// startGotenberg starts image on a free loopback port, with the fixture
// font directories fonts installed under [gotenbergFontsDir], and waits for
// its health route and for fontconfig to list every font file of fonts.
func startGotenberg(ctx context.Context, image string, fonts []string) (*gotenberg, error) {
	args := []string{"run", "-d", "--rm", "-p", "127.0.0.1::3000"}
	installed, err := installedFontMounts(fonts)
	if err != nil {
		return nil, err
	}
	for _, m := range installed {
		args = append(args, "-v", m.host+":"+m.container+":ro")
	}
	out, err := exec.CommandContext(ctx, "docker", append(args, image)...).Output() //nolint:gosec // the pinned image and fixture font directories
	if err != nil {
		return nil, fmt.Errorf("docker run %s: %w", image, err)
	}
	g := &gotenberg{image: image, id: strings.TrimSpace(string(out)), client: &http.Client{Timeout: referenceTimeout}}
	port, err := exec.CommandContext(ctx, "docker", "port", g.id, "3000/tcp").Output() //nolint:gosec // the container just started
	if err != nil {
		g.close()
		return nil, fmt.Errorf("docker port: %w", err)
	}
	first, _, _ := strings.Cut(strings.TrimSpace(string(port)), "\n")
	g.url = "http://" + first
	deadline := time.Now().Add(gotenbergStartTimeout)
	for {
		resp, err := g.client.Get(g.url + "/health") // bounded by the deadline below
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				if err := g.checkFonts(ctx, installed); err != nil {
					g.close()
					return nil, err
				}
				return g, nil
			}
		}
		if time.Now().After(deadline) {
			g.close()
			return nil, fmt.Errorf("%s answered no health check within %s", image, gotenbergStartTimeout)
		}
		select {
		case <-ctx.Done():
			g.close()
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// fontMount is one fixture font directory as the container sees it: the
// host directory, the directory it is mounted at and the font files in it.
type fontMount struct {
	host, container string
	files           []string
}

// installedFontMounts returns the mounts of the fixture font directories
// fonts names, each resolved to an absolute path without symbolic links,
// which docker mounts as given.
func installedFontMounts(fonts []string) ([]fontMount, error) {
	mounts := make([]fontMount, 0, len(fonts))
	for _, name := range fonts {
		host, err := filepath.Abs(filepath.Join(testdataDir(), fixtureFontsDir, name))
		if err == nil {
			host, err = filepath.EvalSymlinks(host)
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %s (run go run ./test/integration/cmd/corpus fetch --corpus=fonts/%s): %w", errFontsMissing, name, name, err)
		}
		m := fontMount{host: host, container: path.Join(gotenbergFontsDir, name)}
		entries, err := os.ReadDir(host)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			switch strings.ToLower(filepath.Ext(e.Name())) {
			case ".ttf", ".otf", ".ttc":
				m.files = append(m.files, path.Join(m.container, e.Name()))
			}
		}
		if len(m.files) == 0 {
			return nil, fmt.Errorf("%w: %s holds no font file", errFontsMissing, host)
		}
		mounts = append(mounts, m)
	}
	return mounts, nil
}

// checkFonts fails unless fontconfig in the container lists every font
// file of mounts: a file the container's user cannot read is left out
// without a word, and its references would print another face.
func (g *gotenberg) checkFonts(ctx context.Context, mounts []fontMount) error {
	if len(mounts) == 0 {
		return nil
	}
	out, err := exec.CommandContext(ctx, "docker", "exec", g.id, "fc-list", "--format", "%{file}\n").Output() //nolint:gosec // the container just started
	if err != nil {
		return fmt.Errorf("listing the container's fonts: %w", err)
	}
	listed := strings.Split(string(out), "\n")
	for _, m := range mounts {
		for _, f := range m.files {
			if !slices.Contains(listed, f) {
				return fmt.Errorf("%w: fontconfig in %s does not list %s (mounted from %s)", errFontsMissing, g.image, f, m.host)
			}
		}
	}
	return nil
}

func (g *gotenberg) close() {
	_ = exec.Command("docker", "stop", g.id).Run() //nolint:errcheck,gosec // --rm removes it; a stopped container is the goal either way
}

// formFile is one file of a multipart post.
type formFile struct {
	path, name string
}

// post sends files and fields to route and returns the status and body. It
// retries a dropped connection and a 429 or 5xx answer.
func (g *gotenberg) post(ctx context.Context, route string, files []formFile, fields [][2]string) (int, []byte, error) {
	var (
		status int
		body   []byte
		err    error
	)
	for attempt := range referenceAttempts {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return 0, nil, ctx.Err()
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}
		status, body, err = g.postOnce(ctx, route, files, fields)
		if err == nil && status != http.StatusTooManyRequests && status < 500 {
			return status, body, nil
		}
	}
	return status, body, err
}

func (g *gotenberg) postOnce(ctx context.Context, route string, files []formFile, fields [][2]string) (int, []byte, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, f := range files {
		data, err := os.ReadFile(f.path)
		if err != nil {
			return 0, nil, err
		}
		part, err := w.CreateFormFile("files", f.name)
		if err != nil {
			return 0, nil, err
		}
		if _, err := part.Write(data); err != nil {
			return 0, nil, err
		}
	}
	for _, kv := range fields {
		if err := w.WriteField(kv[0], kv[1]); err != nil {
			return 0, nil, err
		}
	}
	if err := w.Close(); err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.url+route, &buf)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := g.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFetchBytes))
	return resp.StatusCode, body, err
}

// formValue writes an options.json value as a form field value: a string as
// itself, an object as compact JSON (emulatedMediaFeatures), anything else as
// its JSON text.
func formValue(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var b bytes.Buffer
	if json.Compact(&b, raw) == nil {
		return b.String()
	}
	return string(raw)
}

// readOptionFields reads the keys of the options.json at path, none when
// path is "" or there is no file. The caller validates the file with the fixture package.
func readOptionFields(path string) (map[string]json.RawMessage, error) {
	if path == "" {
		return map[string]json.RawMessage{}, nil
	}
	data, err := os.ReadFile(path) //nolint:gosec // a committed source's options
	if errors.Is(err, os.ErrNotExist) {
		return map[string]json.RawMessage{}, nil
	}
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	return fields, nil
}

// chromiumDefaults are the fields of a source without options.json, in the
// order posted: A4 (210 by 297 mm), the print media type, backgrounds
// printed, since a document converter paints them, and the CSS page size
// preferred, since litho honoured @page size before the option existed. The
// margins are the route's (0.39 inch), left unset. Mirrors the defaults of
// [fixture.Options].
var chromiumDefaults = [][2]string{
	{"paperWidth", "210mm"},
	{"paperHeight", "297mm"},
	{"emulatedMediaType", "print"},
	{"printBackground", "true"},
	{"preferCssPageSize", "true"},
}

// libreOfficeDefaults are the fields every LibreOffice reference posts
// first, none of which an options.json sets: an OpenDocument or CSV
// reference is LibreOffice's own PDF export, so these fields put back the
// export filter's own default where the route's differs. The route sends
// every export option, its default included: comments as annotations
// (ExportNotes) and blank pages left out (IsSkipEmptyPages) are the
// filter's defaults, and the route turns both off. The route's other
// defaults are the filter's, but for two the references have always
// carried: form fields exported and images kept at their resolution.
var libreOfficeDefaults = [][2]string{
	{"exportNotes", "true"},
	{"skipEmptyPages", "true"},
}

// chromiumOptional are the fields posted only when options.json sets them.
var chromiumOptional = []string{
	"marginTop", "marginRight", "marginBottom", "marginLeft", "landscape", "scale",
	"singlePage", "nativePages", "nativeBookmarks", "emulatedMediaFeatures",
}

// chromiumFiles returns the files of a source directory posted with its
// document, sorted: every file but options.json, the header and footer
// templates, which go under their route names, and the expected text,
// which only the diff feature reads.
func chromiumFiles(dir string, opts fixture.Options) ([]formFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", dir, err)
	}
	var files []formFile
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || name == fixture.OptionsFile || name == opts.Header || name == opts.Footer || name == opts.ExpectedText {
			continue
		}
		files = append(files, formFile{filepath.Join(dir, name), name})
	}
	return files, nil
}

// referenceJob is one source to convert: path is what its fixture points at
// (a source directory, or a fetched document), source how the reference
// manifest names it, options its options.json ("" without one), litho the
// litho-only keys it sets: a source that sets some is not converted, and
// the reference manifest records why (see [referencePlan]). fonts are the
// fixture font directories its options.json names under installedFonts,
// installed in the container that converts it, locale the locale its
// conversion asks for ([fixture.LocaleName]).
type referenceJob struct {
	name, path, options, source string
	litho                       []string
	fonts                       []string
	locale                      string
}

// key returns what tells apart the containers jobs convert in: the fonts
// installed.
func (j referenceJob) key() string {
	return strings.Join(j.fonts, "\n")
}

// sourceDigest returns the SHA-256 a reference records for the source at
// path: an Office source's document, or, for Chromium, every file of the
// source directory but options.json and the expected text its options name
// ([fixture.ExpectedTextName]), by name, since a page draws its
// stylesheets and images too.
func sourceDigest(engine, path string) (string, error) {
	if engine != engineChromium {
		src, err := fixture.LoadOffice(path)
		if err != nil {
			return "", err
		}
		return fileSHA256(src.Document)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return "", err
	}
	expected := expectedTextFile(path)
	h := sha256.New()
	for _, e := range entries {
		if e.IsDir() || e.Name() == fixture.OptionsFile || e.Name() == expected {
			continue
		}
		sum, err := fileSHA256(filepath.Join(path, e.Name()))
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\x00%s\n", e.Name(), sum)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// expectedTextFile returns the file the options of the source directory dir
// name under [fixture.ExpectedTextName], "" when they name none or do not
// load, which the source's load then reports.
func expectedTextFile(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, fixture.OptionsFile)) //nolint:gosec // a committed source's options
	if err != nil {
		return ""
	}
	opts, err := fixture.ParseOptions(data)
	if err != nil {
		return ""
	}
	return opts.ExpectedText
}

// referenceNeutral are the keys of an options file no reference depends
// on: the expected text and the dead-end mark, which the rig alone reads
// ([fixture.ExpectedTextName], [fixture.DeadEndName]), and the derived
// descriptions and the comments, which draw nothing
// ([fixture.DerivedAltTextName], [fixture.CommentsName]).
var referenceNeutral = []string{fixture.ExpectedTextName, fixture.DeadEndName, fixture.DerivedAltTextName, fixture.CommentsName}

// optionsDigest returns the SHA-256 a reference records for the options
// file at path: the file's own, or, for one that names a key no reference
// depends on ([referenceNeutral]), the digest of its other keys as compact
// JSON with sorted keys, "" when it holds no other, as for a source
// without options.
func optionsDigest(path string) (string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // a committed source's options
	if err != nil {
		return "", err
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return fileDigest(path)
	}
	neutral := false
	for _, k := range referenceNeutral {
		if _, ok := fields[k]; ok {
			neutral = true
			delete(fields, k)
		}
	}
	if !neutral {
		return fileDigest(path)
	}
	if len(fields) == 0 {
		return "", nil
	}
	rest, err := json.Marshal(fields)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(rest)
	return hex.EncodeToString(sum[:]), nil
}

// convert posts one source to the route of engine and returns the status
// and body. A job that names a locale posts it as the LibreOffice route's
// locale field.
//
// # Corpus evidence
//
//   - probe, csv: gotenberg/gotenberg:9.10.3 posted locale=de-DE prints
//     "1.250" and 13.01.2026 of a CSV file as 1250 and 13.01.26, Calc's
//     de-DE reading; without the field as 1.25 and the file's text, also
//     when the container runs with LC_ALL=de-DE.
func (g *gotenberg) convert(ctx context.Context, engine string, j referenceJob) (int, []byte, error) {
	opts, err := readOptionFields(j.options)
	if err != nil {
		return 0, nil, err
	}
	if engine != engineChromium {
		src, err := fixture.LoadOffice(j.path)
		if err != nil {
			return 0, nil, err
		}
		fields := slices.Clone(libreOfficeDefaults)
		for _, k := range fixture.OfficeOptionNames {
			if raw, ok := opts[k]; ok {
				if v := formValue(raw); v != "" {
					fields = append(fields, [2]string{k, v})
				}
			}
		}
		if raw, ok := opts[fixture.NotesName]; ok {
			fields = append(fields, fixture.NotesFields(formValue(raw))...)
		}
		if j.locale != "" {
			fields = append(fields, [2]string{fixture.LocaleName, j.locale})
		}
		return g.post(ctx, "/forms/libreoffice/convert", []formFile{{src.Document, filepath.Base(src.Document)}}, fields)
	}
	src, err := fixture.Load(j.path)
	if err != nil {
		return 0, nil, err
	}
	files, err := chromiumFiles(j.path, src.Options)
	if err != nil {
		return 0, nil, err
	}
	route := "html"
	if src.Format == fixture.FormatMarkdown {
		route = "markdown"
	}
	if src.Format == fixture.FormatMarkdown && !src.MarkdownPage {
		wrap, err := os.MkdirTemp("", "litho-markdown-")
		if err != nil {
			return 0, nil, err
		}
		defer os.RemoveAll(wrap)
		index := filepath.Join(wrap, "index.html")
		if err := os.WriteFile(index, []byte(fixture.MarkdownWrapper), 0o600); err != nil {
			return 0, nil, err
		}
		files = append(files, formFile{index, fixture.HTMLDocument})
	}
	if src.Options.Header != "" {
		files = append(files, formFile{filepath.Join(j.path, src.Options.Header), "header.html"})
	}
	if src.Options.Footer != "" {
		files = append(files, formFile{filepath.Join(j.path, src.Options.Footer), "footer.html"})
	}
	fields := make([][2]string, 0, len(chromiumDefaults)+len(chromiumOptional))
	for _, d := range chromiumDefaults {
		v := d[1]
		if raw, ok := opts[d[0]]; ok {
			v = formValue(raw)
		}
		fields = append(fields, [2]string{d[0], v})
	}
	for _, k := range chromiumOptional {
		if raw, ok := opts[k]; ok {
			if v := formValue(raw); v != "" {
				fields = append(fields, [2]string{k, v})
			}
		}
	}
	return g.post(ctx, "/forms/chromium/convert/"+route, files, fields)
}

// buildReferences converts each source of a corpus with the route its
// manifest names, through the converter open starts, and writes the PDF to <name>.pdf of the corpus's reference directory
// in its testdata: the committed sources/<name>/ directories (an Office
// document or an html page, and an optional options.json each), the
// documents a build corpus zips, and the documents the corpus's
// documents.json lists, fetched by corpus fetch, each named by its ID with
// "/" written "__". A key options.json leaves out keeps the route's default.
//
// The reference directory's manifest.json records, per reference, the image
// (or [microsoftRenderer], with the day it was built),
// the pin the fetched documents come from and its value, and the SHA-256 of
// the source (see [sourceDigest]), of its options.json and of the PDF, so
// corpus run refuses a reference built from another pin or from a source
// that changed since. A source the route refuses is recorded under "failed"
// with the route's answer, and gets no reference. So is a source that sets
// litho's own options and names no reference_of, without being converted:
// no engine takes those options, so its reference would print another
// document (see [referencePlan]). open is called only when a source is to
// be converted, so a run that records only such sources needs no container
// and no sign-in, and once for each set of installed fixture fonts the
// sources to convert name: a source converts with exactly the fonts it
// names, and its record holds their digest (see [installedFontsDigest]).
func buildReferences(ctx context.Context, open func(ctx context.Context, fonts []string) (referenceConverter, error), m *Manifest, pins *resolvedPins, only []string) error {
	if isBuildCorpus(m) || hasFlatPapers(m) {
		if err := buildCorpus(ctx, m); err != nil {
			return err
		}
	}
	jobs, err := referenceJobs(m, only)
	if err != nil {
		return err
	}
	if len(jobs) == 0 {
		if len(only) > 0 {
			fmt.Printf("  %s: none of the fixtures is a source here\n", m.Name)
			return nil
		}
		return fmt.Errorf("no source under %s", m.SourceDir())
	}
	engine := m.References.Engine
	sourcePin, sourceValue := m.References.SourcePin, ""
	if sourcePin != "" {
		if sourceValue = pins.Values[sourcePin]; sourceValue == "" {
			return fmt.Errorf("%s is not pinned", sourcePin)
		}
	}
	var (
		convs   = map[string]referenceConverter{}
		version string
		builder = referenceBuilder(engine, pins.Values)
	)
	for _, j := range jobs {
		key := j.key()
		if _, ok := convs[key]; ok || len(j.litho) > 0 {
			continue
		}
		conv, err := open(ctx, j.fonts)
		if err != nil {
			return err
		}
		if len(convs) == 0 {
			version, builder = conv.version(ctx, engine), conv.builder()
		}
		convs[key] = conv
	}
	builtAt := ""
	if engine == engineMicrosoft {
		builtAt = time.Now().UTC().Format(time.DateOnly)
	}
	out := filepath.Join(m.TestdataRoot(), filepath.FromSlash(m.References.Dir))
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}

	var (
		mu     sync.Mutex
		ok     = map[string]referenceRecord{}
		failed = map[string]referenceFailure{}
	)
	runErr := forEach(ctx, len(jobs), referenceJobsAtOnce, func(i int) error {
		j := jobs[i]
		srcSum, err := sourceDigest(engine, j.path)
		if err != nil {
			return err
		}
		optSum := ""
		if j.options != "" {
			if optSum, err = optionsDigest(j.options); err != nil {
				return err
			}
		}
		fontsSum, err := installedFontsDigest(j.fonts)
		if err != nil {
			return err
		}
		if len(j.litho) > 0 {
			mu.Lock()
			defer mu.Unlock()
			_ = os.Remove(filepath.Join(out, j.name+".pdf")) //nolint:errcheck // a reference built before the source set the options goes; there may be none
			failed[j.name] = referenceFailure{
				Source: j.source, SourceSHA256: srcSum, OptionsSHA256: optSum, Image: builder, Status: "0",
				Answer:       fmt.Sprintf("sets litho's own %s, which no reference engine takes, and names no reference_of", strings.Join(j.litho, ", ")),
				LithoOptions: j.litho,
			}
			fmt.Printf("  %s: %s sets litho's own %s: no reference\n", m.Name, j.name, strings.Join(j.litho, ", "))
			return nil
		}
		status, body, err := convs[j.key()].convert(ctx, engine, j)
		switch {
		case errors.Is(err, errMSGraphSignIn):
			return err
		case err != nil:
			status, body = 0, []byte(err.Error())
		}
		mu.Lock()
		defer mu.Unlock()
		if status == http.StatusOK && bytes.HasPrefix(body, []byte("%PDF-")) {
			if err := writeFileAtomic(filepath.Join(out, j.name+".pdf"), body); err != nil {
				return err
			}
			sum := sha256.Sum256(body)
			ok[j.name] = referenceRecord{
				Source: j.source, SourceSHA256: srcSum, OptionsSHA256: optSum, FontsSHA256: fontsSum, PDFSHA256: hex.EncodeToString(sum[:]),
				Image: builder, SourcePin: sourcePin, SourcePinValue: sourceValue, BuiltAt: builtAt,
			}
			fmt.Printf("  %s: references/%s.pdf (%d bytes)\n", m.Name, j.name, len(body))
			return nil
		}
		_ = os.Remove(filepath.Join(out, j.name+".pdf")) //nolint:errcheck // a refused source may have had no reference
		answer := bytes.ReplaceAll(body[:min(len(body), maxReferenceAnswer)], []byte{0}, nil)
		failed[j.name] = referenceFailure{
			Source: j.source, SourceSHA256: srcSum, OptionsSHA256: optSum, FontsSHA256: fontsSum, Image: builder,
			Status: strconv.Itoa(status), Answer: string(answer),
		}
		if status == 0 {
			// No answer came back: the source was never sent, or the
			// request failed. The cause says which.
			fmt.Fprintf(os.Stderr, "  %s: %s has no reference from %s: %s\n", m.Name, j.name, builder, answer)
			return nil
		}
		fmt.Fprintf(os.Stderr, "  %s: %s refused by %s (HTTP %d)\n", m.Name, j.name, builder, status)
		return nil
	})
	// A sign-in that ran out stops the run: what it built is kept, so the
	// next run, with a new token, builds the rest.
	signIn := errors.Is(runErr, errMSGraphSignIn)
	if runErr != nil && !signIn {
		return runErr
	}

	man := referenceManifest{Format: 1, Image: builder, LibreOffice: version, References: ok, Failed: failed}
	path := filepath.Join(out, referenceManifestName)
	if len(only) > 0 || signIn {
		// A run of some sources keeps the entries of the others.
		if data, err := os.ReadFile(path); err == nil { //nolint:gosec // the manifest this command writes
			var old referenceManifest
			if err := json.Unmarshal(data, &old); err != nil {
				return fmt.Errorf("decode %s: %w", path, err)
			}
			for n, r := range old.References {
				if _, built := ok[n]; !built && !hasKey(failed, n) {
					man.References[n] = r
				}
			}
			for n, f := range old.Failed {
				if _, built := ok[n]; !built && !hasKey(failed, n) {
					man.Failed[n] = f
				}
			}
			if len(convs) == 0 {
				// No source was converted: the version is the last run's.
				man.LibreOffice = old.LibreOffice
			}
		}
	}
	data, err := json.MarshalIndent(man, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFileAtomic(path, append(data, '\n')); err != nil {
		return err
	}
	lithoOnly := 0
	for _, f := range failed {
		if len(f.LithoOptions) > 0 {
			lithoOnly++
		}
	}
	fmt.Printf("  %s: %d references built, %d refused, %d left to litho's own options, with %s\n", m.Name, len(ok), len(failed)-lithoOnly, lithoOnly, builder)
	if signIn {
		// The run stops here, whatever it kept: the operator must learn
		// that the other sources have no reference.
		return fmt.Errorf("%w: %d of %d references built, the others not; sign in again and run the command anew", runErr, len(ok), len(jobs))
	}
	return nil
}

// referenceJobs lists the sources of a corpus with references, the ones
// only names when set: its committed sources/ directories, the documents a
// build corpus zips, the paper documents a corpus builds from its sources
// and the documents its list names. A source whose
// options.json borrows another fixture's reference gets none; one that sets
// litho's own options carries them, and is recorded, not converted.
func referenceJobs(m *Manifest, only []string) ([]referenceJob, error) {
	var jobs []referenceJob
	if isBuildCorpus(m) {
		built, err := builtReferenceJobs(m, only)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", m.Name, err)
		}
		jobs = append(jobs, built...)
	}
	sources := filepath.Join(m.SourceDir(), "sources")
	entries, err := os.ReadDir(sources)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || (len(only) > 0 && !slices.Contains(only, name)) {
			continue
		}
		dir := filepath.Join(sources, name)
		borrows, litho, fonts, locale := sourceReference(dir)
		if borrows {
			continue
		}
		jobs = append(jobs, referenceJob{name, dir, optionsPath(dir), "sources/" + name, litho, fonts, locale})
	}
	jobs = append(jobs, flatPaperReferenceJobs(m, only)...)
	if m.Inputs == nil || m.Inputs.List == "" {
		sort.Slice(jobs, func(i, j int) bool { return jobs[i].name < jobs[j].name })
		return jobs, nil
	}
	docs, err := readDocumentList(filepath.Join(m.SourceDir(), filepath.FromSlash(m.Inputs.List)))
	if err != nil {
		return nil, err
	}
	fetched := filepath.Join(m.TestdataRoot(), filepath.FromSlash(m.Inputs.ListRoot))
	for _, d := range docs {
		name := strings.ReplaceAll(d.ID, "/", "__")
		if len(only) > 0 && !slices.Contains(only, name) {
			continue
		}
		doc := filepath.Join(fetched, filepath.FromSlash(d.ID))
		if _, err := os.Stat(doc); err != nil {
			return nil, fmt.Errorf("%s is missing: run make corpus-fetch CORPUS=%s", doc, m.Name)
		}
		jobs = append(jobs, referenceJob{name, doc, "", d.ID, nil, nil, ""})
	}
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].name < jobs[j].name })
	return jobs, nil
}

// optionsPath returns the options.json of a source directory, "" when it
// has none.
func optionsPath(dir string) string {
	p := filepath.Join(dir, fixture.OptionsFile)
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

// builder is the image each reference records.
func (g *gotenberg) builder() string { return g.image }

// version is the image's LibreOffice version for a LibreOffice reference.
func (g *gotenberg) version(ctx context.Context, engine string) string {
	if engine == engineLibreOffice {
		return gotenbergLibreOfficeVersion(ctx, g.image)
	}
	return ""
}

// gotenbergLibreOfficeVersion is what the image's soffice reports, or "".
func gotenbergLibreOfficeVersion(ctx context.Context, image string) string {
	out, err := exec.CommandContext(ctx, "docker", "run", "--rm", "--entrypoint", "/usr/lib/libreoffice/program/soffice", image, "--headless", "--version").Output() //nolint:gosec // the pinned image
	if err != nil {
		return ""
	}
	first, _, _ := strings.Cut(string(out), "\n")
	return strings.TrimSpace(first)
}

func hasKey[V any](m map[string]V, k string) bool {
	_, ok := m[k]
	return ok
}

// builtReferenceJobs lists the documents a build corpus zips from its
// parts and its paper documents (see [paperDocs]), the ones only names when
// set: its hostile documents have no reference.
func builtReferenceJobs(m *Manifest, only []string) ([]referenceJob, error) {
	names, err := partsNames(m)
	if err != nil {
		return nil, err
	}
	names = append(names, paperDocNames(m.Name)...)
	var jobs []referenceJob
	for _, name := range names {
		if len(only) > 0 && !slices.Contains(only, name) {
			continue
		}
		dir := filepath.Join(buildOut(m), name)
		if _, err := fixture.LoadOffice(dir); err != nil {
			return nil, fmt.Errorf("%w (run make corpus-build CORPUS=%s)", err, m.Name)
		}
		borrows, litho, fonts, locale := sourceReference(dir)
		if borrows {
			continue
		}
		jobs = append(jobs, referenceJob{name, dir, optionsPath(dir), path.Join(m.Inputs.Build, name), litho, fonts, locale})
	}
	return jobs, nil
}
