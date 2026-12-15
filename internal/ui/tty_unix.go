//go:build !windows

package ui

import "os"

// canOpenControllingTTY reports whether /dev/tty can be opened.
func canOpenControllingTTY() bool {
	f, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}
