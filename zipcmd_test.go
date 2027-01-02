package main

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jessevdk/go-flags"
)

func TestZipCmd(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	fname := prepare_testzip(t)
	defer os.Remove(fname)
	zr0, err := zip.OpenReader(fname)
	if err != nil {
		t.Error("zipopen0", err)
		return
	}
	defer zr0.Close()
	crcmap := map[string]uint32{}
	for _, f := range zr0.File {
		crcmap[f.Name] = f.CRC32
	}
	tmpfile, err := os.CreateTemp(t.TempDir(), "")
	if err != nil {
		t.Error("mktemp-d", err)
		return
	}
	defer os.Remove(tmpfile.Name())

	zz := ZipCmd{
		Exclude: []string{"128m*"}, // skip 128mb.txt
		MinSize: 513,               // do not compress 512b.txt
		Method:  "zopfli",
	}
	globalOption.Archive = flags.Filename(tmpfile.Name())
	err = zz.Execute([]string{fname})
	if err != nil {
		t.Error("failed", err)
	}
	zr, err := zip.OpenReader(tmpfile.Name())
	if err != nil {
		t.Error("open", err)
	}
	for _, zf := range zr.File {
		if zf.Name == "128m.txt" {
			t.Error("exclude", zf)
		}
		if zf.Method != zip.Deflate && zf.Name != "512b.txt" {
			t.Error("deflate", zf)
		}
		if zf.Method != zip.Store && zf.Name == "512b.txt" {
			t.Error("store", zf)
		}
		if crcmap[zf.Name] != zf.CRC32 {
			t.Error("crc mismatch", zf.Name, zf.CRC32, crcmap[zf.Name])
		}
	}
}

func TestZipCmdNormal(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	fname := prepare_testzip(t)
	defer os.Remove(fname)
	zr0, err := zip.OpenReader(fname)
	if err != nil {
		t.Error("zipopen0", err)
		return
	}
	defer zr0.Close()
	crcmap := map[string]uint32{}
	for _, f := range zr0.File {
		crcmap[f.Name] = f.CRC32
	}
	tmpfile, err := os.CreateTemp(t.TempDir(), "")
	if err != nil {
		t.Error("mktemp-d", err)
		return
	}
	defer os.Remove(tmpfile.Name())

	zz := ZipCmd{
		Exclude: []string{"128m*"}, // skip 128mb.txt
		MinSize: 513,               // do not compress 512b.txt
		Method:  "deflate",
	}
	globalOption.Archive = flags.Filename(tmpfile.Name())
	err = zz.Execute([]string{fname})
	if err != nil {
		t.Error("failed", err)
	}
	zr, err := zip.OpenReader(tmpfile.Name())
	if err != nil {
		t.Error("open", err)
	}
	for _, zf := range zr.File {
		if zf.Name == "128m.txt" {
			t.Error("exclude", zf)
		}
		if zf.Method != zip.Deflate && zf.Name != "512b.txt" {
			t.Error("deflate", zf)
		}
		if zf.Method != zip.Store && zf.Name == "512b.txt" {
			t.Error("store", zf)
		}
		if crcmap[zf.Name] != zf.CRC32 {
			t.Error("crc mismatch", zf.Name, zf.CRC32, crcmap[zf.Name])
		}
	}
}

func TestZipCmdSiteMap(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	fname := prepare_testzip(t)
	defer os.Remove(fname)
	zr0, err := zip.OpenReader(fname)
	if err != nil {
		t.Error("zipopen0", err)
		return
	}
	defer zr0.Close()
	crcmap := map[string]uint32{}
	for _, f := range zr0.File {
		crcmap[f.Name] = f.CRC32
	}
	tmpfile, err := os.CreateTemp(t.TempDir(), "")
	if err != nil {
		t.Error("mktemp-d", err)
		return
	}
	defer os.Remove(tmpfile.Name())

	zz := ZipCmd{
		Exclude: []string{"128m*"}, // skip 128mb.txt
		MinSize: 513,               // do not compress 512b.txt
		Method:  "deflate",
		SiteMap: "http://example.com/path/",
		BaseURL: "http://example.com/path/",
	}
	globalOption.Archive = flags.Filename(tmpfile.Name())
	err = zz.Execute([]string{fname})
	if err != nil {
		t.Error("failed", err)
	}
	zr, err := zip.OpenReader(tmpfile.Name())
	if err != nil {
		t.Error("open", err)
	}
	var sitemapFile *zip.File
	for _, zf := range zr.File {
		if zf.Name == "sitemap.xml" {
			sitemapFile = zf
			continue
		}
		if zf.Name == "128m.txt" {
			t.Error("exclude", zf)
		}
		if zf.Method != zip.Deflate && zf.Name != "512b.txt" {
			t.Error("deflate", zf)
		}
		if zf.Method != zip.Store && zf.Name == "512b.txt" {
			t.Error("store", zf)
		}
		if crcmap[zf.Name] != zf.CRC32 {
			t.Error("crc mismatch", zf.Name, zf.CRC32, crcmap[zf.Name])
		}
	}
	if sitemapFile == nil {
		t.Fatal("no sitemap generated")
	}
	rc, err := sitemapFile.Open()
	if err != nil {
		t.Fatal("open sitemap.xml", err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal("read sitemap.xml", err)
	}
	if len(data) == 0 {
		t.Error("sitemap.xml is empty, expected marshaled XML content")
	}
	if !strings.Contains(string(data), "http://example.com/path/") {
		t.Errorf("sitemap.xml does not contain expected URL: %s", data)
	}
}

func TestZipCmdSiteMapIndex(t *testing.T) {
	const base = "https://example.com/"
	cases := []struct {
		name     string
		args     []string
		files    []string
		wantURLs []string
	}{
		{
			name:     "custom index omits top.html",
			args:     []string{"--index", "top.html"},
			files:    []string{"top.html", "guide/top.html", "sub/index.html"},
			wantURLs: []string{base, base + "guide/", base + "sub/index.html"},
		},
		{
			name:     "default index omits index.html",
			args:     nil,
			files:    []string{"index.html", "guide/index.html", "sub/top.html"},
			wantURLs: []string{base, base + "guide/", base + "sub/top.html"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := t.TempDir()
			for _, f := range tc.files {
				p := filepath.Join(input, filepath.FromSlash(f))
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal("mkdir", err)
				}
				if err := os.WriteFile(p, []byte("hello "+f), 0o644); err != nil {
					t.Fatal("write", err)
				}
			}
			outzip := filepath.Join(t.TempDir(), "out.zip")
			args := []string{"ziphttp", "zip", "-f", outzip, "-s", "--sitemap", base}
			args = append(args, tc.args...)
			args = append(args, input)
			runcmd_test(t, args, 0)

			zr, err := zip.OpenReader(outzip)
			if err != nil {
				t.Fatal("open output", err)
			}
			defer zr.Close()
			var sitemapFile *zip.File
			for _, zf := range zr.File {
				if zf.Name == "sitemap.xml" {
					sitemapFile = zf
				}
			}
			if sitemapFile == nil {
				t.Fatal("no sitemap generated")
			}
			rc, err := sitemapFile.Open()
			if err != nil {
				t.Fatal("open sitemap.xml", err)
			}
			defer rc.Close()
			var sm SiteMapRoot
			if err := xml.NewDecoder(rc).Decode(&sm); err != nil {
				t.Fatal("decode sitemap.xml", err)
			}
			got := make(map[string]bool, len(sm.SiteList))
			for _, u := range sm.SiteList {
				got[u.URL] = true
			}
			if len(got) != len(tc.wantURLs) {
				t.Errorf("sitemap URLs = %v, want %v", got, tc.wantURLs)
			}
			for _, want := range tc.wantURLs {
				if !got[want] {
					t.Errorf("sitemap URL %q missing, got %v", want, got)
				}
			}
		})
	}
}

func TestZipcmdFromFile(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	tmpfile, err := os.CreateTemp(t.TempDir(), "")
	if err != nil {
		t.Error("mktemp-d", err)
		return
	}
	defer os.Remove(tmpfile.Name())
	inputfile, err := os.CreateTemp(t.TempDir(), "")
	if err != nil {
		t.Error("mktemp-d", err)
		return
	}
	if written, err := inputfile.WriteString("hello world\n"); err != nil {
		t.Error("write testdata", err, written)
	}
	if err = inputfile.Sync(); err != nil {
		t.Error("sync", err)
	}
	defer os.Remove(inputfile.Name())
	zz := ZipCmd{StripRoot: true}
	globalOption.Archive = flags.Filename(tmpfile.Name())
	err = zz.Execute([]string{inputfile.Name()})
	if err != nil {
		t.Error("execute", err)
		return
	}
	zr, err := zip.OpenReader(tmpfile.Name())
	if err != nil {
		t.Error("cannot open zip", err)
	}
	defer zr.Close()
	fl, err := zr.Open(filepath.Base(inputfile.Name()))
	if err != nil {
		t.Error("file not found", err)
	}
	defer fl.Close()
	data, err := io.ReadAll(fl)
	if err != nil {
		t.Error("read from zip", err)
	}
	if string(data) != "hello world\n" {
		t.Error("data mismatch", data)
	}
}

func TestZipcmdFromDir(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	tmpfile, err := os.CreateTemp(t.TempDir(), "")
	if err != nil {
		t.Error("mktemp-d", err)
		return
	}
	defer os.Remove(tmpfile.Name())
	inputdir := t.TempDir()
	for i := range 10 {
		if cr, err := os.Create(filepath.Join(inputdir, fmt.Sprintf("%d.txt", i))); err != nil {
			t.Error("tmpfile", i, err)
		} else {
			for j := range 100 {
				fmt.Fprintln(cr, "test data", i, j)
			}
			cr.Close()
		}
	}
	zz := ZipCmd{StripRoot: true}
	globalOption.Archive = flags.Filename(tmpfile.Name())
	err = zz.Execute([]string{inputdir})
	if err != nil {
		t.Error("execute", err)
		return
	}
	zr, err := zip.OpenReader(tmpfile.Name())
	if err != nil {
		t.Error("cannot open zip", err)
	}
	defer zr.Close()
	fl, err := zr.Open("5.txt")
	if err != nil {
		t.Error("file not found", err)
	}
	defer fl.Close()
	data := make([]byte, 10)
	readlen, err := fl.Read(data)
	if err != nil {
		t.Error("read from zip", err)
	}
	if readlen != 10 {
		t.Error("short read", readlen)
	}
	if string(data) != "test data " {
		t.Error("data mismatch", data)
	}
}

// corruptZipFile writes a ZIP file whose entries have valid central directory
// records but broken compressed data, so reading any entry fails.
func corruptZipFile(t *testing.T, names []string) string {
	t.Helper()
	buf := &bytes.Buffer{}
	zw := zip.NewWriter(buf)
	for _, name := range names {
		fh := &zip.FileHeader{Name: name, Method: zip.Deflate}
		w, err := zw.CreateHeader(fh)
		if err != nil {
			t.Fatal("create entry", name, err)
		}
		if _, err := w.Write([]byte(strings.Repeat(name+"\n", 100))); err != nil {
			t.Fatal("write entry", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal("close zip", err)
	}
	raw := buf.Bytes()
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal("reopen zip", err)
	}
	for _, zf := range zr.File {
		off, err := zf.DataOffset()
		if err != nil {
			t.Fatal("data offset", zf.Name, err)
		}
		if off <= 0 || int(off) >= len(raw) {
			t.Fatal("unexpected data offset", zf.Name, off)
		}
		raw[off] ^= 0xff // corrupt the first byte of the deflate stream
	}
	path := filepath.Join(t.TempDir(), "corrupt.zip")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal("write corrupt zip", err)
	}
	return path
}

func TestZipCmdCompressFailureKeepsOutput(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	input := corruptZipFile(t, []string{"bad.txt"})
	outdir := t.TempDir()
	output := filepath.Join(outdir, "output.zip")
	original := []byte("existing output must stay")
	if err := os.WriteFile(output, original, 0o644); err != nil {
		t.Fatal("write output", err)
	}
	globalOption.Archive = flags.Filename(output)
	cmd := ZipCmd{Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
	if err := cmd.Execute([]string{input}); err == nil {
		t.Fatal("expected Execute to fail when a worker fails to compress")
	}
	got, err := os.ReadFile(output)
	if err != nil {
		t.Fatal("read output", err)
	}
	if !bytes.Equal(got, original) {
		t.Error("existing output changed", string(got))
	}
	if names := dirNames(t, outdir); len(names) != 1 || names[0] != "output.zip" {
		t.Errorf("temp file left in output directory: %v", names)
	}
}

func TestZipCmdCompressFailureParallelOne(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	names := make([]string, 50)
	for i := range names {
		names[i] = fmt.Sprintf("file-%02d.txt", i)
	}
	input := corruptZipFile(t, names)
	outdir := t.TempDir()
	output := filepath.Join(outdir, "output.zip")
	original := []byte("keep this output")
	if err := os.WriteFile(output, original, 0o644); err != nil {
		t.Fatal("write output", err)
	}
	globalOption.Archive = flags.Filename(output)
	cmd := ZipCmd{Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
	done := make(chan error, 1)
	go func() {
		done <- cmd.Execute([]string{input})
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("expected Execute to fail when all 50 entries fail to compress")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Execute did not finish with -p 1 (deadlock)")
	}
	got, err := os.ReadFile(output)
	if err != nil {
		t.Fatal("read output", err)
	}
	if !bytes.Equal(got, original) {
		t.Error("existing output changed", string(got))
	}
	if names := dirNames(t, outdir); len(names) != 1 || names[0] != "output.zip" {
		t.Errorf("temp file left in output directory: %v", names)
	}
}

func TestZipCmdValidateLevel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		method  string
		level   int
		wantErr bool
	}{
		{"deflate default", "deflate", -1, false},
		{"deflate min", "deflate", -2, false},
		{"deflate max", "deflate", 9, false},
		{"deflate too high", "deflate", 10, true},
		{"deflate too low", "deflate", -3, true},
		{"zopfli default", "zopfli", -1, false},
		{"zopfli one", "zopfli", 1, false},
		{"zopfli negative", "zopfli", -2, true},
		{"brotli default", "brotli", -1, false},
		{"brotli min", "brotli", 0, false},
		{"brotli max", "brotli", 11, false},
		{"brotli too high", "brotli", 12, true},
		{"brotli too low", "brotli", -2, true},
		{"zstd default", "zstd", -1, false},
		{"zstd min", "zstd", 1, false},
		{"zstd max", "zstd", 20, false},
		{"zstd zero", "zstd", 0, true},
		{"zstd too high", "zstd", 21, true},
		{"store default", "store", -1, false},
		{"store level", "store", 1, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cmd := ZipCmd{Method: tc.method, Level: tc.level, Parallel: 1}
			err := cmd.validate(nil)
			if tc.wantErr && err == nil {
				t.Error("expected error")
			}
			if !tc.wantErr && err != nil {
				t.Error("unexpected error", err)
			}
		})
	}
}

func TestZipCmdRejectsInvalidLevelBeforeReadingInput(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	tests := []struct {
		name   string
		method string
		level  int
	}{
		{"deflate too high", "deflate", 10},
		{"deflate too low", "deflate", -3},
		{"zopfli negative", "zopfli", -2},
		{"brotli too high", "brotli", 12},
		{"brotli too low", "brotli", -2},
		{"zstd zero", "zstd", 0},
		{"zstd too high", "zstd", 21},
		{"store level", "store", 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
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
			cmd := ZipCmd{Method: tc.method, Level: tc.level, Parallel: 1, SortBy: "none"}
			if err := cmd.Execute([]string{inputdir}); err == nil {
				t.Fatal("expected error for out of range compress level")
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
		})
	}
}

func TestZipCmdBrotliDefaultLevel(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	dirname, _, err := zipcmd_helper_inittest(t)
	if err != nil {
		return
	}
	output := filepath.Join(t.TempDir(), "output.zip")
	globalOption.Archive = flags.Filename(output)
	cmd := ZipCmd{StripRoot: true, Method: "brotli", Level: -1, Parallel: 1, SortBy: "none"}
	if err := cmd.Execute([]string{dirname}); err != nil {
		t.Fatal("brotli default level", err)
	}
	zipcmd_helper_check(t, output, []string{"name1.txt", "name2.txt", "indir/name1.txt", "indir/name2.txt"})
}

func zipcmd_helper_inittest(t *testing.T) (dirname string, zipname string, err error) {
	t.Helper()
	testdata := "hello world\n"
	hashval := crc32.ChecksumIEEE([]byte(testdata))
	t.Log("hashval is", hashval)
	base := t.TempDir()
	if err = os.Mkdir(filepath.Join(base, "orgdir"), 0o755); err != nil {
		t.Error("mkdir(orgdir)")
		return
	}
	dirname = filepath.Join(base, "orgdir")
	if err = os.Mkdir(filepath.Join(base, "orgdir", "indir"), 0o755); err != nil {
		t.Error("mkdir(orgdir/indir)")
		return
	}
	files_dir := []string{"name1.txt", "name2.txt", "indir/name1.txt", "indir/name2.txt"}
	files_zip := []string{"name0.txt", "name2.txt", "indir/name0.txt", "indir/name2.txt"}
	for _, fn := range files_dir {
		var fp *os.File
		if fp, err = os.Create(filepath.Join(base, "orgdir", fn)); err != nil {
			t.Error("create temp", fn)
			return
		}
		var written int
		if written, err = fp.WriteString(testdata); err != nil {
			t.Error("testdata write", "error", err, "written", written)
			return
		}
		fp.Close()
	}
	zipname = filepath.Join(base, "input.zip")
	var zf *os.File
	if zf, err = os.Create(zipname); err != nil {
		t.Error("create(fd-zip)")
	}
	zw := zip.NewWriter(zf)
	for _, fn := range files_zip {
		var w io.Writer
		if w, err = zw.Create(fn); err != nil {
			t.Error("create(zip)")
		}
		var written int
		if written, err = w.Write([]byte(testdata)); err != nil {
			t.Error("testdata write", "written", written, "error", err)
		}
		if err = zw.Flush(); err != nil {
			t.Error("flush(zip)", fn)
			return
		}
	}
	if err = zw.Close(); err != nil {
		t.Error("close(zip)")
	}
	if err = zf.Close(); err != nil {
		t.Error("close(fd-zip)")
	}
	return
}

func zipcmd_helper_check(t *testing.T, zipfile string, expected []string) {
	t.Helper()
	t.Log("outfile", zipfile)
	zr, err := zip.OpenReader(zipfile)
	if err != nil {
		t.Error("result open", zipfile, err)
		return
	}
	defer zr.Close()
	if len(zr.File) != len(expected) {
		t.Error("file count mismatch", "in-zip", len(zr.File), "expected", len(expected))
	}
	var names strings.Builder
	for _, v := range zr.File {
		names.WriteString("<" + v.Name + ">, ")
	}
	t.Log("names-in-zip are:", names.String())
	for _, v := range expected {
		if !strings.Contains(names.String(), "<"+v+">") {
			t.Error("not found", zipfile, v)
		}
	}
	for _, v := range zr.File {
		t.Log("name", v.Name, "checksum", v.CRC32)
		rdc, err := v.Open()
		if err != nil {
			t.Error("cannot open", "name", v.Name, "error", err, "checksum", v.CRC32)
		}
		data, err := io.ReadAll(rdc)
		if err != nil {
			t.Error("cannot read", "name", v.Name, "error", err, "checksum", v.CRC32)
		}
		if len(data) != int(v.UncompressedSize64) {
			t.Error("size mismatch", "name", v.Name, "read", len(data), "metadata", v.UncompressedSize64)
		}
		if err = rdc.Close(); err != nil {
			t.Error("close error", "name", v.Name, "error", err)
		}
	}
}

func TestZipCmdDel(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	dirname, zipname, err := zipcmd_helper_inittest(t)
	if err != nil {
		return
	}
	commands := []ZipCmd{
		{StripRoot: true, Method: "deflate", UseAsIs: true, InMemory: true, Parallel: 1, Delete: true, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: false, InMemory: true, Parallel: 1, Delete: true, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: true, InMemory: false, Parallel: 1, Delete: true, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: false, InMemory: false, Parallel: 1, Delete: true, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: true, InMemory: true, Parallel: 5, Delete: true, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: false, InMemory: true, Parallel: 5, Delete: true, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: true, InMemory: false, Parallel: 5, Delete: true, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: false, InMemory: false, Parallel: 5, Delete: true, SortBy: "none"},
		{StripRoot: true, Method: "brotli", UseAsIs: false, InMemory: false, Parallel: 5, Delete: true, SortBy: "none"},
	}
	expected := []string{"name0.txt", "name2.txt", "indir/name0.txt", "indir/name2.txt"}
	for idx, cmd := range commands {
		outfile := filepath.Join(t.TempDir(), fmt.Sprintf("output-%d.zip", idx))
		globalOption.Archive = flags.Filename(outfile)
		res := cmd.Execute([]string{dirname, zipname})
		if res != nil {
			t.Error("error", res, "idx", idx)
		}
		zipcmd_helper_check(t, outfile, expected)
	}
}

func TestZipCmdSortByTimeOrder(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	dir := t.TempDir()
	entries := []struct {
		name    string
		content string
		mod     time.Time
	}{
		{name: "old.txt", content: "old", mod: time.Unix(100, 0)},
		{name: "mid.txt", content: "mid", mod: time.Unix(200, 0)},
		{name: "new.txt", content: "new", mod: time.Unix(300, 0)},
	}
	for _, e := range entries {
		path := filepath.Join(dir, e.name)
		if err := os.WriteFile(path, []byte(e.content), 0o600); err != nil {
			t.Fatal("write input", err)
		}
		if err := os.Chtimes(path, e.mod, e.mod); err != nil {
			t.Fatal("chtimes", err)
		}
	}
	tests := []struct {
		name    string
		reverse bool
		want    []string
	}{
		{name: "time default oldest first", reverse: false, want: []string{"old.txt", "mid.txt", "new.txt"}},
		{name: "time reverse newest first", reverse: true, want: []string{"new.txt", "mid.txt", "old.txt"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "output.zip")
			globalOption.Archive = flags.Filename(output)
			cmd := ZipCmd{StripRoot: true, Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "time", Reverse: tc.reverse}
			if err := cmd.Execute([]string{dir}); err != nil {
				t.Fatal("execute", err)
			}
			got := readZipNamesInOrder(t, output)
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("order mismatch at %d: got %v, want %v", i, got, tc.want)
					break
				}
			}
		})
	}
}

func TestZipCmdSortOrderDefaultAndTies(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	globalOption.Self = false

	dir := t.TempDir()
	mod := time.Unix(1000, 0)
	for _, name := range []string{"c.txt", "a.txt", "b.txt"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal("write input", err)
		}
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal("chtimes", err)
		}
	}
	tests := []struct {
		name    string
		sortBy  string
		reverse bool
		want    []string
	}{
		{name: "default sorts by name", sortBy: "", want: []string{"a.txt", "b.txt", "c.txt"}},
		{name: "none sorts by name", sortBy: "none", want: []string{"a.txt", "b.txt", "c.txt"}},
		{name: "default reverse sorts by name desc", sortBy: "", reverse: true, want: []string{"c.txt", "b.txt", "a.txt"}},
		{name: "time ties by name", sortBy: "time", want: []string{"a.txt", "b.txt", "c.txt"}},
		{name: "usize ties by name", sortBy: "usize", want: []string{"a.txt", "b.txt", "c.txt"}},
		{name: "csize ties by name", sortBy: "csize", want: []string{"a.txt", "b.txt", "c.txt"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for range 3 {
				output := filepath.Join(t.TempDir(), "output.zip")
				globalOption.Archive = flags.Filename(output)
				cmd := ZipCmd{StripRoot: true, Method: "store", Level: -1, Parallel: 1, InMemory: true, SortBy: tc.sortBy, Reverse: tc.reverse}
				if err := cmd.Execute([]string{dir}); err != nil {
					t.Fatal("execute", err)
				}
				got := readZipNamesInOrder(t, output)
				if len(got) != len(tc.want) || strings.Join(got, ",") != strings.Join(tc.want, ",") {
					t.Fatalf("order = %v, want %v", got, tc.want)
				}
			}
		})
	}
}

func TestZipCmdSiteMapOrderStable(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	globalOption.Self = false

	dir := t.TempDir()
	for _, name := range []string{"c.txt", "a/x.txt", "b.txt"} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal("mkdir", err)
		}
		if err := os.WriteFile(path, []byte("hello "+name), 0o600); err != nil {
			t.Fatal("write input", err)
		}
	}
	const base = "https://example.com/"
	asc := []string{base + "a/x.txt", base + "b.txt", base + "c.txt"}
	desc := []string{base + "c.txt", base + "b.txt", base + "a/x.txt"}
	tests := []struct {
		name    string
		sortBy  string
		reverse bool
		want    []string
	}{
		{name: "default sorts by name", want: asc},
		{name: "none sorts by name", sortBy: "none", want: asc},
		{name: "default reverse sorts by name desc", reverse: true, want: desc},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for range 3 {
				output := filepath.Join(t.TempDir(), "output.zip")
				globalOption.Archive = flags.Filename(output)
				cmd := ZipCmd{StripRoot: true, Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: tc.sortBy, Reverse: tc.reverse, SiteMap: base}
				if err := cmd.Execute([]string{dir}); err != nil {
					t.Fatal("execute", err)
				}
				zr, err := zip.OpenReader(output)
				if err != nil {
					t.Fatal("open output", err)
				}
				var sitemapFile *zip.File
				for _, zf := range zr.File {
					if zf.Name == "sitemap.xml" {
						sitemapFile = zf
					}
				}
				if sitemapFile == nil {
					zr.Close()
					t.Fatal("no sitemap generated")
				}
				rc, err := sitemapFile.Open()
				if err != nil {
					zr.Close()
					t.Fatal("open sitemap.xml", err)
				}
				var sm SiteMapRoot
				if err := xml.NewDecoder(rc).Decode(&sm); err != nil {
					rc.Close()
					zr.Close()
					t.Fatal("decode sitemap.xml", err)
				}
				rc.Close()
				zr.Close()
				got := make([]string, 0, len(sm.SiteList))
				for _, u := range sm.SiteList {
					got = append(got, u.URL)
				}
				if strings.Join(got, ",") != strings.Join(tc.want, ",") {
					t.Fatalf("sitemap URLs = %v, want %v", got, tc.want)
				}
			}
		})
	}
}

func TestZipCmdSiteMapOrderMatchesArchive(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	globalOption.Self = false

	dir := t.TempDir()
	files := []struct {
		name    string
		content string
		mod     time.Time
	}{
		{name: "a.txt", content: strings.Repeat("a", 30), mod: time.Unix(100, 900_000_000)},
		{name: "b.txt", content: "bb", mod: time.Unix(100, 100_000_000)},
		{name: "c.txt", content: strings.Repeat("c", 10), mod: time.Unix(200, 0)},
	}
	for _, f := range files {
		path := filepath.Join(dir, f.name)
		if err := os.WriteFile(path, []byte(f.content), 0o600); err != nil {
			t.Fatal("write input", err)
		}
		if err := os.Chtimes(path, f.mod, f.mod); err != nil {
			t.Fatal("chtimes", err)
		}
	}
	const base = "https://example.com/"
	tests := []struct {
		name    string
		sortBy  string
		reverse bool
	}{
		{name: "name", sortBy: "name"},
		{name: "time", sortBy: "time"},
		{name: "usize", sortBy: "usize"},
		{name: "csize", sortBy: "csize"},
		{name: "csize reverse", sortBy: "csize", reverse: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "output.zip")
			globalOption.Archive = flags.Filename(output)
			cmd := ZipCmd{StripRoot: true, Method: "store", Level: -1, Parallel: 1, InMemory: true, SortBy: tc.sortBy, Reverse: tc.reverse, SiteMap: base}
			if err := cmd.Execute([]string{dir}); err != nil {
				t.Fatal("execute", err)
			}
			zr, err := zip.OpenReader(output)
			if err != nil {
				t.Fatal("open output", err)
			}
			defer zr.Close()
			archiveURLs := make([]string, 0, len(zr.File))
			var sitemapURLs []string
			for _, zf := range zr.File {
				if zf.Name == "sitemap.xml" {
					rc, err := zf.Open()
					if err != nil {
						t.Fatal("open sitemap.xml", err)
					}
					var sm SiteMapRoot
					err = xml.NewDecoder(rc).Decode(&sm)
					rc.Close()
					if err != nil {
						t.Fatal("decode sitemap.xml", err)
					}
					for _, u := range sm.SiteList {
						sitemapURLs = append(sitemapURLs, u.URL)
					}
					continue
				}
				archiveURLs = append(archiveURLs, base+zf.Name)
			}
			if len(sitemapURLs) == 0 {
				t.Fatal("no sitemap URLs")
			}
			if strings.Join(sitemapURLs, ",") != strings.Join(archiveURLs, ",") {
				t.Fatalf("sitemap URLs = %v, archive order = %v", sitemapURLs, archiveURLs)
			}
		})
	}
}

func TestZipCmdSortFiles(t *testing.T) {
	t.Parallel()
	makeInput := func() []*zip.File {
		return []*zip.File{
			{FileHeader: zip.FileHeader{Name: "b", Modified: time.Unix(20, 0), CompressedSize64: 30, UncompressedSize64: 300}},
			{FileHeader: zip.FileHeader{Name: "a", Modified: time.Unix(10, 0), CompressedSize64: 10, UncompressedSize64: 100}},
			{FileHeader: zip.FileHeader{Name: "c", Modified: time.Unix(30, 0), CompressedSize64: 20, UncompressedSize64: 200}},
		}
	}
	getNames := func(files []*zip.File) string {
		var res strings.Builder
		for _, f := range files {
			res.WriteString(f.Name)
		}
		return res.String()
	}
	tests := []struct {
		name     string
		sortBy   string
		reverse  bool
		expected string
	}{
		{name: "name asc", sortBy: "name", reverse: false, expected: "abc"},
		{name: "name desc", sortBy: "name", reverse: true, expected: "cba"},
		{name: "default sorts by name", sortBy: "", reverse: false, expected: "abc"},
		{name: "default desc", sortBy: "", reverse: true, expected: "cba"},
		{name: "time asc", sortBy: "time", reverse: false, expected: "abc"},
		{name: "time desc", sortBy: "time", reverse: true, expected: "cba"},
		{name: "usize asc", sortBy: "usize", reverse: false, expected: "acb"},
		{name: "usize desc", sortBy: "usize", reverse: true, expected: "bca"},
		{name: "csize asc", sortBy: "csize", reverse: false, expected: "acb"},
		{name: "csize desc", sortBy: "csize", reverse: true, expected: "bca"},
		{name: "none sorts by name", sortBy: "none", reverse: false, expected: "abc"},
		{name: "none desc sorts by name desc", sortBy: "none", reverse: true, expected: "cba"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			files := makeInput()
			sortEntries(files, tc.sortBy, tc.reverse, func(f *zip.File) entrySortKey {
				return entrySortKey{name: f.Name, modified: f.Modified, usize: f.UncompressedSize64, csize: f.CompressedSize64}
			})
			if got := getNames(files); got != tc.expected {
				t.Error("order", tc.name, got, tc.expected)
			}
		})
	}
}

func TestZipCmdNoInputKeepsOutput(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()

	indir := t.TempDir()
	if err := os.WriteFile(filepath.Join(indir, "in.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal("write input", err)
	}
	tests := []struct {
		name string
		args []string
		cmd  ZipCmd
	}{
		{
			name: "no arguments",
			cmd:  ZipCmd{Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"},
		},
		{
			name: "all entries excluded",
			args: []string{indir},
			cmd:  ZipCmd{Exclude: []string{"in.txt"}, Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			outdir := t.TempDir()
			output := filepath.Join(outdir, "output.zip")
			original := []byte("existing output")
			if err := os.WriteFile(output, original, 0o644); err != nil {
				t.Fatal("write output", err)
			}
			globalOption.Archive = flags.Filename(output)
			if err := tc.cmd.Execute(tc.args); err == nil {
				t.Error("expected an error")
			}
			got, err := os.ReadFile(output)
			if err != nil {
				t.Fatal("read output", err)
			}
			if !bytes.Equal(got, original) {
				t.Errorf("existing output changed: got %q, want %q", got, original)
			}
			if names := dirNames(t, outdir); len(names) != 1 || names[0] != "output.zip" {
				t.Errorf("temp file left in output directory: %v", names)
			}
		})
	}
}

func TestZipCmdGenerateSitemap(t *testing.T) {
	t.Parallel()
	t.Run("disabled", func(t *testing.T) {
		cmd := ZipCmd{SiteMap: ""}
		buf := &bytes.Buffer{}
		zw := zip.NewWriter(buf)
		root := SiteMapRoot{}
		if err := root.initialize(); err != nil {
			t.Error("init", err)
		}
		if err := cmd.generate_sitemap(&root, zw); err != nil {
			t.Error("generate", err)
		}
		if err := zw.Close(); err != nil {
			t.Error("close", err)
		}
	})

	t.Run("enabled no createheader error", func(t *testing.T) {
		cmd := ZipCmd{SiteMap: "https://example.com"}
		buf := &bytes.Buffer{}
		zw := zip.NewWriter(buf)
		root := SiteMapRoot{}
		if err := root.initialize(); err != nil {
			t.Error("init", err)
		}
		if err := root.AddFile("https://example.com", "index.html", "a/index.html", time.Unix(1, 0)); err != nil {
			t.Error("add", err)
		}
		if err := cmd.generate_sitemap(&root, zw); err != nil {
			t.Error("generate", err)
		}
		if err := zw.Close(); err != nil {
			t.Error("close", err)
		}
		zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
		if err != nil {
			t.Fatal("reopen", err)
		}
		var sitemapFile *zip.File
		for _, f := range zr.File {
			if f.Name == "sitemap.xml" {
				sitemapFile = f
			}
		}
		if sitemapFile == nil {
			t.Fatal("sitemap.xml not found in output")
		}
		rc, err := sitemapFile.Open()
		if err != nil {
			t.Fatal("open sitemap.xml", err)
		}
		defer rc.Close()
		data, err := io.ReadAll(rc)
		if err != nil {
			t.Fatal("read sitemap.xml", err)
		}
		if len(data) == 0 {
			t.Error("sitemap.xml is empty, expected marshaled XML content")
		}
		if !strings.Contains(string(data), "https://example.com/a/") {
			t.Errorf("sitemap.xml does not contain expected URL: %s", data)
		}
	})

}

func TestZipCmdCopyCompressJob(t *testing.T) {
	t.Parallel()
	t.Run("skip store", func(t *testing.T) {
		td := t.TempDir()
		name := filepath.Join(td, "small.txt")
		if err := os.WriteFile(name, []byte("x"), 0o600); err != nil {
			t.Error("write", err)
			return
		}
		cf := &ChooseFile{Root: td, Name: "small.txt", UncompressedSize: 1}
		jobs := make(chan CompressWork, 1)
		cmd := ZipCmd{method: zip.Deflate, MinSize: 10, SkipStore: true}
		if err := cmd.copy_compress_job(jobs, "small.txt", cf); err != nil {
			t.Error("copy_compress_job", err)
		}
		if len(jobs) != 0 {
			t.Error("job should be skipped", len(jobs))
		}
	})

	t.Run("invalid baseurl", func(t *testing.T) {
		td := t.TempDir()
		name := filepath.Join(td, "a.txt")
		if err := os.WriteFile(name, []byte("hello"), 0o600); err != nil {
			t.Error("write", err)
			return
		}
		cf := &ChooseFile{Root: td, Name: "a.txt", UncompressedSize: 5}
		jobs := make(chan CompressWork, 1)
		cmd := ZipCmd{method: zip.Deflate, BaseURL: "://invalid"}
		if err := cmd.copy_compress_job(jobs, "a.txt", cf); err == nil {
			t.Error("expected error")
		}
	})
}

func TestZipCmdCompressProcess(t *testing.T) {
	t.Parallel()
	t.Run("NoCRC path", func(t *testing.T) {
		td := t.TempDir()
		if err := os.WriteFile(filepath.Join(td, "a.txt"), []byte("abc"), 0o600); err != nil {
			t.Error("write", err)
			return
		}
		cmd := ZipCmd{
			method: zip.Deflate,
			NoCRC:  true,
			nametable: map[string][]*ChooseFile{
				"a.txt": {
					{Root: td, Name: "a.txt", ModTime: time.Unix(1, 0), UncompressedSize: 3},
					{Root: td, Name: "a.txt", ModTime: time.Unix(2, 0), UncompressedSize: 3},
				},
			},
		}
		jobs := make(chan CompressWork, 2)
		sm := SiteMapRoot{}
		_ = sm.initialize()
		zipw := zip.NewWriter(&bytes.Buffer{})
		if err := cmd.compress_process(&sm, zipw, jobs); err != nil {
			t.Error("compress_process", err)
		}
		if len(jobs) == 0 {
			t.Error("expected queued job")
		}
	})

	t.Run("Last path", func(t *testing.T) {
		td := t.TempDir()
		if err := os.WriteFile(filepath.Join(td, "a.txt"), []byte("abc"), 0o600); err != nil {
			t.Error("write", err)
			return
		}
		if err := os.WriteFile(filepath.Join(td, "b.txt"), []byte("abc"), 0o600); err != nil {
			t.Error("write", err)
			return
		}
		cmd := ZipCmd{
			method:  zip.Deflate,
			Last:    true,
			BaseURL: "https://example.com/base",
			args:    []string{td, td},
			nametable: map[string][]*ChooseFile{
				"a.txt": {
					{Root: td, Name: "a.txt", UncompressedSize: 3},
					{Root: td, Name: "b.txt", UncompressedSize: 3},
				},
			},
		}
		jobs := make(chan CompressWork, 2)
		sm := SiteMapRoot{}
		_ = sm.initialize()
		zipw := zip.NewWriter(&bytes.Buffer{})
		if err := cmd.compress_process(&sm, zipw, jobs); err != nil {
			t.Error("compress_process last", err)
		}
	})
}

func TestZipCmdSkipStore(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	dirname, zipname, err := zipcmd_helper_inittest(t)
	if err != nil {
		return
	}
	commands := []ZipCmd{
		{StripRoot: true, Method: "deflate", SkipStore: true, MinSize: 512},
	}
	expected := []string{}
	for idx, cmd := range commands {
		outfile := filepath.Join(t.TempDir(), fmt.Sprintf("output-%d.zip", idx))
		globalOption.Archive = flags.Filename(outfile)
		res := cmd.Execute([]string{dirname, zipname})
		if res != nil {
			t.Error("error", res, "idx", idx)
		}
		zipcmd_helper_check(t, outfile, expected)
	}
}

func TestZipCmdNoDel(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	dirname, zipname, err := zipcmd_helper_inittest(t)
	if err != nil {
		return
	}
	commands := []ZipCmd{
		{StripRoot: true, Method: "deflate", UseAsIs: true, InMemory: true, Parallel: 1, Delete: false, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: false, InMemory: true, Parallel: 1, Delete: false, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: true, InMemory: false, Parallel: 1, Delete: false, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: false, InMemory: false, Parallel: 1, Delete: false, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: true, InMemory: true, Parallel: 5, Delete: false, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: false, InMemory: true, Parallel: 5, Delete: false, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: true, InMemory: false, Parallel: 5, Delete: false, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: false, InMemory: false, Parallel: 5, Delete: false, SortBy: "none"},
		{StripRoot: true, Method: "brotli", UseAsIs: false, InMemory: false, Parallel: 5, Delete: false, SortBy: "none"},
	}
	expected := []string{
		"name0.txt", "name1.txt", "name2.txt", "indir/name0.txt",
		"indir/name1.txt", "indir/name2.txt"}
	for idx, cmd := range commands {
		outfile := filepath.Join(t.TempDir(), fmt.Sprintf("output-%d.zip", idx))
		globalOption.Archive = flags.Filename(outfile)
		res := cmd.Execute([]string{dirname, zipname})
		if res != nil {
			t.Error("error", res, "idx", idx)
		}
		t.Log("command", idx, cmd)
		zipcmd_helper_check(t, outfile, expected)
	}
}

func TestZipCmdDelSitemap(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	dirname, zipname, err := zipcmd_helper_inittest(t)
	if err != nil {
		return
	}
	commands := []ZipCmd{
		{StripRoot: true, Method: "deflate", UseAsIs: true, InMemory: true, Parallel: 1, Delete: true, SortBy: "none", SiteMap: "http://localhost/"},
		{StripRoot: true, Method: "deflate", UseAsIs: false, InMemory: true, Parallel: 1, Delete: true, SortBy: "none", SiteMap: "http://localhost/"},
		{StripRoot: true, Method: "deflate", UseAsIs: true, InMemory: false, Parallel: 1, Delete: true, SortBy: "none", SiteMap: "http://localhost/"},
		{StripRoot: true, Method: "deflate", UseAsIs: false, InMemory: false, Parallel: 1, Delete: true, SortBy: "none", SiteMap: "http://localhost/"},
		{StripRoot: true, Method: "deflate", UseAsIs: true, InMemory: true, Parallel: 5, Delete: true, SortBy: "none", SiteMap: "http://localhost/"},
		{StripRoot: true, Method: "deflate", UseAsIs: false, InMemory: true, Parallel: 5, Delete: true, SortBy: "none", SiteMap: "http://localhost/"},
		{StripRoot: true, Method: "deflate", UseAsIs: true, InMemory: false, Parallel: 5, Delete: true, SortBy: "none", SiteMap: "http://localhost/"},
		{StripRoot: true, Method: "deflate", UseAsIs: false, InMemory: false, Parallel: 5, Delete: true, SortBy: "none", SiteMap: "http://localhost/"},
		{StripRoot: true, Method: "brotli", UseAsIs: false, InMemory: false, Parallel: 5, Delete: true, SortBy: "none", SiteMap: "http://localhost/"},
	}
	expected := []string{"name0.txt", "name2.txt", "indir/name0.txt", "indir/name2.txt", "sitemap.xml"}
	for idx, cmd := range commands {
		outfile := filepath.Join(t.TempDir(), fmt.Sprintf("output-%d.zip", idx))
		globalOption.Archive = flags.Filename(outfile)
		res := cmd.Execute([]string{dirname, zipname})
		if res != nil {
			t.Error("error", res, "idx", idx)
		}
		zipcmd_helper_check(t, outfile, expected)
	}
}

func TestZipCmdSelfDel(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	globalOption.Self = true
	dirname, zipname, err := zipcmd_helper_inittest(t)
	if err != nil {
		return
	}
	commands := []ZipCmd{
		{StripRoot: true, Method: "deflate", UseAsIs: true, InMemory: true, Parallel: 1, Delete: true, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: false, InMemory: true, Parallel: 1, Delete: true, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: true, InMemory: false, Parallel: 1, Delete: true, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: false, InMemory: false, Parallel: 1, Delete: true, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: true, InMemory: true, Parallel: 5, Delete: true, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: false, InMemory: true, Parallel: 5, Delete: true, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: true, InMemory: false, Parallel: 5, Delete: true, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: false, InMemory: false, Parallel: 5, Delete: true, SortBy: "none"},
		{StripRoot: true, Method: "brotli", UseAsIs: false, InMemory: false, Parallel: 5, Delete: true, SortBy: "none"},
	}
	expected := []string{"name0.txt", "name2.txt", "indir/name0.txt", "indir/name2.txt"}
	for idx, cmd := range commands {
		outfile := filepath.Join(t.TempDir(), fmt.Sprintf("output-%d.zip", idx))
		globalOption.Archive = flags.Filename(outfile)
		res := cmd.Execute([]string{dirname, zipname})
		if res != nil {
			t.Error("error", res, "idx", idx)
		}
		zipcmd_helper_check(t, outfile, expected)
	}
}

func TestZipCmdSelfNoDel(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	globalOption.Verbose = true
	globalOption.Self = true
	dirname, zipname, err := zipcmd_helper_inittest(t)
	if err != nil {
		return
	}
	commands := []ZipCmd{
		{StripRoot: true, Method: "deflate", UseAsIs: true, InMemory: true, Parallel: 1, Delete: false, SortBy: "name"},
		{StripRoot: true, Method: "deflate", UseAsIs: false, InMemory: true, Parallel: 1, Delete: false, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: true, InMemory: false, Parallel: 1, Delete: false, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: false, InMemory: false, Parallel: 1, Delete: false, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: true, InMemory: true, Parallel: 5, Delete: false, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: false, InMemory: true, Parallel: 5, Delete: false, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: true, InMemory: false, Parallel: 5, Delete: false, SortBy: "none"},
		{StripRoot: true, Method: "deflate", UseAsIs: false, InMemory: false, Parallel: 5, Delete: false, SortBy: "none"},
		{StripRoot: true, Method: "brotli", UseAsIs: false, InMemory: false, Parallel: 5, Delete: false, SortBy: "none"},
	}
	expected := []string{
		"name0.txt", "name1.txt", "name2.txt", "indir/name0.txt",
		"indir/name1.txt", "indir/name2.txt"}
	for idx, cmd := range commands {
		outfile := filepath.Join(t.TempDir(), fmt.Sprintf("output-%d.zip", idx))
		globalOption.Archive = flags.Filename(outfile)
		res := cmd.Execute([]string{dirname, zipname})
		if res != nil {
			t.Error("error", res, "idx", idx)
		}
		zipcmd_helper_check(t, outfile, expected)
	}
}

func TestZipCmdSitemapFailure(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	globalOption.Self = false

	t.Run("invalid sitemap base url fails execute", func(t *testing.T) {
		input := t.TempDir()
		if err := os.WriteFile(filepath.Join(input, "a.txt"), []byte("hello"), 0o600); err != nil {
			t.Fatal("write input", err)
		}
		outdir := t.TempDir()
		output := filepath.Join(outdir, "output.zip")
		original := []byte("EXISTING OUTPUT BYTES")
		if err := os.WriteFile(output, original, 0o644); err != nil {
			t.Fatal("write output", err)
		}
		globalOption.Archive = flags.Filename(output)
		cmd := ZipCmd{
			StripRoot: true,
			Method:    "deflate",
			Level:     -1,
			Parallel:  1,
			InMemory:  true,
			SortBy:    "none",
			SiteMap:   "://invalid",
		}
		if err := cmd.Execute([]string{input}); err == nil {
			t.Fatal("expected an error from the invalid sitemap base url")
		}
		got, err := os.ReadFile(output)
		if err != nil {
			t.Fatal("read output", err)
		}
		if !bytes.Equal(got, original) {
			t.Error("existing output changed")
		}
		if names := dirNames(t, outdir); len(names) != 1 || names[0] != "output.zip" {
			t.Errorf("temp file left in output directory: %v", names)
		}
	})

	t.Run("sitemap write failure is returned", func(t *testing.T) {
		cmd := ZipCmd{SiteMap: "https://example.com", method: zip.Deflate}
		var sm SiteMapRoot
		if err := sm.initialize(); err != nil {
			t.Fatal("initialize", err)
		}
		if err := sm.AddFile("https://example.com", "index.html", "a.txt", time.Unix(1, 0)); err != nil {
			t.Fatal("add", err)
		}
		zw := zip.NewWriter(&failWriter{failAfter: 0})
		if err := cmd.generate_sitemap(&sm, zw); err == nil {
			t.Fatal("expected an error when the sitemap cannot be written")
		}
	})
}

func TestZipCmdOutputMode(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	input := t.TempDir()
	if err := os.WriteFile(filepath.Join(input, "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal("write input", err)
	}
	run := func(t *testing.T, self bool) (string, os.FileMode) {
		t.Helper()
		outdir := t.TempDir()
		output := filepath.Join(outdir, "output.zip")
		globalOption.Self = self
		globalOption.Archive = flags.Filename(output)
		cmd := ZipCmd{StripRoot: true, Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
		if err := cmd.Execute([]string{input}); err != nil {
			t.Fatal("execute", err)
		}
		st, err := os.Stat(output)
		if err != nil {
			t.Fatal("stat", err)
		}
		if names := dirNames(t, outdir); len(names) != 1 || names[0] != "output.zip" {
			t.Errorf("temp file left in output directory: %v", names)
		}
		return output, st.Mode().Perm()
	}
	t.Run("new output default mode", func(t *testing.T) {
		_, mode := run(t, false)
		if mode != 0o644 {
			t.Errorf("new output mode = %v, want 0644", mode)
		}
	})
	t.Run("new self output is executable", func(t *testing.T) {
		out, mode := run(t, true)
		if mode != 0o755 {
			t.Errorf("self output mode = %v, want 0755", mode)
		}
		zr, err := zip.OpenReader(out)
		if err != nil {
			t.Fatal("open self output", err)
		}
		defer zr.Close()
		if len(zr.File) == 0 {
			t.Error("self output has no entries")
		}
	})
	t.Run("existing output mode is preserved", func(t *testing.T) {
		outdir := t.TempDir()
		output := filepath.Join(outdir, "output.zip")
		if err := os.WriteFile(output, []byte("old"), 0o600); err != nil {
			t.Fatal("write existing output", err)
		}
		if err := os.Chmod(output, 0o600); err != nil {
			t.Fatal("chmod existing output", err)
		}
		globalOption.Self = false
		globalOption.Archive = flags.Filename(output)
		cmd := ZipCmd{StripRoot: true, Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
		if err := cmd.Execute([]string{input}); err != nil {
			t.Fatal("execute", err)
		}
		st, err := os.Stat(output)
		if err != nil {
			t.Fatal("stat", err)
		}
		if mode := st.Mode().Perm(); mode != 0o600 {
			t.Errorf("existing output mode = %v, want 0600", mode)
		}
		if names := dirNames(t, outdir); len(names) != 1 || names[0] != "output.zip" {
			t.Errorf("temp file left in output directory: %v", names)
		}
	})
}

func copyTestBinary(t *testing.T, dst string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal("executable", err)
	}
	src, err := os.Open(exe)
	if err != nil {
		t.Fatal("open executable", err)
	}
	defer src.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		t.Fatal("create copy", err)
	}
	if _, err := io.Copy(out, src); err != nil {
		out.Close()
		t.Fatal("copy executable", err)
	}
	if err := out.Close(); err != nil {
		t.Fatal("close copy", err)
	}
}

func TestZipCmdSelfOverwriteRunningBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("cannot replace a running executable on windows")
	}
	dir := t.TempDir()
	prog := filepath.Join(dir, "ziphttp-self")
	copyTestBinary(t, prog)

	input := t.TempDir()
	if err := os.WriteFile(filepath.Join(input, "hello.txt"), []byte("self update"), 0o600); err != nil {
		t.Fatal("write input", err)
	}
	cmd := exec.Command(prog, "-test.run=^TestZipCmdSelfOverwriteHelper$")
	cmd.Env = append(os.Environ(),
		"ZIPHTTP_TEST_SELF_OVERWRITE=1",
		"ZIPHTTP_TEST_SELF_INPUT="+input,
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
	found := false
	for _, f := range zr.File {
		if f.Name == "hello.txt" {
			found = true
		}
	}
	if !found {
		t.Errorf("self output does not contain hello.txt: %v", zr.File)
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

func TestZipCmdSelfOverwriteHelper(t *testing.T) {
	if os.Getenv("ZIPHTTP_TEST_SELF_OVERWRITE") != "1" {
		t.Skip("helper for TestZipCmdSelfOverwriteRunningBinary")
	}
	input := os.Getenv("ZIPHTTP_TEST_SELF_INPUT")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal("executable", err)
	}
	globalOption.Self = true
	globalOption.Archive = flags.Filename(exe)
	cmd := ZipCmd{StripRoot: true, Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
	if err := cmd.Execute([]string{input}); err != nil {
		t.Fatalf("self overwrite failed: %v", err)
	}
}

func TestZipCmdOutputFailure(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	input := t.TempDir()
	if err := os.WriteFile(filepath.Join(input, "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal("write input", err)
	}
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
			output := filepath.Join(outdir, "output.zip")
			original := []byte("EXISTING OUTPUT BYTES")
			if err := os.WriteFile(output, original, 0o644); err != nil {
				t.Fatal("write output", err)
			}
			useFakeOutput(t, tc.fake)
			globalOption.Self = false
			globalOption.Archive = flags.Filename(output)
			cmd := ZipCmd{StripRoot: true, Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
			err := cmd.Execute([]string{input})
			if err == nil {
				t.Fatal("expected Execute to fail")
			}
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("Execute error = %v, want %v", err, tc.wantErr)
			}
			got, err := os.ReadFile(output)
			if err != nil {
				t.Fatal("read output", err)
			}
			if !bytes.Equal(got, original) {
				t.Errorf("existing output changed: got %q, want %q", got, original)
			}
			if names := dirNames(t, outdir); len(names) != 1 || names[0] != "output.zip" {
				t.Errorf("temp file left in output directory: %v", names)
			}
		})
	}
}

func TestZipCmdExecuteSameFile(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	globalOption.Self = false
	input := t.TempDir()
	for name, content := range map[string]string{"a.txt": "AAAA", "b.txt": "BBBB"} {
		if err := os.WriteFile(filepath.Join(input, name), []byte(content), 0o600); err != nil {
			t.Fatal("write input", err)
		}
	}
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.zip")
	globalOption.Archive = flags.Filename(archive)
	first := ZipCmd{StripRoot: true, Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "name"}
	if err := first.Execute([]string{input}); err != nil {
		t.Fatal("initial execute", err)
	}
	// Recompress the archive into itself: the input zip is also the output.
	second := ZipCmd{Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "name"}
	if err := second.Execute([]string{archive}); err != nil {
		t.Fatal("execute with output equal to input", err)
	}
	zr, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal("open output", err)
	}
	defer zr.Close()
	if len(zr.File) != 2 {
		t.Fatalf("entry count = %d, want 2", len(zr.File))
	}
	got := map[string]string{}
	names := make([]string, 0, len(zr.File))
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
		names = append(names, f.Name)
		got[f.Name] = string(data)
	}
	if len(names) != 2 || names[0] != "a.txt" || names[1] != "b.txt" {
		t.Errorf("unexpected entry order: %v", names)
	}
	if got["a.txt"] != "AAAA" || got["b.txt"] != "BBBB" {
		t.Errorf("unexpected contents: %v", got)
	}
	if names := dirNames(t, dir); len(names) != 1 || names[0] != "a.zip" {
		t.Errorf("temp file left in output directory: %v", names)
	}
}

func TestZipCmdSymlinkOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks are not always available on windows")
	}
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	globalOption.Self = false
	input := t.TempDir()
	if err := os.WriteFile(filepath.Join(input, "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal("write input", err)
	}
	dir := t.TempDir()
	realPath := filepath.Join(dir, "real.zip")
	if err := os.WriteFile(realPath, []byte("old"), 0o600); err != nil {
		t.Fatal("write real", err)
	}
	link := filepath.Join(dir, "out.zip")
	if err := os.Symlink("real.zip", link); err != nil {
		t.Fatal("symlink", err)
	}
	globalOption.Archive = flags.Filename(link)
	cmd := ZipCmd{StripRoot: true, Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
	if err := cmd.Execute([]string{input}); err != nil {
		t.Fatal("execute", err)
	}
	st, err := os.Lstat(link)
	if err != nil {
		t.Fatal("lstat link", err)
	}
	if st.Mode()&os.ModeSymlink == 0 {
		t.Error("output symlink was replaced by a regular file")
	}
	zr, err := zip.OpenReader(realPath)
	if err != nil {
		t.Fatal("open real target", err)
	}
	defer zr.Close()
	if len(zr.File) != 1 || zr.File[0].Name != "a.txt" {
		t.Errorf("unexpected entries in linked target: %v", zr.File)
	}
	if names := dirNames(t, dir); len(names) != 2 {
		t.Errorf("unexpected files in output directory: %v", names)
	}
}

func TestZipCmdCommitFailureLeavesNoTempFile(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	input := t.TempDir()
	if err := os.WriteFile(filepath.Join(input, "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal("write input", err)
	}
	outdir := t.TempDir()
	target := filepath.Join(outdir, "output.zip")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal("mkdir target", err)
	}
	globalOption.Self = false
	globalOption.Archive = flags.Filename(target)
	cmd := ZipCmd{StripRoot: true, Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
	if err := cmd.Execute([]string{input}); err == nil {
		t.Fatal("expected Execute to fail when the output cannot be renamed")
	}
	if names := dirNames(t, outdir); len(names) != 1 || names[0] != "output.zip" {
		t.Errorf("temp file left in output directory: %v", names)
	}
}

func TestZipCmdChooseLastSingleFile(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	input := filepath.Join(t.TempDir(), "single.txt")
	if err := os.WriteFile(input, []byte("hello last\n"), 0o600); err != nil {
		t.Fatal("write input", err)
	}
	output := filepath.Join(t.TempDir(), "output.zip")
	globalOption.Archive = flags.Filename(output)
	cmd := ZipCmd{Last: true, Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
	if err := cmd.Execute([]string{input}); err != nil {
		t.Fatal("execute", err)
	}
	zr, err := zip.OpenReader(output)
	if err != nil {
		t.Fatal("open output", err)
	}
	defer zr.Close()
	if len(zr.File) != 1 || zr.File[0].Name != "single.txt" {
		t.Fatalf("unexpected entries: %v", zr.File)
	}
	rc, err := zr.File[0].Open()
	if err != nil {
		t.Fatal("open entry", err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal("read entry", err)
	}
	if string(data) != "hello last\n" {
		t.Error("content mismatch", string(data))
	}
}

func TestZipCmdInvalidInputFailsWithPath(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	tests := []struct {
		name  string
		setup func(t *testing.T) (input string, wantPath string)
	}{
		{
			name: "missing input",
			setup: func(t *testing.T) (string, string) {
				missing := filepath.Join(t.TempDir(), "missing")
				return missing, missing
			},
		},
		{
			name: "broken zip input",
			setup: func(t *testing.T) (string, string) {
				bad := filepath.Join(t.TempDir(), "broken.zip")
				if err := os.WriteFile(bad, []byte("not a zip"), 0o600); err != nil {
					t.Fatal("write broken zip", err)
				}
				return bad, bad
			},
		},
		{
			name: "broken symlink in directory",
			setup: func(t *testing.T) (string, string) {
				if runtime.GOOS == "windows" {
					t.Skip("symlinks are not always available on windows")
				}
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("ok"), 0o600); err != nil {
					t.Fatal("write ok", err)
				}
				link := filepath.Join(dir, "broken")
				if err := os.Symlink(filepath.Join(dir, "no-such-target"), link); err != nil {
					t.Fatal("symlink", err)
				}
				return dir, link
			},
		},
		{
			name: "unreadable file in directory",
			setup: func(t *testing.T) (string, string) {
				if runtime.GOOS == "windows" {
					t.Skip("chmod 000 does not prevent reading on windows")
				}
				if os.Geteuid() == 0 {
					t.Skip("root can read chmod 000 files")
				}
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("ok"), 0o600); err != nil {
					t.Fatal("write ok", err)
				}
				secret := filepath.Join(dir, "secret.txt")
				if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
					t.Fatal("write secret", err)
				}
				if err := os.Chmod(secret, 0); err != nil {
					t.Fatal("chmod secret", err)
				}
				t.Cleanup(func() {
					_ = os.Chmod(secret, 0o600)
				})
				return dir, secret
			},
		},
		{
			name: "unreadable directory",
			setup: func(t *testing.T) (string, string) {
				if runtime.GOOS == "windows" {
					t.Skip("chmod 000 does not prevent reading on windows")
				}
				if os.Geteuid() == 0 {
					t.Skip("root can read chmod 000 directories")
				}
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("ok"), 0o600); err != nil {
					t.Fatal("write ok", err)
				}
				sub := filepath.Join(dir, "sub")
				if err := os.Mkdir(sub, 0o755); err != nil {
					t.Fatal("mkdir sub", err)
				}
				if err := os.WriteFile(filepath.Join(sub, "hidden.txt"), []byte("hidden"), 0o600); err != nil {
					t.Fatal("write hidden", err)
				}
				if err := os.Chmod(sub, 0); err != nil {
					t.Fatal("chmod sub", err)
				}
				t.Cleanup(func() {
					_ = os.Chmod(sub, 0o755)
				})
				return dir, sub
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			input, wantPath := tc.setup(t)
			output := filepath.Join(t.TempDir(), "output.zip")
			original := []byte("existing output")
			if err := os.WriteFile(output, original, 0o644); err != nil {
				t.Fatal("write output", err)
			}
			globalOption.Archive = flags.Filename(output)
			cmd := ZipCmd{Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
			err := cmd.Execute([]string{input})
			if err == nil {
				t.Fatal("expected error for invalid input")
			}
			if !strings.Contains(err.Error(), wantPath) {
				t.Errorf("error %q does not contain path %q", err, wantPath)
			}
			got, err := os.ReadFile(output)
			if err != nil {
				t.Fatal("read output", err)
			}
			if !bytes.Equal(got, original) {
				t.Error("existing output changed", string(got))
			}
		})
	}
}

func TestZipCmdExcludeSingleFile(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	dir := t.TempDir()
	keep := filepath.Join(dir, "keep.txt")
	skip := filepath.Join(dir, "skip.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0o600); err != nil {
		t.Fatal("write keep", err)
	}
	if err := os.WriteFile(skip, []byte("skip"), 0o600); err != nil {
		t.Fatal("write skip", err)
	}
	output := filepath.Join(t.TempDir(), "output.zip")
	globalOption.Archive = flags.Filename(output)
	cmd := ZipCmd{Exclude: []string{"skip.txt"}, Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
	if err := cmd.Execute([]string{keep, skip}); err != nil {
		t.Fatal("execute", err)
	}
	zipcmd_helper_check(t, output, []string{"keep.txt"})
}

func TestZipCmdDeleteFirstInputSingleFile(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	dirA := t.TempDir()
	dirB := t.TempDir()
	first := filepath.Join(dirA, "removed.txt")
	if err := os.WriteFile(first, []byte("removed"), 0o600); err != nil {
		t.Fatal("write first", err)
	}
	if err := os.WriteFile(filepath.Join(dirB, "kept.txt"), []byte("kept"), 0o600); err != nil {
		t.Fatal("write kept", err)
	}
	output := filepath.Join(t.TempDir(), "output.zip")
	globalOption.Archive = flags.Filename(output)
	cmd := ZipCmd{Delete: true, StripRoot: true, Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
	if err := cmd.Execute([]string{first, dirB}); err != nil {
		t.Fatal("execute", err)
	}
	zipcmd_helper_check(t, output, []string{"kept.txt"})
}

func TestZipCmdDeleteSingleFileKeepsDirEntry(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	base := t.TempDir()
	site := filepath.Join(base, "site")
	if err := os.Mkdir(site, 0o755); err != nil {
		t.Fatal("mkdir site", err)
	}
	if err := os.WriteFile(filepath.Join(site, "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal("write site/a.txt", err)
	}
	t.Chdir(base)
	output := filepath.Join(t.TempDir(), "output.zip")
	globalOption.Archive = flags.Filename(output)
	cmd := ZipCmd{Delete: true, Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
	if err := cmd.Execute([]string{"site/a.txt", "site"}); err != nil {
		t.Fatal("execute", err)
	}
	zipcmd_helper_check(t, output, []string{"site/a.txt"})
}

func TestZipCmdExcludeBrokenSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks are not always available on windows")
	}
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatal("write ok", err)
	}
	if err := os.Symlink(filepath.Join(dir, "missing"), filepath.Join(dir, "broken")); err != nil {
		t.Fatal("symlink", err)
	}
	output := filepath.Join(t.TempDir(), "output.zip")
	globalOption.Archive = flags.Filename(output)
	cmd := ZipCmd{Exclude: []string{"broken"}, StripRoot: true, Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
	if err := cmd.Execute([]string{dir}); err != nil {
		t.Fatal("excluded broken symlink must not fail", err)
	}
	zipcmd_helper_check(t, output, []string{"ok.txt"})
}

func TestZipCmdChooseLastUnreadableCandidate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod 000 does not prevent reading on windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root can read chmod 000 files")
	}
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	dirA := t.TempDir()
	dirB := t.TempDir()
	first := filepath.Join(dirA, "dup.txt")
	second := filepath.Join(dirB, "dup.txt")
	if err := os.WriteFile(first, []byte("first"), 0o600); err != nil {
		t.Fatal("write first", err)
	}
	if err := os.WriteFile(second, []byte("second"), 0o600); err != nil {
		t.Fatal("write second", err)
	}
	if err := os.Chmod(first, 0); err != nil {
		t.Fatal("chmod first", err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(first, 0o600)
	})
	output := filepath.Join(t.TempDir(), "output.zip")
	original := []byte("existing output")
	if err := os.WriteFile(output, original, 0o644); err != nil {
		t.Fatal("write output", err)
	}
	globalOption.Archive = flags.Filename(output)
	cmd := ZipCmd{Last: true, StripRoot: true, Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
	err := cmd.Execute([]string{dirA, dirB})
	if err == nil {
		t.Fatal("expected error for unreadable candidate")
	}
	if !strings.Contains(err.Error(), first) {
		t.Errorf("error %q does not contain path %q", err, first)
	}
	got, err := os.ReadFile(output)
	if err != nil {
		t.Fatal("read output", err)
	}
	if !bytes.Equal(got, original) {
		t.Error("existing output changed", string(got))
	}
}

func TestZipCmdChooseLastDuplicateEntries(t *testing.T) {
	orig_global := globalOption
	orig_logger := slog.Default()
	t.Cleanup(func() {
		globalOption = orig_global
		slog.SetDefault(orig_logger)
	})

	dir := t.TempDir()
	dupZip := filepath.Join(dir, "dup.zip")
	zf, err := os.Create(dupZip)
	if err != nil {
		t.Fatal("create dup.zip", err)
	}
	zw := zip.NewWriter(zf)
	for _, content := range []string{"first", "second"} {
		fw, err := zw.CreateHeader(&zip.FileHeader{Name: "a.txt", Method: zip.Deflate})
		if err != nil {
			t.Fatal("create a.txt entry", err)
		}
		if _, err := fw.Write([]byte(content)); err != nil {
			t.Fatal("write a.txt entry", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal("close dup.zip writer", err)
	}
	if err := zf.Close(); err != nil {
		t.Fatal("close dup.zip", err)
	}

	otherDir := filepath.Join(dir, "other")
	if err := os.Mkdir(otherDir, 0o755); err != nil {
		t.Fatal("mkdir other", err)
	}
	if err := os.WriteFile(filepath.Join(otherDir, "a.txt"), []byte("other"), 0o600); err != nil {
		t.Fatal("write other/a.txt", err)
	}

	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "other then dup", args: []string{otherDir, dupZip}, want: "second"},
		{name: "dup then other", args: []string{dupZip, otherDir}, want: "other"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logbuf bytes.Buffer
			slog.SetDefault(slog.New(slog.NewTextHandler(&logbuf, &slog.HandlerOptions{Level: slog.LevelDebug})))
			output := filepath.Join(t.TempDir(), "output.zip")
			globalOption.Self = false
			globalOption.Archive = flags.Filename(output)
			cmd := ZipCmd{Last: true, StripRoot: true, Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
			if err := cmd.Execute(tt.args); err != nil {
				t.Fatal("Execute", err)
			}
			zr, err := zip.OpenReader(output)
			if err != nil {
				t.Fatal("open output", err)
			}
			defer zr.Close()
			var chosen *zip.File
			for _, f := range zr.File {
				if f.Name == "a.txt" {
					chosen = f
				}
			}
			if chosen == nil {
				t.Fatalf("a.txt not found in output: %v", zr.File)
			}
			rc, err := chosen.Open()
			if err != nil {
				t.Fatal("open entry", err)
			}
			defer rc.Close()
			data, err := io.ReadAll(rc)
			if err != nil {
				t.Fatal("read entry", err)
			}
			if string(data) != tt.want {
				t.Errorf("a.txt content = %q, want %q", data, tt.want)
			}
			if strings.Contains(logbuf.String(), "root not found") {
				t.Errorf("unexpected log: %s", logbuf.String())
			}
		})
	}
}

// checkArchiveNames verifies that every name is a slash-separated relative
// path without "." or ".." elements.
func checkArchiveNames(t *testing.T, names []string) {
	t.Helper()
	for _, name := range names {
		if name == "" {
			t.Error("empty entry name")
			continue
		}
		if strings.HasPrefix(name, "/") {
			t.Errorf("entry name must be relative: %q", name)
		}
		if strings.Contains(name, `\`) {
			t.Errorf("entry name must use slash: %q", name)
		}
		for _, elem := range strings.Split(name, "/") {
			if elem == ".." || elem == "." {
				t.Errorf("entry name must not contain %q: %q", elem, name)
			}
		}
	}
}

func equalNameSets(got []string, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	seen := make(map[string]int, len(want))
	for _, name := range want {
		seen[name]++
	}
	for _, name := range got {
		if seen[name] == 0 {
			return false
		}
		seen[name]--
	}
	return true
}

func TestZipCmdNormalizesInputZipEntryNames(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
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
	output := filepath.Join(t.TempDir(), "out.zip")
	globalOption.Archive = flags.Filename(output)
	cmd := ZipCmd{Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
	if err := cmd.Execute([]string{inzip}); err != nil {
		t.Fatal("execute", err)
	}
	got := readZipNamesInOrder(t, output)
	checkArchiveNames(t, got)
	want := []string{"parent.txt", "root.txt", "win/dir/file.txt", "flat.txt", "ok/file.txt"}
	if !equalNameSets(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestZipCmdNormalizesAbsoluteInputDirNames(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	dir := filepath.Join(t.TempDir(), "site", "assets")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal("mkdir", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal("write", err)
	}
	if !filepath.IsAbs(dir) {
		t.Fatal("expected an absolute path", dir)
	}
	output := filepath.Join(t.TempDir(), "out.zip")
	globalOption.Archive = flags.Filename(output)
	cmd := ZipCmd{Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
	if err := cmd.Execute([]string{dir}); err != nil {
		t.Fatal("execute", err)
	}
	got := readZipNamesInOrder(t, output)
	checkArchiveNames(t, got)
	if len(got) != 1 || !strings.HasSuffix(got[0], "site/assets/a.txt") {
		t.Errorf("got %v, want one entry ending in site/assets/a.txt", got)
	}
}

func TestZipCmdNormalizesParentRelativeInputDirNames(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal("getwd", err)
	}
	dir := filepath.Join(t.TempDir(), "site", "assets")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal("mkdir", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal("write", err)
	}
	rel, err := filepath.Rel(cwd, dir)
	if err != nil {
		t.Skip("cannot make the temporary directory relative to the working directory", err)
	}
	if !strings.HasPrefix(rel, "..") {
		t.Skip("temporary directory is below the working directory", rel)
	}
	output := filepath.Join(t.TempDir(), "out.zip")
	globalOption.Archive = flags.Filename(output)
	cmd := ZipCmd{Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
	if err := cmd.Execute([]string{rel}); err != nil {
		t.Fatal("execute", err)
	}
	got := readZipNamesInOrder(t, output)
	checkArchiveNames(t, got)
	if len(got) != 1 || !strings.HasSuffix(got[0], "site/assets/a.txt") {
		t.Errorf("got %v, want one entry ending in site/assets/a.txt", got)
	}
}

func TestZipCmdRejectsEnvArchiveOutput(t *testing.T) {
	input := t.TempDir()
	if err := os.WriteFile(filepath.Join(input, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal("write input", err)
	}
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
	_, stderr := runcmd_test(t, []string{"ziphttp", "zip", "-s", input}, 1)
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

func TestZipCmdExplicitArchiveOverridesEnv(t *testing.T) {
	input := t.TempDir()
	if err := os.WriteFile(filepath.Join(input, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal("write input", err)
	}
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
	outdir := t.TempDir()
	outzip := filepath.Join(outdir, "out.zip")
	runcmd_test(t, []string{"ziphttp", "zip", "-f", outzip, "-s", input}, 0)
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

type fakeZipIO struct {
	name     string
	closeErr error
	order    *[]string
}

func (z *fakeZipIO) Reader() (*zip.Reader, error) { return nil, nil }
func (z *fakeZipIO) Writer() (*zip.Writer, error) { return nil, nil }
func (z *fakeZipIO) Close() error {
	if z.order != nil {
		*z.order = append(*z.order, z.name)
	}
	return z.closeErr
}
func (z *fakeZipIO) String() string { return z.name }

func TestZipCmdCopyAsisErrors(t *testing.T) {
	t.Parallel()
	data := buildStoredZip(t, "", rawZipEntry{name: "a.txt", content: []byte(strings.Repeat("A", 5000))})
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal("open zip", err)
	}
	cf := &ChooseFile{Name: "a.txt", ZipFile: zr.File[0]}
	tests := []struct {
		name    string
		outName string
		wantErr bool
	}{
		{name: "create raw header write error", outName: strings.Repeat("n", 5000), wantErr: true},
		{name: "copy data write error", outName: "a.txt", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			zw := zip.NewWriter(&failWriter{failAfter: 0})
			cmd := ZipCmd{}
			err := cmd.copy_asis(zw, tc.outName, cf)
			if (err != nil) != tc.wantErr {
				t.Fatalf("copy_asis error = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestZipCmdCopyCompressJobStoredPattern(t *testing.T) {
	t.Parallel()
	td := t.TempDir()
	if err := os.WriteFile(filepath.Join(td, "keep.bin"), []byte("hello"), 0o600); err != nil {
		t.Fatal("write", err)
	}
	cf := &ChooseFile{Root: td, Name: "keep.bin", UncompressedSize: 5}
	jobs := make(chan CompressWork, 1)
	cmd := ZipCmd{method: zip.Deflate, Stored: []string{"*.bin"}}
	if err := cmd.copy_compress_job(jobs, "keep.bin", cf); err != nil {
		t.Fatal("copy_compress_job", err)
	}
	if len(jobs) != 1 {
		t.Fatalf("jobs = %d, want 1", len(jobs))
	}
	job := <-jobs
	if job.Header.Method != zip.Store {
		t.Errorf("method = %d, want Store", job.Header.Method)
	}
}

func TestValidCompressLevelUnknownMethod(t *testing.T) {
	t.Parallel()
	if validCompressLevel("unknown", -1) {
		t.Error("validCompressLevel accepted an unknown method")
	}
}

func TestZipCmdSkipsDirectoryEntryInInputZip(t *testing.T) {
	orig_global := globalOption
	t.Cleanup(func() { globalOption = orig_global })

	td := t.TempDir()
	input := filepath.Join(td, "input.zip")
	f, err := os.Create(input)
	if err != nil {
		t.Fatal("create zip", err)
	}
	zw := zip.NewWriter(f)
	dirh := &zip.FileHeader{Name: "sub/", Method: zip.Store}
	dirh.SetMode(os.ModeDir | 0o755)
	if _, err := zw.CreateHeader(dirh); err != nil {
		t.Fatal("create dir entry", err)
	}
	fw, err := zw.CreateHeader(&zip.FileHeader{Name: "sub/a.txt", Method: zip.Deflate})
	if err != nil {
		t.Fatal("create file entry", err)
	}
	if _, err := fw.Write([]byte("hello")); err != nil {
		t.Fatal("write file entry", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal("close zip", err)
	}
	if err := f.Close(); err != nil {
		t.Fatal("close file", err)
	}

	output := filepath.Join(t.TempDir(), "out.zip")
	globalOption.Self = false
	globalOption.Archive = flags.Filename(output)
	cmd := ZipCmd{Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
	if err := cmd.Execute([]string{input}); err != nil {
		t.Fatal("Execute", err)
	}
	zr, err := zip.OpenReader(output)
	if err != nil {
		t.Fatal("open output", err)
	}
	defer zr.Close()
	if len(zr.File) != 1 || zr.File[0].Name != "sub/a.txt" {
		t.Errorf("unexpected entries: %v", zr.File)
	}
}

func TestZipCmdExecuteMkdirTempError(t *testing.T) {
	orig_global := globalOption
	t.Cleanup(func() { globalOption = orig_global })
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))

	input := t.TempDir()
	if err := os.WriteFile(filepath.Join(input, "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal("write input", err)
	}
	globalOption.Self = false
	globalOption.Archive = flags.Filename(filepath.Join(t.TempDir(), "out.zip"))
	cmd := ZipCmd{StripRoot: true, Method: "deflate", Level: -1, Parallel: 1, InMemory: false, SortBy: "none"}
	if err := cmd.Execute([]string{input}); err == nil {
		t.Fatal("expected Execute to fail when TMPDIR does not exist")
	}
}

func TestZipCmdExecuteCloseZipIOsError(t *testing.T) {
	orig_global := globalOption
	t.Cleanup(func() { globalOption = orig_global })
	origClose := closeZipIOsFunc
	t.Cleanup(func() { closeZipIOsFunc = origClose })
	want := errors.New("zipio close failed")
	closeZipIOsFunc = func([]ZipIO) error { return want }

	input := t.TempDir()
	if err := os.WriteFile(filepath.Join(input, "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal("write input", err)
	}
	globalOption.Self = false
	globalOption.Archive = flags.Filename(filepath.Join(t.TempDir(), "out.zip"))
	cmd := ZipCmd{StripRoot: true, Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
	if err := cmd.Execute([]string{input}); !errors.Is(err, want) {
		t.Fatalf("Execute error = %v, want %v", err, want)
	}
}

func TestZipCmdExecuteExistingSitemapDisablesGeneration(t *testing.T) {
	orig_global := globalOption
	t.Cleanup(func() { globalOption = orig_global })

	td := t.TempDir()
	input := filepath.Join(td, "input.zip")
	if err := os.WriteFile(input, buildStoredZip(t, "",
		rawZipEntry{name: "sitemap.xml", content: []byte("<urlset></urlset>")},
		rawZipEntry{name: "a.txt", content: []byte("hello")},
	), 0o600); err != nil {
		t.Fatal("write input zip", err)
	}
	output := filepath.Join(t.TempDir(), "out.zip")
	globalOption.Self = false
	globalOption.Archive = flags.Filename(output)
	cmd := ZipCmd{Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none", SiteMap: "https://example.com"}
	if err := cmd.Execute([]string{input}); err != nil {
		t.Fatal("Execute", err)
	}
	zr, err := zip.OpenReader(output)
	if err != nil {
		t.Fatal("open output", err)
	}
	defer zr.Close()
	count := 0
	for _, f := range zr.File {
		if f.Name == "sitemap.xml" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("sitemap.xml entries = %d, want 1", count)
	}
}

func TestZipCmdExecuteOutputDirectoryMissing(t *testing.T) {
	orig_global := globalOption
	t.Cleanup(func() { globalOption = orig_global })

	input := t.TempDir()
	if err := os.WriteFile(filepath.Join(input, "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal("write input", err)
	}
	globalOption.Self = false
	globalOption.Archive = flags.Filename(filepath.Join(t.TempDir(), "missing", "out.zip"))
	cmd := ZipCmd{StripRoot: true, Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
	if err := cmd.Execute([]string{input}); err == nil {
		t.Fatal("expected Execute to fail when the output directory does not exist")
	}
}

func TestZipCmdExecutePrepareOutputError(t *testing.T) {
	orig_global := globalOption
	t.Cleanup(func() { globalOption = orig_global })
	useFakeOutput(t, &fakeTempFile{failAll: true})

	input := t.TempDir()
	if err := os.WriteFile(filepath.Join(input, "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal("write input", err)
	}
	globalOption.Self = true
	globalOption.Archive = flags.Filename(filepath.Join(t.TempDir(), "out.zip"))
	cmd := ZipCmd{StripRoot: true, Method: "deflate", Level: -1, Parallel: 1, InMemory: true, SortBy: "none"}
	if err := cmd.Execute([]string{input}); !errors.Is(err, errFakeWrite) {
		t.Fatalf("Execute error = %v, want %v", err, errFakeWrite)
	}
}

func TestZipCmdCompressProcessErrorBranches(t *testing.T) {
	t.Run("last choose error", func(t *testing.T) {
		cmd := ZipCmd{
			method: zip.Deflate,
			Last:   true,
			nametable: map[string][]*ChooseFile{
				"a.txt": {
					{Root: filepath.Join(t.TempDir(), "missing1"), Name: "a.txt"},
					{Root: filepath.Join(t.TempDir(), "missing2"), Name: "a.txt"},
				},
			},
		}
		jobs := make(chan CompressWork, 1)
		sm := SiteMapRoot{}
		if err := cmd.compress_process(&sm, zip.NewWriter(&bytes.Buffer{}), jobs); err == nil {
			t.Fatal("expected a choose error")
		}
	})
	t.Run("last invalid baseurl", func(t *testing.T) {
		td := t.TempDir()
		if err := os.WriteFile(filepath.Join(td, "a.txt"), []byte("abc"), 0o600); err != nil {
			t.Fatal("write", err)
		}
		cmd := ZipCmd{
			method:  zip.Deflate,
			Last:    true,
			BaseURL: "://invalid",
			args:    []string{td},
			nametable: map[string][]*ChooseFile{
				"a.txt": {{Root: td, Name: "a.txt", ModTime: time.Unix(1, 0), UncompressedSize: 3}},
			},
		}
		jobs := make(chan CompressWork, 1)
		sm := SiteMapRoot{}
		if err := cmd.compress_process(&sm, zip.NewWriter(&bytes.Buffer{}), jobs); err == nil {
			t.Fatal("expected an error for an invalid baseurl")
		}
		if len(jobs) != 0 {
			t.Fatalf("jobs = %d, want 0", len(jobs))
		}
	})
	t.Run("choose error", func(t *testing.T) {
		cmd := ZipCmd{
			method: zip.Deflate,
			nametable: map[string][]*ChooseFile{
				"a.txt": {
					{Root: filepath.Join(t.TempDir(), "missing1"), Name: "a.txt"},
					{Root: filepath.Join(t.TempDir(), "missing2"), Name: "a.txt"},
				},
			},
		}
		jobs := make(chan CompressWork, 1)
		sm := SiteMapRoot{}
		if err := cmd.compress_process(&sm, zip.NewWriter(&bytes.Buffer{}), jobs); err == nil {
			t.Fatal("expected a choose error")
		}
	})
	t.Run("nil target", func(t *testing.T) {
		cmd := ZipCmd{
			method:    zip.Deflate,
			nametable: map[string][]*ChooseFile{"x.txt": {nil}},
		}
		jobs := make(chan CompressWork, 1)
		sm := SiteMapRoot{}
		if err := cmd.compress_process(&sm, zip.NewWriter(&bytes.Buffer{}), jobs); err == nil {
			t.Fatal("expected an error for a nil candidate")
		}
	})
	t.Run("progress", func(t *testing.T) {
		td := t.TempDir()
		if err := os.WriteFile(filepath.Join(td, "a.txt"), []byte("abc"), 0o600); err != nil {
			t.Fatal("write", err)
		}
		cmd := ZipCmd{
			method:   zip.Deflate,
			Progress: true,
			nametable: map[string][]*ChooseFile{
				"a.txt": {{Root: td, Name: "a.txt", ModTime: time.Unix(1, 0), UncompressedSize: 3}},
			},
		}
		oldStderr := os.Stderr
		devnull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal("open devnull", err)
		}
		defer devnull.Close()
		os.Stderr = devnull
		defer func() { os.Stderr = oldStderr }()
		jobs := make(chan CompressWork, 1)
		sm := SiteMapRoot{}
		if err := cmd.compress_process(&sm, zip.NewWriter(&bytes.Buffer{}), jobs); err != nil {
			t.Fatal("compress_process", err)
		}
		if len(jobs) != 1 {
			t.Fatalf("jobs = %d, want 1", len(jobs))
		}
	})
}

func TestZipCmdGenerateSitemapWriteErrors(t *testing.T) {
	t.Parallel()
	t.Run("create header error", func(t *testing.T) {
		zw := zip.NewWriter(&failWriter{failAfter: 0})
		pad, err := zw.CreateHeader(&zip.FileHeader{Name: "pad", Method: zip.Store})
		if err != nil {
			t.Fatal("create pad", err)
		}
		if _, err := pad.Write(make([]byte, 4030)); err != nil {
			t.Fatal("write pad", err)
		}
		cmd := ZipCmd{SiteMap: "https://example.com"}
		root := SiteMapRoot{}
		if err := root.initialize(); err != nil {
			t.Fatal("init", err)
		}
		if err := cmd.generate_sitemap(&root, zw); err == nil {
			t.Fatal("expected CreateHeader error")
		}
	})
	t.Run("write body error", func(t *testing.T) {
		zw := zip.NewWriter(&failWriter{failAfter: 0})
		cmd := ZipCmd{SiteMap: "https://example.com"}
		root := SiteMapRoot{}
		if err := root.initialize(); err != nil {
			t.Fatal("init", err)
		}
		root.SiteList = []*SiteURL{{URL: strings.Repeat("a", 5000), UpdatedAt: time.Unix(1, 0)}}
		if err := cmd.generate_sitemap(&root, zw); err == nil {
			t.Fatal("expected write error")
		}
	})
}

func TestCloseZipIOs(t *testing.T) {
	t.Parallel()
	errA := errors.New("close a failed")
	var order []string
	ios := []ZipIO{
		nil,
		&fakeZipIO{name: "a", closeErr: errA, order: &order},
		&fakeZipIO{name: "b", order: &order},
	}
	err := closeZipIOs(ios)
	if !errors.Is(err, errA) {
		t.Errorf("closeZipIOs error = %v, want %v", err, errA)
	}
	if got := strings.Join(order, ","); got != "a,b" {
		t.Errorf("close order = %q, want %q", got, "a,b")
	}
}

func TestZipCmdExecuteClosesZipIOs(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	origClose := closeZipIOsFunc
	t.Cleanup(func() {
		closeZipIOsFunc = origClose
	})
	tests := []struct {
		name    string
		baseURL string
		wantErr bool
	}{
		{name: "success"},
		{name: "compress error", baseURL: "http://example.com/%zz", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var closedDirs []string
			closeZipIOsFunc = func(ios []ZipIO) error {
				for _, z := range ios {
					fz, ok := z.(*FileZip)
					if !ok {
						continue
					}
					dir := filepath.Dir(fz.name)
					_, statErr := os.Stat(dir)
					if statErr != nil {
						t.Errorf("temp dir %s was removed before ZipIO was closed: %v", dir, statErr)
						continue
					}
					closedDirs = append(closedDirs, dir)
				}
				return origClose(ios)
			}
			t.Cleanup(func() {
				closeZipIOsFunc = origClose
			})
			globalOption.Self = false
			input := t.TempDir()
			if err := os.WriteFile(filepath.Join(input, "a.txt"), []byte("hello"), 0o600); err != nil {
				t.Fatal("write input", err)
			}
			globalOption.Archive = flags.Filename(filepath.Join(t.TempDir(), "out.zip"))
			cmd := ZipCmd{
				StripRoot: true,
				Method:    "deflate",
				Level:     -1,
				Parallel:  2,
				InMemory:  false,
				SortBy:    "none",
				BaseURL:   tc.baseURL,
			}
			err := cmd.Execute([]string{input})
			if tc.wantErr && err == nil {
				t.Fatal("expected Execute to fail")
			}
			if !tc.wantErr && err != nil {
				t.Fatal("Execute", err)
			}
			if len(cmd.zipios) == 0 {
				t.Fatal("no ZipIO was created")
			}
			if len(closedDirs) == 0 {
				t.Fatal("closeZipIOs was not called with a FileZip")
			}
			tmpdir := ""
			for i, z := range cmd.zipios {
				fz, ok := z.(*FileZip)
				if !ok {
					t.Fatalf("ZipIO %d is %T, want *FileZip", i, z)
				}
				if fz.fp != nil {
					t.Errorf("ZipIO %d was not closed", i)
				}
				if tmpdir == "" {
					tmpdir = filepath.Dir(fz.name)
				}
			}
			if _, err := os.Stat(tmpdir); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("temp dir %s still exists: %v", tmpdir, err)
			}
		})
	}
}
