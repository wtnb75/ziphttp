package main

import (
	"archive/zip"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
)

// tempFile is the temporary file an atomicOutput writes to. It is an interface
// so tests can inject write and close failures.
type tempFile interface {
	io.WriteCloser
	Name() string
	Chmod(os.FileMode) error
	Sync() error
}

// atomicOutput writes to a temporary file in the directory of the target and
// renames it over the target on Commit. Abort removes the temporary file and
// leaves the target unchanged.
type atomicOutput struct {
	target string
	tmp    tempFile
	path   string
	done   bool
}

// newOutputFile creates the atomic output for target. Tests replace it to
// inject a failing temporary file.
var newOutputFile = newAtomicOutput

// resolveOutputTarget follows a symlink chain at target so that Committing
// updates the linked file instead of replacing the symlink itself. A target
// that does not exist yet is returned unchanged.
func resolveOutputTarget(target string) (string, error) {
	path := target
	for range 40 {
		st, err := os.Lstat(path)
		if err != nil || st.Mode()&os.ModeSymlink == 0 {
			return path, nil
		}
		link, err := os.Readlink(path)
		if err != nil {
			slog.Error("readlink", "path", path, "error", err)
			return "", err
		}
		if !filepath.IsAbs(link) {
			link = filepath.Join(filepath.Dir(path), link)
		}
		path = filepath.Clean(link)
	}
	return "", fmt.Errorf("too many symlinks resolving output path %q", target)
}

func newAtomicOutput(target string, mode os.FileMode) (*atomicOutput, error) {
	resolved, err := resolveOutputTarget(target)
	if err != nil {
		slog.Error("resolve output", "path", target, "error", err)
		return nil, err
	}
	target = resolved
	dir := filepath.Dir(target)
	base := filepath.Base(target)
	tmp, err := os.CreateTemp(dir, "."+base+".tmp-*")
	if err != nil {
		slog.Error("create temp", "dir", dir, "target", target, "error", err)
		return nil, err
	}
	path := tmp.Name()
	if err := tmp.Chmod(mode); err != nil {
		slog.Error("chmod temp", "path", path, "error", err)
		if cerr := tmp.Close(); cerr != nil {
			slog.Error("close temp", "path", path, "error", cerr)
		}
		if rerr := os.Remove(path); rerr != nil {
			slog.Error("remove temp", "path", path, "error", rerr)
		}
		return nil, err
	}
	slog.Debug("temp output", "path", path, "target", target)
	return &atomicOutput{target: target, tmp: tmp, path: path}, nil
}

// outputMode returns the permission bits for the output file. An existing
// target keeps its mode; otherwise self output is executable and normal
// output is not. The owner is not inherited.
func outputMode(target string, self bool) os.FileMode {
	if st, err := os.Stat(target); err == nil {
		return st.Mode().Perm()
	}
	if self {
		return 0o755
	}
	return 0o644
}

// prepare_output copies the running executable into out when self is set and
// returns a zip.Writer that appends the archive to it.
func prepare_output(out *atomicOutput, self bool) (*zip.Writer, error) {
	ofp := out.File()
	var written int64
	if self {
		cmd_exc, err := os.Executable()
		if err != nil {
			slog.Error("cmd", "error", err)
			return nil, err
		}
		cmd_fp, err := os.Open(cmd_exc)
		if err != nil {
			slog.Error("cmd open", "name", cmd_exc, "error", err)
			return nil, err
		}
		defer func() { _ = cmd_fp.Close() }()
		written, err = io.Copy(ofp, cmd_fp)
		if err != nil {
			slog.Error("cmd copy", "name", cmd_exc, "dest", out.target, "error", err, "written", written)
			return nil, err
		}
		slog.Debug("copy", "written", written)
		err = ofp.Sync()
		if err != nil {
			slog.Error("sync", "name", cmd_exc, "error", err)
		}
	}
	zipfile := zip.NewWriter(ofp)
	slog.Debug("setoffiset", "written", written)
	zipfile.SetOffset(written)
	return zipfile, nil
}

func (a *atomicOutput) File() tempFile {
	return a.tmp
}

func (a *atomicOutput) Commit() error {
	if a.done {
		return nil
	}
	a.done = true
	if err := a.tmp.Close(); err != nil {
		slog.Error("close temp", "path", a.path, "error", err)
		a.removeTemp()
		return err
	}
	if err := os.Rename(a.path, a.target); err != nil {
		slog.Error("rename output", "tmp", a.path, "target", a.target, "error", err)
		a.removeTemp()
		return err
	}
	return nil
}

func (a *atomicOutput) Abort() {
	if a.done {
		return
	}
	a.done = true
	if err := a.tmp.Close(); err != nil {
		slog.Error("close temp", "path", a.path, "error", err)
	}
	a.removeTemp()
}

func (a *atomicOutput) removeTemp() {
	if err := os.Remove(a.path); err != nil && !os.IsNotExist(err) {
		slog.Error("remove temp", "path", a.path, "error", err)
	}
}
