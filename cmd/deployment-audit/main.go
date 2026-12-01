// Command deployment-audit scores deployments against the Agent Deployment
// Standard. It only reads: it never deploys, applies config or changes a
// provider's settings.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/audit"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/history"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/cloudflare"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/github"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/railway"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/supabase"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/repo"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/report"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/snapshot"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/version"
)

const usage = `deployment-audit: score deployments against the Agent Deployment Standard.

Usage:
  deployment-audit [read options] [audit options]      audit the fleet (the default)
  deployment-audit --snapshot [read options] > snap.json
  deployment-audit --history DIR [--project P] [--html FILE]
  deployment-audit --rules
  deployment-audit --version | --help

Read options:
  --providers LIST      providers to read (default "railway,github,cloudflare,supabase")
  --cloudflare-token-file FILE
                        a read-only Cloudflare API token (default
                        ~/.config/deployment-audit/cloudflare-token, chmod 600;
                        or CLOUDFLARE_API_TOKEN). Without one, domains are only
                        probed from outside.
  --supabase-token-file FILE
                        a Supabase personal access token (default
                        ~/.config/deployment-audit/supabase-token, chmod 600;
                        or SUPABASE_ACCESS_TOKEN). Without one, the supabase
                        CLI's read-only commands are used, and advisors aren't read.
  --workspace NAME      one Railway workspace (name or ID); default: all
  --project NAME        one Railway project (name or ID); default: all
  --env NAME            environment to read (default "production")
  --repo PATH           a local clone to read (repeatable)
  --repos-under DIR     every clone up to two levels under DIR
  --concurrency N       Railway projects and GitHub repos read at once (default 6)
  --offline FILE        score a saved snapshot instead of reading the providers

Audit options:
  --values FILE         the fleet's own values and central declines (JSON)
  --recorded FILE       drills recorded by hand (JSON)
  --json                print the results as JSON instead of text
  --matrix              print the Markdown status page instead of text
  --html FILE           also write the HTML report to FILE
  --save DIR            save the results in DIR (skipped when nothing changed)
  --always              with --save, write even when nothing changed
  --compare FILE        list what changed since a saved results file
  --verbose             list passing items too
  --status              only the live-state items (is everything up?)

Exit codes: 0 no required failures, 1 a required item failed, 2 couldn't run.

Access: Railway through the railway CLI's login, or RAILWAY_API_TOKEN; GitHub
through the gh CLI's login, or GITHUB_TOKEN; Cloudflare through a read-only
token; Supabase through a scoped read-only token, or the supabase CLI's login.
Everything is read-only: GraphQL queries and REST GETs only, plus a DNS lookup
and three connections to each custom domain. Variable values, secrets and logs
are never read.
`

// newTransport, newGitHub, collectCloudflare and now are replaced in tests.
var (
	newTransport      = railway.FromEnv
	newGitHub         = github.FromEnv
	collectCloudflare = cloudflare.Collect
	collectSupabase   = supabase.Collect
	now               = time.Now
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run returns the exit code: 0 for success, 1 when a required item failed,
// 2 when the scorecard couldn't run.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "--version", "-v":
			fmt.Fprintf(stdout, "deployment-audit v%s\n", version.Version)
			return 0
		case "--help", "-h":
			fmt.Fprint(stdout, usage)
			return 0
		case "--rules":
			return runRules(stdout)
		case "--snapshot":
			return runSnapshot(args[1:], stdout, stderr)
		case "--history":
			return runHistory(args[1:], stdout, stderr)
		}
	}
	return runAudit(args, stdout, stderr)
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

// readFlags are the options shared by --snapshot and the audit.
type readFlags struct {
	providers string
	cfToken   string
	sbToken   string
	opts      railway.Options
	repos     multi
	under     string
	offline   string
}

func (r *readFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&r.providers, "providers", "railway,github,cloudflare,supabase", "")
	fs.StringVar(&r.sbToken, "supabase-token-file", "", "")
	fs.StringVar(&r.cfToken, "cloudflare-token-file", "", "")
	fs.StringVar(&r.opts.Workspace, "workspace", "", "")
	fs.StringVar(&r.opts.Project, "project", "", "")
	fs.StringVar(&r.opts.Environment, "env", "production", "")
	fs.Var(&r.repos, "repo", "")
	fs.StringVar(&r.under, "repos-under", "", "")
	fs.IntVar(&r.opts.Concurrency, "concurrency", 6, "")
	fs.StringVar(&r.offline, "offline", "", "")
}

func fail(stderr io.Writer, format string, a ...any) int {
	fmt.Fprintf(stderr, "deployment-audit: "+format+"\n", a...)
	return 2
}

func parse(fs *flag.FlagSet, args []string, stderr io.Writer) bool {
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(stderr, "deployment-audit: %v\n\n%s", err, usage)
		return false
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "deployment-audit: unexpected argument %q\n\n%s", fs.Arg(0), usage)
		return false
	}
	return true
}

// read builds the snapshot: from Railway and the clones, or from a file.
func (r *readFlags) read(stderr io.Writer) (*snapshot.Snapshot, int) {
	if r.offline != "" {
		b, err := os.ReadFile(r.offline)
		if err != nil {
			return nil, fail(stderr, "--offline: %v", err)
		}
		var s snapshot.Snapshot
		if err := json.Unmarshal(b, &s); err != nil {
			return nil, fail(stderr, "--offline %s: %v", r.offline, err)
		}
		if p := r.opts.Project; p != "" && s.Railway != nil {
			var keep []railway.Project
			for _, pr := range s.Railway.Projects {
				if pr.Name == p || pr.ID == p {
					keep = append(keep, pr)
				}
			}
			s.Railway.Projects = keep
			var links []snapshot.Link
			for _, l := range s.Links {
				if l.Project == p {
					links = append(links, l)
				}
			}
			s.Links = links
		}
		return &s, 0
	}
	for _, p := range strings.Split(r.providers, ",") {
		if p = strings.TrimSpace(p); p != "railway" && p != "github" && p != "cloudflare" && p != "supabase" && p != "" {
			return nil, fail(stderr, "--providers: unknown provider %q (railway, github, cloudflare, supabase)", p)
		}
	}
	if !strings.Contains(","+r.providers+",", ",railway,") {
		return nil, fail(stderr, "--providers must include railway: GitHub items are scored for the repos Railway deploys from")
	}
	if r.opts.Concurrency < 1 || r.opts.Concurrency > 32 {
		return nil, fail(stderr, "--concurrency must be between 1 and 32")
	}
	paths := append([]string{}, r.repos...)
	if r.under != "" {
		found, err := repo.Discover(r.under, 2)
		if err != nil {
			return nil, fail(stderr, "--repos-under: %v", err)
		}
		paths = append(paths, found...)
	}
	var scanned []repo.Repo
	seen := map[string]bool{}
	for _, p := range paths {
		rp, err := repo.Scan(p)
		if err != nil {
			return nil, fail(stderr, "--repo %s: %v", p, err)
		}
		if !seen[rp.Path] {
			seen[rp.Path] = true
			scanned = append(scanned, rp)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	r.opts.Now = now()
	var sent requests
	fleet, problems, err := railway.Collect(ctx, countRailway{newTransport(), &sent.railway}, r.opts)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil, fail(stderr, "interrupted")
		}
		return nil, fail(stderr, "railway: %v", err)
	}
	snap := snapshot.Build(fleet, scanned, problems, now())
	// Supabase reads beside GitHub and Cloudflare: its swap measurement
	// waits a minute between two scrapes, and the other reads fill it.
	supabaseDone := func() {}
	if strings.Contains(","+r.providers+",", ",supabase,") {
		var src supabase.Source = &supabase.CLI{}
		var sbProblems []railway.Problem
		tok, err := supabase.Token(r.sbToken)
		if err != nil {
			sbProblems = append(sbProblems, railway.Problem{Provider: "supabase", Scope: "supabase", Message: "token not used: " + err.Error()})
		} else if tok != "" {
			src = &supabase.API{Token: tok}
		}
		done := make(chan struct{})
		var sb *supabase.Fleet
		var read []railway.Problem
		go func() {
			defer close(done)
			sb, read = collectSupabase(ctx, countSupabase{src, &sent.supabase}, 4)
		}()
		supabaseDone = func() {
			<-done
			snap.Supabase = sb
			snap.Problems = append(append(snap.Problems, sbProblems...), read...)
		}
	}
	if strings.Contains(","+r.providers+",", ",github,") {
		var explicit []string
		for _, p := range r.repos {
			for _, sr := range scanned {
				if abs, _ := filepathAbs(p); abs == sr.Path && sr.Remote != "" {
					explicit = append(explicit, sr.Remote)
				}
			}
		}
		gh, ghProblems, err := github.Collect(ctx, countGitHub{newGitHub(), &sent.github}, github.TargetsFrom(fleet, explicit), r.opts.Concurrency)
		if err != nil {
			snap.Problems = append(snap.Problems, railway.Problem{Provider: "github", Scope: "github", Message: "not read: " + err.Error()})
		} else {
			snap.GitHub = gh
			snap.Problems = append(snap.Problems, ghProblems...)
		}
	}
	if strings.Contains(","+r.providers+",", ",cloudflare,") {
		var domains []string
		known := map[string]bool{}
		for _, p := range fleet.Projects {
			if p.Environment == nil {
				continue
			}
			for _, s := range p.Environment.Services {
				for _, d := range s.CustomDomains {
					domains = append(domains, d.Domain)
					if d.Target != "" {
						known[strings.ToLower(d.Target)] = true
					}
				}
			}
		}
		var client *cloudflare.Client
		tok, err := cloudflare.Token(r.cfToken)
		if err != nil {
			snap.Problems = append(snap.Problems, railway.Problem{Provider: "cloudflare", Scope: "cloudflare", Message: "token not used: " + err.Error()})
		} else if tok != "" {
			client = &cloudflare.Client{Token: tok, HTTP: &http.Client{Timeout: 60 * time.Second,
				Transport: countRoundTrip{http.DefaultTransport, &sent.cloudflare}}}
		}
		cf, cfProblems := collectCloudflare(ctx, client, domains, cloudflare.Options{Probe: true, KnownTargets: known})
		snap.Cloudflare = cf
		snap.Problems = append(snap.Problems, cfProblems...)
	}
	supabaseDone()
	snap.Requests = sent.snapshot()
	if line := requestLine(snap.Requests); line != "" {
		fmt.Fprintln(stderr, line)
	}
	return snap, 0
}

func runSnapshot(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("snapshot", flag.ContinueOnError)
	var rf readFlags
	rf.register(fs)
	if !parse(fs, args, stderr) {
		return 2
	}
	snap, code := rf.read(stderr)
	if snap == nil {
		return code
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(snap); err != nil {
		return fail(stderr, "writing: %v", err)
	}
	services, linked := 0, 0
	for _, l := range snap.Links {
		services++
		if l.Path != "" {
			linked++
		}
	}
	projects := 0
	if snap.Railway != nil {
		projects = len(snap.Railway.Projects)
	}
	fmt.Fprintf(stderr, "Read %d Railway projects, %d %s services, %d local clones (%d services linked to a clone).\n",
		projects, services, rf.opts.Environment, len(snap.Repos), linked)
	if len(snap.Problems) > 0 {
		fmt.Fprintf(stderr, "%d things couldn't be read; the items that need them will show as \"not checked\":\n", len(snap.Problems))
		for _, p := range snap.Problems {
			fmt.Fprintf(stderr, "  %s: %s\n", p.Scope, p.Message)
		}
	}
	return 0
}

func runAudit(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("audit", flag.ContinueOnError)
	var rf readFlags
	rf.register(fs)
	var valuesFile, recordedFile, htmlFile, saveDir, compareFile string
	var asJSON, asMatrix, always, verbose, status bool
	fs.StringVar(&valuesFile, "values", "", "")
	fs.StringVar(&recordedFile, "recorded", "", "")
	fs.BoolVar(&asJSON, "json", false, "")
	fs.BoolVar(&asMatrix, "matrix", false, "")
	fs.StringVar(&htmlFile, "html", "", "")
	fs.StringVar(&saveDir, "save", "", "")
	fs.BoolVar(&always, "always", false, "")
	fs.StringVar(&compareFile, "compare", "", "")
	fs.BoolVar(&verbose, "verbose", false, "")
	fs.BoolVar(&status, "status", false, "")
	if !parse(fs, args, stderr) {
		return 2
	}
	if asJSON && asMatrix {
		return fail(stderr, "choose one of --json and --matrix")
	}
	values, err := audit.LoadValues(valuesFile)
	if err != nil {
		return fail(stderr, "--values: %v", err)
	}
	rec, err := audit.LoadRecorded(recordedFile)
	if err != nil {
		return fail(stderr, "--recorded: %v", err)
	}
	var prev *audit.Results
	if compareFile != "" {
		if prev, err = history.LoadFile(compareFile); err != nil {
			return fail(stderr, "--compare: %v", err)
		}
	}
	var past []*audit.Results
	if saveDir != "" {
		if past, err = history.Load(saveDir); err != nil {
			return fail(stderr, "--save: reading history: %v", err)
		}
	}

	snap, code := rf.read(stderr)
	if snap == nil {
		return code
	}
	res := audit.Run(snap, values, rec, now())

	if status {
		var live []audit.Finding
		for _, f := range res.Findings {
			if strings.HasPrefix(f.ID, "RW-L") {
				live = append(live, f)
			}
		}
		res.Findings = live
		res.Fleet, res.Projects = audit.Score{}, map[string]audit.Score{}
		for _, f := range live {
			res.Fleet = res.Fleet.With(f)
			res.Projects[f.Project] = res.Projects[f.Project].With(f)
		}
	}

	switch {
	case asJSON:
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(res); err != nil {
			return fail(stderr, "writing: %v", err)
		}
	case asMatrix:
		report.Matrix(stdout, res, "deployment-audit "+strings.Join(args, " "))
	default:
		report.Text(stdout, res, verbose)
	}
	if prev != nil {
		out := stdout
		if asJSON || asMatrix {
			out = stderr
		}
		fmt.Fprintln(out)
		report.CompareText(out, prev, history.Compare(prev, res))
	}
	if htmlFile != "" {
		var buf bytes.Buffer
		if err := report.HTML(&buf, res, past); err != nil {
			return fail(stderr, "--html: %v", err)
		}
		if err := os.WriteFile(htmlFile, buf.Bytes(), 0o644); err != nil {
			return fail(stderr, "--html: %v", err)
		}
		fmt.Fprintf(stderr, "Wrote %s\n", htmlFile)
	}
	if saveDir != "" && !status {
		path, err := history.Save(saveDir, res, always)
		if err != nil {
			return fail(stderr, "--save: %v", err)
		}
		if path == "" {
			fmt.Fprintf(stderr, "Nothing changed since the last saved run, which is under a day old; %s not written to.\n", saveDir)
		} else {
			fmt.Fprintf(stderr, "Saved %s\n", path)
		}
	}
	if res.Failed() {
		return 1
	}
	return 0
}

func runHistory(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return fail(stderr, "--history needs a directory")
	}
	dir := args[0]
	fs := flag.NewFlagSet("history", flag.ContinueOnError)
	var project, htmlFile string
	fs.StringVar(&project, "project", "", "")
	fs.StringVar(&htmlFile, "html", "", "")
	if !parse(fs, args[1:], stderr) {
		return 2
	}
	runs, err := history.Load(dir)
	if err != nil {
		return fail(stderr, "--history: %v", err)
	}
	report.HistoryText(stdout, runs, history.Timeline(runs), project)
	if htmlFile != "" && len(runs) > 0 {
		var buf bytes.Buffer
		if err := report.HTML(&buf, runs[len(runs)-1], runs); err != nil {
			return fail(stderr, "--html: %v", err)
		}
		if err := os.WriteFile(htmlFile, buf.Bytes(), 0o644); err != nil {
			return fail(stderr, "--html: %v", err)
		}
		fmt.Fprintf(stderr, "Wrote %s\n", htmlFile)
	}
	return 0
}

func runRules(stdout io.Writer) int {
	for _, it := range audit.Items() {
		fmt.Fprintf(stdout, "%-6s %-4s %-50s %-28s %-16s %s\n", it.ID, it.Level.Short(), it.Title, it.AppliesTo, strings.Join(it.CheckedBy, ", "), it.Work)
	}
	return 0
}

func filepathAbs(p string) (string, error) { return filepath.Abs(p) }
