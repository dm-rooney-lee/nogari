package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// recordedSSE is a Claude API stream with a reasoning block followed by text.
const recordedSSE = `event: message_start
data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"usage":{"input_tokens":500,"cache_read_input_tokens":2500,"cache_creation_input_tokens":0,"output_tokens":1}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: content_block_start
data: {"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"안녕"}}

event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"하세요"}}

event: content_block_stop
data: {"type":"content_block_stop","index":1}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":400}}

event: message_stop
data: {"type":"message_stop"}

`

// fakeClaudeAPI serves one canned response and records the last request.
type fakeClaudeAPI struct {
	server *httptest.Server

	mutex           sync.Mutex
	lastRequestBody map[string]any
	lastBetaHeader  string
}

func newFakeClaudeAPI(t *testing.T, statusCode int, responseBody string) *fakeClaudeAPI {
	t.Helper()
	fakeAPI := &fakeClaudeAPI{}
	fakeAPI.server = httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		rawBody, _ := io.ReadAll(request.Body)
		var decodedBody map[string]any
		_ = json.Unmarshal(rawBody, &decodedBody)

		fakeAPI.mutex.Lock()
		fakeAPI.lastRequestBody = decodedBody
		fakeAPI.lastBetaHeader = request.Header.Get("anthropic-beta")
		fakeAPI.mutex.Unlock()

		if statusCode == http.StatusOK {
			responseWriter.Header().Set("Content-Type", "text/event-stream")
		} else {
			responseWriter.Header().Set("Content-Type", "application/json")
		}
		responseWriter.WriteHeader(statusCode)
		_, _ = io.WriteString(responseWriter, responseBody)
	}))
	t.Cleanup(fakeAPI.server.Close)
	return fakeAPI
}

func (fakeAPI *fakeClaudeAPI) provider(refusalFallbackEnabled bool) *AnthropicProvider {
	return NewAnthropicProvider(AnthropicConfig{
		RefusalFallbackEnabled: refusalFallbackEnabled,
		ClientOptions: []option.RequestOption{
			option.WithBaseURL(fakeAPI.server.URL),
			option.WithAPIKey("test-key"),
			option.WithMaxRetries(0),
		},
	})
}

func (fakeAPI *fakeClaudeAPI) recorded() (map[string]any, string) {
	fakeAPI.mutex.Lock()
	defer fakeAPI.mutex.Unlock()
	return fakeAPI.lastRequestBody, fakeAPI.lastBetaHeader
}

func TestAnthropicProviderTranslatesStream(t *testing.T) {
	fakeAPI := newFakeClaudeAPI(t, http.StatusOK, recordedSSE)

	var events []ProviderEvent
	for event, err := range fakeAPI.provider(false).Stream(t.Context(), CompletionRequest{Model: testModel, MaxOutputTokens: 1000}) {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		events = append(events, event)
	}

	want := []ProviderEvent{
		ResponseStarted{ServedModel: testModel},
		UsageReported{Usage: Usage{InputTokens: 500, OutputTokens: 1, CacheReadInputTokens: 2500}},
		ThinkingStarted{},
		TextDelta{Text: "안녕"},
		TextDelta{Text: "하세요"},
		UsageReported{Usage: Usage{InputTokens: 500, OutputTokens: 400, CacheReadInputTokens: 2500}},
		ResponseFinished{StopReason: StopReasonEndTurn},
	}
	if len(events) != len(want) {
		t.Fatalf("got %d events %#v, want %d", len(events), events, len(want))
	}
	for index := range want {
		if events[index] != want[index] {
			t.Errorf("event %d = %#v, want %#v", index, events[index], want[index])
		}
	}
}

func TestAnthropicProviderBuildsRequest(t *testing.T) {
	fakeAPI := newFakeClaudeAPI(t, http.StatusOK, recordedSSE)

	request := CompletionRequest{
		SystemPrompt: "너는 노가리를 좋아하는 캐릭터야.",
		Messages: []Message{
			{Role: RoleUser, Text: "안녕"},
			{Role: RoleAssistant, Text: "반가워"},
			{Role: RoleUser, Text: "뭐 해?"},
		},
		Model:           testModel,
		MaxOutputTokens: 1000,
		Effort:          EffortLow,
	}
	for range fakeAPI.provider(false).Stream(t.Context(), request) {
	}
	body, _ := fakeAPI.recorded()

	if body["model"] != testModel || body["max_tokens"] != float64(1000) || body["stream"] != true {
		t.Errorf("model/max_tokens/stream = %v/%v/%v", body["model"], body["max_tokens"], body["stream"])
	}
	if effort := body["output_config"].(map[string]any)["effort"]; effort != "low" {
		t.Errorf("effort = %v, want low", effort)
	}
	systemBlocks := body["system"].([]any)
	if _, hasCacheControl := systemBlocks[0].(map[string]any)["cache_control"]; !hasCacheControl {
		t.Error("system prompt has no cache_control: the character definition would not be cached")
	}
	if _, hasCacheControl := body["cache_control"]; !hasCacheControl {
		t.Error("request has no top-level cache_control: the conversation would not be cached")
	}
	roles := []string{}
	for _, message := range body["messages"].([]any) {
		roles = append(roles, message.(map[string]any)["role"].(string))
	}
	if got := strings.Join(roles, ","); got != "user,assistant,user" {
		t.Errorf("roles = %s, want user,assistant,user", got)
	}
}

func TestAnthropicProviderRefusalFallbackToggle(t *testing.T) {
	fakeAPI := newFakeClaudeAPI(t, http.StatusOK, recordedSSE)
	provider := fakeAPI.provider(true)

	for range provider.Stream(t.Context(), CompletionRequest{Model: testModel, MaxOutputTokens: 1000}) {
	}
	body, betaHeader := fakeAPI.recorded()
	if body["fallbacks"] != "default" || !strings.Contains(betaHeader, "server-side-fallback-2026-07-01") {
		t.Errorf("enabled: fallbacks=%v beta=%q, want default fallbacks with the beta header", body["fallbacks"], betaHeader)
	}

	provider.SetRefusalFallbackEnabled(false)
	for range provider.Stream(t.Context(), CompletionRequest{Model: testModel, MaxOutputTokens: 1000}) {
	}
	body, betaHeader = fakeAPI.recorded()
	if _, hasFallbacks := body["fallbacks"]; hasFallbacks || strings.Contains(betaHeader, "server-side-fallback") {
		t.Errorf("disabled: fallbacks=%v beta=%q, want neither", body["fallbacks"], betaHeader)
	}
}

func TestAnthropicProviderClassifiesErrors(t *testing.T) {
	testCases := []struct {
		name       string
		statusCode int
		errorType  string
		wantKind   ErrorKind
	}{
		{"rate limit", http.StatusTooManyRequests, "rate_limit_error", ErrorKindRateLimited},
		{"overloaded", 529, "overloaded_error", ErrorKindProviderUnavailable},
		{"bad api key", http.StatusUnauthorized, "authentication_error", ErrorKindAccount},
		{"bad request", http.StatusBadRequest, "invalid_request_error", ErrorKindInvalidRequest},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			errorBody := `{"type":"error","error":{"type":"` + testCase.errorType + `","message":"test"}}`
			fakeAPI := newFakeClaudeAPI(t, testCase.statusCode, errorBody)

			var streamError error
			for _, err := range fakeAPI.provider(false).Stream(t.Context(), CompletionRequest{Model: testModel, MaxOutputTokens: 1000}) {
				streamError = err
			}

			var providerError *ProviderError
			if !errors.As(streamError, &providerError) {
				t.Fatalf("error is %T (%v), want *ProviderError", streamError, streamError)
			}
			if providerError.Kind != testCase.wantKind {
				t.Errorf("kind = %q, want %q", providerError.Kind, testCase.wantKind)
			}
		})
	}
}
