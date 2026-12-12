# Headlessで利用状況を収集して上位Hubへ転送する

- 種別: 主成功
- UI確認: 不要

## 開始条件
稼働中の上位 Hub（`home-ubuntu`）と、隔離したホームディレクトリに AI ツールの利用ログを置いた Headless エージェント設定（`hub.enabled: false`、`collector.enabled: true`、`collector.collectLimits: false`、`upstream.enabled: true`、`nodeId: "work-win-b"`）が用意されている。

## 手順
| # | アクター | システム |
| --- | --- | --- |
| 1 | 運用者が上位 Hub の `GET /api/v1/stream` に表示クライアントを接続し、Headless 設定で `token-dashboard-agent` を起動する | Headless エージェントが HTTP 待ち受けを行わずに `tokscale graph --no-spinner` を実行し、日別5種トークン・コスト・ツール別・モデル別内訳を含むスナップショットを上位 Hub の `POST /api/v1/ingest` へ送信する。上位 Hub が保存を確定し、表示クライアントへ `update` イベントを配信する |
| 2 | 端末の隔離ホームディレクトリに新しい AI ツール利用ログを追記する | 次の収集周期で Headless エージェントが変化を検知して再収集し、更新された日別レコードと消費速度を上位 Hub へ送信する。上位 Hub が更新を保存し、表示クライアントへ新しい `update` イベントを配信する |
| 3 | 運用者が Headless エージェントを終了する | 進行中の収集と転送を停止して正常終了する |

## 受け入れ条件
- 上位 Hub のノード別 JSON（`work-win-b.json`）に5種トークン内訳・推定コスト・ツール別（`claude`）・モデル別（`claude-sonnet-4-5`）が保存され、`via` は空（直接送信）である。
- `collector.collectLimits: false` では利用枠が未設定のまま送信され、エラーにならない。
- 手順2の後、追加されたトークン数とコストが上位 Hub の最新状態と保存ファイルに反映される。
- 標準エラー出力に認証トークンが含まれない。
