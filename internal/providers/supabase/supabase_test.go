package supabase

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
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
`)
	p := Project{Ref: ref}
	readMetrics(in, &p)
	m := p.Metrics
	if m == nil || m.MemTotalBytes != 9.7e8 || m.MaxConnections != 60 || m.Backends != 6 || m.DeadlocksTotal != 2 || m.SlotLagBytes != nil {
		t.Errorf("metrics: %+v (the replica's memory must not win; NaN slot lag means no slots)", m)
	}
	q := Project{Ref: ref}
	readMetrics([]byte("pg_up 1\n"), &q)
	if q.Metrics != nil {
		t.Error("a scrape without the kept series leaves Metrics nil")
	}
}

func TestFingerprint(t *testing.T) {
	cases := []struct{ in, want string }{
		{"  plan:\n\tQuery Text: WITH pgrst_source AS (SELECT 1) pgrst_body , LATERAL \"public\".\"search_chunks\"(\"q\" := x)\n\tLimit (cost=1.0)",
			"Data API call to public.search_chunks"},
		{"  plan:\n\tQuery Text: WITH pgrst_source AS (SELECT pgrst_call.pgrst_scalar FROM (SELECT \"public\".\"match_profiles\"() pgrst_scalar) pgrst_call) SELECT 1",
			"Data API call to public.match_profiles"},
		{"  statement: SELECT \"public\".\"f\"(1)", "SELECT \"public\".\"f\"(?)"},
		{"  statement: SELECT * FROM users WHERE email = 'a@example.com' AND id IN (1, 2, 3) /* app=web */",
			"SELECT * FROM users WHERE email = ? AND id IN (?, ...)"},
		{"  execute S_1: UPDATE t SET n = 42.5 WHERE k = $1 AND body = $$secret text$$",
			"UPDATE t SET n = ? WHERE k = $? AND body = ?"},
		{"  statement: select E'it''s' as x", "select ? as x"},
	}
	for _, c := range cases {
		if got := fingerprint(c.in); got != c.want {
			t.Errorf("fingerprint(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
	if got := fingerprint("statement: " + strings.Repeat("x", 400)); len(got) != 303 {
		t.Errorf("long statements are cut to 300 characters: %d", len(got))
	}
}

func TestSlowStatements(t *testing.T) {
	var msgs []string
	for i := 0; i < 12; i++ {
		msgs = append(msgs, fmt.Sprintf("duration: %d.5 ms  statement: SELECT * FROM t%d WHERE id = 77777", 100+i, i))
	}
	msgs = append(msgs, "duration: 5000 ms  statement: SELECT * FROM t0 WHERE id = 88888", "no duration here")
	got := slowStatements(msgs)
	if len(got) != 10 {
		t.Fatalf("keeps the 10 slowest in total: %d", len(got))
	}
	if top := got[0]; top.Fingerprint != "SELECT * FROM t0 WHERE id = ?" || top.Count != 2 || top.MaxMs != 5000 || top.TotalMs != 5100.5 {
		t.Errorf("top: %+v; the two t0 lines group, and identifiers keep their digits", top)
	}
	for _, s := range got {
		if strings.Contains(s.Fingerprint, "77777") || strings.Contains(s.Fingerprint, "88888") {
			t.Errorf("a literal survived: %q", s.Fingerprint)
		}
	}
	if s := slowStatements(nil); s == nil || len(s) != 0 {
		t.Error("no lines read means an empty list, not nil")
	}
	q := slowLogQuery(time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC))
	if !strings.Contains(q, "iso_timestamp_start=2026-11-18T12%3A00%3A00Z") || !strings.Contains(q, "source+%3D+%27postgres_logs%27") {
		t.Errorf("query: %s", q)
	}
}

func TestAPISlowLogRequest(t *testing.T) {
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/projects/abc/analytics/endpoints/logs" {
			w.WriteHeader(400)
			return
		}
		got = r.URL.Query()
		w.Write([]byte(`{"result":[]}`))
	}))
	defer srv.Close()
	st, _, err := (&API{Token: "t", Base: srv.URL + "/"}).Get(context.Background(), Request{Kind: "slowlog", Ref: "abc"})
	if err != nil || st != 200 {
		t.Fatalf("status %d, %v", st, err)
	}
	if !strings.Contains(got.Get("sql"), "like '%duration:%'") || got.Get("iso_timestamp_end") == "" {
		t.Errorf("the SQL must arrive intact: %v", got)
	}
}
