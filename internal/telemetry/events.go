// Package telemetry sends Dram's usage events, under the consent rules that
// decide whether they are sent. Each event is built from its analytics-go
// Track function, so its name and properties are the catalog's.
package telemetry

import (
	"context"
	"regexp"
	"strings"
	"time"

	analytics "github.com/infracost/analytics-go"
)

// Event is one usage event, built by Of.
type Event struct {
	Name  analytics.EventName
	Props any
}

// Of is the event track sends with props, kept to send when the command ends.
func Of[P any](track func(context.Context, analytics.AnalyticsClient, P) error, props P) Event {
	var e Event
	_ = track(context.Background(), recorder(func(name analytics.EventName, p any) { e = Event{name, p} }), props)
	return e
}

type recorder func(analytics.EventName, any)

func (r recorder) Track(_ context.Context, name analytics.EventName, props any) error {
	r(name, props)
	return nil
}

// Enum is a catalog enum type.
type Enum interface {
	~string
	Valid() bool
}

// EnumOf is v as T, or fallback when the catalog does not list v.
func EnumOf[T Enum](v string, fallback T) T {
	if t := T(v); t.Valid() {
		return t
	}
	return fallback
}

// Ptr is v as an optional property.
func Ptr[T any](v T) *T { return &v }

// Opt is nil for a zero value, which leaves the property out.
func Opt[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}

type OS string

const (
	OSDarwin  OS = "darwin"
	OSLinux   OS = "linux"
	OSWindows OS = "windows"
	OSOther   OS = "other"
)

func OSOf(goos string) OS {
	switch v := OS(goos); v {
	case OSDarwin, OSLinux, OSWindows:
		return v
	}
	return OSOther
}

type Version string

const VersionDev Version = "dev"

var releasePattern = regexp.MustCompile(`^v?(\d+\.\d+\.\d+)$`)

// VersionOf is MAJOR.MINOR.PATCH for a release build and dev for anything
// else, such as a git describe or prerelease version.
func VersionOf(s string) Version {
	if m := releasePattern.FindStringSubmatch(strings.TrimSpace(s)); m != nil {
		return Version(m[1])
	}
	return VersionDev
}

// Client is the program that ran dram, from EnvClient.
type Client string

const (
	ClientCLI        Client = "cli"
	ClientClaudeCode Client = "claude-code"
	ClientOther      Client = "other"
)

// ClientOf is other for a wrapper not named here, so it is not counted as the
// CLI.
func ClientOf(v string) Client {
	switch c := Client(strings.ToLower(strings.TrimSpace(v))); c {
	case "", ClientCLI:
		return ClientCLI
	case ClientClaudeCode:
		return c
	}
	return ClientOther
}

// SessionBucketOf is n sessions as a bucket.
func SessionBucketOf(n int) analytics.DramRunCompletedSessionCount {
	switch {
	case n <= 0:
		return analytics.DramRunCompletedSessionCount_Zero
	case n < 10:
		return analytics.DramRunCompletedSessionCount_Under10
	case n < 50:
		return analytics.DramRunCompletedSessionCount_Under50
	case n < 200:
		return analytics.DramRunCompletedSessionCount_Under200
	}
	return analytics.DramRunCompletedSessionCount_AtLeast200
}

// PackKindOf is unknown for a kind the catalog does not list.
func PackKindOf[T Enum](kind string) T { return EnumOf(kind, T("unknown")) }

// RecKindOf is a recommendation's tag: none when it has none, and other for
// one an added pack names.
func RecKindOf[T Enum](tag string) T {
	if tag == "" {
		return T("none")
	}
	return EnumOf(tag, T("other"))
}

// RecSignalOf is a propose signal type, none when there is none.
func RecSignalOf[T Enum](typ string) T {
	if typ == "" {
		return T("none")
	}
	return EnumOf(typ, T("other"))
}

// AgeOf is the time since since as a bucket, unknown when it is not set.
func AgeOf[T Enum](since *time.Time, now time.Time) T {
	if since == nil || since.IsZero() {
		return "unknown"
	}
	const day = 24 * time.Hour
	switch d := now.Sub(*since); {
	case d < day:
		return "under-1d"
	case d < 3*day:
		return "under-3d"
	case d < 7*day:
		return "under-7d"
	case d < 14*day:
		return "under-14d"
	case d < 30*day:
		return "under-30d"
	}
	return "at-least-30d"
}

type SinceSetup string

const (
	SinceUnknown    SinceSetup = "unknown"
	SinceUnder1h    SinceSetup = "under-1h"
	SinceUnder4h    SinceSetup = "under-4h"
	SinceUnder1d    SinceSetup = "under-1d"
	SinceUnder3d    SinceSetup = "under-3d"
	SinceUnder7d    SinceSetup = "under-7d"
	SinceUnder14d   SinceSetup = "under-14d"
	SinceUnder30d   SinceSetup = "under-30d"
	SinceAtLeast30d SinceSetup = "at-least-30d"
)

// SinceSetupOf is unknown when no setup was recorded.
func SinceSetupOf(first *time.Time, now time.Time) SinceSetup {
	if first == nil {
		return SinceUnknown
	}
	const day = 24 * time.Hour
	switch d := now.Sub(*first); {
	case d < time.Hour:
		return SinceUnder1h
	case d < 4*time.Hour:
		return SinceUnder4h
	case d < day:
		return SinceUnder1d
	case d < 3*day:
		return SinceUnder3d
	case d < 7*day:
		return SinceUnder7d
	case d < 14*day:
		return SinceUnder14d
	case d < 30*day:
		return SinceUnder30d
	}
	return SinceAtLeast30d
}

// SinceSetupBefore is for an install known only to be set up before bound:
// only the open-ended bucket can be told from that.
func SinceSetupBefore(bound time.Time, now time.Time) SinceSetup {
	if SinceSetupOf(&bound, now) == SinceAtLeast30d {
		return SinceAtLeast30d
	}
	return SinceUnknown
}

// InstallState is sent with every event. It holds no path or pack id.
type InstallState struct {
	SinceFirstSetup SinceSetup    `json:"sinceFirstSetup"`
	ScheduleOn      bool          `json:"scheduleOn"`
	PacksAdded      int           `json:"packsAdded"`
	PluginInstalled bool          `json:"pluginInstalled"`
	InstallMethod   InstallMethod `json:"installMethod"`
	InstallSource   InstallSource `json:"installSource"`
}

// InstallSource is where the person found Dram: a short lowercase name such
// as docs or site.
type InstallSource string

const (
	SourceUnknown InstallSource = "unknown"
	SourceOther   InstallSource = "other"
)

var sourcePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// InstallSourceOf is v as a source, other when it is not a short name, and
// empty when v is.
func InstallSourceOf(v string) InstallSource {
	v = strings.ToLower(strings.TrimSpace(v))
	switch {
	case v == "":
		return ""
	case sourcePattern.MatchString(v):
		return InstallSource(v)
	}
	return SourceOther
}

type InstallMethod string

const (
	InstallPlugin InstallMethod = "plugin"
	// InstallLocalBin is where the install script and schedule on put dram.
	InstallLocalBin InstallMethod = "local-bin"
	InstallGo       InstallMethod = "go"
	InstallCheckout InstallMethod = "checkout"
	InstallOther    InstallMethod = "other"
)
