# zip 圧縮ワーカー失敗の修正 実装計画 (B-001)

**Goal:** `zip` コマンドの圧縮ワーカーが失敗したときに、出力ファイルを壊さず、デッドロックせずにエラーで終わるようにする。圧縮方式とレベルは入力を読む前に検証する。

**Spec:** `docs/backlog/B-001.md` の決定と Acceptance。B-002/B-003/B-004 の範囲(書き込みエラー、出力のアトミック化、不正入力の扱い)には触れない。

## Global Constraints

- コメント・ログは英語、バックログと PR 本文は日本語。
- テストは標準 `testing` のみ。テーブル駆動を基本とする。
- コミット前に `deskil solo run build`、`test`、`lint` がすべて成功すること。
- 変更対象は `util.go`、`zipcmd.go`、`zstd.go`、`zstd_none.go` とテストのみ。

## Task 1: テストを先に書く

**Files:**
- Modify: `zipcmd_test.go`, `util_test.go`
- Add: `zstd_none_test.go` (`//go:build !cgo`)

- [ ] `TestZipCmdCompressFailureKeepsOutput`: 壊れたエントリを含む入力 ZIP で `ZipCmd.Execute` がエラーを返し、既存の出力ファイルがバイト単位で変わらない。
- [ ] `TestZipCmdCompressFailureParallelOne`: 壊れたエントリ 50 件の入力 ZIP を `Parallel: 1` で処理し、タイムアウト付きでエラー終了を確認する(デッドロック検出)。
- [ ] `TestZipCmdValidateCompressLevel`: 方式とレベルの組み合わせをテーブルで検証し、範囲外なら入力を読む前にエラーになり、既存出力が変わらないことを確認する。
- [ ] `zstd_none_test.go`: `!cgo` ビルドで `--method zstd` が入力を読む前にエラーになることを確認する。
- [ ] `TestCompressWorkerRecordsErrorAndDrains`: 失敗するコンプレッサーを登録した `zip.Writer` でワーカーを動かし、最初のエラーが記録され、残りのジョブが読み捨てられて(読み込み元が閉じられて)チャネルが詰まらないことを確認する。
- [ ] 新しいテストが失敗することを確認する。

## Task 2: ワーカーのエラー処理

**Files:**
- Modify: `util.go` (`CompressWorker` 付近)

- [ ] 最初のエラーだけを保持する `compressError`(mutex 付き)を追加する。
- [ ] `CompressWorker` に `*compressError` を渡す。`CreateHeader` と `filtercopy` の失敗を記録し、`continue` で残りのジョブを読み捨てる。読み込み元はどの経路でも閉じる。
- [ ] あるワーカーが失敗したら、他のワーカーも残りのジョブを読み捨てる。

## Task 3: `zipcmd.go` の変更

**Files:**
- Modify: `zipcmd.go`、`zstd.go`、`zstd_none.go`

- [ ] `zstd.go` に `zstdAvailable() bool { return true }`、`zstd_none.go` に `false` を追加する。
- [ ] `validate` で `zstd` が使えないビルドならエラー、方式ごとの `--compress-level` の範囲外ならエラー(deflate: -2..9、zopfli: -1 以上、brotli: 0..11、zstd: -1 または 1..20、store: -1 のみ)。
- [ ] `boot_workers` に `*compressError` を渡し、`CompressWorker` に渡す。
- [ ] `Execute` は `wgp.Wait()` の直後に記録されたエラーを返し、`prepare_output` を呼ばない(既存の出力に触れない)。

## Task 4: 検証

- [ ] `task fmt`
- [ ] `CGO_ENABLED=0 go test ./...`(`!cgo` テストの確認)
- [ ] `deskil solo run build` / `deskil solo run test` / `deskil solo run lint`
- [ ] Acceptance を確認して `deskil solo check B-001 ...`
