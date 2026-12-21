package mcp

import (
	"fmt"
	"strings"

	"github.com/jacktea/gota/internal/jsonutil"
)

// --- argument helpers ---

func invalidArgs(msg string) error {
	return NewToolError("invalid_arguments", msg)
}

func requiredString(args map[string]any, key string) (string, error) {
	value, ok := args[key]
	if !ok || value == nil {
		return "", invalidArgs(fmt.Sprintf("%s is required", key))
	}
	s, ok := value.(string)
	if !ok {
		return "", invalidArgs(fmt.Sprintf("%s must be a string", key))
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", invalidArgs(fmt.Sprintf("%s must not be empty", key))
	}
	return s, nil
}

func optionalString(args map[string]any, key string) (string, bool, error) {
	value, ok := args[key]
	if !ok || value == nil {
		return "", false, nil
	}
	s, ok := value.(string)
	if !ok {
		return "", true, invalidArgs(fmt.Sprintf("%s must be a string", key))
	}
	return s, true, nil
}

func optionalBool(args map[string]any, key string, def bool) (bool, error) {
	value, ok := args[key]
	if !ok || value == nil {
		return def, nil
	}
	b, ok := value.(bool)
	if !ok {
		return false, invalidArgs(fmt.Sprintf("%s must be a boolean", key))
	}
	return b, nil
}

func optionalInt64(args map[string]any, key string) (int64, bool, error) {
	value, ok := args[key]
	if !ok || value == nil {
		return 0, false, nil
	}
	n, ok := jsonutil.ToInt64(value)
	if !ok {
		return 0, true, invalidArgs(fmt.Sprintf("%s must be an integer", key))
	}
	return n, true, nil
}

func requiredInt64(args map[string]any, key string) (int64, error) {
	value, ok := args[key]
	if !ok || value == nil {
		return 0, invalidArgs(fmt.Sprintf("%s is required", key))
	}
	n, ok := jsonutil.ToInt64(value)
	if !ok {
		return 0, invalidArgs(fmt.Sprintf("%s must be an integer", key))
	}
	return n, nil
}

func optionalStringSlice(args map[string]any, key string) ([]string, bool, error) {
	value, ok := args[key]
	if !ok || value == nil {
		return nil, false, nil
	}
	switch typed := value.(type) {
	case []string:
		return append([]string{}, typed...), true, nil
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			s, ok := item.(string)
			if !ok {
				return nil, true, invalidArgs(fmt.Sprintf("%s must be an array of strings", key))
			}
			out = append(out, s)
		}
		return out, true, nil
	default:
		return nil, true, invalidArgs(fmt.Sprintf("%s must be an array of strings", key))
	}
}

func parseParentID(args map[string]any) (bool, *string, error) {
	value, ok := args["parent_id"]
	if !ok {
		return false, nil, nil
	}
	if value == nil {
		return true, nil, nil
	}
	s, ok := value.(string)
	if !ok {
		return true, nil, invalidArgs("parent_id must be a string or null")
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return true, nil, nil
	}
	return true, &s, nil
}
