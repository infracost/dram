// Package packs holds the packs built into the binary. go:embed cannot reach
// a parent directory, so the embed lives here rather than in internal/pack.
package packs

import "embed"

//go:embed agent-practice
//go:embed iac
//go:embed recommend
var files embed.FS

// Roots are the embedded packs, by directory, with the source name shown in
// an error. Only packs named here are in the binary.
var Roots = map[string]string{"agent-practice": "packs/agent-practice", "iac": "packs/iac", "recommend": "packs/recommend"}

// FS is the embedded pack tree.
func FS() embed.FS { return files }
