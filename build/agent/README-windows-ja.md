# Token Dashboard Agent（Windows）

このアーカイブで画面を開かずに Hub や Collector を実行できます。認証情報は含まれていません。デスクトップ版には専用のインストーラーを使用してください。

## 配置

以下は amd64 版を初めて導入する例です。ダウンロードした ZIP のあるディレクトリで PowerShell を開き、以下の `<version>` を取得した版に置き換えます。

```powershell
$install = Join-Path $env:LOCALAPPDATA 'TokenDashboardAgent'
New-Item -ItemType Directory -Force -Path $install | Out-Null
Expand-Archive -LiteralPath '.\token-dashboard-agent-<version>-windows-amd64.zip' -DestinationPath $install -Force
Copy-Item (Join-Path $install 'agent.example.json') (Join-Path $install 'agent.json')
```

`agent.json` の `dataDir` は、タスクの作業フォルダーを `$install` にする限り、その配下の `data` ディレクトリとして機能します。外部の端末から接続する場合は `hub.listen` をプライベートネットワーク上の待受アドレスに変更し、Windows Defender Firewall でも必要なポートだけを許可してください。

## 認証情報

`agent.json` にはトークンを書き込まず、ユーザー環境変数に設定します。Windows の「環境変数」画面で、次の 2 つのユーザー環境変数を追加し、手元で発行した値を入力してください。

```text
TOKEN_DASHBOARD_INGEST_TOKEN
TOKEN_DASHBOARD_READ_TOKEN
```

環境変数の追加後に、PowerShell から一時的に動作確認する場合は次のようにします。

```powershell
Set-Location -LiteralPath $install
$env:TOKEN_DASHBOARD_INGEST_TOKEN = (Get-Credential -UserName 'ingest' -Message 'Hub ingest token').GetNetworkCredential().Password
$env:TOKEN_DASHBOARD_READ_TOKEN = (Get-Credential -UserName 'read' -Message 'Hub read token').GetNetworkCredential().Password
& (Join-Path $install 'token-dashboard-agent.exe') --config (Join-Path $install 'agent.json')
```

接続先の URL を各端末に設定します。v2 同士の通信は `/api/v1/ws` の WebSocket 1本です。送信には `X-Ingest-Authorization`、購読には `Authorization` にそれぞれ Bearer トークンを使います。v1 からは最上位 Hub、中継 Hub、各端末の順に実行ファイルを置き換え、設定を維持して再起動してください。

## リモート更新

- 他の端末からの更新を許可するときは `agent.json` の最上位に `"allowRemoteUpdate": true` を追加します。既定は無効です。実行ユーザーには実行ファイルのフォルダーへの書き込み権限が必要です。
- Hub で全体更新の要求を受け付けるときは、利用量のトークンとは別の `TOKEN_DASHBOARD_UPDATE_TOKEN`（または `hub.updateToken`）を設定します。その値を操作する PC の **Connection → This PC → Remote updates → Upstream update token** に設定します。一般端末に管理用トークンを配る必要はありません。
- 中継 Hub の配下から全体更新を開始する場合、中継 Hub にも上流の管理用トークンを `TOKEN_DASHBOARD_UPSTREAM_UPDATE_TOKEN`（または `upstream.updateToken`）として設定します。親子間では HTTPS の Hub URL を使い、同じマシン上ではループバックも使えます。設定後に Agent を再起動します。
- 確認された版の署名とアーカイブのサイズ・ハッシュを検証し、実行ファイルだけを置き換えて同じ引数で再起動します。実行ファイルの隣に直前の版を `.td-previous` 付きで残します。設定ファイルやデータ、別途導入した tokscale は更新しません。


```powershell
& (Join-Path $env:LOCALAPPDATA 'TokenDashboardAgent\token-dashboard-agent.exe') status
```

実行ファイルと同じディレクトリの `agent.json` を使います。設定が別の場所にある場合は、起動時と同じ作業フォルダーで `status --config 設定ファイルのパス` を指定します。確認のためにトークンを入力する必要はありません。

`Running` かつ Hub ID が正しい場合、別の PC の **Connection** に `Hub URL` を入力します。`Local URL` はこの PC 専用です。`Connections` は直近5分以内に報告した端末数と全端末数、見出しの版は実行した CLI の版です。

## タスク スケジューラで起動する

手動で起動した Agent は Ctrl+C で終了し、タスク スケジューラでユーザー単位のタスクを作成します。タスクを作成する前にユーザー環境変数を保存し、反映されていない場合は一度サインアウトしてからサインインしてください。

1. 「タスク スケジューラ」で「タスクの作成」を選びます。
2. 「全般」で任意の名前（例: `Token Dashboard Agent`）を入力し、「ユーザーがログオンしているときのみ実行する」を選びます。管理者権限は必要ありません。
3. 「トリガー」で「ログオン時」を選び、対象ユーザーを指定します。
4. 「操作」で「プログラムの開始」を選び、次を入力します。
   - プログラム: `%LOCALAPPDATA%\TokenDashboardAgent\token-dashboard-agent.exe`
   - 引数: `--config "%LOCALAPPDATA%\TokenDashboardAgent\agent.json"`
   - 開始（オプション）: `%LOCALAPPDATA%\TokenDashboardAgent`
5. 保存後にタスクを手動実行し、`http://127.0.0.1:17321/healthz` が `200 OK` を返すことを確認します。

Collector を使う場合は、同じディレクトリに Windows 用の `tokscale.exe` 4.25.0 を配置するか PATH に追加し、`agent.json` に `nodeId` と `"collector": { "enabled": true }` を追加します。Collector だけを動かして別 Hub に転送する構成では、`hub.enabled` を `false` にして `upstream` と `TOKEN_DASHBOARD_UPSTREAM_INGEST_TOKEN` を設定してください。
