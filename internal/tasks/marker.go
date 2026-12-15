package tasks

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/infracost/dram/internal/fsutil"
)

// markerPrefix starts every self-call marker. The rest is random per
// install, so a prompt can't be written to match it and drop its session
// from the report.
const markerPrefix = "DRAM_ANALYSIS_"

// MarkerFile holds the install's self-call marker in the state directory.
const MarkerFile = "self-call-marker"

var marker atomic.Pointer[string]

// SelfCallMarker opens every prompt Dram sends an agent, so the
// sessions those calls leave behind are recognized and left out. It is the
// install's marker once LoadSelfCallMarker has run.
func SelfCallMarker() string {
	if m := marker.Load(); m != nil {
		return *m
	}
	return markerPrefix + "UNSET"
}

// LoadSelfCallMarker uses the marker saved in state, saving a new one first
// when there is none and create is set.
func LoadSelfCallMarker(state string, create bool) error {
	path := filepath.Join(state, MarkerFile)
	b, err := os.ReadFile(path) // #nosec G304 -- a file in the state directory
	m := strings.TrimSpace(string(b))
	if err == nil && strings.HasPrefix(m, markerPrefix) && len(m) == len(markerPrefix)+32 {
		marker.Store(&m)
		return nil
	}
	if !create {
		return nil
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return err
	}
	m = markerPrefix + hex.EncodeToString(random)
	if err := fsutil.AtomicBytes(path, []byte(m+"\n")); err != nil {
		return err
	}
	marker.Store(&m)
	return nil
}
