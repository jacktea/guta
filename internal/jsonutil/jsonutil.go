// Package jsonutil holds small JSON/value helpers shared by the app, agent and
// MCP packages so numeric coercion and map cloning have one implementation.
package jsonutil

import (
	"encoding/json"
)

// ToInt64 converts common JSON-decoded numeric representations to int64 while
// rejecting non-integral floats and unsupported types.
func ToInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int32:
		return int64(n), true
	case int64:
		return n, true
	case float64:
		if n != float64(int64(n)) {
			return 0, false
		}
		return int64(n), true
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	default:
		return 0, false
	}
}

// ToInt64OrZero is ToInt64 with a zero fallback for optional payload fields.
func ToInt64OrZero(v any) int64 {
	n, _ := ToInt64(v)
	return n
}

// CloneMap deep-copies a JSON-compatible map through encoding/json. On encode or
// decode failure it returns the input map unchanged.
func CloneMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return in
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return in
	}
	return out
}
