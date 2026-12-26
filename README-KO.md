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
> 2026년 12월 26일 기준으로 Kander 2.0 서버 한 대에서 **프로젝트 17개와 작업 카드 5,544장**을 관리했습니다. QuickTUI 보드에서 완료한 카드는 **3,235장**입니다. [프로젝트별 통계와 집계 기준](docs/production-stats-ko.md)
>
> | 누적 완료 | 최근 7일 완료 | 최근 30일 완료 |
> | --- | --- | --- |
> | **5,373장**(96.9%) | **743장** | **2,031장** |
>
> 2026년 10월 29일까지의 v1 분석은 프로젝트 5개의 완료 카드 **2,477장**과 독립 리뷰 **2,865회**를 대상으로 했습니다. 리뷰 배치의 **51%**에서 반드시 처리해야 할 문제가 발견됐습니다. [리뷰 및 모델별 통계](docs/production-stats-ko.md#v1-리뷰와-모델-분석)
>
> [Kander 실전 회고](docs/KANDER_PRODUCTION_RETROSPECTIVE_KO.md) | [상세 분석 보고서](docs/KANDER_PRODUCTION_RETROSPECTIVE_FULL_KO.md)

![Kander 작업 흐름도(영어)](docs/workflow-en.svg)

### 주요 기능

- **독립 리뷰 게이트, 통합 리뷰 및 자체 리뷰 모드**. 구현과 리뷰를 물리적으로 분리하며, 역할별 분리 리뷰(`PMQA` / `Security`), 1라운드 통합 리뷰(`combined`), 실행 에이전트 자체 리뷰(`self`) 모드를 모두 지원합니다. PMQA는 논리·상태 전이 결함과 형식적인 통과(false-green) 테스트를 차단합니다.
- **4단계 난이도 라우팅 및 충돌 인식 스케줄링**. 3축 카드 평가(`DIFFICULTY`, `RISK`, `SCALE`)로 4개 난이도 단계별 실행 에이전트를 배정하고, Git 브랜치·파일 겹침을 정적 분석해 안전한 병렬 작업을 조정합니다.
- **터미널·작업 공간 격리 및 로컬 Web UI**. Git 워크트리와 `herdr-core` / `herdr` / `luvus` / `tmux` / `dsh` 컨테이너로 에이전트를 격리 실행하며, 터미널 칸반(`kander`)과 로컬 브라우저 UI(`kander web`)를 함께 제공합니다.
- **확장 가능한 플러그인 및 이벤트 아키텍처**. 선언형 Schema v2 에이전트 플러그인과 래퍼 스크립트(`kander agent`), 영구 Protocol 19 SQLite 이벤트 로그(`kander event`), 서버·워커 양쪽에서 동작하는 Webhook 및 Exec CLI 훅(`kander hook`), 그리고 CLI `--json` / `-` `stdin` / `--schema`와 HTTP `/api/v1` JSON API를 제공합니다.
- **SQLite 분산 서버 및 토큰 없는 GitHub 연동**. `kander server`(`project.sqlite` + `events.sqlite`)와 `kander worker`가 멀티 호스트 작업을 조율하며, 기존 `gh` 인증을 그대로 활용해 이슈를 조회·가져오기·동기화합니다.

## 1. 빠른 시작

Git과 함께 내장 에이전트(`Codex`, `Claude`, `Grok`, `Cursor`, `Pi`, `Devin`, `OpenCode`, `Kimi`, `Droid`, `Antigravity (agy)`) 또는 사용자 정의 Schema v2 에이전트 플러그인 중 하나 이상이 필요합니다.

**macOS**에서는 Homebrew로 설치합니다(프리릴리스는 `kander-beta`).

```sh
brew install dualface/tap/kander
# 프리릴리스 설치:
# brew install dualface/tap/kander-beta

kander
```

**Linux**에서는 실행 파일을 직접 내려받습니다.

```sh
ARCH=$(uname -m); [ "$ARCH" = x86_64 ] && ARCH=amd64; [ "$ARCH" = aarch64 ] && ARCH=arm64
curl -fsSL "https://github.com/dualface/kander/releases/latest/download/kander-linux-${ARCH}.tar.gz" | tar xz

./kander
```

**Windows**에서는 WinGet(`winget install Dualface.Kander`, 프리릴리스는 `Dualface.Kander.Beta`)으로 설치하거나 [릴리스](https://github.com/dualface/kander/releases)에서 `kander-windows-amd64.zip` 또는 `kander-windows-arm64.zip`을 내려받아 압축을 풀고 `kander.exe`를 실행합니다.

처음 실행할 때 설치가 필요하면 마법사가 열립니다. Kander 1.x에서 업그레이드한 경우 기존 `kanban/` 보드를 감지해 원키 가져오기 대화 상자나 업그레이드 마법사로 설정 마이그레이션 및 프로젝트 바인딩을 안내합니다(`kander migrate`로 언제든 다시 실행할 수 있으며, 자세한 내용은 [Kander 2.0 새로운 기능](docs/whats-new-2.0-ko.md)과 [Kander 1.x → 2.0 업그레이드 가이드](docs/upgrade-v1-to-v2.md) 참고). 설치를 마치면 다음 순서로 시작하세요.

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
| `Enter` | 카드 상세 보기 및 Vim 방식으로 탐색 |
| `m` | 카드 메뉴 열기(시작, 이동, 보관) |
| `p` | 전체 프로젝트 진행 중 작업 보기(`Enter`로 전환) |
| `g` | GitHub 이슈 목록 열기 및 가져오기 |
| `c` | 카드를 만들지 않고 별도의 대화 세션 열기 |
| `o` | 설정 및 워크플로 옵션 열기 |
| `y` | 선택한 카드 ID를 클립보드에 복사 |
| `/` | 카드 검색 및 필터링 |
| `r` | 보드 새로 고침 |
| `w` / `u` / `?` | 2.0 새로운 기능(`w`), 업그레이드 안내(`u`), 전체 도움말(`?`) |

[Kander 2.0 새로운 기능](docs/whats-new-2.0-ko.md) | [Kander 2.0 입문](docs/getting-started-ko.md) | [효율적인 작업 진행 방법](docs/how-to-advance-tasks-efficiently-ko.md)

## 2. 주요 명령

- `kander`로 대화형 터미널 칸반 보드를 엽니다.
- `kander web [--listen ADDR] [--allow-host NAME]... [--no-open]`으로 로컬 웹 UI(보드, 프로젝트 통합 `Projects` / `In flight` 보기, GitHub 이슈, 설정, 워크플로, Doctor, Agents, Hooks 관리)를 실행합니다. 기본적으로 루프백 주소에서만 수신하며, `--listen`으로 신뢰할 수 있는 LAN, Tailscale 또는 VPN 네트워크에 공개하고 `--allow-host`로 허용할 호스트 이름을 추가할 수 있습니다. 연결은 암호화되지 않은 HTTP이므로 공개 서버에 노출하지 마세요.
- `kander doctor`로 의존성, 에이전트·훅 정의, 실행기, 서비스 및 규칙 설정을 점검하고 복구합니다.
- `kander migrate [--guide] [--scan <dir>] [--from <project-dir>]`로 대화형 Kander 1.x → 2.0 업그레이드 마법사(설정 마이그레이션 요약, 기존 `kanban/` 프로젝트 일괄 스캔·가져오기 및 바인딩, 2.0 사용 안내)를 실행하거나 다시 실행합니다(`--guide`로 사용 안내만 바로 출력하며 `--json`을 지원합니다).
- `kander project <list|show|rename|rebind|policy>`로 서버 프로젝트 목록·상세 조회(오프라인 `list --data <DIR>` 포함), 이름 변경, 저장소 재바인딩, 서버 프로젝트 정책 관리를 수행합니다.
- `kander agent <list|show|check|migrate>`로 내장 및 전역 Schema v2 에이전트 플러그인을 조회(`list`), 출력(`show [--builtin] <name>`), 검증 및 탐색 프로브 실행(`check [--probe-discovery] <name>`), 기존 `config.json` 설정 마이그레이션(`migrate`)합니다.
- `kander hook <list|show|check|test|deliveries|retry|replay|reload>`로 `kander server`와 `kander worker`의 이벤트 기반 Webhook·Exec CLI 훅을 관리하고, 전달 이력 조회·드라이런/실전 테스트(`test --event-file -`, `--schema`)·과거 이벤트 재처리를 수행합니다.
- `kander event <list|tail>`로 프로젝트 등록이나 서비스 자동 시작 없이 Protocol 19 과거 이벤트를 조회(`list`)하거나 실시간 이벤트를 텍스트·NDJSON으로 스트리밍(`tail`)합니다.
- `kander server <start|stop|restart|status|import|export|maintain|retirement|gc>`로 분산 SQLite 보드 서버(`project.sqlite`, `events.sqlite`)를 운영하고 v1 가져오기, 읽기 전용 내보내기, 레지스트리 봉인 확인, 오프라인 유지보수를 실행합니다.
- **자동화 및 스크립트 지원**: 기본 `kander`, `web`, `worker`, `service run`, 그리고 `--guide` 없는 대화형 `kander migrate`를 제외한 모든 명령이 전역 `--json` 출력을 지원합니다. 22개 단일 파일 입력 인자 모두 `-`로 제한된 `stdin` 읽기를 지원하며, 16개 JSON 입력 명령 모두 프로젝트 바인딩 없이 `--schema` 스키마 조회를 제공합니다.

## 3. GitHub 연동

GitHub 저장소를 연결하려면 [GitHub CLI](https://cli.github.com/)가 필요합니다. Kander는 `gh`가 관리하는 인증 정보를 그대로 활용하며 토큰을 직접 요청하거나 읽거나 저장하지 않습니다.

터미널 보드에서 `g`를 누르면 GitHub 이슈 목록이 열립니다.

## 4. 자주 묻는 질문

#### 다른 에이전트에 카드를 넘기려면 어떻게 하나요?

보드에서 카드를 선택하고 `y`로 ID를 복사합니다. 작업 중인 에이전트를 중지하고 새 에이전트에게 “작업 카드 `TASK-ID`를 인계받아 계속 진행해 줘”라고 요청하세요. `TASK-ID` 자리에 복사한 ID를 넣습니다.

#### 공유 워크트리에서 여러 카드를 순차 인계하려면 어떻게 하나요?

선행 카드의 `spec.md`에 `HANDOFF_TO`로 다음 카드 ID를 지정한 뒤 `kander start plan`으로 계획을 확인하고 `kander start authorize`로 실행을 명시적으로 승인합니다. 상태 확인, 복구, 최종 보고서 조회는 `kander start status`, `kander start recover`, `kander start report`를 사용하세요(자세한 내용은 [선형 공유 워크트리 인계 계약](docs/handoff-contract.md) 참고).

#### 끝나지 않은 작업의 진행 상황은 어떻게 확인하나요?

Kander 규칙을 읽은 에이전트에게 미완료 카드의 현재 상태와 진행 상황을 알려 달라고 요청하세요.

## 5. 심화 문서

- [Kander 2.0 새로운 기능](docs/whats-new-2.0-ko.md)
- [Kander 2.0 입문](docs/getting-started-ko.md)
- [Kander 1.x → 2.0 업그레이드 가이드](docs/upgrade-v1-to-v2.md)
- [개발자 한 명과 에이전트 여섯 개](docs/one-developer-six-agents-ko.md)
- [여러 모델에 작업 배정하기](docs/multi-model-routing-ko.md)
- [로컬 웹 UI(`kander web`)](docs/web-ui.md)
- [에이전트 정의와 플러그인](docs/agent-definitions.md)
- [이벤트 기반 훅과 이벤트 스트림(`kander hook` / `kander event`)](docs/event-hooks.md)
- [구조화된 JSON 출력, `stdin` 및 `--schema`](docs/json-output.md)
- [분산 서버 및 HTTP `/api/v1`](docs/distributed-server.md)
- [리뷰 의견 처리와 완료 조건](docs/review-disposition.md)
- [카드 트랜잭션과 장애 복구](docs/card-transactions.md)
- [터미널 백엔드와 컨테이너 정의](docs/terminal-backend.md)
- [선형 공유 워크트리 인계 계약](docs/handoff-contract.md)
- [작업 그룹 및 오케스트레이션 종료 절차](docs/group-retirement.md)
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
