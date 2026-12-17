# GitHub Issue 取り込みと結果プロトコル

`kander issue import NUMBER` コマンドは、リモートの GitHub Issue をローカルの `backlog/` にある標準タスクカードへ変換し、編集されていない原文を専用の添付ファイルとして安全に保存します。

取り込み操作は**冪等**かつ**有界**であり、**単一の排他ボードトランザクション**内でアトミックに公開されるため、ソースが存在しない不完全なカードが作成されることはありません。

---

## 1. 取り込みコマンドとショートカット

```sh
kander issue import NUMBER [--repo HOST/OWNER/REPO] [--comments]
                           [--type feature|bug|chore|research] [--large]
                           [--difficulty <routine|standard|hard|frontier>]
                           [--risk <low|medium|high|critical>]
                           [--scale <S|M|L>] [--language 言語] [--json]
```

- `--repo`：対象リポジトリ（例: `github.com/owner/repo` または `owner/repo`）。ローカルの `gh` CLI 認証情報を直接利用し、Token を要求しません。
- `--comments`：Issue の会話コメントも同時に取得します。トラフィック節約のためデフォルトは無効です。
- `--type`：ラベルから自動判定される TYPE を上書き。
- `--large`：`SIZE: large` を指定する互換オプション（導出 `SIZE` と矛盾する場合は拒否）。取り込まれたカードは常にディレクトリ形式で生成されます。
- `--difficulty`、`--risk`、`--scale`：初期評価フィールド（`routine|standard|hard|frontier`、`low|medium|high|critical`、`S|M|L`）。`kander new` と同じ動作です。
- `--language`：カードの `LANGUAGE` を指定（デフォルトは設定済みの `agent_language`）。
- `--json`：機械可読な JSON（`task_id`, `state`, `path`, `existing`, `source_key`, `source_url`, `comments_loaded`）を出力。

### Interactive TUI Overlay (`g`)

- `i` imports the selected issue with comments and immediately starts the configured agent to complete the new card. `I` is an alias; help shows one import action.
- `g` jumps to the linked card.
- `s` starts triage for an unbound issue, completes an existing backlog card, or starts [result reconciliation](github-issue-results.md) for a done card.

Refinement reads the stored attachments and repository evidence, completes the
contract, and leaves the card in backlog. It asks only for missing facts or genuine
user decisions. It does not implement code or write to GitHub. A launch failure
keeps the imported card; select it and press `s` to retry. Existing-card imports
do not auto-launch, add comments, or refresh the snapshot. Repeated keys are
suppressed while this TUI's import or launch is in flight, including after closing
and reopening the overlay; separate TUI processes do not share a session lock.

---

## 2. ソースキー（Source Key）と冪等性

取り込みカードの唯一のバインドキーは、正規化された Source Key です：

```text
github://HOST/OWNER/REPO/issues/NUMBER
```

- **アトミックな一意性確認**：排他的な `project.sqlite` 書き込みトランザクション（`BEGIN IMMEDIATE`）内で検証。
- **並行取り込み**　既存の紐付けがあれば取得を省略します。複数のクライアントが同時に未登録と判断すると、それぞれが Issue を取得する場合があります。サーバーが作る起点カードは 1 枚で、後続の呼び出しには同じカードと `existing: true` を返します。
- **ID 衝突回避**：可読 ID が重複した場合は、source_key ハッシュの先頭 8 文字を自動付加。

---

## 3. 添付ファイルとセキュリティサニタイズ境界

サーバーは `project.sqlite`（`task_documents` テーブル）内に、カード相対パスで `spec.md` と 2 つの添付ファイルを保存します。クライアントには `kander-server:<project>/<task-id>` の形式で論理パスを返します。

```text
<task-id>/（project.sqlite task_documents）
  ├── spec.md
  └── source/
      ├── github-issue.json    (スキーマ版数付きの機械可読スナップショット)
      └── github-issue.md      (人間が閲覧可能な Markdown ミラー)
```

### セキュリティ境界：信頼できない外部入力

プロンプトインジェクションや権限昇格を防ぐため：
1. **メタデータ注入の完全遮断**：リモート本文がカードのヘッダーやレビューセクションに直接混入することはありません。悪意ある第三者が Issue 経由で `CARD_REVIEW` 等を偽造することは不可能です。
2. **タイトルのサニタイズ**：Issue タイトルは `spec.md` の `H1` 見出しとしてのみ使用され、1 行に強制整形されます。
3. **文字列の無害化**：制御文字、bidi 上書き文字、不正な UTF-8 は事前にすべて除去されます。

### ペイロード制限

| チェック項目 | 最大制限 | 超過時の動作 |
|---|---|---|
| Issue 本文 | 512 KiB | エラーで拒否 |
| 単一コメント | 64 KiB | エラーで拒否 |
| コメント件数 | 50 件 | Rejected with error; never truncated |
| 合計サイズ | 1 MiB | エラーで拒否 |

---

## 4. Issue スナップショットキャッシュ

Issues パネルはクライアントの非公開プロジェクトディレクトリにスナップショットを保存します。

```text
<client-home>/projects/<namespace>/.kander/caches/issues/v1/<sha256(source_key)>.json
```

- **高速描画**：選択された行はキャッシュから即座に描画され、ネットワーク更新はバックグラウンドで処理。
- **保護と容量制限**：`0600` 権限で保存され、最大 200 件または 16 MiB に制限（LRU 破棄）。

---

## 5. アンカーカードと兄弟カード（Anchor & Siblings）

1 つの巨大な Issue を複数のタスクカードに分割して作業する場合：

```text
[GitHub Issue #42]
        |
        v (kander issue import)
+-------------------------------+
| アンカーカード Anchor (実体を保持)|
+-------------------------------+
        |
        +---> 兄弟カード Sibling 1 (アンカーを参照)
        +---> 兄弟カード Sibling 2 (アンカーを参照)
```

- **アンカーカード（Anchor）**：`source/github-issue.*` を保持し `source_key` を所有する唯一の親カード。
- **兄弟カード（Sibling）**：Issue を再取り込みせず、`DISCUSSION` ブロックでアンカーを参照：
  ```text
  SOURCE_ISSUE: github://HOST/OWNER/REPO/issues/42 (anchor: <anchor-task-id>)
  ```

アンカーカードと兄弟カードがその Issue のワークセットを構成します. ワークセットのすべてのカードが完了してから結果を返信します. 詳細は [GitHub issue result reconciliation](github-issue-results.md#work-sets) を参照してください.
