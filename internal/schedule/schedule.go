// Package schedule installs, inspects and removes the background run on
// macOS, Linux and Windows.
package schedule

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
)

// A schedule starts a short `run --scheduled` pass on an interval instead of
// keeping a process alive.
const (
	launchdLabel = "io.infracost.dram.background-run"
	systemdUnit  = "dram-background-run"
	windowsTask  = `\Infracost\Dram background run`
	logSize      = 1 << 20
)

// runTool runs a scheduler tool and returns its standard output, or, when it
// fails, its standard output and error together for the message. A warning a
// tool prints on success is not output: crontab -l's would otherwise become a
// line of the crontab written back.
var runTool = func(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
	c := exec.CommandContext(ctx, name, args...) // #nosec G204 -- fixed OS scheduler tools; arguments are passed without a shell
	if stdin != nil {
		c.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	if err := c.Run(); err != nil {
		return append(stdout.Bytes(), stderr.Bytes()...), err
	}
	return stdout.Bytes(), nil
}

var lookTool = exec.LookPath

// launchctl bootout can return before launchd has finished unloading the job,
// and bootstrapping the label again in that window fails.
var (
	launchdUnloadTimeout = 10 * time.Second
	launchdPoll          = 100 * time.Millisecond
)

// ErrNoSystemd is a Linux machine without a systemd user session, such as a
// container, a Codespace or WSL without systemd.
var ErrNoSystemd = errors.New("no systemd user session is available; scheduled runs need systemd (on WSL, enable systemd in /etc/wsl.conf)")

var goos = runtime.GOOS

type Options struct {
	Executable string
	Interval   time.Duration
	// PATH for the scheduled process. launchd and systemd start with a minimal
	// PATH, while npm-installed agents need `node` from the user's shell PATH.
	Path string
	// Env holds more NAME=value pairs for the scheduled process: the
	// telemetry opt-outs set in the person's shell, which the scheduler
	// would otherwise start reviews without.
	Env []string
}

// environment is what the scheduled process gets beyond the scheduler's own
// minimal environment, as NAME=value pairs.
func (o Options) environment() []string {
	var env []string
	if o.Path != "" {
		env = append(env, "PATH="+o.Path)
	}
	return append(env, o.Env...)
}

// scheduledArgv is what an installed schedule runs.
func scheduledArgv(state, cli string) []string {
	return []string{cli, "run", "--scheduled", "--state-dir", state}
}

func On(ctx context.Context, state string, o Options) (*collected.ScheduleOnResult, error) {
	if st, e := os.Stat(o.Executable); !filepath.IsAbs(o.Executable) || e != nil || st.IsDir() {
		return nil, fmt.Errorf("schedule install needs an absolute path to the dram executable")
	}
	if o.Interval < 15*time.Minute || o.Interval > 7*24*time.Hour {
		return nil, fmt.Errorf("the time between automatic reviews must be between 15 minutes and 7 days")
	}
	if _, e := os.Stat(filepath.Join(state, config.SettingsFile)); e != nil {
		return nil, fmt.Errorf("no saved settings in %s; run %s setup first", state, config.CommandName)
	}
	result := &collected.ScheduleOnResult{Platform: goos, IntervalSeconds: int64(o.Interval / time.Second), Command: scheduledArgv(state, o.Executable), Log: filepath.Join(config.ServiceDir(state), "service.log")}
	var err error
	switch goos {
	case "darwin":
		err = installLaunchd(ctx, state, o, result)
	case "windows":
		err = installTaskScheduler(ctx, state, o, result)
	default:
		err = installLinux(ctx, state, o, result)
	}
	if err != nil {
		return nil, err
	}
	result.Installed = true
	return result, fsutil.AtomicJSON(installedPath(state), collected.ScheduleInstallation{InstalledAt: time.Now().UTC(), Mechanism: result.Mechanism, IntervalSeconds: result.IntervalSeconds, Command: result.Command})
}

func Off(ctx context.Context, state string) (*collected.ScheduleOffResult, error) {
	result := &collected.ScheduleOffResult{Platform: goos, Removed: []string{}}
	switch goos {
	case "darwin":
		paths, err := removeLaunchd(ctx, launchdLabel)
		if err != nil {
			return nil, err
		}
		result.Removed = append(result.Removed, paths...)
	case "windows":
		tasks, err := removeTask(ctx, windowsTask)
		if err != nil {
			return nil, err
		}
		result.Removed = append(result.Removed, tasks...)
	default:
		paths, err := removeSystemd(ctx, systemdUnit)
		if err != nil {
			return nil, err
		}
		result.Removed = append(result.Removed, paths...)
	}
	if err := os.Remove(installedPath(state)); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return result, nil
}

// Status is the scheduler's view of the installed schedule.
func Status(ctx context.Context, state string) *collected.ScheduleStatus {
	result := &collected.ScheduleStatus{Platform: goos, StateDir: state}
	var installed collected.ScheduleInstallation
	if fsutil.ReadJSON(installedPath(state), &installed) == nil {
		result.Installation, result.Installed = &installed, true
	}
	switch goos {
	case "darwin":
		domain, _ := launchdJob(ctx, launchdLabel)
		result.SchedulerLoaded = domain != ""
	case "windows":
		out, err := runTool(ctx, nil, "schtasks", "/Query", "/TN", windowsTask, "/FO", "LIST", "/V")
		result.SchedulerLoaded = err == nil
		if err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				if k, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(k) == "Next Run Time" {
					result.NextRun = strings.TrimSpace(v)
				}
			}
		}
	default:
		out, err := runTool(ctx, nil, "systemctl", "--user", "show", systemdUnit+".timer", "--property=ActiveState,NextElapseUSecRealtime")
		result.SchedulerLoaded = err == nil && strings.Contains(string(out), "ActiveState=active")
		for _, line := range strings.Split(string(out), "\n") {
			if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok && k == "NextElapseUSecRealtime" {
				result.NextRun = v
			}
		}
	}
	return result
}

func installedPath(state string) string {
	return filepath.Join(config.ServiceDir(state), "installed.json")
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// removeLaunchd unloads the job with this label and removes its plist.
func removeLaunchd(ctx context.Context, label string) ([]string, error) {
	path, err := launchAgentPath(label)
	if err != nil {
		return nil, err
	}
	if !launchdBootout(ctx, label) {
		return nil, errStillLoaded()
	}
	if err := os.Remove(path); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return []string{path}, nil
}

// removeTask deletes the scheduled task; one that is not there is not an
// error.
func removeTask(ctx context.Context, task string) ([]string, error) {
	out, err := runTool(ctx, nil, "schtasks", "/Delete", "/TN", task, "/F")
	switch {
	case err == nil:
		return []string{task}, nil
	case strings.Contains(strings.ToLower(string(out)), "cannot find"):
		return nil, nil
	}
	return nil, fmt.Errorf("schtasks /Delete failed: %s", strings.TrimSpace(string(out)))
}

// removeSystemd disables the unit's timer and removes its unit files.
func removeSystemd(ctx context.Context, unit string) ([]string, error) {
	dir, err := systemdUserDir()
	if err != nil {
		return nil, err
	}
	names := []string{unit + ".timer", unit + ".service"}
	if !slices.ContainsFunc(names, func(name string) bool { return fileExists(filepath.Join(dir, name)) }) {
		return nil, nil
	}
	_, _ = runTool(ctx, nil, "systemctl", "--user", "disable", "--now", unit+".timer")
	var removed []string
	var errs []error
	for _, name := range names {
		path := filepath.Join(dir, name)
		if err := os.Remove(path); err == nil {
			removed = append(removed, path)
		} else if !os.IsNotExist(err) {
			errs = append(errs, err)
		}
	}
	_, _ = runTool(ctx, nil, "systemctl", "--user", "daemon-reload")
	return removed, errors.Join(errs...)
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func appendLog(path, line string) error {
	if st, e := os.Stat(path); e == nil && st.Size()+int64(len(line)) > logSize {
		if e := os.Rename(path, path+".1"); e != nil {
			return e
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600) // #nosec G304 -- the service log in the state directory
	if err != nil {
		return err
	}
	_, err = f.WriteString(line)
	return errors.Join(err, f.Close())
}

func launchAgentPath(label string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", label+".plist"), nil
}

// Desktop logins use the gui domain. SSH or headless accounts have none, so
// fall back to the user domain, which runs while the user has any session.
func launchdDomains() []string {
	return []string{fmt.Sprintf("gui/%d", os.Getuid()), fmt.Sprintf("user/%d", os.Getuid())}
}

// launchdJob returns the domain launchd has the job loaded in, or "" when
// it has none. known is false when launchctl fails for a reason other than
// a missing job or domain.
func launchdJob(ctx context.Context, label string) (domain string, known bool) {
	known = true
	for _, d := range launchdDomains() {
		out, err := runTool(ctx, nil, "launchctl", "print", d+"/"+label)
		if err == nil {
			return d, true
		}
		if !strings.Contains(string(out), "Could not find") {
			known = false
		}
	}
	return "", known
}

// launchdBootout unloads the job and reports whether launchd confirmed it
// gone within launchdUnloadTimeout.
func launchdBootout(ctx context.Context, label string) bool {
	for _, domain := range launchdDomains() {
		_, _ = runTool(ctx, nil, "launchctl", "bootout", domain+"/"+label)
	}
	deadline := time.Now().Add(launchdUnloadTimeout)
	for {
		if domain, known := launchdJob(ctx, label); domain == "" && known {
			return true
		}
		if time.Now().After(deadline) || sleep(ctx, launchdPoll) != nil {
			return false
		}
	}
}

func errStillLoaded() error {
	return fmt.Errorf("launchd still has automatic reviews loaded after %s and may unload it later; check it with `%s schedule` and try again", launchdUnloadTimeout, config.CommandName)
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func launchdPlist(state string, o Options) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>` + launchdLabel + `</string>
  <key>ProgramArguments</key>
  <array>
`)
	for _, a := range scheduledArgv(state, o.Executable) {
		b.WriteString("    <string>" + xmlEscape(a) + "</string>\n")
	}
	b.WriteString(`  </array>
  <key>StartInterval</key><integer>` + strconv.FormatInt(int64(o.Interval/time.Second), 10) + `</integer>
  <key>RunAtLoad</key><true/>
  <key>ProcessType</key><string>Background</string>
  <key>LowPriorityIO</key><true/>
  <key>Umask</key><integer>63</integer>
`)
	if env := o.environment(); len(env) > 0 {
		b.WriteString("  <key>EnvironmentVariables</key><dict>")
		for _, kv := range env {
			name, value, _ := strings.Cut(kv, "=")
			b.WriteString("<key>" + xmlEscape(name) + "</key><string>" + xmlEscape(value) + "</string>")
		}
		b.WriteString("</dict>\n")
	}
	for _, key := range []string{"StandardOutPath", "StandardErrorPath"} {
		b.WriteString("  <key>" + key + "</key><string>" + xmlEscape(filepath.Join(config.ServiceDir(state), "launchd.log")) + "</string>\n")
	}
	b.WriteString("</dict>\n</plist>\n")
	return b.String()
}

func installLaunchd(ctx context.Context, state string, o Options, result *collected.ScheduleOnResult) error {
	path, err := launchAgentPath(launchdLabel)
	if err != nil {
		return err
	}
	plist := []byte(launchdPlist(state, o))
	result.Mechanism, result.Files = "launchd", []string{path}
	if err := os.MkdirAll(config.ServiceDir(state), 0700); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil { // #nosec G301 -- the standard LaunchAgents directory
		return err
	}
	// An unchanged job is left alone, so a run in progress isn't stopped.
	if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, plist) { // #nosec G304 -- the fixed LaunchAgents path for our label
		if domain, _ := launchdJob(ctx, launchdLabel); domain != "" {
			result.Domain = domain
			return nil
		}
	}
	// A stop between unloading the old job and loading the new one would
	// leave neither, so the sequence runs to its end.
	ctx = context.WithoutCancel(ctx)
	if !launchdBootout(ctx, launchdLabel) {
		return errStillLoaded()
	}
	if err := os.WriteFile(path, plist, 0644); err != nil { // #nosec G306 -- launchd job definitions are world-readable by convention
		_ = os.Remove(path)
		_ = os.Remove(installedPath(state))
		return fmt.Errorf("%w; automatic reviews are off", err)
	}
	failures := []string{}
	for _, domain := range launchdDomains() {
		out, err := runTool(ctx, nil, "launchctl", "bootstrap", domain, path)
		if err == nil {
			result.Domain = domain
			return nil
		}
		failures = append(failures, domain+": "+strings.TrimSpace(string(out)))
	}
	// bootstrap can fail and still load the job, e.g. "Operation already in progress".
	domain, known := launchdJob(ctx, launchdLabel)
	if domain != "" {
		result.Domain = domain
		return nil
	}
	if !known {
		return fmt.Errorf("launchctl bootstrap failed (%s), and launchd's state couldn't be confirmed; check it with `%s schedule`", strings.Join(failures, "; "), config.CommandName)
	}
	_ = os.Remove(path)
	_ = os.Remove(installedPath(state))
	return fmt.Errorf("launchctl bootstrap failed (%s); automatic reviews are off", strings.Join(failures, "; "))
}

// systemdUserDir is where systemd reads user units: under XDG_CONFIG_HOME,
// or ~/.config. Not os.UserConfigDir, which follows the OS running the code.
func systemdUserDir() (string, error) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "systemd", "user"), nil
}

func systemdQuote(s string) string {
	return strconv.Quote(strings.ReplaceAll(strings.ReplaceAll(s, "%", "%%"), "$", "$$"))
}

func systemdUnits(state string, o Options) (string, string) {
	argv := scheduledArgv(state, o.Executable)
	quoted := make([]string, 0, len(argv))
	for _, a := range argv {
		quoted = append(quoted, systemdQuote(a))
	}
	service := "[Unit]\nDescription=Dram background run\n\n[Service]\nType=oneshot\nExecStart=" + strings.Join(quoted, " ") + "\nUMask=0077\nNice=10\nIOSchedulingClass=idle\n"
	for _, kv := range o.environment() {
		service += "Environment=" + systemdQuote(kv) + "\n"
	}
	seconds := strconv.FormatInt(int64(o.Interval/time.Second), 10)
	timer := "[Unit]\nDescription=Dram background run timer\n\n[Timer]\nOnStartupSec=5min\nOnUnitActiveSec=" + seconds + "s\nAccuracySec=5min\nRandomizedDelaySec=5min\n\n[Install]\nWantedBy=timers.target\n"
	return service, timer
}

func systemdUserAvailable(ctx context.Context) bool {
	if _, err := lookTool("systemctl"); err != nil {
		return false
	}
	_, err := runTool(ctx, nil, "systemctl", "--user", "show-environment")
	return err == nil
}

// installLinux installs and enables the systemd timer.
func installLinux(ctx context.Context, state string, o Options, result *collected.ScheduleOnResult) error {
	if !systemdUserAvailable(ctx) {
		return ErrNoSystemd
	}
	dir, err := systemdUserDir()
	if err != nil {
		return err
	}
	service, timer := systemdUnits(state, o)
	servicePath, timerPath := filepath.Join(dir, systemdUnit+".service"), filepath.Join(dir, systemdUnit+".timer")
	result.Mechanism, result.Files = "systemd", []string{servicePath, timerPath}
	result.Note = "User timers run while you are logged in. Run `loginctl enable-linger` to keep them running after logout."
	if err := os.MkdirAll(dir, 0755); err != nil { // #nosec G301 -- the standard systemd user unit directory
		return err
	}
	for path, text := range map[string]string{servicePath: service, timerPath: timer} {
		if err := os.WriteFile(path, []byte(text), 0644); err != nil { // #nosec G306 -- systemd unit files are world-readable by convention
			return err
		}
	}
	for _, args := range [][]string{{"--user", "daemon-reload"}, {"--user", "enable", "--now", systemdUnit + ".timer"}} {
		if out, err := runTool(ctx, nil, "systemctl", args...); err != nil {
			return fmt.Errorf("systemctl %s failed: %s", strings.Join(args, " "), strings.TrimSpace(string(out)))
		}
	}
	return nil
}

func taskSchedulerXML(state string, o Options, user string, start time.Time) string {
	argv := scheduledArgv(state, o.Executable)[1:]
	args := make([]string, 0, len(argv))
	for _, a := range argv {
		args = append(args, windowsQuote(a))
	}
	minutes := int(o.Interval / time.Minute)
	userXML := ""
	if user != "" {
		userXML = "<UserId>" + xmlEscape(user) + "</UserId>"
	}
	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>Dram background run. Runs one bounded pass from the saved settings.</Description></RegistrationInfo>
  <Triggers>
    <LogonTrigger><Enabled>true</Enabled>` + userXML + `<Delay>PT5M</Delay></LogonTrigger>
    <TimeTrigger><Enabled>true</Enabled><StartBoundary>` + start.Format("2006-01-02T15:04:05") + `</StartBoundary><Repetition><Interval>PT` + strconv.Itoa(minutes) + `M</Interval><StopAtDurationEnd>false</StopAtDurationEnd></Repetition></TimeTrigger>
  </Triggers>
  <Principals><Principal id="Author">` + userXML + `<LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal></Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <StartWhenAvailable>true</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>true</RunOnlyIfNetworkAvailable>
    <IdleSettings><StopOnIdleEnd>false</StopOnIdleEnd><RestartOnIdle>false</RestartOnIdle></IdleSettings>
    <ExecutionTimeLimit>PT1H</ExecutionTimeLimit>
    <Hidden>true</Hidden>
    <Priority>7</Priority>
  </Settings>
  <Actions Context="Author"><Exec><Command>` + xmlEscape(o.Executable) + `</Command><Arguments>` + xmlEscape(strings.Join(args, " ")) + `</Arguments></Exec></Actions>
</Task>
`
}

// schtasks /XML expects UTF-16 when the declaration says so.
func utf16File(s string) []byte {
	var b bytes.Buffer
	b.Write([]byte{0xFF, 0xFE})
	for _, u := range utf16.Encode([]rune(s)) {
		b.Write(binary.LittleEndian.AppendUint16(nil, u))
	}
	return b.Bytes()
}

func installTaskScheduler(ctx context.Context, state string, o Options, result *collected.ScheduleOnResult) error {
	user := os.Getenv("USERNAME")
	if domain := os.Getenv("USERDOMAIN"); domain != "" && user != "" {
		user = domain + `\` + user
	}
	text := taskSchedulerXML(state, o, user, time.Now().Add(10*time.Minute))
	path := filepath.Join(config.ServiceDir(state), "task.xml")
	result.Mechanism, result.Files, result.Task = "task_scheduler", []string{path}, windowsTask
	result.Note = "Runs only while you are logged on, with your own agent logins."
	if err := os.MkdirAll(config.ServiceDir(state), 0700); err != nil {
		return err
	}
	if err := os.WriteFile(path, utf16File(text), 0600); err != nil {
		return err
	}
	if out, err := runTool(ctx, nil, "schtasks", "/Create", "/TN", windowsTask, "/XML", path, "/F"); err != nil {
		return fmt.Errorf("schtasks /Create failed: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// Log appends a timestamped line to the background run's log.
func Log(state, message string) {
	_ = AppendLog(state, time.Now().UTC().Format(time.RFC3339)+" "+message+"\n")
}

// AppendLog appends text to the background run's log, rotating it at
// 1 MiB.
func AppendLog(state, text string) error {
	return appendLog(filepath.Join(config.ServiceDir(state), "service.log"), text)
}
