package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenLogFileUsesUniqueTempFiles(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	first := openLogFile("")
	second := openLogFile("")
	defer first.Close()
	defer second.Close()
	if first.Name() == second.Name() {
		t.Fatalf("two processes started together share the temp log file %q", first.Name())
	}
	for _, f := range []*os.File{first, second} {
		if filepath.Dir(f.Name()) != dir {
			t.Fatalf("expected temp log in %q, got %q", dir, f.Name())
		}
	}
}

func TestOpenLogFileDoesNotPanicWhenPathIsUnusable(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("openLogFile panicked: %v", r)
		}
	}()
	f := openLogFile(filepath.Join(t.TempDir(), "missing-dir", "sst.log"))
	if f == nil {
		t.Fatal("expected a fallback log file")
	}
	defer f.Close()
	if _, err := f.Write([]byte("log line\n")); err != nil {
		t.Fatalf("fallback log file is not writable: %v", err)
	}
}

func TestOpenLogFileHonorsExplicitPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "custom.log")
	f := openLogFile(path)
	defer f.Close()
	if f.Name() != path {
		t.Fatalf("expected %q, got %q", path, f.Name())
	}
}
