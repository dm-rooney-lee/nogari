# nogari

실시간 캐릭터 채팅. 캐릭터가 대화를 기억하고, 응답을 실시간으로 흘려보내고, 언젠가는 사용자가 없어도 자기 일상을 살아가는 것을 목표로 한다.

## 현재 단계: 0단계 (뼈대)

캐릭터 1명과 브라우저에서 스트리밍으로 대화하고, 모든 턴을 측정해 기록한다. 일부러 단순하게 만든 첫 버전이며, 이후 단계의 개선을 비교하는 기준선이 된다.

| 모듈 | 역할 |
|---|---|
| `internal/gateway` | LLM 제공사 추상화 (스트리밍 인터페이스, Anthropic 구현, 테스트용 가짜 제공사) |
| `internal/engine` | 캐릭터 런타임 (페르소나, 대화 기록, 컨텍스트 조립) |
| `internal/server` | HTTP API (메시지 전송, SSE 스트리밍) |
| `internal/store` | PostgreSQL 저장 (대화, 메시지, 턴별 측정값) |
| `docs/adr` | 설계 결정 기록 |

## 실행

```sh
docker compose up -d        # PostgreSQL
go run .                    # 서버 (기본 :8080)
curl localhost:8080/healthz
```
