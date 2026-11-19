package github

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/railway"
)

func TestParseIncluded(t *testing.T) {
	out := "HTTP/2.0 200 OK\r\nContent-Type: application/json\r\nLink: <https://api.github.com/repositories/1/dependabot/alerts?page=2>; rel=\"next\", <https://api.github.com/x?page=9>; rel=\"last\"\r\n\r\n[{\"a\":1}]"
	r, err := parseIncluded([]byte(out))
	if err != nil || r.Status != 200 || string(r.Body) != `[{"a":1}]` || r.Next != "repositories/1/dependabot/alerts?page=2" {
		t.Fatalf("r = %+v, err %v", r, err)
	}
	r, err = parseIncluded([]byte("HTTP/2.0 204 No Content\r\nX: y\r\n\r\n"))
	if err != nil || r.Status != 204 || len(r.Body) != 0 {
		t.Errorf("204: %+v %v", r, err)
	}
}

func TestCLIStillParses4xx(t *testing.T) {
	c := &CLI{run: func(_ context.Context, args []string) ([]byte, []byte, error) {
		if args[1] != "--method" || args[2] != "GET" {
			t.Errorf("not a GET: %v", args)
		}
		return []byte("HTTP/2.0 404 Not Found\r\n\r\n{\"message\":\"Not Found\"}"), []byte("gh: Not Found (HTTP 404)"), errors.New("exit status 1")
	}}
	r, err := c.Get(context.Background(), "repos/x/y/vulnerability-alerts")
	if err != nil || r.Status != 404 {
		t.Errorf("a 404 is an answer, not an error: %+v %v", r, err)
	}
	c.run = func(context.Context, []string) ([]byte, []byte, error) {
		return nil, []byte("gh: not logged in"), errors.New("exit 4")
	}
	if _, err := c.Get(context.Background(), "x"); err == nil || !strings.Contains(err.Error(), "not logged in") {
		t.Errorf("err = %v", err)
	}
}

func TestHTTPSendsGETWithToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Link", `<https://api.github.com/next?page=2>; rel="next"`)
		w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	r, err := (&HTTP{Token: "tok", Base: srv.URL + "/"}).Get(context.Background(), "repos/x/y")
	if err != nil || r.Status != 200 || r.Next != "next?page=2" {
		t.Errorf("r = %+v, err %v", r, err)
	}
}

// fake answers GETs from a map of path -> (status, body).
type fake struct {
	mu    sync.Mutex
	paths map[string][2]string
	seen  []string
}

func (f *fake) Get(_ context.Context, path string) (*Response, error) {
	f.mu.Lock()
	f.seen = append(f.seen, path)
	f.mu.Unlock()
	if v, ok := f.paths[path]; ok {
		code := 200
		switch v[0] {
		case "204":
			code = 204
		case "404":
			code = 404
		case "403":
			code = 403
		}
		r := &Response{Status: code, Body: []byte(v[1])}
		if strings.HasSuffix(path, "per_page=100") && strings.Contains(path, "dependabot") {
			r.Next = "page2"
		}
		return r, nil
	}
	return &Response{Status: 404, Body: []byte(`{}`)}, nil
}

func TestCollect(t *testing.T) {
	f := &fake{paths: map[string][2]string{
		"rate_limit":              {"200", `{}`},
		"repos/example-org/alpha": {"200", `{"full_name":"example-org/alpha","visibility":"public","default_branch":"main","owner":{"type":"Organization"},"license":{"spdx_id":"MIT"},"security_and_analysis":{"secret_scanning":{"status":"enabled"},"secret_scanning_push_protection":{"status":"disabled"}}}`},
		"repos/example-org/alpha/vulnerability-alerts":                      {"204", ``},
		"repos/example-org/alpha/automated-security-fixes":                  {"200", `{"enabled":true}`},
		"repos/example-org/alpha/dependabot/alerts?state=open&per_page=100": {"200", `[{"created_at":"2026-11-01T00:00:00Z","security_advisory":{"severity":"high"}}]`},
		"page2": {"200", `[{"created_at":"2026-10-01T00:00:00Z","security_advisory":{"severity":"critical"}}]`},
		"repos/example-org/alpha/secret-scanning/alerts?state=open&per_page=100&hide_secret=true": {"200", `[]`},
		"repos/example-org/alpha/code-scanning/default-setup":                                     {"200", `{"state":"configured"}`},
		"repos/example-org/alpha/actions/permissions/workflow":                                    {"200", `{"default_workflow_permissions":"read"}`},
		"repos/example-org/alpha/contents/SECURITY.md":                                            {"200", `{}`},
		"repos/example-org/alpha/branches/main":                                                   {"200", `{"commit":{"sha":"bbb"},"protected":true}`},
		"repos/example-org/alpha/rules/branches/main":                                             {"200", `[{"type":"non_fast_forward"}]`},
		"repos/example-org/alpha/branches/main/protection":                                        {"200", `{"allow_force_pushes":{"enabled":false},"allow_deletions":{"enabled":false},"required_status_checks":{"strict":true}}`},
		"repos/example-org/alpha/compare/aaa...bbb":                                               {"200", `{"status":"ahead","ahead_by":2,"files":[{"filename":"src/a.ts"},{"filename":"docs/b.md","previous_filename":"docs/old.md"}]}`},
		"orgs/example-org": {"200", `{"plan":{"name":"free"},"two_factor_requirement_enabled":true}`},
	}}
	targets := []Target{{Repo: "example-org/alpha", Branches: []string{"main"}, Deployed: map[string]string{"main@aaa": "aaa"}}, {Repo: "example-org/gone"}}
	fl, problems, err := Collect(context.Background(), f, targets, 2)
	if err != nil || len(problems) != 0 {
		t.Fatalf("err %v, problems %+v", err, problems)
	}
	a := fl.Repos[0]
	if !a.Exists || a.Visibility != "public" || a.License != "MIT" || a.SecretScan != "enabled" || a.PushProtect != "disabled" ||
		a.Alerts == nil || !*a.Alerts || a.Updates == nil || !*a.Updates || a.CodeQL != "configured" || a.DefaultToken != "read" ||
		a.SecurityMD == nil || !*a.SecurityMD || a.SecretAlerts == nil || *a.SecretAlerts != 0 {
		t.Errorf("repo = %+v", a)
	}
	if !a.AlertsRead || len(a.OpenAlerts) != 2 {
		t.Errorf("alerts should follow the next page: %+v", a.OpenAlerts)
	}
	b := a.Branches["main"]
	if b == nil || !b.Exists || b.Head != "bbb" || !b.BlocksForcePush || !b.BlocksDeletion || !b.RequiresChecks {
		t.Errorf("branch = %+v", b)
	}
	if fl.Repos[1].Exists {
		t.Error("a 404 repo should be marked missing")
	}
	if len(fl.Compares) != 1 || fl.Compares[0].Ahead != 2 || strings.Join(fl.Compares[0].Files, ",") != "src/a.ts,docs/b.md,docs/old.md" {
		t.Errorf("compares = %+v", fl.Compares)
	}
	if len(fl.Orgs) != 1 || fl.Orgs[0].Plan != "free" || fl.Orgs[0].TwoFactorRequired == nil || !*fl.Orgs[0].TwoFactorRequired {
		t.Errorf("orgs = %+v", fl.Orgs)
	}
	for _, p := range f.seen {
		if strings.Contains(p, "secret-scanning") && !strings.Contains(p, "hide_secret=true") {
			t.Errorf("secret alerts read without hide_secret: %s", p)
		}
	}
}

func TestTargetsFrom(t *testing.T) {
	fl := &railway.Fleet{Projects: []railway.Project{{Name: "p", Environment: &railway.Environment{Services: []railway.ServiceInstance{
		{Name: "web", SourceRepo: "Example-Org/Alpha", Trigger: &railway.Trigger{Branch: "main"}, LatestDeployment: &railway.Deployment{CommitHash: "aaa"}},
		{Name: "worker", SourceRepo: "example-org/alpha", LatestDeployment: &railway.Deployment{Branch: "main", CommitHash: "ccc"}},
		{Name: "db", SourceImage: "postgres:17"},
	}}}}}
	ts := TargetsFrom(fl, []string{"example-org/extra"})
	if len(ts) != 2 || strings.Join(ts[0].Branches, ",") != "main" || len(ts[0].Deployed) != 2 || ts[1].Repo != "example-org/extra" {
		t.Errorf("targets = %+v", ts)
	}
}

func TestHTTPRetriesOnceWhenLimited(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", "0")
			http.Error(w, "rate limited", http.StatusForbidden)
			return
		}
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	r, err := (&HTTP{Token: "t", Base: srv.URL + "/"}).Get(context.Background(), "repos/x/y")
	if err != nil || r.Status != 200 || calls != 2 {
		t.Errorf("%d calls, %v, %v; want one retry", calls, r, err)
	}
}
