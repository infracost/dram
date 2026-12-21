package inventory

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSelectManagedRanksSourcesAsClaudeCodeDoes(t *testing.T) {
	deny := func(rule string) [][]byte { return [][]byte{[]byte(`{"permissions":{"deny":["` + rule + `"]}}`)} }
	envOnly := [][]byte{[]byte(`{"env":{"OTEL_EXPORTER":"otlp"}}`)}
	merge := [][]byte{[]byte(`{"managedSourcesBehavior":"merge","permissions":{"deny":["Bash(a:*)"]}}`)}
	broken := errors.New("plutil failed")

	for _, tc := range []struct {
		name     string
		sources  []source
		wantDeny []string
		wantFrom string
	}{
		{"no source", []source{{name: managedServer}, {name: managedFiles}}, nil, ""},
		{"server alone", []source{{name: managedServer, docs: deny("Bash(a:*)")}}, []string{"Bash(a:*)"}, managedServer},
		{"profile alone", []source{{name: managedServer}, {name: managedProfile, docs: deny("Bash(a:*)")}}, []string{"Bash(a:*)"}, managedProfile},
		{"hklm alone", []source{{name: managedHKLM, docs: deny("Bash(a:*)")}, {name: managedFiles}}, []string{"Bash(a:*)"}, managedHKLM},
		{"files alone", []source{{name: managedServer}, {name: managedFiles, docs: deny("Bash(a:*)")}}, []string{"Bash(a:*)"}, managedFiles},
		{"hkcu alone", []source{{name: managedFiles}, {name: managedHKCU, docs: deny("Bash(a:*)")}}, []string{"Bash(a:*)"}, managedHKCU},
		{"higher hides lower", []source{{name: managedProfile, docs: deny("Bash(a:*)")}, {name: managedFiles, docs: deny("Bash(b:*)")}}, []string{"Bash(a:*)"}, managedProfile},
		{"empty source skipped", []source{{name: managedServer, docs: [][]byte{[]byte(`{}`), []byte("  ")}}, {name: managedFiles, docs: deny("Bash(b:*)")}}, []string{"Bash(b:*)"}, managedFiles},
		{"env-only server wins", []source{{name: managedServer, docs: envOnly}, {name: managedFiles, docs: deny("Bash(b:*)")}}, nil, managedServer},
		{"unreadable stops", []source{{name: managedProfile, err: broken}, {name: managedFiles, docs: deny("Bash(b:*)")}}, nil, managedUnreadable},
		{"truncated JSON stops", []source{{name: managedServer, docs: [][]byte{[]byte(`{"permissions":`)}}, {name: managedFiles, docs: deny("Bash(b:*)")}}, nil, managedUnreadable},
		{"unreadable lower ignored", []source{{name: managedServer, docs: deny("Bash(a:*)")}, {name: managedFiles, err: broken}}, []string{"Bash(a:*)"}, managedServer},
		{"merge adds all", []source{{name: managedServer, docs: merge}, {name: managedProfile, docs: deny("Bash(b:*)")}, {name: managedFiles, err: broken}, {name: managedHKCU, docs: deny("Bash(c:*)")}}, []string{"Bash(a:*)", "Bash(b:*)", "Bash(c:*)"}, managedMerged},
		{"merge below winner ignored", []source{{name: managedServer, docs: deny("Bash(a:*)")}, {name: managedFiles, docs: merge}}, []string{"Bash(a:*)"}, managedServer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inv, from := selectManaged(tc.sources)
			assert.Equal(t, tc.wantDeny, inv.Permissions.Deny)
			assert.Equal(t, tc.wantFrom, from)
		})
	}
}

func TestReadManagedFilesReadsThePolicyFileAndItsDropIns(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "managed-settings.json"), `{"permissions":{"deny":["Bash(terraform apply -auto-approve:*)"]}}`)
	write(t, filepath.Join(dir, "managed-settings.d", "10-guard.json"), `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"tf-guard.sh"}]}]}}`)
	write(t, filepath.Join(dir, "managed-settings.d", ".hidden.json"), `{"permissions":{"deny":["Bash(rm:*)"]}}`)
	write(t, filepath.Join(dir, "managed-settings.d", "notes.txt"), `{"permissions":{"deny":["Bash(ls:*)"]}}`)

	inv, from := selectManaged([]source{readManagedFiles(dir)})
	assert.Equal(t, managedFiles, from)
	assert.Equal(t, []string{"Bash(terraform apply -auto-approve:*)"}, inv.Permissions.Deny)
	require.Len(t, inv.Hooks, 1)
	assert.Equal(t, "tf-guard.sh", inv.Hooks[0].Command)

	assert.Equal(t, source{name: managedFiles}, readManagedFiles(""))
	assert.Equal(t, source{name: managedFiles}, readManagedFiles(t.TempDir()))
}

func TestManagedTurnsOnAPlugin(t *testing.T) {
	plugins := func(enabled string) source {
		return source{name: managedFiles, docs: [][]byte{[]byte(`{"enabledPlugins":` + enabled + `}`)}}
	}
	for _, tc := range []struct {
		name    string
		sources []source
		want    bool
	}{
		{"on", []source{plugins(`{"dram@dram":true}`)}, true},
		{"off", []source{plugins(`{"dram@dram":false}`)}, false},
		{"another plugin", []source{plugins(`{"other@dram":true}`)}, false},
		{"no source", []source{{name: managedFiles}}, false},
		{"merged, the higher turns it on", []source{{name: managedServer, docs: [][]byte{[]byte(`{"managedSourcesBehavior":"merge","enabledPlugins":{"dram@dram":true}}`)}}, plugins(`{"dram@dram":false}`)}, true},
		{"merged, the higher turns it off", []source{{name: managedServer, docs: [][]byte{[]byte(`{"managedSourcesBehavior":"merge","enabledPlugins":{"dram@dram":false}}`)}}, plugins(`{"dram@dram":true}`)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inv, _ := selectManaged(tc.sources)
			assert.Equal(t, tc.want, inv.TurnsOn("dram@dram"))
		})
	}
}

func TestManagedNamesADirectoryMarketplace(t *testing.T) {
	inv, _ := selectManaged([]source{{name: managedFiles, docs: [][]byte{[]byte(`{"extraKnownMarketplaces":{
		"dram":{"source":{"source":"directory","path":"/opt/dram"}},
		"acme":{"source":{"source":"github","repo":"acme/plugins"}}}}`)}}})
	assert.Equal(t, "/opt/dram", inv.MarketplaceDir("dram"))
	assert.Empty(t, inv.MarketplaceDir("acme"))
	assert.Empty(t, inv.MarketplaceDir("other"))
}

func TestReadManagedFilesIsUnreadableOverTheCap(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "managed-settings.json"), `{"env":{"X":"`+strings.Repeat("x", maxFileBytes)+`"}}`)
	assert.ErrorIs(t, readManagedFiles(dir).err, errTooLarge)
}

func TestReadServerCacheSkipsACacheClaudeCodeExpired(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "remote-settings.json")
	write(t, path, `{"permissions":{"deny":["Bash(a:*)"]}}`)
	now := time.Now()

	assert.Len(t, readServerCache(root, now).docs, 1)

	old := now.Add(-serverCacheAge - time.Minute)
	require.NoError(t, os.Chtimes(path, old, old))
	assert.Equal(t, source{name: managedServer}, readServerCache(root, now))
	assert.Equal(t, source{name: managedServer}, readServerCache("", now))
}

func TestManagedForPrefersTheAccountsServerCache(t *testing.T) {
	files := t.TempDir()
	write(t, filepath.Join(files, "managed-settings.json"), `{"permissions":{"deny":["Bash(b:*)"]}}`)
	m := Managed{machine: []source{readManagedFiles(files)}}

	cached := t.TempDir()
	write(t, filepath.Join(cached, "remote-settings.json"), `{"permissions":{"deny":["Bash(a:*)"]}}`)
	inv, from := m.For(cached)
	assert.Equal(t, managedServer, from)
	assert.Equal(t, []string{"Bash(a:*)"}, inv.Permissions.Deny)

	inv, from = m.For(t.TempDir())
	assert.Equal(t, managedFiles, from)
	assert.Equal(t, []string{"Bash(b:*)"}, inv.Permissions.Deny)
}
