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

各端末に Hub の URL を指定します。v2 では送信（`X-Ingest-Authorization`）と購読（`Authorization`）の Bearer 認証に `/api/v1/ws` の WebSocket 1本を使います。v1 から移行する場合は設定を残し、最上位 Hub、中継 Hub、各端末の順で実行ファイルを交換して再起動します。

## リモート更新

Hub に接続中の Agent は、**Connection** で選択して設定を変更できます。ユーザー環境変数で指定したトークンは **Set (env)** と表示され、設定ファイルには転記されません。

更新する端末と版を確認してください。Agent は更新情報の Ed25519 署名とアーカイブのサイズ・ハッシュを検証してから実行ファイルを交換し、同じ引数で再起動します。タスクの実行ユーザーには実行ファイルの配置フォルダーへの書き込み権限が必要です。旧版は同じフォルダーに `.td-previous` を付けて残し、設定ファイル、データ、`tokscale` は変更しません。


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
