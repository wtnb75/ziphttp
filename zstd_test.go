package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/jessevdk/go-flags"
	"github.com/klauspost/compress/zstd"
)

type testZipWriter struct {
	method uint16
	comp   zip.Compressor
}

func (t *testZipWriter) RegisterCompressor(method uint16, comp zip.Compressor) {
	t.method = method
	t.comp = comp
}

func TestMakeZstdWriter(t *testing.T) {
	t.Parallel()
	tw := &testZipWriter{}
	MakeZstdWriter(tw, -1)
	if tw.comp == nil {
		t.Fatal("compressor not registered")
	}
	if tw.method != Zstd {
		t.Error("method", tw.method)
	}
	wr, err := tw.comp(&bytes.Buffer{})
	if err != nil {
		t.Error("compressor", err)
		return
	}
	if _, err = wr.Write([]byte("hello")); err != nil {
		t.Error("write", err)
	}
	if err = wr.Close(); err != nil {
		t.Error("close", err)
	}
}

func TestMakeZstdWriterExplicitLevel(t *testing.T) {
	t.Parallel()
	tw := &testZipWriter{}
	MakeZstdWriter(tw, 3)
	if tw.comp == nil {
		t.Fatal("compressor not registered")
	}
	wr, err := tw.comp(&bytes.Buffer{})
	if err != nil {
		t.Error("compressor", err)
		return
	}
	if _, err = wr.Write([]byte("hello")); err != nil {
		t.Error("write", err)
	}
	if err = wr.Close(); err != nil {
		t.Error("close", err)
	}
}

func TestZstdRoundTrip(t *testing.T) {
	t.Parallel()
	tw := &testZipWriter{}
	MakeZstdWriter(tw, -1)
	if tw.comp == nil {
		t.Fatal("compressor not registered")
	}
	buf := &bytes.Buffer{}
	zw := zip.NewWriter(buf)
	zw.RegisterCompressor(Zstd, tw.comp)
	fw, err := zw.CreateHeader(&zip.FileHeader{Name: "hello.txt", Method: Zstd})
	if err != nil {
		t.Fatal("create header", err)
	}
	want := []byte("hello world, zstd round trip")
	if _, err := fw.Write(want); err != nil {
		t.Fatal("write", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal("close writer", err)
	}
	// init()'s zip.RegisterDecompressor(Zstd, ...) is global, so opening
	// through the standard archive/zip.Reader exercises it directly.
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal("open reader", err)
	}
	if len(zr.File) != 1 {
		t.Fatalf("expected 1 file, got %d", len(zr.File))
	}
	rc, err := zr.File[0].Open()
	if err != nil {
		t.Fatal("open entry", err)
	}
	defer rc.Close()
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal("read entry", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("round trip mismatch: got %q, want %q", got, want)
	}
}

func TestZstdDecompressInvalidStream(t *testing.T) {
	t.Parallel()
	raw := []byte("not a zstd stream")
	archive := makeRawEntryZip(t, "broken.zst", Zstd, raw)
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal("open reader", err)
	}
	rc, err := zr.File[0].Open()
	if err != nil {
		t.Fatal("open entry", err)
	}
	defer rc.Close()
	if _, err := io.ReadAll(rc); err == nil {
		t.Error("expected error reading an invalid zstd stream")
	}
}

func TestZstdDecompressRejectsHugeWindow(t *testing.T) {
	t.Parallel()
	// A zstd frame header (magic, frame header descriptor, window descriptor)
	// declaring a 256MiB window. The decoder must reject it instead of
	// allocating that much memory.
	raw := []byte{0x28, 0xb5, 0x2f, 0xfd, 0x00, 0x90}
	archive := makeRawEntryZip(t, "huge.zst", Zstd, raw)
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal("open reader", err)
	}
	rc, err := zr.File[0].Open()
	if err != nil {
		t.Fatal("open entry", err)
	}
	defer rc.Close()
	_, err = io.ReadAll(rc)
	if err == nil {
		t.Fatal("expected an error for a window above 128MiB")
	}
	if !errors.Is(err, zstd.ErrWindowSizeExceeded) && !errors.Is(err, zstd.ErrDecoderSizeExceeded) {
		t.Error("unexpected error", err)
	}
}

func TestZstdErrorReader(t *testing.T) {
	t.Parallel()
	want := errors.New("decoder setup failed")
	r := zstdErrorReader{err: want}
	if n, err := r.Read(make([]byte, 8)); n != 0 || !errors.Is(err, want) {
		t.Errorf("Read = %d, %v, want 0, %v", n, err, want)
	}
	if err := r.Close(); err != nil {
		t.Errorf("Close = %v, want nil", err)
	}
}

func TestZipCmdZstdRoundTrip(t *testing.T) {
	orig_global := globalOption
	defer func() {
		globalOption = orig_global
	}()
	inputdir := t.TempDir()
	content := bytes.Repeat([]byte("hello world, zstd round trip\n"), 64)
	if err := os.WriteFile(filepath.Join(inputdir, "hello.txt"), content, 0o600); err != nil {
		t.Fatal("write input", err)
	}
	output := filepath.Join(t.TempDir(), "output.zip")
	globalOption.Archive = flags.Filename(output)
	cmd := ZipCmd{StripRoot: true, Method: "zstd", Level: -1, Parallel: 1, SortBy: "none"}
	if err := cmd.Execute([]string{inputdir}); err != nil {
		t.Fatal("execute", err)
	}
	zr, err := zip.OpenReader(output)
	if err != nil {
		t.Fatal("open output", err)
	}
	defer zr.Close()
	if len(zr.File) != 1 {
		t.Fatalf("expected 1 file, got %d", len(zr.File))
	}
	fi := zr.File[0]
	if fi.Method != Zstd {
		t.Fatalf("method = %d, want zstd", fi.Method)
	}
	rc, err := fi.Open()
	if err != nil {
		t.Fatal("open entry", err)
	}
	defer rc.Close()
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal("read entry", err)
	}
	if !bytes.Equal(got, content) {
		t.Error("round trip mismatch")
	}
}
