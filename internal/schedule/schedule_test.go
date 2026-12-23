package schedule

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/testutil"
)

type fakeScheduler struct {
	out   map[string]string
	calls []string
	stdin map[string]string
	fail  map[string]string
	// loaded is whether launchd has the job: bootstrap loads it, bootout
	// unloads it.
	loaded bool
}

func useFakeScheduler(t *testing.T, tools ...string) *fakeScheduler {
	t.Helper()
	f := &fakeScheduler{out: map[string]string{}, stdin: map[string]string{}, fail: map[string]string{}}
	command, look, timeout, poll := runTool, lookTool, launchdUnloadTimeout, launchdPoll
	t.Cleanup(func() { runTool, lookTool, launchdUnloadTimeout, launchdPoll = command, look, timeout, poll })
	launchdUnloadTimeout, launchdPoll = 20*time.Millisecond, time.Millisecond
	runTool = func(_ context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
		call := name + " " + strings.Join(args, " ")
		f.calls = append(f.calls, call)
		for prefix, out := range f.fail {
			if strings.HasPrefix(call, prefix) {
				return []byte(out), fmt.Errorf("exit status 1")
			}
		}
		switch {
		case strings.HasPrefix(call, "launchctl bootout"):
			f.loaded = false
		case strings.HasPrefix(call, "launchctl bootstrap"):
			f.loaded = true
		case strings.HasPrefix(call, "launchctl print") && !f.loaded:
			return []byte("Could not find service"), fmt.Errorf("exit status 113")
		}
		if stdin != nil {
			f.stdin[name] = string(stdin)
		}
		for prefix, out := range f.out {
			if strings.HasPrefix(call, prefix) {
				return []byte(out), nil
			}
		}
		if strings.HasPrefix(call, "systemctl --user show "+systemdUnit) {
			return []byte("ActiveState=active\nNextElapseUSecRealtime=Fri 2026-10-09 12:00:00 UTC\n"), nil
		}
		return nil, nil
	}
	lookTool = func(name string) (string, error) {
		for _, tool := range tools {
			if tool == name {
				return "/usr/bin/" + name, nil
			}
		}
		return "", fmt.Errorf("not found")
	}
	return f
}

func serviceFixture(t *testing.T) (string, Options) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	state := filepath.Join(t.TempDir(), "state with space")
	if err := fsutil.AtomicJSON(filepath.Join(state, config.SettingsFile), map[string]any{"settings": map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	exe, _ := os.Executable()
	return state, Options{Executable: exe, Interval: 6 * time.Hour, Path: "/opt/node/bin:/usr/bin"}
}

func TestScheduleOnRequiresProfileAndSaneInterval(t *testing.T) {
	useFakeScheduler(t)
	state, o := serviceFixture(t)
	o.Interval = time.Minute
	if _, err := On(context.Background(), state, o); err == nil {
		t.Fatal("accepted one-minute schedule")
	}
	_ = os.Remove(filepath.Join(state, config.SettingsFile))
	o.Interval = time.Hour
	if _, err := On(context.Background(), state, o); err == nil || !strings.Contains(err.Error(), "setup") {
		t.Fatal(err)
	}
}
func TestLaunchdInstallFallsBackToUserDomainAndUninstalls(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("launchd")
	}
	f := useFakeScheduler(t)
	f.fail[fmt.Sprintf("launchctl bootstrap gui/%d", os.Getuid())] = "Bootstrap failed: 125"
	state, o := serviceFixture(t)
	r, err := On(context.Background(), state, o)
	if err != nil || r.Domain != fmt.Sprintf("user/%d", os.Getuid()) {
		t.Fatal(err, r)
	}
	path, _ := launchAgentPath(launchdLabel)
	plist, _ := os.ReadFile(path)
	for _, want := range []string{"<string>run</string>", "<string>--scheduled</string>", "<integer>21600</integer>", "/opt/node/bin:/usr/bin", "state with space"} {
		if !strings.Contains(string(plist), want) {
			t.Fatal(want, string(plist))
		}
	}
	if status := Status(context.Background(), state); !status.Installed {
		t.Fatal(status)
	}
	if _, err := Off(context.Background(), state); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("plist left behind")
	}
}

func TestLaunchdBootstrapFailureLeavesNoPlist(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("launchd")
	}
	f := useFakeScheduler(t)
	f.fail["launchctl bootstrap"] = "Bootstrap failed: 5"
	state, o := serviceFixture(t)
	if _, err := On(context.Background(), state, o); err == nil {
		t.Fatal("bootstrap failure ignored")
	}
	path, _ := launchAgentPath(launchdLabel)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("failed install left a plist")
	}
}

func TestLaunchdReinstallLeavesAnUnchangedJobAlone(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("launchd")
	}
	f := useFakeScheduler(t)
	state, o := serviceFixture(t)
	if _, err := On(context.Background(), state, o); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	r, err := On(context.Background(), state, o)
	if err != nil || r.Domain == "" {
		t.Fatal(err, r)
	}
	for _, call := range f.calls {
		if strings.HasPrefix(call, "launchctl bootout") || strings.HasPrefix(call, "launchctl bootstrap") {
			t.Fatal("reloaded an unchanged job:", f.calls)
		}
	}
}

func TestLaunchdReinstallWaitsForTheOldJobToUnload(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("launchd")
	}
	useFakeScheduler(t)
	launchdUnloadTimeout = time.Minute
	state, o := serviceFixture(t)
	fake, unloading := runTool, 0
	runTool = func(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
		call := name + " " + strings.Join(args, " ")
		switch {
		case strings.HasPrefix(call, "launchctl bootout"):
			unloading = 3
		case strings.HasPrefix(call, "launchctl print") && unloading > 0:
			unloading--
			return nil, nil
		case strings.HasPrefix(call, "launchctl bootstrap") && unloading > 0:
			return []byte("Bootstrap failed: 5: Input/output error"), fmt.Errorf("exit status 5")
		}
		return fake(ctx, stdin, name, args...)
	}
	if _, err := On(context.Background(), state, o); err != nil {
		t.Fatal(err)
	}
}

func TestLaunchdReinstallStopsWhenTheJobWontUnload(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("launchd")
	}
	f := useFakeScheduler(t)
	state, o := serviceFixture(t)
	if _, err := On(context.Background(), state, o); err != nil {
		t.Fatal(err)
	}
	f.fail["launchctl bootout"] = "Boot-out failed: 36: Operation now in progress"
	o.Interval = time.Hour
	if _, err := On(context.Background(), state, o); err == nil {
		t.Fatal("reinstalled over a job that is still loaded")
	}
	path, _ := launchAgentPath(launchdLabel)
	if plist, _ := os.ReadFile(path); !strings.Contains(string(plist), "<integer>21600</integer>") {
		t.Fatal("replaced the plist of a job that is still loaded", string(plist))
	}
	if !Status(context.Background(), state).Installed {
		t.Fatal("a job that is still loaded reads as uninstalled")
	}
}

func TestLaunchdFailedReinstallLeavesNothingInstalled(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("launchd")
	}
	f := useFakeScheduler(t)
	state, o := serviceFixture(t)
	if _, err := On(context.Background(), state, o); err != nil {
		t.Fatal(err)
	}
	f.fail["launchctl bootstrap"] = "Bootstrap failed: 5: Input/output error"
	o.Interval = time.Hour
	if _, err := On(context.Background(), state, o); err == nil || !strings.Contains(err.Error(), "automatic reviews are off") {
		t.Fatal(err)
	}
	if Status(context.Background(), state).Installed {
		t.Fatal("a failed reinstall still reads as installed")
	}
}

func TestLaunchdFailedReinstallKeepsTheRecordWhenLaunchdCantBeRead(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("launchd")
	}
	f := useFakeScheduler(t)
	state, o := serviceFixture(t)
	if _, err := On(context.Background(), state, o); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	f.fail["launchctl bootstrap"] = "Bootstrap failed: 5: Input/output error"
	o.Interval = time.Hour
	fake := runTool
	runTool = func(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
		if name == "launchctl" && args[0] == "print" && slices.ContainsFunc(f.calls, func(c string) bool { return strings.HasPrefix(c, "launchctl bootstrap") }) {
			return []byte("Operation not permitted"), fmt.Errorf("exit status 1")
		}
		return fake(ctx, stdin, name, args...)
	}
	if _, err := On(context.Background(), state, o); err == nil || !strings.Contains(err.Error(), "couldn't be confirmed") {
		t.Fatal(err)
	}
	path, _ := launchAgentPath(launchdLabel)
	if _, err := os.Stat(path); err != nil {
		t.Fatal("removed the plist without knowing the job is gone")
	}
	if _, err := os.Stat(installedPath(state)); err != nil {
		t.Fatal("removed the record without knowing the job is gone")
	}
}

func TestLaunchdBootstrapErrorThatStillLoadsTheJobIsInstalled(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("launchd")
	}
	f := useFakeScheduler(t)
	state, o := serviceFixture(t)
	fake := runTool
	runTool = func(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
		if name == "launchctl" && args[0] == "bootstrap" {
			f.loaded = true
			return []byte("Bootstrap failed: 37: Operation already in progress"), fmt.Errorf("exit status 1")
		}
		return fake(ctx, stdin, name, args...)
	}
	if _, err := On(context.Background(), state, o); err != nil {
		t.Fatal(err)
	}
	path, _ := launchAgentPath(launchdLabel)
	if _, err := os.Stat(path); err != nil {
		t.Fatal("removed the plist of a loaded job")
	}
	if !Status(context.Background(), state).Installed {
		t.Fatal("a loaded job reads as uninstalled")
	}
}

func TestLaunchdOffStopsWhenTheJobWontUnload(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("launchd")
	}
	f := useFakeScheduler(t)
	state, o := serviceFixture(t)
	if _, err := On(context.Background(), state, o); err != nil {
		t.Fatal(err)
	}
	f.fail["launchctl bootout"] = "Boot-out failed: 36: Operation now in progress"
	if _, err := Off(context.Background(), state); err == nil {
		t.Fatal("reported off while the job is still loaded")
	}
	path, _ := launchAgentPath(launchdLabel)
	if _, err := os.Stat(path); err != nil {
		t.Fatal("removed the plist of a job that is still loaded")
	}
	if !Status(context.Background(), state).Installed {
		t.Fatal("a job that is still loaded reads as uninstalled")
	}
}

func TestLaunchdReinstallThatCantWriteThePlistLeavesNothingInstalled(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("launchd")
	}
	useFakeScheduler(t)
	state, o := serviceFixture(t)
	if _, err := On(context.Background(), state, o); err != nil {
		t.Fatal(err)
	}
	path, _ := launchAgentPath(launchdLabel)
	if err := os.Chmod(path, 0400); err != nil {
		t.Fatal(err)
	}
	o.Interval = time.Hour
	if _, err := On(context.Background(), state, o); err == nil || !strings.Contains(err.Error(), "automatic reviews are off") {
		t.Fatal(err)
	}
	if Status(context.Background(), state).Installed {
		t.Fatal("a reinstall that couldn't write its plist still reads as installed")
	}
}

func TestLaunchdReinstallWaitsWhileLaunchdCantBeRead(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("launchd")
	}
	f := useFakeScheduler(t)
	state, o := serviceFixture(t)
	if _, err := On(context.Background(), state, o); err != nil {
		t.Fatal(err)
	}
	f.fail["launchctl print"] = "Operation not permitted"
	o.Interval = time.Hour
	if _, err := On(context.Background(), state, o); err == nil {
		t.Fatal("reinstalled without confirming the old job unloaded")
	}
	path, _ := launchAgentPath(launchdLabel)
	if plist, _ := os.ReadFile(path); !strings.Contains(string(plist), "<integer>21600</integer>") {
		t.Fatal("replaced the plist without confirming the old job unloaded", string(plist))
	}
}

func TestLaunchdJobTreatsAMissingDomainAsNoJob(t *testing.T) {
	f := useFakeScheduler(t)
	f.fail[fmt.Sprintf("launchctl print gui/%d", os.Getuid())] = "Could not find domain for user gui: 501"
	if domain, known := launchdJob(context.Background(), launchdLabel); domain != "" || !known {
		t.Fatal(domain, known)
	}
}

func TestSystemdUnitsAndNoSystemd(t *testing.T) {
	state, o := serviceFixture(t)
	service, timer := systemdUnits(state, o)
	if !strings.Contains(service, "Type=oneshot") || !strings.Contains(service, `state with space"`) || !strings.Contains(service, `Environment="PATH=/opt/node/bin:/usr/bin"`) || !strings.Contains(timer, "OnUnitActiveSec=21600s") {
		t.Fatal(service, timer)
	}
	if runtime.GOOS != "linux" {
		return
	}
	useFakeScheduler(t)
	if _, err := On(context.Background(), state, o); err == nil || !strings.Contains(err.Error(), "systemd") {
		t.Fatal(err)
	}
}
func TestTaskSchedulerXML(t *testing.T) {
	state, o := serviceFixture(t)
	o.Executable = `C:\Program Files\Infracost\dram.exe`
	text := taskSchedulerXML(state, o, `CORP\dev`, time.Date(2026, 10, 9, 9, 0, 0, 0, time.Local))
	for _, want := range []string{"<Interval>PT360M</Interval>", "<UserId>CORP\\dev</UserId>", "<LogonType>InteractiveToken</LogonType>", "<MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>", "<Command>C:\\Program Files\\Infracost\\dram.exe</Command>", "run --scheduled --state-dir &#34;"} {
		if !strings.Contains(text, want) {
			t.Fatal(want, text)
		}
	}
	b := utf16File(text)
	if b[0] != 0xFF || b[1] != 0xFE {
		t.Fatal("missing UTF-16 BOM")
	}
	units := make([]uint16, (len(b)-2)/2)
	for i := range units {
		units[i] = uint16(b[2+2*i]) | uint16(b[3+2*i])<<8
	}
	if string(utf16.Decode(units)) != text {
		t.Fatal("UTF-16 round trip")
	}
}

var stamp = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(\+00:00|Z)?`)

type normalizer []string

func (n normalizer) apply(s string) string {
	for i := 0; i < len(n); i += 2 {
		s = strings.ReplaceAll(s, n[i], n[i+1])
	}
	return stamp.ReplaceAllString(s, "<TIME>")
}

func encodeResult(t *testing.T, v any) string {
	t.Helper()
	var b bytes.Buffer
	if err := json.NewEncoder(&b).Encode(v); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	testutil.Golden(t, filepath.Join("testdata", "results", name), got)
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func withExecutable(r *collected.ScheduleOnResult, path string, copied, onPath bool) *collected.ScheduleOnResult {
	r.Executable, r.ExecutableCopied, r.ExecutableOnPath = path, copied, onPath
	return r
}

func setGOOS(t *testing.T, os string) {
	t.Helper()
	previous := goos
	t.Cleanup(func() { goos = previous })
	goos = os
}

func TestScheduleResultsKeepTheirJSON(t *testing.T) {
	for _, platform := range []string{"darwin", "windows", "linux-systemd"} {
		t.Run(platform, func(t *testing.T) {
			setGOOS(t, strings.TrimSuffix(platform, "-systemd"))
			f := useFakeScheduler(t, "systemctl")
			uid := os.Getuid()
			f.fail[fmt.Sprintf("launchctl bootstrap gui/%d", uid)] = "Bootstrap failed: 125"
			f.out["launchctl print"] = "\tstate = waiting\n\truns = 3\n\tlast exit code = 0\n"
			f.out["schtasks /Query"] = "Folder: \\Infracost\r\nStatus:                               Ready\r\nNext Run Time:  10/17/2026 6:00:00 PM\r\nLast Run Time:   N/A\r\nLast Result:    \r\nTask To Run: x\r\n"
			f.out["systemctl --user show "+systemdUnit] = "ActiveState=active\nNextElapseUSecRealtime=Fri 2026-10-09 12:00:00 UTC\nLastTriggerUSec=Thu 2026-10-08 12:00:00 UTC\n"
			t.Setenv("USERNAME", "dev")
			t.Setenv("USERDOMAIN", "CORP")
			state, o := serviceFixture(t)
			home, _ := os.UserHomeDir()
			n := normalizer{state, "$STATE", home, "$HOME", o.Executable, "$EXE", fmt.Sprintf("/%d", uid), "/UID"}
			ctx := context.Background()
			prefix := platform + "."

			golden(t, prefix+"status-empty.json", n.apply(encodeResult(t, Status(ctx, state))))
			r, err := On(ctx, state, o)
			if err != nil {
				t.Fatal(err)
			}
			golden(t, prefix+"install.json", n.apply(encodeResult(t, withExecutable(r, o.Executable, false, true))))
			golden(t, prefix+"installed.json", n.apply(readFile(t, filepath.Join(config.ServiceDir(state), "installed.json"))))

			golden(t, prefix+"scheduler.json", n.apply(encodeResult(t, Status(ctx, state))))

			u, err := Off(ctx, state)
			if err != nil {
				t.Fatal(err)
			}
			golden(t, prefix+"uninstall.json", n.apply(encodeResult(t, u)))
			f.fail["schtasks /Delete"] = "ERROR: The system cannot find the file specified."
			delete(f.out, "systemctl --user show "+systemdUnit)
			u, err = Off(ctx, state)
			if err != nil {
				t.Fatal(err)
			}
			golden(t, prefix+"uninstall-again.json", n.apply(encodeResult(t, u)))
		})
	}
}

func TestAToolsWarningIsNotItsOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell")
	}
	out, err := runTool(context.Background(), nil, "sh", "-c", "echo '0 * * * * backup'; echo 'crontab: warning' >&2")
	if err != nil || string(out) != "0 * * * * backup\n" {
		t.Fatalf("%q, %v", out, err)
	}
	out, err = runTool(context.Background(), nil, "sh", "-c", "echo 'bad table' >&2; exit 1")
	if err == nil || !strings.Contains(string(out), "bad table") {
		t.Fatalf("a failure keeps its message: %q, %v", out, err)
	}
}

// The scheduler starts reviews without the person's shell environment, so a
// telemetry opt-out set there is written into the job.
func TestScheduledJobCarriesTelemetryOptOuts(t *testing.T) {
	state, o := serviceFixture(t)
	o.Env = []string{"DO_NOT_TRACK=1"}
	if plist := launchdPlist(state, o); !strings.Contains(plist, "<key>PATH</key><string>/opt/node/bin:/usr/bin</string><key>DO_NOT_TRACK</key><string>1</string>") {
		t.Fatal(plist)
	}
	if service, _ := systemdUnits(state, o); !strings.Contains(service, `Environment="DO_NOT_TRACK=1"`) {
		t.Fatal(service)
	}
}
