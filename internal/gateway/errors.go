package gateway

import (
	"errors"
	"fmt"
)

// ErrorKind classifies why a reply failed.
type ErrorKind string

const (
	ErrorKindCanceled            ErrorKind = "canceled"             // the caller gave up (e.g. the user closed the page)
	ErrorKindStalled             ErrorKind = "stalled"              // the provider sent nothing for too long
	ErrorKindRateLimited         ErrorKind = "rate_limited"         // too many requests
	ErrorKindProviderUnavailable ErrorKind = "provider_unavailable" // provider overloaded or failing (5xx)
	ErrorKindConnection          ErrorKind = "connection"           // network failure
	ErrorKindInvalidRequest      ErrorKind = "invalid_request"      // the request itself is wrong
	ErrorKindAccount             ErrorKind = "account"              // authentication, permission, or billing
	ErrorKindUnknown             ErrorKind = "unknown"
)

// Retryable reports whether sending the same request again may succeed.
func (kind ErrorKind) Retryable() bool {
	switch kind {
	case ErrorKindStalled, ErrorKindRateLimited, ErrorKindProviderUnavailable, ErrorKindConnection:
		return true
	default:
		return false
	}
}

// ErrStalled is the cancellation cause used when the stall timeout fires.
var ErrStalled = errors.New("provider stream stalled")

// ProviderError is returned by providers for failures they can classify.
type ProviderError struct {
	Kind       ErrorKind
	StatusCode int // HTTP status, 0 if none
	Err        error
}

func (providerError *ProviderError) Error() string {
	return fmt.Sprintf("provider error (%s, status %d): %v", providerError.Kind, providerError.StatusCode, providerError.Err)
}

func (providerError *ProviderError) Unwrap() error { return providerError.Err }

// StreamError is the error the gateway yields when a reply fails.
type StreamError struct {
	Kind ErrorKind
	// Interrupted is true when some text had already been shown to the user.
	// Such a reply must not be retried silently: the user would see the
	// beginning twice or a different answer.
	Interrupted bool
	// Partial holds what was measured before the failure.
	Partial CompletionResult
	Err     error
}

// Retryable reports whether the caller may send the request again.
// An interrupted reply is never retryable.
func (streamError *StreamError) Retryable() bool {
	return !streamError.Interrupted && streamError.Kind.Retryable()
}

func (streamError *StreamError) Error() string {
	return fmt.Sprintf("completion failed (%s, interrupted=%t): %v", streamError.Kind, streamError.Interrupted, streamError.Err)
}

func (streamError *StreamError) Unwrap() error { return streamError.Err }
