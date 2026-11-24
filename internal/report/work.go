package report

import (
	"fmt"
	"sort"
	"strings"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/audit"
)

// Work is what a run leaves to do, counted as jobs instead of findings. A
// finding is one item on one target, so one missing setting on forty zones is
// forty findings; it is one job. Each item's kind of work (audit.Work) says
// how its findings count:
//
//   - repo: one job per project, the pull request its agent opens;
//   - setting: one job per item, applied wherever it's missing;
//   - case: one job per finding, because each needs its own look.
//
// Next-level items are shown and never failed, so they aren't jobs. Nothing
// here is saved: the kinds come from the checklist in code, so any saved run
// can be counted the same way.
type Work struct {
	Cases    []audit.Finding // required failures first
	Settings []ItemGroup     // required first, then the most widespread
	Repos    []RepoJob       // the most required failures first
	Findings int             // every failure and warning, next level included
	Next     int             // of those, the next-level ones left out of the jobs
}

// RepoJob is one project's repo changes: one pull request.
type RepoJob struct {
	Project     string // "" for findings filed under no project
	Required    int
	Recommended int
	IDs         []string // in checklist order
}

// ItemGroup is one item's failures and warnings across the fleet.
type ItemGroup struct {
	ID, Title string
	Level     audit.Level
	Targets   []string
}

// Jobs is the number of jobs left.
func (w Work) Jobs() int { return len(w.Cases) + len(w.Settings) + len(w.Repos) }

// Counts is the jobs by kind, such as "42 cases, 20 settings, 27 repo changes".
func (w Work) Counts() string {
	return fmt.Sprintf("%s, %s, %s", plural(len(w.Cases), "case", "cases"),
		plural(len(w.Settings), "setting", "settings"), plural(len(w.Repos), "repo change", "repo changes"))
}

// Short is the jobs and their kinds, such as "89 jobs: 42 cases, 20 settings,
// 27 repo changes".
func (w Work) Short() string {
	if w.Jobs() == 0 {
		return "no jobs"
	}
	return plural(w.Jobs(), "job", "jobs") + ": " + w.Counts()
}

// Line is the one-line summary every report leads with: Short, then the
// findings behind it.
func (w Work) Line() string {
	if w.Findings == 0 {
		return "No jobs: nothing failed or warned."
	}
	line := fmt.Sprintf("%s. (%s", strings.ToUpper(w.Short()[:1])+w.Short()[1:], plural(w.Findings, "finding", "findings"))
	if w.Next > 0 {
		verb := "aren't"
		if w.Next == 1 {
			verb = "isn't"
		}
		line += fmt.Sprintf("; %s %s counted", plural(w.Next, "next-level finding", "next-level findings"), verb)
	}
	return line + ".)"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// kindOf is an item's kind of work. An ID the checklist no longer has (a
// saved run can hold one) needs a look of its own.
func kindOf(id string) audit.Work {
	if it, ok := audit.ItemFor(id); ok {
		return it.Work
	}
	return audit.Case
}

var levelRank = map[audit.Level]int{audit.Required: 0, audit.Recommended: 1, audit.Next: 2}

// WorkOf counts the jobs in a run's findings. Pass a run's findings, or the
// part of them a report is about (one project's, say).
func WorkOf(findings []audit.Finding) Work {
	var w Work
	settings := map[string]int{}
	repos := map[string]int{}
	seen := map[string]map[string]bool{} // project -> item IDs already listed
	for _, f := range findings {
		if !f.Status.Open() {
			continue
		}
		w.Findings++
		if f.Level == audit.Next {
			w.Next++
			continue
		}
		switch kindOf(f.ID) {
		case audit.RepoChange:
			i, ok := repos[f.Project]
			if !ok {
				i = len(w.Repos)
				repos[f.Project] = i
				w.Repos = append(w.Repos, RepoJob{Project: f.Project})
				seen[f.Project] = map[string]bool{}
			}
			if f.Level == audit.Required {
				w.Repos[i].Required++
			} else {
				w.Repos[i].Recommended++
			}
			if !seen[f.Project][f.ID] {
				seen[f.Project][f.ID] = true
				w.Repos[i].IDs = append(w.Repos[i].IDs, f.ID)
			}
		case audit.Setting:
			i, ok := settings[f.ID]
			if !ok {
				i = len(w.Settings)
				settings[f.ID] = i
				w.Settings = append(w.Settings, ItemGroup{ID: f.ID, Title: f.Title, Level: f.Level})
			}
			w.Settings[i].Targets = append(w.Settings[i].Targets, f.Target())
		default: // a case; a drill below next level would be one too
			w.Cases = append(w.Cases, f)
		}
	}
	sort.SliceStable(w.Cases, func(i, j int) bool {
		a, b := w.Cases[i], w.Cases[j]
		if levelRank[a.Level] != levelRank[b.Level] {
			return levelRank[a.Level] < levelRank[b.Level]
		}
		return a.Status == audit.Fail && b.Status != audit.Fail
	})
	sort.SliceStable(w.Settings, func(i, j int) bool {
		a, b := w.Settings[i], w.Settings[j]
		if levelRank[a.Level] != levelRank[b.Level] {
			return levelRank[a.Level] < levelRank[b.Level]
		}
		return len(a.Targets) > len(b.Targets)
	})
	for i := range w.Repos {
		ids := w.Repos[i].IDs
		sort.SliceStable(ids, func(a, b int) bool { return audit.ItemIndex(ids[a]) < audit.ItemIndex(ids[b]) })
	}
	sort.SliceStable(w.Repos, func(i, j int) bool {
		a, b := w.Repos[i], w.Repos[j]
		if a.Required != b.Required {
			return a.Required > b.Required
		}
		if a.Recommended != b.Recommended {
			return a.Recommended > b.Recommended
		}
		return a.Project < b.Project
	})
	return w
}

// Name is the project a repo job belongs to, as reports print it.
func (j RepoJob) Name() string {
	if j.Project == "" {
		return "(no project)"
	}
	return j.Project
}

// workShown caps each kind's list in the terminal summary.
const workShown = 10

// workText writes the job line and a short form of each kind. On a
// one-project run it is that project's to-do list: what to change in the
// repo, what to ask the owner for, and what to look into.
func workText(w Work) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Work: %s\n", w.Line())
	list := func(title string, parts []string) {
		if len(parts) == 0 {
			return
		}
		if extra := len(parts) - workShown; extra > 0 {
			parts = append(parts[:workShown:workShown], fmt.Sprintf("and %d more", extra))
		}
		fmt.Fprintf(&b, "  %-14s %s\n", title+":", strings.Join(parts, ", "))
	}
	var cases, settings, repos []string
	for _, f := range w.Cases {
		cases = append(cases, f.ID+" "+f.Target())
	}
	for _, g := range w.Settings {
		settings = append(settings, fmt.Sprintf("%s ×%d", g.ID, len(g.Targets)))
	}
	for _, j := range w.Repos {
		if len(w.Repos) == 1 {
			repos = append(repos, j.Name()+" ("+strings.Join(j.IDs, ", ")+")")
			continue
		}
		repos = append(repos, fmt.Sprintf("%s (%d required, %d recommended)", j.Name(), j.Required, j.Recommended))
	}
	list("Cases", cases)
	list("Settings", settings)
	list("Repo changes", repos)
	return b.String()
}
