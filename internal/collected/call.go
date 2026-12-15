package collected

// CallTokens is one model call's token use as its agent reported it. Input
// includes cache reads and writes. Known is false when the agent did not
// report usage, and the counts are then zero.
type CallTokens struct {
	CacheWrite  int64 `json:"cache_write"`
	CachedInput int64 `json:"cached_input"`
	Input       int64 `json:"input"`
	Known       bool  `json:"known"`
	Output      int64 `json:"output"`
}
