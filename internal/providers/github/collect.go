package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/railway"
)

// Fleet is what was read from GitHub.
type Fleet struct {
	Orgs     []Org     `json:"orgs"`
	Repos    []Repo    `json:"repos"`
	Compares []Compare `json:"compares,omitempty"`
}

// Org is an organization's plan and security defaults. Fields are nil when
// the login can't read them (they need an org owner).
type Org struct {
	Login                string `json:"login"`
	Plan                 string `json:"plan,omitempty"`
	TwoFactorRequired    *bool  `json:"twoFactorRequired,omitempty"`
	DependabotAlertsNew  *bool  `json:"dependabotAlertsNew,omitempty"`
	DependabotUpdatesNew *bool  `json:"dependabotUpdatesNew,omitempty"`
}

// Repo is one repository's settings. Pointer fields are nil when unknown.
type Repo struct {
	FullName      string             `json:"fullName"`
	Exists        bool               `json:"exists"`
	OwnerIsOrg    bool               `json:"ownerIsOrg"`
	Visibility    string             `json:"visibility,omitempty"`
	Archived      bool               `json:"archived"`
	DefaultBranch string             `json:"defaultBranch,omitempty"`
	License       string             `json:"license,omitempty"`
	SecurityMD    *bool              `json:"securityMd,omitempty"`
	Alerts        *bool              `json:"dependabotAlerts,omitempty"`
	Updates       *bool              `json:"dependabotSecurityUpdates,omitempty"`
	OpenAlerts    []Alert            `json:"openAlerts,omitempty"` // nil when alerts can't be read
	AlertsRead    bool               `json:"alertsRead"`
	SecretScan    string             `json:"secretScanning,omitempty"` // enabled, disabled, or "" when the plan doesn't offer it
	PushProtect   string             `json:"pushProtection,omitempty"`
	SecretAlerts  *int               `json:"openSecretAlerts,omitempty"`
	CodeQL        string             `json:"codeQL,omitempty"` // configured, not-configured, or "" when unavailable
	DefaultToken  string             `json:"defaultTokenPermissions,omitempty"`
	Branches      map[string]*Branch `json:"branches,omitempty"`
}

// Alert is one open Dependabot alert: severity and age only.
type Alert struct {
	Severity  string    `json:"severity"`
	CreatedAt time.Time `json:"createdAt"`
}

// Branch is a branch's head and protection.
type Branch struct {
	Exists          bool   `json:"exists"`
	Head            string `json:"head,omitempty"`
	Protected       bool   `json:"protected"`
	BlocksForcePush bool   `json:"blocksForcePush"`
	BlocksDeletion  bool   `json:"blocksDeletion"`
	RequiresChecks  bool   `json:"requiresChecks"`
	Readable        bool   `json:"readable"` // protection details could be read
}

// compareFileLimit is how many changed files GitHub's compare lists: "up to
// 300 changed files for the entire comparison".
// https://docs.github.com/en/rest/commits/commits#compare-two-commits
const compareFileLimit = 300

// Compare is the changed files between a deployed commit and a branch head.
type Compare struct {
	Repo  string   `json:"repo"`
	Base  string   `json:"base"`
	Head  string   `json:"head"`
	Ahead int      `json:"ahead"`
	Files []string `json:"files,omitempty"`
	// FilesRead says Files is every changed file. GitHub lists at most
	// compareFileLimit of them, on the first page only.
	FilesRead bool   `json:"filesRead"`
	Status    string `json:"status,omitempty"` // ahead, identical, behind, diverged
}

// Target is a repo to read, with the branches services deploy from and the
// commits they run.
type Target struct {
	Repo     string
	Branches []string
	Deployed map[string]string // branch -> deployed commit
}

// TargetsFrom lists the repos Railway services deploy from.
func TargetsFrom(f *railway.Fleet, extra []string) []Target {
	by := map[string]*Target{}
	var order []string
	add := func(repo string) *Target {
		key := strings.ToLower(repo)
		t, ok := by[key]
		if !ok {
			t = &Target{Repo: repo, Deployed: map[string]string{}}
			by[key] = t
			order = append(order, key)
		}
		return t
	}
	if f != nil {
		for _, p := range f.Projects {
			if p.Environment == nil {
				continue
			}
			for _, s := range p.Environment.Services {
				if s.SourceRepo == "" {
					continue
				}
				t := add(s.SourceRepo)
				branch := ""
				if s.Trigger != nil {
					branch = s.Trigger.Branch
				}
				if branch == "" && s.LatestDeployment != nil {
					branch = s.LatestDeployment.Branch
				}
				if branch != "" && !contains(t.Branches, branch) {
					t.Branches = append(t.Branches, branch)
				}
				if d := s.LatestDeployment; d != nil && d.CommitHash != "" && branch != "" {
					t.Deployed[branch+"@"+d.CommitHash] = d.CommitHash
				}
			}
		}
	}
	for _, r := range extra {
		if r != "" {
			add(r)
		}
	}
	out := make([]Target, 0, len(order))
	for _, k := range order {
		out = append(out, *by[k])
	}
	return out
}

// Collect reads every target. It returns an error only when GitHub can't be
// reached at all; anything narrower becomes a Problem.
func Collect(ctx context.Context, t Transport, targets []Target, concurrency int) (*Fleet, []railway.Problem, error) {
	if concurrency < 1 {
		concurrency = 6
	}
	c := &collector{t: t}
	if _, err := t.Get(ctx, "rate_limit"); err != nil {
		return nil, nil, fmt.Errorf("can't reach GitHub (is gh logged in, or GITHUB_TOKEN set?): %w", err)
	}
	f := &Fleet{Repos: make([]Repo, len(targets))}
	var cmp []Compare
	var mu sync.Mutex
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for i, tg := range targets {
		wg.Add(1)
		go func(i int, tg Target) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			r, cs := c.repo(ctx, tg)
			f.Repos[i] = r
			mu.Lock()
			cmp = append(cmp, cs...)
			mu.Unlock()
		}(i, tg)
	}
	wg.Wait()

	owners := map[string]bool{}
	for _, r := range f.Repos {
		if r.Exists && r.OwnerIsOrg {
			owners[strings.Split(r.FullName, "/")[0]] = true
		}
	}
	var names []string
	for o := range owners {
		names = append(names, o)
	}
	sort.Strings(names)
	for _, o := range names {
		f.Orgs = append(f.Orgs, c.org(ctx, o))
	}
	sort.Slice(cmp, func(i, j int) bool { return cmp[i].Repo+cmp[i].Base < cmp[j].Repo+cmp[j].Base })
	f.Compares = cmp
	sort.SliceStable(c.problems, func(i, j int) bool { return c.problems[i].Scope < c.problems[j].Scope })
	return f, c.problems, nil
}

type collector struct {
	t        Transport
	mu       sync.Mutex
	problems []railway.Problem
}

func (c *collector) problem(scope, msg string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.problems = append(c.problems, railway.Problem{Provider: "github", Scope: scope, Message: msg})
}

// get returns the status and decodes a 2xx body into out (when out isn't nil).
func (c *collector) get(ctx context.Context, path string, out any) (int, error) {
	r, err := c.t.Get(ctx, path)
	if err != nil {
		return 0, err
	}
	if out != nil && r.Status/100 == 2 && len(r.Body) > 0 {
		if err := json.Unmarshal(r.Body, out); err != nil {
			return r.Status, fmt.Errorf("decoding %s: %w", path, err)
		}
	}
	return r.Status, nil
}

// pages follows Link headers, up to max pages, decoding each page into a slice.
func pages[T any](ctx context.Context, c *collector, path string, max int) ([]T, int, error) {
	var all []T
	status := 0
	for i := 0; path != "" && i < max; i++ {
		r, err := c.t.Get(ctx, path)
		if err != nil {
			return nil, 0, err
		}
		status = r.Status
		if r.Status/100 != 2 {
			return nil, r.Status, nil
		}
		var page []T
		if err := json.Unmarshal(r.Body, &page); err != nil {
			return nil, r.Status, err
		}
		all = append(all, page...)
		path = r.Next
	}
	return all, status, nil
}

func (c *collector) repo(ctx context.Context, tg Target) (Repo, []Compare) {
	scope := "repo " + tg.Repo
	r := Repo{FullName: tg.Repo}
	var meta struct {
		FullName      string `json:"full_name"`
		Visibility    string `json:"visibility"`
		Archived      bool   `json:"archived"`
		DefaultBranch string `json:"default_branch"`
		Owner         struct {
			Type string `json:"type"`
		} `json:"owner"`
		License *struct {
			SPDX string `json:"spdx_id"`
		} `json:"license"`
		SecurityAndAnalysis map[string]struct {
			Status string `json:"status"`
		} `json:"security_and_analysis"`
	}
	st, err := c.get(ctx, "repos/"+tg.Repo, &meta)
	switch {
	case err != nil:
		c.problem(scope, err.Error())
		return r, nil
	case st == 404:
		return r, nil // doesn't exist, or the login can't see it
	case st/100 != 2:
		c.problem(scope, fmt.Sprintf("HTTP %d reading the repo", st))
		return r, nil
	}
	r.Exists, r.FullName = true, meta.FullName
	r.OwnerIsOrg = meta.Owner.Type == "Organization"
	r.Visibility, r.Archived, r.DefaultBranch = meta.Visibility, meta.Archived, meta.DefaultBranch
	if meta.License != nil {
		r.License = meta.License.SPDX
	}
	r.SecretScan = meta.SecurityAndAnalysis["secret_scanning"].Status
	r.PushProtect = meta.SecurityAndAnalysis["secret_scanning_push_protection"].Status

	if st, err := c.get(ctx, "repos/"+tg.Repo+"/vulnerability-alerts", nil); err == nil {
		on := st == 204
		if st == 204 || st == 404 {
			r.Alerts = &on
		}
	}
	var fixes struct {
		Enabled bool `json:"enabled"`
	}
	if st, err := c.get(ctx, "repos/"+tg.Repo+"/automated-security-fixes", &fixes); err == nil && st == 200 {
		r.Updates = &fixes.Enabled
	} else if err == nil && st == 404 {
		off := false
		r.Updates = &off
	}
	type alert struct {
		CreatedAt        time.Time `json:"created_at"`
		SecurityAdvisory struct {
			Severity string `json:"severity"`
		} `json:"security_advisory"`
	}
	if as, st, err := pages[alert](ctx, c, "repos/"+tg.Repo+"/dependabot/alerts?state=open&per_page=100", 20); err == nil && st/100 == 2 {
		r.AlertsRead = true
		r.OpenAlerts = []Alert{}
		for _, a := range as {
			r.OpenAlerts = append(r.OpenAlerts, Alert{Severity: a.SecurityAdvisory.Severity, CreatedAt: a.CreatedAt})
		}
	}
	type secret struct {
		Number int `json:"number"`
	}
	if ss, st, err := pages[secret](ctx, c, "repos/"+tg.Repo+"/secret-scanning/alerts?state=open&per_page=100&hide_secret=true", 20); err == nil && st/100 == 2 {
		n := len(ss)
		r.SecretAlerts = &n
	}
	var cq struct {
		State string `json:"state"`
	}
	if st, err := c.get(ctx, "repos/"+tg.Repo+"/code-scanning/default-setup", &cq); err == nil && st == 200 {
		r.CodeQL = cq.State
	}
	var wp struct {
		Default string `json:"default_workflow_permissions"`
	}
	if st, err := c.get(ctx, "repos/"+tg.Repo+"/actions/permissions/workflow", &wp); err == nil && st == 200 {
		r.DefaultToken = wp.Default
	}
	if r.Visibility == "public" {
		has := false
		for _, p := range []string{"SECURITY.md", ".github/SECURITY.md", "docs/SECURITY.md"} {
			if st, err := c.get(ctx, "repos/"+tg.Repo+"/contents/"+p, nil); err == nil && st == 200 {
				has = true
				break
			}
		}
		r.SecurityMD = &has
	}

	branches := append([]string{}, tg.Branches...)
	if r.DefaultBranch != "" && !contains(branches, r.DefaultBranch) {
		branches = append(branches, r.DefaultBranch)
	}
	r.Branches = map[string]*Branch{}
	for _, b := range branches {
		r.Branches[b] = c.branch(ctx, tg.Repo, b)
	}

	var cmps []Compare
	for key, sha := range tg.Deployed {
		branch, _, _ := strings.Cut(key, "@")
		br := r.Branches[branch]
		if br == nil || !br.Exists || br.Head == "" {
			continue
		}
		cm := Compare{Repo: tg.Repo, Base: sha, Head: br.Head}
		if sha == br.Head {
			cm.Status = "identical"
			cmps = append(cmps, cm)
			continue
		}
		var out struct {
			Status  string `json:"status"`
			AheadBy int    `json:"ahead_by"`
			Files   []struct {
				Filename string `json:"filename"`
				Previous string `json:"previous_filename"`
			} `json:"files"`
		}
		st, err := c.get(ctx, "repos/"+tg.Repo+"/compare/"+url.PathEscape(sha)+"..."+url.PathEscape(br.Head), &out)
		if err != nil || st/100 != 2 {
			c.problem(scope, fmt.Sprintf("comparing the deployed commit with %s: HTTP %d %v", branch, st, err))
			continue
		}
		cm.Status, cm.Ahead, cm.FilesRead = out.Status, out.AheadBy, len(out.Files) < compareFileLimit
		for _, f := range out.Files {
			cm.Files = append(cm.Files, f.Filename)
			if f.Previous != "" {
				cm.Files = append(cm.Files, f.Previous)
			}
		}
		cmps = append(cmps, cm)
	}
	return r, cmps
}

func (c *collector) branch(ctx context.Context, repo, name string) *Branch {
	b := &Branch{}
	var info struct {
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
		Protected bool `json:"protected"`
	}
	st, err := c.get(ctx, "repos/"+repo+"/branches/"+url.PathEscape(name), &info)
	if err != nil || st != 200 {
		return b
	}
	b.Exists, b.Head, b.Protected = true, info.Commit.SHA, info.Protected
	var rules []struct {
		Type string `json:"type"`
	}
	if st, err := c.get(ctx, "repos/"+repo+"/rules/branches/"+url.PathEscape(name), &rules); err == nil && st == 200 {
		b.Readable = true
		for _, r := range rules {
			switch r.Type {
			case "non_fast_forward":
				b.BlocksForcePush = true
			case "deletion":
				b.BlocksDeletion = true
			case "required_status_checks":
				b.RequiresChecks = true
			}
		}
	}
	if b.Protected {
		var p struct {
			AllowForce struct {
				Enabled bool `json:"enabled"`
			} `json:"allow_force_pushes"`
			AllowDelete struct {
				Enabled bool `json:"enabled"`
			} `json:"allow_deletions"`
			Checks *json.RawMessage `json:"required_status_checks"`
		}
		if st, err := c.get(ctx, "repos/"+repo+"/branches/"+url.PathEscape(name)+"/protection", &p); err == nil && st == 200 {
			b.Readable = true
			b.BlocksForcePush = b.BlocksForcePush || !p.AllowForce.Enabled
			b.BlocksDeletion = b.BlocksDeletion || !p.AllowDelete.Enabled
			b.RequiresChecks = b.RequiresChecks || (p.Checks != nil && string(*p.Checks) != "null")
		}
	}
	return b
}

func (c *collector) org(ctx context.Context, login string) Org {
	o := Org{Login: login}
	var info struct {
		Plan *struct {
			Name string `json:"name"`
		} `json:"plan"`
		TwoFactor            *bool `json:"two_factor_requirement_enabled"`
		DependabotAlertsNew  *bool `json:"dependabot_alerts_enabled_for_new_repositories"`
		DependabotUpdatesNew *bool `json:"dependabot_security_updates_enabled_for_new_repositories"`
	}
	st, err := c.get(ctx, "orgs/"+login, &info)
	if err != nil || st != 200 {
		c.problem("org "+login, fmt.Sprintf("couldn't read the org (HTTP %d)", st))
		return o
	}
	if info.Plan != nil {
		o.Plan = info.Plan.Name
	}
	o.TwoFactorRequired, o.DependabotAlertsNew, o.DependabotUpdatesNew = info.TwoFactor, info.DependabotAlertsNew, info.DependabotUpdatesNew
	return o
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
