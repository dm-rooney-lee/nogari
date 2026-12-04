package gateway

import (
	"context"
	"errors"
	"iter"
	"net/http"
	"sync/atomic"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// AnthropicConfig configures an AnthropicProvider.
type AnthropicConfig struct {
	// RefusalFallbackEnabled lets Anthropic re-answer a refused request with
	// another model inside the same call. It can also be changed at runtime
	// with SetRefusalFallbackEnabled.
	RefusalFallbackEnabled bool
	// ClientOptions are passed to the SDK client (API key, base URL, retries).
	// With none, the SDK reads ANTHROPIC_API_KEY or the `ant auth login`
	// profile, and retries failed requests twice before streaming starts.
	ClientOptions []option.RequestOption
}

// AnthropicProvider streams replies from the Claude API.
type AnthropicProvider struct {
	client                 anthropic.Client
	refusalFallbackEnabled atomic.Bool
}

// NewAnthropicProvider returns a provider for the Claude API.
func NewAnthropicProvider(config AnthropicConfig) *AnthropicProvider {
	provider := &AnthropicProvider{client: anthropic.NewClient(config.ClientOptions...)}
	provider.refusalFallbackEnabled.Store(config.RefusalFallbackEnabled)
	return provider
}

// SetRefusalFallbackEnabled turns refusal fallback on or off for requests
// started after the call. It is safe to call while streams are running.
func (provider *AnthropicProvider) SetRefusalFallbackEnabled(enabled bool) {
	provider.refusalFallbackEnabled.Store(enabled)
}

// RefusalFallbackEnabled reports the current refusal fallback setting.
func (provider *AnthropicProvider) RefusalFallbackEnabled() bool {
	return provider.refusalFallbackEnabled.Load()
}

// Stream implements Provider.
func (provider *AnthropicProvider) Stream(ctx context.Context, request CompletionRequest) iter.Seq2[ProviderEvent, error] {
	return func(yield func(ProviderEvent, error) bool) {
		stream := provider.client.Beta.Messages.NewStreaming(ctx, provider.buildParams(request))
		defer stream.Close()

		var cumulativeUsage Usage
		for stream.Next() {
			event := stream.Current()
			switch event.Type {
			case "message_start":
				cumulativeUsage = mergeUsage(cumulativeUsage, Usage{
					InputTokens:              event.Message.Usage.InputTokens,
					OutputTokens:             event.Message.Usage.OutputTokens,
					CacheReadInputTokens:     event.Message.Usage.CacheReadInputTokens,
					CacheCreationInputTokens: event.Message.Usage.CacheCreationInputTokens,
				})
				if !yield(ResponseStarted{ServedModel: string(event.Message.Model)}, nil) {
					return
				}
				if !yield(UsageReported{Usage: cumulativeUsage}, nil) {
					return
				}
			case "content_block_start":
				switch event.ContentBlock.Type {
				case "thinking", "redacted_thinking":
					if !yield(ThinkingStarted{}, nil) {
						return
					}
				}
			case "content_block_delta":
				if event.Delta.Type == "text_delta" && event.Delta.Text != "" {
					if !yield(TextDelta{Text: event.Delta.Text}, nil) {
						return
					}
				}
			case "message_delta":
				cumulativeUsage = mergeUsage(cumulativeUsage, Usage{
					InputTokens:              event.Usage.InputTokens,
					OutputTokens:             event.Usage.OutputTokens,
					CacheReadInputTokens:     event.Usage.CacheReadInputTokens,
					CacheCreationInputTokens: event.Usage.CacheCreationInputTokens,
				})
				if !yield(UsageReported{Usage: cumulativeUsage}, nil) {
					return
				}
				if event.Delta.StopReason != "" {
					if !yield(ResponseFinished{StopReason: StopReason(event.Delta.StopReason)}, nil) {
						return
					}
				}
			}
		}
		if streamError := stream.Err(); streamError != nil {
			yield(nil, classifyAnthropicError(streamError))
		}
	}
}

func (provider *AnthropicProvider) buildParams(request CompletionRequest) anthropic.BetaMessageNewParams {
	params := anthropic.BetaMessageNewParams{
		Model:     request.Model,
		MaxTokens: int64(request.MaxOutputTokens),
		Messages:  make([]anthropic.BetaMessageParam, 0, len(request.Messages)),
		// Caches the conversation up to the latest message, so the next turn
		// only pays full price for the new message.
		CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
	}
	if request.SystemPrompt != "" {
		params.System = []anthropic.BetaTextBlockParam{{
			Text:         request.SystemPrompt,
			CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
		}}
	}
	for _, message := range request.Messages {
		textBlock := anthropic.NewBetaTextBlock(message.Text)
		switch message.Role {
		case RoleAssistant:
			params.Messages = append(params.Messages, anthropic.BetaMessageParam{
				OfAssistant: &anthropic.BetaAssistantMessageParam{
					Content: []anthropic.BetaContentBlockParamUnion{textBlock},
				},
			})
		default:
			params.Messages = append(params.Messages, anthropic.NewBetaUserMessage(textBlock))
		}
	}
	if request.Effort != EffortDefault {
		params.OutputConfig = anthropic.BetaOutputConfigParam{
			Effort: anthropic.BetaOutputConfigEffort(request.Effort),
		}
	}
	if provider.refusalFallbackEnabled.Load() {
		params.Betas = append(params.Betas, anthropic.AnthropicBetaServerSideFallback2026_07_01)
		params.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
	}
	return params
}

// mergeUsage keeps the latest non-zero value of each counter. Stream events
// report cumulative counts, but some fields are only present in one event.
func mergeUsage(current, update Usage) Usage {
	if update.InputTokens != 0 {
		current.InputTokens = update.InputTokens
	}
	if update.OutputTokens != 0 {
		current.OutputTokens = update.OutputTokens
	}
	if update.CacheReadInputTokens != 0 {
		current.CacheReadInputTokens = update.CacheReadInputTokens
	}
	if update.CacheCreationInputTokens != 0 {
		current.CacheCreationInputTokens = update.CacheCreationInputTokens
	}
	return current
}

// classifyAnthropicError maps SDK errors to ErrorKinds. Context errors are
// returned unchanged so the gateway can tell cancellation from a stall.
func classifyAnthropicError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var apiError *anthropic.Error
	if !errors.As(err, &apiError) {
		return &ProviderError{Kind: ErrorKindConnection, Err: err}
	}
	return &ProviderError{
		Kind:       anthropicErrorKind(string(apiError.Type()), apiError.StatusCode),
		StatusCode: apiError.StatusCode,
		Err:        err,
	}
}

func anthropicErrorKind(errorType string, statusCode int) ErrorKind {
	switch errorType {
	case "rate_limit_error":
		return ErrorKindRateLimited
	case "overloaded_error", "api_error":
		return ErrorKindProviderUnavailable
	case "authentication_error", "permission_error", "billing_error":
		return ErrorKindAccount
	case "invalid_request_error", "not_found_error", "request_too_large":
		return ErrorKindInvalidRequest
	}
	switch {
	case statusCode == http.StatusTooManyRequests:
		return ErrorKindRateLimited
	case statusCode >= http.StatusInternalServerError:
		return ErrorKindProviderUnavailable
	case statusCode == http.StatusUnauthorized, statusCode == http.StatusForbidden, statusCode == http.StatusPaymentRequired:
		return ErrorKindAccount
	case statusCode >= http.StatusBadRequest:
		return ErrorKindInvalidRequest
	}
	return ErrorKindUnknown
}
