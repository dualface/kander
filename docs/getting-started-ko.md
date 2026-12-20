# Kander v2 입문 가이드 — 여러 에이전트로 처음부터 병렬 개발하기

[简体中文](getting-started-cn.md) | [日本語](getting-started-ja.md) | **한국어**

처음 AI로 코드를 작성할 때는 대개 채팅 창을 열고 프로젝트 전체를 한 번에 만들어 달라고 합니다.

간단한 스크립트라면 잘 됩니다. 프로젝트가 조금만 커져도 이런 문제가 잇따라 생깁니다.

- 뒷부분을 고치자 앞에서 잘 작동하던 기능이 망가집니다.
- 테스트는 모두 통과했는데 기능이 의도와 다르게 동작합니다.
- 두 창에서 AI에 동시에 일을 맡기면 서로의 코드를 덮어씁니다.

[Kander](https://github.com/dualface/kander)는 이런 문제를 해결하기 위해 **명확한 규칙에 따라 여러 에이전트의 작업을 칸반 보드에서 조율하는 시스템**입니다. 코드 작성은 에이전트가 맡습니다. Kander는 요구사항을 인수 조건이 담긴 작업 카드로 나누고 분리된 Git Worktree에서 병렬로 실행합니다. 독립적인 리뷰 에이전트가 결과물을 검토한 후 차례대로 주 브랜치에 병합합니다.

Kander v2는 클라이언트와 서버로 구성됩니다. 로컬 컴퓨터나 LAN에서 상시 실행되는 `kander server`가 보드와 작업 담당권을 관리합니다. 클라이언트와 백그라운드 worker는 에이전트 실행, Worktree 관리, Git 상태 동기화를 맡습니다.

이 가이드에서는 웹 할 일 관리 앱(Todo)을 처음부터 만들며 Kander v2의 전체 작업 흐름을 익힙니다. 백엔드는 Python으로, 프런트엔드는 복잡한 빌드 도구 없이 순수 JavaScript로 작성합니다.

**목차**

- [준비물](#준비물)
- [프로젝트 만들기](#프로젝트-만들기)
- [Kander 설치하기](#kander-설치하기)
- [고성능 모델로 계획 세우기](#고성능-모델로-계획-세우기)
- [검증 가능한 계획 작성하기](#검증-가능한-계획-작성하기)
- [카드 진행 상황 살펴보기](#카드-진행-상황-살펴보기)
- [리뷰 주기](#리뷰-주기)
- [카드 병렬 실행하기](#카드-병렬-실행하기)
- [결과물 인도하기](#결과물-인도하기)
- [Kander가 적합한 경우와 그렇지 않은 경우](#kander가-적합한-경우와-그렇지-않은-경우)

---

## 준비물

시작하기 전에 다음 항목을 준비하세요.

1. Git과 원격 저장소(이 예제에서는 `origin` 필수)
    - `git config user.name`과 `git config user.email`을 설정합니다.
    - GitHub, GitLab 또는 자체 Git 서버에 빈 원격 저장소를 준비합니다.
    - 이 예제에서는 `origin`을 통해 작업 커밋과 리뷰 증빙을 동기화합니다. 한 컴퓨터에서만 개발한다면 v2에서는 `kander init --local --project todo-demo`로 로컬 저장소를 연결할 수도 있습니다.
2. 코딩 에이전트 CLI 하나 이상
    - Kander는 10개의 주요 CLI 에이전트 정의(Claude Code, Codex, Grok, Cursor, Pi, Devin, Droid, Kimi, OpenCode, Antigravity/`agy`)를 기본 내장하고 있으며, Schema v2 플러그인(`kander agent`)으로 사용자 정의 에이전트도 추가할 수 있습니다. 적어도 하나에 로그인하고 터미널에서 정상적으로 실행되는지 확인합니다.
    - **서로 다른 회사의 에이전트나 모델 두 개를 준비하는 것을 권장합니다.** 구현과 리뷰에 다른 회사의 모델을 사용하면 양쪽이 같은 문제를 놓칠 가능성이 줄어듭니다. 계획은 고성능 모델에, 간단한 구현은 빠른 모델에 맡기세요.
3. tmux(권장)
    - Kander는 에이전트마다 별도의 tmux 창을 열어 병렬로 실행합니다. 언제든 창을 전환해 지켜보거나 직접 작업을 이어갈 수 있습니다.
    - macOS에서는 Homebrew로 설치합니다.

        ```bash
        brew install tmux
        ```

4. Python 3.11+
    - 백엔드는 Python을 쓰고 lint에는 `ruff`, 테스트에는 `pytest`, 저장소에는 표준 라이브러리 `sqlite3`를 사용합니다. 프런트엔드는 빌드 의존성이 없는 HTML/CSS/JS입니다. `uv`를 권장하며 기본 제공되는 `python3 -m venv`도 사용할 수 있습니다.

---

## 프로젝트 만들기

로컬에 빈 저장소를 만들고 첫 커밋을 작성한 다음 원격 저장소 `origin`에 연결합니다.

```bash
mkdir todo-demo && cd todo-demo
git init -b main
```

간단한 `README.md`와 `.gitignore`를 작성하고 커밋한 다음 원격 저장소에 푸시합니다.

```bash
echo "# Todo Demo" > README.md
cat <<'EOF' > .gitignore
.venv/
__pycache__/
*.pyc
*.db
data/
EOF

git add README.md .gitignore
git commit -m "chore: initial commit"

# Replace this URL with your own remote repository URL (required).
git remote add origin git@github.com:<your-name>/todo-demo.git
git push -u origin main
```

> 이 예제에서는 원격 저장소를 사용하므로 먼저 `git remote add origin`과 `git push`를 실행하세요. 푸시한 커밋을 기준으로 카드마다 독립된 Git Worktree와 작업 브랜치를 생성합니다.

---

## Kander 설치하기

### 1. 실행 파일 설치하기

macOS(Homebrew)

```bash
brew install dualface/tap/kander-beta
```

Linux / Windows

[GitHub Releases](https://github.com/dualface/kander/releases)에서 운영체제에 맞는 v2 압축 파일을 내려받아 압축을 풉니다. `kander`(Windows는 `kander.exe`)를 `PATH`에 등록된 디렉터리에 넣습니다.

> Homebrew로 Kander 1.x를 설치했다면 먼저 `brew uninstall kander`를 실행해 `PATH`에 두 버전이 함께 남지 않도록 합니다.

### 2. 설치 마법사 실행하기

실행 파일을 설치한 후 다음 명령을 실행합니다.

```bash
kander install
```

마법사의 안내에 따라 기본 설정을 마칩니다.

- 화면 언어를 선택합니다.
- 내장 규칙을 `---/.agents/kander/`에 풉니다. 각 에이전트의 전역 설정 파일은 그대로 사용할 수 있습니다.
- 서비스 모드를 선택합니다. 혼자 로컬에서 쓴다면 이 컴퓨터에 서비스를 설치하는 옵션을 선택합니다. 기본 수신 주소는 `127.0.0.1:7878`이며 로컬 server와 worker가 서비스로 등록됩니다.

설치 후 진단을 실행해 Kander가 에이전트와 터미널 실행기를 감지했는지 확인합니다.

```bash
kander doctor
```

### 3. 프로젝트에서 Kander 초기화하기

앞에서 만든 `todo-demo` 디렉터리로 돌아가 tmux 세션을 시작합니다. 이미 그 디렉터리에 있다면 첫 줄을 건너뜁니다.

```bash
cd todo-demo
tmux new -s todo-demo
```

이후 `kander` 명령은 이 tmux 세션에서 실행하세요. 각 에이전트가 같은 세션의 새 창에서 자동으로 열립니다.

`todo-demo` 세션에서 초기화 명령을 실행해 현재 저장소를 Kander 서버의 프로젝트에 연결합니다.

```bash
kander init --project todo-demo
```

이 명령은 네 가지 작업을 수행합니다.

1. `kander server`에 `todo-demo`를 등록하고 현재 저장소의 `origin` URL을 연결합니다. v2는 보드를 서버의 프로젝트별 `project.sqlite` 데이터베이스에서 통합 관리하므로 로컬 프로젝트에 `kanban/` 디렉터리를 만들지 않습니다.
2. 프로젝트 루트의 `.kander-config.json`에 연결에 필요한 설정만 기록합니다.
3. `AGENTS.md`에 `---/.agents/kander/KANDER-AGENTS.md` 참조를 추가합니다. 기존 `CLAUDE.md`가 있으면 해당 형식에 맞게 처리합니다.
4. `kander policy init`으로 프로젝트 정책을 설정하도록 안내합니다. 브랜치 모델, 카드 규모별 리뷰 단계 사용 여부, 에이전트 대화 언어를 정합니다. 연습용으로는 `main-only`, 실제 프로젝트에서는 흔히 `main-develop`을 씁니다. 여기서는 `main-only`를 선택해 작업 브랜치를 `main`에 직접 병합합니다.

**꼭 커밋하세요.** `kander init`은 Git에 직접 쓰지 않습니다. 생성된 규칙 참조는 직접 커밋해야 합니다. `kander init`이 출력하는 변경 파일 목록에 `CLAUDE.md`가 있다면 `git add`에 포함하세요.

```bash
git add AGENTS.md .kander-config.json
git commit -m "chore: initialize kander project rules"
git push
```

이 단계는 중요합니다. Kander는 카드 실행 시 기준 커밋에 프로젝트 규칙 참조가 있는지 확인합니다. 그래야 분리된 각 Worktree에서 규칙을 자동으로 읽을 수 있습니다.

### 4. 대화·실행·리뷰 모델 설정하기

`kander`를 실행해 터미널 보드를 엽니다. 빈 보드에 처음 들어가면 시작 안내가 표시됩니다. `Esc`로 닫고 `o`를 눌러 옵션을 엽니다.

![처음 연 Kander 터미널 보드](images/getting-started/01-welcome.png)

이용 중인 구독에 맞춰 세 가지 용도의 모델을 설정합니다.

- 대화용 에이전트와 모델은 요구사항 논의와 작업 생성을 맡습니다.
- 실행용 에이전트와 모델은 작업을 수행합니다.
- 리뷰용 에이전트와 모델은 결과물을 검토합니다.

![작업 실행 모델과 대화 모델 설정](images/getting-started/02-execution-models.png)

작업은 변경 파일 수가 아니라 난이도(`DIFFICULTY`), 위험(`RISK`), 범위(`SCALE`) 세 축으로 평가합니다. 실행 단계에서는 `DIFFICULTY` 4단계(`routine` / `standard` / `hard` / `frontier`)별로 에이전트와 모델을 라우팅하고, 리뷰 단계에서는 파생된 `SIZE`(Large / Small)로 리뷰 절차를 제어합니다. 아래 항목 중 하나라도 해당하거나 판단이 어려우면 Large로 분류합니다.

- 여러 모듈이나 단계에 걸칩니다.
- 모듈 간 또는 프로세스 간 프로토콜이나 인터페이스를 추가하거나 변경합니다.
- 동시성, 재시도 또는 상태 머신을 다룹니다.
- 인증이나 자격 증명 등 보안 경계를 다룹니다.
- 카드를 만들 때 아직 결정하지 않은 설계 사항이 있습니다.

리뷰는 기본적으로 두 단계로 진행합니다(설정에서 `review_mode`를 `combined`로 지정하면 단일 통합 리뷰로 실행할 수도 있습니다).

- PMQA는 결과물이 작업 목표에 부합하는지 확인하고 오류와 누락을 지적합니다.
- Security는 구현상의 보안 문제와 외부 공격 위험을 검토합니다.

![리뷰 역할과 모델 설정](images/getting-started/03-review-models.png)

예시로 요구사항 논의와 작업 생성에는 최상위 모델(예: `opus-5.5-high`), 실행에는 난이도 단계에 맞춰 고성능 모델과 빠른 모델(예: `gpt-6.2-sol-high`)을 조합하고, 리뷰에서는 구현과 다른 벤더 모델로 교차 검토(예: PMQA는 `opus-5.5-medium`, Security는 보안 분석에 강하고 작업을 과도하게 막지 않는 모델)하는 구성을 권장합니다. 실제 모델 이름은 현재 사용 가능한 모델에 맞춰 지정하세요.

---

## 고성능 모델로 계획 세우기

AI로 개발하다 보면 비용이 낮은 모델에 모호한 요구사항을 던져 작업을 시작한 뒤 버그가 쌓이면 고성능 모델로 수습하는 경우가 많습니다.

Kander의 작업 흐름에서는 **가장 뛰어난 모델을 계획 단계에 쓰는 것이 비용 대비 효과가 큽니다.**

계획 단계에서는 두 가지가 중요합니다.

1. 모듈 경계를 명확히 합니다. 인터페이스와 계층을 확정하면 이후 구현 카드를 서로 간섭 없이 진행할 수 있습니다.
2. 의존 관계를 정확히 파악합니다. 어떤 작업을 순차적으로 처리하고 어떤 작업을 병렬로 실행할지 여기서 결정합니다.

`todo-demo` 디렉터리에서 `kander`를 실행하고 `c`를 눌러 대화창을 연 후 다음 프롬프트를 입력합니다.

```text
웹 할 일 관리 앱(Todo App)을 처음부터 만들려고 합니다.
- Python 3(FastAPI 또는 표준 라이브러리, lint는 ruff, 테스트는 pytest)와 번들링이나 빌드가 필요 없는 순수 HTML/CSS/JS를 사용합니다.
- 프로젝트 골격과 lint → 기본 프런트엔드 화면(백엔드 및 영구 저장 없음) → 목록을 일반 텍스트로 저장하는 Python 백엔드 → SQLite로 저장소 이전 순서로 진행합니다. 동시에 화면에 현대적인 테마를 적용합니다.

아직 코드를 작성하지 말고 디렉터리 계층과 작업 카드 분할 방안을 설계해 주세요.
1. 표현 계층, 로직 계층, 데이터 계층을 완전히 분리하고 각각 별도 파일에 구현하세요.
2. 카드별 의존 관계를 명시하고 어떤 카드를 안전하게 병렬 실행할 수 있는지, 파일 충돌이 일어나지 않는 이유를 설명하세요.
3. 카드별로 직접 실행할 수 있는 인수 체크리스트를 작성하세요.
```

`Ctrl+S`를 눌러 에이전트를 실행하고 논의를 시작합니다.

![c로 대화창을 열고 계획 프롬프트 입력](images/getting-started/04-chat-prompt.png)

Plan five cards. Card 1 creates the scaffold. Card 2 defines the interfaces. Cards 3 and 4 both modify storage, so run them in order. Card 5 can run alongside the storage work once card 2 has delivered its interfaces. See [planning and authorization](handoff-contract.md).

표준 라이브러리만 쓸지, SQLite가 안정화된 후 일반 텍스트 구현을 정리할지 등 기술적인 선택 사항은 모델이 먼저 제시합니다. 간단히 답해 결정하면 됩니다.

![기술 세부 사항과 구현 방식 확인](images/getting-started/06-plan-confirm-details.png)

이렇게 나눌 수 있는 이유는 카드 2에서 세 계층의 파일 경계를 미리 정했기 때문입니다.

```text
todo-demo/
├── app/
│   ├── server.py      # Python HTTP 서버(정적 리소스와 추후 추가할 API 경로)
│   └── storage.py     # 백엔드 저장소 추상화(카드 3의 텍스트 → 카드 4의 SQLite)
├── web/
│   ├── index.html     # 표현 계층, 페이지 구조
│   ├── styles.css     # 표현 계층, 테마(카드 5의 주요 작업 대상)
│   ├── ui.js          # 표현 계층, DOM 렌더링과 이벤트 바인딩
│   ├── logic.js       # 로직 계층, 할 일 처리 규칙과 상태 전이
│   └── store.js       # 데이터 계층, 프런트엔드 저장소 어댑터(메모리 → HTTP API)
└── tests/             # pytest 테스트
```

---

## 검증 가능한 계획 작성하기

카드를 나누는 것은 첫 단계입니다. Kander의 작업 카드는 실행 에이전트와 리뷰 에이전트가 함께 지켜야 하는 계약입니다.

카드에 '기본 웹 화면 만들기'만 적으면 실행 에이전트가 임의로 해석할 수 있고 리뷰 에이전트도 합격 여부를 판단할 수 없습니다.

제가 말하는 **검증 가능한 계획**에는 카드마다 적어도 다음 네 가지가 명확히 적혀 있어야 합니다.

1. 작업 범위와 제외 항목을 명시합니다. 특히 제외 범위를 확실히 정해 다음 카드의 작업까지 미리 건드리지 않도록 합니다.
2. 모듈과 파일 경계를 정합니다. 수정 가능한 파일과 변경 금지된 인터페이스 시그니처를 명시합니다.
3. '사용하기 편하다' 같은 표현을 재현하고 결과를 판정할 수 있는 구체적인 동작으로 바꿔 인수 체크리스트를 만듭니다.
4. 검증 명령을 통일합니다. 모든 카드에서 `ruff check .`, `pytest` 같은 공통 lint와 테스트를 통과하고 실제 출력을 남깁니다.

카드 2를 예로 실제 작업 카드 본문을 작성해 보겠습니다.

```markdown
## 목표

할 일 추가, 완료 처리와 취소, 삭제를 지원하는 기본 웹 화면을 구현한다.
표현 계층, 로직 계층, 데이터 계층을 완전히 분리해 이후 백엔드 연결과 테마 변경의 경계를 명확히 한다.

## 범위와 경계

- 수정 가능 범위는 `web/index.html`, `web/styles.css`, `web/ui.js`, `web/logic.js`, `web/store.js`, `tests/`이다.
- 메모리에만 저장한다. 백엔드 영구 저장 API를 구현하지 않고 `localStorage`와 `sessionStorage`도 사용하지 않는다.
- 각 계층의 제약
    - `web/ui.js`는 DOM 렌더링과 이벤트 바인딩만 담당하며 내부 배열이나 저장소를 직접 조작하지 않는다.
    - `web/logic.js`는 `store.js`의 비동기 인터페이스(`list()` / `add(title)` / `toggle(id)` / `remove(id)`)에만 의존하고 DOM API는 사용하지 않는다.
    - `web/store.js`는 우선 메모리 버전을 제공하고 카드 3에서 HTTP 요청으로 전환할 수 있도록 비동기 메서드 시그니처를 유지한다.

## 인수 체크리스트

- [ ] 비어 있지 않은 제목을 입력하고 제출하면 목록에 할 일이 하나 추가되고 입력란이 비워진다.
- [ ] 빈 문자열이나 공백만 입력하면 생성을 차단하며 빈 항목이 나타나지 않는다.
- [ ] 완료를 클릭하면 완료 상태로 바뀌고 다시 클릭하면 취소된다. 다른 항목에는 영향이 없다.
- [ ] 삭제를 클릭하면 항목이 즉시 사라지고 남은 개수가 갱신된다.
- [ ] 정적 검사로 `web/logic.js`에 `document` / `window` 호출이 없으며 `web/ui.js`에 저장소 직접 읽기와 쓰기가 없음을 확인한다.

## 검증 명령

- `ruff check .` 통과.
- `pytest` 통과(정적 파일 제공 및 계층별 인터페이스 계약 검증 포함).
- 로컬에서 서버를 실행하고 체크리스트에 따라 추가, 빈 입력 차단, 완료 전환, 삭제를 하나씩 검증한다.
```

카드 5(현대적인 테마)의 파일 경계와 비교해 보세요. 카드 5에는 다음과 같이 명시합니다.

> `web/styles.css`와 `web/index.html` / `web/ui.js`의 스타일 클래스명 및 레이아웃 구조만 수정한다. `web/logic.js`, `web/store.js`, `app/`은 수정하지 않는다.

카드 3과 4는 `app/`과 `web/store.js`만 수정합니다. 이렇게 하면 양쪽 작업이 분리됩니다.

모델과 계획을 확정하면 Kander 규칙을 읽은 에이전트가 코드를 변경하기 전에 표준 실행 옵션을 제시합니다.

1. 계획을 승인하고 보드에 카드를 만든 뒤 현재 세션에서 직접 맡아 실행합니다.
2. Create cards and authorize Kander to launch their executors.
3. 계획을 승인하고 카드만 만들어 지시할 때까지 백로그에 둡니다.
4. 계획을 승인하고 보드를 건너뛰어 현재 세션에서 직접 변경합니다.

With option 2, preview the dependencies and authorize the selected cards together. The host schedules them as their prerequisites become available.

> 1---3번을 선택하면 카드가 생성되어 보드에 표시됩니다. 이 실습에서는 4번을 선택하지 마세요.

실행 방식을 선택하면 에이전트가 카드를 생성하고 자체 리뷰와 독립 리뷰를 진행합니다.

아무리 뛰어난 모델도 첫 계획에서 빠뜨리는 부분이 있습니다. 경험상 한 차례 리뷰만으로도 확실히 개선됩니다. 모든 문제를 한 번에 찾기는 어렵지만 계획 자체를 반복해서 리뷰할수록 추가 효과는 줄어듭니다. 실행 중에 드러난 문제는 이후에도 고칠 기회가 있습니다.

분할이 끝나면 보드로 돌아가 생성된 카드를 확인합니다. 카드를 선택하고 `Enter`로 전체 내용을 본 다음 `Esc`로 닫습니다.

![카드 생성이 끝나고 카드 1이 진행 중인 상태](images/getting-started/08-board-running.png)

보드는 백로그(Backlog), 대기 중(Todo), 진행 중(Working), 리뷰 중(Review), 완료(Done)의 다섯 열로 구성됩니다.

A newly created card stays in backlog until authorized. Creation alone cannot start an executor.

---

## 카드 진행 상황 살펴보기

앞에서 1번이나 2번을 선택했다면 의존 순서대로 작업이 자동으로 진행됩니다. 3번(카드만 생성)을 선택했다면 카드 1(프로젝트 골격과 lint)을 선택하고 `m`을 눌러 작업 시작을 선택하세요.

카드 1이 시작되면 내부에서 세 가지 일이 일어납니다.

1. 카드 1이 백로그에서 대기 중으로 이동합니다. 담당자가 맡아 실행을 시작하면 진행 중으로 바뀝니다.
2. Kander가 카드 1에 독립된 작업 브랜치와 Git Worktree를 할당한 뒤 `tmux`의 새 창에서 실행 에이전트를 시작합니다.
3. 실행 에이전트가 카드 계약을 읽고 `pyproject.toml`을 초기화합니다. `ruff`와 `pytest`를 설정하고 최소한의 디렉터리 구조를 만든 다음 `ruff check .`과 `pytest`를 통과하면 코드를 커밋합니다.

보드에서 단축키 몇 개만 사용하면 로그를 계속 지켜보지 않아도 전체 상황을 파악할 수 있습니다.

| 키 | 기능 |
| ------- | -------------------------------------------- |
| `Enter` | 선택한 카드의 전체 내용, 인수 체크리스트, 실행 기록 보기 |
| `m` | 카드 작업 메뉴 열기(시작, 상태 이동, 보관 등) |
| `y` | 선택한 카드의 작업 ID 복사 |
| `/` | 카드 검색 또는 필터링 |
| `c` | 카드를 차지하지 않고 자유롭게 논의할 별도 대화 세션 열기 |
| `r` | 보드 상태 수동 새로고침 |

프로젝트 디렉터리에서 `kander list working`을 실행하면 진행 중인 카드, `kander list review`를 실행하면 리뷰 중인 카드를 볼 수 있습니다. 전체 프로젝트는 `kander list --json`으로 확인하고, 브라우저에서 보드를 보려면 `kander web`으로 로컬 웹 UI를 열 수도 있습니다. 스크립트 자동화나 이벤트 연동이 필요하면 입력 명령의 `--schema` 및 `-` 표준 입력 지원과 함께 `kander events list/tail`, `kander hook`(Webhook / Exec 이벤트 훅), `kander server export`를 활용할 수 있습니다. `state`로 묶으면 열별 분포를 알 수 있고 `result`가 `completed`인 카드를 세면 누적 완료 건수를 알 수 있습니다.

2026년 12월 14일 QuickTUI 보드의 카드 2,990장 중 2,877장은 완료됐고 76장은 보관됐으며 12장은 휴지통에 있었습니다. 계속 확인해야 할 나머지 **25장** 중 9장은 진행 중, 2장은 리뷰 중이었습니다. 최근 한 주의 완료 건수를 보려면 완료된 카드를 `finished_at`으로 필터링하세요. 12월 8일부터 14일 오전까지 **161장**이 완료됐습니다. [9개 프로젝트 통계 보기](production-stats-ko.md)

각 에이전트가 하는 일을 보려면 `tmux`에서 `Ctrl+b`를 누른 뒤 `w`를 누르세요. 창 목록을 열어 실행 중인 창을 미리 보고 전환할 수 있습니다.
![tmux에서 Ctrl+b w로 창 목록 보기](images/getting-started/09-tmux-windows.png)

Kander는 역할마다 별도 창을 할당하고 자동으로 이름을 붙여 서로 간섭하지 않도록 합니다.

- `1:kander`는 터미널 보드의 기본 화면입니다.
- `2:chat-...`는 방금 계획을 논의한 대화 세션입니다.
- `4:kb-...`는 개별 카드를 실행하는 에이전트 창입니다. 창 이름은 카드 제목에 대응합니다.

커서를 위아래로 움직이면 아래쪽에서 실시간 출력을 미리 볼 수 있습니다. `Enter`를 눌러 해당 창으로 들어가 관찰하거나 직접 개입하세요. `Ctrl+b` + `w`(또는 `Ctrl+b` + `1`)로 보드에 돌아옵니다.

After card 1 delivers, Kander can start card 2 under the same authorization.

---

## 리뷰 주기

For a repository-bound task, the executor closes review in the working state. The review column holds the published delivery during integration.

같은 에이전트가 코드와 테스트를 모두 작성하고 '전부 통과했다'고 보고해도 문제가 숨어 있을 수 있습니다. 정상 경로만 테스트했거나 테스트를 통과시키기 위해 검증 조건을 완화했을 수 있습니다.

Kander는 **실행 환경과 리뷰 환경을 물리적으로 분리합니다.**

1. 독립적인 리뷰 에이전트 실행
    - Kander는 격리된 리뷰 환경에서 다른 에이전트를 실행하고 카드의 인수 체크리스트와 이번 커밋의 diff를 전달합니다. 실행 에이전트와 다른 회사의 모델을 권장합니다.
2. 역할별 리뷰
    - PMQA는 제품과 품질 관점에서 인수 체크리스트를 하나씩 확인하고 기능 누락, 경계 조건 오류, 아키텍처 위반, 결함을 놓치고도 통과하는 테스트를 찾습니다. 카드 2의 `web/logic.js`에서 `document`에 접근하거나 `web/ui.js`에 비즈니스 판단 로직을 넣으면 아키텍처 위반입니다.
    - Security는 입력 검증, 파일 경로 안전성, SQL 인젝션, 오류 처리 시 정보 유출 등을 살핍니다. 카드 3의 일반 텍스트 파일 경로와 동시 접근 안전성, 카드 4의 `sqlite3` 구문이 모두 매개변수화되었는지가 주요 확인 대상입니다.
3. 지적 사항별 검증과 처리 기록
    - 리뷰 에이전트는 문제를 완료를 막는 항목과 그 외 항목으로 구분해 기록합니다.
    - **실행 에이전트는 지적을 그대로 수용하거나 무시하지 않고 반드시 하나씩 검증해야 합니다.**
        - 실제 문제라면 코드를 수정하고 테스트를 보완한 다음 리뷰 에이전트가 해결을 확인할 때까지 변경분을 다시 리뷰합니다.
        - 오탐이라면 구체적인 코드 위치와 논리적 근거를 제시하고 공식적으로 기각합니다.
        - 실제로 개선할 수 있지만 이번 카드 범위 밖에 있는 작은 사항은 연기할 수 있습니다. Kander가 프로젝트의 잔여 과제 대장에 기록하므로 이번 인도를 막지 않고 계속 추적할 수 있습니다.

완료를 막는 모든 항목을 처리하고 재리뷰를 통과해야 카드를 인도할 수 있습니다. 옵션의 흐름도에서 리뷰와 변경분 재리뷰의 반복 과정을 확인할 수 있습니다.

![Kander 옵션에 표시되는 실행 및 2단계 리뷰 흐름도](images/getting-started/10-workflow-chart.png)

---

## 카드 병렬 실행하기

카드 2가 리뷰를 통과하고 병합되면 병렬 개발의 장점을 실감할 수 있습니다.

처음 정한 의존 관계를 다시 살펴봅시다.

```text
카드 1(골격 + ruff/pytest)
  └── 카드 2(세 계층을 분리한 기본 웹 화면)
        ├── 카드 3(Python 백엔드 + 일반 텍스트 저장) ──▶ 카드 4(SQLite 이전)
        └── 카드 5(현대적인 테마)
```

카드 2를 병합하면 보드에서 두 작업을 동시에 진행할 수 있습니다.

- Storage work runs in order. Card 3 implements text storage and the HTTP API. Card 4 migrates storage to SQLite. Both modify the data layer.
- 표현 계층에서는 카드 5로 `web/styles.css`와 화면 템플릿만 수정해 현대적인 테마를 적용합니다. 로직 및 데이터 계층 인터페이스를 건드리지 않으므로 카드 2가 끝나자마자 시작해 카드 3, 4와 병렬로 진행할 수 있습니다.

Independent deliveries use separate worktrees. For a complex shared implementation use a [linear handoff](handoff-contract.md) with one writer at a time. Its final executor verifies the entire chain before delivery.

여러 창에서 AI로 카드를 동시에 진행할 때는 파일 쓰기 충돌, 브랜치 혼동, 변경 주체 추적이 특히 어렵습니다. Kander는 세 가지 방법으로 대응합니다.

1. 충돌을 고려한 일정 관리. 병렬 실행 전에 작업 범위와 진행 중인 브랜치의 중복을 확인합니다. 같은 모듈이나 수정이 잦은 파일(`pyproject.toml` 또는 공통 인터페이스 등)을 건드리면 순차적으로 진행합니다.
2. Worktree와 터미널 격리. 카드 3과 5에는 별도의 디렉터리, 작업 브랜치, 터미널 세션이 있습니다. 카드 3이 `pytest`로 파일 읽기와 쓰기 인터페이스를 검증하는 동안 카드 5는 CSS 테마 변수와 반응형 레이아웃을 조정할 수 있습니다.
3. 서버 중앙 관리. v2의 `kander server`가 카드 상태, 담당권 임대, 동시 쓰기를 관리합니다. 카드 3은 데스크톱에서, 카드 5는 노트북에서 실행해도 같은 서버에 연결하면 동일한 보드가 보입니다. 한 카드의 담당권은 한 번에 한 곳에서만 얻을 수 있습니다.

이제 `kander`를 열면 진행 중 열에 두 카드가 동시에 보일 수 있습니다. 카드 5가 이미 리뷰 중이고 3은 경계 조건 테스트를 추가 중일 수도 있습니다. 3이 막 병합되고 4가 자동으로 시작됐을 수도 있습니다. 보드에서 진행 상황을 보고 사람이 결정해야 할 때만 개입하면 됩니다.

---

## 결과물 인도하기

카드가 모든 리뷰와 최종 검증을 통과하면 Kander는 의존 순서에 따라 통합과 인도를 진행합니다.

1. 주 브랜치에 병합합니다. 작업 브랜치를 프로젝트의 통합 브랜치(여기서는 `main`)에 병합하고 대상 브랜치에서 `ruff check .`과 `pytest`를 다시 실행해 최종 검증합니다.
2. 카드를 완료로 옮깁니다. Kander가 해당 카드의 리뷰 증빙을 위해 원격 저장소에 만든 참조를 자동으로 정리합니다.
3. Worktree를 정리합니다. `kander gc`는 종료된 카드의 로컬 Worktree, 작업 브랜치, 실행 기록 중 남아 있는 것을 정리합니다. 기본적으로 종료 후 7일이 지난 카드가 대상입니다. 더 일찍 정리하려면 `kander gc --dry-run --older-than 1h`로 대상을 미리 확인하고 문제가 없을 때 `kander gc --older-than 1h`를 실행합니다.

Read the executor’s completion report and verify the integrated branch. For a shared checkout use `kander start report <task-id>` to inspect the final report, predecessor cleanup and recovery status.

로컬에서 서버를 실행하고 브라우저로 `http://127.0.0.1:8000`을 엽니다. 완성된 Todo 앱은 현대적인 테마를 적용했고 추가, 필터링, 편집, 삭제, SQLite 영구 저장을 지원합니다.

![브라우저에서 실행 중인 최종 Todo 앱](images/getting-started/14-todo-app-result.png)

Authorize follow-up work separately. Confirm the owning host and terminal state before dismissing a finished executor.

카드 5장을 마치면 SQLite 기반 Todo 앱과 함께 다음 결과를 얻습니다.

- `git log --graph` shows the independent commits and integrations in the target branch.

![git log --graph에서 병렬 브랜치, 독립 리뷰 후 수정, 주 브랜치 병합까지 확인](images/getting-started/16-git-log.png)

- 완전한 인수 및 리뷰 기록. 카드마다 실행한 명령, 리뷰에서 발견한 문제, 수정 내용을 보드에서 추적할 수 있습니다.
- 안정된 개발 기반. `ruff`, `pytest`, 3계층 아키텍처와 독립 리뷰가 이미 갖춰졌습니다. 이후 태그 필터링, 마감일, 키보드 단축키 등의 기능은 보드에 카드를 추가해 진행하면 됩니다.

---

## Kander가 적합한 경우와 그렇지 않은 경우

Kander는 정해진 절차, 작업 환경 격리, 독립 리뷰를 통해 자동화된 개발의 결과물 품질을 예측할 수 있게 합니다. 이러한 노력이 가치 있는지는 작업의 성격에 따라 다릅니다.

### 적합한 경우

- 모듈 경계가 뚜렷하고 여러 단계로 나뉘는 기능 개발과 리팩터링. 이 예제처럼 카드 3장 이상으로 나눠 진행하는 작업에서는 카드가 많을수록 규칙과 병렬 실행의 효과가 커집니다.
- 여러 에이전트로 속도를 높이고 싶지만 코드 충돌이 걱정되는 프로젝트. Worktree 격리와 중복 검사로 여러 작업을 동시에 진행할 수 있습니다.
- 테스트를 통과한 결함까지 찾아야 하는 운영 저장소. 서로 다른 모델을 쓰는 독립 리뷰를 통해 경계 조건 버그, 로직 누락, 검증이 부족한 테스트를 병합 전에 찾아낼 수 있습니다.
- 모델 비용과 품질의 균형을 맞추려는 팀이나 개인 개발자. 고성능 모델에 계획과 핵심 리뷰를 맡기고 빠르고 저렴한 모델로 작은 카드를 실행할 수 있습니다.
- 여러 컴퓨터로 협업하거나 장기간 진행하는 프로젝트. v2 서버로 여러 개발 컴퓨터에서 같은 보드를 공유할 수 있습니다. `kander` TUI와 잔여 과제 대장을 활용하면 며칠에서 몇 주에 걸쳐 작업해도 맥락을 유지할 수 있습니다.

### 비용 대비 효과가 낮은 경우

- 2분이면 끝나는 한 줄짜리 변경. 문구, 오타, 색상 값만 고치는데 카드 생성 → Worktree → 독립 리뷰 → 병합까지 거치는 것은 부담이 큽니다. 실행 옵션에서 4번(보드를 건너뛰고 직접 변경)을 선택하세요.
- 방향이 아직 모호한 탐색용 프로토타입. 코드를 조금 써 보며 감을 잡고 싶다면 일반 대화나 보드에서 `c`로 연 대화 세션에서 생각을 정리한 뒤 카드 생성 여부를 결정하세요.
- 검증 수단이 전혀 없고 인수 기준도 작성할 계획이 없는 프로젝트. Kander의 승인 절차는 검증 가능한 계약에 의존합니다. 빌드, lint, 테스트가 하나도 없고 완료 조건도 불분명하면 리뷰 에이전트는 감으로 판단할 수밖에 없어 규칙의 효과가 크게 줄어듭니다.

---

처음의 문제로 돌아가 보겠습니다. 프로젝트가 커질수록 AI가 만든 변경을 관리하기 어려워집니다. 준비됐다면 카드 5장으로 이루어진 이 Todo 프로젝트부터 시작해 보세요. Kander v2를 설치하고 이용할 수 있는 가장 뛰어난 모델과 계획을 구체화한 다음 `kander`를 열고 카드가 하나씩 완료로 이동하는 모습을 확인하세요.
