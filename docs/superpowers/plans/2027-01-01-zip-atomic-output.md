# zip/zipsort のアトミック出力と書き込みエラー 実装計画 (B-003)

**Goal:** `zip` と `zipsort` の出力を同じディレクトリの一時ファイルに書いてから rename し、書き込み・`Close`・サイトマップ生成のエラーを戻り値にして非 0 で終わるようにする。

**Spec:** `docs/backlog/B-003.md` の決定と Acceptance。入力ディレクトリの読めないファイルや不正入力の扱いは B-004 の範囲で触れない。

## Global Constraints

- コメント・ログは英語、バックログと PR 本文は日本語。
- テストは標準 `testing` のみ。テーブル駆動を基本とする。
- 出力は同じディレクトリの一時ファイル + rename。失敗時は既存の出力をバイト単位で変えず、一時ファイルを残さない。
- 既存の出力があればファイルモード(`Perm()`)を引き継ぎ、所有者は引き継がない。新規は `--self` なら 0755、それ以外は 0644。
- コミット前に `deskil solo run build`、`test`、`lint` が成功すること。

## Review Focus

- 既存の出力が読み取り専用や別モード(0600 など)のとき、上書き後もモードが保たれること。
- `--self` の出力先が実行中のバイナリ自身のとき、`ETXTBSY` にならず rename で置き換えられること。
- `zip` の出力先が入力 ZIP と同じとき、rename の前にリーダーを閉じること。
- `Close`/`Flush` は成功したが一時ファイルの `Close` や rename が失敗したとき、一時ファイルが残らないこと。
- サイトマップ生成の失敗が圧縮処理全体のエラーとして返ること。

---

### Task 1: 共有の出力処理 (`outfile.go`)

**Files:**
- Modify: `outfile.go`
- Modify: `zipsort.go`(Task 3 で `prepare_output` を移す)

**Interfaces:**
- Produces:
  - `type tempFile interface { io.WriteCloser; Name() string; Chmod(os.FileMode) error }`
  - `type atomicOutput struct { target string; tmp tempFile; path string; done bool }`
  - `func newAtomicOutput(target string, mode os.FileMode) (*atomicOutput, error)`
  - `var newOutputFile = newAtomicOutput`(テストで失敗する一時ファイルを注入する入口)
  - `func outputMode(target string, self bool) os.FileMode`
  - `func prepare_output(out *atomicOutput, self bool) (*zip.Writer, error)`

- [ ] `atomicOutput.tmp` を `tempFile` にして、テストから書き込み/`Close` 失敗を注入できるようにする。
- [ ] `outputMode`: `os.Stat(target)` が成功したら `st.Mode().Perm()`、なければ `self` で 0755 / 0644。
- [ ] `prepare_output` を `zipsort.go` から `outfile.go` へ移す(処理は変えない)。
- [ ] `Commit` の失敗時と `Abort` の一時ファイル削除を共通の `removeTemp()` にまとめる(`os.IsNotExist` は無視)。

### Task 2: `zip` のアトミック出力とエラー戻り値 (`zipcmd.go`)

**Files:**
- Modify: `zipcmd.go`
- Test: `zipcmd_test.go`

**Interfaces:**
- Consumes: Task 1 の `newOutputFile`, `outputMode`, `prepare_output`, `atomicOutput.Abort/Commit`
- Produces: `ZipCmd.compress_process` は `sitemap.AddFile` と `generate_sitemap` のエラーを返す。

- [ ] テストを先に書いて失敗を確認する:
  - `TestZipCmdOutputFailure`(テーブル: 書き込み失敗・`ZipPassThru` の Flush 失敗・zip `Close` 失敗・一時ファイル `Close` 失敗・commit 失敗(出力先がディレクトリ))で、`Execute` がエラーを返し、既存の出力がバイト単位で変わらず、出力ディレクトリに一時ファイルが残らない。
  - `TestZipCmdOutputMode`(テーブル: 既存 0600 を保持、新規 0644、`--self` 新規は実行可能)。
  - `TestZipCmdSelfOverwriteRunningBinary`: テストバイナリを一時ディレクトリにコピーし、サブプロセス(`-test.run` の helper)で `--self` 出力先をその実行ファイル自身にして成功し、書き換え後のファイルが入力エントリを含む ZIP として読めることを確認する。
  - `TestZipCmdSitemapFailure`: 不正な `SiteMap` URL で `Execute` がエラーを返し既存出力が変わらないこと、`compress_process` が書き込み失敗する zip writer でサイトマップ生成エラーを返すこと。
  - 既存の `TestZipCmdCompressFailureKeepsOutput` / `TestZipCmdCompressFailureParallelOne` に一時ファイルが残らない確認を足す。
- [ ] 旧 `ZipCmd.prepare_output` を削除し、`newOutputFile(target, outputMode(target, self))` + 共有 `prepare_output` + `cmd.makewriter(zipfile)` で出力する。
- [ ] `misc_writer` 取得、`misc_writer.Close`、`zipios[0].Close`、`ZipPassThru`、`zipfile.Close`、`out.Commit` のエラーを戻り値にする。失敗時は `out.Abort()` して既存出力を残さない。
- [ ]入力 ZIP のリーダーを rename 前に閉じる(`closeInputs` が最初のエラーを返し、`defer` と commit 前で 1 回だけ閉じる)。
- [ ] `compress_process` の `sitemap.AddFile` と `generate_sitemap` のエラーを return する。

### Task 3: `zipsort` の共有化とモード引き継ぎ (`zipsort.go`)

**Files:**
- Modify: `zipsort.go`
- Test: `zipsort_test.go`

**Interfaces:**
- Consumes: Task 1 の `newOutputFile`, `outputMode`, `prepare_output`

- [ ] テストを先に書いて失敗を確認する:
  - `TestZipSortOutputFailure`(書き込み失敗・zip `Close` 失敗・一時ファイル `Close` 失敗)で `Execute` がエラーを返し、既存出力が変わらず、一時ファイルが残らない。
  - `TestZipSortPreservesOutputMode`: 既存出力 0600 が上書き後も 0600。
- [ ] `prepare_output` の重複を削除し、`newOutputFile(string(globalOption.Archive), outputMode(string(globalOption.Archive), globalOption.Self))` を使う。

### Task 4: 検証

- [ ] `deskil solo run build` / `deskil solo run test` / `deskil solo run lint`
- [ ] Acceptance を確認して `deskil solo check B-003 ...`(項目は PR を作る流れで更新)
