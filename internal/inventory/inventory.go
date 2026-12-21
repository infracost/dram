// Package inventory lists what a person has set up in their agents:
// instruction files, skills, slash commands, subagents, plugins, MCP
// servers, hooks, permissions and model settings. Text is capped and
// redacted.
package inventory

import (
	"bufio"
	"cmp"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/sessions"
)

// Entry is one skill, command or subagent.
type Entry struct {
	Name        string
	Description string
	Path        string
	Body        string
	// Model, Effort and Context are the front matter; Context "fork" runs it
	// in a subagent.
	Model   string
	Effort  string
	Context string
}

// File is an instruction file such as CLAUDE.md or AGENTS.md.
type File struct {
	Path string
	Body string
}

// Hook is one configured hook: its event, and the command or prompt it runs.
type Hook struct {
	Event   string
	Matcher string
	Type    string
	Command string
}

// Permissions are the allow, ask and deny rules and the default permission
// mode.
type Permissions struct {
	Allow       []string
	Ask         []string
	Deny        []string
	DefaultMode string
}

// Inventory is what one agent config directory, or one project, has set up.
type Inventory struct {
	Instructions []File
	Skills       []Entry
	Commands     []Entry
	Agents       []Entry
	Plugins      []string
	MCPServers   []string
	Hooks        []Hook
	Permissions  Permissions
	Model        string
	Effort       string
	// Compaction is the settings that decide when a conversation is
	// compacted, by their path in the settings file, as set.
	Compaction map[string]string
	// plugins are the plugins settings turn on (true) or off (false).
	plugins map[string]bool
	// marketplaceDirs are the directory marketplaces settings add, by name.
	marketplaceDirs map[string]string
}

// compactionSettings and compactionEnv are Claude Code's settings keys and
// environment variables that decide when a conversation is compacted.
var (
	compactionSettings = []string{"autoCompactEnabled", "autoCompactWindow", "idleCompaction"}
	compactionEnv      = []string{"CLAUDE_AUTOCOMPACT_PCT_OVERRIDE", "CLAUDE_CODE_AUTO_COMPACT_WINDOW", "CLAUDE_CODE_IDLE_COMPACT_MIN_TOKENS", "DISABLE_AUTO_COMPACT"}
)

const (
	maxDescription = 240
	maxRule        = 200
	maxBody        = 6000
	maxInstruction = 8000
	// maxFileBytes is how much of a file is read: enough for any body it
	// keeps, and a guard against a link to something huge.
	maxFileBytes = 256 << 10
)

// Read lists the inventory of an agent config directory: Claude Code's
// CLAUDE.md, skills, commands, agents, enabled plugins and their skills,
// settings and MCP servers, or Codex's AGENTS.md, prompts, skills and
// config.toml. A missing directory is an empty inventory.
func Read(dir string) Inventory {
	inv := Inventory{}
	if dir == "" {
		return inv
	}
	r := reader{}
	if fsutil.Tilde(dir) == dir {
		r.base = dir
	}
	inv.readInstructions(r, dir, "CLAUDE.md", "AGENTS.md")
	inv.readConfig(r, dir, "")
	inv.readClaudeSettings(r, filepath.Join(dir, "settings.json"))
	inv.readPlugins(r, dir)
	inv.readMCP(r, claudeState(dir))
	inv.readCodexConfig(r, filepath.Join(dir, "config.toml"))
	inv.sort()
	return inv
}

// ReadProject lists what a project directory sets up: its instruction
// files, its .claude skills, commands, agents and settings, and .mcp.json.
// Only files inside the project are read, so a link in a cloned repository
// can't pull in a file from elsewhere.
func ReadProject(dir string) Inventory {
	inv := Inventory{}
	if dir == "" {
		return inv
	}
	r := reader{root: fsutil.Absolute(dir), base: dir}
	inv.readInstructions(r, dir, "CLAUDE.md", "CLAUDE.local.md", "AGENTS.md", filepath.Join(".claude", "CLAUDE.md"), filepath.Join(".github", "copilot-instructions.md"))
	inv.readConfig(r, filepath.Join(dir, ".claude"), "")
	inv.readClaudeSettings(r, filepath.Join(dir, ".claude", "settings.json"))
	inv.readClaudeSettings(r, filepath.Join(dir, ".claude", "settings.local.json"))
	inv.readMCP(r, filepath.Join(dir, ".mcp.json"))
	inv.sort()
	return inv
}

// reader reads regular files up to maxFileBytes, and with a root only those
// that resolve inside it. With a base, paths are shown relative to it.
type reader struct{ root, base string }

func (r reader) read(path string) ([]byte, bool) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || (r.root != "" && !fsutil.Inside(resolved, r.root)) {
		return nil, false
	}
	if info, err := os.Stat(resolved); err != nil || !info.Mode().IsRegular() {
		return nil, false
	}
	f, err := os.Open(resolved) // #nosec G304 -- the person's own agent config, resolved and checked above
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxFileBytes))
	return b, err == nil
}

func (r reader) json(path string, out any) bool {
	b, ok := r.read(path)
	return ok && json.Unmarshal(b, out) == nil
}

func (inv *Inventory) readInstructions(r reader, dir string, names ...string) {
	for _, n := range names {
		path := filepath.Join(dir, n)
		if b, ok := r.read(path); ok {
			inv.Instructions = append(inv.Instructions, File{Path: r.shown(path), Body: clipBody(string(b), maxInstruction)})
		}
	}
}

// readConfig reads the skills, commands, prompts and agents under dir,
// naming each with prefix. Commands and agents in subdirectories are read
// too; they are named by their file, as Claude Code names them.
func (inv *Inventory) readConfig(r reader, dir, prefix string) {
	if entries, err := os.ReadDir(filepath.Join(dir, "skills")); err == nil {
		for _, e := range entries {
			if !e.IsDir() && e.Type()&os.ModeSymlink == 0 {
				continue
			}
			if x, ok := readEntry(r, filepath.Join(dir, "skills", e.Name(), "SKILL.md"), e.Name()); ok {
				x.Name = prefix + x.Name
				inv.Skills = append(inv.Skills, x)
			}
		}
	}
	for _, kind := range []struct {
		dir  string
		list *[]Entry
	}{{"commands", &inv.Commands}, {"prompts", &inv.Commands}, {"agents", &inv.Agents}} {
		_ = filepath.WalkDir(filepath.Join(dir, kind.dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".md") {
				return nil
			}
			if x, ok := readEntry(r, path, strings.TrimSuffix(d.Name(), ".md")); ok {
				x.Name = prefix + x.Name
				*kind.list = append(*kind.list, x)
			}
			return nil
		})
	}
}

// readPlugins lists Claude Code's installed plugins, leaving out those
// settings turn off, and reads their skills, commands and agents as
// plugin:name.
func (inv *Inventory) readPlugins(r reader, dir string) {
	var installed struct {
		Plugins map[string][]struct {
			InstallPath string `json:"installPath"`
		} `json:"plugins"`
	}
	if !r.json(filepath.Join(dir, "plugins", "installed_plugins.json"), &installed) {
		return
	}
	for id, installs := range installed.Plugins {
		if on, set := inv.plugins[id]; set && !on {
			continue
		}
		id = sessions.Truncate(oneLine(id), 120)
		inv.Plugins = append(inv.Plugins, id)
		name, _, _ := strings.Cut(id, "@")
		for _, in := range installs {
			if in.InstallPath != "" {
				inv.readConfig(r, in.InstallPath, name+":")
				break
			}
		}
	}
}

type hookGroup struct {
	Matcher string `json:"matcher"`
	Hooks   []struct {
		Type    string `json:"type"`
		Command string `json:"command"`
		Prompt  string `json:"prompt"`
	} `json:"hooks"`
}

// readClaudeSettings reads one settings file.
func (inv *Inventory) readClaudeSettings(r reader, path string) {
	var raw map[string]json.RawMessage
	if r.json(path, &raw) {
		inv.addClaudeSettings(raw)
	}
}

// addClaudeSettings adds one parsed settings document. Each setting is read on
// its own, so one the person wrote in an unexpected shape loses only itself.
func (inv *Inventory) addClaudeSettings(raw map[string]json.RawMessage) {
	field := func(key string, out any) bool { return raw[key] != nil && json.Unmarshal(raw[key], out) == nil }
	for _, k := range compactionSettings {
		if v, ok := raw[k]; ok {
			inv.setCompaction(k, v)
		}
	}
	var env map[string]json.RawMessage
	field("env", &env)
	for _, k := range compactionEnv {
		if v, ok := env[k]; ok {
			inv.setCompaction("env."+k, v)
		}
	}
	var models map[string]struct {
		AutoCompactWindow json.RawMessage `json:"autoCompactWindow"`
	}
	field("modelSettings", &models)
	for model, m := range models {
		if len(m.AutoCompactWindow) > 0 {
			inv.setCompaction("modelSettings."+model+".autoCompactWindow", m.AutoCompactWindow)
		}
	}
	var hooks map[string][]hookGroup
	field("hooks", &hooks)
	for event, groups := range hooks {
		for _, g := range groups {
			for _, h := range g.Hooks {
				inv.Hooks = append(inv.Hooks, Hook{Event: clip(event, 80), Matcher: clip(g.Matcher, maxRule), Type: clip(h.Type, 20), Command: clip(cmp.Or(h.Command, h.Prompt), maxDescription)})
			}
		}
	}
	var p struct {
		Allow, Ask, Deny []string
		DefaultMode      string `json:"defaultMode"`
	}
	field("permissions", &p)
	for _, l := range []struct{ from, to *[]string }{{&p.Allow, &inv.Permissions.Allow}, {&p.Ask, &inv.Permissions.Ask}, {&p.Deny, &inv.Permissions.Deny}} {
		for _, rule := range *l.from {
			*l.to = append(*l.to, clip(rule, maxRule))
		}
	}
	inv.Permissions.DefaultMode = cmp.Or(clip(p.DefaultMode, 40), inv.Permissions.DefaultMode)
	var enabled map[string]bool
	field("enabledPlugins", &enabled)
	for id, on := range enabled {
		if inv.plugins == nil {
			inv.plugins = map[string]bool{}
		}
		// The settings read last win, as they rank higher.
		inv.plugins[id] = on
	}
	var markets map[string]struct {
		Source struct{ Source, Path string } `json:"source"`
	}
	field("extraKnownMarketplaces", &markets)
	for name, m := range markets {
		if m.Source.Source == "directory" && m.Source.Path != "" {
			if inv.marketplaceDirs == nil {
				inv.marketplaceDirs = map[string]string{}
			}
			inv.marketplaceDirs[name] = m.Source.Path
		}
	}
	var model, effort string
	field("model", &model)
	field("effortLevel", &effort)
	inv.Model, inv.Effort = cmp.Or(clip(model, 80), inv.Model), cmp.Or(clip(effort, 20), inv.Effort)
}

// TurnsOn reports whether the settings read turn the plugin id on, and no
// settings read turn it off.
func (inv Inventory) TurnsOn(id string) bool {
	return inv.plugins[id]
}

// MarketplaceDir is the folder of the directory marketplace name that the
// settings read add, or "" when they add none.
func (inv Inventory) MarketplaceDir(name string) string {
	return inv.marketplaceDirs[name]
}

// setCompaction keeps a setting's JSON value, a string without its quotes.
func (inv *Inventory) setCompaction(key string, value json.RawMessage) {
	if inv.Compaction == nil {
		inv.Compaction = map[string]string{}
	}
	var s string
	if json.Unmarshal(value, &s) != nil {
		s = string(value)
	}
	inv.Compaction[clip(key, 160)] = clip(s, 40)
}

// claudeState is the file Claude Code keeps its user-level MCP servers in:
// ~/.claude.json beside ~/.claude, else .claude.json inside a custom
// config directory.
func claudeState(dir string) string {
	if filepath.Base(filepath.Clean(dir)) == ".claude" {
		return filepath.Join(filepath.Dir(filepath.Clean(dir)), ".claude.json")
	}
	return filepath.Join(dir, ".claude.json")
}

func (inv *Inventory) readMCP(r reader, path string) {
	var v struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if !r.json(path, &v) {
		return
	}
	for name := range v.MCPServers {
		inv.MCPServers = append(inv.MCPServers, clip(name, 80))
	}
}

var (
	tomlMCP   = regexp.MustCompile(`^\[mcp_servers\.(?:"([^"]+)"|'([^']+)'|([^\]."']+))\]`)
	tomlValue = regexp.MustCompile(`^(model|model_reasoning_effort)\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	// tomlCompact is Codex's token count past which it compacts.
	tomlCompact = regexp.MustCompile(`^model_auto_compact_token_limit\s*=\s*(\d+)`)
)

// readCodexConfig reads Codex's model, effort, compaction limit and MCP
// servers from config.toml; values under a table are a profile's, not the
// default.
func (inv *Inventory) readCodexConfig(r reader, path string) {
	b, ok := r.read(path)
	if !ok {
		return
	}
	s := bufio.NewScanner(strings.NewReader(string(b)))
	s.Buffer(make([]byte, 64*1024), maxFileBytes)
	table := false
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if m := tomlMCP.FindStringSubmatch(line); m != nil {
			inv.MCPServers = append(inv.MCPServers, clip(m[1]+m[2]+m[3], 80))
		}
		if strings.HasPrefix(line, "[") {
			table = true
			continue
		}
		if table {
			continue
		}
		if m := tomlCompact.FindStringSubmatch(line); m != nil {
			inv.setCompaction("model_auto_compact_token_limit", json.RawMessage(m[1]))
		}
		if m := tomlValue.FindStringSubmatch(line); m != nil {
			if m[1] == "model" {
				inv.Model = clip(m[2]+m[3], 80)
			} else {
				inv.Effort = clip(m[2]+m[3], 20)
			}
		}
	}
}

func (inv *Inventory) sort() {
	for _, l := range [][]Entry{inv.Skills, inv.Commands, inv.Agents} {
		slices.SortFunc(l, func(a, b Entry) int { return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Path, b.Path)) })
	}
	slices.SortFunc(inv.Instructions, func(a, b File) int { return cmp.Compare(a.Path, b.Path) })
	slices.SortFunc(inv.Hooks, func(a, b Hook) int {
		return cmp.Or(cmp.Compare(a.Event, b.Event), cmp.Compare(a.Matcher, b.Matcher), cmp.Compare(a.Type, b.Type), cmp.Compare(a.Command, b.Command))
	})
	inv.Hooks = slices.Compact(inv.Hooks)
	inv.Plugins, inv.MCPServers = unique(inv.Plugins), unique(inv.MCPServers)
	inv.Permissions.Allow, inv.Permissions.Ask, inv.Permissions.Deny = unique(inv.Permissions.Allow), unique(inv.Permissions.Ask), unique(inv.Permissions.Deny)
}

func unique(l []string) []string {
	return slices.Compact(slices.Sorted(slices.Values(l)))
}

// readEntry reads a markdown file: the name, description, model, effort and
// context from its front matter, the name defaulting to fallback, and its
// body.
func readEntry(r reader, path, fallback string) (Entry, bool) {
	b, ok := r.read(path)
	if !ok {
		return Entry{}, false
	}
	front, rest := frontMatter(string(b))
	e := Entry{Name: cmp.Or(clip(front["name"], 80), oneLine(fallback)), Path: r.shown(path), Body: clipBody(rest, maxBody)}
	e.Description = clip(front["description"], maxDescription)
	e.Model, e.Effort, e.Context = clip(front["model"], 80), clip(front["effort"], 20), clip(front["context"], 20)
	return e, true
}

// frontMatter splits a markdown file into its front matter's top-level
// values and the text after it. A folded or literal block value (> or |)
// is joined onto one line.
func frontMatter(text string) (map[string]string, string) {
	text = strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	if len(lines) < 2 || strings.TrimSpace(lines[0]) != "---" {
		return nil, text
	}
	end := slices.IndexFunc(lines[1:], func(l string) bool { return strings.TrimSpace(l) == "---" })
	if end < 0 {
		return nil, text
	}
	front := map[string]string{}
	block := ""
	for _, line := range lines[1 : end+1] {
		if block != "" && (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) {
			front[block] = strings.TrimSpace(front[block] + " " + strings.TrimSpace(line))
			continue
		}
		block = ""
		key, value, ok := strings.Cut(line, ":")
		if !ok || strings.HasPrefix(line, " ") {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if strings.TrimRight(value, "-+") == ">" || strings.TrimRight(value, "-+") == "|" {
			block, value = key, ""
		}
		front[key] = strings.Trim(value, `"'`)
	}
	return front, strings.Join(lines[end+2:], "\n")
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// clip is text made one line, redacted and capped, with email addresses
// masked.
func clip(s string, limit int) string {
	return clipBody(oneLine(s), limit)
}

// clipBody is text trimmed, redacted and capped, with email addresses
// masked.
func clipBody(s string, limit int) string {
	return sessions.ClipPersonal(strings.TrimSpace(s), limit)
}

// shown is a path as the recommendation call sees it, on one line with
// email addresses masked: a project's file as <project>/<path in it>, the
// project named by its base name as the digest names it, else under the
// home directory as ~/..., so the account's user name stays out.
func (r reader) shown(path string) string {
	return sessions.RedactPersonal(oneLine(r.relative(path)))
}

func (r reader) relative(path string) string {
	if r.base != "" {
		if rel, err := filepath.Rel(r.base, path); err == nil && fsutil.Inside(path, r.base) {
			return filepath.Join(clip(filepath.Base(r.base), 60), rel)
		}
	}
	return fsutil.Tilde(path)
}

// Has reports whether a skill, command, subagent or instruction file of
// this name exists. An instruction file matches by its path or its path's
// ending, such as CLAUDE.md or .claude/CLAUDE.md.
func (inv Inventory) Has(name string) bool {
	if _, ok := inv.find(name); ok {
		return true
	}
	return slices.ContainsFunc(inv.Instructions, func(f File) bool {
		p, n := filepath.ToSlash(f.Path), filepath.ToSlash(name)
		return n != "" && (p == n || strings.HasSuffix(p, "/"+strings.TrimPrefix(n, "/")))
	})
}

// find returns the skill, command or subagent with this name. A plugin's
// skill matches by its full plugin:name or its bare name.
func (inv Inventory) find(name string) (Entry, bool) {
	name = strings.TrimPrefix(name, "/")
	for _, l := range [][]Entry{inv.Skills, inv.Commands, inv.Agents} {
		for _, e := range l {
			_, bare, _ := strings.Cut(e.Name, ":")
			if e.Name == name || bare == name {
				return e, true
			}
		}
	}
	return Entry{}, false
}
