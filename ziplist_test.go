package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestZipList(t *testing.T) {
	fname := prepare_testzip(t)
	defer os.Remove(fname)
	stdout, _ := runcmd_test(t, []string{"ziphttp", "ziplist", "-f", fname}, 0)
	if !strings.Contains(stdout, "D 128mb.txt") {
		t.Error("not found 128mb", stdout)
	}
	if !strings.Contains(stdout, "S 512b.txt") {
		t.Error("not found 512b", stdout)
	}
}

func TestZipListDirectoryMarker(t *testing.T) {
	dirpath := filepath.Join(t.TempDir(), "in.zip")
	f, err := os.Create(dirpath)
	if err != nil {
		t.Fatal("create", err)
	}
	zw := zip.NewWriter(f)
	dirHeader := &zip.FileHeader{Name: "dir/", Method: zip.Deflate}
	dirHeader.SetMode(os.ModeDir | 0o755)
	if _, err := zw.CreateHeader(dirHeader); err != nil {
		t.Fatal("create dir header", err)
	}
	fileHeader := &zip.FileHeader{Name: "dir/file.txt", Method: zip.Deflate}
	w, err := zw.CreateHeader(fileHeader)
	if err != nil {
		t.Fatal("create file header", err)
	}
	if _, err := w.Write([]byte("hello")); err != nil {
		t.Fatal("write file", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal("close writer", err)
	}
	if err := f.Close(); err != nil {
		t.Fatal("close file", err)
	}
	stdout, _ := runcmd_test(t, []string{"ziphttp", "ziplist", "-f", dirpath}, 0)
	if !strings.Contains(stdout, "/ dir/") {
		t.Errorf("directory entry should be marked with /: %q", stdout)
	}
	if !strings.Contains(stdout, "D dir/file.txt") {
		t.Errorf("file entry should keep the compression method marker: %q", stdout)
	}
}

func TestZipListError(t *testing.T) {
	_, stderr := runcmd_test(t, []string{"ziphttp", "ziplist", "-f", "not-found.zip"}, 1)
	if !strings.Contains(stderr, "no such file or directory") {
		t.Error("not found")
	}
}

func TestZipListEnvArchiveInput(t *testing.T) {
	fname := filepath.Join(t.TempDir(), "env.zip")
	writeSortTestZip(t, fname, []zipSortTestEntry{
		{name: "a.txt", content: "hello", mod: time.Unix(100, 0)},
	})
	t.Setenv("ZIPHTTP_ARCHIVE", fname)
	stdout, _ := runcmd_test(t, []string{"ziphttp", "ziplist"}, 0)
	if !strings.Contains(stdout, "a.txt") {
		t.Error("env archive entry not listed", stdout)
	}
}
