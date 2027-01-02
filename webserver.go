package main

import (
	"archive/zip"
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/jessevdk/go-flags"
)

type ZipFile interface {
	File(index int) *zip.File
	Open(name string) (fs.File, error)
	Close() error
	Files() int
}

type ZipFileBytes struct {
	z *zip.Reader
}

func (z *ZipFileBytes) Open(name string) (fs.File, error) {
	return z.z.Open(name)
}

func (z *ZipFileBytes) File(idx int) *zip.File {
	return z.z.File[idx]
}

func (z *ZipFileBytes) Files() int {
	return len(z.z.File)
}

func (z *ZipFileBytes) Close() error {
	return nil
}

func NewZipFileBytes(input []byte) (*ZipFileBytes, error) {
	buf := bytes.NewReader(input)
	z, err := zip.NewReader(buf, int64(len(input)))
	if err != nil {
		return nil, err
	}
	res := ZipFileBytes{z: z}
	return &res, nil
}

type ZipFileFile struct {
	z *zip.ReadCloser
}

func (z *ZipFileFile) Open(name string) (fs.File, error) {
	return z.z.Open(name)
}

func (z *ZipFileFile) File(idx int) *zip.File {
	return z.z.File[idx]
}

func (z *ZipFileFile) Files() int {
	return len(z.z.File)
}

func (z *ZipFileFile) Close() error {
	return z.z.Close()
}

func NewZipFileFile(name string) (*ZipFileFile, error) {
	z, err := zip.OpenReader(name)
	if err != nil {
		return nil, err
	}
	res := ZipFileFile{z: z}
	return &res, nil
}

// zipSnapshot bundles the archives and the index built from them. It is
// reference counted: the handler holds one reference and each request holds
// another while it reads from the archives. The archives are closed when the
// last reference is released, so a reload does not cut off a response that
// is still sending from the old archives.
type zipSnapshot struct {
	zipfiles  []ZipFile
	methodmap map[string]map[uint16]int
	repmap    map[string]uint16
	refs      atomic.Int64
}

// decompressOrder lists the methods zip.File.Open can decode, in the fixed
// order used to choose a representative entry for a URL.
var decompressOrder = [...]uint16{zip.Store, zip.Deflate, Brotli, Zstd}

// pickRepresentative returns the method of the representative entry for a URL.
// Decodable methods come first in decompressOrder so that decompressing a
// response never picks an entry that cannot be opened; the remaining methods
// follow in ascending method order so that the choice stays deterministic.
func pickRepresentative(filemap map[uint16]int) (uint16, bool) {
	for _, method := range decompressOrder {
		if _, ok := filemap[method]; ok {
			return method, true
		}
	}
	var (
		best  uint16
		found bool
	)
	for method := range filemap {
		if !found || method < best {
			best = method
			found = true
		}
	}
	return best, found
}

// newZipSnapshot returns a snapshot holding the handler's reference.
func newZipSnapshot(zipfiles []ZipFile, methodmap map[string]map[uint16]int) *zipSnapshot {
	repmap := make(map[string]uint16, len(methodmap))
	for fname, filemap := range methodmap {
		if method, ok := pickRepresentative(filemap); ok {
			repmap[fname] = method
		}
	}
	s := &zipSnapshot{zipfiles: zipfiles, methodmap: methodmap, repmap: repmap}
	s.refs.Store(1)
	return s
}

func (s *zipSnapshot) hold() { s.refs.Add(1) }

// release drops one reference and closes the archives when none is left.
func (s *zipSnapshot) release() {
	if s.refs.Add(-1) != 0 {
		return
	}
	for _, v := range s.zipfiles {
		if v == nil {
			continue
		}
		if err := v.Close(); err != nil {
			slog.Error("close zipfile", "error", err)
		}
	}
}

func (s *zipSnapshot) exists(path string) bool {
	_, ok := s.methodmap[path]
	return ok
}

func (s *zipSnapshot) getidx(idx int) *zip.File {
	for _, zf := range s.zipfiles {
		if idx < zf.Files() {
			return zf.File(idx)
		}
		idx -= zf.Files()
	}
	slog.Error("cannot find index", "idx", idx, "files", len(s.zipfiles))
	return nil
}

type ZipHandler struct {
	snap        *zipSnapshot
	stripprefix string
	addprefix   string
	indexname   string
	dirredirect bool
	supportgzip bool
	headers     map[string]string
	rwlock      sync.RWMutex
	accesslog   *slog.Logger
}

// acquireSnapshot returns the current snapshot with a reference held. The
// lock is held only while the reference is taken; the response body is sent
// without it, so a reload does not wait for a slow client.
func (h *ZipHandler) acquireSnapshot() *zipSnapshot {
	h.rwlock.RLock()
	s := h.snap
	if s != nil {
		s.hold()
	}
	h.rwlock.RUnlock()
	if s == nil {
		// A handler built directly without initialize (tests) has no
		// archives to keep open.
		s = newZipSnapshot(nil, nil)
	}
	return s
}

// currentMethodmap returns the current index for read-only inspection.
func (h *ZipHandler) currentMethodmap() map[string]map[uint16]int {
	h.rwlock.RLock()
	defer h.rwlock.RUnlock()
	if h.snap == nil {
		return nil
	}
	return h.snap.methodmap
}

type Encoding int

const (
	EncodingGzip Encoding = 1 << iota
	EncodingCompress
	EncodingDeflate
	EncodingBrotli
	EncodingIdentity
	EncodingZstd
	EncodingAny
)

var ErrNotModified = errors.New("not modified")

// qZero reports whether the Accept-Encoding parameters contain q=0,
// meaning the coding is not acceptable (RFC 9110).
func qZero(params []string) bool {
	for _, p := range params {
		k, v, ok := strings.Cut(strings.TrimSpace(p), "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(k), "q") {
			continue
		}
		q, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err == nil && q <= 0 {
			return true
		}
	}
	return false
}

func (h *ZipHandler) accept_encoding(r *http.Request) Encoding {
	var res Encoding = 0
	// Read the non-sensitive header through the map with a literal key so
	// CodeQL's clear-text logging analysis sees it as safe, while still
	// supporting multiple Accept-Encoding header lines.
	headers := r.Header["Accept-Encoding"]
	for _, header := range headers {
		for _, enc := range strings.Split(header, ",") {
			encs := strings.Split(enc, ";")
			if qZero(encs[1:]) {
				continue
			}
			switch strings.TrimSpace(encs[0]) {
			case "gzip", "x-gzip":
				res |= EncodingGzip
			case "compress", "x-compress":
				res |= EncodingCompress
			case "deflate":
				res |= EncodingDeflate
			case "br":
				res |= EncodingBrotli
			case "identity":
				res |= EncodingIdentity
			case "zstd":
				res |= EncodingZstd
			case "*":
				res |= EncodingAny
			case "":
				continue
			default:
				slog.Info("unknown encoding", "encoding", enc)
			}
		}
	}
	return res
}

func (h *ZipHandler) filename(r *http.Request) (string, bool) {
	path := r.URL.Path
	fname := path
	if h.addprefix != "" {
		base := strings.TrimSuffix(h.addprefix, "/")
		if path != base && !strings.HasPrefix(path, base+"/") {
			return "", false
		}
		fname = strings.TrimPrefix(path, base)
	}
	fname = h.stripprefix + fname
	if strings.HasSuffix(fname, "/") {
		fname += h.indexname
	} else if fname == "" {
		fname = "/" + h.indexname
	}
	fname = strings.ReplaceAll(fname, "//", "/")
	return strings.TrimPrefix(fname, "/"), true
}

func (h *ZipHandler) handle_pre(w http.ResponseWriter, r *http.Request, snap *zipSnapshot, filemap map[uint16]int, method uint16, encoding string, addsz uint64, statuscode *int) (*zip.File, error) {
	if idx, ok := filemap[method]; ok {
		fi := snap.getidx(idx)
		if fi == nil {
			slog.Error("cannot find", "idx", idx)
			return nil, fmt.Errorf("internal error")
		}
		if fi.Flags&0x1 == 1 {
			// encrypted
			slog.Warn("encrypted", "name", fi.Name, "flag", fi.Flags)
		}
		// fast path
		ctype := make_contenttype(fi.Comment)
		if ctype == "" {
			ctype = make_contentbyext(fi.Name)
		}
		if ctype != "" {
			w.Header().Set("Content-Type", ctype)
		}
		h.setHeaders(w)
		addVary(w.Header(), varyAcceptEncoding)
		etag := makeETag(fi)
		if conditional(r, etag, fi) {
			*statuscode = http.StatusNotModified
			w.Header().Add("ETag", etag)
			w.Header().Add("Last-Modified", fi.Modified.Format(http.TimeFormat))
			w.WriteHeader(*statuscode)
			return nil, ErrNotModified
		}
		if encoding != "" {
			slog.Debug("compressed response", "length", fi.CompressedSize64, "original", fi.UncompressedSize64, "encoding", encoding)
			w.Header().Add("Content-Encoding", encoding)
			w.Header().Add("Content-Length", strconv.FormatUint(fi.CompressedSize64+addsz, 10))
		} else {
			w.Header().Add("Content-Length", strconv.FormatUint(fi.UncompressedSize64, 10))
		}
		w.Header().Add("Last-Modified", fi.Modified.Format(http.TimeFormat))
		if etag != "" {
			w.Header().Add("ETag", etag)
		}
		return fi, nil
	}
	return nil, fmt.Errorf("not found")
}

func (h *ZipHandler) handle_gzip(w http.ResponseWriter, r *http.Request, snap *zipSnapshot, filemap map[uint16]int, statuscode *int) error {
	fi, err := h.handle_pre(w, r, snap, filemap, zip.Deflate, "gzip", GzipHeaderSize+GzipFooterSize, statuscode)
	if err != nil {
		return err
	}
	if fi != nil {
		*statuscode = http.StatusOK
		w.WriteHeader(*statuscode)
		if written, err := CopyGzip(w, fi); err != nil {
			slog.Error("copygzip", "written", written, "error", err)
		} else {
			slog.Debug("written", "written", written)
		}
		return nil
	}
	return fmt.Errorf("not found")
}

// setHeaders applies the -H response headers to a successful response.
func (h *ZipHandler) setHeaders(w http.ResponseWriter) {
	for k, v := range h.headers {
		w.Header().Set(k, v)
	}
}

// writeInternalServerError clears the headers that handle_pre already set for
// the entry body and writes a 500 response, so that a failed open never looks
// like a successful empty 200 response.
func (h *ZipHandler) writeInternalServerError(w http.ResponseWriter) {
	w.Header().Del("Content-Length")
	w.Header().Del("Content-Encoding")
	for k := range h.headers {
		w.Header().Del(k)
	}
	w.WriteHeader(http.StatusInternalServerError)
	if _, err := fmt.Fprint(w, "internal server error"); err != nil {
		slog.Error("write response", "error", err)
	}
}

func (h *ZipHandler) handle_raw(w http.ResponseWriter, r *http.Request, snap *zipSnapshot, filemap map[uint16]int, method uint16, encoding string, fname string, statuscode *int) error {
	fi, err := h.handle_pre(w, r, snap, filemap, method, encoding, 0, statuscode)
	if err != nil {
		return err
	}
	if fi != nil {
		rd, err := fi.OpenRaw()
		if err != nil {
			slog.Error("OpenRaw", "name", fi.Name, "error", err)
			*statuscode = http.StatusInternalServerError
			h.writeInternalServerError(w)
			// The error response is already sent: report success so that
			// send_raw does not fall back to another encoding.
			return nil
		}
		*statuscode = http.StatusOK
		w.WriteHeader(*statuscode)
		if written, err := io.Copy(w, rd); err != nil {
			slog.Error("copy", "written", written, "error", err)
		} else {
			slog.Debug("written", "written", written)
		}
		return nil
	}
	return fmt.Errorf("not found")
}

// handle_gz serves a `<name>.gz` URL by sending the deflate entry `<name>`
// wrapped as gzip. It is only called when no real entry named `<name>.gz`
// exists, and returns true when it wrote the response.
func (h *ZipHandler) handle_gz(w http.ResponseWriter, r *http.Request, snap *zipSnapshot, fname string, statuscode *int) bool {
	before, ok := strings.CutSuffix(fname, ".gz")
	if !ok {
		return false
	}
	idx, ok := snap.methodmap[before][zip.Deflate]
	if !ok {
		return false
	}
	slog.Debug("gzip file", "name", fname)
	fi := snap.getidx(idx)
	if fi == nil {
		slog.Error("cannot find", "idx", idx)
		*statuscode = http.StatusInternalServerError
		w.WriteHeader(*statuscode)
		if _, err := fmt.Fprint(w, "internal server error"); err != nil {
			slog.Error("write response", "error", err)
		}
		return true
	}
	etag := makeGzipETag(fi)
	w.Header().Set("Content-Type", "application/gzip")
	h.setHeaders(w)
	if conditional(r, etag, fi) {
		*statuscode = http.StatusNotModified
		w.Header().Add("ETag", etag)
		w.Header().Add("Last-Modified", fi.Modified.Format(http.TimeFormat))
		w.WriteHeader(*statuscode)
		return true
	}
	w.Header().Add("ETag", etag)
	w.Header().Add("Last-Modified", fi.Modified.Format(http.TimeFormat))
	w.Header().Add("Content-Length", strconv.FormatUint(fi.CompressedSize64+GzipHeaderSize+GzipFooterSize, 10))
	*statuscode = http.StatusOK
	w.WriteHeader(*statuscode)
	written, err := CopyGzip(w, fi)
	if err != nil {
		slog.Error("copygzip", "error", err, "written", written)
	}
	slog.Debug("copygzip", "written", written)
	return true
}

func (h *ZipHandler) handle_normal(w http.ResponseWriter, r *http.Request, snap *zipSnapshot, filemap map[uint16]int, fname string, statuscode *int) error {
	method, ok := snap.repmap[fname]
	if !ok {
		return fmt.Errorf("not found")
	}
	fi, err := h.handle_pre(w, r, snap, filemap, method, "", 0, statuscode)
	if err != nil {
		return err
	}
	if fi != nil {
		rd, err := fi.Open()
		if err != nil {
			slog.Error("Open", "name", fi.Name, "error", err)
			*statuscode = http.StatusInternalServerError
			h.writeInternalServerError(w)
			return err
		}
		defer func() { _ = rd.Close() }()
		*statuscode = http.StatusOK
		w.WriteHeader(*statuscode)
		if written, err := io.Copy(w, rd); err != nil {
			slog.Error("copy", "written", written, "error", err)
		} else {
			slog.Debug("written", "written", written)
		}
		return nil
	}
	return fmt.Errorf("not found")
}

const varyAcceptEncoding = "Accept-Encoding"

// addVary adds value to the Vary header unless it is already listed.
func addVary(hdr http.Header, value string) {
	for _, v := range hdr.Values("Vary") {
		for _, tok := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(tok), value) {
				return
			}
		}
	}
	hdr.Add("Vary", value)
}

// makeETag returns a weak entity-tag built from the entry CRC32, in the
// quoted form of RFC 9110.
func makeETag(fi *zip.File) string {
	return `W/"` + strconv.FormatUint(uint64(fi.CRC32), 16) + `"`
}

// makeGzipETag returns a weak entity-tag for the gzip representation served
// by a `<name>.gz` URL, distinct from the plain entry's tag.
func makeGzipETag(fi *zip.File) string {
	return `W/"` + strconv.FormatUint(uint64(fi.CRC32), 16) + `-gz"`
}

// weakETagEqual compares two entity-tags with the weak comparison of
// RFC 9110: the W/ prefix is ignored.
func weakETagEqual(a, b string) bool {
	return strings.TrimPrefix(a, "W/") == strings.TrimPrefix(b, "W/")
}

func conditional(r *http.Request, etag string, fi *zip.File) bool {
	ifnonematch := strings.Join(r.Header.Values("If-None-Match"), ",")
	if strings.TrimSpace(ifnonematch) != "" {
		for _, tag := range strings.Split(ifnonematch, ",") {
			tag = strings.TrimSpace(tag)
			if tag == "*" || (etag != "" && weakETagEqual(tag, etag)) {
				return true
			}
		}
		return false
	}
	ifmodified, err := time.Parse(http.TimeFormat, r.Header.Get("If-Modified-Since"))
	if err == nil {
		return !fi.Modified.After(ifmodified)
	}
	return false
}

// make_contenttype returns the media type given by an entry comment, or "" when
// the comment is not a `type/subtype` media type. Comments without a slash are
// not used as Content-Type.
func make_contenttype(ctype string) string {
	if mtype, param, err := mime.ParseMediaType(ctype); err == nil && strings.Contains(mtype, "/") {
		return mime.FormatMediaType(mtype, param)
	}
	return ""
}

func make_contentbyext(fname string) string {
	return mime.TypeByExtension(filepath.Ext(fname))
}

func (h *ZipHandler) send_raw(w http.ResponseWriter, r *http.Request, snap *zipSnapshot, encodings Encoding, filebyenc map[uint16]int, fname string, statuscode *int) bool {
	if encodings&EncodingBrotli != 0 {
		slog.Debug("brotli encoding supported", "encodings", encodings)
		switch h.handle_raw(w, r, snap, filebyenc, Brotli, "br", fname, statuscode) {
		case ErrNotModified, nil:
			return true
		}
		slog.Debug("brotli file not found", "name", fname)
		// pass through
	}
	if encodings&EncodingZstd != 0 {
		slog.Debug("zstd encoding supported", "encodings", encodings)
		switch h.handle_raw(w, r, snap, filebyenc, Zstd, "zstd", fname, statuscode) {
		case ErrNotModified, nil:
			return true
		}
		// pass through
	}
	if encodings&EncodingGzip != 0 {
		slog.Debug("gzip encoding supported", "encodings", encodings)
		switch h.handle_gzip(w, r, snap, filebyenc, statuscode) {
		case ErrNotModified, nil:
			return true
		}
		slog.Debug("gzip file not found", "name", fname)
		// pass through
	} else if encodings&EncodingDeflate != 0 {
		slog.Debug("deflate encoding supported", "encodings", encodings)
		switch h.handle_raw(w, r, snap, filebyenc, zip.Deflate, "deflate", fname, statuscode) {
		case ErrNotModified, nil:
			return true
		}
		slog.Debug("deflate file not found", "name", fname)
		// pass through
	}
	return false
}

func (h *ZipHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	statuscode := http.StatusOK
	if h.accesslog != nil {
		start := time.Now()
		defer func() {
			headers := []any{
				"remote", r.RemoteAddr, "elapsed", time.Since(start),
				"method", r.Method, "path", r.URL.Path,
				"status", statuscode, "protocol", r.Proto,
			}
			if r.URL.User.Username() != "" {
				headers = append(headers, "user", r.URL.User.Username())
			}
			for k, v := range w.Header() {
				switch strings.ToLower(k) {
				case "etag", "content-type", "content-encoding", "location":
					headers = append(headers, strings.ToLower(k), v[0])
				case "content-length":
					if val, err := strconv.Atoi(v[0]); err != nil {
						headers = append(headers, "length", v[0])
					} else {
						headers = append(headers, "length", val)
					}
				case "last-modified":
					if ts, err := time.Parse(http.TimeFormat, v[0]); err != nil {
						headers = append(headers, "last-modified", v[0])
					} else {
						headers = append(headers, "last-modified", ts)
					}
				}
			}
			for k, v := range r.Header {
				switch strings.ToLower(k) {
				case "x-forwarded-for", "x-forwarded-host", "x-forwarded-proto":
					headers = append(headers, strings.TrimPrefix(strings.ToLower(k), "x-"), v[0])
				case "forwarded", "user-agent", "if-none-match", "referer", "accept-encoding", "range":
					headers = append(headers, strings.ToLower(k), v[0])
				case "if-modified-since":
					if ts, err := time.Parse(http.TimeFormat, v[0]); err != nil {
						headers = append(headers, "if-modified-since", v[0])
					} else {
						headers = append(headers, "if-modified-since", ts)
					}
				}
			}
			h.accesslog.Info(
				http.StatusText(statuscode), headers...)
		}()
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		statuscode = http.StatusMethodNotAllowed
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(statuscode)
		return
	}
	snap := h.acquireSnapshot()
	defer snap.release()
	fname, ok := h.filename(r)
	if !ok {
		statuscode = http.StatusNotFound
		w.WriteHeader(statuscode)
		if _, err := fmt.Fprint(w, "not found"); err != nil {
			slog.Error("write response", "error", err)
		}
		return
	}
	if h.dirredirect && !snap.exists(fname) && snap.exists(fname+"/"+h.indexname) {
		statuscode = http.StatusMovedPermanently
		slog.Info("directory redirect", "url", r.URL, "fname", fname)
		h.setHeaders(w)
		w.Header().Set("Location", r.URL.Path+"/")
		w.WriteHeader(statuscode)
		return
	}
	filebyenc, ok := snap.methodmap[fname]
	if (!ok || len(filebyenc) == 0) && h.supportgzip && h.handle_gz(w, r, snap, fname, &statuscode) {
		return
	}
	if !ok || len(filebyenc) == 0 {
		statuscode = http.StatusNotFound
		w.WriteHeader(statuscode)
		if _, err := fmt.Fprint(w, "not found"); err != nil {
			slog.Error("write response", "error", err)
		}
		return
	}
	encodings := h.accept_encoding(r)
	slog.Debug("name", "uri", r.URL.Path, "name", fname)
	if h.send_raw(w, r, snap, encodings, filebyenc, fname, &statuscode) {
		return
	}
	// fallback: serve the representative entry decompressed
	if err := h.handle_normal(w, r, snap, filebyenc, fname, &statuscode); err != nil && !errors.Is(err, ErrNotModified) {
		slog.Error("handle normal", "fname", fname, "statuscode", statuscode, "error", err)
	}
}

func (h *ZipHandler) init2(inputs []ZipFile) {
	methodmap := make(map[string]map[uint16]int, 0)
	var cur = 0
	count := make(map[uint16]int, 0)
	refcrc := make(map[string]uint32)
	for _, input := range inputs {
		for i := 0; i < input.Files(); i++ {
			fi := input.File(i)
			offset, err := fi.DataOffset()
			slog.Debug("file", "n", i, "offset", offset, "error", err)
			if strings.Contains(fi.Name, "..") {
				slog.Warn("skip suspicious file", "name", fi.Name)
				continue
			}
			if fi.FileInfo().IsDir() {
				slog.Debug("isdir", "name", fi.Name)
				continue
			}
			// The first archive that contains a name is authoritative: an
			// entry whose CRC32 differs is not used. The map lookup's ok flag
			// distinguishes an unset reference from a real CRC32 of 0.
			ref, seen := refcrc[fi.Name]
			if !seen {
				refcrc[fi.Name] = fi.CRC32
			} else if fi.CRC32 != ref {
				slog.Warn("crc mismatch", "name", fi.Name, "method", fi.Method, "crc32", fi.CRC32, "expected", ref)
				continue
			}
			count[fi.Method]++
			if _, ok := methodmap[fi.Name]; !ok {
				methodmap[fi.Name] = make(map[uint16]int, 0)
			}
			if oldidx, ok := methodmap[fi.Name][fi.Method]; ok {
				slog.Debug("duplicate", "name", fi.Name, "method", fi.Method, "idx", oldidx)
			} else {
				methodmap[fi.Name][fi.Method] = cur + i
			}
		}
		cur += input.Files()
	}
	slog.Info("by method", "count", count)
	snap := newZipSnapshot(inputs, methodmap)
	h.rwlock.Lock()
	old := h.snap
	h.snap = snap
	h.rwlock.Unlock()
	if old != nil {
		// The old archives close when the last response still reading them
		// has finished.
		old.release()
	}
}

func (h *ZipHandler) initialize_memory(input [][]byte) error {
	zipfiles := make([]ZipFile, 0)
	for _, v := range input {
		zipfile, err := NewZipFileBytes(v)
		if err != nil {
			return err
		}
		zipfiles = append(zipfiles, zipfile)
	}
	h.init2(zipfiles)
	return nil
}

func (h *ZipHandler) initialize_file(input []string) error {
	zipfiles := make([]ZipFile, 0)
	for _, v := range input {
		zipfile, err := NewZipFileFile(v)
		if err != nil {
			for _, opened := range zipfiles {
				if cerr := opened.Close(); cerr != nil {
					slog.Error("close zipfile after partial failure", "error", cerr)
				}
			}
			return err
		}
		zipfiles = append(zipfiles, zipfile)
	}
	h.init2(zipfiles)
	return nil
}

// Close releases the handler's reference to the current snapshot. When a
// response still reads from the archives, they are closed when it finishes.
func (h *ZipHandler) Close() error {
	h.rwlock.Lock()
	old := h.snap
	h.snap = nil
	h.rwlock.Unlock()
	if old != nil {
		old.release()
	}
	return nil
}

func (h *ZipHandler) initialize(filenames []string, inmemory bool) error {
	if inmemory {
		bufs := make([][]byte, 0)
		for _, filename := range filenames {
			buf, err := readMemoryArchive(filename)
			if err != nil {
				return err
			}
			bufs = append(bufs, buf)
			slog.Debug("memory size", "file", filename, "size", len(buf))
		}
		if err := h.initialize_memory(bufs); err != nil {
			slog.Error("initialize failed", "err", err)
			return err
		}
	} else {
		if err := h.initialize_file(filenames); err != nil {
			slog.Error("initialize failed", "err", err)
			return err
		}
	}
	return nil
}

// emptyZipArchive is a ZIP archive with no entries: only the end of central
// directory record.
var emptyZipArchive = []byte{
	'P', 'K', 0x05, 0x06,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0,
}

// readMemoryArchive returns the bytes of filename to keep with --in-memory. An
// archive with no entries is replaced by an empty ZIP without reading the file
// body, so leading data before an empty ZIP is not held in memory.
func readMemoryArchive(filename string) ([]byte, error) {
	fp, err := os.Open(filename)
	if err != nil {
		slog.Error("open file to memory", "file", filename, "error", err)
		return nil, err
	}
	defer func() { _ = fp.Close() }()
	st, err := fp.Stat()
	if err != nil {
		slog.Error("stat archive", "file", filename, "error", err)
		return nil, err
	}
	zr, err := zip.NewReader(fp, st.Size())
	if err != nil {
		slog.Error("open zip", "file", filename, "error", err)
		return nil, err
	}
	if len(zr.File) == 0 {
		return emptyZipArchive, nil
	}
	offset, err := archiveOffset(fp, zr, filename)
	if err != nil {
		return nil, err
	}
	return readArchiveBytesFrom(fp, filename, offset)
}

// readArchiveBytes reads the file from offset to the end, so a ZIP appended to
// leading data such as an executable keeps only the archive part in memory.
func readArchiveBytes(filename string, offset int64) ([]byte, error) {
	fp, err := os.Open(filename)
	if err != nil {
		slog.Error("open file to memory", "file", filename, "error", err)
		return nil, err
	}
	defer func() { _ = fp.Close() }()
	return readArchiveBytesFrom(fp, filename, offset)
}

func readArchiveBytesFrom(fp *os.File, filename string, offset int64) ([]byte, error) {
	if offset != 0 {
		if _, err := fp.Seek(offset, io.SeekStart); err != nil {
			slog.Error("seek", "file", filename, "offset", offset, "error", err)
			return nil, err
		}
	}
	buf, err := io.ReadAll(fp)
	if err != nil {
		slog.Error("read file to memory", "file", filename, "error", err)
		return nil, err
	}
	return buf, nil
}

func do_listen(listen string) (net.Listener, error) {
	protos := strings.SplitN(listen, ":", 2)
	switch protos[0] {
	case "unix", "tcp", "tcp4", "tcp6":
		if len(protos) < 2 || protos[1] == "" {
			return nil, fmt.Errorf("missing address in listen spec %q", listen)
		}
		return net.Listen(protos[0], protos[1])
	}
	return net.Listen("tcp", listen)
}

type WebServer struct {
	Listen            string           `short:"l" long:"listen" default:":3000" description:"listen address:port"`
	AltZipName        []flags.Filename `long:"add" description:"add zip name"`
	IndexFilename     string           `long:"index" description:"index filename" default:"index.html"`
	DirRedirect       bool             `long:"directory-redirect" description:"auto redirect when missing '/'"`
	StripPrefix       string           `long:"stripprefix" description:"strip prefix from archive"`
	AddPrefix         string           `long:"addprefix" description:"add prefix to URL path"`
	ReadTimeout       time.Duration    `long:"read-timeout" default:"10s"`
	ReadHeaderTimeout time.Duration    `long:"read-header-timeout" default:"10s"`
	WriteTimeout      time.Duration    `long:"write-timeout" default:"30s"`
	IdleTimeout       time.Duration    `long:"idle-timeout" default:"10s"`
	InMemory          bool             `long:"in-memory" description:"load zip to memory"`
	Headers           []string         `short:"H" long:"header" description:"custom response headers"`
	AutoReload        bool             `long:"autoreload" description:"detect zip file change and reload"`
	SupportGzip       bool             `long:"support-gz" description:"support *.gz URL (enabled by default, kept for compatibility)"`
	NoSupportGzip     bool             `long:"no-support-gz" description:"disable *.gz URL"`
	OpenTelemetry     bool             `long:"opentelemetry" description:"otel trace setup"`
	server            http.Server
	handler           ZipHandler
}

// gzipSupport reports whether `<name>.gz` URLs are enabled. Support is on by
// default and `--no-support-gz` turns it off; `--support-gz` is accepted for
// compatibility.
func (cmd *WebServer) gzipSupport() bool {
	return !cmd.NoSupportGzip
}

func (cmd *WebServer) Execute(args []string) (err error) {
	init_log()
	slog.Info("args", "args", args)
	cmd.handler = ZipHandler{
		stripprefix: cmd.StripPrefix,
		addprefix:   cmd.AddPrefix,
		indexname:   cmd.IndexFilename,
		dirredirect: cmd.DirRedirect,
		supportgzip: cmd.gzipSupport(),
		headers:     make(map[string]string),
		accesslog:   slog.With("type", "accesslog"),
	}
	files := cmd.archiveFiles()
	if err = cmd.handler.initialize(files, cmd.InMemory); err != nil {
		slog.Error("initialize failed", "error", err)
		return err
	}
	defer func() {
		if err := cmd.handler.Close(); err != nil {
			slog.Error("close handler", "error", err)
		}
	}()
	slog.Info("open success", "files", len(cmd.handler.currentMethodmap()), "archives", len(files))
	for _, hdr := range cmd.Headers {
		if kv := strings.SplitN(hdr, ":", 2); len(kv) != 2 {
			slog.Error("invalid header spec", "header", hdr)
			return fmt.Errorf("invalid header: %s", hdr)
		} else {
			cmd.handler.headers[kv[0]] = strings.TrimSpace(kv[1])
		}
	}
	cmd.server = http.Server{
		Handler:           nil,
		ReadTimeout:       cmd.ReadTimeout,
		ReadHeaderTimeout: cmd.ReadHeaderTimeout,
		WriteTimeout:      cmd.WriteTimeout,
		IdleTimeout:       cmd.IdleTimeout,
		ErrorLog:          slog.NewLogLogger(slog.Default().Handler(), slog.LevelInfo),
	}
	if cmd.OpenTelemetry {
		stop, handler, err := cmd.init_otel(&cmd.handler, "ziphttp")
		if err != nil {
			slog.Error("opentelemetry initialize failed, observability disabled", "error", err)
			http.Handle("/", &cmd.handler)
		} else {
			defer stop()
			http.Handle("/", handler)
		}
	} else {
		http.Handle("/", &cmd.handler)
	}

	sigs, stopSignals := signalChannel()
	defer stopSignals()

	if cmd.AutoReload {
		wt, err := cmd.startAutoReload()
		if err != nil {
			return err
		}
		defer func() {
			if err := wt.Close(); err != nil {
				slog.Error("close watcher", "error", err)
			}
		}()
	}

	listener, err := do_listen(cmd.Listen)
	if err != nil {
		slog.Error("listen error", "error", err)
		return err
	}
	slog.Info("server starting", "listen", listener.Addr(), "pid", os.Getpid())
	return cmd.serve(listener, sigs)
}

// signalChannel returns the OS signals the webserver handles and the function
// that stops their delivery. Tests replace it to feed signals without raising
// real ones.
var signalChannel = func() (<-chan os.Signal, func()) {
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	return sigs, func() { signal.Stop(sigs) }
}

// serve runs the HTTP server on listener and handles signals until a stop
// signal starts a graceful shutdown. It returns only after the shutdown has
// finished, so in-flight responses are not cut off by Execute returning; a
// second stop signal while waiting aborts the remaining responses at once.
func (cmd *WebServer) serve(listener net.Listener, sigs <-chan os.Signal) error {
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- cmd.server.Serve(listener)
	}()

	var (
		serveErr     error
		served       bool
		shutdownDone chan struct{}
		cancel       context.CancelFunc
	)
	defer func() {
		if cancel != nil {
			cancel()
		}
	}()
	serveFailed := func(err error) error {
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("listen error", "error", err)
			return err
		}
		return nil
	}
	for {
		select {
		case sig := <-sigs:
			slog.Info("caught signal", "signal", sig)
			switch sig {
			case syscall.SIGHUP:
				if shutdownDone != nil {
					slog.Info("ignore reload during shutdown", "signal", sig)
					continue
				}
				if err := cmd.Reload(); err != nil {
					slog.Error("reload failed", "error", err)
				}
			case syscall.SIGINT, syscall.SIGTERM:
				if shutdownDone != nil {
					slog.Info("second stop signal, aborting shutdown", "signal", sig)
					cancel()
					continue
				}
				ctx, cancelFunc := context.WithCancel(context.Background())
				cancel = cancelFunc
				done := make(chan struct{})
				shutdownDone = done
				go func() {
					defer close(done)
					if err := cmd.Shutdown(ctx); err != nil {
						slog.Error("terminate failed", "error", err)
					}
				}()
			}
		case err := <-serveDone:
			served = true
			serveErr = err
			if shutdownDone == nil {
				return serveFailed(serveErr)
			}
		case <-shutdownDone:
			if !served {
				serveErr = <-serveDone
			}
			if err := serveFailed(serveErr); err != nil {
				return err
			}
			slog.Info("server closed", "msg", serveErr)
			return nil
		}
	}
}

// startAutoReload sets up the fsnotify watcher and its event loop for
// --autoreload. On any setup failure it returns (nil, err); it never
// returns a watcher the caller must clean up alongside a non-nil error.
func (cmd *WebServer) startAutoReload() (*fsnotify.Watcher, error) {
	wt, err := fsnotify.NewWatcher()
	if err != nil {
		slog.Error("watcher", "error", err)
		return nil, err
	}
	for _, path := range cmd.archiveFiles() {
		if err := wt.Add(path); err != nil {
			slog.Error("watcher add", "path", path, "error", err)
			if cerr := wt.Close(); cerr != nil {
				slog.Error("close watcher", "path", path, "error", cerr)
			}
			return nil, err
		}
	}
	go autoReloadLoop(wt, cmd)
	return wt, nil
}

// autoReloadLoop reacts to filesystem events on the watched archive.
// fsnotify watches by inode, so a Write (in-place modification) is
// handled directly, while an atomic replace (write-to-tmp + os.Rename
// over the watched path) requires re-arming the watch on the new inode
// at the same path before reloading. Which event that replace actually
// delivers is platform-dependent: kqueue (macOS/BSD) reports
// Remove/Rename; inotify (Linux) instead reports Chmod, because
// overwriting the watched path drops its link count to zero, which
// inotify surfaces as an attribute change (IN_ATTRIB) rather than a
// delete/rename of the watch itself. All three are treated the same way.
func autoReloadLoop(wt *fsnotify.Watcher, cmd *WebServer) {
	for {
		select {
		case event, ok := <-wt.Events:
			if !ok {
				slog.Error("watcher events channel closed")
				return
			}
			slog.Info("got watcher event", "event", event, "op", event.Op.String())
			switch {
			case event.Has(fsnotify.Remove), event.Has(fsnotify.Rename), event.Has(fsnotify.Chmod):
				slog.Info("watched file replaced, re-arming watch", "name", event.Name)
				if err := wt.Add(event.Name); err != nil {
					slog.Error("re-add watcher", "error", err)
				}
				if err := cmd.Reload(); err != nil {
					slog.Error("reload error", "error", err)
				}
			case event.Has(fsnotify.Write):
				slog.Info("modified", "name", event.Name)
				if err := cmd.Reload(); err != nil {
					slog.Error("reload error", "error", err)
				}
			}
		case err, ok := <-wt.Errors:
			if !ok {
				slog.Error("watcher errors channel closed")
				return
			}
			slog.Info("got watcher error", "error", err)
		}
	}
}

// defaultShutdownTimeout bounds the wait for in-flight responses after a
// stop signal when --write-timeout is 0 (no write timeout).
const defaultShutdownTimeout = 30 * time.Second

// shutdownTimeout returns how long a graceful shutdown waits for in-flight
// responses. It follows --write-timeout, which bounds a single response, and
// falls back to defaultShutdownTimeout when --write-timeout is 0.
func (cmd *WebServer) shutdownTimeout() time.Duration {
	if cmd.WriteTimeout <= 0 {
		return defaultShutdownTimeout
	}
	return cmd.WriteTimeout
}

// Shutdown stops accepting new connections and waits for in-flight responses
// up to shutdownTimeout. When ctx is canceled first, or the timeout expires,
// the remaining connections are closed so that Execute can return.
func (cmd *WebServer) Shutdown(ctx context.Context) error {
	slog.Info("graceful shutdown")
	waitCtx, cancel := context.WithTimeout(ctx, cmd.shutdownTimeout())
	defer cancel()
	err := cmd.server.Shutdown(waitCtx)
	if err != nil {
		// The wait timed out or was aborted by a second signal: cut off the
		// remaining connections so Execute can return.
		if cerr := cmd.server.Close(); cerr != nil {
			slog.Error("close failed", "error", cerr)
		}
	}
	return err
}

// archiveFiles returns the archives served and watched by the command: the
// main archive from -f/--self followed by the --add files.
func (cmd *WebServer) archiveFiles() []string {
	files := make([]string, 0, 1+len(cmd.AltZipName))
	files = append(files, archiveFilename())
	for _, fn := range cmd.AltZipName {
		files = append(files, string(fn))
	}
	return files
}

func (cmd *WebServer) Reload() error {
	files := cmd.archiveFiles()
	slog.Info("reloading archive", "name", files, "inmemory", cmd.InMemory)
	return cmd.handler.initialize(files, cmd.InMemory)
}
