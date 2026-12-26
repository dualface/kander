# 코딩 작업에 여러 모델 배정하기

[English](multi-model-routing.md) | [简体中文](multi-model-routing-cn.md) | [日本語](multi-model-routing-ja.md) | **한국어**

Kander는 카드의 `DIFFICULTY`(`routine`, `standard`, `hard`, `frontier`)로 구현 담당자를 고르고 `SIZE`(`small`, `large`)로 `PMQA`와 `Security` 리뷰어를 고릅니다. 모델마다 놓치기 쉬운 문제가 달라 서로 보완할 수 있습니다.

여기서는 배정 원칙과 실제 사용한 설정을 소개합니다. 모델의 성능과 공급자 명칭은 자주 바뀝니다. 예시는 참고용이며 기본 설정은 사용 환경에서 확인하세요.

예를 들어 난이도가 `standard`이고 `SCALE: L`인 카드에는 standard 실행 에이전트와 large 리뷰 설정을 적용합니다. `RISK`에 따라 카드 검토가 필요할 수 있지만 실행 등급은 바뀌지 않습니다. 두 역할이 모두 필요한 경우 `review_mode.<size>`에서 첫 리뷰를 통합할 수 있습니다. `combined_review.<size>.agent`로 담당자를 지정하고 필요하면 `model`과 `effort`를 설정합니다. 증거는 역할별로 저장하며 재검토도 따로 진행합니다.

## 배정 원칙

### 구현과 판단 분리

PMQA에는 구현 모델과 다른 계열을 우선 배정합니다. 학습과 후속 학습, 도구 사용, 추론 방식에 따라 벤치마크 점수만으로는 알기 어려운 맹점이 생깁니다.

작성자 외의 리뷰어가 첫 회차에 작성자의 논리와 독립적으로 판단합니다. 지적 사항은 실행 에이전트가 직접 검증해야 합니다.

### `hard`와 `frontier`에 가장 강한 구현 모델 배정

구현 난이도와 리뷰 규모를 따로 정합니다. 모듈 간 불변 조건, 상태 전이, 동시성·재시도, 플랫폼별 동작, 미정인 설계가 포함되는 `hard`와 `frontier`에는 저장소 전반의 구현과 검증에 가장 적합한 모델과 추론 수준을 배정합니다.

기존 패턴을 따르는 `routine`과 `standard`에는 더 빠른 모델이나 낮은 추론 수준을 씁니다. 품질 검증은 PMQA가 맡습니다.

### Security 전담 검토

Security는 신뢰 경계를 넘는 외부 입력을 추적하고 실제 공격 경로가 성립하는지 검토합니다. 일반 구현 및 PMQA와 별도로 보안 검증에 강한 모델을 고를 수 있습니다.

### 모델 고유의 실행 환경 활용

코딩 성능은 실행 환경, 도구, 문맥 관리, 반복 검증 방식에 영향을 받습니다. 가능하면 해당 모델의 개발과 평가에 쓰인 CLI나 실행 환경을 선택하세요. Kander의 사용자 정의 에이전트로 여러 CLI를 함께 쓸 수 있습니다.

### Chat과 선택적 계획

Chat은 별도의 기본 설정을 유지합니다. 사용자는 계획 담당을 고르거나 정해진 범위 안에서 Leader에게 결정을 위임할 수 있습니다. 이런 선택 자체는 실행 자격 증명을 부여하지 않습니다. 위임 실행에서는 Kander가 승인된 카드를 예약하고, 최종 구현 담당자가 설정된 리뷰어와 함께 전체 변경을 검토합니다.

### 병합 결과의 품질로 평가

최종 병합 결과가 올바를 확률을 기준으로 평가합니다. 구현 점수가 조금 낮아도 다른 유형의 오류를 찾는 모델은 리뷰에 유용합니다. 구현 속도만으로 최종 리뷰 적합성을 판단하기는 어렵습니다.

## 2026년 10월 운영 사례

2026-10-07 기준으로 Kander 개발자가 QuickTUI, Kander 등에서 사용한 구성입니다.

| 역할 | 에이전트 | 모델 | 추론 수준 |
| --- | --- | --- | --- |
| `small` 구현 | Claude Code | Opus (1M context) | medium |
| `large` 구현 | Claude Code | Opus (1M context) | medium |
| `PMQA` 리뷰, `small` | Devin | SWE-2-max | 기본값 |
| `PMQA` 리뷰, `large` | Cursor | Grok-4.7-xhigh | 기본값 |
| `Security` 리뷰, `small` | Pi | DeepSeek-V4.1-Flash (via OpenCode Go) | max |
| `Security` 리뷰, `large` | Devin | SWE-2-max | 기본값 |

카드 규모에 따라 다음 순서로 진행합니다.

```text
small card -> Claude Code (Opus) -> Devin SWE-2-max PMQA  -> Pi DeepSeek-V4.1-Flash Security when triggered -> closure
large card -> Claude Code (Opus) -> Cursor Grok-4.7 PMQA  -> Devin SWE-2-max Security when triggered       -> closure
```

- **구현과 판단**. Anthropic Opus가 구현한 코드를 다른 계열인 xAI Grok, Cognition SWE, DeepSeek이 검토합니다.
- **공통 구현자와 두 가지 리뷰 규모**. 두 규모 모두 같은 구현자를 쓰고 `large`에서는 PMQA에 Grok-4.7-xhigh, Security에 SWE-2-max를 배정합니다.
- **Security 별도 선택**. `large`에서 두 리뷰가 모두 필요할 때 서로 다른 계열의 모델이 독립적으로 판단합니다.

이 구성을 적용하는 설정은 다음과 같습니다.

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

`kander config --json`에서 관련 항목만 발췌했습니다. 기존 `kanban_agents`와 `models.kanban.<agent>`의 `large`는 `hard`와 `frontier`, `small`은 `routine`과 `standard`로 읽습니다. `routine`을 생략하면 `standard`, `frontier`를 생략하면 `hard`를 따릅니다. 단계별 모델이 비면 기존 공통 키 `model`을 씁니다. 저장할 때는 4단계 키만 기록합니다.

### 10월 실제 실행 기록

모델과 실행 환경에 따라 배정도 바뀝니다. 2026-10-01부터 10-07까지 프로젝트 5개의 리뷰 실행은 총 359회였습니다.

| 역할 | 리뷰어 | 모델 | 실행 횟수 |
| --- | --- | --- | ---: |
| PMQA | Grok CLI | grok-4.7 | 106 |
| PMQA | Grok CLI | grok-4.7-build-fast | 89 |
| PMQA | Devin | swe-2-max | 35 |
| PMQA | Cursor | grok-4.7-xhigh | 28 |
| PMQA | Cursor | gemini-3.8-flash-high | 10 |
| PMQA | Grok CLI / 기타 | 기타 Grok 모델 | 5 |
| Security | Devin | swe-2-max | 85 |
| Security | Pi | opencode-go/deepseek-v4.1-flash | 1 |

10월 카드 249장 중 229장을 Claude Code가 실행했습니다. PMQA는 10월 5일까지 주로 Grok CLI가, 6일부터 위의 규모별 설정에 따라 주로 Cursor가 맡았습니다.

9월 예시(`large`는 SWE-2, `small`은 DeepSeek-V4.1-Flash, PMQA는 Grok-4.6)를 이 구성으로 갱신했습니다. [10월 에이전트 집계 및 12월 v2 프로젝트별 통계](production-stats-ko.md)

## 카드 리뷰와 계획

실행 전에 독립적인 `CARD_REVIEW`가 필요하면 가능할 때 대형 카드의 구현 예정 모델과 다른 모델을 씁니다. 위 예시에서는 Claude Code가 두 규모를 모두 맡으므로 Grok이나 SWE-2를 쓸 수 있습니다.

요구 사항 누락, 인수 조건의 품질, 범위 모순, 의존 관계, 분할 후 독립 검증 가능성에 집중합니다. 이후 PMQA가 구현 방식을 독립적으로 판단할 여지를 남깁니다.

## 구현자와 리뷰어의 판단이 다를 때

의견 차이는 검증의 단서입니다. 필수 조치 의견을 기각하려면 핵심 전제를 반박하는 사실이나 범위상 근거가 필요합니다. 심각도 과대평가도 범위상 근거가 됩니다. 1단계에서 `medium`으로 분류됐으나 실제 발생 조건과 영향이 `low`에 해당하는 지적이나, 1단계에서 `medium` 또는 `high`로 분류됐으나 발생 조건에 카드 계약에도 프로젝트 규칙 파일에도 명시되지 않은 악조건이 필요한 지적은 그 증거를 들어 기각하고 잔여 항목 대장에 기록할 수 있습니다. 어느 쪽도 실행 시 결정적 사실을 확인할 수 없다면 `unverifiable`로 둡니다.

현재 중재 단계가 없어 `unverifiable`인 필수 항목은 사용자가 판단합니다. 향후에는 분쟁 항목만 구현자 및 PMQA와 다른 계열의 제3 모델에 맡길 수 있습니다. 이 구상에서는 작업 계약, 관련 코드와 차이, 지적 및 증거, 기각 근거, 객관적 검증 자료만 제공하며 두 모델의 비공개 추론은 제외합니다.

## 카드별 지정

특정 실행 환경이나 모델이 필요한 카드에는 헤더에 `EXEC_AGENT`, `EXEC_MODEL`, `EXEC_EFFORT`, `REVIEW_PMQA_*`, `REVIEW_SECURITY_*`를 지정합니다. `EXEC_RESOLVED`와 `REVIEW_<ROLE>_RESOLVED`에 선택 결과를 기록하고 값별 출처를 `forced`, `cli`, `config:<tier>`(리뷰는 `config:<large|small>`)로 표시합니다. 지정값은 계약과 함께 고정되므로 일반 배정은 설정에 두고 사용자가 개별 카드에 내린 결정만 고정하세요. [Card Pins](../rules/snippets/commands/start.md)

## 고정할 원칙과 설정으로 관리할 항목

모델 이름, 추론 수준, 실행 환경의 동작은 리뷰 절차보다 빨리 바뀝니다. 예시의 이름은 설정으로 관리하며 다음 원칙을 따릅니다.

- 실행 에이전트는 `DIFFICULTY`, 리뷰 담당자는 `SIZE`에 따라 선택합니다.
- 가능하면 구현과 PMQA를 독립적으로 운영합니다.
- Security는 별도로 선택합니다.
- 담당 에이전트와 규모에 모델과 추론 수준을 맞춥니다.
- 지적과 처리별로 증거를 영구 저장합니다.
- 의견 차이는 객관적 검증으로 해결합니다.

실제 설정에는 `kanban_agents`, `chat_agent`, `reviewers`, `review_mode`, `combined_review`, `models.kanban`, `models.chat`, `models.review`, `models.review_roles`를 사용합니다. [사용자 정의 에이전트와 리뷰 템플릿](agent-definitions.md)
