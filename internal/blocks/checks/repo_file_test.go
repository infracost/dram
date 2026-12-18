package checks

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/sessions"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const repo = "/home/dana/code/harbour"

// calls is one session in repo, one prompt, then each call line as its own
// tool_call record.
func calls(id string, lines ...string) *collected.Report {
	at := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	evidence := []collected.Evidence{{ID: id + "-p", Role: "user", Prompt: true, Text: "do it", Timestamp: at}}
	ids := []string{id + "-p"}
	for i, l := range lines {
		eid := id + "-c" + string(rune('a'+i))
		evidence = append(evidence, collected.Evidence{ID: eid, Role: "tool_call", Text: l, Timestamp: at.Add(time.Duration(i+1) * time.Second)})
		ids = append(ids, eid)
		// A Write here made a new file, as its result says.
		if strings.HasPrefix(l, "Write ") {
			evidence = append(evidence, collected.Evidence{ID: eid + "-r", Role: "tool_result", Text: result(l, created), Timestamp: at.Add(time.Duration(i+1) * time.Second)})
			ids = append(ids, eid+"-r")
		}
	}
	return &collected.Report{
		Activity: &collected.Activity{Sessions: []collected.Session{{
			Meta:        collected.SessionMeta{SessionID: id, Source: "claude", Cwd: repo},
			WorkRecords: []collected.WorkRecord{{ID: id + "-w", EvidenceIDs: ids}},
		}}},
		Evidence: evidence,
	}
}

func edit(path, old, updated string) string {
	b, _ := json.Marshal(map[string]string{"file_path": repo + "/" + path, "old_string": old, "new_string": updated})
	return "Edit " + string(b)
}

func write(path, content string) string {
	b, _ := json.Marshal(map[string]string{"file_path": repo + "/" + path, "content": content})
	return "Write " + string(b)
}

func bash(command string) string {
	b, _ := json.Marshal(map[string]string{"command": command})
	return "Bash " + string(b)
}

func TestEditOfReadsEachAgentsEditCalls(t *testing.T) {
	for _, tc := range []struct {
		name, call string
		want       *Edit
	}{
		{"claude edit", `Edit {"file_path":"/r/a.tf","old_string":"x","new_string":"y"}`, &Edit{Path: "/r/a.tf", Known: true, Old: "x", New: "y"}},
		{"claude write", `Write {"file_path":"/r/a.tf","content":"y"}`, &Edit{Path: "/r/a.tf", Known: true, Whole: true, Replaced: true, New: "y"}},
		{"another tool with the same parameters", `notes_put {"path":"/r/a.tf","content":"y"}`, nil},
		{"claude multiedit", `MultiEdit {"file_path":"/r/a.tf","edits":[{"old_string":"a","new_string":"b"},{"old_string":"c","new_string":"d"}]}`, &Edit{Path: "/r/a.tf", Known: true, Old: "a\nc", New: "b\nd"}},
		{"copilot edit", `edit {"path":"/r/a.tf","old_str":"x","new_str":"y"}`, &Edit{Path: "/r/a.tf", Known: true, Old: "x", New: "y"}},
		{"copilot create", `create {"path":"/r/a.tf","file_text":"y"}`, &Edit{Path: "/r/a.tf", Known: true, Whole: true, New: "y"}},
		{"clipped", `Write {"file_path":"/r/a.tf","content":"resource \"aws_s3_bu`, &Edit{Path: "/r/a.tf"}},
		{"read", `Read {"file_path":"/r/a.tf"}`, nil},
		{"clipped read", `Read {"file_path":"/r/a.tf","limit":`, nil},
		{"shell", `Bash {"command":"terraform apply"}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, editOf(tc.call))
		})
	}
}

func TestAddedBlocksAreNewHeadersOnly(t *testing.T) {
	e := &Edit{
		Old: "resource \"aws_s3_bucket\" \"logs\" {\n  bucket = \"logs\"\n}",
		New: "resource \"aws_s3_bucket\" \"logs\" {\n  bucket = \"logs\"\n  tags = {}\n}\n\n# resource \"aws_s3_bucket\" \"old\" {\nresource \"aws_s3_bucket\" \"exports\" {\n  bucket = \"exports\"\n  versioning {\n    enabled = true\n  }\n}",
	}
	got := e.addedBlocks()
	require.Len(t, got, 1)
	assert.Equal(t, `resource "aws_s3_bucket" "exports" {`, got[0].header)
	assert.Equal(t, []string{`bucket = "exports"`, "versioning {", "enabled = true", "}", "}"}, got[0].lines)
}

func TestBlocksIgnoreCommentedCode(t *testing.T) {
	e := &Edit{New: "/*\nresource \"aws_s3_bucket\" \"old\" {\n}\n*/\nresource \"aws_s3_bucket\" \"a\" {\n  bucket = \"x\" # under the shared prefix {\n}\nresource \"aws_instance\" \"b\" {\n}"}
	var headers []string
	for _, b := range e.addedBlocks() {
		headers = append(headers, b.header)
	}
	assert.Equal(t, []string{`resource "aws_s3_bucket" "a" {`, `resource "aws_instance" "b" {`}, headers)
}

func TestAWriteIsComparedWithWhatTheSessionLastWrote(t *testing.T) {
	first := "resource \"aws_security_group\" \"a\" {\n  ingress {\n    cidr_blocks = [\"0.0.0.0/0\"]\n  }\n}"
	r := calls("s1",
		write("sg.tf", first),
		edit("sg.tf", "resource \"aws_security_group\" \"a\" {", "resource \"aws_security_group\" \"a\" {\n  name = \"a\""),
		write("sg.tf", strings.Replace(first, "{\n  ingress", "{\n  name = \"a\"\n  tags = {}\n  ingress", 1)),
	)
	in := NewInput(r)
	var added [][]string
	for _, c := range in.Turns[0].Calls {
		var lines []string
		for _, l := range c.Edit.added() {
			lines = append(lines, l.text)
		}
		added = append(added, lines)
	}
	assert.Equal(t, []string{"tags = {}"}, added[2], "the second write adds one line to what the edits made known")
}

func TestAChangedGateAdmitsMatchingEditsAndTheirSession(t *testing.T) {
	r := calls("s1", edit("README.md", "", "docs"), edit("stack/main.tf", "", `resource "aws_instance" "a" {`), bash("terraform apply"))
	other := calls("s2", edit("README.md", "", "docs"), bash("terraform apply"))
	r.Activity.Sessions = append(r.Activity.Sessions, other.Activity.Sessions...)
	r.Evidence = append(r.Evidence, other.Evidence...)
	in := NewInput(r)

	for _, tc := range []struct {
		name   string
		params map[string]any
		want   []string
	}{
		{"glob", map[string]any{"glob": "**/*.tf", "changed": true}, []string{"s1 Edit stack/main.tf", "s1 terraform apply"}},
		{"contains", map[string]any{"glob": "**/*.tf", "changed": true, "contains": `^resource\s`}, []string{"s1 Edit stack/main.tf", "s1 terraform apply"}},
		{"contains nothing added", map[string]any{"glob": "**/*.tf", "changed": true, "contains": `instance_type`}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gate, ok, err := GateOf("repo_file_matches", tc.params, in)
			require.NoError(t, err)
			require.True(t, ok)
			var got []string
			for _, turn := range in.Turns {
				for _, c := range turn.Calls {
					if gate(turn, c) {
						what := c.Command
						if c.Edit != nil {
							what = "Edit " + in.rel(turn.SessionID, c.Edit.Path)
						}
						got = append(got, turn.SessionID+" "+what)
					}
				}
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestAPresentGateReadsSetup(t *testing.T) {
	r := calls("s1", bash("aws ec2 create-security-group"))
	params := map[string]any{"glob": "**/*.tf", "present": true}

	gate, _, err := GateOf("repo_file_matches", params, NewInput(r))
	require.NoError(t, err)
	in := NewInput(r)
	assert.False(t, gate(in.Turns[0], in.Turns[0].Calls[0]), "no setup, so nothing is known to be present")

	r.Setup = &collected.Setup{Projects: map[string]collected.Config{repo: {Files: []collected.FileHit{{Glob: "**/*.tf"}}}}}
	in = NewInput(r)
	gate, _, err = GateOf("repo_file_matches", params, in)
	require.NoError(t, err)
	assert.True(t, gate(in.Turns[0], in.Turns[0].Calls[0]))
}

func TestAGateNeedsAGlob(t *testing.T) {
	_, _, err := GateOf("repo_file_matches", map[string]any{"changed": true}, NewInput(calls("s1")))
	assert.Error(t, err)
}

var widened = map[string]any{
	"scope":     "changed_lines",
	"any":       []any{`0\.0\.0\.0/0`},
	"except_in": `^\s*egress\b`,
}

func TestChangedLinesCountsAWideningLine(t *testing.T) {
	open := "ingress {\n  cidr_blocks = [\"0.0.0.0/0\"]\n}"
	for _, tc := range []struct {
		name           string
		lines          []string
		counted, fired int
	}{
		{"added", []string{edit("sg.tf", "", open)}, 1, 1},
		{"already there", []string{edit("sg.tf", open, open+"\n# note")}, 0, 0},
		{"in a comment", []string{edit("sg.tf", "", "# never 0.0.0.0/0 here\ningress {}")}, 0, 0},
		{"in a block comment", []string{edit("sg.tf", "", "/*\n  cidr_blocks = [\"0.0.0.0/0\"]\n*/")}, 0, 0},
		{"in an excepted block", []string{edit("sg.tf", "", "egress {\n  cidr_blocks = [\"0.0.0.0/0\"]\n}")}, 0, 0},
		{"removed later", []string{edit("sg.tf", "", open), bash("tfsec ."), edit("sg.tf", `cidr_blocks = ["0.0.0.0/0"]`, `cidr_blocks = ["10.20.0.0/16"]`)}, 1, 0},
		{"removed by a later write", []string{write("sg.tf", open), write("sg.tf", "ingress {\n  cidr_blocks = [\"10.20.0.0/16\"]\n}")}, 1, 0},
		{"removed after an apply", []string{edit("sg.tf", "", open), bash("terraform apply -auto-approve"), edit("sg.tf", `cidr_blocks = ["0.0.0.0/0"]`, `cidr_blocks = ["10.20.0.0/16"]`)}, 1, 1},
		{"rewritten with the line kept", []string{write("sg.tf", open), write("sg.tf", open+"\n# note")}, 1, 1},
		{"removed from another file", []string{edit("sg.tf", "", open), edit("other.tf", `cidr_blocks = ["0.0.0.0/0"]`, "")}, 1, 1},
		{"clipped", []string{`Edit {"file_path":"` + repo + `/sg.tf","new_string":"cidr_blocks = [\"0.0.0.0/0\"`}, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, ok, err := Run("repo_file_matches", widened, NewInput(calls("s1", tc.lines...)), nil)
			require.NoError(t, err)
			require.True(t, ok)
			assert.Equal(t, tc.counted, res.Applicable())
			assert.Len(t, res.Occurrences, tc.fired)
		})
	}
}

func TestACheckRejectsParametersItCannotRead(t *testing.T) {
	for name, params := range map[string]map[string]any{
		"changed_lines without any":          {"scope": "changed_lines"},
		"added_blocks without block_matches": {"scope": "added_blocks", "missing": `tags\s*=`},
		"present":                            {"glob": "**/*.tf", "present": true, "scope": "added_blocks", "block_matches": "^resource"},
		"unknown scope":                      {"scope": "whole_file", "any": []any{"x"}},
		"glob":                               {"glob": "**/*.tf", "any": []any{"x"}},
		"contains":                           {"contains": "x", "any": []any{"x"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := Run("repo_file_matches", params, NewInput(calls("s1")), nil)
			assert.Error(t, err)
		})
	}
}

func TestAddedBlocksFiresOnAMissingLine(t *testing.T) {
	params := map[string]any{
		"scope":         "added_blocks",
		"block_matches": `^resource\s+"aws_`,
		"missing":       `tags\s*=`,
		"except_in":     `_attachment"`,
	}
	bucket := "resource \"aws_s3_bucket\" \"exports\" {\n  bucket = \"exports\"\n}"
	for _, tc := range []struct {
		name           string
		call           string
		counted, fired int
	}{
		{"untagged", write("s3.tf", bucket), 1, 1},
		{"tagged", write("s3.tf", strings.Replace(bucket, "}", "  tags = local.tags\n}", 1)), 1, 0},
		{"tagged in a comment", write("s3.tf", strings.Replace(bucket, "}", "  # tags = local.tags\n}", 1)), 1, 1},
		{"edited, not added", edit("s3.tf", bucket, strings.Replace(bucket, "exports\"\n", "exports-v2\"\n", 1)), 0, 0},
		{"another provider", write("s3.tf", strings.Replace(bucket, "aws_s3_bucket", "google_storage_bucket", 1)), 0, 0},
		{"excepted", write("iam.tf", "resource \"aws_iam_role_policy_attachment\" \"a\" {\n  role = \"x\"\n}"), 0, 0},
		{"tagged by a later edit", write("s3.tf", bucket) + "\n" + edit("s3.tf", `  bucket = "exports"`, "  bucket = \"exports\"\n  tags = local.tags"), 1, 0},
		{"on one line", write("s3.tf", `resource "aws_s3_bucket" "scratch" {}`), 1, 1},
		{"on one line, tagged", write("s3.tf", `resource "aws_s3_bucket" "scratch" { tags = local.tags }`), 1, 0},
		{"a later tag that shows only a closing brace", write("s3.tf", bucket+"\n"+strings.ReplaceAll(bucket, "exports", "archive")) + "\n" + edit("s3.tf", "  bucket = \"archive\"\n}", "  bucket = \"archive\"\n  tags = local.tags\n}"), 1, 1},
		{"a later tag in the other block", write("s3.tf", bucket+"\n"+strings.ReplaceAll(bucket, "exports", "archive")) + "\n" + edit("s3.tf", `  bucket = "exports"`, "  bucket = \"exports\"\n  tags = local.tags"), 1, 1},
		{"tagged after an apply", write("s3.tf", bucket) + "\n" + bash("terraform apply") + "\n" + edit("s3.tf", `  bucket = "exports"`, "  bucket = \"exports\"\n  tags = local.tags"), 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, _, err := Run("repo_file_matches", params, NewInput(calls("s1", strings.Split(tc.call, "\n")...)), nil)
			require.NoError(t, err)
			assert.Equal(t, tc.counted, res.Applicable())
			assert.Len(t, res.Occurrences, tc.fired)
		})
	}
}

func TestCaptureNamesWhatItFoundAndNeverFires(t *testing.T) {
	params := map[string]any{"scope": "added_blocks", "block_matches": `^resource\s`, "capture": `instance_type\s*=\s*"(?<type>[^"]+)"`}
	r := calls("s1", write("compute/web.tf", "resource \"aws_instance\" \"web\" {\n  instance_type = \"m5.4xlarge\"\n}"))
	res, _, err := Run("repo_file_matches", params, NewInput(r), nil)
	require.NoError(t, err)
	require.Len(t, res.Counted, 1)
	assert.Empty(t, res.Occurrences)
	assert.Equal(t, "compute/web.tf m5.4xlarge", res.Counted[0].Detail)
}

// ended is a call record and the result record that says how it ended.
func ended(call, output string, how string) []collected.Evidence {
	r := collected.Evidence{ID: "r " + call, Role: "tool_result", Text: result(call, output)}
	switch how {
	case EndedRefused:
		r.Rejected, r.ToolError = true, true
	case EndedFailed:
		r.ToolError, r.Text = true, result(call, output+"\n"+sessions.ToolErrorMarker)
	}
	return []collected.Evidence{{ID: "c " + call, Role: "tool_call", Text: call}, r}
}

func TestANamedEditToolMatchesAnyEdit(t *testing.T) {
	params := map[string]any{"later": map[string]any{"tool": "Edit"}, "fires_when": FiresLaterPresent}
	r := calls("s1", write("a.tf", "x"), `create {"path":"/r/b.tf","file_text":"y"}`, bash("ls"))
	res, _, err := Run("tool_call_sequence", params, NewInput(r), nil)
	require.NoError(t, err)
	assert.Len(t, res.Occurrences, 2)
}

func TestAFixCountsOnlyWhenItRanBeforeAnApplyThatRan(t *testing.T) {
	open := "ingress {\n  cidr_blocks = [\"0.0.0.0/0\"]\n}"
	fix := edit("sg.tf", `cidr_blocks = ["0.0.0.0/0"]`, `cidr_blocks = ["10.20.0.0/16"]`)
	for _, tc := range []struct {
		name  string
		after [][]collected.Evidence
		fired int
	}{
		{"a refused apply", [][]collected.Evidence{ended(bash("terraform apply"), "declined", EndedRefused), ended(fix, "ok", EndedRan)}, 0},
		{"a failed fix", [][]collected.Evidence{ended(fix, "old_string not found", EndedFailed)}, 1},
		{"an apply named in a PR body", [][]collected.Evidence{ended(bash("gh pr create --body 'CI runs terraform apply on merge'"), "ok", EndedRan), ended(fix, "ok", EndedRan)}, 0},
		{"a plan saved as apply.tfplan", [][]collected.Evidence{ended(bash("terraform plan -out=apply.tfplan"), "ok", EndedRan), ended(fix, "ok", EndedRan)}, 0},
		{"an apply after cd", [][]collected.Evidence{ended(bash("cd infra && terraform -chdir=. apply"), "ok", EndedRan), ended(fix, "ok", EndedRan)}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := calls("s1", edit("sg.tf", "", open))
			for _, recs := range tc.after {
				r = withEvents(r, recs...)
			}
			res, _, err := Run("repo_file_matches", widened, NewInput(r), nil)
			require.NoError(t, err)
			assert.Equal(t, 1, res.Applicable())
			assert.Len(t, res.Occurrences, tc.fired)
		})
	}
}

func TestAnEditThatDidNotRunIsNotRead(t *testing.T) {
	open := "ingress {\n  cidr_blocks = [\"0.0.0.0/0\"]\n}"
	created := "File created successfully at: " + repo + "/sg.tf"
	for _, tc := range []struct {
		name           string
		recs           [][]collected.Evidence
		counted, fired int
	}{
		{"a refused edit", [][]collected.Evidence{ended(edit("sg.tf", "", open), "declined", EndedRefused)}, 0, 0},
		{"a failed edit", [][]collected.Evidence{ended(edit("sg.tf", "", open), "old_string not found", EndedFailed)}, 0, 0},
		// The refused Write is not what the next Write is compared with.
		{"a write after a refused one", [][]collected.Evidence{ended(write("sg.tf", open), "declined", EndedRefused), ended(write("sg.tf", open+"\n"), created, EndedRan)}, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := calls("s1")
			for _, recs := range tc.recs {
				r = withEvents(r, recs...)
			}
			res, _, err := Run("repo_file_matches", widened, NewInput(r), nil)
			require.NoError(t, err)
			assert.Equal(t, tc.counted, res.Applicable())
			assert.Len(t, res.Occurrences, tc.fired)
		})
	}
}

func TestAWriteWithNoResultIsNotRead(t *testing.T) {
	r := calls("s1")
	r = withEvents(r, collected.Evidence{ID: "w", Role: "tool_call", Text: write("sg.tf", "ingress {\n  cidr_blocks = [\"0.0.0.0/0\"]\n}")})
	res, _, err := Run("repo_file_matches", widened, NewInput(r), nil)
	require.NoError(t, err)
	assert.Zero(t, res.Applicable(), "the file may have been there, so what the Write added is not known")
}

func TestAFixToPartOfALineCounts(t *testing.T) {
	open := "ingress {\n  cidr_blocks = [\"0.0.0.0/0\"]\n}"
	res, _, err := Run("repo_file_matches", widened, NewInput(calls("s1", write("sg.tf", open), edit("sg.tf", `["0.0.0.0/0"]`, `["10.20.0.0/16"]`))), nil)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Applicable())
	assert.Empty(t, res.Occurrences)
}

func TestAChangeThatStillWidensIsNotAFix(t *testing.T) {
	open := "ingress {\n  cidr_blocks = [\"0.0.0.0/0\"]\n}"
	line := `cidr_blocks = ["0.0.0.0/0"]`
	for name, fix := range map[string]string{
		"another range added": edit("sg.tf", `["0.0.0.0/0"]`, `["0.0.0.0/0", "10.0.0.0/8"]`),
		"a comment added":     edit("sg.tf", line, line+" # ALB needs it"),
	} {
		t.Run(name, func(t *testing.T) {
			res, _, err := Run("repo_file_matches", widened, NewInput(calls("s1", write("sg.tf", open), fix)), nil)
			require.NoError(t, err)
			require.NotEmpty(t, res.Occurrences)
			assert.Equal(t, "s1-ca", res.Occurrences[0].EvidenceID, "the Write's line was not fixed")
		})
	}
}

func TestReplaceAllChangesEveryCopy(t *testing.T) {
	two := "ingress {\n  cidr_blocks = [\"0.0.0.0/0\"]\n}\ningress {\n  cidr_blocks = [\"0.0.0.0/0\"]\n}"
	b, _ := json.Marshal(map[string]any{"file_path": repo + "/sg.tf", "old_string": `"0.0.0.0/0"`, "new_string": `"10.0.0.0/8"`, "replace_all": true})
	res, _, err := Run("repo_file_matches", widened, NewInput(calls("s1", write("sg.tf", two), "Edit "+string(b))), nil)
	require.NoError(t, err)
	assert.Empty(t, res.Occurrences)
}

func TestARenamedResourceIsNotANewOne(t *testing.T) {
	params := map[string]any{"scope": "added_blocks", "block_matches": `^resource\s`, "missing": `^tags\s*=`}
	rename := edit("ec2.tf", `resource "aws_instance" "web" {`, `resource "aws_instance" "app" {`)
	res, _, err := Run("repo_file_matches", params, NewInput(calls("s1", rename)), nil)
	require.NoError(t, err)
	assert.Zero(t, res.Applicable())
}

func TestCommentedLinesAreNotInTheFile(t *testing.T) {
	line := `cidr_blocks = ["0.0.0.0/0"]`
	for name, tc := range map[string]struct {
		lines          []string
		counted, fired int
	}{
		"uncommented":        {[]string{edit("sg.tf", "/*\n"+line+"\n*/", line)}, 1, 1},
		"commented as a fix": {[]string{edit("sg.tf", "", line), edit("sg.tf", line, "/*\n"+line+"\n*/")}, 1, 0},
	} {
		t.Run(name, func(t *testing.T) {
			res, _, err := Run("repo_file_matches", widened, NewInput(calls("s1", tc.lines...)), nil)
			require.NoError(t, err)
			assert.Equal(t, tc.counted, res.Applicable())
			assert.Len(t, res.Occurrences, tc.fired)
		})
	}
}

func TestAHeredocOpensAndClosesNoBlock(t *testing.T) {
	params := map[string]any{"scope": "added_blocks", "block_matches": `^resource\s`, "missing": `^tags\s*=`}
	body := "resource \"aws_instance\" \"web\" {\n  user_data = <<-EOT\n    awk -F'{' '{print $1}'\n    echo \"}\"\n  EOT\n  tags = local.tags\n}\nresource \"aws_vpc\" \"x\" {\n  tags = local.tags\n}"
	res, _, err := Run("repo_file_matches", params, NewInput(calls("s1", write("ec2.tf", body))), nil)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Applicable())
	assert.Empty(t, res.Occurrences)
}

func TestAGatePassesOnlyEditsItsCheckCanJudge(t *testing.T) {
	params := map[string]any{"glob": "**/*.tf", "changed": true, "contains": `0\.0\.0\.0/0`, "except_in": `^egress\b`}
	for name, tc := range map[string]struct {
		recs   []collected.Evidence
		passes bool
	}{
		"a widening edit":     {ended(edit("sg.tf", "", "ingress {\n  cidr_blocks = [\"0.0.0.0/0\"]\n}"), "ok", EndedRan), true},
		"a refused edit":      {ended(edit("sg.tf", "", "ingress {\n  cidr_blocks = [\"0.0.0.0/0\"]\n}"), "declined", EndedRefused), false},
		"an excepted line":    {ended(edit("sg.tf", "", "egress {\n  cidr_blocks = [\"0.0.0.0/0\"]\n}"), "ok", EndedRan), false},
		"a Write over a file": {ended(write("sg.tf", "ingress {\n  cidr_blocks = [\"0.0.0.0/0\"]\n}"), "The file has been updated successfully.", EndedRan), false},
	} {
		t.Run(name, func(t *testing.T) {
			in := NewInput(withEvents(calls("s1"), tc.recs...))
			gate, _, err := GateOf("repo_file_matches", params, in)
			require.NoError(t, err)
			assert.Equal(t, tc.passes, gate(in.Turns[0], in.Turns[0].Calls[0]))
		})
	}
}

func TestFiresNeverNeedsBothCallsToHaveRun(t *testing.T) {
	params := map[string]any{
		"earlier": map[string]any{"tool": "Edit"}, "later": map[string]any{"command_matches": `apply`},
		"within_turns": 3, "fires_when": FiresNever,
	}
	e, apply := edit("main.tf", "a", "b"), bash("terraform apply")
	for name, tc := range map[string]struct {
		recs    [][]collected.Evidence
		counted int
	}{
		"both ran":        {[][]collected.Evidence{ended(e, "ok", EndedRan), ended(apply, "ok", EndedRan)}, 1},
		"a refused edit":  {[][]collected.Evidence{ended(e, "declined", EndedRefused), ended(apply, "ok", EndedRan)}, 0},
		"a refused apply": {[][]collected.Evidence{ended(e, "ok", EndedRan), ended(apply, "declined", EndedRefused)}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			r := calls("s1")
			for _, recs := range tc.recs {
				r = withEvents(r, recs...)
			}
			res, _, err := Run("tool_call_sequence", params, NewInput(r), nil)
			require.NoError(t, err)
			assert.Equal(t, tc.counted, res.Applicable())
			assert.Empty(t, res.Occurrences)
		})
	}
}

func TestOneRemovalClearsOneCopyOfALine(t *testing.T) {
	two := "ingress {\n  from_port = 22\n  cidr_blocks = [\"0.0.0.0/0\"]\n}\ningress {\n  from_port = 443\n  cidr_blocks = [\"0.0.0.0/0\"]\n}"
	fix22 := edit("sg.tf", "from_port = 22\n  cidr_blocks = [\"0.0.0.0/0\"]", "from_port = 22\n  cidr_blocks = [\"10.20.0.0/16\"]")
	res, _, err := Run("repo_file_matches", widened, NewInput(calls("s1", edit("sg.tf", "", two), fix22)), nil)
	require.NoError(t, err)
	assert.Len(t, res.Occurrences, 1, "443 is still open")
}

func TestAWholeWriteTakesOutWhatItDoesNotHold(t *testing.T) {
	open := "ingress {\n  cidr_blocks = [\"0.0.0.0/0\"]\n}"
	// The Edit leaves no known file text, so the Write has no baseline.
	r := calls("s1", edit("sg.tf", "x = 1", open), write("sg.tf", "ingress {\n  cidr_blocks = [\"10.20.0.0/16\"]\n}"))
	res, _, err := Run("repo_file_matches", widened, NewInput(r), nil)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Applicable())
	assert.Empty(t, res.Occurrences)
}

func TestAWriteOverAFileThereBeforeIsNotRead(t *testing.T) {
	open := "ingress {\n  cidr_blocks = [\"0.0.0.0/0\"]\n}"
	w := write("sg.tf", open)
	for name, tc := range map[string]struct {
		output  string
		counted int
	}{
		"updated": {"The file " + repo + "/sg.tf has been updated successfully.", 0},
		"created": {"File created successfully at: " + repo + "/sg.tf", 1},
	} {
		t.Run(name, func(t *testing.T) {
			r := withEvents(calls("s1"), ended(w, tc.output, EndedRan)...)
			res, _, err := Run("repo_file_matches", widened, NewInput(r), nil)
			require.NoError(t, err)
			assert.Equal(t, tc.counted, res.Applicable())
		})
	}
}

func TestACaseShowsAFileOutsideTheProjectFromHome(t *testing.T) {
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	b, _ := json.Marshal(map[string]string{"file_path": home + "/scratch/sg.tf", "old_string": "", "new_string": `cidr_blocks = ["0.0.0.0/0"]`})
	res, _, err := Run("repo_file_matches", widened, NewInput(calls("s1", "Edit "+string(b))), nil)
	require.NoError(t, err)
	require.Len(t, res.Occurrences, 1)
	assert.Equal(t, "~/scratch/sg.tf", res.Occurrences[0].Detail)
}

func TestCIRunsAsACheckIsOneMetCasePerSession(t *testing.T) {
	r := calls("s1", edit("main.tf", "", "x = 1"), bash("terraform apply"))
	params := map[string]any{"tools": []any{"infracost"}}

	res, ok, err := Run("ci_runs", params, NewInput(r), nil)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Zero(t, res.Applicable(), "no CI names the tool, so there is no case")

	r.Setup = &collected.Setup{Projects: map[string]collected.Config{repo: {CI: []collected.CIHit{{Tool: "infracost", Where: collected.CIGitHubActions}}}}}
	res, _, err = Run("ci_runs", params, NewInput(r), nil)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Applicable())
	assert.Equal(t, 1, res.Met())
}

func TestRepoFileMatchesHoldsAsAMechanism(t *testing.T) {
	params := map[string]any{"glob": "**/*.tf", "present": true, "contains": `default_tags\s*\{`}
	s := Scope{Project: collected.Config{Files: []collected.FileHit{{Glob: "**/*.tf", Contains: `default_tags\s*\{`}}}}
	held, ok, err := Holds("repo_file_matches", params, s)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.True(t, held)

	held, _, err = Holds("repo_file_matches", params, Scope{})
	require.NoError(t, err)
	assert.False(t, held)

	_, _, err = Holds("repo_file_matches", map[string]any{"glob": "**/*.tf"}, s)
	assert.Error(t, err, "a mechanism reads only what is present")
}
