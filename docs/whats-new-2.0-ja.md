# Kander 2.0 の新機能

[English](whats-new-2.0.md) | [简体中文](whats-new-2.0-cn.md) | [繁體中文](whats-new-2.0-tw.md) | **日本語** | [한국어](whats-new-2.0-ko.md)

Kander 2.0 ではボードデータの保存先をリポジトリ内の `kanban/` ディレクトリからバックグラウンドサーバーへ移行し、プロジェクト横断表示、複数ホスト実行、自動リレー、ローカル Web UI、難易度別のモデルルーティング、イベントフックを追加しました。

## 主な新機能

### 自動リレー

タスクカードに前提タスク（`PREREQUISITES`）や共有ワークツリーでの直列引き継ぎ（`HANDOFF_TO`）を設定して一度認可すると、`kander server` と `kander worker` が後続タスクを順番に自動起動します。常駐の進行役エージェントは不要です。詳細は [Linear worktree handoff contract](handoff-contract.md) と [Scheduled execution and reports](handoff-contract.md#scheduled-execution-and-reports) を参照してください。

### プロジェクト横断オーバービュー

ターミナルボードで `p` を押すと、同一サーバー上の全プロジェクトで `working` / `review` になっているタスクを一覧でき、`Enter` でそのまま切り替えられます。`kander web` でも `Projects` と `In flight` 画面から同様に確認できます。詳細は [Local Web UI](web-ui.md) と [Distributed server](distributed-server.md) を参照してください。

### ローカル Web UI

`kander web` を実行すると、ターミナルボードと同じ機能をブラウザで利用できます。リアルタイム同期、タスク詳細、起動・操作フォーム、設定、ワークフロー図、GitHub Issues、プロジェクト横断ビューに対応しています。詳細は [Local Web UI](web-ui.md) を参照してください。

### 複数ホスト実行

1台の `kander server` に複数マシンの `kander worker` を接続できます。`kander host list` でオンラインのホストを確認し、`kander start --host <ホスト名> <task-id>` で実行先マシンを指定できます。詳細は [Distributed server](distributed-server.md) を参照してください。

### モデルルーティングとレビューモード

タスク実行は `routine` / `standard` / `hard` / `frontier` の4段階に分かれ、段階ごとにエージェント・モデル・推論強度を指定できます。レビューは `auto` / `required` / `skip` / `self`（実行エージェントによる自己レビュー）を選べるほか、`combined` モードでレビューを1回にまとめてトークン消費を抑えられます。詳細は [マルチモデルルーティング](multi-model-routing-ja.md) と [Workflow chart](workflow-chart.md) を参照してください。

### イベントストリームとフック（`kander hook`）

状態遷移、クレーム、レビュー、起動指示などの操作は永続化された順序付きイベントとして記録されます。`kander event list` / `kander event tail` で履歴参照やリアルタイム購読ができ、`kander hook` を使えば外部サービスやチャットボットへの Webhook 通知、または `kander server` / `kander worker` ホスト上でのローカルスクリプト実行を連携できます。詳細は [Event hooks](event-hooks.md) を参照してください。

## 1.x からの主な変更点

- ボードデータはバックグラウンドサーバーに保存されます。既存の `kanban/` ディレクトリはバックアップとして残りますが更新されません。TUI の取り込み確認ダイアログまたは `kander migrate` で 1.x ボードを取り込めます。
- エージェントのグローバル設定ディレクトリは変更しません。ルールは各リポジトリの `AGENTS.md` 等に書き出されるため、リポジトリへコミットしてください。
- タスクグループと `orchestrate` は廃止されました。連続タスクには `PREREQUISITES` と `HANDOFF_TO` による自動リレーを使用します。

移行手順の詳細は [Kander 1.x から 2.0 へのアップグレード](upgrade-v1-to-v2-ja.md) と [Retiring task groups and orchestration](group-retirement.md) を参照してください。

## ターミナル内の新機能ダイアログ

`2.0.0` 正式版より前のバージョン（1.x、`beta`、`rc` プレリリースを含む）からアップグレードすると、ターミナルボード起動時にアプリ内の新機能ダイアログが自動で開きます（新規インストールや `2.0.0` 以降からのアップグレードでは自動表示されません）。`Enter` または `Esc` で今回のみ閉じ、`x` を押すと今後のアップグレードでも自動表示されなくなります。ボード上でいつでも `w` を押せば再び開けます。
