package claudeplugin

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/infracost/dram/internal/collected"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeClaude logs each call and answers the list calls from files in dir.
// An install or update copies next.json over plugins.json. The call that
// FAKE_CLAUDE_FAIL names fails.
const fakeClaude = `#!/bin/sh
echo "$*" >> "$FAKE_CLAUDE/log"
if [ "$*" = "$FAKE_CLAUDE_FAIL" ]; then echo 'rejected' >&2; exit 1; fi
case "$*" in
"plugin marketplace list --json") cat "$FAKE_CLAUDE/markets.json" ;;
"plugin list --json") cat "$FAKE_CLAUDE/plugins.json" ;;
"plugin install dram@dram --scope user"|"plugin update dram@dram --scope user") cp "$FAKE_CLAUDE/next.json" "$FAKE_CLAUDE/plugins.json" ;;
"plugin marketplace remove dram --scope user") echo '[]' > "$FAKE_CLAUDE/plugins.json" ;;
"plugin uninstall dram@dram --scope user") echo '[]' > "$FAKE_CLAUDE/plugins.json" ;;
esac
echo "$CLAUDE_CONFIG_DIR" >> "$FAKE_CLAUDE/config-dirs"
`

func TestInstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	bundle := t.TempDir()
	tests := []struct {
		name     string
		markets  string
		plugins  string
		next     string
		calls    []string
		expected collected.PluginInstallResult
	}{
		{
			name:    "fresh install",
			markets: `[]`,
			plugins: `[]`,
			next:    `[{"id":"dram@dram","enabled":true,"scope":"user","version":"1.2.0"}]`,
			calls: []string{
				"plugin marketplace list --json",
				"plugin marketplace add " + bundle,
				"plugin list --json",
				"plugin install dram@dram --scope user",
				"plugin list --json",
			},
			expected: collected.PluginInstallResult{Action: collected.PluginInstalled, Bundle: bundle, Version: "1.2.0"},
		},
		{
			name:    "update from the same bundle",
			markets: `[{"name":"dram","source":"directory","path":"` + bundle + `"}]`,
			plugins: `[{"id":"other@x","version":"9.9.9"},{"id":"dram@dram","enabled":true,"scope":"user","version":"1.1.0"}]`,
			next:    `[{"id":"dram@dram","enabled":true,"scope":"user","version":"1.2.0"}]`,
			calls: []string{
				"plugin marketplace list --json",
				"plugin marketplace update dram",
				"plugin list --json",
				"plugin update dram@dram --scope user",
				"plugin list --json",
			},
			expected: collected.PluginInstallResult{Action: collected.PluginUpdated, Bundle: bundle, PreviousVersion: "1.1.0", Version: "1.2.0"},
		},
		{
			name:    "same version is current",
			markets: `[{"name":"dram","source":"directory","path":"` + bundle + `"}]`,
			plugins: `[{"id":"dram@dram","enabled":true,"scope":"user","version":"1.2.0"}]`,
			next:    `[{"id":"dram@dram","enabled":true,"scope":"user","version":"1.2.0"}]`,
			calls: []string{
				"plugin marketplace list --json",
				"plugin marketplace update dram",
				"plugin list --json",
				"plugin update dram@dram --scope user",
				"plugin list --json",
			},
			expected: collected.PluginInstallResult{Action: collected.PluginCurrent, Bundle: bundle, PreviousVersion: "1.2.0", Version: "1.2.0"},
		},
		{
			// Removing the marketplace uninstalls the plugin, so it installs again.
			name:    "marketplace from another path is replaced",
			markets: `[{"name":"other","source":"directory","path":"/x"},{"name":"dram","source":"directory","path":"/old/clone"}]`,
			plugins: `[{"id":"dram@dram","enabled":true,"scope":"user","version":"1.1.0"}]`,
			next:    `[{"id":"dram@dram","enabled":true,"scope":"user","version":"1.2.0"}]`,
			calls: []string{
				"plugin marketplace list --json",
				"plugin marketplace remove dram --scope user",
				"plugin marketplace add " + bundle,
				"plugin list --json",
				"plugin install dram@dram --scope user",
				"plugin list --json",
			},
			expected: collected.PluginInstallResult{Action: collected.PluginUpdated, Bundle: bundle, PreviousVersion: "1.1.0", ReplacedMarketplace: "/old/clone", Version: "1.2.0"},
		},
		{
			name:    "marketplace from a repo is replaced",
			markets: `[{"name":"dram","source":"github","repo":"infracost/dram"}]`,
			plugins: `[]`,
			next:    `[{"id":"dram@dram","enabled":true,"scope":"user","version":"1.2.0"}]`,
			calls: []string{
				"plugin marketplace list --json",
				"plugin marketplace remove dram --scope user",
				"plugin marketplace add " + bundle,
				"plugin list --json",
				"plugin install dram@dram --scope user",
				"plugin list --json",
			},
			expected: collected.PluginInstallResult{Action: collected.PluginInstalled, Bundle: bundle, ReplacedMarketplace: "infracost/dram", Version: "1.2.0"},
		},
		{
			// The plugin now loads from a new folder, so it is not current.
			name:    "replaced marketplace at the same version is updated",
			markets: `[{"name":"dram","source":"directory","path":"/old/clone"}]`,
			plugins: `[{"id":"dram@dram","enabled":true,"scope":"user","version":"0.1.0"}]`,
			next:    `[{"id":"dram@dram","enabled":true,"scope":"user","version":"0.1.0"}]`,
			calls: []string{
				"plugin marketplace list --json",
				"plugin marketplace remove dram --scope user",
				"plugin marketplace add " + bundle,
				"plugin list --json",
				"plugin install dram@dram --scope user",
				"plugin list --json",
			},
			expected: collected.PluginInstallResult{Action: collected.PluginUpdated, Bundle: bundle, PreviousVersion: "0.1.0", ReplacedMarketplace: "/old/clone", Version: "0.1.0"},
		},
		{
			name:    "a disabled plugin is reported",
			markets: `[{"name":"dram","source":"directory","path":"` + bundle + `"}]`,
			plugins: `[{"id":"dram@dram","scope":"user","version":"1.1.0"}]`,
			next:    `[{"id":"dram@dram","enabled":false,"scope":"user","version":"1.2.0"}]`,
			calls: []string{
				"plugin marketplace list --json",
				"plugin marketplace update dram",
				"plugin list --json",
				"plugin update dram@dram --scope user",
				"plugin list --json",
			},
			expected: collected.PluginInstallResult{Action: collected.PluginUpdated, Bundle: bundle, Disabled: true, PreviousVersion: "1.1.0", Version: "1.2.0"},
		},
		{
			name:    "a project-scope entry is not the user install",
			markets: `[{"name":"dram","source":"directory","path":"` + bundle + `"}]`,
			plugins: `[{"id":"dram@dram","scope":"project","version":"1.1.0"}]`,
			next:    `[{"id":"dram@dram","scope":"project","version":"1.1.0"},{"id":"dram@dram","enabled":true,"scope":"user","version":"1.2.0"}]`,
			calls: []string{
				"plugin marketplace list --json",
				"plugin marketplace update dram",
				"plugin list --json",
				"plugin install dram@dram --scope user",
				"plugin list --json",
			},
			expected: collected.PluginInstallResult{Action: collected.PluginInstalled, Bundle: bundle, Version: "1.2.0"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := withFakeClaude(t)
			writeFile(t, filepath.Join(dir, "markets.json"), tt.markets)
			writeFile(t, filepath.Join(dir, "plugins.json"), tt.plugins)
			writeFile(t, filepath.Join(dir, "next.json"), tt.next)

			r, err := Claude{}.Install(context.Background(), bundle)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, *r)
			assert.Equal(t, append([]string{"plugin list --json"}, tt.calls...), calls(t, dir))
		})
	}
}

func TestInstallWithoutClaude(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := Claude{}.Install(context.Background(), t.TempDir())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "claude is not on PATH")
}

func TestInstallReportsAFailingCall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	dir := withFakeClaude(t)
	writeFile(t, filepath.Join(dir, "claude"), "#!/bin/sh\necho 'no such marketplace' >&2\nexit 1\n")
	_, err := Claude{}.Install(context.Background(), t.TempDir())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "claude plugin list --json")
	assert.Contains(t, err.Error(), "no such marketplace")
}

func TestInstallNamesTheRemovedMarketplaceWhenTheAddFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	bundle := t.TempDir()
	dir := withFakeClaude(t)
	writeFile(t, filepath.Join(dir, "markets.json"), `[{"name":"dram","source":"directory","path":"/old/clone"}]`)
	writeFile(t, filepath.Join(dir, "plugins.json"), `[{"id":"dram@dram","enabled":true,"scope":"user","version":"1.1.0"}]`)
	t.Setenv("FAKE_CLAUDE_FAIL", "plugin marketplace add "+bundle)

	_, err := Claude{}.Install(context.Background(), bundle)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "rejected")
	assert.Contains(t, err.Error(), "claude plugin marketplace add /old/clone\n  claude plugin install dram@dram")
}

func TestInstallGivesNoAddCommandForAnUnknownSource(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	bundle := t.TempDir()
	dir := withFakeClaude(t)
	writeFile(t, filepath.Join(dir, "markets.json"), `[{"name":"dram","source":"npm"}]`)
	writeFile(t, filepath.Join(dir, "plugins.json"), `[]`)
	t.Setenv("FAKE_CLAUDE_FAIL", "plugin marketplace add "+bundle)

	_, err := Claude{}.Install(context.Background(), bundle)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Run dram setup again.")
	assert.NotContains(t, err.Error(), "another source")
}

func TestInstalledListsOnlyBundles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	opts := brewOpts
	t.Cleanup(func() { brewOpts = opts })
	brew := makeBundle(t, filepath.Join(t.TempDir(), "libexec"), "release")
	brewOpts = []string{brew, filepath.Join(t.TempDir(), "missing")}

	assert.Equal(t, []string{brew}, Installed())
}

func TestInstallFailsWhenTheListShowsNoPluginAfterward(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	bundle := t.TempDir()
	dir := withFakeClaude(t)
	writeFile(t, filepath.Join(dir, "markets.json"), `[]`)
	writeFile(t, filepath.Join(dir, "plugins.json"), `[]`)
	writeFile(t, filepath.Join(dir, "next.json"), `[]`)

	_, err := Claude{}.Install(context.Background(), bundle)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "shows no dram@dram")
}

func TestFindBundle(t *testing.T) {
	tests := []struct {
		name string
		// layout returns the running executable and the bundle expected, or "" for none.
		layout func(t *testing.T, home string) (string, string)
	}{
		{
			name: "inside a bundle",
			layout: func(t *testing.T, _ string) (string, string) {
				root := makeBundle(t, t.TempDir(), "release")
				resolved, err := filepath.EvalSymlinks(root)
				require.NoError(t, err)
				return filepath.Join(root, "plugin", "bin", "dram"), resolved
			},
		},
		{
			name: "symlink into a bundle",
			layout: func(t *testing.T, _ string) (string, string) {
				root := makeBundle(t, t.TempDir(), "release")
				link := filepath.Join(t.TempDir(), "dram")
				require.NoError(t, os.Symlink(filepath.Join(root, "plugin", "bin", "dram"), link))
				resolved, err := filepath.EvalSymlinks(root)
				require.NoError(t, err)
				return link, resolved
			},
		},
		{
			name: "homebrew opt link is kept over the versioned folder",
			layout: func(t *testing.T, _ string) (string, string) {
				cellar, err := filepath.EvalSymlinks(makeBundle(t, filepath.Join(t.TempDir(), "Cellar", "dram", "1.2.0", "libexec"), "release"))
				require.NoError(t, err)
				opt := filepath.Join(t.TempDir(), "opt", "dram", "libexec")
				require.NoError(t, os.MkdirAll(filepath.Dir(opt), 0o750))
				require.NoError(t, os.Symlink(cellar, opt))
				brewOpts = []string{opt}
				return filepath.Join(cellar, "plugin", "bin", "dram"), opt
			},
		},
		{
			name: "a clone of the repository",
			layout: func(t *testing.T, _ string) (string, string) {
				root, err := filepath.EvalSymlinks(makeBundle(t, t.TempDir(), "dev build"))
				require.NoError(t, err)
				return writeExe(t, filepath.Join(root, "bin", "dram"), "dev build"), root
			},
		},
		{
			name: "copy of the install.sh bundle",
			layout: func(t *testing.T, home string) (string, string) {
				root := makeBundle(t, filepath.Join(home, ".local", "share", "dram"), "release")
				return writeExe(t, filepath.Join(t.TempDir(), "dram"), "release"), root
			},
		},
		{
			name: "copy that differs from the install.sh bundle",
			layout: func(t *testing.T, home string) (string, string) {
				makeBundle(t, filepath.Join(home, ".local", "share", "dram"), "old release")
				return writeExe(t, filepath.Join(t.TempDir(), "dram"), "dev build"), ""
			},
		},
		{
			name: "bin folder without a marketplace",
			layout: func(t *testing.T, _ string) (string, string) {
				return writeExe(t, filepath.Join(t.TempDir(), "plugin", "bin", "dram"), "dev build"), ""
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			opts := brewOpts
			brewOpts = nil
			t.Cleanup(func() { executable, brewOpts = os.Executable, opts })
			self, expected := tt.layout(t, home)
			executable = func() (string, error) { return self, nil }

			root, err := FindBundle()
			if expected == "" {
				assert.ErrorIs(t, err, ErrNoBundle)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, expected, root)
		})
	}
}

func TestRemove(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	dir := withFakeClaude(t)
	writeFile(t, filepath.Join(dir, "plugins.json"), `[{"id":"dram@dram","enabled":true,"scope":"user","version":"1.2.0"}]`)
	assert.True(t, Claude{}.Enabled(context.Background()))
	require.NoError(t, Claude{}.Remove(context.Background()))
	assert.False(t, Claude{}.Enabled(context.Background()))
	// Nothing at user scope is nothing to remove, whatever another scope holds.
	writeFile(t, filepath.Join(dir, "plugins.json"), `[{"id":"dram@dram","enabled":true,"scope":"project","version":"1.2.0"}]`)
	require.NoError(t, Claude{}.Remove(context.Background()))
	assert.Equal(t, []string{"plugin list --json", "plugin list --json", "plugin uninstall dram@dram --scope user", "plugin list --json", "plugin list --json"}, calls(t, dir))
}

// A notice before the list doesn't hide the plugin.
func TestEnabledReadsPastANotice(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	dir := withFakeClaude(t)
	writeFile(t, filepath.Join(dir, "plugins.json"), "\x1b[33m[notice]\x1b[0m A new version is available [2.2.0].\n"+`[{"id":"dram@dram","enabled":true,"scope":"user","version":"1.2.0"}]`)
	assert.True(t, Claude{}.Enabled(context.Background()))
}

// Claude Code's default folder is named by leaving the variable out, however
// the folder's path is written; any other folder is named with it.
func TestConfigDirReachesClaude(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	dir := withFakeClaude(t)
	writeFile(t, filepath.Join(dir, "plugins.json"), `[]`)
	actual := t.TempDir()
	home := filepath.Join(t.TempDir(), "home")
	require.NoError(t, os.Symlink(actual, home))
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "/from/the/shell")
	require.NoError(t, os.MkdirAll(filepath.Join(actual, ".claude"), 0o750))
	resolved, err := filepath.EvalSymlinks(filepath.Join(actual, ".claude"))
	require.NoError(t, err)
	binary := filepath.Join(dir, "claude")

	Claude{Binary: binary, ConfigDir: resolved}.Enabled(context.Background())
	Claude{Binary: binary, ConfigDir: filepath.Join(home, ".claude-work")}.Enabled(context.Background())
	Claude{Binary: binary}.Enabled(context.Background())
	b, err := os.ReadFile(filepath.Join(dir, "config-dirs")) // #nosec G304 -- a test temp file
	require.NoError(t, err)
	assert.Equal(t, []string{"", filepath.Join(home, ".claude-work"), "/from/the/shell"}, strings.Split(strings.TrimSuffix(string(b), "\n"), "\n"))
}

func withFakeClaude(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "claude"), fakeClaude)
	require.NoError(t, os.Chmod(filepath.Join(dir, "claude"), 0o755)) // #nosec G302 -- a test script must be executable
	t.Setenv("PATH", dir+string(os.PathListSeparator)+"/usr/bin:/bin")
	t.Setenv("FAKE_CLAUDE", dir)
	stubManaged(t, false)
	return dir
}

// stubManaged stands in for the machine's managed settings.
func stubManaged(t *testing.T, on bool) {
	t.Helper()
	saved := Managed
	t.Cleanup(func() { Managed = saved })
	Managed = func(string) bool { return on }
}

// Managed settings that turn the plugin on report it on with no user-scope
// copy, and a user-scope copy beside them still shows.
func TestEnabledWhenManagedSettingsTurnItOn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	dir := withFakeClaude(t)
	writeFile(t, filepath.Join(dir, "plugins.json"), `[]`)
	assert.False(t, Claude{}.Enabled(context.Background()))
	stubManaged(t, true)
	assert.True(t, Claude{}.Enabled(context.Background()))
	has, err := Claude{}.UserCopy(context.Background())
	require.NoError(t, err)
	assert.False(t, has)
	writeFile(t, filepath.Join(dir, "plugins.json"), `[{"id":"dram@dram","enabled":false,"scope":"user","version":"1.2.0"}]`)
	has, err = Claude{}.UserCopy(context.Background())
	require.NoError(t, err)
	assert.True(t, has)
	writeFile(t, filepath.Join(dir, "plugins.json"), `not a list`)
	_, err = Claude{}.UserCopy(context.Background())
	assert.Error(t, err)
}

func calls(t *testing.T, dir string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "log")) // #nosec G304 -- a test temp file
	require.NoError(t, err)
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func makeBundle(t *testing.T, root, exe string) string {
	t.Helper()
	writeFile(t, filepath.Join(root, ".claude-plugin", "marketplace.json"), `{}`)
	writeFile(t, filepath.Join(root, "plugin", ".claude-plugin", "plugin.json"), `{}`)
	writeExe(t, filepath.Join(root, "plugin", "bin", "dram"), exe)
	return root
}

func writeExe(t *testing.T, path, contents string) string {
	t.Helper()
	writeFile(t, path, contents)
	return path
}

func writeFile(t *testing.T, path, contents string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, []byte(contents), 0o600))
}

// A notice line that itself starts with a bracket is not the list.
func TestFromListSkipsANoticeThatStartsWithABracket(t *testing.T) {
	list := `[{"id":"dram@dram","enabled":true,"scope":"user","version":"1.2.0"}]`
	assert.Equal(t, list, string(fromList([]byte("[notice] A new version is available [2.2.0].\n"+list))))
}

// A clone is used only when the folder is the person's own and closed to
// everyone else, so a build in a shared folder can't pick up another
// person's plugin.
func TestOwnFolderRefusesAFolderAnyoneCanWriteTo(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("mode bits")
	}
	dir := t.TempDir()
	require.True(t, ownFolder(dir))
	require.NoError(t, os.Chmod(dir, 0o777)) // #nosec G302 -- the case under test
	assert.False(t, ownFolder(dir))
	assert.False(t, ownFolder(filepath.Join(dir, "missing")))
}
