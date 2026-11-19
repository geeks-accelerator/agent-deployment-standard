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
