package ai

import (
	"errors"
	"os"
	"strings"
)

const defaultBaseURL = "https://api.openai.com/v1"

type OpenAIConfig struct {
	APIKey  string
	BaseURL string
}

func OpenAIConfigFromEnv() (OpenAIConfig, error) {
	key := strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
	if key == "" {
		return OpenAIConfig{}, errors.New("OPENAI_API_KEY is required")
	}
	return OpenAIConfig{APIKey: key, BaseURL: baseURL(os.Getenv("OPENAI_BASE_URL"))}, nil
}

func baseURL(value string) string {
	if strings.TrimSpace(value) == "" {
		return defaultBaseURL
	}
	return strings.TrimRight(strings.TrimSpace(value), "/")
}
