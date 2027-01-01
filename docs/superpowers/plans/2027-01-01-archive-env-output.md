# Archive Environment Output Guard Implementation Plan

**Goal:** `zip` and `zipsort` must not write their output to the file named by `ZIPHTTP_ARCHIVE` unless `-f` was given explicitly, while `webserver`, `ziplist`, `zip2gzip` keep using it as input. Document the per-command meaning of `-f`, `--self`, `--in-memory`.

**Architecture:** Capture the `-f/--archive` `*flags.Option` from the parser in `realMain` and expose whether it came from the environment (go-flags `IsSetDefault()` is true when `-f` was not given explicitly). `zip` and `zipsort` check this at the start of `Execute` and return an error before reading or writing anything.

**Tech Stack:** Go 1.25, go-flags, stdlib `testing`, `go-task`.

## Task 1: Reject `ZIPHTTP_ARCHIVE` as output destination in `zip` and `zipsort`

**Files:**
- Modify: `main.go`
- Modify: `zipcmd.go`
- Modify: `zipsort.go`
- Test: `main_test.go`, `zipcmd_test.go`, `zipsort_test.go`, `ziplist_test.go`, `ziptogzip_test.go`, `webserver_test.go`

**Steps:**
- [x] Add package-level `archiveOption *flags.Option` in `main.go`, set in `realMain` via `parser.FindOptionByLongName("archive")` before `Parse` and cleared with `defer`.
- [x] Add `checkOutputArchive() error` in `main.go`: returns an error when `archiveOption != nil && archiveOption.IsSetDefault() && globalOption.Archive != ""` (value from `ZIPHTTP_ARCHIVE`), naming the env var and asking for `-f`.
- [x] Call `checkOutputArchive()` at the top of `ZipCmd.Execute` (before `validate`) and `ZipSort.Execute` (before opening inputs). Return the error.
- [x] Update option descriptions: global `-f` (input for webserver/ziplist/zip2gzip, output for zip/zipsort), global `--self` (executable as input for reading commands, prepended to output for zip/zipsort), `ZipCmd.InMemory` (build output in memory instead of temp files), `WebServer.InMemory` (load zip to memory).
- [x] Tests (write first):
  - `zip` and `zipsort` with only `ZIPHTTP_ARCHIVE` exit non-zero and leave the env-named file byte-identical, with no temp files left.
  - `zip` and `zipsort` with `ZIPHTTP_ARCHIVE` and explicit `-f` write to the `-f` path and leave the env-named file unchanged.
  - `ziplist` and `zip2gzip` with only `ZIPHTTP_ARCHIVE` use it as input and succeed; `webserver` with only `ZIPHTTP_ARCHIVE` tries to open the env-named file (fails with that path in the error).
  - `--help` output of root, `zip`, `webserver` includes the per-command meanings of `-f`, `--self`, `--in-memory`.
- [x] Update `README.md` with the per-command meanings and the `ZIPHTTP_ARCHIVE` output restriction.
- [x] Run `deskil solo run test`, `deskil solo run lint`, `deskil solo run fmt`.
