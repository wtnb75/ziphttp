![CI status](https://github.com/wtnb75/ziphttp/actions/workflows/main.yml/badge.svg)

# ziphttp: A simple HTTP server for serving files from a ZIP archive

ziphttp is a lightweight and easy-to-use HTTP server that allows you to serve static files from a ZIP archive over the internet. It's perfect for sharing files without setting up a full web server.

## Features

- **Serves files from a ZIP archive**: ziphttp extracts files from a ZIP archive and serves them via HTTP.
- **Easy to use**: Simply provide the path to your ZIP file, and ziphttp will start serving it on a specified port.
- **Supports multiple files and directories**: You can access individual files within the ZIP archive.
- **Cross-platform**: Works on Windows, macOS, and Linux.
- **Serves compressed files with lowest CPU load**: ziphttp send contents without decompress stream if it is acceptable.
- **Small footprint**: size of container image is only <15MB. serving files are also compressed as you can see.
- **Make single executable**: ziphttp can create self-extract zip with ziphttp itself. generated binary runs webserver using its own contents.
- **Client-side Cache friendly**: ziphttp serves static files, send response with `ETag` header based on checksum value in zip file. ziphttp supports conditional GET with `If-None-Match` header.
- **Zopfli/Brotli/Zstd support**: ziphttp supports normal deflate, zopfli, brotli and zstd compression in every build, including the `CGO_ENABLED=0` release binaries and container images.

## Installation

from release: download binary from [releases](https://github.com/wtnb75/ziphttp/releases)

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

## Run

- serve a zipfile on port 8888
    - `ziphttp webserver -f your-zip.zip -l :8888`
- optimize zip with zopfli compression
    - `ziphttp zip -f new-zip.zip [directory or file or .zip]...`
- merge zip files, remove duplicate entries and sort them (`--sort-by time` is oldest first, `--reverse` flips the order)
    - `ziphttp zipsort -f merged.zip a.zip b.zip --sort-by name`
- make single executable binary contains zip and the server
    - `ziphttp zip -f newserver --self [directory or file or .zip]...`
- boot the binary
    - `./newserver webserver --self -l :8888`
- load zip in-memory. no storage access required after initialize was finished
    - `ziphttp webserver -f your-zip.zip -l :8888 --in-memory`
    - `./newserver webserver --self --in-memory -l :8888`
- reload zip
    - `kill -HUP <pid>`
- autoreload (detect zip file changed -> reload)
    - `ziphttp webserver -f your-zip.zip --autoreload`
- serve `*.gz` URL (`x.gz` sends deflate entry `x` as gzip; enabled by default, a real `x.gz` entry is preferred)
    - `ziphttp webserver -f your-zip.zip -l :8888`
    - disable it with `--no-support-gz` (`--support-gz` is kept for compatibility)
    - `ziphttp webserver -f your-zip.zip -l :8888 --no-support-gz`
- add custom response headers (`-H` can be given more than once)
    - `ziphttp webserver -f your-zip.zip -l :8888 -H "X-Frame-Options: DENY"`
- redirect `/dir` to `/dir/` when `dir/index.html` exists
    - `ziphttp webserver -f your-zip.zip -l :8888 --directory-redirect`
- list entries in a zip file (method prefix, name, compressed size, uncompressed size, comment; `S` store, `D` deflate, `B` brotli, `Z` zstd, `/` directory)
    - `ziphttp ziplist -f your-zip.zip`
- extract compressed entries from a zip file without recompression
    - `ziphttp zip2gzip -f your-zip.zip` writes `<name>.gz` for deflate entries into the current directory; `-a` adds other entries, `-t out.tar` writes one tar, `-t -` writes it to stdout
- rewrite HTML links relative to a base URL (`--url` is required; the result is printed to stdout)
    - `ziphttp testlink --url http://example.com/base/page.html page.html`
- install the ziphttp skill file to `~/.copilot/skills/ziphttp/SKILL.md` (`--dest-base`, `--name`, `--force`)
    - `ziphttp install-skill`

## Shared option meanings

Some options mean different things depending on the command:

- `-f` / `--archive` (and `ZIPHTTP_ARCHIVE`) is the input archive for `webserver`, `ziplist` and `zip2gzip`, and the output archive for `zip` and `zipsort`. `zip` and `zipsort` refuse an output name that comes only from `ZIPHTTP_ARCHIVE` (for example one set up for `webserver`) and require an explicit `-f`.
- `--self` uses the running executable as the input archive for `webserver`, `ziplist` and `zip2gzip`. For `zip` and `zipsort`, it prepends the executable to the output to make a self-extracting zip.
- `--in-memory` loads the archive into memory for `webserver`. For `zip`, it builds the output in memory instead of temporary files.

# CookBook

## hugo

- build static site to public/
    - `hugo --minify`
- archive static site to single .zip
    - `ziphttp zip -f hugo.zip -s public/`
- serve static site -> http://localhost:3000/
    - `ziphttp webserver -f hugo.zip`
- or self-extract .zip and run -> http://localhost:3000/
    - `ziphttp zip -f hugo.run -s public/ --self`
    - `./hugo.run webserver --self`
- make brotli encoded file. it is not compatible with normal zip files.
    - `ziphttp zip -f hugo-br.zip --method=brotli --skip-store hugo.zip`
- serve static site supports brotli
    - `ziphttp webserver -f hugo.zip --add hugo-br.zip`

as docker:

```Dockerfile
FROM alpine:3 AS build
RUN apk add hugo
ADD https://github.com/wtnb75/ziphttp/releases/latest/download/ziphttp_Linux_x86_64 /ziphttp
RUN chmod 755 /ziphttp
COPY . /app
RUN cd /app && hugo --minify && /ziphttp zip --self -f /hugo.run -s public/

FROM scratch
COPY --from=build /hugo.run /
EXPOSE 3000
ENTRYPOINT ["/hugo.run"]
CMD ["webserver", "--self"]
```

## site search with pagefind

[Pagefind](https://pagefind.app/) builds a full-text search index at site build time and searches in the browser. No server-side API is needed, so the generated index is served by ziphttp like any other static file.

- build static site to public/
    - `hugo --minify`
- create the search index in public/pagefind/
    - `npx pagefind --site public`
- archive static site to single .zip
    - `ziphttp zip -f hugo.zip -s public/`
- serve static site -> http://localhost:3000/
    - `ziphttp webserver -f hugo.zip`
- add a search box to the page (in hugo, put it in a partial used by your layout)
    ```html
    <link rel="stylesheet" href="/pagefind/pagefind-ui.css">
    <div id="search"></div>
    <script src="/pagefind/pagefind-ui.js"></script>
    <script>
      window.addEventListener("DOMContentLoaded", () => {
        new PagefindUI({ element: "#search" });
      });
    </script>
    ```
- Pagefind indexes each page with the language of its `<html lang="...">` attribute, so Japanese and English pages in one site share a single index and both can be searched.

Limitations and workaround:

- Pagefind does not support typo tolerance: a misspelled word does not match.
- Pagefind treats full-width and half-width characters as different characters, so `ＡＢＣ` does not match `ABC`.
- Normalize the search term to NFKC with the `processTerm` option so that full-width input matches half-width text in the index.
    ```js
    new PagefindUI({
      element: "#search",
      processTerm: (term) => term.normalize("NFKC"),
    });
    ```

## docker compose + traefik

```yaml
services:
  traefik:
    image: traefik:v2
    volumes:
    - /var/run/docker.sock:/var/run/docker.sock:ro
    command:
    - --providers.docker=true
    - --providers.docker.exposedbydefault=false
    - --entrypoint.web.address=:80
    network_mode: host
  static:   # http://localhost/static/
    image: ghcr.io/wtnb75/ziphttp:main
    volumes:
    - ./path/to/zip/dir:/zip:ro
    environment:
      ZIPHTTP_ARCHIVE: /zip/archive.zip
    command:
    - webserver
    - --addprefix
    - /static
    labels:
      traefik.enable: "true"
      traefik.http.services.static.loadbalancer.server.port: "3000"
      traefik.http.routers.static.rule: "PathPrefix(`/static`)"
      traefik.http.routers.static.entrypoints: web
```

## flutter app

- build for web
    - `flutter build web`
- make zip
    - `ziphttp zip -f app.zip -s build/web`
- run -> http://localhost:3000
    - `ziphttp webserver -f app.zip`

## gh-actions artifact

- download artifact
    - from browser
- run -> http://localhost:3000
    - `ziphttp webserver -f your-file.zip`

## copy from original site

- mirror
    - `wget -m -p -E -k --compression=auto -np http://your.url.example.com/sub/path/`
- make zip
    - `ziphttp zip -f mirror.zip -s your.url.example.com/sub/path/`
- run -> http://localhost:3000
    - `ziphttp webserver -f mirror.zip`

## others

- jekyll, mkdocs, Next.js SSG, etc...

## support both: brotli and gzip(zopfli)

- make gzip with zopfli compression
    - `ziphttp zip -f site.zip -s your/base/dir`
- make brotli archive from site.zip
    - `ziphttp zip -f site-br.zip site.zip --method=brotli --skip-store`
- boot -> http://localhost:3000
    - `ziphttp webserver -f site.zip --add site-br.zip`

## zstd compression

- make a zstd archive from site.zip
    - `ziphttp zip -f site-zstd.zip site.zip --method=zstd --skip-store`
- `--compress-level` for `zstd` accepts `-1` (library default) or `1` to `20`. The pure Go zstd implementation maps these values to its four levels (1-2 fastest, 3-5 default, 6-9 better, 10-20 best), so levels in the same range produce the same result.
- zstd works without cgo. `webserver` sends a zstd entry as-is to clients that accept `zstd` (`Content-Encoding: zstd`), and decompresses it for other clients.
- an entry whose compression method is not supported (such as lzma) is answered with 500 instead of an empty 200.
