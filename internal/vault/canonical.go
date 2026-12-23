package vault

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// DecodeJSONObjectUseNumber decodes raw as a single JSON object while
// preserving numeric literals via json.Number and rejecting trailing tokens.
func DecodeJSONObjectUseNumber(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("unexpected trailing JSON token %v", trailing)
		}
		return nil, fmt.Errorf("unexpected trailing JSON content: %w", err)
	}
	return doc, nil
}

// CanonicalJSON renders v as deterministic compact JSON:
//   - all object keys are sorted lexicographically (including envelope and kdoc)
//   - no insignificant whitespace
//   - no HTML escaping
//   - numbers keep their JSON representation (precision-safe via json.Number)
//
// It is the single canonicalization used for content_hash and file_sha256.
func CanonicalJSON(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("vault: canonical marshal: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var normalized any
	if err := dec.Decode(&normalized); err != nil {
		return nil, fmt.Errorf("vault: canonical normalize: %w", err)
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(normalized); err != nil {
		return nil, fmt.Errorf("vault: canonical encode: %w", err)
	}
	out := buf.Bytes()
	if n := len(out); n > 0 && out[n-1] == '\n' {
		out = out[:n-1]
	}
	return out, nil
}

// SumSHA256Hex returns the lowercase hex SHA-256 of data.
func SumSHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ContentHash returns "sha256:<hex>" over canonical kdoc body JSON only.
// A nil kdoc (folder) hashes to the empty string.
func ContentHash(kdoc map[string]any) (string, error) {
	if kdoc == nil {
		return "", nil
	}
	canonical, err := CanonicalJSON(kdoc)
	if err != nil {
		return "", err
	}
	return "sha256:" + SumSHA256Hex(canonical), nil
}

// ObjectContentHash returns "sha256:<lowercase-hex>" for a content-addressed object ID.
func ObjectContentHash(objectID string) string {
	trimmed := strings.ToLower(strings.TrimSpace(objectID))
	if trimmed == "" {
		return ""
	}
	return "sha256:" + trimmed
}

// FileSHA256 returns lowercase hex SHA-256 over canonical whole-envelope JSON.
func FileSHA256(node *Node) (string, error) {
	if node == nil {
		return "", fmt.Errorf("vault: nil node")
	}
	canonical, err := CanonicalEnvelopeJSON(node)
	if err != nil {
		return "", err
	}
	return SumSHA256Hex(canonical), nil
}

// CanonicalEnvelopeJSON renders a node envelope as canonical JSON with all
// object keys sorted, including top-level envelope keys.
func CanonicalEnvelopeJSON(node *Node) ([]byte, error) {
	if node == nil {
		return nil, fmt.Errorf("vault: nil node")
	}
	return CanonicalJSON(node)
}
