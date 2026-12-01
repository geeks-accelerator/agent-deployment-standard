package report

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/audit"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/history"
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
			// A second project, a setting on two zones, and three cases, one with an ID no checklist has.
			{ID: "RW-B3", Level: audit.Required, Title: "RW-B3 title", Project: "beta", Service: "web", Status: audit.Fail, Reason: "because"},
			{ID: "CF-S3", Level: audit.Recommended, Title: "CF-S3 title", Project: "beta", Subject: "zone beta.example", Status: audit.Fail, Reason: "because"},
			{ID: "CF-S2", Level: audit.Required, Title: "CF-S2 title", Project: "alpha", Subject: "zone alpha.example", Status: audit.Fail, Reason: "because"},
			{ID: "CF-S2", Level: audit.Required, Title: "CF-S2 title", Project: "beta", Subject: "zone beta.example", Status: audit.Fail, Reason: "because"},
			{ID: "RW-L6", Level: audit.Recommended, Title: "RW-L6 title", Project: "beta", Service: "web", Status: audit.Warn, Reason: "because"},
			{ID: "RW-L2", Level: audit.Required, Title: "RW-L2 title", Project: "beta", Service: "web", Status: audit.Fail, Reason: "waiting"},
			{ID: "ZZ-1", Level: audit.Required, Title: "ZZ-1 title", Subject: "zone gone.example", Status: audit.Warn, Reason: "an item this version doesn't have"},
		}}
	for _, x := range r.Findings {
		r.Fleet = r.Fleet.With(x)
		r.Projects[x.Project] = r.Projects[x.Project].With(x)
	}
	return r
}

func TestWorkOf(t *testing.T) {
	w := WorkOf(results().Findings)
	// alpha's two RW-B3 failures, RW-H1 and RW-R4 are one pull request; beta's are another.
	if len(w.Repos) != 2 || w.Repos[0].Project != "alpha" || w.Repos[0].Required != 3 || w.Repos[0].Recommended != 1 ||
		strings.Join(w.Repos[0].IDs, ",") != "RW-B3,RW-R4,RW-H1" || w.Repos[1].Project != "beta" {
		t.Errorf("repo jobs = %+v; want one per project, most required failures first, IDs in checklist order", w.Repos)
	}
	// One setting on two zones is one job; required comes before recommended.
	if len(w.Settings) != 2 || w.Settings[0].ID != "CF-S2" || len(w.Settings[0].Targets) != 2 || w.Settings[1].ID != "CF-S3" {
		t.Errorf("settings = %+v; want one per item, required first", w.Settings)
	}
	// Every case is its own job: the required failure first, and an ID the checklist doesn't have counts as a case.
	if len(w.Cases) != 3 || w.Cases[0].ID != "RW-L2" || w.Cases[1].ID != "ZZ-1" || w.Cases[2].ID != "RW-L6" {
		t.Errorf("cases = %+v; want the required failure first, then the unknown item, then the warning", w.Cases)
	}
	// The declined volume and the passing check aren't work; the drill is next level.
	if w.Jobs() != 7 || w.Findings != 12 || w.Next != 1 {
		t.Errorf("jobs %d, findings %d, next %d; want 7, 12, 1", w.Jobs(), w.Findings, w.Next)
	}
	if got, want := w.Line(), "7 jobs: 3 cases, 2 settings, 2 repo changes. (12 findings; 1 next-level finding isn't counted.)"; got != want {
		t.Errorf("line = %q; want %q", got, want)
	}
	if got := WorkOf(nil).Line(); got != "No jobs: nothing failed or warned." {
		t.Errorf("empty line = %q", got)
	}
	one := WorkOf([]audit.Finding{{ID: "RW-L2", Level: audit.Required, Project: "alpha", Service: "web", Status: audit.Fail}})
	if got := one.Short(); got != "1 job: 1 case, 0 settings, 0 repo changes" {
		t.Errorf("short = %q", got)
	}
}

func TestMatrix(t *testing.T) {
	var b bytes.Buffer
	Matrix(&b, results(), "deployment-audit --matrix")
	md := b.String()
	for _, want := range []string{
		"blob/v0.1.0/STANDARD.md", "| [alpha](#alpha) | 2 of 6 |", "## Work to do", "7 jobs: 3 cases, 2 settings, 2 repo changes.", "- ✗ **RW-L2** beta/web (required): waiting",
		"| CF-S2 CF-S2 title | required | 2 |", "| [alpha](#alpha) | 3 | 1 | RW-B3, RW-R4, RW-H1 |", "## Projects", "| Item | api | web |", "| RW-B3 Watch patterns skip docs and Markdown | ✗ | ✗ |",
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
	for _, want := range []string{"Required (7)", "Recommended (3)", "Declined in writing (1)", "Work: 7 jobs: 3 cases, 2 settings, 2 repo changes.",
		"Cases:         RW-L2 beta/web, ZZ-1 zone gone.example, RW-L6 beta/web", "Settings:      CF-S2 ×2, CF-S3 ×1",
		"Repo changes:  alpha (3 required, 1 recommended), beta (1 required, 0 recommended)"} {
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
	for _, want := range []string{"Since the last saved run", "<svg class=\"trend\"", "Work to do", "Jobs left", "the run before: 7 jobs: 3 cases, 2 settings, 2 repo changes",
		"Cases (3): each needs a look", "<a href=\"#p-alpha\">alpha</a>", "id=\"p-alpha\"", "2 days"} {
		if !strings.Contains(page, want) {
			t.Errorf("html lacks %q", want)
		}
	}
}

func TestHistoryTextLeadsWithJobs(t *testing.T) {
	prev := results()
	prev.TakenAt = prev.TakenAt.Add(-48 * time.Hour)
	prev.Findings = prev.Findings[:len(prev.Findings)-1] // the unknown item wasn't there two days ago
	runs := []*audit.Results{prev, results()}
	var b bytes.Buffer
	HistoryText(&b, runs, history.Timeline(runs), "")
	out := b.String()
	for _, want := range []string{
		"7 jobs: 3 cases, 2 settings, 2 repo changes. (12 findings; 1 next-level finding isn't counted.)",
		"The run before, 2026-11-16 12:00Z: 6 jobs: 2 cases, 2 settings, 2 repo changes.",
		"Open (12), oldest first",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("history lacks %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "7 jobs") > strings.Index(out, "Open (12)") {
		t.Error("the job line should come before the list of open findings")
	}

	// --project counts that project's work only.
	b.Reset()
	HistoryText(&b, runs, history.Timeline(runs), "alpha")
	if out := b.String(); !strings.Contains(out, "2 jobs: 0 cases, 1 setting, 1 repo change. (6 findings; 1 next-level finding isn't counted.)") {
		t.Errorf("one project's history lacks its own job line:\n%s", out)
	}
}

// On a one-project run the summary is that project's to-do list: the repo
// change names its items.
func TestTextOneProject(t *testing.T) {
	r := results()
	var fs []audit.Finding
	for _, f := range r.Findings {
		if f.Project == "alpha" {
			fs = append(fs, f)
		}
	}
	r.Findings = fs
	var b bytes.Buffer
	Text(&b, r, false)
	if out := b.String(); !strings.Contains(out, "Repo changes:  alpha (RW-B3, RW-R4, RW-H1)") || !strings.Contains(out, "Settings:      CF-S2 ×1") {
		t.Errorf("text lacks the one-project to-do list:\n%s", out)
	}
}
