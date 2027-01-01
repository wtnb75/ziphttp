---
name: ziphttp
description: 'Use ziphttp CLI commands to create zip archives, list entries, serve archives over HTTP, extract gzip files, rewrite links, and sort archives. Use when: operating zip files from the command line, validating archive contents, or running zip-backed web hosting.'
argument-hint: 'Describe your goal (create/list/serve/extract/sort/rewrite/install), input files, and expected output'
---

# ziphttp Command Operations

## What This Skill Does

This skill helps you run `ziphttp` commands effectively for day-to-day archive operations:
- Create or update archives
- Inspect archive entries
- Serve archive content as a website
- Extract compressed entries as gzip files
- Rewrite links for static site compatibility
- Merge, deduplicate and reorder archive entries
- Install this skill file

## When to Use

- You need to package files into a zip archive with compression controls
- You want to inspect archive content quickly from CLI
- You want to host static content directly from a zip file
- You need to transform or optimize an existing archive

## Required Inputs

Provide these before running commands:
1. Task goal (`create`, `list`, `serve`, `extract`, `sort`, `rewrite`, or `install`)
2. Archive path (`-f` / `--archive`) or `--self` behavior
3. Source files or directories (when creating archives)
4. Target options (port, compression method, filters, output style)

## Command Map

- `ziphttp zip`: create or update an archive from files/dirs/other zips
- `ziphttp ziplist`: list entries in the target archive (`<method> <name> <compressed> <uncompressed> <comment>`)
- `ziphttp webserver`: serve archive files over HTTP
- `ziphttp zip2gzip`: write gzip-compressed entries (`<name>.gz`) from a zip archive as files or a tar
- `ziphttp zipsort`: merge archives, remove duplicate entries and reorder them into a new archive
- `ziphttp testlink`: rewrite HTML links relative to a base URL and print the result to stdout
- `ziphttp install-skill`: install this skill file to `~/.copilot/skills/<name>`
- `ziphttp version`: print version and exit

## Standard Workflow

1. Confirm global options and archive target.
- Use `-f <archive.zip>` for explicit archive path.
- Use `--self` only when operating on executable-embedded archives.
- Add `-v` for debug logs or `-q` for quieter output.

2. Validate command help before execution.
- Run `ziphttp --help` for global options.
- Run `ziphttp <subcommand> --help` for command-specific flags.

3. Execute the operation.
- For archive creation: run `ziphttp -f site.zip zip -s public/`.
- For listing: run `ziphttp -f site.zip ziplist`.
- For serving: run `ziphttp -f site.zip webserver -l :3000`.
- For extraction: run `ziphttp -f site.zip zip2gzip` in the output directory.
- For sorting: run `ziphttp zipsort -f sorted.zip site.zip other.zip --sort-by name` (`-f` is the output, inputs are arguments).
- For link rewriting: run `ziphttp testlink --url http://example.com/base/page.html page.html`.
- For installing the skill: run `ziphttp install-skill --dest-base ./skills --force`.

4. Verify the result.
- Check exit status and error messages.
- Re-run `ziplist` to confirm expected entries after write/sort operations.
- For web serving, validate key routes with `curl` or browser checks.

5. Troubleshoot with focused retries.
- If archive open fails, verify path and permissions.
- If output is unexpected, rerun with `-v` and reduced option set.
- If behavior differs by subcommand, isolate with minimal input files.

## Decision Rules

- Use `zip` when you are building or merging archive content.
- Use `zipsort` when you need to merge archives, remove duplicate entries or change the entry order; `-f` is the output archive and inputs are arguments, so the input archives are never modified.
- Use `zip2gzip` when you want gzip files for existing zip entries without decompressing and recompressing; it writes files into the current directory, or one tar with `-t`.
- Use `testlink` when static HTML links must be made relative to a base URL; `--url` is required.
- Use `webserver` for runtime content delivery directly from archive files.
- Use `install-skill` to copy this SKILL.md into the skills directory.

## Command Details

### `ziplist`

- Reads the archive given by `-f` or `--self` and prints one line per entry: method prefix, name, compressed size, uncompressed size, comment.
- Method prefix: `S` store, `D` deflate, `B` brotli, `Z` zstd, `b` bzip2, `L` lzma, `X` xz, `J` jpeg, `M` mp3, `W` webpack, `/` directory, `?` unknown.

### `zip2gzip`

- Reads the archive given by `-f` or `--self` and writes files into the current directory. It does not write a stream to stdout.
- A deflate entry `path/x.html` becomes `path/x.html.gz` (gzip header and trailer added around the compressed data, no recompression).
- Other compressed entries are written as raw data with an extension such as `.br`, `.zstd` or `.lzma`.
- Store entries and entries without a known compressed extension are skipped unless `-a`/`--all` is given; then they keep their original name. `zip` stores files smaller than `--min-size` (default 512 bytes), so those need `-a`.
- `-t <file>` writes all emitted entries into one tar; `-t -` writes the tar to stdout. `--tar-format GNU|PAX|USTAR` selects the tar format.
- Positional arguments are file name patterns to select entries.

### `zipsort`

- `-f <archive.zip>` is the output archive; inputs are positional arguments. An output name that comes only from `ZIPHTTP_ARCHIVE` is refused, so pass `-f` explicitly.
- Merges the input archives, keeps one entry per name (the same selection rule as `zip`), drops directories and empty names, and writes the sorted result to `-f`.
- Sorting: `--sort-by name|time|usize|csize|none` (`time` is oldest first), `--reverse` flips the order, `--strip-prefix <prefix>` removes prefixes from entry names, `-x/--exclude <pattern>` excludes entries.
- With no input archives it exits non-zero and leaves the output unchanged.

### `testlink`

- `--url <base-url>` is required for rewriting; it is the URL of the page being processed and the base used to resolve links. Without it links are left unchanged.
- Reads each HTML/HTM file given as a positional argument, rewrites links that point to the same host into relative paths, and prints the result to stdout. Files with other extensions are copied to stdout unchanged.

### `install-skill`

- Writes this SKILL.md (embedded in the binary) to `~/.copilot/skills/ziphttp/SKILL.md`.
- `--dest-base <dir>` changes the base directory (default `~/.copilot/skills`), `--name <name>` changes the skill directory name, `--force` overwrites an existing SKILL.md (without it, an existing file is an error).

### `webserver`

- `-H "Name: value"` adds a custom response header and can be given more than once.
- `--directory-redirect` answers `/dir` with 301 to `/dir/` when `dir/index.html` exists.

## Examples

Run these in a directory that contains `public/` (with `index.html`) and `page.html`:

```sh
# create an archive, stripping the root directory name
ziphttp -f site.zip zip -s public/
# create another archive from the same directory (to merge with zipsort)
ziphttp -f other.zip zip -s public/

# list entries: method prefix, name, compressed size, uncompressed size, comment
ziphttp -f site.zip ziplist

# serve on port 3000 with a custom response header and directory redirects
ziphttp webserver -f site.zip -l :3000 -H "X-Frame-Options: DENY" --directory-redirect

# write gzip files for deflate entries into the current directory
ziphttp -f site.zip zip2gzip
# write every entry into one tar (use -t - for stdout)
ziphttp -f site.zip zip2gzip -a -t bundle.tar

# merge, deduplicate and sort into a new archive (-f is the output)
ziphttp zipsort -f sorted.zip site.zip other.zip --sort-by name

# rewrite links in an HTML file relative to the base URL (--url is required)
ziphttp testlink --url http://example.com/base/page.html page.html

# install this skill file (default destination: ~/.copilot/skills/ziphttp/SKILL.md)
ziphttp install-skill --dest-base ./skills --force
```

## Completion Checklist

- Chosen subcommand matches the requested task
- Command includes correct archive target (`-f` or `--self`)
- Relevant help output was checked before execution
- Expected output is validated (entries, HTTP responses, or transformed files)
- Verbose logs reviewed when diagnosing failures

## Example Prompts

- "Use ziphttp to package `public/` into `site.zip` with brotli compression and show verification steps."
- "List all files in `assets.zip` and explain the meaning of each output column."
- "Run ziphttp webserver for `hugo.zip` and give me a quick endpoint check plan."
