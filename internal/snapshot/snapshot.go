// Package snapshot joins what each provider collector read into one record,
// and links services to the local clones they deploy from.
package snapshot

import (
	"sort"
	"strings"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/classify"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/cloudflare"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/github"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/railway"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/supabase"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/repo"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/version"
)

// Snapshot is one read of the fleet. `deployment-audit --snapshot` prints it
// as JSON; the scorecard scores it.
type Snapshot struct {
	Tool       string            `json:"tool"`
	Version    string            `json:"version"`
	TakenAt    time.Time         `json:"takenAt"`
	Railway    *railway.Fleet    `json:"railway,omitempty"`
	GitHub     *github.Fleet     `json:"github,omitempty"`
	Cloudflare *cloudflare.Fleet `json:"cloudflare,omitempty"`
	Supabase   *supabase.Fleet   `json:"supabase,omitempty"`
	Repos      []repo.Repo       `json:"repos"`
	Links      []Link            `json:"links"`
	Problems   []railway.Problem `json:"problems"`
	// Requests is how many API requests each provider was sent for this
	// snapshot, so heavy use shows next to the providers' rate limits.
	Requests map[string]int `json:"requests,omitempty"`
}

// Link ties a Railway service to the GitHub repo it deploys from and, when
// one was found, its local clone.
type Link struct {
	ProjectID string `json:"projectId,omitempty"`
	Project   string `json:"project"`
	Service   string `json:"service"`
	Kind      string `json:"kind"`
	Repo      string `json:"repo,omitempty"` // "owner/name"; empty for image-based or uploaded services
	Path      string `json:"path,omitempty"` // local clone; empty when none was found
}

// Build classifies every service and links it to its clone.
func Build(fleet *railway.Fleet, repos []repo.Repo, problems []railway.Problem, now time.Time) *Snapshot {
	s := &Snapshot{
		Tool:     "deployment-audit",
		Version:  version.Version,
		TakenAt:  now.UTC(),
		Railway:  fleet,
		Repos:    repos,
		Links:    []Link{},
		Problems: problems,
	}
	if s.Repos == nil {
		s.Repos = []repo.Repo{}
	}
	if s.Problems == nil {
		s.Problems = []railway.Problem{}
	}
	byRemote := map[string]string{}
	for _, r := range repos {
		if r.Remote != "" {
			key := strings.ToLower(r.Remote)
			if _, seen := byRemote[key]; !seen { // the first clone found wins; Discover returns them sorted
				byRemote[key] = r.Path
			}
		}
	}
	if fleet == nil {
		return s
	}
	for pi := range fleet.Projects {
		p := &fleet.Projects[pi]
		if p.Environment == nil {
			continue
		}
		for si := range p.Environment.Services {
			svc := &p.Environment.Services[si]
			svc.Kind = classify.Railway(*svc)
			s.Links = append(s.Links, Link{
				ProjectID: p.ID, Project: p.Name, Service: svc.Name, Kind: svc.Kind,
				Repo: svc.SourceRepo, Path: byRemote[strings.ToLower(svc.SourceRepo)],
			})
		}
	}
	sort.SliceStable(s.Links, func(i, j int) bool {
		if s.Links[i].Project != s.Links[j].Project {
			return s.Links[i].Project < s.Links[j].Project
		}
		return s.Links[i].Service < s.Links[j].Service
	})
	return s
}
