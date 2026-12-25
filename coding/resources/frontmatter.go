package resources

import (
	"errors"
	"os"
	"strings"

	"go.yaml.in/yaml/v4"
)

func readMarkdown(path string, meta any) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return parseFrontMatter(data, meta)
}

func parseFrontMatter(data []byte, meta any) (string, error) {
	text := strings.ReplaceAll(strings.TrimPrefix(string(data), "\ufeff"), "\r\n", "\n")
	first, rest, _ := strings.Cut(text, "\n")
	if strings.TrimSpace(first) != "---" {
		return text, nil
	}
	for tail := rest; tail != ""; {
		line, next, _ := strings.Cut(tail, "\n")
		if strings.TrimRight(line, " \t") == "---" {
			header := "---\n" + rest[:len(rest)-len(tail)]
			if err := yaml.Load([]byte(header), meta); err != nil {
				return "", err
			}
			return next, nil
		}
		tail = next
	}
	return "", errors.New("unterminated YAML header")
}
