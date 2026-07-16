package search

// Result is a single normalized search hit, uniform across providers.
type Result struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

// Response is the unified result set returned by any provider.
type Response struct {
	Query                string   `json:"query"`
	Provider             string   `json:"provider"`
	Results              []Result `json:"results"`
	RateLimitRemaining   *int     `json:"rateLimitRemaining,omitempty"`   // nil if header absent
	RateLimitResetHeader string   `json:"rateLimitResetHeader,omitempty"` // raw value of X-RateLimit-Reset or Retry-After
}
