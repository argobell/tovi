package ai

type Model struct {
	ID             string
	Provider       string
	ContextWindow  int
	MaxTokens      int
	SupportsImages bool
}

type Usage struct {
	Input     int `json:"input"`
	Output    int `json:"output"`
	CacheRead int `json:"cacheRead"`
	Total     int `json:"totalTokens"`
}
