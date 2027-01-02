package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"errors"
	"hash/crc32"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jessevdk/go-flags"
)

func TestSafeOutputPathNormal(t *testing.T) {
	base := t.TempDir()
	got, err := safeOutputPath(base, "a/b.txt")
	if err != nil {
		t.Fatal(err)
	}
	baseResolved, err := filepath.EvalSymlinks(base)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(baseResolved, "a", "b.txt")
	if got != want {
		t.Fatalf("path mismatch: got=%s want=%s", got, want)
	}
}

func TestSafeOutputPathTraversal(t *testing.T) {
	base := t.TempDir()
	if _, err := safeOutputPath(base, "../x"); err == nil {
		t.Fatal("expected traversal error")
	}
}

func TestSafeOutputPathAbsolute(t *testing.T) {
	base := t.TempDir()
	if _, err := safeOutputPath(base, "/tmp/x"); err == nil {
		t.Fatal("expected absolute path error")
	}
}

func TestSafeOutputPathRejectSymlinkComponent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink behavior differs on windows")
	}
	base := t.TempDir()
	target := t.TempDir()
	link := filepath.Join(base, "a")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink not available: %v", err)
	}
	_, err := safeOutputPath(base, filepath.Join("a", "passwd"))
	if err == nil {
		t.Fatal("expected symlink component error")
	}
	if !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestZiptoGzipNameSize(t *testing.T) {
	t.Parallel()
	cmd := ZiptoGzip{}
	tdata := []struct {
		name    string
		method  uint16
		fname   string
		csize   uint64
		usize   uint64
		expName string
		expSize uint64
	}{
		{"deflate", zip.Deflate, "a.txt", 10, 100, "a.txt.gz", 10 + GzipHeaderSize + GzipFooterSize},
		{"brotli", Brotli, "b.txt", 20, 200, "b.txt.br", 20},
		{"zstd", Zstd, "c.txt", 30, 300, "c.txt.zstd", 30},
		{"lzma", Lzma, "d.txt", 40, 400, "d.txt.lzma", 40},
		{"bzip2", Bzip2, "e.txt", 50, 500, "e.txt.bz2", 50},
		{"xz", Xz, "f.txt", 60, 600, "f.txt.xz", 60},
		{"jpeg", Jpeg, "g.txt", 70, 700, "g.txt.jpeg", 70},
		{"mp3", Mp3, "h.txt", 80, 800, "h.txt.mp3", 80},
		{"webpack", Webpack, "i.txt", 90, 900, "i.txt.wv", 90},
		{"store", zip.Store, "d.txt", 40, 400, "d.txt", 400},
	}
	for _, tt := range tdata {
		t.Run(tt.name, func(t *testing.T) {
			fi := &zip.File{FileHeader: zip.FileHeader{Name: tt.fname, Method: tt.method, CompressedSize64: tt.csize, UncompressedSize64: tt.usize}}
			name, size := cmd.namesize(fi)
			if name != tt.expName {
				t.Error("name", name, tt.expName)
			}
			if size != tt.expSize {
				t.Error("size", size, tt.expSize)
			}
		})
	}
}

func TestZiptoGzipOutput(t *testing.T) {
	t.Parallel()
	zipname := prepare_testzip(t)
	zf, err := zip.OpenReader(zipname)
	if err != nil {
		t.Error("open zip", err)
		return
	}
	defer zf.Close()

	cmd := ZiptoGzip{}
	for _, fi := range zf.File {
		buf := &bytes.Buffer{}
		written, err := cmd.output(fi, buf)
		if err != nil {
			t.Error("output", fi.Name, fi.Method, err)
			continue
		}
		if written == 0 {
			t.Error("no output", fi.Name, fi.Method)
		}
	}
}

func TestZiptoGzipExecuteTar(t *testing.T) {
	zipname := prepare_testzip(t)
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false
	globalOption.Archive = flags.Filename(zipname)

	for _, tf := range []string{"GNU", "PAX", "USTAR"} {
		out := filepath.Join(t.TempDir(), "out-"+tf+".tar")
		cmd := ZiptoGzip{All: true, Tar: out, TarFormat: tf}
		if err := cmd.Execute([]string{"4kb.txt"}); err != nil {
			t.Error("execute", tf, err)
			continue
		}
		st, err := os.Stat(out)
		if err != nil {
			t.Error("stat", tf, err)
			continue
		}
		if st.Size() == 0 {
			t.Error("empty tar", tf)
		}
	}
}

func TestZiptoGzipExecuteNoArchive(t *testing.T) {
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false
	globalOption.Archive = flags.Filename("/not/found/archive.zip")

	cmd := ZiptoGzip{All: true}
	if err := cmd.Execute(nil); err == nil {
		t.Error("expected error")
	}
}

func TestZiptoGzipOutputRawMethod(t *testing.T) {
	t.Parallel()
	zipname := filepath.Join(t.TempDir(), "rawmethod.zip")
	raw := []byte("raw-brotli-stream")
	if err := createRawMethodZip(zipname, Brotli, "raw.dat", raw); err != nil {
		t.Error("create raw zip", err)
		return
	}
	zf, err := zip.OpenReader(zipname)
	if err != nil {
		t.Error("open zip", err)
		return
	}
	defer zf.Close()
	if len(zf.File) != 1 {
		t.Error("file count", len(zf.File))
		return
	}
	buf := &bytes.Buffer{}
	cmd := ZiptoGzip{}
	written, err := cmd.output(zf.File[0], buf)
	if err != nil {
		t.Error("output", err)
		return
	}
	if written != int64(len(raw)) {
		t.Error("written", written)
	}
	if !bytes.Equal(buf.Bytes(), raw) {
		t.Error("raw mismatch", buf.Bytes())
	}
}

func TestZiptoGzipExecuteSkipSuspiciousAndStore(t *testing.T) {
	td := t.TempDir()
	zipname := filepath.Join(td, "input.zip")
	f, err := os.Create(zipname)
	if err != nil {
		t.Error("create zip", err)
		return
	}
	zw := zip.NewWriter(f)
	if w, err := zw.CreateHeader(&zip.FileHeader{Name: "safe.txt", Method: zip.Store, Modified: time.Unix(1, 0)}); err != nil {
		t.Error("create safe", err)
		_ = zw.Close()
		_ = f.Close()
		return
	} else if _, err := w.Write([]byte("safe")); err != nil {
		t.Error("write safe", err)
		_ = zw.Close()
		_ = f.Close()
		return
	}
	if w, err := zw.CreateHeader(&zip.FileHeader{Name: "../evil.txt", Method: zip.Deflate, Modified: time.Unix(1, 0)}); err != nil {
		t.Error("create evil", err)
		_ = zw.Close()
		_ = f.Close()
		return
	} else if _, err := w.Write([]byte("evil")); err != nil {
		t.Error("write evil", err)
		_ = zw.Close()
		_ = f.Close()
		return
	}
	if err := zw.Close(); err != nil {
		t.Error("close writer", err)
		_ = f.Close()
		return
	}
	if err := f.Close(); err != nil {
		t.Error("close file", err)
		return
	}

	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	oldwd, err := os.Getwd()
	if err != nil {
		t.Error("getwd", err)
		return
	}
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
		_ = os.Chdir(oldwd)
	}()
	globalOption.Self = false
	globalOption.Archive = flags.Filename(zipname)
	if err := os.Chdir(td); err != nil {
		t.Error("chdir", err)
		return
	}

	cmd := ZiptoGzip{All: false}
	if err := cmd.Execute(nil); err != nil {
		t.Error("execute", err)
		return
	}

	entries, err := os.ReadDir(td)
	if err != nil {
		t.Error("readdir", err)
		return
	}
	if len(entries) != 1 {
		t.Error("unexpected output file count", len(entries))
		return
	}
	if entries[0].Name() != "input.zip" {
		t.Error("unexpected output file", entries[0].Name())
	}
}

func TestZiptoGzipExecuteLogsSkippedCount(t *testing.T) {
	td := t.TempDir()
	zipname := filepath.Join(td, "input.zip")
	createDirEntryZip(t, zipname)

	tests := []struct {
		name string
		all  bool
		want string
	}{
		{name: "without all", all: false, want: "count=1"},
		{name: "with all", all: true, want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			oldArchive := globalOption.Archive
			oldSelf := globalOption.Self
			defer func() {
				globalOption.Archive = oldArchive
				globalOption.Self = oldSelf
			}()
			globalOption.Self = false
			globalOption.Archive = flags.Filename(zipname)

			var buf bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
			defer slog.SetDefault(old)

			out := filepath.Join(t.TempDir(), "out.tar")
			cmd := ZiptoGzip{All: tc.all, Tar: out, TarFormat: "GNU"}
			if err := cmd.Execute(nil); err != nil {
				t.Fatal("execute", err)
			}
			logs := buf.String()
			if tc.want == "" {
				if strings.Contains(logs, "skipped entries") {
					t.Errorf("unexpected skipped log: %s", logs)
				}
				return
			}
			if !strings.Contains(logs, "skipped entries") || !strings.Contains(logs, tc.want) {
				t.Errorf("log %q does not contain skipped entries and %q", logs, tc.want)
			}
		})
	}
}

func TestZiptoGzipExecuteTarStdout(t *testing.T) {
	zipname := prepare_testzip(t)
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false
	globalOption.Archive = flags.Filename(zipname)

	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal("pipe", err)
	}
	os.Stdout = w
	defer func() { os.Stdout = oldStdout }()

	cmd := ZiptoGzip{All: true, Tar: "-", TarFormat: "GNU"}
	execErr := cmd.Execute([]string{"4kb.txt"})
	if cerr := w.Close(); cerr != nil {
		t.Error("close pipe writer", cerr)
	}
	os.Stdout = oldStdout
	if execErr != nil {
		t.Error("execute", execErr)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		t.Error("read stdout", err)
	}
	if len(data) == 0 {
		t.Error("expected tar bytes written to stdout")
	}
}

func TestZiptoGzipExecuteArgsFilter(t *testing.T) {
	td := t.TempDir()
	zipname := filepath.Join(td, "input.zip")
	f, err := os.Create(zipname)
	if err != nil {
		t.Fatal("create zip", err)
	}
	zw := zip.NewWriter(f)
	for _, name := range []string{"keep.txt", "skip.txt"} {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Unix(1, 0)})
		if err != nil {
			t.Fatal("create header", name, err)
		}
		if _, err := w.Write([]byte(name)); err != nil {
			t.Fatal("write", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal("close writer", err)
	}
	if err := f.Close(); err != nil {
		t.Fatal("close file", err)
	}

	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	oldwd, err := os.Getwd()
	if err != nil {
		t.Fatal("getwd", err)
	}
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
		_ = os.Chdir(oldwd)
	}()
	globalOption.Self = false
	globalOption.Archive = flags.Filename(zipname)
	outdir := t.TempDir()
	if err := os.Chdir(outdir); err != nil {
		t.Fatal("chdir", err)
	}

	cmd := ZiptoGzip{All: true}
	if err := cmd.Execute([]string{"keep.txt"}); err != nil {
		t.Fatal("execute", err)
	}
	if _, err := os.Stat(filepath.Join(outdir, "keep.txt.gz")); err != nil {
		t.Error("expected matching file to be extracted", err)
	}
	if _, err := os.Stat(filepath.Join(outdir, "skip.txt.gz")); err == nil {
		t.Error("non-matching file should not have been extracted")
	}
}

func TestZiptoGzipExecuteRejectsAbsoluteEntryPath(t *testing.T) {
	td := t.TempDir()
	zipname := filepath.Join(td, "input.zip")
	f, err := os.Create(zipname)
	if err != nil {
		t.Fatal("create zip", err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.CreateHeader(&zip.FileHeader{Name: "/etc/evil.txt", Method: zip.Deflate, Modified: time.Unix(1, 0)})
	if err != nil {
		t.Fatal("create header", err)
	}
	if _, err := w.Write([]byte("evil")); err != nil {
		t.Fatal("write", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal("close writer", err)
	}
	if err := f.Close(); err != nil {
		t.Fatal("close file", err)
	}

	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	oldwd, err := os.Getwd()
	if err != nil {
		t.Fatal("getwd", err)
	}
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
		_ = os.Chdir(oldwd)
	}()
	globalOption.Self = false
	globalOption.Archive = flags.Filename(zipname)
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal("chdir", err)
	}

	cmd := ZiptoGzip{All: true}
	if err := cmd.Execute(nil); err == nil {
		t.Error("expected safeOutputPath to reject an absolute entry name")
	}
	if _, err := os.Stat("/etc/evil.txt.gz"); err == nil {
		t.Fatal("SECURITY: file escaped the output directory")
	}
}

func createDirEntryZip(t *testing.T, path string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal("create zip", err)
	}
	zw := zip.NewWriter(f)
	entries := []struct {
		name   string
		method uint16
		body   string
		dir    bool
	}{
		{name: "a/", method: zip.Store, dir: true},
		{name: "a/stored.txt", method: zip.Store, body: "stored"},
		{name: "b/", method: zip.Deflate, dir: true},
		{name: "b/deflated.txt", method: zip.Deflate, body: "deflated"},
	}
	for _, e := range entries {
		fh := &zip.FileHeader{Name: e.name, Method: e.method, Modified: time.Unix(1, 0)}
		if e.dir {
			fh.SetMode(os.ModeDir | 0o755)
		}
		w, err := zw.CreateHeader(fh)
		if err != nil {
			t.Fatal("create header", e.name, err)
		}
		if e.body != "" {
			if _, err := w.Write([]byte(e.body)); err != nil {
				t.Fatal("write", e.name, err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal("close writer", err)
	}
	if err := f.Close(); err != nil {
		t.Fatal("close file", err)
	}
}

func TestZiptoGzipExecuteSkipsDirectoryEntriesFile(t *testing.T) {
	td := t.TempDir()
	zipname := filepath.Join(td, "dirs.zip")
	createDirEntryZip(t, zipname)

	outdir := t.TempDir()
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	oldwd, err := os.Getwd()
	if err != nil {
		t.Fatal("getwd", err)
	}
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
		_ = os.Chdir(oldwd)
	}()
	globalOption.Self = false
	globalOption.Archive = flags.Filename(zipname)
	if err := os.Chdir(outdir); err != nil {
		t.Fatal("chdir", err)
	}

	cmd := ZiptoGzip{All: true}
	if err := cmd.Execute(nil); err != nil {
		t.Fatalf("execute: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(outdir, "a", "stored.txt"))
	if err != nil {
		t.Fatalf("read a/stored.txt: %v", err)
	}
	if string(got) != "stored" {
		t.Errorf("a/stored.txt content = %q, want %q", string(got), "stored")
	}
	if st, err := os.Stat(filepath.Join(outdir, "a")); err != nil {
		t.Errorf("stat a: %v", err)
	} else if !st.IsDir() {
		t.Error("a must be a directory, not a regular file")
	}
	if _, err := os.Stat(filepath.Join(outdir, "a", ".gz")); err == nil {
		t.Error("a/.gz must not be created for a directory entry")
	}
	st, err := os.Stat(filepath.Join(outdir, "b", "deflated.txt.gz"))
	if err != nil {
		t.Fatalf("stat b/deflated.txt.gz: %v", err)
	}
	if st.Size() == 0 {
		t.Error("b/deflated.txt.gz is empty")
	}
	if _, err := os.Stat(filepath.Join(outdir, "b", ".gz")); err == nil {
		t.Error("b/.gz must not be created for a directory entry")
	}
}

func TestZiptoGzipExecuteSkipsDirectoryEntriesTar(t *testing.T) {
	td := t.TempDir()
	zipname := filepath.Join(td, "dirs.zip")
	createDirEntryZip(t, zipname)

	out := filepath.Join(t.TempDir(), "out.tar")
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false
	globalOption.Archive = flags.Filename(zipname)

	cmd := ZiptoGzip{All: true, Tar: out, TarFormat: "GNU"}
	if err := cmd.Execute(nil); err != nil {
		t.Fatalf("execute: %v", err)
	}

	f, err := os.Open(out)
	if err != nil {
		t.Fatal("open tar", err)
	}
	defer f.Close()
	tr := tar.NewReader(f)
	var names []string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("read tar: %v", err)
		}
		names = append(names, hdr.Name)
	}
	want := []string{"a/stored.txt", "b/deflated.txt.gz"}
	if len(names) != len(want) {
		t.Fatalf("tar entries = %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Errorf("tar entry %d = %q, want %q", i, names[i], want[i])
		}
	}
}

func createRawMethodZip(path string, method uint16, name string, raw []byte) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	fh := zip.FileHeader{
		Name:               name,
		Method:             method,
		Modified:           time.Unix(1, 0),
		CompressedSize64:   uint64(len(raw)),
		UncompressedSize64: uint64(len(raw)),
		CRC32:              crc32.ChecksumIEEE(raw),
	}
	w, err := zw.CreateRaw(&fh)
	if err != nil {
		_ = zw.Close()
		return err
	}
	if _, err = w.Write(raw); err != nil {
		_ = zw.Close()
		return err
	}
	return zw.Close()
}

func TestSafeOutputPathInvalidNames(t *testing.T) {
	base := t.TempDir()
	tests := []struct {
		name    string
		baseDir string
		target  string
	}{
		{name: "empty", baseDir: base, target: ""},
		{name: "dot", baseDir: base, target: "."},
		{name: "dotdot", baseDir: base, target: ".."},
		{name: "missing base", baseDir: filepath.Join(base, "missing"), target: "a.txt"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := safeOutputPath(tc.baseDir, tc.target); err == nil {
				t.Errorf("safeOutputPath(%q, %q) succeeded, want error", tc.baseDir, tc.target)
			}
		})
	}
}

type tarCloseFailWriter struct {
	writeErr error
	closeErr error
}

func (w *tarCloseFailWriter) Write(p []byte) (int, error) {
	if w.writeErr != nil {
		return 0, w.writeErr
	}
	return len(p), nil
}

func (w *tarCloseFailWriter) Close() error {
	return w.closeErr
}

func TestZiptoGzipExecuteTarCloseErrors(t *testing.T) {
	errWrite := errors.New("simulated tar write failure")
	errClose := errors.New("simulated tar file close failure")
	tests := []struct {
		name string
		w    *tarCloseFailWriter
		want error
	}{
		{name: "tar writer close fails", w: &tarCloseFailWriter{writeErr: errWrite}, want: errWrite},
		{name: "tar file close fails", w: &tarCloseFailWriter{closeErr: errClose}, want: errClose},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			td := t.TempDir()
			zipname := filepath.Join(td, "input.zip")
			makeDeflateZip(t, zipname, map[string][]byte{"a.txt": []byte("a")})
			setZiptoGzipArchive(t, zipname)

			oldNewTarOutput := newTarOutput
			newTarOutput = func(string) (io.WriteCloser, error) { return tc.w, nil }
			t.Cleanup(func() { newTarOutput = oldNewTarOutput })

			// Filter out every entry so only the tar writers' Close runs.
			cmd := ZiptoGzip{All: true, Tar: filepath.Join(td, "out.tar"), TarFormat: "GNU"}
			err := cmd.Execute([]string{"missing.txt"})
			if !errors.Is(err, tc.want) {
				t.Fatalf("Execute error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestZiptoGzipExecuteTarOpenFailure(t *testing.T) {
	setZiptoGzipArchive(t, prepare_testzip(t))
	cmd := ZiptoGzip{All: true, Tar: filepath.Join(t.TempDir(), "missing", "out.tar"), TarFormat: "GNU"}
	if err := cmd.Execute(nil); err == nil {
		t.Fatal("expected an error when the tar destination cannot be created")
	}
}

func setZiptoGzipArchive(t *testing.T, zipname string) {
	t.Helper()
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	t.Cleanup(func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	})
	globalOption.Self = false
	globalOption.Archive = flags.Filename(zipname)
}

func makeDeflateZip(t *testing.T, path string, entries map[string][]byte) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal("create zip", err)
	}
	zw := zip.NewWriter(f)
	for name, content := range entries {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Unix(1, 0)})
		if err != nil {
			t.Fatal("create header", name, err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatal("write", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal("close writer", err)
	}
	if err := f.Close(); err != nil {
		t.Fatal("close file", err)
	}
}

func TestZiptoGzipExecuteTarHeaderFailure(t *testing.T) {
	td := t.TempDir()
	zipname := filepath.Join(td, "long.zip")
	makeDeflateZip(t, zipname, map[string][]byte{
		strings.Repeat("a", 120) + ".txt": []byte("long name"),
	})
	setZiptoGzipArchive(t, zipname)
	cmd := ZiptoGzip{All: true, Tar: filepath.Join(t.TempDir(), "out.tar"), TarFormat: "USTAR"}
	if err := cmd.Execute(nil); err == nil {
		t.Fatal("expected an error for a name that USTAR cannot encode")
	}
}

func TestZiptoGzipExecuteFileOutputErrors(t *testing.T) {
	tests := []struct {
		name    string
		entries map[string][]byte
		setup   func(t *testing.T, dir string)
	}{
		{
			name:    "mkdir blocked by file",
			entries: map[string][]byte{"blocker/a.txt": []byte("a")},
			setup: func(t *testing.T, dir string) {
				if err := os.WriteFile(filepath.Join(dir, "blocker"), []byte("x"), 0o600); err != nil {
					t.Fatal("write blocker", err)
				}
			},
		},
		{
			name:    "open file blocked by directory",
			entries: map[string][]byte{"blocked.txt": []byte("b")},
			setup: func(t *testing.T, dir string) {
				if err := os.Mkdir(filepath.Join(dir, "blocked.txt.gz"), 0o755); err != nil {
					t.Fatal("mkdir blocked", err)
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			td := t.TempDir()
			zipname := filepath.Join(td, "input.zip")
			makeDeflateZip(t, zipname, tc.entries)
			outdir := t.TempDir()
			tc.setup(t, outdir)
			setZiptoGzipArchive(t, zipname)
			oldwd, err := os.Getwd()
			if err != nil {
				t.Fatal("getwd", err)
			}
			defer func() { _ = os.Chdir(oldwd) }()
			if err := os.Chdir(outdir); err != nil {
				t.Fatal("chdir", err)
			}
			cmd := ZiptoGzip{All: true}
			if err := cmd.Execute(nil); err == nil {
				t.Fatal("expected Execute to fail")
			}
		})
	}
}

func TestZiptoGzipExecuteCopyError(t *testing.T) {
	td := t.TempDir()
	zipname := filepath.Join(td, "unsupported.zip")
	if err := createRawMethodZip(zipname, 9999, "raw.bin", []byte("data")); err != nil {
		t.Fatal("create raw zip", err)
	}
	setZiptoGzipArchive(t, zipname)

	t.Run("file output", func(t *testing.T) {
		outdir := t.TempDir()
		oldwd, err := os.Getwd()
		if err != nil {
			t.Fatal("getwd", err)
		}
		defer func() { _ = os.Chdir(oldwd) }()
		if err := os.Chdir(outdir); err != nil {
			t.Fatal("chdir", err)
		}
		cmd := ZiptoGzip{All: true}
		if err := cmd.Execute(nil); err == nil {
			t.Fatal("expected an error for an unsupported method entry")
		}
	})
	t.Run("tar output", func(t *testing.T) {
		cmd := ZiptoGzip{All: true, Tar: filepath.Join(t.TempDir(), "out.tar"), TarFormat: "GNU"}
		if err := cmd.Execute(nil); err == nil {
			t.Fatal("expected an error for an unsupported method entry")
		}
	})
}

func TestZiptoGzipExecuteGetwdError(t *testing.T) {
	oldwd, err := os.Getwd()
	if err != nil {
		t.Fatal("getwd", err)
	}
	defer func() { _ = os.Chdir(oldwd) }()
	td := t.TempDir()
	if err := os.Chdir(td); err != nil {
		t.Fatal("chdir", err)
	}
	if err := os.Remove(td); err != nil {
		t.Fatal("remove cwd", err)
	}
	setZiptoGzipArchive(t, filepath.Join(oldwd, "unused.zip"))
	cmd := ZiptoGzip{All: true}
	if err := cmd.Execute(nil); err == nil {
		t.Fatal("expected Getwd to fail in a removed directory")
	}
}

func TestZiptoGzipEnvArchiveInput(t *testing.T) {
	fname := filepath.Join(t.TempDir(), "env.zip")
	writeSortTestZip(t, fname, []zipSortTestEntry{
		{name: "a.txt", content: "AAAA", mod: time.Unix(100, 0)},
	})
	t.Setenv("ZIPHTTP_ARCHIVE", fname)
	stdout, _ := runcmd_test(t, []string{"ziphttp", "zip2gzip", "--all", "--tar", "-"}, 0)
	if !strings.Contains(stdout, "a.txt") {
		t.Error("env archive entry not extracted", stdout)
	}
}
