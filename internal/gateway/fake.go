package gateway

import (
	"context"
	"iter"
	"sync/atomic"
	"time"
)

// FakeStep is one step of a scripted reply: wait Delay, then deliver Event,
// or fail with Err if it is set.
type FakeStep struct {
	Delay time.Duration
	Event ProviderEvent
	Err   error
}

// FakeProvider replays the same script on every call. It needs no network
// or API key, and under testing/synctest its delays take no real time.
type FakeProvider struct {
	Steps []FakeStep

	deliveredSteps atomic.Int64
}

// DeliveredSteps reports how many steps were delivered in total, so tests
// can check that the stream stopped when the consumer stopped.
func (fakeProvider *FakeProvider) DeliveredSteps() int64 {
	return fakeProvider.deliveredSteps.Load()
}

// Stream implements Provider.
func (fakeProvider *FakeProvider) Stream(ctx context.Context, _ CompletionRequest) iter.Seq2[ProviderEvent, error] {
	return func(yield func(ProviderEvent, error) bool) {
		for _, step := range fakeProvider.Steps {
			if step.Delay > 0 {
				delayTimer := time.NewTimer(step.Delay)
				select {
				case <-ctx.Done():
					delayTimer.Stop()
					yield(nil, ctx.Err())
					return
				case <-delayTimer.C:
				}
			}
			fakeProvider.deliveredSteps.Add(1)
			if step.Err != nil {
				yield(nil, step.Err)
				return
			}
			if !yield(step.Event, nil) {
				return
			}
		}
	}
}
