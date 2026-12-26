# Kander × QuickTUI 실전 회고 — AI 코딩 작업 약 1,000건에서 배운 점

[English](KANDER_PRODUCTION_RETROSPECTIVE_FULL_EN.md) | [日本語](KANDER_PRODUCTION_RETROSPECTIVE_FULL_JA.md) | **한국어**

**분석일** 2026-09-18

이 보고서는 2026-09-18 당시의 상황을 기록했다. ‘약 1,000건’은 당시 사용자의 추산이다. 2026-10-07에 QuickTUI 보드의 `done/`과 `archived/`를 집계하니 2026-08-01부터 2026-09-18까지의 날짜가 붙은 카드는 881장이었다. 같은 날 작업명에 쓰인 ‘QT’가 QuickTUI 자체 디자인 시스템의 접두사(예: `QTSelectSheet`)임을 확인했다. QuickTUI에 Qt/QML 코드는 없으므로 관련 언급을 삭제했다. 2026-10-29에는 다섯 프로젝트의 당일까지의 모델별 실행·리뷰 통계를 [부록 D](#부록-d-모델별-실행과-리뷰-통계-2026-10-29)에 추가했다. 본문은 9월 분석 시점을 기준으로 읽으면 된다.

- **주요 분석 기간** 2026-08-01~2026-09-18
- **소스 저장소** `dualface/quicktui-mono`
- **작업과 실행 기록 저장소** `dualface/quicktui-mono-kanban`
- **Kander 저장소** `dualface/kander`

2026년 12월 26일, Kander 2.0 서버 한 대에 등록된 17개 프로젝트에는 카드가 5,544장 있었다. 완료한 5,373장 중 3,235장이 QuickTUI 작업이었다. 프로젝트별 내역과 기간별 완료 건수는 [서버 집계](production-stats-ko.md#kander-v2-서버-현황)에서 확인할 수 있다.

---

## 0. 요약

이 자료를 본 뒤 Kander에 대한 내 평가가 크게 달라졌다. 설계가 비교적 잘 갖춰진 초기 AI 에이전트 오케스트레이션 도구라고 생각했는데, **실제 소프트웨어 개발에서 매일 수많은 작업을 처리하며 발전한 워크플로 실행 시스템**이라는 설명이 더 정확하다.

사용자에 따르면 2026-08-01부터 2026-09-18까지 49일간 Kander로 거의 **1,000건**을 처리했다. 휴일을 포함해 **하루 약 20장**이다. 작업마다 범위가 크게 달라 이 수치로 생산성을 평가하거나 엔지니어 한 명의 일일 티켓 처리량과 비교하면 오해를 낳는다. 분명한 점은 여러 플랫폼과 모듈에 걸쳐 실제 개발 업무에 Kander를 꾸준히, 자주 사용해 왔다는 사실이다.

자료를 검토한 뒤 Kander의 자산을 중요도 순으로 정리했다.

1. **실제 실패를 겪으며 발전한 워크플로 프로토콜.** 칸반 화면보다 여기에 더 큰 가치가 있다.
2. **독립 리뷰 → 문제 발견 → 검증 → 수정 지시 → 변경분 재검토 → 종결**로 이어지는 품질 관리 절차.
3. **작업, 브랜치, 워크트리, 리뷰 기준점, 리뷰어·모델·추론 강도, 배치·실행, 지시를 잇는 이력.**
4. **충돌을 감지하고 작업 그룹과 의존 순서에 따라 병렬 실행을 제어하는 능력.**
5. **실제 작업 약 1,000건에서 쌓은 경험적 자료.** 장기적으로 가장 재현하기 어려운 자산일 수 있다.

기록에서 특히 설득력 있는 대목은 다음 과정이 여러 번 나타난다는 점이다.

> 구현 완료 → 테스트 전부 통과 → 독립 리뷰에서 동작상의 결함 발견 → 명시적인 수정 회차 편성 → 변경분 재검토 → 테스트 추가·수정 → 최종 PASS.

대표 사례가 `20260912-android-e2e-liveness-auth-task`다. 구현자가 처음 검증했을 때 **테스트 2,889개와 린트, 빌드가 모두 통과**했다. 이후 PM/QA 리뷰에서 연결 세대, 하트비트 상태 머신, 늦게 도착한 콜백, 임대 수명 주기, 결함을 놓치고 통과하는 테스트와 관련된 문제가 드러났다. 여러 차례 수정한 끝에 **테스트 2,935개가 통과**했고 PM/QA 재검토에서도 PASS를 받았다.

적어도 일부 고난도 작업에서는 독립 리뷰가 일반적인 테스트 관문을 통과한 결함까지 찾아냈다. 다음 단계에서 해결해야 할 가장 큰 과제도 드러났다.

> **Kander에는 이미 풍부한 추적 기록이 있다. 이제 장기간의 변화를 안정적으로 분석할 수 있도록 이 기록을 구조화해야 한다.**

화면이나 에이전트를 추가하기보다 다음 작업을 우선할 것을 권한다.

- 추가만 가능한 실행·이벤트 스키마를 수립한다.
- 리뷰 지적 사항의 처리 결과를 구조화한다.
- 규칙마다 도입 계기가 된 사건의 근거를 남긴다.
- 과거 자료를 복잡도에 따라 보정해 모델을 배정한다.
- 운영체제 수준에서 리뷰어를 강제로 격리한다.
- 실제 작업을 장기 벤치마크와 사례 연구에 활용한다.

> **지금 Kander의 가장 큰 경쟁력은 1,000건에 가까운 AI 소프트웨어 개발 작업에서 겪은 실패, 재작업, 리뷰, 복구의 교훈을 실행 가능한 엔지니어링 프로토콜에 차곡차곡 반영했다는 점이다.**

---

# 1. 범위와 방법

## 1.1 자료 출처

다음 GitHub 저장소를 직접 조사했다.

### QuickTUI 소스

`dualface/quicktui-mono`

제품과 개발 환경은 여러 영역으로 뚜렷이 나뉜다.

- `agentbridge2/`, `client/`, `cloud/`
- 서버·릴레이·계정 관련 모듈
- iOS, Android, 웹
- 저장소 최상위의 `AGENTS.md`
- `.claude/`, `.codex/` 등 에이전트 설정

이 자료는 언어와 모듈이 다양한 실제 크로스 플랫폼 제품의 개발 이력을 담고 있다.

### Kander 보드와 작업 기록

`dualface/quicktui-mono-kanban`

저장소 최상위에는 다음 디렉터리가 있다.

```text
.kander/
archived/
done/
review/
todo/
trash/
working/
```

작업 디렉터리 안의 주요 산출물은 다음과 같다.

```text
spec.md
plan.md
report.md
reviews/
```

후기 작업에는 다음 기록도 있다.

```text
review plan
batch
run
manifest.json
assignment.json
finding evidence
closure/disposition artifacts
.kander/groups/... dispatch manifests
```

### Kander 자체

`dualface/kander`

특히 다음 자료와 대조했다.

- `rules/KANDER-REVIEW-RULES.md`
- `rules/KANDER-TASK-INTAKE-RULES.md`
- `rules/KANDER-TASK-GROUP-RULES.md`
- 이전 프로젝트 검토에서 살펴본 보드, 지시, 터미널, 리뷰, 이슈, TUI의 동작 의미와 구현 경계

## 1.2 분석 방법

전 작업을 한 줄씩 분류하는 대신 여러 자료를 함께 살폈다.

1. 보드 디렉터리 전체 구조
2. `done/` 아래에 누적된 디렉터리 트리
3. 초기, 중기, 최근 작업에서 시기별로 뽑은 표본
4. 규모가 큰 작업의 `spec/plan/report/reviews` 산출물
5. `.kander`에 저장된 복구 가능한 작업 지시 기록
6. 대응하는 소스 커밋
7. 현행 Kander 규칙의 의미
8. 실제 보드에서 관찰한 실시간 상태 변화

워크플로가 어떻게 발전했는지, 어떤 규칙이 실제 사건에서 비롯됐는지, 리뷰가 실질적으로 기여했는지 확인하고자 했다. 실제 개발에서 Kander의 강점과 불편한 지점, 현재 자료로 입증할 수 있는 범위, 과거 작업 약 1,000건을 장기적인 데이터 자산으로 만들 방법도 살폈다.

---

# 2. 자료의 신뢰도와 중요한 한계

다음 제약을 간과하면 그럴듯해 보이는 잘못된 결론을 내리기 쉽다.

## 2.1 ‘약 1,000건’이라는 수치를 해석하는 법

49일간 약 1,000건이면 하루에 약 20장이다. 해석에는 여러 교란 요인이 따른다.

- 작은 UI 조정과 대규모 크로스 플랫폼 프로토콜 작업이 각각 한 장일 수 있다.
- 명세만 있는 카드가 있는가 하면 리뷰와 수정을 여러 번 거친 카드도 있다.
- 카드 하나에 여러 커밋이 대응할 수 있다.
- 한 커밋이 작업의 마지막 통합 결과만 담고 있을 수도 있다.
- 작업 그룹에서는 하나의 목표를 독립적으로 인수할 수 있는 여러 카드로 나눈다.
- 카드 중에는 수정, 검증, 마이그레이션, 리뷰 후속 조치도 있다.

따라서 **카드 수는 처리량을 나타낸다. 가치와 난이도는 별도로 평가해야 한다.**

## 2.2 실시간으로 변하는 보드

분석 중에 `review/`의 내용이 달라졌다. 읽을 때마다 검토 중인 카드가 바뀌었다. 시스템을 실제로 사용 중이라는 증거인 동시에 분석상의 제약이다.

> 한 시점의 `todo/working/review/done/trash` 비율만으로 과거의 완료율을 추정할 수 없다.

과거 상태를 분석하려면 기존 기록을 덮어쓰지 않고 상태 전이 이벤트를 계속 추가해야 한다.

## 2.3 `trash`와 `archived`의 의미

이름과 맥락으로 보아 휴지통이나 보관함에 들어간 작업에는 다음 경우가 섞여 있다.

- 새 설계로 교체
- 기존 기능 폐기 또는 정리
- 다른 작업에 통합
- 제품 차원의 취소 결정
- 기술 방향 변경

실패율을 측정하려면 보드 열 외에 구조화된 `final_reason`이 필요하다.

## 2.4 초기 산출물의 누락

8월 초 작업 중에는 `spec.md`만 있는 것도 있고 `spec/plan/report`를 모두 갖춘 것도 있다. Kander 스키마와 작업 관행의 발전, 소규모 작업의 간소한 절차, 과거 산출물 보존 정책의 변화가 원인일 가능성이 크다. 보고서가 없다는 이유만으로 실패나 미검증으로 분류하면 안 된다.

## 2.5 워크플로 연구와 모델 순위의 차이

리뷰어 메타데이터는 이미 다음과 같이 남아 있다.

```json
{
  "role": "PM",
  "reviewer": "codex",
  "model": "gpt-6-astra",
  "effort": "high"
}
```

최근 보고서에도 이런 표기가 등장한다.

```text
reviewer codex (gpt-5.6-sol, high)
PMQA (grok)
```

모델별로 발견한 버그 수를 단순 비교하면 크게 오도될 수 있다.

- 모델마다 맡는 작업의 난이도, 역할, 리뷰 기준점과 변경 규모가 다르다.
- 지적 사항이 많아진 이유가 구현 품질 저하일 수 있다.
- 보안에 집중하는 리뷰어와 PMQA에 집중하는 리뷰어가 있다.
- 추론 강도가 다르며, 나중에 기각되는 지적 사항도 있다.

모델을 비교하려면 작업 복잡도를 보정하고 지적 사항의 처리 결과까지 반영해야 한다. 9월 중순부터 구조화된 처리 기록이 남기 시작했다. [부록 D](#부록-d-모델별-실행과-리뷰-통계-2026-10-29)에 이러한 한계를 감안한 모델별 비율을 실었다.

---

# 3. 실제 QuickTUI 작업의 구성

## 3.1 매우 다양한 작업 유형

작업명과 보고서에서 적어도 다음 범주를 확인했다.

### 클라이언트 UI

- UI 배치, 모델 관리, 명령 팔레트, 파일 미리 보기, 터미널 사용 경험

### iOS

- 터미널 전송 규약, 네이티브 WebSocket, 릴레이 식별 및 터널
- 방향 패드(D-pad), 단축키 막대, 편집기와 검색 막대
- 시뮬레이터와 빌드 검증

### Android

- 릴레이 종단 간(E2E) 테스트, 연결 생존 확인과 하트비트, 인증
- 메시지 분할, 재연결 후 상태 수렴, 세션 수명 주기, 네이티브 터미널 브리지

### 서버·릴레이·클라우드

- 계정 로그인과 세션, QTRID 소유자 연결, 릴레이 인증
- PostgreSQL과 Redis, CLI, 터미널 전송, 지원 기능 계약

### Herdr 통합

- 작업 공간·탭·창·세션, 포커스 전환, 시작 화면
- 실제 E2E, 플러그인, 호환성 매트릭스

### 빌드·코드 생성·문서·계약

- 프로토콜 코드와 로케일 생성, 크로스 플랫폼 컴파일
- 릴리스·빌드 제약, 운영 절차서, 계약 문서

> **UI, 상태 머신, 동시성, 네트워크, 인증, 영속화, 플랫폼 간 동작, 프로토콜, 코드 생성, 테스트, 배포, 검증을 모두 다룬다.**

GitHub 이슈에서 고른 Python 버그 몇 개를 수정하는 합성 벤치마크보다 실제 제품 개발에 훨씬 가깝다는 점에서 연구 가치가 있다.

---

# 4. 작업 기록에서 실행 프로토콜로 발전한 과정

자료에서 드러난 가장 중요한 장기 추세다.

## 4.1 8월 초에는 사람이 읽는 보고서 중심이었다

초기부터 에이전트 실행을 넘어서는 절차가 있었다. `done/20260801-agent-model-effort-settings-task/`에는 이미 다음 파일이 있다.

```text
spec.md
plan.md
report.md
```

8월 2일의 `done/20260802-server-account-login-relay-bind-task/report.md`에는 실제 변경 내용, 최종 커밋, develop 통합, 여러 플랫폼의 테스트, 리뷰와 수정, 수용한 위험, 실행하지 않은 검증과 그 이유가 기록돼 있다.

> 에이전트가 코드를 쓰고 완료를 선언한 뒤에도 설명과 검증을 거쳐 종결할 수 있는 엔지니어링 납품 기록이 남아야 한다.

이 시기에는 아직 리뷰 근거의 상당 부분이 보고서 속 자연어로 남았다.

## 4.2 8월 중순에는 다중 역할 리뷰와 실제 E2E가 필수 관문이 됐다

중기의 대표 사례인 `20260815-herdr-e2e-hardening-task`는 다음 범위를 다뤘다.

- Linux와 macOS에서 실제 Herdr E2E 실행
- 작업 공간, 탭, 창, 레이아웃
- 연결, 출력, 입력, 크기 조정, 스크롤
- 재시작과 네트워크 재연결
- SID와 삭제 표시(tombstone), Direct와 Relay
- PostgreSQL과 Redis, iOS와 Android의 호환성
- 플러그인 동작과 자원 정리

보고서에는 공식 Linux Herdr, macOS 원격 실행기, Docker에서 구동한 실제 릴레이, PostgreSQL과 Redis, iOS 시뮬레이터, Android JVM 및 전체 단위 테스트, Windows 크로스 링크, 독립 플러그인 저장소에서 수행한 검증이 기록돼 있다.

리뷰에는 당시의 네 가지 역할을 사용했다.

```text
PM    (Grok)
QA    (Codex)
CSA   (Grok)
Hacker(Grok)
```

첫 회차에서 PM이 찾아낸 문제가 대표적이다.

> E2E 하네스가 호스트의 `HERDR_* / XDG_*` 환경을 상속해 실사용자의 세션에 잘못 연결될 수 있었다.

수정 후에는 의도적으로 환경 변수를 오염시킨 상태에서 E2E를 다시 실행했다. 리뷰의 효과가 비즈니스 로직을 넘어 테스트 환경의 재현성, 격리, 신뢰도에까지 미쳤다. 우연히 통과할 가능성을 줄인 것이다.

## 4.3 9월에는 기계로 추적할 수 있는 리뷰 프로토콜이 자리 잡았다

9월에는 작업 산출물의 형식이 한층 엄격해졌다. `20260912-android-e2e-liveness-auth-task`의 리뷰 매니페스트에 다음 항목이 기록돼 있다.

```text
schema
findings_schema
task_group
run_id
batch_id
task_ids
role
reviewer
model
effort
cwd
base
commit
report_language
input hashes
output hashes
```

> **누가 어떤 역할로 어느 기준점에서 어느 커밋까지 검토했고, 어떤 모델과 추론 강도를 사용했으며, 입력 맥락의 해시와 결과가 무엇인지 명확히 확인할 수 있다.**

모델은 같은 입력에서도 다른 출력을 낼 수 있다. 따라서 누가 정확히 어느 버전의 코드에 PASS를 내렸는지 나중에 답할 수 있는 이력이 특히 중요하다. Kander는 이미 이 정보를 갖추고 있다.

---

# 5. 테스트가 모두 통과한 뒤에도 독립 리뷰가 실제 결함을 찾아낸 사례

## 5.1 Android 연결 생존 확인과 인증 E2E

`done/20260912-android-e2e-liveness-auth-task/`

구현자의 첫 검증 결과는 다음과 같았다.

- Android 테스트 **2,889개 통과**
- 린트 통과
- 컴파일·빌드 대상 통과

일반적인 CI에서는 완료로 판단하기 쉬운 상황이었다. 이후 독립 PM/QA 리뷰에서 여러 유형의 문제가 드러났다.

### A. 하트비트 수명 주기 상태의 분리 오류

백그라운드에서 일시 중지된 후 늦게 온 pong이 타이머를 다시 시작할 수 있었다. 그러면 백그라운드에서 ping과 연결 단절 감지가 재개된다. 인증 자격과 하트비트의 현재 실행 상태를 구별해야 했다.

```text
authentication eligibility state
!=
current heartbeat runtime state
```

### B. 하트비트 쓰기 실패 누락

ping 상태가 이미 응답 대기로 넘어간 뒤 실제 전송에 실패하면 오류가 `failReader`에 제대로 전달되지 않았다. 정상 경로만 확인하는 단위 테스트로는 발견하기 어렵다.

### C. 지연 활성화 인증 터널에서 pong 전송 조건 오류

활성 여부 플래그로 pong을 제한해 이후 애플리케이션의 쓰기 작업이 없으면 서버의 하트비트 ping에 제때 응답하지 못할 수 있었다.

### D. 연결 세대와 오래된 콜백

이전 리더에서 뒤늦게 발생한 예외가 세대 확인에 앞서 공유 하트비트 상태를 바꾸고 새 연결에 영향을 줄 수 있었다. 비동기 환경에서 흔히 발생하는 에포크·세대 간 경쟁이다.

### E. 반복 재개 시 에포크와 응답 대기 상태의 불일치

이전 ping이 끝나기 전에 다시 재개하면 다음과 같이 진행됐다.

- 에포크가 증가한다.
- 응답 대기 상태가 해제되지 않는다.
- 새 ping이 차단된다.
- 에포크가 달라져 이전 시간 제한 처리도 종료된다.

결국 겉으로는 준비된 것처럼 보여도 연결 생존 확인은 멈출 수 있었다.

### F. 관리형 인증 임대 누수

같은 범위에 반복해서 인증하면 참조 수가 증가하지만 빠르게 반환하는 경로에서는 그만큼 해제하지 않았다.

### G. 테스트의 유효성 문제

리뷰어는 일부 테스트가 라우팅 보조 함수나 자원 한도 계산 함수만 검사하거나 소스 문자열에 `contains/indexOf`를 적용할 뿐, 인수 조건이 요구하는 수명 주기상의 실제 부수 효과를 검증하지 않는다고 지적했다.

> **모델이 형식상 통과하는 테스트를 작성하면 인수 자료가 완비된 듯 보이지만, 실제로 요구한 동작이 검증에서 빠질 수 있다.**

AI 코딩에서 자주 나타나는 실패 유형이라 특히 주의할 필요가 있다.

### H. 기계적으로 남은 미사용 코드

새로 넣고 쓰지 않은 테스트용 주입 지점, 오래된 함수, 구현과 어긋난 주석도 발견됐다.

## 5.2 리뷰 지적 사항을 복구 가능한 수정 지시로 전환

`.kander/groups/00000000-dispatch-group/20260912-android-liveness-fix1.json`에 다음 정보가 명시적으로 저장돼 있다.

```text
dispatch_id
task_id
kind = fix
review batch
group branch
current target commit
PM findings
QA findings
specific code evidence
minimal fix suggestions
```

리뷰 지적 사항은 채팅 속 제안에서 **작업과 특정 코드 버전에 연결된, 복구와 감사가 가능한 다음 회차의 업무**로 전환됐다. 에이전트 A가 코드를 쓰고 에이전트 B가 의견을 남기는 데서 그치는 여러 시스템과 Kander가 구별되는 지점이다.

## 5.3 최종 결과

수정과 동기화, 재검토를 여러 차례 거친 결과는 다음과 같았다.

- **테스트 2,935개 통과**
- 린트와 빌드·컴파일 통과
- 최종 PM/QA PASS

리뷰를 통해 코드가 바뀌고 **검증 범위 자체도 넓어졌다.**

> 실제 AI 코딩에서 구현 모델과 자동화 테스트만으로 독립 리뷰를 대체하기는 어렵다. 테스트가 실제 계약을 제대로 담지 못한 곳을 찾아내는 일이 리뷰의 중요한 역할 중 하나다.

---

# 6. 작은 방향 패드 기능에서 드러난 기존 코드 생성 결함

`done/20260917-dpad-3x3-reduce-keys-task/report.md`

표면상 요구는 방향 패드를 4×5에서 3×3으로 줄이는 평범한 UI 변경이었다. 실제로는 다음 영역에 영향을 줬다.

- 프로토콜 계약, Swift·Kotlin 코드 생성, TypeScript 생성물
- iOS와 Android의 미사용 코드 정리
- 국제화 원본과 생성물
- Android 릴리스 빌드와 원격 iOS 빌드

> Swift 측 코드 생성기가 빈 사전을 잘못된 리터럴로 출력하고 있었다.

원래 UI 기능 범위 밖의 결함이 실제 크로스 플랫폼 빌드 덕분에 드러나 수정됐다. PMQA 리뷰에는 다음 설정을 사용했다.

```text
reviewer: codex
model: gpt-5.6-sol
effort: high
```

중간 심각도의 코드 정리·문서 관련 지적 한 건을 수정하고 종결했다. 신뢰 경계, 자격 증명, 원격 실행 접점이 없는 작업이어서 Security는 명시적으로 N/A로 기록했다.

> **작업별로 어떤 리뷰 역할이 적용되는지를 판단하는 절차 자체가 프로토콜에 들어갔다.**

후기 Kander 워크플로의 이런 특성은 품질 관리 비용을 조절하는 데 도움이 된다.

---

# 7. 현재 Kander의 가장 강력한 제품 기능인 리뷰 시스템

## 7.1 두 번째 모델에게 코드를 보여주는 것 이상의 절차

현행 `KANDER-REVIEW-RULES.md`의 핵심 규정은 다음과 같다.

- 리뷰 기준점 고정과 역할 명시
- 리뷰어·모델 설정과 리뷰어 격리
- 최초 전체 검토와 수정 회차의 변경분 재검토
- 지적 사항의 심각도 분류와 주 에이전트의 독립 검증
- 리뷰어의 PASS에 적용되는 검토 이력 연결 및 종결 조건
- 작업 그룹 리뷰의 배치 처리 규칙
- 입출력 산출물 해시와 과거 리뷰 산출물의 불변성

이런 규정 덕분에 리뷰는 한 번의 프롬프트 호출을 넘어 **감사할 수 있는 품질 관문 프로토콜**로 작동한다.

## 7.2 리뷰 지적 사항의 독립 검증이 중요한 이유

AI 리뷰어도 사실과 다른 내용을 만들어낼 수 있다. 리뷰어가 버그를 보고하면 즉시 수정하는 다음 방식은 위험하다.

```text
reviewer: there is a bug
→ fix immediately
```

대신 주 에이전트나 실행 에이전트가 근거를 독립적으로 확인하고, 확인·기각·검증 불가·사용자 결정으로 분류한다. 확인된 사항만 고치고 리뷰어는 변경분을 재검토한다.

```text
reviewer raises a finding
→ main/executing agent independently verifies the evidence
→ confirmed / rejected / unverifiable / user decision
→ fix only if confirmed
→ reviewer re-reviews only the changed delta
```

Kander의 현행 규칙은 이미 이 방향으로 가고 있다. 계속 지켜야 할 설계 원칙이다.

## 7.3 네 역할을 PMQA와 Security로 통합한 결정

과거에는 다음 네 역할을 사용했다.

```text
PM
QA
CSA
Hacker
```

현행 규칙은 과거 산출물과의 호환성을 유지하면서 두 역할로 통합했다.

```text
PMQA
Security
```

타당한 결정이라고 본다. 역할이 너무 많으면 같은 문제를 여러 번 지적하고, 리뷰 비용과 단계별 대기 시간이 늘며, 지적 사항을 조율하는 부담도 커진다. 여러 모델이 같은 맥락을 중복 검토하기도 한다.

제품 적합성, 정확성, 테스트, 아키텍처, 코드 품질을 PMQA에 통합하고 보안 경계만 별도로 다루는 것은 합리적인 최소 구성이다.

---

# 8. 모델 오케스트레이션과 역할별 라우팅의 시작

기록에서 최소한 다음 사례를 확인할 수 있다.

- PM·CSA·Hacker에 Grok 사용
- QA에 Codex 사용
- PMQA에 Codex와 `gpt-5.6-sol high` 사용
- 최근 PMQA에 Grok 사용
- 리뷰 매니페스트에 `gpt-6-astra high` 등의 모델 표기

> **Kander는 공급자 하나에 전체 절차를 맡기는 대신 역할마다 실행 모델을 배정한다.**

모델 특성을 반영하는 라우팅의 기반이 마련된 셈이다. 순위표를 만들기에는 아직 이르다. 먼저 다음 질문에 답해야 한다.

> 복잡도, 도메인, 작업 유형이 비슷할 때 특정 역할에서 가장 좋은 인수 결과를 내는 모델은 무엇이며 비용은 얼마나 드는가?

예를 들어 구현을 UI, Kotlin 동시성, Go 백엔드, 프로토콜·코드 생성으로 나눌 수 있다. 리뷰는 정확성, 동시성·상태 머신, 플랫폼 간 통합, 보안, 명세 완전성으로 나눌 수 있다.

```text
implementation:
  UI
  Kotlin concurrency
  Go backend
  protocol/codegen

review:
  correctness
  concurrency/state-machine
  cross-platform integration
  security
  spec completeness
```

구현은 빠르지만 리뷰에는 약한 모델이 있는가 하면 그 반대도 가능하다. 구현 모델을 보완할 강력한 리뷰어가 필요하다는 사용자의 기존 관찰과 잘 맞는다.

---

# 9. 병렬 실행을 제어하는 일이 중요한 이유

`KANDER-TASK-INTAKE-RULES.md`와 `KANDER-TASK-GROUP-RULES.md`는 다음 원칙을 강조한다.

- 수정 예정 경로와 `working/review` 작업 간의 중복 확인
- 그룹 브랜치의 중복과 변경이 집중되는 파일 확인
- 선행 조건, 공유 계약, 경로 단위 격리 고려
- 동시 실행 수를 늘리려고 같은 자원을 여러 카드로 분할하지 않기
- 전송·계약 변경을 계층에 따라 기계적으로 나누기보다 납품 가능한 결과물 단위로 나누기

성숙한 방향이다. 여러 에이전트를 쓸 때 CPU·GPU나 API 요금보다 더 큰 숨은 비용이 다음 과정에서 생기곤 한다.

```text
parallel implementation
→ architecture divergence
→ semantic conflict
→ merge conflict
→ duplicate tests
→ shared contract drift
→ exploding review context
```

병렬 구현이 아키텍처의 분기, 의미상의 충돌, 병합 충돌, 중복 테스트, 공유 계약의 불일치로 번져 리뷰에 필요한 맥락이 폭증한다.

> 최적화할 대상은 **안전하면서도 실질적인 도움이 되는 병렬 작업량**이다.

이 원칙을 Kander 제품의 중심에 계속 두어야 한다.

---

# 10. 눈에 잘 띄지 않는 핵심 기능, 작업 지시의 영속화와 복구

`KANDER-TASK-GROUP-RULES.md`에는 중요한 정의가 있다.

> ‘한 번’은 논리적인 지시 ID를 기준으로 한다. 외부 부수 효과가 정확히 한 번만 발생한다고 보장하지는 않는다.

AI 코딩 오케스트레이션을 사실상 분산 실행 시스템으로 다루는 관점이다. 실제로는 다음과 같은 일이 생길 수 있다.

- Kander가 실행 의도를 기록한 뒤 비정상 종료된다.
- 에이전트는 프롬프트를 받았지만 수신 확인 기록이 저장되지 않는다.
- 터미널 세션은 만들어졌지만 주 프로세스와 연결이 끊긴다.
- 에이전트가 일을 마쳤지만 보드의 상태 전이에 실패한다.
- 알림을 재시도하거나 같은 수정 회차의 지시를 여러 번 보낸다.

```text
Kander crashes after writing intent
The agent received the prompt, but the receipt was not persisted
A terminal session was created, but the main process lost contact
The agent completed the work, but the board transition failed
A notification retries
The same fix round is dispatched more than once
```

‘아마 보냈을 것’이라는 가정에 의존하면 곧 상태를 설명할 수 없게 된다. Kander는 지시 ID, 수신 확인, 에포크, 작업 상태, 워크트리, 브랜치를 함께 추적해 이 문제를 처리한다. 사용자가 직접 체감하는 일은 드물어도, 약 1,000건에 이르는 작업을 꾸준히 감당할 수 있었던 이유 중 하나일 가능성이 크다.

---

# 11. 진행 중인 작업의 분포와 해석상의 주의점

분석 중 한 시점에 관찰한 상태는 다음과 같았다.

- `todo`는 극소수였다.
- `working`과 `review`도 각각 소수였다.
- `done`에는 많은 작업이 누적돼 있었다.
- `trash/archived`는 상대적으로 적었다.

분석하는 동안에도 리뷰 중인 카드가 바뀌었다.

> 운영상 수백 건이 계속 진행 중에 머물러 있지는 않았다. 동시 진행 작업(WIP)을 적게 유지하고 빠르게 처리하는 경향이 보였다.

하지만 상태 전이 이벤트의 전체 이력이 없어 이 장면만으로 과거 WIP, 평균 사이클 타임, 완료율, 중도 포기율을 계산하지 않았다. 향후 분석 기능에서 우선 제공할 지표들이다.

---

# 12. 작업 기록에 드러난 주요 실패와 위험 유형

과거 작업에서 발견한 결함을 다음과 같이 분류할 것을 권한다.

## 12.1 동시성·수명 주기·세대

현재 가장 먼저 별도 범주로 만들 만한 유형이다.

- 이전 리더의 콜백이 새 세대에 영향을 준다.
- 재연결 후 에포크나 상태가 완전히 초기화되지 않는다.
- 취소 처리와 새 연결이 엇갈린다.
- 하트비트 일시 중지와 재개 과정에서 문제가 생긴다.
- 임대와 참조 수의 수명 주기가 잘못 관리된다.

단위 테스트가 놓치기 쉽다. 소스 변경분을 정적으로 검토하는 방식이 효과적일 수 있고, 속성 기반 테스트와 상태 머신 테스트의 가치도 크다. 상태 머신을 잘 추론하는 리뷰어의 기여도가 특히 높을 수 있다.

권장 분류는 다음과 같다.

```text
concurrency.lifecycle
concurrency.generation
concurrency.cancellation
concurrency.refcount
state_machine.liveness
```

## 12.2 결함을 놓치고 통과하는 테스트와 동작 검증 부족

보조 함수만 시험하거나 소스 코드의 문자열만 검사하는 테스트, 실제 부수 효과를 발생시키지 않는 테스트가 대표적인 예다. 같은 범위 안에서만 해제를 확인하면 다른 범위에 적용된 상호 배제가 실제로 풀렸는지 입증할 수 없다.

```text
test.false-green
test.behavior-gap
test.missing-negative-path
test.environment-leak
```

AI 코딩 연구에서 특히 흥미로운 자료가 될 수 있다.

## 12.3 환경 오염

Herdr E2E에서 호스트의 `HERDR_*` 변수와 XDG 경로 설정을 상속해 실사용자의 세션에 잘못 연결될 가능성이 드러났다.

```text
env.isolation
env.shared-state
env.non-hermetic-test
```

## 12.4 플랫폼 간 계약과 코드 생성의 불일치

방향 패드 작업에서 발견한 Swift 빈 사전 생성 오류가 한 예다. 다음과 같이 하나의 원본 계약에서 플랫폼별 코드를 생성하는 파이프라인에서 흔히 생긴다.

```text
source contract
→ Swift generated
→ Kotlin generated
→ TypeScript generated
```

```text
contract.codegen
contract.platform-parity
contract.generated-drift
```

## 12.5 문서와 미사용 코드 등 정리 과정의 결함

Kander는 현재 미사용 코드, 중복 테스트, 구현과 어긋난 문서나 주석을 최소 중간 심각도로 분류한다. 개별 영향은 작아도 AI가 코드를 자주 생성하는 환경에서는 방치할수록 혼란이 빠르게 쌓일 수 있으므로 일리가 있다.

장기적으로는 자료로 정책 효과를 검증해야 한다.

> 이런 지적 사항을 필수 관문으로 관리하는 비용만큼 효과가 있는가?

자주 발생해도 향후 유지보수에 거의 영향을 주지 않는다면 빠른 작업 절차에서는 기준을 낮출 수 있다. 잘못된 동작이나 구성 요소의 연결 오류와 자주 연관된다면 유지할 가치가 있다.

## 12.6 제품과 설계의 변경

휴지통과 보관함에는 새 설계로 교체된 작업, 폐기된 작업, 다른 작업으로 합친 건, 제품 방향 변경으로 취소한 건이 포함될 수 있다. 이런 경우를 구현 실패로 집계하면 안 된다. 다음처럼 사유를 구조화할 것을 권한다.

```text
completed
superseded
cancelled_product_decision
duplicate
merged_into_other_task
failed_technical
blocked_external
invalid_spec
abandoned_cost
```

---

# 13. 실제 작업에서 효과를 확인한 규칙

## 13.1 리뷰 기준점 고정

**유지를 권한다.** 기준점과 대상 커밋을 고정해야 리뷰어가 실제로 무엇을 검토했는지 신뢰할 수 있다. 과거 매니페스트는 실무에서 이 방식이 작동함을 보여 준다.

## 13.2 변경분 재검토

**유지를 강력히 권한다.** 대형 작업을 수정할 때마다 처음부터 다시 검토하면 지연 시간, 토큰 사용량, 리뷰 판단의 일관성 저하, 중복 지적에 따른 비용이 커진다. 변경분 중심의 재검토는 실제 코드 리뷰 관행과도 더 가깝다.

## 13.3 지적 사항의 독립 검증

**약화해서는 안 될 핵심 원칙이다.** 리뷰어도 틀릴 수 있다. 향후에는 확인, 기각, 검증 불가, 위험 수용, 코드 정리 관련 지적 확인을 명시적으로 추적해야 한다.

```text
confirmed
rejected
unverifiable
accepted-risk
mechanical-confirmed
```

이 자료가 있어야 리뷰어의 정밀도를 제대로 평가할 수 있다.

## 13.4 작업 중복과 변경 집중 지점의 직렬화

**실제 프로젝트 구조가 필요성을 뒷받침한다.** QuickTUI에는 생성 파일, 프로토콜 스키마, 공유 로케일, 프로젝트 파일, 터미널 전송 계약처럼 동시에 수정하기 위험한 자원이 많다.

## 13.5 작업 그룹 의존성 그래프

**플랫폼과 계약을 넘나드는 작업에 중요하다.** 9월 기록에는 대형 카드를 작업 그룹으로 묶고 공동 배치로 리뷰한 사례가 이미 있다.

## 13.6 영속적인 지시 ID

**반드시 필요한 장치다.** 리뷰 지적 사항이 자동으로 수정 회차를 시작하게 되면 복구 동작의 기준이 되므로 특히 중요하다.

## 13.7 Security N/A 명시

**해당 없음으로 판단한 근거를 남기는 편이 낫다.** 보안 검토 산출물이 비어 있으면 이유를 알 수 없지만, 명시적으로 기록하면 “왜 이 작업에서 Security 리뷰를 실행하지 않았나?”라는 질문에 답할 수 있다.

---

# 14. 절차가 지나치게 무거워질 수 있는 지점

> **프로토콜이 복잡해지면서 추가로 얻는 편익보다 그 부담이 커질 수 있다.**

현재도 다음처럼 많은 개념을 다뤄야 한다.

```text
card state
task group
group branch
anchor
review plan
batch
run
round
review base
reviewed commit
finding
finding disposition
closure
waiver
recovery
dispatch id
epoch
receipt
original artifact
summary/report
```

각각은 충분한 이유가 있지만 한데 모이면 두 가지 위험을 만든다.

## 14.1 에이전트의 인지 부담

규칙이 길어질수록 코드를 충분히 작성할 수 있는 에이전트도 절차상의 요구를 잊기 쉽다. 이를 막으려고 다시 규칙을 더하면서 악순환이 생긴다.

## 14.2 워크플로의 부대 비용

다섯 줄짜리 버그 수정을 대형 크로스 플랫폼 작업과 같은 절차로 처리하면 시스템이 느리게 느껴진다. 그래서 다음과 같이 위험도별 프로필을 정식으로 도입하기를 권한다.

```text
quick
standard
strict
critical
```

사용자에게 복잡한 설정 화면을 제시하기보다 Kander가 다음 단서에서 등급을 추론하거나 추천하는 편이 좋다.

- 변경 규모와 대상 하위 시스템
- 인증·보안 및 외부 계약에 미치는 영향
- 동시성 관련 여부
- 생성 파일이나 공유 파일에 변경이 집중되는지 여부
- 과거 결함률

---

# 15. 가장 큰 제품 과제인 분석 기능

자료는 풍부하지만 대부분 다음 위치에 흩어져 있다.

```text
spec.md
plan.md
report.md
review artifacts
.kander manifests
Git commits
board directory state
```

사람이 점검하기는 좋지만 장기 통계를 내기는 어렵다.

## 15.1 추가 전용 이벤트 스트림

사람이 읽는 형태로 보드 디렉터리를 유지하면서 다음과 같은 파일이나 로컬 SQLite 데이터베이스에도 이벤트를 쌓을 것을 권한다.

```text
.kander/events/events-YYYYMM.jsonl
```

개별 이벤트는 다음 형태를 사용할 수 있다.

```json
{
  "schema": 1,
  "event_id": "...",
  "at": "2026-09-18T01:23:45+08:00",
  "task_id": "...",
  "event": "review.finding.disposition",
  "actor": {
    "role": "implementer",
    "agent": "...",
    "model": "...",
    "effort": "high"
  },
  "review": {
    "batch_id": "...",
    "run_id": "...",
    "finding_id": "PMQA-001"
  },
  "data": {
    "disposition": "confirmed"
  }
}
```

## 15.2 권장 이벤트 목록

최소한 다음 이벤트를 기록한다.

```text
task.created
task.planned
task.picked
task.started
task.state_changed
task.completed
task.archived
task.cancelled

dispatch.created
dispatch.accepted
dispatch.reconciled
dispatch.failed
session.started
session.lost
session.recovered

implementation.commit
verification.started
verification.completed

review.plan_created
review.run_started
review.run_completed
review.finding_created
review.finding.disposition
review.fix_dispatched
review.batch_closed

integration.started
integration.completed
integration.conflict

rule.triggered
rule.waived
rule.blocked
```

이렇게 하면 Markdown을 다시 파싱하지 않고도 앞으로 필요한 주요 분석을 대부분 수행할 수 있다.

---

# 16. 리뷰 지적 사항의 처리 결과 구조화

리뷰어의 품질을 평가하는 데 가장 절실한 자료다. 지적 사항마다 적어도 다음 내용을 기록해야 한다.

```text
finding_id
role
reviewer/model/effort
severity
category
observed | inferred
confidence
file/path
introduced_by_current_task?
disposition
verification_method
fix_commit
re_review_run
```

처리 결과에는 다음 값을 사용할 수 있다.

```text
confirmed
rejected
unverifiable
accepted_risk
superseded
mechanical_confirmed
```

이 자료로 다음 지표를 계산할 수 있다.

### 리뷰어 정밀도

확인된 지적 사항 수를 검증 가능한 전체 지적 사항 수로 나눈다.

```text
confirmed findings
------------------
all verifiable findings
```

### 오탐률

기각된 지적 사항 수를 검증을 마친 전체 지적 사항 수로 나눈다.

```text
rejected findings
-----------------
all verified findings
```

### 심각도가 높은 지적 사항의 정밀도

고심각도 항목만 따로 분석할 수도 있다. 단순히 지적 사항을 몇 건 냈는지 세는 것보다 이 지표들이 훨씬 유용하다.

---

# 17. 중요한 규칙마다 도입 계기가 된 사건 기록하기

Kander의 독특한 특징 중 하나는 실제 사건을 거치면서 규칙이 발전해 온 흔적이 보인다는 점이다. 지금은 그 인과관계를 대부분 유지보수 담당자의 기억에 의존한다.

중요한 규칙마다 다음과 같이 기계로 읽을 수 있는 근거를 붙이는 방안을 권한다.

```yaml
rule_id: review.incremental.same-base
introduced: 2026-09-xx
reason:
  - task: 20260912-...
    incident: "full re-review caused ..."
enforcement: protocol
risk: reviewer_drift
last_triggered: 2026-09-18
```

장기적으로 각 규칙에 대해 다음에 답할 수 있다.

1. 어떤 사건 때문에 도입했는가?
2. 최근 30일 동안 몇 번 발동했는가?
3. 실제로 문제를 몇 건 예방했는가?
4. 작업 시간이 얼마나 늘어나는가?
5. 이미 코드에서 강제하도록 대체했는가?
6. 프롬프트 규칙으로도 유지할 필요가 있는가?

이를 통해 긴 정책 문서를 **사건의 근거를 기록하고 효과를 측정하며 낡은 규칙을 폐기할 수 있는 운영 정책 체계**로 발전시킬 수 있다.

---

# 18. 도입할 만한 핵심 성과 지표

에이전트 수나 일일 카드 수보다 다음 다섯 영역을 중심으로 관리하기를 권한다.

## 18.1 작업 흐름

하루 생성·인수 건수, 진행 중인 작업량, 요청부터 인수까지의 시간, 작업 시작부터 완료까지의 시간, 대기열·리뷰·통합 대기 시간을 측정한다.

```text
created tasks / day
accepted tasks / day
WIP
lead time
cycle time
queue time
review wait time
integration wait time
```

작업 규모, 위험도, 범주별로 나누어 본다.

## 18.2 품질

첫 회차 인수율, 작업당 리뷰 회차와 확인된 지적 수, 필수 수정 건수, 완료 후 결함으로 다시 여는 비율, 검증을 빠져나간 결함의 비율을 측정한다.

```text
first-pass acceptance rate
review rounds per task
confirmed findings per task
must-fix findings per task
post-done defect reopen rate
escaped defect rate
```

## 18.3 리뷰 품질

지적 사항의 확인·기각·검증 불가 비율, 심각도 상·중 항목의 정밀도, 변경분 재검토 시 재발률, 회귀 테스트 전환율을 기록한다.

```text
finding confirmation rate
finding rejection rate
finding unverifiable rate
high/medium precision
incremental review recurrence rate
review finding → regression test conversion rate
```

마지막 지표에 특히 주목할 필요가 있다.

> 리뷰에서 발견한 버그 중 몇 건이 장기간 유지하는 자동 회귀 테스트로 이어졌는가?

시스템이 실제로 학습하고 있는지 보여 주는 지표다.

## 18.4 신뢰성

지시 재시도율, 같은 ID로 상태를 대조·복구한 비율, 세션 유실률, 복구 성공률, CAS 충돌률, 오래된 상태의 거부율, 통합 충돌률을 본다.

```text
dispatch retry rate
same-ID reconciliation rate
lost-session rate
recovery success rate
CAS conflict rate
stale state rejection rate
integration conflict rate
```

## 18.5 경제성

토큰, 비용, 지연 시간 자료가 확보되면 인수된 작업당 비용과 지연 시간, 복잡도 점수당 비용, 확인된 필수 수정 건당 리뷰 비용, 재작업 비용을 계산할 수 있다.

```text
cost / accepted task
cost / complexity point
review cost / confirmed must-fix
latency / accepted task
cost of rework
```

이 지표는 모델 라우팅에 직접 활용할 수 있다.

---

# 19. 모델 라우팅을 과학적으로 평가하는 방법

‘코딩을 가장 잘하는 모델은 무엇인가?’보다 아래와 같이 조건에 따른 성공 확률을 추정하는 편이 유용하다.

```text
P(success | model, role, task_type, complexity, context_size, effort)
```

## 19.1 구현 측면

언어, 하위 시스템, 작업 유형, 변경 파일 수, 코드 줄 수 변화, 계약 범위, 동시성 위험, 관련 플랫폼 수로 층을 나누기를 권한다.

```text
language
subsystem
task type
files changed
LOC delta
contract surface
concurrency risk
cross-platform count
```

## 19.2 리뷰 측면

확인된 지적 사항의 정밀도, 필수 수정 문제의 재현율을 간접적으로 나타내는 지표, 오탐률, 리뷰 지연 시간과 토큰 비용, 수정 완료까지 걸린 회차 수가 주요 지표다.

```text
confirmed finding precision
must-fix recall proxy
false positive rate
review latency
review token cost
fix convergence rounds
```

## 19.3 흔한 함정 피하기

버그를 많이 찾아낸 리뷰어가 단지 품질이 더 낮은 구현을 검토했을 수도 있다. 비교 조건을 보정하려면 다음 방법을 활용할 수 있다.

- 유사 작업을 쌍으로 매칭
- 소규모 표본에서 동일 커밋을 두 리뷰어가 서로의 결과를 모른 채 검토
- 벤치마크 무작위 표본 추출
- 미리 결함을 넣고 그 사실을 숨긴 상태에서 검토

---

# 20. 실제 작업으로 자체 벤치마크 만들기

특히 유망한 방향이라고 본다. SWE-bench를 그대로 재현할 필요는 없다. Kander에는 고유한 장점이 있다.

> **실제 작업에는 이슈와 패치에 더해 계획 → 실행 → 리뷰 → 지적 → 수정 → 재검토 → 통합에 이르는 전 과정이 기록돼 있다.**

기존 작업을 익명화해 여러 유형의 벤치마크를 만들 수 있다.

## 20.1 구현 벤치마크

기준 커밋, 작업 명세, 인수 조건을 제공하고 최종 패치, 리뷰 지적 사항, 회귀 테스트는 공개하지 않는다. 에이전트가 독립적으로 작업을 끝낼 수 있는지 측정한다.

## 20.2 리뷰 벤치마크

작업 계약, 기준점, 후보 커밋을 제공한다. 과거에 확인된 지적 사항은 숨기고 리뷰어가 실제 결함을 다시 찾아내는지 측정한다. 실제 개발 중 발생한 문제라는 점에서 인위적으로 심은 버그보다 가치가 크다.

## 20.3 오케스트레이션 벤치마크

작업 간에 의존성이 있고 수정 범위가 겹치는 사례를 제시한다. 오케스트레이터가 분할, 직렬화, 병렬화, 그룹화, 리뷰, 통합 순서를 결정하게 한다.

```text
split
serialize
parallelize
group
review
integration order
```

이 방식이 Kander의 핵심 역량을 더 직접적으로 평가한다.

---

# 21. 리뷰어의 강제 격리를 계속 우선해야 한다

Kander는 리뷰어 CLI가 지원하는 기능에 따라 이미 여러 보호 장치를 사용한다.

- 읽기 전용 셸 접근
- 도구 허용 목록
- Edit와 Write 기능 제거
- 프롬프트를 통한 제한
- 실행 후 Git에서 관찰할 수 있는 상태 검증

규칙에도 다음 한계가 명시돼 있다.

> Git 상태만으로는 워크트리 외부나 Git이 무시하는 경로에 쓴 내용을 빠짐없이 감지할 수 없다.

장기적으로 운영체제 수준에서 리뷰어의 신뢰 경계를 강제해야 한다.

### Linux

- 마운트 네임스페이스와 읽기 전용 바인드 마운트
- 사용자 네임스페이스
- seccomp와 네트워크 정책

### macOS

- Seatbelt 등 샌드박스 기능이나 일회용 컨테이너·가상 머신 실행기 검토

### Windows

- Job Objects, AppContainer, 일회용 샌드박스 실행기 또는 유사한 장치

> 모델이 지시를 따르는 정도와 무관하게 운영체제가 리뷰어의 쓰기를 차단하는 것이 이상적이다.

---

# 22. 규칙의 복잡성을 줄이기 위한 위험도별 워크플로

내부적으로 네 등급을 도입할 것을 권한다. 모든 등급을 사용자에게 직접 노출할 필요는 없다.

## Quick

작은 파일 하나, 핵심 경로 밖의 코드, 공개 계약과 인증·보안에 영향이 없는 작업에 적합하다. 동시성이나 상태 머신 동작도 포함하지 않는 경우다. 구현 후 해당 부분을 검증하고 납품을 확인한다.

```text
implement
→ targeted verification
→ delivery check
```

## Standard

일반적인 기능 개발이나 버그 수정에 적용한다. 구현 후 테스트와 PMQA를 거쳐 통합한다.

```text
implement
→ tests
→ PMQA
→ integrate
```

## Strict

크로스 플랫폼 작업, 프로토콜 변경, 동시성, 영속 상태, 작업 그룹 등이 해당한다. 다음 요구 사항을 추가한다.

- 더 엄격한 리뷰
- 여러 플랫폼에서의 검증
- 배치와 추적 이력 기록
- 회귀 검증

## Critical

인증, 자격 증명, 암호 기술, 샌드박스, 마이그레이션, 되돌릴 수 없는 사용자 데이터 변경 등이 해당한다. 다음을 추가한다.

- Security 리뷰 의무화
- 운영체제가 강제로 격리하는 리뷰어
- 필요에 따라 독립 리뷰어 두 명 배정
- 더 엄격한 릴리스 관문

작은 작업의 부담은 줄이면서도 중요한 경로에는 강한 통제를 적용할 수 있다.

---

# 23. Kander가 AI IDE로 확장되지 않아야 하는 이유

데이터를 검토한 뒤 이 판단이 더 확고해졌다. 이미 복잡한 제품인 QuickTUI에서 Kander가 기여하는 영역은 편집기, 파일 탐색기, 브라우저 미리 보기, Git GUI, 채팅 UI와 구별된다.

Kander는 사용자의 의도를 작업 계약으로 바꾸고, 작업 분할과 의존성 분석, 안전한 일정 배정, 격리 실행, 영속적인 작업 지시, 검증, 독립 리뷰, 지적 확인, 수정, 변경분 재검토, 통합, 정리, 이력 추적까지 담당한다.

```text
intent
→ task contract
→ split/dependency
→ safe scheduling
→ isolated execution
→ durable dispatch
→ verification
→ independent review
→ finding verification
→ repair
→ incremental review
→ integration
→ cleanup
→ provenance
```

제품의 방향이 근본적으로 다르다. 경쟁이 치열한 에이전트 IDE 시장에 진입하기보다 이 영역에 집중한다면 다음 역할을 할 기회가 있다.

> **코딩 에이전트를 위한 워크플로 런타임이자 제어 계층**

---

# 24. Kander의 경쟁 우위 재평가

이전에는 아키텍처와 리뷰 프로토콜을 주된 경쟁 우위로 봤다. QuickTUI의 이력을 살펴보고 나니 네 층으로 구분할 수 있다.

## 1층. 코드

복제할 수 있다.

## 2층. 규칙

이 역시 복제할 수 있지만 복제하는 쪽에서는 실제로 어떤 규칙이 중요한지 알기 어렵다.

## 3층. 사건과 규칙 사이의 인과관계를 설명하는 경험

여기서부터 복제가 어려워진다.

- 세대가 달라지면 이전 처리의 영향을 차단해야 하는 이유는 무엇인가?
- 수정 후에는 왜 변경분만 재검토해야 하는가?
- 작업 그룹 브랜치의 기준점을 왜 고정해야 하는가?
- 리뷰어의 지적 사항을 왜 그대로 받아들이면 안 되는가?
- 테스트 환경을 왜 엄격히 격리해야 하는가?

답을 얻은 계기는 실제 실패였다.

## 4층. 장기간 축적한 작업 이력

가장 복제하기 어려운 층이다. 실제 작업이 아래 규모로 쌓이면 경험적 자료를 토대로 여러 질문에 답하기 시작할 수 있다.

```text
1,000
5,000
10,000
```

- 어떤 종류의 작업이 가장 자주 실패하는가?
- 구현에 더 적합한 모델과 리뷰에 더 적합한 모델은 각각 무엇인가?
- 어떤 유형의 지적 사항이 가장 자주 사실로 확인되는가?
- 거의 발동하지 않는 규칙은 무엇인가?
- 어떤 모듈에서 재작업이 가장 많이 생기는가?
- 어떤 작업 분할 방식이 통합 충돌로 가장 자주 이어지는가?

그때부터 Kander의 경쟁력은 소프트웨어 기능을 넘어선다.

---

# 25. 권장 로드맵

## P0. 즉시 시작할 일

### 1. 분석과 이벤트 스키마

작업이 더 쌓이기를 기다릴 이유가 없다. 늦을수록 Markdown에서 역으로 추출해야 할 과거 데이터가 늘어난다.

### 2. 지적 사항의 처리 결과 구조화

리뷰어와 모델의 품질을 평가하는 토대다.

### 3. 규칙의 도입 근거

규칙을 실제 사건과 작업에 연결한다.

### 4. 안정적인 스키마 버전 관리

작업 메타데이터, 보고서, 리뷰, 작업 지시 기록, 이벤트에 명시적인 버전을 부여한다.

## P1. 단기 과제

### 5. 분석 CLI

제안하는 명령의 예다.

```bash
kander analytics summary --since 30d
kander analytics export --format jsonl
kander analytics export --format parquet
kander analytics model-matrix
kander analytics review-quality
kander analytics rules
```

### 6. 위험도별 프로필

Quick, Standard, Strict, Critical로 구분한다.

### 7. 실패 유형 분류

실제로 발생했던 문제를 분류한다. 리뷰어가 자동으로 범주를 제안할 수 있지만 최종 분류는 종결 시 영구 기록해야 한다.

### 8. 모델 특성을 반영한 라우팅

처음에는 추천 기능으로 시작한 뒤 모델 선택의 자동화 범위를 넓힌다.

## P2. 중기 과제

### 9. 리뷰어 강제 격리

운영체제 수준에서 시행한다.

### 10. 과거 작업 벤치마크 생성기

실제 작업에서 익명화된 재현 사례를 만든다.

### 11. 충돌 위험 예측

과거의 경로 중복, 변경 집중 지점, 통합 충돌 기록으로 작업 분할과 일정 배정을 개선한다.

### 12. 규칙 린트와 사문화된 규칙 탐지

오래 발동하지 않은 규칙, 이미 코드가 강제하는 프롬프트 규칙, 중복되거나 불필요한 규칙을 찾아낸다.

## P3. 외부 공유

### 13. ‘작업 1,000건 회고’ 발행

“AI 덕분에 생산성이 X배 올랐다”라고 말하려면 신뢰할 만한 기준선이 필요하다. 현재 자료로는 뒷받침하기 어렵다. 다음 내용이 대외적으로 더 유용하다.

- 실제 실패 유형의 분류
- 리뷰가 결함을 놓치고 통과한 테스트를 찾아내는 방식
- 8월부터 9월까지 워크플로가 발전한 과정
- 에이전트 수보다 병렬 실행 제어가 중요한 이유
- 실제 사건 때문에 도입한 규칙

이런 자료가 홍보용 벤치마크보다 설득력이 높다.

---

# 26. 권장 데이터 스키마

바로 구현에 활용할 수 있는 초안이다.

## 작업

```yaml
task_id:
task_group_id:
parent_task_id:
title:
type:
size:
risk_profile:
created_at:
started_at:
completed_at:
final_status:
final_reason:
origin:
  type: user|issue|review_finding|followup
  ref:
```

## 실행

```yaml
actor_role:
agent:
provider:
model:
effort:
session_id:
dispatch_id:
terminal_backend:
branch:
worktree:
base_commit:
head_commit:
```

## 변경

```yaml
files_changed:
code_files_changed:
lines_added:
lines_deleted:
subsystems:
languages:
contracts_touched:
security_surface:
concurrency_surface:
```

## 검증

```yaml
command:
environment:
started_at:
finished_at:
exit_code:
passed:
test_count:
failed_count:
skipped_count:
artifact_ref:
```

## 리뷰 실행

```yaml
plan_id:
batch_id:
run_id:
round:
role:
reviewer:
model:
effort:
base:
commit:
previous_run:
full_or_incremental:
result:
latency_ms:
tokens_in:
tokens_out:
cost:
```

## 지적 사항

```yaml
finding_id:
severity:
category:
mechanical:
observed_or_inferred:
confidence:
path:
evidence:
disposition:
verified_by:
fix_task:
fix_commit:
closed_by_run:
```

## 신뢰성 이벤트

```yaml
event:
dispatch_id:
epoch:
error_class:
retry_count:
recovered:
recovery_latency_ms:
```

---

# 27. 권장 규칙 감사 양식

향후 `rules/`를 감사할 때 중요한 규칙마다 아래 양식으로 평가하기를 권한다. 목적, 도입 계기, 강제 수단, 발동 빈도, 예방한 실패, 비용, 오탐과 불필요한 발동, 코드로 대체할 수 있는지 기록한다. 마지막으로 유지·간소화·자동화·제거 중 하나를 결정한다.

```markdown
## Rule: review.incremental.same-base

### Purpose
Prevent conclusion-chain drift caused by restarting a full review after a fix.

### Provenance
- Incident/task:
- Date:
- Historical symptom:

### Enforcement
- prompt-only / CLI validation / transaction / sandbox / test

### Trigger frequency
- 7d:
- 30d:
- all-time:

### Prevented failures
- count:
- examples:

### Cost
- median latency:
- model tokens:
- user friction:

### False-positive / unnecessary trigger
- count:

### Replacement
Can this now be fully replaced by code-level enforcement?

### Decision
keep / simplify / automate / remove
```

이렇게 하면 Kander 규칙 관리가 정책 문구를 다듬는 작업에서 실제 운영 엔지니어링으로 발전할 수 있다.

---

# 28. 과거 데이터 분석의 권장 순서

기존 작업 약 1,000건을 더 깊이 분석한다면 다음 순서를 권한다.

## 1차. 얻기 쉽고 가치가 높은 자료

1. 하루에 생성한 카드 수와 완료한 카드 수
2. 소형·대형 카드 비율
3. 작업 그룹 비율
4. 독립 리뷰를 거친 비율과 거치지 않은 비율
5. 리뷰 회차 수 분포
6. 필수 수정 지적 사항 분포
7. 지적 사항의 범주
8. 완료·대체·취소·실패 사유
9. 변경한 하위 시스템
10. 모델과 역할 분포

## 2차. Git 기록과 결합해야 하는 자료

1. 작업과 커밋의 대응 관계
2. 변경 규모
3. 변경 파일
4. 변경 집중 지점
5. 통합 충돌
6. 이후 버그 수정이 같은 영역을 다시 건드렸는지 여부

## 3차. 장기적인 경쟁 우위의 출발점

1. 지적 사항 확인율
2. 검증을 빠져나간 결함의 비율
3. 작업 복잡도를 보정한 모델 품질
4. 규칙의 효과
5. 리뷰 투자 수익률
6. 일정 배정·분할 전략과 재작업의 관계

---

# 29. 이 데이터로 연구할 수 있는 질문

AI 소프트웨어 엔지니어링에서 다음과 같은 질문을 본격적으로 연구할 만큼 자료가 쌓였다.

### RQ1

구현자의 테스트가 모두 통과한 뒤에도 독립 리뷰어가 발견하고 실제로 확인된 필수 수정 결함은 몇 건인가?

### RQ2

결함 유형마다 리뷰어 모델 선택에 얼마나 민감한가?

### RQ3

구현과 리뷰에 서로 다른 계열의 모델을 쓰면 두 모델이 함께 같은 오류를 범할 가능성이 줄어드는가?

### RQ4

변경분 재검토로 전면 재검토보다 비용을 줄이면서 검증을 빠져나가는 결함은 늘리지 않을 수 있는가?

### RQ5

작업 그룹에서 경로 중복을 예방하면 통합 충돌이 얼마나 감소하는가?

### RQ6

어떤 인수 조건에서 실제 동작을 놓치고도 통과하는 테스트가 가장 자주 만들어지는가?

### RQ7

규칙이 어느 정도 복잡해지면 에이전트가 절차상 실수를 더 자주 저지르기 시작하는가?

### RQ8

실제 개발에서 최적의 병렬 작업량과 에이전트 수는 어떤 관계인가?

이런 질문이 특정 모델의 SWE-bench 점수보다 현업 개발자의 관심사에 가깝다.

---

# 30. Kander 평가 수정

실제 운영 이력을 검토한 뒤 이전 평가를 다음과 같이 조정했다.

| 항목 | 이전 평가 | 실제 작업 검토 후 평가 |
|---|---:|---:|
| 제품 포지셔닝 | 8.5 | **9.0** |
| 차별성 | 9.0 | **9.5** |
| 오케스트레이션 프로토콜 설계 | 9.0 | **9.5** |
| 리뷰 시스템 | 9.5 | **9.5** |
| 실전 검증 | 6.5–7 | **9.0** |
| 외부 생태계 검증 | 4.5 | **여전히 약 4.5** |
| 분석과 관측 가능성 | 6 | **6.5** |
| 데이터 자산의 잠재력 | 이전에 낮게 평가함 | **9.5** |
| 워크플로 복잡성 위험 | 중간 | **중간~높음** |

> 이전에는 Kander 프로토콜의 많은 부분이 설계를 앞세운 결과일 수 있다고 우려했다. QuickTUI 이력을 보니 상당 부분이 실제 개발에서 부딪힌 문제 때문에 생겨났다는 확신이 커졌다.

그렇다고 모든 규칙을 영구히 유지해야 하는 것은 아니다. 이제 실제 이력이 쌓였으므로 데이터를 근거로 규칙을 **제거**할 수도 있다.

---

# 31. 최종 평가

GitHub 첫 화면만 보면 Kander는 ‘칸반 + AI 코딩 에이전트 여러 개’로 보이기 쉽다. QuickTUI의 작업 이력까지 함께 보면 다음 정의가 더 정확하다.

> **AI 코딩을 대화에서 시작해 복구·감사·추적이 가능하고 통제된 병렬 실행을 지원하는 소프트웨어 개발 절차로 발전시키는 로컬 우선 워크플로 런타임이다.**

에이전트를 추가하거나 보드의 외관을 다듬는 일보다 다음 네 가지에 우선 투자할 가치가 크다.

### 1. 이력 추적

실행, 리뷰, 지적, 수정, 복구의 각 단계에서 ‘무슨 일이 있었는가?’에 정확히 답할 수 있어야 한다.

### 2. 경험적 근거에 기반한 정책

각 규칙이 왜 존재하는지, 지금도 유용한지 설명할 수 있어야 한다.

### 3. 모델 전문화

구현, 계획, 리뷰, 보안의 각 역할에 과거 성과를 바탕으로 적합한 모델을 선택한다.

### 4. 학습 순환

리뷰에서 발견한 문제를 현재 버그 수정에 활용하고 다음 자료로도 남긴다.

```text
regression test
+ rule evidence
+ model-performance evidence
+ scheduling evidence
```

회귀 테스트, 규칙 도입 근거, 모델 성능 평가 근거, 일정 배정 근거로 활용해 시스템 전체가 경험을 학습할 수 있다.

이 방향을 이어간다면 Kander는 편리한 개인용 다중 에이전트 칸반을 넘어 다음 역할을 할 수 있다.

> **AI 소프트웨어 엔지니어링의 실행 및 품질 관리 계층**

QuickTUI 작업 약 1,000건은 이미 이 시스템의 귀중한 첫 실전 학습 자료다. 이 자료로 개선하려는 대상은 모델 매개변수보다 **워크플로 자체**다.

---

# 부록 A. 이번 분석에서 표본으로 삼은 근거

## Kander

- `rules/KANDER-REVIEW-RULES.md`
- `rules/KANDER-TASK-INTAKE-RULES.md`
- `rules/KANDER-TASK-GROUP-RULES.md`

## QuickTUI 칸반

### 초기

- `done/20260801-agent-model-effort-settings-task/`
- `done/20260802-server-account-login-relay-bind-task/report.md`

### 중기의 대형 E2E

- `done/20260815-herdr-e2e-hardening-task/plan.md`
- `done/20260815-herdr-e2e-hardening-task/report.md`

### 9월 리뷰·수정 심층 분석

- `done/20260912-android-e2e-liveness-auth-task/report.md`
- `done/20260912-android-e2e-liveness-auth-task/reviews/`
- `done/20260912-android-e2e-liveness-auth-task/reviews/20260912-android-p2-b1-pm-r1/manifest.json`
- `.kander/groups/00000000-dispatch-group/20260912-android-liveness-fix1.json`
- `done/20260912-android-logical-reconnect-convergence-task/report.md`

### 최근의 크로스 플랫폼 UI와 코드 생성

- `done/20260917-dpad-3x3-reduce-keys-task/report.md`
- `done/20260917-continuous-switch-server-task/report.md`
- `done/20260917-continuous-switch-client-task/report.md`
- `done/20260917-herdr-tab-startup-screen-task/report.md`

---

# 부록 B. 형식이 아직 통일되지 않았지만 즉시 기록할 가치가 있는 자료

```text
TASK
  created_at
  started_at
  completed_at
  type
  size
  risk
  subsystem

IMPLEMENTER
  agent
  model
  effort
  context size
  tokens/cost

CHANGE
  base/head
  files
  LOC
  contract touched
  concurrency touched

REVIEW
  reviewer
  model
  effort
  role
  round
  full/incremental

FINDING
  severity
  category
  observed/inferred
  confirmed/rejected/unverifiable
  fix commit

FLOW
  state transitions
  wait time
  recovery
  conflict

OUTCOME
  completed/superseded/cancelled/failed
  acceptance result
  escaped bug link
```

---

# 부록 C. 현재 자료로 직접 뒷받침하기 어려운 주장

향후 공개 자료의 신뢰성을 지키려면 실험 설계를 강화하기 전까지 다음 주장은 피하는 편이 좋다.

- “Kander를 사용하면 개발 속도가 X배 빨라진다.”
- “모델 X가 코딩을 가장 잘한다.”
- 처리 결과나 정답 자료 없이 “리뷰어 X의 버그 탐지율은 X%다.”
- “휴지통으로 간 비율이 곧 작업 실패율이다.”
- “하루 20장은 사람이 맡는 티켓 20개를 매일 처리한다는 뜻이다.”
- 장기간 검증을 빠져나간 결함을 추적하지 않은 상태에서 “리뷰 후에는 버그가 없다.”
- “언제나 에이전트를 여러 개 쓰는 편이 하나만 쓸 때보다 빠르다.” 실제 변수는 안전하게 병렬화할 수 있는 범위와 재작업량이다.

다음 정도로 표현하면 근거를 제시하기 쉽다.

> 실제 크로스 플랫폼 제품에서 약 1,000건의 작업에 Kander를 지속적으로 사용해 작업 → 구현 → 검증 → 리뷰 → 수정 → 통합의 전 과정을 추적할 수 있는 기록을 남겼다. 구현자의 테스트가 모두 통과한 뒤에도 독립 리뷰가 상태 머신, 수명 주기, 테스트 유효성의 실질적인 문제를 찾아 수정으로 이어진 사례가 있다.

이 자체로 충분히 설득력이 있고 기록을 통해 검증할 수 있다.

---

# 부록 D. 모델별 실행과 리뷰 통계 (2026-10-29)

이 부록은 2026-10-29에 추가했다. [실전 통계](production-stats-ko.md)에 나온 QuickTUI, 비공개 백엔드 서비스, Kander, Quick Compress, Ullage의 보드를 사용했다. 2026-08-01부터 2026-10-29까지 완료된 카드 2,477장 중 1,471장에 리뷰 실행이 한 번 이상 있었으며, 리뷰 실행은 2,865회, 지적 사항 처리 기록은 3,328건이었다. [집계 기준과 정의](production-stats-ko.md#정의)를 참고하기 바란다.

16장에서 제안한 지적 사항의 구조화된 처리 기록이 이제 보드에 남는다.

- 리뷰 실행마다 리뷰어, 모델, 추론 강도를 기록한다.
- 지적 사항마다 `fixed`, `rejected`, `deferred`, `waived`, `confirmed`, `unverifiable` 중 해당하는 처리 결과를 구조화해 남긴다.

당시 카드에는 실행 모델이 적혀 있지 않았다. 실행 에이전트의 세션 로그를 읽어 리뷰를 거친 카드의 75%에서 모델을 확인했다.

## D.1 실행 모델별 반려

해당 카드가 납품한 변경에서 필수 수정 사항을 한 건 이상 찾은 리뷰 회차를 반려 한 번으로 센다. 한 배치에서 동일한 커밋을 대상으로 정상 종료한 리뷰 실행들을 한 회차로 묶는다.

| 실행 에이전트 | 모델 | 리뷰한 카드 | 대형 비율 | 리뷰 회차 | 반려 횟수 | 카드당 반려 | 한 번 이상 반려된 카드 | 카드당 필수 수정 |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Claude Code | `claude-opus-5-5` | 765 | 88% | 1,386 | 595 | 0.78 | 463 (61%) | 1.29 |
| Claude Code | 확인 불가 | 193 | 75% | 337 | 138 | 0.72 | 101 (52%) | 1.33 |
| Codex | 확인 불가 | 113 | 95% | 189 | 48 | 0.42 | 36 (32%) | 0.64 |
| Codex | `gpt-6-astra` | 71 | 62% | 158 | 65 | 0.92 | 41 (58%) | 3.52 |
| Pi | `swe-2` | 48 | 73% | 99 | 49 | 1.02 | 31 (65%) | 1.79 |
| Pi | `deepseek-v4-flash` | 39 | 51% | 90 | 46 | 1.18 | 29 (74%) | 3.13 |
| Codex | `gpt-5.6-sol` | 32 | 94% | 63 | 27 | 0.84 | 23 (72%) | 1.78 |
| Devin | 확인 불가 | 31 | 68% | 70 | 35 | 1.13 | 18 (58%) | 2.16 |
| Grok | `grok-4.7-build` | 27 | 67% | 40 | 11 | 0.41 | 9 (33%) | 0.48 |
| Codex | `gpt-6-sol` | 22 | 50% | 31 | 8 | 0.36 | 7 (32%) | 0.36 |
| Grok | `grok-4.6-build` | 20 | 65% | 44 | 22 | 1.10 | 12 (60%) | 3.00 |
| Cursor | `default` | 17 | 24% | 27 | 14 | 0.82 | 8 (47%) | 2.94 |
| Cursor | `grok-4.6` | 16 | 69% | 39 | 23 | 1.44 | 13 (81%) | 5.75 |
| Cursor | `grok-4.7` | 16 | 44% | 21 | 7 | 0.44 | 7 (44%) | 0.44 |
| Grok | 확인 불가 | 13 | 23% | 23 | 13 | 1.00 | 8 (62%) | 1.54 |
| Claude Code | `claude-fable-5-1` | 12 | 83% | 22 | 8 | 0.67 | 6 (50%) | 1.17 |
| **전체** (생략한 소규모 행의 카드 36장 포함) | | **1,471** | **80%** | **2,704** | **1,141** | **0.78** | **835 (57%)** | **1.52** |

리뷰한 카드 한 장에 평균 1.8회차의 리뷰가 필요했고 평균 0.78회 반려됐다. 57%는 한 번 이상 반려됐다. 리뷰한 대형 카드의 58%(1,175장 중 677장)를 Claude Code의 `claude-opus-5-5`가 실행했다. 대형 작업이 이 행에 집중돼 있다.

## D.2 리뷰 모델별 지적, 기각, 보류

| 역할 | 리뷰어 | 모델 | 리뷰 실행 | 필수 수정 발견 실행 | 실행당 필수 수정 | 처리 건수 | 기각 | 필수 수정 중 기각 | 보류 |
| --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| PMQA | Grok | `grok-4.7-build-fast` | 422 | 189 (45%) | 0.70 | 457 | 26 (5.7%) | 15 / 297 (5.1%) | 57 (12.5%) |
| PMQA | Codex | `gpt-6.1-sol` | 422 | 223 (54%) | 1.09 | 544 | 29 (5.3%) | 22 / 461 (4.8%) | 29 (5.3%) |
| PMQA | Grok | `grok-4.7` | 345 | 159 (47%) | 0.74 | 365 | 15 (4.1%) | 6 / 256 (2.3%) | 46 (12.6%) |
| PMQA | Cursor | `cursor-grok-4.6-xhigh` | 142 | 67 (48%) | 0.86 | 190 | 17 (8.9%) | 6 / 120 (5.0%) | 23 (12.1%) |
| PMQA | Devin | `swe-2-max` | 112 | 23 (27%) | 0.31 | 106 | 19 (17.9%) | 1 / 26 (3.8%) | 43 (40.6%) |
| PMQA | Cursor | `grok-4.7-high` | 94 | 34 (37%) | 0.41 | 49 | 3 (6.1%) | 3 / 39 (7.7%) | 2 (4.1%) |
| PMQA | Cursor | `grok-4.7-xhigh` | 68 | 28 (42%) | 0.79 | 66 | 5 (7.6%) | 2 / 53 (3.8%) | 6 (9.1%) |
| PMQA | Codex | `gpt-5.6-sol` | 58 | 33 (63%) | 1.35 | 74 | 1 (1.4%) | 1 / 70 (1.4%) | 0 (0.0%) |
| PMQA | Codex | `gpt-6-sol` | 56 | 27 (48%) | 0.70 | 39 | 4 (10.3%) | 4 / 39 (10.3%) | 0 (0.0%) |
| PMQA | Grok | `grok-4.6` | 25 | 11 (44%) | 1.08 | 58 | 5 (8.6%) | 0 / 28 (0.0%) | 18 (31.0%) |
| **PMQA 전체** | | | **1,821** | **819 (47%)** | **0.82** | **2,060** | **127 (6.2%)** | **61 / 1,450 (4.2%)** | **246 (11.9%)** |
| PM / QA | Codex | `gpt-6-astra` | 231 | 127 (57%) | 1.69 | 394 | 8 (2.0%) | 8 / 393 (2.0%) | 0 (0.0%) |
| PM / QA | Claude Code | `opus` | 157 | 67 (68%) | 1.58 | 304 | 23 (7.6%) | 4 / 160 (2.5%) | 84 (27.6%) |
| PM / QA | Pi | `deepseek-v4-flash` | 110 | 50 (52%) | 1.04 | 214 | 18 (8.4%) | 6 / 101 (5.9%) | 58 (27.1%) |
| PM / QA | Grok | `grok-4.6` | 45 | 16 (46%) | 1.06 | 93 | 0 (0.0%) | 0 / 39 (0.0%) | 40 (43.0%) |
| **PM / QA 전체** | | | **558** | **261 (57%)** | **1.47** | **1,008** | **49 (4.9%)** | **18 / 694 (2.6%)** | **184 (18.3%)** |
| Security | Pi | `opencode-go/deepseek-v4.1-flash` | 189 | 31 (18%) | 0.20 | 110 | 9 (8.2%) | 1 / 37 (2.7%) | 35 (31.8%) |
| Security | Devin | `swe-2-max` | 91 | 12 (13%) | 0.19 | 66 | 10 (15.2%) | 2 / 15 (13.3%) | 25 (37.9%) |
| Security | Pi | `devin/swe-2` | 74 | 8 (14%) | 0.21 | 52 | 11 (21.2%) | 2 / 12 (16.7%) | 23 (44.2%) |
| Security | Cursor | `grok-4.7-high` | 37 | 5 (14%) | 0.16 | 6 | 0 (0.0%) | 0 / 6 (0.0%) | 0 (0.0%) |
| Security | Grok | `grok-4.7-build-fast` | 27 | 2 (8%) | 0.08 | 2 | 0 (0.0%) | 0 / 2 (0.0%) | 0 (0.0%) |
| **Security 전체** | | | **475** | **70 (16%)** | **0.20** | **257** | **30 (11.7%)** | **5 / 86 (5.8%)** | **83 (32.3%)** |
| **모든 역할** | | | **2,865** | **1,150 (43%)** | **0.82** | **3,328** | **206 (6.2%)** | **84 / 2,230 (3.8%)** | **515 (15.5%)** |

## D.3 수치로 뒷받침되는 해석

1. **모델보다 역할의 설명력이 크다.** PMQA 실행의 47%, Security 실행의 16%에서 필수 수정 문제를 발견했다. 이전 PM과 QA는 각각 PMQA 범위의 절반을 맡았고 두 역할을 합치면 실행의 57%에서 필수 수정 문제를 찾았다.
2. **리뷰 지적이 잘못된 것으로 판명되는 경우는 드물다.** 전체 처리 건의 6.2%, 필수 수정 지적의 3.8%가 기각됐다. 사용자 결정으로 효력을 잃은 지적도 기각에 포함되므로 이 비율은 16장에서 제안한 오탐률의 상한이다.
3. **보류율에는 작업을 막지 않는 지적의 양이 반영된다.** 보류는 이런 지적에만 가능하고 실행자는 그중 47%를 보류했다. Devin `swe-2-max`처럼 비차단 지적을 많이 보고하는 모델은 보류율이 40%에 가깝다. Codex 모델은 이런 지적을 거의 보고하지 않아 보류율도 0에 가깝다. 이 수치로 리뷰어 정밀도를 평가하기는 어렵다.
4. **반려는 카드 규모와 관련이 있다.** 리뷰한 카드의 80%가 대형이다. 대형 카드 비율이 낮거나 전체 카드가 수십 장에 불과한 행을 Claude Code 행과 직접 비교하기 어렵다.

## D.4 수치만으로 판단하기 어려운 부분

2.5절과 부록 C의 주의 사항은 여전히 유효하다.

- 행마다 카드 규모, 프로젝트, 역할, 기간, 추론 강도가 다르고 90일 사이에 라우팅도 바뀌었다.
- 작업 복잡도로 보정한 행은 없으며 검증을 빠져나간 결함의 자료도 아직 없다.
- 리뷰한 카드의 25%에서 실행 모델을 확인하지 못했다.

이 표는 모델 라우팅과 22장의 위험도별 워크플로를 결정할 때 참고할 근거다. 모델 순위를 매기기에는 한계가 있다.

---

**보고서 작성일 2026-09-18 · 부록 D 추가일 2026-10-29**
