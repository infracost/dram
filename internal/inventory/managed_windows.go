package inventory

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

const policyKey = `SOFTWARE\Policies\ClaudeCode`

func osSources() (high, low []source) {
	return []source{readRegistry(managedHKLM, registry.LOCAL_MACHINE, policyKey)},
		[]source{readRegistry(managedHKCU, registry.CURRENT_USER, policyKey)}
}

// readRegistry reads the Settings value under a policy key: a REG_SZ or
// REG_EXPAND_SZ string that holds a settings JSON object.
func readRegistry(name string, root registry.Key, path string) source {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return source{name: name}
	}
	if err != nil {
		return source{name: name, err: err}
	}
	defer func() { _ = k.Close() }()
	v, _, err := k.GetStringValue("Settings")
	if errors.Is(err, registry.ErrNotExist) {
		return source{name: name}
	}
	if err != nil {
		return source{name: name, err: err}
	}
	if len(v) >= maxFileBytes {
		return source{name: name, err: errTooLarge}
	}
	return source{name: name, docs: [][]byte{[]byte(v)}}
}
