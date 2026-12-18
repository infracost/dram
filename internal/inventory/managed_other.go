//go:build !darwin && !windows

package inventory

// osSources is empty: Linux has only the managed files.
func osSources() (high, low []source) { return nil, nil }
