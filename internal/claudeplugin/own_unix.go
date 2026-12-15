//go:build !windows

package claudeplugin

import (
	"os"
	"syscall"
)

// ownFolder reports whether dir belongs to the current user and only they
// can add to it. A group's write access counts as theirs where the folder's
// group is the person's own, which the owner check can't tell apart, so only
// everyone's write access is refused.
func ownFolder(dir string) bool {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Getuid() && info.Mode().Perm()&0o002 == 0
}
