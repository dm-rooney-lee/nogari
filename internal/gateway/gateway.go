package gateway

import (
	"context"
	"iter"
	"time"
)

// Role is who wrote a message in the conversation.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// Message is one turn of the conversation, as plain text.
type Message struct {
	Role Role
	Text string
}

// Effort controls how much the model reasons before answering.
// The empty value means "use the provider's default".
type Effort string

const (
	EffortDefault Effort = ""
	EffortLow     Effort = "low"
	EffortMedium  Effort = "medium"
	EffortHigh    Effort = "high"
	EffortXHigh   Effort = "xhigh"
	EffortMax     Effort = "max"
)

// CompletionRequest is a provider-neutral request for one model reply.
type CompletionRequest struct {
	// SystemPrompt is the stable prefix of the conversation (the character
	// definition). It must not change between turns, so providers may cache it.
	SystemPrompt string
	Messages     []Message

	Model           string
	MaxOutputTokens int
	Effort          Effort
}

// StopReason says why the model stopped generating.
type StopReason string

const (
	StopReasonEndTurn   StopReason = "end_turn"
	StopReasonMaxTokens StopReason = "max_tokens"
	StopReasonRefusal   StopReason = "refusal"
)

// Usage is the token count of one reply. InputTokens excludes tokens that
// were read from or written to the prompt cache.
type Usage struct {
	InputTokens              int64
	OutputTokens             int64 // includes reasoning tokens
	CacheReadInputTokens     int64
	CacheCreationInputTokens int64
}

// Timing records when each stage of one reply happened. A zero time means
// the stage never happened (for example, no text before an error).
type Timing struct {
	RequestStartedAt  time.Time
	ResponseStartedAt time.Time // provider accepted the request and began streaming
	FirstThinkingAt   time.Time // model started reasoning (invisible to the user)
	FirstTextAt       time.Time // first visible character
	FinishedAt        time.Time
}

// TimeToFirstText is how long the user waited before seeing the first
// character. It is the main latency metric. Zero if no text arrived.
func (timing Timing) TimeToFirstText() time.Duration {
	if timing.FirstTextAt.IsZero() {
		return 0
	}
	return timing.FirstTextAt.Sub(timing.RequestStartedAt)
}

// TotalDuration is the time from request to the end of the reply (or to
// the failure). Zero if the reply never finished.
func (timing Timing) TotalDuration() time.Duration {
	if timing.FinishedAt.IsZero() {
		return 0
	}
	return timing.FinishedAt.Sub(timing.RequestStartedAt)
}

// CompletionResult is everything measured about one reply.
type CompletionResult struct {
	// ServedModel is the model that actually answered. It can differ from the
	// requested model when the provider falls back after a refusal.
	ServedModel string
	StopReason  StopReason
	Usage       Usage
	Timing      Timing

	CostUSD float64
	// CostKnown is false when the served model is missing from the price table.
	CostKnown bool
}

// StreamEvent is what the gateway yields to its caller:
// TextDelta, ThinkingStarted, or Completed.
type StreamEvent interface{ isStreamEvent() }

// ProviderEvent is what a provider yields to the gateway: ResponseStarted,
// ThinkingStarted, TextDelta, UsageReported, or ResponseFinished.
type ProviderEvent interface{ isProviderEvent() }

// TextDelta is a piece of visible reply text.
type TextDelta struct{ Text string }

// ThinkingStarted signals that the model began reasoning. The reasoning
// itself is not shown, so the UI can display a "thinking" indicator.
type ThinkingStarted struct{}

// Completed is the last event of a successful reply.
type Completed struct{ Result CompletionResult }

// ResponseStarted signals that the provider began streaming.
type ResponseStarted struct{ ServedModel string }

// UsageReported carries the latest cumulative token usage.
type UsageReported struct{ Usage Usage }

// ResponseFinished carries the reason the model stopped.
type ResponseFinished struct{ StopReason StopReason }

func (TextDelta) isStreamEvent()       {}
func (ThinkingStarted) isStreamEvent() {}
func (Completed) isStreamEvent()       {}

func (TextDelta) isProviderEvent()        {}
func (ThinkingStarted) isProviderEvent()  {}
func (ResponseStarted) isProviderEvent()  {}
func (UsageReported) isProviderEvent()    {}
func (ResponseFinished) isProviderEvent() {}

// Provider calls one LLM provider and translates its stream into
// ProviderEvents. It does no measurement; the Gateway does that.
//
// The returned sequence stops as soon as the consumer stops iterating, and
// yields at most one error, as its last element.
type Provider interface {
	Stream(ctx context.Context, request CompletionRequest) iter.Seq2[ProviderEvent, error]
}
