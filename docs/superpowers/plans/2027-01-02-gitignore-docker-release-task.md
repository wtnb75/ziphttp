# gitignore・Docker・リリース設定・Taskfile の整理 実装計画 (B-031)

**Goal:** `.gitignore` の過剰な除外を直し、Dockerfile を非 root で実行できるようにし、マルチアーキの `latest` マニフェストと Taskfile の不要な設定を整理する。

**Spec:** `docs/backlog/B-031.md` の決定と Acceptance。base image の digest 固定、ワークフローの変更、`errcheck` の有効化は却下されている。

## Global Constraints

- コメント・ログは英語、バックログと PR 本文は日本語。
- 変更対象は `.gitignore`、`Dockerfile`、`Dockerfile.branch`、`Dockerfile.local`、`.goreleaser.yaml`、`Taskfile.yml`、`README.md`、このプラン。
- ベースイメージのタグは固定しない(digest 固定は却下)。ワークフローのファイルは変更しない。

## Task 1: `.gitignore`

- [ ] `ziphttp` を `/ziphttp` に変更し、ルートのバイナリだけを除外する。
- [ ] `git check-ignore --no-index .github/skills/ziphttp/SKILL.md` が非 0、`git check-ignore --no-index ziphttp` が 0 で終わることを確認する。

## Task 2: Dockerfile を非 root にする

- [ ] `Dockerfile`、`Dockerfile.branch`、`Dockerfile.local` の最終ステージ(`FROM scratch`)に `USER 65534:65534` を追加する。`scratch` には passwd がないので数値で指定する。
- [ ] バイナリが非 root でも実行できるよう、`COPY` に `--chmod=755` を付け、所有者も root のまま実行可能にする。
- [ ] `docker build -f Dockerfile.branch .` を実行し、`docker image inspect` の `User` が `65534:65534` であることを確認する。ローカルで `ziphttp webserver` が非 root で起動することも確認する。

## Task 3: `.goreleaser.yaml` に `latest` マニフェストを追加する

- [ ] `docker_manifests` に `ghcr.io/wtnb75/{{ .ProjectName }}:latest` を追加し、`latest-arm64` と `latest-amd64` をまとめる。
- [ ] `goreleaser check` が成功することを確認する。

## Task 4: `Taskfile.yml` を整理する

- [ ] 未使用の `vars` の `GREETING` を削除する。
- [ ] `scan` の `~/go/bin/govulncheck` と `~/go/bin/gosec` を `govulncheck` と `gosec` に変更する。

## Task 5: README と検証

- [ ] `README.md` の docker の説明に、コンテナが非 root ユーザー(`65534:65534`)で動くことと、bind mount に書き込むときに権限が足りなければ `--user "$(id -u):$(id -g)"` を付けることを追記する。
- [ ] `task fmt`、`deskil solo run test`、`deskil solo run lint` が成功することを確認する。
- [ ] Acceptance を確認して `deskil solo check B-031 ...` でチェックする。
