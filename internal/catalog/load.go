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

const (
	CacheFile = "cost-dev-models.json" // in the state directory
	EnvVar    = "DRAM_CATALOG"
	maxAge    = 24 * time.Hour
	timeout   = 20 * time.Second
)

type options struct {
	BaseURL string
	Now     func() time.Time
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
	path := ""
	if dir != "" {
		path = filepath.Join(dir, CacheFile)
	}
	cached := readCache(path)
	if cached != nil {
		// A TakenAt in the future (clock skew) is not fresh, or it would stay
		// fresh forever; nor is one with tiers still unknown.
		if age := now().Sub(cached.TakenAt); age >= 0 && age < maxAge && !cached.tiersUnknown() {
			return cached
		}
	}
	if o.BaseURL != "" {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		if r, err := Fetch(ctx, http.DefaultClient, o.BaseURL, now(), cached); err == nil {
			// A catalog with tiers still unknown replaces only a cache that
			// has none better. It is never fresh, so the next run asks again,
			// while commands that do not fetch still have prices.
			if !r.Catalog.tiersUnknown() || cached == nil || cached.tiersUnknown() {
				writeCache(path, r.Catalog)
			}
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

func (c *Catalog) tiersUnknown() bool {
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

// Init loads the catalog for stateDir, asking cost.dev only when fetch is
// set, and makes it the Active one.
func Init(ctx context.Context, stateDir string, fetch bool) *Catalog {
	o := optionsFromEnv()
	if !fetch {
		o.BaseURL = ""
	}
	c := load(ctx, stateDir, o)
	mu.Lock()
	defer mu.Unlock()
	active = c
	return c
}
