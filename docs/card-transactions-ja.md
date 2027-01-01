# カードトランザクション、制御された更新、クラッシュリカバリ

本文書では、Kander のカードストレージモデル、SQLite WAL トランザクションプロトコル、並行分離、およびクラッシュリカバリの保証について定義します。

サーバーは各プロジェクトのボードおよび制御状態を `<data>/projects/<dir>/project.sqlite`（`dir` は `projects.json` に記録されたプロジェクトの固定ディレクトリ名で、名前を変更しても変わりません） に保存します。クライアントは変更を接続先のプロジェクトに送ります。旧 v2-beta のファイル `board/` レイアウトのままのプロジェクトは、オンラインサーバー起動時に自動的に `project.sqlite` へ移行されます（旧ディレクトリは `board.v2-legacy` として保持）。オフラインの `kander server maintain --project NAME --maintenance` は任意の手動手段として残っています。

タスクの唯一の識別子は `task_id` であり、`project.sqlite` の `tasks` 行が状態の唯一の事実源です。`internal/board` は各 SQLite トランザクション内でタスク状態を解決し、古いキャッシュに頼って書き込むことは決してありません。

---

## 1. コア原則とトランザクションコマンド

すべてのカード変更は、制御された CLI コマンドまたは `(*board.Store).Write` / `board.Tx` Go API を通じて実行されます：

```sh
# 詳細確認とドキュメント更新
kander show --json <task-id>
kander update <task-id> --document spec.md --file <UTF8ファイル> --expect-revision <版数>
kander update <task-id> --document plan.md --file <UTF8ファイル> --expect-revision <版数>

# ライフサイクル状態遷移
kander move <task-id> working --owner <agent>
kander move <task-id> done --result completed
kander move <task-id> archived --result cancelled --reason <理由> --decision <決定参照>
kander move <task-id> trash --result trashed --reason <理由> --decision <決定参照>
```

### 重要な不変条件

1. **カード構造**：各カードは `tasks` テーブルの 1 行と `task_documents` テーブル内の `spec.md` および任意の添付ファイルとして保存されます（`kander server export` でディレクトリ形式に書き出せます）。
2. **楽観的排他制御（CAS）**　`kander update` では `--expect-revision` が必須です。`kander move` では任意で、`--owner` と併用できません。保存済みの結果を再送しても版数は変わりません。
3. **状態の唯一の事実源**：タスクの状態は `tasks.state` 列（`backlog`, `todo`, `working`, `handed_off`, `review`, `done`, `archived`, `trash`）のみによって決定されます。並び順用の `tasks.state_rank` 列は `board.States` における `state` のインデックスから派生し、既存のプロジェクトストアを開く際に不一致行があれば、リビジョン・本文・スキーマバージョンを変更せずその場で `state_rank` を修復します。
4. **契約の凍結**：カードが初めて `todo` に入った時点から、タスクサイズ、引き継ぎ関係（`HANDOFF_TO`）、コア契約の変更が禁止されます。変更には `--contract-decision-file` による決定記録が必須です。唯一の例外として、`working` または `review` のカードは `ACCEPTANCE_CRITERIA` のトップレベル項目の行頭マーカーを `- [ ]` と `- [x]` の間で切り替えられ、決定記録は不要です。`kander move` の遷移表、この凍結、`archived` または `trash` への移動時のメンバー除外は生成された `cardlifecycle` 決定カーネルが判定し、実行台帳の遷移は `executionledger` 決定カーネルが判定します（[形式検証](formal-verification.md#card-lifecycle-execution-ownership-and-server-claims-m1-m2)）。
5. **本文の改行**：`kander update --document spec.md` は保存済み本文と入力の CRLF を LF に揃えてから、管理対象のフィールドとセクション、凍結された契約を比較します。改行だけの違いは変更とみなしません。元の本文に CRLF があれば CRLF で、それ以外は LF で保存します。他の文書と添付ファイルのバイト列は維持します。
6. **archived は最終状態**：`archived` からの遷移はありません。すべての書き込み操作はコミット済み状態が `archived` のカードを拒否する（`board.archived_final`）ため、update、移動、レビューの公開と interpret、disposition、WINDOW/SESSION の書き戻しはすべて行を変更する前に失敗します。`archived` への移動自体は移動前の状態を参照します。唯一の例外は [レビュー証跡](review-evidence.md#pruning-on-archive) の archive クリーンアップ（`Tx.PruneArchived`）で、SQLite 書き込みトランザクション内で archived カード配下のレビューコピーを削除し、`spec.md`、`plan.md`、`report.md` やその他の添付文書は書き換えません。

カードに明記された `DIFFICULTY`、`RISK`、`SCALE` はすべて凍結対象です。これらの行は一度書くと削除できません。`todo` 以降は契約変更の決定があっても、文書の更新で確定済みの評価を下げることはできません。難易度と規模から `SIZE` が決まる場合、更新時に自動で算出します。タスク一覧には明記された評価だけを表示します。従来のカードは引き続き `SIZE` で振り分けられます。

文書の PUT は同じ SQLite 書き込みトランザクション内でリクエストの冪等キーごとに `receipts` へ結果を記録します。成功したリクエストの再試行は元のリビジョンを返します。記録済みの競合は、後で期待リビジョンが一致しても再現されます。カードを読み直し、編集内容を新しいキーで送信してください。

---

## 2. SQLite ストレージ構成と分離性

各プロジェクトは単一の SQLite WAL データベース（`project.sqlite`、`modernc.org/sqlite` で `journal_mode=WAL`、`synchronous=FULL`、`foreign_keys=ON`、`busy_timeout=5000`）で動作し、サーバーのデータディレクトリロックのもとで単一プロセスが開きます：

- **読み取り（`Store.Read` / `ReadTx`）**：一貫した WAL スナップショット上で並行実行され、他の読み取りや書き込みを妨げません。
- **書き込み（`Store.Write` / `Tx`）**：`BEGIN IMMEDIATE`（ストア単位の Go 書き込みミューテックス併用）で直列化され、複数ファイル間のロック順序やデッドロックを排除します。

### `project.sqlite` の主要テーブル

| テーブル | 用途 |
|---|---|
| `tasks` | 権威タスク行（`task_id`, `state`, `revision`, `contract_frozen`, ヘッダー/評価/ライフサイクル列）。 |
| `tasks_fts` | `tasks` と同期する FTS5 trigram 仮想テーブル（タイトルの部分一致検索）。 |
| `task_documents` | `spec.md`、`plan.md`、`report.md`、レビューコピーおよびバイナリ添付（`BLOB`）。 |
| `group_documents` | 内部制御データ、レビュー証跡および読み取り専用の履歴記録。 |
| `claims`, `group_claims`, `start_orders` | タスクの担当権リース、保持されている履歴タスクグループリース（読み取り専用、`kander server retirement` で検査）、および認可済み開始オーダー。 |
| `receipts`, `roster_parts`, `import_records` | 冪等レシート、生存名簿パート、v1 インポート記録。 |
| `project_policy`, `project_policy_audit`, `binding_audit`, `rename_audit` | プロジェクトポリシー、監査ログ、リポジトリ再バインドとプロジェクト名変更の監査ログ。 |
| `event_outbox`, `pending_control_events` | `<data>/events.sqlite` へ再生されるイベントアウトボックスおよび制御イベント引き継ぎ行。 |
| `project_meta` | スキーマバージョン、残余項目有効化マーカー、プロジェクトメタデータ。 |

---

## 3. アトミックトランザクションとクラッシュリカバリ

複数テーブルにまたがる更新（`spec.md` 更新、`tasks.state` 変更、レビューサイドカー書き込み、クレーム更新、冪等レシート記録、`event_outbox` 追加）は単一の SQLite WAL トランザクションでコミットされます：

```text
[1. BEGIN IMMEDIATE]
   単一ライタースロットを取得し、一貫した行を読み取り、生成済み決定カーネルを実行。

[2. 適用 - Apply]
   tasks / task_documents / group_documents / claims / receipts / event_outbox を更新。

[3. コミット - COMMIT]
   SQLite が WAL フレームをアトミックに確定。COMMIT 前にクラッシュした場合は次回起動時に自動ロールバック。
```

### クラッシュリカバリとアウトボックス再生

- **複数ファイルの途中状態なし**：カード状態・文書・クレーム・レシート・`event_outbox` が 1 つの SQLite トランザクションを共有するため、クラッシュしても未適用の 2PC ログは残りません（旧 `board/.kander/operations/pending/` は廃止済み）。
- **アウトボックス再生**：`project.sqlite` のコミット後、`<data>/events.sqlite` への追記前にクラッシュした場合、サーバーは起動時にリクエスト受付前に `event_outbox` を `<data>/events.sqlite` へ再生します。
- **オフライン保守**：オンラインサーバーは起動時に旧 v2-beta の `board/` を自動的に移行します。サーバー停止中に `kander server maintain --project NAME --maintenance` を実行する方法も任意の手動手段として利用できます（移行済みプロジェクトには `kander server maintain --project NAME` を使用します）。サーバー全体のイベントストア初期化は `--project` を指定しない独立コマンド `kander server maintain --maintenance --reset-events` です（`--project` と `--reset-events` の併用は CLI により拒否されます）。

---

## 4. WAL チェックポイントとクリーンアップ

- **WAL 保守と GC**：`kander server gc` は `Tx.CompactReviewRuns`、期限切れ冪等レシートと古い名簿の削除、および `project.sqlite` の `PRAGMA wal_checkpoint(TRUNCATE)` を実行して WAL の肥大化を抑えます。アーカイブ証跡の剪定（`Tx.PruneArchived`）は `archived` への移動と同じ SQLite 書き込みトランザクション内およびプロジェクトの起動・復旧時に実行され、`kander server gc` では実行されません。
- **独立サイドカーインデックスなし**：`tasks` と `tasks_fts` は `project.sqlite` 内でカード書き込みと同じトランザクションにより同期更新されるため、非同期再構築の遅延はありません。

---

## 5. レビューアーティファクト

**バイナリアーティファクト**：`Tx.PutDocument` / `Tx.PutGroupDocument` は base64 変換なしでバイナリ添付を `BLOB` として無損保存します。

## 6. 旧カードへの初回台帳書き込み

旧カードとは、旧バイナリで開始されたカードを指します。スキーマ 1 の開始試行（start attempt）を持ちますが、永続化された遷移記録はありません。現在の実行レコードは読み取りのたびに合成され、初回書き込みによって永続レコードへ変換されます。以下の規則により、それ以降もカードが正しく動作し続けます：

- **書き込み元**：初回書き込みは `RecordExecutionWindowEntry`、`RecordExecutionSessionEntry`、`BeginTakeoverEntry`、内部の `stageWindowRestore`、または再取得（reclaim）から発生します（`RecordExecutionProcess` はテスト互換用の補助関数としてのみ存在します）。
- **試行原本は不変**：開始試行の `pending.json` と `result.json` は決して変更されません。
- **レコードは完了事実を保持**：実行中の試行から合成されたレコードは `FinishedRevision` を引き継ぎます。読み取り側はそのリビジョンを下回る実行中レコードを拒否するためです。
- **レコードはカードと一致**：`OWNER`、`SESSION`、`WINDOW` はカードから取得します。
- **旧引き継ぎ（takeover）には専用レコードを付与**：`OWNER` は試行原本が固定するアイデンティティの一部であるため、カードの `OWNER` が試行と異なる場合は派生 ID を持つレコードとして読み取られます。初回書き込みは、そのレコード、試行の `handed-off` 原本、および試行からそのレコードへの `handoff` リンク 1 件を保存し、呼び出し元自身のリンクをその後に続けます。`SESSION` や `WINDOW` のみの変更では新しいレコードは不要です。
- **合成プレフィックスは固定**：永続化されたリンクはプレフィックスの後ろから採番されるため、プレフィックスは現在のカード状態に依存せず、長さは開始試行によって定まります。永続リンクが 1 件でも存在すると、claim や reclaim が追加するリンクは先頭の永続リンクからカードの事実を読み取ります。このため旧引き継ぎリンクは合成せず必ず永続化します。
- **旧再取得（reclaim）にはマーク付きリンクを付与**：1.0.0 の `kander move <id> working --owner <agent>` を解放前の `review/` カードへ実行した場合、handoff なしで `OWNER`、`STARTED_AT` と claim 行のみが書き込まれ、`SESSION` と `WINDOW` はそのまま残りました。このようなカードのプレフィックス末尾には、`Unrecorded` が設定されカードのサイクルを指す合成 `reclaim` リンクが付き、現在レコードはそのサイクルの `reclaim` レコードになります。カード独自のセッションは持たず、`kander resume --agent` で置き換えられます。`OWNER` は同一のままでも構いません。
- **旧再取得として読み取られる条件**：開始試行が生存レコードまたは handoff を残しており、プレフィックス末尾のサイクルが現在と異なり、かつカードに 2 行以上の claim 行があることが条件です。2 行目の claim 行なしにサイクルだけが変わった場合はチェーンに含めません。永続リンクがある場合は、プレフィックス末尾のサイクルは先頭永続リンクの `FromCycle` となり、先頭リンクが派生レコードを指すため、初回書き込み後も同じプレフィックスが維持されます。`Unrecorded` マークは永続化されません（JSON 表現を持たず、永続リンクに載せることもできません）。
- **検証は一切緩和されない**：読み取り側はすべての永続レコードを原本と照合し続けるため、`FinishedRevision` を失ったレコードや `OWNER` が変わった永続レコードは引き続き破損として扱われます。
