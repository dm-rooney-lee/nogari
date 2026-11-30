// Package engine is the character runtime: persona, conversation history,
// and the context assembly sent to the gateway on every turn.
//
// Stage 0 sends the full history as-is. Memory layers and token budgeting
// come later and are measured against this baseline.
package engine
