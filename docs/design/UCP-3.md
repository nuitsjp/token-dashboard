# UCP-3. 検証・引き渡し・外部プロセスによる確定

適用条件と関与コンテナは [アーキテクチャの一覧](../architecture.md#patterns) を参照します。図は本体の外で確定するまでの主成功系列を役割名で示し、UC ごとの逸脱は末尾に記録します。

| 役割 | 責務 | 実装パス（段階4完了時に記入） |
| --- | --- | --- |
| 更新区画 | この PC への適用と全体の確認を分け、対象と除外理由、進捗・結果、再検証の失敗を表示する | `frontend/src/usecases/update-app/UpdateApp.tsx` |
| 機能アクセス | 本体の更新サービスから状態を取得し、状態変化の通知を画面の状態へ反映する。適用を呼び出す | `frontend/src/features/updates/queries.ts` |
| 更新サービス | 起動時と6時間ごとに更新情報を取得して署名・対象・版を検証し、新版ならインストーラーを取得してサイズとハッシュを検証して置く。検証済みの版は画面・トレイ・Windows 通知で知らせる。同じ常駐期間中、同一版の再通知と検証済みファイルの再取得を避ける。適用時に再検証し、インストーラーを起動して終了を承認する。タスクトレイのメニュー項目は `main.go` が出し入れする | `internal/updates/service.go`、`internal/updates/manifest.go`、`internal/updates/install_windows.go`、`main.go` |
| 全体更新 | 現在の接続と確認済みの対象を照合し、最上位 Hub が指示と結果を管理する | `internal/fleet/`、`internal/hubwire/`、`internal/hubserver/`、`internal/hubupstream/` |
| Agent の適用 | 自身の OS・CPU の署名済み情報から ZIP を取得し、実行中の Agent を置き換えて同じ引数で起動する | `cmd/token-dashboard-agent/update.go`、`restart_unix.go`、`restart_windows.go` |
| 更新元 | GitHub Releases の最新リリースから、`update.json` と同じリリースのインストーラーを HTTPS で読み出す。URL と公開鍵は `build/app.json` の `updateSource`・`updatePublicKey` に置く | `internal/updates/source.go` |
| 更新インストーラー | 旧プロセスの終了を待ってから、ファイル、アンインストール情報、サインイン時の自動起動の登録を更新し、新版を起動する | `build/windows/nsis/project.nsi` |
| リリース準備 | 配布物のサイズとハッシュを入れた更新情報をリポジトリ外の秘密鍵で署名して、デスクトップ用の `update.json` と Agent 用の `update-agent-<OS>-<CPU>.json` を作る | `cmd/release/main.go` |

```mermaid
sequenceDiagram
  actor User as 利用者
  participant UI as 更新区画
  participant Q as 機能アクセス
  participant S as 更新サービス
  participant Src as 更新元
  participant I as 更新インストーラー
  S->>Src: 起動時と6時間ごとに update.json を取得
  Src-->>S: 署名付きの更新情報
  S->>S: 署名・対象アプリと CPU・版を検証
  S->>Src: インストーラーを取得
  Src-->>S: インストーラー
  S->>S: サイズとハッシュを検証し、データ領域に置く
  S-->>Q: 検証完了を画面、タスクトレイ、Windows 通知に反映
  Q-->>UI: 版番号と適用ボタンを表示
  User->>UI: Update this PC
  UI->>Q: 適用
  Q->>S: Apply
  S->>S: サイズとハッシュを再検証
  S->>I: 起動して引き渡す
  S->>S: 終了を承認し、アプリを終了する
  I->>I: 旧プロセスの終了を待ち、ファイルと登録を更新
  I->>User: 新版のアプリを起動
```

- 整合性: 状態更新の主体は、配置までが更新サービス、確定がインストーラー / 結果確定点はインストーラーによるファイルと登録の更新の完了 / 障害時は、確認・取得・再検証の失敗なら現行版のまま動き続け、配置途中のファイルを削除する。インストーラーは旧プロセスの終了を確認できなければ何も変更せずに中止する / 境界は、更新サービスの操作を1件ずつ処理し、適用後はアプリを終了すること。
- 通知の `Review updates` は NSIS が登録したアプリ ID ごとのプロトコルで `--show` を呼び、タスクトレイの同名の項目も選択画面を開く。外部からの起動引数で更新を実行しない。
- モックは更新状態と対象一覧を返す画面の取得処理に置き、6台の固定データで対象の確認、取り消し、部分失敗を確認した。実装時に除去し、配布版では Wails のサービスだけを呼ぶ。

## 全体更新の指示と確定

1. [利用量の接続](UCP-4.md)で `session.ready` の `devices` が有効なとき、子が `device.list` で自分と配下の接続 ID、版、許可と対応状況を伝える。Hub と Collector を兼ねるプロセスは1台とする。読み取りだけの端末は管理権限または更新許可を設定したときに参加する。
2. 最上位 Hub の画面は直接操作できる。配下から操作する場合は各区間で専用の Bearer トークンを `X-Update-Authorization` に設定し、親が管理権限を判定する。トークンを次の区間には転送しない。管理用の端末情報と進捗は `update.state` で管理権限のある接続だけへ配信する。端末間では WSS を使い、同一マシンのループバックは WS も許可する。
3. この PC が確認した署名付きの版と、最上位 Hub、操作端末、接続ごとの識別子を含む対象一覧から SHA-256 を計算する。確認後、`update.request` で要求 ID、版、操作端末 ID とこのハッシュを送る。最上位 Hub が再計算し、変更、重複、同時実行を拒否する。拒否は `update.rejected` で返す。
4. [確認済みの一覧](data.md#全体更新の結果)を保存し、深い階層から同じ深さの端末へ `update.apply` を送る。指示は要求 ID、端末 ID、確認した接続の識別子、版と期限だけを含む。中継 Hub はその接続を報告した配下へ送る。受信側は自身の許可、または自分が確認した要求と版の一致を確かめる。
5. 端末ごとにビルド時の更新元と公開鍵を使う。署名・対象・指定版を照合し、サイズと SHA-256 を検証して適用する。Agent は ZIP から決められた名前の実行ファイルだけを取り出す。Linux ではプロセスを置き換え、Windows では停止処理後に新版を起動する。起動処理でエラーになれば直前の実行ファイルに戻す。
6. `update.failed` は失敗、未送信で切断した端末は対象から外し、同じ ID の端末が別の接続で指定版を報告したら成功とする。各階層の期限は10分とし、期限を過ぎても起動を確認できない端末は未確認とする。最上位 Hub は最後に自身を更新し、再起動後に結果を確定する。

UC 固有の逸脱: なし
