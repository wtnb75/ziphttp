# 攻撃面メモ

ziphttp(ZIP アーカイブを HTTP で配信するサーバと、その ZIP を作る・変換する CLI)の攻撃面をまとめる。レビューと実装時のセキュリティ確認の前提として読む。

## 入口

- **HTTP リクエスト** (`webserver.go` の `ZipHandler.ServeHTTP`)
  - URL パス(配信ファイルの特定、ディレクトリリダイレクトの `Location`、既定で有効で `--no-support-gz` で無効にできる `.gz` 分岐)
  - `Accept-Encoding`、`If-None-Match`、`If-Modified-Since`
  - アクセスログに出るヘッダー(`X-Forwarded-*`、`Forwarded`、`User-Agent`、`Referer`、`Range` など)
- **配信・変換の対象 ZIP** (`webserver`、`ziplist`、`zip2gzip`、`zipsort`、`zip`)
  - エントリ名、コメント(`Content-Type` として使う)、CRC32、サイズ、圧縮方式、フラグ、更新時刻
  - `--self` のときは実行ファイル末尾の ZIP
- **`zip` コマンドの入力** ディレクトリ・ファイル・ZIP(シンボリックリンクを含みうる)と、`--baseurl` 指定時に解析する HTML
- **CLI 引数と環境変数** (`ZIPHTTP_ARCHIVE`、`ZIPHTTP_SELF`、`-H`、`--listen`、`install-skill --dest-base/--name`)
- **ファイル監視とシグナル** (`--autoreload`、`SIGHUP` による再読込)
- **ビルドタグで増える入口**
  - `profile`: `net/http/pprof` が `DefaultServeMux` に登録され、配信ポートで公開される
  - `otel`: `OTEL_*` 環境変数で送信先が決まり、リクエストの trace context と baggage を受け取る
- **CI** (`.github/workflows/`): push、タグ、手動実行。外部 action の実行と、手動で起動する依存更新・修正

## 信頼境界

- **HTTP クライアント → サーバ**: 信頼しない。
- **ZIP の中身 → ziphttp**: 配信する ZIP は運用者が選ぶが、中身は第三者が作ることがある(ミラー、CI の artifact)。エントリ名・コメント・サイズは信頼しない。
- **運用者(CLI 引数、環境変数、ローカルファイル) → ziphttp**: 信頼する。
- **外部の action・依存・ベースイメージ → 配布バイナリとイメージ**: 信頼している。Go の依存は `go.sum` で固定するが、`wtnb75/actions/*@v1` は可変タグで、ベースイメージ `golang:1-alpine` は固定していない。

## 既存の防御

- 配信: `init2` が名前に `..` を含むエントリとディレクトリを読み飛ばす。配信は読み込んだ名前の完全一致だけで、ファイルシステムは参照しない。
- 配信: `Content-Type` はコメントを `mime.ParseMediaType` で解釈できた場合だけ採用する。
- 配信: 読み込み・ヘッダー・書き込み・アイドルの各タイムアウトを既定で設定する。
- 再読込: `rwlock` で配信と差し替えを排他する。
- 展開: `zip2gzip` は `..` を含む名前を読み飛ばし、ファイル出力では `safeOutputPath` が絶対パス・基準ディレクトリ外・シンボリックリンクを拒否する。出力は `0600`、ディレクトリは `0750`。
- `install-skill`: 名前を正規表現で検証し、`--force` なしでは上書きしない。
- CI: 一部の action をコミット SHA に固定し、`permissions:` を指定する。

## 守るもの

- 配信ホストのファイル(ZIP の外を読ませない、展開先の外に書かせない)
- サーバの可用性(パニック、メモリ・CPU の使い切り、再読込の失敗で配信が壊れること)
- 配信内容と応答ヘッダーの整合性
- リリースするバイナリとコンテナイメージ、CI の権限とトークン

## 対象外

- TLS、認証、認可、レート制限(前段のプロキシで行う)
- 運用者が自分で指定する引数やパスによる影響(例: 出力先の上書き)
- ローカルの同じユーザー権限を持つ攻撃者
