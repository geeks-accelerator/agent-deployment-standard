package audit

import (
	"strings"
	"testing"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/github"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/railway"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/repo"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/snapshot"
)

func tb() *bool  { v := true; return &v }
func fb() *bool  { v := false; return &v }
func zero() *int { v := 0; return &v }

// ghGood is a public repo that passes every GitHub item.
func ghGood() github.Repo {
	return github.Repo{FullName: "example-org/alpha", Exists: true, OwnerIsOrg: true, Visibility: "public", DefaultBranch: "main",
		License: "MIT", SecurityMD: tb(), Alerts: tb(), Updates: tb(), AlertsRead: true, OpenAlerts: []github.Alert{},
		SecretScan: "enabled", PushProtect: "enabled", SecretAlerts: zero(), CodeQL: "configured", DefaultToken: "read",
		Branches: map[string]*github.Branch{"main": {Exists: true, Head: "bbb", Protected: true, Readable: true,
			BlocksForcePush: true, BlocksDeletion: true, RequiresChecks: true}}}
}

func ghLocal() repo.Repo {
	r := goodRepo()
	r.Dependabot = ".github/dependabot.yml"
	r.Ecosystems = []repo.Ecosystem{{Name: "npm", Directory: "/"}, {Name: "github-actions", Directory: "/"}}
	r.DependabotEntries = []repo.DependabotEntry{{Ecosystem: "npm", Directories: []string{"/"}}, {Ecosystem: "github-actions", Directories: []string{"/"}}}
	r.WorkflowFiles = []repo.Workflow{{File: ".github/workflows/ci.yml", OnPush: true, PushBranches: true, PushPathsFilter: true,
		PushIgnoresDocs: true, CancelInProgress: true, Jobs: 1, JobsWithTimeout: 1, RunsOn: []string{"ubuntu-latest"},
		Uses: []string{"actions/checkout@v7"}, Permissions: true}}
	return r
}

func ghRun(t *testing.T, mutate func(*github.Repo, *repo.Repo, *railway.ServiceInstance, *github.Fleet), v Values) *Results {
	t.Helper()
	g, l, s := ghGood(), ghLocal(), good()
	s.Trigger = &railway.Trigger{Repository: "example-org/alpha", Branch: "main", CheckSuites: true}
	s.LatestDeployment.CommitHash = "aaa"
	gf := &github.Fleet{Orgs: []github.Org{{Login: "example-org", Plan: "free", TwoFactorRequired: tb(), DependabotAlertsNew: tb(), DependabotUpdatesNew: tb()}},
		Compares: []github.Compare{{Repo: "example-org/alpha", Base: "aaa", Head: "bbb", Status: "ahead", Ahead: 1, Files: []string{"docs/x.md"}, FilesRead: true}}}
	if mutate != nil {
		mutate(&g, &l, &s, gf)
	}
	gf.Repos = []github.Repo{g}
	snap := snapshot.Build(fleetOf(s), []repo.Repo{l}, nil, at)
	snap.GitHub = gf
	return Run(snap, v, nil, at)
}

func status(r *Results, id string) (Status, string) {
	for _, f := range r.Findings {
		if f.ID == id {
			return f.Status, f.Reason
		}
	}
	return "", ""
}

func TestGitHubGoodPasses(t *testing.T) {
	r := ghRun(t, nil, DefaultValues())
	for _, f := range r.Findings {
		if (strings.HasPrefix(f.ID, "GH-") || strings.HasPrefix(f.ID, "X-")) && f.Status != Pass {
			t.Errorf("%s %s: %s (%s)", f.ID, f.Target(), f.Status, f.Reason)
		}
	}
}

func TestGitHubRules(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*github.Repo, *repo.Repo, *railway.ServiceInstance, *github.Fleet)
		id     string
		want   Status
	}{
		{"alerts off", func(g *github.Repo, _ *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) { g.Alerts = fb() }, "GH-D1", Fail},
		{"alerts unknown", func(g *github.Repo, _ *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) { g.Alerts = nil }, "GH-D1", NotChecked},
		{"updates off", func(g *github.Repo, _ *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) { g.Updates = fb() }, "GH-D2", Fail},
		{"no dependabot.yml", func(_ *github.Repo, l *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) { l.Dependabot = "" }, "GH-D3", Fail},
		{"actions not covered", func(_ *github.Repo, l *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {
			l.DependabotEntries = l.DependabotEntries[:1]
		}, "GH-D3", Fail},
		{"only .railway missing", func(_ *github.Repo, l *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {
			l.Ecosystems = append(l.Ecosystems, repo.Ecosystem{Name: "npm", Directory: "/.railway"})
		}, "GH-D3", Warn},
		{"overdue critical", func(g *github.Repo, _ *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {
			g.OpenAlerts = []github.Alert{{Severity: "critical", CreatedAt: at.Add(-10 * 24 * time.Hour)}}
		}, "GH-D4", Fail},
		{"recent high", func(g *github.Repo, _ *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {
			g.OpenAlerts = []github.Alert{{Severity: "high", CreatedAt: at.Add(-10 * 24 * time.Hour)}}
		}, "GH-D4", Pass},
		{"no 2FA", func(_ *github.Repo, _ *repo.Repo, _ *railway.ServiceInstance, f *github.Fleet) {
			f.Orgs[0].TwoFactorRequired = fb()
		}, "GH-O1", Fail},
		{"2FA unreadable", func(_ *github.Repo, _ *repo.Repo, _ *railway.ServiceInstance, f *github.Fleet) {
			f.Orgs[0].TwoFactorRequired = nil
		}, "GH-O1", NotChecked},
		{"secret scanning off", func(g *github.Repo, _ *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {
			g.SecretScan = "disabled"
		}, "GH-S1", Fail},
		{"secret alerts open", func(g *github.Repo, _ *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {
			n := 2
			g.SecretAlerts = &n
		}, "GH-S3", Fail},
		{"public without CodeQL", func(g *github.Repo, _ *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {
			g.CodeQL = "not-configured"
		}, "GH-S4", Fail},
		{"public without license", func(g *github.Repo, _ *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) { g.License = "" }, "GH-P1", Fail},
		{"private on free: no protection available", func(g *github.Repo, _ *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {
			g.Visibility, g.SecretScan, g.PushProtect = "private", "", ""
			g.Branches["main"] = &github.Branch{Exists: true, Head: "bbb"}
		}, "GH-B1", NotChecked},
		{"private on free: secret scanning not offered", func(g *github.Repo, _ *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {
			g.Visibility, g.SecretScan = "private", ""
		}, "GH-S1", NotChecked},
		{"public, unprotected", func(g *github.Repo, _ *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {
			g.Branches["main"] = &github.Branch{Exists: true, Head: "bbb", Readable: true}
		}, "GH-B1", Fail},
		{"default token unread, workflows fine", func(g *github.Repo, _ *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {
			g.DefaultToken = ""
		}, "GH-A1", NotChecked},
		{"default token unread, but a workflow already fails", func(g *github.Repo, l *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {
			g.DefaultToken, l.WorkflowFiles[0].Permissions = "", false
		}, "GH-A1", Fail},
		{"write token", func(g *github.Repo, _ *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {
			g.DefaultToken = "write"
		}, "GH-A1", Fail},
		{"workflow without permissions", func(_ *github.Repo, l *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {
			l.WorkflowFiles[0].Permissions = false
		}, "GH-A1", Fail},
		{"third-party by tag", func(_ *github.Repo, l *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {
			l.WorkflowFiles[0].Uses = append(l.WorkflowFiles[0].Uses, "some-org/thing@v2")
		}, "GH-A2", Fail},
		{"push runs for docs", func(_ *github.Repo, l *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {
			l.WorkflowFiles[0].PushPathsFilter = false
		}, "GH-C1", Fail},
		{"no cancel", func(_ *github.Repo, l *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {
			l.WorkflowFiles[0].CancelInProgress = false
		}, "GH-C2", Fail},
		{"no timeout", func(_ *github.Repo, l *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {
			l.WorkflowFiles[0].JobsWithTimeout = 0
		}, "GH-C3", Fail},
		{"hourly schedule", func(_ *github.Repo, l *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {
			l.WorkflowFiles[0].Schedules = []string{"17 * * * *"}
		}, "GH-C5", Fail},
		{"weekly schedule", func(_ *github.Repo, l *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {
			l.WorkflowFiles[0].Schedules = []string{"0 14 * * 1"}
		}, "GH-C5", Pass},
		{"macOS runner", func(_ *github.Repo, l *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {
			l.WorkflowFiles[0].RunsOn = []string{"macos-latest"}
		}, "GH-C6", Fail},
		{"waits for CI nobody requires", func(g *github.Repo, _ *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {
			g.Branches["main"].RequiresChecks = false
		}, "X-7", Warn},
		{"archived source", func(g *github.Repo, _ *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) { g.Archived = true }, "X-8", Fail},
		{"missing repo", func(g *github.Repo, _ *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) { g.Exists = false }, "X-8", Fail},
		{"deploys a side branch", func(g *github.Repo, _ *repo.Repo, s *railway.ServiceInstance, _ *github.Fleet) {
			s.Trigger.Branch = "release"
			g.Branches["release"] = &github.Branch{Exists: true, Head: "bbb", Protected: true, Readable: true, BlocksForcePush: true, BlocksDeletion: true, RequiresChecks: true}
		}, "X-9", Fail},
		{"stranded change", func(_ *github.Repo, _ *repo.Repo, _ *railway.ServiceInstance, f *github.Fleet) {
			f.Compares[0].Files = []string{"src/app.ts"}
		}, "X-12", Fail},
		{"newer commits only touch docs", func(_ *github.Repo, _ *repo.Repo, _ *railway.ServiceInstance, _ *github.Fleet) {}, "X-12", Pass},
		{"the compare's file list was cut off", func(_ *github.Repo, _ *repo.Repo, _ *railway.ServiceInstance, f *github.Fleet) {
			f.Compares[0].FilesRead = false
		}, "X-12", NotChecked},
		{"root directory bounds what deploys", func(_ *github.Repo, _ *repo.Repo, s *railway.ServiceInstance, f *github.Fleet) {
			s.WatchPatterns, s.RootDirectory = nil, "/site"
			f.Compares[0].Files = []string{"README.md"}
		}, "X-12", Pass},
	}
	for _, c := range cases {
		r := ghRun(t, c.mutate, DefaultValues())
		if got, why := status(r, c.id); got != c.want {
			t.Errorf("%s: %s = %q (%s), want %s", c.name, c.id, got, why, c.want)
		}
	}
}

func TestPublicReposList(t *testing.T) {
	v := DefaultValues()
	v.PublicRepos = []string{"example-org/other"}
	if got, _ := status(ghRun(t, nil, v), "GH-P2"); got != Fail {
		t.Errorf("GH-P2 = %s; a public repo not on the list should fail", got)
	}
	v.PublicRepos = []string{"Example-Org/Alpha"}
	if got, _ := status(ghRun(t, nil, v), "GH-P2"); got != Pass {
		t.Errorf("GH-P2 = %s", got)
	}
}

func TestIsWatched(t *testing.T) {
	cases := []struct {
		patterns []string
		root     string
		file     string
		want     bool
	}{
		{nil, "", "anything.md", true},
		{nil, "/site", "README.md", false},
		{nil, "/site", "site/index.html", true},
		{[]string{"**", "!docs/**", "!*.md"}, "", "src/a.ts", true},
		{[]string{"**", "!docs/**", "!*.md"}, "", "docs/x.ts", false},
		{[]string{"**", "!docs/**", "!*.md"}, "", "pkg/README.md", false},
		{[]string{"**", "!/docs/**", "/docs/api.md"}, "", "docs/api.md", true},
		{[]string{"src/worker/**", "Dockerfile.worker"}, "", "src/web/page.tsx", false},
		{[]string{"/**"}, "", "src/a.ts", false},
	}
	for _, c := range cases {
		if got := isWatched(c.patterns, c.root, c.file); got != c.want {
			t.Errorf("isWatched(%v, %q, %q) = %v, want %v", c.patterns, c.root, c.file, got, c.want)
		}
	}
}
