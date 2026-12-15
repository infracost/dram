// Command dram reviews local AI coding agent history.
package main

import (
	"errors"
	"fmt"
	"os"
	"runtime/debug"

	"github.com/infracost/dram/internal/cmds"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/version"
	"github.com/spf13/cobra"
)

// pluginCookieEnv is set when the host tries to launch every binary in its
// parser/provider plugin directory. This executable doesn't speak that
// protocol, so it exits at once rather than printing help to a gRPC client.
const pluginCookieEnv = "INFRACOST_PLUGIN"

func main() {
	if os.Getenv(pluginCookieEnv) != "" {
		fmt.Fprintln(os.Stderr, "dram is a standalone command, not a parser or provider plugin; install it on PATH instead of the plugin directory")
		os.Exit(1)
	}

	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(1536 << 20)
	}
	root := cmds.Root()
	root.Annotations = map[string]string{cobra.CommandDisplayNameAnnotation: config.CommandName}
	root.Version = version.Version

	if err := cmds.Execute(root, cmds.StopGrace); err != nil {
		if !errors.Is(err, cmds.ErrReported) {
			fmt.Fprintln(os.Stderr, "Error:", err)
		}
		var interrupted *cmds.InterruptedError
		if errors.As(err, &interrupted) {
			os.Exit(cmds.ExitInterrupted)
		}
		var exit *cmds.ExitError
		if errors.As(err, &exit) {
			os.Exit(exit.Code)
		}
		os.Exit(1)
	}
}
