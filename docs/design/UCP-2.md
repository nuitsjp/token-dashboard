# UCP-2. 入力した設定を検証・保存し、実行中の処理へ反映する

適用条件と関与コンテナは [アーキテクチャの一覧](../architecture.md#patterns) を参照します。パターンからの逸脱は対象 UC ごとに本書へ記録します。図は主成功系列を役割名で示します。

| 役割 | 責務 | 実装パス（段階4完了時に記入） |
| --- | --- | --- |
| Hub への招待 | 保存済みの待ち受け先から候補を列挙し、コピー時に再確認して認証情報をクリップボードにだけ渡す。接続テストは WebSocket の `session.ready` で終了する。Windows では受信規則の差分がある場合に既存の管理者プロセスで適用し、常駐方式の変更時も対象の実行ファイルを切り替える。 | `internal/settings/invite.go`、`internal/winservice/firewall_windows.go`、`internal/winservice/firewall.ps1`、`frontend/src/usecases/configure-hub/ConnectionCanvas.tsx` |
| この PC の常駐方式 | General で現在の方式と稼働状態を表示し、Windows 版のローカル操作でのみ[実行主体を切り替える](#background-operation)。トレイと Mini mode の開閉・終了項目を同期する。Desktop Widget で表示の有無を設定し、ウィジェットで選んだ表示内容と最前面の固定状態、位置、サイズを保存する | `frontend/src/usecases/configure-hub/BackgroundOperation.tsx`、`frontend/src/features/application/queries.ts`、`frontend/src/usecases/desktop-widget/DesktopWidget.tsx`、`internal/desktop/service.go`、`main.go`、`background_windows.go`、`internal/winservice/` |
| サービスへの保存依頼 | デスクトップで検証・暗号化した内容を渡し、サービスが既存のリモート編集と直列化して設定ファイルを置き換える | `background_pipe_windows.go`、`internal/settings/commit.go`、`internal/settings/service.go` |
| 設定区画 | USB Display の上部に無操作消灯のスイッチと分数、接続状態と表示先を置き、全幅の Preview の下に機種別の Style と Content を並べる。表示先とスタイルを手動選択でき、不適合なスタイルは既定へ補正する。サービス表示の操作は[対象シナリオ](../usecases/利用状況をUSBディスプレイに表示する/scenarios/3.5インチでサービスごとの利用枠を順番に表示する.md)に従う。USB Display の配置と保存動作は[表示と離席の設定を編集する](../usecases/設定を編集する/scenarios/表示と離席の設定を編集する.md)に従う。DisplayEditor は SettingsDraft の保存処理、実機画像と利用枠の購読、スタイルカタログを使用する。取得元と接続先の入力は`Connection`画面で保存まで保持し、`Save`で保存する。上流へ送信するときに接続先を入力する。保存済みトークンは設定の有無だけを示す。招待時は保存済みの送信先または自端末の Hub を選び、送信のみか表示も許可するかを指定する | `frontend/src/usecases/configure-hub/ConfigureHub.tsx`、`frontend/src/usecases/configure-hub/SettingsDraft.tsx`、`frontend/src/usecases/show-usage/UsagePreview.tsx`、`frontend/src/usecases/configure-hub/DisplayEditor.tsx`、`frontend/src/usecases/browse-styles/StyleList.tsx`、`frontend/src/routes/index.tsx`、`frontend/src/routes/desktop-widget.tsx`、`frontend/src/routes/notifications.tsx`、`frontend/src/routes/general.tsx`、`frontend/src/app/Shell.tsx` |
| 接続図 | `GetConnection` が利用量と通信結果から接続図用の端末一覧を作る。各端末と Hub の当日・当月・全期間のトークン合計を渡し、画面で選択した期間の値を各役割と中継経路の集計に使う。上流の購読とは別に手元の Hub と収集結果も取得し、同じ端末が両方にある場合は手元の値を使う。端末と Hub の対応は配信された識別子で照合し、`via` の順に中継経路を復元する。編集結果は保存まで図にだけ反映する | `internal/analytics/service.go`、`internal/usage/connection.go`、`frontend/src/usecases/configure-hub/connectionGraph.ts`、`frontend/src/usecases/configure-hub/NetworkMap.tsx`、`frontend/src/usecases/configure-hub/ConnectionCanvas.tsx` |
| 機能アクセス | 本体の設定サービスを呼び出し、取得結果と保存結果を画面へ反映する。外部スタイルの追加・削除の確定通知で候補を再取得し、Style を開かなくても追加スタイルを復元する | `frontend/src/features/settings/queries.ts` |
| 設定サービス | 取得元、表示先、スタイル、表示設定、端末の役割と送信・表示設定、デスクトップウィジェット設定、通知ルール設定を検証し、1操作を1回のファイル置き換えで確定する。秘密トークンは DPAPI で暗号化し、画面へは設定有無だけを返す。取得元・接続設定・ロール設定の変更をそれぞれのランナーへ通知し、表示設定の変更では取得を止めない | `internal/settings/service.go`、`internal/settings/roles.go`、`internal/settings/dpapi_windows.go` |
| 取得元切替 | 保存済みの取得元を読み、従前の取得処理を停止して選択した取得処理を起動する。自端末の収集結果、内蔵 Hub の集計、上流 Hub の受信結果のうち指定された値を表示する。表示がオフのときも有効な収集・受信・転送は継続する | `main.go`、`internal/localusage/reader.go`、`internal/hub/receiver.go` |
| TURZX 列挙 | 対応する接続機器を列挙し、機器の識別子と識別できる表示名を返す。機種の判別は通信方式、対応寸法、既定スタイルの選択に使う。未接続の明示選択は保持する | `internal/turzx/devices.go`、`internal/turzx/devices_windows.go` |
| リモート設定中継 | 上位 Hub との WebSocket 管理経路上で、各端末の接続 ID・種別・`allowRemoteConfig` の有無を伝え、管理権限のある操作元からの設定取得（`config.get`）と保存（`config.set`）を最上位 Hub・中継 Hub 経由で対象端末の接続セッション（`instance`）へ中継し、応答（`config.result`）を返す。各端末は許可とセッション一致を検証して自身の設定ファイルだけを更新し、実行中の処理へ反映する | `internal/fleet/config.go`、`internal/fleet/link.go`、`internal/fleet/manager.go`、`internal/fleet/service.go`、`internal/settings/remote.go`、`internal/agentconfig/save.go`、`main.go`、`cmd/token-dashboard-agent/main.go`、`frontend/src/features/remote-config/queries.ts` |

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
  User->>UI: Connection 画面で Collector と Display だけを有効にして Save
  UI->>Q: 保存
  Q->>S: Save
  S->>S: 検証、設定ファイルの置き換え
  S-->>A: 取得元の再評価を通知
  S-->>UI: 保存後の設定
  A->>S: 保存済みの取得元を読む
  S-->>A: Local
  A->>A: 従前の取得を止め、ローカル取得を開始
```

- 整合性: 状態更新の主体は設定サービス / 結果確定点は設定ファイルの置き換えの成功 / 障害時は既存の設定ファイルと画面上の入力を保持し、保存しなかったことを示す。表示設定の保存に失敗した場合は画像、ページ、巡回期限も変更しない / 境界は、同時に届いた保存要求を1件ずつ処理すること。

設定に依存する処理への反映: 取得元または接続設定の保存後に取得処理を切り替える。表示設定は保存の成功を通知して描画と送信へ反映し、設定の世代が異なる画像を変更後の表示先へ送らない。不適合なスタイルの自動補正は[表示シナリオ](../usecases/利用状況をUSBディスプレイに表示する/scenarios/3.5インチでサービスごとの利用枠を順番に表示する.md#表示先と向き)に従う。補正できない場合は保存済み設定とプレビューを保持し、USB送信を止める。保存形式は[データ設計](data.md)で管理する。

表示候補の導出と補正: `internal/turzx/profiles.go`で機器識別子を対応描画寸法と通信方式に解決する。設定サービスは保存した表示先、またはAutomaticの最初の機器を同じ規則で解決し、`Profile.Supports`による寸法の完全一致から`View.compatibleThemeIDs`を導出する。`View.themes`には全メタデータを返す。`internal/settings/compatibility.go`で既定スタイルへの補正を共用し、設定取得・描画設定取得でも必要な補正を保存してから返す。保存要求ではOutputと補正をまとめて確定する。補正不要なら保存や巡回状態を変更しない。公開APIと保存項目は増やさない。

巡回設定の反映: `internal/settings/presentation.go`の`DisplayConfiguration`が、サービス表示用スタイルには巡回ONと`serviceCycleSeconds`、大型表示用スタイルには`cycle`と`cycleSeconds`を渡す。ページと期限の管理は`internal/display/presentation_run.go`で共用し、使用中の間隔の変更だけで現在ページを保って期限を数え直す。使用していない側の巡回設定の変更ではページと期限を変えない。

「Styleを追加する」の[既定スタイルへの切り替え](../usecases/Styleを追加する/scenarios/選択中の追加スタイルが使えないときに既定スタイルで表示する.md)では、設定サービスが保存済みの選択、設定世代、出力先を照合し、同じ設定ロック内で組み込みスタイルの描画を検証してから `limitStyle` を保存する。確定後に表示更新を通知し、Display には現在のセッション中の切り替え理由を返す。保存・検証に失敗した場合は世代を進めない。実装は `internal/settings/compatibility.go`、`internal/settings/presentation.go`、`main.go`。

3.5インチの更新方式は、既存の表示設定保存で`presentation.blankOnUpdate`を保存し、同じ設定世代の送信処理へ渡す。切り替えによってページや巡回期限をリセットしない。

リモート設定変更の境界と障害時動作: 状態更新の主体は対象端末自身の設定サービス（デスクトップは `settings.Service`、Agent は設定ファイル更新＋ランナー再評価）、結果確定点は対象端末における設定ファイルの一時ファイル置換成功とする。Hub には設定の複製を保存しない。取得・保存の要求は15秒でタイムアウトとし、通信断・タイムアウト・セッション不一致・権限不足・検証失敗時は対象端末の設定ファイルと稼働状態を変えず、操作元の入力を保持してエラーを返す。秘密トークンは取得応答に含めず、空欄送信時は対象端末側の保存値を保持する。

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
