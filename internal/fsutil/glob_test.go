package fsutil

import (
	"strings"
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
		// Past 64 alternatives a glob is malformed and matches nothing.
		{strings.Repeat("{a,b}", 7) + ".tf", strings.Repeat("a", 7) + ".tf", false},
		{strings.Repeat("{a,b}", 6) + ".tf", strings.Repeat("a", 6) + ".tf", true},
	}
	for _, c := range cases {
		t.Run(c.glob+" "+c.rel, func(t *testing.T) {
			assert.Equal(t, c.want, MatchGlob(c.glob, c.rel))
		})
	}
}
