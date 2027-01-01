package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/jessevdk/go-flags"
)

var globalOption struct {
	Verbose bool           `short:"v" long:"verbose" description:"show verbose logs"`
	Quiet   bool           `short:"q" long:"quiet" description:"suppress logs"`
	JsonLog bool           `long:"json-log" description:"use json format for logging"`
	Archive flags.Filename `short:"f" long:"archive" description:"archive file (input: webserver, ziplist, zip2gzip; output: zip, zipsort)" env:"ZIPHTTP_ARCHIVE"`
	Self    bool           `long:"self" description:"use executable zip (input: webserver, ziplist, zip2gzip; prepended to output: zip, zipsort)" env:"ZIPHTTP_SELF"`
}

// archiveOption is the -f/--archive option of the parser run in progress. It
// lets commands tell an explicit -f from a value taken from ZIPHTTP_ARCHIVE.
var archiveOption *flags.Option

// checkOutputArchive rejects an output archive that comes only from
// ZIPHTTP_ARCHIVE. zip and zipsort write to -f, so an archive name inherited
// from the environment (for example one set up for webserver) must be given
// explicitly with -f instead.
func checkOutputArchive() error {
	if archiveOption == nil || !archiveOption.IsSetDefault() || globalOption.Archive == "" {
		return nil
	}
	return fmt.Errorf("refusing to write output to ZIPHTTP_ARCHIVE (%s): specify the output with -f", globalOption.Archive)
}

func archiveFilename() string {
	if globalOption.Self {
		res, err := os.Executable()
		if err != nil {
			slog.Error("self name", "error", err)
			panic(err)
		}
		return res
	}
	return string(globalOption.Archive)
}

func init_log() {
	var level = slog.LevelInfo
	if globalOption.Verbose {
		level = slog.LevelDebug
	} else if globalOption.Quiet {
		level = slog.LevelWarn
	}
	slog.SetLogLoggerLevel(level)
	if globalOption.JsonLog {
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: level})))
	}
}

type SubCommand struct {
	Name  string
	Short string
	Long  string
	Data  any
}

func realMain() int {
	var err error
	commands := []SubCommand{
		{Name: "webserver", Short: "boot webserver", Long: "boot zipweb", Data: &WebServer{}},
		{Name: "ziplist", Short: "list zip names", Long: "list zip names", Data: &ZipList{}},
		{Name: "zip2gzip", Short: "extract from zip", Long: "extract files from zip without decompress", Data: &ZiptoGzip{}},
		{Name: "testlink", Short: "test link rewrite", Long: "test rewrite link to relative", Data: &LinkCommand{}},
		{Name: "zipsort", Short: "merge and sort zip", Long: "merge zip files, remove duplicate entries, and sort them", Data: &ZipSort{}},
		{Name: "zip", Short: "create zip", Long: "create new archive from dir/file/zip", Data: &ZipCmd{}},
		{Name: "install-skill", Short: "install skill", Long: "install ziphttp skill to user environment", Data: &InstallSkillCmd{}},
		{Name: "version", Short: "show version", Long: "show version and exit", Data: &VersionCmd{}},
	}
	parser := flags.NewParser(&globalOption, flags.Default)
	for _, cmd := range commands {
		_, err = parser.AddCommand(cmd.Name, cmd.Short, cmd.Long, cmd.Data)
		if err != nil {
			slog.Error(cmd.Name, "error", err)
			return -1
		}
	}
	archiveOption = parser.FindOptionByLongName("archive")
	defer func() {
		archiveOption = nil
	}()
	if _, err := parser.Parse(); err != nil {
		var ferr *flags.Error
		if errors.As(err, &ferr) {
			if ferr.Type == flags.ErrHelp {
				return 0
			}
			return 1
		}
		slog.Error("error exit", "error", err)
		return 1
	}
	return 0
}

func main() {
	os.Exit(realMain())
}
