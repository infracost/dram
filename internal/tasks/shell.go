package tasks

import (
	"regexp"
	"slices"
	"strings"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/sessions"
)

// shellRun is one command a shell line ran: its words with quotes
// removed, without its redirections, and whether it redirected output to a
// file.
type shellRun struct {
	argv   []string
	writes bool
}

// shellWords splits a shell script into its commands. Quoted text stays one
// word, so a commit message or PR body is never read as commands; heredoc
// bodies, here-strings and comments are skipped. It is a reading of the
// script's structure, not a shell: anything it can't follow ends a word.
func shellWords(script string) []shellRun {
	var (
		out     []shellRun
		cmd     shellRun
		word    strings.Builder
		inWord  bool
		pending []string // heredoc end markers waiting for the next line
		// redirect is what the next word is: an output or input file.
		redirect rune
	)
	endWord := func() {
		if !inWord {
			return
		}
		w := word.String()
		word.Reset()
		inWord = false
		switch redirect {
		case '>':
			cmd.writes = cmd.writes || w != "/dev/null"
		case 0:
			cmd.argv = append(cmd.argv, w)
		}
		redirect = 0
	}
	endCommand := func() {
		endWord()
		redirect = 0
		if len(cmd.argv) > 0 || cmd.writes {
			out = append(out, cmd)
		}
		cmd = shellRun{}
	}
	r := []rune(script)
	for i := 0; i < len(r); i++ {
		c := r[i]
		switch {
		case c == '\\' && i+1 < len(r):
			i++
			if r[i] != '\n' {
				word.WriteRune(r[i])
				inWord = true
			}
		case c == '\'':
			end := slices.Index(r[i+1:], '\'')
			if end < 0 {
				end = len(r) - i - 1
			}
			word.WriteString(string(r[i+1 : i+1+end]))
			inWord, i = true, i+1+end
		case c == '"':
			j := i + 1
			for ; j < len(r) && r[j] != '"'; j++ {
				if r[j] == '\\' && j+1 < len(r) {
					j++
				}
				word.WriteRune(r[j])
			}
			inWord, i = true, j
		case c == '#' && !inWord:
			for i+1 < len(r) && r[i+1] != '\n' {
				i++
			}
		case c == '\n':
			endCommand()
			for len(pending) > 0 && i+1 < len(r) {
				next := slices.Index(r[i+1:], '\n')
				if next < 0 {
					next = len(r) - i - 1
				}
				if strings.TrimLeft(string(r[i+1:i+1+next]), "\t") == pending[0] {
					pending = pending[1:]
				}
				i += 1 + next
			}
			pending = nil
		case c == ';' || c == '|' || c == '&' || c == '(' || c == ')' || c == '`' || c == '{' && !inWord || c == '}' && !inWord:
			endCommand()
		case c == '$' && i+2 < len(r) && r[i+1] == '(' && r[i+2] == '(':
			// Arithmetic expansion runs no command.
			if end := strings.Index(string(r[i:]), "))"); end >= 0 {
				i += len([]rune(string(r[i:])[:end])) + 1
			}
		case c == '$' && i+1 < len(r) && r[i+1] == '(':
			endCommand()
		case c == '>' || c == '<':
			// A file descriptor number before the operator is not a word.
			if inWord && strings.Trim(word.String(), "0123456789") == "" {
				word.Reset()
				inWord = false
			}
			endWord()
			switch {
			case c == '<' && i+2 < len(r) && r[i+1] == '<' && r[i+2] == '<':
				// A here-string's word is input text.
				i += 2
				redirect = '<'
			case c == '<' && i+1 < len(r) && r[i+1] == '<':
				i++
				if i+1 < len(r) && r[i+1] == '-' {
					i++
				}
				if m := heredocMarker.FindStringSubmatch(string(r[i+1:])); m != nil {
					pending = append(pending, m[1]+m[2]+m[3])
					i += len([]rune(m[0]))
				}
			case c == '>' && i+1 < len(r) && r[i+1] == '&':
				// >&2 duplicates a descriptor; it writes no file.
				i++
				redirect = '&'
			default:
				for i+1 < len(r) && r[i+1] == '>' {
					i++
				}
				redirect = c
			}
		case c == ' ' || c == '\t' || c == '\r':
			endWord()
		default:
			word.WriteRune(c)
			inWord = true
		}
	}
	endCommand()
	return out
}

// heredocMarker is a heredoc's end marker after <<: a word, bare or quoted.
var heredocMarker = regexp.MustCompile(`^\s*(?:'([A-Za-z_]\w*)'|"([A-Za-z_]\w*)"|([A-Za-z_]\w*))`)

// Words that lead a command without being it: shell keywords, and wrappers
// that run the rest, some with an argument of their own.
var (
	shellKeywords = map[string]bool{"do": true, "then": true, "else": true, "elif": true, "if": true, "while": true, "until": true, "!": true, "time": true, "nohup": true, "env": true, "command": true, "sudo": true, "npx": true, "bunx": true}
	wrapperArgs   = map[string]int{"timeout": 1, "uv": 1, "poetry": 1, "pipenv": 1, "bundle": 1}
	assignment    = regexp.MustCompile(`^[A-Za-z_]\w*=`)
	commandWord   = regexp.MustCompile(`^[\w./~+-][\w./~+:@-]*$`)
	notCommands   = map[string]bool{"done": true, "fi": true, "esac": true, "for": true, "case": true, "in": true, "function": true}
)

// argv drops a command's leading keywords, assignments and wrappers, and is
// empty when what is left can't name a command.
func argv(words []string) []string {
	for len(words) > 0 {
		switch w := words[0]; {
		case shellKeywords[w] || assignment.MatchString(w):
			words = words[1:]
		case wrapperArgs[w] > 0 && len(words) > 1:
			words = words[1+wrapperArgs[w]:]
		default:
			if !commandWord.MatchString(w) || notCommands[w] {
				return nil
			}
			return words
		}
	}
	return nil
}

// ShellCommand is the command line a shell tool call ran, or "" for a call
// that is not a shell call.
func ShellCommand(call string) string {
	name, args, _ := strings.Cut(strings.TrimSpace(call), " ")
	if !shellTools[strings.ToLower(name)] {
		return ""
	}
	return shellCommand(args)
}

// ShellTool reports whether name is an agent's shell tool.
func ShellTool(name string) bool { return shellTools[strings.ToLower(name)] }

// ShellArgv is the commands a shell tool call ran, each as its argv after
// any leading environment assignments and wrappers such as timeout. A call
// that is not a shell call ran none.
func ShellArgv(call string) [][]string {
	name, args, _ := strings.Cut(strings.TrimSpace(call), " ")
	if !shellTools[strings.ToLower(name)] {
		return nil
	}
	out := [][]string{}
	for _, c := range shellWords(shellCommand(args)) {
		if a := argv(c.argv); len(a) > 0 {
			out = append(out, a)
		}
	}
	return out
}

// Commands that change files: whatever their arguments, with an in-place
// flag, or a git subcommand that changes the working tree or history.
var (
	fileWriters = map[string]bool{"rm": true, "mv": true, "cp": true, "touch": true, "mkdir": true, "tee": true, "ln": true, "chmod": true, "patch": true, "black": true}
	inPlace     = map[string]*regexp.Regexp{"sed": regexp.MustCompile(`^-[a-zA-Z]*i`), "perl": regexp.MustCompile(`^-\w*i`), "gofmt": regexp.MustCompile(`^-w$`), "goimports": regexp.MustCompile(`^-w$`), "prettier": regexp.MustCompile(`^--write$`)}
	gitWrites   = map[string]bool{"commit": true, "push": true, "apply": true, "am": true, "cherry-pick": true, "checkout": true, "switch": true, "reset": true, "restore": true, "merge": true, "rebase": true, "pull": true, "stash": true, "mv": true, "rm": true, "revert": true}
)

func writesFiles(c shellRun) bool {
	a := argv(c.argv)
	if c.writes {
		return true
	}
	if len(a) == 0 {
		return false
	}
	head := a[0][strings.LastIndex(a[0], "/")+1:]
	if fileWriters[head] {
		return true
	}
	if re := inPlace[head]; re != nil {
		return slices.ContainsFunc(a[1:], re.MatchString)
	}
	if head != "git" {
		return false
	}
	for i := 1; i < len(a); i++ {
		switch {
		case a[i] == "-C" || a[i] == "-c":
			i++
		case strings.HasPrefix(a[i], "-"):
		default:
			return gitWrites[a[i]]
		}
	}
	return false
}

// ChangesFiles reports whether any of these tool calls changed files: with
// an edit tool, or a shell command that writes, edits in place or changes
// the repository. A call whose result failed or was declined changed
// nothing.
func ChangesFiles(events []*collected.Evidence) bool {
	failed := map[string]bool{}
	for _, e := range events {
		if e.Role == "tool_result" && e.ToolError {
			failed[sessions.ResultCall(e.Text)] = true
		}
	}
	for _, e := range events {
		if e.Role != "tool_call" || failed[sessions.Truncate(e.Text, sessions.MaxResultCall)] {
			continue
		}
		if edit, _ := classifyCall(e.Text); edit {
			return true
		}
		name, args, _ := strings.Cut(strings.TrimSpace(e.Text), " ")
		if shellTools[strings.ToLower(name)] && slices.ContainsFunc(shellWords(shellCommand(args)), writesFiles) {
			return true
		}
	}
	return false
}
