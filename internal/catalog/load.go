package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/infracost/dram/internal/fsutil"
)

// Mode says when Init may ask cost.dev for prices.
type Mode int

type options struct {
	BaseURL string
	Now     func() time.Time
	// IfStale caps the fetch at staleTimeout and skips it for backoff after
	// a failure.
	IfStale bool
}

const (
	Offline Mode = iota // never fetches
	IfStale             // fetches a missing or day-old cache, briefly and at most hourly after a failure
	Always              // fetches a missing or day-old cache, whatever failed before
)

const (
	CacheFile    = "cost-dev-models.json" // in the state directory
	StampFile    = "cost-dev-models.failed"
	EnvVar       = "DRAM_CATALOG"
	maxAge       = 24 * time.Hour
	timeout      = 20 * time.Second
	staleTimeout = 5 * time.Second
	backoff      = time.Hour
	// StaleAfter is the age past which prices are shown as old.
	StaleAfter = 72 * time.Hour
)

// Stale reports whether the catalog was taken more than StaleAfter before now.
func (c *Catalog) Stale(now time.Time) bool {
	return !c.TakenAt.IsZero() && now.Sub(c.TakenAt) > StaleAfter
}

// NetworkOff reports whether DRAM_CATALOG turns off every fetch.
func NetworkOff() bool {
	return optionsFromEnv().BaseURL == ""
}

// Cached reads the catalog cached in stateDir without fetching or changing
// the Active one, or nil when there is none.
func Cached(stateDir string) *Catalog {
	if stateDir == "" {
		return nil
	}
	return readCache(filepath.Join(stateDir, CacheFile))
}

func optionsFromEnv() options {
	switch v := strings.TrimSpace(os.Getenv(EnvVar)); strings.ToLower(v) {
	case "":
		return options{BaseURL: DefaultBaseURL}
	case "off", "offline":
		return options{}
	default:
		return options{BaseURL: v}
	}
}

// unavailable is the catalog when none was fetched or cached: it prices
// nothing.
func unavailable() *Catalog {
	c := &Catalog{origin: OriginUnavailable}
	return c.build()
}

// Decode reads a catalog in the cache file's format.
func Decode(b []byte) (*Catalog, error) {
	var c Catalog
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	if len(c.Models) == 0 {
		return nil, errors.New("catalog has no models")
	}
	return c.build(), nil
}

func (c *Catalog) Encode() ([]byte, error) {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// load returns the disk cache while it is fresh, else what cost.dev returns,
// else the stale cache, else an empty catalog.
func load(ctx context.Context, dir string, o options) *Catalog {
	now := time.Now
	if o.Now != nil {
		now = o.Now
	}
	path, stamp := "", ""
	if dir != "" {
		path, stamp = filepath.Join(dir, CacheFile), filepath.Join(dir, StampFile)
	}
	cached := readCache(path)
	if cached != nil {
		// A TakenAt in the future (clock skew) is not fresh, or it would stay
		// fresh forever; nor is one with tiers still unknown.
		if age := now().Sub(cached.TakenAt); age >= 0 && age < maxAge && !cached.TiersUnknown() {
			return cached
		}
	}
	if o.BaseURL != "" && (!o.IfStale || !failedRecently(stamp, now())) {
		// The short cap applies only with a cache to fall back to.
		limit := timeout
		if o.IfStale && cached != nil {
			limit = staleTimeout
		}
		ctx, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		r, err := Fetch(ctx, http.DefaultClient, o.BaseURL, now(), cached)
		// Tiers still unknown count as a failure, or every stats read would
		// fetch again. A caller that cancels, such as on Ctrl-C, is not a
		// cost.dev failure. The deadline of a parent context is a failure.
		if err != nil || r.Catalog.TiersUnknown() {
			if o.IfStale && !errors.Is(ctx.Err(), context.Canceled) {
				writeStamp(stamp, now())
			}
		} else {
			removeStamp(stamp)
		}
		if err == nil {
			// A catalog with tiers still unknown replaces only a cache that
			// has none better. It is never fresh, so the next run asks again,
			// while commands that do not fetch still have prices.
			if r.Catalog.TiersUnknown() && cached != nil && !cached.TiersUnknown() {
				return cached
			}
			writeCache(path, r.Catalog)
			return r.Catalog
		}
	}
	if cached != nil {
		return cached
	}
	return unavailable()
}

func readCache(path string) *Catalog {
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path) // #nosec G304 -- path is under the state directory
	if err != nil {
		return nil
	}
	c, err := Decode(b)
	if err != nil {
		return nil
	}
	c.origin = OriginCache
	return c
}

// TiersUnknown reports whether any model's tier prices failed to load.
func (c *Catalog) TiersUnknown() bool {
	for _, m := range c.Models {
		if m.TiersUnknown {
			return true
		}
	}
	return false
}

func writeCache(path string, c *Catalog) {
	if path == "" {
		return
	}
	b, err := c.Encode()
	if err == nil {
		err = fsutil.AtomicBytes(path, b)
	}
	if err != nil {
		slog.Debug("price catalog cache not written", "path", path, "err", err)
	}
}

// failedRecently reports whether the stamp records a failed fetch less than
// backoff before now. A stamp in the future counts as expired.
func failedRecently(path string, now time.Time) bool {
	if path == "" {
		return false
	}
	b, err := os.ReadFile(path) // #nosec G304 -- path is under the state directory
	if err != nil {
		return false
	}
	at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(string(b)))
	if err != nil {
		return false
	}
	age := now.Sub(at)
	return age >= 0 && age < backoff
}

func writeStamp(path string, now time.Time) {
	if path == "" {
		return
	}
	if err := fsutil.AtomicBytes(path, []byte(now.UTC().Format(time.RFC3339Nano)+"\n")); err != nil {
		slog.Debug("price catalog failure stamp not written", "path", path, "err", err)
	}
}

func removeStamp(path string) {
	if path == "" {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Debug("price catalog failure stamp not removed", "path", path, "err", err)
	}
}

var (
	mu     sync.Mutex
	active *Catalog
)

// Active is the catalog Init loaded last, else an empty one.
func Active() *Catalog {
	mu.Lock()
	defer mu.Unlock()
	if active == nil {
		active = unavailable()
	}
	return active
}

// Init loads the catalog for stateDir, asking cost.dev as m allows, and makes
// it the Active one.
func Init(ctx context.Context, stateDir string, m Mode) *Catalog {
	o := optionsFromEnv()
	switch m {
	case Offline:
		o.BaseURL = ""
	case IfStale:
		o.IfStale = true
	}
	c := load(ctx, stateDir, o)
	mu.Lock()
	defer mu.Unlock()
	active = c
	return c
}
