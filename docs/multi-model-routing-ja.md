# コーディング作業のモデル振り分け

[English](multi-model-routing.md) | [简体中文](multi-model-routing-cn.md) | **日本語** | [한국어](multi-model-routing-ko.md)

Kander は実装担当をカードの `DIFFICULTY`（`routine`、`standard`、`hard`、`frontier`）で、`PMQA` と `Security` のレビュアーを `SIZE`（`small`、`large`）で選びます。見落としやすい問題が異なるモデルを組み合わせ、弱点を補えます。

ここでは原則と運用例を紹介します。モデルの能力や提供元の名称は頻繁に変わります。掲載した構成は一例で、既定値は環境で確認してください。

たとえば `standard` で `SCALE: L` のカードには standard の実装担当と large のレビュー設定を使います。`RISK` はカードレビューの要否に関係しますが、実装の難易度は変えません。両方の役割が必要なら、`review_mode.<size>` で初回レビューをまとめられます。`combined_review.<size>.agent` で担当を指定し、必要に応じて `model` と `effort` を設定します。証拠の保存と再レビューは役割ごとに行います。

## 振り分けの原則

### 実装と判定を分ける

PMQA には実装と異なる系列のモデルを優先します。学習、追加学習、ツールの使い方、推論の違いが、ベンチマークの点数には表れにくい盲点の違いにつながります。

最終判断を著者だけに任せず、初回は著者の説明から独立してレビューします。実装担当には指摘を検証する責任があります。

### `hard` と `frontier` に最も強い実装モデルを使う

実装難度とレビュー規模は別々に決まります。モジュール間の不変条件、状態遷移、並行処理や再試行、プラットフォーム固有の動作、設計上の未決事項を扱う `hard` や `frontier` には、リポジトリ全体の実装と検証に強いモデルと推論量を割り当てます。

既存のパターンを使える `routine` や `standard` には、高速なモデルや軽い推論設定を使います。品質の判定は PMQA が担います。

### Security の専門性を生かす

Security は信頼境界を越える外部入力を追い、現実に成立する攻撃経路を評価します。一般的な実装や PMQA の担当とは別に、安全性の検証が得意なモデルを選べます。

### 各モデルの実行環境を生かす

コーディング性能はエージェントの実行環境、ツール、コンテキスト管理、検証の繰り返し方で変わります。可能なら開発や評価に使われた CLI や実行環境を選びます。Kander のカスタムエージェントなら複数の CLI を併用できます。

### Chat と任意の計画

Chat には独立した設定を保ちます。ユーザーは計画担当を選んだり、定めた範囲内で Leader に判断を委任したりできます。これらの選択自体では実行権限は付与されません。委任実行では、Kander が承認済みカードをスケジュールし、最終的な実装担当が設定済みのレビュアーで変更全体をレビューします。

### マージ後の品質で評価する

重視するのは最終的にマージした変更が正しい確率です。単独の実装成績が少し低くても、違う種類の誤りを見つけるモデルにはレビューで価値があります。実装の速さだけでは最終判断の適性は決まりません。

## 2026 年 10 月の運用例

2026-10-07 時点で Kander の作者が QuickTUI、Kander などに使っていた構成です。

| 役割 | エージェント | モデル | 推論量 |
| --- | --- | --- | --- |
| `small` 実装 | Claude Code | Opus (1M context) | medium |
| `large` 実装 | Claude Code | Opus (1M context) | medium |
| `PMQA` レビュー, `small` | Devin | SWE-2-max | 既定値 |
| `PMQA` レビュー, `large` | Cursor | Grok-4.7-xhigh | 既定値 |
| `Security` レビュー, `small` | Pi | DeepSeek-V4.1-Flash (via OpenCode Go) | max |
| `Security` レビュー, `large` | Devin | SWE-2-max | 既定値 |

カードの規模に応じて次の順で進めます。

```text
small card -> Claude Code (Opus) -> Devin SWE-2-max PMQA  -> Pi DeepSeek-V4.1-Flash Security when triggered -> closure
large card -> Claude Code (Opus) -> Cursor Grok-4.7 PMQA  -> Devin SWE-2-max Security when triggered       -> closure
```

- **実装と判定**。Anthropic Opus の実装を xAI Grok、Cognition SWE、DeepSeek という別系列のモデルが検証します。
- **実装担当は共通、レビューの強度はカードの規模に応じて変える**。`large` では PMQA に Grok-4.7-xhigh、Security に SWE-2-max を使います。
- **Security を個別に選択**。`large` で両方のレビューが必要な場合、異なる系列から独立した判断が得られます。

この構成を設定するには次の項目を使います。

```json
{
  "kanban_agents": {
    "routine": "claude",
    "standard": "claude",
    "hard": "claude",
    "frontier": "claude"
  },
  "reviewers": {
    "large": { "PMQA": "cursor", "Security": "devin" },
    "small": { "PMQA": "devin", "Security": "pi" }
  },
  "models": {
    "kanban": {
      "claude": {
        "routine_model": "opus[1m]", "routine_effort": "medium",
        "standard_model": "opus[1m]", "standard_effort": "medium",
        "hard_model": "opus[1m]", "hard_effort": "medium",
        "frontier_model": "opus[1m]", "frontier_effort": "medium"
      }
    },
    "review_roles": {
      "PMQA": {
        "large_agent": "cursor", "large_model": "grok-4.7-xhigh",
        "small_agent": "devin", "small_model": "swe-2-max"
      },
      "Security": {
        "large_agent": "devin", "large_model": "swe-2-max",
        "small_agent": "pi", "small_model": "opencode-go/deepseek-v4.1-flash", "small_effort": "max"
      }
    }
  }
}
```

`kander config --json` の関連部分を抜粋しました。旧形式の `kanban_agents` と `models.kanban.<agent>` も読み込めます。`large` は `hard` と `frontier`、`small` は `routine` と `standard` に展開します。`routine` の省略時は `standard`、`frontier` は `hard` を参照します。難度別のモデルが空なら旧共通キー `model` を使います。保存時は 4 段階のキーだけを書き出します。

### 10 月の実行記録

モデルや実行環境に合わせて構成も変わります。2026-10-01 から 10-07 までの 5 プロジェクトでのレビューは 359 回でした。

| 役割 | レビュアー | モデル | 回数 |
| --- | --- | --- | ---: |
| PMQA | Grok CLI | grok-4.7 | 106 |
| PMQA | Grok CLI | grok-4.7-build-fast | 89 |
| PMQA | Devin | swe-2-max | 35 |
| PMQA | Cursor | grok-4.7-xhigh | 28 |
| PMQA | Cursor | gemini-3.8-flash-high | 10 |
| PMQA | Grok CLI / その他 | その他の Grok モデル | 5 |
| Security | Devin | swe-2-max | 85 |
| Security | Pi | opencode-go/deepseek-v4.1-flash | 1 |

10 月の 249 枚のうち 229 枚を Claude Code が実装しました。PMQA は 10 月 5 日までは主に Grok CLI が、6 日からは上記の規模別設定どおり主に Cursor が担当しました。

9 月の例（`large` に SWE-2、`small` に DeepSeek-V4.1-Flash、PMQA に Grok-4.6）をこの構成に更新しました。[10 月の担当別集計と 12 月の v2 プロジェクト別集計](production-stats-ja.md)

## カードレビューと計画

実行前に独立した `CARD_REVIEW` が必要なら、可能な限り大規模カードの実装予定モデルと分けます。上の例では両規模を Claude Code が実行するので、Grok や SWE-2 が候補です。

要件の抜け、受け入れ条件の質、範囲の矛盾、依存関係、分割後の独立検証の可否に集中します。後の PMQA が実装方針を独立に判断できるようにします。

## 実装者とレビュアーが合意できないとき

意見の相違は検証の手掛かりになります。要対応の指摘を却下するには、重要な前提を覆す事実か、範囲上の根拠が必要です。過大評価も範囲上の根拠になります。第 1 段階で `medium` とされ現実の発生条件と影響が `low` に該当する指摘や、第 1 段階で `medium` または `high` とされ発生条件にカード契約でもプロジェクト規約ファイルでも挙げていない不利条件を要する指摘は、その証拠を示して却下し、残件台帳に記録できます。実行時の決定的な事実をどちらも確認できなければ `unverifiable` とします。

現在は仲裁段階がなく、`unverifiable` の要対応項目はユーザーが判断します。将来案として、争点だけを実装者とも PMQA とも別系列の第 3 のモデルに渡す方法があります。入力はタスク契約、関連コードと差分、指摘と証拠、却下の根拠、客観的な検証結果に限定し、モデル内部の非公開の推論は含めません。

## カード単位の指定

特定の実行環境やモデルを使うカードでは、ヘッダーの `EXEC_AGENT`、`EXEC_MODEL`、`EXEC_EFFORT`、`REVIEW_PMQA_*`、`REVIEW_SECURITY_*` を指定します。選択結果を `EXEC_RESOLVED` と `REVIEW_<ROLE>_RESOLVED` に記録し、値ごとに `forced`、`cli`、`config:<tier>`（レビューでは `config:<large|small>`）で出所を示します。指定は契約とともに固定されるため、通常は振り分け設定を使い、ユーザーが特定のカードに下した決定だけを固定します。[Card Pins](../rules/snippets/commands/start.md)

## 固定する原則と設定で変える項目

モデル名、推論量、実行環境の挙動はレビュー手順より早く変わります。例の名前は設定で管理し、次の原則を維持します。

- 実装担当は `DIFFICULTY`、レビュー担当は `SIZE` で選ぶ。
- 可能なら実装と PMQA を独立させる。
- Security を個別に選ぶ。
- モデルと推論量を担当エージェントと規模に合わせる。
- 指摘と処置ごとに証拠を永続化する。
- 意見の相違を客観的な検証で解決する。

具体的な設定には `kanban_agents`、`chat_agent`、`reviewers`、`review_mode`、`combined_review`、`models.kanban`、`models.chat`、`models.review`、`models.review_roles` を使います。[カスタムエージェントとレビューテンプレート](agent-definitions.md)
