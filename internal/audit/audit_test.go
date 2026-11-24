package audit

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/railway"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/repo"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/snapshot"
)

var at = time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)

func ip(n int) *int { return &n }

// good is a web service that passes every Railway item that applies to it.
func good() railway.ServiceInstance {
	return railway.ServiceInstance{
		ServiceID: "svc-web", Name: "web", SourceRepo: "example-org/alpha", Builder: "RAILPACK", WatchPatterns: []string{"**", "!docs/**"},
		StartCommand: "node server.js", HealthcheckPath: "/api/health", HealthcheckTimeout: ip(60),
		RestartPolicyType: "ALWAYS", DrainingSeconds: ip(30), CustomDomains: []railway.CustomDomain{{Domain: "alpha.example"}},
		ActiveDeployments: 1, VariableNames: []string{"DATABASE_URL", "NEXT_PUBLIC_SITE_URL"},
		LatestDeployment: &railway.Deployment{Status: "SUCCESS", CreatedAt: at.Add(-24 * time.Hour), Branch: "main", Instances: []string{"RUNNING"}},
		Crashes:          []time.Time{},
		Usage:            &railway.Usage{Days: 30, Samples: 720, CPUPeak: 0.3, CPUP95: 0.1, CPULimit: 32, MemoryPeakGB: 0.5, MemoryP95GB: 0.3, MemoryLimitGB: 32},
		Requests:         &railway.Requests{Since: at.Add(-6 * time.Hour), Sampled: 1000, P95Ms: 40},
	}
}

func fleetOf(svcs ...railway.ServiceInstance) *railway.Fleet {
	return &railway.Fleet{Environment: "production",
		Workspaces: []railway.Workspace{{ID: "ws", Name: "Example", Policy: &railway.WorkspacePolicy{RestrictPublicTCPProxies: true}}},
		Projects:   []railway.Project{{ID: "p", Name: "alpha", WorkspaceID: "ws", Environment: &railway.Environment{Services: svcs}}}}
}

func goodRepo() repo.Repo {
	return repo.Repo{Path: "/src/alpha", Remote: "example-org/alpha",
		RailwayConfig: []repo.ConfigFile{{Path: ".railway/railway.ts", Format: "railway.ts", Variables: "unmanaged"}},
		Stub:          &repo.Stub{File: "AGENTS.md", Ref: "v0.1.0"}}
}

func runOn(f *railway.Fleet, repos []repo.Repo, v Values) *Results {
	return Run(snapshot.Build(f, repos, nil, at), v, nil, at)
}

func find(r *Results, id, service string) (Finding, bool) {
	for _, f := range r.Findings {
		if f.ID == id && f.Service == service {
			return f, true
		}
	}
	return Finding{}, false
}

func TestGoodServicePasses(t *testing.T) {
	r := runOn(fleetOf(good()), []repo.Repo{goodRepo()}, DefaultValues())
	for _, f := range r.Findings {
		if f.Status != Pass && !(f.ID == "RW-T1" && f.Status == Warn) { // no rollback recorded
			t.Errorf("%s %s: %s %s", f.ID, f.Target(), f.Status, f.Reason)
		}
	}
	if r.Failed() {
		t.Error("a passing fleet shouldn't fail")
	}
	if r.Fleet.Required.Met != r.Fleet.Required.Total || r.Fleet.Required.Total == 0 {
		t.Errorf("required score = %s", r.Fleet.Required)
	}
}

func TestRules(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*railway.ServiceInstance)
		id     string
		want   Status
	}{
		{"json config read", func(s *railway.ServiceInstance) { s.ConfigFile = "/railway.json" }, "RW-C2", Fail},
		{"nixpacks", func(s *railway.ServiceInstance) { s.Builder = "NIXPACKS" }, "RW-B1", Fail},
		{"no watch patterns", func(s *railway.ServiceInstance) { s.WatchPatterns = nil }, "RW-B3", Fail},
		{"catch-all patterns", func(s *railway.ServiceInstance) { s.WatchPatterns = []string{"**"} }, "RW-B3", Fail},
		{"specific paths skip docs", func(s *railway.ServiceInstance) { s.WatchPatterns = []string{"src/**", "go.mod"} }, "RW-B3", Pass},
		{"leading slash works", func(s *railway.ServiceInstance) { s.WatchPatterns = []string{"**", "!/docs/**"} }, "RW-B2", Pass},
		{"slash-star-star matches nothing", func(s *railway.ServiceInstance) { s.WatchPatterns = []string{"/**", "!/docs/**"} }, "RW-B2", Fail},
		{"allow-list misses the Dockerfile", func(s *railway.ServiceInstance) {
			s.Builder, s.DockerfilePath, s.WatchPatterns = "DOCKERFILE", "Dockerfile.worker", []string{"src/**", "package.json"}
		}, "RW-B3", Fail},
		{"allow-list covers the Dockerfile", func(s *railway.ServiceInstance) {
			s.Builder, s.DockerfilePath, s.WatchPatterns = "DOCKERFILE", "Dockerfile.worker", []string{"src/**", "Dockerfile.worker"}
		}, "RW-B3", Pass},
		{"root directory joins the Dockerfile path", func(s *railway.ServiceInstance) {
			s.Builder, s.RootDirectory, s.WatchPatterns = "DOCKERFILE", "/site", []string{"site/**"}
		}, "RW-B3", Pass},
		{"uploaded service", func(s *railway.ServiceInstance) { s.SourceRepo = "" }, "RW-G3", Fail},
		{"hard-coded port", func(s *railway.ServiceInstance) { s.StartCommand = "node node_modules/.bin/next start -p 18000" }, "RW-R6", Fail},
		{"port from env", func(s *railway.ServiceInstance) { s.StartCommand = "node server.js" }, "RW-R6", Pass},
		{"variables changed after the deploy", func(s *railway.ServiceInstance) { u := at; s.VariablesUpdatedAt = &u }, "RW-L6", Fail},
		{"variables changed before the deploy", func(s *railway.ServiceInstance) { u := at.Add(-48 * time.Hour); s.VariablesUpdatedAt = &u }, "RW-L6", Pass},
		{"feature branch", func(s *railway.ServiceInstance) { s.LatestDeployment.Branch = "feature/x" }, "RW-G1", Fail},
		{"npm start", func(s *railway.ServiceInstance) { s.StartCommand = "npm run start" }, "RW-R1", Fail},
		{"shell start", func(s *railway.ServiceInstance) { s.StartCommand = "sh start.sh" }, "RW-R1", Warn},
		{"dockerfile start", func(s *railway.ServiceInstance) { s.StartCommand, s.Builder = "", "DOCKERFILE" }, "RW-R1", NotChecked},
		{"three retries", func(s *railway.ServiceInstance) { s.RestartPolicyType, s.RestartPolicyMaxRetries = "ON_FAILURE", 3 }, "RW-R3", Fail},
		{"ten retries", func(s *railway.ServiceInstance) { s.RestartPolicyType, s.RestartPolicyMaxRetries = "ON_FAILURE", 10 }, "RW-R3", Pass},
		{"never on web", func(s *railway.ServiceInstance) { s.RestartPolicyType = "NEVER" }, "RW-R3", Fail},
		{"no draining", func(s *railway.ServiceInstance) { s.DrainingSeconds = nil }, "RW-R4", Fail},
		{"no health check", func(s *railway.ServiceInstance) { s.HealthcheckPath = "" }, "RW-H1", Fail},
		{"homepage health check", func(s *railway.ServiceInstance) { s.HealthcheckPath = "/" }, "RW-H1", Warn},
		{"long timeout", func(s *railway.ServiceInstance) { s.HealthcheckTimeout = ip(300) }, "RW-H3", Fail},
		{"unset timeout", func(s *railway.ServiceInstance) { s.HealthcheckTimeout = nil }, "RW-H3", Fail},
		{"railway domain beside custom", func(s *railway.ServiceInstance) { s.ServiceDomains = []string{"a.up.railway.app"} }, "RW-E1", Fail},
		{"failed deploy", func(s *railway.ServiceInstance) { s.LatestDeployment.Status = "FAILED" }, "RW-L1", Fail},
		{"waiting for approval", func(s *railway.ServiceInstance) { s.LatestDeployment.Status = "NEEDS_APPROVAL" }, "RW-L2", Fail},
		{"stuck building", func(s *railway.ServiceInstance) { s.LatestDeployment.Status = "BUILDING" }, "RW-L3", Fail},
		{"nothing serving", func(s *railway.ServiceInstance) { s.ActiveDeployments = 0 }, "RW-L4", Fail},
		{"stale", func(s *railway.ServiceInstance) { s.LatestDeployment.CreatedAt = at.Add(-400 * 24 * time.Hour) }, "RW-L5", Fail},
		{"no deployment", func(s *railway.ServiceInstance) { s.LatestDeployment = nil }, "RW-L1", NotChecked},
		{"secret in client build", func(s *railway.ServiceInstance) {
			s.VariableNames = append(s.VariableNames, "NEXT_PUBLIC_SUPABASE_SERVICE_ROLE_KEY")
		}, "X-6", Fail},
	}
	for _, c := range cases {
		s := good()
		d := *s.LatestDeployment
		s.LatestDeployment = &d
		c.mutate(&s)
		r := runOn(fleetOf(s), []repo.Repo{goodRepo()}, DefaultValues())
		f, ok := find(r, c.id, "web")
		if !ok || f.Status != c.want {
			t.Errorf("%s: %s = %v (%s), want %s", c.name, c.id, f.Status, f.Reason, c.want)
		}
		if (f.Status == Fail || f.Status == Warn) && f.Fix == "" {
			t.Errorf("%s: a failing finding should carry its fix", c.name)
		}
	}
}

func TestKinds(t *testing.T) {
	db := railway.ServiceInstance{Name: "db", SourceImage: "postgres:17", RestartPolicyType: "ALWAYS",
		TCPProxies:       []railway.TCPProxy{{Domain: "proxy.example", ProxyPort: 1, ApplicationPort: 5432}},
		LatestDeployment: &railway.Deployment{Status: "SUCCESS", CreatedAt: at}}
	cron := railway.ServiceInstance{Name: "job", SourceRepo: "example-org/alpha", CronSchedule: "0 3 * * *", RestartPolicyType: "NEVER",
		ServiceDomains: []string{"job.up.railway.app"}, Builder: "RAILPACK", LatestDeployment: &railway.Deployment{Status: "SUCCESS", CreatedAt: at, Branch: "main"}}
	r := runOn(fleetOf(db, cron), nil, DefaultValues())
	checks := []struct {
		id, svc string
		want    Status
	}{
		{"RW-V1", "db", Fail}, {"RW-I1", "db", Warn}, {"RW-R3", "job", Pass}, {"RW-E2", "job", Fail}, {"RW-C1", "job", NotChecked},
	}
	for _, c := range checks {
		if f, ok := find(r, c.id, c.svc); !ok || f.Status != c.want {
			t.Errorf("%s %s = %v (%s), want %s", c.id, c.svc, f.Status, f.Reason, c.want)
		}
	}
	for _, id := range []string{"RW-H1", "RW-L4", "RW-R1", "RW-C2"} {
		if _, ok := find(r, id, "db"); ok {
			t.Errorf("%s shouldn't apply to a database", id)
		}
	}
}

func TestImagePin(t *testing.T) {
	cases := map[string]Status{
		"redis:8": Warn, "alpine:3.20": Warn, "alpine:latest": Fail, "alpine": Fail, "postgres:17.6.1": Pass,
		"ghcr.io/example/function-bun:1.4.4": Pass, "ghcr.io/x/y@sha256:abc": Pass, "registry:5000/x/y": Fail, "nginx:stable": Warn,
	}
	for img, want := range cases {
		if got, why := imagePin(img); got != want {
			t.Errorf("imagePin(%q) = %s (%s), want %s", img, got, why, want)
		}
	}
}

func TestVolumesWorkspaceProjects(t *testing.T) {
	f := fleetOf(good())
	f.Projects[0].Environment.Volumes = []railway.Volume{
		{ServiceID: "", MountPath: "/data", BackupSchedules: []railway.BackupSchedule{}},
		{MountPath: "/kept", BackupSchedules: []railway.BackupSchedule{{Kind: "DAILY", Cron: "0 3 * * *"}}},
		{MountPath: "/unknown"},
	}
	f.Workspaces[0].Policy = nil
	f.Workspaces = append(f.Workspaces, railway.Workspace{ID: "ws2", Name: "Other", Policy: &railway.WorkspacePolicy{}})
	f.Projects = append(f.Projects, railway.Project{ID: "p2", Name: "alpha", WorkspaceID: "ws2", Environment: &railway.Environment{}})
	r := runOn(f, nil, DefaultValues())
	// Two workspaces both have a project named alpha, so findings carry the workspace.
	want := map[string]Status{"RW-V2 · alpha (Example):/data": Fail, "RW-V2 · alpha (Example):/kept": Pass, "RW-V2 · alpha (Example):/unknown": NotChecked,
		"RW-F1 · alpha (Other)":     Fail,
		"RW-E3 · workspace Example": NotChecked, "RW-E3 · workspace Other": Fail}
	got := map[string]Status{}
	for _, f := range r.Findings {
		got[f.Key()] = f.Status
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s = %q, want %s", k, got[k], w)
		}
	}
	dup, empty := 0, 0
	for _, f := range r.Findings {
		if f.ID == "RW-F2" && f.Status == Fail {
			dup++
		}
		if f.ID == "RW-F1" && f.Status == Fail {
			empty++
		}
	}
	if dup != 2 || empty != 1 {
		t.Errorf("duplicate-name failures %d (want 2), empty-project failures %d (want 1)", dup, empty)
	}
}

func TestRepoItems(t *testing.T) {
	cases := []struct {
		name string
		r    repo.Repo
		id   string
		want Status
	}{
		{"json only", repo.Repo{Path: "/src/alpha", Remote: "example-org/alpha", RailwayConfig: []repo.ConfigFile{{Path: "railway.json", Format: "railway.json"}}}, "RW-C1", Fail},
		{"no config", repo.Repo{Path: "/src/alpha", Remote: "example-org/alpha"}, "RW-C1", Fail},
		{"managed variables", repo.Repo{Path: "/src/alpha", Remote: "example-org/alpha", RailwayConfig: []repo.ConfigFile{{Path: ".railway/railway.ts", Format: "railway.ts", Variables: "managed"}}}, "RW-C3", Fail},
		{"unstated variables", repo.Repo{Path: "/src/alpha", Remote: "example-org/alpha", RailwayConfig: []repo.ConfigFile{{Path: ".railway/railway.ts", Format: "railway.ts"}}}, "RW-C3", Warn},
		{"no stub", repo.Repo{Path: "/src/alpha", Remote: "example-org/alpha"}, "RW-F3", Fail},
		{"stub on main", repo.Repo{Path: "/src/alpha", Remote: "example-org/alpha", Stub: &repo.Stub{File: "CLAUDE.md", Ref: "main"}}, "RW-F3", Warn},
	}
	for _, c := range cases {
		r := runOn(fleetOf(good()), []repo.Repo{c.r}, DefaultValues())
		var got Finding
		for _, f := range r.Findings {
			if f.ID == c.id {
				got = f
			}
		}
		if got.Status != c.want {
			t.Errorf("%s: %s = %q (%s), want %s", c.name, c.id, got.Status, got.Reason, c.want)
		}
	}
}

func TestDeclines(t *testing.T) {
	s := good()
	s.HealthcheckPath = ""
	s.RestartPolicyType, s.RestartPolicyMaxRetries = "ON_FAILURE", 3
	s.DrainingSeconds = nil
	rp := goodRepo()
	rp.Stub.Declines = []repo.Decline{{ID: "RW-H1", Service: "web", Reason: "no HTTP server"}, {ID: "RW-R3", Service: "other", Reason: "not this service"}}
	v := DefaultValues()
	v.Declines = []CentralDecline{
		{ID: "RW-R4", Target: "alpha/web", Reason: "short requests only"},
		{ID: "RW-R3", Target: "alpha", Reason: "lapsed", Until: "2026-01-01"},
	}
	r := runOn(fleetOf(s), []repo.Repo{rp}, v)
	want := map[string]Status{"RW-H1": Declined, "RW-R4": Declined, "RW-R3": Fail}
	for id, w := range want {
		f, _ := find(r, id, "web")
		if f.Status != w {
			t.Errorf("%s = %s (%s), want %s", id, f.Status, f.Reason, w)
		}
	}
	if f, _ := find(r, "RW-H1", "web"); !strings.Contains(f.Reason, "AGENTS.md") || f.Fix != "" {
		t.Errorf("a decline should say where it's written and carry no fix: %+v", f)
	}
	if !r.Failed() {
		t.Error("RW-R3 still fails, so the run should fail")
	}
}

func TestNextLevelAndRecorded(t *testing.T) {
	v := DefaultValues()
	v.Critical = []string{"alpha/web"}
	rec := Recorded{"alpha/web": {"RW-T1": {Date: "2026-10-01"}}}
	r := Run(snapshot.Build(fleetOf(good()), nil, nil, at), v, rec, at)
	if f, _ := find(r, "RW-N1", "web"); f.Status != Warn {
		t.Errorf("RW-N1 = %s; a next-level item warns, never fails", f.Status)
	}
	if f, _ := find(r, "RW-T1", "web"); f.Status != Pass {
		t.Errorf("RW-T1 = %s (%s)", f.Status, f.Reason)
	}
	if r.Failed() {
		t.Error("next-level items must not fail the run")
	}
}

func TestLoadValuesRejectsUnknownFields(t *testing.T) {
	p := t.TempDir() + "/v.json"
	writeFile(t, p, `{"healthPaths":["/api/health"],"drainingMinimum":30}`)
	if _, err := LoadValues(p); err == nil {
		t.Error("a misspelled field should be an error, not silently ignored")
	}
	writeFile(t, p, `{"healthPaths":["/api/health"],"declines":[{"id":"RW-N1","target":"alpha"}]}`)
	if _, err := LoadValues(p); err == nil {
		t.Error("a decline without a reason should be an error")
	}
	writeFile(t, p, `{"healthPaths":["/api/health","/healthz"],"healthTimeoutMax":60}`)
	v, err := LoadValues(p)
	if err != nil || v.HealthTimeoutMax != 60 || v.DrainingMin != 30 || len(v.HealthPaths) != 2 {
		t.Errorf("values = %+v, err %v; unset fields keep their defaults", v, err)
	}
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestWorkerDrainingAndApproval(t *testing.T) {
	w := railway.ServiceInstance{ServiceID: "svc-w", Name: "worker", SourceRepo: "example-org/alpha", Builder: "RAILPACK",
		WatchPatterns: []string{"src/**"}, RestartPolicyType: "ALWAYS",
		LatestDeployment: &railway.Deployment{Status: "NEEDS_APPROVAL", CreatedAt: at.Add(-3 * time.Hour), Branch: "main",
			ApprovalReason: "EXTERNAL_CONTRIBUTOR", CommitAuthor: "outsider"}}
	r := runOn(fleetOf(w), nil, DefaultValues())
	if f, _ := find(r, "RW-R4", "worker"); f.Status != Fail || !strings.Contains(f.Reason, "work in progress") {
		t.Errorf("a worker without draining should fail RW-R4: %+v", f)
	}
	if f, _ := find(r, "RW-L2", "worker"); f.Status != Fail || !strings.Contains(f.Reason, "outsider isn't a member") {
		t.Errorf("RW-L2 should say why it's waiting: %+v", f)
	}
}

func TestRepoBuildItems(t *testing.T) {
	cases := []struct {
		name string
		r    repo.Repo
		id   string
		want Status
	}{
		{"versions disagree", repo.Repo{NodeVersions: []repo.VersionPin{{File: ".nvmrc", Value: "22"}, {File: "package.json engines.node", Value: ">=26"}}}, "RW-B4", Fail},
		{"major only", repo.Repo{NodeVersions: []repo.VersionPin{{File: "package.json engines.node", Value: "26.x"}}}, "RW-B4", Warn},
		{"one precise version", repo.Repo{NodeVersions: []repo.VersionPin{{File: ".nvmrc", Value: "26.12.1"}, {File: "Dockerfile FROM", Value: "26.12-bookworm-slim"}}}, "RW-B4", Pass},
		{"docs without an ignore file", repo.Repo{DocsOrData: []string{"docs/"}}, "RW-B5", Fail},
		{"docs with an ignore file", repo.Repo{DocsOrData: []string{"docs/"}, BuildIgnore: ".dockerignore"}, "RW-B5", Pass},
		{"latest base image", repo.Repo{BaseImages: []repo.VersionPin{{File: "Dockerfile", Value: "node:latest"}}}, "RW-I2", Fail},
		{"major-only base image", repo.Repo{BaseImages: []repo.VersionPin{{File: "Dockerfile", Value: "node:26-slim"}}}, "RW-I2", Warn},
		{"pinned base image", repo.Repo{BaseImages: []repo.VersionPin{{File: "Dockerfile", Value: "node:26.12.1-bookworm-slim"}}}, "RW-I2", Pass},
	}
	for _, c := range cases {
		c.r.Path, c.r.Remote = "/src/alpha", "example-org/alpha"
		r := runOn(fleetOf(good()), []repo.Repo{c.r}, DefaultValues())
		var got Finding
		for _, f := range r.Findings {
			if f.ID == c.id {
				got = f
			}
		}
		if got.Status != c.want {
			t.Errorf("%s: %s = %q (%s), want %s", c.name, c.id, got.Status, got.Reason, c.want)
		}
	}
}

func TestResultsJSONStoresItemTextOnce(t *testing.T) {
	s := good()
	s.HealthcheckPath = "/"
	r := runOn(fleetOf(s), nil, DefaultValues())
	r.Measurements = []Measurement{{Project: "alpha", Service: "web", Subject: "/data", Name: "used_pct", Value: 42.5}}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Findings []map[string]any    `json:"findings"`
		Items    map[string]itemText `json:"items"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	for _, f := range raw.Findings {
		for _, k := range []string{"title", "level", "fix"} {
			if _, ok := f[k]; ok {
				t.Fatalf("a saved finding carries %q; item text belongs under items", k)
			}
		}
	}
	if raw.Items["RW-H1"].Title == "" || raw.Items["RW-H1"].Fix == "" {
		t.Errorf("items should hold RW-H1's title and fix: %+v", raw.Items["RW-H1"])
	}
	var back Results
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back.Findings, r.Findings) || !reflect.DeepEqual(back.Measurements, r.Measurements) {
		t.Error("findings or measurements didn't survive a round trip")
	}
	if p := back.Measurements[0].Target(); p != "alpha/web:/data" {
		t.Errorf("measurement target = %q", p)
	}
}

func TestResultsJSONReadsSchema1(t *testing.T) {
	v1 := `{"schema":1,"findings":[{"id":"RW-H1","level":"required","title":"A health check","project":"alpha","status":"fail","reason":"r","fix":"do it"}]}`
	var r Results
	if err := json.Unmarshal([]byte(v1), &r); err != nil {
		t.Fatal(err)
	}
	if f := r.Findings[0]; f.Title != "A health check" || f.Level != Required || f.Fix != "do it" || r.Measurements != nil {
		t.Errorf("schema 1 finding = %+v", f)
	}
}

func TestVolumeHeadroom(t *testing.T) {
	daily := []railway.BackupSchedule{{Kind: "DAILY"}}
	cases := []struct {
		name       string
		used, size float64
		values     func(*Values)
		want       Status
		value      string
	}{
		{"plenty of room", 2442, 5000, nil, Pass, "40 to 50%"},
		{"80% warns", 4100, 5000, nil, Warn, "80 to 90%"},
		{"90% fails", 4600, 5000, nil, Fail, "90 to 100%"},
		{"full", 5000, 5000, nil, Fail, "100% or more"},
		{"size unread", 100, 0, nil, NotChecked, ""},
		{"fleet levels", 3600, 5000, func(v *Values) { v.DiskWarnPercent, v.DiskFailPercent = 60, 70 }, Fail, "70 to 80%"},
		{"declined", 4600, 5000, func(v *Values) {
			v.Declines = []CentralDecline{{ID: "RW-V4", Target: "alpha/web", Reason: "a cache that evicts itself"}}
		}, Declined, "90 to 100%"},
	}
	for _, c := range cases {
		f := fleetOf(good())
		f.Projects[0].Environment.Volumes = []railway.Volume{{ServiceID: "svc-web", MountPath: "/data", UsedMB: c.used, LimitMB: c.size, BackupSchedules: daily}}
		v := DefaultValues()
		if c.values != nil {
			c.values(&v)
		}
		r := runOn(f, nil, v)
		var got Finding
		for _, x := range r.Findings {
			if x.ID == "RW-V4" {
				got = x
			}
		}
		if got.Status != c.want || got.Value != c.value {
			t.Errorf("%s: %s %q (%s), want %s %q", c.name, got.Status, got.Value, got.Reason, c.want, c.value)
		}
		measured := map[string]float64{}
		for _, m := range r.Measurements {
			measured[m.Target()+" "+m.Name] = m.Value
		}
		if c.size > 0 && (measured["alpha/web:/data used_mb"] != c.used || measured["alpha/web:/data limit_mb"] != c.size) {
			t.Errorf("%s: measurements %v", c.name, measured)
		}
		if c.size == 0 && len(measured) != 0 {
			for k := range measured {
				if strings.Contains(k, ":/data") {
					t.Errorf("%s: the volume shouldn't be measured without a size: %v", c.name, measured)
				}
			}
		}
	}
}

func TestLiveHealth(t *testing.T) {
	recent, old := at.Add(-2*24*time.Hour), at.Add(-10*24*time.Hour)
	next := func(d time.Duration) *time.Time { x := at.Add(d); return &x }
	cases := []struct {
		name   string
		mutate func(*railway.ServiceInstance)
		values func(*Values)
		id     string
		want   Status
		value  string
	}{
		{"no crashes", nil, nil, "RW-L7", Pass, ""},
		{"three crashes this week", func(s *railway.ServiceInstance) { s.Crashes = []time.Time{recent, recent, recent} }, nil, "RW-L7", Fail, "crash loop"},
		{"old crashes don't count", func(s *railway.ServiceInstance) { s.Crashes = []time.Time{recent, recent, old, old} }, nil, "RW-L7", Pass, ""},
		{"crashed now", func(s *railway.ServiceInstance) { s.LatestDeployment.Instances = []string{"RUNNING", "CRASHED"} }, nil, "RW-L7", Fail, "crashed now"},
		{"restarting now", func(s *railway.ServiceInstance) { s.LatestDeployment.Instances = []string{"RESTARTING"} }, nil, "RW-L7", Warn, "restarting"},
		{"crashes unread", func(s *railway.ServiceInstance) { s.Crashes = nil }, nil, "RW-L7", NotChecked, ""},
		{"fleet crash count", func(s *railway.ServiceInstance) { s.Crashes = []time.Time{recent} }, func(v *Values) { v.CrashLoopCount = 1 }, "RW-L7", Fail, "crash loop"},
		{"cron scheduled", func(s *railway.ServiceInstance) { s.CronSchedule, s.NextCronRunAt = "0 3 * * *", next(time.Hour) }, nil, "RW-L8", Pass, "scheduled"},
		{"cron overdue", func(s *railway.ServiceInstance) { s.CronSchedule, s.NextCronRunAt = "0 3 * * *", next(-3*time.Hour) }, nil, "RW-L8", Fail, "overdue"},
		{"cron just due", func(s *railway.ServiceInstance) { s.CronSchedule, s.NextCronRunAt = "* * * * *", next(-time.Minute) }, nil, "RW-L8", Pass, "scheduled"},
		{"cron time unread", func(s *railway.ServiceInstance) { s.CronSchedule = "0 3 * * *" }, nil, "RW-L8", NotChecked, ""},
		{"not a cron", nil, nil, "RW-L8", "", ""},
		{"no failed requests", nil, nil, "RW-L9", Pass, "none"},
		{"half a percent", func(s *railway.ServiceInstance) { s.Requests.ServerErrors = 5 }, nil, "RW-L9", Pass, "under 1%"},
		{"two percent warns", func(s *railway.ServiceInstance) { s.Requests.ServerErrors = 20 }, nil, "RW-L9", Warn, "1 to 5%"},
		{"no traffic", func(s *railway.ServiceInstance) { s.Requests = &railway.Requests{} }, nil, "RW-L9", Pass, "no traffic"},
		{"requests unread", func(s *railway.ServiceInstance) { s.Requests = nil }, nil, "RW-L9", NotChecked, ""},
		{"not web", func(s *railway.ServiceInstance) { s.CustomDomains, s.ServiceDomains = nil, nil }, nil, "RW-L9", "", ""},
		{"memory fine", nil, nil, "RW-L10", Pass, "0 to 10%"},
		{"memory near a set limit", func(s *railway.ServiceInstance) { s.Usage.MemoryLimitGB, s.Usage.MemoryPeakGB = 1, 0.9 }, nil, "RW-L10", Warn, "90 to 100%"},
		{"metrics unread", func(s *railway.ServiceInstance) { s.Usage = nil }, nil, "RW-L10", NotChecked, ""},
		{"memory declined", func(s *railway.ServiceInstance) { s.Usage.MemoryLimitGB, s.Usage.MemoryPeakGB = 1, 0.9 },
			func(v *Values) {
				v.Declines = []CentralDecline{{ID: "RW-L10", Target: "alpha/web", Reason: "a cache that fills its memory by design"}}
			}, "RW-L10", Declined, "90 to 100%"},
	}
	for _, c := range cases {
		s := good()
		if c.mutate != nil {
			c.mutate(&s)
		}
		v := DefaultValues()
		if c.values != nil {
			c.values(&v)
		}
		r := runOn(fleetOf(s), nil, v)
		f, ok := find(r, c.id, "web")
		if !ok {
			if c.want != "" {
				t.Errorf("%s: no %s finding", c.name, c.id)
			}
			continue
		}
		if f.Status != c.want || f.Value != c.value {
			t.Errorf("%s: %s = %s %q (%s), want %s %q", c.name, c.id, f.Status, f.Value, f.Reason, c.want, c.value)
		}
	}
}

func TestLiveHealthMeasurements(t *testing.T) {
	s := good()
	f := fleetOf(s)
	f.Projects[0].EstimatedUsage = map[string]float64{"CPU_USAGE": 98.9}
	got := map[string]float64{}
	for _, m := range runOn(f, nil, DefaultValues()).Measurements {
		got[m.Target()+" "+m.Name] = m.Value
	}
	for _, k := range []string{"alpha/web crashes_7d", "alpha/web requests_sampled", "alpha/web server_error_pct", "alpha/web p95_ms",
		"alpha/web memory_peak_gb", "alpha/web cpu_p95_vcpu", "alpha estimated_cpu_usage"} {
		if _, ok := got[k]; !ok {
			t.Errorf("missing measurement %q: %v", k, got)
		}
	}
}

func TestRequestCountsAreMeasured(t *testing.T) {
	snap := snapshot.Build(fleetOf(good()), nil, nil, at)
	snap.Requests = map[string]int{"railway": 255, "supabase": 165}
	got := map[string]float64{}
	for _, m := range Run(snap, DefaultValues(), nil, at).Measurements {
		if m.Target() == "" {
			got[m.Name] = m.Value
		}
	}
	if got["api_requests_railway"] != 255 || got["api_requests_supabase"] != 165 {
		t.Errorf("fleet-level request measurements: %v", got)
	}
}

func TestDrainingVariable(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*railway.ServiceInstance)
		want   Status
		value  string
		reason string
	}{
		{"setting only", nil, Pass, "30", "drains for 30 s"},
		{"variable only warns", func(s *railway.ServiceInstance) {
			s.DrainingSeconds = nil
			s.VariableNames = append(s.VariableNames, drainingVar)
		}, Warn, "variable", "can't read"},
		{"neither fails", func(s *railway.ServiceInstance) { s.DrainingSeconds = nil }, Fail, "unset", "no draining time"},
		{"both: scored by the setting, with a note", func(s *railway.ServiceInstance) {
			s.VariableNames = append(s.VariableNames, drainingVar)
		}, Pass, "30", "two sources"},
		{"both, setting too short", func(s *railway.ServiceInstance) {
			s.DrainingSeconds = ip(10)
			s.VariableNames = append(s.VariableNames, drainingVar)
		}, Fail, "10", "two sources"},
	}
	for _, c := range cases {
		s := good()
		if c.mutate != nil {
			c.mutate(&s)
		}
		f, _ := find(runOn(fleetOf(s), nil, DefaultValues()), "RW-R4", "web")
		if f.Status != c.want || f.Value != c.value || !strings.Contains(f.Reason, c.reason) {
			t.Errorf("%s: %s %q (%s), want %s %q containing %q", c.name, f.Status, f.Value, f.Reason, c.want, c.value, c.reason)
		}
	}
}

func TestOpenAndItemLookup(t *testing.T) {
	for st, want := range map[Status]bool{Fail: true, Warn: true, Pass: false, Declined: false, NotChecked: false} {
		if st.Open() != want {
			t.Errorf("%q.Open() = %v; want %v", st, !want, want)
		}
	}
	first := Items()[0]
	if it, ok := ItemFor(first.ID); !ok || it.Title != first.Title || it.Work == "" {
		t.Errorf("ItemFor(%q) = %+v, %v", first.ID, it, ok)
	}
	if _, ok := ItemFor("ZZ-1"); ok {
		t.Error("ItemFor found an item the checklist doesn't have")
	}
	if ItemIndex(first.ID) != 0 || ItemIndex("ZZ-1") != len(Items()) {
		t.Errorf("ItemIndex: first %d, unknown %d; want 0 and %d", ItemIndex(first.ID), ItemIndex("ZZ-1"), len(Items()))
	}
}

// A project Railway answered only in part: what was read still fails, but a
// pass that could rest on what's missing isn't claimed.
func TestPartialAnswerClaimsNoPass(t *testing.T) {
	s := good()
	s.RestartPolicyType, s.RestartPolicyMaxRetries = "ON_FAILURE", 3 // read, and wrong
	run := func(problems []railway.Problem) *Results {
		return Run(snapshot.Build(fleetOf(s), []repo.Repo{goodRepo()}, problems, at), DefaultValues(), nil, at)
	}
	whole := run(nil)
	part := run([]railway.Problem{{Provider: "railway", Scope: "project alpha", Message: "partial answer: Problem processing request"}})

	if f, _ := find(whole, "X-6", "web"); f.Status != Pass {
		t.Fatalf("X-6 on a whole answer = %s, want pass", f.Status)
	}
	if f, _ := find(part, "X-6", "web"); f.Status != NotChecked || f.Reason != partialAnswer {
		t.Errorf("X-6 on a partial answer = %s (%s), want not checked", f.Status, f.Reason)
	}
	if f, _ := find(part, "RW-R3", "web"); f.Status != Fail {
		t.Errorf("RW-R3 on a partial answer = %s, want fail: what was read still counts", f.Status)
	}
	for _, f := range part.Findings {
		if f.Service == "web" && f.Status == Pass {
			t.Errorf("%s passed on a partial answer: %s", f.ID, f.Reason)
		}
		// The local clone was read in full, so its findings are untouched.
		if f.ID == "RW-F3" && f.Status != Pass {
			t.Errorf("RW-F3 = %s; the repo's stub doesn't depend on Railway's answer", f.Status)
		}
	}
}

// The cutoff message changes tense on the day, and after it reports what
// Railway's docs said, not what a service was seen to do.
func TestConfigCutoffTense(t *testing.T) {
	s := good()
	s.ConfigFile = "/railway.json"
	reason := func(now time.Time) string {
		f, _ := find(Run(snapshot.Build(fleetOf(s), nil, nil, now), DefaultValues(), nil, now), "RW-C2", "web")
		if f.Status != Fail {
			t.Fatalf("RW-C2 = %s, want fail on either side of the cutoff", f.Status)
		}
		return f.Reason
	}
	if got := reason(ConfigCutoff.Add(-time.Second)); !strings.Contains(got, "Railway stops reading it on 2026-12-01") {
		t.Errorf("the day before: %q", got)
	}
	if got := reason(ConfigCutoff); !strings.Contains(got, "Railway's docs say it stopped reading it on 2026-12-01") {
		t.Errorf("on the day: %q", got)
	}
}
