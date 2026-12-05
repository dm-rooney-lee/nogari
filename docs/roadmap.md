# nogari 로드맵

nogari는 **기억하고, 실시간으로 답하고, 언젠가는 스스로 살아가며 먼저 말을 거는 캐릭터** 챗이다.
캐릭터 1명, 세계 상태 없이 시작한다. 세계 상태는 나중에 필요해지면 붙인다.

진행 방식은 **걷는 뼈대(walking skeleton)** 다.
끝에서 끝까지 동작하는 가장 얇은 버전(0단계)을 먼저 만들고, 그 뒤에 모듈을 하나씩 깊게 만든다.
깊게 만들 때마다 **바꾸기 전과 후를 숫자로 측정**해서 README에 남긴다.

## 단계

| 단계 | 내용 | 언어 |
|---|---|---|
| 0 | 뼈대: 브라우저 스트리밍 챗, 대화 저장, 턴마다 측정 | Go |
| 1 | 평가: 합성 사용자로 대화를 돌려 캐릭터 붕괴, 모순, 비용, 지연을 측정 | Python |
| 2 | engine 심화: 기억 계층, 토큰 예산, 프롬프트 캐싱 | Go |
| 3 | gateway 심화: 여러 제공자, 장애 시 전환, 카나리 | Go |
| 4 | 나쁜 대화 감지기 | Python |
| 5 | 세계: 캐릭터의 일과, 먼저 보내는 메시지 | Go |
| 이후 | 세계를 Elixir + Rust NIF로 다시 설계 | Elixir, Rust |

## 0단계 범위

- 캐릭터 1명, YAML로 정의
- 브라우저 챗: `POST`로 메시지를 보내고 SSE로 답을 스트리밍 받는다
- engine: 캐릭터 정의와 **대화 기록 전체**를 그대로 프롬프트로 만든다. 외부 이벤트를 받는 `POST /characters/{id}/events` 훅
- gateway: 제공자 인터페이스, Anthropic 제공자, 가짜 제공자
- store: PostgreSQL 테이블 `conversations`, `messages`, `turn_metrics`
- 턴마다 측정값 기록, README에 기준값(baseline), 설계 결정 기록(ADR)

모듈 순서: **gateway → engine → store → server → web**

### 0단계 완료 기준

- [ ] 브라우저에서 답이 스트리밍된다
- [ ] 서버를 재시작해도 대화가 남아 있다
- [ ] 모든 턴이 `turn_metrics`에 기록된다
- [ ] API 키 없이 가짜 제공자로 테스트가 돈다
- [ ] `docker compose up`으로 실행된다
- [ ] README에 기준값이 있다

## 현재 진행 상황

| 모듈 | 상태 | 비고 |
|---|---|---|
| gateway | 완료 | 설계는 [ADR 0001](adr/0001-gateway-design.md) |
| engine | **다음 작업** | |
| store | 대기 | DB 라이브러리와 마이그레이션 도구는 시작 직전에 정한다 |
| server | 대기 | 라우터는 시작 직전에 정한다 (지금은 표준 라이브러리) |
| web | 대기 | `go:embed`로 넣는 단순 HTML |

### 다음 작업: engine

- 캐릭터 정의 YAML을 읽는다
- 캐릭터 정의(시스템 프롬프트)와 대화 기록 전체로 `gateway.CompletionRequest`를 만든다
- 이벤트 훅의 입력 형태를 정한다
- engine이 끝나면 서버 없이 터미널에서 대화해 볼 수 있다

### 남은 일

- 대체 모델(refusal fallback) 설정을 환경 변수나 설정으로 연결한다 (server 작업 때)
- 실제 Anthropic API로 한 번 호출해 본다 (API 키 또는 `ant auth login` 필요, 호출당 몇 원)
- Docker를 켜고 `docker compose up`으로 PostgreSQL을 확인한다

## 그 다음 프로젝트

nogari(위프 대상) 다음에는 아래 순서로 진행한다. 각각 별도 레포다.

1. 플릭 대상: 음성 오케스트레이터, 통화 수명 주기 엔진, Rust 오디오 코어
2. 샵라이브 대상: Go WebRTC SFU, Java + Netty 이벤트 게이트웨이, (선택) 영상 동기화 공정 드롭
