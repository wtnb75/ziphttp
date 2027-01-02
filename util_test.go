package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCopyGzip(t *testing.T) {
	t.Parallel()
	fpname := prepare_testzip(t)
	if fpname == "" {
		t.Error("prepare")
		return
	}
	defer os.Remove(fpname)
	zf, err := zip.OpenReader(fpname)
	if err != nil {
		t.Error("open zip", err)
		return
	}
	defer zf.Close()
	for _, zff := range zf.File {
		buf := &bytes.Buffer{}
		res, err := CopyGzip(buf, zff)
		if err != nil {
			t.Error("CopyGzip", zff.Name, err)
		}
		if res < int64(zff.CompressedSize64) {
			t.Error("short copy?", zff.Name, res)
		}
		rd, err := gzip.NewReader(buf)
		if err != nil {
			t.Error("gzip reader", zff.Name, err)
		}
		defer rd.Close()
		data, err := io.ReadAll(rd)
		if err != nil {
			t.Error("gzip read", zff.Name, err)
		}
		if len(data) != int(zff.UncompressedSize64) {
			t.Error("length mismatch", zff.Name, len(data), zff.UncompressedSize64)
		}
	}
}

func TestCopyGzipCloseError(t *testing.T) {
	t.Parallel()
	data := buildStoredZip(t, "", rawZipEntry{name: "a.txt", content: []byte("hello")})
	path := writeTempArchive(t, data)
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal("open zip", err)
	}
	defer func() { _ = zr.Close() }()
	// Allow the gzip header write and fail the flush on Close.
	dst := &failWriter{failAfter: GzipHeaderSize}
	written, err := CopyGzip(dst, zr.File[0])
	if err == nil {
		t.Errorf("expected error when the gzip writer Close fails (written=%d)", written)
	}
}

func Test_ispat(t *testing.T) {
	t.Parallel()
	if ispat([]byte("hello.txt"), []string{"text/*"}) != true {
		t.Error("hello.txt")
	}
	if ispat([]byte("hello.txt"), []string{"application/json", "text/*"}) != true {
		t.Error("hello.txt(multiple)")
	}
	if ispat([]byte("hello.txt"), []string{"image/*", "application/*"}) != false {
		t.Error("hello.txt(image)")
	}
}

func Test_ismatch(t *testing.T) {
	t.Parallel()
	if ismatch("hello.txt", []string{"*.html", "hello.*"}) != true {
		t.Error("hello.txt")
	}
	if ismatch("hello.txt", []string{"*.html", "abcde.*", "image.jpg"}) != false {
		t.Error("hello.txt(mismatch)")
	}
	if ismatch("hello.txt", []string{""}) != false {
		t.Error("hello.txt(empty)")
	}
	if ismatch("", []string{"abcde"}) != false {
		t.Error("empty")
	}
}

func TestArchiveOffset(t *testing.T) {
	t.Parallel()
	fpname := prepare_testzip(t)
	if fpname == "" {
		t.Error("prepare")
		return
	}
	defer os.Remove(fpname)
	res, err := ArchiveOffset(fpname)
	if err != nil {
		t.Error("error", err)
	}
	if res != 0 {
		t.Error("offset", res, "!=", 0)
	}
}

func TestArchiveOffset2(t *testing.T) {
	t.Parallel()
	tmpf, err := os.CreateTemp(t.TempDir(), "")
	if err != nil {
		t.Error("tempfile", err)
		panic(err)
	}
	defer os.Remove(tmpf.Name())
	if err = tmpf.Truncate(1024 * 1024); err != nil {
		t.Error("truncate", err)
		panic(err)
	}
	if _, err = tmpf.Seek(1024*1024, io.SeekStart); err != nil {
		t.Error("seek", err)
		panic(err)
	}
	zw := zip.NewWriter(tmpf)
	zw.SetOffset(1024 * 1024)
	cr, err := zw.Create("hello.txt")
	if err != nil {
		t.Error("error", err)
		panic(err)
	}
	if _, err = cr.Write([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9}); err != nil {
		t.Error("write", err)
		panic(err)
	}
	err = zw.Flush()
	if err != nil {
		t.Error("flush", err)
	}
	err = zw.Close()
	if err != nil {
		t.Error("close", err)
	}
	tmpf.Close()
	res, err := ArchiveOffset(tmpf.Name())
	if err != nil {
		t.Error("error", err)
	}
	if res != 1024*1024 {
		t.Error("offset", res, "!=", 1024*1024)
	}
}

func TestArchiveOffsetEOCDNotFound(t *testing.T) {
	t.Parallel()
	tmpf, err := os.CreateTemp(t.TempDir(), "")
	if err != nil {
		t.Fatal("tempfile", err)
	}
	defer os.Remove(tmpf.Name())
	// 600 zero bytes: long enough for the -512-from-end seek to succeed,
	// but contains no EOCD signature anywhere.
	if _, err := tmpf.Write(make([]byte, 600)); err != nil {
		t.Fatal("write", err)
	}
	tmpf.Close()

	if _, err := ArchiveOffset(tmpf.Name()); err == nil {
		t.Error("expected error when EOCD signature is not found")
	}
}

func TestArchiveOffsetInvalidCentralDirectorySignature(t *testing.T) {
	t.Parallel()
	tmpf, err := os.CreateTemp(t.TempDir(), "")
	if err != nil {
		t.Fatal("tempfile", err)
	}
	defer os.Remove(tmpf.Name())

	// 500 zero bytes of padding, then a hand-built 22-byte EOCD record
	// whose cdsize (50) points back into the zero padding -- so the
	// central directory entry archive/zip reads is all zero bytes, which
	// can never start with the PK\x01\x02 signature. The record count is 1
	// so the malformed central directory is rejected.
	padding := make([]byte, 500)
	if _, err := tmpf.Write(padding); err != nil {
		t.Fatal("write padding", err)
	}
	eocd := make([]byte, 22)
	copy(eocd[0:4], []byte{0x50, 0x4b, 0x05, 0x06})
	binary.LittleEndian.PutUint16(eocd[10:12], 1)  // total entries
	binary.LittleEndian.PutUint32(eocd[12:16], 50) // cdsize
	if _, err := tmpf.Write(eocd); err != nil {
		t.Fatal("write eocd", err)
	}
	tmpf.Close()

	if _, err := ArchiveOffset(tmpf.Name()); err == nil {
		t.Error("expected error for invalid central directory signature")
	}
}

func TestArchiveOffsetTruncatedEOCD(t *testing.T) {
	t.Parallel()
	tmpf, err := os.CreateTemp(t.TempDir(), "")
	if err != nil {
		t.Fatal("tempfile", err)
	}
	defer os.Remove(tmpf.Name())

	// 596 zero bytes of padding, then the 4-byte EOCD signature as the very
	// last bytes of the file. The -512-from-end read window then ends right
	// at the signature, leaving no room to read the cdsize field that
	// should follow it in a well-formed EOCD record. Before the bounds
	// check this panicked with "slice bounds out of range" instead of
	// returning an error.
	padding := make([]byte, 596)
	if _, err := tmpf.Write(padding); err != nil {
		t.Fatal("write padding", err)
	}
	if _, err := tmpf.Write([]byte{0x50, 0x4b, 0x05, 0x06}); err != nil {
		t.Fatal("write eocd signature", err)
	}
	tmpf.Close()

	if _, err := ArchiveOffset(tmpf.Name()); err == nil {
		t.Error("expected error for truncated EOCD record, got nil")
	}
}

func TestArchiveOffsetOld(t *testing.T) {
	t.Parallel()
	fname := prepare_testzip(t)
	res, err := ArchiveOffset_Old(fname)
	if err != nil {
		t.Error("ArchiveOffset_Old", err)
		return
	}
	if res < 0 {
		t.Error("offset", res)
	}
}

// rawZipEntry describes a stored entry for building a ZIP by hand.
type rawZipEntry struct {
	name         string
	content      []byte
	localExtra   []byte
	centralExtra []byte
}

// buildRawZip returns an uncompressed ZIP with the given local entries.
// Central directory records are written in centralOrder (indexes into
// entries); when centralOrder is nil, entries order is used.
func buildRawZip(t *testing.T, entries []rawZipEntry, centralOrder []int) []byte {
	t.Helper()
	var buf bytes.Buffer
	localOffsets := make([]uint32, len(entries))
	for i, e := range entries {
		localOffsets[i] = uint32(buf.Len())
		crc := crc32.ChecksumIEEE(e.content)
		size := uint32(len(e.content))
		var hdr [30]byte
		binary.LittleEndian.PutUint32(hdr[0:4], 0x04034b50)
		binary.LittleEndian.PutUint16(hdr[4:6], 20)
		binary.LittleEndian.PutUint32(hdr[14:18], crc)
		binary.LittleEndian.PutUint32(hdr[18:22], size)
		binary.LittleEndian.PutUint32(hdr[22:26], size)
		binary.LittleEndian.PutUint16(hdr[26:28], uint16(len(e.name)))
		binary.LittleEndian.PutUint16(hdr[28:30], uint16(len(e.localExtra)))
		buf.Write(hdr[:])
		buf.WriteString(e.name)
		buf.Write(e.localExtra)
		buf.Write(e.content)
	}
	cdStart := uint32(buf.Len())
	if centralOrder == nil {
		centralOrder = make([]int, len(entries))
		for i := range entries {
			centralOrder[i] = i
		}
	}
	for _, idx := range centralOrder {
		e := entries[idx]
		crc := crc32.ChecksumIEEE(e.content)
		size := uint32(len(e.content))
		var hdr [46]byte
		binary.LittleEndian.PutUint32(hdr[0:4], 0x02014b50)
		binary.LittleEndian.PutUint16(hdr[4:6], 20)
		binary.LittleEndian.PutUint16(hdr[6:8], 20)
		binary.LittleEndian.PutUint32(hdr[16:20], crc)
		binary.LittleEndian.PutUint32(hdr[20:24], size)
		binary.LittleEndian.PutUint32(hdr[24:28], size)
		binary.LittleEndian.PutUint16(hdr[28:30], uint16(len(e.name)))
		binary.LittleEndian.PutUint16(hdr[30:32], uint16(len(e.centralExtra)))
		binary.LittleEndian.PutUint32(hdr[42:46], localOffsets[idx])
		buf.Write(hdr[:])
		buf.WriteString(e.name)
		buf.Write(e.centralExtra)
	}
	cdSize := uint32(buf.Len()) - cdStart
	var eocd [22]byte
	binary.LittleEndian.PutUint32(eocd[0:4], 0x06054b50)
	binary.LittleEndian.PutUint16(eocd[8:10], uint16(len(entries)))
	binary.LittleEndian.PutUint16(eocd[10:12], uint16(len(entries)))
	binary.LittleEndian.PutUint32(eocd[12:16], cdSize)
	binary.LittleEndian.PutUint32(eocd[16:20], cdStart)
	buf.Write(eocd[:])
	return buf.Bytes()
}

// buildStoredZip returns a ZIP written by archive/zip using the store method.
func buildStoredZip(t *testing.T, comment string, entries ...rawZipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if comment != "" {
		if err := zw.SetComment(comment); err != nil {
			t.Fatal("SetComment", err)
		}
	}
	for _, e := range entries {
		fw, err := zw.CreateHeader(&zip.FileHeader{Name: e.name, Method: zip.Store})
		if err != nil {
			t.Fatal("CreateHeader", err)
		}
		if _, err := fw.Write(e.content); err != nil {
			t.Fatal("write entry", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal("close zip", err)
	}
	return buf.Bytes()
}

func writeTempArchive(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "archive.zip")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal("write archive", err)
	}
	return path
}

func TestArchiveOffsetSmallZip(t *testing.T) {
	t.Parallel()
	data := buildStoredZip(t, "", rawZipEntry{name: "a.txt", content: []byte("hi")})
	if len(data) >= 512 {
		t.Fatalf("test zip size = %d, want < 512", len(data))
	}
	got, err := ArchiveOffset(writeTempArchive(t, data))
	if err != nil {
		t.Fatal("ArchiveOffset", err)
	}
	if got != 0 {
		t.Error("offset", got, "want 0")
	}
}

func TestArchiveOffsetMaxComment(t *testing.T) {
	t.Parallel()
	data := buildStoredZip(t, strings.Repeat("c", 65535), rawZipEntry{name: "hello.txt", content: []byte("hello")})
	got, err := ArchiveOffset(writeTempArchive(t, data))
	if err != nil {
		t.Fatal("ArchiveOffset", err)
	}
	if got != 0 {
		t.Error("offset", got, "want 0")
	}
}

func TestArchiveOffsetPrefixed(t *testing.T) {
	t.Parallel()
	zipBytes := buildStoredZip(t, "",
		rawZipEntry{name: "a.txt", content: []byte("alpha")},
		rawZipEntry{name: "b.txt", content: []byte("beta")},
	)
	prefix := bytes.Repeat([]byte("MZ-executable-prefix-"), 256)
	path := writeTempArchive(t, append(append([]byte{}, prefix...), zipBytes...))

	got, err := ArchiveOffset(path)
	if err != nil {
		t.Fatal("ArchiveOffset", err)
	}
	if got != int64(len(prefix)) {
		t.Errorf("offset = %d, want %d", got, len(prefix))
	}
	buf, err := readArchiveBytes(path, got)
	if err != nil {
		t.Fatal("readArchiveBytes", err)
	}
	if !bytes.Equal(buf, zipBytes) {
		t.Errorf("in-memory buffer length = %d, want zip length %d without prefix", len(buf), len(zipBytes))
	}
}

func TestArchiveOffsetLocalExtraDiffersFromCentral(t *testing.T) {
	t.Parallel()
	prefix := bytes.Repeat([]byte("prefix"), 64)
	shortExtra := []byte{0xca, 0xfe, 0x02, 0x00, 0x09, 0x09}
	longExtra := []byte{0xca, 0xfe, 0x08, 0x00, 1, 2, 3, 4, 5, 6, 7, 8}
	bigExtra := bytes.Repeat([]byte{0x55}, 4096)
	cases := []struct {
		name         string
		prefix       []byte
		localExtra   []byte
		centralExtra []byte
	}{
		{name: "local longer than central", localExtra: longExtra, centralExtra: shortExtra},
		{name: "local shorter than central", localExtra: shortExtra, centralExtra: longExtra},
		{name: "local only", localExtra: longExtra},
		{name: "central only", centralExtra: longExtra},
		{name: "prefixed local longer", prefix: prefix, localExtra: longExtra, centralExtra: shortExtra},
		{name: "local extra beyond first window", prefix: prefix, localExtra: bigExtra, centralExtra: shortExtra},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			zipBytes := buildRawZip(t, []rawZipEntry{{
				name:         "hello.txt",
				content:      []byte("hello"),
				localExtra:   tc.localExtra,
				centralExtra: tc.centralExtra,
			}}, nil)
			path := writeTempArchive(t, append(append([]byte{}, tc.prefix...), zipBytes...))
			got, err := ArchiveOffset(path)
			if err != nil {
				t.Fatal("ArchiveOffset", err)
			}
			if got != int64(len(tc.prefix)) {
				t.Errorf("offset = %d, want %d", got, len(tc.prefix))
			}
		})
	}
}

func TestArchiveOffsetEmptyZip(t *testing.T) {
	t.Parallel()
	data := buildStoredZip(t, "")
	if len(data) != 22 {
		t.Fatalf("empty zip length = %d, want 22", len(data))
	}
	got, err := ArchiveOffset(writeTempArchive(t, data))
	if err != nil {
		t.Fatal("ArchiveOffset", err)
	}
	if got != 0 {
		t.Error("offset", got, "want 0")
	}
}

func TestArchiveOffsetBrokenLocalHeader(t *testing.T) {
	t.Parallel()
	data := buildRawZip(t, []rawZipEntry{{name: "a.txt", content: []byte("a")}}, nil)
	copy(data[0:4], []byte{0, 0, 0, 0}) // destroy the local header signature
	if _, err := ArchiveOffset(writeTempArchive(t, data)); err == nil {
		t.Error("expected error for a broken local header")
	}
}

func TestArchiveOffsetCentralDirectoryOrder(t *testing.T) {
	t.Parallel()
	prefix := bytes.Repeat([]byte("prefix"), 32)
	entries := []rawZipEntry{
		{name: "first.txt", content: []byte("first")},
		{name: "second.txt", content: []byte("second")},
	}
	zipBytes := buildRawZip(t, entries, []int{1, 0})
	cases := []struct {
		name   string
		prefix []byte
	}{
		{name: "no prefix"},
		{name: "with prefix", prefix: prefix},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := writeTempArchive(t, append(append([]byte{}, tc.prefix...), zipBytes...))
			got, err := ArchiveOffset(path)
			if err != nil {
				t.Fatal("ArchiveOffset", err)
			}
			if got != int64(len(tc.prefix)) {
				t.Errorf("offset = %d, want %d", got, len(tc.prefix))
			}
		})
	}
}

func TestLinkRelativeXML(t *testing.T) {
	t.Parallel()
	in := strings.NewReader(`<urlset><url><loc>http://example.com/path/to/a</loc><image src="http://example.com/path/to/image.png"/></url></urlset>`)
	out := &bytes.Buffer{}
	err := LinkRelative_xml("http://example.com/path/to/index.xml", in, out)
	if err != nil {
		t.Error("LinkRelative_xml", err)
	}
}

func TestLinkRelativeXMLPassthrough(t *testing.T) {
	t.Parallel()
	input := "<root><a href=\"http://example.com/abc\"/></root>"
	in := strings.NewReader(input)
	out := &bytes.Buffer{}
	err := LinkRelative_xml("http://example.com/path/to/index.txt", in, out)
	if err != nil {
		t.Error("passthrough", err)
		return
	}
	if out.String() != input {
		t.Error("unexpected output", out.String())
	}
}

func TestFilterCopy(t *testing.T) {
	t.Parallel()
	t.Run("with baseurl", func(t *testing.T) {
		src := strings.NewReader(`<html><body><a href="http://example.com/path/to/a">a</a></body></html>`)
		dst := &bytes.Buffer{}
		written, err := filtercopy(dst, src, "http://example.com/path/to/index.html")
		if err != nil {
			t.Error("filtercopy", err)
			return
		}
		if written == 0 {
			t.Error("no bytes written")
		}
		if !strings.Contains(dst.String(), `href="a"`) {
			t.Error("link not rewritten", dst.String())
		}
	})
	t.Run("without baseurl", func(t *testing.T) {
		srcText := "plain text"
		src := strings.NewReader(srcText)
		dst := &bytes.Buffer{}
		written, err := filtercopy(dst, src, "")
		if err != nil {
			t.Error("filtercopy no baseurl", err)
			return
		}
		if written != int64(len(srcText)) {
			t.Error("written", written)
		}
		if dst.String() != srcText {
			t.Error("mismatch", dst.String())
		}
	})
}

type failAfterReader struct {
	data []byte
	err  error
}

func (r *failAfterReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, r.err
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

func TestFilterCopyReadError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		baseurl string
		data    string
	}{
		{
			name:    "html",
			baseurl: "http://example.com/path/to/index.html",
			data:    `<html><body><a href="http://example.com/path/to/a">a</a>`,
		},
		{
			name:    "passthrough",
			baseurl: "http://example.com/path/to/a.txt",
			data:    "plain text",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src := &failAfterReader{data: []byte(tc.data), err: errors.New("read failed")}
			dst := &bytes.Buffer{}
			written, err := filtercopy(dst, src, tc.baseurl)
			if err == nil {
				t.Errorf("expected error when the source read fails midway (written=%d)", written)
			}
		})
	}
}

func TestFilterCopyWriteErrorDoesNotHang(t *testing.T) {
	t.Parallel()
	src := strings.NewReader(strings.Repeat(`<p><a href="http://example.com/path/to/x">x</a></p>`, 20000))
	dst := &failWriter{failAfter: 0}
	done := make(chan error, 1)
	go func() {
		_, err := filtercopy(dst, src, "http://example.com/path/to/index.html")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("expected error when writing the output fails")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("filtercopy did not return after a write failure")
	}
}

func TestFixLink(t *testing.T) {
	t.Parallel()
	t.Run("same host to relative", func(t *testing.T) {
		got := fix_link("http://example.com/path/to/index.html", "http://example.com/path/to/a.html")
		if got != "a.html" {
			t.Error("unexpected", got)
		}
	})
	t.Run("different host unchanged", func(t *testing.T) {
		in := "http://other.example.com/path/to/a.html"
		if got := fix_link("http://example.com/path/to/index.html", in); got != in {
			t.Error("unexpected", got)
		}
	})
	t.Run("with userinfo unchanged", func(t *testing.T) {
		in := "http://u:p@example.com/path/to/a.html"
		if got := fix_link("http://example.com/path/to/index.html", in); got != in {
			t.Error("unexpected", got)
		}
	})
	t.Run("deeper target keeps slash", func(t *testing.T) {
		got := fix_link("http://example.com/a/b/c/index.html", "http://example.com/a/x/y.html")
		if got != "../../x/y.html" {
			t.Errorf("got %q, want %q", got, "../../x/y.html")
		}
	})
	t.Run("trailing slash kept", func(t *testing.T) {
		got := fix_link("http://example.com/a/b/c/index.html", "http://example.com/a/b/d/")
		if got != "../d/" {
			t.Errorf("got %q, want %q", got, "../d/")
		}
	})
	t.Run("root link keeps slash", func(t *testing.T) {
		got := fix_link("http://example.com/a/b/index.html", "http://example.com/")
		if got != "../../" {
			t.Errorf("got %q, want %q", got, "../../")
		}
	})
	t.Run("no slash separator in result", func(t *testing.T) {
		got := fix_link("http://example.com/a/b/c/index.html", "http://example.com/x/y/z.html")
		if strings.Contains(got, `\`) {
			t.Errorf("result must not contain a backslash: %q", got)
		}
		if got != "../../../x/y/z.html" {
			t.Errorf("got %q, want %q", got, "../../../x/y/z.html")
		}
	})
	t.Run("empty base path unchanged", func(t *testing.T) {
		in := "http://example.com/a.html"
		if got := fix_link("http://example.com", in); got != in {
			t.Errorf("got %q, want %q", got, in)
		}
	})
	t.Run("invalid base unchanged", func(t *testing.T) {
		in := "/a.html"
		if got := fix_link("://invalid", in); got != in {
			t.Error("unexpected", got)
		}
	})
}

type errReader struct{}

func (errReader) Read(_ []byte) (int, error) {
	return 0, fmt.Errorf("forced read error")
}

func TestLinkRelativeHTMLParseError(t *testing.T) {
	t.Parallel()
	buf := &bytes.Buffer{}
	err := LinkRelative_html("http://example.com/index.html", errReader{}, buf)
	if err == nil {
		t.Error("expected parse error")
	}
}

type trackingReadCloser struct {
	r      io.Reader
	closed bool
}

func (t *trackingReadCloser) Read(p []byte) (int, error) {
	return t.r.Read(p)
}

func (t *trackingReadCloser) Close() error {
	t.closed = true
	return nil
}

func TestCompressWorkerRecordsErrorAndDrains(t *testing.T) {
	t.Parallel()
	zw := zip.NewWriter(&bytes.Buffer{})
	zw.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		return nil, fmt.Errorf("compressor unavailable")
	})
	jobs := make(chan CompressWork)
	cerr := &compressError{}
	var wg sync.WaitGroup
	wg.Go(func() {
		CompressWorker("test", zw, jobs, cerr)
	})
	names := []string{"first.txt", "second.txt"}
	readers := make([]*trackingReadCloser, len(names))
	go func() {
		for i, name := range names {
			r := &trackingReadCloser{r: strings.NewReader("payload")}
			readers[i] = r
			jobs <- CompressWork{
				Header: &zip.FileHeader{Name: name, Method: zip.Deflate},
				Reader: r,
			}
		}
		close(jobs)
	}()
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("CompressWorker did not drain the remaining jobs")
	}
	if cerr.get() == nil {
		t.Error("expected the worker error to be recorded")
	}
	for i, r := range readers {
		if r == nil {
			t.Fatal("job not sent", names[i])
		}
		if !r.closed {
			t.Error("job reader not closed", names[i])
		}
	}
}

func TestZipPassThru(t *testing.T) {
	t.Parallel()
	name := prepare_testzip(t)
	zr, err := zip.OpenReader(name)
	if err != nil {
		t.Error("open zip", err)
		return
	}
	defer zr.Close()

	t.Run("success", func(t *testing.T) {
		buf := &bytes.Buffer{}
		zw := zip.NewWriter(buf)
		if err := ZipPassThru(zw, zr.File[:1]); err != nil {
			t.Error("ZipPassThru", err)
		}
		if err := zw.Close(); err != nil {
			t.Error("close", err)
		}
		if buf.Len() == 0 {
			t.Error("empty output")
		}
	})

	t.Run("writer closed", func(t *testing.T) {
		// archive/zip.Writer does not track a "closed" state for Copy/CreateRaw,
		// so writing after Close succeeds (it just appends past the already
		// written central directory). This documents that non-error behavior
		// rather than asserting one that doesn't happen.
		zw := zip.NewWriter(&bytes.Buffer{})
		if err := zw.Close(); err != nil {
			t.Error("close", err)
			return
		}
		if err := ZipPassThru(zw, zr.File[:1]); err != nil {
			t.Error("unexpected error", err)
		}
	})

	t.Run("copy error", func(t *testing.T) {
		// 128mb.txt's raw bytes exceed zip.Writer's internal bufio buffer, so
		// the underlying writer is hit - and fails - during wr.Copy itself.
		zw := zip.NewWriter(&failWriter{failAfter: 0})
		if err := ZipPassThru(zw, zr.File[:1]); err == nil {
			t.Error("expected copy error")
		}
	})

	t.Run("flush error", func(t *testing.T) {
		// 512b.txt is small enough to stay inside zip.Writer's internal buffer
		// during Copy, so the underlying writer only sees a Write call once
		// Flush forces it out - this isolates ZipPassThru's Flush error branch
		// from the Copy error branch covered above.
		var small *zip.File
		for _, f := range zr.File {
			if f.Name == "512b.txt" {
				small = f
			}
		}
		if small == nil {
			t.Fatal("512b.txt not found in test fixture")
		}
		zw := zip.NewWriter(&failWriter{failAfter: 0})
		if err := ZipPassThru(zw, []*zip.File{small}); err == nil {
			t.Error("expected flush error")
		}
	})
}

type failWriter struct {
	written   int
	failAfter int
}

func (f *failWriter) Write(p []byte) (int, error) {
	if f.written >= f.failAfter {
		return 0, fmt.Errorf("simulated write failure")
	}
	f.written += len(p)
	return len(p), nil
}

func TestNormalizeArchiveName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		in      string
		want    string
		changed bool
	}{
		{name: "unchanged plain", in: "a.txt", want: "a.txt", changed: false},
		{name: "unchanged nested", in: "dir/sub/a.txt", want: "dir/sub/a.txt", changed: false},
		{name: "backslash to slash", in: `dir\sub\a.txt`, want: "dir/sub/a.txt", changed: true},
		{name: "leading slash removed", in: "/dir/a.txt", want: "dir/a.txt", changed: true},
		{name: "leading dot removed", in: "./dir/a.txt", want: "dir/a.txt", changed: true},
		{name: "leading parent removed", in: "../dir/a.txt", want: "dir/a.txt", changed: true},
		{name: "parent in the middle resolved", in: "dir/../a.txt", want: "a.txt", changed: true},
		{name: "parent climbs out", in: "dir/../../a.txt", want: "a.txt", changed: true},
		{name: "double slash collapsed", in: "dir//a.txt", want: "dir/a.txt", changed: true},
		{name: "windows absolute path", in: `C:\dir\a.txt`, want: "C:/dir/a.txt", changed: true},
		{name: "only parent becomes empty", in: "..", want: "", changed: true},
		{name: "parent resolves to root", in: "a/..", want: "", changed: true},
		{name: "absolute parent becomes empty", in: "/..", want: "", changed: true},
		{name: "only dot becomes empty", in: ".", want: "", changed: true},
		{name: "root becomes empty", in: "/", want: "", changed: true},
		{name: "double slash becomes empty", in: "//", want: "", changed: true},
		{name: "dot slash becomes empty", in: "./", want: "", changed: true},
		{name: "backslash becomes empty", in: `\`, want: "", changed: true},
		{name: "empty stays empty", in: "", want: "", changed: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, changed := normalizeArchiveName(tc.in)
			if got != tc.want || changed != tc.changed {
				t.Errorf("normalizeArchiveName(%q) = (%q, %v), want (%q, %v)", tc.in, got, changed, tc.want, tc.changed)
			}
		})
	}
}

func TestArchiveNameWarnsOnChange(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	if got := archiveName("dir/a.txt"); got != "dir/a.txt" {
		t.Errorf("unchanged name changed: %q", got)
	}
	if buf.Len() != 0 {
		t.Errorf("unexpected log for unchanged name: %q", buf.String())
	}
	if got := archiveName("../dir/a.txt"); got != "dir/a.txt" {
		t.Errorf("changed name = %q, want %q", got, "dir/a.txt")
	}
	out := buf.String()
	if !strings.Contains(out, "level=WARN") {
		t.Errorf("expected a warning log, got %q", out)
	}
	if !strings.Contains(out, "../dir/a.txt") || !strings.Contains(out, "dir/a.txt") {
		t.Errorf("expected both names in the warning log, got %q", out)
	}

	buf.Reset()
	if got := archiveName(".."); got != "" {
		t.Errorf("changed name = %q, want %q", got, "")
	}
	out = buf.String()
	if !strings.Contains(out, "level=WARN") {
		t.Errorf("expected a warning log, got %q", out)
	}
	if !strings.Contains(out, "from=..") {
		t.Errorf("expected the original name in the warning log, got %q", out)
	}
}

func TestRelURLPath(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		dir     string
		target  string
		want    string
		wantErr bool
	}{
		{name: "same dir", dir: "/a/b/", target: "/a/b/c.html", want: "c.html"},
		{name: "parent dir", dir: "/a/b/", target: "/a/c.html", want: "../c.html"},
		{name: "root", dir: "/a/b/", target: "/c/d.html", want: "../../c/d.html"},
		{name: "deeper", dir: "/a/", target: "/a/b/c/d.html", want: "b/c/d.html"},
		{name: "same path", dir: "/a/b/", target: "/a/b/", want: "."},
		{name: "root target", dir: "/a/b/", target: "/", want: "../.."},
		{name: "absolute against relative", dir: "a/b/", target: "/a/c.html", wantErr: true},
		{name: "relative against absolute", dir: "/a/b/", target: "a/c.html", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := relURLPath(tc.dir, tc.target)
			if tc.wantErr {
				if err == nil {
					t.Errorf("relURLPath(%q, %q) = %q, want error", tc.dir, tc.target, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("relURLPath(%q, %q) error: %v", tc.dir, tc.target, err)
			}
			if got != tc.want {
				t.Errorf("relURLPath(%q, %q) = %q, want %q", tc.dir, tc.target, got, tc.want)
			}
		})
	}
}
