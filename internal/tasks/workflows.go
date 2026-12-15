package tasks

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/sessions"
)

// Later user turns in a recurring workflow that redo or reject its output.
// The generic correction tag covers code rework; these cover delegated tasks.
var workflowCorrection = regexp.MustCompile(`(?i)\b(that'?s (wrong|not right|incorrect)|try again|redo|re-?run|not what i (asked|wanted|meant)|you (missed|forgot)|still (wrong|broken|failing)|undo|revert)\b`)
var promptDigits = regexp.MustCompile(`\d+`)
var promptSpace = regexp.MustCompile(`\s+`)

const workflowRetryGap = time.Hour
const workflowPromptMinChars = 40

// workflowIdentity names the reusable artifact a session ran. Saved skills and
// commands are explicit; otherwise an identical opening request is recognized.
func workflowIdentity(meta collected.SessionMeta, events []*collected.Evidence) (key, kind, label string) {
	if len(meta.Commands) > 0 {
		return "command:" + meta.Commands[0], "command", ""
	}
	if len(meta.Skills) > 0 {
		return "skill:" + meta.Skills[0], "skill", ""
	}
	for _, e := range events {
		if e.Role != "user" {
			continue
		}
		text := strings.ToLower(strings.TrimSpace(e.Text))
		text = promptSpace.ReplaceAllString(promptDigits.ReplaceAllString(text, "#"), " ")
		if len([]rune(text)) < workflowPromptMinChars {
			return "", "", ""
		}
		return "prompt:" + collected.Hash([]byte(sessions.Truncate(text, 4000)))[:16], "prompt", shortRequest(e.Text)
	}
	return "", "", ""
}

// shortRequest is the start of a request, cut on a word, to name it by.
func shortRequest(text string) string {
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#*->")); line != "" {
			text = line
			break
		}
	}
	words := strings.Fields(text)
	out := ""
	for _, w := range words {
		if len([]rune(out))+1+len([]rune(w)) > 50 {
			return out + "…"
		}
		out = strings.TrimSpace(out + " " + w)
	}
	return out
}

func workflowHeadless(meta collected.SessionMeta, userTurns int) bool {
	return Unattended(meta) || userTurns <= 1
}

// Unattended is a session nobody was at the keyboard for: started by a
// scheduler, an SDK or another agent.
func Unattended(meta collected.SessionMeta) bool {
	return Headless(meta) || meta.Subagent
}

// Headless is a session an agent CLI ran without a terminal: any Claude Code
// SDK entrypoint (sdk-cli, sdk-ts, sdk-py) or codex exec.
func Headless(meta collected.SessionMeta) bool {
	return strings.HasPrefix(collected.RawText(meta.Entrypoint), "sdk-") || collected.RawText(meta.Originator) == "codex_exec" || collected.RawText(meta.Origin) == "exec"
}

func workflowRun(meta collected.SessionMeta, events []*collected.Evidence) *collected.WorkflowRun {
	userTurns, toolResults := 0, 0
	corrections, ids := []string{}, []string{}
	var last *collected.Evidence
	for _, e := range events {
		switch e.Role {
		case "user":
			userTurns++
			if userTurns == 1 {
				ids = append(ids, e.ID)
			} else if slices.Contains(e.Tags, "correction") || workflowCorrection.MatchString(e.Text) {
				corrections = append(corrections, e.ID)
			}
		case "tool_result":
			toolResults++
			last = e
		}
	}
	if len(ids) == 0 && len(events) > 0 {
		ids = append(ids, events[0].ID)
	}
	unresolved := last != nil && last.ToolError
	if last != nil {
		ids = append(ids, last.ID)
	}
	run := &collected.WorkflowRun{SessionID: meta.SessionID, Headless: workflowHeadless(meta, userTurns), Unattended: Unattended(meta), ToolResults: toolResults, UnresolvedError: unresolved, Success: toolResults > 0 && !unresolved, Corrections: len(corrections), EvidenceIDs: Unique(append(ids, corrections...))}
	if len(events) > 0 {
		run.StartedAt, run.Day = events[0].Timestamp, events[0].Timestamp.UTC().Format(time.DateOnly)
	}
	return run
}

// DetectWorkflows finds work run repeatedly from a saved skill, command or
// identical request across distinct days.
func DetectWorkflows(r *collected.Report, policy WorkflowRules) *collected.Workflows {
	groups := map[string][]*collected.WorkflowRun{}
	kinds, labels := map[string]string{}, map[string]string{}
	for _, s := range SessionEvents(r, false) {
		key, kind, label := workflowIdentity(s.Session.Meta, s.Events)
		if key == "" {
			continue
		}
		run := workflowRun(s.Session.Meta, s.Events)
		if run.StartedAt.IsZero() {
			continue
		}
		groups[key] = append(groups[key], run)
		kinds[key] = kind
		if labels[key] == "" {
			labels[key] = label
		}
	}
	rows := []collected.Workflow{}
	for _, key := range slices.Sorted(maps.Keys(groups)) {
		if row := workflowRow(key, kinds[key], labels[key], groups[key]); row.Days >= policy.MinDays {
			rows = append(rows, row)
		}
	}
	return &collected.Workflows{Workflows: rows}
}

// workflowRow tallies one workflow's runs, in start order, marking each
// quick re-run of a failed or corrected run as a retry.
func workflowRow(key, kind, label string, runs []*collected.WorkflowRun) collected.Workflow {
	slices.SortStableFunc(runs, func(a, b *collected.WorkflowRun) int {
		return a.StartedAt.Compare(b.StartedAt)
	})
	days, successDays := map[string]bool{}, map[string]bool{}
	row := collected.Workflow{ID: key, Kind: kind, Label: label, Runs: len(runs), RunDetails: runs}
	corrected, headless := 0, 0
	ids := []string{}
	for i, run := range runs {
		days[run.Day] = true
		// A quick re-run only counts as a retry when the previous run failed or
		// was corrected; back-to-back successful runs are batches.
		if i > 0 {
			prev := runs[i-1]
			run.Retry = (!prev.Success || prev.Corrections > 0) && run.Day == prev.Day && run.StartedAt.Sub(prev.StartedAt) < workflowRetryGap
		}
		if run.Corrections > 0 {
			corrected++
		}
		if run.Success {
			successDays[run.Day] = true
		}
		if run.Unattended {
			row.UnattendedRuns++
		}
		if run.Headless {
			headless++
		}
		if run.UnresolvedError {
			row.UnresolvedErrorRuns++
		}
		if run.ToolResults > 0 {
			row.CheckedRuns++
		}
		ids = append(ids, run.EvidenceIDs...)
	}
	row.Days, row.SuccessfulDays, row.EvidenceIDs = len(days), len(successDays), Unique(ids)
	row.CorrectionRatePercent = Percent(corrected, len(runs))
	// An identical long request typed by hand on many days is a candidate
	// for a saved command, not evidence of a maintained workflow.
	row.SavedArtifact = kind != "prompt" || headless*2 > len(runs)
	return row
}
