package inventory

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const profileFixture = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>permissions</key>
	<dict>
		<key>deny</key>
		<array><string>Bash(terraform apply -auto-approve:*)</string></array>
	</dict>
	<key>hooks</key>
	<dict>
		<key>PreToolUse</key>
		<array><dict>
			<key>matcher</key><string>Bash</string>
			<key>hooks</key>
			<array><dict>
				<key>type</key><string>command</string>
				<key>command</key><string>tf-guard.sh</string>
			</dict></array>
		</dict></array>
	</dict>
</dict>
</plist>
`

func TestReadProfileConvertsThePlistWithPlutil(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, profilePlist), profileFixture)

	inv, from := selectManaged([]source{readProfile(dir, "dana")})
	assert.Equal(t, managedProfile, from)
	assert.Equal(t, []string{"Bash(terraform apply -auto-approve:*)"}, inv.Permissions.Deny)
	require.Len(t, inv.Hooks, 1)
	assert.Equal(t, Hook{Event: "PreToolUse", Matcher: "Bash", Type: "command", Command: "tf-guard.sh"}, inv.Hooks[0])
}

func TestReadProfilePrefersTheUsersProfile(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, profilePlist), `<plist version="1.0"><dict><key>model</key><string>machine</string></dict></plist>`)
	write(t, filepath.Join(dir, "dana", profilePlist), `<plist version="1.0"><dict><key>model</key><string>user</string></dict></plist>`)

	inv, _ := selectManaged([]source{readProfile(dir, "dana")})
	assert.Equal(t, "user", inv.Model)
	inv, _ = selectManaged([]source{readProfile(dir, "../dana")})
	assert.Equal(t, "machine", inv.Model)
	assert.Equal(t, source{name: managedProfile}, readProfile(t.TempDir(), "dana"))
}

func TestReadProfileIsUnreadableWhenPlutilFails(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, profilePlist), "not a plist")
	saved := plistJSON
	t.Cleanup(func() { plistJSON = saved })
	plistJSON = func(context.Context, string) ([]byte, error) { return nil, errors.New("exit status 1") }

	_, from := selectManaged([]source{readProfile(dir, "")})
	assert.Equal(t, managedUnreadable, from)
}
