package testutil

import (
	"time"
)

// InZone sets the local zone for a test and returns what undoes it.
func InZone(loc *time.Location) func() {
	local := time.Local
	time.Local = loc
	return func() { time.Local = local }
}

// At is an RFC 3339 timestamp; it panics if s does not parse.
func At(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		panic(err)
	}
	return t
}
