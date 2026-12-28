# Token Dashboard のプロジェクト定義

プロジェクト共通の要件・制約、ユースケース一覧、確認した事実、および実行・検証手順の正本です。全体構造は [アーキテクチャ](architecture.md) を参照します。

## 1. 目的と範囲

| 項目 | 内容 |
| --- | --- |
| 解決する問題・達成したい結果 | 自宅や会社など複数の Windows・Linux 端末における AI ツールのトークン利用量・推定コスト・モデル内訳と利用枠の残量を、`tokscale` を基盤として独自 Hub（階層的な Nest Hub を含む）へ集約・無期限保管し、TURZX USB ディスプレイおよび Windows デスクトップ（ウィジェット、トレイ、分析ダッシュボード、通知）で常時把握・分析できるようにする |
| 利用者・利用場面 | 複数の Windows PC や Linux サーバー（Ubuntu、WSL2 等）を併用して開発し、拠点内の中継 Hub や Tailscale 越しの最終 Hub に利用状況を集約して、手元の Windows PC と TURZX で確認する |
| 今回の対象 | `tokscale` を用いた独自収集（Collector）、収集を行わない純粋 Hub を含む独自 Hub（ノード別・日別全日数データの無期限 JSON 保存と WebSocket 配信）、上位 Hub への転送と階層中継（Upstream Link / Nest Hub）、描画を行わない Headless / Hub デーモン（`token-dashboard-agent`）の Linux・Windows 対応。Windows デスクトップアプリ（`token-dashboard.exe`、アプリ ID `io.github.nuitsjp.token-dashboard`）での内蔵ロール実行、リモート Hub 購読、TURZX 9.2インチ・3.5インチ表示（スタイル管理・焼き付き防止を含む）、分析ダッシュボード画面（日別ヒートマップ・推移、ノード別・モデル別・キャッシュ効率、消費速度）、デスクトップ常駐ウィジェット、タスクトレイの動的概要表示、利用枠・コスト・ノード途絶の Windows 通知、NSIS インストーラーと GitHub Releases による自動更新 |
| 今回の対象外 | `Javis603/token-monitor` Hub との接続互換性（v1.0.0 で廃止）。プロンプト本文や会話生ログの収集・転送。対応する9.2インチ・3.5インチ以外の USB ディスプレイ機種と複数台への同時 USB 送信。Linux・macOS 向けの GUI デスクトップ画面。インストーラーの Authenticode コード署名 |

## 2. 制約・品質要求・受け入れ条件

- **動作環境**: デスクトップアプリは Windows 11（x64）と WebView2 Runtime、TURZX 9.2インチ（USB `1CBE:0092`、WinUSB）または対応3.5インチ USB シリアル機種を対象とします。Headless / Hub デーモンは Linux（x64 / arm64）および Windows（x64 / arm64）を対象とし、GUI ランタイムや USB ドライバーを要求しません。
- **独自収集（Collector）**: 対象 OS 用の `tokscale` 実行ファイルから日別のトークン内訳（`input`・`output`・`cacheRead`・`cacheWrite`・`reasoning`）、ツール別・モデル別のトークン数と推定コスト、および利用枠を取得します。利用枠ポーリングの有効・無効はノードごとに切り替えられます。
- **Hub 集約・Nest Hub と保存**: Hub は配下の Collector および下位 Hub から `nodeId` 単位のスナップショットを Push（Bearer 認証）で受信し、日別レコードを保管期限なしで全日数分、ノード別 JSON ファイルとして保存します。端末側で過去ログが消えても保存済みの過去日レコードを維持します。循環経路（`via`）の拒否と、同一アカウント利用枠の最新マージを行います。下流への配信は WebSocket で行い、切断時は1秒から倍（上限60秒）で再接続します。
- **秘密情報の保護**: 認証トークンは画面やログに出力しません。接続先の Hub URL は接続設定で確認でき、ログには記録しません。運用者が `token-dashboard-agent status` を実行したときは、この端末で提供する Hub の URL だけを接続用に表示し、転送先やトークンは出力しません。Windows 版のデスクトップとサービスは DPAPI で PC 単位に暗号化し、アクセスを制限した ProgramData 配下に保存します。デーモンでは環境変数または所有者権限の設定ファイルで扱います。
- **SYSTEM の画面**: Connection、Notifications、General は外周の余白と角丸をなくし、サイドバー右側の全領域を使います。画面内部の操作に必要な余白は維持します。
- **Windows 表示と通知**: TURZX 出力（Usage Limits の選択、巡回、スタイル契約、焼き付き防止）、タスクトレイ動的表示・ポップオーバー、WebView2 を常駐させないネイティブ描画（Win32 + `resvg.dll`）の常駐ミニウィジェット、分析ダッシュボード画面、および利用枠の閾値低下・リセット回復・コスト超過・ノード途絶の Windows 通知を提供します。
- **障害の独立**: 収集、上位 Hub への Push、Hub 配信、表示購読、USB 通信の失敗や切断は互いにもう一方を止めず、プロセスも終了しません。上位 Hub への送信失敗時はローカル状態を保持して再試行し、再接続時に未同期分を反映します。
- **配布と更新**: デスクトップ版は NSIS インストーラー、Agent は Linux・Windows の OS・CPU 別 ZIP を公開し、各配布物の情報に Ed25519 で署名します。デスクトップでこの PC だけ、指定した1台だけ、または最上位 Hub の配下を含む全体を選べます。更新対象を事前に確認し、各端末で更新情報の署名と配布物のハッシュを検証してから適用します。
- **完了の条件**: 受け入れ条件は各シナリオに書きます。`node scripts/run.mjs verify` の合格を完了の条件とし、USB 実機表示や実 Hub 接続は実環境で確認します。

<a id="usecases"></a>
## 3. ユースケース一覧

ユースケースの共通事項は `usecases/<名称>/README.md`、シナリオと固有の受け入れ条件は `scenarios/<名称>.md` に記載します。案の検討・保存は [提示と保存の手順](standards/mock-driven-development.md#discussion) に従います（未着手のユースケースは名称だけを置き、本文とリンクは作りません）。

| ユースケース | 主アクター | 目的 | 実装順序 | 実現パターン | モック適用 |
| --- | --- | --- | --- | --- | --- |
| [Hubで配下ノードの利用状況を集約して配信する](usecases/Hubで配下ノードの利用状況を集約して配信する/README.md) | 運用者 | 配下の Collector や下位 Hub から受けたノード別の利用状況を全日数保存・合算し、WebSocket 配信と上位 Hub への Nest 中継を行う | 1 | [UCP-4](design/UCP-4.md) | 対象外 |
| [Headlessで利用状況を収集して上位Hubへ転送する](usecases/Headlessで利用状況を収集して上位Hubへ転送する/README.md) | 運用者 | Linux または Windows の Headless 環境で自端末の利用量・利用枠を収集し、上位 Hub へ送信し続ける | 2 | [UCP-4](design/UCP-4.md) | 対象外 |
| [利用状況の取得元と表示先を設定する](usecases/利用状況の取得元と表示先を設定する/README.md) | 利用者 | 自端末および Hub 経由で接続中の他端末の役割・接続設定と、自端末の表示先 TURZX を設定する | 3 | [UCP-2](design/UCP-2.md) | 対象 |
| [利用状況をUSBディスプレイに表示する](usecases/利用状況をUSBディスプレイに表示する/README.md) | 利用者 | 表示購読元の最新のトークン数・推定コストと利用枠を、TURZX とプレビューに常時表示する | 4 | [UCP-1](design/UCP-1.md)、[UCP-2](design/UCP-2.md) | 対象 |
| [ダッシュボードで利用状況とノード構成を分析する](usecases/ダッシュボードで利用状況とノード構成を分析する/README.md) | 利用者 | 利用量と推定コストの増減を、期間・日・ツール・モデル・端末・Hub で絞り込み、視点を切り替えて原因までたどる | 5 | [UCP-1](design/UCP-1.md) | 対象 |
| [タスクトレイで利用状況の概要を確認する](usecases/タスクトレイで利用状況の概要を確認する/README.md) | 利用者 | メインウィンドウを開かずにタスクトレイのアイコン状態・ツールチップ・ポップオーバーで主要指標を確認する | 6 | [UCP-1](design/UCP-1.md) | 対象 |
| [デスクトップウィジェットで利用状況を常時表示する](usecases/デスクトップウィジェットで利用状況を常時表示する/README.md) | 利用者 | デスクトップ上の常駐ミニウィジェットで最新の利用状況・消費速度・利用枠残量を常時確認し、必要なときにメイン画面へ広げる | 7 | [UCP-1](design/UCP-1.md)、[UCP-2](design/UCP-2.md) | 対象 |
| [利用枠とコストの通知を受け取る](usecases/利用枠とコストの通知を受け取る/README.md) | 利用者 | 利用枠の残量低下・100%リセット回復・コスト上限超過・ノード途絶を Windows 通知で受け取る | 8 | [UCP-1](design/UCP-1.md)、[UCP-2](design/UCP-2.md) | 対象 |
| [新版を確認してアプリを更新する](usecases/新版を確認してアプリを更新する/README.md) | 利用者 | 起動時にバックグラウンドで GitHub Releases の新版を検出し、この PC、指定した1台または接続中の端末全体を確認して更新する | 9 | [UCP-3](design/UCP-3.md) | 対象 |
| [Style一覧を閲覧する](usecases/Style一覧を閲覧する/README.md) | 利用者 | アプリに定義された表示スタイルを、現在の表示を変えずに見比べる | 10 | [UCP-1](design/UCP-1.md) | 対象 |
| [Styleを追加する](usecases/Styleを追加する/README.md) | テーマ作者 | 組み込み以外の表示スタイルをアプリの定義に加え、対応する表示先で使用する | 11 | [UCP-1](design/UCP-1.md)、[UCP-2](design/UCP-2.md) | 対象 |
| [Styleを削除する](usecases/Styleを削除する/README.md) | テーマ作者 | 追加した表示スタイルを1つアプリの定義から取り除く | 12 | [UCP-1](design/UCP-1.md)、[UCP-2](design/UCP-2.md) | 対象 |
| [USBディスプレイの焼き付きを防ぐ](usecases/USBディスプレイの焼き付きを防ぐ/README.md) | 利用者 | TURZX の表示位置を少しずつずらし、席を離れている間は消灯して、焼き付き・残像を防ぐ | 13 | [UCP-1](design/UCP-1.md)、[UCP-2](design/UCP-2.md) | 対象 |
| [設定を編集する](usecases/設定を編集する/README.md) | 利用者 | 設定対象ごとに現在の状態やプレビューを確認しながら設定を変更する | 14 | [UCP-2](design/UCP-2.md)、[UCP-4](design/UCP-4.md) | 対象 |

タスクトレイの基本操作、ウィンドウ開閉、終了はデスクトップ表示の操作に含め、方式ごとの動作は[このPCの常駐方式を切り替える](usecases/設定を編集する/scenarios/このPCの常駐方式を切り替える.md)に従います。

<a id="design"></a>
## 4. 確認した事実

### tokscale

- [junhoyeo/tokscale v4.25.0](https://github.com/junhoyeo/tokscale/tree/292f84c4881560a3a77c492b2409b45fa56ac4a1) を使います。Windows の同梱版は[ビルド時](../native/tokscale/build.mjs)にこのコミットを取得し、[Antigravity の検出と利用枠取得の変更](../native/tokscale/antigravity.patch)、[ローカル接続の Win32 直接確認処理](../native/tokscale/windows_hub.rs)、[起動時の処理の変更](../native/tokscale/startup.patch)、[キャッシュ・増分収集・常駐ワーカー最適化](../native/tokscale/perf.patch)を適用します。PowerShell や `netstat` を起動せず Win32 API（PEB 読み取りと `GetExtendedTcpTable`）で直接 Antigravity 候補プロセスとループバック HTTPS 待ち受けを照合します。また、シャード単位のオンデマンド読み込み、キャッシュ維持型増分スキャン、Codex 追記時の単一パス／ストリーミング SHA-256 検証、読み取り専用 SQLite の非破壊オープン（`immutable=1`）、Antigravity DB キャッシュ、料金表バイナリサイドカー、オンデマンド stdio ワーカーと遅延シャード書き出し、Grok RPC 失敗クールダウンを提供します。
- Windows 同梱版が Antigravity CLI から利用枠を取得するには `agy` 1.5.22 以降が必要です。バージョンを確認して `agy usage --json` を実行し、認証できない場合もブラウザーでログインを求めません。
- [Antigravity の CLI 実装](https://github.com/junhoyeo/tokscale/blob/v4.25.0/crates/tokscale-cli/src/antigravity.rs) では、`antigravity status --json` の `detectedConnections` で稼働中の接続数を取得できます。`antigravity sync` は一部のセッションを保存してもエラーを返すことがあります。
- `graph --no-spinner` の日別の `tokenBreakdown`（`input`・`output`・`cacheRead`・`cacheWrite`）と `totals.cost` から求めた期間集計が `--today --json`・`--month --json`・`--json` の合計と一致し、日別の `clients[]` がツールごとの `tokens`（`reasoning` を含む5種）と `cost` を持つことを確認済みです。
- 利用枠（`usage --json`）はプロバイダーごとの `metrics` に `label`・`used_percent`・`remaining_percent`・`resets_at` を持ち、`email` が空のときは `account`（`label`、空なら `id`）を `accountLabel` として使用します。`cursor sync --json` は終了コード0の JSON（`synced`・`error`）で同期結果を返します。

### TURZX 9.2インチ・Wails とフォント

- TURZX 9.2インチ（USB `1CBE:0092`、WinUSB bulk IN/OUT、DES-CBC 鍵 `slv3tuzx` による512バイト制御ヘッダー、462×1920 JPEG/PNG 送信、再起動コマンド `11`、`GUID_DEVINTERFACE_USB_DEVICE` による列挙）の確認済み仕様は [TURZX 操作アーキテクチャ](turzx-architecture.md) と一致しています。
- `github.com/wailsapp/wails/v3 v3.0.0-beta.23` は Windows のタスクトレイ（`SystemTray`）と多重起動防止（`SingleInstanceOptions`）を提供し、Windows 11 標準の游ゴシック（`YuGothM.ttc`・`YuGothB.ttc`）を描画に使用できます（[テーマ描画方式の調査結果](research/theme-rendering.md) 参照）。
- Windows 版の WebView2 は [起動時](../main.go)に `--enable-low-end-device-mode` と `--disable-gpu` を指定し、ソフトウェア描画で GPU の常駐メモリを抑えます。操作時の CPU 負荷が増えることがあります。[ブラウザーフラグ](https://learn.microsoft.com/en-us/microsoft-edge/webview2/concepts/webview-features-flags)は長期サポートが保証されないため、ランタイム更新時に表示と負荷を再確認します。
- デスクトップ版とその E2E では、[ビルド時](../scripts/build-webview.mjs)に一時的なモジュール定義とオーバーレイで Wails に次の変更を適用します。共有モジュールは変更しません。Wails 更新時は両方の適用箇所を確認します。`go build` の直接実行には適用されません。
  - リクエストの中断検出に使う `Network.enable` で、記録する応答本文をセッションごとに合計64 KiB、1件16 KiBまでに制限します。
  - [表示状態の変更時](../build/windows/_webview2/memory_windows.go)に、[ICoreWebView2_19](https://learn.microsoft.com/en-us/microsoft-edge/webview2/reference/win32/icorewebview2_19) の `MemoryUsageTargetLevel` を非表示時は Low、再表示時は Normal にします。Low ではメモリがページアウトされることがあり、確保済みのメモリ全体を解放する保証はありません。

<a id="commands"></a>
<a id="execution"></a>
## 5. 実行・切り替え・検証手順

Hub への招待で使う Windows ファイアウォールの規則とクリップボードはデスクトップ版で確認します。検証用サーバーの E2E では OS のクリップボードを変更せず、接続文字列の内容と権限は `internal/settings` のテストで確認します。

### USB Display を確認する

環境構築後、下記のデスクトップ版の起動手順で実 Hub の利用状況を受信し、[表示と離席の設定を編集する](usecases/設定を編集する/scenarios/表示と離席の設定を編集する.md)の操作と表示を確認する。
USB Display の設定は通常の起動で実機・実設定を使用する。固定データを使用する画面は配布しない。

### Windows の常駐方式の確認

Windows で環境構築後、プロジェクト直下で `node scripts/run.mjs generate`、`npm --prefix frontend run build`、`node scripts/build.mjs desktop-dev` を順に実行します。別のデスクトップ版を終了し、確認用 PowerShell で `WAILS_WEBVIEW_DEBUG_PORT` に空きポートを指定して `.\bin\token-dashboard.exe --show` を起動します。普段の設定で実 Hub のデータを受信できることを確認します。Web 検証サーバーには常駐方式の操作を表示しません。

1. `http://wails.localhost/#/general` で常駐方式と稼働状態を確認します。`Collapse` でウィジェットに畳み、`Open dashboard` で開き直します。× で閉じ、トレイから再表示します。
2. `Windows service` を選び、Windows で管理者の承認を行います。サービス実行用の個人パスワードや本人へのログオン権限付与を求めず、`TokenDashboard` が LocalSystem で自動起動する設定になります。承認を取り消すと元の方式を維持します。
3. `Running` を確認し、トレイの `Exit desktop app` 後もサービスが新しい利用履歴を取り込むことを確認します。本人の認証が必要な照会は休止し、再度アプリを起動すると同じ Hub に接続して照会を再開します。配布版はサインイン時にデスクトップアプリを自動起動します。
4. `System tray` に戻し、設定と履歴を維持してサービス登録が消えたことを確認します。トレイの `Exit` で終了します。開発版と配布版はどちらも実際の登録状態を照会し、失敗時は原因を表示します。

### 共通の実行環境

作業ディレクトリはリポジトリのルートです。Go 1.25以上、Git、Rust（`rustup` と `cargo`）、`.nvmrc` と一致する Node.js、Python 3、WebView2 Runtime を用意します。Windows 版の初回ビルドには MSVC の C++ ビルドツールと、GitHub・Rust ツールチェーン・依存パッケージを取得できるネットワーク接続が必要です。tokscale は取得したソースの `rust-toolchain.toml` と `Cargo.lock` を使います。インストーラーの作成には NSIS 3.11以上も必要です。

段階5の起動環境は [エージェント行動指針](../AGENTS.md) に従います。ゲージ配置の完成系監査では、インストール済みアプリを終了してから、保存済みの実 Hub 接続設定を監査用ディレクトリへ複製し、今回の変更を含むデスクトップアプリを起動します。

```powershell
$auditDir = Join-Path (Get-Location) '.test-data/gauge-real-app'
New-Item -ItemType Directory -Path $auditDir -Force | Out-Null
Copy-Item -LiteralPath (Join-Path $env:ProgramData 'io.github.nuitsjp.token-dashboard/settings.json') -Destination (Join-Path $auditDir 'settings.json')
$env:WAILS_DATA_DIR = $auditDir
$env:WAILS_WEBVIEW_DEBUG_PORT = '9347'
try {
    node scripts/run.mjs dev
} finally {
    Remove-Item Env:WAILS_DATA_DIR, Env:WAILS_WEBVIEW_DEBUG_PORT
}
```

トレイからウィンドウを開き、`Connection` で利用者の実 Hub から自端末に向かう表示用の矢印と、受信状態 `Receiving from Hub` を確認します。`USB Display` の `Style` で Gauges を選び、`Usage Limits` で受信した利用枠の選択を切り替え、契約や円の数が変わっても円の位置が7列の格子に固定されていること、円が7つを超える契約が飛ばされて収まる契約が表示されること、Tokens の左端が先頭のパネルの左端にそろうことを確認します。自動確認は `playwright-cli attach --cdp=http://127.0.0.1:9347` でアプリの WebView2 に接続して行い、操作後は元の選択状態に戻します。アプリをトレイの `Exit` で終了し、開発起動のターミナルで Ctrl+C を押して監視プロセスも止めます。元の設定ファイルは変更しません。

mise を使う場合は、`mise install` で `mise.toml` の版のツールを導入し、下表の `node scripts/run.mjs <コマンド>` の代わりに `mise run <コマンド>` を実行できます（例: `mise run dev`、`mise run verify`）。`mise run release` に続けて書いた引数は、`scripts/run.mjs release` へそのまま渡します。

| 目的 | コマンド | 期待結果 |
| --- | --- | --- |
| 環境構築 | `node scripts/run.mjs setup` | Wails CLI を `.tools/` に導入し、Go と npm の依存を取得して Go バインディングとルートツリーを生成します |
| Windows 版の収集ツールだけをビルド | `node scripts/build.mjs tokscale` | デスクトップ版と同じ `bin/tokscale.exe` を作ります。デスクトップ版と検証用サーバーの Windows ビルド時には自動で実行します |
| 開発起動 | `node scripts/run.mjs dev` | 開発用の Vite はポート 9345 を使います（Wails の既定の 9245 は、ほかの Wails プロジェクトと重なりやすいため変えています）。アプリがタスクトレイに常駐します。ウィンドウは最初は表示せず、トレイのアイコンのクリックか、トレイのメニューの `Open` で開きます |
| 終了 | トレイのメニューの `Exit`、または起動したターミナルで Ctrl+C | `Exit` でアプリが終了します。`dev` では、変更を監視する `wails3 dev` と Vite が `Exit` の後も残るため、ターミナルで Ctrl+C を押して止めます。ウィンドウの閉じるボタンではウィンドウを破棄してタスクトレイ常駐を続けます |
| 全体検証 | `node scripts/run.mjs verify` | 手元では生成、型検査、Lint、単体テスト、Go のテストと vet、文書検査、E2E がすべて合格します。Windows では同梱版 tokscale の Antigravity 関連テストも実行します。生成のあと、画面の検査と検証用サーバーのビルド、Go のテスト、vet、文書検査を並列に実行し、出力の各行に `[check:go]` のようにタスク名を付けます |
| TURZX 実機の列挙 | `$env:TURZX_DEVICE_TEST='1'; go test -count=1 -run TestListConnected -v ./internal/turzx` | 接続中の TURZX を列挙します。未接続ならスキップし、列挙に失敗した場合はエラーを報告します |
| 文書検査 | `python scripts/doc_check.py .` | NG が0件です |
| Windows の常駐方式の E2E | `node scripts/run.mjs test:background` | `TokenDashboard` サービスとその配置先がない Windows で実行します。管理者の承認が必要です。専用のアプリ ID と一時データを使い、実際にサービスを登録し、トレイに戻して解除します。外部 CLI の応答はテスト用に固定し、履歴と利用枠を変化させます。サインアウトの代わりにデスクトップアプリを終了し、サービスによる履歴の取り込み、Hub の受信と転送、再接続後の利用枠の照会を検証します。通常の `verify` には含めず、Windows CI の独立したステップで実行します |
| 全体更新の E2E | `node scripts/run.mjs verify` | 「接続中の端末を確認して全体を更新する」では、一時ディレクトリ内の署名鍵と配布物を使います。送信または読み取りで認証した接続から更新を要求し、対象変更時は再確認を求めます。中継と最上位の Agent が順に更新し、失敗した端末を含む結果を再起動後にも表示します |
| この PC の更新の E2E | `node scripts/run.mjs test:desktop` | 「起動時に取得した新版で更新して再起動する」の E2E が合格します。v0.1.0 と v0.2.0 のインストーラーを作り、実際にインストールして更新し、最後にアンインストールします。動いている Token Dashboard をすべて止め、インストールしていない状態で、手元で実行します。`verify` には含めません |
| Styleを追加する E2E | `node scripts/run.mjs test:styles` | Windows上でサーバー版・開発版をビルドし、ネイティブのフォルダー選択、4サンプルと9.2インチ旧形式の取り込み・適用・再起動を検証します。一時データフォルダーと切断済みの機器識別子を使います。動いている Token Dashboard を止めてから実行します。`verify`には含めません |
| インストーラーの作成 | `node scripts/run.mjs package` | `bin\token-dashboard-<版>-amd64-setup.exe` ができます。版は `build/app.json` の `version` です。リリースの版はタグで決まるため、`build/app.json` の `version` は上げません |
| リリース | `mise run release:tag`（版を指定するときは `mise run release:tag 1.2.0`） | 最新のタグ（タグがなければ `build/app.json` の `version`）の patch を1つ上げた `v<版>` のタグを、指定したときはその版のタグを push します。コミットしていない変更がない状態で、`origin/main` に含まれるコミットで実行します。push したタグで CI が検証、インストーラーの作成、デスクトップと Agent 用の更新情報5件の署名、GitHub Releases の最新リリースへの公開を行い、各 PC の Windows デスクトップ版が起動時と6時間ごとに新版を確認します |
| デーモンビルド | `node scripts/build.mjs agent`（Linux 向けは `GOOS=linux GOARCH=amd64` を指定） | `bin/token-dashboard-agent`（Windows は `.exe`）を `CGO_ENABLED=0` の Pure Go 単体バイナリとしてビルドします。リリース時は Linux・Windows の amd64・arm64 向けにそれぞれ `token-dashboard-agent-<版>-<OS>-<アーキテクチャ>.zip` を公開します。[配布スクリプト](../scripts/package-agent.py) が実行ファイル、ローカル専用 Hub の設定例、OS 別の導入手順、Linux では systemd ユーザーユニットも同梱します |

3.5インチの実処理確認では、保存済みの実Hub接続設定を監査用ディレクトリへ複製し、`WAILS_DATA_DIR`に指定してデスクトップアプリを起動します。`Output`で対応機器を、`Style`で4種類の3.5インチ標準スタイルを手動で選択します。反転、Service content、個別枠、Page intervalを操作し、実機と正立したプレビューを比較します。再起動後は設定が復元され、先頭ページから再開することを確認します。監査の自動操作は前述のPlaywright CLIでWebView2へ接続して行います。接続失敗でも実データ取得を維持し、固定データへの切り替えは行いません。通常起動では設定のファイル保存と実取得元を使います。

デスクトップ版と Agent のビルドでは、環境変数 `BUILD_APP_VERSION`・`BUILD_UPDATE_SOURCE`・`BUILD_UPDATE_PUBLIC_KEY` を指定すると、版番号・更新元・公開鍵を、`build/app.json` の代わりにその値にします（指定しない項目は `build/app.json` の値のまま）。値はビルド時に実行ファイルへ埋め込み、実行時の環境変数では変わりません。リリースの CI は `BUILD_APP_VERSION` だけをタグの版にし、更新の E2E は3つとも指定して、手元の更新元を使う版を作ります。`BUILD_APP_VERSION` を指定しない手元のデスクトップ版は、新版を自動では確認しません。`Check for updates` による確認はできます。

接続設定は `%ProgramData%\io.github.nuitsjp.token-dashboard\settings.json` に保存します（形式は [データ設計](design/data.md)）。環境変数 `WAILS_DATA_DIR` に絶対パスを指定すると、そのディレクトリを使います。サービス登録時は [ProgramData 配下のアクセス制限](design/data.md#設定ファイル)が必要です。設定の保存・再起動後の復元は、`dev` で起動し、トレイのアイコンからウィンドウを開いて保存し、トレイのメニューの `Exit` で終了してから再び起動して確かめます。

手元では `CI` を設定せず `node scripts/run.mjs verify` を実行します。`frontend/playwright.config.ts` で、USB 表示、焼き付き防止、Style 一覧・追加・削除、表示と離席の設定、画像を検査するローカル取得元・表示先保存の E2E を `TURZX` に分けています。これらは同時に複数の画像を検査しないよう1件ずつ実行します。ワーカーは `scripts/connected-displays.go` でアプリと同じ機器列挙処理を呼び、対象機種（3.5インチまたは9.2インチ）が未接続ならそのテストをスキップします。列挙エラーは失敗として報告します。機器の接続は実行条件で、検査には従来どおりテスト用の表示設定とプレビューを使います。

PR・main・リリースの CI では `TURZX` を除外します。画像を検査しない Hub 接続設定などの `app` の E2E と単体テストは手元でも CI でも機器の有無にかかわらず実行します。

E2E（`frontend/tests/e2e/`）はブラウザーから検証用サーバー（`-tags server` のビルド）を操作します。検証用サーバーにはタスクトレイがないため、ページを開くことでトレイからウィンドウを開く操作に、プロセスの停止と起動で `Exit` と再起動に代えます。実際の時間の経過を待たないよう、E2E は検証用サーバーを環境変数 `WAILS_TEST_INTERVALS=short` で起動し、表示画像の描き直しを1分ごとから1秒ごとに、ローカル取得のまとめ待ち・集計の間隔・周期・利用枠の周期を2秒・10秒・45秒・2分から0.2秒・1秒・1秒・1秒に縮めます。利用枠のページ切り替えは、保存した `Cycle time` の10分の1の秒数ごとにします。TURZX へ送る画像のずらしは3分ごとから1秒ごとにします。E2E は互いに別のポートとデータフォルダーを使い、4本まで並列に実行します。この環境変数は検証用サーバーだけが読みます。ローカル取得の E2E は、検証用サーバーの `HOME`・`USERPROFILE`・`APPDATA`・`LOCALAPPDATA` を一時フォルダーに向け、ログの置き場所を変えうる環境変数（名前が `_HOME`・`_DIR`・`_PATH` で終わるもの、`XDG_` などで始まるもの）を除いて、そこに置いた Claude Code のログを同梱の tokscale に読ませます。この PC の利用状況と Cursor のログイン情報は使いません。利用記録の変更がない間に利用枠だけを取得し直すことと、取得元の変更後に tokscale が止まることは、サーバーの子プロセスを0.25秒ごとに調べて確かめます。短い実行を見逃すことがあるため、集計の重なりと間隔、利用枠の周期、取得の失敗時に前回の値を保つこと、tokscale が起動したプロセスを待たずに停止すること、探索先ファイルを使って起動時に `clients --json` を省き、新しいツールが現れたときだけ取り直すことは、テストの実行ファイルを tokscale の代わりにしてすべての実行を記録する Go の結合テスト（`internal/localusage`）で、待ち時間を縮めて並列に検証します。表示先の選択と `(Disconnected)` の保持は機器の接続状態に依存するため、機器の一覧を差し替えられる Go の単体テスト（`internal/settings`）で検証し、タスクトレイの操作は実機で確認します。「メイン画面を開いて畳む」の E2E は、専用のアプリ ID で作ったデスクトップ版を起動し、ウィジェットとメイン画面の実際のウィンドウを操作します。実行中は画面にウィンドウが表示されます。この PC の更新を検証する E2E は、インストールした本番ビルドのウィンドウを Windows の UI オートメーションで操作します。アプリをもう一度起動して既存のウィンドウを表示させることで、トレイからウィンドウを開く操作に代えます。タスクトレイのメニューの更新項目は実機で確認します。署名・対象・ハッシュが一致しない場合と、適用前の再検証の失敗は、Go の単体テスト（`internal/updates`）で検証します。「Styleを追加する」の E2E は、開発用デスクトップビルドのフォルダー選択ダイアログを操作し、一時データフォルダーへコピーします。コピー失敗と、画面で操作しない検査の不合格条件は、Go のテスト（`internal/styles`）で検証します。この E2E は `verify` に含めません。

WindowsでE2Eを実行するときは、モニターを点灯させ、実行中の自動消灯・スリープ・セッションのロックを避けます。
検証用サーバーも実際のWindows通知を受け取るため、テストで送る通知以外の離席が発生すると描画が停止します。

開発時に Playwright CLI からウィンドウを操作する場合は、環境変数 `WAILS_WEBVIEW_DEBUG_PORT` にポート番号を指定して起動し、`playwright-cli attach --cdp=http://127.0.0.1:<ポート番号>` で接続します。この環境変数は本番ビルドでは無視します。WebView2は起動時に非表示でも初期化されるため、ウィンドウを開く前から接続して画像生成を確認できます。画面のクリック操作を確認する場合は、先にウィンドウを開きます。

### 接続図を各端末から確認する

環境構築後、`npm --prefix frontend run build -- --mode connection-preview`、`node scripts/build.mjs server`、`node scripts/mock-away-local.mjs --ui` の順に実行します。
`http://127.0.0.1:34127/?pc=Home-Mini#/connection` を開き、`pc` を `ZRFG067961`、`ZRFG066335`、`ZRFG060827`、`HOME-MAIN` に替えて、同じ7台と6本の接続が表示されることを確認します。設定は閲覧のみで、個別更新は確認ダイアログまでです。
Ctrl+C で終了します。通常の `npm --prefix frontend run build` で再ビルドすると固定データは含まれません。

### Localのサンプルで画面と離席消灯を確認する

`node scripts/run.mjs generate`、`npm --prefix frontend run build`、`node scripts/build.mjs server` の順にビルドし、目的に応じて次のどちらかを起動します。
どちらも外部の tokscale CLI の応答を固定し、設定は起動ごとに一時フォルダーへ保存します。起動時に保存先とプロセスIDを表示します。

- 通知の初期表示は `node scripts/mock-away-local.mjs --ui` で起動し、`http://127.0.0.1:34127/#/notifications` で確認します。確認用の一時設定で `Node offline alert` は `0 min`、`Notify on 100% reset` はオフです。Ctrl+C で終了し、再起動すると初期表示に戻ります。
- 画面全体を確認するには `node scripts/mock-away-local.mjs --ui` を起動し、`http://127.0.0.1:34127/#/dashboard` を開きます。直近90日間の3ツールの利用量と利用枠を表示し、通常の時間間隔で巡回します。
  この起動時だけ検証用サーバーに `WAILS_UI_MOCK=1` を渡して自動更新の確認を止めます。左下の確認と適用は画面内で再現し、インストーラーは起動しません。2.0.8 で `Update to v2.0.9` を押すと 2.0.9 と `Up to date` に変わります。再読み込みで元に戻ります。未確認と確認失敗の表示は URL の `#` の直前に `?update=idle` または `?update=failed` を入れて開きます。
- 離席消灯を確認するには `node scripts/mock-away-local.mjs` を起動し、`http://127.0.0.1:34127/` を開きます。巡回時間は既存の検証用短縮設定を使い、Cycle timeの50秒を実時間5秒として確認します。
  USB Display の Screen protection で Away time を保存し、対象プロセスへのロック・復帰通知でプレビューの保持と最新ページからの巡回再開を確認します。

どちらも USB 送信は行いません。Ctrl+C で終了すると一時設定も削除します。

### 不適合スタイルの自動補正を実機で確認する

保存済みの実Hub接続設定を監査用ディレクトリへ複製し、`limitStyle`を既存の`Bars`、表示先を対応する3.5インチにしてデスクトップアプリを起動します。元の設定ファイルは変更しません。
旧Bars設定が3.5インチ用の既定スタイルへ補正・保存され、実Hubのデータを受信して実機とプレビューへ表示することを確認します。
Style欄からPortraitやBarsを選び、再起動後も維持することを確認します。Outputを9.2インチへ変更した場合は大型Gaugesへ補正し、対応する3.5インチへ戻すと既定スタイルへ補正することを確認します。
操作手順はPlaywright CLIでWebView2へ接続して自動実行します。機器を接続できない側への送信や物理的な抜き差しは、未検証として区別します。
固定機器・固定利用状況・メモリ設定へ切り替える起動オプションはありません。確認後の終了方法は上記の実機確認手順に従います。

完成系では`node scripts/build.mjs desktop-dev`で今回のデスクトップアプリをビルドし、保存済みLocal設定の複製を`WAILS_DATA_DIR`へ指定して起動します。
`WAILS_WEBVIEW_DEBUG_PORT=0`で空きポートを選び、設定ディレクトリの`webview/EBWebView/DevToolsActivePort`の1行目を使って`playwright-cli attach --cdp=http://127.0.0.1:<port>`で接続します。
実機への送信成功は診断ログの`turzx_frame_sent`、画面と巡回はプレビューで確認します。
操作後は設定を戻します。

離席系列のLocal E2Eは専用のCLI固定応答と一時設定を使い、取得の継続、最新値・元のページからの復帰、巡回再開、保存失敗、再起動を検証します。
黒画像の寸法、4方向のRGB565全画素、描画中と送信待ちの離席遷移は`internal/display`のGoテストで検証します。
機種固有のE2Eは保存済み表示先を専用の識別子に固定し、このPCに接続している機器によって画像の寸法やStyle候補が変わらないようにします。

### 3.5インチの位置ずらしを確認する

前節と同じLocal固定応答の検証アプリを起動し、DisplayでPage intervalを3600秒にして、各Styleと180度反転を選びます。
検証用のずらし間隔は1秒です。
機器用PNGが8点を一巡してもプレビューが動かず、空いた部分が元画像の左上隅の色で埋まることを確認します。
Page intervalを短くして、ページ切り替えと位置ずらしが独立して進むこと、離席中は停止し、復帰時は(0,0)から始まることを確認します。
固定応答はCLI境界だけで供給し、描画・巡回・画像変換は本番と同じ処理を使います。

完成系は前節と同じ保存済みLocal設定の複製でデスクトップアプリを起動します。
実時間の3分間隔は、診断ログの`turzx_frame_sent`に記録される`shiftX`・`shiftY`と送信時刻で確認します。
画面の目視と物理的な抜き差しは別に確認し、未実施の場合は未検証として扱います。

### 巡回設定を確認する

作業ディレクトリはリポジトリのルートです。`node scripts/run.mjs build`でビルドし、保存済み設定を使って`bin/token-dashboard.exe --show`を起動します。別の設定領域を使う場合は`WAILS_DATA_DIR`に絶対パスを指定します。
自動操作で完成系を確認する場合は、同じ画面を使う開発用デスクトップ版を`node scripts/run.mjs generate`、`npm --prefix frontend run build`、`node scripts/build.mjs desktop-dev`の順にビルドし、`WAILS_WEBVIEW_DEBUG_PORT`へ空いているポートを設定して起動します。Playwright CLIのCDP接続でWebView2を操作します。URLは`http://wails.localhost/`です。
選択した実取得元からの受信とプレビューが更新されたことを確認してから操作します。固定データや検証用Hubで完成系監査を代替しません。

USB Display の Content で Page interval を変更し、Device で9.2インチに切り替えてから Content を開き、Cycle time が変わらないことを確認します。逆方向の変更でも3.5インチ用の値と巡回が変わらないことを確認します。
CycleがOFFでも3.5インチは複数ページを巡回すること、1ページなら静止すること、1サービスの複数契約や利用枠も巡回することを確認します。
入力の範囲、Enterとフォーカス移動による保存、保存失敗時の復元とエラー表示、狭い画面の配置を確認します。
スタイルや取得元を変更しても専用間隔を保持し、終了・再起動後も両方の間隔が独立して復元されることを確認します。現在ページは先頭から再開します。
確認後は変更した設定を戻します。終了はタスクトレイのExitを使います。
通常起動では設定のメモリ保存や利用状況の固定表へ切り替えません。接続や保存の失敗からモックへ切り替えません。

### 外部スタイルの取り込みと実機確認

[外部スタイルのサンプル一覧](../examples/styles/README.md)から、機種に合う取り込み元のフォルダーを確認します。
開発版は`node scripts/run.mjs dev`で起動します。既に同じアプリが動いている場合は先に終了します。
`USB Display` の `Style` の`Add style`で各サンプルフォルダーを指定し、名前と縦横比に合うプレビューを確認します。
`Display`で対応するOutputと追加スタイルを選ぶと、保存後に実機とプレビューへ反映します。
選択中の追加スタイルは削除できません。別の対応スタイルへ切り替えると削除できます。
再起動後は Style を開かずに選択を復元し、同じスタイルで最新データを表示します。
WebView2の自動確認は`WAILS_WEBVIEW_DEBUG_PORT`を指定し、Playwright CLIで`http://127.0.0.1:9347`のCDPへ接続します。
デスクトップ画面のURLは`http://wails.localhost/`です。ブラウザー用サーバーではフォルダー選択とUSB出力を実行しません。
通常起動は実処理を使います。固定の取り込み応答やブラウザー入力ダイアログへ切り替える処理はありません。

追加スタイルのフォールバックは、保存済みの実 Hub 設定を複製した監査用ディレクトリで確認します。使用中の追加スタイルを含む複製で、アプリを終了してからそのスタイルの `theme.json` の形式版を非対応の値に変え、開発用デスクトップ版を起動します。Display の通知、Style 欄、実 Hub のデータを表示するプレビューを確認します。再起動後も既定スタイルが選ばれていることを確認します。
読み込めないスタイルの削除は、同じ監査用ディレクトリで USB Display の Style を開き、対象カードの警告と Delete の確認ダイアログを確認します。削除後にカードと内部コピーが消え、Display が実 Hub のデータで更新されることを確認します。

<a id="blank-update-audit"></a>
### 3.5インチの更新方式を確認する

デスクトップアプリを実Hubまたは実Localへ接続し、Displayで3.5インチ用スタイルを選びます。
Rotate 180°の隣の`Blank on update`は、未設定ではOFFです。OFFでは消灯せず全画面を順に書き換えます。
ONにすると消灯中に差分を転送し、完成後に点灯します。初回、再接続、寸法や反転の変更時は全画面を転送します。
設定を切り替えてもページと巡回期限を維持し、アプリの再起動後も選択を保持することを確認します。
9.2インチ用スタイルではスイッチを表示しません。
保存失敗時は元の選択を保持し、エラーを表示します。配置確認用の固定状態と環境変数は使いません。

<a id="agent"></a>
### Hub デーモンの保存と配信を確認する

配布 ZIP から展開した実行ファイル、または[ビルドしたデーモン](#commands)を使います。次は同じ PC からだけ接続できる Hub の `agent.json` の例です。

```json
{
  "hubId": "home",
  "dataDir": "./data",
  "hub": { "enabled": true, "listen": "127.0.0.1:17321" }
}
```

環境変数 `TOKEN_DASHBOARD_INGEST_TOKEN`（送信用）と `TOKEN_DASHBOARD_READ_TOKEN`（表示用）に別々の秘密値を設定し、Windows では `.\token-dashboard-agent.exe --config agent.json`、Linux では `./token-dashboard-agent --config agent.json` を実行します。別の端末から接続する場合の URL の確認方法は [Linux 版の手順](../build/agent/README-linux-ja.md#hub-の接続先を確認する) と [Windows 版の手順](../build/agent/README-windows-ja.md) を参照してください。

この例では Hub 自身は収集しません。同じ端末で収集する場合は実行ファイルと同じディレクトリに対象 OS 用の `tokscale` 4.25.0 を配置し、設定の最上位に `"nodeId": "home-pc"` と `"collector": { "enabled": true }` を追加します。Windows で Antigravity IDE と同期する場合はデスクトップ版に同梱した `tokscale.exe` または[同じソースからビルドしたもの](#commands)を使います。[デーモンの設定項目](design/data.md)も参照してください。

1. `GET http://127.0.0.1:17321/healthz` が `200 OK` と `hubId` を返すことを確認します。
2. `/api/v1/ws` に接続します。[接続時のヘッダー](design/UCP-4.md)に読み取りと送信のトークンを付けて、`session.ready` の権限と空の `usage.snapshot` を確認します。
3. `{"type":"usage.push","id":"1","payload":{"nodes":[...]}}` の配列に2ノード分の複数日データと同一アカウントの利用枠を入れて送ります。同じ ID の `usage.result` が `accepted` となり、`<dataDir>/hub/nodes/<nodeId>.json` が生成され、`usage.update` に最新の枠が配信されます。
4. 当日分を再送しても過去日が維持されること、両トークン不正（HTTP 401）と循環（`cycle`）を拒否すること、再起動後の初回配信で全履歴が復元されることを確認します。Ctrl+C で終了します。

全体更新の操作は [アプリの更新](../README.md#アプリの更新)、通信と確定条件は [UCP-3](design/UCP-3.md) を参照してください。外部の Hub では WebSocket の Upgrade と `Authorization`・`X-Ingest-Authorization` を転送し、リバースプロキシのアクセスログに値を記録しません。

Nest Hub の階層中継を確認する場合は、上位 Hub（例: `hubId: "home-ubuntu"`, `127.0.0.1:17321`）と、設定に `upstream.enabled: true`・`upstream.url: "http://127.0.0.1:17321"`・環境変数 `TOKEN_DASHBOARD_UPSTREAM_INGEST_TOKEN` を指定した下位 Hub（例: `hubId: "work-hub"`, `127.0.0.1:17322`）を同時に起動します。下位 Hub へ配下ノードを送信すると `via: ["work-hub"]` 付きで上位 Hub へ転送されること、上位 Hub 停止中も下位 Hub の保存と WebSocket 配信が継続して復帰後に未同期分が追いつくこと、上位 Hub 自身の `hubId` を含む `via` は `cycle` で拒否されても後続の正常転送が継続することを確認します。

Headless 収集転送を確認する場合は、`hub.enabled: false`、`collector.enabled: true`、`nodeId`、`upstream.enabled: true` を設定した `token-dashboard-agent` を起動し、`tokscale` で収集した日別の5種トークン・クライアント別・モデル別内訳が上位 Hub へ転送・保存されることを確認します。

### WSL で Linux 版の収集と転送を検証する

Linux 側の作業ディレクトリで `go test -race ./internal/antigravity ./internal/collector ./internal/agentconfig ./internal/hubstore ./internal/hubserver ./internal/hubupstream` を実行します。競合検出には GCC が必要です。配布用のビルドは `CGO_ENABLED=0 go build -trimpath -o token-dashboard-agent ./cmd/token-dashboard-agent` で行い、Linux 版の tokscale と同じディレクトリに置きます。

収集だけを担当する端末では、次の例の `upstream.url` を到達可能な独自 Hub のアドレスに変更し、Hub の送信用トークンを環境変数 `TOKEN_DASHBOARD_UPSTREAM_INGEST_TOKEN` に設定します。設定ファイルに秘密値を直接書く場合は Linux のファイルシステム上に置き、`chmod 600 agent.json` で所有者だけにアクセスを許可します。

```json
{
  "nodeId": "linux-wsl",
  "dataDir": "./data",
  "collector": { "enabled": true },
  "upstream": { "enabled": true, "url": "http://127.0.0.1:17321" }
}
```

この例では同じ Linux 環境で別のデータディレクトリを使って Hub を起動します。WSL の NAT モードで Windows 側の Hub へ送信する場合は、Windows 側の待ち受けアドレスと受信許可を確認します。WSL の Collector が調べる対象は Linux ユーザーの履歴と Linux 側の IDE です。Windows 側の履歴は Windows の Collector で収集します。
