package main

import (
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
)

func TestArchive(t *testing.T) {
	defer func() {
		globalOption.Archive = ""
		globalOption.Self = false
	}()
	globalOption.Archive = "hello.zip"
	globalOption.Self = false
	if archiveFilename() != "hello.zip" {
		t.Error("hello.zip")
	}
}

func TestSelf(t *testing.T) {
	defer func() {
		globalOption.Archive = ""
		globalOption.Self = false
	}()
	globalOption.Archive = "hello.zip"
	globalOption.Self = true
	if archiveFilename() == "hello.zip" {
		t.Error("hello.zip(false)")
	}
}

func TestInitLogQuietAndJSON(t *testing.T) {
	old := globalOption
	oldDefault := slog.Default()
	t.Cleanup(func() {
		globalOption = old
		slog.SetDefault(oldDefault)
	})
	globalOption.Quiet = true
	globalOption.Verbose = false
	globalOption.JsonLog = false
	init_log()
	globalOption.JsonLog = true
	init_log()
}

func runcmd_test(t *testing.T, args []string, rval int) (string, string) {
	t.Helper()
	oldargs := os.Args
	oldstdout := os.Stdout
	oldstderr := os.Stderr
	oldglobalopts := globalOption
	defer func() {
		os.Args = oldargs
		os.Stdout = oldstdout
		os.Stderr = oldstderr
		globalOption = oldglobalopts
	}()
	stdio_r, stdio_w, err := os.Pipe()
	if err != nil {
		t.Error("pipe")
		return "", ""
	}
	stderr_r, stderr_w, err := os.Pipe()
	if err != nil {
		t.Error("pipe")
		return "", ""
	}
	os.Stdout = stdio_w
	os.Stderr = stderr_w
	os.Args = args
	res := realMain()
	if res != rval {
		t.Error("return value", "expected", rval, "actual", res)
	}
	if err = stdio_w.Close(); err != nil {
		t.Error("write close(stdout)")
	}
	if err = stderr_w.Close(); err != nil {
		t.Error("write close(stderr)")
	}
	stdout_output, err := io.ReadAll(stdio_r)
	if err != nil {
		t.Error("readall(stdout)")
	}
	if err = stdio_r.Close(); err != nil {
		t.Error("read close(stdout)")
	}
	stderr_output, err := io.ReadAll(stderr_r)
	if err != nil {
		t.Error("readall(stderro)")
	}
	if err = stderr_r.Close(); err != nil {
		t.Error("read close(stderr)")
	}
	stdout := string(stdout_output)
	stderr := string(stderr_output)
	t.Log("output", "stdout", stdout, "stderr", stderr)
	return stdout, stderr
}

func TestHelp(t *testing.T) {
	stdout, _ := runcmd_test(t, []string{"ziphttp", "--help"}, 0)
	if !strings.Contains(stdout, "ziphttp") {
		t.Error("no help")
	}
	if !strings.Contains(stdout, "--verbose") {
		t.Error("no --verbose option")
	}
	if !strings.Contains(stdout, "--json-log") {
		t.Error("no --json-log option")
	}
}

func TestWebServerHelp(t *testing.T) {
	stdout, _ := runcmd_test(t, []string{"ziphttp", "webserver", "--help"}, 0)
	if !strings.Contains(stdout, "index.html") {
		t.Error("help does not contains --indexname")
	}
}

func TestHelpOptionMeanings(t *testing.T) {
	cases := []struct {
		name  string
		args  []string
		wants []string
	}{
		{
			name: "root",
			args: []string{"ziphttp", "--help"},
			wants: []string{
				"archive file (input: webserver, ziplist, zip2gzip; output: zip, zipsort)",
				"use executable zip (input: webserver, ziplist, zip2gzip; prepended to output: zip, zipsort)",
			},
		},
		{
			name: "zip",
			args: []string{"ziphttp", "zip", "--help"},
			wants: []string{
				"archive file (input: webserver, ziplist, zip2gzip; output: zip, zipsort)",
				"build output in memory instead of temp files",
				"skip entries only in the first input (the first input is the base)",
			},
		},
		{
			name: "zipsort",
			args: []string{"ziphttp", "zipsort", "--help"},
			wants: []string{
				"archive file (input: webserver, ziplist, zip2gzip; output: zip, zipsort)",
			},
		},
		{
			name: "webserver",
			args: []string{"ziphttp", "webserver", "--help"},
			wants: []string{
				"load zip to memory",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stdout, _ := runcmd_test(t, tc.args, 0)
			norm := strings.Join(strings.Fields(stdout), " ")
			for _, want := range tc.wants {
				if !strings.Contains(norm, want) {
					t.Errorf("help does not contain %q: %s", want, norm)
				}
			}
		})
	}
}

func TestNoCommand(t *testing.T) {
	stdout, stderr := runcmd_test(t, []string{"ziphttp"}, 1)
	if stdout != "" {
		t.Error("unexpected stdout", stdout)
	}
	if !strings.Contains(stderr, "Please specify") {
		t.Error("no subcommand")
	}
	if !strings.Contains(stderr, " zip") {
		t.Error("zip")
	}
	if !strings.Contains(stderr, " webserver") {
		t.Error("webserver")
	}
	if !strings.Contains(stderr, " install-skill") {
		t.Error("install-skill")
	}
}

func TestUnknownArgument(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"unknown option", []string{"ziphttp", "--no-such-option"}, "unknown flag"},
		{"unknown command", []string{"ziphttp", "no-such-command"}, "Unknown command"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr := runcmd_test(t, tt.args, 1)
			if stdout != "" {
				t.Error("unexpected stdout", stdout)
			}
			if !strings.Contains(stderr, tt.want) {
				t.Error("missing error", tt.want, stderr)
			}
		})
	}
}

func TestRuntimeErrorNoHelp(t *testing.T) {
	stdout, stderr := runcmd_test(t, []string{"ziphttp", "--archive", "not-found.zip", "zip2gzip", "--tar", "-"}, 1)
	if stdout != "" {
		t.Error("unexpected stdout", stdout)
	}
	if stderr == "" {
		t.Error("no error on stderr")
	}
}

func TestVersionCommand(t *testing.T) {
	stdout, _ := runcmd_test(t, []string{"ziphttp", "version"}, 0)
	if !strings.Contains(stdout, "ziphttp") {
		t.Error("missing command name")
	}
	if !strings.Contains(stdout, version) {
		t.Error("missing version", stdout)
	}
}

func TestVersionCommandFull(t *testing.T) {
	stdout, _ := runcmd_test(t, []string{"ziphttp", "version", "--full-version"}, 0)
	if !strings.Contains(stdout, "hash") {
		t.Error("missing hash", stdout)
	}
	if !strings.Contains(stdout, commit) {
		t.Error("missing commit", stdout)
	}
	if !strings.Contains(stdout, date) {
		t.Error("missing date", stdout)
	}
}
