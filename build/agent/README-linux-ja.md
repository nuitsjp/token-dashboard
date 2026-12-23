# Token Dashboard Agent（Linux）

このアーカイブで、画面を開かずに Hub や Collector を実行できます。認証情報はアーカイブに含まれていません。

## 配置

以下は amd64 版を Bash で初めて導入する例です。Ubuntu や WSL の Ubuntu に `unzip` が入っていない場合は、先に `sudo apt install unzip` で導入してください。

ダウンロードした ZIP のあるディレクトリで、以下の `<version>` を取得した版に置き換えて展開します。

```sh
mkdir -p "$HOME/token-dashboard-agent"
unzip "token-dashboard-agent-<version>-linux-amd64.zip" -d "$HOME/token-dashboard-agent"
cd "$HOME/token-dashboard-agent"
chmod +x token-dashboard-agent
cp agent.example.json agent.json
chmod 600 agent.json
```

`agent.json` の `dataDir` は、上の例では展開先の `data` ディレクトリです。Tailscale Serve でこの Hub に HTTPS を転送する場合は、ループバックのまま使えます。LAN で直接接続する場合は `hub.listen` をプライベートネットワーク上の待受アドレスに変更し、ファイアウォールも接続元とポートを限定してください。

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

接続先の URL を各端末に設定します。v2 同士の通信は `/api/v1/ws` の WebSocket 1本です。送信には `X-Ingest-Authorization`、購読には `Authorization` にそれぞれ Bearer トークンを使います。v1 からは最上位 Hub、中継 Hub、各端末の順に実行ファイルを置き換え、設定を維持して再起動してください。

## リモート更新

Hub に接続すると、**Connection** の接続図からこの Agent を選び、設定を変更できます。環境変数のトークンは **Set (env)** と表示され、`agent.json` には書き出されません。ファイルにトークンを保存する場合の権限は `0600` です。

対象と版を確認して更新すると、Agent が更新情報の Ed25519 署名と ZIP のサイズ・ハッシュを検証します。実行ユーザーには実行ファイルを置いたディレクトリへの書き込み権限が必要です。実行ファイルだけを置き換えて同じ引数で再起動し、直前の版は `.td-previous` 付きで残します。設定、データ、`tokscale` は維持されます。

## Hub の接続先を確認する

Hub を起動したユーザーで実行します。systemd から起動した場合も、確認用シェルにトークンを設定する必要はありません。

```sh
"$HOME/token-dashboard-agent/token-dashboard-agent" status
```

実行ファイルと同じ場所の `agent.json` を使います。別の設定で起動した場合は、サービスの作業ディレクトリで `./token-dashboard-agent status --config /path/to/agent.json` を実行します。相対指定の `dataDir` はこの作業ディレクトリを基準に解決します。

```text
Status       Running
Hub ID       home
Hub URL      https://home-ubuntu.example.ts.net:17321
Connections  2/3 devices online
```

- **Hub URL** を接続する PC の **Connection** に貼り付けます。上の URL は例です。[Tailscale Serve](https://tailscale.com/kb/1242/tailscale-serve) でこの Hub を HTTPS のルートに転送している場合、転送元の HTTPS URL を表示します。複数ある場合は接続する PC から利用できるものを選びます。
- **Local URL** しかない場合は、別の PC 用の接続先を検出できていません。`127.0.0.1` や `[::1]` は別の PC には入力できません。`status` は Serve やファイアウォールの設定を変更しません。
- **Running** は Hub 本体が応答し ID が一致したことを示します。別端末からの到達性は接続先の PC で確認します。**Connections** は直近5分以内に報告した端末数と保存済みの全端末数です。見出しの版は実行した CLI の版です。
- **Unavailable** の場合はサービスの稼働状態、設定ファイルと待受ポートを確認してください。**Connections** が **Unknown** の場合は `dataDir` と読み取り権限を確認します。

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
