package resources

import "testing"

func TestParseFrontMatter(t *testing.T) {
	for _, tc := range []struct {
		input, description, body string
		invalid                  bool
	}{
		{"plain\r\n---\r\ntext", "", "plain\n---\ntext", false},
		{"\ufeff---\r\ndescription: ✓€\r\n---\r\nbody\r\n", "✓€", "body\n", false},
		{"---\n---", "", "", false},
		{"---\n# comment only\n---\nbody", "", "body", false},
		{"---\ndescription: |\n  ---\n---\nrest", "---\n", "rest", false},
		{"---\ndescription: [\n---\nbody", "", "", true},
		{"---\ndescription: missing end", "", "", true},
	} {
		var meta struct{ Description string }
		body, err := parseFrontMatter([]byte(tc.input), &meta)
		if (err != nil) != tc.invalid || body != tc.body || meta.Description != tc.description {
			t.Errorf("%q: got %q, %q, %v", tc.input, meta.Description, body, err)
		}
	}
}
