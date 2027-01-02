package main

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/foobaz/go-zopfli/zopfli"
	"golang.org/x/net/html"
)

// from RFC1952, (no FEXTRA/FNAME/FCOMMENT/FHCRC)
const GzipHeaderSize = 10

// from RFC1952, CRC32(4) + ISIZE(4)
const GzipFooterSize = 8

// from APPNOTE.TXT (Local file header: 4+2+2+2+2+2+4+4+4+2+2+len(filename)+len(extra))
const ZipLocalFileHeaderSize = 30

func CopyGzip(ofp io.Writer, zf *zip.File) (int64, error) {
	if zf.Method != zip.Deflate {
		rd, err := zf.Open()
		if err != nil {
			return 0, err
		}
		defer func() { _ = rd.Close() }()
		wr := gzip.NewWriter(ofp)
		written, err := io.Copy(wr, rd)
		if err != nil {
			if cerr := wr.Close(); cerr != nil {
				slog.Error("close gzip writer", "name", zf.Name, "error", cerr)
			}
			return written, err
		}
		if err := wr.Close(); err != nil {
			return written, err
		}
		return written, nil
	}
	ifp, err := zf.OpenRaw()
	if err != nil {
		return 0, err
	}
	var written int64 = 0
	// gzip header
	hdr := make([]byte, GzipHeaderSize)
	hdr[0] = 0x1f // id1
	hdr[1] = 0x8b // id2
	hdr[2] = 0x08 // deflate
	hdr[3] = 0x01 // flag(not text)
	binary.LittleEndian.PutUint32(
		hdr[4:8], uint32(zf.Modified.Unix()%0x100000000)) // timestamp
	switch zf.Flags & 0x3 {
	case 0x1:
		hdr[8] = 0x02 // max compression
	case 0x3:
		hdr[8] = 0x04 // min compression
	default:
		hdr[8] = 0x03 // middle compression
	}
	hdr[9] = 0x03 // unix
	whead, err := ofp.Write(hdr)
	written += int64(whead)
	if err != nil {
		return written, err
	}
	// body
	wcopy, err := io.Copy(ofp, ifp)
	written += wcopy
	if err != nil {
		return written, err
	}
	// gzip tailer
	tail := make([]byte, GzipFooterSize)
	binary.LittleEndian.PutUint32(tail, zf.CRC32)
	binary.LittleEndian.PutUint32(tail[4:8], uint32(zf.UncompressedSize64%0x100000000))
	wtail, err := ofp.Write(tail)
	written += int64(wtail)
	if err != nil {
		return written, err
	}
	return written, nil
}

func ismatch0(name string, patterns []string) bool {
	for _, pat := range patterns {
		if matched, _ := filepath.Match(pat, name); matched {
			slog.Debug("match", "name", name, "pattern", pat)
			return true
		}
	}
	return false
}

func ismatch(name string, patterns []string) bool {
	return ismatch0(filepath.Base(name), patterns)
}

func ispat(head []byte, pat []string) bool {
	content_type := http.DetectContentType(head)
	slog.Debug("ispat", "type", content_type)
	sname := strings.SplitN(content_type, ";", 2)
	if len(sname) != 0 {
		return ismatch0(strings.TrimSpace(sname[0]), pat)
	}
	return false
}

func ArchiveOffset(archivefile string) (int64, error) {
	fp, err := os.Open(archivefile)
	if err != nil {
		slog.Error("open archive", "name", archivefile, "error", err)
		return 0, err
	}
	defer func() { _ = fp.Close() }()
	st, err := fp.Stat()
	if err != nil {
		slog.Error("stat archive", "name", archivefile, "error", err)
		return 0, err
	}
	zr, err := zip.NewReader(fp, st.Size())
	if err != nil {
		slog.Error("open zip", "name", archivefile, "error", err)
		return 0, err
	}
	return archiveOffset(fp, zr, archivefile)
}

// archiveOffset returns the offset of the first local file header in zr, which
// is read from r. It returns 0 when zr has no entries.
func archiveOffset(r io.ReaderAt, zr *zip.Reader, archivefile string) (int64, error) {
	if len(zr.File) == 0 {
		return 0, nil
	}
	var base int64 = -1
	for _, f := range zr.File {
		off, err := localHeaderOffset(r, f)
		if err != nil {
			slog.Error("local header offset", "name", archivefile, "file", f.Name, "error", err)
			return 0, err
		}
		if base < 0 || off < base {
			base = off
		}
	}
	return base, nil
}

const zipLocalFileHeaderSignature = 0x04034b50

// localHeaderOffset returns the file offset of f's local file header.
// f.DataOffset() points at the entry data, so the local header sits right
// before it. The local extra field can differ in length from the central
// directory's Extra, so the length is read from the local header itself
// instead of being derived from the central directory.
func localHeaderOffset(r io.ReaderAt, f *zip.File) (int64, error) {
	dataOffset, err := f.DataOffset()
	if err != nil {
		return 0, err
	}
	name := []byte(f.Name)
	headerLen := int64(ZipLocalFileHeaderSize + len(name))
	// Fast path: the local extra field is usually empty and the local name
	// has the same length as the central directory's name.
	if fast := dataOffset - headerLen; fast >= 0 {
		buf := make([]byte, headerLen)
		if _, err := r.ReadAt(buf, fast); err == nil && isLocalHeader(buf, name) {
			return fast, nil
		}
	}
	// Slow path: search backwards for a local header whose extra field makes
	// it end exactly at DataOffset. The extra field length is 16 bits, so
	// the header starts at most ZipLocalFileHeaderSize + len(name) + 0xffff
	// bytes before the data. Read a small window first and grow to the
	// maximum only when the extra field is large.
	scan := func(buf []byte, start int64) (int64, bool) {
		for i := len(buf) - ZipLocalFileHeaderSize; i >= 0; i-- {
			if binary.LittleEndian.Uint32(buf[i:i+4]) != zipLocalFileHeaderSignature {
				continue
			}
			nameLen := int(binary.LittleEndian.Uint16(buf[i+26 : i+28]))
			extraLen := int(binary.LittleEndian.Uint16(buf[i+28 : i+30]))
			if i+ZipLocalFileHeaderSize+nameLen+extraLen != len(buf) {
				continue
			}
			if nameLen != len(name) || !bytes.Equal(buf[i+ZipLocalFileHeaderSize:i+ZipLocalFileHeaderSize+nameLen], name) {
				continue
			}
			return start + int64(i), true
		}
		return 0, false
	}
	readWindow := func(size int64) ([]byte, int64, error) {
		start := dataOffset - size
		if start < 0 {
			start = 0
		}
		buf := make([]byte, dataOffset-start)
		if _, err := r.ReadAt(buf, start); err != nil {
			return nil, 0, err
		}
		return buf, start, nil
	}
	maxSize := headerLen + 0xffff
	firstSize := headerLen + 1024
	if firstSize > maxSize {
		firstSize = maxSize
	}
	buf, start, err := readWindow(firstSize)
	if err != nil {
		return 0, err
	}
	if off, ok := scan(buf, start); ok {
		return off, nil
	}
	if start > 0 && firstSize < maxSize {
		buf, start, err = readWindow(maxSize)
		if err != nil {
			return 0, err
		}
		if off, ok := scan(buf, start); ok {
			return off, nil
		}
	}
	return 0, fmt.Errorf("local header not found: %s", f.Name)
}

func isLocalHeader(buf []byte, name []byte) bool {
	if len(buf) != ZipLocalFileHeaderSize+len(name) {
		return false
	}
	if binary.LittleEndian.Uint32(buf[0:4]) != zipLocalFileHeaderSignature {
		return false
	}
	nameLen := int(binary.LittleEndian.Uint16(buf[26:28]))
	extraLen := int(binary.LittleEndian.Uint16(buf[28:30]))
	if nameLen != len(name) || extraLen != 0 {
		return false
	}
	return bytes.Equal(buf[ZipLocalFileHeaderSize:], name)
}

func ArchiveOffset_Old(archivefile string) (int64, error) {
	rd0, err := zip.OpenReader(archivefile)
	if err != nil {
		slog.Error("open reader", "file", archivefile, "error", err)
		return 0, err
	}
	if len(rd0.File) == 0 {
		slog.Error("no content", "file", archivefile, "files", len(rd0.File), "comment", rd0.Comment)
		return 0, fmt.Errorf("no content in file")
	}
	first := rd0.File[0]
	offs, err := first.DataOffset()
	if err != nil {
		slog.Error("dataoffset", "file", archivefile, "error", err)
		return 0, err
	}
	hdrlen := int64(len(first.Name) + len(first.Comment) + len(first.Extra) + ZipLocalFileHeaderSize)
	slog.Debug("first offset", "offset", offs, "header", hdrlen, "name", len(first.Name), "comment", len(first.Comment), "extra", len(first.Extra))
	if offs > hdrlen {
		offs -= hdrlen
	}
	err = rd0.Close()
	if err != nil {
		slog.Error("close", "file", archivefile, "error", err)
	}
	return offs, err
}

// archiveName normalizes a name used as an archive entry name and warns when
// the name changes. The result is a slash-separated relative path without "."
// or ".." elements, or "" when the name resolves to the archive root.
func archiveName(name string) string {
	normalized, changed := normalizeArchiveName(name)
	if changed {
		slog.Warn("entry name changed", "from", name, "to", normalized)
	}
	return normalized
}

// normalizeArchiveName converts name into a slash-separated relative archive
// entry name: the OS path separator becomes "/", the leading "/" is removed and
// ".." elements are resolved. The result is empty when the name resolves to the
// archive root, for example ".." or "a/..". The second result reports whether
// the name changed.
func normalizeArchiveName(name string) (string, bool) {
	slashed := strings.ReplaceAll(name, `\`, "/")
	cleaned := strings.TrimPrefix(path.Clean("/"+slashed), "/")
	return cleaned, cleaned != name
}

// relURLPath returns target relative to the slash-separated directory dir.
// Both are URL paths, so "/" is the only separator on every platform. It
// returns an error when one path is absolute and the other is not.
func relURLPath(dir string, target string) (string, error) {
	if path.IsAbs(dir) != path.IsAbs(target) {
		return "", fmt.Errorf("cannot make %s relative to %s", target, dir)
	}
	dirs := splitURLPath(dir)
	targets := splitURLPath(target)
	common := 0
	for common < len(dirs) && common < len(targets) && dirs[common] == targets[common] {
		common++
	}
	parts := make([]string, 0, len(dirs)-common+len(targets)-common)
	for i := common; i < len(dirs); i++ {
		parts = append(parts, "..")
	}
	parts = append(parts, targets[common:]...)
	if len(parts) == 0 {
		return ".", nil
	}
	return strings.Join(parts, "/"), nil
}

// splitURLPath splits a slash-separated URL path into cleaned elements.
func splitURLPath(p string) []string {
	cleaned := path.Clean(p)
	if cleaned == "." || cleaned == "/" {
		return nil
	}
	return strings.Split(strings.TrimPrefix(cleaned, "/"), "/")
}

func fix_link(here string, link string) string {
	u, err := url.Parse(link)
	if err != nil {
		slog.Error("invalid url", "error", err, "url", link, "here", here)
		return link
	}
	if u.User.String() != "" {
		// URL has username:password
		slog.Debug("url has username:password", "url", u.Redacted())
		return link
	}
	base, err := url.Parse(here)
	if err != nil {
		slog.Warn("invalid base url", "error", err, "url", here)
		return link
	}
	new_url := base.ResolveReference(u)
	if new_url.Scheme == base.Scheme && new_url.Hostname() == base.Hostname() && new_url.Path != "" {
		relpath, err := relURLPath(path.Dir(base.Path)+"/", new_url.Path)
		if err != nil {
			slog.Warn("relative link", "error", err, "link", link, "base", base, "new", new_url, "path", new_url.Path)
			return link
		}
		if strings.HasSuffix(new_url.Path, "/") && !strings.HasSuffix(relpath, "/") {
			relpath += "/"
		}
		new_url.Host = ""
		new_url.Scheme = ""
		new_url.Path = relpath
		slog.Debug("link change", "base", base, "link", link, "new", new_url)
		return new_url.String()
	}
	slog.Debug("link unchange", "base", base, "link", link, "new", new_url)
	return link
}

func dochild(node *html.Node, here string) error {
	for c := node.FirstChild; c != nil; c = c.NextSibling {
		slog.Debug("node", "node", c)
		if c.Type == html.ElementNode {
			for idx, v := range c.Attr {
				if v.Key == "href" || v.Key == "src" {
					newlink := fix_link(here, v.Val)
					slog.Debug("fix link", "key", v.Key, "value", v.Val, "new", newlink)
					c.Attr[idx] = html.Attribute{Key: v.Key, Val: newlink}
				}
			}
			if err := dochild(c, here); err != nil {
				slog.Error("traverse-child", "error", err)
				return err
			}
		}
	}
	return nil
}

func LinkRelative_html(here string, reader io.Reader, writer io.Writer) error {
	if !ismatch(strings.ToLower(filepath.Base(here)), []string{"*.html", "*.htm"}) {
		slog.Debug("not match html", "here", here, "base", strings.ToLower(filepath.Base(here)))
		_, err := io.Copy(writer, reader)
		return err
	}
	node, err := html.Parse(reader)
	if err != nil {
		slog.Error("parse", "error", err)
		return err
	}
	err = dochild(node, here)
	if err != nil {
		slog.Error("traverse", "error", err)
		return err
	}
	return html.Render(writer, node)
}

func LinkRelative_xml(here string, reader io.Reader, writer io.Writer) error {
	if !ismatch(strings.ToLower(filepath.Base(here)), []string{"*.xml"}) {
		slog.Debug("not match xml", "here", here, "base", strings.ToLower(filepath.Base(here)))
		_, err := io.Copy(writer, reader)
		return err
	}
	dec := xml.NewDecoder(reader)
	enc := xml.NewEncoder(writer)
	for {
		token, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			slog.Error("token error", "error", err)
			return err
		}
		switch v := token.(type) {
		case xml.StartElement:
			slog.Debug("startelement", "data", v)
			for idx, a := range v.Attr {
				if a.Name.Local == "href" || a.Name.Local == "src" {
					newlink := fix_link(here, a.Value)
					slog.Debug("fix link", "orig", a.Value, "new", newlink)
					v.Attr[idx] = xml.Attr{Name: a.Name, Value: newlink}
				}
			}
		}
		if err = enc.EncodeToken(token); err != nil {
			slog.Error("encode token", "token", token, "error", err)
			return err
		}
	}
	return nil
}

func LinkRelative(here string, reader io.Reader, writer io.Writer) error {
	/*
		if ismatch(strings.ToLower(filepath.Base(here)), []string{"*.xml"}) {
			return LinkRelative_xml(here, reader, writer)
		}
	*/
	if ismatch(strings.ToLower(filepath.Base(here)), []string{"*.html", "*.htm"}) {
		return LinkRelative_html(here, reader, writer)
	}
	// others: passthru
	_, err := io.Copy(writer, reader)
	return err
}

func filtercopy(dst io.Writer, src io.Reader, baseurl string) (int64, error) {
	if baseurl != "" {
		rpipe, wpipe := io.Pipe()
		defer func() { _ = rpipe.Close() }()
		var wg sync.WaitGroup
		var linkErr error
		wg.Go(func() {
			err := LinkRelative(baseurl, src, wpipe)
			if err != nil {
				slog.Error("linkrelative", "error", err, "baseurl", baseurl)
				linkErr = err
				wpipe.CloseWithError(err)
				return
			}
			if cerr := wpipe.Close(); cerr != nil {
				slog.Error("close pipe writer", "error", cerr, "baseurl", baseurl)
				linkErr = cerr
			}
		})
		written, err := io.Copy(dst, rpipe)
		if err != nil {
			slog.Error("Copy", "baseurl", baseurl, "error", err)
			// Close the reader before waiting so the writer unblocks.
			rpipe.CloseWithError(err)
		}
		wg.Wait()
		if err == nil {
			err = linkErr
		}
		slog.Debug("written", "baseurl", baseurl, "written", written)
		return written, err
	}
	return io.Copy(dst, src)
}

type CompressWork struct {
	Header *zip.FileHeader
	Reader io.Reader
	MyURL  string
}

// compressError holds the first error reported by a compression worker.
type compressError struct {
	mu  sync.Mutex
	err error
}

func (c *compressError) set(err error) {
	if err == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err == nil {
		c.err = err
	}
}

func (c *compressError) get() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func closeJobReader(name string, job CompressWork) {
	clos, ok := job.Reader.(io.ReadCloser)
	if !ok || clos == nil {
		return
	}
	if err := clos.Close(); err != nil {
		slog.Error("close", "path", name, "name", job.Header.Name, "error", err)
	}
}

// CompressWorker writes the jobs it receives to wr until ch is closed. On the
// first failure it records the error and drains the remaining jobs without
// writing them, closing their readers, so that the producer never blocks and
// Execute can fail after the workers exit.
func CompressWorker(name string, wr *zip.Writer, ch <-chan CompressWork, cerr *compressError) {
	for {
		job, ok := <-ch
		if !ok {
			slog.Debug("channel closed", "name", name)
			if err := wr.Close(); err != nil {
				slog.Error("Close", "name", name)
			}
			return
		}
		if cerr.get() != nil {
			slog.Debug("drain work", "name", name, "job", job.Header.Name)
			closeJobReader(name, job)
			continue
		}
		slog.Debug("work", "name", name, "job", job.Header.Name, "method", job.Header.Method)
		fp, err := wr.CreateHeader(job.Header)
		if err != nil {
			slog.Error("CreateHeader", "name", job.Header.Name, "method", job.Header.Method, "error", err)
			cerr.set(fmt.Errorf("create header %s: %w", job.Header.Name, err))
			closeJobReader(name, job)
			continue
		}
		written, err := filtercopy(fp, job.Reader, job.MyURL)
		if err != nil {
			slog.Error("Copy", "path", name, "url", job.MyURL, "error", err, "written", written)
			cerr.set(fmt.Errorf("compress %s: %w", job.Header.Name, err))
			closeJobReader(name, job)
			continue
		}
		slog.Debug("Copy", "path", name, "url", job.MyURL, "name", job.Header.Name, "written", written)
		if err = wr.Flush(); err != nil {
			slog.Error("flush", "path", name, "name", job.Header.Name, "url", job.MyURL, "error", err, "written", written)
		}
		closeJobReader(name, job)
	}
}

func ZipPassThru(wr *zip.Writer, files []*zip.File) error {
	for _, f := range files {
		if err := wr.Copy(f); err != nil {
			slog.Error("Copy", "name", f.Name, "error", err)
			return err
		}
	}
	if err := wr.Flush(); err != nil {
		slog.Error("flush", "error", err)
		return err
	}
	return nil
}

type DeflateWriteCloser struct {
	opts   zopfli.Options
	output io.Writer
	buf    bytes.Buffer
}

func (d *DeflateWriteCloser) Write(in []byte) (int, error) {
	return d.buf.Write(in)
}

func (d *DeflateWriteCloser) Close() error {
	return zopfli.DeflateCompress(&d.opts, d.buf.Bytes(), d.output)
}

type MyZipWriter interface {
	RegisterCompressor(uint16, zip.Compressor)
}

type MyZipReader interface {
	RegisterDecompressor(uint16, zip.Decompressor)
}

func MakeZopfliWriter(zipfile MyZipWriter, level int) {
	slog.Debug("set compression level(iterations) for zopfli(default=15)", "level", level)
	zipfile.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		opts := zopfli.DefaultOptions()
		if level != -1 {
			opts.NumIterations = level
		}
		dc := DeflateWriteCloser{opts: opts, output: out}
		return &dc, nil
	})
}

const (
	Brotli  uint16 = 0xff99
	Bzip2   uint16 = 12
	Lzma    uint16 = 14
	Zstd    uint16 = 93
	Mp3     uint16 = 94
	Xz      uint16 = 95
	Jpeg    uint16 = 96
	Webpack uint16 = 97
)

func MakeDeflateWriter(zipfile MyZipWriter, level int) {
	slog.Debug("set compression level for deflate(-2 to 9)", "level", level)
	if level != -1 {
		zipfile.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
			return flate.NewWriter(out, level)
		})
	}
}
