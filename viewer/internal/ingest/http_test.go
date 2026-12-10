package ingest

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestFreeBytesOnMissingDumpDirectory(t *testing.T) {
	parent := t.TempDir()
	var disk syscall.Statfs_t
	if err := syscall.Statfs(parent, &disk); err != nil {
		t.Fatal(err)
	}
	dumps := filepath.Join(parent, "DUM_MIP", "lidinco.com")
	free, err := freeBytes(dumps)
	if err != nil || (disk.Bavail > 0 && free == 0) {
		t.Fatalf("freeBytes(%q) = %d, %v", dumps, free, err)
	}

	file := filepath.Join(parent, "not-a-directory")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := freeBytes(filepath.Join(file, "DUM_MIP")); err == nil {
		t.Fatal("expected an error for an invalid dump path")
	}
}
