package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// fontPinnedFile records, in a font family's directory, the release it holds:
// its URLs and hashes. A directory whose record matches the pins is left
// alone.
const fontPinnedFile = ".pinned"

// maxFontFiles bounds the files one font archive may unpack. Anti-DoS guard,
// not a property of any release: the largest pinned archive holds a few
// hundred files.
const maxFontFiles = 10000

// fontDownload is one file of a release, fetched whole: a font or a licence.
// An empty sha256 pin leaves the file unchecked (a licence the release does
// not hash).
type fontDownload struct {
	url, shaPin, name string
}

// fontRelease is one fixture font family at its pinned release: the
// directory it installs under the fonts directory, what it is fetched from,
// and how the faces and the licence come out of it.
type fontRelease struct {
	dir   string
	stamp string
	files []fontDownload
	// archive, when set, is fetched and unpacked by unpack instead.
	archive *fontArchive
	// packages are Microsoft self-extracting packages, each kept whole and
	// its listed members installed beside it.
	packages []fontPackage
	// plainAgent sends Go's default User-Agent in place of
	// [fetchUserAgent]: the release's host needs no client name.
	plainAgent bool
}

// fontArchive is a release archive, of which every TrueType and OpenType
// face, collection and LICENSE file is kept, each installed by its base
// name.
type fontArchive struct {
	url, sha256, shaPin string
	// kind is "tar.gz", "tar.bz2" or "zip".
	kind string
	// members, when set, are the paths in the archive kept in place of the
	// faces and the licence, each installed by its base name: the archive
	// must hold every one.
	members []string
}

// fontPackage is a self-extracting program holding a Microsoft cabinet
// ([extractCabinet]), fetched whole: the package is installed as it is, and
// each member it lists is taken out of the cabinet and checked against its
// pin.
type fontPackage struct {
	fontDownload
	members []fontMember
}

// fontMember is one file of a package's cabinet, installed by its name in
// the cabinet.
type fontMember struct {
	name, shaPin string
}

// fontReleases lists the font releases versions.env pins (see the comments
// there for what each draws): the faces the litho/text builder converts
// with, the WeasyPrint test font, the variable families a converter
// fixture installs by name (installedFonts in its options.json), and the
// core fonts and the free equivalents the formats Microsoft Office judges
// convert with. The converter features draw with the Gotenberg image's fonts
// otherwise (see [fetchImageFonts]).
func fontReleases(pins map[string]string) ([]fontRelease, error) {
	var missing []string
	pin := func(k string) string {
		v := pins[k]
		if v == "" {
			missing = append(missing, k)
		}
		return v
	}
	archive := func(dir, key, kind string, members ...string) fontRelease {
		a := &fontArchive{url: pin(key + "_URL"), sha256: pin(key + "_SHA256"), shaPin: key + "_SHA256", kind: kind, members: members}
		return fontRelease{dir: dir, stamp: a.url + " " + a.sha256, archive: a}
	}
	noto := pin("NOTO_CJK_SANS_VERSION")
	base := "https://github.com/notofonts/noto-cjk/raw/Sans" + noto
	cjk := fontRelease{dir: "noto-cjk-sans-" + noto, stamp: base}
	for _, region := range []string{"JP", "KR", "SC", "TC"} {
		key := "NOTO_SANS_" + region + "_SHA256"
		cjk.stamp += " " + pin(key)
		file := "NotoSans" + region + "-Regular.otf"
		cjk.files = append(cjk.files, fontDownload{url: base + "/Sans/SubsetOTF/" + region + "/" + file, shaPin: key, name: file})
	}
	cjk.files = append(cjk.files, fontDownload{url: base + "/LICENSE", name: "LICENSE"})
	otcURL := base + "/Sans/OTC/NotoSansCJK-Regular.ttc"
	otc := fontRelease{
		dir:   "noto-cjk-sans-otc-" + noto,
		stamp: otcURL + " " + pin("NOTO_SANS_CJK_OTC_SHA256"),
		files: []fontDownload{
			{url: otcURL, shaPin: "NOTO_SANS_CJK_OTC_SHA256", name: "NotoSansCJK-Regular.ttc"},
			{url: base + "/LICENSE", name: "LICENSE"},
		},
	}
	// The weasyprint corpus's test font, read from the release tag its
	// fixtures come from; the directory keeps no version, the draw feature
	// reads it by name.
	weasyURL := "https://raw.githubusercontent.com/Kozea/WeasyPrint/v" + pin("WEASYPRINT_VERSION") + "/tests/resources/weasyprint.otf"
	weasy := fontRelease{
		dir:   "weasyprint",
		stamp: weasyURL + " " + pin("WEASYPRINT_FONT_SHA256"),
		files: []fontDownload{{url: weasyURL, shaPin: "WEASYPRINT_FONT_SHA256", name: "weasyprint.otf"}},
	}
	// The variable families, each read from its repository at a pinned
	// commit, the licence hash-checked with the faces. The directories keep
	// no version: an options.json names them.
	roboto := githubRaw + "google/fonts/" + pin("ROBOTO_FLEX_COMMIT") + "/ofl/robotoflex/"
	sourceSans := githubRaw + "adobe-fonts/source-sans/" + pin("SOURCE_SANS_3_COMMIT") + "/"
	variable := []fontRelease{
		pinnedFiles("roboto-flex",
			fontDownload{roboto + "RobotoFlex%5BGRAD,XOPQ,XTRA,YOPQ,YTAS,YTDE,YTFI,YTLC,YTUC,opsz,slnt,wdth,wght%5D.ttf", "ROBOTO_FLEX_SHA256", "RobotoFlex.ttf"},
			fontDownload{roboto + "OFL.txt", "ROBOTO_FLEX_LICENSE_SHA256", "OFL.txt"}),
		pinnedFiles("source-sans-3",
			fontDownload{sourceSans + "VF/SourceSans3VF-Upright.otf", "SOURCE_SANS_3_SHA256", "SourceSans3VF-Upright.otf"},
			fontDownload{sourceSans + "LICENSE.md", "SOURCE_SANS_3_LICENSE_SHA256", "LICENSE.md"}),
	}
	for i := range variable {
		for _, f := range variable[i].files {
			variable[i].stamp += " " + pin(f.shaPin)
		}
	}
	out := slices.Concat([]fontRelease{
		archive("liberation-"+pin("LIBERATION_FONTS_VERSION"), "LIBERATION_FONTS", "tar.gz"),
		archive("dejavu-"+pin("DEJAVU_FONTS_VERSION"), "DEJAVU_FONTS", "tar.bz2"),
		cjk,
		otc,
		weasy,
	}, variable, []fontRelease{coreFontsRelease(pin)}, officeEquivalents(pin, archive))
	if len(missing) > 0 {
		return nil, fmt.Errorf("not pinned: %s", strings.Join(missing, ", "))
	}
	return out, nil
}

// officeEquivalents are the releases of [officeEquivalentDirs], in its
// order: the free faces that carry the advances of Microsoft faces the
// Gotenberg image lacks (Gelasio for Georgia, Selawik for Segoe UI, Comic
// Relief for Comic Sans MS, Wine's Tahoma, IPAMincho for MS Mincho, AR PL
// UMing for SimSun), two families a user may install, Poppins and Work
// Sans, and Batang, Gulim and Dotum, the Korean faces Office draws in,
// under the SIL Open Font License 1.1. pin reads a pin and records the
// missing ones; archive builds an archive release.
func officeEquivalents(pin func(string) string, archive func(dir, key, kind string, members ...string) fontRelease) []fontRelease {
	files := func(dir string, downloads ...fontDownload) fontRelease {
		r := pinnedFiles(dir, downloads...)
		for _, f := range downloads {
			r.stamp += " " + pin(f.shaPin)
		}
		return r
	}
	gelasio := githubRaw + "SorkinType/Gelasio/" + pin("GELASIO_COMMIT") + "/"
	wine := githubRaw + "wine-mirror/wine/" + pin("WINE_COMMIT") + "/"
	googleFonts := githubRaw + "google/fonts/" + pin("GOOGLE_FONTS_COMMIT") + "/ofl/"
	batang := githubRaw + "googlefonts/batang/" + pin("BATANG_COMMIT") + "/"
	gulim := githubRaw + "googlefonts/gulim/" + pin("GULIM_COMMIT") + "/"
	selawik := archive("selawik", "SELAWIK", "zip", "selawk.ttf", "selawkb.ttf", "selawkl.ttf", "selawksb.ttf", "selawksl.ttf")
	selawik.files = []fontDownload{{pin("SELAWIK_LICENSE_URL"), "SELAWIK_LICENSE_SHA256", "LICENSE.txt"}}
	selawik.stamp += " " + pin("SELAWIK_LICENSE_SHA256")
	selawik.plainAgent = true
	comic := "Comic-Relief-v1.300/"
	uming := "ttf-arphic-uming-0.2.20080216.2/"
	return []fontRelease{
		files("gelasio",
			fontDownload{gelasio + "fonts/ttf/Gelasio-Regular.ttf", "GELASIO_REGULAR_SHA256", "Gelasio-Regular.ttf"},
			fontDownload{gelasio + "fonts/ttf/Gelasio-Bold.ttf", "GELASIO_BOLD_SHA256", "Gelasio-Bold.ttf"},
			fontDownload{gelasio + "fonts/ttf/Gelasio-Italic.ttf", "GELASIO_ITALIC_SHA256", "Gelasio-Italic.ttf"},
			fontDownload{gelasio + "fonts/ttf/Gelasio-BoldItalic.ttf", "GELASIO_BOLDITALIC_SHA256", "Gelasio-BoldItalic.ttf"},
			fontDownload{gelasio + "OFL.txt", "GELASIO_LICENSE_SHA256", "OFL.txt"}),
		selawik,
		archive("comic-relief", "COMIC_RELIEF", "zip", comic+"fonts/ttf/ComicRelief-Regular.ttf", comic+"fonts/ttf/ComicRelief-Bold.ttf", comic+"OFL.txt"),
		files("wine-tahoma",
			fontDownload{wine + "fonts/tahoma.ttf", "WINE_TAHOMA_SHA256", "tahoma.ttf"},
			fontDownload{wine + "fonts/tahomabd.ttf", "WINE_TAHOMABD_SHA256", "tahomabd.ttf"},
			fontDownload{wine + "COPYING.LIB", "WINE_LICENSE_SHA256", "COPYING.LIB"}),
		archive("ipamincho", "IPAMINCHO", "tar.gz", "IPAfont00303/ipam.ttf", "IPAfont00303/IPA_Font_License_Agreement_v1.0.txt"),
		archive("arphic-uming", "ARPHIC_UMING", "tar.bz2", uming+"uming.ttc", uming+"license/english/ARPHICPL.TXT"),
		files("poppins",
			fontDownload{googleFonts + "poppins/Poppins-Regular.ttf", "POPPINS_REGULAR_SHA256", "Poppins-Regular.ttf"},
			fontDownload{googleFonts + "poppins/Poppins-Light.ttf", "POPPINS_LIGHT_SHA256", "Poppins-Light.ttf"},
			fontDownload{googleFonts + "poppins/Poppins-Medium.ttf", "POPPINS_MEDIUM_SHA256", "Poppins-Medium.ttf"},
			fontDownload{googleFonts + "poppins/OFL.txt", "POPPINS_LICENSE_SHA256", "OFL.txt"}),
		files("work-sans",
			fontDownload{googleFonts + "worksans/WorkSans%5Bwght%5D.ttf", "WORK_SANS_SHA256", "WorkSans.ttf"},
			fontDownload{googleFonts + "worksans/OFL.txt", "WORK_SANS_LICENSE_SHA256", "OFL.txt"}),
		files("batang-gulim",
			fontDownload{batang + "fonts/ttf/unhinted/batang-Regular.ttf", "BATANG_SHA256", "batang-Regular.ttf"},
			fontDownload{batang + "OFL.txt", "BATANG_LICENSE_SHA256", "OFL-batang.txt"},
			fontDownload{gulim + "fonts/ttf/unhinted/gulim-Regular.ttf", "GULIM_SHA256", "gulim-Regular.ttf"},
			fontDownload{gulim + "fonts/ttf/unhinted/dotum-Regular.ttf", "DOTUM_SHA256", "dotum-Regular.ttf"},
			fontDownload{gulim + "OFL.txt", "GULIM_LICENSE_SHA256", "OFL-gulim.txt"}),
	}
}

// officeEquivalentDirs are the directories of [officeEquivalents], which
// the formats Microsoft Office judges are converted with after the core
// fonts ([sourceFontDirs]): none holds a family the image or the core
// fonts hold, so their order decides nothing.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/em.docx and litho/docx run-effects: Word
//     draws the circle emphasis mark as Batang's ring above, 312.5/1000 em;
//     Batang 2.21 of googlefonts/batang sets it at 312.0. Both print
//     Batang 5.03, whose line (hhea 879, 145 and 152 of 1024) Batang 2.21
//     records.
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/TextRun/test.docx and
//     litho/xlsx intl_cjk: Gulim 2.21 of googlefonts/gulim sets the 35
//     characters the prints draw in Gulim 5.03 (Hangul at 1 em, the space,
//     Latin letters at their own advances, punctuation) within 1/1000 em,
//     and Dotum 2.21 the 24 poi/xlsx spreadsheet/1_NoIden.xlsx draws in
//     Dotum 5.03. No other free face does: Baekmuk Gulim, Dotum and
//     Batang, UnDotum, UnBatang, Nanum Gothic, Barun Gothic and Myeongjo,
//     Noto Sans KR, Noto Sans and Serif CJK KR, Gothic A1, IBM Plex Sans
//     KR and Pretendard set their Latin letters 17 to 93/1000 em apart on
//     average, Gulim 2.21 Dotum's 9 and Dotum 2.21 Gulim's 12; Noto CJK
//     sets Hangul 80 (sans) or 34 (serif)/1000 em narrower.
//   - With batang-gulim installed, the three references drawn in Batang
//     or Gulim alone are judged and pass (scores 0.982, 0.977 and 0.987);
//     intl_cjk and 1_NoIden.xlsx also draw Malgun Gothic, which no free
//     face sets at its advances, and stay unscored.
var officeEquivalentDirs = []string{"gelasio", "selawik", "comic-relief", "wine-tahoma", "ipamincho", "arphic-uming", "poppins", "work-sans", "batang-gulim"}

// coreFontsDir is the directory of the faces of Microsoft's TrueType core
// fonts for the Web that the formats Microsoft Office judges are converted
// with ([sourceFontDirs]): Courier New and Webdings.
const coreFontsDir = "corefonts"

// coreFontsRelease is [coreFontsDir]: the packages courie32.exe and
// webdin32.exe from the corefonts project's downloads, kept whole, with the
// faces of their cabinets and the licence webdin32.exe holds. pin reads a
// pin and records the missing ones.
func coreFontsRelease(pin func(string) string) fontRelease {
	base := pin("COREFONTS_URL")
	r := fontRelease{dir: coreFontsDir, stamp: base, plainAgent: true}
	for _, p := range []fontPackage{
		{fontDownload{base + "courie32.exe", "COREFONTS_COURIER_SHA256", "courie32.exe"}, []fontMember{
			{"cour.ttf", "COREFONTS_COUR_SHA256"},
			{"courbd.ttf", "COREFONTS_COURBD_SHA256"},
			{"courbi.ttf", "COREFONTS_COURBI_SHA256"},
			{"couri.ttf", "COREFONTS_COURI_SHA256"},
		}},
		{fontDownload{base + "webdin32.exe", "COREFONTS_WEBDINGS_SHA256", "webdin32.exe"}, []fontMember{
			{"Webdings.TTF", "COREFONTS_WEBDINGS_TTF_SHA256"},
			{"Licen.TXT", "COREFONTS_LICENSE_SHA256"},
		}},
		{fontDownload{base + "verdan32.exe", "COREFONTS_VERDANA_SHA256", "verdan32.exe"}, []fontMember{
			{"Verdana.TTF", "COREFONTS_VERDANA_TTF_SHA256"},
			{"Verdanab.TTF", "COREFONTS_VERDANAB_SHA256"},
			{"Verdanai.TTF", "COREFONTS_VERDANAI_SHA256"},
			{"Verdanaz.TTF", "COREFONTS_VERDANAZ_SHA256"},
		}},
		{fontDownload{base + "arialb32.exe", "COREFONTS_ARIALBLACK_SHA256", "arialb32.exe"}, []fontMember{
			{"AriBlk.TTF", "COREFONTS_ARIBLK_SHA256"},
		}},
		{fontDownload{base + "trebuc32.exe", "COREFONTS_TREBUCHET_SHA256", "trebuc32.exe"}, []fontMember{
			{"trebuc.ttf", "COREFONTS_TREBUC_SHA256"},
			{"Trebucbd.ttf", "COREFONTS_TREBUCBD_SHA256"},
			{"trebucbi.ttf", "COREFONTS_TREBUCBI_SHA256"},
			{"trebucit.ttf", "COREFONTS_TREBUCIT_SHA256"},
		}},
	} {
		r.stamp += " " + pin(p.shaPin)
		for _, m := range p.members {
			r.stamp += " " + m.name + " " + pin(m.shaPin)
		}
		r.packages = append(r.packages, p)
	}
	return r
}

// pinnedFiles is a release of whole files, each hash-checked, fetched with
// Go's default User-Agent; its stamp starts with the URLs, the caller adds
// the hashes.
func pinnedFiles(dir string, files ...fontDownload) fontRelease {
	r := fontRelease{dir: dir, files: files, plainAgent: true}
	for i, f := range files {
		if i > 0 {
			r.stamp += " "
		}
		r.stamp += f.url
	}
	return r
}

// fetchFonts installs every fixture font release under dir that is not
// there at its pinned release, the releases at once; only, when set, names
// the release directories to install, the others left alone.
func fetchFonts(ctx context.Context, client *http.Client, pins map[string]string, dir string, only []string) error {
	releases, err := fontReleases(pins)
	if err != nil {
		return err
	}
	if len(only) > 0 {
		var known []string
		for _, r := range releases {
			known = append(known, r.dir)
		}
		for _, name := range only {
			if !slices.Contains(known, name) {
				return fmt.Errorf("no font release %q: want one of %s", name, strings.Join(known, ", "))
			}
		}
		releases = slices.DeleteFunc(releases, func(r fontRelease) bool { return !slices.Contains(only, r.dir) })
	}
	errs := make([]error, len(releases))
	var wg sync.WaitGroup
	for i, r := range releases {
		wg.Go(func() {
			errs[i] = installFontRelease(ctx, client, pins, dir, r)
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// installFontRelease installs one release unless its directory records it.
func installFontRelease(ctx context.Context, client *http.Client, pins map[string]string, dir string, r fontRelease) error {
	target := filepath.Join(dir, r.dir)
	if got, err := os.ReadFile(filepath.Join(target, fontPinnedFile)); err == nil && string(got) == r.stamp { //nolint:gosec // the fonts directory's own record
		fmt.Printf("  fonts: %s already at the pinned release\n", r.dir)
		return nil
	}
	if r.plainAgent {
		base := client.Transport
		if base == nil {
			base = http.DefaultTransport
		}
		client = &http.Client{Transport: plainAgentTransport{base}, Timeout: client.Timeout}
	}
	files := make(map[string][]byte)
	for _, f := range r.files {
		data, err := fetchVerified(ctx, client, f.url, pins[f.shaPin], f.shaPin)
		if err != nil {
			return fmt.Errorf("%s: %w", r.dir, err)
		}
		files[f.name] = data
	}
	for _, p := range r.packages {
		if err := unpackPackage(ctx, client, pins, p, files); err != nil {
			return fmt.Errorf("%s: %w", r.dir, err)
		}
	}
	if a := r.archive; a != nil {
		data, err := fetchVerified(ctx, client, a.url, a.sha256, a.shaPin)
		if err != nil {
			return fmt.Errorf("%s: %w", r.dir, err)
		}
		if err := unpackFonts(a, data, files); err != nil {
			return fmt.Errorf("%s: %w", r.dir, err)
		}
	}
	tmp, err := os.MkdirTemp(dir, ".install-*")
	if err != nil {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return fmt.Errorf("create %s: %w", dir, err)
		}
		if tmp, err = os.MkdirTemp(dir, ".install-*"); err != nil {
			return fmt.Errorf("create a staging directory: %w", err)
		}
	}
	defer os.RemoveAll(tmp)
	faces := 0
	for name, data := range files {
		// Readable by every user: corpus references mounts the directory
		// into a container whose user is not the one that fetched it.
		if err := os.WriteFile(filepath.Join(tmp, name), data, 0o644); err != nil { //nolint:gosec // a public font release, read by the Gotenberg container's user
			return fmt.Errorf("%s: write %s: %w", r.dir, name, err)
		}
		if ext := strings.ToLower(path.Ext(name)); ext == ".ttf" || ext == ".otf" || ext == ".ttc" {
			faces++
		}
	}
	if err := os.WriteFile(filepath.Join(tmp, fontPinnedFile), []byte(r.stamp), 0o600); err != nil {
		return fmt.Errorf("%s: %w", r.dir, err)
	}
	if err := os.RemoveAll(target); err != nil {
		return fmt.Errorf("%s: remove the previous release: %w", r.dir, err)
	}
	if err := os.Chmod(tmp, 0o755); err != nil { //nolint:gosec // a public font release, read by the Gotenberg container's user
		return fmt.Errorf("%s: %w", r.dir, err)
	}
	if err := os.Rename(tmp, target); err != nil {
		return fmt.Errorf("%s: %w", r.dir, err)
	}
	fmt.Printf("  fonts: %s installed (%d faces)\n", r.dir, faces)
	return nil
}

// plainAgentTransport sends each request without the User-Agent its caller
// set, so the client sends Go's default, Go-http-client/1.1, and without
// the Referer the client sets on a redirect: SourceForge answers a
// redirected request that carries one with its download page, not the file.
type plainAgentTransport struct {
	base http.RoundTripper
}

func (t plainAgentTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Del("User-Agent")
	req.Header.Del("Referer")
	return t.base.RoundTrip(req)
}

// fetchVerified downloads u and checks it against the hash the pin key
// holds; an empty want leaves it unchecked.
func fetchVerified(ctx context.Context, client *http.Client, u, want, key string) ([]byte, error) {
	var data []byte
	var err error
	for range fetchRetries {
		if data, err = httpGet(ctx, client, u); err == nil || errors.Is(err, errPermanent) || ctx.Err() != nil {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	if want == "" {
		return data, nil
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != want {
		return nil, fmt.Errorf("%w: %s hashes to %s, %s pins %s", errHashMismatch, path.Base(u), got, key, want)
	}
	return data, nil
}

// unpackPackage fetches a package, checked against its pin, and adds it to
// files with the members of its cabinet, each checked against its own.
func unpackPackage(ctx context.Context, client *http.Client, pins map[string]string, p fontPackage, files map[string][]byte) error {
	data, err := fetchVerified(ctx, client, p.url, pins[p.shaPin], p.shaPin)
	if err != nil {
		return err
	}
	members, err := extractCabinet(data)
	if err != nil {
		return fmt.Errorf("%s: %w", p.name, err)
	}
	files[p.name] = data
	for _, m := range p.members {
		b, ok := members[m.name]
		if !ok {
			return fmt.Errorf("%s holds no %s", p.name, m.name)
		}
		sum := sha256.Sum256(b)
		if got, want := hex.EncodeToString(sum[:]), pins[m.shaPin]; got != want {
			return fmt.Errorf("%w: %s of %s hashes to %s, %s pins %s", errHashMismatch, m.name, p.name, got, m.shaPin, want)
		}
		files[m.name] = b
	}
	return nil
}

// unpackFonts adds to files, by base name, the archive's faces and licence,
// or the members it names.
func unpackFonts(a *fontArchive, data []byte, files map[string][]byte) error {
	keep := func(name string) (string, bool) {
		base := path.Base(name)
		if len(a.members) > 0 {
			return base, slices.Contains(a.members, name)
		}
		ext := strings.ToLower(path.Ext(base))
		return base, ext == ".ttf" || ext == ".otf" || ext == ".ttc" || base == "LICENSE"
	}
	var err error
	switch a.kind {
	case "tar.gz":
		var r *gzip.Reader
		if r, err = gzip.NewReader(bytes.NewReader(data)); err == nil {
			err = unpackTar(r, keep, files)
		}
	case "tar.bz2":
		err = unpackTar(bzip2.NewReader(bytes.NewReader(data)), keep, files)
	case "zip":
		err = unpackZip(data, keep, files)
	default:
		return fmt.Errorf("unknown archive kind %q", a.kind)
	}
	if err != nil {
		return err
	}
	for _, m := range a.members {
		if _, ok := files[path.Base(m)]; !ok {
			return fmt.Errorf("the archive holds no %s", m)
		}
	}
	return nil
}

// unpackZip adds to files the members of a zip archive keep accepts.
func unpackZip(data []byte, keep func(string) (string, bool), files map[string][]byte) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Errorf("read the zip archive: %w", err)
	}
	if len(zr.File) > maxFontFiles {
		return fmt.Errorf("more than %d archive members", maxFontFiles)
	}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name, ok := keep(f.Name)
		if !ok {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return fmt.Errorf("open %s: %w", f.Name, err)
		}
		body, err := io.ReadAll(io.LimitReader(rc, maxFetchBytes))
		rc.Close() //nolint:errcheck,gosec // a read-only member; ReadAll reported any read error
		if err != nil {
			return fmt.Errorf("read %s: %w", f.Name, err)
		}
		files[name] = body
	}
	return nil
}

func unpackTar(r io.Reader, keep func(string) (string, bool), files map[string][]byte) error {
	tr := tar.NewReader(r)
	for n := 0; ; n++ {
		if n > maxFontFiles {
			return fmt.Errorf("more than %d archive members", maxFontFiles)
		}
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read the tar archive: %w", err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		name, ok := keep(h.Name)
		if !ok {
			continue
		}
		body, err := io.ReadAll(io.LimitReader(tr, maxFetchBytes))
		if err != nil {
			return fmt.Errorf("read %s: %w", h.Name, err)
		}
		files[name] = body
	}
}
