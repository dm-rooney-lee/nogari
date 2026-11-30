// Package gateway abstracts LLM providers behind a single streaming interface.
//
// Stage 0 ships one real provider (Anthropic) and one fake provider for
// deterministic tests. Multi-provider routing and failover come later.
package gateway
