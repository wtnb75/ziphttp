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
	errFakeSync  = errors.New("simulated sync failure")
)

// fakeTempFile stands in for the temporary output file in tests. It can fail
// writes, Sync, or Close on demand.
type fakeTempFile struct {
	failOn   []byte // fail Write when p contains this
	failAll  bool   // fail every Write
	closeErr error
	syncErr  error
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

func (f *fakeTempFile) Sync() error { return f.syncErr }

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

func TestAtomicOutputSymlink(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		linkTarget func(dir string) string
		wantTarget string
	}{
		{
			name:       "relative link",
			linkTarget: func(dir string) string { return "real.zip" },
			wantTarget: "real.zip",
		},
		{
			name:       "absolute link",
			linkTarget: func(dir string) string { return filepath.Join(dir, "sub", "real.zip") },
			wantTarget: filepath.Join("sub", "real.zip"),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			wantReal := filepath.Join(dir, tc.wantTarget)
			if err := os.MkdirAll(filepath.Dir(wantReal), 0o755); err != nil {
				t.Fatal("mkdir", err)
			}
			if err := os.WriteFile(wantReal, []byte("old"), 0o600); err != nil {
				t.Fatal("write target", err)
			}
			if err := os.Chmod(wantReal, 0o600); err != nil {
				t.Fatal("chmod target", err)
			}
			link := filepath.Join(dir, "out.zip")
			if err := os.Symlink(tc.linkTarget(dir), link); err != nil {
				t.Fatal("symlink", err)
			}
			out, err := newAtomicOutput(link, outputMode(link, false))
			if err != nil {
				t.Fatal("newAtomicOutput", err)
			}
			if _, err = out.File().Write([]byte("new")); err != nil {
				t.Fatal("write", err)
			}
			if err = out.Commit(); err != nil {
				t.Fatal("commit", err)
			}
			st, err := os.Lstat(link)
			if err != nil {
				t.Fatal("lstat link", err)
			}
			if st.Mode()&os.ModeSymlink == 0 {
				t.Error("output symlink was replaced by a regular file")
			}
			got, err := os.ReadFile(link)
			if err != nil {
				t.Fatal("read link", err)
			}
			if string(got) != "new" {
				t.Errorf("linked target = %q, want %q", got, "new")
			}
			st, err = os.Stat(wantReal)
			if err != nil {
				t.Fatal("stat target", err)
			}
			if st.Mode().Perm() != 0o600 {
				t.Errorf("target mode = %v, want 0600", st.Mode().Perm())
			}
		})
	}
}

func TestAtomicOutputDanglingSymlink(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	link := filepath.Join(dir, "out.zip")
	if err := os.Symlink("missing.zip", link); err != nil {
		t.Fatal("symlink", err)
	}
	out, err := newAtomicOutput(link, outputMode(link, false))
	if err != nil {
		t.Fatal("newAtomicOutput", err)
	}
	if _, err = out.File().Write([]byte("new")); err != nil {
		t.Fatal("write", err)
	}
	if err = out.Commit(); err != nil {
		t.Fatal("commit", err)
	}
	st, err := os.Lstat(link)
	if err != nil {
		t.Fatal("lstat link", err)
	}
	if st.Mode()&os.ModeSymlink == 0 {
		t.Error("output symlink was replaced by a regular file")
	}
	got, err := os.ReadFile(filepath.Join(dir, "missing.zip"))
	if err != nil {
		t.Fatal("read dangling link target", err)
	}
	if string(got) != "new" {
		t.Errorf("dangling link target = %q, want %q", got, "new")
	}
}

func TestAtomicOutputSymlinkLoop(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a := filepath.Join(dir, "a.zip")
	b := filepath.Join(dir, "b.zip")
	if err := os.Symlink("b.zip", a); err != nil {
		t.Fatal("symlink a", err)
	}
	if err := os.Symlink("a.zip", b); err != nil {
		t.Fatal("symlink b", err)
	}
	if _, err := newAtomicOutput(a, 0o644); err == nil {
		t.Fatal("expected an error for a symlink loop")
	}
}

func TestPrepareOutputErrors(t *testing.T) {
	tests := []struct {
		name    string
		fake    *fakeTempFile
		wantErr error
	}{
		{
			name:    "copy executable fails",
			fake:    &fakeTempFile{failAll: true},
			wantErr: errFakeWrite,
		},
		{
			name: "sync fails",
			fake: &fakeTempFile{syncErr: errFakeSync},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := &atomicOutput{target: filepath.Join(t.TempDir(), "out.zip"), tmp: tc.fake, path: "fake-temp"}
			zw, err := prepare_output(out, true)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("prepare_output error = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("prepare_output: %v", err)
			}
			if zw == nil {
				t.Fatal("prepare_output returned a nil writer")
			}
		})
	}
}

func TestAtomicOutputAbortErrors(t *testing.T) {
	t.Run("close fails", func(t *testing.T) {
		fake := &fakeTempFile{closeErr: errFakeClose}
		out := &atomicOutput{target: "out.zip", tmp: fake, path: filepath.Join(t.TempDir(), "missing.tmp")}
		out.Abort()
		if !out.done {
			t.Error("Abort did not mark the output done")
		}
	})
	t.Run("remove fails", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "not-empty")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal("mkdir", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "child"), []byte("x"), 0o600); err != nil {
			t.Fatal("write child", err)
		}
		out := &atomicOutput{target: "out.zip", tmp: &fakeTempFile{}, path: dir}
		out.Abort()
		if !out.done {
			t.Error("Abort did not mark the output done")
		}
	})
}
