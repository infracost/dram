package tasks

import (
	"testing"

	"github.com/infracost/dram/internal/collected"
)

func TestClassifyCall(t *testing.T) {
	for _, tc := range []struct {
		call       string
		edit, test bool
	}{
		{`Edit {"file_path": "/r/a.go", "old_string": "a", "new_string": "b"}`, true, false},
		{`MultiEdit {"file_path": "/r/a.go", "edits": []}`, true, false},
		{`Write {"file_path": "/r/b.go", "content": "package b"}`, true, false},
		{`NotebookEdit {"notebook_path": "/r/n.ipynb"}`, true, false},
		{"apply_patch *** Begin Patch\n*** Update File: a.go", true, false},
		{`shell {"command": ["apply_patch", "*** Begin Patch\n go test ./...\n*** End Patch"]}`, true, false},
		{`shell {"command": ["bash", "-lc", "apply_patch <<'EOF'\n*** Begin Patch"]}`, true, false},
		{`edit {"path": "/r/a.go", "old_str": "a", "new_str": "b"}`, true, false},
		{`create {"path": "/r/c.go", "file_text": "package c"}`, true, false},
		{`str_replace_editor {"command": "str_replace", "path": "/r/a.go"}`, true, false},
		{`str_replace_editor {"command": "view", "path": "/r/a.go"}`, false, false},
		{`Read {"file_path": "/r/a.go"}`, false, false},
		{`Bash {"command": "go test ./..."}`, false, true},
		{`Bash {"command": "cd sub && go test -run TestX ./pkg 2>&1 | tail -20"}`, false, true},
		{`Bash {"command": "CI=1 npm test"}`, false, true},
		{`Bash {"command": "pnpm run test:unit"}`, false, true},
		{`Bash {"command": "yarn test"}`, false, true},
		{`Bash {"command": "bun test"}`, false, true},
		{`Bash {"command": "npx jest src"}`, false, true},
		{`Bash {"command": "npx vitest run"}`, false, true},
		{`Bash {"command": "uv run pytest -q"}`, false, true},
		{`Bash {"command": "python -m pytest tests"}`, false, true},
		{`Bash {"command": "python3 -m pytest"}`, false, true},
		{`Bash {"command": "cargo test --all"}`, false, true},
		{`Bash {"command": "mvn -q test"}`, false, true},
		{`Bash {"command": "./gradlew :app:test"}`, false, true},
		{`Bash {"command": "dotnet test"}`, false, true},
		{`Bash {"command": "bundle exec rspec spec/a_spec.rb"}`, false, true},
		{`Bash {"command": "vendor/bin/phpunit"}`, false, true},
		{`Bash {"command": "make test"}`, false, true},
		{`Bash {"command": "tox -e py312"}`, false, true},
		{`Bash {"command": "ctest --output-on-failure"}`, false, true},
		{`Bash {"command": "mix test"}`, false, true},
		{`shell {"command": "go test ./..."}`, false, true},
		{`shell {"command": ["bash", "-lc", "go test ./..."], "workdir": "/r"}`, false, true},
		{`exec_command {"cmd": "pytest -x"}`, false, true},
		{`bash {"command": "npm run test"}`, false, true},
		{`Bash {"command": "go build ./..."}`, false, false},
		{`Bash {"command": "grep -rn \"go test\" Makefile"}`, false, false},
		{`Bash {"command": "git commit -m \"make test pass\""}`, false, false},
		{`Bash {"command": "npm install"}`, false, false},
		{`Bash {"command": "toxiproxy-cli list"}`, false, false},
		{`Grep {"pattern": "go test"}`, false, false},
		{`unknown`, false, false},
	} {
		edit, test := classifyCall(tc.call)
		if edit != tc.edit || test != tc.test {
			t.Errorf("classifyCall(%q) = %v, %v; want %v, %v", tc.call, edit, test, tc.edit, tc.test)
		}
	}
}

func TestToolActivityCountsOnlyCallsWithResults(t *testing.T) {
	text := "CALL: Edit {\"file_path\": \"/r/a.go\"}\nRESULT: updated\nCALL: Bash {\"command\": \"go test ./...\"}\nRESULT: FAIL\nexit 1\nTOOL_ERROR\nCALL: Bash {\"command\": \"go test ./...\"}"
	if edits, tests := toolActivity(text); edits != 1 || tests != 1 {
		t.Fatalf("edits %d, tests %d", edits, tests)
	}
	if edits, tests := toolActivity(`Bash {"command": "go test ./..."}`); edits != 0 || tests != 0 {
		t.Fatalf("a call without a result counted: %d, %d", edits, tests)
	}
}

func TestBuildCountsEditsAndTestRunsPerTask(t *testing.T) {
	r := buildReport(
		testSession{id: "claude", cwd: "/r/a", events: []collected.Evidence{
			ev("c1", "user", "2026-09-14T09:00:00Z", "Add a limit to the parser"),
			ev("c2", "tool_call", "2026-09-14T09:01:00Z", `Edit {"file_path": "/r/a/parser.go"}`),
			ev("c3", "tool_result", "2026-09-14T09:01:05Z", "CALL: Edit {\"file_path\": \"/r/a/parser.go\"}\nRESULT: updated"),
			ev("c4", "tool_result", "2026-09-14T09:02:00Z", "CALL: Bash {\"command\": \"go test ./...\"}\nRESULT: ok"),
		}},
		testSession{id: "codex", cwd: "/r/b", source: "codex", events: []collected.Evidence{
			ev("x1", "user", "2026-09-14T10:00:00Z", "Retry transient upload errors"),
			ev("x2", "tool_result", "2026-09-14T10:01:00Z", "CALL: apply_patch *** Begin Patch\n*** Update File: up.go\nRESULT: Success"),
			ev("x3", "tool_result", "2026-09-14T10:02:00Z", "CALL: shell {\"command\": \"sed -n 1,20p up.go\"}\nRESULT: package up"),
		}},
	)
	got := bySession(Build(r, Options{}))
	if c := got["claude"]; c.Edits != 1 || c.TestRuns != 1 {
		t.Fatalf("claude task: edits %d, test runs %d", c.Edits, c.TestRuns)
	}
	if c := got["codex"]; c.Edits != 1 || c.TestRuns != 0 {
		t.Fatalf("codex task: edits %d, test runs %d", c.Edits, c.TestRuns)
	}
}
