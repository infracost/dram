package sessions

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"github.com/infracost/dram/internal/collected"
)

// instructionNames are the files a read counts for. A load counts for any
// file the harness names.
var instructionNames = []string{"CLAUDE.md", "CLAUDE.local.md", "AGENTS.md"}

// shellMeta are the characters that make a command more than one literal
// path: expansion, quoting, redirection, pipes and compound commands.
const shellMeta = "$`*?[]{}~|&;<>()'\"\\!#%\n\r\t"

// codexAgentsLoad is the first line of the user record Codex writes for
// each AGENTS.md it loads.
const codexAgentsLoad = "# AGENTS.md instructions for "

// observe records an observation once per id, kind and path.
func (t *transcript) observe(o collected.Observation) {
	key := string(o.Kind) + "\x00" + o.ID + "\x00" + o.Path
	if t.seen["obs:"+key] {
		return
	}
	t.seen["obs:"+key] = true
	t.rec.Observations = append(t.rec.Observations, o)
}

// recordID is the provider's record id, or the line's hash.
func recordID(id string, m *message) string {
	if id != "" || m.ref == nil {
		return id
	}
	return m.ref.SHA256
}

// claudeAttachment reads the worktree flag and loaded instruction files
// from a Claude Code attachment record.
func (t *transcript) claudeAttachment(a *attachment, m *message) {
	at := collected.Observation{ID: recordID(m.id, m), At: m.at}
	switch a.Type {
	case "environment":
		var env struct {
			IsWorktree *bool `json:"isWorktree"`
		}
		_ = decodeLenient(embedded(a.Snapshot), &env)
		if env.IsWorktree != nil {
			at.Kind, at.Value = collected.ObservedWorktree, collected.No
			if *env.IsWorktree {
				at.Value = collected.Yes
			}
			t.observe(at)
		}
	case "instructions":
		var files []struct{ Path string }
		_ = decodeLenient(embedded(a.Files), &files)
		for _, f := range files {
			t.load(at, f.Path)
		}
	case "nested_memory":
		t.load(at, a.Path)
	}
}

// codexLoad reads the AGENTS.md a Codex user record injects. The harness
// wraps the file in <INSTRUCTIONS>, which a typed heading alone lacks.
func (t *transcript) codexLoad(text string, m *message, id string) {
	first, rest, _ := strings.Cut(text, "\n")
	if dir, ok := strings.CutPrefix(first, codexAgentsLoad); ok && strings.Contains(rest, "<INSTRUCTIONS>") {
		t.load(collected.Observation{ID: recordID(id, m), At: m.at}, filepath.Join(strings.TrimSpace(dir), "AGENTS.md"))
	}
}

func (t *transcript) load(o collected.Observation, path string) {
	if path = strings.TrimSpace(path); filepath.IsAbs(path) {
		o.Kind, o.Path = collected.ObservedLoad, filepath.Clean(path)
		t.observe(o)
	}
}

// pendRead remembers a call that reads an instruction file, with a path
// resolved against cwd. A relative path with no cwd is dropped.
func (t *transcript) pendRead(callID, path, cwd string) {
	if callID == "" || !slices.Contains(instructionNames, filepath.Base(path)) {
		return
	}
	if !filepath.IsAbs(path) {
		if !filepath.IsAbs(cwd) {
			return
		}
		path = filepath.Join(cwd, path)
	}
	if t.reads == nil {
		t.reads = map[string]string{}
	}
	t.reads[callID] = filepath.Clean(path)
}

// readDone records the read a successful result confirms.
func (t *transcript) readDone(callID string, ok bool, m *message, id string) {
	p, found := t.reads[callID]
	if !found {
		return
	}
	delete(t.reads, callID)
	if ok {
		t.observe(collected.Observation{ID: recordID(id, m) + ":" + callID, At: m.at, Kind: collected.ObservedRead, Path: p})
	}
}

// catPath is the one literal path a plain `cat <path>` reads. Flags,
// expansion, quoting, redirects, pipes and compound commands give none. The
// path must be absolute: an earlier `cd` in a kept shell is not recorded.
func catPath(command string) (string, bool) {
	command = strings.TrimSpace(command)
	if strings.ContainsAny(command, shellMeta) {
		return "", false
	}
	f := strings.Fields(command)
	if len(f) != 2 || f[0] != "cat" || !filepath.IsAbs(f[1]) {
		return "", false
	}
	return f[1], true
}

// codexShell is the command and directory of a Codex shell call: a
// `cmd` string, or a `command` string or argv. An argv that runs a shell
// with -c or -lc gives its script.
func codexShell(args json.RawMessage) (string, string) {
	var a struct {
		Cmd     string          `json:"cmd"`
		Command json.RawMessage `json:"command"`
		Workdir string          `json:"workdir"`
	}
	_ = decodeLenient(embedded(args), &a)
	if a.Cmd != "" {
		return a.Cmd, a.Workdir
	}
	if s := stringOf(a.Command); s != "" {
		return s, a.Workdir
	}
	var argv []string
	_ = decodeLenient(a.Command, &argv)
	switch {
	case len(argv) == 3 && slices.Contains([]string{"bash", "sh", "zsh"}, filepath.Base(argv[0])) && (argv[1] == "-c" || argv[1] == "-lc"):
		return argv[2], a.Workdir
	case len(argv) == 2 && argv[0] == "cat":
		return strings.Join(argv, " "), a.Workdir
	}
	return "", a.Workdir
}

// embedded is raw, or the JSON a string in raw holds: Claude Code writes
// some attachment fields as encoded strings.
func embedded(raw json.RawMessage) json.RawMessage {
	if s := stringOf(raw); s != "" {
		return json.RawMessage(s)
	}
	if len(raw) == 0 {
		return json.RawMessage("null")
	}
	return raw
}
