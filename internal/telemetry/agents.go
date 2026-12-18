package telemetry

import analytics "github.com/infracost/analytics-go"

type AgentName string

const (
	AgentClaude  AgentName = "claude"
	AgentCodex   AgentName = "codex"
	AgentCopilot AgentName = "copilot"
	AgentOther   AgentName = "other"
)

var agentNames = []AgentName{AgentClaude, AgentCodex, AgentCopilot}

func AgentNameOf(source string) AgentName {
	for _, a := range agentNames {
		if string(a) == source {
			return a
		}
	}
	return AgentOther
}

// AgentUsage is the model calls Dram made through an agent, and the tokens
// the person's own sessions with it used.
type AgentUsage struct {
	ModelCalls       int
	EstimatedCalls   int
	InputTokens      int
	OutputTokens     int
	CachedTokens     int
	CacheWriteTokens int
	ChargedUSD       float64
	AgentTokens      int
}

// ByAgent is sent flat, each property named for its agent (claudeInputTokens).
type ByAgent map[AgentName]AgentUsage

func (b ByAgent) Add(a AgentName, u AgentUsage) {
	was := b[a]
	was.ModelCalls += u.ModelCalls
	was.EstimatedCalls += u.EstimatedCalls
	was.InputTokens += u.InputTokens
	was.OutputTokens += u.OutputTokens
	was.CachedTokens += u.CachedTokens
	was.CacheWriteTokens += u.CacheWriteTokens
	was.ChargedUSD += u.ChargedUSD
	was.AgentTokens += u.AgentTokens
	b[a] = was
}

// Fill sets p's properties for each agent. An agent with nothing to count is
// left out.
func (b ByAgent) Fill(p *analytics.DramRunCompletedProperties) {
	set := func(a AgentName, calls, estimated, input, output, cached, cacheWrite, agent **int, charged **float64) {
		u, ok := b[a]
		if !ok || u == (AgentUsage{}) {
			return
		}
		*calls, *estimated, *input, *output = &u.ModelCalls, &u.EstimatedCalls, &u.InputTokens, &u.OutputTokens
		*cached, *cacheWrite, *agent, *charged = &u.CachedTokens, &u.CacheWriteTokens, &u.AgentTokens, &u.ChargedUSD
	}
	set(AgentClaude, &p.ClaudeModelCalls, &p.ClaudeEstimatedCalls, &p.ClaudeInputTokens, &p.ClaudeOutputTokens, &p.ClaudeCachedTokens, &p.ClaudeCacheWriteTokens, &p.ClaudeAgentTokens, &p.ClaudeChargedUsd)
	set(AgentCodex, &p.CodexModelCalls, &p.CodexEstimatedCalls, &p.CodexInputTokens, &p.CodexOutputTokens, &p.CodexCachedTokens, &p.CodexCacheWriteTokens, &p.CodexAgentTokens, &p.CodexChargedUsd)
	set(AgentCopilot, &p.CopilotModelCalls, &p.CopilotEstimatedCalls, &p.CopilotInputTokens, &p.CopilotOutputTokens, &p.CopilotCachedTokens, &p.CopilotCacheWriteTokens, &p.CopilotAgentTokens, &p.CopilotChargedUsd)
	set(AgentOther, &p.OtherModelCalls, &p.OtherEstimatedCalls, &p.OtherInputTokens, &p.OtherOutputTokens, &p.OtherCachedTokens, &p.OtherCacheWriteTokens, &p.OtherAgentTokens, &p.OtherChargedUsd)
}
