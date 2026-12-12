# Token Dashboard

AI コーディングアシスタントや LLM ツールのトークン消費量・推定コスト・利用枠の残量を、Windows のダッシュボード、トレイ、ウィジェット、TURZX の USB ディスプレイに表示します。Linux・Windows の複数端末から利用量を集めて、ツール別、モデル別、日別に分析できます。

![TURZX Display Output](docs/images/turzx-actual-display.jpeg)

Windows へのサインイン時に自動でバックグラウンド起動し、タスクトレイに常駐します。トレイアイコンからウィンドウを開くことで、ディスプレイと同じ表示内容のプレビュー確認や各種設定が行えます。

## 対応OS

- **Windows デスクトップアプリ: Windows 11 (x64)**
  - Microsoft Edge WebView2 Runtime が必要です（Windows 11 では通常標準搭載されています）。
- **Headless / Hub デーモン: Linux (x64 / arm64) または Windows (x64 / arm64)**
  - GUI、WebView2、USB ディスプレイを使わずに動作します。
  - Linux・macOS の GUI デスクトップアプリには対応していません。

## 対応ハードウェア

![TURZX 9.2-inch Smart Display](docs/images/turzx-device.png)
*画像引用元: [TURZX 9.2 Inch Detail (turzx.com)](https://www.turzx.com/en/2026/09/14/turzx-9-2-inch-detail/)*

TURZX 9.2 インチ（1920×462）と対応する 3.5 インチ USB シリアル機種を利用できます。以下は 9.2 インチの例です。

- **製品概要**: 解像度 1920×462 px のウルトラワイド液晶ディスプレイです。USB ケーブル（Type-C）1 本で給電とデータ通信を行い、PC デスク上や PC ケース内に設置して情報を常時表示できます。
- **公式製品情報**: [TURZX 9.2-inch Smart Display](https://www.turzx.com/en/2026/09/14/turzx-9-2-inch-detail/)
- **購入先参考**:
  - [AliExpress（動作確認済み）](https://ja.aliexpress.com/item/1005009533369374.html)
  - [Amazon（OEM同等品と思われる候補・動作確証なし）](https://www.amazon.co.jp/dp/B0H1BLTL7C)

専用のディスプレイドライバーの追加インストールは不要です。PC の USB ポートに付属ケーブルで接続するだけで自動的に認識・通信します。

### 本ディスプレイの特徴とメリット

TURZX スマートディスプレイは、一般的な HDMI/DisplayPort 接続のサブモニターとは異なり、USB 経由で画像データを直接転送して表示する「電子ウォールペーパー（Turing Smart Screen）」のような仕組みを採用しています。

- **PC からは通常のディスプレイとして認識されない（GPU・画面領域の負荷ゼロ）**:
  - Windows のマルチディスプレイ設定に追加モニターとして認識されないため、GPU や映像出力への負荷がありません（公式サイトでも「zero GPU overhead」と表現されています）。
  - マウスポインターが誤って迷い込んだり、作業中のウィンドウが吸い込まれたりする心配がありません。
- **作業画面を占有せず、操作画面によって表示が隠されない**:
  - 一般のモニターのような自由なウィンドウ操作は行えませんが、その反面「ステータス表示に特化した専用ハードウェア」として動作します。
  - PC 上でエディターやブラウザー、ゲームなどを全画面で操作していても、ダッシュボードが他のウィンドウの背面に隠されることがありません。
  - 作業領域を一切犠牲にせず、目線を送るだけでトークン消費量や利用枠の残量を常時確認できる「専用ダッシュボード」として極めて優れています。

## インストール

1. [GitHub Releases](https://github.com/nuitsjp/token-dashboard/releases) から最新版のインストーラー（`token-dashboard-<version>-amd64-setup.exe`）をダウンロードします。
2. インストーラーを実行してセットアップを完了します。
3. インストール完了後、アプリが自動起動してタスクトレイに常駐します。以降は Windows サインイン時にも自動起動します。

### Headless / Hub デーモンの配布

描画を行わない `token-dashboard-agent` は、GitHub Releases の `token-dashboard-agent-<version>-<linux|windows>-<amd64|arm64>.zip` から取得できます。各 ZIP には単体実行ファイルだけが入っています。Linux では展開後に `chmod +x token-dashboard-agent` を実行してください。設定と起動の手順は [プロジェクトの実行・配布手順](docs/project.md#agent) を参照してください。

## クイックスタート

### 1. USB ディスプレイを接続する

付属の USB ケーブルで TURZX ディスプレイを Windows PC に接続します。アプリ側の「Display」画面右上にある **Output** ドロップダウンにデバイス名（例: `TURZX1.0 (xxxx)`）が表示されていれば認識成功です。

### 2. 利用状況の取得元を設定する

用途や環境に合わせて「Local モード」または「Hub モード」を選択できます。ウィンドウ左側の **Connection** メニューから設定します。

#### パターン A: Local モード（手軽に単体で使う）

`token-dashboard-agent` を別途導入せず、手軽に使い始めたい場合におすすめです。同梱の取得ツール（tokscale）を用いて、この PC ローカルで動作している AI ツール（Claude Code, Codex 等）の利用ログを直接読み取ります。

![Local Connection](docs/images/dashboard-connection-local.png)

1. 左メニューの **Connection** を開きます。
2. **Data source** で `Local` を選択します。
3. **Save** をクリックします。

集計できるツールと利用枠は各端末のログと tokscale の設定によって異なります。

**Antigravity** は Local と Collector のどちらでも自動で集計します。IDE の言語サーバーに接続できると、tokscale が端末内のキャッシュを更新します。IDE を後から起動した場合も再検出します。Antigravity CLI と IDE 拡張機能が保存する対応形式のデータベースは、IDE との同期に関係なく直接集計します。

#### パターン B: Hub モード（複数の端末をまとめる）

v1.0.0 では独自の Hub を使います。従来の Token Monitor Hub には接続できません。

##### ① Hub と収集端末の設定

1. 集約先で [Hub の起動手順](docs/project.md#agent) に従い、`token-dashboard-agent` を起動します。デスクトップアプリの **Built-in Hub** でも受信できます。
2. 収集端末では **Collector** と **Upstream Link** を有効にし、集約先の URL と送信用トークンを設定します。画面のない端末ではデーモンの設定ファイルを使います。収集には [OS に対応した `tokscale` 4.25.0](docs/project.md#agent) を使います。
3. 表示する PC には、集約先の URL と読み取り用トークンを用意します。

##### ② Token Dashboard 側の設定
本アプリのウィンドウに戻り、接続先を設定します。

![Hub Connection](docs/images/dashboard-connection-hub.png)

1. 左メニューの **Connection** を開きます。
2. **Data source** で `Hub` を選択します。
3. **Hub URL** に、手順 ① で確認した接続先 URL（例: `http://192.168.0.17:17321`）を入力します。
4. **Access token** に、手順 ① の読み取り用トークンを入力します。
5. **Save** をクリックします。正常に接続されると、プレビュー画面および TURZX ディスプレイにリアルタイムなデータが反映されます。

Hub は配下ノードごとの日別利用履歴と最新の利用枠をデータディレクトリへ無期限に保存します。デスクトップに保存する Hub の URL とトークンは Windows の DPAPI でユーザー単位に保護されます。

## 表示のカスタマイズ

アプリのメインウィンドウ（**Display** 画面）では、TURZX ディスプレイのプレビュー確認や表示内容のカスタマイズが行えます。

![Display Settings](docs/images/dashboard-display.png)

- **表示スタイル (Style)**:
  - `Gauges`: 円形メーター形式で各利用枠の使用率を表示します。
  - `Bars`: 横棒グラフ形式でコンパクトに表示します。
- **表示する利用枠の選択 (Usage Limits)**:
  - 画面下部のカードから、ディスプレイに表示したい利用枠（Gemini, Claude, Codex, Cursor 等）のトグルスイッチを ON / OFF できます。
  - TURZX の画面領域に収まる件数が優先して表示されます。

## アプリの更新

新バージョンが公開されると、ウィンドウ上部に通知バーが表示されます。「Update and restart」をクリックするだけで、最新版への更新とアプリの再起動が自動的に行われます。

## 開発・カスタマイズ

自作のスクリプトやツールから TURZX スマートディスプレイを直接制御したい方向けに、仕組みや通信仕様のドキュメントを公開しています。

- [AI専用ダッシュボードの作り方](docs/how-to-build-ai-dashboard.md): デバイスの概要、パケット構造、Go による最小限の実装例
- [TURZX 操作アーキテクチャ](docs/turzx-architecture.md): レイヤー設計、フロー制御、プロトコルの詳細仕様

