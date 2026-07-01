package tool

import (
	"encoding/json"
	"strings"
)

// parseArg1 attempts to JSON-unmarshal the tool input and extract the
// first string argument. Supports both {"input": "..."} and {"__arg1": "..."} formats.
// If the input is not valid JSON, it returns the raw input as-is (backward compat).
func parseArg1(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return raw
	}
	// If it doesn't look like JSON, return as-is
	firstChar := raw[0]
	if firstChar != '{' {
		return raw
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		// JSON parse failed — return raw input (not JSON-wrapped)
		return raw
	}
	// Try common key names
	for _, key := range []string{"input", "__arg1", "arg1", "command", "path", "code", "query"} {
		if v, ok := m[key]; ok && v != "" {
			return v
		}
	}
	// If we got a JSON object but no known keys, return raw
	return raw
}

// parseArg2 is like parseArg1 but splits the result by the first "\n"
// to extract two parts (used by tools that expect "part1\npart2" format).
func parseArg2(raw string) (string, string) {
	cleaned := parseArg1(raw)
	parts := strings.SplitN(cleaned, "\n", 2)
	if len(parts) < 2 {
		return cleaned, ""
	}
	return parts[0], parts[1]
}
