package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jessevdk/go-flags"
)

// currentSnapshot returns the handler's snapshot for inspection in tests.
func currentSnapshot(h *ZipHandler) *zipSnapshot {
	h.rwlock.RLock()
	defer h.rwlock.RUnlock()
	return h.snap
}

func TestStored(t *testing.T) {
	t.Parallel()
	hdl := ZipHandler{
		stripprefix: "",
		addprefix:   "",
		indexname:   "index.html",
	}
	if err := hdl.initialize_memory([][]byte{testzip}); err != nil {
		t.Error("initialize", err)
		return
	}
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/512b.txt", bytes.NewBuffer([]byte{}))
	req.Header.Add("Accept-Encoding", "br, deflate,gzip ")
	got := httptest.NewRecorder()
	hdl.ServeHTTP(got, req)
	if got.Code != http.StatusOK {
		t.Error("got error", got.Code)
	}
	if got.Result().ContentLength != 512 {
		t.Error("length", got.Result().ContentLength)
	}
	if !strings.HasPrefix(got.Result().Header.Get("ETag"), "W/") {
		t.Error("etag", got.Result().Header.Get("ETag"))
	}
	if got.Result().Header.Get("Content-Encoding") == "gzip" {
		t.Error("not stored", got.Result().Header.Get("Content-Encoding"))
	}
}

func TestZipFileBytes(t *testing.T) {
	t.Parallel()
	zf, err := NewZipFileBytes(testzip)
	if err != nil {
		t.Error("new zip bytes", err)
		return
	}
	if zf.Files() == 0 {
		t.Error("empty files")
		return
	}
	fi := zf.File(0)
	if fi == nil {
		t.Error("nil file")
		return
	}
	rd, err := zf.Open(fi.Name)
	if err != nil {
		t.Error("open", err)
		return
	}
	_ = rd.Close()
	if err = zf.Close(); err != nil {
		t.Error("close", err)
	}
}

func TestZipFileFile(t *testing.T) {
	t.Parallel()
	name := prepare_testzip(t)
	zf, err := NewZipFileFile(name)
	if err != nil {
		t.Error("new zip file", err)
		return
	}
	if zf.Files() == 0 {
		t.Error("empty files")
		return
	}
	fi := zf.File(0)
	if fi == nil {
		t.Error("nil file")
		return
	}
	rd, err := zf.Open(fi.Name)
	if err != nil {
		t.Error("open", err)
		return
	}
	_ = rd.Close()
	if err = zf.Close(); err != nil {
		t.Error("close", err)
	}
}

func TestDeflate(t *testing.T) {
	t.Parallel()
	hdl := ZipHandler{
		stripprefix: "",
		addprefix:   "",
		indexname:   "index.html",
	}
	if err := hdl.initialize_memory([][]byte{testzip}); err != nil {
		t.Error("initialize", err)
		return
	}
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/4kb.txt", bytes.NewBuffer([]byte{}))
	req.Header.Add("Accept-Encoding", "br, gzip")
	got := httptest.NewRecorder()
	hdl.ServeHTTP(got, req)
	if got.Code != http.StatusOK {
		t.Error("got error", got.Code)
	}
	if got.Result().ContentLength == 4096 {
		t.Error("length", got.Result().ContentLength)
	}
	if !strings.HasPrefix(got.Result().Header.Get("ETag"), "W/") {
		t.Error("etag", got.Result().Header.Get("ETag"))
	}
	if got.Result().Header.Get("Content-Encoding") != "gzip" {
		t.Error("gzip", got.Result().Header.Get("Content-Encoding"))
	}

	// not accept encoding
	req2 := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/4kb.txt", bytes.NewBuffer([]byte{}))
	got2 := httptest.NewRecorder()
	hdl.ServeHTTP(got2, req2)
	if got2.Code != http.StatusOK {
		t.Error("got error(decompress)", got2.Code)
	}
	if got2.Result().ContentLength != 4096 {
		t.Error("length(decompress)", got2.Result().ContentLength)
	}
	if !strings.HasPrefix(got2.Result().Header.Get("ETag"), "W/") {
		t.Error("etag(decompress)", got2.Result().Header.Get("ETag"))
	}
	if got2.Result().Header.Get("Content-Encoding") == "gzip" {
		t.Error("gzip(decompress)", got2.Result().Header.Get("Content-Encoding"))
	}
}

func TestIndex(t *testing.T) {
	t.Parallel()
	hdl := ZipHandler{
		stripprefix: "",
		addprefix:   "",
		indexname:   "512b.txt",
	}
	if err := hdl.initialize_memory([][]byte{testzip}); err != nil {
		t.Error("initialize", err)
		return
	}
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/", bytes.NewBuffer([]byte{}))
	req.Header.Add("Accept-Encoding", "br, gzip")
	got := httptest.NewRecorder()
	hdl.ServeHTTP(got, req)
	if got.Code != http.StatusOK {
		t.Error("got error", got.Code)
	}
	if got.Result().ContentLength != 512 {
		t.Error("length", got.Result().ContentLength)
	}
}

func TestNotFound(t *testing.T) {
	t.Parallel()
	hdl := ZipHandler{
		stripprefix: "",
		addprefix:   "",
		indexname:   "index.html",
	}
	if err := hdl.initialize_memory([][]byte{testzip}); err != nil {
		t.Error("initialize", err)
		return
	}
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/", bytes.NewBuffer([]byte{}))
	req.Header.Add("Accept-Encoding", "br, gzip")
	got := httptest.NewRecorder()
	hdl.ServeHTTP(got, req)
	if got.Code != http.StatusNotFound {
		t.Error("got error", got.Code)
	}
	if !strings.Contains(got.Body.String(), "not found") {
		t.Error("content", got.Body.String())
	}
}

func TestConditional(t *testing.T) {
	t.Parallel()
	etag_true := "W/12345678"
	etag_false := "W/00000000"
	r_both_etag_false := &http.Request{
		Header: http.Header{
			"If-None-Match":     []string{etag_false},
			"If-Modified-Since": []string{"Wed, 01 Jan 2025 00:00:00 GMT"},
		},
	}
	r_both := &http.Request{
		Header: http.Header{
			"If-None-Match":     []string{etag_true},
			"If-Modified-Since": []string{"Wed, 01 Jan 2025 00:00:00 GMT"},
		},
	}
	r_modified := &http.Request{
		Header: http.Header{
			"If-Modified-Since": []string{"Wed, 01 Jan 2025 00:00:00 GMT"},
		},
	}
	r_etag := &http.Request{
		Header: http.Header{
			"If-None-Match": []string{etag_true},
		},
	}
	r_etag_false := &http.Request{
		Header: http.Header{
			"If-None-Match": []string{etag_false},
		},
	}
	r_none := &http.Request{
		Header: http.Header{},
	}
	r_modified_invalid := &http.Request{
		Header: http.Header{
			"If-Modified-Since": []string{"invalid-date"},
		},
	}
	etag_quoted := `W/"12345678"`
	etag_quoted_other := `W/"00000000"`
	r_etag_multi := &http.Request{
		Header: http.Header{
			"If-None-Match": []string{etag_quoted_other + ", " + etag_quoted},
		},
	}
	r_etag_multi_lines := &http.Request{
		Header: http.Header{
			"If-None-Match": []string{etag_quoted_other, etag_quoted},
		},
	}
	r_etag_star := &http.Request{
		Header: http.Header{
			"If-None-Match": []string{"*"},
		},
	}
	r_etag_weak := &http.Request{
		Header: http.Header{
			"If-None-Match": []string{`"12345678"`},
		},
	}

	fi_old := &zip.File{
		FileHeader: zip.FileHeader{
			Modified: time.Date(2024, 12, 31, 23, 59, 59, 0, time.UTC),
		},
	}
	fi_eq := &zip.File{
		FileHeader: zip.FileHeader{
			Modified: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
		},
	}
	fi_new := &zip.File{
		FileHeader: zip.FileHeader{
			Modified: time.Date(2025, 1, 1, 0, 0, 1, 0, time.UTC),
		},
	}
	type td struct {
		req      *http.Request
		etag     string
		fl       *zip.File
		expected bool
	}
	tdata := []td{
		// both -> check etag true
		{r_both, etag_true, fi_old, true},
		{r_both, etag_false, fi_old, false},
		{r_both, etag_true, fi_new, true},
		{r_both, etag_false, fi_new, false},
		{r_both, etag_true, fi_eq, true},
		{r_both, etag_false, fi_eq, false},
		// both_etag_false -> check etag false
		{r_both_etag_false, etag_true, fi_old, false},
		{r_both_etag_false, etag_false, fi_old, true},
		{r_both_etag_false, etag_true, fi_new, false},
		{r_both_etag_false, etag_false, fi_new, true},
		{r_both_etag_false, etag_true, fi_eq, false},
		{r_both_etag_false, etag_false, fi_eq, true},
		// etag -> check etag true
		{r_etag, etag_true, fi_old, true},
		{r_etag, etag_false, fi_old, false},
		{r_etag, etag_true, fi_new, true},
		{r_etag, etag_false, fi_new, false},
		{r_etag, etag_true, fi_eq, true},
		{r_etag, etag_false, fi_eq, false},
		// etag_false -> check etag false
		{r_etag_false, etag_true, fi_old, false},
		{r_etag_false, etag_false, fi_old, true},
		{r_etag_false, etag_true, fi_new, false},
		{r_etag_false, etag_false, fi_new, true},
		{r_etag_false, etag_true, fi_eq, false},
		{r_etag_false, etag_false, fi_eq, true},
		// modified -> check old or eq
		{r_modified, etag_true, fi_old, true},
		{r_modified, etag_false, fi_old, true},
		{r_modified, etag_true, fi_new, false},
		{r_modified, etag_false, fi_new, false},
		{r_modified, etag_true, fi_eq, true},
		{r_modified, etag_false, fi_eq, true},
		// none -> false
		{r_none, etag_true, fi_old, false},
		{r_none, etag_false, fi_old, false},
		{r_none, etag_true, fi_new, false},
		{r_none, etag_false, fi_new, false},
		{r_none, etag_true, fi_eq, false},
		{r_none, etag_false, fi_eq, false},
		// invalid date -> false
		{r_modified_invalid, etag_true, fi_old, false},
		{r_modified_invalid, etag_false, fi_old, false},
		{r_modified_invalid, etag_true, fi_new, false},
		{r_modified_invalid, etag_false, fi_new, false},
		{r_modified_invalid, etag_true, fi_eq, false},
		{r_modified_invalid, etag_false, fi_eq, false},
		// multiple values in one header
		{r_etag_multi, etag_quoted, fi_old, true},
		{r_etag_multi, etag_quoted_other, fi_old, true},
		{r_etag_multi, `W/"99999999"`, fi_old, false},
		{r_etag_multi, etag_true, fi_old, false},
		// multiple header lines
		{r_etag_multi_lines, etag_quoted, fi_eq, true},
		{r_etag_multi_lines, etag_quoted_other, fi_eq, true},
		{r_etag_multi_lines, `W/"99999999"`, fi_eq, false},
		// star matches any representation
		{r_etag_star, etag_quoted, fi_old, true},
		{r_etag_star, etag_quoted_other, fi_new, true},
		{r_etag_star, "", fi_old, true},
		// weak comparison ignores the W/ prefix
		{r_etag_weak, etag_quoted, fi_old, true},
		{r_etag_weak, etag_quoted_other, fi_old, false},
	}
	for idx, t0 := range tdata {
		if conditional(t0.req, t0.etag, t0.fl) != t0.expected {
			t.Error(idx, t0.req.Header.Get("If-None-Match"), t0.etag,
				t0.req.Header.Get("If-Modified-Since"), t0.fl.Modified,
				t0.expected)
		}
	}
}

func TestAcceptEncoding(t *testing.T) {
	t.Parallel()
	h := ZipHandler{}
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/", bytes.NewBuffer([]byte{}))
	req.Header.Set("Accept-Encoding", "gzip, x-gzip, compress, x-compress, deflate, br, identity, zstd, *;q=0.1, unknown")
	got := h.accept_encoding(req)
	if got&EncodingGzip == 0 {
		t.Error("gzip not detected", got)
	}
	if got&EncodingCompress == 0 {
		t.Error("compress not detected", got)
	}
	if got&EncodingDeflate == 0 {
		t.Error("deflate not detected", got)
	}
	if got&EncodingBrotli == 0 {
		t.Error("brotli not detected", got)
	}
	if got&EncodingIdentity == 0 {
		t.Error("identity not detected", got)
	}
	if got&EncodingZstd == 0 {
		t.Error("zstd not detected", got)
	}
	if got&EncodingAny == 0 {
		t.Error("any not detected", got)
	}
}

func TestAcceptEncodingQZero(t *testing.T) {
	t.Parallel()
	h := ZipHandler{}
	tdata := []struct {
		name     string
		header   string
		expected Encoding
	}{
		{"gzip q=0", "gzip;q=0", 0},
		{"gzip q=0.0 with br", "gzip;q=0.0, br;q=0.5", EncodingBrotli},
		{"gzip q=0.000", "gzip; q=0.000, deflate", EncodingDeflate},
		{"q=0 with other params", "gzip;foo=bar;q=0, deflate;q=0", 0},
		{"star q=0", "*;q=0", 0},
		{"star q=0 with gzip", "*;q=0, gzip", EncodingGzip},
		{"q nonzero", "gzip;q=0.001, br;q=1", EncodingGzip | EncodingBrotli},
		{"uppercase Q", "gzip;Q=0, br", EncodingBrotli},
		{"invalid q kept", "gzip;q=abc, br", EncodingGzip | EncodingBrotli},
	}
	for _, tt := range tdata {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/", bytes.NewBuffer([]byte{}))
			req.Header.Set("Accept-Encoding", tt.header)
			if got := h.accept_encoding(req); got != tt.expected {
				t.Error("encoding mismatch", tt.header, got, tt.expected)
			}
		})
	}
}

func TestQZeroEncodingNotSent(t *testing.T) {
	t.Parallel()
	hdl := ZipHandler{
		indexname: "index.html",
	}
	if err := hdl.initialize_memory([][]byte{testzip}); err != nil {
		t.Fatal("initialize", err)
	}
	tdata := []struct {
		name         string
		header       string
		expectedEnc  string
		expectedSize int64
	}{
		{"gzip q=0 not used", "gzip;q=0", "", 4096},
		{"deflate q=0 not used", "deflate;q=0", "", 4096},
		{"gzip q=0 falls back to deflate", "gzip;q=0, deflate", "deflate", 0},
		{"deflate q=0 falls back to gzip", "deflate;q=0, gzip", "gzip", 0},
	}
	for _, tt := range tdata {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/4kb.txt", bytes.NewBuffer([]byte{}))
			req.Header.Set("Accept-Encoding", tt.header)
			got := httptest.NewRecorder()
			hdl.ServeHTTP(got, req)
			if got.Code != http.StatusOK {
				t.Fatal("status", got.Code)
			}
			if enc := got.Result().Header.Get("Content-Encoding"); enc != tt.expectedEnc {
				t.Error("content-encoding", enc, tt.expectedEnc)
			}
			if tt.expectedEnc == "" && got.Result().ContentLength != tt.expectedSize {
				t.Error("content-length", got.Result().ContentLength, tt.expectedSize)
			}
		})
	}
}

func TestFilename(t *testing.T) {
	t.Parallel()
	tdata := []struct {
		name        string
		stripprefix string
		addprefix   string
		indexname   string
		path        string
		expected    string
		matched     bool
	}{
		{
			name:        "normalize and strip addprefix",
			stripprefix: "/root",
			addprefix:   "/static",
			indexname:   "index.html",
			path:        "/static/docs//a.txt",
			expected:    "root/docs/a.txt",
			matched:     true,
		},
		{
			name:        "root with index",
			stripprefix: "",
			addprefix:   "",
			indexname:   "index.html",
			path:        "/",
			expected:    "index.html",
			matched:     true,
		},
		{
			name:        "empty path with index",
			stripprefix: "",
			addprefix:   "",
			indexname:   "home.html",
			path:        "",
			expected:    "home.html",
			matched:     true,
		},
		{
			name:        "addprefix exact path serves index",
			stripprefix: "",
			addprefix:   "/app",
			indexname:   "index.html",
			path:        "/app",
			expected:    "index.html",
			matched:     true,
		},
		{
			name:        "addprefix path under prefix",
			stripprefix: "",
			addprefix:   "/app",
			indexname:   "index.html",
			path:        "/app/docs/a.txt",
			expected:    "docs/a.txt",
			matched:     true,
		},
		{
			name:        "path outside addprefix",
			stripprefix: "",
			addprefix:   "/app",
			indexname:   "index.html",
			path:        "/other/x.txt",
			expected:    "",
			matched:     false,
		},
		{
			name:        "addprefix with trailing slash",
			stripprefix: "",
			addprefix:   "/app/",
			indexname:   "index.html",
			path:        "/app/docs/a.txt",
			expected:    "docs/a.txt",
			matched:     true,
		},
		{
			name:        "addprefix with trailing slash exact path",
			stripprefix: "",
			addprefix:   "/app/",
			indexname:   "index.html",
			path:        "/app",
			expected:    "index.html",
			matched:     true,
		},
		{
			name:        "addprefix not at path separator",
			stripprefix: "",
			addprefix:   "/app",
			indexname:   "index.html",
			path:        "/appx.txt",
			expected:    "",
			matched:     false,
		},
	}
	for _, tt := range tdata {
		t.Run(tt.name, func(t *testing.T) {
			h := ZipHandler{
				stripprefix: tt.stripprefix,
				addprefix:   tt.addprefix,
				indexname:   tt.indexname,
			}
			req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/", bytes.NewBuffer([]byte{}))
			req.URL.Path = tt.path
			got, ok := h.filename(req)
			if ok != tt.matched {
				t.Error("match mismatch", ok, tt.matched)
			}
			if got != tt.expected {
				t.Error("filename mismatch", got, tt.expected)
			}
		})
	}
}

func TestDirectoryRedirect(t *testing.T) {
	t.Parallel()
	hdl := ZipHandler{
		indexname:   "index.html",
		dirredirect: true,
		snap: newZipSnapshot(nil, map[string]map[uint16]int{
			"dir/index.html": {zip.Store: 0},
		}),
	}
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/dir", bytes.NewBuffer([]byte{}))
	got := httptest.NewRecorder()
	hdl.ServeHTTP(got, req)
	if got.Code != http.StatusMovedPermanently {
		t.Error("status", got.Code)
	}
	if loc := got.Result().Header.Get("Location"); loc != "/dir/" {
		t.Error("location", loc)
	}
}

func TestHeaderInjection(t *testing.T) {
	t.Parallel()
	hdl := ZipHandler{
		indexname: "index.html",
		headers: map[string]string{
			"X-Test": "ok",
		},
	}
	if err := hdl.initialize_memory([][]byte{testzip}); err != nil {
		t.Error("initialize", err)
		return
	}
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/512b.txt", bytes.NewBuffer([]byte{}))
	got := httptest.NewRecorder()
	hdl.ServeHTTP(got, req)
	if got.Code != http.StatusOK {
		t.Error("status", got.Code)
	}
	if hdr := got.Result().Header.Get("X-Test"); hdr != "ok" {
		t.Error("X-Test", hdr)
	}
}

func TestAddPrefixServesOnlyUnderPrefix(t *testing.T) {
	t.Parallel()
	hdl := ZipHandler{
		addprefix: "/app",
		indexname: "index.html",
	}
	if err := hdl.initialize_memory([][]byte{makeCommentZip(t,
		commentZipEntry{name: "index.html"},
		commentZipEntry{name: "docs/a.txt"},
		commentZipEntry{name: "appx.txt"},
	)}); err != nil {
		t.Fatal("initialize", err)
	}
	tests := []struct {
		path string
		want int
	}{
		{path: "/app/", want: http.StatusOK},
		{path: "/app", want: http.StatusOK},
		{path: "/app/docs/a.txt", want: http.StatusOK},
		{path: "/appx.txt", want: http.StatusNotFound},
		{path: "/docs/a.txt", want: http.StatusNotFound},
		{path: "/", want: http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com"+tt.path, bytes.NewBuffer(nil))
			got := httptest.NewRecorder()
			hdl.ServeHTTP(got, req)
			if got.Code != tt.want {
				t.Error("status", got.Code, tt.want)
			}
		})
	}
}

func TestHeaderScope(t *testing.T) {
	t.Parallel()
	archive := makeCommentZip(t,
		commentZipEntry{name: "index.html"},
		commentZipEntry{name: "dir/index.html"},
	)
	hdl := ZipHandler{
		indexname:   "index.html",
		dirredirect: true,
		headers:     map[string]string{"X-Test": "ok"},
	}
	if err := hdl.initialize_memory([][]byte{archive}); err != nil {
		t.Fatal("initialize", err)
	}

	request := func(t *testing.T, path, method string, header map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "http://dummy.url.com"+path, bytes.NewBuffer(nil))
		for k, v := range header {
			req.Header.Set(k, v)
		}
		got := httptest.NewRecorder()
		hdl.ServeHTTP(got, req)
		return got
	}

	// 200
	got := request(t, "/", http.MethodGet, nil)
	if got.Code != http.StatusOK || got.Header().Get("X-Test") != "ok" {
		t.Error("200 header", got.Code, got.Header().Get("X-Test"))
	}
	// 304
	etag := got.Header().Get("ETag")
	got = request(t, "/", http.MethodGet, map[string]string{"If-None-Match": etag})
	if got.Code != http.StatusNotModified || got.Header().Get("X-Test") != "ok" {
		t.Error("304 header", got.Code, got.Header().Get("X-Test"))
	}
	// 301
	got = request(t, "/dir", http.MethodGet, nil)
	if got.Code != http.StatusMovedPermanently || got.Header().Get("X-Test") != "ok" {
		t.Error("301 header", got.Code, got.Header().Get("X-Test"))
	}
	// 404
	got = request(t, "/missing", http.MethodGet, nil)
	if got.Code != http.StatusNotFound || got.Header().Get("X-Test") != "" {
		t.Error("404 header", got.Code, got.Header().Get("X-Test"))
	}
	// 405
	got = request(t, "/", http.MethodPost, nil)
	if got.Code != http.StatusMethodNotAllowed || got.Header().Get("X-Test") != "" {
		t.Error("405 header", got.Code, got.Header().Get("X-Test"))
	}
	// 500
	broken := ZipHandler{
		indexname: "index.html",
		headers:   map[string]string{"X-Test": "ok"},
	}
	if err := broken.initialize_memory([][]byte{makeRawEntryZip(t, "unsupported.lzma", Lzma, []byte("not decodable"))}); err != nil {
		t.Fatal("initialize broken", err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/unsupported.lzma", bytes.NewBuffer(nil))
	req.Header.Set("Accept-Encoding", "gzip")
	got = httptest.NewRecorder()
	broken.ServeHTTP(got, req)
	if got.Code != http.StatusInternalServerError || got.Header().Get("X-Test") != "" {
		t.Error("500 header", got.Code, got.Header().Get("X-Test"))
	}
}

func TestMakeContentType(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"media type only", "text/plain", "text/plain"},
		{"media type with parameter", "text/plain; charset=utf-8", "text/plain; charset=utf-8"},
		{"media type with spaces", " image/png ", "image/png"},
		{"single word without slash", "hello", ""},
		{"version string without slash", "v1.0", ""},
		{"empty", "", ""},
		{"spaces only", "   ", ""},
		{"missing subtype", "text/", ""},
		{"missing type", "/plain", ""},
		{"invalid parameter", "text/plain; charset", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := make_contenttype(tt.input); got != tt.want {
				t.Errorf("make_contenttype(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

type commentZipEntry struct {
	name    string
	comment string
}

func makeCommentZip(t *testing.T, entries ...commentZipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		fw, err := zw.CreateHeader(&zip.FileHeader{
			Name:    e.name,
			Method:  zip.Store,
			Comment: e.comment,
		})
		if err != nil {
			t.Fatal("create header", err)
		}
		if _, err := fw.Write([]byte("content")); err != nil {
			t.Fatal("write entry", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal("close zip", err)
	}
	return buf.Bytes()
}

func TestServeHTTPContentTypeFromEntryComment(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		entry   string
		comment string
		want    string
	}{
		{"single word comment uses extension", "note.txt", "hello", "text/plain; charset=utf-8"},
		{"version comment uses extension", "index.html", "v1.0", "text/html; charset=utf-8"},
		{"media type comment overrides extension", "data.bin", "text/plain; charset=utf-8", "text/plain; charset=utf-8"},
		{"plain media type comment", "data.bin", "application/json", "application/json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			hdl := ZipHandler{indexname: "index.html"}
			if err := hdl.initialize_memory([][]byte{makeCommentZip(t, commentZipEntry{name: tt.entry, comment: tt.comment})}); err != nil {
				t.Fatal("initialize", err)
			}
			req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/"+tt.entry, nil)
			got := httptest.NewRecorder()
			hdl.ServeHTTP(got, req)
			if got.Code != http.StatusOK {
				t.Fatal("status", got.Code)
			}
			if ctype := got.Result().Header.Get("Content-Type"); ctype != tt.want {
				t.Errorf("Content-Type = %q, want %q", ctype, tt.want)
			}
		})
	}
}

func TestGzipSuffixRequest(t *testing.T) {
	t.Parallel()
	hdl := ZipHandler{
		indexname:   "index.html",
		supportgzip: true,
	}
	if err := hdl.initialize_memory([][]byte{testzip}); err != nil {
		t.Fatal("initialize", err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/4kb.txt.gz", bytes.NewBuffer([]byte{}))
	got := httptest.NewRecorder()
	hdl.ServeHTTP(got, req)
	if got.Code != http.StatusOK {
		t.Error("status", got.Code)
	}
	if ctype := got.Result().Header.Get("Content-Type"); ctype != "application/gzip" {
		t.Error("content-type", ctype)
	}
	if got.Result().Header.Get("Content-Encoding") == "gzip" {
		t.Error("unexpected content-encoding", got.Result().Header.Get("Content-Encoding"))
	}
	gzr, err := gzip.NewReader(bytes.NewReader(got.Body.Bytes()))
	if err != nil {
		t.Fatal("gzip.NewReader", err)
	}
	defer gzr.Close()
	body, err := io.ReadAll(gzr)
	if err != nil {
		t.Fatal("read gzip body", err)
	}
	if len(body) != 4096 {
		t.Error("decompressed length", len(body))
	}
}

func TestGzipSuffixDisabled(t *testing.T) {
	t.Parallel()
	hdl := ZipHandler{
		indexname: "index.html",
	}
	if err := hdl.initialize_memory([][]byte{testzip}); err != nil {
		t.Fatal("initialize", err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/4kb.txt.gz", bytes.NewBuffer([]byte{}))
	got := httptest.NewRecorder()
	hdl.ServeHTTP(got, req)
	if got.Code != http.StatusNotFound {
		t.Error("status", got.Code)
	}
}

func makeGzipSuffixZip(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range []struct {
		name string
		body string
	}{
		{"data.txt", strings.Repeat("plain entry ", 64)},
		{"data.txt.gz", "real gzip entry content"},
	} {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: e.name, Method: zip.Deflate})
		if err != nil {
			t.Fatal("CreateHeader", err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal("Write", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal("Close", err)
	}
	return buf.Bytes()
}

func TestGzipSuffixRealEntryPreferred(t *testing.T) {
	t.Parallel()
	hdl := ZipHandler{
		indexname:   "index.html",
		supportgzip: true,
	}
	if err := hdl.initialize_memory([][]byte{makeGzipSuffixZip(t)}); err != nil {
		t.Fatal("initialize", err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/data.txt.gz", bytes.NewBuffer([]byte{}))
	req.Header.Add("Accept-Encoding", "identity")
	got := httptest.NewRecorder()
	hdl.ServeHTTP(got, req)
	if got.Code != http.StatusOK {
		t.Fatal("status", got.Code)
	}
	if body := got.Body.String(); body != "real gzip entry content" {
		t.Error("body", body)
	}
	if bytes.HasPrefix(got.Body.Bytes(), []byte{0x1f, 0x8b}) {
		t.Error("body is synthesized gzip")
	}
}

func TestGzipSuffixConditional(t *testing.T) {
	t.Parallel()
	hdl := ZipHandler{
		indexname:   "index.html",
		supportgzip: true,
	}
	if err := hdl.initialize_memory([][]byte{testzip}); err != nil {
		t.Fatal("initialize", err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/4kb.txt.gz", bytes.NewBuffer([]byte{}))
	got := httptest.NewRecorder()
	hdl.ServeHTTP(got, req)
	if got.Code != http.StatusOK {
		t.Fatal("status", got.Code)
	}
	etag := got.Result().Header.Get("ETag")
	if !strings.HasPrefix(etag, `W/"`) || !strings.HasSuffix(etag, `"`) {
		t.Fatalf("etag is not a quoted weak etag: %q", etag)
	}
	lastmod := got.Result().Header.Get("Last-Modified")
	if lastmod == "" {
		t.Fatal("missing Last-Modified")
	}

	tdata := []struct {
		name   string
		header string
		value  string
	}{
		{"if-none-match", "If-None-Match", etag},
		{"if-modified-since", "If-Modified-Since", lastmod},
	}
	for _, tt := range tdata {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/4kb.txt.gz", bytes.NewBuffer([]byte{}))
			req.Header.Set(tt.header, tt.value)
			got := httptest.NewRecorder()
			hdl.ServeHTTP(got, req)
			if got.Code != http.StatusNotModified {
				t.Error("status", got.Code)
			}
			if got.Body.Len() != 0 {
				t.Error("unexpected body", got.Body.String())
			}
		})
	}
}

func TestGzipSuffixContentLengthAndHeaders(t *testing.T) {
	t.Parallel()
	hdl := ZipHandler{
		indexname:   "index.html",
		supportgzip: true,
		headers:     map[string]string{"X-Test": "ok"},
	}
	if err := hdl.initialize_memory([][]byte{testzip}); err != nil {
		t.Fatal("initialize", err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/4kb.txt.gz", bytes.NewBuffer([]byte{}))
	got := httptest.NewRecorder()
	hdl.ServeHTTP(got, req)
	if got.Code != http.StatusOK {
		t.Fatal("status", got.Code)
	}
	if cl := got.Result().Header.Get("Content-Length"); cl != strconv.Itoa(got.Body.Len()) {
		t.Error("content-length", cl, "body", got.Body.Len())
	}
	if hdr := got.Result().Header.Get("X-Test"); hdr != "ok" {
		t.Error("X-Test", hdr)
	}
}

func TestHandleGzNotApplicableAndMissingIndex(t *testing.T) {
	t.Parallel()
	h := ZipHandler{
		supportgzip: true,
		snap: newZipSnapshot(nil, map[string]map[uint16]int{
			"only-store.txt": {zip.Store: 0},
			"bad":            {zip.Deflate: 99},
		}),
	}
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/x", bytes.NewBuffer([]byte{}))
	status := http.StatusOK
	snap := currentSnapshot(&h)
	if h.handle_gz(httptest.NewRecorder(), req, snap, "plain.txt", &status) {
		t.Error("plain.txt must not be handled")
	}
	if h.handle_gz(httptest.NewRecorder(), req, snap, "only-store.txt.gz", &status) {
		t.Error("store entry must not be handled")
	}
	w := httptest.NewRecorder()
	if !h.handle_gz(w, req, snap, "bad.gz", &status) {
		t.Error("bad.gz must be handled")
	}
	if status != http.StatusInternalServerError {
		t.Error("status", status)
	}
}

func TestWebServerGzipSupportFlag(t *testing.T) {
	t.Parallel()
	tdata := []struct {
		name        string
		args        []string
		wantsupport bool
	}{
		{"default", nil, true},
		{"support-gz", []string{"--support-gz"}, true},
		{"no-support-gz", []string{"--no-support-gz"}, false},
	}
	for _, tt := range tdata {
		t.Run(tt.name, func(t *testing.T) {
			var cmd WebServer
			p := flags.NewParser(&cmd, flags.Default)
			if _, err := p.ParseArgs(tt.args); err != nil {
				t.Fatal("ParseArgs", err)
			}
			if got := cmd.gzipSupport(); got != tt.wantsupport {
				t.Error("gzipSupport", got)
			}
		})
	}
}

func TestWebServerGzipSupportFlagBehavior(t *testing.T) {
	archive := prepare_testzip(t)
	tdata := []struct {
		name       string
		args       []string
		wantStatus int
	}{
		{"default", nil, http.StatusOK},
		{"support-gz", []string{"--support-gz"}, http.StatusOK},
		{"no-support-gz", []string{"--no-support-gz"}, http.StatusNotFound},
	}
	for _, tt := range tdata {
		t.Run(tt.name, func(t *testing.T) {
			setWebServerArchive(t, archive)
			sigs := injectSignals(t)
			var cmd WebServer
			p := flags.NewParser(&cmd, flags.Default)
			if _, err := p.ParseArgs(tt.args); err != nil {
				t.Fatal("ParseArgs", err)
			}
			addr, done := startWebServer(t, &cmd)
			t.Cleanup(func() {
				sigs <- syscall.SIGTERM
				select {
				case err := <-done:
					if err != nil {
						t.Errorf("Execute error: %v", err)
					}
				case <-time.After(5 * time.Second):
					t.Error("Execute did not return after SIGTERM")
				}
			})

			resp, err := http.Get("http://" + addr + "/4kb.txt.gz")
			if err != nil {
				t.Fatalf("GET 4kb.txt.gz: %v", err)
			}
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil {
				t.Fatal("read body", err)
			}
			if resp.StatusCode != tt.wantStatus {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tt.wantStatus)
			}
			if tt.wantStatus != http.StatusOK {
				return
			}
			gzr, err := gzip.NewReader(bytes.NewReader(body))
			if err != nil {
				t.Fatal("gzip.NewReader", err)
			}
			decompressed, err := io.ReadAll(gzr)
			if closeErr := gzr.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				t.Fatal("read gzip body", err)
			}
			if len(decompressed) != 4096 {
				t.Error("decompressed length", len(decompressed))
			}
		})
	}
}

func TestNotModifiedByETag(t *testing.T) {
	t.Parallel()
	hdl := ZipHandler{
		indexname: "index.html",
	}
	if err := hdl.initialize_memory([][]byte{testzip}); err != nil {
		t.Error("initialize", err)
		return
	}
	snap := currentSnapshot(&hdl)
	idx, ok := snap.methodmap["512b.txt"][zip.Store]
	if !ok {
		t.Error("missing entry", "512b.txt")
		return
	}
	fi := snap.getidx(idx)
	if fi == nil {
		t.Error("missing file by index", idx)
		return
	}
	etag := `W/"` + strconv.FormatUint(uint64(fi.CRC32), 16) + `"`
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/512b.txt", bytes.NewBuffer([]byte{}))
	req.Header.Set("If-None-Match", etag)
	got := httptest.NewRecorder()
	hdl.ServeHTTP(got, req)
	if got.Code != http.StatusNotModified {
		t.Error("status", got.Code)
	}
	if body := strings.TrimSpace(got.Body.String()); body != "" {
		t.Error("unexpected body", body)
	}
	if vary := got.Result().Header.Values("Vary"); !hasToken(vary, "Accept-Encoding") {
		t.Error("missing vary", vary)
	}
}

func hasToken(values []string, token string) bool {
	for _, v := range values {
		for _, tok := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(tok), token) {
				return true
			}
		}
	}
	return false
}

func TestNotModifiedByETagVariants(t *testing.T) {
	t.Parallel()
	hdl := ZipHandler{
		indexname: "index.html",
	}
	if err := hdl.initialize_memory([][]byte{testzip}); err != nil {
		t.Fatal("initialize", err)
	}
	snap := currentSnapshot(&hdl)
	idx, ok := snap.methodmap["512b.txt"][zip.Store]
	if !ok {
		t.Fatal("missing entry", "512b.txt")
	}
	fi := snap.getidx(idx)
	if fi == nil {
		t.Fatal("missing file by index", idx)
	}
	etag := `W/"` + strconv.FormatUint(uint64(fi.CRC32), 16) + `"`
	tdata := []struct {
		name   string
		header []string
		status int
	}{
		{"single", []string{etag}, http.StatusNotModified},
		{"multiple values, one matches", []string{`W/"0", ` + etag + `, W/"1"`}, http.StatusNotModified},
		{"multiple header lines", []string{`W/"0"`, etag}, http.StatusNotModified},
		{"star", []string{"*"}, http.StatusNotModified},
		{"none matches", []string{`W/"0", W/"1"`}, http.StatusOK},
	}
	for _, tt := range tdata {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/512b.txt", bytes.NewBuffer(nil))
			for _, v := range tt.header {
				req.Header.Add("If-None-Match", v)
			}
			got := httptest.NewRecorder()
			hdl.ServeHTTP(got, req)
			if got.Code != tt.status {
				t.Error("status", got.Code, tt.status)
			}
		})
	}
}

func TestETagFormat(t *testing.T) {
	t.Parallel()
	hdl := ZipHandler{
		indexname: "index.html",
	}
	if err := hdl.initialize_memory([][]byte{testzip}); err != nil {
		t.Fatal("initialize", err)
	}
	snap := currentSnapshot(&hdl)
	idx, ok := snap.methodmap["512b.txt"][zip.Store]
	if !ok {
		t.Fatal("missing entry", "512b.txt")
	}
	fi := snap.getidx(idx)
	if fi == nil {
		t.Fatal("missing file by index", idx)
	}
	want := `W/"` + strconv.FormatUint(uint64(fi.CRC32), 16) + `"`
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/512b.txt", bytes.NewBuffer(nil))
	got := httptest.NewRecorder()
	hdl.ServeHTTP(got, req)
	if got.Code != http.StatusOK {
		t.Fatal("status", got.Code)
	}
	if etag := got.Result().Header.Get("ETag"); etag != want {
		t.Error("etag", etag, want)
	}
}

func TestVaryAcceptEncoding(t *testing.T) {
	t.Parallel()
	hdl := ZipHandler{
		indexname: "index.html",
	}
	if err := hdl.initialize_memory([][]byte{testzip}); err != nil {
		t.Fatal("initialize", err)
	}
	tdata := []struct {
		name           string
		path           string
		acceptEncoding string
		ifNoneMatch    bool
		status         int
	}{
		{"compressed entry", "4kb.txt", "gzip", false, http.StatusOK},
		{"identity entry", "512b.txt", "", false, http.StatusOK},
		{"deflate entry", "4kb.txt", "deflate", false, http.StatusOK},
		{"not modified", "512b.txt", "", true, http.StatusNotModified},
	}
	for _, tt := range tdata {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/"+tt.path, bytes.NewBuffer(nil))
			if tt.acceptEncoding != "" {
				req.Header.Set("Accept-Encoding", tt.acceptEncoding)
			}
			if tt.ifNoneMatch {
				req.Header.Set("If-None-Match", "*")
			}
			got := httptest.NewRecorder()
			hdl.ServeHTTP(got, req)
			if got.Code != tt.status {
				t.Error("status", got.Code, tt.status)
			}
			if vary := got.Result().Header.Values("Vary"); !hasToken(vary, "Accept-Encoding") {
				t.Error("missing vary", vary)
			}
		})
	}
}

func TestHandlePreInternalErrorByInvalidIndex(t *testing.T) {
	t.Parallel()
	h := ZipHandler{
		snap:    newZipSnapshot(nil, nil),
		headers: map[string]string{},
	}
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/x", bytes.NewBuffer([]byte{}))
	w := httptest.NewRecorder()
	status := http.StatusOK
	_, err := h.handle_pre(w, req, currentSnapshot(&h), map[uint16]int{zip.Store: 0}, zip.Store, "", 0, &status)
	if err == nil {
		t.Error("expected error")
	}
}

func TestInitializeFile(t *testing.T) {
	t.Parallel()
	zipname := prepare_testzip(t)
	h := ZipHandler{}
	if err := h.initialize_file([]string{zipname}); err != nil {
		t.Error("initialize_file", err)
		return
	}
	if len(h.currentMethodmap()) == 0 {
		t.Error("methodmap is empty")
	}
	if err := h.Close(); err != nil {
		t.Error("close", err)
	}
}

func TestReload(t *testing.T) {
	zipname := prepare_testzip(t)
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false
	globalOption.Archive = flags.Filename(zipname)

	cmd := WebServer{
		InMemory: false,
		handler:  ZipHandler{},
	}
	if err := cmd.handler.initialize([]string{zipname}, false); err != nil {
		t.Error("initialize", err)
		return
	}
	defer cmd.handler.Close()
	if err := cmd.Reload(); err != nil {
		t.Error("reload", err)
	}
	if _, ok := cmd.handler.currentMethodmap()[filepath.Base("512b.txt")]; !ok {
		if _, ok2 := cmd.handler.currentMethodmap()["512b.txt"]; !ok2 {
			t.Error("expected 512b.txt after reload")
		}
	}
}

func TestDeflateRawResponse(t *testing.T) {
	t.Parallel()
	hdl := ZipHandler{
		indexname: "index.html",
	}
	if err := hdl.initialize_memory([][]byte{testzip}); err != nil {
		t.Error("initialize", err)
		return
	}
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/4kb.txt", bytes.NewBuffer([]byte{}))
	req.Header.Set("Accept-Encoding", "deflate")
	got := httptest.NewRecorder()
	hdl.ServeHTTP(got, req)
	if got.Code != http.StatusOK {
		t.Error("status", got.Code)
	}
	if enc := got.Result().Header.Get("Content-Encoding"); enc != "deflate" {
		t.Error("content-encoding", enc)
	}
}

func TestZstdFallbackToNormal(t *testing.T) {
	t.Parallel()
	hdl := ZipHandler{
		indexname: "index.html",
	}
	if err := hdl.initialize_memory([][]byte{testzip}); err != nil {
		t.Error("initialize", err)
		return
	}
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/4kb.txt", bytes.NewBuffer([]byte{}))
	req.Header.Set("Accept-Encoding", "zstd")
	got := httptest.NewRecorder()
	hdl.ServeHTTP(got, req)
	if got.Code != http.StatusOK {
		t.Error("status", got.Code)
	}
	if enc := got.Result().Header.Get("Content-Encoding"); enc != "" {
		t.Error("unexpected content-encoding", enc)
	}
	if got.Result().ContentLength != 4096 {
		t.Error("content-length", got.Result().ContentLength)
	}
}

func makeRawEntryZip(t *testing.T, name string, method uint16, content []byte) []byte {
	t.Helper()
	return makeRawZip(t, testRawZipEntry{
		name:    name,
		method:  method,
		content: content,
		crc32:   crc32.ChecksumIEEE(content),
	})
}

type testRawZipEntry struct {
	name     string
	method   uint16
	content  []byte
	crc32    uint32
	modified time.Time
}

func addRawZipEntry(t *testing.T, zw *zip.Writer, e testRawZipEntry) {
	t.Helper()
	fh := &zip.FileHeader{
		Name:               e.name,
		Method:             e.method,
		CRC32:              e.crc32,
		CompressedSize64:   uint64(len(e.content)),
		UncompressedSize64: uint64(len(e.content)),
		Modified:           e.modified,
	}
	fw, err := zw.CreateRaw(fh)
	if err != nil {
		t.Fatal("create raw", err)
	}
	if len(e.content) != 0 {
		if _, err := fw.Write(e.content); err != nil {
			t.Fatal("write raw", err)
		}
	}
}

func makeRawZip(t *testing.T, entries ...testRawZipEntry) []byte {
	t.Helper()
	buf := &bytes.Buffer{}
	zw := zip.NewWriter(buf)
	for _, e := range entries {
		addRawZipEntry(t, zw, e)
	}
	if err := zw.Close(); err != nil {
		t.Fatal("close zip", err)
	}
	return buf.Bytes()
}

func addCompressedZipEntry(t *testing.T, zw *zip.Writer, name string, method uint16, content []byte, modified time.Time) {
	t.Helper()
	fw, err := zw.CreateHeader(&zip.FileHeader{
		Name:     name,
		Method:   method,
		Modified: modified,
	})
	if err != nil {
		t.Fatal("create header", err)
	}
	if _, err := fw.Write(content); err != nil {
		t.Fatal("write content", err)
	}
}

// makeMultiMethodZip builds one archive holding the same content as several
// compressed methods so that Accept-Encoding can select any of them.
func makeMultiMethodZip(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	buf := &bytes.Buffer{}
	zw := zip.NewWriter(buf)
	MakeZstdWriter(zw, -1)
	MakeBrotliWriter(zw, -1)
	for _, method := range []uint16{zip.Deflate, Zstd, Brotli} {
		addCompressedZipEntry(t, zw, name, method, content, time.Time{})
	}
	if err := zw.Close(); err != nil {
		t.Fatal("close zip", err)
	}
	return buf.Bytes()
}

func TestServeHTTPUnsupportedMethodReturns500(t *testing.T) {
	t.Parallel()
	archive := makeRawEntryZip(t, "unsupported.lzma", Lzma, []byte("not decodable"))
	hdl := ZipHandler{
		indexname: "index.html",
	}
	if err := hdl.initialize_memory([][]byte{archive}); err != nil {
		t.Fatal("initialize", err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/unsupported.lzma", bytes.NewBuffer(nil))
	req.Header.Set("Accept-Encoding", "gzip")
	got := httptest.NewRecorder()
	hdl.ServeHTTP(got, req)
	if got.Code != http.StatusInternalServerError {
		t.Error("status", got.Code)
	}
	if v := got.Result().Header.Get("Content-Length"); v != "" {
		t.Error("unexpected content-length", v)
	}
	if v := got.Result().Header.Get("Content-Encoding"); v != "" {
		t.Error("unexpected content-encoding", v)
	}
}

func TestServeHTTPRawReadFailureReturns500(t *testing.T) {
	t.Parallel()
	archive := makeRawEntryZip(t, "broken.zst", Zstd, []byte("raw zstd data"))
	// Break the local file header signature so OpenRaw fails while the
	// central directory (used for the methodmap) stays intact.
	archive[0] = 'X'
	hdl := ZipHandler{
		indexname: "index.html",
	}
	if err := hdl.initialize_memory([][]byte{archive}); err != nil {
		t.Fatal("initialize", err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/broken.zst", bytes.NewBuffer(nil))
	req.Header.Set("Accept-Encoding", "zstd")
	got := httptest.NewRecorder()
	hdl.ServeHTTP(got, req)
	if got.Code != http.StatusInternalServerError {
		t.Error("status", got.Code)
	}
	if v := got.Result().Header.Get("Content-Length"); v != "" {
		t.Error("unexpected content-length", v)
	}
	if v := got.Result().Header.Get("Content-Encoding"); v != "" {
		t.Error("unexpected content-encoding", v)
	}
}

func makeZstdEntryZip(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	tw := &testZipWriter{}
	MakeZstdWriter(tw, -1)
	if tw.comp == nil {
		t.Fatal("compressor not registered")
	}
	buf := &bytes.Buffer{}
	zw := zip.NewWriter(buf)
	zw.RegisterCompressor(Zstd, tw.comp)
	fw, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: Zstd})
	if err != nil {
		t.Fatal("create header", err)
	}
	if _, err := fw.Write(content); err != nil {
		t.Fatal("write header", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal("close writer", err)
	}
	return buf.Bytes()
}

func TestServeHTTPZstdEntry(t *testing.T) {
	t.Parallel()
	content := bytes.Repeat([]byte("hello zstd entry\n"), 64)
	archive := makeZstdEntryZip(t, "hello.txt", content)
	tests := []struct {
		name     string
		accept   string
		encoding string
		body     []byte
	}{
		{name: "raw for accepting client", accept: "zstd", encoding: "zstd"},
		{name: "decompressed for other client", accept: "gzip", encoding: "", body: content},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			hdl := ZipHandler{
				indexname: "index.html",
			}
			if err := hdl.initialize_memory([][]byte{archive}); err != nil {
				t.Fatal("initialize", err)
			}
			req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/hello.txt", bytes.NewBuffer(nil))
			req.Header.Set("Accept-Encoding", tc.accept)
			got := httptest.NewRecorder()
			hdl.ServeHTTP(got, req)
			if got.Code != http.StatusOK {
				t.Error("status", got.Code)
			}
			if v := got.Result().Header.Get("Content-Encoding"); v != tc.encoding {
				t.Error("content-encoding", v)
			}
			if tc.body != nil && !bytes.Equal(got.Body.Bytes(), tc.body) {
				t.Error("body mismatch")
			}
		})
	}
}

func TestServeHTTPNotFoundByEmptyMethodMap(t *testing.T) {
	t.Parallel()
	hdl := ZipHandler{
		indexname: "index.html",
		snap: newZipSnapshot(nil, map[string]map[uint16]int{
			"broken.txt": {},
		}),
	}
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/broken.txt", bytes.NewBuffer([]byte{}))
	got := httptest.NewRecorder()
	hdl.ServeHTTP(got, req)
	if got.Code != http.StatusNotFound {
		t.Error("status", got.Code)
	}
	if !strings.Contains(got.Body.String(), "not found") {
		t.Error("body", got.Body.String())
	}
}

func TestInitializeInMemory(t *testing.T) {
	t.Parallel()
	zipname := prepare_testzip(t)
	h := ZipHandler{}
	if err := h.initialize([]string{zipname}, true); err != nil {
		t.Error("initialize in-memory", err)
		return
	}
	if len(h.currentMethodmap()) == 0 {
		t.Error("empty methodmap")
	}
}

func TestInitializeInMemoryMissingFile(t *testing.T) {
	t.Parallel()
	h := ZipHandler{}
	if err := h.initialize([]string{"/no/such/archive.zip"}, true); err == nil {
		t.Error("expected error for a missing archive")
	}
}

func TestReadArchiveBytesErrors(t *testing.T) {
	t.Parallel()
	if _, err := readArchiveBytes("/no/such/archive.zip", 0); err == nil {
		t.Error("expected error for a missing archive")
	}
	path := writeTempArchive(t, []byte("zip"))
	if _, err := readArchiveBytes(path, -1); err == nil {
		t.Error("expected error for a negative offset")
	}
}

func TestReadMemoryArchiveErrors(t *testing.T) {
	t.Parallel()
	if _, err := readMemoryArchive("/no/such/archive.zip"); err == nil {
		t.Error("expected error for a missing archive")
	}
	if _, err := readMemoryArchive(writeTempArchive(t, []byte("not a zip"))); err == nil {
		t.Error("expected error for an invalid archive")
	}
	broken := buildRawZip(t, []rawZipEntry{{name: "a.txt", content: []byte("a")}}, nil)
	copy(broken[0:4], []byte{0, 0, 0, 0})
	if _, err := readMemoryArchive(writeTempArchive(t, broken)); err == nil {
		t.Error("expected error for a broken local header")
	}
}

func initTestHandler(t *testing.T, path string, inmemory bool) *ZipHandler {
	t.Helper()
	h := &ZipHandler{indexname: "index.html"}
	if err := h.initialize([]string{path}, inmemory); err != nil {
		t.Fatal("initialize", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return h
}

func assertEntryServed(t *testing.T, h *ZipHandler, name string, want []byte) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/"+name, bytes.NewBuffer(nil))
	got := httptest.NewRecorder()
	h.ServeHTTP(got, req)
	if got.Code != http.StatusOK {
		t.Errorf("GET %s status = %d, want 200", name, got.Code)
	}
	if !bytes.Equal(got.Body.Bytes(), want) {
		t.Errorf("GET %s body = %q, want %q", name, got.Body.Bytes(), want)
	}
}

func TestInMemoryServeSmallZip(t *testing.T) {
	t.Parallel()
	data := buildStoredZip(t, "", rawZipEntry{name: "a.txt", content: []byte("hi")})
	if len(data) >= 512 {
		t.Fatalf("test zip size = %d, want < 512", len(data))
	}
	h := initTestHandler(t, writeTempArchive(t, data), true)
	assertEntryServed(t, h, "a.txt", []byte("hi"))
}

func TestInMemoryServeMaxCommentZip(t *testing.T) {
	t.Parallel()
	data := buildStoredZip(t, strings.Repeat("c", 65535), rawZipEntry{name: "hello.txt", content: []byte("hello")})
	h := initTestHandler(t, writeTempArchive(t, data), true)
	assertEntryServed(t, h, "hello.txt", []byte("hello"))
}

func TestInMemoryServePrefixedZip(t *testing.T) {
	t.Parallel()
	zipBytes := buildStoredZip(t, "",
		rawZipEntry{name: "a.txt", content: []byte("alpha")},
		rawZipEntry{name: "b.txt", content: []byte("beta")},
	)
	prefix := bytes.Repeat([]byte("MZ-executable-prefix-"), 256)
	path := writeTempArchive(t, append(append([]byte{}, prefix...), zipBytes...))
	h := initTestHandler(t, path, true)
	assertEntryServed(t, h, "a.txt", []byte("alpha"))
	assertEntryServed(t, h, "b.txt", []byte("beta"))
}

func TestInMemoryServeLocalExtraDiffersFromCentral(t *testing.T) {
	t.Parallel()
	shortExtra := []byte{0xca, 0xfe, 0x02, 0x00, 0x09, 0x09}
	longExtra := []byte{0xca, 0xfe, 0x08, 0x00, 1, 2, 3, 4, 5, 6, 7, 8}
	cases := []struct {
		name         string
		localExtra   []byte
		centralExtra []byte
	}{
		{name: "local longer than central", localExtra: longExtra, centralExtra: shortExtra},
		{name: "local shorter than central", localExtra: shortExtra, centralExtra: longExtra},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data := buildRawZip(t, []rawZipEntry{{
				name:         "hello.txt",
				content:      []byte("hello"),
				localExtra:   tc.localExtra,
				centralExtra: tc.centralExtra,
			}}, nil)
			h := initTestHandler(t, writeTempArchive(t, data), true)
			assertEntryServed(t, h, "hello.txt", []byte("hello"))
		})
	}
}

func TestInMemoryServeEmptyZip(t *testing.T) {
	t.Parallel()
	data := buildStoredZip(t, "")
	path := writeTempArchive(t, data)
	for _, inmemory := range []bool{false, true} {
		name := "file"
		if inmemory {
			name = "memory"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := initTestHandler(t, path, inmemory)
			if len(h.currentMethodmap()) != 0 {
				t.Errorf("methodmap length = %d, want 0", len(h.currentMethodmap()))
			}
		})
	}
}

func TestInMemoryEmptyPrefixedZip(t *testing.T) {
	t.Parallel()
	zipBytes := buildStoredZip(t, "")
	if len(zipBytes) != 22 {
		t.Fatalf("empty zip length = %d, want 22", len(zipBytes))
	}
	prefix := bytes.Repeat([]byte("MZ-executable-prefix-"), 256)
	path := writeTempArchive(t, append(append([]byte{}, prefix...), zipBytes...))
	buf, err := readMemoryArchive(path)
	if err != nil {
		t.Fatal("readMemoryArchive", err)
	}
	if len(buf) > len(zipBytes) {
		t.Errorf("in-memory bytes = %d, want <= %d", len(buf), len(zipBytes))
	}
	zf, err := NewZipFileBytes(buf)
	if err != nil {
		t.Fatal("NewZipFileBytes", err)
	}
	if zf.Files() != 0 {
		t.Errorf("files = %d, want 0", zf.Files())
	}
	for _, inmemory := range []bool{false, true} {
		name := "file"
		if inmemory {
			name = "memory"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := initTestHandler(t, path, inmemory)
			if len(h.currentMethodmap()) != 0 {
				t.Errorf("methodmap length = %d, want 0", len(h.currentMethodmap()))
			}
		})
	}
}

func TestInMemoryServeCentralDirectoryOrder(t *testing.T) {
	t.Parallel()
	entries := []rawZipEntry{
		{name: "first.txt", content: []byte("first")},
		{name: "second.txt", content: []byte("second")},
	}
	zipBytes := buildRawZip(t, entries, []int{1, 0})
	prefix := bytes.Repeat([]byte("prefix"), 128)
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
			h := initTestHandler(t, path, true)
			assertEntryServed(t, h, "first.txt", []byte("first"))
			assertEntryServed(t, h, "second.txt", []byte("second"))
		})
	}
}

func TestInMemoryServeZip64(t *testing.T) {
	t.Parallel()
	const entryCount = 65536
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for i := 0; i < entryCount; i++ {
		fw, err := zw.CreateHeader(&zip.FileHeader{
			Name:   "f" + strconv.Itoa(i) + ".txt",
			Method: zip.Store,
		})
		if err != nil {
			t.Fatal("CreateHeader", err)
		}
		if i == entryCount-1 {
			if _, err := fw.Write([]byte("last")); err != nil {
				t.Fatal("write last entry", err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal("close zip", err)
	}
	h := initTestHandler(t, writeTempArchive(t, buf.Bytes()), true)
	if len(h.currentMethodmap()) != entryCount {
		t.Errorf("methodmap length = %d, want %d", len(h.currentMethodmap()), entryCount)
	}
	assertEntryServed(t, h, "f65535.txt", []byte("last"))
}

func TestReloadError(t *testing.T) {
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false
	globalOption.Archive = flags.Filename("/not/found/archive.zip")

	cmd := WebServer{handler: ZipHandler{}}
	if err := cmd.Reload(); err == nil {
		t.Error("expected reload error")
	}
}

func TestDoListen(t *testing.T) {
	t.Parallel()
	ln, err := do_listen("tcp:127.0.0.1:0")
	if err != nil {
		t.Error("tcp listen", err)
		return
	}
	defer ln.Close()
	if _, err = url.Parse("http://" + ln.Addr().String()); err != nil {
		t.Error("invalid addr", err)
	}
}

func TestDoListenDefaultAndInvalid(t *testing.T) {
	t.Parallel()

	ln, err := do_listen("127.0.0.1:0")
	if err != nil {
		t.Error("default tcp listen", err)
		return
	}
	_ = ln.Close()

	if _, err = do_listen("bad://addr"); err == nil {
		t.Error("expected invalid listen error")
	}
}

func TestDoListenMissingAddress(t *testing.T) {
	t.Parallel()
	for _, spec := range []string{"unix", "unix:", "tcp", "tcp:", "tcp4", "tcp4:", "tcp6", "tcp6:"} {
		t.Run(spec, func(t *testing.T) {
			ln, err := do_listen(spec)
			if err == nil {
				ln.Close()
				t.Error("expected error for missing address")
			}
		})
	}
}

func TestMultipleArchiveInitializeAndServe(t *testing.T) {
	t.Parallel()
	td := t.TempDir()
	customZip := filepath.Join(td, "custom.zip")
	err := createSimpleZip(customZip, "custom.txt", []byte("from-custom"))
	if err != nil {
		t.Error("create custom zip", err)
		return
	}

	baseZip := prepare_testzip(t)
	h := ZipHandler{indexname: "index.html"}
	if err = h.initialize_file([]string{baseZip, customZip}); err != nil {
		t.Error("initialize_file", err)
		return
	}
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/custom.txt", bytes.NewBuffer([]byte{}))
	got := httptest.NewRecorder()
	h.ServeHTTP(got, req)
	if got.Code != http.StatusOK {
		t.Error("status", got.Code)
	}
	if !strings.Contains(got.Body.String(), "from-custom") {
		t.Error("body", got.Body.String())
	}
}

func TestServeHTTPRejectsEntryWithDifferentCRC(t *testing.T) {
	t.Parallel()
	firstContent := []byte("from-first")
	first := makeRawZip(t, testRawZipEntry{
		name:    "page.txt",
		method:  zip.Store,
		content: firstContent,
		crc32:   crc32.ChecksumIEEE(firstContent),
	})
	second := makeMultiMethodZip(t, "page.txt", []byte("from-second"))
	hdl := ZipHandler{indexname: "index.html"}
	if err := hdl.initialize_memory([][]byte{first, second}); err != nil {
		t.Fatal("initialize", err)
	}
	wantETag := `W/"` + strconv.FormatUint(uint64(crc32.ChecksumIEEE(firstContent)), 16) + `"`
	for _, enc := range []string{"", "gzip", "deflate", "br", "zstd", "identity", "gzip, br, zstd"} {
		t.Run("accept="+enc, func(t *testing.T) {
			for i := 0; i < 8; i++ {
				req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/page.txt", nil)
				if enc != "" {
					req.Header.Set("Accept-Encoding", enc)
				}
				got := httptest.NewRecorder()
				hdl.ServeHTTP(got, req)
				if got.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200", got.Code)
				}
				if body := got.Body.String(); body != "from-first" {
					t.Fatalf("body = %q, want from-first", body)
				}
				if ce := got.Result().Header.Get("Content-Encoding"); ce != "" {
					t.Fatalf("content-encoding = %q, want empty", ce)
				}
				if etag := got.Result().Header.Get("ETag"); etag != wantETag {
					t.Fatalf("etag = %q, want %q", etag, wantETag)
				}
			}
		})
	}
}

func TestServeHTTPRejectsEntryWithDifferentCRCZero(t *testing.T) {
	t.Parallel()
	firstContent := []byte("from-first")
	tests := []struct {
		name     string
		first    testRawZipEntry
		second   []byte
		wantBody string
		wantETag string
	}{
		{
			name: "reference nonzero, later entry zero",
			first: testRawZipEntry{
				name:    "page.txt",
				method:  zip.Store,
				content: firstContent,
				crc32:   crc32.ChecksumIEEE(firstContent),
			},
			second: makeRawZip(t, testRawZipEntry{
				name:    "page.txt",
				method:  Brotli,
				content: []byte("raw-brotli"),
				crc32:   0,
			}),
			wantBody: "from-first",
			wantETag: `W/"` + strconv.FormatUint(uint64(crc32.ChecksumIEEE(firstContent)), 16) + `"`,
		},
		{
			name: "reference zero, later entry nonzero",
			first: testRawZipEntry{
				name:   "page.txt",
				method: zip.Store,
				crc32:  0,
			},
			second:   makeMultiMethodZip(t, "page.txt", []byte("from-second")),
			wantBody: "",
			wantETag: `W/"0"`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hdl := ZipHandler{indexname: "index.html"}
			if err := hdl.initialize_memory([][]byte{makeRawZip(t, tc.first), tc.second}); err != nil {
				t.Fatal("initialize", err)
			}
			for _, enc := range []string{"", "gzip", "deflate", "br", "zstd"} {
				for i := 0; i < 8; i++ {
					req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/page.txt", nil)
					if enc != "" {
						req.Header.Set("Accept-Encoding", enc)
					}
					got := httptest.NewRecorder()
					hdl.ServeHTTP(got, req)
					if got.Code != http.StatusOK {
						t.Fatalf("accept=%q status = %d, want 200", enc, got.Code)
					}
					if body := got.Body.String(); body != tc.wantBody {
						t.Fatalf("accept=%q body = %q, want %q", enc, body, tc.wantBody)
					}
					if ce := got.Result().Header.Get("Content-Encoding"); ce != "" {
						t.Fatalf("accept=%q content-encoding = %q, want empty", enc, ce)
					}
					if etag := got.Result().Header.Get("ETag"); etag != tc.wantETag {
						t.Fatalf("accept=%q etag = %q, want %q", enc, etag, tc.wantETag)
					}
				}
			}
		})
	}
}

func TestPickRepresentative(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		methods []uint16
		want    uint16
		ok      bool
	}{
		{"empty", nil, 0, false},
		{"store before deflate", []uint16{zip.Deflate, zip.Store}, zip.Store, true},
		{"deflate before brotli", []uint16{Brotli, zip.Deflate}, zip.Deflate, true},
		{"brotli before zstd", []uint16{Zstd, Brotli}, Brotli, true},
		{"zstd before unsupported", []uint16{Lzma, Zstd}, Zstd, true},
		{"unsupported sorted", []uint16{Xz, Lzma, Bzip2}, Bzip2, true},
		{"lzma only", []uint16{Lzma}, Lzma, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			filemap := make(map[uint16]int, len(tc.methods))
			for _, m := range tc.methods {
				filemap[m] = 0
			}
			got, ok := pickRepresentative(filemap)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("pickRepresentative = (%d, %v), want (%d, %v)", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestServeHTTPDecompressedResponseUsesFixedRepresentativeEntry(t *testing.T) {
	t.Parallel()
	// Four bytes whose CRC32 is zero, so the second entry shares the
	// representative's CRC32 without sharing its content.
	crcZero := []byte{0x9d, 0x0a, 0xd9, 0x6d}
	if crc32.ChecksumIEEE(crcZero) != 0 {
		t.Fatal("test data CRC32 is not zero")
	}
	t0 := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	t1 := t0.Add(24 * time.Hour)
	first := makeRawZip(t, testRawZipEntry{
		name:     "page.txt",
		method:   zip.Store,
		crc32:    0,
		modified: t0,
	})
	buf := &bytes.Buffer{}
	zw := zip.NewWriter(buf)
	MakeZstdWriter(zw, -1)
	addCompressedZipEntry(t, zw, "page.txt", Zstd, crcZero, t1)
	if err := zw.Close(); err != nil {
		t.Fatal("close zip", err)
	}
	hdl := ZipHandler{indexname: "index.html"}
	if err := hdl.initialize_memory([][]byte{first, buf.Bytes()}); err != nil {
		t.Fatal("initialize", err)
	}
	for i := 0; i < 32; i++ {
		req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/page.txt", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		got := httptest.NewRecorder()
		hdl.ServeHTTP(got, req)
		if got.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", got.Code)
		}
		if etag := got.Result().Header.Get("ETag"); etag != `W/"0"` {
			t.Fatalf("etag = %q, want W/\"0\"", etag)
		}
		if cl := got.Result().Header.Get("Content-Length"); cl != "0" {
			t.Fatalf("content-length = %q, want 0", cl)
		}
		if body := got.Body.Bytes(); len(body) != 0 {
			t.Fatalf("body = %q, want empty", body)
		}
	}
}

func TestServeHTTPDecompressesSupportedMethodOverUnsupported(t *testing.T) {
	t.Parallel()
	content := []byte("hello")
	buf := &bytes.Buffer{}
	zw := zip.NewWriter(buf)
	MakeBrotliWriter(zw, -1)
	addRawZipEntry(t, zw, testRawZipEntry{
		name:    "page.txt",
		method:  Lzma,
		content: content,
		crc32:   crc32.ChecksumIEEE(content),
	})
	addCompressedZipEntry(t, zw, "page.txt", Brotli, content, time.Time{})
	if err := zw.Close(); err != nil {
		t.Fatal("close zip", err)
	}
	hdl := ZipHandler{indexname: "index.html"}
	if err := hdl.initialize_memory([][]byte{buf.Bytes()}); err != nil {
		t.Fatal("initialize", err)
	}
	for _, accept := range []string{"", "gzip", "zstd"} {
		for i := 0; i < 32; i++ {
			req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/page.txt", nil)
			if accept != "" {
				req.Header.Set("Accept-Encoding", accept)
			}
			got := httptest.NewRecorder()
			hdl.ServeHTTP(got, req)
			if got.Code != http.StatusOK {
				t.Fatalf("accept=%q status = %d, want 200", accept, got.Code)
			}
			if ce := got.Result().Header.Get("Content-Encoding"); ce != "" {
				t.Fatalf("accept=%q content-encoding = %q, want empty", accept, ce)
			}
			if cl := got.Result().Header.Get("Content-Length"); cl != strconv.Itoa(len(content)) {
				t.Fatalf("accept=%q content-length = %q, want %d", accept, cl, len(content))
			}
			if body := got.Body.Bytes(); !bytes.Equal(body, content) {
				t.Fatalf("accept=%q body = %q, want %q", accept, body, content)
			}
		}
	}
}

func TestServeHTTPConditionalUsesRepresentativeEntry(t *testing.T) {
	t.Parallel()
	content := []byte("hello")
	tOld := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	tNew := tOld.Add(24 * time.Hour)
	buf := &bytes.Buffer{}
	zw := zip.NewWriter(buf)
	// The Deflate entry is older and listed first; the representative is the
	// Store entry, whose newer modification time decides the conditional GET.
	addCompressedZipEntry(t, zw, "page.txt", zip.Deflate, content, tOld)
	addCompressedZipEntry(t, zw, "page.txt", zip.Store, content, tNew)
	if err := zw.Close(); err != nil {
		t.Fatal("close zip", err)
	}
	hdl := ZipHandler{indexname: "index.html"}
	if err := hdl.initialize_memory([][]byte{buf.Bytes()}); err != nil {
		t.Fatal("initialize", err)
	}
	wantETag := `W/"` + strconv.FormatUint(uint64(crc32.ChecksumIEEE(content)), 16) + `"`
	for i := 0; i < 32; i++ {
		req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/page.txt", nil)
		req.Header.Set("If-Modified-Since", tOld.Format(http.TimeFormat))
		got := httptest.NewRecorder()
		hdl.ServeHTTP(got, req)
		if got.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", got.Code)
		}
		if body := got.Body.Bytes(); !bytes.Equal(body, content) {
			t.Fatalf("body = %q, want %q", body, content)
		}
		if etag := got.Result().Header.Get("ETag"); etag != wantETag {
			t.Fatalf("etag = %q, want %q", etag, wantETag)
		}
		if cl := got.Result().Header.Get("Content-Length"); cl != strconv.Itoa(len(content)) {
			t.Fatalf("content-length = %q, want %d", cl, len(content))
		}
	}
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/page.txt", nil)
	req.Header.Set("If-None-Match", wantETag)
	got := httptest.NewRecorder()
	hdl.ServeHTTP(got, req)
	if got.Code != http.StatusNotModified {
		t.Fatalf("etag match status = %d, want 304", got.Code)
	}
	if body := got.Body.Bytes(); len(body) != 0 {
		t.Fatalf("etag match body = %q, want empty", body)
	}
	req = httptest.NewRequest(http.MethodGet, "http://dummy.url.com/page.txt", nil)
	req.Header.Set("If-Modified-Since", tNew.Format(http.TimeFormat))
	got = httptest.NewRecorder()
	hdl.ServeHTTP(got, req)
	if got.Code != http.StatusNotModified {
		t.Fatalf("modified-since match status = %d, want 304", got.Code)
	}
	if body := got.Body.Bytes(); len(body) != 0 {
		t.Fatalf("modified-since match body = %q, want empty", body)
	}
}

func TestWebServerExecuteInitializeError(t *testing.T) {
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false
	globalOption.Archive = flags.Filename("/not/found/archive.zip")

	cmd := WebServer{Listen: "127.0.0.1:0"}
	if err := cmd.Execute(nil); err == nil {
		t.Error("expected initialize error")
	}
}

func TestWebServerExecuteInvalidHeader(t *testing.T) {
	zipname := prepare_testzip(t)
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false
	globalOption.Archive = flags.Filename(zipname)

	cmd := WebServer{Listen: "127.0.0.1:0", Headers: []string{"invalid-header"}}
	err := cmd.Execute(nil)
	if err == nil {
		t.Error("expected invalid header error")
		return
	}
	if !strings.Contains(err.Error(), "invalid header") {
		t.Error("unexpected error", err)
	}
}

func TestWebServerExecuteOpenTelemetryFallback(t *testing.T) {
	zipname := prepare_testzip(t)
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false
	globalOption.Archive = flags.Filename(zipname)

	// Hold the address so Execute's own do_listen call fails, letting us
	// observe the OpenTelemetry init/fallback and signal-handler setup that
	// run just before it without ever entering the blocking Serve loop.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal("reserve address", err)
	}
	defer ln.Close()

	cmd := WebServer{Listen: ln.Addr().String(), OpenTelemetry: true}
	err = cmd.Execute(nil)
	if err == nil {
		t.Error("expected listen error because address is already in use")
	}
}

func TestShutdown(t *testing.T) {
	t.Parallel()
	cmd := &WebServer{}
	err := cmd.Shutdown(context.Background())
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		t.Error("shutdown", err)
	}
}

func TestWebServerShutdownTimeout(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		writeTimeout time.Duration
		want         time.Duration
	}{
		{name: "default when write-timeout is zero", writeTimeout: 0, want: 30 * time.Second},
		{name: "default when write-timeout is negative", writeTimeout: -time.Second, want: 30 * time.Second},
		{name: "follows write-timeout", writeTimeout: 5 * time.Second, want: 5 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cmd := &WebServer{WriteTimeout: tt.writeTimeout}
			if got := cmd.shutdownTimeout(); got != tt.want {
				t.Errorf("shutdownTimeout() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestShutdownAbortsBlockedResponseAtTimeout(t *testing.T) {
	t.Parallel()
	const timeout = 100 * time.Millisecond
	entered := make(chan struct{})
	release := make(chan struct{})
	handlerDone := make(chan struct{})
	var once sync.Once
	releaseHandler := func() { once.Do(func() { close(release) }) }
	defer releaseHandler()

	cmd := &WebServer{WriteTimeout: timeout}
	cmd.server = http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(handlerDone)
		close(entered)
		<-release
	})}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal("listen", err)
	}
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- cmd.server.Serve(ln)
	}()

	getErr := make(chan error, 1)
	go func() {
		resp, err := http.Get("http://" + ln.Addr().String() + "/")
		if err == nil {
			resp.Body.Close()
		}
		getErr <- err
	}()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not start")
	}

	start := time.Now()
	err = cmd.Shutdown(context.Background())
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Shutdown error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed < timeout/2 {
		t.Errorf("Shutdown returned after %v, before the %v timeout", elapsed, timeout)
	}

	select {
	case err := <-getErr:
		if err == nil {
			t.Error("expected the blocked request to be aborted, got a response")
		}
	case <-time.After(5 * time.Second):
		t.Error("blocked request did not finish after Shutdown closed connections")
	}

	releaseHandler()
	select {
	case <-handlerDone:
	case <-time.After(time.Second):
		t.Error("handler did not finish")
	}
	select {
	case <-serveDone:
	case <-time.After(time.Second):
		t.Error("Serve did not return")
	}
}

// bigZipSize is large enough that a client that stops reading blocks the
// handler in the middle of the response body.
const bigZipSize = 8 << 20

func TestWebServerShutdownWaitsForInFlightResponse(t *testing.T) {
	setWebServerArchive(t, prepareBigZip(t, "big.bin", bigZipSize))
	sigs := injectSignals(t)
	cmd := &WebServer{WriteTimeout: 10 * time.Second}
	addr, done := startWebServer(t, cmd)

	resp, conn := startBlockedResponse(t, addr, "/big.bin")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if resp.ContentLength != bigZipSize {
		t.Fatalf("Content-Length = %d, want %d", resp.ContentLength, bigZipSize)
	}

	sigs <- syscall.SIGTERM
	waitListenerClosed(t, addr)
	select {
	case err := <-done:
		t.Fatalf("Execute returned while the response was still in flight: %v", err)
	case <-time.After(200 * time.Millisecond):
	}

	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetReadBuffer(1 << 20)
	}
	if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal("set read deadline", err)
	}
	n, err := io.Copy(io.Discard, resp.Body)
	if err != nil {
		t.Fatalf("read response body: %v after %d bytes", err, n)
	}
	if n != bigZipSize {
		t.Fatalf("response body = %d bytes, want %d", n, bigZipSize)
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Execute error: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Execute did not return after the response finished")
	}
}

func TestWebServerShutdownTimeoutCutsResponse(t *testing.T) {
	const writeTimeout = 300 * time.Millisecond
	setWebServerArchive(t, prepareBigZip(t, "big.bin", bigZipSize))
	sigs := injectSignals(t)
	cmd := &WebServer{WriteTimeout: writeTimeout}
	addr, done := startWebServer(t, cmd)

	resp, conn := startBlockedResponse(t, addr, "/big.bin")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	start := time.Now()
	sigs <- syscall.SIGTERM
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Execute error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Execute did not return after the shutdown timeout")
	}
	elapsed := time.Since(start)
	if elapsed < writeTimeout/3 {
		t.Errorf("Execute returned after %v, before the %v shutdown timeout", elapsed, writeTimeout)
	}
	assertResponseCutOff(t, resp, conn)
}

func TestWebServerSecondStopSignalExitsImmediately(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			setWebServerArchive(t, prepareBigZip(t, "big.bin", bigZipSize))
			sigs := injectSignals(t)
			cmd := &WebServer{WriteTimeout: 30 * time.Second}
			addr, done := startWebServer(t, cmd)

			resp, conn := startBlockedResponse(t, addr, "/big.bin")
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200", resp.StatusCode)
			}

			sigs <- sig
			waitListenerClosed(t, addr)
			select {
			case err := <-done:
				t.Fatalf("Execute returned while the response was still in flight: %v", err)
			case <-time.After(100 * time.Millisecond):
			}

			// A SIGHUP during the shutdown wait must be ignored, and the
			// second stop signal ends the process at once.
			sigs <- syscall.SIGHUP
			sigs <- sig
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("Execute error: %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("Execute did not return after the second stop signal")
			}
			assertResponseCutOff(t, resp, conn)
		})
	}
}

func TestWebServerSIGHUPReloadFailureKeepsServing(t *testing.T) {
	archive := prepare_testzip(t)
	setWebServerArchive(t, archive)
	sigs := injectSignals(t)
	cmd := &WebServer{WriteTimeout: 5 * time.Second}
	addr, done := startWebServer(t, cmd)

	// Remove the archive file now that it is open, so Reload fails while the
	// already-open zip keeps serving. The path is set before Execute starts,
	// so no shared option is written while the server is running.
	if err := os.Remove(archive); err != nil {
		t.Fatal("remove archive", err)
	}
	sigs <- syscall.SIGHUP

	// Give the signal loop time to handle SIGHUP and (wrongly) exit, then
	// check both that the server still answers and Execute is still running.
	time.Sleep(100 * time.Millisecond)
	resp, err := http.Get("http://" + addr + "/512b.txt")
	if err != nil {
		t.Fatalf("request after failed SIGHUP reload: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status after failed SIGHUP reload = %d, want 200", resp.StatusCode)
	}
	select {
	case err := <-done:
		t.Fatalf("Execute returned after a failed SIGHUP reload: %v", err)
	default:
	}

	sigs <- syscall.SIGTERM
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Execute error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Execute did not return after SIGTERM")
	}
}

// injectSignals replaces Execute's signal source for the duration of the test.
func injectSignals(t *testing.T) chan os.Signal {
	t.Helper()
	old := signalChannel
	sigs := make(chan os.Signal, 4)
	signalChannel = func() (<-chan os.Signal, func()) {
		return sigs, func() {}
	}
	t.Cleanup(func() { signalChannel = old })
	return sigs
}

// setWebServerArchive points archiveFilename at zipname for the duration of
// the test.
func setWebServerArchive(t *testing.T, zipname string) {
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

// freeListenAddr returns a loopback address that is free at the time of the
// call. Execute binds the address itself, so the port cannot be left to :0.
func freeListenAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal("reserve listen address", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal("release listen address", err)
	}
	return addr
}

// startWebServer runs cmd.Execute on a fresh loopback address and waits until
// it accepts connections. The returned channel receives Execute's error.
func startWebServer(t *testing.T, cmd *WebServer) (string, chan error) {
	t.Helper()
	// Execute registers its handler on http.DefaultServeMux, which panics on
	// a second "/" registration; give each test its own mux.
	oldMux := http.DefaultServeMux
	http.DefaultServeMux = http.NewServeMux()
	t.Cleanup(func() { http.DefaultServeMux = oldMux })
	addr := freeListenAddr(t)
	cmd.Listen = addr
	done := make(chan error, 1)
	go func() {
		done <- cmd.Execute(nil)
	}()
	waitForWebServer(t, addr, done)
	return addr, done
}

func waitForWebServer(t *testing.T, addr string, done <-chan error) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			conn.Close()
			return
		}
		select {
		case err := <-done:
			t.Fatalf("Execute returned before listening: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for Execute to listen on %s", addr)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitListenerClosed waits until the server no longer accepts connections,
// which means Shutdown has started and closed its listener.
func waitListenerClosed(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err != nil {
			return
		}
		conn.Close()
		if time.Now().After(deadline) {
			t.Fatalf("listener on %s was not closed", addr)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// startBlockedResponse requests path and reads only the response headers, so a
// large body stays in flight. The body is much larger than the socket buffers,
// so shrinking the receive buffer is unnecessary and would make draining the
// response slow on some systems.
func startBlockedResponse(t *testing.T, addr, path string) (*http.Response, net.Conn) {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal("dial server", err)
	}
	t.Cleanup(func() { conn.Close() })
	req := "GET " + path + " HTTP/1.1\r\nHost: " + addr + "\r\nConnection: close\r\n\r\n"
	if _, err := conn.Write([]byte(req)); err != nil {
		t.Fatal("write request", err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal("read response headers", err)
	}
	return resp, conn
}

// assertResponseCutOff checks that the server closed the connection before the
// whole declared body could be delivered.
func assertResponseCutOff(t *testing.T, resp *http.Response, conn net.Conn) {
	t.Helper()
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetReadBuffer(1 << 20)
	}
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal("set read deadline", err)
	}
	n, err := io.Copy(io.Discard, resp.Body)
	if err == nil && n == resp.ContentLength {
		t.Errorf("in-flight response completed with %d bytes instead of being cut off", n)
	}
}

// prepareBigZip writes a zip with one deflated zero entry large enough that
// a client that stops reading blocks the handler in the middle of the body.
func prepareBigZip(t *testing.T, name string, size int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "big.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal("create zip", err)
	}
	zw := zip.NewWriter(f)
	fw, err := zw.Create(name)
	if err != nil {
		_ = zw.Close()
		_ = f.Close()
		t.Fatal("create zip entry", err)
	}
	zeros := make([]byte, 32*1024)
	for written := 0; written < size; written += len(zeros) {
		if _, err := fw.Write(zeros[:min(len(zeros), size-written)]); err != nil {
			_ = zw.Close()
			_ = f.Close()
			t.Fatal("write zip entry", err)
		}
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		t.Fatal("close zip writer", err)
	}
	if err := f.Close(); err != nil {
		t.Fatal("close zip", err)
	}
	return path
}

func createSimpleZip(path, name string, content []byte) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := createSimpleZipInto(f, name, content); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func createSimpleZipInto(w io.Writer, name string, content []byte) error {
	zw := zip.NewWriter(w)
	fw, err := zw.Create(name)
	if err != nil {
		_ = zw.Close()
		return err
	}
	if _, err = fw.Write(content); err != nil {
		_ = zw.Close()
		return err
	}
	return zw.Close()
}

func openFDCount(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/dev/fd")
	if err != nil {
		t.Skip("cannot inspect /dev/fd on this platform:", err)
	}
	return len(entries)
}

// Not t.Parallel(): /dev/fd is a process-global count, so running
// concurrently with other tests that open files would make the
// before/after comparison flaky.
func TestInitializeFilePartialFailureClosesOpenedFiles(t *testing.T) {
	dir := t.TempDir()
	zip1 := filepath.Join(dir, "a.zip")
	if err := createSimpleZip(zip1, "a.txt", []byte("hello")); err != nil {
		t.Fatal("create zip1", err)
	}
	missing := filepath.Join(dir, "does-not-exist.zip")

	h := ZipHandler{}

	before := openFDCount(t)
	if err := h.initialize_file([]string{zip1, missing}); err == nil {
		t.Error("expected error for missing second file")
	}
	after := openFDCount(t)
	if after > before {
		t.Errorf("leaked file descriptors: before=%d after=%d", before, after)
	}
}

func TestStartAutoReloadAddError(t *testing.T) {
	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false
	globalOption.Archive = flags.Filename("/not/found/archive-for-watch.zip")

	cmd := WebServer{handler: ZipHandler{}}
	wt, err := cmd.startAutoReload()
	if err == nil {
		t.Error("expected error when the watch target does not exist")
	}
	if wt != nil {
		t.Error("expected nil watcher alongside a non-nil error")
		wt.Close()
	}
}

func waitForMethod(t *testing.T, h *ZipHandler, name string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		h.rwlock.RLock()
		ok := false
		if h.snap != nil {
			_, ok = h.snap.methodmap[name]
		}
		h.rwlock.RUnlock()
		if ok {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %q to appear via autoreload", name)
}

func TestAutoReloadLoopSurvivesAtomicRename(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "archive.zip")
	if err := createSimpleZip(zipPath, "a.txt", []byte("v1")); err != nil {
		t.Fatal("create initial zip", err)
	}

	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false
	globalOption.Archive = flags.Filename(zipPath)

	cmd := WebServer{handler: ZipHandler{}}
	if err := cmd.handler.initialize([]string{zipPath}, false); err != nil {
		t.Fatal("initial initialize", err)
	}
	defer cmd.handler.Close()

	wt, err := cmd.startAutoReload()
	if err != nil {
		t.Fatal("startAutoReload", err)
	}
	defer wt.Close()

	// Atomic replace #1: write to a tmp file, then rename over zipPath.
	tmp1 := zipPath + ".tmp1"
	if err := createSimpleZip(tmp1, "b.txt", []byte("v2")); err != nil {
		t.Fatal("create tmp1", err)
	}
	if err := os.Rename(tmp1, zipPath); err != nil {
		t.Fatal("rename1", err)
	}
	waitForMethod(t, &cmd.handler, "b.txt", 2*time.Second)

	// Atomic replace #2: proves the watch was re-armed after replace #1,
	// not just that the first rename happened to still be observed.
	tmp2 := zipPath + ".tmp2"
	if err := createSimpleZip(tmp2, "c.txt", []byte("v3")); err != nil {
		t.Fatal("create tmp2", err)
	}
	if err := os.Rename(tmp2, zipPath); err != nil {
		t.Fatal("rename2", err)
	}
	waitForMethod(t, &cmd.handler, "c.txt", 2*time.Second)
}

func TestAutoReloadLoopInPlaceWrite(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "archive.zip")
	if err := createSimpleZip(zipPath, "a.txt", []byte("v1")); err != nil {
		t.Fatal("create initial zip", err)
	}

	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false
	globalOption.Archive = flags.Filename(zipPath)

	cmd := WebServer{handler: ZipHandler{}}
	if err := cmd.handler.initialize([]string{zipPath}, false); err != nil {
		t.Fatal("initial initialize", err)
	}
	defer cmd.handler.Close()

	wt, err := cmd.startAutoReload()
	if err != nil {
		t.Fatal("startAutoReload", err)
	}
	defer wt.Close()

	// In-place modification (no rename): fsnotify reports this as a Write
	// event on the still-watched inode, exercising autoReloadLoop's
	// event.Has(fsnotify.Write) branch rather than the replace-detection
	// branch the rename-based test above covers.
	f, err := os.OpenFile(zipPath, os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		t.Fatal("reopen for in-place write", err)
	}
	if err := createSimpleZipInto(f, "d.txt", []byte("v4")); err != nil {
		t.Fatal("rewrite zip contents", err)
	}
	if err := f.Close(); err != nil {
		t.Fatal("close", err)
	}
	waitForMethod(t, &cmd.handler, "d.txt", 2*time.Second)
}

func TestAutoReloadWatchesAddedFiles(t *testing.T) {
	dir := t.TempDir()
	mainZip := filepath.Join(dir, "archive.zip")
	addedZip := filepath.Join(dir, "added.zip")
	if err := createSimpleZip(mainZip, "a.txt", []byte("v1")); err != nil {
		t.Fatal("create main zip", err)
	}
	if err := createSimpleZip(addedZip, "b.txt", []byte("v1")); err != nil {
		t.Fatal("create added zip", err)
	}

	oldArchive := globalOption.Archive
	oldSelf := globalOption.Self
	defer func() {
		globalOption.Archive = oldArchive
		globalOption.Self = oldSelf
	}()
	globalOption.Self = false
	globalOption.Archive = flags.Filename(mainZip)

	cmd := WebServer{AltZipName: []flags.Filename{flags.Filename(addedZip)}}
	if err := cmd.handler.initialize([]string{mainZip, addedZip}, false); err != nil {
		t.Fatal("initial initialize", err)
	}
	defer cmd.handler.Close()

	wt, err := cmd.startAutoReload()
	if err != nil {
		t.Fatal("startAutoReload", err)
	}
	defer wt.Close()

	tmp := addedZip + ".tmp"
	if err := createSimpleZip(tmp, "c.txt", []byte("v2")); err != nil {
		t.Fatal("create tmp", err)
	}
	if err := os.Rename(tmp, addedZip); err != nil {
		t.Fatal("rename", err)
	}
	waitForMethod(t, &cmd.handler, "c.txt", 2*time.Second)
}

// flakyFileZip wraps a ZipFile whose File() call returns nil the second
// time a specific index is queried, even though Files() still reports it
// as present. init2 resolves each index once; indexing must not look up the
// same entry again (e.g. from a separate integrity-check pass).
type flakyFileZip struct {
	inner    ZipFile
	poisonAt int
	calls    int
}

func (z *flakyFileZip) File(idx int) *zip.File {
	if idx == z.poisonAt {
		z.calls++
		if z.calls > 1 {
			return nil
		}
	}
	return z.inner.File(idx)
}

func (z *flakyFileZip) Open(name string) (fs.File, error) { return z.inner.Open(name) }
func (z *flakyFileZip) Close() error                      { return z.inner.Close() }
func (z *flakyFileZip) Files() int                        { return z.inner.Files() }

func TestInit2LooksUpEachEntryOnce(t *testing.T) {
	t.Parallel()
	inner, err := NewZipFileBytes(testzip)
	if err != nil {
		t.Fatal("NewZipFileBytes", err)
	}
	zf := &flakyFileZip{inner: inner, poisonAt: 1}

	h := &ZipHandler{}
	h.init2([]ZipFile{zf})

	if len(h.snap.zipfiles) != 1 {
		t.Error("zipfiles not set")
	}
	if len(h.snap.methodmap) != zf.Files() {
		t.Error("methodmap size", len(h.snap.methodmap), "!=", zf.Files())
	}
}

// closeRecorder wraps a ZipFile and records when Close is called.
type closeRecorder struct {
	inner  ZipFile
	closed chan struct{}
	once   sync.Once
}

func newCloseRecorder(inner ZipFile) *closeRecorder {
	return &closeRecorder{inner: inner, closed: make(chan struct{})}
}

func (z *closeRecorder) File(idx int) *zip.File            { return z.inner.File(idx) }
func (z *closeRecorder) Open(name string) (fs.File, error) { return z.inner.Open(name) }
func (z *closeRecorder) Files() int                        { return z.inner.Files() }
func (z *closeRecorder) Close() error {
	z.once.Do(func() { close(z.closed) })
	return z.inner.Close()
}

// blockingResponseWriter holds the first body Write until release is closed,
// so a response stays in flight while the test reloads the handler.
type blockingResponseWriter struct {
	header  http.Header
	entered chan struct{}
	release chan struct{}
	buf     bytes.Buffer
	once    sync.Once
}

func newBlockingResponseWriter() *blockingResponseWriter {
	return &blockingResponseWriter{entered: make(chan struct{}), release: make(chan struct{})}
}

func (w *blockingResponseWriter) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

func (w *blockingResponseWriter) WriteHeader(int) {}

func (w *blockingResponseWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.entered) })
	<-w.release
	return w.buf.Write(p)
}

func TestReloadWhileResponseBlocked(t *testing.T) {
	t.Parallel()
	oldZip := buildStoredZip(t, "", rawZipEntry{name: "old.txt", content: []byte("old archive body")})
	newZip := buildStoredZip(t, "", rawZipEntry{name: "new.txt", content: []byte("new archive body")})

	oldFile, err := NewZipFileBytes(oldZip)
	if err != nil {
		t.Fatal("NewZipFileBytes old", err)
	}
	oldZipFile := newCloseRecorder(oldFile)
	newFile, err := NewZipFileBytes(newZip)
	if err != nil {
		t.Fatal("NewZipFileBytes new", err)
	}
	newZipFile := newCloseRecorder(newFile)

	h := &ZipHandler{indexname: "index.html"}
	h.init2([]ZipFile{oldZipFile})

	w := newBlockingResponseWriter()
	handlerDone := make(chan struct{})
	go func() {
		defer close(handlerDone)
		req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/old.txt", bytes.NewBuffer(nil))
		h.ServeHTTP(w, req)
	}()
	select {
	case <-w.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("response body did not start")
	}

	reloadDone := make(chan struct{})
	go func() {
		defer close(reloadDone)
		h.init2([]ZipFile{newZipFile})
	}()
	select {
	case <-reloadDone:
	case <-time.After(2 * time.Second):
		t.Fatal("reload blocked on the in-flight response")
	}

	select {
	case <-oldZipFile.closed:
		t.Fatal("old archive closed while the response still reads it")
	default:
	}

	// A request after the reload is served from the new archive.
	got := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://dummy.url.com/new.txt", bytes.NewBuffer(nil))
	h.ServeHTTP(got, req)
	if got.Code != http.StatusOK {
		t.Fatalf("status after reload = %d, want 200", got.Code)
	}
	if body := got.Body.String(); body != "new archive body" {
		t.Errorf("body after reload = %q, want %q", body, "new archive body")
	}

	close(w.release)
	select {
	case <-handlerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("blocked response did not finish")
	}
	if body := w.buf.String(); body != "old archive body" {
		t.Errorf("blocked response body = %q, want %q", body, "old archive body")
	}
	select {
	case <-oldZipFile.closed:
	case <-time.After(2 * time.Second):
		t.Fatal("old archive was not closed after the last response finished")
	}
}

func TestReloadReturnsWhileClientIsBlocked(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "archive.zip")
	bigContent := bytes.Repeat([]byte("A"), bigZipSize)
	if err := createSimpleZip(archive, "big.bin", bigContent); err != nil {
		t.Fatal("create initial zip", err)
	}
	setWebServerArchive(t, archive)
	sigs := injectSignals(t)
	cmd := &WebServer{WriteTimeout: 30 * time.Second}
	addr, done := startWebServer(t, cmd)
	t.Cleanup(func() {
		sigs <- syscall.SIGTERM
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("Execute did not return after SIGTERM")
		}
	})

	resp, conn := startBlockedResponse(t, addr, "/big.bin")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if resp.ContentLength != int64(len(bigContent)) {
		t.Fatalf("Content-Length = %d, want %d", resp.ContentLength, len(bigContent))
	}

	// Replace the archive file with a new one while the response is blocked.
	next := filepath.Join(dir, "next.zip")
	if err := createSimpleZip(next, "new.txt", []byte("new archive content")); err != nil {
		t.Fatal("create next zip", err)
	}
	if err := os.Rename(next, archive); err != nil {
		t.Fatal("replace archive", err)
	}

	reloadDone := make(chan error, 1)
	go func() { reloadDone <- cmd.Reload() }()
	select {
	case err := <-reloadDone:
		if err != nil {
			t.Fatalf("Reload: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Reload blocked on the blocked client")
	}

	resp2, err := http.Get("http://" + addr + "/new.txt")
	if err != nil {
		t.Fatalf("GET new.txt: %v", err)
	}
	body2, err := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if err != nil {
		t.Fatalf("read new.txt: %v", err)
	}
	if resp2.StatusCode != http.StatusOK || string(body2) != "new archive content" {
		t.Errorf("new archive response = %d %q, want 200 %q", resp2.StatusCode, body2, "new archive content")
	}

	// The blocked response still delivers the old archive's body in full.
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetReadBuffer(1 << 20)
	}
	if err := conn.SetReadDeadline(time.Now().Add(30 * time.Second)); err != nil {
		t.Fatal("set read deadline", err)
	}
	got := make([]byte, len(bigContent))
	if _, err := io.ReadFull(resp.Body, got); err != nil {
		t.Fatalf("read blocked response body: %v", err)
	}
	if !bytes.Equal(got, bigContent) {
		t.Error("blocked response body differs from the old archive content")
	}
}

func TestWebServerEnvArchiveInput(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-env.zip")
	t.Setenv("ZIPHTTP_ARCHIVE", missing)
	_, stderr := runcmd_test(t, []string{"ziphttp", "webserver", "--listen", "127.0.0.1:0"}, 1)
	if !strings.Contains(stderr, missing) {
		t.Errorf("webserver did not open ZIPHTTP_ARCHIVE path %q: %s", missing, stderr)
	}
}

func TestServeHTTP_DisallowedMethods(t *testing.T) {
	t.Parallel()
	tdata := []struct {
		name string
		path string
		h    *ZipHandler
	}{
		{
			name: "normal",
			path: "/512b.txt",
			h:    &ZipHandler{indexname: "index.html"},
		},
		{
			name: "redirect",
			path: "/dir",
			h: &ZipHandler{
				indexname:   "index.html",
				dirredirect: true,
				snap: newZipSnapshot(nil, map[string]map[uint16]int{
					"dir/index.html": {zip.Store: 0},
				}),
			},
		},
		{
			name: "gzip",
			path: "/4kb.txt.gz",
			h:    &ZipHandler{indexname: "index.html", supportgzip: true},
		},
	}
	for _, tt := range tdata {
		if tt.h.snap == nil {
			if err := tt.h.initialize_memory([][]byte{testzip}); err != nil {
				t.Fatalf("%s: initialize: %v", tt.name, err)
			}
		}
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodOptions} {
			t.Run(tt.name+"/"+method, func(t *testing.T) {
				req := httptest.NewRequest(method, "http://dummy.url.com"+tt.path, nil)
				got := httptest.NewRecorder()
				tt.h.ServeHTTP(got, req)
				if got.Code != http.StatusMethodNotAllowed {
					t.Errorf("status = %d, want %d", got.Code, http.StatusMethodNotAllowed)
				}
				if allow := got.Result().Header.Get("Allow"); allow != "GET, HEAD" {
					t.Errorf("Allow = %q, want %q", allow, "GET, HEAD")
				}
				if got.Body.Len() != 0 {
					t.Errorf("body = %q, want empty", got.Body.String())
				}
			})
		}
	}
}

func TestServeHTTP_AccessLogDisallowedMethod(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	hdl := ZipHandler{
		indexname: "index.html",
		accesslog: slog.New(slog.NewJSONHandler(&buf, nil)),
	}
	if err := hdl.initialize_memory([][]byte{testzip}); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://dummy.url.com/512b.txt", nil)
	got := httptest.NewRecorder()
	hdl.ServeHTTP(got, req)

	var entry map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &entry); err != nil {
		t.Fatalf("log line is not JSON: %v: %q", err, buf.String())
	}
	if status, ok := entry["status"].(float64); !ok || status != float64(http.StatusMethodNotAllowed) {
		t.Errorf("logged status = %v, want %d", entry["status"], http.StatusMethodNotAllowed)
	}
	if entry["method"] != http.MethodPost {
		t.Errorf("logged method = %v, want %s", entry["method"], http.MethodPost)
	}
	if entry["path"] != "/512b.txt" {
		t.Errorf("logged path = %v, want /512b.txt", entry["path"])
	}
}

type closeErrZipFile struct {
	err    error
	called bool
}

func (z *closeErrZipFile) File(int) *zip.File           { return nil }
func (z *closeErrZipFile) Open(string) (fs.File, error) { return nil, fs.ErrNotExist }
func (z *closeErrZipFile) Files() int                   { return 0 }
func (z *closeErrZipFile) Close() error {
	z.called = true
	return z.err
}

type failingResponseWriter struct {
	header http.Header
}

func (w *failingResponseWriter) Header() http.Header       { return w.header }
func (w *failingResponseWriter) WriteHeader(int)           {}
func (w *failingResponseWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestWebServerHandlerNilState(t *testing.T) {
	t.Parallel()
	h := &ZipHandler{}
	snap := h.acquireSnapshot()
	if snap == nil {
		t.Fatal("acquireSnapshot returned nil")
	}
	snap.release()
	if got := h.currentMethodmap(); got != nil {
		t.Errorf("currentMethodmap = %v, want nil", got)
	}
}

func TestNewZipFileBytesError(t *testing.T) {
	t.Parallel()
	if _, err := NewZipFileBytes([]byte("not a zip")); err == nil {
		t.Error("expected NewZipFileBytes to reject invalid input")
	}
	h := &ZipHandler{}
	if err := h.initialize_memory([][]byte{[]byte("not a zip")}); err == nil {
		t.Error("expected initialize_memory to reject invalid archive bytes")
	}
}

func TestZipSnapshotReleaseNilAndCloseError(t *testing.T) {
	t.Parallel()
	want := errors.New("close failed")
	fake := &closeErrZipFile{err: want}
	snap := newZipSnapshot([]ZipFile{nil, fake}, map[string]map[uint16]int{})
	snap.release()
	if !fake.called {
		t.Error("release did not close the archive")
	}
}

func TestAcceptEncodingEmptyToken(t *testing.T) {
	t.Parallel()
	h := &ZipHandler{}
	req := httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
	req.Header.Set("Accept-Encoding", " , gzip")
	if got := h.accept_encoding(req); got&EncodingGzip == 0 {
		t.Errorf("accept_encoding = %v, want gzip", got)
	}
}

func TestAddVaryExistingToken(t *testing.T) {
	t.Parallel()
	hdr := http.Header{}
	hdr.Add("Vary", "Origin, Accept-Encoding")
	addVary(hdr, "Accept-Encoding")
	values := hdr.Values("Vary")
	if len(values) != 1 || values[0] != "Origin, Accept-Encoding" {
		t.Errorf("Vary = %v, want the existing header unchanged", values)
	}
}

func TestInit2SkipsSuspiciousDirectoryAndDuplicate(t *testing.T) {
	t.Parallel()
	build := func() []byte {
		buf := &bytes.Buffer{}
		zw := zip.NewWriter(buf)
		dirh := &zip.FileHeader{Name: "sub/", Method: zip.Store}
		dirh.SetMode(os.ModeDir | 0o755)
		if _, err := zw.CreateHeader(dirh); err != nil {
			t.Fatal("create dir", err)
		}
		for _, e := range []struct{ name, body string }{
			{"../evil.txt", "evil"},
			{"a.txt", "AAAA"},
		} {
			fw, err := zw.CreateHeader(&zip.FileHeader{Name: e.name, Method: zip.Store, Modified: time.Unix(100, 0)})
			if err != nil {
				t.Fatal("create", e.name, err)
			}
			if _, err := fw.Write([]byte(e.body)); err != nil {
				t.Fatal("write", e.name, err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal("close zip", err)
		}
		return buf.Bytes()
	}
	h := &ZipHandler{}
	if err := h.initialize_memory([][]byte{build(), build()}); err != nil {
		t.Fatalf("initialize_memory: %v", err)
	}
	mm := h.currentMethodmap()
	if _, ok := mm["a.txt"]; !ok {
		t.Error("a.txt was not indexed")
	}
	if _, ok := mm["../evil.txt"]; ok {
		t.Error("suspicious entry was indexed")
	}
	if _, ok := mm["sub/"]; ok {
		t.Error("directory entry was indexed")
	}
}

func TestSendRawBrotliConditional(t *testing.T) {
	t.Parallel()
	zipdata := makeRawEntryZip(t, "x.txt", Brotli, []byte("raw"))
	h := &ZipHandler{indexname: "index.html"}
	if err := h.initialize_memory([][]byte{zipdata}); err != nil {
		t.Fatal("initialize", err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://example.com/x.txt", nil)
	req.Header.Set("Accept-Encoding", "br")
	req.Header.Set("If-None-Match", "*")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotModified {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotModified)
	}
}

func TestHandlerWriteFailureBranches(t *testing.T) {
	t.Parallel()
	zipdata := makeRawZip(t,
		testRawZipEntry{name: "x.txt", method: zip.Deflate, content: []byte("raw"), crc32: crc32.ChecksumIEEE([]byte("raw"))},
		testRawZipEntry{name: "y.txt", method: Brotli, content: []byte("raw"), crc32: crc32.ChecksumIEEE([]byte("raw"))},
	)
	h := &ZipHandler{indexname: "index.html"}
	if err := h.initialize_memory([][]byte{zipdata}); err != nil {
		t.Fatal("initialize", err)
	}
	snap := currentSnapshot(h)
	req := httptest.NewRequest(http.MethodGet, "http://example.com/x.txt", nil)
	status := http.StatusOK

	t.Run("handle_gzip copy error", func(t *testing.T) {
		w := &failingResponseWriter{header: make(http.Header)}
		if err := h.handle_gzip(w, req, snap, snap.methodmap["x.txt"], &status); err != nil {
			t.Errorf("handle_gzip = %v, want nil after logging the copy error", err)
		}
	})
	t.Run("handle_raw copy error", func(t *testing.T) {
		w := &failingResponseWriter{header: make(http.Header)}
		if err := h.handle_raw(w, req, snap, snap.methodmap["y.txt"], Brotli, "br", "y.txt", &status); err != nil {
			t.Errorf("handle_raw = %v, want nil after logging the copy error", err)
		}
	})
	t.Run("handle_gz copy error", func(t *testing.T) {
		w := &failingResponseWriter{header: make(http.Header)}
		if !h.handle_gz(w, req, snap, "x.txt.gz", &status) {
			t.Error("handle_gz did not handle the .gz URL")
		}
	})
	t.Run("handle_normal missing representative", func(t *testing.T) {
		w := &failingResponseWriter{header: make(http.Header)}
		if err := h.handle_normal(w, req, snap, nil, "missing.txt", &status); err == nil {
			t.Error("expected an error for a missing representative entry")
		}
	})
}

func TestReadArchiveBytesFromReadError(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	fp, err := os.Open(dir)
	if err != nil {
		t.Fatal("open dir", err)
	}
	defer fp.Close()
	if _, err := readArchiveBytesFrom(fp, dir, 0); err == nil {
		t.Error("expected a read error when reading a directory")
	}
}

func TestServeHTTP_GetHeadUnchanged(t *testing.T) {
	t.Parallel()
	hdl := ZipHandler{indexname: "index.html", supportgzip: true}
	if err := hdl.initialize_memory([][]byte{testzip}); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	for _, path := range []string{"/512b.txt", "/4kb.txt.gz"} {
		header := map[string]string{}
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			req := httptest.NewRequest(method, "http://dummy.url.com"+path, nil)
			got := httptest.NewRecorder()
			hdl.ServeHTTP(got, req)
			if got.Code != http.StatusOK {
				t.Fatalf("%s %s: status = %d, want %d", method, path, got.Code, http.StatusOK)
			}
			if allow := got.Result().Header.Get("Allow"); allow != "" {
				t.Errorf("%s %s: Allow = %q, want empty", method, path, allow)
			}
			for _, key := range []string{"ETag", "Content-Type", "Content-Encoding", "Content-Length"} {
				val := got.Result().Header.Get(key)
				if method == http.MethodGet {
					header[key] = val
				} else if val != header[key] {
					t.Errorf("HEAD %s: %s = %q, GET had %q", path, key, val, header[key])
				}
			}
		}
	}
}
