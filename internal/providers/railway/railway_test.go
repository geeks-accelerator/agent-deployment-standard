package railway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/ratelimit"
)

// fake answers queries from the synthetic fixtures in testdata.
type fake struct {
	mu    sync.Mutex
	calls []string
}

func (f *fake) Query(_ context.Context, q string, vars map[string]any) (*Response, error) {
	f.mu.Lock()
	f.calls = append(f.calls, q)
	f.mu.Unlock()
	switch q {
	case qWorkspaces:
		return fixture("workspaces.json")
	case qWorkspacePolicy:
		return &Response{Data: json.RawMessage(`null`), Errors: []GraphQLError{{Message: "Not Authorized"}}}, nil
	case qProject:
		switch vars["id"] {
		case "p-alpha":
			return fixture("project_alpha.json")
		case "p-empty":
			return &Response{Data: json.RawMessage(`{"project":{"environments":{"edges":[]}}}`)}, nil
		}
		return nil, errors.New("unexpected project")
	case qTCPProxies:
		if vars["service"] == "svc-db" {
			return &Response{Data: json.RawMessage(`{"tcpProxies":[{"domain":"proxy.example","proxyPort":12345,"applicationPort":5432}]}`)}, nil
		}
		return &Response{Data: json.RawMessage(`{"tcpProxies":[]}`)}, nil
	case qTriggers:
		if vars["service"] == "svc-web" {
			return &Response{Data: json.RawMessage(`{"deploymentTriggers":{"edges":[{"node":{"repository":"example-org/alpha","branch":"main","checkSuites":true,"provider":"github"}}]}}`)}, nil
		}
		return &Response{Data: json.RawMessage(`{"deploymentTriggers":{"edges":[]}}`)}, nil
	case qBackupSchedules:
		return &Response{Data: json.RawMessage(`{"volumeInstanceBackupScheduleList":[]}`)}, nil
	case qCrashed:
		return &Response{Data: json.RawMessage(`{"deployments":{"edges":[{"node":{"serviceId":"svc-web","createdAt":"2026-11-17T10:00:00Z"}},{"node":{"serviceId":"svc-gone","createdAt":"2026-11-16T10:00:00Z"}}]}}`)}, nil
	case qMetrics:
		if vars["start"] == "" {
			return nil, errors.New("no start date")
		}
		return &Response{Data: json.RawMessage(`{"metrics":[
			{"measurement":"CPU_USAGE","tags":{"serviceId":"svc-web"},"values":[{"value":0.1},{"value":0.4},{"value":0.2}]},
			{"measurement":"CPU_LIMIT","tags":{"serviceId":"svc-web"},"values":[{"value":32}]},
			{"measurement":"MEMORY_USAGE_GB","tags":{"serviceId":"svc-web"},"values":[{"value":0.3},{"value":0.9},{"value":0.5}]},
			{"measurement":"MEMORY_LIMIT_GB","tags":{"serviceId":"svc-web"},"values":[{"value":8},{"value":1}]},
			{"measurement":"MEMORY_USAGE_GB","tags":{"serviceId":"svc-gone"},"values":[{"value":5}]}]}`)}, nil
	case qUsage:
		return &Response{Data: json.RawMessage(`{"estimatedUsage":[{"measurement":"CPU_USAGE","estimatedValue":98.9},{"measurement":"NETWORK_TX_GB","estimatedValue":3.5}]}`)}, nil
	case qHTTPLogs:
		if vars["deployment"] != "d-1" {
			return nil, errors.New("only web has a domain")
		}
		return &Response{Data: json.RawMessage(`{"httpLogs":[
			{"timestamp":"2026-11-18T09:00:00Z","httpStatus":200,"totalDuration":20,"upstreamErrors":""},
			{"timestamp":"2026-11-18T08:00:00Z","httpStatus":502,"totalDuration":3000,"upstreamErrors":"[{\"error\":\"connection refused\"}]"},
			{"timestamp":"2026-11-18T10:00:00Z","httpStatus":200,"totalDuration":40,"upstreamErrors":"[]"}]}`)}, nil
	}
	return nil, errors.New("unexpected query")
}

func fixture(name string) (*Response, error) {
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		return nil, err
	}
	var r Response
	return &r, json.Unmarshal(b, &r)
}

func TestCollect(t *testing.T) {
	f := &fake{}
	fleet, problems, err := Collect(context.Background(), f, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(fleet.Workspaces) != 1 || fleet.Workspaces[0].Policy != nil {
		t.Fatalf("workspaces = %+v; the unreadable policy should be nil", fleet.Workspaces)
	}
	if len(fleet.Projects) != 2 {
		t.Fatalf("got %d projects, want 2 (the deleted one skipped)", len(fleet.Projects))
	}
	if fleet.Projects[1].Name != "empty" || fleet.Projects[1].Environment != nil {
		t.Errorf("a project with no production environment should have Environment nil: %+v", fleet.Projects[1])
	}
	alpha := fleet.Projects[0]
	if alpha.Name != "alpha" || alpha.Environment == nil || alpha.Environment.Name != "production" {
		t.Fatalf("alpha = %+v", alpha)
	}
	svcs := alpha.Environment.Services
	if len(svcs) != 3 || svcs[0].Name != "Postgres" || svcs[1].Name != "nightly" || svcs[2].Name != "web" {
		t.Fatalf("services not read or not sorted: %+v", svcs)
	}
	web := svcs[2]
	if web.SourceRepo != "example-org/alpha" || web.ConfigFile != "/railway.json" || web.HealthcheckPath != "/api/health" ||
		*web.DrainingSeconds != 30 || web.ActiveDeployments != 1 {
		t.Errorf("web settings: %+v", web)
	}
	// The deploy manifest is what ran: it overrides the service settings where it has a value.
	if web.SettingsSource != "deploy manifest" || web.Builder != "DOCKERFILE" || web.BuildEnvironment != "V3" ||
		web.RestartPolicyType != "ALWAYS" || web.RestartPolicyMaxRetries != 0 || *web.HealthcheckTimeout != 60 ||
		strings.Join(web.WatchPatterns, ",") != "**,!docs/**,!*.md" {
		t.Errorf("manifest not applied: %+v", web)
	}
	if strings.Join(web.VariableNames, ",") != "API_BASE,DATABASE_URL" {
		t.Errorf("variable names = %v (shared variables belong to no service)", web.VariableNames)
	}
	if len(web.CustomDomains) != 1 || !web.CustomDomains[0].Verified || web.CustomDomains[0].Target != "abc123.up.railway.app" || len(web.ServiceDomains) != 1 {
		t.Errorf("domains: %+v %+v", web.CustomDomains, web.ServiceDomains)
	}
	if d := web.LatestDeployment; d == nil || d.Branch != "main" || strings.Join(d.Regions, ",") != "us-west2" {
		t.Errorf("latest deployment: %+v", d)
	}
	if web.Trigger == nil || web.Trigger.Branch != "main" || !web.Trigger.CheckSuites {
		t.Errorf("trigger = %+v", web.Trigger)
	}
	if web.VariablesUpdatedAt == nil || web.VariablesUpdatedAt.Day() != 5 {
		t.Errorf("variables updated at = %v", web.VariablesUpdatedAt)
	}
	if n := svcs[1].LatestDeployment; n.ApprovalReason != "EXTERNAL_CONTRIBUTOR" || n.CommitAuthor != "someone" {
		t.Errorf("approval reason and author not read: %+v", n)
	}
	db := svcs[0]
	if db.SourceImage != "ghcr.io/example/postgres-ssl:18" || len(db.TCPProxies) != 1 || db.LatestDeployment.Branch != "" ||
		db.SettingsSource != "service settings" {
		t.Errorf("db: %+v", db)
	}
	if vols := alpha.Environment.Volumes; len(vols) != 1 || vols[0].BackupSchedules == nil || len(vols[0].BackupSchedules) != 0 {
		t.Errorf("volumes: %+v; an empty schedule list must be read as none, not unknown", vols)
	}
	if len(problems) != 1 || !strings.Contains(problems[0].Message, "Not Authorized") {
		t.Errorf("problems = %+v, want the workspace policy one", problems)
	}
}

// A null policy is "not checked", not a clean pass.
func TestCollectNullPolicy(t *testing.T) {
	tr := transportFunc(func(ctx context.Context, q string, vars map[string]any) (*Response, error) {
		if q == qWorkspacePolicy {
			return &Response{Data: json.RawMessage(`{"workspacePolicy":null}`)}, nil
		}
		return (&fake{}).Query(ctx, q, vars)
	})
	fleet, problems, err := Collect(context.Background(), tr, Options{Project: "alpha"})
	if err != nil {
		t.Fatal(err)
	}
	if fleet.Workspaces[0].Policy != nil || len(problems) != 1 || !strings.Contains(problems[0].Message, "isn't available") {
		t.Errorf("policy = %+v, problems = %+v", fleet.Workspaces[0].Policy, problems)
	}
}

type transportFunc func(context.Context, string, map[string]any) (*Response, error)

func (f transportFunc) Query(ctx context.Context, q string, vars map[string]any) (*Response, error) {
	return f(ctx, q, vars)
}

func TestCollectNeverReadsSecrets(t *testing.T) {
	fleet, _, err := Collect(context.Background(), &fake{}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(fleet)
	if strings.Contains(string(b), "must not reach") {
		t.Error("the commit message reached the fleet record")
	}
	for _, q := range []string{qWorkspaces, qWorkspacePolicy, qProject, qTCPProxies, qBackupSchedules} {
		if strings.Contains(q, "value") {
			t.Errorf("a query asks for a value: %s", q)
		}
	}
}

func TestCollectFilters(t *testing.T) {
	fleet, _, err := Collect(context.Background(), &fake{}, Options{Project: "alpha"})
	if err != nil || len(fleet.Projects) != 1 {
		t.Fatalf("--project alpha: %v %+v", err, fleet)
	}
	if _, _, err := Collect(context.Background(), &fake{}, Options{Workspace: "nope"}); err == nil {
		t.Error("an unknown workspace should be an error")
	}
}

func TestCLITransport(t *testing.T) {
	var gotArgs []string
	c := &CLI{run: func(_ context.Context, bin string, args []string) ([]byte, []byte, error) {
		gotArgs = append([]string{bin}, args...)
		return []byte("A notice\n{\"data\":{\"ok\":true}}"), nil, nil
	}}
	r, err := c.Query(context.Background(), "query($id: String!) { x }", map[string]any{"id": "abc", "n": 2})
	if err != nil {
		t.Fatal(err)
	}
	if string(r.Data) != `{"ok":true}` {
		t.Errorf("data = %s", r.Data)
	}
	want := `railway api --compact --allow-errors --var id="abc" --var n=2 query($id: String!) { x }`
	if strings.Join(gotArgs, " ") != want {
		t.Errorf("args = %q\nwant  %q", strings.Join(gotArgs, " "), want)
	}

	c.run = func(context.Context, string, []string) ([]byte, []byte, error) {
		return nil, []byte("Unauthorized. Please run railway login\nmore"), errors.New("exit status 1")
	}
	if _, err := c.Query(context.Background(), "query { x }", nil); err == nil || !strings.Contains(err.Error(), "railway login") {
		t.Errorf("err = %v", err)
	}
}

func TestHTTPTransport(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "bad request", http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		_ = json.Unmarshal(body, &req)
		if req.Variables["id"] != "abc" {
			http.Error(w, "missing variable", http.StatusBadRequest)
			return
		}
		io.WriteString(w, `{"data":{"ok":true},"errors":[{"message":"partial"}]}`)
	}))
	defer srv.Close()

	h := &HTTP{Endpoint: srv.URL, Token: "tok"}
	r, err := h.Query(context.Background(), "query { x }", map[string]any{"id": "abc"})
	if err != nil || string(r.Data) != `{"ok":true}` || len(r.Errors) != 1 {
		t.Fatalf("r = %+v, err = %v", r, err)
	}
	h.Token = "wrong"
	if _, err := h.Query(context.Background(), "query { x }", map[string]any{"id": "abc"}); err == nil || !strings.Contains(err.Error(), "HTTP 401") {
		t.Errorf("err = %v", err)
	}
}

func TestCappedBuffer(t *testing.T) {
	c := &capped{limit: 4}
	c.Write([]byte("ab"))
	c.Write([]byte("cdef"))
	if !c.over || c.String() != "abcd" {
		t.Errorf("capped = %q over=%v", c.String(), c.over)
	}
}

func TestHTTPRetriesOnceWhenLimited(t *testing.T) {
	for _, c := range []struct {
		retryAfter string
		wantCalls  int
		wantErr    bool
	}{{"0", 2, false}, {"3600", 1, true}} {
		calls := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if calls == 1 {
				w.Header().Set("Retry-After", c.retryAfter)
				http.Error(w, "slow down", http.StatusTooManyRequests)
				return
			}
			w.Write([]byte(`{"data":{"ok":true}}`))
		}))
		_, err := (&HTTP{Endpoint: srv.URL, Token: "t"}).Query(context.Background(), "query { ok }", nil)
		srv.Close()
		if calls != c.wantCalls || (err != nil) != c.wantErr {
			t.Errorf("Retry-After %s: %d calls, err %v; want %d calls", c.retryAfter, calls, err, c.wantCalls)
		}
	}
}

func TestCLIRetriesOnceWhenLimited(t *testing.T) {
	defer func(d time.Duration) { ratelimit.DefaultWait = d }(ratelimit.DefaultWait)
	ratelimit.DefaultWait = 0
	calls := 0
	c := &CLI{run: func(context.Context, string, []string) ([]byte, []byte, error) {
		calls++
		if calls == 1 {
			return nil, []byte("Error: 429 Too Many Requests"), errors.New("exit status 1")
		}
		return []byte(`{"data":{}}`), nil, nil
	}}
	if _, err := c.Query(context.Background(), "query { ok }", nil); err != nil || calls != 2 {
		t.Errorf("%d calls, %v; want a retry after the rate limit", calls, err)
	}
}

func TestCollectHealth(t *testing.T) {
	fleet, problems, err := Collect(context.Background(), &fake{}, Options{Now: time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		if !strings.Contains(p.Message, "workspace policy") {
			t.Errorf("unexpected problem: %+v", p)
		}
	}
	alpha := fleet.Projects[0]
	if alpha.EstimatedUsage["CPU_USAGE"] != 98.9 || alpha.EstimatedUsage["NETWORK_TX_GB"] != 3.5 {
		t.Errorf("estimated usage: %v", alpha.EstimatedUsage)
	}
	var web, db ServiceInstance
	for _, s := range alpha.Environment.Services {
		switch s.Name {
		case "web":
			web = s
		case "Postgres":
			db = s
		}
	}
	if len(web.Crashes) != 1 || db.Crashes == nil || len(db.Crashes) != 0 {
		t.Errorf("crashes: web %v, db %v (read, so empty rather than nil)", web.Crashes, db.Crashes)
	}
	u := web.Usage
	if u == nil || u.CPUPeak != 0.4 || u.MemoryPeakGB != 0.9 || u.MemoryLimitGB != 1 || u.CPULimit != 32 || u.Samples != 3 || u.Days != MetricsDays {
		t.Errorf("usage: %+v (the limit is the latest value)", u)
	}
	if db.Usage != nil {
		t.Errorf("a service with no samples has no usage: %+v", db.Usage)
	}
	r := web.Requests
	if r == nil || r.Sampled != 3 || r.ServerErrors != 1 || r.UpstreamErrors != 1 || r.P95Ms != 3000 || r.Since.Hour() != 8 {
		t.Errorf("requests: %+v", r)
	}
	if db.Requests != nil {
		t.Error("a service with no domain isn't sampled")
	}
}
