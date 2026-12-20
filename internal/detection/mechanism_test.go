package detection_test

import (
	"testing"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/detection"
	"github.com/infracost/dram/internal/setuplog"
	"github.com/infracost/dram/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const claudeRoot = "/home/dana/.claude"

var (
	monday    = time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	tuesday   = monday.AddDate(0, 0, 1)
	wednesday = monday.AddDate(0, 0, 2)
	thursday  = monday.AddDate(0, 0, 3)
	friday    = monday.AddDate(0, 0, 4)
)

// appliesIn is applies with each session in its directory, and setup read.
func appliesIn(setup *collected.Setup, cwds ...string) *collected.Report {
	r := applies(len(cwds))
	for i, cwd := range cwds {
		r.Activity.Sessions[i].Meta.Cwd = cwd
		r.Activity.Sessions[i].Meta.Root = claudeRoot
	}
	r.Setup = setup
	return r
}

// startedIn is appliesIn with one session per start, all in cwd.
func startedIn(setup *collected.Setup, cwd string, starts ...time.Time) *collected.Report {
	cwds := make([]string, len(starts))
	for i := range cwds {
		cwds[i] = cwd
	}
	r := appliesIn(setup, cwds...)
	for i, at := range starts {
		r.Activity.Sessions[i].Started = at
	}
	return r
}

// observed is the history of runs that each read one setup for the
// directories given, at a time.
func observed(t *testing.T, runs ...observation) *setuplog.History {
	t.Helper()
	h := &setuplog.History{SchemaVersion: setuplog.SchemaVersion}
	for _, o := range runs {
		h.Observations = append(h.Observations, detection.Observe(embedded(t), appliesIn(o.setup, o.cwds...), o.at)...)
	}
	return h
}

type observation struct {
	at    time.Time
	setup *collected.Setup
	cwds  []string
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
			r := appliesIn(tc.setup, tc.cwds...)
			for i := range r.Activity.Sessions {
				r.Activity.Sessions[i].Started = wednesday
			}
			past := observed(t, observation{at: tuesday, setup: tc.setup, cwds: tc.cwds})
			run := detection.Checked(embedded(t), r, past, time.Now())
			f := planBeforeApply(t, run)
			assert.Equal(t, store.Opportunity, f.Status, "the apply still slipped through")
			assert.Equal(t, tc.want, f.HeldBy)
			if tc.setup != nil {
				assert.Equal(t, readAt, run.SetupReadAt, "setup_read_at dates this run's read")
			} else {
				assert.True(t, run.SetupReadAt.IsZero())
			}
		})
	}
}

// A hook first observed on Tuesday earns no credit for Monday, and an
// observed removal ends it.
func TestAMechanismEarnsCreditOnlyFromTheSetupBeforeEachSession(t *testing.T) {
	const repo, other = "/code/infra", "/code/other"
	hook := collected.Config{Hooks: []collected.Hook{{Event: "PreToolUse", Matcher: "Bash", Command: "tf-guard.sh"}}}
	guarded := &collected.Setup{Accounts: map[string]collected.Config{claudeRoot: hook}, Projects: map[string]collected.Config{repo: {}, other: {}}}
	bare := &collected.Setup{Accounts: map[string]collected.Config{claudeRoot: {}}, Projects: map[string]collected.Config{repo: {}, other: {}}}
	held := []string{"apply-guard-hook"}
	onTuesday := observation{at: tuesday, setup: guarded, cwds: []string{repo}}
	for _, tc := range []struct {
		name   string
		past   []observation
		starts []time.Time
		cwd    string
		want   []string
	}{
		{name: "Monday alone", past: []observation{onTuesday}, starts: []time.Time{monday}},
		{name: "Monday and Wednesday", past: []observation{onTuesday}, starts: []time.Time{monday, wednesday}},
		{name: "Wednesday alone", past: []observation{onTuesday}, starts: []time.Time{wednesday}, want: held},
		{name: "a start equal to the observation", past: []observation{onTuesday}, starts: []time.Time{tuesday}, want: held},
		{name: "a session with no start", past: []observation{onTuesday}, starts: []time.Time{{}}},
		{name: "first run: no history", starts: []time.Time{wednesday}},
		{
			name:   "Friday, after an observed removal on Thursday",
			past:   []observation{onTuesday, {at: thursday, setup: bare, cwds: []string{repo}}},
			starts: []time.Time{friday},
		},
		{
			name:   "Wednesday, before the removal",
			past:   []observation{onTuesday, {at: thursday, setup: bare, cwds: []string{repo}}},
			starts: []time.Time{wednesday}, want: held,
		},
		{
			name:   "a run that omitted the scope leaves it alone",
			past:   []observation{onTuesday, {at: thursday, setup: bare, cwds: []string{other}}},
			starts: []time.Time{friday}, want: held,
		},
		{
			name:   "an older pass does not stand in for a later failure",
			past:   []observation{{at: monday.Add(-time.Hour), setup: guarded, cwds: []string{repo}}, {at: tuesday, setup: bare, cwds: []string{repo}}},
			starts: []time.Time{wednesday},
		},
		{name: "another project's observation", past: []observation{onTuesday}, starts: []time.Time{wednesday}, cwd: other},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cwd := repo
			if tc.cwd != "" {
				cwd = tc.cwd
			}
			// Today's setup has the hook, and must not stand in for the past.
			r := startedIn(guarded, cwd, tc.starts...)
			f := planBeforeApply(t, detection.Checked(embedded(t), r, observed(t, tc.past...), time.Now()))
			assert.Equal(t, tc.want, f.HeldBy)
		})
	}
}

// A session inside the 30 days loses credit when the observation before it
// is past the cutoff, though today's setup still has the hook.
func TestASessionLosesCreditWhenTheObservationBeforeItExpires(t *testing.T) {
	const repo = "/code/infra"
	hook := collected.Config{Hooks: []collected.Hook{{Event: "PreToolUse", Matcher: "Bash", Command: "tf-guard.sh"}}}
	guarded := &collected.Setup{Accounts: map[string]collected.Config{claudeRoot: hook}, Projects: map[string]collected.Config{repo: {}}}
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	started := now.Add(-setuplog.Keep + 24*time.Hour)
	for _, tc := range []struct {
		name string
		at   time.Time
		want []string
	}{
		{name: "observed inside the 30 days", at: started.Add(-time.Hour), want: []string{"apply-guard-hook"}},
		{name: "observed past the cutoff", at: now.Add(-setuplog.Keep - time.Hour)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := t.TempDir()
			obs := detection.Observe(embedded(t), appliesIn(guarded, repo), tc.at)
			require.NoError(t, setuplog.Record(state, tc.at, obs))
			r := startedIn(guarded, repo, started)
			f := planBeforeApply(t, detection.Checked(embedded(t), r, setuplog.Load(state, now), now))
			assert.Equal(t, tc.want, f.HeldBy)
		})
	}
}

func TestAnObservationCoversEveryScopeAndMechanismEvenWithNoCase(t *testing.T) {
	setup := &collected.Setup{Projects: map[string]collected.Config{"/code/infra": {Deny: []string{"Bash(terraform apply:*)"}}, "/code/other": {}}}
	r := appliesIn(setup, "/code/infra", "/code/infra/modules", "/code/other")
	r.Evidence = nil
	obs := detection.Observe(embedded(t), r, tuesday)
	require.Len(t, obs, 2, "one observation per scope")
	passed := 0
	for _, o := range obs {
		assert.Equal(t, tuesday, o.At)
		assert.NotEmpty(t, o.Mechanisms)
		for _, ok := range o.Mechanisms {
			if ok {
				passed++
			}
		}
	}
	assert.Positive(t, passed, "the deny rule passed in /code/infra")
}

func TestAChangedMechanismDefinitionHasAnotherFingerprint(t *testing.T) {
	entry := map[string]any{"block": "permission_rule", "id": "deny", "kind": "deny", "matches": "^terraform apply$"}
	changed := map[string]any{"block": "permission_rule", "id": "deny", "kind": "deny", "matches": "^terraform apply"}
	assert.Equal(t, detection.Fingerprint("permission_rule", entry), detection.Fingerprint("permission_rule", map[string]any{"matches": "^terraform apply$", "kind": "deny", "id": "deny", "block": "permission_rule"}), "key order does not matter")
	assert.NotEqual(t, detection.Fingerprint("permission_rule", entry), detection.Fingerprint("permission_rule", changed))
}
