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
| `internal/terminal/herdr` | herdr ソケット通信とペインフォーカス用のフック実装。どちらも `HERDR_SOCKET_PATH` から同じ制御チャネルに接続します。POSIX では unix socket、Windows では名前付きパイプ `\\.\pipe\` にそのパスを付けたものです。 |
| `internal/terminal/herdrcore` | `herdr-core` の `place_container` フック実装。呼び出し元の Herdr App space 末尾にタイトル付きの新規タブを配置します。 |
| `internal/terminal/direct` | コンテナを持たないバックエンド（`foreground`, `console`）。コンテナ系メソッドは `terminal.ErrUnsupported` を返却。 |
| `internal/terminal/terminaltest`| テスト用モックターミナル。 |

---

## 3. `WINDOW` アドレス規約

タスクカードは、関連付けられた端末のアドレスを `WINDOW` フィールドに以下の形式で保持します：

$$\text{WINDOW} = \langle\text{launcher}\rangle{:}\langle\text{opaque}\rangle$$

opaque（不透明部分）のエンコードおよびデコードは、対応するバックエンドのみが行います：

| ランチャー | 不透明部分の形式 | パース後の `Address` 構造 |
|---|---|---|
| `herdr-core` | `<terminal-id>` | `Container` = `Pane` = herdr-core 端末 ID（例: `t7`） |
| `herdr` | `<tab-id>:<pane-id>` | `Container` = タブ (`w0:...`), `Pane` = ペイン |
| `dsh` | `<pane-id>` | `Container` = `Pane` = dsh ペイン ID（`kander-dsh` プラグイン駆動、`auto` 対象外） |
| `luvus` | `<pane-id>:<pane-id>` | `Container` = `Pane` = luvus の pane id (`7`) |
| `tmux` | `<session-id>:<window-id>:<pane-id>` | `Session` = `$0`, `Container` = `@1`, `Pane` = `%1` |
| `tmux-session` | `<session-name>:<window-id>:<pane-id>` | `Session` = セッション名, `Container` = `@1`, `Pane` = `%1` |
| 宣言型ユーザー定義 | 定義スキーマの `address` フィールドをコロン連結 | 名前付きアドレスフィールドへマッピング |
| `foreground` / `console` | *(なし)* | 単体のランチャー名。パース不可 |

---

## 4. 機能フラグ（Capabilities）

バックエンドは `terminal.Capabilities` によりサポート機能を明示します：

| 機能フラグ | 説明 | herdr | luvus | tmux / tmux-session | foreground / console |
|---|---|:---:|:---:|:---:|:---:|
| `Container` | 隔離されたタブ/ウィンドウを生成可能 | 対応 | 対応 | 対応 | 非対応 |
| `Focus` | ウィンドウやペインを前面にフォーカス可能 | 対応 | 対応 | 対応 | 非対応 |
| `PaneMetadata` | ペインの環境変数やオプションを読み取り可能 | 非対応 | 非対応 | 対応 | 非対応 |
| `ForegroundProcess` | フォアグラウンドの PID/プロセス名を特定可能 | 非対応 | 非対応 | 対応 | 非対応 |
| `AgentIdentity` | Agent による自己申告IDの検証に対応 | 対応 | 対応 | 非対応 | 非対応 |
| `SessionReport` | ソケットを通じた双方向セッション報告に対応 | 対応 | 非対応 | 非対応 | 非対応 |
| `WaitOutput` | 画面出力のパターンマッチング待機に対応 | 対応 | 非対応 *(ポーリング)* | 非対応 *(ポーリング)* | 非対応 |
| `POSIXOnly` | POSIX 環境のみに限定 | 非対応 | 対応 | 対応 | 非対応 |
| `Detached` | 管理外の独立したバックグラウンドプロセス | 非対応 | 非対応 | 非対応 | console のみ |

---

## 5. 主な操作一覧

各操作は実行ファイルパスとランナーを内包した `terminal.Conn` を受け取ります：
- `ProbeRunner`：タイムアウト監視とプロセスツリー管理を提供。
- `SpawnRunner`：通常のプロセス起動を行い、コンテキストの期限のみを監視。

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

- **前提条件**: `luvus` が `PATH` にあり、`LUVUS_ENV=1` で `LUVUS_PANE_ID` が空でないこと(どちらも luvus が pane 内で設定します)。`LUVUS_ENV=1` のとき `auto` は優先度 150 で luvus を選びます。herdr(200)と tmux(100)の間です。
- **最低バージョン**: `pane split` が `--cwd` を受け付ける最初の luvus 正式版(上流 PR #480)。luvus 0.14.3 以前は対応していません。luvus server も同じ版で動いている必要があるため、更新後は server を再起動してください。
- **コンテナ**: `pane split <LUVUS_PANE_ID> --no-focus --cwd <cwd>` のあと、`pane move --new-tab`、カードのラベルで `pane name`、呼び出し元 pane への `pane focus` を実行します。コンテナは pane 自体なので、`WINDOW` は `luvus:<pane>:<pane>` です。
- **ディレクトリ検証**: 古い CLI は `--cwd` を黙って無視し、古い server は新しい CLI が送るディレクトリを無視します。どちらでも split は成功し、新しい pane は基点 pane のディレクトリで開きます。そのため `create_container` は `agent get` で新しい pane を読み戻し(ディレクトリが報告されるまで短くポーリング)、報告されたディレクトリが要求したもの、またはシンボリックリンクを解決した形と一致するときだけ受け入れます。一致しなければ新しい pane を閉じて更新を促すメッセージで失敗し、`start` はカードを `todo/` に戻し、agent は起動しません。
- **セッション ID**: luvus は自身の連携 hook で agent のセッションを報告します。agent ごとに一度 `luvus integration install <agent>` を実行すると、`pane_facts` と逆引きがセッション ID を得られます。Kander 独自のセッション hook はありません。
- **既知の制限**: 新しい pane を新しい tab へ移す間、呼び出し元 pane のフォーカスが一瞬外れます。luvus 連携 hook のない agent(cursor や pi など)はセッションを報告しません。liveness は記録された pane の agent と状態を確認できますが、`notify` の直接配信は使えず、pane のアドレスが変わった後の逆引きは未完了(`unknown`)のままで、`stopped` にはなりません。通常の shell pane は agent としてシェル名を報告します。tmux と luvus を入れ子にした場合、`auto` は上記の優先度に従います。
- グローバル share ディレクトリ（`~/.local/share/kander/terminals/luvus.json`）にある `luvus.json` という名前のユーザー定義は、この埋め込み定義を丸ごと置き換えます。組み込み定義を使うには、古い手書きのコピーを削除してください。

---

## 9. 組み込み `herdr-core` と `dsh` ランチャー

- **`herdr-core`**（[`herdr-core.json`](../internal/terminal/builtin/definitions/herdr-core.json)）：Herdr App のバックエンドである `hc` を駆動し、POSIX およびネイティブ Windows x64 に対応します。`HC_TERMINAL_ID` が非空の場合、`auto` の優先度は 250（`herdr` 200、`luvus` 150、`tmux` 100 より上位）です。OSC 7501（Program Status Protocol）による状態報告に対応し、OSC 7501 を報告しない Agent も `kander.session` ラベルで識別して `unreported` 状態で実行できます。新規端末は `internal/terminal/herdrcore` フックにより呼び出し元の Herdr App space 末尾にタイトル付きタブとして配置されます。詳細は英語版 [Terminal backends](terminal-backend.md#9-the-built-in-herdr-core-launcher) を参照してください。
- **`dsh`**（[`dsh.json`](../internal/terminal/builtin/definitions/dsh.json)）：`kander-dsh` プラグインソケットを駆動します。明示的な `--launcher dsh` 指定時のみ使用され、`auto` には参加しません。詳細は [dsh launcher](dsh-launcher.md) を参照してください。
