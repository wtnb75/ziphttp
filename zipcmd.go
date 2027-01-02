package main

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/schollz/progressbar/v3"
)

type ZipCmd struct {
	StripRoot     bool     `short:"s" long:"strip-root" description:"strip root path"`
	Exclude       []string `short:"x" long:"exclude" description:"exclude files"`
	Stored        []string `short:"n" long:"store" description:"non compress patterns"`
	MinSize       uint     `short:"m" long:"min-size" description:"compress minimum size" default:"512"`
	Method        string   `long:"method" choice:"deflate" choice:"zopfli" choice:"brotli" choice:"store" choice:"zstd" default:"zopfli" description:"compression method"`
	Level         int      `long:"compress-level" default:"-1"`
	UseAsIs       bool     `long:"asis" description:"copy as-is from zipfile"`
	BaseURL       string   `long:"baseurl" description:"rewrite html link to relative"`
	SiteMap       string   `long:"sitemap" description:"generate sitemap.xml"`
	IndexFilename string   `long:"index" description:"index filename" default:"index.html"`
	Parallel      uint     `short:"p" long:"parallel" description:"parallel compression"`
	Delete        bool     `long:"delete" description:"skip entries only in the first input (the first input is the base)"`
	NoCRC         bool     `long:"no-crc" description:"do not use CRC32 to detect change"`
	Last          bool     `long:"choose-last" description:"choose first of same as last"`
	SortBy        string   `long:"sort-by" choice:"none" choice:"name" choice:"time" choice:"usize" choice:"csize"`
	Reverse       bool     `short:"r" long:"reverse" description:"reversed order"`
	InMemory      bool     `long:"in-memory" description:"build output in memory instead of temp files"`
	Progress      bool     `long:"progress" description:"show progress bar"`
	SkipStore     bool     `long:"skip-store" description:"skip file if stored method"`

	method      uint16
	nametable   map[string][]*ChooseFile
	zip_to_read []*zip.ReadCloser
	zipios      []ZipIO
	args        []string
}

func (cmd *ZipCmd) makewriter(zipfile *zip.Writer) {
	switch cmd.Method {
	case "zopfli":
		MakeZopfliWriter(zipfile, cmd.Level)
	case "brotli":
		MakeBrotliWriter(zipfile, cmd.Level)
	case "zstd":
		MakeZstdWriter(zipfile, cmd.Level)
	case "deflate":
		MakeDeflateWriter(zipfile, cmd.Level)
	}
}

func nameadd(nametable map[string][]*ChooseFile, name string, file *ChooseFile) {
	slog.Debug("name add", "name", name, "file", file.Name)
	if target, ok := nametable[name]; !ok {
		nametable[name] = []*ChooseFile{file}
	} else {
		nametable[name] = append(target, file)
	}
}

func (cmd *ZipCmd) copy_asis(output *zip.Writer, name string, input *ChooseFile) (err error) {
	ifp, err := input.OpenRaw()
	if err != nil {
		slog.Debug("OpenRaw", "name", name, "in-zip", input.Name, "error", err)
		return err
	}
	fh := input.Header()
	fh.Method = input.ZipFile.Method
	fh.Name = name
	wr, err := output.CreateRaw(&fh)
	if err != nil {
		slog.Error("CreateRaw", "name", name, "error", err)
		return err
	}
	written, err := io.Copy(wr, ifp)
	if err != nil {
		slog.Error("Copy(asis)", "name", name, "error", err, "written", written)
		return err
	}
	slog.Debug("Copy(asis)", "name", name, "written", written)
	return nil
}

func (cmd *ZipCmd) copy_compress_job(jobs chan<- CompressWork, name string, input *ChooseFile) (err error) {
	fh := input.Header()
	fh.Name = name
	fh.Method = cmd.method
	if input.UncompressedSize < uint64(cmd.MinSize) {
		fh.Method = zip.Store
	}
	if ismatch(name, cmd.Stored) {
		fh.Method = zip.Store
	}
	if fh.Method == zip.Store && cmd.SkipStore {
		slog.Debug("skip store", "name", name, "size", input.UncompressedSize)
		return nil
	}
	slog.Debug("store", "name", name, "size", input.UncompressedSize, "min", cmd.MinSize)
	ifp, err := input.Open()
	if err != nil {
		slog.Error("source Open", "name", name, "error", err)
		return err
	}
	myurl := ""
	if cmd.BaseURL != "" {
		myurl, err = url.JoinPath(cmd.BaseURL, name)
		if err != nil {
			slog.Error("url join", "baseurl", cmd.BaseURL, "name", name)
			ifp.Close()
			return err
		}
	}
	cw := CompressWork{
		Header: &fh,
		Reader: ifp,
		MyURL:  myurl,
	}
	jobs <- cw
	return nil
}

// validCompressLevel reports whether level is accepted for the method.
// -1 selects the library default.
func validCompressLevel(method string, level int) bool {
	switch method {
	case "deflate":
		return level >= -2 && level <= 9
	case "zopfli":
		return level >= -1 // iterations; -1 means the default (15)
	case "brotli":
		return level == -1 || (level >= 0 && level <= 11)
	case "zstd":
		return level == -1 || (level >= 1 && level <= 20)
	case "store":
		return level == -1
	}
	return false
}

func (cmd *ZipCmd) validate(args []string) (err error) {
	if cmd.Parallel == 0 {
		cmd.Parallel = uint(runtime.NumCPU())
	}
	if cmd.IndexFilename == "" {
		cmd.IndexFilename = "index.html"
	}
	method := cmd.Method
	switch cmd.Method {
	case "brotli":
		cmd.method = Brotli
		slog.Warn("incompatible compressor", "method", cmd.Method)
	case "zstd":
		cmd.method = Zstd
	case "store":
		cmd.method = zip.Store
	case "zopfli":
		cmd.method = zip.Deflate
	default:
		method = "deflate"
		cmd.method = zip.Deflate
	}
	if !validCompressLevel(method, cmd.Level) {
		return fmt.Errorf("compress-level %d is out of range for method %q", cmd.Level, cmd.Method)
	}
	return nil
}

func (cmd *ZipCmd) create_nametable(args []string) (err error) {
	lock := sync.Mutex{}
	var file_num uint
	var firstErr error
	wg := sync.WaitGroup{}
	setErr := func(e error) {
		lock.Lock()
		if firstErr == nil {
			firstErr = e
		}
		lock.Unlock()
	}
	cmd.nametable = make(map[string][]*ChooseFile, 0)
	cmd.zip_to_read = make([]*zip.ReadCloser, 0)
	for argi, dirname := range args {
		st, err := os.Stat(dirname)
		if err != nil {
			slog.Error("stat", "path", dirname, "error", err)
			setErr(err)
			continue
		}
		if st.IsDir() {
			// walk dir
			wg.Go(func() {
				err := filepath.WalkDir(dirname, func(path string, info fs.DirEntry, err1 error) error {
					if err1 != nil {
						slog.Error("walk", "path", path, "error", err1)
						return err1
					}
					if info.IsDir() {
						slog.Debug("isdir", "root", dirname, "path", path)
						return nil
					}
					if ismatch(path, cmd.Exclude) {
						slog.Debug("exclude-match", "path", path, "exclude", cmd.Exclude)
						return nil
					}
					relpath, err := filepath.Rel(dirname, path)
					if err != nil {
						slog.Error("Relpath", "root", dirname, "path", path, "error", err)
						return err
					}
					var archivepath string
					if cmd.StripRoot {
						archivepath = relpath
					} else {
						archivepath = path
					}
					archivepath = archiveName(archivepath)
					if archivepath == "" {
						slog.Warn("skip entry with empty name", "path", path)
						return nil
					}
					slog.Debug("archivepath", "root", dirname, "path", path, "apath", archivepath)
					cf, err := NewChooseFileFromDir(dirname, relpath)
					if err != nil {
						slog.Error("choose file", "root", dirname, "path", path, "error", err)
						return err
					}
					cf.ArgIndex = argi
					lock.Lock()
					nameadd(cmd.nametable, archivepath, cf)
					file_num++
					lock.Unlock()
					return nil
				})
				if err != nil {
					slog.Error("walk", "error", err)
					setErr(err)
				}
			})
		} else if filepath.Ext(dirname) == ".zip" {
			// zip file
			zipfile, err := zip.OpenReader(dirname)
			if err != nil {
				slog.Error("zip open", "name", dirname, "error", err)
				setErr(fmt.Errorf("open zip %s: %w", dirname, err))
				continue
			}
			cmd.zip_to_read = append(cmd.zip_to_read, zipfile)
			wg.Go(func() {
				for _, fi := range zipfile.File {
					if fi.FileInfo().IsDir() {
						slog.Debug("isdir", "root", dirname, "path", fi.Name)
						continue
					}
					if ismatch(fi.Name, cmd.Exclude) {
						slog.Debug("exclude-match", "path", fi.Name, "exclude", cmd.Exclude)
						continue
					}
					archivename := archiveName(fi.Name)
					if archivename == "" {
						slog.Warn("skip entry with empty name", "zip", dirname, "name", fi.Name)
						continue
					}
					cf := NewChooseFileFromZip(dirname, zipfile, fi)
					cf.ArgIndex = argi
					lock.Lock()
					nameadd(cmd.nametable, archivename, cf)
					file_num++
					lock.Unlock()
				}
			})
		} else if st.Mode().IsRegular() {
			// single file
			if ismatch(dirname, cmd.Exclude) {
				slog.Debug("exclude-match", "path", dirname, "exclude", cmd.Exclude)
				continue
			}
			filename := filepath.Base(dirname)
			root := filepath.Dir(dirname)
			cf, err := NewChooseFileFromDir(root, filename)
			if err != nil {
				slog.Error("choose file", "path", dirname, "error", err)
				setErr(err)
				continue
			}
			cf.ArgIndex = argi
			archivename := archiveName(filename)
			if archivename == "" {
				slog.Warn("skip entry with empty name", "path", dirname)
				continue
			}
			lock.Lock()
			nameadd(cmd.nametable, archivename, cf)
			file_num++
			lock.Unlock()
		}
	}
	slog.Info("waiting to generate filelist")
	wg.Wait()
	if firstErr != nil {
		for _, f := range cmd.zip_to_read {
			if err := f.Close(); err != nil {
				slog.Error("close zip", "error", err)
			}
		}
		cmd.zip_to_read = nil
		return firstErr
	}
	slog.Info("done", "names", len(cmd.nametable), "files", file_num)
	if cmd.Delete && len(args) != 1 {
		to_del := make([]string, 0)
		for k, v := range cmd.nametable {
			if len(v) == 1 {
				// came only from the first input?
				if v[0].ArgIndex == 0 {
					to_del = append(to_del, k)
				}
			}
		}
		for _, name := range to_del {
			slog.Info("remove", "name", name)
			delete(cmd.nametable, name)
		}
	}
	return nil
}

func (cmd *ZipCmd) boot_workers(wgp *sync.WaitGroup, cerr *compressError) (jobs chan CompressWork, tempdir string, err error) {
	// 0-th zipio is for passthru, 1 to N-th zipio have workers
	switch cmd.Method {
	case "zopfli":
		slog.Info("using zopfli compressor", "workers", cmd.Parallel)
	case "brotli":
		slog.Info("using brotli compressor", "workers", cmd.Parallel)
	case "zstd":
		slog.Info("using zstd compressor", "workers", cmd.Parallel)
	case "store":
		slog.Info("using no compressor", "workers", cmd.Parallel)
	case "deflate":
		slog.Info("using normal compressor", "workers", cmd.Parallel)
	}
	jobs = make(chan CompressWork, 10)
	cmd.zipios = make([]ZipIO, 0)
	if !cmd.InMemory {
		tempdir, err = os.MkdirTemp("", "")
		if err != nil {
			slog.Error("mkdirtemp", "error", err)
			return
		}
		slog.Info("tmpdir", "name", tempdir)
	}
	for i := range cmd.Parallel + 1 {
		var fi ZipIO
		if !cmd.InMemory {
			fi = NewFileZip(filepath.Join(tempdir, fmt.Sprintf("%d.zip", i)))
		} else {
			fi = NewMemZip()
		}
		cmd.zipios = append(cmd.zipios, fi)
		var wr *zip.Writer
		wr, err = fi.Writer()
		if err != nil {
			slog.Error("worker writer", "number", i)
			return
		}
		cmd.makewriter(wr)
		if i != 0 {
			wgp.Go(func() {
				CompressWorker(fmt.Sprint(i), wr, jobs, cerr)
			})
		}
	}
	return
}

// closeZipIOs closes every ZipIO and returns the first error. Closing an
// already closed ZipIO is not an error.
func closeZipIOs(ios []ZipIO) error {
	var firstErr error
	for i, z := range ios {
		if z == nil {
			continue
		}
		if err := z.Close(); err != nil {
			slog.Error("close zipio", "index", i, "zipio", z, "error", err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// closeZipIOsFunc is replaced in tests to observe when the ZipIOs are closed
// relative to the temporary directory cleanup.
var closeZipIOsFunc = closeZipIOs

func (cmd *ZipCmd) generate_sitemap(root *SiteMapRoot, zipwr *zip.Writer) error {
	if cmd.SiteMap != "" {
		slog.Info("generating sitemap", "num", len(root.SiteList))
		fh := zip.FileHeader{
			Name:     "sitemap.xml",
			Method:   zip.Deflate,
			Modified: root.LastMod(),
		}
		wr, err := zipwr.CreateHeader(&fh)
		if err != nil {
			slog.Error("create sitemap", "error", err)
			return err
		}
		xmlstr, err := xml.Marshal(root)
		if err != nil {
			slog.Error("sitemap generate error", "error", err)
			return err
		}
		written, err := wr.Write(xmlstr)
		if err != nil {
			slog.Error("write sitemap", "error", err, "written", written)
			return err
		}
		slog.Debug("sitemap written", "written", written)
		if err := zipwr.Flush(); err != nil {
			slog.Error("sitemap flush", "error", err)
			return err
		}
	}
	return nil
}

// matchesArg reports whether cf was collected from the input argument arg.
// For a single file input, Root is the parent directory and Name is the file name.
func matchesArg(cf *ChooseFile, arg string) bool {
	if cf.Root == arg {
		return true
	}
	return cf.Root == filepath.Dir(arg) && cf.Name == filepath.Base(arg)
}

func (cmd *ZipCmd) compress_process(sitemap *SiteMapRoot, misc_writer *zip.Writer, jobs chan CompressWork) (err error) {
	type processEntry struct {
		name   string
		target *ChooseFile
	}
	entries := make([]processEntry, 0, len(cmd.nametable))
	for k, v := range cmd.nametable {
		slog.Debug("process", "name", k, "num", len(v))
		var target *ChooseFile
		if cmd.NoCRC {
			target = ChooseFromNoCRC(v)
		} else if cmd.Last {
			vv := make([]*ChooseFile, 0)
			for _, i := range cmd.args {
				for _, cf := range v {
					if matchesArg(cf, i) {
						vv = append(vv, cf)
						break
					}
				}
			}
			if len(vv) != len(v) {
				slog.Error("root not found?", "args", cmd.args, "vv", vv, "v", v)
			}
			baseurl, err := url.JoinPath(cmd.BaseURL, k)
			if err != nil {
				slog.Error("cannot join url", "baseurl", cmd.BaseURL, "path", k, "error", err)
			}
			target, err = ChooseFromLast(vv, baseurl)
			if err != nil {
				slog.Error("choose", "name", k, "error", err)
				return err
			}
		} else {
			baseurl, err := url.JoinPath(cmd.BaseURL, k)
			if err != nil {
				slog.Error("cannot join url", "baseurl", cmd.BaseURL, "path", k, "error", err)
			}
			target, err = ChooseFrom(v, baseurl)
			if err != nil {
				slog.Error("choose", "name", k, "error", err)
				return err
			}
		}
		if target == nil {
			return fmt.Errorf("no candidate for %s", k)
		}
		entries = append(entries, processEntry{name: k, target: target})
	}
	// Sort before processing so the processing order is stable. The sitemap
	// order is fixed after compression, where the final entry keys are known.
	sortEntries(entries, cmd.SortBy, cmd.Reverse, func(e processEntry) entrySortKey {
		return entrySortKey{name: e.name, modified: e.target.ModTime, usize: e.target.UncompressedSize, csize: e.target.CompressedSize}
	})
	selected := make(map[string]int, 0)
	var bar *progressbar.ProgressBar
	if cmd.Progress {
		bar = progressbar.Default(int64(len(entries)), string(globalOption.Archive))
		defer bar.Close()
	}
	for _, entry := range entries {
		k, target := entry.name, entry.target
		if bar != nil {
			if err := bar.Add(1); err != nil {
				slog.Error("progressbar error", "error", err)
				bar = nil
			}
		}
		slog.Debug("choose", "name", k, "root", target.Root, "name", target.Name)
		if _, ok := selected[target.Root]; !ok {
			selected[target.Root] = 0
		}
		selected[target.Root]++
		if err := sitemap.AddFile(cmd.SiteMap, cmd.IndexFilename, k, target.ModTime); err != nil {
			slog.Error("sitemap error", "name", k, "error", err)
			return err
		}
		if cmd.UseAsIs {
			if err := cmd.copy_asis(misc_writer, k, target); err == nil {
				continue
			} else {
				slog.Debug("asis failed", "name", k, "error", err)
			}
		}
		// re-compress
		if err := cmd.copy_compress_job(jobs, k, target); err != nil {
			slog.Error("compress failed", "name", k, "error", err)
			return err
		}
	}
	slog.Info("selected", "result", selected)
	return nil
}

// sitemapFile builds sitemap.xml in a temporary zip with the command's
// compression settings and returns its entry, or nil when no sitemap is made.
func (cmd *ZipCmd) sitemapFile(root *SiteMapRoot) (*zip.File, error) {
	if cmd.SiteMap == "" {
		return nil, nil
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	cmd.makewriter(zw)
	if err := cmd.generate_sitemap(root, zw); err != nil {
		slog.Error("sitemap generate", "error", err)
		return nil, err
	}
	if err := zw.Close(); err != nil {
		slog.Error("sitemap zip close", "error", err)
		return nil, err
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		slog.Error("sitemap zip open", "error", err)
		return nil, err
	}
	for _, f := range zr.File {
		if f.Name == "sitemap.xml" {
			return f, nil
		}
	}
	return nil, fmt.Errorf("sitemap.xml missing")
}

func (cmd *ZipCmd) Execute(args []string) (err error) {
	init_log()
	if err = checkOutputArchive(); err != nil {
		slog.Error("output archive", "error", err)
		return err
	}
	cmd.args = args
	if err = cmd.validate(args); err != nil {
		return err
	}
	err = cmd.create_nametable(args)
	if err != nil {
		slog.Error("create nametable", "error", err)
		return err
	}
	closeInputs := func() error {
		var firstErr error
		for _, f := range cmd.zip_to_read {
			if err := f.Close(); err != nil {
				slog.Error("close zip", "error", err)
				if firstErr == nil {
					firstErr = err
				}
			}
		}
		cmd.zip_to_read = nil
		return firstErr
	}
	defer func() {
		_ = closeInputs()
	}()
	if len(cmd.nametable) == 0 {
		err = fmt.Errorf("no input entries")
		slog.Error("no input entries")
		return err
	}
	// boot workers
	var wgp sync.WaitGroup
	cerr := &compressError{}
	jobs, tempdir, err := cmd.boot_workers(&wgp, cerr)
	if tempdir != "" {
		defer func() {
			if err := os.RemoveAll(tempdir); err != nil {
				slog.Error("tempdir remove", "name", tempdir, "error", err)
			}
		}()
	}
	// Registered after the tempdir cleanup so all ZipIO files are closed
	// before the temporary directory is removed.
	defer func() {
		if cerr := closeZipIOsFunc(cmd.zipios); cerr != nil && err == nil {
			err = cerr
		}
	}()
	if err != nil {
		slog.Error("boot workers", "error", err)
		if jobs != nil {
			close(jobs)
			wgp.Wait()
		}
		return err
	}
	stopWorkers := sync.OnceFunc(func() {
		close(jobs)
		wgp.Wait()
	})
	defer stopWorkers()
	misc_writer, err := cmd.zipios[0].Writer()
	if err != nil {
		slog.Error("misc writer", "error", err)
		return err
	}
	// sitemap
	sitemap := SiteMapRoot{}
	if err := sitemap.initialize(); err != nil {
		slog.Error("sitemap initialize", "error", err)
		return err
	}
	if _, ok := cmd.nametable["sitemap.xml"]; ok && cmd.SiteMap != "" {
		slog.Info("disable sitemap: already exists")
		cmd.SiteMap = ""
	}
	// process nametable
	perr := cmd.compress_process(&sitemap, misc_writer, jobs)
	slog.Debug("close jobs")
	stopWorkers()
	if perr != nil {
		slog.Error("compress failed", "error", perr)
		return perr
	}
	if err = cerr.get(); err != nil {
		slog.Error("compress worker", "error", err)
		return err
	}
	slog.Debug("close zipio[0]", "zipio[0]", cmd.zipios[0])
	if err = misc_writer.Close(); err != nil {
		slog.Error("misc writer close", "error", err)
		return err
	}
	if err = cmd.zipios[0].Close(); err != nil {
		slog.Error("0-th zipio close", "error", err)
		return err
	}
	slog.Info("wait done")
	fileinzips := make([]*zip.File, 0)
	for idx, z := range cmd.zipios {
		reader, err := z.Reader()
		if err != nil {
			slog.Error("open reader", "error", err, "idx", idx, "zipio", z)
			return err
		}
		fileinzips = append(fileinzips, reader.File...)
	}
	sortEntries(fileinzips, cmd.SortBy, cmd.Reverse, func(f *zip.File) entrySortKey {
		return entrySortKey{name: f.Name, modified: f.Modified, usize: f.UncompressedSize64, csize: f.CompressedSize64}
	})
	// Order the sitemap URLs by the final archive order, then add the sitemap
	// entry itself to that order with its real size and timestamp.
	names := make([]string, 0, len(fileinzips))
	for _, f := range fileinzips {
		names = append(names, f.Name)
	}
	sitemap.reorder(names)
	smFile, err := cmd.sitemapFile(&sitemap)
	if err != nil {
		slog.Error("sitemap file", "error", err)
		return err
	}
	if smFile != nil {
		fileinzips = append(fileinzips, smFile)
		sortEntries(fileinzips, cmd.SortBy, cmd.Reverse, func(f *zip.File) entrySortKey {
			return entrySortKey{name: f.Name, modified: f.Modified, usize: f.UncompressedSize64, csize: f.CompressedSize64}
		})
	}
	slog.Info("all files", "num", len(fileinzips))
	target := string(globalOption.Archive)
	out, err := newOutputFile(target, outputMode(target, globalOption.Self))
	if err != nil {
		return err
	}
	zipfile, err := prepare_output(out, globalOption.Self)
	if err != nil {
		slog.Error("prepare output", "path", globalOption.Archive, "error", err)
		out.Abort()
		return err
	}
	cmd.makewriter(zipfile)
	if err = ZipPassThru(zipfile, fileinzips); err != nil {
		slog.Error("ZipPassthru", "error", err)
		out.Abort()
		return err
	}
	if err = zipfile.Close(); err != nil {
		slog.Error("close zipfile", "error", err)
		out.Abort()
		return err
	}
	// Close the input readers before renaming so the rename over an input file
	// succeeds on platforms that refuse to replace open files (for example Windows).
	if err = closeInputs(); err != nil {
		out.Abort()
		return err
	}
	if err = out.Commit(); err != nil {
		return err
	}
	return nil
}
