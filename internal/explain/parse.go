// Tolerant JSON parsing for small models: strict decode first, then the first balanced {...} block.
// Brace matching respects strings and escapes.
// Generic over the target type.

package explain

import (
	"encoding/json"
	"errors"
	"strings"
)

// ParseJSON decodes raw into T. If raw is not pure JSON it tries the first
// {...} block, which handles prose and code fences around the object.
func ParseJSON[T any](raw string) (T, error) {
	var v T
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &v); err == nil {
		return v, nil
	}
	obj, ok := firstObject(raw)
	if !ok {
		return v, errors.New("no JSON object in the reply")
	}
	if err := json.Unmarshal([]byte(obj), &v); err != nil {
		var zero T
		return zero, errors.New("the JSON object does not match the schema: " + err.Error())
	}
	return v, nil
}

// firstObject returns the first balanced {...} in s, ignoring braces inside strings.
func firstObject(s string) (string, bool) {
	start := strings.IndexByte(s, '{')
	if start < 0 {
		return "", false
	}
	depth, inStr, esc := 0, false, false
	for i := start; i < len(s); i++ {
		c := s[i]
		switch {
		case esc:
			esc = false
		case inStr && c == '\\':
			esc = true
		case c == '"':
			inStr = !inStr
		case inStr:
		case c == '{':
			depth++
		case c == '}':
			if depth--; depth == 0 {
				return s[start : i+1], true
			}
		}
	}
	return "", false
}
