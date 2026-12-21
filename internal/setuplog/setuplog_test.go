package setuplog_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/infracost/dram/internal/setuplog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var now = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func obs(scope string, at time.Time, passed bool) setuplog.Observation {
	return setuplog.Observation{At: at, Scope: scope, Mechanisms: map[string]bool{"m": passed}}
}

func TestAMissingHistoryIsEmpty(t *testing.T) {
	h := setuplog.Load(t.TempDir(), now)
	assert.Empty(t, h.Observations)
	assert.Nil(t, h.At("a", now))
}

func TestRecordAppendsAndLoadReadsBack(t *testing.T) {
	state := t.TempDir()
	require.NoError(t, setuplog.Record(state, now, []setuplog.Observation{obs("a", now.Add(-48*time.Hour), true)}))
	require.NoError(t, setuplog.Record(state, now, []setuplog.Observation{obs("a", now.Add(-24*time.Hour), false)}))
	h := setuplog.Load(state, now)
	require.Len(t, h.Observations, 2)
	assert.True(t, h.At("a", now.Add(-30*time.Hour)).Mechanisms["m"])
	assert.False(t, h.At("a", now).Mechanisms["m"])
	assert.Nil(t, h.At("a", now.Add(-72*time.Hour)), "nothing before the first observation")
	assert.Nil(t, h.At("b", now), "another scope")
}

func TestAtTakesTheLaterOfTwoAtTheSameTime(t *testing.T) {
	at := now.Add(-time.Hour)
	h := &setuplog.History{Observations: []setuplog.Observation{obs("a", at, true), obs("a", at, false)}}
	assert.False(t, h.At("a", at).Mechanisms["m"])
	assert.Nil(t, h.At("a", time.Time{}), "a missing start finds nothing")
}

// An observation past the cutoff is neither read nor kept, even when it is
// the only one before a session still inside the window.
func TestExpiredObservationsAreDropped(t *testing.T) {
	state := t.TempDir()
	old := now.Add(-setuplog.Keep - time.Minute)
	require.NoError(t, setuplog.Record(state, old, []setuplog.Observation{obs("a", old, true)}))
	h := setuplog.Load(state, now)
	assert.Nil(t, h.At("a", now.Add(-24*time.Hour)))

	require.NoError(t, setuplog.Record(state, now, []setuplog.Observation{obs("a", now, true)}))
	b, err := os.ReadFile(filepath.Join(state, setuplog.Name))
	require.NoError(t, err)
	assert.NotContains(t, string(b), old.Format(time.RFC3339), "the write prunes it too")
}

// A repeat of a scope's latest observation on the same UTC day is not kept;
// a change, or the next day, is.
func TestASameDayRepeatIsNotKept(t *testing.T) {
	state := t.TempDir()
	day := time.Date(2026, 12, 19, 1, 0, 0, 0, time.UTC)
	for _, o := range []setuplog.Observation{
		obs("a", day, true),
		obs("a", day.Add(time.Hour), true),
		obs("b", day.Add(time.Hour), true),
		obs("a", day.Add(2*time.Hour), false),
		obs("a", day.Add(3*time.Hour), true),
		obs("a", day.Add(24*time.Hour), true),
	} {
		require.NoError(t, setuplog.Record(state, now, []setuplog.Observation{o}))
	}
	assert.Len(t, setuplog.Load(state, now).Observations, 5)
}

func TestNoObservationsWriteNoFile(t *testing.T) {
	state := t.TempDir()
	require.NoError(t, setuplog.Record(state, now, nil))
	assert.NoFileExists(t, filepath.Join(state, setuplog.Name))
}

func TestAHistoryFromANewerDramIsNotOverwritten(t *testing.T) {
	state := t.TempDir()
	path := filepath.Join(state, setuplog.Name)
	newer := []byte(`{"schema_version":99,"observations":[]}`)
	require.NoError(t, os.WriteFile(path, newer, 0o600))
	assert.Empty(t, setuplog.Load(state, now).Observations)
	assert.Error(t, setuplog.Record(state, now, []setuplog.Observation{obs("a", now, true)}))
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, newer, b)
}

// A history that cannot be read for a reason other than its content, such as
// its permissions, is left alone rather than replaced.
func TestAnUnreadableHistoryIsNotOverwritten(t *testing.T) {
	state := t.TempDir()
	path := filepath.Join(state, setuplog.Name)
	require.NoError(t, setuplog.Record(state, now, []setuplog.Observation{obs("a", now, true)}))
	require.NoError(t, os.Chmod(path, 0))
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	assert.Error(t, setuplog.Record(state, now, []setuplog.Observation{obs("b", now, true)}))
	require.NoError(t, os.Chmod(path, 0o600))
	assert.Len(t, setuplog.Load(state, now).Observations, 1)
}
