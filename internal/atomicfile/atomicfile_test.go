package atomicfile

import (
	"os"
	"path/filepath"
	"testing"
)

// TestWrite checks that Write makes the folder, replaces the file and its
// permissions, and leaves nothing else behind.
func TestWrite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new")
	path := filepath.Join(dir, "file")
	for _, w := range []struct {
		data string
		perm os.FileMode
	}{{"first", 0o644}, {"second", 0o600}} {
		if err := Write(path, []byte(w.data), w.perm); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != w.data {
			t.Errorf("read %q, %v; want %q", got, err, w.data)
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != w.perm {
			t.Errorf("stat %v, %v; want mode %v", info, err, w.perm)
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Errorf("the folder has %v, %v; want only the file", entries, err)
	}
}

// TestWriteFails checks that a write that can't replace the file leaves no
// temporary file.
func TestWriteFails(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "folder")
	if err := os.MkdirAll(filepath.Join(path, "in-the-way"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, []byte("data"), 0o600); err == nil {
		t.Fatal("Write replaced a folder")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Errorf("the folder has %v, %v; want only what was there", entries, err)
	}
}
