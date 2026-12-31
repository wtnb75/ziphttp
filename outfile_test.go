package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

var (
	errFakeWrite = errors.New("simulated write failure")
	errFakeClose = errors.New("simulated close failure")
)

// fakeTempFile stands in for the temporary output file in tests. It can fail
// writes, or its Close, on demand.
type fakeTempFile struct {
	failOn   []byte // fail Write when p contains this
	failAll  bool   // fail every Write
	closeErr error
}

func (f *fakeTempFile) Write(p []byte) (int, error) {
	if f.failAll || (f.failOn != nil && bytes.Contains(p, f.failOn)) {
		return 0, errFakeWrite
	}
	return len(p), nil
}

func (f *fakeTempFile) Close() error {
	return f.closeErr
}

func (f *fakeTempFile) Name() string { return "fake-temp" }

func (f *fakeTempFile) Chmod(os.FileMode) error { return nil }

func (f *fakeTempFile) Sync() error { return nil }

// useFakeOutput replaces the atomic output factory with one backed by fake for
// the duration of the test.
func useFakeOutput(t *testing.T, fake *fakeTempFile) {
	t.Helper()
	old := newOutputFile
	newOutputFile = func(target string, mode os.FileMode) (*atomicOutput, error) {
		path := filepath.Join(filepath.Dir(target), "."+filepath.Base(target)+".tmp-test")
		return &atomicOutput{target: target, tmp: fake, path: path}, nil
	}
	t.Cleanup(func() { newOutputFile = old })
}

func TestOutputMode(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	existing := filepath.Join(dir, "existing.zip")
	if err := os.WriteFile(existing, []byte("old"), 0o600); err != nil {
		t.Fatal("write", err)
	}
	missing := filepath.Join(dir, "missing.zip")
	tests := []struct {
		name   string
		target string
		self   bool
		want   os.FileMode
	}{
		{name: "new normal", target: missing, self: false, want: 0o644},
		{name: "new self", target: missing, self: true, want: 0o755},
		{name: "existing normal", target: existing, self: false, want: 0o600},
		{name: "existing self", target: existing, self: true, want: 0o600},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := outputMode(tc.target, tc.self); got != tc.want {
				t.Errorf("outputMode(%q, %v) = %v, want %v", tc.target, tc.self, got, tc.want)
			}
		})
	}
}
