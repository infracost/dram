package cmds

import (
	"cmp"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/registry"
	"github.com/infracost/dram/internal/schedule"
	"github.com/infracost/dram/internal/telemetry"
)

// Tests replace these, so they never read the developer's own executable or
// Claude Code config.
var (
	executablePath  = os.Executable
	claudeConfigFor = func() string { return fsutil.Absolute(claudeConfigDir()) }
)

// installState reads files only. Anything it cannot read is left at its zero
// value.
func installState(state string, now time.Time) telemetry.InstallState {
	exe, _ := executablePath()
	method := installMethodOf(exe, os.Getenv)
	s := telemetry.InstallState{
		SinceFirstSetup: sinceFirstSetup(state, now),
		ScheduleOn:      scheduleFileExists(state),
		InstallMethod:   method,
		InstallSource:   cmp.Or(telemetry.ReadMilestones(state).Source, telemetry.SourceUnknown),
		PluginInstalled: method == telemetry.InstallPlugin || dramPluginInstalled(claudeConfigFor()),
	}
	if store, err := registry.LoadStore(state); err == nil {
		s.PacksAdded = len(store.Installed)
	}
	return s
}

// scheduleFileExists is whether schedule on recorded a schedule, without
// asking the scheduler.
func scheduleFileExists(state string) bool {
	_, err := os.Stat(filepath.Join(config.ServiceDir(state), "installed.json"))
	return err == nil
}

func dramPluginInstalled(claudeDir string) bool {
	var installed struct {
		Plugins map[string]any `json:"plugins"`
	}
	if claudeDir == "" || fsutil.ReadJSON(filepath.Join(claudeDir, "plugins", "installed_plugins.json"), &installed) != nil {
		return false
	}
	for id := range installed.Plugins {
		if strings.HasPrefix(id, config.CommandName+"@") {
			return true
		}
	}
	return false
}

// installMethodOf names how exe got where it is, from its path. The path is
// never sent.
func installMethodOf(exe string, getenv func(string) string) telemetry.InstallMethod {
	if exe == "" {
		return telemetry.InstallOther
	}
	exe = filepath.Clean(exe)
	dir := filepath.Dir(exe)
	switch {
	case filepath.Base(dir) == "bin" && filepath.Base(filepath.Dir(dir)) == "plugin":
		return telemetry.InstallPlugin
	case sameFile(exe, selfInstallPath()):
		return telemetry.InstallLocalBin
	case inGoBin(dir, getenv):
		return telemetry.InstallGo
	}
	if filepath.Base(dir) == "bin" {
		if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "go.mod")); err == nil {
			return telemetry.InstallCheckout
		}
	}
	return telemetry.InstallOther
}

// selfInstallPath is where the install script and schedule on put dram.
var selfInstallPath = func() string {
	p, _ := schedule.SelfInstallPath()
	return p
}

// inGoBin is whether dir is where go install puts binaries.
func inGoBin(dir string, getenv func(string) string) bool {
	if gobin := getenv("GOBIN"); gobin != "" {
		return sameFile(dir, gobin)
	}
	paths := filepath.SplitList(getenv("GOPATH"))
	if len(paths) == 0 {
		if home, err := os.UserHomeDir(); err == nil {
			paths = []string{filepath.Join(home, "go")}
		}
	}
	for _, p := range paths {
		if p != "" && sameFile(dir, filepath.Join(p, "bin")) {
			return true
		}
	}
	return false
}

func sameFile(a, b string) bool {
	return a != "" && b != "" && fsutil.Absolute(a) == fsutil.Absolute(b)
}
