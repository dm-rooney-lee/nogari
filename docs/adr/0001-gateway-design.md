# ADR 0001: gateway 설계

- 상태: 채택
- 범위: `internal/gateway`

## 배경

gateway는 LLM 제공자를 호출해서 답을 스트리밍으로 받아 오는 모듈이다.
nogari는 바꾸기 전과 후를 숫자로 비교하는 프로젝트라서, gateway는 답을 받아 오는 것뿐 아니라
**모든 답을 같은 방식으로 측정**해야 한다. 3단계에서는 제공자가 여러 개로 늘어난다.

## 결정

### 1. 두 층으로 나눈다: 측정하는 Gateway, 번역만 하는 Provider

- `Provider`는 제공자의 스트림을 공통 이벤트(`ProviderEvent`)로 바꾸기만 한다.
- `Gateway`는 어떤 제공자든 똑같이 시간, 토큰, 비용을 재고, 정체를 감지하고, 오류를 분류한다.

이유: 측정 코드를 제공자마다 따로 쓰면 제공자끼리 숫자를 비교할 수 없다.
제공자를 추가할 때 번역만 새로 쓰면 된다.

### 2. 스트림은 `iter.Seq2`로 돌려준다

```go
for event, err := range gateway.Stream(ctx, request) { ... }
```

이유: 채널과 고루틴을 쓰는 방식보다 정리할 것이 적다.
호출하는 쪽이 `break`하면 제공자 스트림도 바로 멈춘다 (`TestBreakingTheLoopStopsTheProvider`).

### 3. 시간은 단계별로 따로 잰다

`RequestStartedAt`, `ResponseStartedAt`, `FirstThinkingAt`, `FirstTextAt`, `FinishedAt`.

이유: 기본 모델(`claude-opus-5-5`)은 추론(thinking)을 끌 수 없고, 추론 내용은 기본적으로 보여 주지 않는다.
그래서 "응답이 시작된 시각"과 "사용자가 첫 글자를 본 시각"이 몇 초씩 차이 난다.
사용자가 체감하는 지연은 `TimeToFirstText`다.

### 4. 비용은 실제로 답한 모델 기준으로 계산한다

요청한 모델이 아니라 응답의 `ServedModel`로 가격표를 찾는다. 가격표에 없는 모델이면 `CostKnown=false`.

이유: 대체 모델(결정 6)이 답하면 요청한 모델과 답한 모델이 다르다.

### 5. 오류는 종류별로 분류하고, 글자가 보인 뒤에는 재시도하지 않는다

종류: `canceled`, `stalled`, `rate_limited`, `provider_unavailable`, `connection`, `invalid_request`, `account`, `unknown`.
재시도할 수 있는 것은 `stalled`, `rate_limited`, `provider_unavailable`, `connection`이다.

단, 사용자에게 글자가 이미 보였다면(`Interrupted=true`) 재시도하지 않는다.
다시 요청하면 처음부터 다른 문장이 나와서, 보던 답이 바뀌기 때문이다.

- 응답이 30초 동안 아무 이벤트도 없으면 정체(`stalled`)로 보고 끊는다. 추론이 몇 초씩 걸리므로 넉넉하게 잡았다.
- 사용자가 페이지를 닫는 등 호출 쪽이 취소하면 `canceled`. 정체 판단보다 나중에 확인한다.
- SDK 기본 재시도(스트리밍 시작 전 2번)는 그대로 둔다.

### 6. 거절 시 대체 모델은 기본으로 켜고, 실행 중에 끌 수 있다

Anthropic의 서버 측 fallback을 쓰면, 모델이 거절한 요청을 같은 호출 안에서 다른 모델이 다시 답한다.
`AnthropicConfig.RefusalFallbackEnabled`로 시작값을 정하고, `SetRefusalFallbackEnabled`로 실행 중에 바꾼다 (`atomic.Bool`).

이유: 캐릭터 챗에서 거절은 대화를 끊는다. 하지만 비교 실험을 할 때는 꺼야 하므로 언제든 켜고 끌 수 있게 했다.
코드의 기본값(zero value)은 꺼짐이므로, 서버가 시작할 때 `true`를 넘겨서 켠다. 환경 변수나 관리 엔드포인트로 연결하는 것은 server 작업 때 한다.

### 7. 프롬프트 캐싱을 처음부터 켠다

캐릭터 정의(시스템 프롬프트)와 대화 끝까지 캐시한다. 다음 턴에는 새 메시지만 제값을 낸다.

### 8. 테스트는 가짜 시간과 가짜 API로 한다

- `Gateway` 테스트: `FakeProvider` + `testing/synctest`. 30초 정체도 실제로 기다리지 않는다.
- `AnthropicProvider` 테스트: 녹화한 SSE를 돌려주는 `httptest` 서버. API 키가 필요 없다.

## 결과

- 제공자를 추가할 때는 `Provider`만 구현하면 측정이 따라온다.
- 사용자가 체감하는 지연, 비용, 실패 종류가 턴마다 같은 형식으로 남는다. store의 `turn_metrics`에 그대로 저장할 수 있다.
- 아직 실제 API로는 호출해 보지 않았다.
