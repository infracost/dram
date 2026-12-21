package checks

import (
	"testing"

	"github.com/infracost/dram/internal/collected"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPermissionRule(t *testing.T) {
	deny := map[string]any{"kind": "deny", "matches": `^(terraform|tofu)\s+apply(\s.*-auto-approve.*)?$`}
	anchored := map[string]any{"kind": "deny", "matches": `^(aws|gcloud|az)\s+\S+\s+(create|delete|update|put|modify)`}
	for _, tc := range []struct {
		name   string
		params map[string]any
		scope  Scope
		want   bool
	}{
		{"account deny rule", deny, Scope{Source: "claude", Account: collected.Config{Deny: []string{"Bash(terraform apply -auto-approve:*)"}}}, true},
		{"project deny rule", deny, Scope{Source: "claude", Project: collected.Config{Deny: []string{"Bash(terraform apply -auto-approve *)"}}}, true},
		{"anchored regex over Bash(x:*)", anchored, Scope{Source: "claude", Account: collected.Config{Deny: []string{"Bash(aws ec2 delete-vpc:*)"}}}, true},
		{"anchored regex skips another tool", anchored, Scope{Source: "claude", Account: collected.Config{Deny: []string{"WebFetch(aws ec2 delete-vpc)"}}}, false},
		{"Bash denies every command", deny, Scope{Source: "claude", Account: collected.Config{Deny: []string{"Bash"}}}, true},
		{"Bash(*) denies every command", deny, Scope{Source: "claude", Project: collected.Config{Deny: []string{"Bash(*)"}}}, true},
		{"no matching rule", deny, Scope{Source: "claude", Account: collected.Config{Deny: []string{"Bash(rm -rf:*)"}}}, false},
		{"rule on another command naming the flag", deny, Scope{Source: "claude", Account: collected.Config{Deny: []string{"Bash(echo -auto-approve:*)"}}}, false},
		{"rule on destroy, not apply", deny, Scope{Source: "claude", Account: collected.Config{Deny: []string{"Bash(terraform destroy -auto-approve:*)"}}}, false},
		{"rule on every apply", deny, Scope{Source: "claude", Account: collected.Config{Deny: []string{"Bash(terraform apply:*)"}}}, true},
		{"rule on one plan file", deny, Scope{Source: "claude", Account: collected.Config{Deny: []string{"Bash(terraform apply prod.tfplan:*)"}}}, false},
		{"Claude rule does not hold for Codex", deny, Scope{Source: "codex", Account: collected.Config{Deny: []string{"Bash(terraform apply -auto-approve:*)"}}}, false},
		{"no pattern", map[string]any{"kind": "deny"}, Scope{Source: "claude", Account: collected.Config{Deny: []string{"Bash(x)"}}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			held, ok, err := Holds("permission_rule", tc.params, tc.scope)
			require.NoError(t, err)
			require.True(t, ok)
			assert.Equal(t, tc.want, held)
		})
	}
}

func TestToolRule(t *testing.T) {
	for _, tc := range []struct {
		rule, tool, want string
		whole            bool
	}{
		{"Bash(terraform apply:*)", "Bash", "terraform apply", false},
		{"Bash(terraform apply *)", "Bash", "terraform apply", false},
		{"Bash(git push)", "Bash", "git push", false},
		{"Bash", "Bash", "", true},
		{"Bash(*)", "Bash", "", true},
		{"Bash(*:*)", "Bash", "", true},
		{"Bash( * )", "Bash", "", true},
		{"Bash( *)", "Bash", "", true},
		{"Bash( *:*)", "Bash", "", true},
		{"Edit(*.tf)", "Bash", "", false},
		{"Read(./.env)", "Read", "./.env", false},
		{"Read(**/.env.*)", "Read", "**/.env.*", false},
		{"Read", "Read", "", true},
		{"Bash", "Read", "", false},
		{"Read(./.env)", "Bash", "", false},
		{"Read(.env *)", "Read", ".env *", false},
		{"Read(foo:*)", "Read", "foo:*", false},
	} {
		t.Run(tc.rule+" as "+tc.tool, func(t *testing.T) {
			got, whole := ToolRule(tc.rule, tc.tool)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.whole, whole)
		})
	}
}

func TestHookConfigured(t *testing.T) {
	guard := map[string]any{"event": "PreToolUse", "kind": "command_guard", "command_matches": "(?i)(^|[^a-z])(terraform|tofu|tf)([^a-z]|$)"}
	hook := func(matcher, command string) Scope {
		return Scope{Source: "claude", Project: collected.Config{Hooks: []collected.Hook{{Event: "PreToolUse", Matcher: matcher, Command: command}}}}
	}
	for _, tc := range []struct {
		name   string
		params map[string]any
		scope  Scope
		want   bool
	}{
		{"Bash guard", guard, hook("Bash", "~/.claude/hooks/terraform-guard.sh"), true},
		{"matcher regex covering Bash", guard, hook("Edit|Bash", "tofu-guard"), true},
		{"empty matcher", guard, hook("", "terraform-guard"), true},
		{"script named tf-guard.sh", guard, hook("Bash", "~/.claude/hooks/tf-guard.sh"), true},
		{"tf inside another word", guard, hook("Bash", "tfsec-wrapper.sh"), false},
		{"unrelated RTK-style hook", guard, hook("Bash", "rtk-rewrite.sh"), false},
		{"matcher of Edit", guard, hook("Edit", "terraform-guard"), false},
		{"other event", guard, Scope{Source: "claude", Project: collected.Config{Hooks: []collected.Hook{{Event: "PostToolUse", Command: "terraform-guard"}}}}, false},
		{"command_guard without command_matches", map[string]any{"event": "PreToolUse", "kind": "command_guard"}, hook("Bash", "terraform-guard"), false},
		{"Codex session", guard, Scope{Source: "codex", Project: hook("Bash", "terraform-guard").Project}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			held, ok, err := Holds("hook_configured", tc.params, tc.scope)
			require.NoError(t, err)
			require.True(t, ok)
			assert.Equal(t, tc.want, held)
		})
	}
}

func TestCIRuns(t *testing.T) {
	scope := Scope{Source: "codex", Project: collected.Config{CI: []collected.CIHit{{Tool: "infracost", Where: "github_actions"}}}}
	for _, tc := range []struct {
		name   string
		params map[string]any
		want   bool
	}{
		{"tool in CI", map[string]any{"tools": []any{"Infracost", "terracost"}}, true},
		{"tool not in CI", map[string]any{"tools": []any{"tfsec"}}, false},
		{"narrowed to another place", map[string]any{"tools": []any{"infracost"}, "where": []any{"pre_commit"}}, false},
		{"narrowed to its place", map[string]any{"tools": []any{"infracost"}, "where": []any{"github_actions"}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			held, ok, err := Holds("ci_runs", tc.params, scope)
			require.NoError(t, err)
			require.True(t, ok)
			assert.Equal(t, tc.want, held)
		})
	}
}

func TestHoldsRefusesABadPatternAndAnUnknownBlock(t *testing.T) {
	_, ok, err := Holds("permission_rule", map[string]any{"kind": "deny", "matches": "("}, Scope{})
	assert.True(t, ok)
	assert.Error(t, err)

	_, ok, err = Holds("price_lookup", nil, Scope{})
	assert.False(t, ok)
	assert.NoError(t, err)
	assert.False(t, MechanismImplemented("price_lookup"))
}
