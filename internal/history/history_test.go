package history

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/audit"
)

func run(day int, findings ...audit.Finding) *audit.Results {
	return &audit.Results{Schema: audit.SchemaVersion, TakenAt: time.Date(2026, 11, day, 12, 0, 0, 0, time.UTC), Findings: findings}
}

func f(id, svc string, st audit.Status, value string) audit.Finding {
	return audit.Finding{ID: id, Level: audit.Required, Project: "alpha", Service: svc, Status: st, Value: value, Reason: "day-specific text"}
}

func TestTimeline(t *testing.T) {
	runs := []*audit.Results{
		run(1, f("RW-V2", "db", audit.Fail, "none"), f("RW-H1", "web", audit.Pass, "/api/health"), f("RW-L1", "web", audit.Pass, "")),
		run(5, f("RW-V2", "db", audit.Pass, "daily"), f("RW-H1", "web", audit.Fail, "none"), f("RW-L1", "web", audit.Pass, "")),
		run(9, f("RW-V2", "db", audit.Fail, "none"), f("RW-H1", "web", audit.Fail, "none")),
	}
	byKey := map[string]Entry{}
	for _, e := range Timeline(runs) {
		byKey[e.Key] = e
	}
	v2 := byKey["RW-V2 · alpha/db"]
	if v2.FirstBad == nil || v2.FirstBad.Day() != 1 || v2.FixedAt == nil || v2.FixedAt.Day() != 5 || v2.Regressions != 1 || v2.OpenSince.Day() != 9 {
		t.Errorf("RW-V2 = %+v; want first bad day 1, fixed day 5, back on day 9", v2)
	}
	h1 := byKey["RW-H1 · alpha/web"]
	if h1.OpenSince == nil || h1.OpenSince.Day() != 5 || h1.DaysOpen(runs[2].TakenAt) != 4 || h1.Regressions != 0 {
		t.Errorf("RW-H1 = %+v; want open since day 5, 4 days", h1)
	}
	if !byKey["RW-L1 · alpha/web"].Gone {
		t.Error("a key missing from the latest run should be marked gone")
	}
}

func TestCompare(t *testing.T) {
	prev := run(1, f("RW-V2", "db", audit.Fail, "none"), f("RW-H1", "web", audit.Pass, ""), f("RW-R3", "web", audit.Fail, "ON_FAILURE 3"), f("RW-L1", "old", audit.Pass, ""))
	cur := run(2, f("RW-V2", "db", audit.Pass, "daily"), f("RW-H1", "web", audit.Fail, "none"), f("RW-R3", "web", audit.Fail, "ON_FAILURE 5"), f("RW-L1", "new", audit.Warn, ""))
	d := Compare(prev, cur)
	if len(d.Fixed) != 1 || len(d.New) != 2 || len(d.Changed) != 1 || len(d.Gone) != 1 || len(d.NowApply) != 1 {
		t.Errorf("diff = fixed %d, new %d, changed %d, gone %d, nowApply %d", len(d.Fixed), len(d.New), len(d.Changed), len(d.Gone), len(d.NowApply))
	}
}

func TestSaveSkipsUnchanged(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "h")
	a := run(1, f("RW-V2", "db", audit.Fail, "none"))
	if p, err := Save(dir, a, false); err != nil || p == "" {
		t.Fatalf("first save: %q %v", p, err)
	}
	b := run(1, f("RW-V2", "db", audit.Fail, "none"))
	b.TakenAt = b.TakenAt.Add(23 * time.Hour)
	b.Findings[0].Reason = "different words, same finding"
	if p, err := Save(dir, b, false); err != nil || p != "" {
		t.Errorf("an unchanged run under a day after the last should be skipped: %q %v", p, err)
	}
	if p, err := Save(dir, b, true); err != nil || p == "" {
		t.Errorf("--always should write: %q %v", p, err)
	}
	c := run(3, f("RW-V2", "db", audit.Pass, "daily"))
	if p, err := Save(dir, c, false); err != nil || p == "" {
		t.Errorf("a changed run should be written: %q %v", p, err)
	}
	d := run(4, f("RW-V2", "db", audit.Pass, "daily"))
	if p, err := Save(dir, d, false); err != nil || p == "" {
		t.Errorf("an unchanged run a day after the last should be written, to keep measurements daily: %q %v", p, err)
	}
	runs, err := Load(dir)
	if err != nil || len(runs) != 4 || !runs[0].TakenAt.Before(runs[3].TakenAt) {
		t.Fatalf("load: %d runs, %v", len(runs), err)
	}
	os.WriteFile(filepath.Join(dir, "future.json"), []byte(`{"schema": 99}`), 0o644)
	if _, err := Load(dir); err == nil {
		t.Error("a schema newer than this version should be an error")
	}
}
