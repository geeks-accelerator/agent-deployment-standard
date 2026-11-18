// Command deployment-audit scores deployments against the Agent Deployment
// Standard. It only reads: it never deploys, applies config or changes a
// provider's settings.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/railway"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/repo"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/snapshot"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/version"
)

const usage = `deployment-audit: score deployments against the Agent Deployment Standard.

Usage:
  deployment-audit --snapshot [options] > snapshot.json
  deployment-audit --version
  deployment-audit --help

Snapshot options:
  --workspace NAME      read one Railway workspace (name or ID); default: all
  --project NAME        read one Railway project (name or ID); default: all
  --env NAME            environment to read (default "production")
  --repo PATH           a local clone to read (repeatable)
  --repos-under DIR     read every clone up to two levels under DIR
  --concurrency N       Railway projects read at once (default 6)

Railway access: the railway CLI's login, or RAILWAY_API_TOKEN (an account or
workspace token) when set. Everything is read-only; variable values are never read.

Not built yet: the audit itself. See README.md for status.
`

// newTransport is replaced in tests.
var newTransport = railway.FromEnv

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
	case "--snapshot":
		return runSnapshot(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "deployment-audit: unknown option %q\n\n%s", args[0], usage)
		return 2
	}
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func runSnapshot(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("snapshot", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var opts railway.Options
	var repos multi
	var under string
	fs.StringVar(&opts.Workspace, "workspace", "", "")
	fs.StringVar(&opts.Project, "project", "", "")
	fs.StringVar(&opts.Environment, "env", "production", "")
	fs.Var(&repos, "repo", "")
	fs.StringVar(&under, "repos-under", "", "")
	fs.IntVar(&opts.Concurrency, "concurrency", 6, "")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(stderr, "deployment-audit --snapshot: %v\n\n%s", err, usage)
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "deployment-audit --snapshot: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	if opts.Concurrency < 1 || opts.Concurrency > 32 {
		fmt.Fprintln(stderr, "deployment-audit --snapshot: --concurrency must be between 1 and 32")
		return 2
	}

	paths := append([]string{}, repos...)
	if under != "" {
		found, err := repo.Discover(under, 2)
		if err != nil {
			fmt.Fprintf(stderr, "deployment-audit --snapshot: --repos-under: %v\n", err)
			return 2
		}
		paths = append(paths, found...)
	}
	var scanned []repo.Repo
	seen := map[string]bool{}
	for _, p := range paths {
		r, err := repo.Scan(p)
		if err != nil {
			fmt.Fprintf(stderr, "deployment-audit --snapshot: --repo %s: %v\n", p, err)
			return 2
		}
		if !seen[r.Path] {
			seen[r.Path] = true
			scanned = append(scanned, r)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	fleet, problems, err := railway.Collect(ctx, newTransport(), opts)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			fmt.Fprintln(stderr, "deployment-audit --snapshot: interrupted")
		} else {
			fmt.Fprintf(stderr, "deployment-audit --snapshot: railway: %v\n", err)
		}
		return 2
	}
	snap := snapshot.Build(fleet, scanned, problems, time.Now())

	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(snap); err != nil {
		fmt.Fprintf(stderr, "deployment-audit --snapshot: writing: %v\n", err)
		return 2
	}

	services, linked := 0, 0
	for _, l := range snap.Links {
		services++
		if l.Path != "" {
			linked++
		}
	}
	fmt.Fprintf(stderr, "Read %d Railway projects, %d %s services, %d local clones (%d services linked to a clone).\n",
		len(fleet.Projects), services, opts.Environment, len(scanned), linked)
	if len(problems) > 0 {
		fmt.Fprintf(stderr, "%d things couldn't be read; the items that need them will show as \"not checked\":\n", len(problems))
		for _, p := range problems {
			fmt.Fprintf(stderr, "  %s: %s\n", p.Scope, p.Message)
		}
	}
	return 0
}
