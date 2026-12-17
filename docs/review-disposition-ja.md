# レビューの処置と完了ゲート

> Historical translation: the report-format section below describes the former strict protocol. For current schema 2 behavior, `review interpret`, and pending-interpretation gates, use the [English specification](review-disposition.md#receiver-interpretation). Existing schema 0/1 evidence is unchanged.

本文書では、Kander のコードレビューライフサイクル、構造化された指摘事項（Findings）の管理、作成者による処置（Author Disposition）の追跡、および完了ゲート（Completion Gate）の検証メカニズムについて説明します。

`internal/board` はデータモデル、永続化の解析、制御された公開、純粋な構造検証を担当し、`internal/review` は CLI コマンド、Reviewer プロンプトの組み立て、Git 検証を提供します。`board` が `review` に逆依存することはありません。

---

## 1. 概要とワークフローパイプライン

アクティブなすべてのタスクカードは、`done` に移動する前に明示的なレビュー計画を完了する必要があります。レビューをスキップまたは適用外とする場合でも、明示的な評価記録を封印する必要があります。

```text
+-------------+      +---------------+      +-------------------+
| レビュー計画 | ---> | Reviewer 実行 | ---> | 構造化指摘の抽出  |
| Review Plan |      | Reviewer Run  |      | Extract Findings  |
+-------------+      +---------------+      +-------------------+
                                                      |
                                                      v
+-------------+      +---------------+      +-------------------+
| バッチクローズ| <--- | 対象コミット前進| <--- |  作成者の処置/修正|
| Batch Close |      | Advance Target|      | Author Disposition|
+-------------+      +---------------+      +-------------------+
      |
      v
+-------------+
| "done" へ移動|
+-------------+
```

1. **レビュー計画（Review Plan）**：必須ロール（`PMQA`、`Security`）とバッチのコードベースラインを策定。
2. **Reviewer 実行（Reviewer Run）**：独立した Agent がレビューを実行し、構造化された指摘ブロックを出力。
3. **割り当て（Assignment）**：各指摘事項を特定のタスクカードに明示的に割り当て。
4. **作成者の処置（Author Disposition）**：タスクの所有者（OWNER）が修正または確認を行い、Commit SHA と検証証拠を提出。
5. **対象コミットの前進（Target Advance）**：修正コミットに伴いバッチの対象コミットを前進。
6. **バッチクローズ（Batch Close）**：全要件の合格または機械的検証が完了したらバッチを閉じ、`move done` をアンロック。

---

## 2. 実行サイクルと計画

カードを `done` に移動するには、封印済み（`sealed: true`）のレビュー計画が必要です。空のレビューインデックスは決して合格を意味しません。

この節と第 5、6 節の判定（サイクルの再バインド、削除された required バッチ、リカバリー記録、メンバーの義務、計画の拡張、バッチの対象の前進、ビューの集約、クローズと解決）は、生成された決定カーネル `internal/statemachine/reviewobligation` と `internal/statemachine/reviewplan` が行います。その Lean 定義と証明は `formal/` にあります。[形式検証](formal-verification.md) を参照してください。ボードは永続化された記録をカーネルの状態に投影し、カーネルが受け入れた結果を永続化します。ここで説明する動作は変わりません。

### 計画管理コマンド

```sh
kander review plan <絶対作業ディレクトリ> <絶対パス-plan.json>
kander review extend-plan <絶対作業ディレクトリ> <絶対パス-extension.json>
kander review progress <絶対作業ディレクトリ> <task-id>
```

CWD 引数にはワークツリーの絶対パスを指定します。クライアントはシンボリックリンクを解決してパスを正規化し、ローカルで Git を検査します。`review plan` の JSON の `cwd` も同じディレクトリを指す絶対パスが必要です。`board.SameReviewCWD` は Windows では大文字小文字とスラッシュの向きを区別せず、POSIX では大文字小文字を区別します。サーバーは計画、実行、クローズの証拠に `project:<id>` を保存するため、クライアントごとに異なるローカルパスを使えます。

### 単一バッチ計画の例

```json
{
  "schema": 1,
  "sealed": true,
  "plan_id": "implementation-cycle",
  "author": "coordinator",
  "basis": "確定済みタスクおよび当リポジトリの AGENTS.md 規約",
  "cwd": "/absolute/group-worktree",
  "report_language": "ja",
  "task_ids": ["20260907-example-task"],
  "batches": [{
    "batch_id": "batch-one",
    "task_ids": ["20260907-example-task"],
    "base": "<完全な-base-sha>",
    "target_commit": "<完全な-target-sha>",
    "requirements": {
      "PMQA": "required",
      "Security": "N/A: 当リポジトリの AGENTS.md により Security ロールは免除"
    }
  }]
}
```

- **ロール構成**：標準的な計画では `PMQA` と `Security` の 2 ロールを使用します。過去の 4 ロールおよび 6 ロールの計画も引き続き読み取りとクローズが可能です。
- **N/A の取り扱い**：ロールが適用外の場合は、根拠を明記する必要があります（`N/A: <理由と規約上の根拠>`）。
- **非 Git プロジェクト**：すべてのロールが `N/A` の場合、`base` と `target_commit` は `"N/A"` と記述できます。いずれかのロールが `required` の場合は、完全な 40 桁 SHA が必須です。

### サイクルの再バインド（Rebinding）

`kander move <id> working --owner <agent> --decision <reference>` によって `STARTED_AT` が変更された場合、計画全体の状態は `requirements-needed` になります。`review/` からの回収には `--decision` が必要です。
- `kander review progress` は変更されたメンバー全員の `rebind_cycles` を出力します。
- `extend-plan` に `rebind_cycles` を渡すことで、新しいサイクルをアトミックに再バインドします。過去の実行履歴や作成者の処置記録はすべて保持されます。

```json
{
  "plan_id": "implementation-cycle",
  "expected_revision": 1,
  "author": "coordinator",
  "basis": "新しい OWNER が指定されました。グループ全体のレビュー義務はすべて保持されます",
  "rebind_cycles": {"20260907-example-task": "<progress が返した現在のサイクルダイジェスト>"}
}
```

メンバーの全バッチがクローズした後に再バインドすると、新しい実行サイクルをレビューするバッチがありません。計画は `cycle_batch_from` に新しいサイクルをレビューできる最初のバッチの位置を記録します。メンバーの最初の未クローズのバッチ、または計画の末尾です。その位置以降にバッチがなければ `kander move <id> done` は拒否するため、その未クローズのバッチを削除すると再びバッチが必要になります。`kander review progress` は `pending` に `cycle-batch:<task-id>` を、`task_id` 付きのアクション `append-cycle-batch` を示します。`extend-plan` の `batch` でバッチを 1 つ追加してください。封印済みの計画は、そのようなメンバーを含むバッチだけを受け付けます。このバッチも通常のチェーン規則に従います。`previous_batch_id` は最後のバッチで、`base` はそのクローズ時の目標です。実際にレビューするか、明示的な N/A の手順で全ロールを `N/A: <理由と規則の根拠>` にできます。メンバーのバッチが開いている間の再バインドには、そのバッチが計画に残る限り新しいバッチは不要です。そのバッチは新しいサイクルでクローズするためです。

`done/` のメンバーは変わりません。他のメンバーの後続バッチ、そのメンバーを含まない未クローズのバッチ、他のメンバーの再バインドは、`check`、coordinator のミラー、完了済み wrap-up を変更しません。完了済み wrap-up は当時の計画の終点に結び付いたままです。

### run のサイクル束縛

`run.json` とサイドカーは `member_cycles` を記録します。run 作成時の各メンバーの実行サイクルです。新しいクローズには、残っている全メンバーの現在のサイクルの結論 run が必要です。別のサイクルの run は未クローズのバッチをクローズできず、バッチに残るため、計画で隠すこともできません。計画が取り込んだバッチも、再バインド時に未クローズだったバッチも同じです。`kander review close` は run、ロール、メンバー、バッチを示して拒否します。`kander review progress` は `pending` に `stale-run:<バッチ>/<ロール>/<メンバー>` を、アクションに `rerun-current-cycle` を示し、`kander move <id> done` も同じ項目で拒否します。

出口は 2 つです。新しいコミットで `--advance-file` と `--previous-run-id` を使ってロールを実行します。チェーンは古いサイクルから始まってよく、先頭が現在のサイクルをレビューします。または同じコミットでロールを実行し、`superseded_runs` で古い run を置き換えます。どちらでも古い run の finding は拘束力を保ちます。

クローズ済みバッチは有効なままで、その run に現在の束縛は不要です。束縛のない run は古いバイナリのものです。サイクルが変わっていない場合、つまりメンバーの実行チェーンが `emptyCycle` を除いて 1 つのサイクルしか持たない場合にのみ、未クローズまたは取り込まれたバッチの証拠になります。これは破壊的変更です。古いサイクルの run はゲートを満たさなくなり、レビュー途中で reclaim したカードはアップグレード後にもう一度レビューが必要です。

### 削除された required バッチ

`required` ロールを持つバッチを削除しても、そのレビューは終わりません。計画は `drop_obligations` に、バッチ、ロール、`working/` または `review/` にいたメンバー、どの位置からのバッチが数えられるかを記録します。後の削除は以前の記録を保ちます。N/A バッチの削除は何も記録しません。

- 後続バッチがメンバーを含み、ロールを要求し、クローズすると、そのメンバーの記録は終わります。N/A は数えられず、メンバーを含まないバッチはそのメンバーには数えられません。除外されたメンバーに義務はありません。
- ロールを要求しメンバーを含む後続バッチがない間、`seal` は拒否します。そのバッチは seal と同じリクエストで追加できます。done はクローズを待ちます。
- `kander review progress` は `pending` に `dropped-review:<メンバー>/<ロール>` を、アクションに `append-required-batch` を示します。`kander move <id> done` も同じ項目で拒否します。
- `drop_batches` は任意の `decision`（ユーザー決定の参照）を受け取り、その場合は記録しません。空白のみは決定なしとして扱います。
- 後から `release_obligation`（`{"kind": "dropped", "task_ids": [...]}`）と `decision` で記録を終えることもできます。シール済みの計画でも受け付け、シールは保たれます。記録のないメンバーは拒否されます。
- どちらの `decision` も `plan-history` に残ります。`--decision` と同様に、Kander はユーザーの決定か検証できません。どちらも復旧の義務も、新しい実行サイクルに必要なバッチも終わらせません。
- 計画は `dropped_roles` にも、削除した各バッチがメンバーに要求したロールをメンバーごとに記録します。この記録は `decision`、解除、後続バッチのクローズの後も残ります。リセットはレビュー証拠を無効にするためです。メンバーをリセットすると、これらのロールは復旧の義務に加わるので、削除とリセットの順序で結果は変わりません。

### 計画がないときの復旧

計画のないメンバーに `kander coordinator recover` を実行すると、`plan_id` が空の `recovery-reviews/<task-id>.json` を書きます。記録のロールは後で作成する計画から取り、後の削除が計画から外したロールは `decision` 付きでも記録に残ります。

- ロールが 1 つ以上あるとき、各ロールにはメンバーを含みロールを要求するクローズ済みバッチが必要で、その結論 run は現在のサイクルの run でなければなりません。N/A は数えられず、`release_obligation` は拒否されます。
- ロールがないとき計画はすべて N/A で、`release_obligation`（`{"kind": "recovery", "task_ids": [...]}`）と `decision` でユーザー決定を記録するまで `kander move <id> done` は拒否します。この決定は記録と `plan-history` に残ります。代わりに required バッチを追加しても解除でき、シール済みの計画もそのバッチを受け付けます。

計画のあるメンバーのリセットの規則は変わりません。記録は計画のロールとそのメンバーの `dropped_roles` を示し、その位置以降のクローズ済みバッチだけが解除します。`release_obligation` は適用されません。

復旧の義務が残る間、`kander review progress` は `recovery-review:<メンバー>` と、足りないロールごとの `recovery-role:<メンバー>/<ロール>` を示します。`kander move <id> done` は同じ項目で拒否します。

復旧の義務はそのメンバーだけを拘束します。`done/` のメンバーと、`done/` から `archived/` に移ったメンバーは、義務を解除してゲートを通過しており、新しいバッチにも入れません。そのため `kander review progress` はそのメンバーの復旧の義務も `append-cycle-batch` も示さず、他のメンバーの後続バッチが計画にロールを加えても、そのためにそのメンバーが阻止されることはありません。

### メンバー除外（Member Exclusion）

`kander move` が plan または task group のメンバーを `archived/` か `trash/` に移すと、同じトランザクションで `exclusions/<task-id>.json` を書きます。内容は除外 ID、計画、task group、移動元と移動先の状態、結果、実行サイクル、理由、決定の参照です。このレコードを書くのはこの move だけで、どちらの状態にも戻り道がないため、レビューを逃れるために偽造できません。`done/` から `archived/` への移動は書きません。`done/` から `trash/` への移動は書きます。そのカードはもう納品済みとして数えないためです。

- 計画、バッチ、クローズ、割り当て、解釈、レガシーマップの書き込みは、除外メンバーと全アーカイブ済みメンバーのコピーをスキップし、検証もそれらのコピーを比較しません。既存のコピーはそのまま残ります。
- 封印は除外メンバーをスキップします。バッチがそのメンバーを再び含むことはできないため、バッチに含まれる必要はなく、残りのメンバーは計画を封印できます。これは `add_members` で加わったメンバーにも、計画の作成時から含まれていたメンバーにも当てはまり、離れる前にバッチが含んでいたかどうかは問いません。
- ゲートの免除は除外メンバーだけです。その実行サイクルは再バインド不要で、完了の検証は残りのメンバーを対象にします。`done/` の後にアーカイブされたメンバーは自身の事実を保ち、免除されません。ただし復旧の義務はなくなります（「計画がないときの復旧」を参照）。
- 新しい run はバッチに残るメンバーを指定します。除外前に準備された run は除外メンバーにコピーを書かず（`skipped_members`）、他のメンバーについて確定します。同じ ID の再試行はその run のメンバーを保ちます。メンバーのいないバッチはクローズしません。未処理の `withdrawn` レコードを通してのみ他のメンバーを阻止します。チェーンはそれを飛び越え、wrap-up の証拠はメンバーのいる最後のバッチで終わります。
- 除外メンバーに割り当てられた finding は、`withdrawn` レコードが書かれるまで集約、前進、クローズを阻止します（「ステータス遷移ルール」を参照）。レコードがない finding、または最新ステータスが `confirmed` か `unverifiable` の finding は未処理です。最新ステータスが `fixed`、`rejected`、`deferred`、`waived`、`withdrawn` なら未処理ではありません。メンバーが残っていないバッチでは、このような finding はレコードが書かれるまで他のメンバーの `kander move <id> done` を阻止します。レコードの記入にそのバッチのクローズは不要です。カードがすでに `done/` にあれば、後で他のメンバーが抜けても影響はありません。新しい割り当ては除外メンバーを拒否するため、このようなバッチで割り当てられなかった finding にレコードは不要で、何も阻止しません。
- `kander coordinator reconcile` は move が書いた終了状態だけを受け付けます。`RESULT: completed` でアーカイブされたメンバーには `done/` の事実である `FINISHED_AT` が必要です。保存された実行チェーンを持つメンバーには、状態、結果、実行サイクルがカードと一致する除外レコードが必要です。保存されたチェーンのないメンバーは結果フィールドのみ検証します。

### 段階的なマルチバッチ計画（Multi-Batch Planning）

段階的に納品する場合：
1. 初期化時は `"sealed": false` とし、第 1 バッチのみを指定します。
2. `batch-one` のクローズ後、`extend-plan` を呼び出して `batch-two` を追加します。
3. 最終バッチで `"seal": true` を指定して計画を封印します。

```json
{
  "plan_id": "implementation-cycle",
  "expected_revision": 1,
  "author": "coordinator",
  "basis": "前のバッチがクローズされたため、次のバッチの納品を受け入れます",
  "seal": true,
  "batch": {
    "batch_id": "batch-two",
    "previous_batch_id": "batch-one",
    "task_ids": ["20260907-example-task"],
    "base": "<前のバッチでクローズされた target-sha>",
    "target_commit": "<次のバッチの target-sha>",
    "requirements": {
      "PMQA": "required",
      "Security": "N/A: プロジェクト規約"
    }
  }
}
```

---

### 配信なしバッチ

配信コミットのないカード（検証カードや調査カード）には、守るべきレビュー済みパッチがありません。次の 3 つをすべて満たすバッチが**配信なしバッチ**です。`base` と `target_commit` が同じ完全な SHA であること、`required` のロールがないこと、非 Git の `N/A` バッチではないこと。計画を作るとき、両方にコマンドの CWD のリポジトリの `HEAD` を使い、すべてのロールを `N/A: <理由とルール根拠>` にします。

配信のあるバッチは厳格なクローズ検査を保ちます。コマンドの CWD のリポジトリの `HEAD` が target と等しく、ワークツリーがクリーンであることです。配信なしバッチは代わりに次の検査を受けます。

- target がコマンドの CWD のリポジトリの `HEAD` またはその祖先であること（`git merge-base --is-ancestor <target> HEAD`）。クローズの他の Git 検査の前後に 1 回ずつ行います。target が履歴にない場合は、target と観測した `HEAD` を示して失敗し、何も書き込みません。
- ワークツリーに未コミットの変更があってもよく、`HEAD` が進んでいてもかまいません。たとえば他のカードがその CWD のブランチに統合された場合です。
- 新しいバッチが配信なしバッチの場合、`review plan` と `batch` 付きの `review extend-plan` も同じ祖先検査を行います。他のブランチから取った target は、計画作成時に失敗します。

クローズ記録には観測した事実を残します。`git.head` は引き続きバッチの target と等しく、`git.observed_head` はクローズ時のコマンドの CWD のリポジトリの `HEAD`、`git.no_delivery` は `true` です。2 つの新フィールドは他のクローズ記録には出力されないため、以前のクローズ記録は再エンコードしてもバイト列が変わりません。board、`kander check`、`move done` は、配信なしバッチで、完全な SHA の `observed_head` を伴う印だけを受け付けます。配信のあるバッチのクローズ記録に同じフィールドがあるとゲートは失敗します。印のないクローズ記録は、どのバッチでも引き続き有効です。この変更より前の Kander は、新フィールドを持つクローズ記録を読めません。

サーバーモードでは、これらの Git 検査をクライアントが、渡された CWD のリポジトリで実行します。サーバーは Git を実行せず、計画を `project:<id>` という識別子で保存するためです。クライアントはクローズリクエストと証拠（`no_delivery` と `observed_head` を含む）を一緒に送ります。サーバーは印を信用しません。board は配信なしバッチでないバッチの印を拒否するので、クライアントを使わずに作ったリクエストも拒否され、何も書き込まれません。ワイヤープロトコルのバージョンは変わりません。以前のバージョンのサーバーは、この 2 つの証拠フィールドと下の `retarget_batches` を未知のフィールドとして拒否します。

### 未実行バッチの target の修正

誤った `base` や `target_commit` は、これまで直せませんでした。`drop_batches` は 1 つはバッチを残す必要があり、`sync_targets` はバッチの target を計画に写すだけで、計画を 2 回作ることもできません。`retarget_batches` は、run、前進、クローズのいずれもない計画済みバッチの両方の値を修正します。封印済みの計画（封印は保たれます）でも、すでに aggregate したバッチでも受け付けます。

```json
{
  "plan_id": "implementation-cycle",
  "expected_revision": 2,
  "author": "coordinator",
  "basis": "target が検証対象の 1 つ前のコミットになっていた",
  "retarget_batches": {
    "batch-one": {
      "previous_base": "<現在の base sha>",
      "previous_target": "<現在の target sha>",
      "base": "<新しい base sha>",
      "target": "<新しい target sha>"
    }
  }
}
```

- `previous_base` と `previous_target` は比較して交換する値で、バッチ記録と計画の現在の値と等しくなければなりません。新しい値は現在の値と異なる必要があります。4 つの値はすべて完全な SHA です。非 Git の `N/A` バッチは修正できません。
- コマンドの CWD のリポジトリで、`base` は `target` の祖先です。新しいバッチが配信なしバッチなら、target は `HEAD` またはその祖先でなければなりません。
- バッチチェーンは連続したままです。後のバッチの `base` は前のバッチの `target` と等しく、計画済みの後続バッチがあるバッチは `target` を変えません。先に `drop_batches` で後続を外すか、`base` だけを変えます。
- 1 つのトランザクションで、計画、各カード上の計画コピー、バッチ記録を更新します。計画の revision とバッチの revision はそれぞれ 1 上がり、`plan-history/<plan>/<revision>.json` に以前の計画と、作成者と根拠付きのリクエストが残ります。
- バッチが aggregate 済みでクローズされていない場合、同じトランザクションで集約ビューとカード上のコピーを書き直します。バッチの revision が変わるため、古い `view_hash` ではクローズできません。`review aggregate` を再実行し、新しいハッシュで `review close` します。最小の N/A シーケンスでクローズ時に初めて誤りが分かった場合も、これで回復できます。
- この操作は他の `extend-plan` 操作と排他です。run、前進、クローズのあるバッチでは失敗し、何も書き込みません。

### 開始済みのメンバーを封印前の計画に加える

グループの計画は、レビューの準備ができたメンバーが開始した時点で作成でき、グループの最後のメンバーを待つ必要はありません。`add_members` は、計画が封印されていない間に、後から開始したグループのメンバーを加えます。変わるのは計画のメンバー（計画の `task_ids`）だけです。どのカードがグループに属するかは変わらず、コーディネーターのチェックポイントがあるグループは新しいグループメンバーを受け付けません。グループ外の作業に依存するカードはこの方法では加えません。後続のグループに移すか `coordinator remove-member` で外し、アンカーの規則は変わりません。

```json
{
  "plan_id": "implementation-cycle",
  "expected_revision": 2,
  "author": "coordinator",
  "basis": "3 番目のメンバーが開始した",
  "add_members": ["20261118-third-member-task"]
}
```

- 新しいメンバーはすべて `working/` または `review/` にあり、計画のメンバーと同じ空でない `TASK_GROUP` を持ち（メンバーに共通のグループがない計画、たとえば独立した 1 枚のカードの計画は受け付けません）、どの計画にも属さず、メンバー除外記録がなく、計画外のバッチに run がなく、計画の `report_language` と同じ言語でレポートします。
- 同じトランザクションでグループ全体を検査します。別の未封印の計画に除外されていない非終端のメンバーが残っていると追加を拒否します。候補の実行はこの計画のバッチに属する必要があります。既存メンバーについて解決済みの計画外バッチも例外ではありません。どの計画にも属さず、除外されていない他の非終端メンバーには実行記録が一つもないことが必要です。放棄された実行も検査します。
- この計画の競合は新しい計画の作成も阻止します。作成時の封印、単独の `seal`、`batch` 追加時の封印のいずれも、除外されていない非終端カードに計画へのポインターがなければ拒否します。開始済みのカードは `add_members` で追加します。封印を保留する必要がない未開始のカードはユーザーの決定後に `kander coordinator remove-member` で外します。
- 計画が封印されていないこと、`expected_revision` が計画の revision と等しいことが必要です。リストは空にできず、有効なタスク ID でなければなりません。この操作は `resolve_batch` を含む他のすべての `extend-plan` 操作と同時に使えません。
- 1 つのリクエストは 1 つの判断です。1 枚でも条件を満たさなければ何も書かず、エラーにそのカードと満たされない条件を示します。
- 1 つのトランザクションが、`task_ids` のカード、各新メンバーの現在の実行サイクル（計画と `tracked-cycles/<id>.json`）、計画ポインタ `task-plans/<id>.json` を記録し、コピーを受け取るすべてのメンバーの計画コピーを書き直します（除外済みまたはアーカイブ済みのメンバーは古いコピーのままです）。計画の revision が 1 上がり、`plan-history/<plan>/<revision>.json` に加える前の計画とリクエストが残ります。
- 新しいメンバーは既存のどのバッチにも含まれないため、そのために未処理となるバッチはありません。他のメンバーと同じく、前のバッチがクローズした後に `batch` でそのメンバーを含むバッチを追加します。新しいメンバーを含む、除外されていないすべてのメンバーがいずれかのバッチに入るまで、`seal` は拒否されます。
- サーバーモードではリクエストはサーバーで実行されます。開始済みの新メンバーそれぞれの保持者は、開始済みの計画メンバーの保持者と同じく、`kander review confirm` で同じ公開内容を確認します。クライアントより先にサーバーをアップグレードしてください。古いサーバーは未知のフィールド `add_members` を拒否します。

---

### 計画外バッチの処理

メンバーが計画外バッチに run を持つと、`kander check`、`kander review progress`、`kander move <id> done` は `unplanned execution batch: <batch-id>` で失敗します。現在のバイナリはバッチの作成前にその run を拒否しますが、古いバイナリが残した run はボードに残ります。後続バッチの base は先行バッチのクローズ時の目標と一致する必要があるため、このバッチはチェーンに入れません。代わりに `extend-plan` の `resolve_batch` で受け入れます。

このリクエストは単独の操作で、`extend-plan` の他の操作とは排他です。CWD は計画のワークツリーです。封印済みの計画も受け付け、封印は維持されます。計画の `batches`、計画外 run、バッチレコード、`reviews/<run_id>/`、`REVIEWS` の行は変わりません。`covering_batch_id` はこの計画のクローズ済みバッチ 1 つで、計画外バッチの範囲を含み、その required ロールと計画に残るメンバーをすべて含む必要があります。範囲が 2 つのクローズ済みバッチにまたがる場合は拒否します。`findings` は全 run の全 finding を挙げます。must-fix の finding は `fixed`、または `decision`（ユーザー決定の参照）付きの `rejected` です。`fix_commit` は run のコミットの厳密な子孫で、そのロールの結論 run のコミットかその祖先です。

計画は `resolved_batches` に、バッチのリビジョン、全 run ID とレポートハッシュ、検証済みの Git の辺を記録します。`plan-history` にも同じ記録が残ります。ゲートはこれらの条件を現在のレコードで再検証するため、run の追加やリビジョンの変更は再び失敗します。実行サイクルの再バインドは、この処理の後で行います。条件の全文は [英語版](review-disposition.md#unplanned-batch-resolution) を参照してください。

まだ計画を持たないカードは、どの計画にも属さないバッチでレビューを実行できます。その run はカードの受け入れを妨げます。そのカードを含む新しい計画の作成は `unplanned execution batch: <batch-id>` で失敗し、`extend-plan` の `add_members` は `<task-id> has a run in batch <batch-id>, which no batch of plan <plan-id> names` を含むエラーでカードを拒否します。バッチの処理も破棄もこの拒否を解除しません。新しい計画と追加メンバーは `resolved_batches` を参照せず、受け入れでは破棄済みの run も数えます。解決策は、最初のバッチがそのバッチを指名し、バッチレコードと完全に一致する新しい計画を作ることです。メンバー（そのカードのみ）、`base`、`target_commit`、`requirements`、レポート言語が同じでなければならず、異なる束縛は `existing batch/plan mismatch` で失敗します。新しい計画は run が破棄済みかどうかに関係なくそのバッチを受け入れるため、`add_members` に拒否されたカードもこの方法で自分の計画に入れます。

## 3. 構造化された指摘とレガシーレポートのマッピング

各 Reviewer Agent のレポート末尾には、以下の独立したコードブロックを必ず 1 つ出力する必要があります：

````text
```kander-findings
{
  "FINDINGS": [{
    "id": "PM-01",
    "tier": "medium",
    "text": "指摘事項の完全な原文",
    "evidence": "file.go:42; 具体的な発生条件と影響"
  }],
  "NON_BLOCKING": []
}
```
````

### 検証ルール

- **配列の必須性**：`FINDINGS` と `NON_BLOCKING` の両配列が必須です。
- **重要度レベル**：
  - `FINDINGS`（ブロッキング障害）：`blocking`, `high`, `medium` のみ。
  - `NON_BLOCKING`（非ブロッキング提案）：`low`, `recommend`, `suggest` のみ。
- **ID の一意性**：両配列を通じて ID はグローバルに一意でなければなりません。
- **系譜の追跡（Lineage）**：前のラウンドから引き継がれた指摘は、直前の親を明示する必要があります：
  ```json
  "lineage": {"run_id": "前回の run_id", "finding_id": "PM-01"}
  ```
- **機械的修正**：オプションで `mechanical: "documentation" | "dead-code" | "redundant-test"` を指定可能。

### レガシーな非構造化レポートのマッピング

旧形式のレポート（`findings_schema = 0`）は、以下のコマンドで手動マッピングを行います（元ファイルは上書きされません）：

```sh
kander review map-legacy <絶対作業ディレクトリ> <マッピングファイル.json>
```

マッピング内の行番号と引用文は、元のレポートと一字一句一致している必要があります。

---

## 4. 指摘の割り当てと作成者の処置記録

```sh
kander review assign <絶対作業ディレクトリ> <割り当て.json>
kander review disposition <絶対作業ディレクトリ> <処置記録.json> <期待されるカード版番号>
kander review aggregate <絶対作業ディレクトリ> <batch-id>
```

### 割り当て（Assignment）

指摘事項は対象タスクカードに明示的に割り当てる必要があります：

```json
{
  "run_id": "pm-first",
  "batch_id": "batch-one",
  "author": "coordinator",
  "basis": "タスクの変更範囲に基づいて割り当て",
  "items": {
    "PM-01": ["20260907-example-task"]
  }
}
```

### 作成者の処置記録（Author Disposition）

タスクの現在の `OWNER` が、割り当てられた指摘に対して処置を提出します：

```json
{
  "record_id": "pm01-author-first",
  "run_id": "pm-first",
  "finding_id": "PM-01",
  "batch_id": "batch-one",
  "task_id": "20260907-example-task",
  "author": "codex",
  "report_hash": "<report.md の SHA-256>",
  "original": "指摘のテキストと完全一致する原文",
  "status": "fixed",
  "basis": "対象ソースコードおよび実際の呼び出し経路で検証済み",
  "fix_commit": "<完全な修正-sha>",
  "verification": "go test ./internal/auth -v"
}
```

### ステータス遷移ルール

| 処置ステータス | 適用対象 | バッチクローズをブロックするか？ | 説明 |
|---|---|---|---|
| `confirmed` | ブロッキング | **はい** | 確認済み、修正待ち。 |
| `unverifiable` | ブロッキング | **はい** | 再現不可。 |
| `fixed` | ブロッキング / 非ブロッキング | いいえ | `fix_commit`（target より厳密に後）と `verification` 検証結果が必須。 |
| `rejected` | ブロッキング / 非ブロッキング | 未解決リストへ移動 | 客観的事実に基づく理由が必要。 |
| `waived` | Security のみ | いいえ | 担当エージェントが `accepted-risk` でリスクを受容する判断と根拠を記録する。 |
| `deferred` | 非ブロッキングのみ | いいえ | 延期理由が必要。 |
| `withdrawn` | 除外メンバーのみ | いいえ | オーケストレーターが書きます。`withdrawal.exclusion_id` と `withdrawal.decision` が必要。修正としては数えません。 |

`withdrawn` レコードは、除外カードのリビジョンを使って `kander review disposition` で提出します。オーケストレーターは `kander review progress <task-id>` から `exclusion_id` を取得します。その `pending` には未処理の `withdrawal:<run>/<finding>/<task>` も示されます。アーカイブ済みカードには書き込めないため、原本は台帳に保存します。集約ビューは `runs[].withdrawn` で、作成者の処置と分けて示します。

---

## 5. 前進、増分レビュー、バッチクローズ

### 1. バッチ目標の前進（Advance）

修正コミット完了後、バッチの目標コミットを前進させます：

```sh
kander review advance <絶対作業ディレクトリ> <前進リクエスト.json>
```

リクエストには `{batch_id, expected_revision, advance: {previous_target, target, reason, deliveries, foreign_commits}}` を含めます。Git 作業ツリーがクリーンである必要があります。

計画済みの後続バッチがある場合、どちらの入口も拒否します。後続バッチの base は変更できず、このバッチのクローズ時の目標と一致する必要があるためです。エラーは後続バッチを示します。`extend-plan` の `drop_batches` で削除してください。受け付けるのは run、前進、クローズのない末尾のバッチだけです。封印済みの計画は再び開き、バッチのレコードは残るため、同じ ID を別の base で戻すことはできません。クローズ後に新しい ID で次のバッチを追加し、再度封印してください。

このコマンドと `--advance-file` 付きの増分レビューは、割り当て済み finding に作成者の処置がない間は拒否します。機械的な項目も数えます。エラーは各 `task/run/finding` を示し、バッチも計画も変わりません。レコードのない割り当て済み finding は修正ラウンドが終わっていないことを意味し、目標の前進はそれを追い越してしまいます。

修正ディスパッチは通常 base 上の run に結び付きます。旧バイナリが修正ラウンドの終了前に前進させたバッチは回復できます。ディスパッチの base は現在の目標と一致し、参照する run はバッチの前進チェーン上の以前の目標にあってかまいません。チェーンは `batch.advances` のみから得られ、Git にはアクセスしません。

### 2. 増分レビュー（Incremental Review）

直前のラウンドを指定して増分レビューを実行します：

```sh
kander review [agent] --task <task-id> --batch-id <batch-id> --previous-run-id <run-id> <CWD> <base-commit> <commit> <role> <task-context>
```

注：`kander review --schema` および `kander review <plan|extend-plan|assign|disposition|interpret|map-legacy|advance|close|abandon> --schema` はプロジェクト未バインドでも入力スキーマを確認できます（`--json` で構造化出力）。各 JSON ファイル引数では `-` による `stdin` からの有界読み込みにも対応します（1 回の呼び出しにつき `-` は最大 1 つ）。

Reviewer のプロンプトには、前回のレポート、改ざん防止された処置記録、集約ビューが自動的に注入されます。

### 3. 機械的修正のクローズゲート（Mechanical Fix Closure）

機械的修正の各評価は `finding.run_id`、`record_id`、`task_id` で処置を一意に指定します。各ロールの結論 run で必須の指摘の最新の処置が機械的修正なら、評価がちょうど一つ必要です。重複、不足、余分な評価があるとクローズを拒否します。作成者はバッチを閉じる人と同じで、指摘 ID、レポートのハッシュ、修正コミット、分類は引用した証拠と一致する必要があります。

残りの修正が**すべて**機械的（コメントのタイポ修正、不要コード削除など）である場合、ゲートは Reviewer Agent を再起動せずに `passed_at` を進めることを許可します。

クローズリクエストには `mechanical` 検証配列が必要です：

- `paths`：この finding の修正で変更したファイル。ソート済みで重複のないリポジトリ相対パスを指定します。各ファイルは結論 run の commit からこの評価の `fix_commit` までに変更されている必要があります。絶対パスと `..` は禁止です。
- `diff_hash`：次のコマンドの stdout の小文字 SHA-256。各パスに `:(literal)` を付けます。
- `facts`：ロジック変更がないことを示す事実。`documentation` 評価がコードファイルを申告する場合、クローズ担当者が追加行はコメント変更のみと確認します。ツールは言語を横断して判定できません。

```sh
git diff --no-ext-diff --no-textconv --no-renames --binary --full-index --no-color <run-commit> <fix-commit> -- ':(literal)<path>'
```

mechanical 評価があるロールの**修正範囲**は、結論 run の `commit..passed_at` です。クローズ入口は既存の評価ごとのファイルとハッシュの検証後に、次を検証します：

- そのロールのすべての成功 run の最新の各 `fixed` 処置は、`fix_commit` が `passed_at` と同じか、その祖先である必要があります。非ブロッキング finding と以前の run も対象です。拒否時には run、finding、修正コミットを示します。`passed_at` を訂正するか、増分レビューを実行します。
- 各修正範囲の全変更ファイルを、リクエスト内の**全** mechanical 評価の `paths` の和集合がカバーする必要があります。他のロールの評価も含みます。範囲の diff にパスフィルターは付けません。拒否時にはその範囲の未申告ファイルをすべて示します。申告を補完するか、増分レビューを実行します。
- `dead-code` または `redundant-test` 評価のファイルは、そのロールの全修正範囲で追加行がゼロである必要があります。同じファイルをリクエスト内のいずれかの `documentation` 評価も申告している場合は免除します。`git diff --no-ext-diff --no-textconv --no-renames --ignore-space-change --numstat -z` を使い、空白量の変更を無視し、バイナリ変更は追加行ありと扱います。拒否時には追加行があるファイルを示し、増分レビューを要求します。`documentation` の免除は申告したパスだけに適用します。

これらの拒否ではクローズ記録を書きません。拒否された範囲は、`kander review --task <task-id> --batch-id <batch-id> --previous-run-id <結論-run-id> <CWD> <base> <target> <role> <task-context>` でそのロールの増分レビューを実行します（必要なら先にバッチ目標を進めます）。新しい run を結論に使うと、以前の mechanical 修正には同じ run の評価が不要になります。新検証はクローズ入口だけに適用します。過去の `VerifyClosedReviewGit` は申告パスで絞った diff とハッシュの既存検証を維持し、`ReviewMechanicalGit` と `closed.json` の保存形式は変わりません。

### 4. バッチのクローズ（Close Batch）

すべての実行結果と処置記録を集約してクローズします：

```sh
kander review aggregate <作業ディレクトリ> <batch-id> > /tmp/batch-view.json
kander review close <作業ディレクトリ> <クローズリクエスト.json>
```

```json
{
  "batch_id": "batch-one",
  "expected_revision": 2,
  "view_hash": "<aggregate 出力の SHA-256>",
  "author": "coordinator",
  "roles": {
    "PMQA": {
      "run_id": "pmqa-fixed",
      "passed_at": "<完全な-sha>",
      "basis": "規約と品質判定を1項目ずつ検証"
    }
  },
  "resolved_failures": {},
  "opinions": []
}
```

配信のあるバッチは、target がちょうど `HEAD` でワークツリーがクリーンなときだけクローズできます。配信なしバッチは、`HEAD` が target を含んでいればクローズでき、ワークツリーに未コミットの変更があってもかまいません。詳しくは[配信なしバッチ](#配信なしバッチ)を参照してください。

---

## 5.5 並行重複とルート実行の取り下げ

必須ロールの成功した実行はすべて結論チェーン（結論の実行とその `previous_run_id` の祖先）上になければなりません。唯一の例外は任意の `superseded_runs` に載せた実行で、並行重複または取り下げたルート実行です。

```json
"superseded_runs": {
  "pmqa-twin": {"replacement": "pmqa-fixed", "basis": "pmqa-first と同じコミットで並行起動"},
  "pmqa-old-root": {"replacement": "pmqa-fixed", "basis": "元の reviewer は使用不可", "decision": "<ユーザー決定の参照>"}
}
```

- `decision` がない場合、受け付けるのは並行重複だけです。チェーン上に同じコミット、reviewer、前任を持つ実行があるか、前任が取り下げ済みで、結論の実行と同じコミットと reviewer を持つ場合です。
- `decision` がある場合、チェーンに入れないルート実行と、前任がそのようなエントリを持つ実行も取り下げられます。各実行に個別のエントリが必要です。結論チェーンから分岐した実行は対象外です。Kander は参照を記録するだけで検証しません。
- 各エントリは、取り下げた実行のコミットが代替実行のコミットの祖先であるという Git の主張を追加します。
- エントリはクローズ記録に残ります。取り下げた実行の原本、finding、失敗レコードは残り、クローズを拘束し続けます。

---

## 6. 完了ゲートの検証基準

`kander move <task-id> done` 実行時の厳格な検証項目：
1. **計画の封印**：レビュー計画が `"sealed": true` であること。
2. **全バッチの完了**：すべてのバッチが有効なロール結論でクローズされていること。メンバーのいないバッチは除きます（未処理の `withdrawn` レコードだけが残ります）。新しいクローズにはクローズ時点の現在のサイクルの結論が必要で、クローズ済みバッチはサイクルが変わっても有効です。全バッチのクローズ後に再バインドされたメンバーには後続のバッチが必要です。削除の義務と復旧の義務が解除されていること。
3. **ブロッキング障害なし**：すべてのブロッキング指摘が `fixed` または正当な `waived` であること。
4. **Git 祖先関係**：合格コミットおよび修正コミットが最終納品コミットの直系の祖先であること。
5. **アーティファクトの整合性**：ローカル台帳のハッシュとコピーが完全一致していること。除外メンバーとアーカイブ済みメンバーのコピーは比較しません。
