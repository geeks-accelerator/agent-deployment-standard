// Command deployment-audit scores deployments against the Agent Deployment
// Standard. It only reads: it never deploys, applies config or changes a
// provider's settings.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/version"
)

const usage = `deployment-audit: score deployments against the Agent Deployment Standard.

Usage:
  deployment-audit --version
  deployment-audit --help

Not built yet: the audit itself. See README.md for status.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run returns the exit code: 0 for success, 2 when the scorecard couldn't run.
// Exit code 1 is reserved for "a required item failed".
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "--version", "-v":
		fmt.Fprintf(stdout, "deployment-audit v%s\n", version.Version)
		return 0
	case "--help", "-h":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "deployment-audit: unknown option %q\n\n%s", args[0], usage)
		return 2
	}
}
