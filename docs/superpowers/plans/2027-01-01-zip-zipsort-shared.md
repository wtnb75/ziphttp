# zip/zipsort の併合・重複選択・並べ替えの共通化 実装計画 (B-019)

**Goal:** `zip` と `zipsort` の重複選択を `chooser.go` の `ChooseFrom` に一本化し、並べ替えを 1 つの実装にまとめ、入力 0 件をエラーにする。`zipsort` の説明に併合と重複の除去を書く。

**Spec:** `docs/backlog/B-019.md` の決定と Acceptance。

## Global Constraints

- コメント・ログは英語、バックログと PR 本文は日本語。
- テストは標準 `testing` のみ。テーブル駆動を基本とする。
- 重複選択は `ChooseFrom` の規則(CRC でまとめてから比較)だけを使う。`compare_file` は残さない。
- `--sort-by time` は両コマンドで古い順、`--reverse` で新しい順。
- 入力が 0 件のときは `zip` も `zipsort` も非 0 で終わり、既存の出力をバイト単位で変えない。
- コミット前に `deskil solo run build`、`test`、`lint` が成功すること。

## Review Focus

- `zip` と `zipsort` が同じ入力(同名 3 件・内容 2 種類を含む)で同じエントリを選ぶこと。
- `zipsort` の `--sort-by time` と `--reverse` の向きが `zip` と一致すること。
- 入力なし・全除外で出力を作る前にエラーになり、一時ファイルも残らないこと。
- `zipsort` の strip-prefix と名前正規化の後に重複を選ぶこと。

---

### Task 1: 共有の並べ替え (`sort.go`)

**Files:**
- Create: `sort.go`
- Modify: `zipcmd.go`, `zipsort.go`
- Test: `zipcmd_test.go`, `zipsort_test.go`

**Interfaces:**
- Produces:
  - `type entrySortKey struct { name string; modified time.Time; usize, csize uint64 }`
  - `func sortEntries[T any](items []T, sortBy string, reverse bool, key func(T) entrySortKey)`

- [ ] テストを先に書いて失敗を確認する: `TestZipSortExecuteOrder` の `time` の期待値を古い順(既定)と新しい順(`--reverse`)に直す。`TestZipCmdSortFiles` を `sortEntries` のテストに置き換える(time は既に古い順)。
- [ ] `sortEntries` に name / time / usize / csize と `reverse` を 1 箇所で実装する。`none` と空文字はログだけ出して並べない。
- [ ] `ZipCmd.sort_files` と `zipsort.go` の並べ替え switch を削除し、両方から `sortEntries` を呼ぶ。

### Task 2: 重複選択の一本化 (`zipsort.go`)

**Files:**
- Modify: `zipsort.go`
- Test: `zipsort_test.go`, `zipcmd_test.go`

- [ ] `compare_file` と `TestCompareFile` を削除する。
- [ ] `TestZipSortExecuteSameDuplicatesAsZip`: 同じ入力 ZIP(同名 3 件・内容 2 種類、A(内容1, 古い)、B(内容2)、C(内容1, 新しい))を `zip` と `zipsort` で処理し、同じエントリ(内容と更新時刻)が選ばれることを確認する。
- [ ] `zipsort` は名前ごとに `[]*ChooseFile` を集め、`ChooseFrom(v, "")` で 1 件を選ぶ。出力は `ChooseFile.Header()` と `OpenRaw()` から書く。

### Task 3: 入力 0 件をエラーにする (`zipcmd.go`, `zipsort.go`)

**Files:**
- Modify: `zipcmd.go`, `zipsort.go`
- Test: `zipcmd_test.go`, `zipsort_test.go`

- [ ] テストを先に書いて失敗を確認する:
  - `TestZipCmdNoInputKeepsOutput`: 引数なしの `zip` がエラーになり、既存の出力がバイト単位で変わらず、一時ファイルが残らない。
  - `TestZipSortExecuteNoInputKeepsOutput`: 引数なしの `zipsort` で同じことを確認する。
- [ ] `ZipCmd.Execute` で nametable が空ならエラーを返す。`ZipSort.Execute` で引数が空、または読み込み後エントリが 0 件ならエラーを返す。

### Task 4: 説明と検証

**Files:**
- Modify: `main.go`, `README.md`

- [ ] `main.go` の `zipsort` の Short/Long に併合と重複の除去を書く。
- [ ] `README.md` に `zipsort` の説明(併合、重複の除去、並べ替え)を追記する。
- [ ] `deskil solo run build`、`test`、`lint` を実行し、Acceptance を確認する。
