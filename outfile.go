package main

import (
	"log/slog"
	"os"
	"path/filepath"
)

// atomicOutput writes to a temporary file in the directory of the target and
// renames it over the target on Commit. Abort removes the temporary file and
// leaves the target unchanged.
type atomicOutput struct {
	target string
	tmp    *os.File
	path   string
	done   bool
}

func newAtomicOutput(target string, mode os.FileMode) (*atomicOutput, error) {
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
		tmp.Close()
		os.Remove(path)
		return nil, err
	}
	slog.Debug("temp output", "path", path, "target", target)
	return &atomicOutput{target: target, tmp: tmp, path: path}, nil
}

func (a *atomicOutput) File() *os.File {
	return a.tmp
}

func (a *atomicOutput) Commit() error {
	if a.done {
		return nil
	}
	a.done = true
	if err := a.tmp.Close(); err != nil {
		slog.Error("close temp", "path", a.path, "error", err)
		os.Remove(a.path)
		return err
	}
	if err := os.Rename(a.path, a.target); err != nil {
		slog.Error("rename output", "tmp", a.path, "target", a.target, "error", err)
		os.Remove(a.path)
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
	if err := os.Remove(a.path); err != nil && !os.IsNotExist(err) {
		slog.Error("remove temp", "path", a.path, "error", err)
	}
}
