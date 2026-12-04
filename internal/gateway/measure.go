package gateway

import (
	"context"
	"errors"
	"iter"
	"time"
)

// DefaultStallTimeout is how long the gateway waits without any provider
// event before giving up. Reasoning can take several seconds with nothing
// visible, so this is generous.
const DefaultStallTimeout = 30 * time.Second

// Config configures a Gateway. Zero values fall back to defaults.
type Config struct {
	Prices       PriceTable
	StallTimeout time.Duration
}

// Gateway wraps a Provider and measures every reply the same way,
// whichever provider produced it.
type Gateway struct {
	provider     Provider
	prices       PriceTable
	stallTimeout time.Duration
}

// New returns a Gateway that measures replies from provider.
func New(provider Provider, config Config) *Gateway {
	if config.Prices == nil {
		config.Prices = DefaultPrices
	}
	if config.StallTimeout <= 0 {
		config.StallTimeout = DefaultStallTimeout
	}
	return &Gateway{
		provider:     provider,
		prices:       config.Prices,
		stallTimeout: config.StallTimeout,
	}
}

// Stream requests one reply and yields ThinkingStarted (at most once),
// TextDelta events, and finally Completed. On failure it yields a single
// *StreamError instead of Completed.
//
// Breaking out of the loop stops the provider stream immediately.
func (gateway *Gateway) Stream(ctx context.Context, request CompletionRequest) iter.Seq2[StreamEvent, error] {
	return func(yield func(StreamEvent, error) bool) {
		streamContext, cancelStream := context.WithCancelCause(ctx)
		defer cancelStream(nil)

		stallTimer := time.AfterFunc(gateway.stallTimeout, func() { cancelStream(ErrStalled) })
		defer stallTimer.Stop()

		result := CompletionResult{
			ServedModel: request.Model,
			Timing:      Timing{RequestStartedAt: time.Now()},
		}
		textWasShown := false

		for providerEvent, providerError := range gateway.provider.Stream(streamContext, request) {
			stallTimer.Reset(gateway.stallTimeout)
			receivedAt := time.Now()

			if providerError != nil {
				result.Timing.FinishedAt = receivedAt
				gateway.fillCost(&result)
				yield(nil, &StreamError{
					Kind:        classifyStreamFailure(ctx, streamContext, providerError),
					Interrupted: textWasShown,
					Partial:     result,
					Err:         providerError,
				})
				return
			}

			switch event := providerEvent.(type) {
			case ResponseStarted:
				if result.Timing.ResponseStartedAt.IsZero() {
					result.Timing.ResponseStartedAt = receivedAt
				}
				if event.ServedModel != "" {
					result.ServedModel = event.ServedModel
				}
			case ThinkingStarted:
				if result.Timing.FirstThinkingAt.IsZero() {
					result.Timing.FirstThinkingAt = receivedAt
					if !yield(event, nil) {
						return
					}
				}
			case TextDelta:
				if result.Timing.FirstTextAt.IsZero() {
					result.Timing.FirstTextAt = receivedAt
				}
				textWasShown = true
				if !yield(event, nil) {
					return
				}
			case UsageReported:
				result.Usage = event.Usage
			case ResponseFinished:
				result.StopReason = event.StopReason
			}
		}

		result.Timing.FinishedAt = time.Now()
		gateway.fillCost(&result)
		yield(Completed{Result: result}, nil)
	}
}

func (gateway *Gateway) fillCost(result *CompletionResult) {
	result.CostUSD, result.CostKnown = gateway.prices.Cost(result.ServedModel, result.Usage)
}

// classifyStreamFailure decides the ErrorKind. Cancellation is checked
// first because a canceled context also makes the provider fail.
func classifyStreamFailure(callerContext, streamContext context.Context, providerError error) ErrorKind {
	if errors.Is(context.Cause(streamContext), ErrStalled) {
		return ErrorKindStalled
	}
	if callerContext.Err() != nil {
		return ErrorKindCanceled
	}
	var classified *ProviderError
	if errors.As(providerError, &classified) {
		return classified.Kind
	}
	return ErrorKindUnknown
}
