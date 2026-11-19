package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/audit"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/railway"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/supabase"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/snapshot"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/version"
)

// noNetwork fails any test that would reach Railway.
type noNetwork struct{ t *testing.T }

func (n noNetwork) Query(context.Context, string, map[string]any) (*railway.Response, error) {
	n.t.Error("a test tried to reach Railway")
	return nil, errors.New("no network in tests")
}

func setup(t *testing.T) string {
	t.Helper()
	newTransport = func() railway.Transport { return noNetwork{t} }
	collectSupabase = func(context.Context, supabase.Source, int) (*supabase.Fleet, []railway.Problem) {
		t.Error("a test tried to reach Supabase")
		return nil, nil
	}
	at := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	now = func() time.Time { return at }
	ten := 10
	fleet := &railway.Fleet{Environment: "production",
		Workspaces: []railway.Workspace{{ID: "ws", Name: "Example"}},
		Projects: []railway.Project{{ID: "p", Name: "alpha", WorkspaceID: "ws", Environment: &railway.Environment{
			Services: []railway.ServiceInstance{{
				Name: "<script>alert(1)</script>", SourceRepo: "example-org/alpha", Builder: "RAILPACK",
				ServiceDomains: []string{"alpha.up.railway.app"}, RestartPolicyType: "ON_FAILURE", RestartPolicyMaxRetries: 3,
				HealthcheckTimeout: &ten, ActiveDeployments: 1,
				LatestDeployment: &railway.Deployment{Status: "SUCCESS", CreatedAt: at.Add(-time.Hour), Branch: "main"},
			}},
			Volumes: []railway.Volume{{MountPath: "/data", BackupSchedules: []railway.BackupSchedule{}}},
		}}},
	}
	snap := snapshot.Build(fleet, nil, nil, at)
	b, _ := json.Marshal(snap)
	path := filepath.Join(t.TempDir(), "snap.json")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func runT(args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestVersionHelpRules(t *testing.T) {
	setup(t)
	if code, out, _ := runT("--version"); code != 0 || !strings.Contains(out, "v"+version.Version) {
		t.Errorf("--version: %d %q", code, out)
	}
	if code, out, _ := runT("--help"); code != 0 || !strings.Contains(out, "Exit codes") {
		t.Errorf("--help: %d", code)
	}
	if code, out, _ := runT("--rules"); code != 0 || strings.Count(out, "\n") != len(audit.Items()) {
		t.Errorf("--rules: %d, %d lines", code, strings.Count(out, "\n"))
	}
	if code, _, errOut := runT("--nope"); code != 2 || errOut == "" {
		t.Errorf("an unknown flag should exit 2: %d", code)
	}
	if code, _, _ := runT("--json", "--matrix"); code != 2 {
		t.Errorf("--json with --matrix should exit 2, got %d", code)
	}
}

func TestAuditOffline(t *testing.T) {
	snap := setup(t)
	code, out, _ := runT("--offline", snap)
	if code != 1 {
		t.Errorf("a required failure should exit 1, got %d", code)
	}
	for _, want := range []string{"Required (", "RW-V2", "RW-R3", "Score: required", "can't see these"} {
		if !strings.Contains(out, want) {
			t.Errorf("text report lacks %q:\n%s", want, out)
		}
	}

	code, out, _ = runT("--offline", snap, "--json")
	var res audit.Results
	if err := json.Unmarshal([]byte(out), &res); err != nil || res.Schema != audit.SchemaVersion || code != 1 {
		t.Fatalf("--json: code %d, err %v", code, err)
	}

	if code, out, _ = runT("--offline", snap, "--status"); code != 0 || strings.Contains(out, "RW-V2") {
		t.Errorf("--status should show live state only: %d\n%s", code, out)
	}
	if _, out, _ = runT("--offline", snap, "--matrix"); !strings.Contains(out, "# Deployment status") || !strings.Contains(out, "| Item |") {
		t.Errorf("--matrix:\n%s", out)
	}
}

func TestSaveHistoryHTML(t *testing.T) {
	snap := setup(t)
	dir := filepath.Join(t.TempDir(), "history")
	html := filepath.Join(t.TempDir(), "report.html")
	if _, _, errOut := runT("--offline", snap, "--save", dir, "--html", html); !strings.Contains(errOut, "Saved ") {
		t.Fatalf("first save: %s", errOut)
	}
	now = func() time.Time { return time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC) }
	if _, _, errOut := runT("--offline", snap, "--save", dir); !strings.Contains(errOut, "Nothing changed") {
		t.Errorf("an identical run should be skipped: %s", errOut)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("history has %d files, want 1", len(entries))
	}
	code, out, _ := runT("--history", dir)
	if code != 0 || !strings.Contains(out, "1 saved runs") || !strings.Contains(out, "Open (") {
		t.Errorf("--history: %d\n%s", code, out)
	}
	if code, _, _ := runT("--history"); code != 2 {
		t.Errorf("--history without a directory should exit 2")
	}

	b, err := os.ReadFile(html)
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	if strings.Contains(page, "<script>alert(1)</script>") || !strings.Contains(page, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Error("the HTML report must escape names")
	}
	for _, bad := range []string{"<script src", "<link ", "http://", "@import", "url("} {
		if strings.Contains(page, bad) {
			t.Errorf("the HTML report must be self-contained, but contains %q", bad)
		}
	}
}
