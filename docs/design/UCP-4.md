# UCP-4. 利用状況を収集・永続化・階層中継して配信する

適用条件と関与コンテナは [アーキテクチャの一覧](../architecture.md#patterns) を参照します。図は Hub 集約・保存・配信の主成功系列を役割名で示し、収集・階層中継の役割と UC ごとの逸脱を合わせて記録します。

| 役割 | 責務 | 実装パス（段階4完了時に記入） |
| --- | --- | --- |
| デーモン構成読込 | 設定ファイルと環境変数から自身のロール（Collector・Hub・Upstream Link）、`hubId`・`nodeId`、データ保存先、認証トークンを読み込み、必須項目とファイル権限（Linux `0600`）を検証して対象ロールを起動する | `internal/agentconfig/config.go`、`internal/agentconfig/perm_unix.go`、`internal/agentconfig/perm_other.go`、`cmd/token-dashboard-agent/main.go` |
| Hub の稼働確認 | `status` は自身の設定と `GET /healthz` の Hub ID を照合し、待受アドレスと Tailscale Serve の転送設定から接続先を表示する。保存済みのノードファイルを読み取り、Dashboard と同じオンライン判定を使う。デーモンの起動、ストアの初期化、トークンの送信は行わない | `cmd/token-dashboard-agent/status.go`、`cmd/token-dashboard-agent/serve.go`、`internal/hubstore/store.go` |
| Collector 収集 | 自端末の `tokscale` から日別のトークン5種内訳、ツール別・モデル別内訳、推定コスト、利用枠（有効時）、直近消費速度を収集し、自ノードのスナップショットを生成する | `internal/collector/collector.go`、`internal/collector/tokscale.go`、`internal/collector/platform_windows.go`、`internal/collector/platform_other.go`、`cmd/token-dashboard-agent/main.go` |
| Antigravity 同期 | 収集開始時と収集周期ごとに IDE の接続を確認し、同期されたキャッシュを次の集計で取り込む。利用枠の取得が無効でも動作する。デスクトップで Local 取得を併用するときは [Local 側](UCP-1.md) だけが同じキャッシュを同期する | `internal/antigravity/sync.go`、`internal/collector/collector.go`、`main.go` |
| Hub 受信 API | `GET /healthz` と `POST /api/v1/ingest` を提供する。Ingest Bearer トークン、入力形式、`via` による循環有無を検査し、受理したノードスナップショット群を Hub ストアへ渡す | `internal/hubserver/server.go`、`internal/hubstore/model.go` |
| Hub ストア | `nodeId` ごとの状態をメモリとデータディレクトリ配下のノード別 JSON ファイルで管理する。書き込みはロック下で日別レコードを累積マージ（[移行履歴と未送信日の保持規則](data.md#hub-保存と復元の規則)に従う）し、一時ファイルへの書き込みと置換成功をもって確定する。全ノードの利用枠から同一 `provider`＋`accountLabel` を最新取得時刻で統合し、確定差分を SSE 配信と Upstream Link へ通知する | `internal/hubstore/store.go`、`internal/hubstore/model.go` |
| Hub SSE 配信 | `GET /api/v1/stream` で Read Bearer トークンを検証し、接続時に配信元の端末情報（`host`、初回収集前でも Collector の兼任を判別できるように `collectorEnabled` を含む）と Hub ストアの全ノード全履歴スナップショットを送る。以後、確定した更新差分と30秒ごとの `: hb` を各購読接続へ非ブロッキングで送出する | `internal/hubserver/server.go`、`internal/hubstore/store.go` |
| Upstream Link 送信 | 自端末の収集結果に表示元を付ける。Hub が有効なら配下の端末も含め、`via` に自身の `hubId`、`viaHosts` に端末情報を追加する。無効なら自端末分だけを上位に送る。上位 Hub の `POST /api/v1/ingest` へ Outbound Push する。失敗時はローカル状態を保ち指数バックオフで再試行し、再接続時に未同期の日別履歴を含めて送信する | `internal/hubupstream/forwarder.go`、`cmd/token-dashboard-agent/main.go` |

```mermaid
sequenceDiagram
  participant Node as 配下ノード (Collector / 下位Hub)
  participant API as Hub 受信 API
  participant Store as Hub ストア
  participant SSE as Hub SSE 配信
  participant Client as 表示クライアント
  Client->>SSE: GET /api/v1/stream (Bearer readToken)
  SSE->>Store: 現在の全ノードスナップショットを取得
  Store-->>SSE: 全ノード全履歴＋統合済み利用枠
  SSE-->>Client: event: snapshot
  Node->>API: POST /api/v1/ingest (Bearer ingestToken, nodes[])
  API->>API: 認証・形式・循環(via)を検査
  API->>Store: ノード別スナップショットをマージ保存
  Store->>Store: 日別累積マージと一時ファイル置換で確定
  Store-->>SSE: 更新ノード差分＋統合済み利用枠を通知
  API-->>Node: 202 Accepted
  SSE-->>Client: event: update
```

- 整合性: 状態更新の主体は Hub ストア / 結果確定点はノード別一時ファイルの置換成功とメモリ状態の同時更新 / 障害時は、ファイル置換に失敗した場合メモリ状態と配信を更新せず `500` を返し既存ファイルを維持する。遅い SSE クライアントがあっても他のクライアントと Ingest 処理をブロックしない。上位 Hub への転送失敗は Hub ストアの保存と下流 SSE 配信を止めない / 境界は、同一 Hub ストアへのマージ更新をロックで直列化すること。
- モックの境界: Hub の HTTP / SSE 境界とファイル保存に仕様合意用モックの合成点は置かず、実 HTTP リクエストと一時データディレクトリで検証する。Collector の検証時は `tokscale` 実行ファイル境界のみをテスト用バイナリへ差し替える。

UC 固有の逸脱: 「Hubで配下ノードの利用状況を集約して配信する」の主成功シナリオでは Collector と Upstream Link を無効にした純粋 Hub 構成を扱い、階層中継は同 UC の拡張シナリオで Upstream Link を有効にする。「Headlessで利用状況を収集して上位Hubへ転送する」では Hub 受信 API と Hub SSE 配信を起動せず、Collector と Upstream Link のみを動かす。
