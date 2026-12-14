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
> 2026 年 12 月 14 日時点で、1 台の Kander v2 サーバーが **9 プロジェクト、4,377 枚のタスクカード**を管理していました。QuickTUI のボードでは **2,877 枚**が完了しています。[プロジェクト別の数値と集計方法](docs/production-stats-ja.md)
>
> | 完了カードの累計 | 直近 7 日間に完了 | 直近 30 日間に完了 |
> | --- | --- | --- |
> | **4,222 枚**（96.5%） | **262 枚** | **1,387 枚** |
>
> 2026 年 10 月 29 日までの v1 の集計では、5 プロジェクトで完了カード **2,477 枚**と独立レビュー **2,865 回**を分析しました。レビューバッチの **51%** に要対応の指摘がありました。[過去のレビューとモデルの集計](docs/production-stats-ja.md)
>
> 詳細レポート：[Kander 本番運用の振り返り](docs/KANDER_PRODUCTION_RETROSPECTIVE_JA.md) ｜ [本番運用の詳細レポート](docs/KANDER_PRODUCTION_RETROSPECTIVE_FULL_JA.md)

![Kander ワークフロー](docs/workflow-ja.svg)

### 主な機能

- **2 段階の独立レビューゲート**：実装とレビューを物理分離。PMQA が潜在的な仕様不整合やステートマシン欠陥を検知し、誤ったテスト通過（false-green）を阻止。
- **コンフリクト検知スケジューリング**：Git ブランチの重複や変更ファイル境界を静的解析し、書き込み衝突のない安全な並行実行を実現。
- **端末とワークスペースの完全分離**：Git Worktree と tmux/herdr コンテナを活用し、複数 Agent の完全並行実行を分離。
- **設定不要の GitHub 連携**：ローカルの `gh` 認証情報をそのまま利用。ボード内から Issue 閲覧、タスクカードへのワンクリック取り込み、進捗同期が可能。

## 1. クイックスタート

実行には Git と、Codex、Claude、Grok、Cursor、Pi のうち少なくとも 1 つが必要です。

**macOS** — Homebrew でインストールします：

```sh
brew install dualface/tap/kander

kander
```

**Linux** — バイナリを直接ダウンロードします：

```sh
ARCH=$(uname -m); [ "$ARCH" = x86_64 ] && ARCH=amd64; [ "$ARCH" = aarch64 ] && ARCH=arm64
curl -fsSL "https://github.com/dualface/kander/releases/latest/download/kander-linux-${ARCH}.tar.gz" | tar xz

./kander
```

**Windows** — [Releases](https://github.com/dualface/kander/releases) から `kander-windows-amd64.zip` をダウンロードし、展開して `kander.exe` を実行してください。

初回起動時にまだインストールされていなければ対話ウィザードが始まります。インストールが完了すればすぐに使えます。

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
| `Space` / `Enter` | タスク詳細の表示（Vim スタイルの移動に対応）             |
| `m`               | タスク操作メニュー（開始、移動、アーカイブ）             |
| `g`               | GitHub Issues オーバーレイ（閲覧・ワンクリック取り込み） |
| `c`               | 独立した Chat セッション起動（タスク化前の簡易相談）     |
| `y`               | 選択中カードのタスク ID をコピー                         |
| `/`               | タスクカードのフィルタ・検索                             |
| `r`               | カンバンデータの最新化                                   |

さらに詳しく: [タスクを効率的に進める方法](docs/how-to-advance-tasks-efficiently-ja.md) ([PDF スライド](docs/how-to-advance-tasks-efficiently-ja.pdf)) を参照してください。

## 2. 主なコマンド

- `kander`：対話型ターミナルカンバンを開く。
- `kander doctor`：環境依存、Agent の利用可否、ランチャー、ルール設定の診断と修復。
- `kander agent <list|show|check>`：組み込みおよびグローバルの Agent 定義の一覧表示、Schema v2 定義のエクスポート（`show [--builtin] <name>`）、定義の検証および任意の読み取り専用検出プローブ（`check [--probe-discovery] <name>`）。

## 3. GitHub 連携

プロジェクトを GitHub リポジトリに紐づけるには [GitHub CLI](https://cli.github.com/)（`gh`）が必要です。Kander はトークンを要求・読み取り・保存せず、`gh` が管理する認証情報をそのまま利用します。

端末ボードで `g` を押すと、GitHub Issue の一覧がオーバーレイで開きます。

## 4. よくある質問 (FAQ)

#### Q: タスクカードを別の Agent に引き継ぐにはどうすればよいですか？

**A:** 現在そのタスクカードを処理している Agent を停止し、新しい Agent を起動して「タスクカード `TASK-ID` を引き継いで進めてください」と指示します（`TASK-ID` を実際のタスク ID に置き換えてください）。ターミナルカンバンでカードを選択して `y` キーを押すと、タスク ID をコピーできます。

#### Q: Agent にタスクグループ全体を引き継がせるにはどうすればよいですか？

**A:** タスクカード ID をコピーし、Agent を起動して「タスクカード `TASK-ID` が属するタスクグループの進行役（主控）として引き継ぎ、進めてください」と指示します。

#### Q: 未完了タスクの進捗状況を確認するにはどうすればよいですか？

**A:** Kander ルールを読み込んだ Agent を起動し、「未完了のタスクカードの現在の状態はどうなっていますか？」と直接尋ねてください。

## 5. 応用ドキュメント

- [Kander v2 入門](docs/getting-started-ja.md)
- [開発者 1 人と 6 つのエージェント](docs/one-developer-six-agents-ja.md)
- [モデルの振り分け](docs/multi-model-routing-ja.md)
- [レビュー機構と完了ゲート](docs/review-disposition-ja.md)
- [カードトランザクションと障害復旧](docs/card-transactions-ja.md)
- [ターミナルバックエンドとコンテナ定義](docs/terminal-backend-ja.md)
- [Agent 定義とプラグイン](docs/agent-definitions.md)
- [タスク永続化ディスパッチプロトコル](docs/durable-dispatch-ja.md)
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
