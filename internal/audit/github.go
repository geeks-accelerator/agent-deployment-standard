package audit

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/github"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/railway"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/repo"
)

// github runs the GitHub items and the cross-provider items that need GitHub.
func (c *checker) github() {
	g := c.snap.GitHub
	if g == nil {
		return
	}
	plans := map[string]string{}
	for _, o := range g.Orgs {
		plans[strings.ToLower(o.Login)] = o.Plan
		c.org(o)
	}
	byName := map[string]*github.Repo{}
	for i := range g.Repos {
		byName[strings.ToLower(g.Repos[i].FullName)] = &g.Repos[i]
	}
	// Repo -> the projects it deploys, and its local clone.
	projects := map[string][]string{}
	clone := map[string]*repo.Repo{}
	for _, l := range c.snap.Links {
		if l.Repo == "" {
			continue
		}
		key := strings.ToLower(l.Repo)
		name := l.Project
		if lbl, ok := c.label[l.ProjectID]; ok {
			name = lbl
		}
		projects[key] = appendUnique(projects[key], name)
		if l.Path != "" && clone[key] == nil {
			clone[key] = c.repos[l.Path]
		}
	}
	for i := range g.Repos {
		r := &g.Repos[i]
		key := strings.ToLower(r.FullName)
		project := ""
		if ps := projects[key]; len(ps) > 0 {
			project = ps[0]
		}
		c.ghRepo(project, r, clone[key], plans[strings.ToLower(strings.Split(r.FullName, "/")[0])])
	}
	c.crossGitHub(byName, g.Compares)
}

func (c *checker) org(o github.Org) {
	subject := "org " + o.Login
	switch {
	case o.TwoFactorRequired == nil:
		c.add("GH-O1", "", "", subject, NotChecked, "reading the 2FA requirement needs an org owner's login", "")
	case *o.TwoFactorRequired:
		c.add("GH-O1", "", "", subject, Pass, "members must use 2FA", "required")
	default:
		c.add("GH-O1", "", "", subject, Fail, "the org doesn't require 2FA for members", "not required")
	}
	switch {
	case o.DependabotAlertsNew == nil || o.DependabotUpdatesNew == nil:
		c.add("GH-O2", "", "", subject, NotChecked, "reading new-repo defaults needs an org owner's login", "")
	case *o.DependabotAlertsNew && *o.DependabotUpdatesNew:
		c.add("GH-O2", "", "", subject, Pass, "new repos get Dependabot alerts and security updates", "on")
	default:
		c.add("GH-O2", "", "", subject, Fail, "new repos don't get Dependabot alerts and security updates by default", "off")
	}
}

// planAllows reports whether the repo's plan offers branch protection.
func planAllows(r *github.Repo, plan string) (bool, string) {
	if r.Visibility == "public" {
		return true, ""
	}
	if !r.OwnerIsOrg {
		return true, "" // a personal account's plan isn't readable; check it
	}
	if plan == "" || plan == "free" {
		return false, "not available on GitHub Free for a private repo"
	}
	return true, ""
}

func (c *checker) ghRepo(project string, r *github.Repo, local *repo.Repo, plan string) {
	subject := "repo " + r.FullName
	add := func(id string, st Status, reason, value string) { c.add(id, project, "", subject, st, reason, value) }
	if !r.Exists {
		return // X-8 reports it
	}
	public := r.Visibility == "public"

	// Dependabot.
	switch {
	case r.Alerts == nil:
		add("GH-D1", NotChecked, "reading Dependabot alerts' setting needs admin rights on the repo", "")
	case *r.Alerts:
		add("GH-D1", Pass, "Dependabot alerts are on", "on")
	default:
		add("GH-D1", Fail, "Dependabot alerts are off, so known vulnerabilities go unreported", "off")
	}
	switch {
	case r.Updates == nil:
		add("GH-D2", NotChecked, "reading the security-updates setting needs admin rights", "")
	case *r.Updates:
		add("GH-D2", Pass, "Dependabot security updates are on", "on")
	default:
		add("GH-D2", Fail, "Dependabot security updates are off, so fixes don't arrive as PRs", "off")
	}
	c.dependabotConfig(add, local)
	if !r.AlertsRead {
		add("GH-D4", NotChecked, "open alerts couldn't be read (alerts off, or no admin rights)", "")
	} else {
		var late []string
		crit, high := 0, 0
		for _, a := range r.OpenAlerts {
			age := c.now.Sub(a.CreatedAt)
			switch a.Severity {
			case "critical":
				crit++
				if age > time.Duration(c.v.AlertCriticalDays)*24*time.Hour {
					late = append(late, fmt.Sprintf("critical open %d days", int(age.Hours()/24)))
				}
			case "high":
				high++
				if age > time.Duration(c.v.AlertHighDays)*24*time.Hour {
					late = append(late, fmt.Sprintf("high open %d days", int(age.Hours()/24)))
				}
			}
		}
		value := fmt.Sprintf("%d critical, %d high open", crit, high)
		if len(late) > 0 {
			sort.Strings(late)
			add("GH-D4", Fail, fmt.Sprintf("%d alerts past their window: %s", len(late), strings.Join(late, ", ")), fmt.Sprintf("%d past window", len(late)))
		} else {
			add("GH-D4", Pass, value+", none past its window", "")
		}
	}

	// Secret and code scanning.
	unavailable := "not available on this plan for a private repo (it needs GitHub Secret Protection)"
	for _, s := range []struct{ id, state, what string }{{"GH-S1", r.SecretScan, "secret scanning"}, {"GH-S2", r.PushProtect, "push protection"}} {
		switch s.state {
		case "enabled":
			add(s.id, Pass, s.what+" is on", "on")
		case "disabled":
			add(s.id, Fail, s.what+" is off", "off")
		default:
			if public {
				add(s.id, NotChecked, s.what+"'s state couldn't be read", "")
			} else {
				add(s.id, NotChecked, s.what+" is "+unavailable, "")
			}
		}
	}
	switch {
	case r.SecretAlerts == nil:
		add("GH-S3", NotChecked, "secret-scanning alerts aren't available", "")
	case *r.SecretAlerts > 0:
		add("GH-S3", Fail, fmt.Sprintf("%d open secret-scanning alerts: rotate the secrets, then close the alerts", *r.SecretAlerts), fmt.Sprint(*r.SecretAlerts))
	default:
		add("GH-S3", Pass, "no open secret-scanning alerts", "")
	}
	if public {
		if r.CodeQL == "configured" {
			add("GH-S4", Pass, "CodeQL default setup is on", "on")
		} else {
			add("GH-S4", Fail, "CodeQL isn't set up, and it's free on a public repo", "off")
		}
	}

	// Public repos.
	if public {
		switch {
		case r.SecurityMD != nil && *r.SecurityMD && r.License != "":
			add("GH-P1", Pass, "SECURITY.md and a license ("+r.License+")", "")
		case r.License == "":
			add("GH-P1", Fail, "a public repo with no license", "no license")
		default:
			add("GH-P1", Fail, "a public repo with no SECURITY.md", "no SECURITY.md")
		}
	}
	if len(c.v.PublicRepos) > 0 {
		meant := false
		for _, p := range c.v.PublicRepos {
			if strings.EqualFold(p, r.FullName) {
				meant = true
			}
		}
		switch {
		case public && !meant:
			add("GH-P2", Fail, "public, but not on the fleet's list of public repos", "public")
		case !public && meant:
			add("GH-P2", Fail, "on the fleet's list of public repos, but "+r.Visibility, r.Visibility)
		default:
			add("GH-P2", Pass, r.Visibility+", as intended", r.Visibility)
		}
	}

	// Actions.
	var noPerms []string
	if local != nil {
		for _, w := range local.WorkflowFiles {
			if !w.Permissions {
				noPerms = append(noPerms, w.File)
			}
		}
	}
	switch {
	case r.DefaultToken == "write":
		add("GH-A1", Fail, "the default GITHUB_TOKEN can write; set it to read in the repo's Actions settings", "write")
	case len(noPerms) > 0:
		add("GH-A1", Fail, "workflows without a permissions block: "+strings.Join(noPerms, ", "), strings.Join(noPerms, " "))
	case r.DefaultToken == "" && local == nil:
		add("GH-A1", NotChecked, "neither the default token nor the workflows could be read", "")
	case r.DefaultToken == "":
		add("GH-A1", NotChecked, "workflows declare permissions, but the default token setting couldn't be read (it needs admin rights on the repo)", "")
	default:
		add("GH-A1", Pass, "read-only default token, and workflows declare permissions", "")
	}
	if local != nil && len(local.WorkflowFiles) > 0 {
		c.workflows(add, local)
	}

	// Branch protection on the branches Railway deploys from.
	ok, why := planAllows(r, plan)
	for _, name := range sortedKeys(r.Branches) {
		b := r.Branches[name]
		if !b.Exists || !c.deployBranch(r.FullName, name) {
			continue
		}
		bsubject := subject + " branch " + name
		badd := func(id string, st Status, reason, value string) { c.add(id, project, "", bsubject, st, reason, value) }
		switch {
		case !ok:
			badd("GH-B1", NotChecked, "branch protection is "+why, "")
			badd("GH-B2", NotChecked, "required checks are "+why, "")
			continue
		case b.Protected && !b.Readable:
			badd("GH-B1", NotChecked, "the branch is protected, but its rules couldn't be read", "")
		case b.BlocksForcePush && b.BlocksDeletion:
			badd("GH-B1", Pass, "force pushes and deletion are blocked", "")
		case b.Protected || b.BlocksForcePush || b.BlocksDeletion:
			badd("GH-B1", Fail, "protected, but force pushes or deletion are still allowed", "partial")
		default:
			badd("GH-B1", Fail, "the deploy branch has no protection: anyone with write access can force-push production", "none")
		}
		hasCI := local == nil || len(local.WorkflowFiles) > 0
		switch {
		case !hasCI:
		case b.RequiresChecks:
			badd("GH-B2", Pass, "status checks are required", "")
		default:
			badd("GH-B2", Fail, "no required status checks on the deploy branch", "none")
		}
	}
}

// deployBranch reports whether any Railway service deploys repo from branch.
func (c *checker) deployBranch(repoName, branch string) bool {
	if c.snap.Railway == nil {
		return false
	}
	for _, p := range c.snap.Railway.Projects {
		if p.Environment == nil {
			continue
		}
		for _, s := range p.Environment.Services {
			if strings.EqualFold(s.SourceRepo, repoName) && serviceBranch(s) == branch {
				return true
			}
		}
	}
	return false
}

func serviceBranch(s railway.ServiceInstance) string {
	if s.Trigger != nil && s.Trigger.Branch != "" {
		return s.Trigger.Branch
	}
	if s.LatestDeployment != nil {
		return s.LatestDeployment.Branch
	}
	return ""
}

func (c *checker) dependabotConfig(add func(string, Status, string, string), local *repo.Repo) {
	if local == nil {
		add("GH-D3", NotChecked, "no local clone to read .github/dependabot.yml from", "")
		return
	}
	if local.Dependabot == "" {
		add("GH-D3", Fail, "no .github/dependabot.yml, so dependencies and Actions only move by hand", "none")
		return
	}
	covered := func(e repo.Ecosystem) bool {
		for _, d := range local.DependabotEntries {
			if d.Ecosystem != e.Name {
				continue
			}
			for _, dir := range d.Directories {
				dir = "/" + strings.Trim(dir, "/")
				if dir == strings.TrimRight(e.Directory, "/") || (dir == "/" && e.Directory == "/") || dir == "/**" || strings.HasSuffix(dir, "/**") {
					return true
				}
			}
			if len(d.Directories) == 0 && e.Directory == "/" {
				return true
			}
		}
		return false
	}
	var missRoot, missOther []string
	for _, e := range local.Ecosystems {
		if covered(e) {
			continue
		}
		label := e.Name + " " + e.Directory
		if e.Directory == "/" {
			missRoot = append(missRoot, label)
		} else {
			missOther = append(missOther, label)
		}
	}
	switch {
	case len(missRoot) > 0:
		add("GH-D3", Fail, "dependabot.yml leaves out: "+strings.Join(append(missRoot, missOther...), ", "), strings.Join(append(missRoot, missOther...), ", "))
	case len(missOther) > 0:
		add("GH-D3", Warn, "dependabot.yml leaves out: "+strings.Join(missOther, ", "), strings.Join(missOther, ", "))
	default:
		add("GH-D3", Pass, "dependabot.yml covers every ecosystem in the repo", "")
	}
}

var shaRef = regexp.MustCompile(`@[0-9a-f]{40}$`)

func (c *checker) workflows(add func(string, Status, string, string), local *repo.Repo) {
	var noFilter, noCancel, noTimeout, frequent, costly, unpinned, idToken []string
	for _, w := range local.WorkflowFiles {
		if w.OnPush && !(w.PushBranches && w.PushPathsFilter && w.PushIgnoresDocs) {
			noFilter = append(noFilter, w.File)
		}
		if w.OnPush && !w.CancelInProgress {
			noCancel = append(noCancel, w.File)
		}
		if w.JobsWithTimeout < w.Jobs {
			noTimeout = append(noTimeout, fmt.Sprintf("%s (%d of %d jobs)", w.File, w.Jobs-w.JobsWithTimeout, w.Jobs))
		}
		for _, cron := range w.Schedules {
			if moreThanDaily(cron) {
				frequent = append(frequent, w.File+" ("+cron+")")
			}
		}
		for _, r := range w.RunsOn {
			l := strings.ToLower(r)
			if strings.Contains(l, "windows") || strings.Contains(l, "macos") {
				costly = append(costly, w.File+" ("+r+")")
			}
		}
		for _, u := range w.Uses {
			if strings.HasPrefix(u, "./") || strings.HasPrefix(u, "docker://") {
				continue
			}
			firstParty := strings.HasPrefix(u, "actions/") || strings.HasPrefix(u, "github/")
			switch {
			case !strings.Contains(u, "@"):
				unpinned = append(unpinned, u)
			case !firstParty && !shaRef.MatchString(u):
				unpinned = append(unpinned, u)
			}
		}
		if w.IDTokenWrite && !w.Release {
			idToken = append(idToken, w.File)
		}
	}
	check := func(id string, bad []string, failReason, passReason string, st Status) {
		if len(bad) > 0 {
			sort.Strings(bad)
			add(id, st, failReason+strings.Join(bad, ", "), strings.Join(bad, ", "))
		} else {
			add(id, Pass, passReason, "")
		}
	}
	check("GH-C1", noFilter, "push workflows run for every change, docs included: ", "push workflows are branch-limited and skip docs", Fail)
	check("GH-C2", noCancel, "push workflows without cancel-in-progress, so every push in a burst runs: ", "push workflows cancel superseded runs", Fail)
	check("GH-C3", noTimeout, "jobs without timeout-minutes, which run up to 6 hours if they hang: ", "every job has a timeout", Fail)
	check("GH-C5", frequent, "scheduled more often than daily: ", "no schedule runs more often than daily", Fail)
	check("GH-C6", costly, "Windows or macOS runners (2x to 10x the cost): ", "Linux runners only", Fail)
	check("GH-A2", unpinned, "actions not pinned (third-party actions need a full commit SHA): ", "actions are pinned", Fail)
	check("GH-A3", idToken, "id-token: write outside a release workflow: ", "id-token: write only in release workflows", Warn)
}

// moreThanDaily reports whether a cron expression fires more than once a day.
func moreThanDaily(cron string) bool {
	f := strings.Fields(cron)
	if len(f) < 5 {
		return false
	}
	multi := func(s string) bool { return s == "*" || strings.ContainsAny(s, ",/-") }
	return multi(f[0]) || multi(f[1])
}

// crossGitHub runs X-7, X-8, X-9 and X-12 for each Railway service built from a repo.
func (c *checker) crossGitHub(repos map[string]*github.Repo, compares []github.Compare) {
	if c.snap.Railway == nil {
		return
	}
	cmp := map[string]github.Compare{}
	for _, cm := range compares {
		cmp[strings.ToLower(cm.Repo)+"@"+cm.Base] = cm
	}
	for _, p := range c.snap.Railway.Projects {
		if p.Environment == nil {
			continue
		}
		name := c.label[p.ID]
		if name == "" {
			name = p.Name
		}
		for _, s := range p.Environment.Services {
			if s.SourceRepo == "" {
				continue
			}
			add := func(id string, st Status, reason, value string) { c.add(id, name, s.Name, "", st, reason, value) }
			r := repos[strings.ToLower(s.SourceRepo)]
			branch := serviceBranch(s)
			switch {
			case r == nil:
				continue
			case !r.Exists:
				add("X-8", Fail, "the source repo "+s.SourceRepo+" doesn't exist or this login can't see it", "missing")
				continue
			case r.Archived:
				add("X-8", Fail, "the source repo is archived, yet a live service deploys from it", "archived")
			case branch != "" && (r.Branches[branch] == nil || !r.Branches[branch].Exists):
				add("X-8", Fail, "the deploy branch "+branch+" doesn't exist in "+s.SourceRepo, "no branch "+branch)
			default:
				add("X-8", Pass, "deploys from "+s.SourceRepo+"@"+branch, "")
			}
			if branch != "" && r.DefaultBranch != "" {
				if branch == r.DefaultBranch {
					add("X-9", Pass, "deploys the default branch "+branch, "")
				} else {
					add("X-9", Fail, "deploys "+branch+", but the repo's default branch is "+r.DefaultBranch, branch)
				}
			}
			if s.Trigger != nil && s.Trigger.CheckSuites {
				b := r.Branches[branch]
				if b != nil && b.RequiresChecks {
					add("X-7", Pass, "Railway waits for CI, and GitHub requires the checks", "")
				} else {
					add("X-7", Warn, "Railway waits for CI, but GitHub doesn't require the checks on "+branch+": a cancelled or failed run, or exhausted Actions minutes, holds deploys", "not required")
				}
			}
			d := s.LatestDeployment
			if d == nil || d.CommitHash == "" {
				continue
			}
			if d.Status != "SUCCESS" {
				continue // RW-L1 to RW-L3 cover deployments that aren't live
			}
			cm, ok := cmp[strings.ToLower(s.SourceRepo)+"@"+d.CommitHash]
			if !ok {
				add("X-12", NotChecked, "couldn't compare the live commit with "+branch, "")
				continue
			}
			if cm.Status == "identical" || cm.Status == "behind" || cm.Ahead == 0 {
				add("X-12", Pass, "the live commit is the head of "+branch, "")
				continue
			}
			var watched []string
			for _, f := range cm.Files {
				if isWatched(s.WatchPatterns, s.RootDirectory, f) {
					watched = append(watched, f)
				}
			}
			if len(watched) == 0 && !cm.FilesRead {
				add("X-12", NotChecked, fmt.Sprintf("%d newer commits on %s change more files than one compare lists; check the rest by hand", cm.Ahead, branch), "")
				continue
			}
			if len(watched) == 0 {
				add("X-12", Pass, fmt.Sprintf("%d newer commits on %s, none touching watched files", cm.Ahead, branch), "")
				continue
			}
			sort.Strings(watched)
			shown := watched
			if len(shown) > 5 {
				shown = append(shown[:5:5], fmt.Sprintf("and %d more", len(watched)-5))
			}
			add("X-12", Fail, fmt.Sprintf("production runs %s, but %d newer commits on %s change watched files that never deployed: %s",
				short(d.CommitHash), cm.Ahead, branch, strings.Join(shown, ", ")), "undeployed changes since "+short(d.CommitHash))
		}
	}
}

// isWatched applies Railway watch patterns gitignore-style: the last
// matching pattern wins. With no patterns, a service with a root directory
// watches that directory, and any other service watches every file.
func isWatched(patterns []string, rootDir, file string) bool {
	if len(patterns) == 0 {
		root := strings.Trim(rootDir, "/")
		return root == "" || file == root || strings.HasPrefix(file, root+"/")
	}
	watched := false
	for _, p := range patterns {
		neg := strings.HasPrefix(p, "!")
		q := strings.TrimPrefix(p, "!")
		if q == "/**" {
			continue // matched nothing on Railway (RW-B2)
		}
		re := globRe(q)
		if re.MatchString(file) || (!strings.Contains(strings.TrimPrefix(q, "/"), "/") && re.MatchString(lastSegment(file))) {
			watched = !neg
		}
	}
	return watched
}

func lastSegment(p string) string {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func sortedKeys[T any](m map[string]T) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
