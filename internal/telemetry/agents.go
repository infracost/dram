package telemetry

import (
	"encoding/json"
	"reflect"
	"strings"
)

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
	ModelCalls       int     `json:"ModelCalls"`
	EstimatedCalls   int     `json:"EstimatedCalls"`
	InputTokens      int64   `json:"InputTokens"`
	OutputTokens     int64   `json:"OutputTokens"`
	CachedTokens     int64   `json:"CachedTokens"`
	CacheWriteTokens int64   `json:"CacheWriteTokens"`
	ChargedUSD       float64 `json:"ChargedUsd"`
	AgentTokens      int64   `json:"AgentTokens"`
}

// ByAgent is sent flat, each property named for its agent
// (claudeInputTokens). An agent with nothing to count is left out.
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

func (b ByAgent) flatten(props map[string]any) {
	for a, u := range b {
		if u == (AgentUsage{}) {
			continue
		}
		v := reflect.ValueOf(u)
		for i := range v.NumField() {
			props[string(a)+strings.Split(v.Type().Field(i).Tag.Get("json"), ",")[0]] = v.Field(i).Interface()
		}
	}
}

// MarshalJSON flattens the per-agent numbers beside the totals.
func (e RunCompleted) MarshalJSON() ([]byte, error) {
	type plain RunCompleted
	b, err := json.Marshal(plain(e))
	if err != nil || len(e.Agents) == 0 {
		return b, err
	}
	props := map[string]any{}
	if err := json.Unmarshal(b, &props); err != nil {
		return nil, err
	}
	e.Agents.flatten(props)
	return json.Marshal(props)
}
