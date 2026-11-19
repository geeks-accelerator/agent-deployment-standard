// Package report renders audit results: text for the terminal, Markdown for
// agents, and one self-contained HTML file for people.
package report

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/audit"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/history"
)

// Text writes the terminal report. verbose adds the passing items.
func Text(w io.Writer, r *audit.Results, verbose bool) {
	projects := len(r.Projects)
	services := map[string]bool{}
	for _, f := range r.Findings {
		if f.Service != "" {
			services[f.Project+"/"+f.Service] = true
		}
	}
	fmt.Fprintf(w, "Agent Deployment Standard %s: %s, %d projects, %d services  (deployment-audit v%s, %s)\n",
		r.Standard, r.Environment, projects, len(services), r.Version, r.TakenAt.UTC().Format("2006-01-02T15:04Z"))

	group := func(title string, keep func(audit.Finding) bool) {
		var fs []audit.Finding
		for _, f := range r.Findings {
			if keep(f) {
				fs = append(fs, f)
			}
		}
		if len(fs) == 0 {
			return
		}
		fmt.Fprintf(w, "\n%s (%d)\n", title, len(fs))
		for _, f := range fs {
			fmt.Fprintf(w, "  %-8s %-6s %-48s %s\n", label(f.Status), f.ID, trunc(f.Target(), 48), f.Reason)
		}
	}
	group("Required", func(f audit.Finding) bool { return f.Level == audit.Required && f.Status == audit.Fail })
	group("Required warnings", func(f audit.Finding) bool { return f.Level == audit.Required && f.Status == audit.Warn })
	group("Recommended", func(f audit.Finding) bool {
		return f.Level == audit.Recommended && (f.Status == audit.Fail || f.Status == audit.Warn)
	})
	group("Next level", func(f audit.Finding) bool { return f.Level == audit.Next && f.Status == audit.Warn })
	group("Declined in writing", func(f audit.Finding) bool { return f.Status == audit.Declined })
	if verbose {
		group("Passing", func(f audit.Finding) bool { return f.Status == audit.Pass })
	}
	notChecked(w, r)

	fmt.Fprintf(w, "\nScore: required %s, recommended %s, next level %s\n", r.Fleet.Required, r.Fleet.Recommended, r.Fleet.Next)
	if groups := ByItem(r); len(groups) > 0 {
		var parts []string
		for i, g := range groups {
			if i == 10 {
				break
			}
			parts = append(parts, fmt.Sprintf("%s ×%d", g.ID, len(g.Targets)))
		}
		fmt.Fprintf(w, "Most common: %s\n", strings.Join(parts, ", "))
	}

	if len(r.Projects) > 0 {
		names := make([]string, 0, len(r.Projects))
		for n := range r.Projects {
			names = append(names, n)
		}
		sort.Strings(names)
		fmt.Fprintf(w, "\n  %-28s %-12s %-12s %s\n", "project", "required", "recommended", "next")
		for _, n := range names {
			s := r.Projects[n]
			fmt.Fprintf(w, "  %-28s %-12s %-12s %s\n", trunc(n, 28), s.Required, s.Recommended, s.Next)
		}
	}
	if len(r.CantCheck) > 0 {
		var ids []string
		for _, it := range r.CantCheck {
			ids = append(ids, it.ID+" ("+strings.Join(it.CheckedBy, ", ")+")")
		}
		fmt.Fprintf(w, "\nThe scorecard can't see these; check them in tests or review: %s\n", strings.Join(ids, ", "))
	}
	if len(r.Problems) > 0 {
		fmt.Fprintf(w, "\n%d things couldn't be read:\n", len(r.Problems))
		for _, p := range r.Problems {
			fmt.Fprintf(w, "  %s: %s\n", p.Scope, p.Message)
		}
	}
}

// notChecked collapses "not checked" findings that share an item and a
// reason into one line with a count, so a missing token doesn't bury the report.
func notChecked(w io.Writer, r *audit.Results) {
	type key struct{ id, reason string }
	counts := map[key]int{}
	first := map[key]string{}
	var order []key
	for _, f := range r.Findings {
		if f.Status != audit.NotChecked {
			continue
		}
		k := key{f.ID, f.Reason}
		if counts[k] == 0 {
			order = append(order, k)
			first[k] = f.Target()
		}
		counts[k]++
	}
	if len(order) == 0 {
		return
	}
	total := 0
	for _, n := range counts {
		total += n
	}
	fmt.Fprintf(w, "\nNot checked (%d)\n", total)
	for _, k := range order {
		where := first[k]
		if counts[k] > 1 {
			where = fmt.Sprintf("×%d", counts[k])
		}
		fmt.Fprintf(w, "  %-8s %-6s %-48s %s\n", "NOT CHK", k.id, trunc(where, 48), k.reason)
	}
}

// CompareText writes what changed since a previous run.
func CompareText(w io.Writer, prev *audit.Results, d history.Diff) {
	fmt.Fprintf(w, "Since %s:\n", prev.TakenAt.UTC().Format("2006-01-02T15:04Z"))
	list := func(title string, fs []audit.Finding) {
		if len(fs) == 0 {
			return
		}
		fmt.Fprintf(w, "\n%s (%d)\n", title, len(fs))
		for _, f := range fs {
			fmt.Fprintf(w, "  %-8s %-6s %-48s %s\n", label(f.Status), f.ID, trunc(f.Target(), 48), f.Reason)
		}
	}
	list("Fixed", d.Fixed)
	list("New failures and warnings", d.New)
	list("Still failing, changed", d.Changed)
	list("Gone (the target no longer exists)", d.Gone)
	newTargets := 0
	for _, f := range d.NowApply {
		if f.Status == audit.Pass || f.Status == audit.Declined {
			newTargets++
		}
	}
	fmt.Fprintf(w, "\n%d unchanged; %d new findings for new targets passed.\n", d.Unchanged, newTargets)
}

// HistoryText writes the open findings, oldest first, and recent fixes.
func HistoryText(w io.Writer, runs []*audit.Results, entries []history.Entry, project string) {
	if len(runs) == 0 {
		fmt.Fprintln(w, "No saved runs.")
		return
	}
	last := runs[len(runs)-1].TakenAt
	fmt.Fprintf(w, "%d saved runs, %s to %s\n", len(runs), runs[0].TakenAt.UTC().Format("2006-01-02"), last.UTC().Format("2006-01-02"))
	var open, fixed []history.Entry
	for _, e := range entries {
		if project != "" && e.Latest.Project != project {
			continue
		}
		if e.Gone {
			continue
		}
		if e.OpenSince != nil {
			open = append(open, e)
		} else if e.FixedAt != nil {
			fixed = append(fixed, e)
		}
	}
	rank := map[audit.Level]int{audit.Required: 0, audit.Recommended: 1, audit.Next: 2}
	sort.SliceStable(open, func(i, j int) bool {
		a, b := open[i], open[j]
		if !a.OpenSince.Equal(*b.OpenSince) {
			return a.OpenSince.Before(*b.OpenSince)
		}
		if rank[a.Latest.Level] != rank[b.Latest.Level] {
			return rank[a.Latest.Level] < rank[b.Latest.Level]
		}
		return a.Latest.Status == audit.Fail && b.Latest.Status != audit.Fail
	})
	sort.SliceStable(fixed, func(i, j int) bool { return fixed[i].FixedAt.After(*fixed[j].FixedAt) })
	fmt.Fprintf(w, "\nOpen (%d), oldest first\n", len(open))
	for _, e := range open {
		reg := ""
		if e.Regressions > 0 {
			reg = fmt.Sprintf(", came back %dx", e.Regressions)
		}
		fmt.Fprintf(w, "  %-8s %-6s %-48s open %d days (since %s%s)\n", label(e.Latest.Status), e.Latest.ID, trunc(e.Latest.Target(), 48),
			e.DaysOpen(last), e.OpenSince.UTC().Format("2006-01-02"), reg)
	}
	fmt.Fprintf(w, "\nFixed (%d), newest first\n", len(fixed))
	for _, e := range fixed {
		fmt.Fprintf(w, "  %-8s %-6s %-48s fixed %s\n", "FIXED", e.Latest.ID, trunc(e.Latest.Target(), 48), e.FixedAt.UTC().Format("2006-01-02"))
	}
}

// ItemGroup is one item's failures and warnings across the fleet.
type ItemGroup struct {
	ID, Title string
	Level     audit.Level
	Targets   []string
}

// ByItem groups failures and warnings by item: required first, then the
// most widespread.
func ByItem(r *audit.Results) []ItemGroup {
	idx := map[string]int{}
	var out []ItemGroup
	for _, f := range r.Findings {
		if f.Status != audit.Fail && f.Status != audit.Warn {
			continue
		}
		if f.Level == audit.Next {
			continue
		}
		i, ok := idx[f.ID]
		if !ok {
			i = len(out)
			idx[f.ID] = i
			out = append(out, ItemGroup{ID: f.ID, Title: f.Title, Level: f.Level})
		}
		out[i].Targets = append(out[i].Targets, f.Target())
	}
	rank := map[audit.Level]int{audit.Required: 0, audit.Recommended: 1, audit.Next: 2}
	sort.SliceStable(out, func(i, j int) bool {
		if rank[out[i].Level] != rank[out[j].Level] {
			return rank[out[i].Level] < rank[out[j].Level]
		}
		return len(out[i].Targets) > len(out[j].Targets)
	})
	return out
}

func label(s audit.Status) string {
	switch s {
	case audit.NotChecked:
		return "NOT CHK"
	case audit.Declined:
		return "DECLINED"
	}
	return strings.ToUpper(string(s))
}

func trunc(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}
