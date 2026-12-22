# Token Dashboard

AI コーディングアシスタントや LLM ツールのトークン消費量・推定コスト・利用枠の残量を、Windows のダッシュボード、トレイ、ウィジェット、TURZX の USB ディスプレイに表示します。Linux・Windows の複数端末から利用量を集めて、ツール別、モデル別、日別に分析できます。

![TURZX Display Output](docs/images/turzx-actual-display.jpeg)

Windows へのサインイン時に自動で起動し、既定でタスクトレイに常駐します。メイン画面と **Mini mode** は個別に閉じられます。両方を閉じても収集は続き、トレイの **Open** と **Mini mode** から再表示できます。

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

1. [GitHub Releases の最新版](https://github.com/nuitsjp/token-dashboard/releases/latest) から Windows 11 x64 用の `token-dashboard-<version>-amd64-setup.exe` をダウンロードします。[WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/) が未導入の場合は先にインストールします。
2. インストーラーを実行してセットアップを完了します。
3. 完了画面でアプリを起動すると Dashboard が開きます。メイン画面を閉じてもタスクトレイに常駐し、Windows へのサインイン時に自動起動します。

**v1 から v2 への移行**　ノード間通信が WebSocket に変わります。v1 と v2 の間では利用量を送受信できません。切り替える時間を決め、最上位 Hub、中継 Hub、各端末の順に v2 を導入してください。Windows デスクトップは既存の更新機能を使えます。Agent は初回のみ実行中のプロセスを停止し、OS と CPU に合う ZIP の実行ファイルを置き換えて、既存の設定で再起動します。URL、利用量のトークンと保存済みの履歴はそのまま使えます。リバースプロキシでは `/api/v1/ws` の WebSocket 接続を許可してください。

**v0.2.x から切り替える場合**は、旧版の接続先と設定を控え、タスクトレイから旧版を終了してください。v1.0.0 でアプリ ID と設定の保存先が変わったため、初回は旧版をアンインストールしてから新版を手動で導入し、接続情報を設定します。旧 Token Monitor Hub には接続できません。

### Headless / Hub デーモンの配布

画面のない端末には [GitHub Releases](https://github.com/nuitsjp/token-dashboard/releases/latest) から OS と CPU に合う `token-dashboard-agent-<version>-<linux|windows>-<amd64|arm64>.zip` を取得します。各 ZIP に実行ファイル、認証情報のない設定例、OS 別の手順書を同梱しています。

- [Linux の導入と systemd ユーザーサービス](build/agent/README-linux-ja.md) には、同梱のユニットファイルを使います。
- [Windows の導入とタスク スケジューラ](build/agent/README-windows-ja.md) では、サインイン時に起動できます。
- Hub だけを動かす場合は Agent 単体で使えます。利用量も集める場合は別途 `tokscale` 4.25.0 を配置します。[ロールの設定例](docs/project.md#agent) を参照してください。

Hub の接続先を確認するときは、Hub を起動した端末で Linux なら `./token-dashboard-agent status`、Windows なら `.\token-dashboard-agent.exe status` を実行します。別の PC の **Connection** に入力するのは `Hub URL` です。`Local URL` は Hub 自身からの確認にのみ使えます。

## クイックスタート

### Dashboard と Mini mode を使う

USB ディスプレイを接続しなくても利用できます。**Dashboard** で、今日・今月・累計の利用量と推定コスト、直近の消費速度、利用枠を確認できます。

![Hub と端末を選べる Dashboard の表示例](docs/images/dashboard-usage.png)

- **Hubs** で、接続先に直接送信する端末と、中継 Hub ごとの端末を比較できます。多段の中継では最後の中継先で一度だけ数えます。上部の Hub 選択では経路上の各 Hub に絞れます。
- **Devices** で端末名を押すと、選んだ端末の集計、利用枠、ツール別・モデル別の内訳が表示されます。**Clear filters** で全体に戻れます。
- **Daily usage** ではツールと指標を選び、7日・30日・90日の推移を比較できます。下のカレンダーでは過去の期間にも移動できます。

**Desktop Widget → Show desktop widget** をオンにすると、メイン画面を閉じても小さなウィンドウが最前面に残ります。上端をドラッグして移動し、**Usage**（利用量）、**Limits**（利用枠）、**Devices**（端末）を切り替えられます。最後に選んだ表示を次回も使えます。

![縮小表示で今日の利用量と残量を確認する例](docs/images/dashboard-mini.png)

### 1. USB ディスプレイを接続する（任意）

付属の USB ケーブルで TURZX ディスプレイを Windows PC に接続します。アプリの **USB Display → Device → Output device** の候補にデバイス名（例: `TURZX1.0 (xxxx)`）が表示されていれば認識成功です。

### 2. 利用状況の取得元を設定する

左メニューの **Connection** を開くと、接続図と **This PC** の設定が表示されます。初期状態では、この PC だけで利用量を収集・表示します。別の端末に送る必要がなければ、そのまま使えます。

| 使い方 | Collector | Hub | Usage upload | Display |
| --- | --- | --- | --- | --- |
| この PC の利用量を見る | オン | オフ | オフ | オン |
| この PC から上流 Hub に送信だけする | オン | オフ | オン | オフ |
| この PC から送信し、上流 Hub の合計を見る | オン | オフ | オン | オン |
| この PC で他の端末の利用量を集計して見る | オフ | オン | オフ | オン |
| 他の端末の利用量を上流 Hub に転送し、この PC では配下の集計だけを見る | オフ | オン | オン | オン（This Hub） |

**Collector** はこの PC の利用量を収集し、**Hub** は他の端末から利用量を受け付けます。両方をオンにすると、この PC の利用量も集計に含めます。両方をオフにすると **Usage upload** と **Display** もオフになり、収集か受け付けを再開するまで操作できません。

#### 上流 Hub に接続する

1. **Usage upload** をオンにします。**Hub URL** に接続先、**Send token** に送信用トークンを入力します。上流の合計も見る場合は **Read token** に読み取り用トークンを入力します。接続文字列がある場合は **+ Connect to a Hub** から貼り付け、接続先と権限を確認して **Connect** を押します。
2. 利用量を見る場合は **Display** をオンにします。表示元は自動で決まります。この PC の Hub と上流 Hub の両方を表示できる場合は、**Display source** で **This Hub**（この PC の集計）か **Upstream Hub**（送信先の集計）を選びます。
3. 図で **Preview** を確認し、**Save** を押して反映します。保存した接続先は **Connection details** で変更できます。別の Hub に変更するときは、新しい接続先のトークンを入力してください。送信をオフにしても Hub に保存済みの履歴は残ります。

#### 接続図の見方

1つの枠が1台の端末です。端末名の下に役割ごとのトークン利用量が表示されます。図の上部で **DAY**（当日・初期表示）、**MONTH**（当月）、**TOTAL**（全期間）をクリックすると、図の位置や倍率を保ったまま全端末の集計期間が切り替わります。

緑の矢印は利用量の送信、紫の矢印は表示用データの受信を示します。双方向の通信は1本の両矢印で表示します。**Replay flow** で流れを再生できます。受信が途切れたときの **Last known usage** は最後に取得できた値です。

**Display off** と表示され、図にこの PC と送信先の Hub だけが見える場合、上流の集計を受信していません。全端末の接続図と利用量を表示するには、**Connection** → **This PC** で **Display** をオンにして **Save** を押します。読み取り用トークンが未設定なら **Read token** に入力してください。**Invite another device** の選択は招待する端末にだけ適用されます。

マウスホイールまたは **＋**・**−** で拡大縮小し、背景をドラッグして移動できます。**Fit** を押すと接続図全体が収まります。

この PC の利用量は同梱の `tokscale` が端末内の AI ツールの利用ログから読み取ります。別途エージェントをインストールする必要はありません。集計できるツールと利用枠は各端末のログと設定によって異なります。**Antigravity** の利用量も自動で集計します。IDE の言語サーバーに接続できると、tokscale が端末内のキャッシュを更新します。IDE を後から起動した場合も再検出します。Antigravity CLI と IDE 拡張機能の対応データベースは IDE との同期に関係なく直接集計します。

#### Hub を用意する場合と高度な設定

- 集約先のマシンで [Hub の起動手順](docs/project.md#agent) に従い、`token-dashboard-agent` を起動します。従来の Token Monitor Hub には接続できません。
- Windows PC を集約先にする場合は **This PC** で **Hub** をオンにします。**Advanced settings** で待ち受けアドレスと受信・読み取り用のトークンを設定できます。
- **Node name** は接続図に表示する端末名です。**Hub name** を空欄にすると端末名を使います。端末と Hub の ID は自動で割り当てられ、名前を変えても維持されます。

Hub は配下ノードごとの日別利用履歴と最新の利用枠をデータディレクトリへ無期限に保存します。Windows 版は設定と履歴をアクセス制限付きの `%ProgramData%` 配下に保存します。Hub の URL とトークンは Windows の DPAPI で PC 単位に暗号化します。旧ユーザー領域のデータは移行・削除しません。

### サインアウト中も収集する

この PC の **General → Background operation** で **Windows service** を選び、Windows の管理者承認を行います。**Running** と表示されたら、Windows 起動時から LocalSystem が登録者のプロファイルにある対応ログを集計し、有効な Hub と上位への転送を継続します。別のアカウントに保存されたログは収集対象外です。本人認証が必要な同期と利用枠の照会はデスクトップアプリの起動中に行います。

**Exit desktop app** で画面やトレイを終了してもサービスは動き続けます。**System tray** に戻すと、管理者承認後にサービスの登録を解除します。常駐方式は他端末の **Connection** から変更できません。

## 表示のカスタマイズ

左メニューの **USB Display** を開き、プレビューを見ながら **Display settings** の各項目を編集します。変更は自動で保存されます。

- **Device** で出力先を選びます。対応機種では画面の反転や更新時の消灯を設定できます。
- **Style** で円形メーターの **Gauges** や横棒の **Bars** などを選びます。**Add style** からスタイルのフォルダーを選んで追加できます。追加したスタイルを削除するには、別のスタイルに切り替えてからカードの削除ボタンを押します。
- **Content** の **Usage Limits** で残量率とバーを確認し、表示する利用枠を選びます。9.2インチでは契約ごとの一括選択もできます。**Cycle** をオンにすると **Cycle time** を編集でき、オフにしても秒数は保持されます。3.5インチでは **Page interval** でページの切り替え間隔を指定します。
- **Screen protection** の **Away time** で、操作がなくなってから消灯するまでの時間を分単位で指定します。

## アプリの更新

Windows デスクトップは起動時と6時間ごとに GitHub Releases を確認します。署名と配布物のサイズ・SHA-256 を検証すると、Windows に通知します。通知やタスクトレイの **Review updates** から、ウィンドウ上部の更新欄を開けます。

サービス常駐中にこの PC を更新するには、サインインしてデスクトップアプリを起動し、管理者の承認を行います。インストーラーがサービスを一時停止してファイルを入れ替え、起動し直します。この間は Hub 接続も一時的に切れます。

- **Update this PC** はこの PC のアプリだけを更新して再起動します。
- **Review all devices** はこの PC と同じ最上位 Hub に属する端末を表示します。アプリが再起動する端末名と台数を確かめ、**Update and restart on …** で実行します。対象が変われば再確認します。オフライン、未許可、非対応、同じ版や新しい版の端末は対象外です。復帰時に自動適用はしません。
- **View progress** と **View results** で結果を確認します。配下から順に更新し、最上位 Hub は最後に再起動します。**Updated** は新版の起動を確認済みです。**Not confirmed** は期限内に起動を確認できなかった端末です。確認できていない端末は、稼働状態と版を確かめてから再度対象を確認してください。この PC が最新でも、ほかの端末を更新できます。

### Connection で1台だけ更新する

接続図の各端末にバージョンを表示します。版が分からない端末は **Unknown** と表示します。自分の PC が最新版でも、古い端末の **Update** から端末名と更新先を確認し、1台だけ更新できます。中継 Hub を選んでも配下の端末は更新されません。

**Updating…** は更新中、**Restarting…** は再接続待ち、**Updated** は新版での起動を確認済みです。**Update failed** は失敗、**Unconfirmed** は10分以内に起動を確認できなかった状態です。再試行する場合は対象を確認して **Retry** を押します。

単独更新には操作する PC から最上位 Hub までの管理経路が単独更新に対応している必要があります。旧版の Hub が要求を拒否した場合は、先に経路上の Hub を更新してください。

### リモート更新を有効にする

1. **管理権限を設定します。** 最上位 Hub が Agent の場合は `TOKEN_DASHBOARD_UPDATE_TOKEN`、デスクトップの場合は **Connection → This PC → Remote updates → Hub update token** に、利用量の送信・読み取りとは異なるランダムな値を設定します。認証情報にはパスワードマネージャーなどで生成した十分に長い値を使います。
2. **操作する PC にだけ管理権限を渡します。** **Remote updates → Upstream update token** に接続先の管理用トークンを入力し、**Save** を押します。中継 Hub 越しに操作する場合は、中継 Hub ごとに上流への管理用トークンと配下から受け付ける管理用トークンを設定します。最上位 Hub がこの PC なら直接操作できます。参加用の接続文字列に管理権限は含めません。
3. **更新される端末で許可します。** デスクトップは **Allow remote updates**、Agent は `agent.json` の最上位に `"allowRemoteUpdate": true` を設定します。既定は無効です。Agent は設定変更後に再起動してください。操作したこの PC は、今回の確認で自分の更新に同意できます。
4. 各端末は GitHub Releases から自分の OS と CPU に合う署名済みの配布物を取得します。Agent は実行ファイルのあるフォルダーへの書き込み権限が必要です。Agent の設定、保存データ、別途配置した `tokscale` は置き換えません。

端末間の管理通信には HTTPS の Hub URL（WSS）が必要です。Hub が HTTP で待ち受ける場合は同じマシン上で TLS を終端し、ループバックへ転送します。送信と受信、更新管理は同じ WebSocket を使い、追加の管理ポートは開きません。

## 開発・カスタマイズ

自作のスクリプトやツールから TURZX スマートディスプレイを直接制御したい方向けに、仕組みや通信仕様のドキュメントを公開しています。

- [AI専用ダッシュボードの作り方](docs/how-to-build-ai-dashboard.md): デバイスの概要、パケット構造、Go による最小限の実装例
- [TURZX 操作アーキテクチャ](docs/turzx-architecture.md): レイヤー設計、フロー制御、プロトコルの詳細仕様

