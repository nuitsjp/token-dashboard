# アーキテクチャ

全体構造、共通方針、設計上の制約の正本です。具体的な処理は実現パターンの設計、保存形式は [データ設計](design/data.md)、仕様は [ユースケース一覧](project.md#usecases) から参照します。

## 1. システムコンテキスト

```mermaid
flowchart LR
  user["[Person] 利用者・運用者"]
  desktop["[System] Token Dashboard Desktop (Windows)"]
  service["[System] Token Dashboard Windows サービス"]
  daemon["[System] Token Dashboard Agent / Hub (Linux・Windows)"]
  local["[External] 各端末のAIツール利用記録と利用枠API"]
  turzx["[External] TURZX 9.2インチ／3.5インチ USBディスプレイ"]
  releases["[External] GitHub Releases"]

  user -->|"表示閲覧、ウィジェット、接続・ロール・スタイル設定、通知確認"| desktop
  desktop <-->|"自端末の設定・状態・利用状況（名前付きパイプ）"| service
  local -->|"サービス常駐時の収集"| service
  service <-->|"WebSocket"| daemon
  user -->|"設定ファイル・サービス管理"| daemon
  local -->|"tokscaleによる日別利用量・モデル内訳・利用枠"| desktop
  local -->|"tokscaleによる日別利用量・モデル内訳・利用枠"| daemon
  desktop -->|"WebSocket（利用量・更新・リモート設定管理）"| daemon
  daemon -->|"Nest Hub階層中継（ノード別スナップショットのPush）"| daemon
  desktop -->|"表示画像（WinUSB／USBシリアル）"| turzx
  releases -->|"署名付き更新情報とインストーラー"| desktop
  releases -->|"署名付き更新情報と Agent ZIP"| daemon
```

## 2. コンテナ

各プロセスは4つの直交ロール――**Collector**（自端末収集）、**Hub**（配下ノードの受信・無期限日別保存・合算・WebSocket配信）、**Upstream Link**（上位HubへのPush転送）、**Presenter**（TURZX・ウィジェット・トレイ・分析画面・通知）――の組み合わせで動作します。

| コンテナ | 技術 | 責務 | リポジトリ内パス |
| --- | --- | --- | --- |
| デスクトップアプリ本体 | Go・Wails v3、同梱した `resvg.dll`・`tokscale.exe` | トレイ、Win32+`resvg.dll` ネイティブ描画の常駐ミニウィジェット、TURZX 出力、離席判定、Windows 通知、設定操作、新版の確認・取得・検証、本人の認証が必要な照会と同期。トレイ常駐時は収集・集約・転送・表示購読と設定保存を担当する | `cmd/`、`main.go`、`internal/`、`native/resvg/`、`themes/` |
| Windows サービス | Go・同梱の `tokscale.exe` | `token-dashboard-service.exe` が Windows 起動時からサインアウト後も履歴収集・集約・転送・表示購読と設定保存を担当する。デスクトップと同じ実行ファイルをサービス用に配置し、Wails や USB 機器の初期化前に処理を分ける | `main.go`、`background_windows.go`、`background_pipe_windows.go`、`internal/winservice/` |
| デスクトップ画面 | React・TypeScript（WebView2） | トレイから開いた時に起動するメインウィンドウ（分析ダッシュボード、ノード構成、TURZXプレビュー、Style管理、接続・ロール・通知設定、更新適用）とクイックポップオーバーを提供する。両方閉じている間はミニウィジェット表示中でも WebView2 を起動・保持しない。メイン画面をウィジェットへ畳んだときは、すぐ開き直せるように5分間だけ保持する。未保存の入力がある間は破棄しない | `frontend/` |
| Headless / Hub デーモン | Pure Go CLI（Linux・Windows、`CGO_ENABLED=0`）、Collector有効時のみ対象OS用 `tokscale` | GUI・`resvg`・USB非依存で動作するバックグラウンドプロセス。設定ファイルと環境変数に従い、Collector、Hub（収集なし純粋Hubを含む）、Upstream Link（Nest Hub中継を含む）を実行する | `cmd/`、`internal/` |
| 更新インストーラー | NSIS | デスクトップアプリと登録済みサービスの停止後にプログラムを更新し、現在の常駐方式で再開する。アンインストール時にサービスを停止・登録解除する | `build/windows/nsis/` |

状態の所有者は各プロセスのバックエンド本体です。Collector は日別（`YYYY-MM-DD`）・ツール別・モデル別のトークン内訳（`input`・`output`・`cacheRead`・`cacheWrite`・`reasoning`）と推定コスト、利用枠、直近消費速度を収集します。Hub は配下の `nodeId` ごとのスナップショットをノード別 JSON ファイル（一時ファイルからの置換）へ累積マージして無期限保存し、表示クライアントへ WebSocket で配信します。

関係線ごとのモック切り替え境界は次のとおりです。

- **Hub とクライアント／下位ノードの間**: モックの合成点は置きません。検証時は接続先 URL を制御可能な WebSocket サーバーへ向けます。
- **本体と TURZX の間**: モックの合成点は置きません。自動検証は機器未接続で行い、実表示は実機で確認します。
- **本体と GitHub Releases の間**: 段階2・3に限り更新元を署名付きのローカルフォルダーへ向け、インストーラー起動を空処理に置き換えます。
- **本体の状態と画面**: 段階2・3で新規UI（ダッシュボード・ウィジェット等）を確認する際は本番型を返すサービス境界1箇所で固定データを供給し、段階4で削除します。取得失敗時に固定値へフォールバックしません。

<a id="patterns"></a>
## 3. 実現パターン

各パターンの具体的な設計は、適用するユースケースに着手したときに `design/UCP-n.md` として作成・更新します。

| 実現パターンの設計 | 適用条件・関与コンテナ |
| --- | --- |
| [UCP-1. 受信した最新状態を表示画像にして出力する](design/UCP-1.md) | 保持・受信した最新状態と日別履歴から、TURZX用画像、プレビュー、分析ダッシュボード、トレイ表示、常駐ウィジェット、OS通知を生成して出力する。デスクトップアプリ本体、デスクトップ画面・ウィジェット、外部の Hub と TURZX |
| [UCP-2. 入力した設定を検証・保存し、実行中の処理へ反映する](design/UCP-2.md) | ロール、接続先、表示先、スタイル、通知条件を保存・反映する。常駐方式は自端末の画面からのみ切り替える。デスクトップアプリ本体、デスクトップ画面、Windows サービス、Headless / Hub デーモン |
| [UCP-3. 検証・引き渡し・外部プロセスによる確定](design/UCP-3.md) | 各端末で配布物を検証し、新版の起動を確認する。デスクトップアプリ本体、デスクトップ画面、Headless / Hub デーモン、更新インストーラー、外部の GitHub Releases |
| [UCP-4. 利用状況を収集・永続化・階層中継して配信する](design/UCP-4.md) | 各ノードの利用状況を収集して上位 Hub へ Push し、Hub で `nodeId` 単位の日別全履歴を累積マージ永続化・重複排除して下流への WebSocket 配信と上位 Hub への Nest 中継を行う。Headless / Hub デーモン、デスクトップアプリ本体、Windows サービス |

<a id="design-constraints"></a>
## 4. 設計上の制約

- Windows サービスは LocalSystem で動作し、登録した利用者のプロファイルから利用履歴を読み取ります。本人の認証が必要な同期・利用枠照会はデスクトップアプリで行います。登録・解除とサービスの更新には管理者の承認が必要です。サービス本体と収集ツールの配置、PC 単位の暗号化と保存先のアクセス制限は[データ設計](design/data.md#設定ファイル)に従います。
- サインイン時にはどちらの方式でもデスクトップアプリを起動します。サービスとの名前付きパイプは対象ユーザーにアクセスを限定し、リモート接続を拒否します。Hub の管理経路にはサービス操作を公開しません。[処理の引き継ぎ](design/UCP-2.md#background-operation)に従って二重実行を防ぎます。
- Collector、Upstream Link、Hub 受信・配信、表示購読元の受信、TURZX 送信、新版確認はそれぞれ独立した goroutine で動かし、いずれかの失敗や待機が他の処理や UI・トレイ応答を止めないようにします。
- 同一人物が端末群を管理します。子から上位 Hub に開く WebSocket 1本を、利用量送信・表示購読と端末管理（単独・全体更新、設定取得・変更、招待発行、接続テスト）で共有します。送信と購読は独立し、それぞれの利用量トークンで認証します。
- [送信または読み取りで認証した全接続](design/UCP-4.md)で端末管理を有効にします。専用の管理トークン、WSS 必須やループバック限定の条件、端末別のリモート許可フラグは設けません。
- 設定は対象端末のファイルだけに保存します。[切断確認](design/UCP-2.md#connection)を経て、他端末から親 Hub との接続を切ることも最上位 Hub を停止することもできます。`token-dashboard-agent` はプロセスを再起動せず Collector・Hub・Upstream Link を動的に再構成します。
- 全体更新は最上位 Hub が確認済みの対象と進捗を管理し、各端末は自分の更新元から取得・検証して適用します。[更新の指示と確定](design/UCP-3.md)を参照してください。
- Nest Hub 間および Collector からのデータ送信は、下位から上位 Hub への WebSocket 送信（Bearer 認証）で行います。最小単位は合算値ではなく独立した `nodeId`（と表示名）ごとのスナップショットとし、経由 Hub ID の配列（`via`）に自身の ID が含まれる受信データは循環として拒否します。
- Hub の永続化はデータディレクトリ配下の `nodeId` ごとの JSON ファイル（一時ファイルからの置換）へ日別レコードを累積マージし、保管期限を設けず全日数分を保持します。端末側で古いローカルログが削除されても、Hub に保存済みの過去日レコードは削除しません。期間集計（Today・Month・AllTime 等）は表示側のタイムゾーン基準で日別レコードから算出します。
- 複数ノードが同一プロバイダー・同一契約（`provider`＋`accountLabel`＋`planLabel`）の利用枠を報告した場合、Hub は最新の取得時刻の枠を採用して重複を排除します。各 Collector は利用枠取得の有効・無効を個別に設定できます。
- 認証トークンは書き込み用（Ingest）と読み取り用（Read）を分離でき、画面表示やログには一切出力しません。Windows デスクトップの設定保存では DPAPI で暗号化し、Headless / Hub デーモンでは環境変数または所有者限定権限の設定ファイルから読み込みます。
- TURZX への送信は1台に限り逐次で行い、最新の1枚だけを残して古い待機画像を破棄します。描画は Go 本体の SVG テンプレートと `resvg.dll` の単一経路とし、9.2インチ（回転済み Baseline JPEG）と 3.5インチ（RGB565、`Blank on update` 差分転送対応）、位置シフト、離席消灯、設定世代の一致検査、WinUSB／COM 列挙、フォント利用、多重起動防止（デスクトップ版）、外部スタイルの検査と内部コピーの制約を維持します。

<a id="style-contract"></a>
### スタイルの契約

`theme.json`の幅と高さを描画寸法として使います。標準スタイルは次の組み合わせとします。

| スタイル | 寸法 | 表示データの構成 |
| --- | --- | --- |
| Gauges | 1920×462 | 大型Gauges |
| Bars | 1920×462 | 大型Bars |
| Gauges 3.5" Landscape | 480×320 | サービスGauges |
| Gauges 3.5" Portrait | 320×480 | サービスGauges |
| Bars 3.5" Landscape | 480×320 | サービスBars |
| Bars 3.5" Portrait | 320×480 | サービスBars |

- テーマの`dataLayout`は`gauges`、`bars`、`service-gauges`、`service-bars`とし、既存のデータ項目を維持します。
- スタイル選択のID管理、適合候補の実行時導出、縦横比維持、焼き付き対策の黒画像送信、外部スタイルの取り込み検査と選択中スタイルの削除拒否・ロック順序は既存契約を維持します。
