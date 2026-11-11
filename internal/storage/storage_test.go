package storage_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tagged/vectr/internal/storage"
)

func TestOpenRejectsUnwritableDir(t *testing.T) {
	file := filepath.Join(t.TempDir(), "plain-file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := storage.Open(filepath.Join(file, "data"))
	if err == nil || !strings.Contains(err.Error(), "data folder is not writable") {
		t.Fatalf("err = %v, want data folder is not writable", err)
	}
}
