package ai

import (
	"cmp"
	"fmt"
	"net/url"
	"os"
	"strings"
)

const defaultBaseURL = "https://api.openai.com/v1"

type OpenAIConfig struct {
	APIKey  string
	BaseURL string
}

func OpenAIConfigFromEnv() (OpenAIConfig, error) {
	return configFromEnv("OPENAI", defaultBaseURL)
}

func DeepSeekConfigFromEnv() (OpenAIConfig, error) {
	return configFromEnv("DEEPSEEK", "https://api.deepseek.com")
}

func configFromEnv(prefix, endpoint string) (OpenAIConfig, error) {
	key := strings.TrimSpace(os.Getenv(prefix + "_API_KEY"))
	if key == "" {
		return OpenAIConfig{}, fmt.Errorf("%s_API_KEY is required", prefix)
	}
	base := baseURL(os.Getenv(prefix+"_BASE_URL"), endpoint)
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return OpenAIConfig{}, fmt.Errorf("invalid %s_BASE_URL", prefix)
	}
	return OpenAIConfig{APIKey: key, BaseURL: base}, nil
}

func baseURL(value, fallback string) string {
	return strings.TrimRight(cmp.Or(strings.TrimSpace(value), fallback), "/")
}
