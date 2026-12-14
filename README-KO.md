<div align="center">

<img src="docs/images/kander-icon.svg" alt="Kander 로고" width="128">

# Kander

Kander는 여러 에이전트가 규칙에 따라 병렬로 개발할 수 있게 합니다. 독립 리뷰와 통합 전 검증을 거쳐 작업을 완료합니다.

[English](README.md) | [简体中文](README-CN.md) | [日本語](README-JA.md) | **한국어**

</div>

[![Kander를 이용한 여러 AI 에이전트의 칸반 작업 관리](docs/star-please.png)](https://github.com/dualface/kander)

> **실제 개발 현장에서 다듬은 도구**
>
> 2026년 8월부터 [QuickTUI](https://quicktui.ai/) 개발에 Kander를 사용했습니다. 코드 충돌, 경쟁 상태, 복잡한 버그를 해결하면서 에이전트 작업 배정, 독립 리뷰, 장애 복구 방식을 개선했습니다.
>
> 2026년 12월 14일 기준으로 Kander v2 서버 한 대에서 **프로젝트 9개와 작업 카드 4,377장**을 관리했습니다. QuickTUI 보드에서 완료한 카드는 **2,877장**입니다. [프로젝트별 통계와 집계 기준](docs/production-stats-ko.md)
>
> | 누적 완료 | 최근 7일 완료 | 최근 30일 완료 |
> | --- | --- | --- |
> | **4,222장**(96.5%) | **262장** | **1,387장** |
>
> 2026년 10월 29일까지의 v1 분석은 프로젝트 5개의 완료 카드 **2,477장**과 독립 리뷰 **2,865회**를 대상으로 했습니다. 리뷰 배치의 **51%**에서 반드시 처리해야 할 문제가 발견됐습니다. [리뷰 및 모델별 통계](docs/production-stats-ko.md#v1-리뷰와-모델-분석)
>
> [Kander 실전 회고](docs/KANDER_PRODUCTION_RETROSPECTIVE_KO.md) | [상세 분석 보고서](docs/KANDER_PRODUCTION_RETROSPECTIVE_FULL_KO.md)

![Kander 작업 흐름도(영어)](docs/workflow-en.svg)

### 주요 기능

- **2단계 독립 리뷰**. 구현과 리뷰는 별도 환경에서 진행합니다. PMQA는 기능과 상태 전이의 오류를 찾고 테스트가 실제 요구 사항을 검증하는지 확인합니다.
- **충돌을 고려한 작업 배정**. Git 브랜치와 수정할 파일이 겹치는지 살펴보고 동시에 진행할 작업을 정합니다.
- **터미널과 작업 공간 격리**. 각 에이전트는 별도의 Git 워크트리와 tmux 또는 herdr 환경에서 실행됩니다.
- **GitHub 연동**. 기존 `gh` 인증으로 보드에서 이슈를 조회하고 카드로 가져와 진행 상황을 동기화합니다.

## 1. 빠른 시작

Git과 함께 Codex, Claude, Grok, Cursor, Pi 중 하나 이상이 필요합니다.

**macOS**에서는 Homebrew로 설치합니다.

```sh
brew install dualface/tap/kander

kander
```

**Linux**에서는 실행 파일을 직접 내려받습니다.

```sh
ARCH=$(uname -m); [ "$ARCH" = x86_64 ] && ARCH=amd64; [ "$ARCH" = aarch64 ] && ARCH=arm64
curl -fsSL "https://github.com/dualface/kander/releases/latest/download/kander-linux-${ARCH}.tar.gz" | tar xz

./kander
```

**Windows**에서는 [릴리스](https://github.com/dualface/kander/releases)에서 `kander-windows-amd64.zip`을 내려받아 압축을 풀고 `kander.exe`를 실행합니다.

처음 실행할 때 설치가 필요하면 마법사가 열립니다. 설치를 마치면 다음 순서로 시작하세요.

1. 에이전트와 요구 사항을 논의하고 목표와 인수 조건을 정합니다. 계획 모드 사용을 권장합니다.
2. Kander 규칙을 읽은 에이전트가 칸반에서 작업을 시작할지 물으면 확인합니다. 에이전트가 카드를 만들고 작업을 시작합니다.
3. 요구 사항이 여러 개라면 각각 1~2단계를 반복해 작업을 배정합니다.
4. 터미널에서 보드를 열어 진행 상황을 확인합니다.

```sh
kander
```

![터미널 칸반 보드](docs/kanban-screenshot-01.png)

> 위 화면은 [QuickTUI](https://quicktui.ai/)의 실제 개발 보드입니다. QuickTUI로 컴퓨터의 에이전트를 원격 조작할 수 있습니다. iOS, Android, macOS, Linux, Windows를 지원하며 호스트 한 대는 무료입니다.

### 터미널 칸반 단축키

| 키 | 기능 |
| --- | --- |
| `Space` / `Enter` | 카드 상세 보기 및 Vim 방식으로 탐색 |
| `m` | 카드 메뉴 열기(시작, 이동, 보관) |
| `g` | GitHub 이슈 목록 열기 및 가져오기 |
| `c` | 카드를 만들지 않고 별도의 대화 세션 열기 |
| `y` | 선택한 카드 ID를 클립보드에 복사 |
| `/` | 카드 검색 및 필터링 |
| `r` | 보드 새로 고침 |

[Kander v2 입문](docs/getting-started-ko.md) | [효율적인 작업 진행 방법](docs/how-to-advance-tasks-efficiently-ko.md)

## 2. 주요 명령

- `kander`로 터미널 칸반 보드를 엽니다.
- `kander doctor`로 의존성, 에이전트 사용 가능 여부, 실행기 및 규칙 설정을 점검하고 복구합니다.
- `kander agent list`로 내장 및 전역 에이전트 정의를 확인합니다. `kander agent show [--builtin] <name>`은 스키마 v2 정의를 출력합니다. `kander agent check [--probe-discovery] <name>`은 정의를 검증하며 선택적으로 에이전트 탐색도 확인합니다.

## 3. GitHub 연동

GitHub 저장소를 연결하려면 [GitHub CLI](https://cli.github.com/)가 필요합니다. Kander는 `gh`가 관리하는 인증 정보를 그대로 활용하며 토큰을 직접 요청하거나 읽거나 저장하지 않습니다.

터미널 보드에서 `g`를 누르면 GitHub 이슈 목록이 열립니다.

## 4. 자주 묻는 질문

#### 다른 에이전트에 카드를 넘기려면 어떻게 하나요?

보드에서 카드를 선택하고 `y`로 ID를 복사합니다. 작업 중인 에이전트를 중지하고 새 에이전트에게 “작업 카드 `TASK-ID`를 인계받아 계속 진행해 줘”라고 요청하세요. `TASK-ID` 자리에 복사한 ID를 넣습니다.

#### 작업 그룹 전체를 넘기려면 어떻게 하나요?

그룹에 속한 카드의 ID를 복사하고 새 에이전트에게 “조정자 역할로 `TASK-ID`가 속한 그룹을 인계받아 진행해 줘”라고 요청하세요.

#### 끝나지 않은 작업의 진행 상황은 어떻게 확인하나요?

Kander 규칙을 읽은 에이전트에게 미완료 카드의 현재 상태와 진행 상황을 알려 달라고 요청하세요.

## 5. 심화 문서

- [개발자 한 명과 에이전트 여섯 개](docs/one-developer-six-agents-ko.md)
- [여러 모델에 작업 배정하기](docs/multi-model-routing-ko.md)
- [리뷰 의견 처리와 완료 조건](docs/review-disposition.md)
- [카드 트랜잭션과 장애 복구](docs/card-transactions.md)
- [터미널 백엔드와 컨테이너 정의](docs/terminal-backend.md)
- [에이전트 정의와 플러그인](docs/agent-definitions.md)
- [작업 지시의 영속성과 복구](docs/durable-dispatch.md)
- [GitHub 이슈 가져오기 및 결과 처리](docs/github-issue-import.md)

## 6. 라이선스

[MIT 라이선스](LICENSE)를 따릅니다.

## 7. 변경 이력

버전별 변경 사항은 [CHANGELOG.md](CHANGELOG.md)에서 확인하세요.

## 8. 저자의 다른 프로젝트

[dualface](https://dualface.dev/)의 다른 프로젝트도 살펴보세요.

- [Ullage](https://github.com/dualface/ullage-cli)는 Claude, ChatGPT, Grok, Cursor 등의 구독 사용량을 보여 주는 로컬 데몬과 CLI입니다.
- [ste-zh](https://github.com/dualface/ste-zh)는 ASD-STE100 원칙에 따라 에이전트가 중국어로 결론을 먼저 제시하고 일관된 상태 용어와 검증 결과를 사용하도록 돕는 스킬입니다.
- [ask-user-question](https://github.com/dualface/ask-user-question)은 구조화된 질문 도구로 사용자에게 결정을 요청하는 스킬입니다. 도구를 사용할 수 없으면 번호를 붙인 텍스트 질문을 사용합니다.
- [QuickTUI](https://quicktui.ai/)는 스마트폰에서 코딩 에이전트를 다루는 터미널입니다. 직접 호스팅하고 연결할 수 있으며 호스트 한 대는 무료입니다.
