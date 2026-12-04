//go:build unix

package html

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestResources_OnlyRegularFiles refuses a resource that names a named
// pipe or a directory before opening it: opening a pipe waits for a
// writer, past any deadline of the conversion.
func TestResources_OnlyRegularFiles(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe.css")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "dir.css"), 0o700); err != nil {
		t.Fatal(err)
	}
	fsys := os.DirFS(dir)
	t.Cleanup(func() {
		// A reader left waiting on the pipe ends at a writer's close.
		if w, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			w.Close()
		}
	})
	for _, name := range []string{"pipe.css", "dir.css"} {
		done := make(chan error, 2)
		go func() {
			_, err := ReadResource(context.Background(), fsys, name, 0)
			done <- err
		}()
		go func() {
			_, err := newResources(fsys).fetch(context.Background(), rootPrefix+name)
			done <- err
		}()
		for range 2 {
			select {
			case err := <-done:
				if !errors.Is(err, errNotAFile) {
					t.Errorf("%s: %v, want %v", name, err, errNotAFile)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("%s: reading waits on the file", name)
			}
		}
	}
}
