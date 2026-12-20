package detection

import (
	"testing"
	"time"

	"github.com/infracost/dram/internal/blocks/checks"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/setuplog"
	"github.com/stretchr/testify/assert"
)

// A pass recorded under another version of the block's check logic earns
// nothing, though the entry is the same.
func TestAPassUnderAnotherLogicVersionEarnsNothing(t *testing.T) {
	entry := map[string]any{"block": "permission_rule", "kind": "deny", "matches": "^terraform apply$"}
	other := collected.Fingerprint([]any{"permission_rule", checks.MechanismVersion("permission_rule") + 1, entry})
	at := time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)
	meta := collected.SessionMeta{SessionID: "s1", Source: "claude", Cwd: "/code/infra"}
	setup := &collected.Setup{}
	m := mechanisms{
		setup:    setup,
		sessions: map[string]collected.Session{"s1": {Meta: meta, Started: at.Add(time.Hour)}},
		past: &setuplog.History{Observations: []setuplog.Observation{{
			At: at, Scope: scopeKey(meta, checks.ProjectOf(setup, meta.Cwd)), Mechanisms: map[string]bool{other: true},
		}}},
	}
	o := m.observed("s1")
	assert.NotEqual(t, other, Fingerprint("permission_rule", entry))
	assert.False(t, o.Mechanisms[Fingerprint("permission_rule", entry)])
	assert.True(t, o.Mechanisms[other], "the same history passes the fingerprint it recorded")
}
