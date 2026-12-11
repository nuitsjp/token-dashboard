# Headlessで利用状況を収集して上位Hubへ転送する

## 主アクター
運用者

## 目的
Linux または Windows の描画を持たない端末で `tokscale` により自端末の日別利用量（5種トークン内訳・ツール別・モデル別・推定コスト）・消費速度・利用枠を収集し、上位 Hub へ転送し続ける。

## 前提
対象端末に `token-dashboard-agent` と対象 OS 用の `tokscale` 実行ファイルが配置されている。

## 共通の受け入れ条件
- `collector.enabled: true`、`hub.enabled: false`、`upstream.enabled: true` の構成で、GUI や HTTP 待ち受けポートを持たずに起動し、上位 Hub へ自ノードのデータを Push する。
- `collector.enabled: true` かつ `hub.enabled: true` の併用構成でも、自ノードの収集データをローカル Hub ストアへ保存・配信（および `upstream.enabled: true` 時は上位 Hub へ転送）できる。
- `collector.collectLimits` を `false` に設定した場合は `tokscale usage --json` を実行せず、トークン利用量の収集・転送のみを行う。
- `tokscale` の実行失敗や上位 Hub への通信失敗が起きてもプロセスを終了せず、次回の周期および再試行で収集・同期を継続する。
- 認証トークンはレスポンス・エラー・診断ログに出力しない。

## シナリオ
- [Headlessで利用状況を収集して上位Hubへ転送する](scenarios/Headlessで利用状況を収集して上位Hubへ転送する.md)

## 実現パターン
- [UCP-4. 利用状況を収集・永続化・階層中継して配信する](../../design/UCP-4.md)
