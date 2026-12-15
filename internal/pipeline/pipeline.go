// Package pipeline collects agent history into reports, reviews them and
// keeps the results in the state directory.
package pipeline

import "github.com/infracost/dram/internal/fsutil"

// StateDir is the handle on one state directory: it collects, reviews
// and saves reports there.
type StateDir struct{ Path string }

// New returns the StateDir at path, made absolute once so methods can use
// Path as is.
func New(path string) *StateDir { return &StateDir{Path: fsutil.Absolute(path)} }
