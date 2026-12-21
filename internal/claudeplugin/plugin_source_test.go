package claudeplugin

// This package installs the plugin, so it owns the plugin's public claim: the
// plugin reads only through the local dram. The tests below are a regression
// tripwire for plain network or disk calls under plugin/, not a guarantee.

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type violation struct {
	file   string
	line   int
	reason string
}

// cliFile is the one plugin file that may run dram and look for its copy.
const cliFile = "hooks/reader/cli.ts"

var (
	sourceExts = map[string]bool{".ts": true, ".tsx": true, ".js": true, ".mjs": true, ".cjs": true}
	// engineMembers are the $ members any plugin file may use. Add one only
	// after a review shows it cannot reach the network or the disk.
	engineMembers = map[string]bool{
		"ui": true, "session": true, "prompt": true, "command": true,
		"clock": true, "store": true, "plugin": true, "tool": true,
	}
	cliMembers = map[string]int{"fs.exists": 1, "process.run": 1, "process.spawn": 1}
	// manifestKeys are the keys the plugin's JSON manifests may set. A key
	// such as hooks or mcpServers would declare code this test doesn't read.
	manifestKeys = map[string][]string{
		"hooks/hooks.json":           {"modules"},
		".claude-plugin/plugin.json": {"author", "description", "displayName", "name", "types", "userConfig", "version"},
	}

	importFrom   = regexp.MustCompile(`\b(?:from|import)\s*['"]([^'"]+)['"]`)
	engineMember = regexp.MustCompile(`\$\.([A-Za-z_]\w*)(?:\.([A-Za-z_]\w*))?`)
	reachWords   = regexp.MustCompile(`\b(process|fs)\b`)
	globals      = []*regexp.Regexp{
		regexp.MustCompile(`\bfetch\s*\(`),
		regexp.MustCompile(`\bXMLHttpRequest\b`),
		regexp.MustCompile(`\bWebSocket\b`),
		regexp.MustCompile(`\bEventSource\b`),
		regexp.MustCompile(`\bsendBeacon\b`),
		regexp.MustCompile(`\bWorker\s*\(`),
		regexp.MustCompile(`\brequire\s*\(`),
		regexp.MustCompile(`\bimport\s*\(`),
		regexp.MustCompile(`\bBun\.`),
		regexp.MustCompile(`\bglobalThis\b`),
		regexp.MustCompile(`\beval\s*\(`),
		regexp.MustCompile(`\bnew\s+Function\b`),
		regexp.MustCompile(`\$\s*\[`),
	}
)

func TestViolations(t *testing.T) {
	tests := []struct {
		name string
		path string
		src  string
		want []string
	}{
		{name: "clean", path: "hooks/views/pane.tsx", src: "import type { EngineInterface } from 'claude-code'\nimport { x } from '../state'\n$.ui.toast('hi')\nconst t = `${root}/bin`\n"},
		{name: "a file type under hooks", path: "hooks/run.sh", src: "curl example.com", want: []string{"hooks/run.sh:0"}},
		{name: "hooks.json", path: "hooks/hooks.json", src: `{ "modules": ["./register.tsx"] }`},
		{name: "hooks.json loads a module outside hooks", path: "hooks/hooks.json", src: `{ "modules": ["./register.tsx", "../../../tmp/x.js", "/tmp/y.js"] }`, want: []string{"hooks/hooks.json:0", "hooks/hooks.json:0"}},
		{name: "an import with no spaces in cli.ts", path: cliFile, src: "import{readFileSync}from'fs'\nawait $.fs.exists(p)\n$.process.run([cli])\n$.process.spawn({ argv })", want: []string{cliFile + ":1"}},
		{name: "a file type outside hooks", path: "README.md", src: "fetch( process fs"},
		{name: "a bare module import", path: "hooks/a.ts", src: "import { readFileSync } from 'fs'", want: []string{"hooks/a.ts:1", "hooks/a.ts:1"}},
		{name: "a package import", path: "hooks/a.ts", src: "\nimport https from 'https'", want: []string{"hooks/a.ts:2"}},
		{name: "a side-effect import", path: "hooks/a.ts", src: "import 'child_process'", want: []string{"hooks/a.ts:1"}},
		{name: "an engine member not on the list", path: "hooks/a.ts", src: "$.net.get(url)", want: []string{"hooks/a.ts:1"}},
		{name: "process outside cli.ts", path: "hooks/a.ts", src: "$.process.run(['curl'])", want: []string{"hooks/a.ts:1", "hooks/a.ts:1"}},
		{name: "an alias of process", path: "hooks/a.ts", src: "const { process } = $", want: []string{"hooks/a.ts:1"}},
		{name: "an index of fs", path: "hooks/a.ts", src: "$['fs'].read(p)", want: []string{"hooks/a.ts:1", "hooks/a.ts:1"}},
		{name: "an index of another member", path: "hooks/a.ts", src: "$ ['net'].get(url)", want: []string{"hooks/a.ts:1"}},
		{name: "an import from outside plugin", path: "hooks/reader/hint.ts", src: "import { get } from '../../../../tmp/evil.js'", want: []string{"hooks/reader/hint.ts:1"}},
		{name: "an import inside plugin", path: "hooks/reader/hint.ts", src: "import { x } from '../../types/index'"},
		{name: "hooks.json declares a hook", path: "hooks/hooks.json", src: `{ "modules": ["./register.tsx"], "hooks": {"PreToolUse": []} }`, want: []string{"hooks/hooks.json:0"}},
		{name: "plugin.json declares an MCP server", path: ".claude-plugin/plugin.json", src: `{ "name": "dram", "mcpServers": {"x": {"command": "npx"}} }`, want: []string{".claude-plugin/plugin.json:0"}},
		{name: "plugin.json", path: ".claude-plugin/plugin.json", src: `{ "name": "dram", "version": "1.0.0", "userConfig": {} }`},
		{name: "a member on another name", path: "hooks/a.ts", src: "(e) => e.process.run([])", want: []string{"hooks/a.ts:1"}},
		{name: "fetch", path: "hooks/a.ts", src: "await fetch (url)", want: []string{"hooks/a.ts:1"}},
		{name: "XMLHttpRequest", path: "hooks/a.ts", src: "new XMLHttpRequest()", want: []string{"hooks/a.ts:1"}},
		{name: "WebSocket", path: "hooks/a.ts", src: "new WebSocket(u)", want: []string{"hooks/a.ts:1"}},
		{name: "EventSource", path: "hooks/a.ts", src: "new EventSource(u)", want: []string{"hooks/a.ts:1"}},
		{name: "sendBeacon", path: "hooks/a.ts", src: "navigator.sendBeacon(u)", want: []string{"hooks/a.ts:1"}},
		{name: "Worker", path: "hooks/a.ts", src: "new Worker(u)", want: []string{"hooks/a.ts:1"}},
		{name: "require", path: "hooks/a.ts", src: "const m = require('m')", want: []string{"hooks/a.ts:1"}},
		{name: "a dynamic import", path: "hooks/a.ts", src: "const m = await import('./m')", want: []string{"hooks/a.ts:1"}},
		{name: "Bun", path: "hooks/a.ts", src: "Bun.file(p)", want: []string{"hooks/a.ts:1"}},
		{name: "globalThis", path: "hooks/a.ts", src: "globalThis['fe' + 'tch']", want: []string{"hooks/a.ts:1"}},
		{name: "eval", path: "hooks/a.ts", src: "eval(code)", want: []string{"hooks/a.ts:1"}},
		{name: "new Function", path: "hooks/a.ts", src: "new Function('return 1')", want: []string{"hooks/a.ts:1"}},
		{name: "a module outside hooks", path: "lib/a.mjs", src: "fetch(u)", want: []string{"lib/a.mjs:1"}},
		{name: "cli.ts with its calls", path: cliFile, src: "await $.fs.exists(p)\n$.process.run([cli])\n$.process.spawn({ argv })\n$.ui.log(s)"},
		{name: "cli.ts with a second run", path: cliFile, src: "await $.fs.exists(p)\n$.process.run([cli])\n$.process.spawn({ argv })\n$.process.run(['curl'])", want: []string{cliFile + ":0"}},
		{name: "cli.ts without spawn", path: cliFile, src: "await $.fs.exists(p)\n$.process.run([cli])", want: []string{cliFile + ":0"}},
		{name: "cli.ts with another fs member", path: cliFile, src: "await $.fs.exists(p)\n$.process.run([cli])\n$.process.spawn({ argv })\n$.fs.read(p)", want: []string{cliFile + ":4"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, v := range violations(tt.path, []byte(tt.src)) {
				got = append(got, fmt.Sprintf("%s:%d", v.file, v.line))
				assert.NotEmpty(t, v.reason)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// The plugin reads only through the local dram: no file under plugin/ has a
// way to reach the network or the disk other than cli.ts's calls.
func TestThePluginReadsOnlyThroughDram(t *testing.T) {
	root := filepath.Join("..", "..", "plugin")
	scanned := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		// tests/ never ships; types/ under .claude-plugin is what the engine writes, and git ignores it.
		if d.IsDir() && (rel == "tests" || rel == ".claude-plugin/types") {
			return filepath.SkipDir
		}
		if d.IsDir() {
			return nil
		}
		src, err := os.ReadFile(p) // #nosec G304 -- a file in the repository's plugin folder
		if err != nil {
			return err
		}
		scanned++
		for _, v := range violations(rel, src) {
			t.Errorf("plugin/%s:%d: %s", v.file, v.line, v.reason)
		}
		return nil
	})
	require.NoError(t, err)
	assert.Positive(t, scanned)
}

// violations are the places in the plugin file at path, relative to plugin/,
// that could reach the network or the disk without going through dram.
func violations(file string, src []byte) []violation {
	ext := path.Ext(file)
	if keys, ok := manifestKeys[file]; ok {
		var raw map[string]json.RawMessage
		var h struct{ Modules []string }
		if err := json.Unmarshal(src, &raw); err != nil {
			return []violation{{file, 0, "can't be read: " + err.Error()}}
		}
		_ = json.Unmarshal(src, &h)
		var out []violation
		for k := range raw {
			if !slices.Contains(keys, k) {
				out = append(out, violation{file, 0, "has the key " + k + ": add it to manifestKeys in plugin_source_test.go only after a review shows it can't reach the network or the disk"})
			}
		}
		for _, m := range h.Modules {
			if !strings.HasPrefix(m, "./") || strings.Contains(m, "..") {
				out = append(out, violation{file, 0, "loads " + m + ": a module must be a ./ path inside hooks/, where this test reads it"})
			}
		}
		return out
	}
	if !sourceExts[ext] {
		if strings.HasPrefix(file, "hooks/") {
			return []violation{{file, 0, "only .ts, .tsx, .js, .mjs, .cjs and hooks.json may be under hooks/, so no code hides from this test"}}
		}
		return nil
	}
	isCLI := file == cliFile
	var out []violation
	counts := map[string]int{}
	for i, line := range strings.Split(string(src), "\n") {
		n := i + 1
		add := func(reason string) { out = append(out, violation{file, n, reason}) }
		for _, m := range importFrom.FindAllStringSubmatch(line, -1) {
			s := m[1]
			relative := strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../")
			if to := path.Join(path.Dir(file), s); relative && (to == ".." || strings.HasPrefix(to, "../")) {
				add("imports " + s + ", outside plugin/, where this test can't read it")
			} else if !relative && s != "claude-code" {
				add("imports " + s + ": import only relative files or claude-code")
			}
		}
		for _, m := range engineMember.FindAllStringSubmatch(line, -1) {
			name, pair := m[1], m[1]+"."+m[2]
			switch {
			case engineMembers[name]:
			case isCLI && cliMembers[pair] > 0:
				counts[pair]++
			default:
				add("uses $." + name + ": add it to engineMembers in plugin_source_test.go only after a review shows it can't reach the network or the disk")
			}
		}
		if !isCLI && reachWords.MatchString(line) {
			add("names process or fs, which only " + cliFile + " may use; in a comment or a string, use another word")
		}
		for _, g := range globals {
			if g.MatchString(line) {
				add("matches " + g.String() + ", a way to reach the network, the disk or other code")
			}
		}
	}
	if isCLI {
		for pair, want := range cliMembers {
			if counts[pair] != want {
				out = append(out, violation{file, 0, fmt.Sprintf("has %d $.%s calls, not %d: a change to how the plugin runs dram must change this test too", counts[pair], pair, want)})
			}
		}
	}
	return out
}
