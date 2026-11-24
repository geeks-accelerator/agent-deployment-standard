package report

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/audit"
)

// cell is a status as a grid symbol.
func cell(s audit.Status) string {
	switch s {
	case audit.Pass:
		return "✓"
	case audit.Fail:
		return "✗"
	case audit.Warn:
		return "⚠"
	case audit.Declined:
		return "declined"
	case audit.NotChecked:
		return "?"
	}
	return ""
}

// projectNames returns the projects with findings, sorted.
func projectNames(r *audit.Results) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range r.Findings {
		if f.Project != "" && !seen[f.Project] {
			seen[f.Project] = true
			out = append(out, f.Project)
		}
	}
	sort.Strings(out)
	return out
}

// Matrix writes the Markdown status page: a score table, then one grid of
// items × services per project, with every failure and warning spelled out.
func Matrix(w io.Writer, r *audit.Results, command string) {
	ref := "v" + r.Version
	fmt.Fprintf(w, "# Deployment status\n\n")
	fmt.Fprintf(w, "Scored against the [Agent Deployment Standard](https://github.com/geeks-accelerator/agent-deployment-standard/blob/%s/STANDARD.md) %s by deployment-audit v%s on %s (%s environment).\n\n",
		ref, r.Standard, r.Version, r.TakenAt.UTC().Format("2006-01-02 15:04Z"), r.Environment)
	if command != "" {
		fmt.Fprintf(w, "Regenerate: `%s`\n\n", command)
	}
	fmt.Fprintf(w, "**Fleet:** required %s, recommended %s, next level %s.\n\n", r.Fleet.Required, r.Fleet.Recommended, r.Fleet.Next)

	workMatrix(w, WorkOf(r.Findings))

	fmt.Fprintf(w, "## Projects\n\n")
	fmt.Fprintln(w, "| Project | Required | Recommended | Next level |")
	fmt.Fprintln(w, "|---|---|---|---|")
	for _, p := range projectNames(r) {
		s := r.Projects[p]
		fmt.Fprintf(w, "| [%s](#%s) | %s | %s | %s |\n", p, anchor(p), s.Required, s.Recommended, s.Next)
	}
	fmt.Fprintln(w)

	// Like each project's "To look at" list, this leaves out what passed.
	var fleetLevel []audit.Finding
	for _, f := range r.Findings {
		if f.Project == "" && f.Status != audit.Pass {
			fleetLevel = append(fleetLevel, f)
		}
	}
	if len(fleetLevel) > 0 {
		fmt.Fprintln(w, "## Fleet-wide")
		fmt.Fprintln(w)
		for _, f := range fleetLevel {
			fmt.Fprintf(w, "- %s **%s** %s (%s, %s): %s\n", cell(f.Status), f.ID, f.Target(), f.Status, f.Level, f.Reason)
		}
		fmt.Fprintln(w)
	}

	for _, p := range projectNames(r) {
		var svcs []string
		seen := map[string]bool{}
		rows := map[string]map[string]audit.Status{}
		var ids []string
		var other, attention []audit.Finding
		for _, f := range r.Findings {
			if f.Project != p {
				continue
			}
			if f.Status != audit.Pass {
				attention = append(attention, f)
			}
			if f.Service == "" || f.Subject != "" {
				other = append(other, f)
				continue
			}
			if !seen[f.Service] {
				seen[f.Service] = true
				svcs = append(svcs, f.Service)
			}
			if rows[f.ID] == nil {
				rows[f.ID] = map[string]audit.Status{}
				ids = append(ids, f.ID)
			}
			rows[f.ID][f.Service] = f.Status
		}
		sort.Strings(svcs)
		sort.SliceStable(ids, func(i, j int) bool { return audit.ItemIndex(ids[i]) < audit.ItemIndex(ids[j]) })

		s := r.Projects[p]
		fmt.Fprintf(w, "## %s\n\nRequired %s, recommended %s, next level %s.\n\n", p, s.Required, s.Recommended, s.Next)
		if len(svcs) > 0 {
			fmt.Fprintf(w, "| Item | %s |\n|---|%s\n", strings.Join(svcs, " | "), strings.Repeat("---|", len(svcs)))
			for _, id := range ids {
				var cells []string
				for _, sv := range svcs {
					cells = append(cells, cell(rows[id][sv]))
				}
				it, _ := audit.ItemFor(id)
				fmt.Fprintf(w, "| %s %s | %s |\n", id, it.Title, strings.Join(cells, " | "))
			}
			fmt.Fprintln(w)
		}
		if len(attention) > 0 {
			fmt.Fprintln(w, "To look at:")
			fmt.Fprintln(w)
			for _, f := range attention {
				fmt.Fprintf(w, "- %s **%s** %s (%s, %s): %s\n", cell(f.Status), f.ID, f.Target(), f.Status, f.Level, f.Reason)
			}
			fmt.Fprintln(w)
		}
	}

	if len(r.CantCheck) > 0 {
		fmt.Fprintln(w, "## What the scorecard can't check")
		fmt.Fprintln(w)
		for _, it := range r.CantCheck {
			fmt.Fprintf(w, "- **%s** %s (%s, checked by %s)\n", it.ID, it.Title, it.Level, strings.Join(it.CheckedBy, ", "))
		}
		fmt.Fprintln(w)
	}
	fmt.Fprintln(w, "Legend: ✓ pass, ✗ fail, ⚠ warning, declined = declined in writing, ? = not checked, blank = doesn't apply.")
}

// workMatrix writes the status page's "Work to do" section: the jobs left,
// cases first because they're the ones that can be urgent.
func workMatrix(w io.Writer, work Work) {
	fmt.Fprintf(w, "## Work to do\n\n%s\n\n", work.Line())
	if len(work.Cases) > 0 {
		fmt.Fprintf(w, "### Cases (%d): each needs a look\n\n", len(work.Cases))
		for _, f := range work.Cases {
			fmt.Fprintf(w, "- %s **%s** %s (%s): %s\n", cell(f.Status), f.ID, f.Target(), f.Level, f.Reason)
		}
		fmt.Fprintln(w)
	}
	if len(work.Settings) > 0 {
		fmt.Fprintf(w, "### Settings (%d): one change, many places\n\n", len(work.Settings))
		fmt.Fprintln(w, "| Item | Level | Places |")
		fmt.Fprintln(w, "|---|---|---|")
		for _, g := range work.Settings {
			fmt.Fprintf(w, "| %s %s | %s | %d |\n", g.ID, g.Title, g.Level, len(g.Targets))
		}
		fmt.Fprintln(w)
	}
	if len(work.Repos) > 0 {
		fmt.Fprintf(w, "### Repo changes (%d): one pull request per project\n\n", len(work.Repos))
		fmt.Fprintln(w, "| Project | Required | Recommended | Items |")
		fmt.Fprintln(w, "|---|---|---|---|")
		for _, j := range work.Repos {
			name := j.Name()
			if j.Project != "" {
				name = fmt.Sprintf("[%s](#%s)", j.Project, anchor(j.Project))
			}
			fmt.Fprintf(w, "| %s | %d | %d | %s |\n", name, j.Required, j.Recommended, strings.Join(j.IDs, ", "))
		}
		fmt.Fprintln(w)
	}
}

func anchor(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteRune('-')
		}
	}
	return b.String()
}
