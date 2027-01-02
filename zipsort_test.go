package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jessevdk/go-flags"
)

type zipSortTestEntry struct {
	name    string
	content string
	mod     time.Time
}

func writeSortTestZip(t *testing.T, path string, entries []zipSortTestEntry) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal("create", path, err)
	}
	zw := zip.NewWriter(f)
	for _, e := range entries {
		fh := &zip.FileHeader{Name: e.name, Modified: e.mod, Method: zip.Store}
		w, err := zw.CreateHeader(fh)
		if err != nil {
			t.Fatal("create header", e.name, err)
		}
		if _, err = w.Write([]byte(e.content)); err != nil {
			t.Fatal("write", e.name, err)
		}
	}
	if err = zw.Close(); err != nil {
		t.Fatal("close writer", err)
	}
	if err = f.Close(); err != nil {
		t.Fatal("close file", err)
	}
}

func readZipNamesInOrder(t *testing.T, path string) []string {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal("open output", path, err)
	}
	defer zr.Close()
	names := make([]string, 0, len(zr.File))
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	return names
}

func TestPrepareOutput(t *testing.T) {
	t.Parallel()
	t.Run("normal", func(t *testing.T) {
		dir := t.TempDir()
		outPath := filepath.Join(dir, "out.zip")
		out, err := newAtomicOutput(outPath, 0o644)
		if err != nil {
			t.Error("newAtomicOutput", err)
			return
		}
		zw, err := prepare_output(out, false)
		if err != nil {
			out.Abort()
			t.Error("prepare_output", err)
			return
		}
		if err = zw.Close(); err != nil {
			out.Abort()
			t.Error("close zip writer", err)
			return
		}
		if err = out.Commit(); err != nil {
			t.Error("commit", err)
			return
		}
		st, err := os.Stat(outPath)
		if err != nil {
			t.Error("stat", err)
			return
		}
		if st.Mode()&0o111 != 0 {
			t.Error("normal output should not be executable", st.Mode())
		}
		if names := dirNames(t, dir); len(names) != 1 || names[0] != "out.zip" {
			t.Error("temp file left in output directory", names)
		}
	})
	t.Run("self", func(t *testing.T) {
		dir := t.TempDir()
		outPath := filepath.Join(dir, "out-self.zip")
		out, err := newAtomicOutput(outPath, 0o755)
		if err != nil {
			t.Error("newAtomicOutput", err)
			return
		}
		zw, err := prepare_output(out, true)
		if err != nil {
			out.Abort()
			t.Error("prepare_output self", err)
			return
		}
		if err = zw.Close(); err != nil {
			out.Abort()
			t.Error("close zip writer", err)
			return
		}
		if err = out.Commit(); err != nil {
			t.Error("commit", err)
			return
		}
		st, err := os.Stat(outPath)
		if err != nil {
			t.Error("stat", err)
			return
		}
		if st.Size() == 0 {
			t.Error("expected copied executable contents")
		}
		if st.Mode()&0o111 == 0 {
			t.Error("self output should be executable", st.Mode())
		}
		if names := dirNames(t, dir); len(names) != 1 || names[0] != "out-self.zip" {
			t.Error("temp file left in output directory", names)
		}
	})
}

func TestAtomicOutput(t *testing.T) {
	t.Run("commit creates target", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "out.zip")
		out, err := newAtomicOutput(target, 0o644)
		if err != nil {
			t.Fatal("newAtomicOutput", err)
		}
		if _, err = out.File().Write([]byte("hello")); err != nil {
			t.Fatal("write", err)
		}
		// before commit the target does not exist and the temp file is next to it
		if _, err = os.Stat(target); !os.IsNotExist(err) {
			t.Fatal("target should not exist before commit", err)
		}
		if names := dirNames(t, dir); len(names) != 1 {
			t.Fatal("expected one temp file before commit", names)
		}
		if err = out.Commit(); err != nil {
			t.Fatal("commit", err)
		}
		data, err := os.ReadFile(target)
		if err != nil {
			t.Fatal("read target", err)
		}
		if string(data) != "hello" {
			t.Errorf("got %q, want %q", data, "hello")
		}
		if names := dirNames(t, dir); len(names) != 1 || names[0] != "out.zip" {
			t.Errorf("temp file left in output directory: %v", names)
		}
	})
	t.Run("commit replaces target", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "out.zip")
		if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
			t.Fatal("write target", err)
		}
		out, err := newAtomicOutput(target, 0o600)
		if err != nil {
			t.Fatal("newAtomicOutput", err)
		}
		if _, err = out.File().Write([]byte("new")); err != nil {
			t.Fatal("write", err)
		}
		if err = out.Commit(); err != nil {
			t.Fatal("commit", err)
		}
		data, err := os.ReadFile(target)
		if err != nil {
			t.Fatal("read target", err)
		}
		if string(data) != "new" {
			t.Errorf("got %q, want %q", data, "new")
		}
		st, err := os.Stat(target)
		if err != nil {
			t.Fatal("stat target", err)
		}
		if st.Mode()&0o777 != 0o600 {
			t.Errorf("mode not applied: %v", st.Mode())
		}
		if names := dirNames(t, dir); len(names) != 1 || names[0] != "out.zip" {
			t.Errorf("temp file left in output directory: %v", names)
		}
	})
	t.Run("abort keeps target and removes temp file", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "out.zip")
		if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
			t.Fatal("write target", err)
		}
		out, err := newAtomicOutput(target, 0o644)
		if err != nil {
			t.Fatal("newAtomicOutput", err)
		}
		if _, err = out.File().Write([]byte("partial")); err != nil {
			t.Fatal("write", err)
		}
		out.Abort()
		data, err := os.ReadFile(target)
		if err != nil {
			t.Fatal("read target", err)
		}
		if string(data) != "old" {
			t.Errorf("target changed: got %q, want %q", data, "old")
		}
		if names := dirNames(t, dir); len(names) != 1 || names[0] != "out.zip" {
			t.Errorf("temp file left in output directory: %v", names)
		}
		// abort is idempotent and commit after abort does nothing
		out.Abort()
		if err = out.Commit(); err != nil {
			t.Errorf("commit after abort: %v", err)
		}
	})
	t.Run("commit failure removes temp file", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "outdir")
		if err := os.Mkdir(target, 0o755); err != nil {
			t.Fatal("mkdir target", err)
		}
		out, err := newAtomicOutput(target, 0o644)
		if err != nil {
			t.Fatal("newAtomicOutput", err)
		}
		if _, err = out.File().Write([]byte("data")); err != nil {
			t.Fatal("write", err)
		}
		if err = out.Commit(); err == nil {
			t.Fatal("expected rename onto a directory to fail")
		}
		if names := dirNames(t, dir); len(names) != 1 || names[0] != "outdir" {
			t.Errorf("temp file left in output directory: %v", names)
		}
	})
	t.Run("missing directory fails without temp file", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "no-such-dir", "out.zip")
		if _, err := newAtomicOutput(target, 0o644); err == nil {
			t.Fatal("expected error for a missing directory")
		}
		if names := dirNames(t, dir); len(names) != 0 {
			t.Errorf("unexpected files: %v", names)
		}
	})
}

func TestZipSortExecuteOrder(t *testing.T) {
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false

	inzip := filepath.Join(t.TempDir(), "in.zip")
	writeSortTestZip(t, inzip, []zipSortTestEntry{
		{name: "a.txt", content: "AAAA", mod: time.Unix(300, 0)},
		{name: "b.txt", content: "BB", mod: time.Unix(200, 0)},
		{name: "c.txt", content: "CCCCCC", mod: time.Unix(100, 0)},
	})

	tests := []struct {
		name     string
		cmd      ZipSort
		expected []string
	}{
		{name: "name asc", cmd: ZipSort{SortBy: "name"}, expected: []string{"a.txt", "b.txt", "c.txt"}},
		{name: "name desc", cmd: ZipSort{SortBy: "name", Reverse: true}, expected: []string{"c.txt", "b.txt", "a.txt"}},
		{name: "time oldest first (default)", cmd: ZipSort{SortBy: "time"}, expected: []string{"c.txt", "b.txt", "a.txt"}},
		{name: "time newest first (reverse)", cmd: ZipSort{SortBy: "time", Reverse: true}, expected: []string{"a.txt", "b.txt", "c.txt"}},
		{name: "usize smallest first (default)", cmd: ZipSort{SortBy: "usize"}, expected: []string{"b.txt", "a.txt", "c.txt"}},
		{name: "usize largest first (reverse)", cmd: ZipSort{SortBy: "usize", Reverse: true}, expected: []string{"c.txt", "a.txt", "b.txt"}},
		{name: "csize smallest first (default)", cmd: ZipSort{SortBy: "csize"}, expected: []string{"b.txt", "a.txt", "c.txt"}},
		{name: "csize largest first (reverse)", cmd: ZipSort{SortBy: "csize", Reverse: true}, expected: []string{"c.txt", "a.txt", "b.txt"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			outzip := filepath.Join(t.TempDir(), "out.zip")
			globalOption.Archive = flags.Filename(outzip)
			if err := tc.cmd.Execute([]string{inzip}); err != nil {
				t.Fatal("execute", err)
			}
			got := readZipNamesInOrder(t, outzip)
			if len(got) != len(tc.expected) {
				t.Fatalf("got %v, want %v", got, tc.expected)
			}
			for i := range got {
				if got[i] != tc.expected[i] {
					t.Errorf("order mismatch at %d: got %v, want %v", i, got, tc.expected)
					break
				}
			}
		})
	}
}

func TestZipSortExecuteOrderDefaultAndTies(t *testing.T) {
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false

	inzip := filepath.Join(t.TempDir(), "in.zip")
	mod := time.Unix(1000, 0)
	writeSortTestZip(t, inzip, []zipSortTestEntry{
		{name: "c.txt", content: "CCC", mod: mod},
		{name: "a.txt", content: "AAA", mod: mod},
		{name: "b.txt", content: "BBB", mod: mod},
	})
	tests := []struct {
		name     string
		cmd      ZipSort
		expected []string
	}{
		{name: "default sorts by name", cmd: ZipSort{}, expected: []string{"a.txt", "b.txt", "c.txt"}},
		{name: "none sorts by name", cmd: ZipSort{SortBy: "none"}, expected: []string{"a.txt", "b.txt", "c.txt"}},
		{name: "default reverse sorts by name desc", cmd: ZipSort{Reverse: true}, expected: []string{"c.txt", "b.txt", "a.txt"}},
		{name: "time ties by name", cmd: ZipSort{SortBy: "time"}, expected: []string{"a.txt", "b.txt", "c.txt"}},
		{name: "usize ties by name", cmd: ZipSort{SortBy: "usize"}, expected: []string{"a.txt", "b.txt", "c.txt"}},
		{name: "csize ties by name", cmd: ZipSort{SortBy: "csize"}, expected: []string{"a.txt", "b.txt", "c.txt"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for range 3 {
				outzip := filepath.Join(t.TempDir(), "out.zip")
				globalOption.Archive = flags.Filename(outzip)
				if err := tc.cmd.Execute([]string{inzip}); err != nil {
					t.Fatal("execute", err)
				}
				got := readZipNamesInOrder(t, outzip)
				if len(got) != len(tc.expected) || strings.Join(got, ",") != strings.Join(tc.expected, ",") {
					t.Fatalf("order = %v, want %v", got, tc.expected)
				}
			}
		})
	}
}

func TestZipSortExecuteStripPrefix(t *testing.T) {
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false

	inzip := filepath.Join(t.TempDir(), "in.zip")
	writeSortTestZip(t, inzip, []zipSortTestEntry{
		{name: "prefix/a.txt", content: "AAAA", mod: time.Unix(100, 0)},
	})

	outzip := filepath.Join(t.TempDir(), "out.zip")
	globalOption.Archive = flags.Filename(outzip)
	cmd := ZipSort{SortBy: "none", StripPrefix: []string{"prefix/"}}
	if err := cmd.Execute([]string{inzip}); err != nil {
		t.Fatal("execute", err)
	}
	got := readZipNamesInOrder(t, outzip)
	if len(got) != 1 || got[0] != "a.txt" {
		t.Errorf("expected stripped name [a.txt], got %v", got)
	}
}

func TestZipSortExecuteNormalizesEntryNames(t *testing.T) {
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false

	inzip := filepath.Join(t.TempDir(), "in.zip")
	writeSortTestZip(t, inzip, []zipSortTestEntry{
		{name: "../parent.txt", content: "parent", mod: time.Unix(100, 0)},
		{name: "/root.txt", content: "root", mod: time.Unix(100, 0)},
		{name: `win\dir\file.txt`, content: "win", mod: time.Unix(100, 0)},
		{name: "dir/../flat.txt", content: "flat", mod: time.Unix(100, 0)},
		{name: "ok/file.txt", content: "ok", mod: time.Unix(100, 0)},
		{name: "..", content: "root-relative", mod: time.Unix(100, 0)},
		{name: "dir/..", content: "dir-root", mod: time.Unix(100, 0)},
		{name: ".", content: "dot", mod: time.Unix(100, 0)},
		{name: "/..", content: "abs-root", mod: time.Unix(100, 0)},
	})

	outzip := filepath.Join(t.TempDir(), "out.zip")
	globalOption.Archive = flags.Filename(outzip)
	cmd := ZipSort{SortBy: "name"}
	if err := cmd.Execute([]string{inzip}); err != nil {
		t.Fatal("execute", err)
	}
	got := readZipNamesInOrder(t, outzip)
	checkArchiveNames(t, got)
	want := []string{"flat.txt", "ok/file.txt", "parent.txt", "root.txt", "win/dir/file.txt"}
	if !equalNameSets(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestZipSortExecuteMergeAcrossZips(t *testing.T) {
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false

	zipA := filepath.Join(t.TempDir(), "a.zip")
	zipB := filepath.Join(t.TempDir(), "b.zip")
	// same-crc.txt: identical content (same CRC) in both inputs, but A is
	// older - ChooseFrom keeps the older duplicate on a CRC match.
	// diff-crc.txt: different content (different CRC), B is newer -
	// ChooseFrom keeps the newer duplicate when CRCs differ.
	writeSortTestZip(t, zipA, []zipSortTestEntry{
		{name: "same-crc.txt", content: "identical", mod: time.Unix(100, 0)},
		{name: "diff-crc.txt", content: "alpha", mod: time.Unix(50, 0)},
	})
	writeSortTestZip(t, zipB, []zipSortTestEntry{
		{name: "same-crc.txt", content: "identical", mod: time.Unix(200, 0)},
		{name: "diff-crc.txt", content: "beta-x", mod: time.Unix(999, 0)},
	})

	outzip := filepath.Join(t.TempDir(), "out.zip")
	globalOption.Archive = flags.Filename(outzip)
	cmd := ZipSort{SortBy: "name"}
	if err := cmd.Execute([]string{zipA, zipB}); err != nil {
		t.Fatal("execute", err)
	}

	zr, err := zip.OpenReader(outzip)
	if err != nil {
		t.Fatal("open output", err)
	}
	defer zr.Close()
	if len(zr.File) != 2 {
		t.Fatalf("expected exactly one entry per name, got %d files", len(zr.File))
	}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal("open entry", f.Name, err)
		}
		buf := make([]byte, 32)
		n, _ := rc.Read(buf)
		rc.Close()
		got := string(buf[:n])
		switch f.Name {
		case "same-crc.txt":
			if !f.Modified.Equal(time.Unix(100, 0)) {
				t.Errorf("same-crc.txt: expected the older duplicate (A) to win, got modtime %v", f.Modified)
			}
		case "diff-crc.txt":
			if got != "beta-x" {
				t.Errorf("diff-crc.txt: expected the newer duplicate (B, %q) to win, got %q", "beta-x", got)
			}
		default:
			t.Errorf("unexpected entry %s", f.Name)
		}
	}
}

func TestZipSortExecuteSameDuplicatesAsZip(t *testing.T) {
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false

	inzip := filepath.Join(t.TempDir(), "in.zip")
	writeSortTestZip(t, inzip, []zipSortTestEntry{
		{name: "same.txt", content: "AAAA", mod: time.Unix(100, 0)},
		{name: "same.txt", content: "BBBB", mod: time.Unix(200, 0)},
		{name: "same.txt", content: "AAAA", mod: time.Unix(300, 0)},
	})

	pick := func(t *testing.T, outzip string) (string, time.Time) {
		t.Helper()
		contents := readZipContents(t, outzip)
		if len(contents) != 1 {
			t.Fatalf("expected 1 entry, got %v", contents)
		}
		zr, err := zip.OpenReader(outzip)
		if err != nil {
			t.Fatal("open output", err)
		}
		defer zr.Close()
		return contents["same.txt"], zr.File[0].Modified
	}

	sortOut := filepath.Join(t.TempDir(), "sort.zip")
	globalOption.Archive = flags.Filename(sortOut)
	if err := (&ZipSort{SortBy: "name"}).Execute([]string{inzip}); err != nil {
		t.Fatal("zipsort execute", err)
	}
	zipOut := filepath.Join(t.TempDir(), "zip.zip")
	globalOption.Archive = flags.Filename(zipOut)
	cmd := ZipCmd{Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "name"}
	if err := cmd.Execute([]string{inzip}); err != nil {
		t.Fatal("zip execute", err)
	}

	sortContent, sortMod := pick(t, sortOut)
	zipContent, zipMod := pick(t, zipOut)
	if sortContent != zipContent || !sortMod.Equal(zipMod) {
		t.Errorf("different duplicates: zipsort=(%q, %v) zip=(%q, %v)", sortContent, sortMod, zipContent, zipMod)
	}
	if zipContent != "BBBB" || !zipMod.Equal(time.Unix(200, 0)) {
		t.Errorf("expected content %q at %v, got %q at %v", "BBBB", time.Unix(200, 0), zipContent, zipMod)
	}
}

func TestZipSortExecuteNoInputKeepsOutput(t *testing.T) {
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false

	inzip := filepath.Join(t.TempDir(), "in.zip")
	writeSortTestZip(t, inzip, []zipSortTestEntry{
		{name: "a.txt", content: "AAAA", mod: time.Unix(100, 0)},
	})
	tests := []struct {
		name string
		args []string
		cmd  ZipSort
	}{
		{name: "no arguments", cmd: ZipSort{SortBy: "name"}},
		{name: "all entries excluded", args: []string{inzip}, cmd: ZipSort{SortBy: "name", Exclude: []string{"a.txt"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			outdir := t.TempDir()
			outzip := filepath.Join(outdir, "out.zip")
			original := []byte("EXISTING OUTPUT BYTES")
			if err := os.WriteFile(outzip, original, 0o644); err != nil {
				t.Fatal("write existing output", err)
			}
			globalOption.Archive = flags.Filename(outzip)
			if err := tc.cmd.Execute(tc.args); err == nil {
				t.Error("expected an error")
			}
			got, err := os.ReadFile(outzip)
			if err != nil {
				t.Fatal("read output", err)
			}
			if !bytes.Equal(got, original) {
				t.Errorf("existing output changed: got %q, want %q", got, original)
			}
			if names := dirNames(t, outdir); len(names) != 1 || names[0] != "out.zip" {
				t.Errorf("temp file left in output directory: %v", names)
			}
		})
	}
}

func TestZipSortExecuteOpenReaderError(t *testing.T) {
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false

	outzip := filepath.Join(t.TempDir(), "out.zip")
	globalOption.Archive = flags.Filename(outzip)
	cmd := ZipSort{SortBy: "none"}
	if err := cmd.Execute([]string{"/no/such/input.zip"}); err == nil {
		t.Error("expected error opening a nonexistent input zip")
	}
}

func readZipContents(t *testing.T, path string) map[string]string {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal("open zip", path, err)
	}
	defer zr.Close()
	got := make(map[string]string, len(zr.File))
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal("open entry", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal("read entry", f.Name, err)
		}
		got[f.Name] = string(data)
	}
	return got
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal("readdir", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestZipSortExecuteSameFile(t *testing.T) {
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false

	dir := t.TempDir()
	inzip := filepath.Join(dir, "a.zip")
	writeSortTestZip(t, inzip, []zipSortTestEntry{
		{name: "c.txt", content: "CCCCCC", mod: time.Unix(100, 0)},
		{name: "a.txt", content: "AAAA", mod: time.Unix(300, 0)},
		{name: "b.txt", content: "BB", mod: time.Unix(200, 0)},
	})
	want := readZipContents(t, inzip)

	globalOption.Archive = flags.Filename(inzip)
	cmd := ZipSort{SortBy: "name"}
	if err := cmd.Execute([]string{inzip}); err != nil {
		t.Fatal("execute", err)
	}

	got := readZipContents(t, inzip)
	if len(got) != len(want) {
		t.Fatalf("entry count changed: got %d, want %d", len(got), len(want))
	}
	for name, content := range want {
		if got[name] != content {
			t.Errorf("entry %s: got %q, want %q", name, got[name], content)
		}
	}
	names := readZipNamesInOrder(t, inzip)
	if len(names) != 3 || names[0] != "a.txt" || names[1] != "b.txt" || names[2] != "c.txt" {
		t.Errorf("unexpected order after sorting in place: %v", names)
	}
	if got := dirNames(t, dir); len(got) != 1 || got[0] != "a.zip" {
		t.Errorf("temp file left in output directory: %v", got)
	}
}

func TestZipSortExecutePreservesOutputOnError(t *testing.T) {
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false

	broken := filepath.Join(t.TempDir(), "broken.zip")
	if err := os.WriteFile(broken, []byte("this is not a zip"), 0o644); err != nil {
		t.Fatal("write broken zip", err)
	}

	tests := []struct {
		name  string
		input string
	}{
		{name: "missing input", input: filepath.Join(t.TempDir(), "no-such-input.zip")},
		{name: "broken zip", input: broken},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			outdir := t.TempDir()
			outzip := filepath.Join(outdir, "out.zip")
			original := []byte("EXISTING OUTPUT BYTES")
			if err := os.WriteFile(outzip, original, 0o644); err != nil {
				t.Fatal("write existing output", err)
			}
			globalOption.Archive = flags.Filename(outzip)
			cmd := ZipSort{SortBy: "name"}
			if err := cmd.Execute([]string{tc.input}); err == nil {
				t.Error("expected an error")
			}
			got, err := os.ReadFile(outzip)
			if err != nil {
				t.Fatal("read output", err)
			}
			if !bytes.Equal(got, original) {
				t.Errorf("existing output changed: got %q, want %q", got, original)
			}
			if names := dirNames(t, outdir); len(names) != 1 || names[0] != "out.zip" {
				t.Errorf("temp file left in output directory: %v", names)
			}
		})
	}
}

func TestZipSortExecuteWriteFailureLeavesNoTempFile(t *testing.T) {
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false

	inzip := filepath.Join(t.TempDir(), "in.zip")
	writeSortTestZip(t, inzip, []zipSortTestEntry{
		{name: "a.txt", content: "AAAA", mod: time.Unix(100, 0)},
		{name: "b.txt", content: "BBBB", mod: time.Unix(200, 0)},
	})
	// Corrupt the local header of the first entry: zip.OpenReader reads the
	// central directory, so opening the input succeeds, but OpenRaw fails
	// after the output has started.
	data, err := os.ReadFile(inzip)
	if err != nil {
		t.Fatal("read input", err)
	}
	copy(data[0:4], "XXXX")
	if err = os.WriteFile(inzip, data, 0o644); err != nil {
		t.Fatal("write corrupt input", err)
	}

	outdir := t.TempDir()
	outzip := filepath.Join(outdir, "out.zip")
	original := []byte("EXISTING OUTPUT BYTES")
	if err := os.WriteFile(outzip, original, 0o644); err != nil {
		t.Fatal("write existing output", err)
	}
	globalOption.Archive = flags.Filename(outzip)
	cmd := ZipSort{SortBy: "name"}
	if err := cmd.Execute([]string{inzip}); err == nil {
		t.Error("expected an error from the corrupt local header")
	}
	got, err := os.ReadFile(outzip)
	if err != nil {
		t.Fatal("read output", err)
	}
	if !bytes.Equal(got, original) {
		t.Errorf("existing output changed: got %q, want %q", got, original)
	}
	if names := dirNames(t, outdir); len(names) != 1 || names[0] != "out.zip" {
		t.Errorf("temp file left in output directory: %v", names)
	}
}

func TestZipSortExecuteSelfIsExecutable(t *testing.T) {
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()

	inzip := filepath.Join(t.TempDir(), "in.zip")
	writeSortTestZip(t, inzip, []zipSortTestEntry{
		{name: "a.txt", content: "AAAA", mod: time.Unix(100, 0)},
	})
	outdir := t.TempDir()
	outzip := filepath.Join(outdir, "self.zip")
	globalOption.Archive = flags.Filename(outzip)
	globalOption.Self = true
	cmd := ZipSort{SortBy: "name"}
	if err := cmd.Execute([]string{inzip}); err != nil {
		t.Fatal("execute", err)
	}
	st, err := os.Stat(outzip)
	if err != nil {
		t.Fatal("stat output", err)
	}
	if st.Mode()&0o111 == 0 {
		t.Errorf("self output should be executable: %v", st.Mode())
	}
	if st.Size() == 0 {
		t.Error("self output is empty")
	}
	if names := readZipNamesInOrder(t, outzip); len(names) != 1 || names[0] != "a.txt" {
		t.Errorf("unexpected entries in self output: %v", names)
	}
	if names := dirNames(t, outdir); len(names) != 1 || names[0] != "self.zip" {
		t.Errorf("temp file left in output directory: %v", names)
	}
}

func TestZipSortPreservesOutputMode(t *testing.T) {
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false

	inzip := filepath.Join(t.TempDir(), "in.zip")
	writeSortTestZip(t, inzip, []zipSortTestEntry{
		{name: "a.txt", content: "AAAA", mod: time.Unix(100, 0)},
	})

	t.Run("existing output mode is preserved", func(t *testing.T) {
		outdir := t.TempDir()
		outzip := filepath.Join(outdir, "out.zip")
		if err := os.WriteFile(outzip, []byte("old"), 0o600); err != nil {
			t.Fatal("write existing output", err)
		}
		if err := os.Chmod(outzip, 0o600); err != nil {
			t.Fatal("chmod existing output", err)
		}
		globalOption.Archive = flags.Filename(outzip)
		cmd := ZipSort{SortBy: "name"}
		if err := cmd.Execute([]string{inzip}); err != nil {
			t.Fatal("execute", err)
		}
		st, err := os.Stat(outzip)
		if err != nil {
			t.Fatal("stat output", err)
		}
		if mode := st.Mode().Perm(); mode != 0o600 {
			t.Errorf("existing output mode = %v, want 0600", mode)
		}
		if names := dirNames(t, outdir); len(names) != 1 || names[0] != "out.zip" {
			t.Errorf("temp file left in output directory: %v", names)
		}
	})

	t.Run("new output default mode", func(t *testing.T) {
		outdir := t.TempDir()
		outzip := filepath.Join(outdir, "out.zip")
		globalOption.Archive = flags.Filename(outzip)
		cmd := ZipSort{SortBy: "name"}
		if err := cmd.Execute([]string{inzip}); err != nil {
			t.Fatal("execute", err)
		}
		st, err := os.Stat(outzip)
		if err != nil {
			t.Fatal("stat output", err)
		}
		if mode := st.Mode().Perm(); mode != 0o644 {
			t.Errorf("new output mode = %v, want 0644", mode)
		}
	})
}

func TestZipSortOutputFailure(t *testing.T) {
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false

	inzip := filepath.Join(t.TempDir(), "in.zip")
	writeSortTestZip(t, inzip, []zipSortTestEntry{
		{name: "a.txt", content: "AAAA", mod: time.Unix(100, 0)},
	})
	tests := []struct {
		name    string
		fake    *fakeTempFile
		wantErr error
	}{
		{name: "write failure", fake: &fakeTempFile{failAll: true}, wantErr: errFakeWrite},
		{name: "zip writer close failure", fake: &fakeTempFile{failOn: []byte("PK\x01\x02")}, wantErr: errFakeWrite},
		{name: "temp file close failure", fake: &fakeTempFile{closeErr: errFakeClose}, wantErr: errFakeClose},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			outdir := t.TempDir()
			outzip := filepath.Join(outdir, "out.zip")
			original := []byte("EXISTING OUTPUT BYTES")
			if err := os.WriteFile(outzip, original, 0o644); err != nil {
				t.Fatal("write existing output", err)
			}
			useFakeOutput(t, tc.fake)
			globalOption.Archive = flags.Filename(outzip)
			cmd := ZipSort{SortBy: "name"}
			err := cmd.Execute([]string{inzip})
			if err == nil {
				t.Fatal("expected an error")
			}
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("Execute error = %v, want %v", err, tc.wantErr)
			}
			got, err := os.ReadFile(outzip)
			if err != nil {
				t.Fatal("read output", err)
			}
			if !bytes.Equal(got, original) {
				t.Errorf("existing output changed: got %q, want %q", got, original)
			}
			if names := dirNames(t, outdir); len(names) != 1 || names[0] != "out.zip" {
				t.Errorf("temp file left in output directory: %v", names)
			}
		})
	}
}

func TestZipSortExecuteOutputErrors(t *testing.T) {
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	t.Cleanup(func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	})

	tests := []struct {
		name    string
		entry   zipSortTestEntry
		missing bool
		self    bool
		fake    *fakeTempFile
	}{
		{
			name:    "output directory missing",
			entry:   zipSortTestEntry{name: "a.txt", content: "AAAA", mod: time.Unix(100, 0)},
			missing: true,
		},
		{
			name:  "prepare output error",
			entry: zipSortTestEntry{name: "a.txt", content: "AAAA", mod: time.Unix(100, 0)},
			self:  true,
			fake:  &fakeTempFile{failAll: true},
		},
		{
			name:  "create raw error",
			entry: zipSortTestEntry{name: strings.Repeat("n", 5000) + ".txt", content: "AAAA", mod: time.Unix(100, 0)},
			fake:  &fakeTempFile{failAll: true},
		},
		{
			name:  "copy data error",
			entry: zipSortTestEntry{name: "big.txt", content: strings.Repeat("A", 5000), mod: time.Unix(100, 0)},
			fake:  &fakeTempFile{failAll: true},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			inzip := filepath.Join(t.TempDir(), "in.zip")
			writeSortTestZip(t, inzip, []zipSortTestEntry{tc.entry})
			globalOption.Self = tc.self
			if tc.missing {
				globalOption.Archive = flags.Filename(filepath.Join(t.TempDir(), "missing", "out.zip"))
			} else {
				globalOption.Archive = flags.Filename(filepath.Join(t.TempDir(), "out.zip"))
			}
			if tc.fake != nil {
				useFakeOutput(t, tc.fake)
			}
			cmd := ZipSort{SortBy: "none"}
			if err := cmd.Execute([]string{inzip}); err == nil {
				t.Fatal("expected Execute to fail")
			}
		})
	}
}

func TestZipSortSkipsDirectoryEntry(t *testing.T) {
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	t.Cleanup(func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	})
	globalOption.Self = false

	input := filepath.Join(t.TempDir(), "in.zip")
	f, err := os.Create(input)
	if err != nil {
		t.Fatal("create", err)
	}
	zw := zip.NewWriter(f)
	dirh := &zip.FileHeader{Name: "sub/", Method: zip.Store}
	dirh.SetMode(os.ModeDir | 0o755)
	if _, err := zw.CreateHeader(dirh); err != nil {
		t.Fatal("create dir", err)
	}
	fw, err := zw.CreateHeader(&zip.FileHeader{Name: "sub/a.txt", Method: zip.Store})
	if err != nil {
		t.Fatal("create file", err)
	}
	if _, err := fw.Write([]byte("AAAA")); err != nil {
		t.Fatal("write file", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal("close zip", err)
	}
	if err := f.Close(); err != nil {
		t.Fatal("close file", err)
	}
	outzip := filepath.Join(t.TempDir(), "out.zip")
	globalOption.Archive = flags.Filename(outzip)
	cmd := ZipSort{SortBy: "name"}
	if err := cmd.Execute([]string{input}); err != nil {
		t.Fatal("execute", err)
	}
	got := readZipNamesInOrder(t, outzip)
	if len(got) != 1 || got[0] != "sub/a.txt" {
		t.Errorf("output entries = %v, want [sub/a.txt]", got)
	}
}

func TestZipSortSelfOverwriteRunningBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("cannot replace a running executable on windows")
	}
	dir := t.TempDir()
	prog := filepath.Join(dir, "ziphttp-self")
	copyTestBinary(t, prog)

	inzip := filepath.Join(t.TempDir(), "in.zip")
	writeSortTestZip(t, inzip, []zipSortTestEntry{
		{name: "a.txt", content: "AAAA", mod: time.Unix(100, 0)},
	})
	cmd := exec.Command(prog, "-test.run=^TestZipSortSelfOverwriteHelper$")
	cmd.Env = append(os.Environ(),
		"ZIPHTTP_TEST_SORT_SELF=1",
		"ZIPHTTP_TEST_SORT_SELF_INPUT="+inzip,
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("helper process failed: %v\n%s", err, output)
	}
	zr, err := zip.OpenReader(prog)
	if err != nil {
		t.Fatal("self output is not a zip", err)
	}
	defer zr.Close()
	if len(zr.File) != 1 || zr.File[0].Name != "a.txt" {
		t.Errorf("unexpected entries in self output: %v", zr.File)
	}
	st, err := os.Stat(prog)
	if err != nil {
		t.Fatal("stat output", err)
	}
	if st.Mode()&0o111 == 0 {
		t.Errorf("self output should be executable: %v", st.Mode())
	}
	if names := dirNames(t, dir); len(names) != 1 || names[0] != "ziphttp-self" {
		t.Errorf("unexpected files in output directory: %v", names)
	}
}

func TestZipSortSelfOverwriteHelper(t *testing.T) {
	if os.Getenv("ZIPHTTP_TEST_SORT_SELF") != "1" {
		t.Skip("helper for TestZipSortSelfOverwriteRunningBinary")
	}
	input := os.Getenv("ZIPHTTP_TEST_SORT_SELF_INPUT")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal("executable", err)
	}
	globalOption.Self = true
	globalOption.Archive = flags.Filename(exe)
	cmd := ZipSort{SortBy: "name"}
	if err := cmd.Execute([]string{input}); err != nil {
		t.Fatalf("self overwrite failed: %v", err)
	}
}

func TestZipSortExecute(t *testing.T) {
	inzip := prepare_testzip(t)
	tests := []struct {
		name   string
		cmd    ZipSort
		inputs []string
	}{
		{name: "sort by name", cmd: ZipSort{SortBy: "name"}, inputs: []string{inzip}},
		{name: "sort by time reverse", cmd: ZipSort{SortBy: "time", Reverse: true}, inputs: []string{inzip}},
		{name: "sort by usize", cmd: ZipSort{SortBy: "usize"}, inputs: []string{inzip}},
		{name: "sort by csize reverse", cmd: ZipSort{SortBy: "csize", Reverse: true}, inputs: []string{inzip}},
		{name: "sort none with exclude", cmd: ZipSort{SortBy: "none", Exclude: []string{"512b*"}}, inputs: []string{inzip}},
	}

	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false

	for idx, tc := range tests {
		outzip := filepath.Join(t.TempDir(), "sorted-"+tc.name+".zip")
		globalOption.Archive = flags.Filename(outzip)
		if err := tc.cmd.Execute(tc.inputs); err != nil {
			t.Error("execute", idx, tc.name, err)
			continue
		}
		st, err := os.Stat(outzip)
		if err != nil {
			t.Error("stat output", idx, tc.name, err)
			continue
		}
		if st.Size() == 0 {
			t.Error("empty output", idx, tc.name)
		}
	}
}

func TestZipSortRejectsEnvArchiveOutput(t *testing.T) {
	inzip := filepath.Join(t.TempDir(), "in.zip")
	writeSortTestZip(t, inzip, []zipSortTestEntry{
		{name: "a.txt", content: "AAAA", mod: time.Unix(100, 0)},
	})
	envdir := t.TempDir()
	envzip := filepath.Join(envdir, "served.zip")
	writeSortTestZip(t, envzip, []zipSortTestEntry{
		{name: "old.txt", content: "OLD", mod: time.Unix(100, 0)},
	})
	before, err := os.ReadFile(envzip)
	if err != nil {
		t.Fatal("read env archive", err)
	}
	t.Setenv("ZIPHTTP_ARCHIVE", envzip)
	_, stderr := runcmd_test(t, []string{"ziphttp", "zipsort", inzip}, 1)
	if !strings.Contains(stderr, "ZIPHTTP_ARCHIVE") {
		t.Errorf("stderr does not mention ZIPHTTP_ARCHIVE: %s", stderr)
	}
	after, err := os.ReadFile(envzip)
	if err != nil {
		t.Fatal("read env archive after", err)
	}
	if !bytes.Equal(after, before) {
		t.Error("ZIPHTTP_ARCHIVE archive was modified")
	}
	if names := dirNames(t, envdir); len(names) != 1 || names[0] != "served.zip" {
		t.Errorf("files left in env archive directory: %v", names)
	}
}

func TestZipSortExplicitArchiveOverridesEnv(t *testing.T) {
	inzip := filepath.Join(t.TempDir(), "in.zip")
	writeSortTestZip(t, inzip, []zipSortTestEntry{
		{name: "a.txt", content: "AAAA", mod: time.Unix(100, 0)},
	})
	envdir := t.TempDir()
	envzip := filepath.Join(envdir, "served.zip")
	writeSortTestZip(t, envzip, []zipSortTestEntry{
		{name: "old.txt", content: "OLD", mod: time.Unix(100, 0)},
	})
	before, err := os.ReadFile(envzip)
	if err != nil {
		t.Fatal("read env archive", err)
	}
	t.Setenv("ZIPHTTP_ARCHIVE", envzip)
	outzip := filepath.Join(t.TempDir(), "out.zip")
	runcmd_test(t, []string{"ziphttp", "zipsort", "-f", outzip, inzip}, 0)
	got := readZipNamesInOrder(t, outzip)
	if len(got) != 1 || got[0] != "a.txt" {
		t.Errorf("output entries = %v, want [a.txt]", got)
	}
	after, err := os.ReadFile(envzip)
	if err != nil {
		t.Fatal("read env archive after", err)
	}
	if !bytes.Equal(after, before) {
		t.Error("ZIPHTTP_ARCHIVE archive was modified")
	}
}
