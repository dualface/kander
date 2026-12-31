# Kander로 작업을 효율적으로 진행하는 방법

글쓴이 [dualface](https://github.com/dualface)

[English](how-to-advance-tasks-efficiently-en.md) | [简体中文](how-to-advance-tasks-efficiently-cn.md) | [日本語](how-to-advance-tasks-efficiently-ja.md) | **한국어**

## Kander란?

- Markdown으로 작업 카드를 작성합니다.
- 규칙에 따라 여러 작업을 조율합니다.
- 터미널 사용자 인터페이스(TUI)에서 진행 상황을 확인합니다.

## 설치하기

1. [Kander 2.0](https://github.com/dualface/kander/releases)을 설치하고(macOS는 `brew install dualface/tap/kander`, Windows는 `winget install --id 9PP6KKPM43KV -e --source msstore`) `kander install`로 서버를 설정합니다.
2. Git 저장소에서 `my-project`를 프로젝트 이름으로 바꿔 `kander init --project my-project`를 실행합니다. 안내에 따라 규칙 참조가 들어간 파일을 커밋합니다. [입문 가이드](getting-started-ko.md)

## 작업 카드는 어떻게 만드나요?

1. 사용자와 에이전트가 요구 사항을 논의하거나 사용자가 GitHub 이슈 검토를 요청합니다.
2. 함께 수행할 작업을 확정합니다.
3. 사용자가 에이전트에게 카드 작성을 요청합니다.

## 카드에는 무엇이 들어가나요?

- 작업의 복잡도에 따라 하나 이상의 Markdown 파일을 사용합니다.
- 프로젝트의 카드는 Kander 서버에 저장됩니다.
- 카드에 작업 설명, 할 일 목록, 인수 조건 체크리스트를 기록합니다.

## 카드를 시작하려면?

보통 에이전트가 먼저 시작할지 묻습니다. 사용자가 직접 에이전트에게 작업을 시작하라고 지시할 수도 있습니다.

## 작업은 어떻게 실행되나요?

에이전트는 규칙에 따라 `kander start`로 실행 담당 에이전트를 띄웁니다. 담당자는 카드에 적힌 작업을 수행합니다. 사용자는 `kander`를 실행해 TUI에서(또는 `kander web`으로 로컬 웹 UI에서) 모든 작업의 상태를 볼 수 있습니다.

## 터미널 보드

![백로그, 착수 대기, 작업 중, 리뷰 중, 완료 열이 있는 Kander 보드](images/how-to-advance-tasks/board.png)

> 참고: 이전 TUI 화면 스크린샷입니다. Kander 2.0에서는 카드의 `Unassigned` 표시가 사라졌으며 `m`으로 카드 작업 메뉴, `p`로 프로젝트 통합 보기, `g`로 GitHub Issues를 엽니다.

## Kander 2.0에서 진행 상황 확인하기

프로젝트에 연결된 저장소에서 `kander list working`으로 작업 중인 카드, `kander list review`로 리뷰 중인 카드를 조회합니다. `kander list --json`은 전체 카드를 보여 줍니다. `jq`로 각 상태의 카드 수를 집계할 수도 있습니다.

```sh
kander list --json | jq '.tasks | group_by(.state) | map({key: .[0].state, value: length}) | from_entries'
```

누적 완료량은 `result`가 `completed`인 카드를 셉니다. 주간 또는 월간 완료량은 `finished_at`을 현지 시간으로 변환해 기간을 지정합니다. 2026년 12월 26일 `quicktui` 보드의 전체 카드 3,342장 중 3,235장이 완료됐고 그중 최근 7일간 완료된 카드는 237장이었습니다. [프로젝트별 통계와 집계 방법](production-stats-ko.md)

## 실행 에이전트 설정하기

4단계 `DIFFICULTY`(`routine`, `standard`, `hard`, `frontier`)에 따라 에이전트와 모델을 다르게 지정해 품질과 비용의 균형을 맞춥니다.

![4단계 DIFFICULTY(routine, standard, hard, frontier)별 실행 에이전트, 모델, 추론 수준](images/how-to-advance-tasks/execution-agents.png)

> 참고: 이전 2단계 화면(인라인 실행 파일 및 프로세스 이름 필드 포함) 스크린샷입니다. Kander 2.0의 `Execution and models` 화면에서는 `routine`, `standard`, `hard`, `frontier` 4단계 `DIFFICULTY`와 대화 에이전트, 실행기를 설정하며, 실행 파일과 프로세스 정의는 Schema v2 에이전트 JSON 파일에 저장합니다.

## 리뷰 에이전트 설정하기

리뷰 역할별로 에이전트와 모델을 지정합니다. 서로 다른 모델이 교차 검토하면 각자 놓치기 쉬운 문제를 발견하는 데 도움이 됩니다.

![Review and models 설정: 규모별 PMQA / Security 역할과 review_mode](images/how-to-advance-tasks/review-agents.png)

> 참고: 이전 4역할(`PM`, `CSA`, `Hacker`, `QA`)과 인라인 리뷰 단계 선택 화면 스크린샷입니다. Kander 2.0에서는 `Review and models` 화면에 규모(`large` / `small`)별 `PMQA`·`Security` 역할과 `review_mode`(`separate` / `combined`)를 배치하고, `review_stages`(`auto` / `required` / `skip` / `self`)는 서버 Project Policy와 연동되는 별도의 `Review stages` 화면에서 설정합니다.

## 전체 작업 절차 적용하기

품질을 높이기 위해 모든 프로젝트에 Kander의 전체 규칙을 적용합니다. 옵션의 브랜치 및 이슈 화면에서는 브랜치 모드와 GitHub 이슈 완료 처리 인계 방식을 설정합니다.

## 오픈 소스 규칙 검토와 맞춤 설정

규칙 정의를 직접 확인할 수 있습니다. 프로젝트의 `AGENTS.md`나 `CLAUDE.md`에 작성한 사용자 정의 규칙이 Kander 기본 규칙보다 우선합니다.

## 감사합니다

도움이 됐다면 [Kander 저장소](https://github.com/dualface/kander)에 별을 남겨 주세요.
