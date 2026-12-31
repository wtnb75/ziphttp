//go:build !cgo

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/jessevdk/go-flags"
)

func TestZipCmdZstdUnavailable(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	inputdir := t.TempDir()
	if err := os.WriteFile(filepath.Join(inputdir, "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal("write input", err)
	}
	output := filepath.Join(t.TempDir(), "output.zip")
	original := []byte("existing output")
	if err := os.WriteFile(output, original, 0o644); err != nil {
		t.Fatal("write output", err)
	}
	globalOption.Archive = flags.Filename(output)
	cmd := ZipCmd{Method: "zstd", Level: -1, Parallel: 1, SortBy: "none"}
	if err := cmd.Execute([]string{inputdir}); err == nil {
		t.Fatal("expected error when zstd is not available in this build")
	}
	if len(cmd.nametable) != 0 {
		t.Error("input was read before validation", len(cmd.nametable))
	}
	if len(cmd.zipios) != 0 {
		t.Error("workers were started before validation", len(cmd.zipios))
	}
	got, err := os.ReadFile(output)
	if err != nil {
		t.Fatal("read output", err)
	}
	if !bytes.Equal(got, original) {
		t.Error("existing output changed", string(got))
	}
}
