//go:build windows

package ui

import "os"

// canOpenControllingTTY reports whether CONIN$ and CONOUT$ open. A
// char-device stdin is not enough: agent harnesses pass one with no console.
func canOpenControllingTTY() bool {
	in, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
	if err != nil {
		return false
	}
	_ = in.Close()
	out, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	if err != nil {
		return false
	}
	_ = out.Close()
	return true
}
