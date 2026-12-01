package audit

import (
	"strings"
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
	micro, dbBytes := "ci_micro", float64(100<<20)
	return supabase.Project{Ref: sbRef, Name: "alpha-db", Region: "us-west-1", Status: "ACTIVE_HEALTHY", PGVersion: "17.4.1.054",
		BackupsRead: true, PITR: &no, LastBackup: at.Add(-20 * time.Hour), SSLEnforced: &yes, OpenToAll: &no,
		Security: &supabase.Lints{}, Performance: &supabase.Lints{},
		Disk: &supabase.Disk{SizeBytes: 8 << 30, UsedBytes: 1 << 30}, ReadOnly: &no, Compute: &micro, DatabaseBytes: &dbBytes,
		Metrics: &supabase.Metrics{MemTotalBytes: 1 << 30, MemAvailableBytes: 600 << 20, SwapTotalBytes: 1 << 30, SwapFreeBytes: 900 << 20,
			Backends: 6, MaxConnections: 60, LongestXactSeconds: 2, WALSizeMB: 96, CommitsTotal: 2e6, BlocksHitTotal: 3.7e7, BlocksReadTotal: 2928,
			CommittedBytes: f64(1e9), CommitLimitBytes: f64(2e9),
			SwapInPagesTotal: f64(5000), SwapInPerSecond: f64(0.5), SwapInWindowSeconds: 60}}
}

func f64(v float64) *float64 { return &v }

func ip64(n int) *int { return &n }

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
	if n != 14 {
		t.Errorf("got %d Supabase findings, want 14 (SB-D3 applies to the Free plan only)", n)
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
		{"disk 85% warns", sbCase{project: func(p *supabase.Project) { p.Disk.UsedBytes = p.Disk.SizeBytes * 85 / 100 }}, "SB-D1", Warn},
		{"disk 92% fails", sbCase{project: func(p *supabase.Project) { p.Disk.UsedBytes = p.Disk.SizeBytes * 92 / 100 }}, "SB-D1", Fail},
		{"read-only fails whatever the disk says", sbCase{project: func(p *supabase.Project) { p.ReadOnly = &yes }}, "SB-D1", Fail},
		{"disk unread", sbCase{project: func(p *supabase.Project) { p.Disk = nil }}, "SB-D1", NotChecked},
		{"disk unread with the CLI", sbCase{source: "cli", project: func(p *supabase.Project) { p.Disk, p.Compute = nil, nil }}, "SB-D1", NotChecked},
		{"autoscale near the default 200 GB", sbCase{project: func(p *supabase.Project) { p.Disk.SizeBytes = 165_000_000_000 }}, "SB-D2", Warn},
		{"autoscale near the project's maximum", sbCase{project: func(p *supabase.Project) { p.Disk.AutoscaleMaxGB = ip64(8) }}, "SB-D2", Fail},
		{"autoscale with room", sbCase{}, "SB-D2", Pass},
		{"Free plan has no autoscale", sbCase{project: func(p *supabase.Project) { nano := "ci_nano"; p.Compute = &nano }}, "SB-D2", ""},
		{"paid plans have no quota item", sbCase{}, "SB-D3", ""},
		{"Free plan under quota", sbCase{project: func(p *supabase.Project) { nano := "ci_nano"; p.Compute = &nano }}, "SB-D3", Pass},
		{"Free plan at 460 MB fails", sbCase{project: func(p *supabase.Project) {
			nano, b := "ci_nano", float64(460<<20)
			p.Compute, p.DatabaseBytes = &nano, &b
		}}, "SB-D3", Fail},
		{"Free plan, size unread", sbCase{project: func(p *supabase.Project) { nano := "ci_nano"; p.Compute, p.DatabaseBytes = &nano, nil }}, "SB-D3", NotChecked},
		{"compute unread", sbCase{project: func(p *supabase.Project) { p.Compute = nil }}, "SB-D3", NotChecked},
		{"no replication slots", sbCase{}, "SB-D4", Pass},
		{"a slot 2 GB behind", sbCase{project: func(p *supabase.Project) { p.Metrics.SlotLagBytes = f64(2 << 30) }}, "SB-D4", Warn},
		{"a slot keeping up", sbCase{project: func(p *supabase.Project) { p.Metrics.SlotLagBytes = f64(1 << 20) }}, "SB-D4", Pass},
		{"metrics unread", sbCase{project: func(p *supabase.Project) { p.Metrics = nil }}, "SB-P3", NotChecked},
		{"metrics unread with the CLI", sbCase{source: "cli", project: func(p *supabase.Project) { p.Metrics = nil }}, "SB-D4", NotChecked},
		{"memory full of cache is fine", sbCase{project: func(p *supabase.Project) { p.Metrics.MemAvailableBytes = 10 << 20 }}, "SB-P2", Pass},
		{"swap full but idle is fine", sbCase{project: func(p *supabase.Project) { p.Metrics.SwapFreeBytes = 10 << 20 }}, "SB-P2", Pass},
		{"committed past the limit but not swapping is fine", sbCase{project: func(p *supabase.Project) { p.Metrics.CommittedBytes = f64(2.2e9) }}, "SB-P2", Pass},
		{"a small instance's light swapping passes", sbCase{project: func(p *supabase.Project) { p.Metrics.SwapInPerSecond = f64(14) }}, "SB-P2", Pass},
		{"swapping in at the threshold warns", sbCase{project: func(p *supabase.Project) { p.Metrics.SwapInPerSecond = f64(50) }}, "SB-P2", Warn},
		{"swapping in hard warns", sbCase{project: func(p *supabase.Project) { p.Metrics.SwapInPerSecond = f64(230) }}, "SB-P2", Warn},
		{"swap activity unmeasured", sbCase{project: func(p *supabase.Project) { p.Metrics.SwapInPerSecond = nil }}, "SB-P2", NotChecked},
		{"swap activity declined", sbCase{project: func(p *supabase.Project) { p.Metrics.SwapInPerSecond = f64(230) },
			values: func(v *Values) {
				v.Declines = []CentralDecline{{ID: "SB-P2", Target: "alpha", Reason: "upsize scheduled"}}
			}}, "SB-P2", Declined},
		{"connections 85% warns", sbCase{project: func(p *supabase.Project) { p.Metrics.Backends = 51 }}, "SB-P3", Warn},
		{"connection limit unread", sbCase{project: func(p *supabase.Project) { p.Metrics.MaxConnections = 0 }}, "SB-P3", NotChecked},
		{"a transaction open 2 hours", sbCase{project: func(p *supabase.Project) { p.Metrics.LongestXactSeconds = 7200 }}, "SB-P4", Warn},
		{"long transaction declined", sbCase{project: func(p *supabase.Project) { p.Metrics.LongestXactSeconds = 7200 },
			values: func(v *Values) {
				v.Declines = []CentralDecline{{ID: "SB-P4", Target: "alpha", Reason: "a nightly export runs in one transaction"}}
			}}, "SB-P4", Declined},
		{"paused skips metrics items", sbCase{project: func(p *supabase.Project) { p.Status = "INACTIVE" }}, "SB-P3", NotChecked},
		{"disk declined", sbCase{project: func(p *supabase.Project) { p.Disk.UsedBytes = p.Disk.SizeBytes * 95 / 100 },
			values: func(v *Values) {
				v.Declines = []CentralDecline{{ID: "SB-D1", Target: "alpha", Reason: "growing it this week"}}
			}}, "SB-D1", Declined},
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

func TestSupabaseDiskMeasurementsAndBackupAge(t *testing.T) {
	r := sbRun(t, sbCase{})
	got := map[string]float64{}
	for _, m := range r.Measurements {
		got[m.Target()+" "+m.Name] = m.Value
	}
	for _, k := range []string{"disk_used_bytes", "disk_size_bytes", "disk_used_pct", "database_bytes"} {
		if _, ok := got["alpha:supabase alpha-db "+k]; !ok {
			t.Errorf("missing measurement %s: %v", k, got)
		}
	}
	if _, why := status(r, "SB-B1"); !strings.Contains(why, "20 hours ago") {
		t.Errorf("SB-B1's reason should give the backup's age: %q", why)
	}
}

func TestSupabaseMetricsMeasurements(t *testing.T) {
	got := map[string]float64{}
	for _, m := range sbRun(t, sbCase{}).Measurements {
		got[m.Name] = m.Value
	}
	for _, k := range []string{"connections", "max_connections", "memory_used_pct", "swap_used_pct", "wal_size_mb", "commits_total", "blocks_hit_total", "statement_seconds_total"} {
		if _, ok := got[k]; !ok {
			t.Errorf("missing measurement %s", k)
		}
	}
	if _, ok := got["slot_lag_bytes"]; ok {
		t.Error("no slots, so no slot lag measurement")
	}
}
