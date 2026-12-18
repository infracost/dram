package claudeplugin

// ownFolder is always true on Windows, where a folder's access is not in its
// mode bits.
func ownFolder(string) bool { return true }
