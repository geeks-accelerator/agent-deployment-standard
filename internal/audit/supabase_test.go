package audit

import (
	"testing"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/railway"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/supabase"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/repo"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/snapshot"
)

const sbRef = "abcdefghijklmnopqrst"

func sbProject() supabase.Project {
	yes, no := true, false
	return supabase.Project{Ref: sbRef, Name: "alpha-db", Region: "us-west-1", Status: "ACTIVE_HEALTHY", PGVersion: "17.4.1.054",
		BackupsRead: true, PITR: &no, LastBackup: at.Add(-20 * time.Hour), SSLEnforced: &yes, OpenToAll: &no,
		Security: &supabase.Lints{}, Performance: &supabase.Lints{}}
}

type sbCase struct {
	source  string
	project func(*supabase.Project)
	svc     func(*railway.ServiceInstance)
	repo    func(*repo.Repo)
	values  func(*Values)
	rec     Recorded
}

func sbRun(t *testing.T, c sbCase) *Results {
	t.Helper()
	s := good()
	s.LatestDeployment.Regions = []string{"us-west2"}
	r := goodRepo()
	r.SupabaseRef = sbRef
	p := sbProject()
	v := DefaultValues()
	if c.svc != nil {
		c.svc(&s)
	}
	if c.repo != nil {
		c.repo(&r)
	}
	if c.project != nil {
		c.project(&p)
	}
	if c.values != nil {
		c.values(&v)
	}
	src := c.source
	if src == "" {
		src = "api"
	}
	snap := snapshot.Build(fleetOf(s), []repo.Repo{r}, nil, at)
	snap.Supabase = &supabase.Fleet{Source: src, Projects: []supabase.Project{p}}
	return Run(snap, v, c.rec, at)
}

func TestSupabaseGoodPasses(t *testing.T) {
	r := sbRun(t, sbCase{rec: Recorded{"alpha:supabase alpha-db": {"SB-T1": {Date: "2026-10-01"}}}})
	n := 0
	for _, f := range r.Findings {
		if f.ID[:3] != "SB-" && f.ID != "X-4" {
			continue
		}
		n++
		if f.Project != "alpha" {
			t.Errorf("%s filed under %q, want the Railway project alpha", f.ID, f.Project)
		}
		if f.Status != Pass && !(f.ID == "SB-B2" && f.Status == Warn) { // PITR is off, a next-level warning
			t.Errorf("%s %s: %s (%s)", f.ID, f.Target(), f.Status, f.Reason)
		}
	}
	if n != 8 {
		t.Errorf("got %d Supabase findings, want 8", n)
	}
}

func TestSupabaseRules(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		name string
		c    sbCase
		id   string
		want Status
	}{
		{"advisor error", sbCase{project: func(p *supabase.Project) {
			p.Security = &supabase.Lints{Errors: 2, Titles: []string{"error: RLS Disabled in Public (2)"}}
		}}, "SB-A1", Fail},
		{"advisor warning", sbCase{project: func(p *supabase.Project) { p.Security = &supabase.Lints{Warns: 1} }}, "SB-A1", Warn},
		{"advisor unread with the CLI", sbCase{source: "cli", project: func(p *supabase.Project) { p.Security = nil }}, "SB-A1", NotChecked},
		{"performance error", sbCase{project: func(p *supabase.Project) { p.Performance = &supabase.Lints{Errors: 1} }}, "SB-A2", Fail},
		{"no backups", sbCase{project: func(p *supabase.Project) { p.LastBackup = time.Time{} }}, "SB-B1", Fail},
		{"stale backup", sbCase{project: func(p *supabase.Project) { p.LastBackup = at.Add(-72 * time.Hour) }}, "SB-B1", Fail},
		{"PITR covers backups", sbCase{project: func(p *supabase.Project) { p.LastBackup = time.Time{}; p.PITR = &yes }}, "SB-B1", Pass},
		{"backups unread", sbCase{project: func(p *supabase.Project) { p.BackupsRead = false }}, "SB-B1", NotChecked},
		{"PITR off only warns", sbCase{}, "SB-B2", Warn},
		{"PITR on", sbCase{project: func(p *supabase.Project) { p.PITR = &yes }}, "SB-B2", Pass},
		{"old Postgres", sbCase{project: func(p *supabase.Project) { p.PGVersion = "14.1.0.89" }}, "SB-P1", Fail},
		{"unhealthy", sbCase{project: func(p *supabase.Project) { p.Status = "ACTIVE_UNHEALTHY" }}, "SB-P1", Fail},
		{"paused but used", sbCase{project: func(p *supabase.Project) { p.Status = "INACTIVE" }}, "SB-P1", Fail},
		{"paused and unused warns", sbCase{project: func(p *supabase.Project) { p.Status = "INACTIVE" }, repo: func(r *repo.Repo) { r.SupabaseRef = "" }}, "SB-P1", Warn},
		{"paused skips backups", sbCase{project: func(p *supabase.Project) { p.Status = "INACTIVE" }}, "SB-B1", NotChecked},
		{"no version read", sbCase{project: func(p *supabase.Project) { p.PGVersion = "" }}, "SB-P1", NotChecked},
		{"SSL not enforced", sbCase{project: func(p *supabase.Project) { p.SSLEnforced = &no }}, "SB-N1", Fail},
		{"SSL unread", sbCase{project: func(p *supabase.Project) { p.SSLEnforced = nil }}, "SB-N1", NotChecked},
		{"no restore recorded", sbCase{}, "SB-T1", Warn},
		{"far apart", sbCase{project: func(p *supabase.Project) { p.Region = "us-east-2" }}, "X-4", Fail},
		{"Oregon and California are near", sbCase{project: func(p *supabase.Project) { p.Region = "us-west-2" }}, "X-4", Pass},
		{"Virginia and Ohio are near", sbCase{project: func(p *supabase.Project) { p.Region = "us-east-2" }, svc: func(s *railway.ServiceInstance) { s.LatestDeployment.Regions = []string{"us-east4-eqdc4a"} }}, "X-4", Pass},
		{"no region read", sbCase{svc: func(s *railway.ServiceInstance) { s.LatestDeployment.Regions = nil }}, "X-4", NotChecked},
		{"unmapped region", sbCase{project: func(p *supabase.Project) { p.Region = "ap-south-1" }}, "X-4", NotChecked},
		{"unlinked: no X-4", sbCase{repo: func(r *repo.Repo) { r.SupabaseRef = "" }}, "X-4", ""},
		{"linked by fleet values", sbCase{repo: func(r *repo.Repo) { r.SupabaseRef = "" }, values: func(v *Values) { v.SupabaseLinks = map[string]string{"alpha-db": "alpha"} }}, "X-4", Pass},
		{"linked by a name that differs only in punctuation", sbCase{repo: func(r *repo.Repo) { r.SupabaseRef = "" }, project: func(p *supabase.Project) { p.Name = "Al-pha" }}, "X-4", Pass},
		{"declined centrally", sbCase{project: func(p *supabase.Project) { p.LastBackup = time.Time{} },
			values: func(v *Values) {
				v.Declines = []CentralDecline{{ID: "SB-B1", Target: "alpha", Reason: "nightly pg_dump to our own bucket"}}
			}}, "SB-B1", Declined},
	}
	for _, c := range cases {
		r := sbRun(t, c.c)
		if got, why := status(r, c.id); got != c.want {
			t.Errorf("%s: %s = %q (%s), want %q", c.name, c.id, got, why, c.want)
		}
	}
}

func TestSupabaseUnlinkedFiledUnderItsName(t *testing.T) {
	r := sbRun(t, sbCase{repo: func(r *repo.Repo) { r.SupabaseRef = "" }})
	for _, f := range r.Findings {
		if f.ID == "SB-P1" && f.Project != "alpha-db" {
			t.Errorf("an unlinked project's findings go under its own name, got %q", f.Project)
		}
	}
}

func TestSupabaseValuesStable(t *testing.T) {
	// A day later, with a newer backup, nothing a finding's Value holds changes.
	a := sbRun(t, sbCase{})
	b := sbRun(t, sbCase{project: func(p *supabase.Project) { p.LastBackup = at.Add(-2 * time.Hour) }})
	va := map[string]string{}
	for _, f := range a.Findings {
		va[f.Key()] = f.Value
	}
	for _, f := range b.Findings {
		if va[f.Key()] != f.Value {
			t.Errorf("%s: value changed from %q to %q", f.Key(), va[f.Key()], f.Value)
		}
	}
}
