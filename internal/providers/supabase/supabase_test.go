package supabase

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fake map[string]string // kind or kind/ref -> body; missing is a 404

func (f fake) Name() string { return "api" }

func (f fake) Get(_ context.Context, r Request) (int, []byte, error) {
	key := r.Kind
	if r.Ref != "" {
		key += "/" + r.Ref
	}
	if b, ok := f[key]; ok {
		return 200, []byte(b), nil
	}
	return 404, nil, nil
}

func TestCollect(t *testing.T) {
	src := fake{
		"projects":                         `[{"ref":"aaaaaaaaaaaaaaaaaaaa","name":"beta","region":"us-east-1","status":"ACTIVE_HEALTHY","database":{"version":"15.8.1.044"}},{"id":"bbbbbbbbbbbbbbbbbbbb","name":"alpha","region":"us-west-1","status":"INACTIVE"}]`,
		"backups/aaaaaaaaaaaaaaaaaaaa":     `{"pitr_enabled":false,"backups":[{"status":"COMPLETED","inserted_at":"2026-11-18T03:00:00Z"},{"status":"FAILED","inserted_at":"2026-11-19T03:00:00Z"}]}`,
		"ssl/aaaaaaaaaaaaaaaaaaaa":         `{"currentConfig":{"database":true},"appliedSuccessfully":true}`,
		"network/aaaaaaaaaaaaaaaaaaaa":     `{"config":{"dbAllowedCidrs":["0.0.0.0/0"]}}`,
		"security/aaaaaaaaaaaaaaaaaaaa":    `{"lints":[{"level":"ERROR","title":"RLS Disabled in Public"},{"level":"ERROR","title":"RLS Disabled in Public"},{"level":"WARN","title":"Function Search Path Mutable"},{"level":"INFO","title":"x"}]}`,
		"performance/aaaaaaaaaaaaaaaaaaaa": `{"lints":[]}`,
	}
	f, problems := Collect(context.Background(), src, 2)
	if len(f.Projects) != 2 || f.Projects[0].Name != "alpha" || f.Projects[1].Name != "beta" {
		t.Fatalf("projects: %+v", f.Projects)
	}
	a, b := f.Projects[0], f.Projects[1]
	if a.Ref != "bbbbbbbbbbbbbbbbbbbb" || a.BackupsRead {
		t.Errorf("alpha: ref from id, backups unread: %+v", a)
	}
	if !b.BackupsRead || *b.PITR || b.LastBackup.Format("2006-01-02") != "2026-11-18" {
		t.Errorf("beta backups: %+v", b)
	}
	if !*b.SSLEnforced || !*b.OpenToAll || b.PGVersion != "15.8.1.044" {
		t.Errorf("beta settings: %+v", b)
	}
	if b.Security.Errors != 2 || b.Security.Warns != 1 || b.Security.Infos != 1 || strings.Join(b.Security.Titles, "|") != "error: RLS Disabled in Public (2)|warn: Function Search Path Mutable (1)" {
		t.Errorf("security: %+v", b.Security)
	}
	if b.Performance == nil || b.Performance.Errors != 0 {
		t.Errorf("performance: %+v", b.Performance)
	}
	var sawAlpha bool
	for _, p := range problems {
		if p.Scope == "supabase alpha" && strings.Contains(p.Message, "backups not read") {
			sawAlpha = true
		}
	}
	if !sawAlpha {
		t.Errorf("unread backups should be a problem: %+v", problems)
	}
}

func TestCollectProjectsUnreadable(t *testing.T) {
	f, problems := Collect(context.Background(), fake{}, 1)
	if len(f.Projects) != 0 || len(problems) != 1 {
		t.Errorf("got %+v, %+v", f, problems)
	}
}

func TestCLIStripsNoticeAndNeverRunsAdvisors(t *testing.T) {
	var ran [][]string
	c := &CLI{run: func(_ context.Context, args []string) ([]byte, error) {
		ran = append(ran, args)
		return []byte("A new version of Supabase CLI is available\n[{\"id\":\"x\"}]"), nil
	}}
	st, body, err := c.Get(context.Background(), Request{Kind: "projects"})
	if err != nil || st != 200 || string(body) != `[{"id":"x"}]` {
		t.Errorf("projects: %d %q %v", st, body, err)
	}
	if st, _, _ := c.Get(context.Background(), Request{Kind: "security", Ref: "r"}); st != 404 {
		t.Errorf("advisors via the CLI should be a 404, got %d", st)
	}
	if len(ran) != 1 {
		t.Errorf("the CLI ran %d times, want once: %v", len(ran), ran)
	}
	c.run = func(context.Context, []string) ([]byte, error) { return []byte("not logged in"), errors.New("exit 1") }
	if _, _, err := c.Get(context.Background(), Request{Kind: "backups", Ref: "r"}); err == nil {
		t.Error("output without JSON should be an error")
	}
	f, problems := Collect(context.Background(), &CLI{run: func(context.Context, []string) ([]byte, error) { return []byte("[]"), nil }}, 1)
	if f.Source != "cli" || len(problems) != 1 || !strings.Contains(problems[0].Message, "advisors not read") {
		t.Errorf("CLI source should say advisors aren't read: %+v %+v", f, problems)
	}
}

func TestAPIUsesGETAndBearer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer t0k" || r.URL.Path != "/v1/projects/abc/advisors/security" {
			w.WriteHeader(400)
			return
		}
		w.Write([]byte(`{"lints":[]}`))
	}))
	defer srv.Close()
	a := &API{Token: "t0k", Base: srv.URL + "/"}
	if st, body, err := a.Get(context.Background(), Request{Kind: "security", Ref: "abc"}); err != nil || st != 200 || string(body) != `{"lints":[]}` {
		t.Errorf("got %d %q %v", st, body, err)
	}
}

func TestTokenFile(t *testing.T) {
	t.Setenv("SUPABASE_ACCESS_TOKEN", "")
	dir := t.TempDir()
	if tok, err := Token(filepath.Join(dir, "missing")); tok != "" || err != nil {
		t.Errorf("missing file: %q %v", tok, err)
	}
	p := filepath.Join(dir, "token")
	os.WriteFile(p, []byte("sbp_x\n"), 0o644)
	if _, err := Token(p); err == nil {
		t.Error("a world-readable token file should be refused")
	}
	os.Chmod(p, 0o600)
	if tok, err := Token(p); tok != "sbp_x" || err != nil {
		t.Errorf("token file: %q %v", tok, err)
	}
	t.Setenv("SUPABASE_ACCESS_TOKEN", "from-env")
	if tok, _ := Token(p); tok != "from-env" {
		t.Errorf("the environment wins: %q", tok)
	}
}

func TestAPIRetriesOnceWhenLimited(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.Header().Set("X-RateLimit-Reset", "0")
			http.Error(w, `{"message":"ThrottlerException: Too Many Requests"}`, http.StatusTooManyRequests)
			return
		}
		w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	st, _, err := (&API{Token: "t", Base: srv.URL + "/"}).Get(context.Background(), Request{Kind: "projects"})
	if err != nil || st != 200 || calls != 2 {
		t.Errorf("%d calls, status %d, %v; want one retry", calls, st, err)
	}
}

func TestReadInfra(t *testing.T) {
	ref := "aaaaaaaaaaaaaaaaaaaa"
	src := fake{
		"projects":         `[{"ref":"` + ref + `","name":"beta","status":"ACTIVE_HEALTHY"}]`,
		"disk/" + ref:      `{"timestamp":"2026-11-19T05:11:43Z","metrics":{"fs_size_bytes":8000,"fs_used_bytes":2000,"fs_avail_bytes":6000}}`,
		"autoscale/" + ref: `{"growth_percent":null,"min_increment_gb":null,"max_size_gb":null}`,
		"readonly/" + ref:  `{"enabled":false,"override_enabled":false}`,
		"addons/" + ref:    `{"selected_addons":[{"type":"compute_instance","variant":{"id":"ci_micro","name":"Micro"}}],"available_addons":[]}`,
		"metrics/" + ref: "# HELP pg_database_size_bytes Disk space used by the database\n" +
			"# TYPE pg_database_size_bytes gauge\n" +
			`pg_database_size_bytes{datname="template1",service_type="db"} 7.5e+06` + "\n" +
			`pg_database_size_bytes{datname="postgres",service_type="db"} 1.2e+08` + "\n" +
			`pg_up{service_type="db"} 1` + "\n",
	}
	f, _ := Collect(context.Background(), src, 1)
	p := f.Projects[0]
	if p.Disk == nil || p.Disk.SizeBytes != 8000 || p.Disk.UsedBytes != 2000 || p.Disk.AutoscaleMaxGB != nil {
		t.Errorf("disk: %+v", p.Disk)
	}
	if p.ReadOnly == nil || *p.ReadOnly || p.Compute == nil || *p.Compute != "ci_micro" {
		t.Errorf("read-only %v, compute %v", p.ReadOnly, p.Compute)
	}
	if p.DatabaseBytes == nil || *p.DatabaseBytes != 1.2e8 {
		t.Errorf("database size %v; want the postgres database's, not template1's", p.DatabaseBytes)
	}

	cli, _ := Collect(context.Background(), &CLI{run: func(context.Context, []string) ([]byte, error) {
		return []byte(`[{"ref":"` + ref + `","name":"beta"}]`), nil
	}}, 1)
	if q := cli.Projects[0]; q.Disk != nil || q.Compute != nil || q.DatabaseBytes != nil {
		t.Errorf("the CLI can't read disk, compute or metrics: %+v", q)
	}
}

func TestParseMetrics(t *testing.T) {
	in := []byte("# comment\nfoo 1\nbar{a=\"x\",b=\"y z\"} 2.5 1700000000\nbar{a=\"w\"} notanumber\nbar 3\n")
	got := parseMetrics(in, "bar")
	if len(got) != 2 || got[0].Labels["b"] != "y z" || got[0].Value != 2.5 || got[1].Value != 3 {
		t.Errorf("parse: %+v", got)
	}
}

func TestReadMetrics(t *testing.T) {
	ref := "aaaaaaaaaaaaaaaaaaaa"
	in := []byte(`node_memory_MemTotal_bytes{supabase_identifier="` + ref + `",service_type="db"} 9.7e+08
node_memory_MemTotal_bytes{supabase_identifier="` + ref + `-rr-1",service_type="db"} 4.0e+09
max_connections_connection_count{supabase_identifier="` + ref + `"} 60
pg_stat_database_num_backends{supabase_identifier="` + ref + `"} 6
replication_slots_max_lag_bytes{supabase_identifier="` + ref + `"} NaN
pg_stat_database_deadlocks_total{supabase_identifier="` + ref + `"} 2
node_memory_Committed_AS_bytes{supabase_identifier="` + ref + `"} 5.1e+09
node_memory_CommitLimit_bytes{supabase_identifier="` + ref + `"} 5.2e+09
node_memory_CommitLimit_bytes{supabase_identifier="` + ref + `-rr-1"} 9e+09
`)
	p := Project{Ref: ref}
	readMetrics(in, &p)
	m := p.Metrics
	if m == nil || m.MemTotalBytes != 9.7e8 || m.MaxConnections != 60 || m.Backends != 6 || m.DeadlocksTotal != 2 || m.SlotLagBytes != nil {
		t.Errorf("metrics: %+v (the replica's memory must not win; NaN slot lag means no slots)", m)
	}
	if m.CommittedBytes == nil || *m.CommittedBytes != 5.1e9 || m.CommitLimitBytes == nil || *m.CommitLimitBytes != 5.2e9 {
		t.Errorf("commitment: %v of %v; want the project's own, not the replica's", m.CommittedBytes, m.CommitLimitBytes)
	}
	if m.SwapInPagesTotal != nil {
		t.Error("a series the scrape didn't carry stays nil, never zero")
	}
	q := Project{Ref: ref}
	readMetrics([]byte("pg_up 1\n"), &q)
	if q.Metrics != nil {
		t.Error("a scrape without the kept series leaves Metrics nil")
	}
}

// scrapes answers the metrics request with each body in turn.
type scrapes struct {
	fake
	bodies []string
	n      int
}

func (s *scrapes) Get(ctx context.Context, r Request) (int, []byte, error) {
	if r.Kind != "metrics" {
		return s.fake.Get(ctx, r)
	}
	if s.n >= len(s.bodies) {
		return 500, nil, errors.New("no more scrapes")
	}
	s.n++
	return 200, []byte(s.bodies[s.n-1]), nil
}

func TestSwapRate(t *testing.T) {
	was := SwapWindow
	SwapWindow = 50 * time.Millisecond
	defer func() { SwapWindow = was }()
	ref := "aaaaaaaaaaaaaaaaaaaa"
	scrape := func(pages string) string {
		return `node_memory_MemTotal_bytes{supabase_identifier="` + ref + `"} 4.3e+08
node_vmstat_pswpin{supabase_identifier="` + ref + `"} ` + pages + `
node_vmstat_pswpin{supabase_identifier="` + ref + `-rr-1"} 9e+09
`
	}
	projects := fake{"projects": `[{"ref":"` + ref + `","name":"beta","status":"ACTIVE_HEALTHY"}]`}
	for _, tc := range []struct {
		name   string
		bodies []string
		want   bool // a rate is measured
	}{
		{"two scrapes give a rate", []string{scrape("1000"), scrape("1010")}, true},
		{"the counter went back (a restart)", []string{scrape("1000"), scrape("10")}, false},
		{"the second scrape failed", []string{scrape("1000")}, false},
	} {
		start := time.Now()
		f, problems := Collect(context.Background(), &scrapes{fake: projects, bodies: tc.bodies}, 1)
		m := f.Projects[0].Metrics
		if m == nil || m.SwapInPagesTotal == nil || *m.SwapInPagesTotal != 1000 {
			t.Fatalf("%s: first scrape: %+v", tc.name, m)
		}
		if (m.SwapInPerSecond != nil) != tc.want {
			t.Errorf("%s: rate %v", tc.name, m.SwapInPerSecond)
		}
		if tc.want {
			if time.Since(start) < SwapWindow {
				t.Errorf("%s: the second scrape came before the window", tc.name)
			}
			if r := *m.SwapInPerSecond; r <= 0 || r > 10/SwapWindow.Seconds() {
				t.Errorf("%s: %v pages a second; want 10 pages over at least the window, the replica's ignored", tc.name, r)
			}
		}
		said := false
		for _, p := range problems {
			said = said || strings.Contains(p.Message, "a second time")
		}
		if failed := strings.Contains(tc.name, "failed"); said != failed {
			t.Errorf("%s: problems %v", tc.name, problems)
		}
	}
	// Without the counter there's nothing to compare, so no second scrape.
	s := &scrapes{fake: projects, bodies: []string{`node_memory_MemTotal_bytes{supabase_identifier="` + ref + `"} 4.3e+08` + "\n"}}
	if f, _ := Collect(context.Background(), s, 1); s.n != 1 || f.Projects[0].Metrics.SwapInPerSecond != nil {
		t.Errorf("%d scrapes; want 1 when the first had no swap counter", s.n)
	}
}
