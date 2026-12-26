# Kander 2.0 새로운 기능

[English](whats-new-2.0.md) | [简体中文](whats-new-2.0-cn.md) | [繁體中文](whats-new-2.0-tw.md) | [日本語](whats-new-2.0-ja.md) | **한국어**

Kander 2.0은 보드 데이터 저장 위치를 저장소 내 `kanban/` 디렉터리에서 백그라운드 서버로 옮기고, 멀티 프로젝트 탐색, 멀티 호스트 실행, 자동 이어받기, 로컬 웹 UI, 난이도별 모델 라우팅, 이벤트 훅을 추가했습니다.

## 주요 기능

### 작업 자동 이어받기

작업 카드에 선행 작업(`PREREQUISITES`)이나 선형 공유 워크트리 체인(`HANDOFF_TO`)을 선언하고 한 번만 승인하면 `kander server`와 `kander worker`가 후속 작업을 순서대로 자동 시작합니다. 별도의 진행 관리 에이전트를 상시 띄워 둘 필요가 없습니다. 자세한 내용은 [Linear worktree handoff contract](handoff-contract.md) 및 [Scheduled execution and reports](handoff-contract.md#scheduled-execution-and-reports)를 참고하세요.

### 프로젝트 통합 보기

터미널 보드에서 `p`를 누르면 같은 서버에 등록된 모든 프로젝트의 `working` 및 `review` 카드를 한꺼번에 확인하고 `Enter`로 바로 이동할 수 있습니다. `kander web`에서도 `Projects` 및 `In flight` 화면으로 동일하게 확인할 수 있습니다. 자세한 내용은 [Local Web UI](web-ui.md) 및 [Distributed server](distributed-server.md)를 참고하세요.

### 로컬 웹 UI

`kander web`을 실행하면 터미널 보드와 같은 기능을 로컬 브라우저에서 사용할 수 있습니다. 실시간 동기화, 작업 상세, 시작·조작 폼, 설정, 워크플로 차트, GitHub Issues, 프로젝트 통합 보기를 모두 지원합니다. 자세한 내용은 [Local Web UI](web-ui.md)를 참고하세요.

### 멀티 호스트 실행

하나의 `kander server`에 여러 머신의 `kander worker`를 연결할 수 있습니다. `kander host list`로 온라인 호스트를 확인하고, `kander start --host <호스트명> <task-id>`로 작업을 실행할 머신을 지정할 수 있습니다. 자세한 내용은 [Distributed server](distributed-server.md)를 참고하세요.

### 모델 라우팅 및 리뷰 모드

작업 실행 단계는 `routine`, `standard`, `hard`, `frontier` 4단계로 나뉘며, 단계마다 에이전트·모델·추론 강도를 따로 지정할 수 있습니다. 리뷰 단계는 `auto`, `required`, `skip`, `self`(실행 에이전트의 자체 리뷰)를 지원하며, `combined` 모드로 리뷰 역할을 한 번에 묶어 토큰 소모를 줄일 수 있습니다. 자세한 내용은 [코딩 작업에 여러 모델 배정하기](multi-model-routing-ko.md) 및 [Workflow chart](workflow-chart.md)를 참고하세요.

### 이벤트 스트림 및 훅 (`kander hook`)

상태 전환, 작업 할당, 리뷰, 시작 지시 등 보드의 모든 활동은 순서가 보장된 영구 이벤트 로그로 기록됩니다. `kander event list`와 `kander event tail`로 이력을 조회하거나 실시간으로 추적할 수 있으며, `kander hook`으로 외부 서비스·봇에 웹훅을 보내거나 `kander server` / `kander worker` 호스트에서 로컬 스크립트를 실행할 수 있습니다. 자세한 내용은 [Event hooks](event-hooks.md)를 참고하세요.

## 1.x와의 주요 차이점

- 보드 데이터는 이제 백그라운드 서버에 저장됩니다. 기존 `kanban/` 디렉터리는 백업으로 그대로 남지만 더 이상 갱신되지 않습니다. 터미널 보드의 가져오기 안내 또는 `kander migrate`로 기존 1.x 보드를 가져올 수 있습니다.
- Kander는 더 이상 에이전트의 전역 설정 디렉터리를 수정하지 않습니다. 규칙은 각 프로젝트의 `AGENTS.md` 등 프로젝트 규칙 파일에 기록되므로 저장소에 커밋해야 합니다.
- 작업 그룹과 `orchestrate`는 종료되었으며, 연속 작업은 `PREREQUISITES`와 `HANDOFF_TO` 기반 자동 이어받기로 대체되었습니다.

자세한 마이그레이션 절차는 [Upgrading Kander from 1.x to 2.0](upgrade-v1-to-v2.md) 및 [Retiring task groups and orchestration](group-retirement.md)을 참고하세요.

## 터미널 내 업데이트 안내 창

`2.0.0` 정식 버전 이전(1.x, `beta`, `rc` 프리릴리스 포함)에서 업그레이드하면 터미널 보드를 열 때 2.0 업데이트 안내 창이 자동으로 표시됩니다(신규 설치나 `2.0.0` 이후 버전에서의 업그레이드에는 자동 표시되지 않습니다). `Enter` 또는 `Esc`로 이번에만 닫을 수 있고, `x`를 누르면 이후 업그레이드에서도 다시 자동으로 뜨지 않습니다. 보드 화면에서 언제든 `w`를 눌러 다시 열 수 있습니다.
