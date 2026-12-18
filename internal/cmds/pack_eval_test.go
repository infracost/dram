package cmds_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/infracost/dram/internal/cmds"
)

// evalRun runs pack eval and reports what it printed and the status it
// asked the process to exit with.
func evalRun(t *testing.T, args ...string) (string, int) {
	t.Helper()
	cmd := cmds.Root()
	cmd.SilenceUsage = true
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(append([]string{"pack", "eval"}, args...))
	err := cmd.Execute()
	if err == nil {
		return out.String(), 0
	}
	// A command that asked for a status gets it; anything else is the
	// ordinary failure the process exits 1 on.
	var exit *cmds.ExitError
	if errors.As(err, &exit) {
		return out.String(), exit.Code
	}
	return out.String(), 1
}

// evalPack copies the fixture pack somewhere writable so a test can break
// one of its rules.
func evalPack(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join("..", "eval", "testdata", "fixture")
	require.NoError(t, filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dir, rel), 0o700)
		}
		b, err := os.ReadFile(path) // #nosec G304 -- the test's own fixture pack
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, rel), b, 0o600)
	}))
	return dir
}

func TestPackEvalNamesEveryCaseThatDidNotPass(t *testing.T) {
	out, code := evalRun(t, evalPack(t))
	assert.Equal(t, 1, code, "a pattern ran none of its cases")
	assert.Contains(t, out, "fixture/branch-before-edit         [3/3]")
	assert.Contains(t, out, "fixture/tag-everything             [0/2] 2 unevaluable")
	assert.Regexp(t, `fixture/branch-before-edit.*\n\s+pos-1\s+seen\s+\S`, out, "a pattern's judged cases are listed under its tally")
	assert.NotContains(t, out, "  tag-everything pos-1 ", "an unevaluable case is left to the section that says what is missing")
	assert.Contains(t, out, "applies_to needs price_lookup, which this build does not run")
	assert.Contains(t, out, "Held to nothing")
}

func TestPackEvalFailsAndNamesTheCaseWhenARuleBreaks(t *testing.T) {
	dir := evalPack(t)
	path := filepath.Join(dir, "patterns", "branch-before-edit", "pattern.yaml")
	b, err := os.ReadFile(path) // #nosec G304 -- the test's own copy
	require.NoError(t, err)
	broken := bytes.ReplaceAll(b, []byte(`'^git\s+commit'`), []byte(`'^git\s+push'`))
	require.NotEqual(t, b, broken, "the rule under test was not found")
	require.NoError(t, os.WriteFile(path, broken, 0o600))

	out, code := evalRun(t, dir)
	assert.Equal(t, 1, code)
	assert.Contains(t, out, "Wrong answer:")
	assert.Contains(t, out, "fixture/branch-before-edit pos-1  expected seen, got none")
	assert.Contains(t, out, "fixture/branch-before-edit neg-1  expected opportunity, got none")
	assert.Contains(t, out, "a branch was made before the commit", "the case's own why line")
}

func TestPackEvalJSONNamesFailingAndUnevaluableSeparately(t *testing.T) {
	out, code := evalRun(t, evalPack(t), "--json")
	assert.Equal(t, 1, code)
	var v struct {
		Verdict     int      `json:"verdict"`
		Passed      int      `json:"passed"`
		Failed      int      `json:"failed"`
		Unevaluable int      `json:"unevaluable"`
		Errors      int      `json:"errors"`
		Unheld      []string `json:"unheld"`
		Results     []struct {
			Pattern, Case, Outcome, Expected, Got, Reason string
		} `json:"results"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &v))
	assert.Equal(t, 1, v.Verdict)
	assert.Equal(t, 3, v.Passed)
	assert.Equal(t, 0, v.Failed)
	assert.Equal(t, 2, v.Unevaluable)
	assert.Equal(t, []string{"fixture/tag-everything"}, v.Unheld)
	assert.Len(t, v.Results, 5)
}

func TestPackEvalCannotRunExitsTwo(t *testing.T) {
	t.Run("a pack that does not load", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "pack.yaml"),
			[]byte("id: bad/pack\nname: Bad\nversion: 1\n"), 0o600))
		_, code := evalRun(t, dir)
		assert.Equal(t, 2, code)
	})
	t.Run("a case with no fixture", func(t *testing.T) {
		dir := evalPack(t)
		cases := filepath.Join(dir, "patterns", "branch-before-edit", "eval", "fixtures", "branch-then-commit.json")
		require.NoError(t, os.Remove(cases))
		out, code := evalRun(t, dir)
		assert.Equal(t, 2, code)
		assert.Contains(t, out, "Could not run:")
		assert.Contains(t, out, "no fixture at")
	})
}

// The built-in packs are evaluated with no state directory, no account and
// no network. They are red only because right-size-it needs a block this
// build does not run, never because a case gave the wrong answer.
func TestPackEvalOverTheBuiltInPacksNeedsNothing(t *testing.T) {
	out, code := evalRun(t)
	assert.Equal(t, 1, code)
	assert.Contains(t, out, "infracost/plan-before-apply        [5/5]\n")
	assert.Contains(t, out, "held by deny-auto-approve, settings read 2026-10-12")
	assert.Contains(t, out, "infracost/recommend                [2/3] 1 unevaluable")
	assert.Contains(t, out, "infracost/dont-widen-access        [5/5]\n")
	assert.Contains(t, out, "infracost/price-before-apply       [5/5]\n")
	assert.Contains(t, out, "infracost/tag-what-it-creates      [5/5]\n")
	assert.Contains(t, out, "infracost/dont-drift               [5/5]\n")
	assert.NotContains(t, out, "Wrong answer:")
	assert.NotContains(t, out, "Could not run:")
}

func TestAnExitErrorWithNoCauseIsNotPrintedTwice(t *testing.T) {
	err := error(&cmds.ExitError{Code: 2})
	assert.True(t, errors.Is(err, cmds.ErrReported))
	assert.ErrorContains(t, &cmds.ExitError{Code: 2, Err: errors.New("pack.yaml is wrong")}, "pack.yaml is wrong")
}
