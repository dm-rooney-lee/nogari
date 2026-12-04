package gateway

import (
	"context"
	"errors"
	"math"
	"testing"
	"testing/synctest"
	"time"
)

const testModel = "claude-opus-5-5"

// collectedStream is everything a test read from Gateway.Stream.
type collectedStream struct {
	events []StreamEvent
	text   string
	err    error
}

func collect(stream func(func(StreamEvent, error) bool)) collectedStream {
	var collected collectedStream
	for event, streamError := range stream {
		if streamError != nil {
			collected.err = streamError
			continue
		}
		collected.events = append(collected.events, event)
		if textDelta, isText := event.(TextDelta); isText {
			collected.text += textDelta.Text
		}
	}
	return collected
}

func lastCompleted(t *testing.T, collected collectedStream) CompletionResult {
	t.Helper()
	if collected.err != nil {
		t.Fatalf("unexpected error: %v", collected.err)
	}
	if len(collected.events) == 0 {
		t.Fatal("no events")
	}
	completed, isCompleted := collected.events[len(collected.events)-1].(Completed)
	if !isCompleted {
		t.Fatalf("last event is %T, want Completed", collected.events[len(collected.events)-1])
	}
	return completed.Result
}

func asStreamError(t *testing.T, err error) *StreamError {
	t.Helper()
	var streamError *StreamError
	if !errors.As(err, &streamError) {
		t.Fatalf("error is %T (%v), want *StreamError", err, err)
	}
	return streamError
}

// The timeline from the design discussion: response at 300ms, reasoning
// until 2.1s, then text until 4s.
func TestStreamMeasuresTimingUsageAndCost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fakeProvider := &FakeProvider{Steps: []FakeStep{
			{Delay: 300 * time.Millisecond, Event: ResponseStarted{ServedModel: testModel}},
			{Event: UsageReported{Usage: Usage{InputTokens: 500, CacheReadInputTokens: 2500}}},
			{Event: ThinkingStarted{}},
			{Delay: 1800 * time.Millisecond, Event: TextDelta{Text: "안녕"}},
			{Delay: 1900 * time.Millisecond, Event: TextDelta{Text: "하세요"}},
			{Event: UsageReported{Usage: Usage{InputTokens: 500, CacheReadInputTokens: 2500, OutputTokens: 400}}},
			{Event: ResponseFinished{StopReason: StopReasonEndTurn}},
		}}
		gateway := New(fakeProvider, Config{})

		collected := collect(gateway.Stream(t.Context(), CompletionRequest{Model: testModel}))
		result := lastCompleted(t, collected)

		if collected.text != "안녕하세요" {
			t.Errorf("text = %q, want %q", collected.text, "안녕하세요")
		}
		if _, isThinking := collected.events[0].(ThinkingStarted); !isThinking {
			t.Errorf("first event is %T, want ThinkingStarted", collected.events[0])
		}
		if got := result.Timing.ResponseStartedAt.Sub(result.Timing.RequestStartedAt); got != 300*time.Millisecond {
			t.Errorf("time to response = %v, want 300ms", got)
		}
		if got := result.Timing.TimeToFirstText(); got != 2100*time.Millisecond {
			t.Errorf("time to first text = %v, want 2.1s", got)
		}
		if got := result.Timing.TotalDuration(); got != 4*time.Second {
			t.Errorf("total duration = %v, want 4s", got)
		}
		if result.StopReason != StopReasonEndTurn {
			t.Errorf("stop reason = %q, want end_turn", result.StopReason)
		}
		// 500*$4 + 2500*$0.20 + 400*$20 per million tokens.
		wantCostUSD := 0.0105
		if !result.CostKnown || math.Abs(result.CostUSD-wantCostUSD) > 1e-9 {
			t.Errorf("cost = %v (known=%t), want %v", result.CostUSD, result.CostKnown, wantCostUSD)
		}
	})
}

func TestStreamRecordsServedModelForCost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fakeProvider := &FakeProvider{Steps: []FakeStep{
			{Event: ResponseStarted{ServedModel: "claude-sonnet-5-5"}},
			{Event: UsageReported{Usage: Usage{InputTokens: 1_000_000}}},
		}}
		result := lastCompleted(t, collect(New(fakeProvider, Config{}).Stream(t.Context(), CompletionRequest{Model: testModel})))

		if result.ServedModel != "claude-sonnet-5-5" {
			t.Errorf("served model = %q, want claude-sonnet-5-5", result.ServedModel)
		}
		if result.CostUSD != 2.00 {
			t.Errorf("cost = %v, want the served model's price 2.00", result.CostUSD)
		}
	})
}

func TestStreamMarksUnknownModelCost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fakeProvider := &FakeProvider{Steps: []FakeStep{
			{Event: ResponseStarted{ServedModel: "some-unpriced-model"}},
			{Event: UsageReported{Usage: Usage{InputTokens: 100}}},
		}}
		result := lastCompleted(t, collect(New(fakeProvider, Config{}).Stream(t.Context(), CompletionRequest{})))

		if result.CostKnown {
			t.Errorf("cost known = true for an unpriced model")
		}
	})
}

func TestStreamStallsAfterTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fakeProvider := &FakeProvider{Steps: []FakeStep{
			{Delay: 300 * time.Millisecond, Event: ResponseStarted{ServedModel: testModel}},
			{Event: TextDelta{Text: "부분"}},
			{Delay: 45 * time.Second, Event: TextDelta{Text: "너무 늦음"}},
		}}
		gateway := New(fakeProvider, Config{StallTimeout: 30 * time.Second})

		collected := collect(gateway.Stream(t.Context(), CompletionRequest{Model: testModel}))
		streamError := asStreamError(t, collected.err)

		if streamError.Kind != ErrorKindStalled {
			t.Errorf("kind = %q, want stalled", streamError.Kind)
		}
		if !streamError.Interrupted {
			t.Error("interrupted = false, want true: text was already shown")
		}
		if streamError.Retryable() {
			t.Error("retryable = true, want false for an interrupted reply")
		}
		if collected.text != "부분" {
			t.Errorf("text = %q, want %q", collected.text, "부분")
		}
		if got := streamError.Partial.Timing.TotalDuration(); got != 30300*time.Millisecond {
			t.Errorf("gave up after %v, want 30.3s (last event + stall timeout)", got)
		}
	})
}

func TestStreamReportsCallerCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fakeProvider := &FakeProvider{Steps: []FakeStep{
			{Event: ResponseStarted{ServedModel: testModel}},
			{Delay: time.Second, Event: TextDelta{Text: "첫"}},
			{Delay: time.Second, Event: TextDelta{Text: "둘"}},
		}}
		requestContext, cancelRequest := context.WithCancel(t.Context())
		defer cancelRequest()

		var streamError error
		for event, err := range New(fakeProvider, Config{}).Stream(requestContext, CompletionRequest{Model: testModel}) {
			if err != nil {
				streamError = err
				continue
			}
			if _, isText := event.(TextDelta); isText {
				cancelRequest() // the user closed the page after the first word
			}
		}

		if got := asStreamError(t, streamError).Kind; got != ErrorKindCanceled {
			t.Errorf("kind = %q, want canceled", got)
		}
	})
}

func TestStreamKeepsRetryableProviderErrorBeforeText(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fakeProvider := &FakeProvider{Steps: []FakeStep{
			{Err: &ProviderError{Kind: ErrorKindRateLimited, StatusCode: 429, Err: errors.New("slow down")}},
		}}
		streamError := asStreamError(t, collect(New(fakeProvider, Config{}).Stream(t.Context(), CompletionRequest{})).err)

		if streamError.Kind != ErrorKindRateLimited {
			t.Errorf("kind = %q, want rate_limited", streamError.Kind)
		}
		if !streamError.Retryable() {
			t.Error("retryable = false, want true: nothing was shown yet")
		}
	})
}

func TestBreakingTheLoopStopsTheProvider(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fakeProvider := &FakeProvider{Steps: []FakeStep{
			{Event: TextDelta{Text: "하나"}},
			{Delay: time.Second, Event: TextDelta{Text: "둘"}},
			{Delay: time.Second, Event: TextDelta{Text: "셋"}},
		}}
		for range New(fakeProvider, Config{}).Stream(t.Context(), CompletionRequest{}) {
			break
		}

		if got := fakeProvider.DeliveredSteps(); got != 1 {
			t.Errorf("provider delivered %d steps after break, want 1", got)
		}
	})
}
