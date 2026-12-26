# ターミナルバックエンドとコンテナ定義

Kander は、`internal/terminal` パッケージを通じてのみ端末セッション（`herdr`, `tmux`, または直接プロセスのランチャー）にアクセスします。

本文書では、`terminal.Backend` の操作セット、`WINDOW` アドレス規約、機能フラグ（Capabilities）、および呼び出し元が生のターミナルコマンドラインを直接操作しないためのアーキテクチャルールについて解説します。

---

## 1. ターミナル分離の鉄則

多様なターミナルマルチプレクサや OS 環境において絶対的な安定性を保つため、Kander は以下の厳格な分離境界を設けています：

```text
[ launch / liveness / notify / takeover / focus / tui ]
                         |
                         | (Backend 抽象インターフェース & Capabilities)
                         v
                internal/terminal
                         |
       +-----------------+-----------------+
       |                                   |
[ 宣言型バックエンド Declarative ]       [ 直接バックエンド Direct ]
 (herdr-core, herdr, luvus, tmux,       (foreground, console)
  tmux-session, dsh)
```

1. **生のコマンドライン構築の禁止**：呼び出し側（`launch`, `liveness`, `notify`, `takeover`, `focus`, `tui` 等）は、コマンドライン引数を自前で組み立てたり、端末のバイナリを直接実行したり**しません**。`terminal.Lookup` 等を通じてバックエンドを取得し、インターフェース経由で呼び出します。
2. **Capabilities による機能判定**：ランチャー名でのハードコード比較ではなく、`terminal.Capabilities` による判定を行います（例：コンテナ対応の確認は `launcher == "herdr"` ではなく `caps.Has(terminal.CapContainer)`）。
3. **単方向の依存関係**：`internal/terminal` が上位のオーケストレーションパッケージに逆依存することはありません。

---

## 2. パッケージ構成

| パッケージ | 役割 |
|---|---|
| `internal/terminal` | `Backend` インターフェース、`Address`, `Target`, `PaneFacts`, `Topology`、拡張機能（`ProcessInspector`, `AgentLister`, `ContainerPlacer`, `PaneDirectoryReader`, `BackgroundLaunchers`）、`DeclarativeBackend` の定義。 |
| `internal/terminal/builtin` | 組み込みの宣言的定義（`herdr-core.json`, `herdr.json`, `luvus.json`, `tmux.json`, `dsh.json`）と Go フックの登録。 |
| `internal/terminal/herdr` | herdr ソケット通信、ペインフォーカス、および起動元準備確認用のフック実装（`CheckOriginReady` は `HERDR_SOCKET_PATH` 設定時の制御チャネルと `herdr workspace get <HERDR_WORKSPACE_ID>` の両方を検証します）。ソケットフックは `HERDR_SOCKET_PATH` から同じ制御チャネルに接続します。POSIX では unix socket、Windows では名前付きパイプ `\\.\pipe\` にそのパスを付けたものです。 |
| `internal/terminal/herdrcore` | `herdr-core` の `background_ready` フック（未起動コアを自動起動しない POSIX Unix ソケット接続および Windows の `hc server status --json` プローブ、`kander doctor` と共有）、`SnapshotCallerSpace`（同一ホストの `kander start authorize` 時に `herdr.space` を取得）、および `place_container` フック（呼び出し元の space、元端末終了時の `fallback_space`、またはプロジェクトに一意一致する space に新規タブ ID を付与し、`herdr-app` レイアウト文書でタイトル設定と末尾配置を実行）。 |
| `internal/terminal/direct` | コンテナを持たないバックエンド（`foreground`, `console`）。コンテナ系メソッドは `terminal.ErrUnsupported` を返却。 |
| `internal/terminal/terminaltest`| テスト用モックターミナル。 |

---

## 3. `WINDOW` アドレス規約

タスクカードは、関連付けられた端末のアドレスを `WINDOW` フィールドに以下の形式で保持します：

$$\text{WINDOW} = \langle\text{launcher}\rangle{:}\langle\text{opaque}\rangle$$

opaque（不透明部分）のエンコードおよびデコードは、対応するバックエンドのみが行います：

| ランチャー | 不透明部分の形式 | パース後の `Address` 構造 |
|---|---|---|
| `herdr-core` | `<terminal>` | `Container` = `Pane` = hc 端末アドレス（例: `t8`） |
| `herdr` | `<tab-id>:<pane-id>` | `Container` = タブ (`w0:...`), `Pane` = ペイン |
| `dsh` | `<container>:<pane>` | `Container` = `c7-1234`, `Pane` = `p7-1234`（連番と dsh ホスト PID。`kander-dsh` プラグイン駆動、`auto` 対象外） |
| `luvus` | `<pane-id>:<pane-id>` | `Container` = `Pane` = luvus の pane id (`7`) |
| `tmux` | `<session-id>:<window-id>:<pane-id>` | `Session` = `$0`, `Container` = `@1`, `Pane` = `%1` |
| `tmux-session` | `<session-name>:<window-id>:<pane-id>` | `Session` = `kb-<project_key>`（衝突時は `-2`..`-9`）, `Container` = `@1`, `Pane` = `%1` |
| 宣言型ユーザー定義 | 定義スキーマの `address` フィールドをコロン連結 | 名前付きアドレスフィールドへマッピング |
| `foreground` / `console` | *(なし)* | 単体のランチャー名。パース不可 |

---

## 4. 機能フラグ（Capabilities）

バックエンドは `terminal.Capabilities` によりサポート機能を明示します：

| 機能フラグ | 説明 | dsh | herdr | herdr-core | luvus | tmux / tmux-session | foreground / console |
|---|---|:---:|:---:|:---:|:---:|:---:|:---:|
| `Container` | 隔離されたタブ/ウィンドウを生成可能 | 対応 | 対応 | 対応 | 対応 | 対応 | 非対応 |
| `Focus` | ウィンドウやペインを前面にフォーカス可能 | 対応 *(Kander ビュー用に記録)* | 対応 | 非対応 | 対応 | 対応 | 非対応 |
| `PaneMetadata` | ペインの環境変数やオプションを読み取り可能 | 対応 | 非対応 | 対応 *(ラベル)* | 非対応 | 対応 | 非対応 |
| `ForegroundProcess` | フォアグラウンドの PID/プロセス名を特定可能 | 対応 | 非対応 | 非対応 | 非対応 | 対応 | 非対応 |
| `AgentIdentity` | Agent による自己申告IDの検証に対応 | 非対応 | 対応 | 対応 | 対応 | 非対応 | 非対応 |
| `ProgramStatus` | OSC 7501 報告から識別情報と状態を取得 | 非対応 | 非対応 | 対応 | 非対応 | 非対応 | 非対応 |
| `SessionReport` | ソケットを通じた双方向セッション報告に対応 | 非対応 | 対応 | 非対応 | 非対応 | 非対応 | 非対応 |
| `WaitOutput` | 画面出力のパターンマッチング待機に対応 | 非対応 *(ポーリング)* | 対応 | 非対応 *(ポーリング)* | 非対応 *(ポーリング)* | 非対応 *(ポーリング)* | 非対応 |
| `POSIXOnly` | POSIX 環境のみに限定 | 対応 | 非対応 | 非対応 | 対応 | 対応 | 非対応 |
| `Detached` | 管理外の独立したバックグラウンドプロセス | 非対応 | 非対応 | 非対応 | 非対応 | 非対応 | console のみ |

`ProgramStatus` は `AgentIdentity` をさらに具体化します。ペインはエージェント名ではなく、プログラムが OSC 7501 経由で報告した `status.app`（`PaneFacts.AgentApp`）のみを保持します。呼び出し側は `PaneFacts.MatchAgent` で期待エージェントと比較し、一致、別エージェント、未確定（報告対応エージェントが未報告または定義を読み取れない間）、未報告（期待エージェントが報告しない宣言でありペインも app を報告していない）の 4 状態を得ます。未確定は停止判定にはなりません。未報告の場合はエージェント名が判明しないため、呼び出し側はセッションマーカー（`MatchAgentSessionWith`）でペインを検証し、状態監視は行いません。`terminal.AddressFreeBackend`（`--pane` 上書きや `WINDOW` のないカード向け）は、起動時に Kander が書き込んだマーカーでのみセッションを保持する `ProgramStatus` バックエンドを除外します。

---

端末を持たないプロセスからでもコンテナを作成できる場合、そのランチャーはバックグラウンド実行可能です。定義が `background: true` を宣言し（[Terminal definitions](terminal-definitions.md)）、コンテナ型ランチャーであり、プラットフォーム・バイナリ・必須の非 `auto_only` 環境変数を満たすものが該当します（`terminal.BackgroundLaunchers`。`kander doctor` の静的スキャンに使用）。稼働中の実行可否判定（`terminal.LiveBackgroundLaunchers` と `terminal.ResolveBackground`）ではさらに、宣言された `background_ready` フックが停止中のバックエンドを起動せずに `HookOK` を返す必要があります。組み込みのバックグラウンドランチャーは `herdr-core`（優先度 250、`herdr-core-background-ready` で稼働確認）と `tmux-session`（優先度 0）です。ワーカーのハートビートは他ホストからの起動指示向けに `terminal.LiveBackgroundLaunchers` を動的報告するため（[Hosts and start orders](distributed-server.md#hosts-and-start-orders)）、サーバーと `ResolveBackground` は現在利用可能なバックエンドについて一致します。`launcher: auto` の同一ホスト予約起動では、`terminal.OriginEnvKeys` がランチャーの許可済みロケータ変数（`PATH` や資格情報・シークレット変数を除外）を宣言的に列挙し、`terminal.SnapshotOriginSpace` が任意の space スナップショットを取得し、`DeclarativeBackend.OriginReady` が claim 前に起動元の生存を確認し、`terminal.ResolveSameFamilyBackground` が `terminal.ResolveBackground` へフォールバックする前に同一定義内の稼働中バックグラウンドランチャー（例: `tmux` -> `tmux-session`）を解決します。

---

## 5. 主な操作一覧

各操作は実行ファイルパスとランナーを内包した `terminal.Conn` を受け取ります：
- `ProbeRunner`：タイムアウト監視とプロセスツリー管理を提供。
- `SpawnRunner`：通常のプロセス起動を行い、コンテキストの期限のみを監視。

`unset_env` を宣言した定義ステップは `Conn.Run` を使わず、`Conn.RunEnv`（nil の場合は `ProbeEnvRunner`）経由で実行されるため、どのランナーでも列挙された環境変数を子プロセス環境に残しません（[Terminal definitions](terminal-definitions.md#steps) を参照）。

| メソッド | 説明 |
|---|---|
| `Prepare` | コマンド、プラットフォーム、PATH、環境変数の解決。 |
| `CreateContainer` | 新しいタブ/ウィンドウを生成し `Address` を返却。 |
| `WaitReady` | 指定のミリ秒予算内で端末が入力受付可能になるまで待機。 |
| `RunCommand` | ペインへ初期コマンド行を送信。呼び出し側が POSIX ペインシェル向けにクォートした起動ディレクトリも受け取る。tmux は `exec` の前にそのディレクトリへ移動し、他のバックエンドは無視する。 |
| `PaneDirectory` | 任意の拡張 `PaneDirectoryReader`: ペインのフォアグラウンドプロセスの作業ディレクトリ。起動時に、ペインが起動ディレクトリへ移動したことの確認に使う。 |
| `SetSessionMarker` | ペインに Kander の静的マーカーを設定。 |
| `ReportSession` | マルチプレクサのソケットへ Agent の起動情報を報告。 |
| `PaneFacts` | ペインの生存状態、プロセス情報、マーカー、および報告されたセッション ID（`AgentSession` 値と `AgentSessionKind` 種別）を取得。 |
| `ReadOutput` | ペイン画面のテキストバッファを取得。 |
| `WaitOutput` | 指定パターンの出力が現れるまで待機。 |
| `DeliverText` | テキストをペインへ送信し Enter を押下。 |
| `Focus` | 対象のタブやペインを最前面にフォーカス。 |
| `CloseContainer` | コンテナを正常終了。 |

---

## 6. セッション ID 解決

`ProcessInspector` は必須の `Backend` インターフェースとは独立した任意の拡張です。`ProcessFacts(ctx, conn, pane)` はそのペインで観測されたフォアグラウンドのプロセス ID と名前を返します。既存の Go バックエンドと定義は引き続き有効で、`process_facts` を持たない宣言型バックエンドは `ErrUnsupported` を返します。組み込みの herdr と hc 操作はプロセス情報を返す前にペインの所有を検証します。hc が公開するのは観測されたフォアグラウンドプロセスグループリーダーのみであり完全なプロセスツリーではないため、フォアグラウンド情報がない場合は根拠になりません。また `ProgramStatus` バックエンドでのエージェントセッション修復には使われません。起動層はこれらを Linux のプロセス実体およびオープンファイル情報と組み合わせて欠落した Codex ID のみを修復します。端末のプロセス情報単独ではセッション一致を証明できません。

`AgentLister` は `AgentIdentity` バックエンド向けの 2 つ目の任意拡張です。`AgentList(ctx, conn)` はデフォルトのプローブ予算内で 1 回の呼び出しにより全エージェントペイン（`AgentPane`: ペイン、エージェント、状態、セッション値と種別、任意の `ProgramStatus` app およびセッションマーカー）を報告します。`agent_list` を持たない宣言型バックエンドは `ErrUnsupported` を返します。リストに載っていないこと自体はペイン消失の証明にならないため、呼び出し側は `PaneFacts` で確認します。`liveness.ObserveAgentStatus` は TUI のエージェント状態表示にこれを利用します。`AgentPane.Facts` は app が報告される前でも `ProgramStatus` フラグを保持し、単一ペイン観測と状態正規化を共有します。

`Target.Title` はタブ名など新規コンテナの表示タイトルです。起動層はいずれの起動でもこれを設定せず、タスクエージェント（起動・引き継ぎ再開）、チャット、Issue トリアージ、細化すべてで空のままにするため、各タブはコンテナラベル（`kb-<カードタイトル>`, `chat-<時刻>`, `issue-<リポジトリ>-<番号>`）で命名されます。タイトルが空のときはコンテナラベルが使われます。フィールド自体は定義と配置フック向けに維持されており、定義は `create_container` で `{title}` として参照でき、`place_container` は `title` として受け取ります。

`ContainerPlacer` は 3 つ目の任意拡張です。`PlaceContainer(conn, address, target, label)` は `CreateContainer` 成功直後に実行され、警告文字列（問題なし、または配置不要の場合は空）を返します。`CreateContainer` は警告を返さないため分離されており、配置処理で起動が失敗することはありません。`launchAgent` は空でない警告を起動結果の warnings に追加するか、呼び出し側が収集していない場合は stderr に出力します。宣言型バックエンドは `place_container` フックで実装し、フックがなければ何もしません。`direct` などの Go バックエンドは未実装です。`kander terminal test` も起動時と同様に作成コンテナへこれを呼び出すため、Herdr App 端末内で `herdr-core` をテストするとテスト用タブも開かれ、端末終了とともに閉じられます。

`SessionReport.Context` は呼び出し側のキャンセルを宣言フック、ソケットハンドシェイク、読み戻しへ伝播します。nil コンテキストでは従来のタイムアウトのみの起動時報告動作を維持します。起動時のセッション報告は引き続きベストエフォートであり、通知修復時は読み戻しと再検証に成功して初めて通常配信へ進みます。

`AgentIdentity` を持つバックエンドは、ペインのセッションを「種別 + 値」（`AgentSessionKind`、`AgentSession`）として報告します。種別が空の場合は後方互換のため直接 ID として扱います。すべての消費箇所は単一の三値判定 `terminal.MatchAgentSession(ctx, agent, kind, value, reference)` を共有します：

- **一致**：報告された ID がカード記録のセッション参照と一致。`id`（または種別なし）は文字列としてそのまま比較し、UUID として解析しません。
- **不一致**：解決済みの ID が別のセッションを指す。
- **不確定**：ID が欠落、種別が未知、または解決不能。一致・不一致いずれの証拠にもならず、stopped の証拠には決してなりません。

`kind: "path"` はエージェント定義の `session.file` 宣言を通じて解決します。ファイルは `internal/fs` の安全境界でのみ開かれ（シンボリックリンク・reparse・特殊ファイルは拒否。POSIX では葉ノードをノンブロッキングで開くため FIFO はハングせず失敗）、宣言された `max_bytes` 以内で先頭行を読み取り、JSON ヘッダーは宣言された `id_field` と、設定時は `type_field`/`type_value` 一致を含む必要があります。未対応形式、ファイル欠落・読み取り不可、ヘッダー超過・不正、宣言なしのエージェントは、診断可能な理由付きの不確定になります。ファイル内容は実行せず、先頭行を越えて走査せず、読み取りは既存のプローブ予算内で呼び出し側コンテキストを確認します。

`ReverseLookup` は端末が報告した全行を走査します（記録された tab/workspace に限定しません）。`expect`、`checks`、宣言的 `match`（エージェント絞り込み）を通過した行は候補となり、同一ルールでセッション ID を解決します。解決済み一致がちょうど 1 件なら結果、確定的な 0 件一致は `terminal.MatchError{Matches:0}`、複数の確定一致は件数付き `MatchError`、同じエージェントの未判定候補が 1 件でもあれば `terminal.IncompleteLookupError` を返します。後者は未完了の検索であり、呼び出し側は未知として扱い、一意の一致や欠落の証明として扱ってはいけません。

---

## 7. エラー分類

バックエンドの戻り値は `*terminal.CommandError` に分類されます：

1. **`KindExec`**：バイナリが存在しない、またはコンテキストタイムアウト等の起動失敗。
2. **`KindExit`**：非ゼロ終了コード。`Code` と `Stderr` を保持。
3. **レスポンス構文エラー**：`KindNotJSON`, `KindNotObject`, `KindMissingResult`, `KindInvalidResponse`。
4. **ペイン消失**：ペインが閉じている場合はエラーではなく客観的事実（`PaneFacts.Gone = true`）として扱われます。
5. **未対応の操作**：提供されていない機能の呼び出しは `terminal.ErrUnsupported` を返します。
6. **検索結果**：`terminal.MatchError`（完了した検索で 0 件または複数一致）と `terminal.IncompleteLookupError`（未判定候補があり検索未完了）は、欠落・曖昧・不確定を区別します。

---

## 8. 組み込み luvus ランチャー

埋め込みの [`luvus.json`](../internal/terminal/builtin/definitions/luvus.json) は、[luvus](https://github.com/RizRiyz/luvus) の pane から Kander を動かすための `luvus` ランチャーを提供します。POSIX 専用です。

- **前提条件**: `luvus` が `PATH` にあり、`LUVUS_ENV=1` で `LUVUS_PANE_ID` が空でないこと(どちらも luvus が pane 内で設定します)。`LUVUS_ENV=1` のとき `auto` は優先度 150 で luvus を選びます。`herdr-core` (250) と `herdr` (200) より下位、`tmux` (100) より上位です。
- **最低バージョン**: `pane split` が `--cwd` を受け付ける最初の luvus 正式版(上流 PR #480)。luvus 0.14.3 以前は対応していません。luvus server も同じ版で動いている必要があるため、更新後は server を再起動してください。
- **コンテナ**: `pane split <LUVUS_PANE_ID> --no-focus --cwd <cwd>` のあと、`pane move --new-tab`、カードのラベルで `pane name`、呼び出し元 pane への `pane focus` を実行します。コンテナは pane 自体なので、`WINDOW` は `luvus:<pane>:<pane>` です。
- **ディレクトリ検証**: 古い CLI は `--cwd` を黙って無視し、古い server は新しい CLI が送るディレクトリを無視します。どちらでも split は成功し、新しい pane は基点 pane のディレクトリで開きます。そのため `create_container` は `agent get` で新しい pane を読み戻し(ディレクトリが報告されるまで短くポーリング)、報告されたディレクトリが要求したもの、またはシンボリックリンクを解決した形と一致するときだけ受け入れます。一致しなければ新しい pane を閉じて更新を促すメッセージで失敗し、`start` はカードを `todo/` に戻し、agent は起動しません。
- **セッション ID**: luvus は自身の連携 hook で agent のセッションを報告します。agent ごとに一度 `luvus integration install <agent>` を実行すると、`pane_facts` と逆引きがセッション ID を得られます。Kander 独自のセッション hook はありません。
- **既知の制限**: 新しい pane を新しい tab へ移す間、呼び出し元 pane のフォーカスが一瞬外れます。luvus 連携 hook のない agent(cursor や pi など)はセッションを報告しません。liveness は記録された pane の agent と状態を確認できますが、`notify` の直接配信は使えず、pane のアドレスが変わった後の逆引きは未完了(`unknown`)のままで、`stopped` にはなりません。通常の shell pane は agent としてシェル名を報告します。tmux と luvus を入れ子にした場合、`auto` は上記の優先度に従います。
- グローバル share ディレクトリ（`~/.local/share/kander/terminals/luvus.json`）にある `luvus.json` という名前のユーザー定義は、この埋め込み定義を丸ごと置き換えます。組み込み定義を使うには、古い手書きのコピーを削除してください。

---

## 9. 組み込み `herdr-core` と `dsh` ランチャー

- **`herdr-core`**（[`herdr-core.json`](../internal/terminal/builtin/definitions/herdr-core.json)）：Herdr App のバックエンドである `hc` を駆動し、POSIX およびネイティブ Windows x64 に対応します。`HC_TERMINAL_ID` が非空の場合、`auto` の優先度は 250（`herdr` 200、`luvus` 150、`tmux` 100 より上位）です。`background: true` と `herdr-core-background-ready` フックを宣言しており（POSIX では解決した Unix ソケットへ直接接続し、Windows では `hc server status --json` を実行して停止中のコアを自動起動せずに判定）、コアが稼働中であればワーカーのハートビートが自動報告し、`ResolveBackground` は `tmux-session`（優先度 0）より `herdr-core`（優先度 250）を優先します。OSC 7501（Program Status Protocol）による状態報告に対応し、OSC 7501 を報告しない Agent も `kander.session` ラベルで識別して `unreported` 状態で実行できます。新規端末は `internal/terminal/herdrcore` の `place_container` フックによりタイトル付きタブとして space 末尾に配置されます（`HC_TERMINAL_ID` がある場合は呼び出し元の `herdr.space` を読み、`not_found` 時は `SnapshotCallerSpace` の `fallback_space`、または `origin_fallback` が `"true"` のときプロジェクト一意一致の space へフォールバック。`HC_TERMINAL_ID` が空の場合は `fallback_space` を優先し、なければ `terminal.list` のローカル稼働端末と `herdr-app` レイアウトの `folder` からプロジェクトに一意一致する space を解決します）。`deliver_text` ステップは `unset_env: ["HC_TERMINAL_ID"]` を宣言し、`/exit` などの送信テキストに `hc` が `<hc from="…">` タグを付けないようにします。一括観測の `agent_list` は `hc connect --json` で完全な一覧を取得し、任意の `ProcessInspector` により `get.foreground` を公開します。詳細は英語版 [Terminal backends](terminal-backend.md#9-the-built-in-herdr-core-launcher) を参照してください。
- **`dsh`**（[`dsh.json`](../internal/terminal/builtin/definitions/dsh.json)）：`kander-dsh` プラグインソケットを駆動します。明示的な `--launcher dsh` 指定時のみ使用され、`auto` には参加しません。詳細は [dsh launcher](dsh-launcher.md) を参照してください。
