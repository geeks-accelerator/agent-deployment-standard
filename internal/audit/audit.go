// Package audit scores a snapshot against the Agent Deployment Standard.
// Every check reads the snapshot only; nothing here talks to a provider.
package audit

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/railway"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/repo"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/snapshot"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/version"
)

// SchemaVersion is the results file format. Bump it whenever Results changes
// shape; the history reader keeps reading every version it has written.
//
//  1. Findings carry their item's title, level and fix.
//  2. Each item's text is stored once, under "items"; measurements are added.
const SchemaVersion = 2

// StandardVersion is the STANDARD.md version these checks implement.
const StandardVersion = "0.10"

// Level is how much an item matters.
type Level string

// The levels.
const (
	Required    Level = "required"
	Recommended Level = "recommended"
	Next        Level = "next"
)

// Short is the level as the STANDARD.md checklist writes it.
func (l Level) Short() string {
	switch l {
	case Required:
		return "R"
	case Recommended:
		return "Rec"
	}
	return "N"
}

// Status is one finding's result.
type Status string

// The statuses. A decline in writing counts as met; "not checked" is left
// out of scores and listed instead.
const (
	Pass       Status = "pass"
	Warn       Status = "warn"
	Fail       Status = "fail"
	Declined   Status = "declined"
	NotChecked Status = "not checked"
)

// Open reports whether the status is a failure or a warning: something left
// to do. A decline in writing isn't open, and neither is "not checked".
func (s Status) Open() bool { return s == Fail || s == Warn }

// Work is the kind of work an item's fix takes. It decides how the reports
// count what's left: a failure on forty zones is one setting, not forty jobs.
type Work string

// The kinds of work.
const (
	RepoChange Work = "repo"    // a file in the project's repo changes: one pull request per project
	Setting    Work = "setting" // a provider setting changes: one change, applied wherever it's missing
	Case       Work = "case"    // each finding needs a look of its own
	Drill      Work = "drill"   // practised and recorded by hand
)

// Item is one entry in the standard's checklist.
type Item struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Level     Level    `json:"level"`
	AppliesTo string   `json:"appliesTo"`
	CheckedBy []string `json:"checkedBy"`
	Work      Work     `json:"-"` // looked up from the checklist, never saved: see ItemFor
	Fix       string   `json:"fix,omitempty"`
}

// Scored reports whether the scorecard checks the item itself (score or recorded).
func (i Item) Scored() bool {
	for _, c := range i.CheckedBy {
		if c == "score" || c == "recorded" {
			return true
		}
	}
	return false
}

// Finding is one item checked against one target.
type Finding struct {
	ID      string `json:"id"`
	Level   Level  `json:"level,omitempty"` // from the item; stored once per file since schema 2
	Title   string `json:"title,omitempty"` // likewise
	Project string `json:"project,omitempty"`
	Service string `json:"service,omitempty"`
	Subject string `json:"subject,omitempty"` // a volume's mount path, a workspace, a repo
	Status  Status `json:"status"`
	Reason  string `json:"reason"`
	Value   string `json:"value,omitempty"` // what was seen; never a secret, never time-relative
	Fix     string `json:"fix,omitempty"`
}

// Target names what the finding is about: "project/service:subject".
func (f Finding) Target() string { return target(f.Project, f.Service, f.Subject) }

func target(project, service, subject string) string {
	t := project
	if service != "" {
		t += "/" + service
	}
	if subject != "" {
		if t != "" {
			t += ":"
		}
		t += subject
	}
	return t
}

// Measurement is one number read for a target, such as a volume's used
// percentage. Saved runs keep them, so later runs can show growth and the
// change in running totals. Never a secret, never text.
type Measurement struct {
	Project string  `json:"project,omitempty"`
	Service string  `json:"service,omitempty"`
	Subject string  `json:"subject,omitempty"`
	Name    string  `json:"name"`
	Value   float64 `json:"value"`
}

// SlowStatement is one statement shape from a database's slow-statement log.
type SlowStatement struct {
	Project, Subject, Fingerprint string
	Count                         int
	MaxMs, TotalMs                float64
}

// Target names what the measurement is about, as Finding.Target does.
func (m Measurement) Target() string { return target(m.Project, m.Service, m.Subject) }

// Key identifies a finding across runs.
func (f Finding) Key() string { return f.ID + " · " + f.Target() }

// Count is met out of total for one level.
type Count struct {
	Met   int `json:"met"`
	Total int `json:"total"`
}

func (c Count) String() string {
	if c.Total == 0 {
		return "n/a"
	}
	return fmt.Sprintf("%d of %d", c.Met, c.Total)
}

// Score is the counts per level.
type Score struct {
	Required    Count `json:"required"`
	Recommended Count `json:"recommended"`
	Next        Count `json:"next"`
}

// With returns the score with one more finding counted.
func (s Score) With(f Finding) Score {
	s.add(f)
	return s
}

func (s *Score) add(f Finding) {
	var c *Count
	switch f.Level {
	case Required:
		c = &s.Required
	case Recommended:
		c = &s.Recommended
	default:
		c = &s.Next
	}
	switch f.Status {
	case Pass, Declined:
		c.Met++
		c.Total++
	case Warn, Fail:
		c.Total++
	}
}

// Results is one audit run. It's what --save writes and --history reads.
type Results struct {
	Schema       int              `json:"schema"`
	Tool         string           `json:"tool"`
	Version      string           `json:"version"`
	Standard     string           `json:"standard"`
	TakenAt      time.Time        `json:"takenAt"`
	Environment  string           `json:"environment"`
	Providers    []string         `json:"providers"`
	Fleet        Score            `json:"fleet"`
	Projects     map[string]Score `json:"projects"`
	Findings     []Finding        `json:"findings"`
	Measurements []Measurement    `json:"measurements"`
	// SlowStatements are for this run's HTML report only. They're never
	// written: statement shapes name tables and functions, and saved
	// history is often committed.
	SlowStatements []SlowStatement   `json:"-"`
	CantCheck      []Item            `json:"cantCheck"` // test and review items the scorecard can't see
	Problems       []railway.Problem `json:"problems"`
}

// itemText is an item's text, written once per results file.
type itemText struct {
	Title string `json:"title"`
	Level Level  `json:"level"`
	Fix   string `json:"fix,omitempty"`
}

// results is Results without its JSON methods.
type results Results

// MarshalJSON writes each finding without its item's title, level and fix,
// and writes those once per item under "items". It halves the file.
func (r Results) MarshalJSON() ([]byte, error) {
	out := struct {
		*results
		Items map[string]itemText `json:"items"`
	}{Items: map[string]itemText{}}
	slim := r
	slim.Findings = make([]Finding, len(r.Findings))
	for i, f := range r.Findings {
		if _, ok := out.Items[f.ID]; !ok {
			it := itemByID[f.ID]
			out.Items[f.ID] = itemText{Title: f.Title, Level: f.Level, Fix: it.Fix}
		}
		f.Title, f.Level, f.Fix = "", "", ""
		slim.Findings[i] = f
	}
	out.results = (*results)(&slim)
	return json.Marshal(out)
}

// UnmarshalJSON reads every schema version: findings get their item's text
// back from "items", and a fail or warn gets its fix.
func (r *Results) UnmarshalJSON(b []byte) error {
	var in struct {
		*results
		Items map[string]itemText `json:"items"`
	}
	in.results = (*results)(r)
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	for i := range r.Findings {
		f := &r.Findings[i]
		it, ok := in.Items[f.ID]
		if !ok {
			continue // schema 1: the text is on the finding
		}
		f.Title, f.Level = it.Title, it.Level
		if f.Status.Open() {
			f.Fix = it.Fix
		}
	}
	return nil
}

// Failed reports whether any required item failed: the exit-code-1 rule.
func (r *Results) Failed() bool {
	for _, f := range r.Findings {
		if f.Level == Required && f.Status == Fail {
			return true
		}
	}
	return false
}

// Values are a fleet's own settings for the standard's adjustable items.
// Defaults are the public standard's; a fleet's file overrides them.
type Values struct {
	HealthPaths            []string          `json:"healthPaths,omitempty"` // empty: any path but "/"
	HealthTimeoutMin       int               `json:"healthTimeoutMin"`
	HealthTimeoutMax       int               `json:"healthTimeoutMax"`
	DrainingMin            int               `json:"drainingMin"`
	RestartRetriesMin      int               `json:"restartRetriesMin"`
	AllowedBranches        []string          `json:"allowedBranches"`
	StaleDays              int               `json:"staleDays"`
	ApprovalGraceMinutes   int               `json:"approvalGraceMinutes"`
	StuckMinutes           int               `json:"stuckMinutes"`
	DrillDays              int               `json:"drillDays"`
	AlertCriticalDays      int               `json:"alertCriticalDays"`
	AlertHighDays          int               `json:"alertHighDays"`
	DiskWarnPercent        int               `json:"diskWarnPercent"`         // a volume or database disk this full warns
	DiskFailPercent        int               `json:"diskFailPercent"`         // and this full fails
	CrashLoopCount         int               `json:"crashLoopCount"`          // this many crashed deployments in 7 days fail RW-L7
	ErrorRatePercent       float64           `json:"errorRatePercent"`        // a 5xx share of sampled requests this high warns
	MemoryWarnPercent      int               `json:"memoryWarnPercent"`       // a memory peak this close to the limit warns
	SwapWarnPercent        int               `json:"swapWarnPercent"`         // a Supabase database using this much swap warns
	ConnectionWarnPercent  int               `json:"connectionWarnPercent"`   // this share of max connections in use warns
	SlotLagWarnMB          int               `json:"slotLagWarnMB"`           // a replication slot holding this much WAL warns
	LongTransactionMinutes int               `json:"longTransactionMinutes"`  // a transaction open this long warns
	PublicRepos            []string          `json:"publicRepos,omitempty"`   // "owner/name"; when set, GH-P2 checks visibility against it
	Critical               []string          `json:"critical,omitempty"`      // "project/service"
	SupabaseLinks          map[string]string `json:"supabaseLinks,omitempty"` // Supabase project name -> Railway project, for clones not scanned
	Declines               []CentralDecline  `json:"declines,omitempty"`
}

// CentralDecline is a decline kept outside the project's repo, for a repo
// that isn't cloned where the audit runs.
type CentralDecline struct {
	ID     string `json:"id"`
	Target string `json:"target"` // "project" or "project/service"
	Reason string `json:"reason"`
	Until  string `json:"until,omitempty"` // YYYY-MM-DD; after it, the decline lapses
}

// DefaultValues are the public standard's.
func DefaultValues() Values {
	return Values{
		HealthTimeoutMin: 10, HealthTimeoutMax: 120, DrainingMin: 30, RestartRetriesMin: 10,
		AllowedBranches: []string{"main", "master"}, StaleDays: 180, ApprovalGraceMinutes: 60,
		StuckMinutes: 30, DrillDays: 365, AlertCriticalDays: 7, AlertHighDays: 30,
		DiskWarnPercent: 80, DiskFailPercent: 90, CrashLoopCount: 3, ErrorRatePercent: 1, MemoryWarnPercent: 80,
		SwapWarnPercent: 70, ConnectionWarnPercent: 80, SlotLagWarnMB: 1024, LongTransactionMinutes: 60,
	}
}

// LoadValues reads a values file over the defaults. Fields it leaves out
// keep their defaults.
func LoadValues(path string) (Values, error) {
	v := DefaultValues()
	if path == "" {
		return v, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return v, err
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return v, fmt.Errorf("%s: %w", path, err)
	}
	for _, d := range v.Declines {
		if d.ID == "" || d.Target == "" || strings.TrimSpace(d.Reason) == "" {
			return v, fmt.Errorf("%s: every decline needs an id, a target and a reason", path)
		}
	}
	return v, nil
}

// Recorded holds results entered by hand for what the scorecard can't see,
// such as restore and rollback drills: target, then item ID.
type Recorded map[string]map[string]RecordedResult

// RecordedResult is one recorded drill.
type RecordedResult struct {
	Date string `json:"date"` // YYYY-MM-DD
	Note string `json:"note,omitempty"`
}

// LoadRecorded reads a recorded-results file, or returns nil for "".
func LoadRecorded(path string) (Recorded, error) {
	if path == "" {
		return nil, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r Recorded
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return r, nil
}

// Run scores a snapshot.
func Run(snap *snapshot.Snapshot, v Values, rec Recorded, now time.Time) *Results {
	c := &checker{snap: snap, v: v, rec: rec, now: now.UTC(), repos: map[string]*repo.Repo{}, label: map[string]string{}}
	for i := range snap.Repos {
		c.repos[snap.Repos[i].Path] = &snap.Repos[i]
	}
	for provider, n := range snap.Requests {
		c.measure("", "", "", "api_requests_"+provider, float64(n))
	}
	c.railway()
	c.github()
	c.cloudflare()
	c.supabase()
	c.applyDeclines()

	res := &Results{
		Schema: SchemaVersion, Tool: "deployment-audit", Version: version.Version, Standard: StandardVersion,
		TakenAt: snap.TakenAt, Environment: "", Providers: []string{}, Projects: map[string]Score{},
		Findings: c.findings, Measurements: c.measured, SlowStatements: c.slow, CantCheck: []Item{}, Problems: snap.Problems,
	}
	if snap.Railway != nil {
		res.Environment = snap.Railway.Environment
		res.Providers = append(res.Providers, "railway")
	}
	if snap.GitHub != nil {
		res.Providers = append(res.Providers, "github")
	}
	if snap.Cloudflare != nil {
		res.Providers = append(res.Providers, "cloudflare")
	}
	if snap.Supabase != nil {
		res.Providers = append(res.Providers, "supabase")
	}
	sort.SliceStable(res.Findings, func(i, j int) bool {
		a, b := res.Findings[i], res.Findings[j]
		if a.Project != b.Project {
			return a.Project < b.Project
		}
		if a.Service != b.Service {
			return a.Service < b.Service
		}
		if a.Subject != b.Subject {
			return a.Subject < b.Subject
		}
		return itemOrder[a.ID] < itemOrder[b.ID]
	})
	for _, f := range res.Findings {
		res.Fleet.add(f)
		if f.Project != "" {
			s := res.Projects[f.Project]
			s.add(f)
			res.Projects[f.Project] = s
		}
	}
	for _, it := range Items() {
		if !it.Scored() {
			res.CantCheck = append(res.CantCheck, it)
		}
	}
	if res.Findings == nil {
		res.Findings = []Finding{}
	}
	if res.Measurements == nil {
		res.Measurements = []Measurement{}
	}
	sort.SliceStable(res.Measurements, func(i, j int) bool {
		a, b := res.Measurements[i], res.Measurements[j]
		if a.Target() != b.Target() {
			return a.Target() < b.Target()
		}
		return a.Name < b.Name
	})
	if res.Problems == nil {
		res.Problems = []railway.Problem{}
	}
	return res
}

type checker struct {
	snap     *snapshot.Snapshot
	v        Values
	rec      Recorded
	now      time.Time
	repos    map[string]*repo.Repo
	findings []Finding
	measured []Measurement
	slow     []SlowStatement
	label    map[string]string // project ID -> the name findings use
}

// measure records one number for a target; see Measurement.
func (c *checker) measure(project, service, subject, name string, v float64) {
	c.measured = append(c.measured, Measurement{Project: project, Service: service, Subject: subject, Name: name, Value: v})
}

func (c *checker) add(id, project, service, subject string, st Status, reason, value string) {
	it, ok := itemByID[id]
	if !ok {
		panic("audit: unknown item " + id) // a programming error; the guard tests catch it
	}
	if it.Level == Next && st == Fail {
		st = Warn // next-level items are shown, never failed
	}
	f := Finding{ID: id, Level: it.Level, Title: it.Title, Project: project, Service: service, Subject: subject,
		Status: st, Reason: reason, Value: value}
	if st.Open() {
		f.Fix = it.Fix
	}
	c.findings = append(c.findings, f)
}

// applyDeclines turns failures and warnings into declines where the project
// declined the item in writing: in its repo's stub, or centrally.
func (c *checker) applyDeclines() {
	type decl struct{ reason, where string }
	byProject := map[string][]struct {
		id, service string
		decl
	}{}
	if c.snap.Railway != nil {
		repoProjects := map[string][]string{} // repo path -> projects linked to it
		for _, l := range c.snap.Links {
			if l.Path != "" {
				name := l.Project
				if lbl, ok := c.label[l.ProjectID]; ok {
					name = lbl
				}
				repoProjects[l.Path] = appendUnique(repoProjects[l.Path], name)
			}
		}
		for path, projects := range repoProjects {
			r := c.repos[path]
			if r == nil || r.Stub == nil {
				continue
			}
			for _, d := range r.Stub.Declines {
				for _, p := range projects {
					byProject[p] = append(byProject[p], struct {
						id, service string
						decl
					}{d.ID, d.Service, decl{d.Reason, r.Stub.File}})
				}
			}
		}
	}
	today := c.now.Format("2006-01-02")
	for _, d := range c.v.Declines {
		if d.Until != "" && d.Until < today {
			continue // lapsed
		}
		project, service, _ := strings.Cut(d.Target, "/")
		byProject[project] = append(byProject[project], struct {
			id, service string
			decl
		}{d.ID, service, decl{d.Reason, "central declines"}})
	}
	for i := range c.findings {
		f := &c.findings[i]
		if !f.Status.Open() {
			continue
		}
		for _, d := range byProject[f.Project] {
			if d.id == f.ID && (d.service == "" || d.service == f.Service) {
				f.Status = Declined
				f.Reason = "declined: " + d.reason + " (" + d.where + ")"
				f.Fix = ""
				break
			}
		}
	}
}

func appendUnique(s []string, v string) []string {
	for _, x := range s {
		if x == v {
			return s
		}
	}
	return append(s, v)
}
