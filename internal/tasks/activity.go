package tasks

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

var (
	commandBreak = regexp.MustCompile(`&&|\|\||[;|\n]`)
	commandLead  = regexp.MustCompile(`^(?:\w+=\S*\s+)*(?:(?:time|env|timeout\s+\S+|uv run|poetry run|pipenv run|bundle exec|npx|bunx)\s+)*`)
	testRunner   = regexp.MustCompile(`^(?:go test|pytest|py\.test|python3? -m pytest|(?:npm|yarn|pnpm|bun)(?: run)? test(?::\S+)?|jest|vitest|cargo test|(?:\./)?mvnw?\b.*\btest|(?:\./)?gradlew?\b.*\btest|dotnet test|rspec|phpunit|(?:vendor/)?bin/(?:rspec|phpunit)|make(?: -\S+)* test|tox|ctest|mix test)\b`)
	applyPatch   = regexp.MustCompile(`^apply_patch\b`)
)

// editTools are the agents' file-editing tools: Claude Code's, Codex's
// apply_patch and Copilot CLI's.
var editTools = []string{"Edit", "MultiEdit", "Write", "NotebookEdit", "apply_patch", "edit", "create"}

// toolActivity counts the file edits and test runs among the calls a tool
// result records. Calls without a recorded result are not counted.
func toolActivity(text string) (edits, tests int) {
	for _, seg := range ToolSegments(text) {
		edit, test := classifyCall(seg.Call)
		if edit {
			edits++
		}
		if test {
			tests++
		}
	}
	return edits, tests
}

// classifyCall reads a recorded call, a tool name and its JSON arguments, as
// a file edit, a test run or neither.
func classifyCall(call string) (edit, test bool) {
	name, args, _ := strings.Cut(strings.TrimSpace(call), " ")
	switch {
	case slices.Contains(editTools, name):
		return true, false
	case name == "str_replace_editor":
		var v struct {
			Command string `json:"command"`
		}
		return json.Unmarshal([]byte(args), &v) == nil && v.Command != "view", false
	case !shellTools[strings.ToLower(name)]:
		return false, false
	}
	segments := commandBreak.Split(shellCommand(args), -1)
	for _, s := range segments {
		if applyPatch.MatchString(strings.TrimLeft(s, "( \t")) {
			return true, false
		}
	}
	for _, s := range segments {
		s = strings.TrimLeft(s, "( \t")
		if testRunner.MatchString(s[len(commandLead.FindString(s)):]) {
			return false, true
		}
	}
	return false, false
}

// shellCommand is the command line in a shell call's arguments: a string, or
// an argv whose shell -c script is taken as the line. Arguments that are not
// JSON, such as truncated ones, are read as the line.
func shellCommand(args string) string {
	var v struct {
		Command json.RawMessage `json:"command"`
		Cmd     json.RawMessage `json:"cmd"`
	}
	if json.Unmarshal([]byte(args), &v) != nil {
		return args
	}
	raw := v.Command
	if len(raw) == 0 {
		raw = v.Cmd
	}
	var line string
	if json.Unmarshal(raw, &line) == nil {
		return line
	}
	var argv []string
	if json.Unmarshal(raw, &argv) != nil {
		return ""
	}
	if n := len(argv); n >= 3 && strings.HasPrefix(argv[n-2], "-") && strings.Contains(argv[n-2], "c") {
		return argv[n-1]
	}
	return strings.Join(argv, " ")
}
