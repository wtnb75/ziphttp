# filtercopy の失敗伝播と FileZip の Close 修正 実装計画 (B-013)

**Goal:** リンク書き換えの失敗で出力が欠けたまま成功扱いにならず、出力の書き込み失敗で停止せず、`FileZip` の一時ファイルが閉じられ、`zip` が一時ディレクトリを消す前にすべての `ZipIO` を閉じるようにする。

**Spec:** `docs/backlog/B-013.md` の決定と Acceptance。B-029/B-030/B-031/B-032 の範囲には触れない。

## Global Constraints

- コメント・ログは英語、バックログと PR 本文は日本語。
- テストは標準 `testing` のみ。テーブル駆動を基本とする。
- コミット前に `deskil solo run test`、`deskil solo run lint` が成功すること。
- 変更対象は `util.go`、`zipio.go`、`zipcmd.go` とテストのみ。

## Task 1: テストを先に書く

**Files:**
- Modify: `util_test.go`、`zipcmd_test.go`
- Add: `zipio_test.go`

- [ ] `TestFilterCopy` に、読み取りが途中で失敗する入力(HTML と非 HTML の両方)で `filtercopy` がエラーを返すことを確認するケースを追加する。
- [ ] `TestFilterCopy` に、大きな HTML 入力と必ず失敗する出力で、タイムアウト付きで `filtercopy` が停止せずエラーを返すことを確認するケースを追加する。
- [ ] `zipio_test.go` に `TestFileZipClose` を追加する: `Writer` と `Reader` のどちらで開いた場合も `Close` でファイルが閉じられ(`Stat` が `os.ErrClosed`)、2 回目の `Close` がエラーにならない。
- [ ] `zipcmd_test.go` に `TestZipCmdExecuteClosesZipIOs` を追加する: `InMemory: false` の成功時と、`--baseurl` 不正による圧縮失敗時の両方で、`Execute` 後にすべての `cmd.zipios` が閉じていて一時ディレクトリが削除されていることを確認する。
- [ ] 新しいテストが失敗することを確認する。

## Task 2: `FileZip` の修正

**Files:**
- Modify: `zipio.go`

- [ ] `FileZip` の `Reader`、`Writer`、`Close`、`String` をポインタレシーバにする。
- [ ] `Close` は `f.fp` を nil にしてから閉じる(2 回目の `Close` は nil を返す)。
- [ ] `Reader` で `Stat` や `zip.NewReader` が失敗したら開いたファイルを閉じる。

## Task 3: `filtercopy` の修正

**Files:**
- Modify: `util.go` (`filtercopy`)

- [ ] 書き手ゴルーチンは `LinkRelative` の失敗で `wpipe.CloseWithError(err)` を呼び、成功で `wpipe.Close()` を呼ぶ。
- [ ] 書き手ゴルーチンのエラーを変数に記録し、`io.Copy` のエラーが nil ならそれを返す。
- [ ] `io.Copy(dst, rpipe)` が失敗したら `rpipe.CloseWithError(err)` で読み手を閉じてから `wg.Wait()` する。

## Task 4: `zipcmd.go` の修正

**Files:**
- Modify: `zipcmd.go`

- [ ] `closeZipIOs(ios []ZipIO) error` を追加する(nil を飛ばして全件 `Close` し、ログを出して最初のエラーを返す)。
- [ ] `Execute` で一時ディレクトリ削除の `defer` の後に `closeZipIOs(cmd.zipios)` の `defer` を登録し、LIFO で `ZipIO` を閉じてから一時ディレクトリを削除する。成功時は close エラーを戻り値の `err` に反映する。

## Task 5: 検証

- [ ] `deskil solo run test` / `deskil solo run lint`
- [ ] Acceptance を確認して `deskil solo check B-013 ...`
