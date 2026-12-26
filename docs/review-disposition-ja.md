# レビューの処置と完了ゲート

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
2. **Reviewer 実行（Reviewer Run）**：独立した Agent がレビューを実行し、完全なレポート（構造化指摘ブロック付きを推奨）を返却。
3. **割り当て（Assignment）**：各指摘事項を特定のタスクカードに明示的に割り当て。
4. **作成者の処置（Author Disposition）**：タスクの所有者（OWNER）が修正または確認を行い、Commit SHA と検証証拠を提出。
5. **対象コミットの前進（Target Advance）**：修正コミットに伴いバッチの対象コミットを前進。
6. **バッチクローズ（Batch Close）**：全要件の合格または機械的検証が完了したらバッチを閉じ、`move done` をアンロック。

---

### 却下根拠と残件台帳

作成者が提出する `rejected` 記録では、根拠の区分を指定できます。`ground: factual` は指摘自体が誤りであること、`ground: scope` は指摘が正しくても当カードで修正すべき範囲外であることを示します。他のステータスではこのフィールドは拒否されます。カードが `done` に移るとき、同一トランザクションが最新の処置が `unverifiable`、`waived`、`deferred`、または `ground: scope` の `rejected` である指摘をプロジェクトの残件台帳へ複製します。台帳の有効化後に開始されたカードは `move done` 前に完了記録（`kander residual record`）も必要です。詳しくは [Distributed server](distributed-server.md#residual-ledger) を参照してください。

## 2. 実行サイクルと計画

カードを `done` に移動するには、封印済み（`sealed: true`）のレビュー計画が必要です。空のレビューインデックスは決して合格を意味しません。

この節と第 5、6 節の判定（サイクルの再バインド、削除された required バッチ、リカバリー記録、メンバーの義務、計画の拡張、バッチの対象の前進、ビューの集約、クローズと解決）は、生成された決定カーネル `internal/statemachine/reviewobligation` と `internal/statemachine/reviewplan` が行います。その Lean 定義と証明は `formal/` にあります。[形式検証](formal-verification.md) を参照してください。ボードは永続化された記録をカーネルの状態に投影し、カーネルが受け入れた結果を永続化します。ここで説明する動作は変わりません。

### 計画管理コマンド

```sh
kander review open <絶対作業ディレクトリ> <task-id> --role PMQA=<requirement> --role Security=<requirement> [--base <完全な-SHA>] [--requirement-decision <ROLE>=<decision-id>]...
kander review plan <絶対作業ディレクトリ> <絶対パス-plan.json>
kander review extend-plan <絶対作業ディレクトリ> <絶対パス-extension.json>
kander review extend-plan --seal <絶対作業ディレクトリ> <plan-id>
kander review progress <絶対作業ディレクトリ> <task-id>
kander review --schema
kander review <plan|extend-plan|assign|disposition|dispose|interpret|map-legacy|advance|close|abandon> --schema
```

`--schema` は対象コマンドのフィールド、必須フラグ、型、許可値、説明を表示します（`--json` で構造化 JSON を出力）。プロジェクトのバインド、ワークツリー、JSON ファイルは不要で、ボードへの書き込みも行いません。`review` の証拠系サブコマンドの全 JSON ファイル引数（および `kander review` の `--requirements-file` / `--advance-file`。1 回の呼び出しにつき `-` は最大 1 つ）は `-` を受け付け、`stdin` から有界に JSON を読み込みます。拡張ファイルは `cwd` や `report_language` などの未知フィールドを拒否します（これらは計画ファイルの項目です）。

CWD 引数にはワークツリーの絶対パスを指定します。クライアントはシンボリックリンクを解決してパスを正規化し、ローカルで Git を検査します。`review plan` の JSON の `cwd` も同じディレクトリを指す絶対パスが必要です。`board.SameReviewCWD` は Windows では大文字小文字とスラッシュの向きを区別せず、POSIX では大文字小文字を区別します。サーバーは計画、実行、クローズの証拠に `project:<id>` を保存するため、クライアントごとに異なるローカルパスを使えます。

`review open` と `extend-plan --seal` は共有ハンドオフチェーン外の単一カード向けクライアント短縮形です。内部では `plan` および `extend-plan` と同一のリクエストを送るため、サーバー処理・保存計画・各種ゲートは変わりません。

- `review open` は、`working/` にあり有効なクレームを持つカードと、少なくとも 1 つの `required` ロールを必要とします。計画 ID は `open-` に実行サイクルの先頭 32 桁の 16 進文字列を繋いだもの、バッチ ID はさらに `-b1` を付けたものになり、同一サイクルでの再実行は既存計画を `created: false` で返します。作成者はクレーム所有者、ベースは記録済み開始ベースラインまたは `--base`、ターゲットは `HEAD`、レポート言語はカードから取得します。両ロールが `N/A` の場合は拒否され、`review skip` の使用を求めます。
- `extend-plan --seal` は計画を読み取り、現在のリビジョンを送って `seal` のみを設定します。

単一カードに関わる `open`、`plan`、`extend-plan`、`assign`、`disposition`、`dispose`、`interpret`、`advance`、`abandon`、`close`、`finish`、`skip` の各書き込みは新しい `card_revision` を返すため、次の書き込み前に `kander show` を実行し直す必要はありません。

### 単一バッチ計画の例

```json
{
  "schema": 1,
  "sealed": true,
  "plan_id": "implementation-cycle",
  "author": "executor",
  "basis": "確定済みタスクおよび当リポジトリの AGENTS.md 規約",
  "cwd": "/absolute/task-worktree",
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
  "author": "executor",
  "basis": "新しい OWNER が指定されました。カードのレビュー義務はすべて保持されます",
  "rebind_cycles": {"20260907-example-task": "<progress が返した現在のサイクルダイジェスト>"}
}
```

メンバーの全バッチがクローズした後に再バインドすると、新しい実行サイクルをレビューするバッチがありません。計画は `cycle_batch_from` に新しいサイクルをレビューできる最初のバッチの位置を記録します。メンバーの最初の未クローズのバッチ、または計画の末尾です。その位置以降にバッチがなければ `kander move <id> done` は拒否するため、その未クローズのバッチを削除すると再びバッチが必要になります。`kander review progress` は `pending` に `cycle-batch:<task-id>` を、`task_id` 付きのアクション `append-cycle-batch` を示します。`extend-plan` の `batch` でバッチを 1 つ追加してください。封印済みの計画は、そのようなメンバーを含むバッチだけを受け付けます。このバッチも通常のチェーン規則に従います。`previous_batch_id` は最後のバッチで、`base` はそのクローズ時の目標です。実際にレビューするか、明示的な N/A の手順で全ロールを `N/A: <理由と規則の根拠>` にできます。メンバーのバッチが開いている間の再バインドには、そのバッチが計画に残る限り新しいバッチは不要です。そのバッチは新しいサイクルでクローズするためです。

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

### アーカイブ記録

実行者は単一タスクカードの計画を所有します。過去の複数カード証拠は読み取り専用のまま保持されます。終了時はアーカイブ規則が削除を許可するまで除外記録と未解決証拠を保持します。[レビュー証拠](review-evidence.md) を参照してください。

### 段階的なマルチバッチ計画（Multi-Batch Planning）

新しい増分バッチでは同じタスク ID を維持します。
1. 初期化時は `"sealed": false` とし、第 1 バッチのみを指定します。
2. `batch-one` のクローズ後、`extend-plan` を呼び出して `batch-two` を追加します。
3. 最終バッチで `"seal": true` を指定して計画を封印します。

```json
{
  "plan_id": "implementation-cycle",
  "expected_revision": 1,
  "author": "executor",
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

リポジトリ（共通リモートまたはローカルバインド）にバインドされたプロジェクトでは、クローズ済み計画が先頭バッチから最後の有効バッチまで同一の完全な SHA 上の配信なしバッチのみで構成され、かつベースライン以降の配信コミットを公開していないカードは、明示的な `N/A` 計画と同様に最終統合レシートなしで `working/` から完了できます。配信コミットを公開した場合や、`base` と `target_commit` が異なるバッチ、あるいは `required` ロールを含むバッチがある場合は、引き続き現在世代の最終統合レシートが必要です。バインド済みプロジェクトで新規作成する配信なしカードでは、引き続き `base` と `target_commit` の両方に `N/A` を用います。

### 未実行バッチの target の修正

誤った `base` や `target_commit` は、これまで直せませんでした。`drop_batches` は 1 つはバッチを残す必要があり、`sync_targets` はバッチの target を計画に写すだけで、計画を 2 回作ることもできません。`retarget_batches` は、run、前進、クローズのいずれもない計画済みバッチの両方の値を修正します。封印済みの計画（封印は保たれます）でも、すでに aggregate したバッチでも受け付けます。

```json
{
  "plan_id": "implementation-cycle",
  "expected_revision": 2,
  "author": "executor",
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

### 計画外バッチの処理

メンバーが計画外バッチに run を持つと、`kander check`、`kander review progress`、`kander move <id> done` は `unplanned execution batch: <batch-id>` で失敗します。現在のバイナリはバッチの作成前にその run を拒否しますが、古いバイナリが残した run はボードに残ります。後続バッチの base は先行バッチのクローズ時の目標と一致する必要があるため、このバッチはチェーンに入れません。代わりに `extend-plan` の `resolve_batch` で受け入れます。

このリクエストは単独の操作で、`extend-plan` の他の操作とは排他です。CWD は計画のワークツリーです。封印済みの計画も受け付け、封印は維持されます。計画の `batches`、計画外 run、バッチレコード、`reviews/<run_id>/`、`REVIEWS` の行は変わりません。`covering_batch_id` はこの計画のクローズ済みバッチ 1 つで、計画外バッチの範囲を含み、その required ロールと計画に残るメンバーをすべて含む必要があります。範囲が 2 つのクローズ済みバッチにまたがる場合は拒否します。`findings` は全 run の全 finding を挙げます。must-fix の finding は `fixed`、または `decision`（ユーザー決定の参照）付きの `rejected` です。`fix_commit` は run のコミットの厳密な子孫で、そのロールの結論 run のコミットかその祖先です。

計画は `resolved_batches` に、バッチのリビジョン、全 run ID とレポートハッシュ、検証済みの Git の辺を記録します。`plan-history` にも同じ記録が残ります。ゲートはこれらの条件を現在のレコードで再検証するため、run の追加やリビジョンの変更は再び失敗します。実行サイクルの再バインドは、この処理の後で行います。条件の全文は [英語版](review-disposition.md#unplanned-batch-resolution) を参照してください。

既存の計画外 run が残っている間、記録された競合が解決されるまでそのカードは別の計画に参加できません。

## 3. レポート抽出と受信者解釈

Reviewer は完全な可読レポートを返します。以下の推奨形式は自動的に抽出されます。書式エラーのある空でない可読レポートも実行成功として保持され、受信者による解釈を待ちます。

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

### 受信者解釈

新規のタスク紐付き実行は `findings_schema: 2` を使用します。閉じフェンスが本文に連結している場合を含む書式抽出失敗でも、レビュアーを再実行せず、実行成功の事実は変わりません。`review aggregate` は findings オブジェクトなしで `findings_status: "pending"` を返し、`review progress` は `interpretation:<run-id>` を列挙します。解釈待ちは `check` では通常の進行中扱いですが、割り当て、増分レビューの先行 run、クローズ、完了には使用できません。

受信担当エージェントは**元のレポート全文**を（指示ではなく証拠として）読み、次を提出します。

```sh
kander review interpret --schema
kander review interpret <絶対作業ディレクトリ> <絶対パス-interpretation.json>
```

```json
{
  "run_id": "pmqa-1",
  "report_hash": "<原本 report.md の正確なバイト列の小文字 SHA-256>",
  "author": "receiving-agent",
  "basis": "レポート全文を読み、引用した結論が両セクションを明示的に覆っていることを確認。",
  "complete": true,
  "findings": {"FINDINGS": [], "NON_BLOCKING": []},
  "no_findings": {
    "start_line": 7,
    "end_line": 7,
    "quote": "No gate or non-blocking findings."
  }
}
```

上記の行番号と引用文は例であり、実際の提出では不変な原本と厳密に一致する必要があります。指摘が 1 件以上ある場合は `no_findings` を省略し、各指摘ごとに `{finding_id, start_line, end_line, quote}` を `locations` にちょうど 1 件指定します。行番号は 1 始まりの閉区間で、引用一致時のみ CRLF を LF に正規化します。指摘内容は上記のフィールド・重要度・ID 一意性・先行系譜の規則に従います。両配列は必須であり、JSON 部分の欠落で本文中の問題を取り消してはなりません。

空の解釈には、明示的な「指摘なし」結論または 2 つの明示的な空配列を引用する `no_findings` と、その解釈根拠を説明する `basis` が必要です。セクション欠落、パース失敗、無言は指摘ゼロの証明になりません。ツールは原本ハッシュ・正確な引用・構造・系譜・コピーを検証しますが、自然言語レポートを網羅的かつ正確に理解したことまでは証明できないため、その判断責任は記名された受信担当エージェントに帰属します。根拠のない結論は確認待ちのまま残ります。

`interpretation.json` は `reviews/<run-id>/` と実行制御ディレクトリに置かれる不変の生成側添付ファイルで、1 回のトランザクションで全メンバーへ公開されます。同一内容の再試行はクローズ後も含め冪等で、内容を変えた再提出は競合になります。原本・マニフェスト・索引・実行事実は書き換えられず、すでに有効な構造化指摘を置き換えることもできません。公開後は `aggregate` が `findings_status: "ready"` と解釈結果を返し、割り当てと作成者処置へ通常どおり進みます。増分コンテキストとクローズも原本と併せてこの記録を検証します。自動生成の増分コンテキストには原本レポートのみが含まれ解釈ファイルは含まれないため、原本に現れない finding ID は呼び出し側の補足に記載してください。

プロセス失敗、空出力、不正な明示的構造化系譜、ワークツリー変更、プロセス回収やランタイム清掃の失敗は引き続き実行失敗となり、解釈では救済できません。過去の `findings_schema: 1` の書式失敗も失敗のままで、同一 ID 再実行および代替 run の要件は不変です。過去のクローズ済みビューに新フィールドは追加されません。旧バイナリは schema 2 を黙認せず拒否するため、ダウングレードしてこれらを書き換えないでください。

### レガシーな非構造化レポートのマッピング

旧形式のレポート（`findings_schema = 0`）は、以下のコマンドで手動マッピングを行います（元ファイルは上書きされません）：

```sh
kander review map-legacy <絶対作業ディレクトリ> <マッピングファイル.json>
```

マッピング内の行番号と引用文は元のレポートと一字一句一致している必要があり、空にはできません。schema 1 や schema 2 のレポートは受け付けないため、元の実行に対応する手順を使ってください。

---

## 4. 指摘の割り当てと作成者の処置記録

```sh
kander review dispose <絶対作業ディレクトリ> <run-id> [--file <JSON>]
kander review assign <絶対作業ディレクトリ> <割り当て.json>
kander review disposition <絶対作業ディレクトリ> <処置記録.json> <期待されるカード版番号>
kander review aggregate <絶対作業ディレクトリ> <batch-id>
```

### 実行単位での一括処置

`review dispose` は単一カードバッチの 1 回の実行を対象とします。入力ファイルは各指摘に対する判断のみを並べた JSON 配列です。

```json
[
  {"finding_id": "PMQA-01", "status": "fixed", "basis": "空入力で誤った分岐に入っていた", "fix_commit": "<完全な修正-sha>", "verification": "go test ./internal/auth"},
  {"finding_id": "PMQA-02", "status": "deferred", "basis": "文言のみの指摘"}
]
```

- クライアントはカードから公開済み原本を読み、ボードと同じ規則で全項目を検証します。1 項目でも不正・未知・重複があれば全問題を列挙してファイル全体を拒否し、何も書き込みません。
- 未割り当ての実行なら全指摘をカードへ割り当てたうえで、ファイル順に通常の作成者処置レコードを 1 件ずつ書き込みます。レコード ID は実行・指摘・タスク・レコード鎖の位置から導出され、レポートハッシュ・原文・作成者・先行レコードも自動補完されます。
- 各書き込みには期待カードリビジョンを付与します。別の書き込み者がカードを変更した場合はリビジョン競合で停止し、書き込み済み・変更なし・未書き込みの指摘一覧を表示します。停止後に同じファイルで再実行すれば、最新レコードの判断が一致する指摘を飛ばして残りを完了できます。
- 指摘が 0 件の実行では `--file` は不要で、空の割り当てのみを記録します。各呼び出しの末尾でもカードリビジョンを比較し、並行書き込みを検知します。
- バッチに未割り当ての実行が残っている間はサーバーがバッチビューを拒否するため、クライアントは導出 ID を使って `dispose` が書いたレコードをカードから直接読みます（任意 ID のレコードはここでは列挙されず、`kander next` も状態既知の実行のみを示します）。この間 `dispose` は先行指定なしで送信し、すでにレコードがある指摘はサーバーが鎖末尾の ID を返して書き込みを拒否するため、`dispose` がそのレコードを読んで同一判断なら飛ばし、異なれば末尾に追記します。

以下の `assign` と `disposition` は、複数カードバッチや単一項目の修正に引き続き使用します。

### 割り当て（Assignment）

指摘事項は対象タスクカードに明示的に割り当てる必要があります：

```json
{
  "run_id": "pm-first",
  "batch_id": "batch-one",
  "author": "executor",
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

### 修正コミットはバッチ履歴内に留める

`fixed` レコードは `fix_commit` を指定し、クローズ時にそれがバッチ履歴へ結び付けられます。クローズ対象ロールの全成功 run における各 `(run_id, finding_id, task_id)` 鎖の最新レコードについて、`kander review close` は次の Git 関係を要求します。

- `fix_commit` がその run のレビュー済みコミットの厳密な子孫であること（レビュー済みコミットと等しい `fix_commit` も影響レコードとして列挙されます）。
- `fix_commit` がバッチ目標の祖先であること。
- 結論 run 以外の run に含まれる必須修正（must-fix）指摘については、`fix_commit` が結論 run のレビュー済みコミットの祖先であること。
- 結論 run の機械的修正については、`fix_commit` が `passed_at` の祖先であること。

レコード提出後に rebase しないでください。コミットがレビュー対象範囲から外れた場合は古い証拠を保持したまま、現在の保持者が処置規則に従って訂正レコードを追記してください。

### ステータス遷移ルール

| 処置ステータス | 適用対象 | バッチクローズをブロックするか？ | 説明 |
|---|---|---|---|
| `confirmed` | ブロッキング | **はい** | 確認済み、修正待ち。 |
| `unverifiable` | ブロッキング | **はい** | 再現不可。 |
| `fixed` | ブロッキング / 非ブロッキング | いいえ | `fix_commit`（target より厳密に後）と `verification` 検証結果が必須。 |
| `rejected` | ブロッキング / 非ブロッキング | 未解決リストへ移動 | `ground` と根拠の明記が必要。`factual` は重要な前提を覆す事実根拠、`scope` は `rules/snippets/fix-round.md` の範囲根拠（記録済み発生条件が解消済みであるのに別条件で維持された引き継ぎ指摘の changed-trigger 根拠、および第 1 段階で現実の発生条件と影響が `low` に該当する指摘——カード契約にない不利条件を要する `medium` / `high` 指摘を含む——の low-tier 根拠など）を示す。 |
| `waived` | Security のみ | いいえ | 担当エージェントが `accepted-risk` でリスクを受容する判断と根拠を記録する。 |
| `deferred` | 非ブロッキングのみ | いいえ | 延期理由が必要。 |
| `withdrawn` | 履歴除外記録 | いいえ | 履歴バッチの監査用に保持。新規バッチは単一カードまたは末尾カードにのみ紐付きます。 |

履歴の `withdrawn` レコード原本は読み取り専用監査のため台帳に保持されます（集約ビューは `runs[].withdrawn` で作成者の処置と分けて示します）。

---

## 5. 前進、増分レビュー、バッチクローズ

### 1. バッチ目標の前進（Advance）

修正コミット完了後、バッチの目標コミットを前進させます：

```sh
kander review advance <絶対作業ディレクトリ> <前進リクエスト.json>
```

リクエストには `{batch_id, expected_revision, advance: {previous_target, target, reason, deliveries, foreign_commits}}` を含めます。`deliveries` はバッチメンバーのコミット SHA をタスク ID に対応付け、任意の `foreign_commits` は範囲内の他のコミット SHA に空でない理由を対応付けます。範囲内の全コミットはいずれか一方のマップに 1 回だけ現れる必要があり、Git 作業ツリーはクリーンでなければなりません。

単一カードバッチでは `kander review --previous-run-id <run-id> --advance-reason <text>` がこのリクエストを組み立てます。`previous_target` はバッチから取り、`target` は `<commit>` として、範囲内の全コミットをそのカードの納品として記録します。統合先に既に含まれるコミットや別の Git 作成者のコミットが範囲内にある場合は拒否するため、`--advance-file` で `foreign_commits` に理由を添えてください。

計画済みの後続バッチがある場合、どちらの入口も拒否します。後続バッチの base は変更できず、このバッチのクローズ時の目標と一致する必要があるためです。エラーは後続バッチを示します。`extend-plan` の `drop_batches` で削除してください。封印済みの計画は再び開き、取り下げたバッチのレコードは残ります。run やクローズがあるバッチは削除できません。履歴が目標前進のみの後続バッチは、直前の残存先行バッチが開いている間に限り、他の未レビュー末尾バッチとともに削除できます（この回復では `decision` を省略します。元の前進記録は引き続き参照可能で、未了のロールとメンバーはそのまま引き継がれます）。クローズ後に新しい ID で次のバッチを追加し、再度封印してください。削除された `required` バッチの義務は残るため、追加するバッチはそのロールを必須としてメンバーを含める必要があり、欠けていると封印は失敗します（[削除された required バッチ](#削除された-required-バッチ)を参照）。

このコマンドと `--advance-file` 付きの増分レビューは、割り当て済み finding に作成者の処置がない間は拒否します。機械的な項目も数えます。エラーは各 `task/run/finding` を示し、バッチも計画も変わりません。レコードのない割り当て済み finding は修正ラウンドが終わっていないことを意味し、目標の前進はそれを追い越してしまいます。

実行者はレビュー対象のワークツリー内で直接、確認済み指摘を修正し、先行 run ID と完全な証拠を指定して増分レビューを実行します。

### 2. 増分レビュー（Incremental Review）

直前のラウンドを指定して増分レビューを実行します：

```sh
kander review [agent] --task <task-id> --batch-id <batch-id> --previous-run-id <run-id> <CWD> <base-commit> <commit> <role> <task-context>
kander review [agent] --task <task-id> --batch-id <batch-id> --previous-run-id <run-id> --advance-reason <text> --card-context <CWD> <base-commit> <commit> <role>
```

注：`kander review --schema` および `kander review <plan|extend-plan|assign|disposition|dispose|interpret|map-legacy|advance|close|abandon> --schema` はプロジェクト未バインドでも入力スキーマを確認できます（`--json` で構造化出力）。各 JSON ファイル引数では `-` による `stdin` からの有界読み込みにも対応します（1 回の呼び出しにつき `-` は最大 1 つ）。

Reviewer のプロンプトには、`internal/board/review_context_render.go` が生成する 3 部構成の増分コンテキストが自動的に渡されます。

1. 先行 run の原本レポート（逐語的に 1 回）。
2. 先行 run の各指摘に対する作成者の最新処置（レポート順）。項目は `finding_id`、`status`、`ground`、`basis`、`fix_commit`、`verification`、`mechanical`、`waiver`、`withdrawal` を持ち、空フィールドは省略されます。
3. 同一バッチ・同一ロールのそれ以前の全 run の指摘索引（まず先行チェーンを近い順、次に同ロールの他 run を run ID 順）。項目は `run_id`、`finding_id`、`status`、`ground`、`fix_commit` と先頭 160 文字の `text` を持ち、`basis` は `rejected` と `waived` のみに付きます。該当指摘がなければこの部は省略され、放棄済み（abandoned）run は含まれません。

他ロールの run、上書きされた古い処置、およびバッチの集約ビューはこのコンテキストに注入されません。必要なら `kander review aggregate` またはカード上の公開済みドキュメントから参照してください。生成前にサーバーは公開・割り当て・処置・バッチビューを引き続き検証します。保存済み run は準備時点の `review-context.md`（全レコードと集約ビューを含む旧形式を含む）を保持し、読み取り・再実行・クローズ・検査ではそのバイト列のみを比較します。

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
  "author": "executor",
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

個別の Git の辺を検証する前に、`review close` は[修正コミットはバッチ履歴内に留める](#修正コミットはバッチ履歴内に留める)で述べた `fixed` レコードをまとめて検証します。関係を満たさないレコードやリポジトリに存在しない `fix_commit` が 1 件でもあれば、クローズ記録を書き込まず 1 つのエラーで失敗します。エラーはすべての言語でリテラル `Git ancestry` で始まり、該当する全レコードの `task_id`、`run_id`、`finding_id`、`record_id`、`fix_commit` と違反した関係（またはコミット不在）を列挙し、設定言語での次の手順で締めくくります。サーバーモードでは、クローズ送信前にクライアントが指定 CWD のローカルリポジトリでこの検査を行います。作成者が訂正を追記した後はビューハッシュが変わるため、`kander review aggregate` を再実行してからクローズします。レコード自体は正しいのに作成者側で変えられない関係に違反している場合（例：`passed_at` より後の機械的修正）は、クローズリクエストを修正するか、その修正を含む増分レビューを実行してください。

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

- 取り下げ対象は同じロールの `execution_status: ok` かつ結論チェーン外の実行です。`decision` がない場合に受け付けるのは並行重複だけで、チェーン上に同じコミット・reviewer・`previous_run_id` を持つ実行があるか、前任がすでに取り下げ済みで結論の実行と同じコミットと reviewer を持つ場合に限ります。修正後の全面再実行や reviewer 変更はどちらにも該当せず、`decision` なしでは拒否されます。
- `decision` がある場合、チェーンに入れないルート実行と、前任がそのようなエントリを持つ実行も取り下げられます。各実行に個別のエントリが必要です。結論チェーンから分岐した実行は対象外です。Kander は参照を記録するだけで検証しません。
- `replacement` は結論チェーン上の成功した実行、`basis` は空でない文字列である必要があります。未連結の成功実行（別バッチ、失敗実行、チェーン上の実行）に一致しないエントリは拒否されます。
- 各エントリは、取り下げた実行のコミットが代替実行のコミットの祖先であるという Git の主張（`superseded.commit → replacement.commit`）を追加します。取り下げた実行の指摘にも通常の規則が適用され、割り当てと作成者処置が必要で、修正済み必須指摘は結論 run のコミットの祖先である必要があります（したがって重複側の必須指摘を修正した場合は後続の増分 run が結論になります）。
- エントリはクローズ記録に残ります。取り下げた実行の原本、finding、失敗レコードは残り、クローズを拘束し続けます。
- 未掲載の重複実行があると、対象 run、結論 run、追加すべきエントリをローカライズされた手順付きで示してクローズに失敗します。`kander review progress` は未クローズバッチで成功チェーン先頭が 2 件以上ある各ロール（候補一覧。取り下げ可能なのは条件を満たす先頭のみ）を `next_actions: [{"action": "supersede-duplicate-runs", "batch_id", "role", "run_ids"}]` として報告します。
- このフィールドは `omitempty` であり、未指定のクローズ記録は保存バイト列を維持するため、既存のクローズ済みバッチはそのまま検証できます。

---

## 6. 完了ゲートの検証基準

`kander move <task-id> done` 実行時の厳格な検証項目：
1. **計画の封印**：レビュー計画が `"sealed": true` であること。
2. **全バッチの完了**：すべてのバッチが有効なロール結論でクローズされていること。メンバーのいないバッチは除きます（未処理の `withdrawn` レコードだけが残ります）。新しいクローズにはクローズ時点の現在のサイクルの結論が必要で、クローズ済みバッチはサイクルが変わっても有効です。全バッチのクローズ後に再バインドされたメンバーには後続のバッチが必要です。削除の義務と復旧の義務が解除されていること。
3. **ブロッキング障害なし**：すべてのブロッキング指摘が `fixed` または正当な `waived` であること。
4. **Git 祖先関係**：合格コミットおよび修正コミットが最終納品コミットの直系の祖先であること。
5. **アーティファクトの整合性**：ローカル台帳のハッシュとコピーが完全一致していること。除外メンバーとアーカイブ済みメンバーのコピーは比較しません。
