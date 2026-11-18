package snapshot

import (
	"testing"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/railway"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/repo"
)

func TestBuild(t *testing.T) {
	fleet := &railway.Fleet{Environment: "production", Projects: []railway.Project{
		{Name: "beta"}, // no production environment
		{Name: "alpha", Environment: &railway.Environment{Services: []railway.ServiceInstance{
			{Name: "web", SourceRepo: "Example-Org/Alpha", ServiceDomains: []string{"a.up.railway.app"}},
			{Name: "db", SourceImage: "postgres:17"},
			{Name: "job", SourceRepo: "example-org/not-cloned", CronSchedule: "0 * * * *"},
		}}},
	}}
	repos := []repo.Repo{{Path: "/src/alpha", Remote: "example-org/alpha"}, {Path: "/src/alpha-copy", Remote: "example-org/alpha"}}
	s := Build(fleet, repos, nil, time.Date(2026, 11, 18, 12, 0, 0, 0, time.FixedZone("x", -3*3600)))

	if s.TakenAt.Location() != time.UTC || s.Problems == nil {
		t.Errorf("TakenAt %v should be UTC; Problems should be an empty list, not null", s.TakenAt)
	}
	want := []Link{
		{Project: "alpha", Service: "db", Kind: "database"},
		{Project: "alpha", Service: "job", Kind: "cron", Repo: "example-org/not-cloned"},
		{Project: "alpha", Service: "web", Kind: "web", Repo: "Example-Org/Alpha", Path: "/src/alpha"},
	}
	if len(s.Links) != len(want) {
		t.Fatalf("links = %+v", s.Links)
	}
	for i := range want {
		if s.Links[i] != want[i] {
			t.Errorf("link %d = %+v, want %+v", i, s.Links[i], want[i])
		}
	}
	if fleet.Projects[1].Environment.Services[0].Kind != "web" {
		t.Error("Build should set Kind on the service itself")
	}
}
