// Package ui holds terminal styling, prompts, spinners and the banner.
package ui

import (
	"fmt"
	"os"
	"strings"
)

// Success prints a green checkmark followed by the message.
func Success(msg string) {
	_, _ = fmt.Fprintf(output, "  %s  %s\n", MarkPass(), msg)
}

// Warn prints a yellow warning symbol followed by the message.
func Warn(msg string) {
	_, _ = fmt.Fprintf(output, "  %s  %s\n", MarkWarn(), msg)
}

// Warnf prints a yellow warning symbol followed by a formatted message.
func Warnf(format string, args ...any) {
	Warn(fmt.Sprintf(format, args...))
}

// Fail prints a red cross followed by the message.
func Fail(msg string) {
	_, _ = fmt.Fprintf(output, "  %s  %s\n", MarkFail(), msg)
}

// Hint prints msg after an arrow indented by indent spaces.
func Hint(indent int, msg string) {
	_, _ = fmt.Fprintf(output, "%s%s  %s\n", strings.Repeat(" ", indent), MarkHint(), msg)
}

// IsInteractive reports whether prompts can run: stdin is a terminal and the
// controlling terminal opens. huh opens /dev/tty itself, so checking stdin
// alone is not enough.
func IsInteractive() bool { return interactive() }

// HasTerminal reports whether a person is at a terminal even though stdin is
// not one, as when an install script piped to a shell starts setup. Prompts
// then read the controlling terminal themselves.
func HasTerminal() bool { return isTerminal(os.Stderr) && canOpenControllingTTY() }

var interactive = terminalInteractive

func terminalInteractive() bool {
	return isTerminal(os.Stdin) && canOpenControllingTTY()
}
