# UCP-2. 入力した設定を検証・保存し、実行中の処理へ反映する

適用条件と関与コンテナは [アーキテクチャの一覧](../architecture.md#patterns) を参照します。パターンからの逸脱は対象 UC ごとに本書へ記録します。図は主成功系列を役割名で示します。

接続図の動作確認では `frontend/src/usecases/configure-hub/ConnectionCanvas.tsx` の `Canvas` で、`connection-preview` ビルド時のみ `connectionPreview.ts` の固定データ（`Connection`、`RemoteConfigView`、`Overview`）を使います。描画と個別更新の確認には通常の画面部品を使います。

| 役割 | 責務 | 実装パス（段階4完了時に記入） |
| --- | --- | --- |
| ウィジェットの利用枠 | DISPLAY の Usage Limits で契約カードを表示する。Display.SetShown で[表示の選択](../usecases/設定を編集する/scenarios/ウィジェットの利用量表示を切り替える.md)を保存した後に GetWidget を再取得する。GetWidget は設定用の全枠と、非表示枠を除いて残量順に並べた描画用の契約を返す。右端の列と常駐ウィジェットは同じ描画用データを使う | `frontend/src/usecases/show-usage/UsageLimitSelect.tsx`、`frontend/src/usecases/show-usage/UsageLimitCards.tsx`、`internal/settings/service.go`、`internal/analytics/service.go`、`internal/display/limits.go` |
| Hub への招待 | 対象 Hub でホスト名、利用可能な IP と Tailscale Serve の転送先に対応する HTTPS URL を列挙する。コピー時に候補を再確認し、選んだ権限の接続文字列を操作元のクリップボードに渡す。接続テストは対象端末から行い、WebSocket の `session.ready` で終了する。ローカル Windows の `This PC` では受信規則の差分がある場合に既存の管理者プロセスで適用し、常駐方式の変更時も対象の実行ファイルを切り替える。 | `internal/settings/invite.go`、`internal/winservice/firewall_windows.go`、`internal/winservice/firewall.ps1`、`frontend/src/usecases/configure-hub/ConnectionCanvas.tsx` |
| この PC の常駐方式 | General で現在の方式と稼働状態を表示し、Windows 版のローカル操作でのみ[実行主体を切り替える](#background-operation)。トレイと Mini mode の開閉・終了項目を同期する。Desktop Widget で表示の有無を設定する。メイン画面の開閉と × は設定を変えず、画面の表示だけを切り替える。ウィジェットで選んだ表示内容と最前面の固定状態、位置、サイズを保存する | `frontend/src/usecases/configure-hub/BackgroundOperation.tsx`、`frontend/src/features/application/queries.ts`、`frontend/src/usecases/desktop-widget/DesktopWidget.tsx`、`frontend/src/app/Shell.tsx`、`internal/nativewidget/`、`internal/desktop/service.go`、`main.go`、`background_windows.go`、`internal/winservice/` |
| サービスへの保存依頼 | デスクトップで検証・暗号化した内容を渡し、サービスが既存のリモート編集と直列化して設定ファイルを置き換える | `background_pipe_windows.go`、`internal/settings/commit.go`、`internal/settings/service.go` |
| 設定区画 | USB Display の上部に無操作消灯のスイッチと分数、接続状態と表示先を置き、全幅の Preview の下に機種別の Style と Content を並べる。表示先とスタイルを手動選択でき、不適合なスタイルは既定へ補正する。サービス表示の操作は[対象シナリオ](../usecases/利用状況をUSBディスプレイに表示する/scenarios/3.5インチでサービスごとの利用枠を順番に表示する.md)に従う。USB Display の配置と保存動作は[表示と離席の設定を編集する](../usecases/設定を編集する/scenarios/表示と離席の設定を編集する.md)に従う。DisplayEditor は SettingsDraft の保存処理、実機画像と利用枠の購読、スタイルカタログを使用する。[Connection](#connection) は全ノードで同じ設定パネルを使い、通常操作の即時反映、切断確認、複数項目の欄内保存を区別する | `frontend/src/usecases/configure-hub/ConfigureHub.tsx`、`frontend/src/usecases/configure-hub/SettingsDraft.tsx`、`frontend/src/usecases/show-usage/UsagePreview.tsx`、`frontend/src/usecases/configure-hub/DisplayEditor.tsx`、`frontend/src/usecases/browse-styles/StyleList.tsx`、`frontend/src/routes/index.tsx`、`frontend/src/routes/desktop-widget.tsx`、`frontend/src/routes/notifications.tsx`、`frontend/src/routes/general.tsx`、`frontend/src/app/Shell.tsx` |
| 接続図 | `GetConnection` が利用量と通信結果から接続図用の端末一覧を作る。各端末と Hub の当日・当月・全期間のトークン合計を渡し、画面で選択した期間の値を各役割と中継経路の集計に使う。上流の購読とは別に手元の Hub と収集結果も取得し、同じ端末が両方にある場合は手元の値を使う。端末と Hub の対応は配信された識別子で照合し、`via` の順に中継経路を復元する。図には確定済みの構成と通信状態だけを描く。ノード選択時は図の位置・倍率・表示領域を保ち、右パネルを選択端末自身の設定に切り替える | `internal/analytics/service.go`、`internal/usage/connection.go`、`frontend/src/usecases/configure-hub/connectionGraph.ts`、`frontend/src/usecases/configure-hub/NetworkMap.tsx`、`frontend/src/usecases/configure-hub/ConnectionCanvas.tsx` |
| 機能アクセス | 本体の設定サービスを呼び出し、取得結果と保存結果を画面へ反映する。外部スタイルの追加・削除の確定通知で候補を再取得し、Style を開かなくても追加スタイルを復元する | `frontend/src/features/settings/queries.ts` |
| 設定サービス | 取得元、表示先、スタイル、表示設定、端末の役割と送信・表示設定、デスクトップウィジェット設定、通知ルール設定を検証し、対象端末で1操作分の変更を1回のファイル置換で確定する。Desktop は URL とトークンを DPAPI で暗号化する。画面にはトークンの設定状態だけを返す。取得元・接続設定・ロール設定の変更をそれぞれのランナーへ通知し、表示設定の変更では取得を止めない | `internal/settings/service.go`、`internal/settings/roles.go`、`internal/settings/dpapi_windows.go` |
| 取得元切替 | 保存済みの取得元を読み、変更のあった処理を切り替える。上流接続の条件が同じなら WebSocket を維持する。自端末の収集結果、内蔵 Hub の集計、上流 Hub の受信結果のうち指定された値を表示する。表示がオフのときも有効な収集・受信・転送は継続する | `main.go`、`internal/localusage/reader.go`、`internal/hub/receiver.go` |
| TURZX 列挙 | 対応する接続機器を列挙し、機器の識別子と識別できる表示名を返す。機種の判別は通信方式、対応寸法、既定スタイルの選択に使う。未接続の明示選択は保持する | `internal/turzx/devices.go`、`internal/turzx/devices_windows.go` |
| リモート設定中継 | [認証済みの WebSocket](UCP-4.md) で端末 ID、種別、対応状況、接続識別子（`instance`）を共有する。最上位 Hub と中継 Hub が要求を対象セッションへ転送し、`config.result` を要求元へ返す。対象端末は自身の ID とセッションを照合する | `internal/fleet/config.go`、`internal/fleet/link.go`、`internal/fleet/manager.go`、`internal/fleet/service.go`、`internal/settings/remote.go`、`internal/agentconfig/save.go`、`main.go`、`cmd/token-dashboard-agent/main.go`、`frontend/src/features/remote-config/queries.ts` |

```mermaid
sequenceDiagram
  actor User as 利用者
  participant UI as 設定区画
  participant Q as 機能アクセス
  participant S as 設定サービス
  participant A as 取得元切替
  participant T as TURZX 列挙
  User->>UI: ウィンドウを開く
  UI->>Q: 設定を取得
  Q->>S: Get
  S->>S: 設定ファイルを読み、復号する
  S->>T: 接続中の機器を列挙
  T-->>S: 識別子と表示名
  S-->>UI: 取得元、接続先 URL、トークンの設定有無、表示先の選択と選択肢
  User->>UI: This PC の Collect limits を切り替える
  UI->>Q: 変更した値だけを直ちに送る
  Q->>S: 保存要求
  S->>S: 入力を検証して設定ファイルを置換
  S->>A: 収集設定の再評価を通知
  A->>A: 利用枠の取得を切り替える
  S-->>Q: 確定した設定
  Q-->>UI: 完了通知を出さず設定と図を更新
```

設定サービスは保存要求を直列に処理し、一時ファイルの置換成功で確定する。保存に失敗したら元のファイルを保持し、エラーを表示する。表示設定の失敗時は画像、ページ、巡回期限も変えない。

取得元または接続設定の保存後は、変更の影響を受ける処理だけを切り替える。表示設定の保存後は描画と送信の処理へ変更を通知し、設定の世代が異なる画像を変更後の表示先へ送らない。不適合なスタイルの自動補正は[表示シナリオ](../usecases/利用状況をUSBディスプレイに表示する/scenarios/3.5インチでサービスごとの利用枠を順番に表示する.md#表示先と向き)に従う。補正できない場合は保存済み設定とプレビューを保持し、USB送信を止める。保存形式は[データ設計](data.md)で管理する。

表示候補の導出と補正: `internal/turzx/profiles.go`で機器識別子を対応描画寸法と通信方式に解決する。設定サービスは保存した表示先、またはAutomaticの最初の機器を同じ規則で解決し、`Profile.Supports`による寸法の完全一致から`View.compatibleThemeIDs`を導出する。`View.themes`には全メタデータを返す。`internal/settings/compatibility.go`で既定スタイルへの補正を共用し、設定取得・描画設定取得でも必要な補正を保存してから返す。保存要求ではOutputと補正をまとめて確定する。補正不要なら保存や巡回状態を変更しない。公開APIと保存項目は増やさない。

巡回設定の反映: `internal/settings/presentation.go`の`DisplayConfiguration`が、サービス表示用スタイルには巡回ONと`serviceCycleSeconds`、大型表示用スタイルには`cycle`と`cycleSeconds`を渡す。ページと期限の管理は`internal/display/presentation_run.go`で共用し、使用中の間隔の変更だけで現在ページを保って期限を数え直す。使用していない側の巡回設定の変更ではページと期限を変えない。

「Styleを追加する」の[既定スタイルへの切り替え](../usecases/Styleを追加する/scenarios/選択中の追加スタイルが使えないときに既定スタイルで表示する.md)では、設定サービスが保存済みの選択、設定世代、出力先を照合し、同じ設定ロック内で組み込みスタイルの描画を検証してから `limitStyle` を保存する。確定後に表示更新を通知し、Display には現在のセッション中の切り替え理由を返す。保存・検証に失敗した場合は世代を進めない。実装は `internal/settings/compatibility.go`、`internal/settings/presentation.go`、`main.go`。

3.5インチの更新方式は、既存の表示設定保存で`presentation.blankOnUpdate`を保存し、同じ設定世代の送信処理へ渡す。切り替えによってページや巡回期限をリセットしない。

<a id="connection"></a>
## Connection の設定と中継

`This PC`、配下端末、中継・直結・最上位 Hub のいずれも、選択直後から[共通の順序](../usecases/利用状況の取得元と表示先を設定する/scenarios/全Deviceの接続構成を確認する.md)で設定を表示する。上流 Hub 専用のタブやリモート更新の設定区画は設けない。ほかの端末では `Back to this PC` を表示し、オフライン・非対応版・ID 重複なら編集欄の代わりに理由を示す。`Display` と `Display source` は Desktop に、`Windows Firewall` はローカル Windows の `This PC` に限る。

| 操作 | 保存要求の送信時点と範囲 |
| --- | --- |
| スイッチ・選択 | 切断確認が必要な場合を除き、ロール、`Collect limits`、表示元、ファイアウォールのプロファイルを操作時に送る。`Hub` の初回起動時は既定の待ち受けアドレスと生成したトークンも保存する |
| `Node name`・`Hub name` | `Enter` またはフォーカス移動（`onBlur`）で値が変わっていれば送る |
| `Usage upload` の開始 | 保存済み URL と送信用トークンがあれば即時再開する。未設定なら入力を待つ。`+ Connect to a Hub` の `Connect` で接続文字列の設定を直ちに保存し、通信を開始する |
| 切断・停止 | [切断条件](../usecases/利用状況の取得元と表示先を設定する/README.md#共通の受け入れ条件)に従い、送信停止・親接続断は `Disconnect`、稼働中の Hub 停止は `Stop Hub` の確定時に送る。リモート再接続ができなくなる場合はモーダルで警告する。取り消し時は送らない |
| `Connection details` | `Hub URL`・`Send token`・Desktop の `Read token` を欄内の `Save` で一括検証・保存し、上流へ再接続する |
| Hub の待ち受け・認証 | `Listen address`・`Hub ingest token`・`Hub read token` を欄内の `Save` でまとめて検証・保存し、Hub を再起動する |

`Save`・`Cancel` は編集中のフォーム内だけに置く。`Cancel` でその欄を編集前に戻す。別の欄や端末の入力を保存要求に含めない。保存中は重複操作を防ぎ、成功通知は出さない。失敗時はスイッチ・選択を元に戻し、検証エラーになったテキストやフォームは入力とエラーを保持する。

```mermaid
sequenceDiagram
  participant UI as 設定パネル
  participant App as 操作元の本体
  participant Hub as Hub 中継
  participant Node as 対象端末
  UI->>App: 他端末を選択
  App->>Hub: config.get
  Hub->>Node: 設定取得
  Node-->>Hub: 現在設定・トークン設定状態・招待候補
  Hub-->>App: config.result
  App-->>UI: 秘密値を除いた設定と候補
  alt 設定変更を確定
    alt 通常の切り替え・名前の確定・Connect
      UI->>App: 変更を直ちに送信
    else 接続または待ち受けの停止
      UI->>App: Disconnect または Stop Hub で確定した変更
    else 接続詳細または待ち受け・認証の手入力
      UI->>App: 欄内の Save で確定した項目一式
    end
    App->>Hub: config.set
    Hub->>Node: 変更を転送
    Node->>Node: 検証・ファイル置換
    Node-->>Hub: 保存結果
    Hub-->>App: config.result
    Node->>Node: 変更したロールを再構成
    App-->>UI: 確定した設定を反映
  else Copy connection string
    UI->>App: 接続先と権限
    App->>Hub: config.invite
    Hub->>Node: 招待の発行
    Node-->>Hub: 接続文字列
    Hub-->>App: config.result
    App->>App: クリップボードへ直接書き込む
    App-->>UI: コピーの成否だけを返す
  else Test connection
    UI->>App: テスト対象の接続設定
    App->>Hub: config.test
    Hub->>Node: 接続テスト
    Node->>Node: 自身のネットワークから到達性と権限を検証
    Node-->>Hub: テスト結果
    Hub-->>App: config.result
    App-->>UI: 接続結果を表示
  end
```

`config.invite` の接続文字列は WebView やログに渡さない。`config.test` では設定を保存せず、利用量も送信しない。いずれも[招待・接続テストの条件](../usecases/利用状況の取得元と表示先を設定する/scenarios/別の端末をこのPCのHubに接続する.md)を使う。

リモート要求の期限は15秒とする。確定前の通信断、期限切れ、セッション不一致、検証・保存失敗の場合、対象端末のファイルと稼働状態を変えず、操作元で入力を保持してエラーを示す。Hub に設定を複製しない。保存後に通信経路を切り替える場合は[応答を先に送る](UCP-4.md)。

Desktop は `settings.Service` で保存する。Agent は `Collector` の有効化前に `tokscale` の配置を検査し、不在なら書き込まない。[agent.json の保存規則](data.md#デーモン設定ファイル)に従って不足する ID・Hub トークンを生成し、環境変数のトークンは `Set (env)` として保持する。保存後はプロセスを再起動せず `Collector`・`Hub`・`Upstream Link` を再構成する。

<a id="background-operation"></a>
## Windows の常駐方式の切り替え

常駐方式の変更はデスクトップから自端末の Windows サービス管理機能を操作する。設定ファイルを保存する通常の操作とは確定点が異なる。取得・変更に対象端末 ID を受け付けず、リモート設定の要求・応答には方式と状態を含めない。

Windows との接続は `internal/winservice/` に置く。デスクトップのプロセストークンから利用者の SID とプロファイルを取得する。管理者の承認を得た補助プロセスは、起動元が同じ実行ファイルであることを照合し、その利用者の情報をサービスの起動引数に指定する。管理者が別人でも収集対象は変えない。サービスは LocalSystem で実行し、必要な特権を `SeChangeNotifyPrivilege` に限定する。書き込み先の保護には制限付きサービス SID を使う。

名前付きパイプには `go-winio` を使い、リモート接続を拒否する。デスクトップからの接続は登録したユーザーに限定する。送信前にサービス登録の実行ファイル、アカウント、対象ユーザー、保存先とパイプのプロセス ID を照合する。状態取得は照会権限だけで行い、未登録と照会失敗を区別する。

1. トレイからサービスへ移るときは管理者の承認を求め、手動起動で登録する。個人パスワードの入力もユーザーへの権限付与も行わない。キャンセル時は稼働中の処理を止めない。
2. デスクトップ側で収集と通信を停止し、処理の終了を待つ。サービスが同じ保存先で処理を開始し、初期化とローカル通信を確認してから自動起動を有効にして確定する。上位 Hub の一時的な通信断はサービス停止と区別する。
3. トレイに戻すときはサービスの停止完了後にデスクトップ側で処理を開始する。起動を確認し、登録解除に成功した時点で確定する。
4. 切り替え中は並行した変更を受け付けない。失敗した場合は今回開始した処理を停止し、登録状態と処理を変更前に戻す。停止を確認できない間はもう一方を起動しない。復元の成否と実際の状態を確認して画面に返す。

サービス常駐中は利用状況と稼働状態を受信し、設定保存は名前付きパイプ経由でサービスに要求する。保存前の設定を JSON に変換して求めた SHA-256 を併送する。サービスが同じ設定ロック内で現在の内容と照合し、不一致なら書き込まず再読み込みを促す。サービスが停止しただけではデスクトップ側へ処理を移さない。接続設定や認証情報を利用状況の通知に含めない。
