package main

import (
	"archive/zip"
	"fmt"
	"io"
	"log/slog"
	"strings"
)

type ZipSort struct {
	StripPrefix []string `long:"strip-prefix" description:"strip prefixes"`
	Exclude     []string `short:"x" long:"exclude" description:"exclude files"`
	SortBy      string   `long:"sort-by" choice:"none" choice:"name" choice:"time" choice:"usize" choice:"csize"`
	Reverse     bool     `short:"r" long:"reverse" description:"reversed order"`
}

func (cmd *ZipSort) Execute(args []string) (err error) {
	init_log()
	if err = checkOutputArchive(); err != nil {
		slog.Error("output archive", "error", err)
		return err
	}
	if len(args) == 0 {
		slog.Error("no input files")
		return fmt.Errorf("no input files")
	}
	files := make(map[string][]*ChooseFile)
	readers := make([]*zip.ReadCloser, 0, len(args))
	closeReaders := func() error {
		var firstErr error
		for _, zf := range readers {
			if err := zf.Close(); err != nil {
				slog.Error("close reader", "error", err)
				if firstErr == nil {
					firstErr = err
				}
			}
		}
		readers = readers[:0]
		return firstErr
	}
	defer func() {
		_ = closeReaders()
	}()
	for _, fname := range args {
		zf, err := zip.OpenReader(fname)
		if err != nil {
			slog.Error("OpenReader", "name", fname, "error", err)
			return err
		}
		readers = append(readers, zf)
		for _, f := range zf.File {
			if ismatch(f.Name, cmd.Exclude) {
				continue
			}
			if f.FileInfo().IsDir() {
				continue
			}
			name := f.Name
			for _, pfx := range cmd.StripPrefix {
				name = strings.TrimPrefix(name, pfx)
			}
			name = archiveName(name)
			if name == "" {
				slog.Warn("skip entry with empty name", "zip", fname, "name", f.Name)
				continue
			}
			slog.Debug("add", "zip", fname, "name", f.Name, "archname", name)
			files[name] = append(files[name], NewChooseFileFromZip(fname, zf, f))
		}
	}
	if len(files) == 0 {
		slog.Error("no input entries")
		return fmt.Errorf("no input entries")
	}
	selected := make(map[string]*ChooseFile, len(files))
	for name, v := range files {
		chosen, err := ChooseFrom(v, "")
		if err != nil {
			slog.Error("choose", "name", name, "error", err)
			return err
		}
		slog.Info("choose", "arcname", name, "zip", chosen.Root, "name", chosen.Name)
		selected[name] = chosen
	}
	slog.Info("read files", "num", len(selected))
	// map to array
	names := make([]string, 0, len(selected))
	for k := range selected {
		names = append(names, k)
	}
	sortEntries(names, cmd.SortBy, cmd.Reverse, func(n string) entrySortKey {
		cf := selected[n]
		return entrySortKey{name: n, modified: cf.ModTime, usize: cf.UncompressedSize, csize: cf.CompressedSize}
	})
	// output to zipfile
	out, err := newOutputFile(string(globalOption.Archive), outputMode(string(globalOption.Archive), globalOption.Self))
	if err != nil {
		return err
	}
	zipfile, err := prepare_output(out, globalOption.Self)
	if err != nil {
		slog.Error("prepare output", "path", globalOption.Archive, "error", err)
		out.Abort()
		return err
	}
	werr := func() error {
		for _, name := range names {
			cf := selected[name]
			rd, err := cf.OpenRaw()
			if err != nil {
				slog.Error("OpenRaw", "name", cf.Name, "arcname", name, "error", err)
				return err
			}
			filehead := cf.Header()
			filehead.Name = name
			wr, err := zipfile.CreateRaw(&filehead)
			if err != nil {
				slog.Error("CreateRaw", "arcname", name, "error", err)
				return err
			}
			written, err := io.Copy(wr, rd)
			if err != nil && err != io.EOF {
				slog.Error("copy", "arcname", name, "error", err, "written", written)
				return err
			}
			slog.Debug("copied", "arcname", name, "written", written)
			if err = zipfile.Flush(); err != nil {
				slog.Error("flush", "arcname", name, "error", err)
				return err
			}
		}
		return nil
	}()
	cerr := zipfile.Close()
	if werr != nil {
		out.Abort()
		return werr
	}
	if cerr != nil {
		slog.Error("close zip", "path", globalOption.Archive, "error", cerr)
		out.Abort()
		return cerr
	}
	// Close the input readers before renaming so the rename over an input file
	// succeeds on platforms that refuse to replace open files (for example Windows).
	if err := closeReaders(); err != nil {
		out.Abort()
		return err
	}
	if err := out.Commit(); err != nil {
		return err
	}
	return nil
}
