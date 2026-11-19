package report

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/audit"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/history"
)

//go:embed report.html.tmpl
var templates embed.FS

var page = template.Must(template.New("report.html.tmpl").Funcs(template.FuncMap{
	"pct": func(c audit.Count) int {
		if c.Total == 0 {
			return 100
		}
		return c.Met * 100 / c.Total
	},
	"cell":  cell,
	"lower": strings.ToLower,
	"date":  func(t time.Time) string { return t.UTC().Format("2006-01-02") },
	"stamp": func(t time.Time) string { return t.UTC().Format("2006-01-02 15:04Z") },
}).ParseFS(templates, "report.html.tmpl"))

type htmlProject struct {
	Name      string
	Score     audit.Score
	Services  []string
	Rows      []htmlRow
	Attention []htmlFinding
	Other     []htmlFinding
}

type htmlRow struct {
	ID, Title string
	Level     audit.Level
	Cells     []audit.Status
}

type htmlFinding struct {
	audit.Finding
	Target   string
	DaysOpen int
	HasAge   bool
}

type htmlData struct {
	R          *audit.Results
	Services   int
	Projects   []htmlProject
	Attention  []htmlFinding
	Fleet      []htmlFinding
	Changes    *history.Diff
	Trend      template.HTML // a small inline SVG, built from numbers only
	TrendRuns  int
	Statuses   []audit.Status
	Levels     []audit.Level
	CantCheck  []audit.Item
	Generated  string
	ProjectSel []string
	ByItem     []ItemGroup
	Capacity   Capacity
}

// HTML writes one self-contained report. runs, when given, adds trends and
// how long each failure has been open; the last run should be r itself or older.
func HTML(w io.Writer, r *audit.Results, runs []*audit.Results) error {
	d := htmlData{R: r, ByItem: ByItem(r), Statuses: []audit.Status{audit.Fail, audit.Warn, audit.Declined, audit.NotChecked, audit.Pass},
		Levels: []audit.Level{audit.Required, audit.Recommended, audit.Next}, CantCheck: r.CantCheck,
		Generated: r.TakenAt.UTC().Format("2006-01-02 15:04Z")}

	open := map[string]time.Time{}
	d.Capacity = CapacityOf(r, nil)
	if len(runs) > 0 {
		past := dedupe(runs, r)
		d.Capacity = CapacityOf(r, previousWithMeasurements(past))
		all := append(append([]*audit.Results{}, past...), r)
		for _, e := range history.Timeline(all) {
			if e.OpenSince != nil {
				open[e.Key] = *e.OpenSince
			}
		}
		if len(past) > 0 {
			diff := history.Compare(past[len(past)-1], r)
			d.Changes = &diff
		}
		d.Trend, d.TrendRuns = trend(all)
	}
	wrap := func(f audit.Finding) htmlFinding {
		h := htmlFinding{Finding: f, Target: f.Target()}
		if t, ok := open[f.Key()]; ok {
			h.DaysOpen, h.HasAge = int(r.TakenAt.Sub(t).Hours()/24), true
		}
		return h
	}

	services := map[string]bool{}
	byProject := map[string]*htmlProject{}
	order := map[string]int{}
	titles := map[string]audit.Item{}
	for i, it := range audit.Items() {
		order[it.ID], titles[it.ID] = i, it
	}
	cells := map[string]map[string]map[string]audit.Status{} // project -> item -> service -> status
	for _, f := range r.Findings {
		if f.Project == "" {
			d.Fleet = append(d.Fleet, wrap(f))
			continue
		}
		p := byProject[f.Project]
		if p == nil {
			p = &htmlProject{Name: f.Project, Score: r.Projects[f.Project]}
			byProject[f.Project] = p
			cells[f.Project] = map[string]map[string]audit.Status{}
		}
		if f.Status == audit.Fail || f.Status == audit.Warn {
			p.Attention = append(p.Attention, wrap(f))
			if f.Level == audit.Required && f.Status == audit.Fail {
				d.Attention = append(d.Attention, wrap(f))
			}
		}
		if f.Service == "" || f.Subject != "" {
			p.Other = append(p.Other, wrap(f))
			continue
		}
		services[f.Project+"/"+f.Service] = true
		if cells[f.Project][f.ID] == nil {
			cells[f.Project][f.ID] = map[string]audit.Status{}
		}
		cells[f.Project][f.ID][f.Service] = f.Status
		if !contains(p.Services, f.Service) {
			p.Services = append(p.Services, f.Service)
		}
	}
	d.Services = len(services)
	for _, name := range projectNames(r) {
		p := byProject[name]
		sort.Strings(p.Services)
		var ids []string
		for id := range cells[name] {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return order[ids[i]] < order[ids[j]] })
		for _, id := range ids {
			row := htmlRow{ID: id, Title: titles[id].Title, Level: titles[id].Level}
			for _, s := range p.Services {
				row.Cells = append(row.Cells, cells[name][id][s])
			}
			p.Rows = append(p.Rows, row)
		}
		d.Projects = append(d.Projects, *p)
		d.ProjectSel = append(d.ProjectSel, name)
	}
	sort.SliceStable(d.Attention, func(i, j int) bool { return d.Attention[i].DaysOpen > d.Attention[j].DaysOpen })
	return page.Execute(w, d)
}

// dedupe drops a final run that is r itself, so the trend doesn't count it twice.
func dedupe(runs []*audit.Results, r *audit.Results) []*audit.Results {
	if n := len(runs); n > 0 && runs[n-1].TakenAt.Equal(r.TakenAt) {
		return runs[:n-1]
	}
	return runs
}

// trend draws the required score, as a percentage, across runs.
func trend(runs []*audit.Results) (template.HTML, int) {
	if len(runs) < 2 {
		return "", len(runs)
	}
	const w, h = 240.0, 48.0
	var pts []string
	for i, r := range runs {
		pct := 100.0
		if c := r.Fleet.Required; c.Total > 0 {
			pct = float64(c.Met) * 100 / float64(c.Total)
		}
		x := float64(i) * w / float64(len(runs)-1)
		y := h - pct*h/100
		pts = append(pts, fmt.Sprintf("%.1f,%.1f", x, y))
	}
	svg := fmt.Sprintf(`<svg class="trend" viewBox="-2 -2 %.0f %.0f" width="%.0f" height="%.0f" role="img" aria-label="Required score across %d runs"><polyline fill="none" stroke="currentColor" stroke-width="2" points="%s"/></svg>`,
		w+4, h+4, w+4, h+4, len(runs), strings.Join(pts, " "))
	return template.HTML(svg), len(runs) // built only from numbers formatted above
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
