# Kander 2.0 の新機能

[English](whats-new-2.0.md) | [简体中文](whats-new-2.0-cn.md) | 日本語

**Kander 2.0：タスクが自動で進み、1つのボードで全プロジェクトと複数マシンを管理。**

`2.0.0` 正式版より前のバージョン（1.x、`beta`、`rc` プレリリースを含む）からアップグレードした場合、ターミナルボードを開くとアプリ内の新機能ダイアログが自動で表示されます（新規インストールや `2.0.0` 以降からのアップグレードでは自動表示されません）。`Enter` または `Esc` で今回のみ閉じ、`x` を押すと今後のアップグレードでも自動表示されなくなります。ターミナルボード上でいつでも `w` を押すと再度開けます。

## 主な新機能

### 自動リレー

複数タスクをまとめて任せれば、依存順に自動起動。見守り用エージェントは不要です。

- `PREREQUISITES`（前提タスク）や `HANDOFF_TO`（共有ワークツリーでの直列リレー）を設定して認可すると、`kander server` と `kander worker` が自動で次のタスクを起動します。
- 詳細：[Linear worktree handoff contract](handoff-contract.md)、[Scheduled execution and reports](handoff-contract.md#scheduled-execution-and-reports)。

### 全プロジェクトを一覧

`p` で各プロジェクトの進行中タスクを確認し、`Enter` で切り替えられます。

- TUI のプロジェクト横断オーバービュー（`p`）や `kander web` の `Projects` / `In flight` 画面で、サーバー上の全プロジェクトの進行中タスクを一覧して素早く移動できます。
- 詳細：[Local Web UI](web-ui.md)、[Distributed server](distributed-server.md)。

### ブラウザ版ボード

`kander web` を実行します。

- ターミナルボードと同等のローカル Web UI を起動し、SSE によるリアルタイム同期、タスク詳細、起動・操作フォーム、設定、ワークフロー図、GitHub Issues、プロジェクト横断ビューを利用できます。
- 詳細：[Local Web UI](web-ui.md)。

### 複数マシンで連携

1つのボードを共有し、タスクの実行マシンを指定できます。

- 1つの `kander server` に複数マシンの `kander worker` を接続し、`kander host list` で状態を確認したり、`kander start --host <ホスト名>` で実行先を指定できます。
- 詳細：[Distributed server](distributed-server.md)。

### トークン節約

簡単なタスクは軽量モデル、難しいタスクは高性能モデルへ。レビュー統合や自己レビューにも対応。

- 4段階の難易度（`routine` / `standard` / `hard` / `frontier`）ごとにエージェント・モデル・推論強度を割り当てられます。
- レビューステージは `auto` / `required` / `skip` / `self`（実行エージェントによる自己レビュー）に対応し、`combined` モードでレビューを1回に統合できます。
- 詳細：[マルチモデルルーティング](multi-model-routing-ja.md)、[Workflow chart](workflow-chart.md)。

## イベント通知（`kander hook`）

Kander 2.0 は永続化・順序付けされたボードイベント（状態遷移、クレーム、レビュー、起動指示など）を発行し、`kander hook` で自動化できます：

- **Webhook ドライバ**：外部サービス、チャットボット、CI トリガーへ HTTP 通知を送信します。
- **Exec CLI ドライバ**：`kander server` または `kander worker` ホスト上でローカルコマンドを実行します。
- **イベント参照**：`kander event list` / `kander event tail` で履歴参照やリアルタイム購読が可能です。
- 詳細：[Event hooks](event-hooks.md)。

## 1.x との主な違い

- **ボードデータはバックグラウンドサービスで保存。** 旧 `kanban/` はそのまま残りますが更新されません。TUI のワンキー取り込みダイアログまたは `kander migrate` で既存ボードを取り込めます。
- **エージェントのグローバル設定は変更せず**、各プロジェクトの `AGENTS.md` 等に書き込みます（コミットが必要）。
- **タスクグループと `orchestrate` は廃止され**、自動リレーに置き換わりました。
- 詳細：[Kander 1.x から 2.0 へのアップグレード](upgrade-v1-to-v2-ja.md)、[Retiring task groups and orchestration](group-retirement.md)。
