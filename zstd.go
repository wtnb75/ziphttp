package main

import (
	"archive/zip"
	"io"
	"log/slog"

	"github.com/klauspost/compress/zstd"
)

// MakeZstdWriter registers a pure Go zstd compressor. The library maps the
// accepted levels (1 to 20) onto its own speed/compression levels.
func MakeZstdWriter(zipfile MyZipWriter, level int) {
	slog.Debug("set compression level for zstd(1 to 20)", "level", level)
	zipfile.RegisterCompressor(Zstd, func(out io.Writer) (io.WriteCloser, error) {
		// A new encoder is created for every entry; one concurrency keeps
		// the goroutines and buffers per entry small.
		opts := []zstd.EOption{zstd.WithEncoderConcurrency(1)}
		if level != -1 {
			opts = append(opts, zstd.WithEncoderLevel(zstd.EncoderLevelFromZstd(level)))
		}
		return zstd.NewWriter(out, opts...)
	})
}

// zstdDecoder adapts zstd.Decoder to io.ReadCloser (Decoder.Close returns no error).
type zstdDecoder struct {
	dec *zstd.Decoder
}

func (z zstdDecoder) Read(p []byte) (int, error) {
	return z.dec.Read(p)
}

func (z zstdDecoder) Close() error {
	z.dec.Close()
	return nil
}

// zstdErrorReader reports the decoder creation error on the first Read.
type zstdErrorReader struct {
	err error
}

func (z zstdErrorReader) Read([]byte) (int, error) {
	return 0, z.err
}

func (z zstdErrorReader) Close() error {
	return nil
}

func init() {
	zip.RegisterDecompressor(Zstd, func(input io.Reader) io.ReadCloser {
		dec, err := zstd.NewReader(input,
			zstd.WithDecoderConcurrency(1),
			// Keep the 128MiB window limit that the previous cgo decoder
			// (libzstd) applied, so a hostile entry cannot request more.
			zstd.WithDecoderMaxWindow(128<<20))
		if err != nil {
			return zstdErrorReader{err: err}
		}
		return zstdDecoder{dec: dec}
	})
}
