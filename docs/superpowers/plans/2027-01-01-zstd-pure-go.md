# zstd の pure Go 化と展開失敗時の 500 応答 実装計画 (B-005)

**Goal:** `zstd` を cgo なしのビルドでも使えるようにし、エントリの展開に失敗した応答を 500 にして `Content-Length` / `Content-Encoding` を付けない。

**Spec:** `docs/backlog/B-005.md` の決定と Acceptance。cgo 専用のまま警告を出す案は却下済み。

## Global Constraints

- コメント・ログは英語、バックログと PR 本文は日本語。
- テストは標準 `testing` のみ。テーブル駆動を基本とする。
- 変更対象は `zstd.go`、`zstd_none.go`(削除)、`zstd_none_test.go`(削除)、`zipcmd.go`、`webserver.go`、`zstd_test.go`、`zipcmd_test.go`、`webserver_test.go`、`go.mod`/`go.sum`、`README.md`、必要な場合のみ `Dockerfile.branch`。

## Task 1: テストを先に書く

- [ ] `zstd_none_test.go` を削除し、`zipcmd_test.go` の `TestZipCmdValidateLevel` から `zstdAvailable()` 依存をなくす(zstd は常に利用可能)。
- [ ] `zstd_test.go` の `!cgo` 用の `tw.comp == nil` ガードを外し、常に実行する。
- [ ] `TestZipCmdZstdRoundTrip` を追加: `ZipCmd{Method: "zstd"}` で作った ZIP のエントリを `zip.OpenReader` で開き、元の内容と一致することを確認する。
- [ ] `TestServeHTTPUnsupportedMethodReturns500` を追加: 未対応方式(生の `CreateRaw` で `Lzma`)のエントリを、その方式を受け付けないクライアントが要求すると 500 になり、`Content-Length` と `Content-Encoding` ヘッダーが付かない。

## Task 2: zstd を pure Go に置き換える

- [ ] `go get github.com/klauspost/compress` して `github.com/DataDog/zstd` を外す。
- [ ] `zstd.go` から `//go:build cgo` を外し、`klauspost/compress/zstd` で圧縮・展開を実装する。
  - 圧縮: `zstd.NewWriter(out)`(既定)または `zstd.WithEncoderLevel(zstd.EncoderLevelFromZstd(level))`。
  - 展開: `zstd.NewReader(input)` を `io.ReadCloser` に適合させ、`zip.RegisterDecompressor(Zstd, ...)` に登録する。`NewReader` が失敗したら読み出し時にそのエラーを返す。
- [ ] `zstd_none.go` を削除し、`zstdAvailable()` と `validate` の利用不可エラーを削除する。

## Task 3: 展開失敗を 500 にする

- [ ] `webserver.go` の `handle_normal` で `fi.Open()` に失敗したら、`Content-Length` と `Content-Encoding` を削除し、500 と `internal server error` を返す。
- [ ] `handle_raw` の `fi.OpenRaw()` 失敗も同様に 500 を書き、`send_raw` が次の方式へフォールバックしないようにする。

## Task 4: ドキュメントと検証

- [ ] `README.md` に zstd 対応と `--compress-level` の扱いを書く。
- [ ] `task fmt`、`CGO_ENABLED=0 go test ./...`、`deskil solo run build` / `test` / `lint`。
- [ ] `docker build -f Dockerfile.branch -t ziphttp-b005 .` でイメージサイズが 15MB 未満であることを確認する。
- [ ] Acceptance を確認して `deskil solo check B-005 ...`。
