package inventory

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows/registry"
)

func TestReadRegistryReadsTheSettingsValue(t *testing.T) {
	const path = `SOFTWARE\dram-test`
	k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = k.Close()
		_ = registry.DeleteKey(registry.CURRENT_USER, path)
	})

	assert.Equal(t, source{name: managedHKCU}, readRegistry(managedHKCU, registry.CURRENT_USER, path))

	require.NoError(t, k.SetExpandStringValue("Settings", `{"permissions":{"deny":["Bash(terraform apply -auto-approve:*)"]}}`))
	inv, from := selectManaged([]source{readRegistry(managedHKCU, registry.CURRENT_USER, path)})
	assert.Equal(t, managedHKCU, from)
	assert.Equal(t, []string{"Bash(terraform apply -auto-approve:*)"}, inv.Permissions.Deny)

	assert.Equal(t, source{name: managedHKLM}, readRegistry(managedHKLM, registry.CURRENT_USER, `SOFTWARE\dram-test-absent`))
}
