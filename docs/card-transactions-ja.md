# カードトランザクション、制御された更新、クラッシュリカバリ

本文書では、Kander のカードストレージモデル、ファイルレベルのトランザクションプロトコル、ロック順序階層、およびクラッシュリカバリの保証について定義します。

サーバーは `<data>/projects/<ProjectDirName(project.name)>/board/` にボードを保存します。クライアントは変更を接続先のプロジェクトに送ります。以下のパスは、そのプロジェクトまたはボードのディレクトリを基準にしています。

タスクの唯一の識別子は `task_id` です。ファイルパスは実行時の検索結果に過ぎません。`internal/board` はロックを保持した状態でパスを再解決し、非同期処理の完了後にキャッシュされた古いパスへ無条件に書き込むことは決してありません。

---

## 1. コア原則とトランザクションコマンド

すべてのカード変更は、制御された CLI コマンドまたは `board.WithTransaction` Go API を通じて実行されます：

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

1. **ディレクトリカード構造**：すべてのカードはディレクトリ形式で保存され、内部に `spec.md` と任意の添付ファイルを持ちます。
2. **楽観的排他制御（CAS）**　`kander update` では `--expect-revision` が必須です。`kander move` では任意で、`--owner` と併用できません。保存済みの結果を再送しても版数は変わりません。
3. **状態の唯一の事実源**：タスクの状態は、それが存在する物理ディレクトリ（`backlog/`, `todo/`, `working/`, `review/`, `done/`, `archived/`, `trash/`）のみによって決定されます。
4. **契約の凍結**：カードが初めて `todo` に入った時点から、タスクサイズ、グループ所属、コア契約の変更が禁止されます。変更には `--contract-decision-file` による決定記録が必須です。唯一の例外として、`working` または `review` のカードは `ACCEPTANCE_CRITERIA` のトップレベル項目の行頭マーカーを `- [ ]` と `- [x]` の間で切り替えられ、決定記録は不要です。`kander move` の遷移表、この凍結、`archived` または `trash` への移動時のメンバー除外は生成された `cardlifecycle` 決定カーネルが判定し、実行台帳の遷移は `executionledger` 決定カーネルが判定します（[形式検証](formal-verification.md#card-lifecycle-execution-ownership-and-server-claims-m1-m2)）。
5. **本文の改行**：`kander update --document spec.md` は保存済み本文と入力の CRLF を LF に揃えてから、管理対象のフィールドとセクション、凍結された契約を比較します。改行だけの違いは変更とみなしません。元の本文に CRLF があれば CRLF で、それ以外は LF で保存します。他の文書と添付ファイルのバイト列は維持します。
6. **archived は最終状態**：`archived` からの遷移はありません。`Transaction.Put`、`PutBytes`、`Relocate` はコミット済み状態が `archived` のカードを拒否する（`board.archived_final`）ため、update、移動、レビューの公開と interpret、disposition、ディスパッチ記録、WINDOW/SESSION の書き戻しはすべて何もステージングする前に失敗します。`archived/` への移動自体は移動前の状態を参照します。サーバーは起動時または稼働中の復旧で未完了のレコードを再適用します。旧形式カードの移行にはオフライン保守を使います。再適用できないレコードはサービス運用者が確認できるように残します。唯一の例外は [レビュー証跡](review-evidence.md#pruning-on-archive) の archive クリーンアップで、排他ボードロックの下、カードのトランザクションの外で archived カード配下のレビューコピーを削除し、カード文書は書き換えません。

カードに明記された `DIFFICULTY`、`RISK`、`SCALE` はすべて凍結対象です。これらの行は一度書くと削除できません。`todo` 以降は契約変更の決定があっても、文書の更新で確定済みの評価を下げることはできません。難易度と規模から `SIZE` が決まる場合、更新時に自動で算出します。タスク一覧には明記された評価だけを表示します。従来のカードは引き続き `SIZE` で振り分けられます。

文書の PUT はリクエストの冪等キーごとに結果を記録します。成功したリクエストの再試行は元のリビジョンを返します。記録済みの競合は、後で期待リビジョンが一致しても再現されます。カードを読み直し、編集内容を新しいキーで送信してください。

---

## 2. ロック階層と分離性

複数タスクの並行処理によるデッドロックを防ぐため、ロックは以下の厳格な順序で取得されます：

```text
1. board.lock          (ボード全体ロック：読み書き共有、作成/移動/復旧時は排他)
       |
       v
2. group locks         (グループロック：group ID の辞書順)
       |
       v
3. task locks          (タスクロック：task ID の辞書順)
       |
       v
4. journal.lock        (ジャーナルロック：極短時間の排他、pending->committed の移動とクリーンアップ)
```

### 制御ファイルレイアウト（`board/.kander/`）

| パス | 用途 |
|---|---|
| `locks/board.lock` | グローバルボード排他ロック（POSIX `flock` / Windows `LockFileEx`）。 |
| `locks/<task-id>.lock` | タスクごとの安定したハンドル。リーダーは共有、ライターは排他。 |
| `locks/journal.lock` | WAL のアトミック公開およびパーティション移行を保護。 |
| `versions/<task-id>.json` | `{revision, operation_id, contract_frozen}` を保持。 |
| `operations/pending/` | 未コミットのトランザクションログを保管。 |
| `operations/committed/` | コミット済みの履歴ログを保管。 |

---

## 3. 2相コミット（2PC）とクラッシュリカバリ

複数ファイルにまたがる更新は、先行書き込みログ（WAL）を用いた 2 相コミットで処理されます：

```text
[1. 準備フェーズ - Prepare]
   操作記録を書き出し -> operations/pending/<operation-id>.json (phase: "prepared")
   ディスクへ同期 (internal/fs によるアトミック置換)

[2. 適用フェーズ - Apply]
   添付ディレクトリ作成 -> ファイル書き込み -> ディレクトリ移動 -> バージョン更新

[3. コミットフェーズ - Commit]
   journal.lock 排他保護下で：
   レコードを phase: "committed" にアトミック書き換え
   アトミックなリネーム：pending/<id>.json -> committed/<id>.json
```

### 公開の中断と復旧

- フェーズが `"prepared"` の保留レコードがあると、その対象範囲の読み書きは `board.transaction_pending` で拒否されます。対象のリクエストには HTTP 503 `not_ready` が返ります。読み取り処理はジャーナルを修復しません。
- サーバーは起動時に未完了のトランザクションを再適用してからリクエストを受け付けます。稼働中は、インデックス再構築ワーカーがプロジェクトロックと排他的な `board.lock` を取得して再適用します。少なくとも 1 件の prepared レコードが完了するたびに、起動キャッシュを消去し、イベントストリームをリセットしてホストに通知します。prepared レコードがなくなったら、復旧ごとに 1 回だけクレームを確定し、アクティブなリースを延長します。その後、インデックスを同期します。
- フェーズが `"committed"` の保留レコードは適用済みです。復旧時には古い内容を再適用せず、`committed/` への名前変更だけを完了します。稼働中に名前変更を完了した場合も起動キャッシュを消去し、イベントをリセットしてホストに通知します。名前変更だけではクレームの確定処理は行いません。
- オフラインの `kander server maintain --project NAME` でもジャーナルを再適用します。通常の書き込みや移動には不要です。オフラインの `--maintenance` オプションは旧形式カードの移行用です。アクティブなカードがある状態で中断された移行の復旧にも使います。
- 再適用できないトランザクション（`board.transaction_conflict`）が `server.log` に記録された場合は、サービス運用者が保存された証拠を確認します。サーバーはそのトランザクションを自動で完了しません。

---

## 4. ジャーナルの保持とパーティション管理

- **コミット済みログの保持**：コミットおよび復旧の完了後、`journal.lock` 下でベストエフォートなクリーンアップが走ります。定数 `committedJournalRetention = 100` により最新の 100 件が保持されます。
- **移行データの保護**：`.kander/migrations/<operation-id>` が存在するログは、100 件の制限に関わらず保持されます。
- **パーティション構成**：最新の Kander はログを `pending/` と `committed/` に分割します。旧形式のフラットなファイルが見つかった場合は `kander server maintain --project NAME --maintenance` を促します。

---

## 5. レビューおよび永続ディスパッチの拡張

1. **バイナリアーティファクト**：`Transaction.PutBytes` によりバイナリ添付ファイルを完全保存します。ログ内では `"binary": true` と base64 で記録されます。
2. **ディスパッチ認証**：ディスパッチ（Dispatch）からの更新には `--dispatch-id` と `--execution-epoch` が必須となり、カード版数と実行権限の両方が検証されます。
