package report

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/audit"
)

func results() *audit.Results {
	f := func(id string, lvl audit.Level, svc string, st audit.Status) audit.Finding {
		return audit.Finding{ID: id, Level: lvl, Title: id + " title", Project: "alpha", Service: svc, Status: st, Reason: "because"}
	}
	r := &audit.Results{Schema: 1, Version: "0.1.0", Standard: "0.1", Environment: "production",
		TakenAt: time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC), Projects: map[string]audit.Score{},
		Findings: []audit.Finding{
			f("RW-B3", audit.Required, "web", audit.Fail), f("RW-B3", audit.Required, "api", audit.Fail),
			f("RW-H1", audit.Required, "web", audit.Pass), f("RW-H1", audit.Required, "api", audit.Fail),
			f("RW-R4", audit.Recommended, "web", audit.Warn), f("RW-T1", audit.Next, "web", audit.Warn),
			{ID: "RW-V2", Level: audit.Required, Project: "alpha", Service: "db", Subject: "/data", Status: audit.Declined, Reason: "declined: scratch data"},
		}}
	for _, x := range r.Findings {
		r.Fleet = r.Fleet.With(x)
		r.Projects[x.Project] = r.Projects[x.Project].With(x)
	}
	return r
}

func TestByItem(t *testing.T) {
	g := ByItem(results())
	if len(g) != 3 || g[0].ID != "RW-B3" || len(g[0].Targets) != 2 || g[1].ID != "RW-H1" || g[2].ID != "RW-R4" {
		t.Errorf("groups = %+v; want required first, most widespread first, next level left out", g)
	}
}

func TestMatrix(t *testing.T) {
	var b bytes.Buffer
	Matrix(&b, results(), "deployment-audit --matrix")
	md := b.String()
	for _, want := range []string{
		"blob/v0.1.0/STANDARD.md", "| [alpha](#alpha) | 2 of 5 |", "| Item | api | web |", "| RW-B3 Watch patterns skip docs and Markdown | ✗ | ✗ |",
		"| RW-H1 A health check that isn't the homepage | ✗ | ✓ |", "declined **RW-V2** alpha/db:/data", "Regenerate: `deployment-audit --matrix`",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("matrix lacks %q:\n%s", want, md)
		}
	}
}

func TestText(t *testing.T) {
	var b bytes.Buffer
	Text(&b, results(), false)
	out := b.String()
	for _, want := range []string{"Required (3)", "Recommended (1)", "Declined in writing (1)", "Most common: RW-B3 ×2, RW-H1 ×1, RW-R4 ×1"} {
		if !strings.Contains(out, want) {
			t.Errorf("text lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Passing") {
		t.Error("passing items should show only with verbose")
	}
}

func TestHTMLWithHistory(t *testing.T) {
	prev := results()
	prev.TakenAt = prev.TakenAt.Add(-48 * time.Hour)
	prev.Findings[3].Status = audit.Pass // RW-H1 api was passing two days ago
	var b bytes.Buffer
	if err := HTML(&b, results(), []*audit.Results{prev}); err != nil {
		t.Fatal(err)
	}
	page := b.String()
	for _, want := range []string{"Since the last saved run", "<svg class=\"trend\"", "Failures and warnings by item", "2 days"} {
		if !strings.Contains(page, want) {
			t.Errorf("html lacks %q", want)
		}
	}
}
