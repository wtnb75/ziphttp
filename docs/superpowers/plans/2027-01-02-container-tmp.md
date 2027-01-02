# コンテナイメージに /tmp を追加する実装計画 (B-034)

**Goal:** `Dockerfile`、`Dockerfile.branch`、`Dockerfile.local` が作る `scratch` イメージに mode 1777 の `/tmp` を入れ、コンテナ内で `--in-memory` なしの `zip` が動くようにする。README から「`/tmp` がないので `--in-memory` が必要」という説明と例の `--in-memory` を消す。

**Spec:** `docs/backlog/B-034.md` の決定と Acceptance。`MkdirTemp` 失敗時に `zip` 側でフォールバックする案は却下。

## Global Constraints

- コメント・ログは英語、バックログと PR 本文は日本語。
- 変更対象は `Dockerfile`、`Dockerfile.branch`、`Dockerfile.local`、`README.md`、このプラン。
- 最終イメージは `scratch` のまま。ベースイメージのタグは固定しない。
- `/tmp` の mode は 1777(`--user` で任意のユーザーを指定しても書け、他ユーザーの一時ファイルを消せないため)。

## 実装メモ

`COPY --from=<stage> /dir /tmp` は宛先ディレクトリを 0755 に正規化し、`COPY --chmod=1777` はディレクトリの sticky bit を落とす(Docker 29 / buildx 0.19.3 で確認)。一方、コピー元ツリーの **子** ディレクトリの mode は保たれることを確認した(`COPY --from=<stage> /staging/ /` で `/tmp` が `drwxrwxrwt` になる)。そこで builder ステージに `/staging/tmp`(1777)を作り、その内容を `/` にコピーする。

## Task 1: Dockerfile に builder ステージと /tmp を追加

- [ ] `Dockerfile` に `FROM --platform=$BUILDPLATFORM alpine AS builder` を追加し、その中で `mkdir -p /staging/tmp && chmod 1777 /staging/tmp` を実行する。
- [ ] `Dockerfile` の `FROM scratch` ステージで `COPY --from=builder /staging/ /` を実行する。

## Task 2: Dockerfile.branch と Dockerfile.local に /tmp を追加

- [ ] `Dockerfile.branch` の builder ステージで `/staging/tmp`(1777)を作り、`FROM scratch` ステージで `COPY --from=builder /staging/ /` を実行する。
- [ ] `Dockerfile.local` の build ステージで `/staging/tmp`(1777)を作り、`FROM scratch` ステージで `COPY --from=build /staging/ /` を実行する。

## Task 3: README を更新

- [ ] `README.md` の「The image has no `/tmp` directory, so the `zip` command needs `--in-memory` when it runs in the container.」の段落を削除する。
- [ ] `README.md` の docker の例から `--in-memory` を外す。

## Task 4: 検証

- [ ] 3つの Dockerfile からイメージをビルドし、`/tmp` が mode 1777 であることを確認する。
- [ ] 3つのイメージで、既定ユーザー(65534:65534)のまま `--in-memory` なしの `zip` を実行し、終了コード 0 で書き込み可能な mount に zip が出力されることを確認する。
- [ ] 3つのイメージで、`--user "$(id -u):$(id -g)"` を付けても同じコマンドが成功することを確認する。
- [ ] `deskil solo run test`、`deskil solo run lint` が成功することを確認する。
- [ ] Acceptance を確認して `deskil solo check B-034 ...` でチェックする。
