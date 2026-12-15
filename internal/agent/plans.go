package agent

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
)

var chatGPTPlans = map[string]string{"free": "Free", "plus": "Plus", "pro": "Pro", "prolite": "Pro Lite", "team": "Team", "business": "Business", "enterprise": "Enterprise", "edu": "Edu"}

// Plans reads which plan each agent is signed in with: Claude Code's
// account type from .claude.json, and Codex's sign-in mode and ChatGPT plan
// from auth.json. An agent whose plan cannot be told is left out.
func Plans(claudeDir, codexDir string) []collected.Plan {
	home, _ := os.UserHomeDir()
	var plans []collected.Plan
	claudeFile := filepath.Join(home, ".claude.json")
	if claudeDir != "" {
		claudeFile = filepath.Join(claudeDir, ".claude.json")
	}
	if p, ok := claudePlan(claudeFile); ok {
		plans = append(plans, p)
	}
	codexDir, _ = codexHome(codexDir)
	if p, ok := codexPlan(filepath.Join(codexDir, "auth.json")); ok {
		plans = append(plans, p)
	}
	return plans
}

func claudePlan(path string) (collected.Plan, bool) {
	var f struct {
		OAuthAccount *struct {
			OrganizationType string `json:"organizationType"`
		} `json:"oauthAccount"`
	}
	if fsutil.ReadJSON(path, &f) != nil || f.OAuthAccount == nil {
		return collected.Plan{}, false
	}
	kind := strings.TrimPrefix(f.OAuthAccount.OrganizationType, "claude_")
	if kind == "" {
		return collected.Plan{}, false
	}
	return collected.Plan{Agent: config.Claude, Billing: "subscription", Name: "Claude " + strings.ToUpper(kind[:1]) + kind[1:]}, true
}

func codexPlan(path string) (collected.Plan, bool) {
	var f struct {
		AuthMode string `json:"auth_mode"`
		Tokens   struct {
			IDToken string `json:"id_token"`
		} `json:"tokens"`
	}
	if fsutil.ReadJSON(path, &f) != nil {
		return collected.Plan{}, false
	}
	if f.AuthMode == "apikey" {
		return collected.Plan{Agent: config.Codex, Billing: "api", Name: "OpenAI API"}, true
	}
	parts := strings.Split(f.Tokens.IDToken, ".")
	if f.AuthMode != "chatgpt" || len(parts) != 3 {
		return collected.Plan{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct {
		Auth struct {
			Plan string `json:"chatgpt_plan_type"`
		} `json:"https://api.openai.com/auth"`
	}
	if err != nil || json.Unmarshal(payload, &claims) != nil {
		return collected.Plan{}, false
	}
	name, ok := chatGPTPlans[claims.Auth.Plan]
	if !ok {
		return collected.Plan{}, false
	}
	return collected.Plan{Agent: config.Codex, Billing: "subscription", Name: "ChatGPT " + name}, true
}
