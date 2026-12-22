package ai

// Model describes a selected model. Zero limits mean unknown.
type Model struct {
	ID             string
	Provider       string // Set a stable name for replay. OpenAI defaults to the endpoint host.
	ContextWindow  int
	MaxTokens      int
	SupportsImages bool
}

// Usage counts tokens reported by the provider. CacheRead is part of Input.
type Usage struct {
	Input     int `json:"input"`
	Output    int `json:"output"`
	CacheRead int `json:"cacheRead"`
	Total     int `json:"totalTokens"`
}
