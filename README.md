![CI status](https://github.com/wtnb75/ziphttp/actions/workflows/main.yml/badge.svg)

# ziphttp: A simple HTTP server for serving files from a ZIP archive

ziphttp is a lightweight and easy-to-use HTTP server that allows you to serve static files from a ZIP archive over the internet. It's perfect for sharing files without setting up a full web server. It also includes CLI commands to create, inspect and convert ZIP archives.

## Features

- **Serves files from a ZIP archive**: ziphttp serves files from a ZIP archive directly over HTTP without extracting them to disk.
- **Serves compressed files with lowest CPU load**: ziphttp sends the compressed data as-is when the client accepts it.
- **Client-side cache friendly**: responses carry an `ETag` based on the entry checksum and support conditional GET.
- **Zopfli/Brotli/Zstd support**: compression methods work in every build, including `CGO_ENABLED=0` release binaries and container images.
- **Make single executable**: ziphttp can create a self-extracting zip with itself. The generated binary runs the web server using its own contents.
- **Small footprint**: the container image is under 15MB.

## Content-Type

The `Content-Type` of a response comes from the ZIP entry's comment when the
comment is a media type with a `type/subtype` form, such as
`text/plain; charset=utf-8`. A comment without `/` (for example `hello` or
`v1.0`) is ignored and the type is determined from the file extension.

## URL prefix and response headers

`--addprefix /app` serves the archive only under that prefix: `/app/` and
`/app` (the index) are served, while paths outside the prefix are `404`. The
prefix matches on a path separator, so `/appx.txt` is not served.

`-H 'Name: value'` adds a response header. It is applied to successful
responses (`200`, `301` and `304`) and not to error responses (`404`, `405` and
`500`), so a `Cache-Control` value is not cached for an error response.

## Installation

from release: download a binary from [releases](https://github.com/wtnb75/ziphttp/releases)

```sh
# export GH_TOKEN=.... <- set your token or run "gh auth login"
# version=$(gh release list -R wtnb75/ziphttp -L 1 --json name -q '.[].name')
# gh release download -R wtnb75/ziphttp ${version} -p "*$(uname -s)_$(uname -m)"
# chmod +x ziphttp_$(uname -s)_$(uname -m)
```

from source

```sh
# go install github.com/wtnb75/ziphttp@main
```

from docker

```sh
# docker pull ghcr.io/wtnb75/ziphttp:main
```

The container runs as the non-root user `65534:65534`. When a bind mount needs
write access and the permissions are not enough, pass `--user` with the owner
of the mount:

```sh
# docker run --user "$(id -u):$(id -g)" -v "$PWD:/data" ghcr.io/wtnb75/ziphttp:main zip --in-memory -f /data/site.zip /data/public
```

The image has no `/tmp` directory, so the `zip` command needs `--in-memory`
when it runs in the container.

## Quick start

```sh
# serve a zip file on port 8888
ziphttp webserver -f your-zip.zip -l :8888

# create an optimized zip (strip the root directory name)
ziphttp zip -f site.zip -s public/

# merge, deduplicate and sort zip files
ziphttp zipsort -f merged.zip a.zip b.zip --sort-by name

# make a single self-extracting executable and run it
ziphttp zip -f newserver --self public/
./newserver webserver --self -l :8888

# load a zip into memory, or reload it on change
ziphttp webserver -f your-zip.zip --in-memory
ziphttp webserver -f your-zip.zip --autoreload
kill -HUP <pid>
```

## Excluding and removing entries

`--exclude` applies to every input, including single-file arguments.

`--delete` uses the first input as the base and skips entries that come only
from the first input, so files removed from the later inputs are left out:

```sh
# old/ is the base; entries only in old/ are skipped
ziphttp zip -f site.zip --delete old/ new/
```

## Entry order

`zip` and `zipsort` sort entries by name when `--sort-by` is omitted or `none`.
`--reverse` reverses the order. With `--sort-by time`, `usize` or `csize`,
entries that have the same value are sorted by name in ascending order. Entries
in `sitemap.xml` use the same order, so the output is the same on every run.

## Sitemap

`zip --sitemap URL` writes a `sitemap.xml` listing every entry. `--index` sets
the index filename whose URL suffix is dropped from the sitemap URLs (default:
`index.html`); use the same value as the `webserver --index` that serves the
archive.

```sh
ziphttp zip -f site.zip --sitemap https://example.com/ --index top.html public/
```

## OpenTelemetry

`--opentelemetry` adds OpenTelemetry tracing to the web server. The option only
works in binaries built with `-tags otel`; without the tag it is unsupported.
If initializing OpenTelemetry fails (including the unsupported build), the
server logs an error saying that observability is disabled and keeps serving
without tracing. Reaching the collector is not checked at startup, so an
unreachable collector does not stop the server.

## Documentation

Detailed documentation is in the [wiki](https://github.com/wtnb75/ziphttp/wiki):

- [Command usage](https://github.com/wtnb75/ziphttp/wiki/Usage-Commands) — `webserver`, `zip`, `zipsort`, `ziplist`, `zip2gzip`, `testlink`, `install-skill`
- [Cookbook](https://github.com/wtnb75/ziphttp/wiki/Usage-Cookbook) — hugo, Pagefind search, docker compose + traefik, flutter and more
- [Option reference](https://github.com/wtnb75/ziphttp/wiki/Reference-Options) — every command option and environment variable
- [Archive internals](https://github.com/wtnb75/ziphttp/wiki/Internals-Archives) — archive loading, entry selection, reload, conditional GET
- [Compression internals](https://github.com/wtnb75/ziphttp/wiki/Internals-Compression) — compression methods and `Content-Encoding` selection
- [Security](https://github.com/wtnb75/ziphttp/wiki/Internals-Security) — attack surface and existing defenses
