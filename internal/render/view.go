package render

// This file is the wording every renderer shares: how a name reads and how a
// long line is cut.

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/infracost/dram/internal/config"
)

// WorkspaceFilter says that only the sessions under dir were read, which
// --workspace chose.
func WorkspaceFilter(dir string) string {
	return "Only sessions under " + dir + " are reviewed"
}

// Short cuts s on a word to at most n characters, ending with an ellipsis.
func Short(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if ansi.StringWidth(s) <= n {
		return s
	}
	cut := ansi.Truncate(s, n-1, "")
	if i := strings.LastIndexByte(cut, ' '); i > len(cut)/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:") + "…"
}

// productNames name the sources and agents, which share names today.
var productNames = map[string]string{config.Claude: "Claude Code", config.Codex: "Codex", config.Copilot: "Copilot"}

// AgentName is an agent's product name.
func AgentName(agent string) string { return productName(agent) }

// SourceName is a history source's product name.
func SourceName(source string) string { return productName(source) }

func productName(name string) string {
	if product, ok := productNames[name]; ok {
		return product
	}
	return name
}
