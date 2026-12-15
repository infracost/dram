package auth

import (
	"encoding/json"
	"log/slog"
	"os"
	"strings"
)

// Org is an Infracost Cloud organization.
type Org struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	Slug string `json:"slug,omitempty"`
}

// userCache is the part of the infracost CLI's user.json read here. Only the
// infracost CLI writes it, after `infracost auth login` or `org switch`.
type userCache struct {
	Email         string `json:"email"`
	Organizations []Org  `json:"organizations"`
	SelectedOrgID string `json:"selectedOrgId"`
}

// user reads the user cache; a missing or unreadable file is empty.
func (c Config) user() userCache {
	var u userCache
	b, err := os.ReadFile(c.UserPath)
	if err == nil {
		err = json.Unmarshal(b, &u)
	}
	if err != nil && !os.IsNotExist(err) {
		slog.Debug("user cache unreadable", "path", c.UserPath, "err", err)
	}
	return u
}

// belongsTo reports whether the cache is for the user with email. When either
// email is unknown, it cannot tell, so it says no.
func (u userCache) belongsTo(email string) bool {
	return u.Email != "" && email != "" && strings.EqualFold(u.Email, email)
}

func (u userCache) selected() *Org {
	if u.SelectedOrgID == "" {
		return nil
	}
	for _, o := range u.Organizations {
		if o.ID == u.SelectedOrgID {
			return &o
		}
	}
	return &Org{ID: u.SelectedOrgID}
}
