package telemetry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/infracost/dram/internal/fsutil"
)

// recIDSaltFile is never sent. The install id alone would let a receiver test
// guessable keys.
const recIDSaltFile = "recid-salt"

// RecID is a hash of a recommendation's status key and the local salt, so its
// events can be followed without saying what it was.
type RecID string

// RecIDOf makes the salt on first use, so call it only while telemetry is on.
// With no salt it is empty.
func RecIDOf(state, key string) RecID {
	salt, err := ensureRecIDSalt(state)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256([]byte(salt + "\x00" + key))
	return RecID(hex.EncodeToString(sum[:8]))
}

// ensureRecIDSalt holds a lock so two commands agree on one salt.
func ensureRecIDSalt(state string) (string, error) {
	path := filepath.Join(state, recIDSaltFile)
	if salt, ok := readSalt(path); ok {
		return salt, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	release, err := fsutil.Lock(ctx, path+".lock")
	if err != nil {
		return "", err
	}
	defer release()
	if salt, ok := readSalt(path); ok {
		return salt, nil
	}
	salt := randomID()
	return salt, fsutil.AtomicBytes(path, []byte(salt+"\n"))
}

func readSalt(path string) (string, bool) {
	b, err := os.ReadFile(path) // #nosec G304 G703 -- the recId salt file in the state directory
	if err != nil {
		return "", false
	}
	salt := strings.TrimSpace(string(b))
	return salt, len(salt) == 32
}
