package detection_test

import (
	"testing"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/detection"
	"github.com/infracost/dram/internal/store"
	"github.com/stretchr/testify/assert"
)

// appliesIn is applies with each session in its directory, and setup read.
func appliesIn(setup *collected.Setup, cwds ...string) *collected.Report {
	r := applies(len(cwds))
	for i, cwd := range cwds {
		r.Activity.Sessions[i].Meta.Cwd = cwd
	}
	r.Setup = setup
	return r
}

func TestAMechanismHoldsOnlyWhereEverySessionHadIt(t *testing.T) {
	readAt := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	guarded := collected.Config{Deny: []string{"Bash(terraform apply -auto-approve:*)"}, Hooks: []collected.Hook{{Event: "PreToolUse", Matcher: "Bash", Command: "rtk-rewrite.sh"}}}
	for _, tc := range []struct {
		name  string
		setup *collected.Setup
		cwds  []string
		want  []string
	}{
		{
			name:  "guarded project",
			setup: &collected.Setup{ReadAt: readAt, Projects: map[string]collected.Config{"/code/infra": guarded}},
			cwds:  []string{"/code/infra"},
			want:  []string{"deny-auto-approve"},
		},
		{
			name:  "guard at the repository root, session in a subdirectory",
			setup: &collected.Setup{ReadAt: readAt, Projects: map[string]collected.Config{"/code/infra": guarded}},
			cwds:  []string{"/code/infra/modules/lambda"},
			want:  []string{"deny-auto-approve"},
		},
		{
			name:  "one guarded and one unguarded project",
			setup: &collected.Setup{ReadAt: readAt, Projects: map[string]collected.Config{"/code/infra": guarded, "/code/other": {}}},
			cwds:  []string{"/code/infra", "/code/other"},
		},
		{
			name:  "an unguarded nested repository is not covered by its parent",
			setup: &collected.Setup{ReadAt: readAt, Projects: map[string]collected.Config{"/code/infra": guarded, "/code/infra/vendor/mod": {}}},
			cwds:  []string{"/code/infra/vendor/mod"},
		},
		{
			name: "no setup read",
			cwds: []string{"/code/infra"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := detection.Checked(embedded(t), appliesIn(tc.setup, tc.cwds...), time.Now())
			f := planBeforeApply(t, run)
			assert.Equal(t, store.Opportunity, f.Status, "the apply still slipped through")
			assert.Equal(t, tc.want, f.HeldBy)
			if tc.setup != nil {
				assert.Equal(t, readAt, run.SetupReadAt)
			} else {
				assert.True(t, run.SetupReadAt.IsZero())
			}
		})
	}
}
