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

- 他の端末からの更新を許可するときは `agent.json` の最上位に `"allowRemoteUpdate": true` を追加します。既定は無効です。実行ユーザーには実行ファイルのフォルダーへの書き込み権限が必要です。
- Hub で全体更新の要求を受け付けるときは、利用量のトークンとは別の `TOKEN_DASHBOARD_UPDATE_TOKEN`（または `hub.updateToken`）を設定します。その値を操作する PC の **Connection → This PC → Remote updates → Upstream update token** に設定します。一般端末に管理用トークンを配る必要はありません。
- 中継 Hub の配下から全体更新を開始する場合、中継 Hub にも上流の管理用トークンを `TOKEN_DASHBOARD_UPSTREAM_UPDATE_TOKEN`（または `upstream.updateToken`）として設定します。親子間では HTTPS の Hub URL を使い、同じマシン上ではループバックも使えます。設定後に Agent を再起動します。
- 確認された版の署名とアーカイブのサイズ・ハッシュを検証し、実行ファイルだけを置き換えて同じ引数で再起動します。実行ファイルの隣に直前の版を `.td-previous` 付きで残します。設定ファイルやデータ、別途導入した tokscale は更新しません。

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
