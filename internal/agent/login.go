package agent

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
)

// Login is the email signed in to an agent's history folder now, or "" when
// the agent records none. It labels a profile for the person choosing between
// several; sessions written under an earlier login sit in the same folder, so
// it never filters what is read.
func Login(source, root string) string {
	switch source {
	case config.Claude:
		return claudeLogin(root)
	case config.Codex:
		return codexLogin(filepath.Join(root, "auth.json"))
	}
	return ""
}

// claudeLogin reads the account Claude Code saved for root. The default
// folder keeps it beside itself, in ~/.claude.json; a folder named by
// CLAUDE_CONFIG_DIR keeps it inside.
func claudeLogin(root string) string {
	files := make([]string, 0, 2)
	if home, err := os.UserHomeDir(); err == nil && fsutil.Absolute(root) == fsutil.Absolute(filepath.Join(home, ".claude")) {
		files = append(files, filepath.Join(home, ".claude.json"))
	}
	for _, file := range append(files, filepath.Join(root, ".claude.json")) {
		var f struct {
			OAuthAccount struct {
				Email string `json:"emailAddress"`
			} `json:"oauthAccount"`
		}
		if fsutil.ReadJSON(file, &f) == nil && f.OAuthAccount.Email != "" {
			return f.OAuthAccount.Email
		}
	}
	return ""
}

func codexLogin(path string) string {
	var f struct {
		Tokens struct {
			IDToken string `json:"id_token"`
		} `json:"tokens"`
	}
	if fsutil.ReadJSON(path, &f) != nil {
		return ""
	}
	parts := strings.Split(f.Tokens.IDToken, ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct {
		Email string `json:"email"`
	}
	if err != nil || json.Unmarshal(payload, &claims) != nil {
		return ""
	}
	return claims.Email
}
