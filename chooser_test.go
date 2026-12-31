package main

import (
	"hash/crc32"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestEmpty(t *testing.T) {
	t.Parallel()
	input := []*ChooseFile{}
	res, err := ChooseFrom(input, "")
	if res != nil {
		t.Error("empty", res)
	}
	if err == nil {
		t.Error("expected error for empty input")
	}
}

func TestSingle(t *testing.T) {
	t.Parallel()
	input := []*ChooseFile{{Root: "root"}}
	res, err := ChooseFrom(input, "")
	if err != nil {
		t.Fatal("ChooseFrom", err)
	}
	if res != input[0] {
		t.Error("single")
	}
}

func TestSameCRC_csize(t *testing.T) {
	t.Parallel()
	input := []*ChooseFile{
		{Root: "root100", Name: "name", CRC32: 123, CompressedSize: 10},
		{Root: "root101", Name: "name", CRC32: 123, CompressedSize: 20},
	}
	res, err := ChooseFrom(input, "")
	if err != nil {
		t.Fatal("ChooseFrom", err)
	}
	if res != input[0] {
		t.Error("compress size")
	}
}

func TestSameCRC_choose_compressed(t *testing.T) {
	t.Parallel()
	input := []*ChooseFile{
		{Root: "root100", Name: "name", CRC32: 123, CompressedSize: 0, UncompressedSize: 20},
		{Root: "root101", Name: "name", CRC32: 123, CompressedSize: 20, UncompressedSize: 20},
		{Root: "root102", Name: "name", CRC32: 123, CompressedSize: 30, UncompressedSize: 20},
	}
	res, err := ChooseFrom(input, "")
	if err != nil {
		t.Fatal("ChooseFrom", err)
	}
	if res != input[1] {
		t.Error("compress size")
	}
}

func TestSameCRC_choose_old(t *testing.T) {
	t.Parallel()
	input := []*ChooseFile{
		{
			Root: "root100", Name: "name", CRC32: 123, CompressedSize: 0, UncompressedSize: 20,
		},
		{
			Root: "root101", Name: "name", CRC32: 123, CompressedSize: 20, UncompressedSize: 20,
			ModTime: time.Unix(10, 0),
		},
		{
			Root: "root102", Name: "name", CRC32: 123, CompressedSize: 20, UncompressedSize: 20,
			ModTime: time.Unix(20, 0),
		},
	}
	res, err := ChooseFrom(input, "")
	if err != nil {
		t.Fatal("ChooseFrom", err)
	}
	if res != input[1] {
		t.Error("compress old")
	}
}

func TestSameCRC_choose_big(t *testing.T) {
	t.Parallel()
	input := []*ChooseFile{
		{
			Root: "root100", Name: "name", CRC32: 123, CompressedSize: 0, UncompressedSize: 20,
		},
		{
			Root: "root101", Name: "name", CRC32: 123, CompressedSize: 20, UncompressedSize: 20,
			ModTime: time.Unix(20, 0),
		},
		{
			Root: "root102", Name: "name", CRC32: 123, CompressedSize: 20, UncompressedSize: 30,
			ModTime: time.Unix(20, 0),
		},
	}
	res, err := ChooseFrom(input, "")
	if err != nil {
		t.Fatal("ChooseFrom", err)
	}
	if res != input[2] {
		t.Error("compress uncompressed size")
	}
}

func TestDiffCRC_choose_new(t *testing.T) {
	t.Parallel()
	input := []*ChooseFile{
		{
			Root: "root100", Name: "name", CRC32: 100, CompressedSize: 0, UncompressedSize: 20,
			ModTime: time.Unix(30, 0),
		},
		{
			Root: "root101", Name: "name", CRC32: 101, CompressedSize: 20, UncompressedSize: 20,
			ModTime: time.Unix(20, 0),
		},
		{
			Root: "root102", Name: "name", CRC32: 102, CompressedSize: 20, UncompressedSize: 30,
			ModTime: time.Unix(20, 0),
		},
	}
	res, err := ChooseFrom(input, "")
	if err != nil {
		t.Fatal("ChooseFrom", err)
	}
	if res != input[0] {
		t.Error("compress uncompressed size")
	}
}

func TestDiffCRC_Less_sameModTimeAndSize_compressedSmallerWins(t *testing.T) {
	t.Parallel()
	same := time.Unix(50, 0)
	a := &ChooseFile{Name: "a", ModTime: same, UncompressedSize: 20, CompressedSize: 15}
	b := &ChooseFile{Name: "b", ModTime: same, UncompressedSize: 20, CompressedSize: 10}
	list := DiffCRC{a, b}
	sort.Sort(list)
	if list[0] != b {
		t.Error("expected smaller compressed size first", list)
	}
}

func TestDiffCRC_Less_sameModTimeAndSize_compressedPreferredOverUncompressed(t *testing.T) {
	t.Parallel()
	same := time.Unix(50, 0)
	compressed := &ChooseFile{Name: "compressed", ModTime: same, UncompressedSize: 20, CompressedSize: 15}
	uncompressed := &ChooseFile{Name: "uncompressed", ModTime: same, UncompressedSize: 20, CompressedSize: 0}
	list := DiffCRC{uncompressed, compressed}
	sort.Sort(list)
	if list[0] != compressed {
		t.Error("expected compressed entry first", list)
	}
}

func TestFixCRC(t *testing.T) {
	t.Parallel()
	teststr := "hello world"
	cksum := crc32.ChecksumIEEE([]byte(teststr))
	td := t.TempDir()
	tf := filepath.Join(td, "test.data")
	fi, err := os.Create(tf)
	if err != nil {
		t.Error("file open")
		return
	}
	written, err := fi.WriteString(teststr)
	if err != nil {
		t.Error("writestring", written, err)
	}
	fi.Close()
	cf := ChooseFile{
		Root: td,
		Name: "test.data",
	}
	if err = cf.FixCRC(""); err != nil {
		t.Error("crc error", err)
	}
	if cksum != cf.CRC32 {
		t.Error("crc32 mismatch", cksum, cf.CRC32)
	}
}

func TestFixCRCRelative(t *testing.T) {
	t.Parallel()
	teststr1 := `<html><head></head><body><a href="http://example.com/path/to/file">abcde</a></body></html>`
	teststr2 := `<html><head></head><body><a href="../to/file">abcde</a></body></html>`
	cksum := crc32.ChecksumIEEE([]byte(teststr2))
	td := t.TempDir()
	tf := filepath.Join(td, "test.html")
	fi, err := os.Create(tf)
	if err != nil {
		t.Error("file open")
		return
	}
	written, err := fi.WriteString(teststr1)
	if err != nil {
		t.Error("writestring", written, err)
	}
	fi.Close()
	cf := ChooseFile{
		Root: td,
		Name: "test.html",
	}
	if err = cf.FixCRC("http://example.com/path/hello/index.html"); err != nil {
		t.Error("crc error", err)
	}
	if cksum != cf.CRC32 {
		t.Error("crc32 mismatch", cksum, cf.CRC32)
	}
}

func TestChooseFromLast(t *testing.T) {
	t.Parallel()
	td := t.TempDir()
	fileA := filepath.Join(td, "a.txt")
	fileB := filepath.Join(td, "b.txt")
	fileC := filepath.Join(td, "c.txt")
	if err := os.WriteFile(fileA, []byte("same-content"), 0o600); err != nil {
		t.Error("write a", err)
		return
	}
	if err := os.WriteFile(fileB, []byte("different"), 0o600); err != nil {
		t.Error("write b", err)
		return
	}
	if err := os.WriteFile(fileC, []byte("same-content"), 0o600); err != nil {
		t.Error("write c", err)
		return
	}
	input := []*ChooseFile{
		{Root: td, Name: "a.txt"},
		{Root: td, Name: "b.txt"},
		{Root: td, Name: "c.txt"},
	}
	res, err := ChooseFromLast(input, "")
	if err != nil {
		t.Fatal("ChooseFromLast", err)
	}
	if res != input[0] {
		t.Error("expected first matching crc", res)
	}
}

func TestChooseFromLastNoMatch(t *testing.T) {
	t.Parallel()
	td := t.TempDir()
	if err := os.WriteFile(filepath.Join(td, "a.txt"), []byte("aaa"), 0o600); err != nil {
		t.Error("write a", err)
		return
	}
	if err := os.WriteFile(filepath.Join(td, "b.txt"), []byte("bbb"), 0o600); err != nil {
		t.Error("write b", err)
		return
	}
	if err := os.WriteFile(filepath.Join(td, "c.txt"), []byte("ccc"), 0o600); err != nil {
		t.Error("write c", err)
		return
	}
	input := []*ChooseFile{
		{Root: td, Name: "a.txt"},
		{Root: td, Name: "b.txt"},
		{Root: td, Name: "c.txt"},
	}
	res, err := ChooseFromLast(input, "")
	if err != nil {
		t.Fatal("ChooseFromLast", err)
	}
	if res != input[2] {
		t.Error("expected last when no crc match", res)
	}
}

func TestChooseFromLastChosenFixCRCError(t *testing.T) {
	t.Parallel()
	td := t.TempDir()
	if err := os.WriteFile(filepath.Join(td, "ok.txt"), []byte("ok"), 0o600); err != nil {
		t.Error("write", err)
		return
	}
	input := []*ChooseFile{
		{Root: td, Name: "ok.txt"},
		{Root: td, Name: "missing.txt"},
	}
	res, err := ChooseFromLast(input, "")
	if err != nil {
		t.Fatal("ChooseFromLast", err)
	}
	if res != input[1] {
		t.Error("expected chosen(last) on crc error", res)
	}
}

func TestChooseFromLastCandidateFixCRCError(t *testing.T) {
	t.Parallel()
	td := t.TempDir()
	if err := os.WriteFile(filepath.Join(td, "ok.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatal("write ok", err)
	}
	missing := filepath.Join(td, "missing.txt")
	input := []*ChooseFile{
		{Root: td, Name: "missing.txt"},
		{Root: td, Name: "ok.txt"},
	}
	res, err := ChooseFromLast(input, "")
	if err == nil {
		t.Fatal("expected error when a candidate FixCRC fails")
	}
	if res != nil {
		t.Error("expected nil result", res)
	}
	if !strings.Contains(err.Error(), missing) {
		t.Errorf("error %q does not contain path %q", err, missing)
	}
}

func TestChooseFromFixCRCAllFail(t *testing.T) {
	t.Parallel()
	rootA := t.TempDir()
	rootB := t.TempDir()
	missingA := filepath.Join(rootA, "missing-a.txt")
	input := []*ChooseFile{
		{Root: rootA, Name: "missing-a.txt"},
		{Root: rootB, Name: "missing-b.txt"},
	}
	res, err := ChooseFrom(input, "")
	if err == nil {
		t.Fatal("expected error when all FixCRC fail")
	}
	if res != nil {
		t.Error("expected nil result", res)
	}
	if !strings.Contains(err.Error(), missingA) {
		t.Errorf("error %q does not contain path %q", err, missingA)
	}
}

func TestChooseFromFixCRCPartialFail(t *testing.T) {
	t.Parallel()
	td := t.TempDir()
	if err := os.WriteFile(filepath.Join(td, "ok.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatal("write ok", err)
	}
	missing := filepath.Join(td, "missing.txt")
	input := []*ChooseFile{
		{Root: td, Name: "ok.txt"},
		{Root: td, Name: "missing.txt"},
	}
	res, err := ChooseFrom(input, "")
	if err == nil {
		t.Fatal("expected error when a FixCRC fails")
	}
	if res != nil {
		t.Error("expected nil result", res)
	}
	if !strings.Contains(err.Error(), missing) {
		t.Errorf("error %q does not contain path %q", err, missing)
	}
}

func TestChooseFromNoCRC(t *testing.T) {
	t.Parallel()
	t.Run("empty", func(t *testing.T) {
		if got := ChooseFromNoCRC(nil); got != nil {
			t.Error("expected nil", got)
		}
	})
	t.Run("single", func(t *testing.T) {
		in := []*ChooseFile{{Root: "r0", Name: "a", ModTime: time.Unix(1, 0)}}
		if got := ChooseFromNoCRC(in); got != in[0] {
			t.Error("expected same object", got)
		}
	})
	t.Run("newer preferred", func(t *testing.T) {
		in := []*ChooseFile{
			{Root: "r1", Name: "a", ModTime: time.Unix(1, 0), UncompressedSize: 100},
			{Root: "r2", Name: "a", ModTime: time.Unix(2, 0), UncompressedSize: 90},
		}
		if got := ChooseFromNoCRC(in); got != in[1] {
			t.Error("expected newer", got)
		}
	})
}
