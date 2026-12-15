package cmds

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPluginInstallOutsideABundle(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	_, err := execute(t, t.TempDir(), "plugin", "install")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "can't find the release folder")
	assert.Contains(t, err.Error(), "claude plugin install dram@dram")
}
