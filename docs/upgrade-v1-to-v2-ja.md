# Kander 1.x から 2.0 へのアップグレードガイド

[English](upgrade-v1-to-v2.md) | [简体中文](upgrade-v1-to-v2-cn.md) | 日本語

このガイドでは、Kander 1.x ユーザーが Kander 2.0 へ移行するための手順（バイナリの更新、初回起動ウィザードによる設定移行・旧 `kanban/` ボードのインポート・バインド、`kander migrate` による再実行、v2 の主な変更点、トラブルシューティング）を説明します。

## アップグレード前の準備

1. **実行中の v1 エージェントを停止**：インポート中にローカルの `kanban/` へ書き込みが発生しないよう、移行対象リポジトリの v1 エージェントを先に停止してください。
2. **1 台につきグローバル `kander` は 1 つ**：v2 をインストールするとグローバルパスの 1.x バイナリが置き換わります。Kander は新バージョンの通知のみを行い（v2 TUI のステータスバーに通知が出たら `u` キーで手順を表示・コピー）、自身のバイナリを自動置換しません。
   - **Homebrew**：1.x を Homebrew で入れた場合は `brew update && brew trust dualface/tap && brew upgrade dualface/tap/kander && hash -r` を実行します（プレリリース版 `kander-beta` を入れる場合は `PATH` 重複を避けるため先に旧 Formula をアンインストールしてください）。
   - **リリースアーカイブから直接導入**：macOS / Linux では Homebrew への移行（`brew update && brew trust dualface/tap && kander uninstall --yes && rm ~/.local/bin/kander && hash -r && brew install dualface/tap/kander`、旧バイナリが別の場所にある場合は `~/.local/bin/kander` を実際のパスに置き換えてください）を強く推奨します。手動導入する場合はアーカイブと `checksums.txt` を検証して `./kander install` を実行します。Windows では対象アーキテクチャの `kander-windows-<arch>.zip` と `checksums.txt` を取得し、SHA-256 を検証・展開してから `kander.exe install` を実行します。
   - プラットフォーム別の詳細は [インストールと権限境界](install-and-permissions.md#upgrades) を参照してください。
3. **元の `kanban/` ディレクトリは自動削除されません**：Kander v2 はスナップショットを `kander server`（`project.sqlite`）へ取り込み、元の `kanban/` はローカルバックアップとしてそのまま残します。

## アップグレード後の初回起動（TUI ワンキーインポートまたは自動ガイド）

Kander 1.x から 2.0 へアップグレード（例：`brew upgrade`）したあと、未インポートの 1.x `kanban/` ボードがあるプロジェクトディレクトリで素の `kander` を実行すると、複数ページのインストールウィザード・移行ウィザード・診断確認を省略し、TUI で直接インポート確認ダイアログを開きます：

- **`y`**：必要な基本インストール手順・ローカルサーバー起動・バックグラウンドサービス登録・1.x ボードのインポート・プロジェクトバインドを自動実行します。完了ダイアログには取り込み件数、設定バックアップパス（ある場合）、開始ブランチへコミットするルールファイル、アクティブカードの `kander resume --base <SHA>` 引き継ぎコマンド、インストール失敗項目が表示され、閉じると取り込んだボードがそのまま開きます。
- **`n`** または **`Esc`**：今回はインポートをスキップします（未バインドの場合は終了コード `0` で終了して `kander migrate --from <dir>` を出力、バインド済みの場合はボードへ入り次回再表示）。
- **`x`**：`host.json` に非表示記録を書き込み、このボードでは今後表示しません。
- **`o`**（初回 1.x アップグレードまたは `v1_migration_pending` が有効なときのみ表示）：確認ダイアログを閉じて既存の対話型インストール／3 ステップ移行ウィザードへ進みます（リモートサーバー選択などに利用できます）。

取り込み完了後（またはバインド済みサーバーボードに `kanban/` のカード ID が既に含まれている場合）は、次回以降の `kander` 起動で直接ボードが開き確認ダイアログは表示されません。ワンキーインポート中にインストール項目が失敗した場合は次回起動時にインストールウィザードへ入りますがインポート確認は再表示されず、インストール成功後にインポートが失敗した場合は次回起動時に直接確認ダイアログへ戻ります。

`kander install` を実行した場合や、未インポートの 1.x ボードがないディレクトリで初めて素の `kander` を起動し v2 のインストール記録がまだなく v1 の痕跡（`server` セクションのないグローバル `config.json`、旧 `~/.agents/` 直下のルール、グローバルエージェント設定への注入、廃止された `.kander/` プロジェクトインストール）がある場合は、既存の対話型アップグレードフローへ入ります：

1. **基本インストールとサービスセットアップ**：UI 言語、サーバーモード（ローカルで `kander server` を動かすか既存サーバーに接続するか）、常駐サービス（`server` / `worker`）を確認します。初回 v1 アップグレード時、`doctor` はグローバル `config.json` の修復（バックアップ作成付き）と旧グローバル注入の整理を行い、リポジトリ内 `.kander/` の整理は移行ウィザードでのユーザー選択まで保留します。
2. **3 ステップの v1 → v2 移行ウィザードへ自動遷移**（単独コマンド `kander migrate` と共通）：
   - **ステップ 1/3 · 設定の移行**：保持された設定、自動移行された実行ティア、削除された廃止キー、実際のバックアップ先を表示します。`config.json` に旧 Schema v1 のインライン `agents.<name>` 定義がある場合は「Schema v2 ファイルへ移行して旧キー削除 / ファイル生成のみ / スキップ」を提示し、サーバー管理の **Project Policy** とローカル設定の境界を説明します。
   - **ステップ 2/3 · 旧 v1 プロジェクトのインポート**：カレントディレクトリの未バインドな v1 `kanban/` を自動検出し、親ディレクトリのスキャン（最大 2 階層、シンボリックリンク除外、複数選択）やパス手動入力を繰り返せます。
   - **ステップ 3/3 · Kander v2 利用ガイド**：現在の UI 言語で v2 の変更点、主要コマンド、ドキュメントへの案内を表示します。
3. **完了記録と中断からの復帰**：
   - ウィザード完了時または初回起動での明示的なキャンセル時に `host.json` へ `v1_migration_guided_at` を記録し、次回以降の重複表示を防ぎます。
   - 素の `kander` や `kander install` より先に `kander list` などの通常サブコマンドを実行した場合でも、自動バージョン更新が 1.x `config.json` を書き換える前に `v1_migration_pending`、書き換え前サマリー、元の 1.x バックアップパスを `host.json` に記録するため、ウィザードのステップ 1 では元の 1.x バックアップと変換・削除されたキーが表示されます。
   - 途中で端末を閉じるなどで中断された場合（バージョン更新で設定を書き換えた直後に中断された場合を含む）も、`v1_migration_pending` と同じ元バックアップパスおよび修復前サマリーを保持し、次回の `kander` / `kander install` 起動時に再開します。
   - カレントディレクトリが v2 プロジェクトにバインド済みならそのままボードを開き、未バインドならインポート済みプロジェクトの `cd <path> && kander` コマンド（または次の手順）を表示して終了コード `0` で正常終了します。

## いつでも再実行できる `kander migrate`

プロジェクトにバインドされていないディレクトリからでも、いつでも `kander migrate` を実行して追加プロジェクトの移行やガイド再確認ができます。

```text
# 3 ステップの対話型 v1 -> v2 移行ウィザードを実行
kander migrate

# 非対話で v1 -> v2 利用ガイドを表示
kander migrate --guide

# 利用ガイドを構造化 JSON（{title, sections}）で出力
kander migrate --guide --json

# 親ディレクトリ配下（最大 2 階層）の v1 プロジェクトをスキャンして複数選択移行
kander migrate --scan ~/works

# 指定した 1 つの旧 v1 プロジェクトディレクトリをインポート＆バインド
kander migrate --from ~/works/demo-app
```

> 注：`--guide` なしで `kander migrate --json` を実行すると、副作用を起こさず `interactive_required`（終了コード `2`）で拒否されます。詳細は [構造化 JSON 出力](json-output.md) および `rules/snippets/commands/migrate.md` を参照してください。

## 設定移行リファレンス

| カテゴリ | v1 の扱い | v2 の扱い | ユーザー操作 |
| --- | --- | --- | --- |
| 個人設定（`language`、`launcher`、`tui.*`、`agents.<name>.config_dir`、`agents.claude.executor_code_mode`；ローカル `agent_language` のフォールバック） | グローバル `config.json` | グローバル `config.json` にそのまま保持（Project Policy 未設定時はローカルの `agent_language` がフォールバック兼初期値として使われる） | 不要。 |
| 実行ティア（`kanban_agents.large`/`small`、`models.kanban.<agent>.large_*`/`small_*`） | 2 段階（`large` / `small`） | 4 段階（`routine` / `standard` / `hard` / `frontier`） | 修復時に自動変換（`large` → `hard`/`frontier`、`small` → `routine`/`standard`）。元ファイルは `config.json.bak.<timestamp>` へバックアップ。 |
| 廃止キー（`install_rules`、`rules`、`agents.<name>.install_rules`） | グローバルルール注入制御 | 廃止（プロジェクト単位の `kander init` へ移行） | 修復時に自動削除（元ファイルはバックアップ済み）。 |
| `config.json` 内インラインカスタム Agent（`agents.<name>.dialect`、`path`、`args` 等） | インライン Schema v1 形式 | `~/.local/share/kander/agents/<name>.json` の Schema v2 ファイル | `kander migrate` ステップ 1 で移行するか、後で `kander agent migrate` を実行。詳細は [Agent 定義](agent-definitions.md)。 |
| ホストローカルのレビュー設定（`review_mode`、`reviewers`、`combined_review`） | ローカル設定 / overlay | ホストごとのグローバル `config.json` / overlay に保持（Project Policy の対象外） | 不要（ホストごとにローカル保持）。 |
| チーム／プロジェクト共通ポリシー（`git.branch_mode`、`review_stages`、`agent_language`、`issue.result_on_done`） | ローカル設定 / overlay | サーバー上の **Project Policy**（`kander project policy show\|set`） | 各プロジェクトのバインド時にローカルの有効設定から自動初期化可能（または `kander project policy init`）。詳細は [Project Policy](project-policy.md)。 |
| グローバル Agent ルール注入（`~/.claude/CLAUDE.md`、`~/.codex/AGENTS.md`、`~/.cursor/rules/kander.mdc`、`~/.agents/*.md`、pi 拡張、`kander-leader` skill） | v1 がグローバルへ書き込み | `kander install` / `kander doctor` が自動整理。v2 は Agent のグローバル設定を変更しない | 各リポジトリで `kander init` を実行し `AGENTS.md`/`CLAUDE.md` をコミット。 |
| 廃止されたプロジェクト単位の `.kander/` | `.kander/bin/`、`.kander/rules/`、`.kander/config.json`、`.kander/share/terminals/` | グローバルインストールのみ | `kander migrate` で整理を選択すると許可された `.kander/config.json` の設定を `.kander-config.json` へ移行し、`.kander/share/terminals/*.json` を `~/.local/share/kander/terminals/` へ上書きせずコピー（リポジトリ内の `.kander/bin/kander` は一切実行しません）。 |

## 旧 v1 プロジェクトのインポート

### 方法 A：`kander migrate` による対話型インポート（推奨）

1. 移行対象プロジェクトを選択（カレントディレクトリ、親ディレクトリ 2 階層スキャン複数選択、またはパス手動入力。シンボリックリンクを含むパスは実パスへ解決し、`kanban/` 自体がシンボリックリンクの場合は拒否します）。カレントディレクトリをインポートする際は、推論されたプランの確認ページ（「この内容でインポート」「オプションを変更」「スキップ」）が最初に表示されます。
2. プロジェクト名（`^[A-Za-z][A-Za-z0-9_-]{0,127}$`）とバインド方式を確認：
   - **`origin` バインド**（安全な `origin` を持つ Git リポジトリで推奨）：マルチホスト運用に対応。
   - **ローカル専用バインド（`--local`）**：単一ホスト運用や複数 URL／認証情報付き `origin` のリポジトリ向け。
3. 旧 `.kander/` がある場合は整理や `.kander/share/terminals/*.json` のコピーを選択。
4. サーバーの **Project Policy** を自動初期化するかどうかを選択。
5. 対象サーバー（カスタム `--data` を含むローカル稼働サーバーまたはリモートサーバー）へボードを取り込み、チェックアウトをバインド（`.kander-config.json` 書き込み、`host.json` 登録、`AGENTS.md`/`CLAUDE.md` 参照追記）します。ローカルサーバーモードでサービスマネージャーが利用できない（またはローカルサーバーが未起動）かつ `HostInstallPolicy` でサーバーが無効化されていない場合、ウィザードは選択済みのリッスンアドレスで `kander server` を自動起動してからインポートします。
6. **未完了の旧タスクグループの変換**：取り込んだ v1 ボードに未完了タスクグループ（`unfinished_task_groups`）が含まれる場合、`kander migrate` は `kander server import` と同じ案内および Agent に貼り付け可能な変換プロンプト（`rules/snippets/legacy-group-conversion.md`）を出力します（インポートや通常カードはブロックせず、バインド失敗時にも出力されます）。
7. **表示されたルール限定 Git コマンドでルールファイルを開始ブランチへコミット**（タスクは `git.branch_mode` に従い `develop` または `main` から開始されるため、そのブランチにコミットする必要があります。事前にステージ済みだった他の変更は巻き込みません）：

```text
cd /path/to/your-repo
git add -- AGENTS.md && git commit --only -m "chore: add Kander v2 project rules reference" -- AGENTS.md && git push
```

*（ローカル専用バインドの場合は `&& git push` 不要です。）*

8. **確認後に旧 `kanban/` を整理**：`kander` または `kander list` でカードが取り込まれていることを確認したうえで、ローカルに残された `kanban/` を手動でアーカイブ・削除してください。

### 方法 B：手動 CLI インポート（スクリプト／リモートアップロード向け）

```text
# 1. v1 ボードを kander server へインポート
cd /path/to/your-repo
kander server import --project demo-app --from /path/to/your-repo/kanban --git-remote https://github.com/org/demo-app.git

# 2. チェックアウトをバインドし、ルール参照と Project Policy を初期化
kander init --project demo-app
kander project policy init

# 3. ルールファイルを開始ブランチ（main-develop では develop、main-only では main）へコミット（タスク worktree が v2 ルールを読み込むために必須）
git add -- AGENTS.md && git commit --only -m "chore: add Kander v2 project rules reference" -- AGENTS.md && git push
```

オフラインインポート、`--data`、`--skip-conflicts`、リモートアップロードの詳細は [分散サーバー](distributed-server.md) を参照してください。

## Kander v2 の主な変更点とよく使うコマンド

- **クライアント-サーバー + Worker 構成**：ボードはローカルの `kanban/` ではなく `kander server`（プロジェクト別 SQLite WAL DB）に保存され、常駐 `kander worker` がリース更新・ホストハートビート・リモート開始指示を処理します。
- **プロジェクトごとの明示的有効化**：`~/.claude` や `~/.codex` を自動変更せず、各リポジトリで `kander init --project <name>` を実行し `AGENTS.md`/`CLAUDE.md` をコミットします。
- **全プロジェクト概要 & Web UI**：TUI の `p` キーで複数プロジェクトを横断確認でき、`kander web` でブラウザボード、`kander host list` で接続ホスト一覧を確認できます。
- **v1 で進行中だったカード（`working/` / `review/`）**：generation `0` として取り込まれます。新しい v2 セッションで引き継ぐには、共通リモート上で利用可能な完全なコミット SHA を `--base <SHA>` に指定して次を実行してください：

```text
kander resume --agent <agent> --base <SHA> --decision "user: take over v1 card" --message "Continue work" <task-id>
```

### 日常コマンド一覧

| コマンド | 用途 |
| --- | --- |
| `kander` | ターミナルカンバンを開く（`p` キーで全プロジェクト概要） |
| `kander web` | ブラウザの Web UI ボードを開く |
| `kander init --project <name> [--local]` | チェックアウトを v2 にバインドし `AGENTS.md`/`CLAUDE.md` を更新 |
| `kander migrate [--guide] [--scan <dir>] [--from <dir>]` | 追加プロジェクトの移行またはガイドの再表示 |
| `kander project policy show \| set \| init` | サーバー上の Project Policy を確認・更新 |
| `kander doctor` | インストール状態・ルール・サービス・利用可能 Agent を診断 |
| `kander service status` | 常駐 `server` / `worker` サービスの状態確認 |
| `kander host list` | オンラインホストと登録済みチェックアウトの確認 |

v2 の基本操作を一通り学ぶには [入門ガイド（日本語）](getting-started-ja.md) を参照してください。

## トラブルシューティングとロールバック

- **`board_rejected`（カード競合または検証エラー）**：
  - 既存の非空プロジェクトへ統合する場合、`kander migrate` は `--skip-conflicts` での再試行を提案し、追加件数とスキップされたカード ID を表示します。
  - ソースカードの構造エラーがある場合は `kanban/` 配下を修正したうえで、表示された `kander server import ...` または `kander migrate --from <project-dir>` を再実行してください。
- **対象ローカルサーバーに接続できない、または起動に失敗する**：
  - ローカルサーバーモードでサービスマネージャーがなく `HostInstallPolicy` による無効化もない場合、`kander migrate` は選択済みのリッスンアドレスでローカル `kander server` を自動起動してからインポートを試みます。起動に失敗した場合は原因と `kander migrate --from <project-dir>` の再試行コマンドを表示し、残りのプロジェクトには影響しません。
  - プロジェクトの overlay が別の停止中ローカルループバックサーバーを指している場合や `HostInstallPolicy` でサーバーが無効化されている場合は、既定データディレクトリへ誤って書き込まないようインポートを中止します。対象サーバーを起動してから `kander migrate --from <project-dir>` を再実行してください。
- **`working/` または `review/` にアクティブカードがあるリポジトリで `--local` を選んだ場合**：
  - サーバーは `working/` や `review/` にアクティブカード（ディレクトリ形式・単一ファイル形式とも）がある状態で `--local` バインドを `binding_busy` として拒否します。`origin` バインドを選ぶか、カードを `working/` と `review/` から移してから `kander migrate --from <project-dir>` を再実行してください。
- **同名プロジェクトが別リポジトリにバインド済み**：
  - `kander migrate` はインポート前にサーバー上のバインド互換性を確認し、別リポジトリのボードへの誤混入を防ぎます。別のプロジェクト名を指定するか `kander project show <name>` で確認してください。
- **`PATH` 上に複数の `kander` が存在する場合**：
  - `kander doctor` を実行すると重複バイナリが一覧表示され、不要なコピーを整理できます。
- **Kander 1.x へのロールバック**：
  - v2 は元の `kanban/` を削除せず、`config.json` の変更前には `config.json.bak.<timestamp>` を保存しています。バックアップを戻し、`kander uninstall` 後に Kander 1.x を再インストールすれば元の状態へ戻せます。
