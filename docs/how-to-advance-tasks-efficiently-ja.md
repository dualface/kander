# タスクを効率的に進める方法: kander を使って

著者: [dualface](https://github.com/dualface)

[English](how-to-advance-tasks-efficiently-en.md) | [简体中文](how-to-advance-tasks-efficiently-cn.md) | **日本語** | [한국어](how-to-advance-tasks-efficiently-ko.md)

## kander とは?

- Markdown で定義するタスクカードシステム.
- ルール駆動のタスクオーケストレーションシステム.
- 使いやすい TUI も付属.

## インストール方法

1. [Kander v2](https://github.com/dualface/kander/releases) をダウンロードし、`kander install` でサーバーを設定します。
2. Git リポジトリで `my-project` をプロジェクト名に置き換えて `kander init --project my-project` を実行し、案内に従ってルールの参照をコミットします。[入門ガイド](getting-started-ja.md) / [導入手順](install-and-permissions.md#installation)

## タスクカードはどこから来るのか?

1. ユーザーが Agent と要件を話し合う, または Agent に GitHub issue の確認を依頼する.
2. ユーザーと Agent が対話し, 完了すべきタスクを確定する.
3. ユーザーが Agent にタスクカードの作成を依頼する.

## タスクカードには何があるのか?

- タスクの複雑さに応じて, タスクカードは 1 つ以上の Markdown ファイルで構成される.
- カードは Kander サーバーに保存されます。
- Markdown にはタスク完了に必要な情報がすべて含まれる:
  - タスクの説明
  - タスクリスト
  - 受け入れチェックリスト

## タスクカードの開始方法?

- Agent は通常, タスクカードを開始するかを自ら確認する.
- ユーザーが明示的に Agent に開始を指示することもできる.

## タスクカードはどのように実行されるのか?

- Agent はルールに従い, `kander start` コマンドで別の Agent を起動し, カードに記述されたタスクを実行させる.
- ユーザーは `kander` コマンドで TUI を起動する（または `kander web` でローカル Web UI を開く）ことで, すべてのタスクの状態を確認できる.

## TUI

![kander TUI ボード: Backlog / Todo / Working / Review / Done の 5 列](images/how-to-advance-tasks/board.png)

## Kander v2 で進捗を確認する

登録済みのリポジトリで `kander list working` を実行すると作業中のカード、`kander list review` でレビュー中のカードを確認できます。`jq` があれば、次のコマンドで列ごとの枚数を集計できます。

```sh
kander list --json | jq '.tasks | group_by(.state) | map({key: .[0].state, value: length}) | from_entries'
```

完了数は `result` が `completed` のカードを数えます。期間を指定する場合は `finished_at` を現地時間に換算して絞り込みます。2026 年 12 月 14 日午前の QuickTUI ボードでは、全 2,990 枚のうち 2,877 枚が完了し、直近 7 日間の完了数は 161 枚でした。[集計方法とデータ](production-stats-ja.md)

## 実行 Agent の調整

- 4 段階の `DIFFICULTY`（`routine` / `standard` / `hard` / `frontier`）ごとに異なる Agent とモデルを割り当てる.
- 品質とコストのバランスを取る.

![実行設定: 大タスクと小タスクごとの Agent, モデル, 推論レベル](images/how-to-advance-tasks/execution-agents.png)

## レビュー Agent の調整

- レビュー役割ごとに異なる Agent とモデルを割り当てる.
- クロスレビューでより良い結果が得られる.

![レビュー設定: レビュー役割ごとの Agent, モデル, レビュー段階](images/how-to-advance-tasks/review-agents.png)

## フルワークフローは常に有効

- フルワークフローが最も高い品質をもたらす.
- すべてのルールがすべてのプロジェクトに適用される.
- オプションの「ワークフロー設定」ページにはブランチモードと GitHub issue 完了後の処理だけが残る.

## オープンソース, 監査可能, カスタマイズ可能

- ルール定義を十分に監査する.
- カスタムルールの方が優先度が高い.
- プロジェクトの `AGENTS.md` または `CLAUDE.md` に独自のルールを書き, kander のルールを上書きする.

## ありがとうございました

<https://github.com/dualface/kander>

Star をお願いします ;-)
