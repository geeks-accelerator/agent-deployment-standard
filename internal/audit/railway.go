package audit

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/classify"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/railway"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/repo"
)

// railway runs every Railway item over the snapshot.
func (c *checker) railway() {
	f := c.snap.Railway
	if f == nil {
		return
	}
	problems := map[string]bool{}
	for _, p := range c.snap.Problems {
		problems[p.Scope+"|"+strings.SplitN(p.Message, ":", 2)[0]] = true
	}
	linkPath := map[string]string{}
	for _, l := range c.snap.Links {
		key := l.ProjectID
		if key == "" {
			key = l.Project
		}
		linkPath[key+"/"+l.Service] = l.Path
	}

	for _, w := range f.Workspaces {
		subject := "workspace " + w.Name
		switch {
		case w.Policy == nil:
			c.add("RW-E3", "", "", subject, NotChecked, "Railway returned no workspace policy for this workspace", "")
		case w.Policy.RestrictPublicTCPProxies:
			c.add("RW-E3", "", "", subject, Pass, "public TCP proxies are restricted", "restricted")
		default:
			c.add("RW-E3", "", "", subject, Fail, "the workspace allows public TCP proxies", "allowed")
		}
	}

	names := map[string][]string{} // project name -> workspace IDs
	for _, p := range f.Projects {
		names[p.Name] = appendUnique(names[p.Name], p.WorkspaceID)
	}
	wsName := map[string]string{}
	for _, w := range f.Workspaces {
		wsName[w.ID] = w.Name
	}

	// Two workspaces can hold projects with the same name. Their findings
	// need distinct keys, so the name carries the workspace.
	for _, p := range f.Projects {
		c.label[p.ID] = p.Name
		if len(names[p.Name]) > 1 {
			c.label[p.ID] = p.Name + " (" + wsName[p.WorkspaceID] + ")"
		}
	}

	for _, p := range f.Projects {
		name := c.label[p.ID]
		if len(names[p.Name]) > 1 {
			c.add("RW-F2", name, "", "", Fail,
				fmt.Sprintf("%d workspaces have a project named %q", len(names[p.Name]), p.Name), "duplicate name")
		} else {
			c.add("RW-F2", name, "", "", Pass, "the name is unique", "")
		}
		env := p.Environment
		if env == nil {
			c.add("RW-F1", name, "", "", Fail, "the project has no "+f.Environment+" environment", "no environment")
			continue
		}
		if len(env.Services) == 0 {
			c.add("RW-F1", name, "", "", Fail, "the project has no services", "no services")
		} else {
			c.add("RW-F1", name, "", "", Pass, fmt.Sprintf("%d services", len(env.Services)), "")
		}

		svcName := map[string]string{}
		for _, s := range env.Services {
			svcName[s.ServiceID] = s.Name
		}
		// Railway can answer a project's query with data and errors together.
		// What came back is still read, so failures stand; but a pass may rest
		// on what's missing (no exposed variable, no public proxy), so passes
		// from that answer aren't claimed.
		partial := problems["project "+p.Name+"|partial answer"]
		seenRepo := map[string]bool{}
		for _, s := range env.Services {
			var r *repo.Repo
			key := p.ID
			if key == "" {
				key = p.Name
			}
			if path := linkPath[key+"/"+s.Name]; path != "" {
				r = c.repos[path]
			}
			from := len(c.findings)
			c.service(name, p.Name, s, r, problems)
			if partial {
				c.unverified(from, partialAnswer)
			}
			if r != nil && !seenRepo[r.Path] {
				seenRepo[r.Path] = true
				c.stub(name, r)
				c.repoBuild(name, r)
			}
		}
		from := len(c.findings)
		for _, v := range env.Volumes {
			c.volume(name, svcName[v.ServiceID], v)
		}
		if partial {
			c.unverified(from, partialAnswer)
		}
		for m, v := range p.EstimatedUsage {
			c.measure(name, "", "", "estimated_"+strings.ToLower(m), v)
		}
	}
}

// ConfigCutoff is the day Railway stops reading railway.json and railway.toml:
// "Existing Config as Code files stop being read on 2026-12-01 (hard cutoff)".
// https://docs.railway.com/infrastructure-as-code
// STANDARD.md §14 cites the same page, and a guard test fails once this date
// has passed until that source has been read again.
var ConfigCutoff = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// cutoff says what Railway does with the old config files, in the tense the
// run's date calls for. After the day, it reports what Railway's docs said
// would happen, not what a service was seen to do.
func (c *checker) cutoff() string {
	day := ConfigCutoff.Format("2006-01-02")
	if c.now.Before(ConfigCutoff) {
		return "Railway stops reading it on " + day
	}
	return "Railway's docs say it stopped reading it on " + day + ", so move its settings to .railway/railway.ts"
}

// partialAnswer is why a pass from an incomplete project read isn't claimed.
const partialAnswer = "Railway returned a partial answer for this project, so this couldn't be confirmed"

// unverified turns the passes among the findings added since from into "not
// checked". Checks call it when the read behind those findings was incomplete.
func (c *checker) unverified(from int, reason string) {
	for i := from; i < len(c.findings); i++ {
		if f := &c.findings[i]; f.Status == Pass {
			f.Status, f.Reason, f.Value = NotChecked, reason, ""
		}
	}
}

// service checks one service. project is the name findings use; rawProject
// is Railway's own project name, which the collector's problems refer to.
func (c *checker) service(project, rawProject string, s railway.ServiceInstance, r *repo.Repo, problems map[string]bool) {
	add := func(id string, st Status, reason, value string) { c.add(id, project, s.Name, "", st, reason, value) }
	kind := s.Kind
	if kind == "" {
		kind = classify.Railway(s)
	}
	repoBacked := s.SourceRepo != ""
	imageBacked := s.SourceImage != "" && !repoBacked
	web := kind == classify.Web

	// Config.
	if repoBacked {
		switch {
		case r == nil:
			add("RW-C1", NotChecked, "no local clone of "+s.SourceRepo+" (pass --repo or --repos-under)", "")
		case hasIaC(r):
			add("RW-C1", Pass, "the repo has "+iacFiles(r), iacFiles(r))
		case len(r.RailwayConfig) > 0:
			add("RW-C1", Fail, "the repo has only "+iacFiles(r)+"; "+c.cutoff(), iacFiles(r))
		default:
			add("RW-C1", Fail, "the repo has no Railway config file", "none")
		}
	}
	if !imageBacked {
		switch cf := strings.ToLower(s.ConfigFile); {
		case s.LatestDeployment == nil:
			add("RW-C2", NotChecked, "no deployment to read", "")
		case strings.HasSuffix(cf, ".json") || strings.HasSuffix(cf, ".toml"):
			add("RW-C2", Fail, "Railway read "+s.ConfigFile+" for the latest deployment; "+c.cutoff(), s.ConfigFile)
		default:
			add("RW-C2", Pass, "no railway.json or railway.toml was read", "")
		}
	}
	if r != nil && hasIaC(r) {
		v := ""
		for _, cf := range r.RailwayConfig {
			if isIaC(cf.Format) && cf.Variables != "" {
				v = cf.Variables
			}
		}
		switch v {
		case "unmanaged":
			add("RW-C3", Pass, "the IaC file leaves variables to Railway", "unmanaged")
		case "managed":
			add("RW-C3", Fail, "the IaC file manages variables, so their values live in the repo", "managed")
		default:
			add("RW-C3", Warn, "the IaC file doesn't say who owns variables", "unstated")
		}
	}

	// Build.
	if repoBacked {
		if strings.EqualFold(s.Builder, "NIXPACKS") {
			add("RW-B1", Fail, "the latest deployment built with Nixpacks, Railway's legacy builder", s.Builder)
		} else if s.Builder != "" {
			add("RW-B1", Pass, "built with "+s.Builder, s.Builder)
		}
		dockerfile := strings.TrimPrefix(path.Join(strings.TrimPrefix(s.RootDirectory, "/"), orDefault(s.DockerfilePath, "Dockerfile")), "/")
		switch {
		case len(s.WatchPatterns) == 0:
			add("RW-B3", Fail, "no watch patterns: every push builds and deploys, docs included", "none")
		case strings.EqualFold(s.Builder, "DOCKERFILE") && !catchAll(s.WatchPatterns) && !covered(s.WatchPatterns, dockerfile):
			add("RW-B3", Fail, "watch patterns don't cover "+dockerfile+", so a change to it alone would never deploy", strings.Join(s.WatchPatterns, " "))
		case skipsDocs(s.WatchPatterns):
			add("RW-B3", Pass, "watch patterns skip docs", strings.Join(s.WatchPatterns, " "))
		default:
			add("RW-B3", Fail, "watch patterns match everything and don't exclude docs or Markdown", strings.Join(s.WatchPatterns, " "))
		}
		if b := s.LatestDeployment; b == nil || b.Branch == "" {
			add("RW-G1", NotChecked, "the latest deployment reports no branch", "")
		} else if contains(c.v.AllowedBranches, b.Branch) {
			add("RW-G1", Pass, "deploys from "+b.Branch, b.Branch)
		} else {
			add("RW-G1", Fail, "production deploys from "+b.Branch, b.Branch)
		}
	}
	if len(s.WatchPatterns) > 0 {
		var bad []string
		for _, w := range s.WatchPatterns {
			if w == "/**" || w == "/**/*" {
				bad = append(bad, w)
			}
		}
		if len(bad) > 0 {
			add("RW-B2", Fail, "the pattern "+strings.Join(bad, " ")+" matched nothing on Railway, so pushes are skipped silently", strings.Join(bad, " "))
		} else {
			add("RW-B2", Pass, "no /** pattern", "")
		}
	}

	if !imageBacked {
		if repoBacked {
			add("RW-G3", Pass, "deploys from "+s.SourceRepo, s.SourceRepo)
		} else {
			add("RW-G3", Fail, "deployed by upload (railway up), so production and the repo can drift", "upload")
		}
	}

	// Running.
	if web || kind == classify.Worker {
		cmd := strings.TrimSpace(s.StartCommand)
		switch {
		case cmd == "" && strings.EqualFold(s.Builder, "DOCKERFILE"):
			add("RW-R1", NotChecked, "the start command comes from the Dockerfile; check it there (RW-R1 is also a test item)", "")
		case cmd == "":
			add("RW-R1", NotChecked, "no start command set; the builder chooses one, so check the build log", "")
		case packageManagerStart.MatchString(cmd):
			add("RW-R1", Fail, "starts through a package manager, which doesn't pass SIGTERM on: "+cmd, cmd)
		case shellStart.MatchString(cmd):
			add("RW-R1", Warn, "starts through a shell; check that the script ends with exec: "+cmd, cmd)
		default:
			add("RW-R1", Pass, "runs the process directly", cmd)
		}
	}
	switch rp := strings.ToUpper(s.RestartPolicyType); {
	case rp == "ALWAYS":
		add("RW-R3", Pass, "restarts always", rp)
	case rp == "ON_FAILURE" && s.RestartPolicyMaxRetries >= c.v.RestartRetriesMin:
		add("RW-R3", Pass, fmt.Sprintf("restarts on failure, up to %d times", s.RestartPolicyMaxRetries), fmt.Sprintf("%s %d", rp, s.RestartPolicyMaxRetries))
	case rp == "ON_FAILURE":
		add("RW-R3", Fail, fmt.Sprintf("restarts on failure only %d times, then stays down", s.RestartPolicyMaxRetries), fmt.Sprintf("%s %d", rp, s.RestartPolicyMaxRetries))
	case rp == "NEVER" && kind == classify.Cron:
		add("RW-R3", Pass, "a cron job that isn't restarted", rp)
	case rp == "NEVER":
		add("RW-R3", Fail, "never restarted: one crash leaves it down", rp)
	default:
		add("RW-R3", NotChecked, "no restart policy reported", "")
	}
	if web {
		if m := hardPort.FindString(s.StartCommand); m != "" {
			add("RW-R6", Fail, "the start command fixes the port ("+strings.TrimSpace(m)+") instead of listening on $PORT", strings.TrimSpace(m))
		} else {
			add("RW-R6", Pass, "no hard-coded port in the start command", "")
		}
	}
	if web || kind == classify.Worker || kind == classify.Cron {
		byVar := contains(s.VariableNames, drainingVar)
		also := ""
		if byVar {
			also = "; a " + drainingVar + " variable is also set, so there are two sources"
		}
		switch d := s.DrainingSeconds; {
		case d == nil && byVar:
			add("RW-R4", Warn, "draining is set only by the "+drainingVar+" variable, which the audit can't read (it reads variable names, never values); set drainingSeconds instead, so it's one setting that can be checked", "variable")
		case d == nil && web:
			add("RW-R4", Fail, "no draining time set, so requests in flight during a deploy can fail", "unset")
		case d == nil:
			add("RW-R4", Fail, "no draining time set, so work in progress is cut off by every deploy", "unset")
		case *d < c.v.DrainingMin:
			add("RW-R4", Fail, fmt.Sprintf("drains for %d s, less than %d s%s", *d, c.v.DrainingMin, also), fmt.Sprint(*d))
		default:
			add("RW-R4", Pass, fmt.Sprintf("drains for %d s%s", *d, also), fmt.Sprint(*d))
		}
	}

	// Health.
	if web {
		hp := s.HealthcheckPath
		switch {
		case hp == "":
			add("RW-H1", Fail, "no health check: traffic can reach a deployment that hasn't started", "none")
		case hp == "/":
			add("RW-H1", Warn, "the health check is the homepage: right for a static file server, otherwise use a health endpoint", "/")
		case len(c.v.HealthPaths) > 0 && !contains(c.v.HealthPaths, hp):
			add("RW-H1", Warn, "health check "+hp+" isn't one the fleet expects ("+strings.Join(c.v.HealthPaths, ", ")+")", hp)
		default:
			add("RW-H1", Pass, "health check at "+hp, hp)
		}
		if hp != "" {
			switch t := s.HealthcheckTimeout; {
			case t == nil:
				add("RW-H3", Fail, "no timeout set, so Railway's long default applies", "unset")
			case *t < c.v.HealthTimeoutMin || *t > c.v.HealthTimeoutMax:
				add("RW-H3", Fail, fmt.Sprintf("timeout %d s is outside %d to %d s", *t, c.v.HealthTimeoutMin, c.v.HealthTimeoutMax), fmt.Sprint(*t))
			default:
				add("RW-H3", Pass, fmt.Sprintf("timeout %d s", *t), fmt.Sprint(*t))
			}
		}
	}

	// Images.
	if imageBacked {
		st, why := imagePin(s.SourceImage)
		add("RW-I1", st, why, s.SourceImage)
	}

	// Exposure.
	if web {
		if len(s.CustomDomains) > 0 && len(s.ServiceDomains) > 0 {
			add("RW-E1", Fail, "a Railway domain sits beside the custom domain: "+strings.Join(s.ServiceDomains, ", "), strings.Join(s.ServiceDomains, " "))
		} else {
			add("RW-E1", Pass, "one public entry point", "")
		}
	}
	if kind == classify.Worker || kind == classify.Cron {
		if len(s.CustomDomains) > 0 || len(s.ServiceDomains) > 0 {
			add("RW-E2", Fail, "an internal service has a public domain", "public")
		} else {
			add("RW-E2", Pass, "no public domain", "")
		}
	}

	// Data.
	if kind == classify.Database {
		switch {
		case problems[rawProject+"/"+s.Name+"|TCP proxies"]:
			add("RW-V1", NotChecked, "TCP proxies couldn't be read", "")
		case len(s.TCPProxies) > 0:
			add("RW-V1", Fail, fmt.Sprintf("the database is reachable from the internet through %d TCP proxies", len(s.TCPProxies)), "public")
		default:
			add("RW-V1", Pass, "no public TCP proxy", "")
		}
	}

	// Live state.
	if d := s.LatestDeployment; d == nil {
		add("RW-L1", NotChecked, "no deployment", "")
	} else {
		age := c.now.Sub(d.CreatedAt)
		since := d.CreatedAt.UTC().Format("2006-01-02 15:04Z")
		switch d.Status {
		case "FAILED", "CRASHED":
			add("RW-L1", Fail, "the latest deployment "+strings.ToLower(d.Status)+" ("+since+"); an older build may still be serving", d.Status+" "+since)
		default:
			add("RW-L1", Pass, "latest deployment "+strings.ToLower(d.Status), "")
		}
		if d.Status == "NEEDS_APPROVAL" && age > time.Duration(c.v.ApprovalGraceMinutes)*time.Minute {
			why := ""
			switch {
			case d.ApprovalReason == "EXTERNAL_CONTRIBUTOR" && d.CommitAuthor != "":
				why = " (" + d.ApprovalReason + ": commit author " + d.CommitAuthor + " isn't a member of the Railway workspace)"
			case d.ApprovalReason != "":
				why = " (" + d.ApprovalReason + ")"
			}
			add("RW-L2", Fail, "a deployment has waited for approval since "+since+why+"; later pushes are held behind it", "waiting since "+since)
		} else {
			add("RW-L2", Pass, "nothing waiting for approval", "")
		}
		switch d.Status {
		case "BUILDING", "DEPLOYING", "INITIALIZING", "QUEUED", "WAITING":
			if age > time.Duration(c.v.StuckMinutes)*time.Minute {
				add("RW-L3", Fail, strings.ToLower(d.Status)+" since "+since, d.Status+" "+since)
			} else {
				add("RW-L3", Pass, strings.ToLower(d.Status)+" for "+age.Round(time.Minute).String(), "")
			}
		default:
			add("RW-L3", Pass, "not stuck", "")
		}
		if age > time.Duration(c.v.StaleDays)*24*time.Hour {
			add("RW-L5", Fail, fmt.Sprintf("last deployed %s, %d days ago", d.CreatedAt.Format("2006-01-02"), int(age.Hours()/24)), "last deployed "+d.CreatedAt.Format("2006-01-02"))
		} else {
			add("RW-L5", Pass, "deployed "+d.CreatedAt.Format("2006-01-02"), "")
		}
		if u := s.VariablesUpdatedAt; u != nil && u.After(d.CreatedAt) {
			add("RW-L6", Fail, "variables changed "+u.UTC().Format("2006-01-02 15:04Z")+", after the latest deployment; they apply only after a redeploy", "changed "+u.UTC().Format("2006-01-02 15:04Z"))
		} else {
			add("RW-L6", Pass, "no variable change since the latest deployment", "")
		}
	}
	if web {
		if s.ActiveDeployments == 0 {
			add("RW-L4", Fail, "no active deployment behind the domain", "none")
		} else {
			add("RW-L4", Pass, "serving", "")
		}
	}
	c.health(project, s, web)

	// Next level.
	if contains(c.v.Critical, project+"/"+s.Name) {
		replicas := 1
		if s.NumReplicas != nil {
			replicas = *s.NumReplicas
		}
		regions := 1
		if s.LatestDeployment != nil && len(s.LatestDeployment.Regions) > 1 {
			regions = len(s.LatestDeployment.Regions)
		}
		if replicas > 1 || regions > 1 {
			add("RW-N1", Pass, fmt.Sprintf("%d replicas in %d regions", replicas, regions), "")
		} else {
			add("RW-N1", Warn, "a critical service with one replica in one region", "1 replica")
		}
	}
	if web {
		c.recorded("RW-T1", project, s.Name, "", project+"/"+s.Name, "rollback")
	}

	// Cross-provider, Railway data only.
	var exposed []string
	for _, n := range s.VariableNames {
		if clientPrefix.MatchString(n) && secretWord.MatchString(n) {
			exposed = append(exposed, n)
		}
	}
	if len(exposed) > 0 {
		sort.Strings(exposed)
		add("X-6", Fail, "secret-looking variables have a public prefix and end up in client code: "+strings.Join(exposed, ", "), strings.Join(exposed, " "))
	} else {
		add("X-6", Pass, "no secret-looking variable has a public prefix", "")
	}
}

func (c *checker) volume(project, service string, v railway.Volume) {
	switch {
	case v.BackupSchedules == nil:
		c.add("RW-V2", project, service, v.MountPath, NotChecked, "backup schedules couldn't be read", "")
	case len(v.BackupSchedules) == 0:
		c.add("RW-V2", project, service, v.MountPath, Fail, fmt.Sprintf("the volume at %s (%.0f MB) has no backup schedule", v.MountPath, v.UsedMB), "none")
	default:
		var kinds []string
		for _, b := range v.BackupSchedules {
			kinds = append(kinds, strings.ToLower(b.Kind))
		}
		c.add("RW-V2", project, service, v.MountPath, Pass, "backed up: "+strings.Join(kinds, ", "), strings.Join(kinds, " "))
	}
	c.recorded("RW-V3", project, service, v.MountPath, project+"/"+service+":"+v.MountPath, "restore")

	if v.LimitMB <= 0 {
		c.add("RW-V4", project, service, v.MountPath, NotChecked, "the volume's size wasn't read", "")
		return
	}
	pct := 100 * v.UsedMB / v.LimitMB
	c.measure(project, service, v.MountPath, "used_mb", v.UsedMB)
	c.measure(project, service, v.MountPath, "limit_mb", v.LimitMB)
	c.measure(project, service, v.MountPath, "used_pct", pct)
	used := fmt.Sprintf("%.0f of %.0f MB used (%.0f%%)", v.UsedMB, v.LimitMB, pct)
	c.add("RW-V4", project, service, v.MountPath, c.headroom(pct), used, band(pct))
}

// headroom is the status for a disk or volume this full, by the fleet's
// warn and fail percentages.
func (c *checker) headroom(pct float64) Status {
	switch {
	case pct >= float64(c.v.DiskFailPercent):
		return Fail
	case pct >= float64(c.v.DiskWarnPercent):
		return Warn
	}
	return Pass
}

// band is a percentage rounded down to its tens, such as "40 to 50%". A
// finding's value holds the band, not the number, so a run is only "changed"
// when usage crosses a band.
func band(pct float64) string {
	if pct >= 100 {
		return "100% or more"
	}
	lo := int(pct/10) * 10
	if lo < 0 {
		lo = 0
	}
	return fmt.Sprintf("%d to %d%%", lo, lo+10)
}

// recorded checks a drill entered by hand.
func (c *checker) recorded(id, project, service, subject, target, what string) {
	r, ok := c.rec[target][id]
	if !ok {
		c.add(id, project, service, subject, Warn, "no "+what+" recorded", "not recorded")
		return
	}
	d, err := time.Parse("2006-01-02", r.Date)
	switch {
	case err != nil:
		c.add(id, project, service, subject, Warn, "the recorded "+what+" has no valid date", "bad date")
	case c.now.Sub(d) > time.Duration(c.v.DrillDays)*24*time.Hour:
		c.add(id, project, service, subject, Warn, "the last "+what+" was recorded on "+r.Date, "recorded "+r.Date)
	default:
		c.add(id, project, service, subject, Pass, what+" recorded on "+r.Date, "recorded "+r.Date)
	}
}

func (c *checker) stub(project string, r *repo.Repo) {
	subject := "repo " + r.Remote
	if r.Remote == "" {
		subject = "repo " + r.Path
	}
	switch s := r.Stub; {
	case s == nil:
		c.add("RW-F3", project, "", subject, Fail, "the repo has no pointer stub", "none")
	case s.Ref == "main" || s.Ref == "master":
		c.add("RW-F3", project, "", subject, Warn, s.File+" links the standard at "+s.Ref+", not a release tag", s.Ref)
	default:
		c.add("RW-F3", project, "", subject, Pass, s.File+" links the standard at "+s.Ref, s.Ref)
	}
}

// repoBuild checks the build inputs a repo declares: runtime versions,
// Dockerfile base images and the build context.
func (c *checker) repoBuild(project string, r *repo.Repo) {
	subject := "repo " + r.Remote
	if r.Remote == "" {
		subject = "repo " + r.Path
	}
	add := func(id string, st Status, reason, value string) { c.add(id, project, "", subject, st, reason, value) }

	if len(r.NodeVersions) > 0 {
		majors := map[string][]string{}
		precise := false
		for _, v := range r.NodeVersions {
			m := nodeVersion.FindStringSubmatch(v.Value)
			if m == nil {
				continue
			}
			majors[m[1]] = append(majors[m[1]], v.File+" "+v.Value)
			if m[2] != "" {
				precise = true
			}
		}
		var all []string
		for _, v := range r.NodeVersions {
			all = append(all, v.File+" "+v.Value)
		}
		switch {
		case len(majors) > 1:
			add("RW-B4", Fail, "Node versions disagree: "+strings.Join(all, "; "), strings.Join(all, "; "))
		case len(majors) == 1 && !precise:
			add("RW-B4", Warn, "Node is pinned only to a major version ("+strings.Join(all, "; ")+"), so builds can lag a security release", strings.Join(all, "; "))
		case len(majors) == 1:
			add("RW-B4", Pass, "one Node version: "+strings.Join(all, "; "), strings.Join(all, "; "))
		}
	}

	if len(r.DocsOrData) > 0 {
		if r.BuildIgnore != "" {
			add("RW-B5", Pass, r.BuildIgnore+" trims the build context", r.BuildIgnore)
		} else {
			add("RW-B5", Fail, "no .dockerignore or .railwayignore, so "+strings.Join(r.DocsOrData, " and ")+" are uploaded with every build", "none")
		}
	}

	if len(r.BaseImages) > 0 {
		worst, var1 := Pass, []string{}
		for _, img := range r.BaseImages {
			st, _ := imagePin(img.Value)
			if st == Fail || (st == Warn && worst == Pass) {
				worst = st
			}
			if st != Pass {
				var1 = append(var1, img.File+": "+img.Value)
			}
		}
		switch worst {
		case Pass:
			add("RW-I2", Pass, "Dockerfile base images are pinned", "")
		case Warn:
			add("RW-I2", Warn, "base images pinned only to a major version or a name: "+strings.Join(var1, ", "), strings.Join(var1, ", "))
		default:
			add("RW-I2", Fail, "unpinned base images: "+strings.Join(var1, ", "), strings.Join(var1, ", "))
		}
	}
}

var nodeVersion = regexp.MustCompile(`(?:^|[^\d])v?(\d{1,2})(\.\d+)?`)

// catchAll reports whether watch patterns include everything by default.
func catchAll(patterns []string) bool {
	for _, p := range patterns {
		q := strings.TrimPrefix(p, "/")
		if q == "**" || q == "*" || q == "**/*" {
			return true
		}
	}
	return false
}

// covered reports whether a positive watch pattern matches file.
func covered(patterns []string, file string) bool {
	for _, p := range patterns {
		if strings.HasPrefix(p, "!") {
			continue
		}
		if globRe(p).MatchString(file) {
			return true
		}
	}
	return false
}

// globRe turns a gitignore-style pattern into a regexp over repo-relative paths.
func globRe(p string) *regexp.Regexp {
	p = strings.TrimPrefix(p, "/")
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(p); i++ {
		switch {
		case strings.HasPrefix(p[i:], "**/"):
			b.WriteString("(?:.*/)?")
			i += 2
		case strings.HasPrefix(p[i:], "**"):
			b.WriteString(".*")
			i++
		case p[i] == '*':
			b.WriteString("[^/]*")
		case p[i] == '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(p[i])))
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String())
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

var (
	hardPort            = regexp.MustCompile(`(?:^|\s)(?:-p|--port)(?:\s+|=)\d+`)
	packageManagerStart = regexp.MustCompile(`^(npm|yarn|pnpm|bun)\s+(run\b|start\b|run-script\b)`)
	shellStart          = regexp.MustCompile(`^(sh|bash|/bin/sh|/bin/bash|npx)\b`)
	clientPrefix        = regexp.MustCompile(`^(NEXT_PUBLIC_|VITE_|PUBLIC_|EXPO_PUBLIC_|REACT_APP_|NUXT_PUBLIC_|GATSBY_)`)
	secretWord          = regexp.MustCompile(`SERVICE_ROLE|SECRET|PRIVATE|PASSWORD`)
	fullVersion         = regexp.MustCompile(`^v?\d+\.\d+\.\d+`)
	someVersion         = regexp.MustCompile(`^v?\d+(\.\d+)?([.-]|$)`)
)

// imagePin judges an image reference such as "redis:8" or "ghcr.io/o/p@sha256:...".
func imagePin(image string) (Status, string) {
	if strings.Contains(image, "@sha256:") {
		return Pass, "pinned to a digest"
	}
	name := image
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	_, tag, ok := strings.Cut(name, ":")
	switch {
	case !ok || tag == "" || tag == "latest":
		return Fail, "the image isn't pinned (" + image + "), so a restart can run a different version"
	case fullVersion.MatchString(tag):
		return Pass, "pinned to " + tag
	case someVersion.MatchString(tag):
		return Warn, "pinned only to " + tag + "; pin a full version or a digest"
	default:
		return Warn, "tag " + tag + " isn't a version; pin a full version or a digest"
	}
}

func skipsDocs(patterns []string) bool {
	catchAll := false
	for _, p := range patterns {
		q := strings.TrimPrefix(p, "/")
		if strings.HasPrefix(p, "!") {
			n := strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(p, "!"), "/"))
			if strings.Contains(n, "docs") || strings.Contains(n, ".md") {
				return true
			}
			continue
		}
		if q == "**" || q == "*" || q == "**/*" {
			catchAll = true
		}
	}
	return !catchAll // a list of specific paths skips docs by leaving them out
}

func isIaC(format string) bool {
	return format == "railway.ts" || format == "railway.py" || format == "railway.go"
}

func hasIaC(r *repo.Repo) bool {
	for _, cf := range r.RailwayConfig {
		if isIaC(cf.Format) {
			return true
		}
	}
	return false
}

func iacFiles(r *repo.Repo) string {
	var out []string
	for _, cf := range r.RailwayConfig {
		out = append(out, cf.Path)
	}
	return strings.Join(out, ", ")
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// health runs RW-L7 to RW-L10 from what the service is doing: crashes, its
// cron schedule, failed requests and memory. It records the numbers behind
// them as measurements.
func (c *checker) health(project string, s railway.ServiceInstance, web bool) {
	add := func(id string, st Status, reason, value string) { c.add(id, project, s.Name, "", st, reason, value) }
	measure := func(name string, v float64) { c.measure(project, s.Name, "", name, v) }
	var live []string
	if s.LatestDeployment != nil {
		live = s.LatestDeployment.Instances
	}

	// RW-L7: no crash loops.
	switch {
	case contains(live, "CRASHED"):
		add("RW-L7", Fail, "an instance of the live deployment has crashed", "crashed now")
	case s.Crashes == nil:
		add("RW-L7", NotChecked, "crashed deployments couldn't be read", "")
	default:
		n := 0
		for _, t := range s.Crashes {
			if c.now.Sub(t) <= 7*24*time.Hour {
				n++
			}
		}
		measure("crashes_7d", float64(n))
		switch {
		case n >= c.v.CrashLoopCount:
			add("RW-L7", Fail, fmt.Sprintf("%d deployments crashed in the last 7 days", n), "crash loop")
		case contains(live, "RESTARTING"):
			add("RW-L7", Warn, "an instance of the live deployment is restarting", "restarting")
		case n > 0:
			add("RW-L7", Pass, fmt.Sprintf("%d deployment crashed in the last 7 days, under the %d that make a loop", n, c.v.CrashLoopCount), "")
		default:
			add("RW-L7", Pass, "no deployment crashed in the last 7 days", "")
		}
	}

	// RW-L8: crons keep running.
	if s.CronSchedule != "" {
		switch {
		case s.NextCronRunAt == nil:
			add("RW-L8", NotChecked, "the next run time wasn't read", "")
		case c.now.Sub(*s.NextCronRunAt) > time.Hour:
			add("RW-L8", Fail, "the next run was due "+s.NextCronRunAt.UTC().Format("2006-01-02 15:04Z")+" and hasn't happened", "overdue")
		default:
			add("RW-L8", Pass, "next run "+s.NextCronRunAt.UTC().Format("2006-01-02 15:04Z")+" ("+s.CronSchedule+")", "scheduled")
		}
	}

	// RW-L9: few failed requests.
	if web {
		r := s.Requests
		switch {
		case r == nil:
			add("RW-L9", NotChecked, "requests couldn't be read", "")
		case r.Sampled == 0:
			add("RW-L9", Pass, "no requests in the last day", "no traffic")
		default:
			pct := 100 * float64(r.ServerErrors) / float64(r.Sampled)
			measure("requests_sampled", float64(r.Sampled))
			measure("server_error_pct", pct)
			measure("upstream_error_pct", 100*float64(r.UpstreamErrors)/float64(r.Sampled))
			measure("p95_ms", float64(r.P95Ms))
			why := fmt.Sprintf("%d of %d requests since %s were 5xx (%.1f%%); p95 %d ms", r.ServerErrors, r.Sampled, r.Since.UTC().Format("2006-01-02 15:04Z"), pct, r.P95Ms)
			st := Pass
			if pct >= c.v.ErrorRatePercent {
				st = Warn
			}
			add("RW-L9", st, why, errorBand(pct))
		}
	}

	// RW-L10: memory stays under its limit.
	u := s.Usage
	switch {
	case u == nil:
		add("RW-L10", NotChecked, "no CPU or memory metrics for the window", "")
	case u.MemoryLimitGB <= 0:
		add("RW-L10", NotChecked, "the memory limit wasn't read", "")
	default:
		pct := 100 * u.MemoryPeakGB / u.MemoryLimitGB
		measure("memory_peak_gb", u.MemoryPeakGB)
		measure("memory_p95_gb", u.MemoryP95GB)
		measure("memory_limit_gb", u.MemoryLimitGB)
		measure("cpu_peak_vcpu", u.CPUPeak)
		measure("cpu_p95_vcpu", u.CPUP95)
		measure("cpu_limit_vcpu", u.CPULimit)
		replicas := 1
		if s.NumReplicas != nil && *s.NumReplicas > 0 {
			replicas = *s.NumReplicas
		}
		measure("replicas", float64(replicas))
		st := Pass
		if pct >= float64(c.v.MemoryWarnPercent) {
			st = Warn
		}
		add("RW-L10", st, fmt.Sprintf("memory peaked at %.2f of %.0f GB (%.0f%%) over %d days", u.MemoryPeakGB, u.MemoryLimitGB, pct, u.Days), band(pct))
	}
}

// drainingVar is the variable Railway also reads for the draining time. It
// doesn't show in the service's drainingSeconds setting, and its value is
// never read, so the audit can only see that it's there.
const drainingVar = "RAILWAY_DEPLOYMENT_DRAINING_SECONDS"

// errorBand is a failure rate's band: "none", "under 1%", "1 to 5%" or "5% or more".
func errorBand(pct float64) string {
	switch {
	case pct == 0:
		return "none"
	case pct < 1:
		return "under 1%"
	case pct < 5:
		return "1 to 5%"
	}
	return "5% or more"
}
