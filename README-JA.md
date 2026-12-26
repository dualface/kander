<div align="center">

<img src="docs/images/kander-icon.svg" alt="Kander logo" width="128">

# Kander

厳格なルール駆動型マルチ Agent 並行開発。独立レビューと品質ゲートを標準装備し、自動化された納品品質を徹底担保。

[English](README.md) | [简体中文](README-CN.md) | **日本語** | [한국어](README-KO.md)

</div>

[![Kander - 複数 AI Agent のカンバン調整](docs/star-please.png)](https://github.com/dualface/kander)

> **実際のエンジニアリングから誕生**  
> 2026 年 8 月から、[QuickTUI](https://quicktui.ai/) の開発に Kander を使っています。実際に起きたコードの競合、並行処理の競合、複雑な不具合への対応を通じて、Agent のスケジューリング、独立レビュー、クラッシュからの復旧を改善してきました。
>
> 2026 年 12 月 26 日時点で、1 台の Kander 2.0 サーバーが **17 プロジェクト、5,544 枚のタスクカード**を管理していました。QuickTUI のボードでは **3,235 枚**が完了しています。[プロジェクト別の数値と集計方法](docs/production-stats-ja.md)
>
> | 完了カードの累計 | 直近 7 日間に完了 | 直近 30 日間に完了 |
> | --- | --- | --- |
> | **5,373 枚**（96.9%） | **743 枚** | **2,031 枚** |
>
> 2026 年 10 月 29 日までの v1 の集計では、5 プロジェクトで完了カード **2,477 枚**と独立レビュー **2,865 回**を分析しました。レビューバッチの **51%** に要対応の指摘がありました。[過去のレビューとモデルの集計](docs/production-stats-ja.md)
>
> 詳細レポート：[Kander 本番運用の振り返り](docs/KANDER_PRODUCTION_RETROSPECTIVE_JA.md) ｜ [本番運用の詳細レポート](docs/KANDER_PRODUCTION_RETROSPECTIVE_FULL_JA.md)

![Kander ワークフロー](docs/workflow-ja.svg)

### 主な機能

- **独立レビューゲート・統合レビュー・自己レビュー**：実装とレビューを物理分離。個別（`PMQA` / `Security`）、初回統合レビュー（`combined`）、実行 Agent による自己レビュー（`self`）に対応し、PMQA が仕様不整合やステートマシン欠陥、誤ったテスト通過（false-green）を阻止。
- **4 段階難易度ルーティングとコンフリクト検知**：3 軸評価（`DIFFICULTY` / `RISK` / `SCALE`）に基づく 4 段階の実行ルーティングと Git ブランチ重複の静的解析で安全な並行実行を実現。
- **端末・ワークスペース分離とローカル Web UI**：Git Worktree と `herdr-core` / `herdr` / `luvus` / `tmux` / `dsh` による並行分離に加え、ターミナルカンバン（`kander`）とローカルブラウザ UI（`kander web`）の両方を提供。
- **拡張可能なプラグイン・イベント基盤**：宣言的 Schema v2 Agent プラグインとラッパースクリプト（`kander agent`）、永続 Protocol 19 SQLite イベントログ（`kander event`）、サーバー/ワーカー両対応の Webhook・Exec CLI フック（`kander hook`）、CLI の `--json` / `-` `stdin` / `--schema` および HTTP `/api/v1` JSON API を完備。
- **SQLite 分散サーバーと設定不要の GitHub 連携**：`kander server`（`project.sqlite` + `events.sqlite`）と `kander worker` が複数ホストの実行を調停し、ローカル `gh` 認証で Issue の閲覧・取り込み・進捗同期に対応。

## 1. クイックスタート

実行には Git と、組み込み Agent（`Codex`、`Claude`、`Grok`、`Cursor`、`Pi`、`Devin`、`OpenCode`、`Kimi`、`Droid`、`Antigravity (agy)`）またはカスタム Schema v2 Agent プラグインのうち少なくとも 1 つが必要です。

**macOS** — Homebrew でインストールします（プレリリースは `kander-beta`）：

```sh
brew install dualface/tap/kander
# プレリリースを使う場合:
# brew install dualface/tap/kander-beta

kander
```

**Linux** — バイナリを直接ダウンロードします：

```sh
ARCH=$(uname -m); [ "$ARCH" = x86_64 ] && ARCH=amd64; [ "$ARCH" = aarch64 ] && ARCH=arm64
curl -fsSL "https://github.com/dualface/kander/releases/latest/download/kander-linux-${ARCH}.tar.gz" | tar xz

./kander
```

**Windows** — WinGet（`winget install Dualface.Kander`、プレリリースは `Dualface.Kander.Beta`）でインストールするか、[Releases](https://github.com/dualface/kander/releases) から `kander-windows-amd64.zip` または `kander-windows-arm64.zip` をダウンロードし、展開して `kander.exe` を実行してください。

初回起動時にまだインストールされていなければ対話ウィザードが始まります。インストールが完了すればすぐに使えます。Kander 1.x からアップグレードした場合、未取り込みの `kanban/` を検出するとワンキー取り込みダイアログまたはアップグレードウィザードが開き、設定移行・プロジェクト取り込みとバインドを行えます（いつでも `kander migrate` で再実行可能）。詳細は [Kander 2.0 の新機能](docs/whats-new-2.0-ja.md) と [Kander 1.x から 2.0 へのアップグレードガイド](docs/upgrade-v1-to-v2-ja.md) を参照してください。

4 ステップで始められます:

1. Agent セッションを新規に開き、そこで要件やタスクを議論し、目標と受け入れ条件を明確にします。Agent の Plan モードの利用を推奨します。
2. タスクが確定すると、Agent（Kander ルール導入後）がカンバンフローでタスクを起動するか確認します。承認するとタスクが自動作成・起動されます。
3. 要件が複数ある場合は、要件ごとにステップ 1-2 を繰り返し、継続的にタスクを手配・起動します。
4. コマンドラインインターフェースでタスクの状態を確認します:

```sh
kander
```

![ターミナルカンバン](docs/kanban-screenshot-01.png)

> 上図のカンバンの内容は私の実プロジェクト [https://quicktui.ai](https://quicktui.ai/) のものです。QuickTUI はコンピュータ上のさまざまな Agent をリモート操作するツールで、iOS/Android/macOS/Linux/Windows に対応し、無料で使えます。

### ターミナルカンバンのショートカット

| キー              | 説明                                                     |
| ----------------- | -------------------------------------------------------- |
| `Enter`           | タスク詳細の表示（Vim スタイルの移動に対応）                   |
| `m`               | タスク操作メニュー（開始、移動、アーカイブ）                   |
| `p`               | プロジェクト横断の進行中タスク一覧（`Enter` で切り替え）       |
| `g`               | GitHub Issues オーバーレイ（閲覧・ワンクリック取り込み）       |
| `c`               | 独立した Chat セッション起動（タスク化前の簡易相談）           |
| `o`               | 設定・ワークフロー画面を開く                                   |
| `y`               | 選択中カードのタスク ID をコピー                               |
| `/`               | タスクカードのフィルタ・検索                                   |
| `r`               | カンバンデータの最新化                                         |
| `w` / `u` / `?`   | 2.0 の新機能（`w`）、アップグレード手順（`u`）、ヘルプ（`?`）  |

さらに詳しく: [Kander 2.0 の新機能](docs/whats-new-2.0-ja.md) | [Kander 2.0 入門](docs/getting-started-ja.md) | [タスクを効率的に進める方法](docs/how-to-advance-tasks-efficiently-ja.md) ([PDF スライド](docs/how-to-advance-tasks-efficiently-ja.pdf)) を参照してください。

## 2. 主なコマンド

- `kander`：対話型ターミナルカンバンを開く。
- `kander web [--listen ADDR] [--allow-host NAME]... [--no-open]`：ローカル Web UI（ボード、プロジェクト横断 `Projects` / `In flight` ビュー、GitHub Issues、設定、ワークフロー、Doctor、Agents、Hooks 管理）を起動。既定ではループバックのみで待ち受け、`--listen` で信頼できる LAN・Tailscale・VPN ネットワークに公開し、`--allow-host` で許可するホスト名を追加できます。通信は平文の HTTP のため、公開サーバーでは使用しないでください。
- `kander doctor`：環境依存、Agent・Hook 定義、ランチャー、サービス、ルール設定の診断と修復。
- `kander migrate [--guide] [--scan <dir>] [--from <project-dir>]`：Kander 1.x → 2.0 の対話型アップグレードウィザードを実行・再実行（設定移行サマリー、旧 `kanban/` プロジェクトの一括スキャン取り込みとバインド、2.0 利用ガイドの表示。`--guide` は利用ガイドを直接出力し `--json` にも対応）。
- `kander project <list|show|rename|rebind|policy>`：サーバー上のプロジェクト一覧・詳細確認（オフライン `list --data <DIR>` を含む）、名称変更、リポジトリ再バインド、プロジェクトポリシー管理。
- `kander agent <list|show|check|migrate>`：組み込みおよびグローバルの Schema v2 Agent 定義の一覧表示、正規 JSON の出力（`show [--builtin] <name>`）、検証と任意の検出プローブ（`check [--probe-discovery] <name>`）、旧 `config.json` 設定の移行（`migrate`）。
- `kander hook <list|show|check|test|deliveries|retry|replay|reload>`：`kander server` / `kander worker` のイベント駆動 Webhook・Exec CLI フックを管理し、配信履歴の確認、テスト実行（`test --event-file -` / `--schema` 対応）、過去イベントの再送を行う。
- `kander event <list|tail>`：Protocol 19 の過去イベント検索（`list`）およびライブイベントのテキスト／NDJSON ストリーミング（`tail`）を、プロジェクト登録やサービス自動起動なしで読み取り専用実行。
- `kander server <start|stop|restart|status|import|export|maintain|retirement|gc>`：分散 SQLite ボードサーバー（`project.sqlite` / `events.sqlite`）の運用、v1 取り込み、読み取り専用エクスポート、廃止封存の確認、オフライン保守。
- **自動化とスクリプト連携**：単体 `kander`、`web`、`worker`、`service run`、および `--guide` なしの対話型 `kander migrate` を除く全コマンドがグローバル `--json` 出力に対応。22 箇所の単一ファイル入力すべてで `-` による有界 `stdin` をサポートし、16 個の JSON 入力コマンドすべてがプロジェクト未バインドで使える `--schema` 自己記述を提供。

## 3. GitHub 連携

プロジェクトを GitHub リポジトリに紐づけるには [GitHub CLI](https://cli.github.com/)（`gh`）が必要です。Kander はトークンを要求・読み取り・保存せず、`gh` が管理する認証情報をそのまま利用します。

端末ボードで `g` を押すと、GitHub Issue の一覧がオーバーレイで開きます。

## 4. よくある質問 (FAQ)

#### Q: タスクカードを別の Agent に引き継ぐにはどうすればよいですか？

**A:** 現在そのタスクカードを処理している Agent を停止し、新しい Agent を起動して「タスクカード `TASK-ID` を引き継いで進めてください」と指示します（`TASK-ID` を実際のタスク ID に置き換えてください）。ターミナルカンバンでカードを選択して `y` キーを押すと、タスク ID をコピーできます。

#### Q: 共有ワークツリー上で複数のタスクカードを連続して引き継ぐにはどうすればよいですか？

**A:** 先行カードの `spec.md` に `HANDOFF_TO` で後続カード ID を指定し、`kander start plan` で計画を確認したうえで `kander start authorize` により明示的に認可します。進行確認・復旧・最終レポート参照は `kander start status` / `kander start recover` / `kander start report` を使用します（詳細は [線形共有ワークツリー引き継ぎ契約](docs/handoff-contract.md) を参照）。

#### Q: 未完了タスクの進捗状況を確認するにはどうすればよいですか？

**A:** Kander ルールを読み込んだ Agent を起動し、「未完了のタスクカードの現在の状態はどうなっていますか？」と直接尋ねてください。

## 5. 応用ドキュメント

- [Kander 2.0 の新機能](docs/whats-new-2.0-ja.md)
- [Kander 2.0 入門](docs/getting-started-ja.md)
- [Kander 1.x から 2.0 へのアップグレードガイド](docs/upgrade-v1-to-v2-ja.md)
- [開発者 1 人と 6 つのエージェント](docs/one-developer-six-agents-ja.md)
- [モデルの振り分け](docs/multi-model-routing-ja.md)
- [ローカル Web UI（`kander web`）](docs/web-ui.md)
- [Agent 定義とプラグイン](docs/agent-definitions.md)
- [イベント駆動フックとイベントストリーム（`kander hook` / `kander event`）](docs/event-hooks.md)
- [構造化 JSON 出力・`stdin`・`--schema`](docs/json-output.md)
- [分散サーバーと HTTP `/api/v1`](docs/distributed-server.md)
- [レビュー機構と完了ゲート](docs/review-disposition-ja.md)
- [カードトランザクションと障害復旧](docs/card-transactions-ja.md)
- [ターミナルバックエンドとコンテナ定義](docs/terminal-backend-ja.md)
- [線形共有ワークツリー引き継ぎ契約](docs/handoff-contract.md)
- [タスクグループとオーケストレーションの廃止手順](docs/group-retirement.md)
- [GitHub Issue 取り込みと結果プロトコル](docs/github-issue-import-ja.md)

## 6. ライセンス

本プロジェクトは MIT License を使用しています。[LICENSE](LICENSE) を参照してください。

## 7. 変更履歴

リリースノートは [CHANGELOG.md](CHANGELOG.md) を参照してください。

## 8. 作者のその他のプロジェクト

作者 [dualface](https://dualface.dev/) のその他のプロジェクトもぜひお試しください：

- [Ullage](https://github.com/dualface/ullage-cli)：Claude、ChatGPT、Grok、Cursor などのサブスクリプション使用量を確認するローカルデーモン + CLI。
- [ste-zh](https://github.com/dualface/ste-zh)：ASD-STE100 の原則に沿って Agent に中国語で結果を報告させるスキル。結論を先に、状態語を固定し、検証の有無を明記。
- [ask-user-question](https://github.com/dualface/ask-user-question)：ユーザーに判断を求めるときに構造化質問ツールを使わせるスキル。ツールが使えない場合は固定の番号形式で選択肢を示す。
- [QuickTUI](https://quicktui.ai/)：あらゆるコーディング Agent のための、スマホ上の完全なターミナル。セルフホストで直接接続。1 台のホストまで無料。
