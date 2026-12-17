package main

import (
	"archive/tar"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotenberg/litho/test/integration/fixture"
)

func TestUntarImageFonts_KeepsTheFontFilesUnderTheTop(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	add := func(name string, typ byte, body string) {
		t.Helper()
		h := &tar.Header{Name: name, Typeflag: typ, Mode: 0o644, Size: int64(len(body))}
		if typ == tar.TypeSymlink {
			h.Size, h.Linkname = 0, "../../etc/passwd"
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg {
			if _, err := tw.Write([]byte(body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	add("fonts/", tar.TypeDir, "")
	add("fonts/truetype/dejavu/DejaVuSans.ttf", tar.TypeReg, "ttf")
	add("fonts/opentype/noto/NotoSansCJK-Regular.TTC", tar.TypeReg, "ttc")
	add("fonts/type1/urw-base35/NimbusSans-Regular.t1", tar.TypeReg, "t1")
	add("fonts/X11/encodings/large/big5.eten-0.enc.gz", tar.TypeReg, "enc")
	add("fonts/truetype/link.ttf", tar.TypeSymlink, "")
	add("fonts/../escape.ttf", tar.TypeReg, "out")
	add("other/stray.otf", tar.TypeReg, "out")
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	n, err := untarImageFonts(&buf, "fonts", dir)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("wrote %d files, want 2", n)
	}
	for rel, want := range map[string]string{
		"truetype/dejavu/DejaVuSans.ttf":        "ttf",
		"opentype/noto/NotoSansCJK-Regular.TTC": "ttc",
	} {
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil || string(got) != want {
			t.Errorf("%s: %q, %v", rel, got, err)
		}
	}
	var files []string
	if err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, p)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Errorf("the directory holds %v", files)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "escape.ttf")); err == nil {
		t.Error("a member outside the top was written")
	}
}

func TestCheckImageFonts_RefusesACopyOfAnotherImage(t *testing.T) {
	t.Parallel()

	const image = "gotenberg/gotenberg:9.15.0"
	ref := "gotenberg/gotenberg@sha256:" + strings.Repeat("a", 64)
	for _, tc := range []struct {
		name   string
		record *string
		ok     bool
	}{
		{"the pinned tag", new(imageFontsStamp(image, ref)), true},
		{"another tag", new(imageFontsStamp("gotenberg/gotenberg:9.14.0", ref)), false},
		{"a record without a tag", new(ref + " /usr/share/fonts .ttf,.otf,.ttc,.otc"), false},
		{"an empty record", new(""), false},
		{"no record", nil, false},
	} {
		dir := t.TempDir()
		if tc.record != nil {
			if err := os.WriteFile(filepath.Join(dir, fontPinnedFile), []byte(*tc.record), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		err := checkImageFonts(dir, image)
		if tc.ok != (err == nil) {
			t.Errorf("%s: %v", tc.name, err)
		}
		if err != nil && (!errors.Is(err, errFontsMissing) || !strings.Contains(err.Error(), diffFontsTarget)) {
			t.Errorf("%s: %v, want errFontsMissing naming %s", tc.name, err, diffFontsTarget)
		}
	}
}

func TestFixtureFontDirs_RefusesAStaleImageCopy(t *testing.T) {
	t.Parallel()

	// A tree laid out as test/integration: the corpus's versions file beside
	// the testdata's fonts.
	const image = "gotenberg/gotenberg:9.15.0"
	tree := t.TempDir()
	root := filepath.Join(tree, "testdata", "fonts")
	copyDir := filepath.Join(root, fixture.ImageFontsDir)
	if err := os.MkdirAll(copyDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tree, "corpus"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "corpus", versionsFileName), []byte("GOTENBERG_IMAGE="+image+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	record := func(stamp string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(copyDir, fontPinnedFile), []byte(stamp), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	record(imageFontsStamp(image, "gotenberg/gotenberg@sha256:"+strings.Repeat("b", 64)))
	if dirs, err := fixtureFontDirs(root, diffFontsTarget); err != nil || len(dirs) != 1 || dirs[0] != copyDir {
		t.Errorf("current copy: %v, %v", dirs, err)
	}
	record(imageFontsStamp(image+"-other", "gotenberg/gotenberg@sha256:"+strings.Repeat("b", 64)))
	if _, err := fixtureFontDirs(root, diffFontsTarget); !errors.Is(err, errFontsMissing) || !strings.Contains(err.Error(), "not of the pinned "+image) {
		t.Errorf("stale copy: %v, want errFontsMissing naming the pin", err)
	}
	if err := os.MkdirAll(filepath.Join(tree, "testdata", "empty"), 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := fixtureFontDirs(filepath.Join(tree, "testdata", "empty"), diffFontsTarget); !errors.Is(err, errFontsMissing) {
		t.Errorf("no copy: %v, want errFontsMissing", err)
	}
}
