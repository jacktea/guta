package mcp

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/jacktea/guta/internal/jsonutil"
	"github.com/jacktea/guta/internal/vault"
)

// --- argument helpers ---

func invalidArgs(msg string) error {
	return NewToolError("invalid_arguments", msg)
}

func requiredStringAllowEmpty(args map[string]any, key string) (string, error) {
	value, ok := args[key]
	if !ok || value == nil {
		return "", invalidArgs(fmt.Sprintf("%s is required", key))
	}
	s, ok := value.(string)
	if !ok {
		return "", invalidArgs(fmt.Sprintf("%s must be a string", key))
	}
	return s, nil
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

func optionalPageRange(args map[string]any) (*vault.PageRange, error) {
	value, ok := args["page_range"]
	if !ok || value == nil {
		return nil, nil
	}
	parsePair := func(a, b int64) (*vault.PageRange, error) {
		if a <= 0 || b <= 0 || b < a {
			return nil, invalidArgs("page_range must be a positive inclusive range with start <= end")
		}
		return &vault.PageRange{Start: int(a), End: int(b)}, nil
	}
	switch typed := value.(type) {
	case []any:
		if len(typed) != 2 {
			return nil, invalidArgs("page_range array must contain [start, end]")
		}
		a, okA := jsonutil.ToInt64(typed[0])
		b, okB := jsonutil.ToInt64(typed[1])
		if !okA || !okB {
			return nil, invalidArgs("page_range values must be integers")
		}
		return parsePair(a, b)
	case []int:
		if len(typed) != 2 {
			return nil, invalidArgs("page_range array must contain [start, end]")
		}
		return parsePair(int64(typed[0]), int64(typed[1]))
	case string:
		raw := strings.TrimSpace(typed)
		if raw == "" {
			return nil, invalidArgs("page_range must not be empty")
		}
		parts := strings.SplitN(raw, "-", 2)
		if len(parts) == 1 {
			parts = strings.SplitN(raw, ":", 2)
		}
		if len(parts) == 1 {
			n, err := strconv.Atoi(strings.TrimSpace(parts[0]))
			if err != nil {
				return nil, invalidArgs("page_range must be an integer or start-end range")
			}
			return parsePair(int64(n), int64(n))
		}
		a, errA := strconv.Atoi(strings.TrimSpace(parts[0]))
		b, errB := strconv.Atoi(strings.TrimSpace(parts[1]))
		if errA != nil || errB != nil {
			return nil, invalidArgs("page_range must be an integer or start-end range")
		}
		return parsePair(int64(a), int64(b))
	case map[string]any:
		aRaw, okA := typed["start"]
		bRaw, okB := typed["end"]
		if !okA || !okB {
			return nil, invalidArgs("page_range object requires start and end")
		}
		a, okA := jsonutil.ToInt64(aRaw)
		b, okB := jsonutil.ToInt64(bRaw)
		if !okA || !okB {
			return nil, invalidArgs("page_range start/end must be integers")
		}
		return parsePair(a, b)
	default:
		return nil, invalidArgs("page_range must be [start,end], \"start-end\", or {start,end}")
	}
}
