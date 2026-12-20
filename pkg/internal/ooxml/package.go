package ooxml

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"sort"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/offcrypto"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// cfbSignature starts a compound file (MS-CFB, 2.2): an encrypted OOXML
// package (MS-OFFCRYPTO, 2.3.4) or a binary Office document.
var cfbSignature = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

// The relationship types the converters follow (ECMA-376 Part 1, 15.2;
// Part 2, 8.3 for the core properties).
const (
	RelOfficeDocument = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument"
	RelCoreProperties = "http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties"
	RelStyles         = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles"
	RelNumbering      = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/numbering"
	RelSettings       = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/settings"
	RelFontTable      = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/fontTable"
	RelTheme          = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/theme"
	RelHeader         = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/header"
	RelFooter         = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/footer"
	RelFootnotes      = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/footnotes"
	RelEndnotes       = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/endnotes"
	RelImage          = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/image"
	RelHyperlink      = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink"
	RelComments       = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/comments"
	// RelCommentsExtended names Word's part of the threads and resolution
	// of a document's comments ([MS-DOCX] 2.3.3).
	RelCommentsExtended = "http://schemas.microsoft.com/office/2011/relationships/commentsExtended"
)

// strictRelPrefix and transitionalRelPrefix are the relationship type
// prefixes of ISO/IEC 29500 Strict and Transitional (ISO/IEC 29500-1,
// Annex A).
const (
	strictRelPrefix       = "http://purl.oclc.org/ooxml/officeDocument/relationships/"
	transitionalRelPrefix = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
)

// Package is an opened OPC package (ECMA-376 Part 2). See the package
// documentation for its caps and concurrency contract.
type Package struct {
	// entries maps a part name, lower-cased without its leading slash
	// (part names compare case-insensitively, ECMA-376 Part 2, 9.1.1.1.2),
	// to its zip entry.
	entries   map[string]*zip.File
	defaults  map[string]string
	overrides map[string]string
	rels      map[string][]Relationship
	// spent counts what the package's reads take, shared with the
	// packages opened from its parts ([Package.OpenPart]).
	spent *spent
}

// spent counts the uncompressed bytes a package and the packages nested
// in its parts read, against office.MaxPackageBytes, and the XML elements
// they parse, against [MaxElements].
type spent struct {
	read     int64
	elements int
}

// Relationship is one relationship of a package or a part (ECMA-376
// Part 2, 9.3).
type Relationship struct {
	// ID is the relationship's Id, Type its type, Strict ones in their
	// Transitional name.
	ID   string
	Type string
	// Target is the target part's name, absolute and without its leading
	// slash, or the URI as written for an external target.
	Target string
	// External marks a target outside the package (TargetMode External).
	External bool
	// Fragment is what an internal target names after its #, "" for
	// none: a place in a part rather than the part, as a hyperlink to a
	// place in a workbook names it (Target="#Sheet2!A1").
	Fragment string
}

// Open opens the package data holds. It fails with office.ErrEncrypted
// for a compound file, an encrypted package that needs a password first,
// with office.ErrMalformed for anything else that is not a zip archive,
// names one part twice or holds no content types, and with limits.ErrInputTooLarge past
// office.MaxPackageEntries. The content types are parsed under ctx and its
// memory budget.
func Open(ctx context.Context, data []byte) (*Package, error) {
	return open(ctx, office.NewSource(data), &spent{}, 0)
}

// OpenSource opens the package src holds, as [Open] opens data, reading
// a zip package where it lies: in memory or in its temp file. A compound
// file is read whole and decrypted with password first (MS-OFFCRYPTO,
// 2.3.4.4), failing as offcrypto.OpenOOXML fails. maxParsed caps the
// compressed bytes of the parts a conversion parses
// (office.CheckParsedBytes), zero for no cap.
func OpenSource(ctx context.Context, src *office.Source, password string, maxParsed int64) (*Package, error) {
	if offcrypto.IsZip(src.Head(4)) {
		return open(ctx, src, &spent{}, maxParsed)
	}
	if err := office.CheckWholeSource(src.Size(), maxParsed); err != nil {
		return nil, err
	}
	data, err := src.Bytes(ctx)
	if err != nil {
		return nil, err
	}
	if data, err = offcrypto.OpenOOXML(ctx, data, password); err != nil {
		return nil, err
	}
	return open(ctx, office.NewSource(data), &spent{}, maxParsed)
}

// OpenPart opens the package held in the part name of p, as [Open] opens
// data: the bytes it inflates and the elements it parses, and those of
// the packages opened from its own parts, count against p's
// office.MaxPackageBytes and [MaxElements], reading the part included. It
// fails as [Package.Read] fails on the part, then as [Open] fails.
func (p *Package) OpenPart(ctx context.Context, name string) (*Package, error) {
	data, err := p.Read(name)
	if err != nil {
		return nil, err
	}
	return open(ctx, office.NewSource(data), p.spent, 0)
}

// open is [Open] of src counting its reads in s, its parsed parts held
// to maxParsed compressed bytes.
func open(ctx context.Context, src *office.Source, s *spent, maxParsed int64) (*Package, error) {
	if bytes.HasPrefix(src.Head(len(cfbSignature)), cfbSignature) {
		return nil, fmt.Errorf("%w: a compound file, not a zip package", office.ErrEncrypted)
	}
	zr, err := zip.NewReader(src, src.Size())
	if err != nil {
		return nil, fmt.Errorf("%w: not a zip package: %w", office.ErrMalformed, err)
	}
	if len(zr.File) > office.MaxPackageEntries {
		return nil, fmt.Errorf("%w: %d zip entries, more than %d", limits.ErrInputTooLarge, len(zr.File), office.MaxPackageEntries)
	}
	if err := office.CheckParsedBytes(zr.File, maxParsed); err != nil {
		return nil, err
	}
	p := &Package{
		entries:   make(map[string]*zip.File, len(zr.File)),
		defaults:  map[string]string{},
		overrides: map[string]string{},
		rels:      map[string][]Relationship{},
		spent:     s,
	}
	for _, f := range zr.File {
		name := partKey(f.Name)
		if name == "" || strings.HasSuffix(name, "/") {
			continue
		}
		if _, dup := p.entries[name]; dup {
			// ECMA-376 Part 2, 9.1.1.1.2 (M1.12): a package holds no two
			// equivalent part names, and no reader recognises one that
			// does. Zip readers pick the first entry or the last, so two
			// readers would print two documents: the package is refused.
			return nil, fmt.Errorf("%w: two zip entries name the part %s", office.ErrMalformed, warn.Shown(f.Name))
		}
		p.entries[name] = f
	}
	if err := p.readContentTypes(ctx); err != nil {
		return nil, err
	}
	return p, nil
}

// partKey normalises a part name or zip entry name into a map key.
func partKey(name string) string {
	name = strings.ReplaceAll(name, `\`, "/")
	return strings.ToLower(strings.TrimPrefix(name, "/"))
}

// entry returns the zip entry of a part name, trying the name as written
// then percent-decoded (part names are URIs, ECMA-376 Part 2, 9.1.1).
func (p *Package) entry(name string) *zip.File {
	if f := p.entries[partKey(name)]; f != nil {
		return f
	}
	if u, err := url.PathUnescape(name); err == nil {
		return p.entries[partKey(u)]
	}
	return nil
}

// Has reports whether the package holds the part name.
func (p *Package) Has(name string) bool { return p.entry(name) != nil }

// Read returns the bytes of the part name. It fails with [ErrNoPart] for a
// part the package does not hold, with limits.ErrInputTooLarge past
// office.DefaultMaxEntryBytes or the package's office.MaxPackageBytes, and with
// office.ErrMalformed for an entry that does not inflate.
func (p *Package) Read(name string) ([]byte, error) {
	rc, err := p.open(name)
	if err != nil {
		return nil, err
	}
	defer rc.Close() //nolint:errcheck // a read-only zip entry has nothing to flush
	data, err := io.ReadAll(rc)
	if err != nil {
		return nil, err // partReader's errors name the part already
	}
	return data, nil
}

// open opens the part name for reading as it inflates: the reader fails
// with limits.ErrInputTooLarge once the part passes its cap
// (office.DefaultMaxEntryBytes under the inflate ratio) or the bytes the package has
// left of office.MaxPackageBytes, and with office.ErrMalformed for an entry
// that does not inflate. A declared size past the part's cap is refused
// before anything is inflated.
func (p *Package) open(name string) (io.ReadCloser, error) {
	f := p.entry(name)
	if f == nil {
		return nil, fmt.Errorf("%w: %s", ErrNoPart, warn.Shown(name))
	}
	partCap := office.InflateLimit(f.CompressedSize64, office.DefaultMaxEntryBytes)
	if f.UncompressedSize64 > uint64(partCap) { //nolint:gosec // partCap is positive: at least the inflate floor
		return nil, fmt.Errorf("%w: part %s is larger than %d bytes", limits.ErrInputTooLarge, warn.Shown(name), partCap)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: opening part %s: %w", office.ErrMalformed, name, err)
	}
	return &partReader{rc: rc, p: p, name: name, limit: min(partCap, office.MaxPackageBytes-p.spent.read)}, nil
}

// partReader reads a part as it inflates, counting its bytes against the
// package's office.MaxPackageBytes and failing one byte past limit, whatever
// the entry's header declares.
type partReader struct {
	rc    io.ReadCloser
	p     *Package
	name  string
	limit int64
	n     int64
}

func (r *partReader) Read(b []byte) (int, error) {
	if r.n > r.limit {
		return 0, fmt.Errorf("%w: part %s exceeds the package's byte budget", limits.ErrInputTooLarge, warn.Shown(r.name))
	}
	if room := r.limit + 1 - r.n; int64(len(b)) > room {
		b = b[:room]
	}
	n, err := r.rc.Read(b)
	r.n += int64(n)
	r.p.spent.read += int64(n)
	if r.n > r.limit {
		return n, fmt.Errorf("%w: part %s exceeds the package's byte budget", limits.ErrInputTooLarge, warn.Shown(r.name))
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return n, fmt.Errorf("%w: reading part %s: %w", office.ErrMalformed, r.name, err)
	}
	return n, err // io.EOF ends the part and must stay unwrapped
}

func (r *partReader) Close() error { return r.rc.Close() }

// ContentType returns the content type of the part name: its Override,
// else the Default of its extension, "" for none (ECMA-376 Part 2, 10.1.2).
func (p *Package) ContentType(name string) string {
	key := "/" + partKey(name)
	if ct, ok := p.overrides[key]; ok {
		return ct
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(key), "."))
	return p.defaults[ext]
}

// readContentTypes reads [Content_Types].xml (ECMA-376 Part 2, 10.1.2).
func (p *Package) readContentTypes(ctx context.Context) error {
	if !p.Has("[Content_Types].xml") {
		return fmt.Errorf("%w: no [Content_Types].xml", office.ErrMalformed)
	}
	root, err := p.ParseXML(ctx, "[Content_Types].xml", nil)
	if err != nil {
		return err
	}
	for _, c := range root.Children {
		switch c.Local {
		case "Default":
			if ext, ok := c.Attr("Extension"); ok {
				p.defaults[strings.ToLower(ext)] = attrOr(c, "ContentType")
			}
		case "Override":
			if name, ok := c.Attr("PartName"); ok {
				p.overrides["/"+partKey(name)] = attrOr(c, "ContentType")
			}
		}
	}
	return nil
}

// Relationships returns the relationships of the part source, or of the
// package for source "" (ECMA-376 Part 2, 9.3.2: the part's relationships
// part sits in a _rels folder beside it), in document order; none when
// the relationships part is missing. Internal targets are resolved
// against source. The relationships part is parsed under ctx and its
// memory budget, once: later calls return the cached list.
func (p *Package) Relationships(ctx context.Context, source string) ([]Relationship, error) {
	key := partKey(source)
	if rels, ok := p.rels[key]; ok {
		return rels, nil
	}
	dir, file := path.Split(key)
	relsName := dir + "_rels/" + file + ".rels"
	if !p.Has(relsName) {
		p.rels[key] = nil
		return nil, nil
	}
	root, err := p.ParseXML(ctx, relsName, nil)
	if err != nil {
		return nil, err
	}
	var rels []Relationship
	for _, c := range root.Children {
		if c.Local != "Relationship" {
			continue
		}
		r := Relationship{ID: attrOr(c, "Id"), Type: normalizeRelType(attrOr(c, "Type")), Target: attrOr(c, "Target")}
		if strings.EqualFold(attrOr(c, "TargetMode"), "External") {
			r.External = true
		} else {
			if _, frag, ok := strings.Cut(r.Target, "#"); ok {
				r.Fragment = frag
			}
			r.Target = ResolveTarget(source, r.Target)
		}
		rels = append(rels, r)
	}
	p.rels[key] = rels
	return rels, nil
}

// normalizeRelType maps a Strict relationship type to its Transitional
// name.
func normalizeRelType(t string) string {
	if rest, ok := strings.CutPrefix(t, strictRelPrefix); ok {
		return transitionalRelPrefix + rest
	}
	if t == "http://purl.oclc.org/ooxml/officeDocument/relationships/metadata/core-properties" {
		return RelCoreProperties
	}
	return t
}

// ResolveTarget resolves the internal relationship target against the
// part source (ECMA-376 Part 2, 9.3.3.1: a relative reference resolves
// against the source part's URI), returning a part name without its
// leading slash.
func ResolveTarget(source, target string) string {
	target = strings.ReplaceAll(target, `\`, "/")
	if i := strings.IndexAny(target, "#?"); i >= 0 {
		target = target[:i]
	}
	var joined string
	if strings.HasPrefix(target, "/") {
		joined = target
	} else {
		joined = path.Join("/"+path.Dir(strings.TrimPrefix(source, "/")), target)
	}
	return strings.TrimPrefix(path.Clean(joined), "/")
}

// RelationshipByID returns the relationship of source with the id, false
// when there is none.
func (p *Package) RelationshipByID(ctx context.Context, source, id string) (Relationship, bool) {
	rels, err := p.Relationships(ctx, source)
	if err != nil {
		return Relationship{}, false
	}
	for _, r := range rels {
		if r.ID == id {
			return r, true
		}
	}
	return Relationship{}, false
}

// RelatedPart returns the target of source's first internal relationship
// of type relType that the package holds, "" for none.
func (p *Package) RelatedPart(ctx context.Context, source, relType string) string {
	rels, err := p.Relationships(ctx, source)
	if err != nil {
		return ""
	}
	for _, r := range rels {
		if r.Type == relType && !r.External && p.Has(r.Target) {
			return r.Target
		}
	}
	return ""
}

// MainPart returns the package's main part, the target of its
// officeDocument relationship (ECMA-376 Part 1, 11.3.10), and fails with
// office.ErrMalformed when there is none.
func (p *Package) MainPart(ctx context.Context) (string, error) {
	rels, err := p.Relationships(ctx, "")
	if err != nil {
		return "", err
	}
	for _, r := range rels {
		if r.Type == RelOfficeDocument && !r.External {
			if !p.Has(r.Target) {
				return "", fmt.Errorf("%w: main part %s missing", office.ErrMalformed, warn.Shown(r.Target))
			}
			return r.Target, nil
		}
	}
	return "", fmt.Errorf("%w: no officeDocument relationship", office.ErrMalformed)
}

// Parts returns the names of the parts, sorted.
func (p *Package) Parts() []string {
	out := make([]string, 0, len(p.entries))
	for _, f := range p.entries {
		out = append(out, strings.TrimPrefix(strings.ReplaceAll(f.Name, `\`, "/"), "/"))
	}
	sort.Strings(out)
	return out
}

// IsMissing reports an error of [Package.Read] or [Package.ParseXML] for a
// part the package does not hold.
func IsMissing(err error) bool { return errors.Is(err, ErrNoPart) }
