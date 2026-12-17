# タスク永続ディスパッチプロトコル

提案、準備済みのディスパッチ、実行者の受諾はそれぞれ別に記録されます。提案はリクエスト ID、作業ラウンドはタスク ID とディスパッチ ID で追跡します。

---

## 1. ディスパッチライフサイクルとステートマシン

v2 では、`notify` でディスパッチを送信するか、タスクを保持していないクライアントが `dispatch prepare` を実行すると、現在の世代とカードのリビジョンに紐づく協調リクエストが作成されます。`kander request show <task-id> <request-id>` で提案を確認します。ワーカーによる予約、端末のエコー、リクエストファイルの読み取り確認だけではカードを変更できません。

```text
notify --kind fix|sync|wrap-up   /   dispatch prepare (非保持者)
    -> request (open)
    -> dispatch prepare (保持者)
    -> request (accepted) + dispatch (prepared)
    -> move <task-id> working --dispatch-id <id> --execution-epoch <epoch>
    -> dispatch (accepted)
    -> move <task-id> review|done --delivery-commit <sha> ...
    -> dispatch (completed)
```

保持者は直接ディスパッチを準備できます。提案が存在する場合、保持者は提案と同一の内容を提出し、サーバーが世代、カードのリビジョン、受付期間を確認します。準備が成功すると、意図が `dispatches/<id>/intent.json` に保存され、実行 epoch が割り当てられます。配信試行の記録後に状態が `delivery-unknown` となる場合があります。再試行の前に `kander dispatch show <task-id> <id>` で確認してください。リクエストが `accepted` でも、ディスパッチはまだ `prepared` の場合があります。ディスパッチ ID と実行 epoch を指定した `working` への移動で初めて作業の受諾が記録されます。`move done` でタスクの保持を解除すると、サーバーは同じトランザクションでその世代の対応する提案も `done` にします。

---

## 実行サイクル、ラウンドチェーン、精算

新しいディスパッチ記録（schema 2）には生成側が計算する 2 つのフィールドがあります。`cycle` は準備時のカードの実行サイクルです。`previous_dispatch_id` はカードの直前のディスパッチの ID で、最初のディスパッチでは空です。ディスパッチの release は同じ `cycle` を持ちます。

ディスパッチの受理、完了、終了、精算、および epoch のローテーションは、`cycle` が現在の実行サイクルと等しいことを要求します。一致しない場合はコマンドが失敗し、エラーは実行サイクルが変わったことを示します。schema 1 の記録には `cycle` がなく、引き続き使用できるため、アップグレード中のディスパッチは止まりません。チェーン上の位置はレシートのカードリビジョンで決まります。release が epoch をリセットするため、epoch ではラウンドを順序付けできません。レシートで順序が定まらない場合、coordinator は推測せずエラーを報告します。

`kander dispatch settle <task-id> <dispatch-id> <revision>` は現在の実行サイクルで完了したラウンドのバインドを終了します。不変の `dispatches/<id>/settlement.json` を書き込み、`DISPATCH_ID` と `EXECUTION_EPOCH` をクリアします。ディスパッチは completed のままで、デリバリーコミットも変わりません。reclaim にとって精算は release と同等です。`kander move` で `archived/` または `trash/` に移すと、完了済みのバインドは同じトランザクションで精算されます。

受理済みのラウンドに `dispatch fail|cancel` を実行するときは `--decision` が必須です。executor がまだ動いている可能性があるためです。

## 2. ディスパッチの分類と証拠のバインド

すべてのディスパッチは `kind` を宣言し、セマンティックな証拠を添付する必要があります：

```sh
# 修正ディスパッチの送信（--evidence-file と --message-file は stdin 用に - 指定も可能、1 回につき最大 1 つ）
kander notify <task-id> --kind fix --base <40桁-SHA> \
  --evidence-file <証拠ファイル.json> --message-file <UTF8メッセージ>

# 未受領ディスパッチの再送
kander resume <task-id> --dispatch-id <id> --message-file <UTF8メッセージ>

# ディスパッチ状態の確認と JSON 入力スキーマの表示（プロジェクト未バインド可）
kander dispatch show <task-id> <id>
kander notify --schema
kander resume --schema
kander dispatch prepare --schema
kander dispatch authorize-wrap-up --schema
```

（`kander dispatch prepare`、`kander dispatch authorize-wrap-up`、`kander update --file` / `--contract-decision-file`、`kander notify`、`kander resume` はいずれも `-` による有界な `stdin` 読み込みに対応します。1 回の呼び出しにつき `-` は最大 1 つです。）

| 種別 | 状態遷移 | 必要なバインド証拠 |
|---|---|---|
| `fix` | `working` $\to$ `review` | バッチ ID、指摘 ID、既存の作成者処置記録。 |
| `sync` | `working` $\to$ `review` | ブランチのリベースや同期用。レビュー指摘のバインドは不可。 |
| `wrap-up` | `working` $\to$ `done` | レビュー完了コミット、Git 統合コミット、メインライン参照。 |

タスクを保持していないクライアントは、`dispatch prepare` の提案を送信前にローカルに保存します。コマンドが中断した場合は、同じクライアントで元の意図ファイルを使って再試行します。サーバーが提案を受け取った後に出力が失敗しても、ディスパッチ ID を省略した場合はローカルの受領記録から生成済みの ID を復元できます。別のラウンドを始めるには新しい ID を指定します。サーバーが明確に拒否して提案が作成されなかった場合、同じクライアントで同一 ID のまま証拠を修正できます。修正したリクエストには別の操作キーを使います。

結果が確定するまでは元のファイルを変更しないでください。明示した ID の提案が保留中の場合、同じ ID で異なる入力を指定すると拒否されます。受領記録の復元時には、送信者、タスク、世代、リビジョン、種別、メッセージ、受付期間、ディスパッチ内容を保存済みのリクエストと照合します。同じリクエストの情報に矛盾があれば、受領記録は保留のままです。復元した提案にも保持者の受諾が必要です。

---

## 3. `fix` レビュー証拠のバインド

修正ディスパッチは、実行者が指定された構造化指摘に対して正確に対応することを強制します：

```json
{
  "fix": {
    "batch_id": "batch-one",
    "findings": [
      {
        "run_id": "pm-round-two",
        "finding_id": "PM-02",
        "previous_run_id": "pm-round-one"
      }
    ],
    "authors": [
      {
        "finding": {"run_id": "pm-round-one", "finding_id": "PM-01"},
        "record_id": "author-one",
        "author": "codex",
        "artifact": {
          "task_id": "20260908-example-task",
          "path": "reviews/pm-round-one/dispositions/author-one.json"
        }
      }
    ]
  }
}
```

- **系譜の正当性**：指摘が指定バッチに実在し、自カードに割り当てられていることを自動検証。
- **冪等性**：同一 `dispatch_id` でのリトライは既存バインドを継承。同一 ID でのバインド改ざんはエラーとなります。
- **作成時のチェック**：タスクを保持しないクライアントが `kander notify --kind fix`（または `kander dispatch prepare`）で提案を送ります。サーバーは新しい fix 提案を作成するとき、何かを書き込む前に証拠を一度チェックします。証拠が通らない提案はリクエストを作らず、コマンドは証拠のすべての問題を 1 行ずつ一度に列挙して失敗するので、送信側は 1 回で修正できます。順序は固定です：バッチ、与えた順の各 finding、与えた順の作者参照、最後に欠けている作者原本（finding の run、finding、record の順）。finding に属する行は `<run_id>/<finding_id>` で始まり、フィールド名、指定値、期待値を示します。欠けている作者原本は 1 件 1 行で、`finding.run_id`、`finding.finding_id`、`record_id`、`author`、`artifact.path` を示し、lineage 上の前ラウンドの原本も含みます。finding が失敗した場合は作者原本を比較せず、その旨を 1 行で示します。行には識別子、コミット、タスク ID、作者名、カード内の相対パスだけを含み、finding の本文、証拠、根拠は含みません。拒否のコードは `board.dispatch_evidence_invalid`（`board_rejected`、HTTP 422）です。最後の行が次の手順です：`kander notify` で送ったものは、証拠ファイルを直して `--dispatch-id` を省略するか新しい dispatch ID でやり直します（拒否された ID には完了した拒否の受領が残り、同じ ID で証拠を変えると `idempotency_mismatch` になります）。非ホルダーの `kander dispatch prepare` で送ったものは、意図ファイルを直し、`created_at` と `confirm_by` を更新または削除してやり直します。拒否は何も作らないので、同じ dispatch ID を再利用できます。すでに提案を持つ dispatch ID は元の提案を返し、再チェックしません。
- **prepare 時のチェック**：ホルダーの `dispatch prepare` は同じ問題リストで再度チェックし、次の手順は付けません。提案の作成後に起きた変化（後続の run、前進したバッチ、working カードへの新しい処置など）はここで拒否されます。作成時のチェックは後のチェックの合格を保証しません。

---

## 4. `wrap-up` 統合バインドと代理後片付け（Wrap-up on Behalf）

### 通常の Wrap-up

ストレージ互換のために残した旧ローカルボード形式です。v2 クライアントはすべて（既定の loopback サーバーを使う場合も含め）下記の分散形式を使います。レビュー済みの最終コミットとメインラインブランチへの統合コミットをバインドします。メインラインブランチは `cwd` のチェックアウト（プロジェクト設定を含む）の `git.branch_mode` で決まります：`main-develop`（既定）は `develop`、`main-only` は `main`。`target_ref` は `refs/heads/<メインライン>` または `refs/remotes/origin/<メインライン>` です。例は `main-develop` です。カードで `INTEGRATION_TARGET` を指定した場合、旧形式の検証では証拠に記載された正確な `refs/heads/<統合先>` または `refs/remotes/origin/<統合先>` を解決します。`main-develop` モードでは `main` を明示的に指定できません。

```json
{
  "wrap_up": {
    "git": {
      "cwd": "/absolute/worktree",
      "source_commit": "<40桁レビュー完了-SHA>",
      "target_commit": "<40桁develop統合-SHA>",
      "target_ref": "refs/remotes/origin/develop",
      "author": "coordinator",
      "basis": "ユーザー承認によるプッシュおよびローカル同期完了"
    }
  }
}
```

システム検証：
1. `source_commit` が封印されたレビュー計画の最終コミットと一致すること。
2. `source_commit` が `target_commit` の祖先であること。
3. `target_commit` が指定の `target_ref` に含まれること。

### 分散 Wrap-up

v2 クライアントはすべて分散モードです（`server.url` を省略すると既定の loopback サーバーを使います）。証拠は公開済みの最終統合を指します。`kander coordinator integration-show <target-ref>` からコピーします：`id` → `integration_id`、`request.execution_id` → `integration_execution`、`generation` → `integration_generation`、`request.commit` → `source_commit`、`observed_target` → `target_commit`、`request.target_ref` → `target_ref`。クライアントは `cwd` を `project:<id>` として記録します。カードで `INTEGRATION_TARGET` を指定した場合、受領記録には `refs/heads/<統合先>` が必要です。

```json
{
  "wrap_up": {
    "git": {
      "integration_id": "i-<64-hex>",
      "integration_execution": "<request.execution_id>",
      "integration_generation": 3,
      "source_commit": "<request.commit>",
      "target_commit": "<observed_target>",
      "target_ref": "refs/heads/develop",
      "author": "coordinator",
      "basis": "公開済み最終統合レシート"
    }
  }
}
```

識別フィールドが欠けている場合は、リクエストやディスパッチを作成する前に失敗し、フィールド名を示します。値が異なる場合はレシートの値を示します。完了の検証はクライアントで行います：記録されたワークツリー、またはクリーンアップ後は現在の同一プロジェクトのチェックアウトを使います。`refs/heads/kander/<project>/...` 証拠参照はタスクブランチと一緒に削除しません。カードまたはそのタスクグループが完了すると、Kander の完了クリーンアップが削除します。詳細は [Distributed Git integration](distributed-integration.md) を参照してください。

### 代理 Wrap-up 例外（プロセス停止時）

元の実行 Agent が異常終了した際、コーディネーターは専用エポックを申請して代理処理を行えます：

```sh
kander dispatch authorize-wrap-up <リクエスト.json>
```

- **停止確認**：プロセスプローブにより対象プロセスが確実に停止していることを検証。
- **権限の厳格な制限**：ワークスペースの掃除と `## WRAP_UP_RECORDS` の追記**のみ**が許可され、コード変更や処置記録の偽造は遮断されます。

---

## 5. 実行者側のアトミックレシート

実行 Agent はアトミックレシートコマンドを用いて作業を受領および完了します：

```sh
# 1. 受領確認
kander move <task-id> working --dispatch-id <id> --execution-epoch <epoch>

# 2. spec 更新（実行権限も同時検証）
kander update <task-id> --document spec.md --file <ファイル> \
  --expect-revision <版数> --dispatch-id <id> --execution-epoch <epoch>

# 3. 修正完了の提出
kander move <task-id> review --dispatch-id <id> --execution-epoch <epoch> \
  --delivery-commit <修正-sha> --disposition <添付相対パス>

# 4. wrap-up 完了の提出：wrap-up 証拠の source_commit を使う
#    （`kander dispatch show` の intent.evidence.wrap_up.git.source_commit）。--disposition は付けない
kander move <task-id> done --result completed --dispatch-id <id> \
  --execution-epoch <epoch> --delivery-commit <wrap-up証拠の-source_commit>
```

- **リプレイセーフ**：受領コマンドの再試行は `replayed: true` と元のレシートを返し、余計な処理や版数増加を起こしません。
- **認可ガード**：不整合なディスパッチ ID や古いエポックでは状態遷移をコミットできません。
