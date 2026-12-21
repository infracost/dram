package pack_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/packs"
)

// TestEmbeddedPacksLoad is the bar the ticket sets: the shipped packs
// validate, and nothing else is in the binary.
func TestEmbeddedPacksLoad(t *testing.T) {
	set, err := pack.LoadSet(packs.FS(), packs.Roots)
	require.NoError(t, err)
	require.Len(t, set.Packs(), 3)

	var p *pack.Pack
	for _, one := range set.Packs() {
		if one.Manifest.ID == "infracost/recommend" {
			p = one
		}
	}
	require.NotNil(t, p, "the recommend pack is embedded")
	assert.Equal(t, "infracost/engineering", p.Manifest.Maintainers[0])
	assert.Equal(t, "Recommendations", p.Manifest.Section)

	pat, ok := set.Pattern("infracost/recommend")
	require.True(t, ok)
	assert.True(t, pat.Preview(), "the recommend pattern is preview")
	assert.True(t, pat.Enabled())
	assert.Equal(t, "Recommendations", pat.Text.Name)
	assert.Contains(t, pat.Text.Report, "none_yet")
}

// The embedded filesystem carries these packs and nothing else, so adding a
// pack to the binary has to be deliberate.
func TestOnlyTheNamedPacksAreEmbedded(t *testing.T) {
	entries, err := packs.FS().ReadDir(".")
	require.NoError(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	assert.Equal(t, []string{"agent-practice", "iac", "recommend"}, names)
}

func TestRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, file, replace, with, want string
	}{
		{
			name: "unknown field", file: "pack.yaml",
			replace: "section: Recommendations", with: "sektion: Recommendations",
			want: `pack.yaml: unknown field "sektion"`,
		},
		{
			name: "unknown block", file: "patterns/recommend/pattern.yaml",
			replace: "block: propose", with: "block: proposes",
			want: `detection.model names block "proposes", which this CLI does not have`,
		},
		{
			name: "unknown block parameter", file: "patterns/recommend/pattern.yaml",
			replace: "window_days: 14", with: "window_day: 14",
			want: "detection.model",
		},
		{
			name: "id is not org/name", file: "pack.yaml",
			replace: "id: infracost/recommend", with: "id: recommend",
			want: "pack.yaml",
		},
		{
			name: "prose file that is not there", file: "patterns/recommend/pattern.yaml",
			replace: "prompt: judge.md", with: "prompt: missing.md",
			want: "which is not in the pattern",
		},
		{
			name: "block of the wrong kind", file: "patterns/recommend/pattern.yaml",
			replace: "block: propose", with: "block: saved_turns",
			want: `which is a savings block, not a model block`,
		},
		{
			name: "kinds file that is not there", file: "patterns/recommend/pattern.yaml",
			replace: "kinds: kinds.yaml", with: "kinds: other.yaml",
			want: "detection.model.kinds names other.yaml, which is not a file in the pattern",
		},
		{
			name: "no kinds file at all", file: "patterns/recommend/pattern.yaml",
			replace: "    kinds: kinds.yaml\n", with: "",
			want: "detection.model",
		},
		{
			name: "group no groups.yaml defines", file: "patterns/recommend/pattern.yaml",
			replace: "group: setup", with: "group: missing",
			want: "group missing is not one groups.yaml defines",
		},
		{
			name: "a score in the summary", file: "patterns/recommend/text.yaml",
			replace: "proposed from your own history", with: "with your setup Score",
			want: `patterns/recommend/text.yaml: summary: "Score" grades the person`,
		},
		{
			name: "a grade in the interrupt line", file: "patterns/recommend/text.yaml",
			replace: "name: Recommendations", with: "name: Recommendations\ninterrupt: Your setup grade just dropped.",
			want: `interrupt: "grade" grades the person`,
		},
		{
			name: "a percentage in a report line", file: "patterns/recommend/text.yaml",
			replace: "Cited {count} in {sessions}.", with: "Cited in 40% of {sessions}.",
			want: `report.cited: "%" grades the person`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := copyPack(t, tc.file, tc.replace, tc.with)
			_, err := pack.LoadDir(dir)
			require.Error(t, err, "a broken pack must be refused")
			assert.Contains(t, err.Error(), tc.want)
			t.Log(strings.TrimPrefix(err.Error(), dir+": "))
		})
	}
}

// A fix prompt is written for an agent, so it may say what a report may not,
// and a word only containing a grade word is not one.
func TestGradeWordsAllowedWhereNoPersonReadsThem(t *testing.T) {
	dir := copyPack(t, "patterns/recommend/text.yaml", "name: Recommendations",
		"name: Recommendations\nfix_prompt: Keep test coverage above 80% and rank results by score.")
	_, err := pack.LoadDir(dir)
	require.NoError(t, err)

	dir = copyPack(t, "patterns/recommend/text.yaml", "proposed from your own history", "ranked by how often they recur")
	_, err = pack.LoadDir(dir)
	require.NoError(t, err)
}

// A refused pack leaves the embedded set loaded and unchanged.
func TestAFailedLoadLeavesTheLastGoodSet(t *testing.T) {
	good, err := pack.LoadSet(packs.FS(), packs.Roots)
	require.NoError(t, err)

	dir := copyPack(t, "pack.yaml", "section: Recommendations", "sektion: Recommendations")
	bad, err := pack.LoadDir(dir)
	require.Error(t, err)
	assert.Nil(t, bad, "nothing is returned from a failed load")

	still, ok := good.Pattern("infracost/recommend")
	require.True(t, ok)
	assert.Equal(t, "Recommendations", still.Text.Name)
}

// A pack built for a newer CLI says so, instead of failing later on a block
// name nobody has seen.
func TestMinCLIAboveTheBuild(t *testing.T) {
	setVersion(t, "1.2.1")
	dir := copyPack(t, "pack.yaml", "version: 0.1.0", "version: 0.1.0\nmin_cli: 99.0.0")
	_, err := pack.LoadDir(dir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "this pack needs CLI 99.0.0, this is 1.2.1")
}

func TestMinCLIAtOrBelowTheBuild(t *testing.T) {
	setVersion(t, "1.2.1")
	dir := copyPack(t, "pack.yaml", "version: 0.1.0", "version: 0.1.0\nmin_cli: 1.2.0")
	_, err := pack.LoadDir(dir)
	require.NoError(t, err)
}

// A dev build has no release version to compare, so it refuses no pack.
func TestADevBuildRefusesNoPack(t *testing.T) {
	setVersion(t, "dev")
	dir := copyPack(t, "pack.yaml", "version: 0.1.0", "version: 0.1.0\nmin_cli: 99.0.0")
	_, err := pack.LoadDir(dir)
	require.NoError(t, err)
}

// A reusing pattern resolves against the pack it reuses, and may only add.
func TestReuseResolvesAcrossPacks(t *testing.T) {
	set, err := pack.LoadSetDir(map[string]string{
		"recommend": filepath.Join("..", "..", "packs", "recommend"),
		"reuser":    filepath.Join("testdata", "reuser"),
	})
	require.NoError(t, err)

	pat, ok := set.Pattern("example/guard")
	require.True(t, ok)
	require.NotNil(t, pat.Base, "reuses is resolved, not just validated")
	assert.Equal(t, "infracost/recommend", pat.Base.Manifest.ID)
	assert.Equal(t, []any{"skill"}, pat.Manifest.Parameters["may_cite"].Add)
}

// The IaC pack is the second pack the format was sized on. It exercises
// applies_to, moments, preview, milestones and a pack-supplied section.
func TestIaCPackLoads(t *testing.T) {
	p, err := pack.LoadDir(filepath.Join("..", "..", "packs", "iac"))
	require.NoError(t, err)
	assert.Equal(t, "infracost/iac", p.Manifest.ID)
	assert.Equal(t, "0.1.0", p.Manifest.MinCLI)
	assert.Equal(t, "Infrastructure", p.Manifest.Section)
	assert.Equal(t, "announcement.md", p.Manifest.Announcement)
	require.Len(t, p.Patterns, 6)

	byID := map[string]*pack.Pattern{}
	for _, pat := range p.Patterns {
		byID[pat.Manifest.ID] = pat
	}
	assert.True(t, byID["infracost/right-size-it"].Preview())
	assert.False(t, byID["infracost/plan-before-apply"].Preview())

	var fields []string
	for _, b := range byID["infracost/right-size-it"].Blocks() {
		fields = append(fields, b.Field+"="+b.Name)
	}
	assert.Contains(t, fields, "applies_to=repo_file_matches")
	assert.Contains(t, fields, "detection.code[1]=price_lookup")
	assert.Contains(t, fields, "moments[0].signal=tool_repeats")
}

// A moment's and an outcome's parameters are checked against the block, not
// only their names.
func TestIaCRefusals(t *testing.T) {
	for _, tc := range []struct{ name, file, replace, with, want string }{
		{
			name:    "moment parameter the block does not take",
			file:    "patterns/right-size-it/pattern.yaml",
			replace: "window_turns: 30", with: "window_turn: 30",
			want: "moments[0]",
		},
		{
			name:    "moment parameter below the block's minimum",
			file:    "patterns/right-size-it/pattern.yaml",
			replace: "count: 2", with: "count: 1",
			want: "moments[0]",
		},
		{
			name: "outcome parameter the measure does not take",
			file: "outcomes.yaml", replace: "days: 1", with: "day: 1",
			want: "outcomes[0].measure",
		},
		{
			name: "outcome measured by a block of another kind",
			file: "outcomes.yaml", replace: "measure: reverted_within", with: "measure: ci_runs",
			want: "which is a check block, not a measure block",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := copyTree(t, filepath.Join("..", "..", "packs", "iac"), tc.file, tc.replace, tc.with)
			_, err := pack.LoadDir(dir)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			t.Log(strings.TrimPrefix(err.Error(), dir+": "))
		})
	}
}

// A pattern directory with no pattern.yaml is refused, rather than loading as
// a pattern with an empty id.
func TestPatternDirWithoutPatternYAML(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "pack.yaml", "id: example/x\nname: X\nversion: 0.1.0\n")
	write(t, dir, filepath.Join("patterns", "lonely", "text.yaml"), "name: Lonely\n")
	_, err := pack.LoadDir(dir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "patterns/lonely")
	t.Log(strings.TrimPrefix(err.Error(), dir+": "))
}

// A pattern id that is not under its pack's namespace is refused, so a pack
// cannot claim another namespace's id.
func TestPatternIDIsScopedByThePack(t *testing.T) {
	dir := copyTree(t, filepath.Join("..", "..", "packs", "recommend"),
		"pack.yaml", "id: infracost/recommend", "id: example/recommend")
	_, err := pack.LoadSetDir(map[string]string{"x": dir})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "id infracost/recommend is not scoped by the pack id example/recommend")
}

// A pack-level reuses entry is resolved too, not only a pattern's.
func TestPackLevelReuseIsResolved(t *testing.T) {
	dir := copyTree(t, filepath.Join("..", "..", "packs", "recommend"),
		"pack.yaml", "version: 0.1.0", "version: 0.1.0\nreuses:\n  - id: nobody/nothing")
	_, err := pack.LoadSetDir(map[string]string{"x": dir})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "pack.yaml: reuses nobody/nothing, which no loaded pack defines")
}

// A reusing pattern may only add to a parameter the reused pattern takes, and
// what it adds is checked.
func TestReuseAddRefusals(t *testing.T) {
	for _, tc := range []struct{ name, replace, with, want string }{
		{
			name:    "a parameter the reused pattern does not take",
			replace: "may_cite:", with: "no_such_parameter:",
			want: "adds no_such_parameter, which infracost/recommend does not take",
		},
		{
			name:    "an added signal this CLI does not have",
			replace: "add: [skill]", with: "add: [not-a-block]",
			want: `names block "not-a-block", which this CLI does not have`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := copyTree(t, filepath.Join("testdata", "reuser"),
				"patterns/guard/pattern.yaml", tc.replace, tc.with)
			_, err := pack.LoadSetDir(map[string]string{
				"recommend": filepath.Join("..", "..", "packs", "recommend"),
				"reuser":    dir,
			})
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			t.Log(err)
		})
	}
}

// A reusing pattern cannot drop the preview label by restating status.
func TestReuseKeepsPreview(t *testing.T) {
	dir := copyTree(t, filepath.Join("testdata", "reuser"),
		"patterns/guard/pattern.yaml", "reuses: infracost/recommend", "status: stable\nreuses: infracost/recommend")
	set, err := pack.LoadSetDir(map[string]string{
		"recommend": filepath.Join("..", "..", "packs", "recommend"),
		"reuser":    dir,
	})
	require.NoError(t, err)
	pat, ok := set.Pattern("example/guard")
	require.True(t, ok)
	assert.True(t, pat.Preview(), "preview is inherited from the pattern it reuses")
}

// A release candidate is compared on its major.minor.patch, not skipped.
func TestMinCLIOnAPreReleaseBuild(t *testing.T) {
	setVersion(t, "1.2.1-rc1")
	dir := copyPack(t, "pack.yaml", "version: 0.1.0", "version: 0.1.0\nmin_cli: 99.0.0")
	_, err := pack.LoadDir(dir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "this pack needs CLI 99.0.0, this is 1.2.1-rc1")
}

// min_cli is read before the schema, so a pack built for a newer CLI says so
// rather than failing on a field this build does not know.
func TestMinCLIIsCheckedBeforeTheSchema(t *testing.T) {
	setVersion(t, "1.2.1")
	dir := copyPack(t, "pack.yaml", "version: 0.1.0",
		"version: 0.1.0\nmin_cli: 99.0.0\nfield_added_in_99: yes")
	_, err := pack.LoadDir(dir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "this pack needs CLI 99.0.0")
}

func write(t *testing.T, dir, rel, body string) {
	t.Helper()
	path := filepath.Join(dir, rel)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
}

// A reuse whose target no loaded pack defines is refused, and the whole set
// is refused with it.
func TestReuseTargetFromAnotherPack(t *testing.T) {
	set, err := pack.LoadSetDir(map[string]string{
		"iac":       filepath.Join("..", "..", "packs", "iac"),
		"iac-reuse": filepath.Join("testdata", "iac-reuse"),
	})
	require.Error(t, err)
	assert.Nil(t, set)
	assert.Contains(t, err.Error(), "reuses infracost/guard-destructive, which no loaded pack defines")
}

func TestReuseRefusals(t *testing.T) {
	for _, tc := range []struct{ name, replace, with, want string }{
		{
			name:    "target no pack defines",
			replace: "reuses: infracost/recommend", with: "reuses: infracost/nothing",
			want: "reuses infracost/nothing, which no loaded pack defines",
		},
		{
			name:    "weakening the reused pattern",
			replace: "parameters:", with: "verify:\n  min_occurrences: 1\nparameters:",
			want: "so it cannot also set verify",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := copyTree(t, filepath.Join("testdata", "reuser"),
				"patterns/guard/pattern.yaml", tc.replace, tc.with)
			_, err := pack.LoadSetDir(map[string]string{
				"recommend": filepath.Join("..", "..", "packs", "recommend"),
				"reuser":    dir,
			})
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			t.Log(err)
		})
	}
}

// verify checks every item's citations against HISTORY, so a model pattern
// that leaves it out could never produce an item.
func TestAModelPatternWithoutHistoryIsRefused(t *testing.T) {
	dir := copyPack(t, "patterns/recommend/pattern.yaml", "input: [current, setup, history]", "input: [current, setup]")
	_, err := pack.LoadSetDir(map[string]string{"recommend": dir})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "input")
	t.Log(err)
}

// A judge prompt that drops a placeholder the CLI fills would ask the model
// for something it was never told, so the pack is refused.
func TestAJudgePromptMissingAPlaceholderIsRefused(t *testing.T) {
	for _, tc := range []struct{ name, replace, with, want string }{
		{name: "no kinds", replace: "{{kinds}}", with: "a script or a hook", want: "leaves out {{kinds}}"},
		{name: "no signals", replace: "{{signals}}", with: "  - shell", want: "leaves out {{signals}}"},
		{name: "no limit", replace: "at most {{max}}", with: "at most ten", want: "leaves out {{max}}"},
		{name: "no effects", replace: "{{effects}}", with: `  - "reprices" if it moves work to a cheaper model.`, want: "leaves out {{effects}}"},
		{name: "no agents", replace: "{{agents}}", with: "Use whatever settings you like.", want: "has no {{agents}} to put it in"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := copyPack(t, "patterns/recommend/judge.md", tc.replace, tc.with)
			_, err := pack.LoadSetDir(map[string]string{"recommend": dir})
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			t.Log(err)
		})
	}
}

// A pattern the CLI has no way to run is left out and named, rather than
// failing every command that loads the packs.
func TestAPatternWithNoExecutableDetectionIsSkipped(t *testing.T) {
	dir := copyTree(t, filepath.Join("testdata", "reuser"),
		"patterns/guard/pattern.yaml", "reuses: infracost/recommend", "enabled: true")
	set, err := pack.LoadAll(packs.FS(), packs.Roots, []pack.Source{{ID: dir, Dir: dir, Kind: pack.KindLocal}}, pack.Policy{})
	require.NoError(t, err)
	_, ok := set.Pattern("reuser/guard")
	assert.False(t, ok, "the pattern is not in the set")
	require.Len(t, set.Skipped(), 1)
	assert.Contains(t, set.Skipped()[0].Reason, "neither detection.code nor detection.model")
	t.Log(set.Skipped()[0].Reason)
}

// Dropping a pattern must not disturb the loop that found it, or the pack's
// other patterns go unchecked and the loop reads past the end.
func TestDroppingAPatternStillChecksTheRest(t *testing.T) {
	dir := copyTree(t, filepath.Join("testdata", "reuser"), "pack.yaml", "name: Reuser", "name: Reuser")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "patterns", "aaa"), 0o750))
	// aaa sorts before guard, so the drop happens on the first of two.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "patterns", "aaa", "pattern.yaml"), []byte("id: example/aaa\n"), 0o600))

	set, err := pack.LoadAll(packs.FS(), packs.Roots, []pack.Source{{ID: dir, Dir: dir, Kind: pack.KindLocal}}, pack.Policy{})
	require.NoError(t, err)
	_, ok := set.Pattern("example/aaa")
	assert.False(t, ok, "the pattern with no detection is dropped")
	_, ok = set.Pattern("example/guard")
	assert.True(t, ok, "the pattern after it is still checked and kept")
	require.Len(t, set.Skipped(), 1)
}

// A reusing pattern takes its detection from what it reuses, so it passes
// the same check without writing a detection block of its own.
func TestAReusingPatternInheritsItsDetection(t *testing.T) {
	set, err := pack.LoadSetDir(map[string]string{
		"recommend": filepath.Join("..", "..", "packs", "recommend"),
		"reuser":    filepath.Join("testdata", "reuser"),
	})
	require.NoError(t, err)
	pat, ok := set.Pattern("example/guard")
	require.True(t, ok)
	require.NotNil(t, pat.ModelBlock(), "it runs the reused pattern's model block")
	block := pat.ModelBlock()
	assert.Equal(t, "propose", block["block"])
	cite, _ := block["may_cite"].([]any)
	assert.Equal(t, "skill", cite[len(cite)-1], "the reusing pattern's may_cite addition reaches the block")
	assert.Contains(t, pat.ModelText("prompt"), "{{kinds}}", "it runs the reused pattern's judge prompt, from the other pack")
	assert.Contains(t, pat.ModelText("agents"), "Codex config.toml")
}

func setVersion(t *testing.T, v string) {
	t.Helper()
	was := pack.CLIVersion
	pack.CLIVersion = v
	t.Cleanup(func() { pack.CLIVersion = was })
}

// copyPack writes packs/recommend to a temporary directory with one
// substitution made, and returns the directory.
func copyPack(t *testing.T, file, replace, with string) string {
	t.Helper()
	return copyTree(t, filepath.Join("..", "..", "packs", "recommend"), file, replace, with)
}

// copyTree copies a pack directory, making one substitution in one file.
func copyTree(t *testing.T, root, file, replace, with string) string {
	t.Helper()
	dir := t.TempDir()
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if info.IsDir() {
			return os.MkdirAll(filepath.Join(dir, rel), 0o750)
		}
		b, err := os.ReadFile(p) // #nosec G304 -- fixture under the repository
		if err != nil {
			return err
		}
		if filepath.ToSlash(rel) == file {
			s := string(b)
			if !strings.Contains(s, replace) {
				t.Fatalf("%s does not contain %q", file, replace)
			}
			b = []byte(strings.Replace(s, replace, with, 1))
		}
		return os.WriteFile(filepath.Join(dir, rel), b, 0o600)
	})
	require.NoError(t, err)
	return dir
}

// reuserOf builds a pack whose one pattern reuses another and adds params.
func reuserOf(t *testing.T, reuses, params string) string {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, "pack.yaml", "id: example/reuser2\nname: Reuser\nversion: 0.1.0\n")
	write(t, dir, "patterns/guard/pattern.yaml",
		"id: example/guard\nreuses: "+reuses+"\nparameters:\n"+params)
	write(t, dir, "patterns/guard/text.yaml", "name: Guard\nsummary: Adds to a reused pattern.\n")
	return dir
}

func loadWithIaC(t *testing.T, dir string) error {
	t.Helper()
	_, err := pack.LoadSetDir(map[string]string{
		"iac":    filepath.Join("..", "..", "packs", "iac"),
		"reuser": dir,
	})
	return err
}

// A reused pattern detected by code has no model, so its parameters live on
// its code checks. Adding to one of those is allowed.
func TestReuseAddsToACodeCheckedPattern(t *testing.T) {
	dir := reuserOf(t, "infracost/dont-widen-access", "  any:\n    add: ['\"Resource\"\\s*:\\s*\"\\*\"']\n")
	require.NoError(t, loadWithIaC(t, dir))
}

func TestReuseAddRefusalsOnACodeCheckedPattern(t *testing.T) {
	t.Run("a parameter no block of the pattern takes", func(t *testing.T) {
		dir := reuserOf(t, "infracost/dont-widen-access", "  no_such_parameter:\n    add: [x]\n")
		err := loadWithIaC(t, dir)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "adds no_such_parameter, which infracost/dont-widen-access does not take")
		t.Log(err)
	})

	t.Run("an added value the block refuses", func(t *testing.T) {
		dir := reuserOf(t, "infracost/dont-widen-access", "  where:\n    add: [nowhere]\n")
		err := loadWithIaC(t, dir)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "detection.code[1]")
		t.Log(err)
	})
}

// A reuses text entry may name a pattern's text, and nothing else: the other
// files are the pattern's definition.
func TestPackReuseTextMustBeAPatternText(t *testing.T) {
	for _, tc := range []struct{ name, text string }{
		{"a pattern definition", "patterns/guard/pattern.yaml"},
		{"a kinds file", "patterns/guard/kinds.yaml"},
		{"a file that is not there", "patterns/guard/nothing.yaml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, "pack.yaml", "id: example/reuser3\nname: Reuser\nversion: 0.1.0\n"+
				"reuses:\n  - id: infracost/recommend\n    text: "+tc.text+"\n")
			write(t, dir, "patterns/guard/pattern.yaml", "id: example/guard\nreuses: infracost/recommend\n")
			write(t, dir, "patterns/guard/text.yaml", "name: Guard\nsummary: Adds to a reused pattern.\n")

			_, err := pack.LoadSetDir(map[string]string{
				"recommend": filepath.Join("..", "..", "packs", "recommend"),
				"reuser":    dir,
			})
			require.Error(t, err)
			assert.Contains(t, err.Error(), "which is not a pattern text file in this pack")
			t.Log(err)
		})
	}
}

// The pattern's own text is still accepted.
func TestPackReuseTextAcceptsAPatternText(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "pack.yaml", "id: example/reuser4\nname: Reuser\nversion: 0.1.0\n"+
		"reuses:\n  - id: infracost/recommend\n    text: patterns/guard/text.yaml\n")
	write(t, dir, "patterns/guard/pattern.yaml", "id: example/guard\nreuses: infracost/recommend\n")
	write(t, dir, "patterns/guard/text.yaml", "name: Guard\nsummary: Replacement words.\n")

	_, err := pack.LoadSetDir(map[string]string{
		"recommend": filepath.Join("..", "..", "packs", "recommend"),
		"reuser":    dir,
	})
	require.NoError(t, err)
}

// A working pack replaces an installed one of the same id whatever its path
// sorts as against that id, and is marked local.
func TestALocalPackReplacesAnInstalledOneWhateverItsPathSortsAs(t *testing.T) {
	installed := copyTree(t, filepath.Join("testdata", "reuser"), "pack.yaml", "name: Reuser", "name: Installed")
	for _, tc := range []struct {
		name  string
		local func(t *testing.T) string
	}{
		{"absolute path sorts before the id", func(t *testing.T) string {
			return copyTree(t, filepath.Join("testdata", "reuser"), "pack.yaml", "name: Reuser", "name: Local")
		}},
		{"relative path sorts after the id", func(t *testing.T) string {
			dir := copyTree(t, filepath.Join("testdata", "reuser"), "pack.yaml", "name: Reuser", "name: Local")
			t.Chdir(filepath.Dir(dir))
			return filepath.Base(dir)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local := tc.local(t)
			set, err := pack.LoadAll(packs.FS(), packs.Roots, []pack.Source{
				{ID: local, Dir: local, Kind: pack.KindLocal},
				{ID: "example/reuser", Dir: installed, Repo: "github.com/infracost/reuser", Kind: pack.KindInstalled},
			}, pack.Policy{})
			require.NoError(t, err)
			require.Empty(t, set.Skipped())
			kinds := map[string]pack.Kind{}
			for _, p := range set.Packs() {
				kinds[p.Manifest.ID] = p.Origin.Kind
				if p.Manifest.ID == "example/reuser" {
					assert.Equal(t, "Local", p.Manifest.Name)
				}
			}
			assert.Equal(t, map[string]pack.Kind{
				"example/reuser": pack.KindLocal, "infracost/agent-practice": pack.KindBuiltin, "infracost/iac": pack.KindBuiltin, "infracost/recommend": pack.KindBuiltin,
			}, kinds)
		})
	}
}

// A pack installed from a path registry is local but not a working copy, so a
// working pack of the same id still loads after it and replaces it.
func TestALocalPackReplacesAPathRegistryPackOfTheSameID(t *testing.T) {
	installed := copyTree(t, filepath.Join("testdata", "reuser"), "pack.yaml", "name: Reuser", "name: Installed")
	local := copyTree(t, filepath.Join("testdata", "reuser"), "pack.yaml", "name: Reuser", "name: Local")
	set, err := pack.LoadAll(packs.FS(), packs.Roots, []pack.Source{
		{ID: local, Dir: local, Kind: pack.KindLocal},
		{ID: "example/reuser", Dir: installed, Repo: "/abs/registry", Kind: pack.KindLocal},
	}, pack.Policy{})
	require.NoError(t, err)
	for _, p := range set.Packs() {
		if p.Manifest.ID == "example/reuser" {
			assert.Equal(t, "Local", p.Manifest.Name)
			assert.True(t, p.Origin.Working())
		}
	}
}
