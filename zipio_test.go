package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFileZipClose(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		open func(t *testing.T, path string) *FileZip
	}{
		{
			name: "writer",
			open: func(t *testing.T, path string) *FileZip {
				t.Helper()
				f := NewFileZip(path)
				if _, err := f.Writer(); err != nil {
					t.Fatal("Writer", err)
				}
				return f
			},
		},
		{
			name: "reader",
			open: func(t *testing.T, path string) *FileZip {
				t.Helper()
				data := buildStoredZip(t, "", rawZipEntry{name: "a.txt", content: []byte("hi")})
				if err := os.WriteFile(path, data, 0o600); err != nil {
					t.Fatal("write zip", err)
				}
				f := NewFileZip(path)
				if _, err := f.Reader(); err != nil {
					t.Fatal("Reader", err)
				}
				return f
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "data.zip")
			f := tc.open(t, path)
			fp := f.fp
			if fp == nil {
				t.Fatal("FileZip did not keep the opened file")
			}
			if err := f.Close(); err != nil {
				t.Fatalf("first Close: %v", err)
			}
			if _, err := fp.Stat(); !errors.Is(err, os.ErrClosed) {
				t.Errorf("file is still open after Close: %v", err)
			}
			if err := f.Close(); err != nil {
				t.Errorf("second Close: %v", err)
			}
		})
	}
}

func TestFileZipReaderErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		content []byte
	}{
		{name: "missing file"},
		{name: "invalid zip", content: []byte("not a zip")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "data.zip")
			if tc.content != nil {
				if err := os.WriteFile(path, tc.content, 0o600); err != nil {
					t.Fatal("write zip", err)
				}
			}
			f := NewFileZip(path)
			if _, err := f.Reader(); err == nil {
				t.Fatal("expected Reader error")
			}
			if f.fp != nil {
				t.Error("FileZip kept the file open after a Reader error")
			}
			if err := f.Close(); err != nil {
				t.Errorf("Close after Reader error: %v", err)
			}
		})
	}
}

func TestFileZipWriterError(t *testing.T) {
	t.Parallel()
	f := NewFileZip(filepath.Join(t.TempDir(), "missing", "data.zip"))
	if _, err := f.Writer(); err == nil {
		t.Fatal("expected Writer error")
	}
	if f.fp != nil {
		t.Error("FileZip kept the file open after a Writer error")
	}
}

func TestFileZipClosePreviousError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		call func(f *FileZip) error
	}{
		{
			name: "reader",
			call: func(f *FileZip) error {
				_, err := f.Reader()
				return err
			},
		},
		{
			name: "writer",
			call: func(f *FileZip) error {
				_, err := f.Writer()
				return err
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "data.zip")
			fp, err := os.Create(path)
			if err != nil {
				t.Fatal("create", err)
			}
			if err := fp.Close(); err != nil {
				t.Fatal("close", err)
			}
			f := NewFileZip(path)
			f.fp = fp
			if err := tc.call(f); !errors.Is(err, os.ErrClosed) {
				t.Fatalf("error = %v, want os.ErrClosed", err)
			}
			if f.fp != nil {
				t.Error("FileZip kept the file open after a Close error")
			}
		})
	}
}

func TestFileZipReopenClosesPrevious(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "data.zip")
	f := NewFileZip(path)
	if _, err := f.Writer(); err != nil {
		t.Fatal("first Writer", err)
	}
	prev := f.fp
	if prev == nil {
		t.Fatal("FileZip did not keep the opened file")
	}
	if _, err := f.Writer(); err != nil {
		t.Fatal("second Writer", err)
	}
	if _, err := prev.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Errorf("previous file is still open after reopen: %v", err)
	}
	if f.fp == nil {
		t.Error("FileZip did not keep the reopened file")
	}
	if err := f.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}
