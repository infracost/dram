package fsutil

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMatchGlob(t *testing.T) {
	cases := []struct {
		glob, rel string
		want      bool
	}{
		{"**/*.tf", "main.tf", true},
		{"**/*.tf", "network/security.tf", true},
		{"**/*.tf", "a/b/c/x.tf", true},
		{"**/*.tf", "README.md", false},
		{"**/*.tf", "main.tfvars", false},
		{"*.tf", "network/security.tf", false},
		{"**/*.{tf,tfvars}", "env/prod.tfvars", true},
		{"**/*.{tf,yaml,json}", "policy.json", true},
		{"**/*.{tf,yaml,json}", "go.mod", false},
		{"modules/**/main.tf", "modules/vpc/main.tf", true},
		{"modules/**/main.tf", "main.tf", false},
		{"[", "[", false},
	}
	for _, c := range cases {
		t.Run(c.glob+" "+c.rel, func(t *testing.T) {
			assert.Equal(t, c.want, MatchGlob(c.glob, c.rel))
		})
	}
}
