# Token Dashboard Agent（Linux）

このアーカイブで、画面を開かずに Hub や Collector を実行できます。認証情報はアーカイブに含まれていません。

## 配置

以下は v1.0.0 の amd64 版を Bash で初めて導入する例です。展開には `unzip`、起動確認には `curl` を使います。Ubuntu や WSL の Ubuntu に入っていない場合は、先に `sudo apt install unzip curl` で導入してください。

ダウンロードした ZIP のあるディレクトリから、版と CPU に合うファイル名で展開します。

```sh
mkdir -p "$HOME/token-dashboard-agent"
unzip token-dashboard-agent-1.0.0-linux-amd64.zip -d "$HOME/token-dashboard-agent"
cd "$HOME/token-dashboard-agent"
chmod +x token-dashboard-agent
cp agent.example.json agent.json
chmod 600 agent.json
```

`agent.json` の `dataDir` は、上の例では展開先の `data` ディレクトリです。外部の端末から接続する場合は `hub.listen` をプライベートネットワーク上の待受アドレスに変更し、ファイアウォールでも必要なポートだけを許可してください。

## 認証情報

Hub の送信用と参照用のトークンを、実行するシェルの環境変数に設定します。値は手元で発行したものを入力し、配布ファイルには保存しません。

```sh
read -r -s -p 'Hub ingest token: ' TOKEN_DASHBOARD_INGEST_TOKEN; echo
export TOKEN_DASHBOARD_INGEST_TOKEN
read -r -s -p 'Hub read token: ' TOKEN_DASHBOARD_READ_TOKEN; echo
export TOKEN_DASHBOARD_READ_TOKEN
```

設定例はループバック専用です。次のコマンドで Hub を起動し、同じ端末の別のシェルで応答を確認します。

```sh
./token-dashboard-agent --config ./agent.json
```

別の端末から送信する場合は送信用トークン、ストリームを読む場合は参照用トークンをそれぞれ `Authorization: Bearer ...` に指定します。起動確認は次のとおりです。

```sh
curl -fsS http://127.0.0.1:17321/healthz
```

## systemd --user で常駐させる

同梱の `token-dashboard-agent.service` は root 権限を使わない user service の例です。手動で起動した Hub は Ctrl+C で終了し、サービスが読む環境ファイルを作成します。

```sh
mkdir -p "$HOME/.config/token-dashboard-agent"
install -m 600 /dev/null "$HOME/.config/token-dashboard-agent/env"
${EDITOR:-vi} "$HOME/.config/token-dashboard-agent/env"
```

環境ファイルには、次の変数名と手元のトークンの値だけを記載してください。

```text
TOKEN_DASHBOARD_INGEST_TOKEN=
TOKEN_DASHBOARD_READ_TOKEN=
```

その後、サービスファイルを user unit のディレクトリに配置して有効化します。

```sh
mkdir -p "$HOME/.config/systemd/user"
cp token-dashboard-agent.service "$HOME/.config/systemd/user/"
systemctl --user daemon-reload
systemctl --user enable --now token-dashboard-agent.service
systemctl --user status token-dashboard-agent.service
```

ログは `journalctl --user -u token-dashboard-agent.service` で確認できます。ログインしていない間も動かす必要がある場合は、環境に合わせて管理者と相談のうえ `loginctl enable-linger "$USER"` を有効にしてください。

## Collector を使う場合

ローカルの利用量も収集する場合は、同じディレクトリに対象 OS 用の `tokscale` 4.25.0 を配置するか PATH に追加し、`agent.json` に `nodeId` と次の設定を追加します。

```json
"nodeId": "home-pc",
"collector": { "enabled": true }
```

Collector だけを動かして別 Hub に転送する構成では、`hub.enabled` を `false` にし、`upstream.enabled`、`upstream.url`、`TOKEN_DASHBOARD_UPSTREAM_INGEST_TOKEN` を設定します。詳しい項目はプロジェクトの `docs/design/data.md` を参照してください。
