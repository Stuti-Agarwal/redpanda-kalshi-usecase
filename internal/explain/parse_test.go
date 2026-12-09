// Real-looking bad outputs: prose around JSON, code fences, braces inside strings, no JSON at all.
// Fails if the fallback parser breaks.
// Table-driven.

package explain

import "testing"

func TestParseJSON(t *testing.T) {
	type out struct {
		Kind string `json:"kind"`
	}
	good := map[string]string{
		"clean":             `{"kind":"news"}`,
		"whitespace":        "\n  {\"kind\":\"news\"}\n",
		"prose around":      `Sure! Here is the JSON you asked for: {"kind":"news"} Let me know if you need more.`,
		"code fence":        "```json\n{\"kind\":\"news\"}\n```",
		"brace in a string": `note {"kind":"news","query":"a } b { c \" d"} trailing }`,
		"two objects":       `{"kind":"news"} {"kind":"weather"}`,
	}
	for name, raw := range good {
		got, err := ParseJSON[out](raw)
		if err != nil || got.Kind != "news" {
			t.Errorf("%s: got %+v, %v", name, got, err)
		}
	}
	bad := map[string]string{
		"no json":     "I cannot help with that.",
		"unbalanced":  `{"kind":"news"`,
		"wrong shape": `{"kind": 7}`,
		"empty":       "",
	}
	for name, raw := range bad {
		if got, err := ParseJSON[out](raw); err == nil {
			t.Errorf("%s: accepted as %+v", name, got)
		}
	}
}
