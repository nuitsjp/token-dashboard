# UCP-4. 利用状況を収集・永続化・階層中継して配信する

適用条件と関与コンテナは [アーキテクチャの一覧](../architecture.md#patterns) を参照します。図は Hub 集約・保存・配信の主成功系列を役割名で示し、収集・階層中継の役割と UC ごとの逸脱を合わせて記録します。

| 役割 | 責務 | 実装パス（段階4完了時に記入） |
| --- | --- | --- |
| Windows のバックグラウンド処理 | トレイとサービスで収集、Hub、上位接続の処理を共用する。サービスから利用状況と接続状態をデスクトップへ送り、既存の端末管理要求をサービス側の接続に中継する | `main.go`、`background_windows.go`、`background_pipe_windows.go`、`internal/collector/collector.go`、`internal/usage/usage.go`、`internal/usage/connection.go`、`internal/fleet/relay.go`、`internal/fleet/link.go` |
| デーモンの構成管理 | 設定ファイルと環境変数から自身のロール（Collector・Hub・Upstream Link）、`hubId`・`nodeId`、データ保存先、認証トークンを読み込み、[設定とファイル権限](data.md#デーモン設定ファイル)を検証する。保存のたびにプロセスを再起動せず3ロールを動的に再構成する。収集だけでも全停止でも起動・保存できる | `internal/agentconfig/config.go`、`internal/agentconfig/perm_unix.go`、`internal/agentconfig/perm_other.go`、`cmd/token-dashboard-agent/main.go` |
| Hub の稼働確認 | `status` は自身の設定と `GET /healthz` の Hub ID を照合し、待受アドレスと Tailscale Serve の転送設定から接続先を表示する。保存済みのノードファイルを読み取り、Dashboard と同じオンライン判定を使う。デーモンの起動、ストアの初期化、トークンの送信は行わない | `cmd/token-dashboard-agent/status.go`、`cmd/token-dashboard-agent/serve.go`、`internal/hubstore/store.go` |
| Collector 収集 | 自端末の `tokscale` から日別のトークン5種内訳、ツール別・モデル別内訳、推定コスト、利用枠（有効時）、直近消費速度を収集し、自ノードのスナップショットを生成する。監視パス変更時（SQLite の `-shm` や空 `-wal` 等のノイズを除外）の変更クライアント限定・直近日増分収集（最小間隔 10 秒、オンデマンド常駐 stdio ワーカー対応、アイドル 45 秒自動終了）、無変更時の軽量ハートビートと 30 分整合、6 時間ごとの料金表更新、Cursor 同期の指数バックオフ、利用枠の 2 分周期取得で負荷を抑える | `internal/collector/collector.go`、`internal/collector/tokscale.go`、`internal/collector/platform_windows.go`、`internal/collector/platform_other.go`、`internal/dirwatch/`、`internal/tokscale/`、`cmd/token-dashboard-agent/main.go` |
| Antigravity 同期 | 起動時と 60 秒ごとに Windows のプロセス・`daemon/hub_*.json` 候補を確認し、稼働中 IDE がある場合のみ接続確認と同期を行いキャッシュを次の集計で取り込む。利用枠の取得が無効でも動作する。デスクトップで Local 取得を併用するときは [Local 側](UCP-1.md) だけが同じキャッシュを同期する | `internal/antigravity/sync.go`、`internal/antigravity/probe_windows.go`、`internal/collector/collector.go`、`main.go` |
| Hub 受信・配信 | `GET /healthz` と `GET /api/v1/ws` を提供する。WebSocket の接続時に送信・購読権限をそれぞれ確認し、認証に成功した接続には `session.ready` で許可された操作と上流 Hub の基本情報（`hubId`、`hubName`、`nodeName`、`version`）を返す。送信だけの端末でも接続図に名前と版を表示できる。利用状況の購読には読み取り権限を要求し、端末管理チャネルはすべての認証済み接続で有効にする。購読側はストアの購読を登録した時点の全履歴と配信元端末情報（初回収集前でも Collector 兼任を識別できる `collectorEnabled` を含む）を取得し、確定後の差分を受信する | `internal/hubserver/server.go`、`internal/hubwire/message.go` |
| Hub ストア | 入力形式と `via` を検証して、[保存と復元の規則](data.md#hub-保存と復元の規則)に従い日別のレコードをマージする。利用量・利用枠の内容・メタデータに実質的な変化がある場合は保存確定後にメモリと配信を更新し、無変化のハートビートや一時的な消費速度更新のみの場合はメモリと配信を更新して 10 分ごとまたは終了時の `Flush` でまとめて保存する。遅い購読者向けの待機分は日別の最新値にまとめる | `internal/hubstore/store.go`、`internal/hubstore/model.go` |
| 上位 Hub への接続 | 上位 Hub へ子から接続する。送信時は自端末の表示元を付け、Hub なら配下の端末にも `via` と `viaHosts` を追加する。受理の確認前に切断した分は保持し、再接続後に再送する。拒否の原因となった端末を切り分け、正常な端末の転送を継続する。表示を購読するときは同じ接続の利用量を表示用にマージする | `internal/hubupstream/forwarder.go`、`internal/hub/receiver.go`、`main.go`、`cmd/token-dashboard-agent/main.go` |

```mermaid
sequenceDiagram
  participant Child as 子ノード
  participant Hub as 親Hub
  participant Store as Hubストア
  Child->>Hub: /api/v1/ws に接続
  Hub-->>Child: session.ready（送信・購読権限と端末管理の対応状況）
  Hub->>Store: 購読登録と初期状態の取得
  Hub-->>Child: usage.snapshot（初回の全履歴）
  Child->>Hub: usage.push（要求IDとノード別の利用状況）
  Hub->>Store: 検証・保存
  Store-->>Hub: 保存確定・購読者への差分
  par 送信元への応答
    Hub-->>Child: usage.result（同じ要求IDと受理結果）
  and 購読先への配信
    Hub-->>Child: usage.update（更新日・端末情報・統合した枠）
  end
```

- 通信は JSON のテキストメッセージを使い、`type` に応じて `payload` を読み、要求と応答を `id` で対応付ける。送信用は `X-Ingest-Authorization`、読み取り用は `Authorization` にそれぞれ Bearer トークンを付ける。どちらも認証できなければ接続を拒否する。接続ごとに単一の読み手を置き、生存確認と書き込みを並行する。Hub の利用量受信は 16 MiB、購読側の受信は 32 MiB を上限とする。
- 認証済みの同じ接続で[設定取得・変更、招待発行、接続テスト](UCP-2.md#connection)と[端末一覧の共有、単独・全体更新](UCP-3.md#ノード単独更新と全体更新の指示と確定)を中継する。送信だけ、購読だけの接続も対象にする。
- 結果は保存確定時に `accepted`、入力不正なら `invalid`、循環は `cycle`、権限不足は `unauthorized`、書き込み失敗は `storage` を返す。書き込みが完了しない場合はメモリと配信内容を維持する。端末別ファイルの置換とメモリ更新はストアのロック下で行う。上位の切断中も手元への保存と配信は継続する。
- モック境界は設けず、実際の WebSocket と一時データディレクトリで検証する。Collector の検証時は `tokscale` をテスト用バイナリへ差し替えられる。

UC 固有の逸脱として、純粋 Hub は Collector と上位転送を起動せず、階層中継では上位転送を有効にする。Headless の送信専用端末は待受も表示用の購読も行わない。

Windows 版は[常駐方式の切り替え](UCP-2.md#background-operation)で、既存のロール構成、表示購読、Hub 管理経路をまとめて引き継ぐ。サービス稼働中にデスクトップアプリを開いても上位 Hub との接続を追加せず、サービスから最新の集計と接続状態を受け取る。表示側の切断でサービスの収集や配信を止めない。

サービスで自端末を収集する場合、登録した利用者のプロファイルを指定し、`tokscale --offline --home <プロファイル> graph --no-spinner` を起動時・ログ変更検知時・30分整合時に実行する。対象はこのプロファイルから読み取れる対応履歴であり、別アカウントのプロファイルを探索しない。Hub ロールを無効にしていても自端末の履歴をノード別ファイルに保存する。

本人の認証が必要な Cursor・Antigravity の同期と `usage --json` による利用枠照会はデスクトップ側で実行する。サービスには解析した利用枠だけをローカルパイプで渡す。デスクトップが終了したら照会を休止し、履歴の更新だけで利用枠の取得時刻を進めない。

Desktop はロール変更後も上流の接続条件が同じなら WebSocket を維持する。送信が続く場合は上流表示を停止しても親との通信を切らない。

設定変更で対象端末が接続を切断・再構築する場合は、確定した結果を送ってから同じ WebSocket に Ping を送り、先行メッセージの受信を Pong で確認する。待機は最大5秒とし、保存確定後は Pong が届かなくても変更を反映する。更新インストーラーの検証と起動はサインイン中のデスクトップが担当する。
