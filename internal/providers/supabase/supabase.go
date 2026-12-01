// Package supabase reads the Supabase settings the standard checks. With a
// personal access token it reads the Management API with GET requests,
// advisors included. Without one, it runs the supabase CLI's read-only
// commands (projects list, backups list, ssl-enforcement get,
// network-restrictions get) under the person's own login. It never runs a
// command that writes: `supabase db advisors --linked` creates a login role,
// so it's out.
package supabase

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/railway"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/ratelimit"
)

const (
	apiBase = "https://api.supabase.com/"
	maxBody = 32 << 20
)

// Fleet is what was read from Supabase.
type Fleet struct {
	Source   string    `json:"source"` // "api" with a token, "cli" with the CLI's login
	Projects []Project `json:"projects"`
}

// Project is one Supabase project.
type Project struct {
	Ref         string    `json:"ref"`
	Name        string    `json:"name"`
	Region      string    `json:"region"`
	Status      string    `json:"status"`
	PGVersion   string    `json:"pgVersion,omitempty"`
	BackupsRead bool      `json:"backupsRead"`
	PITR        *bool     `json:"pitr,omitempty"`
	LastBackup  time.Time `json:"lastBackup,omitempty"`
	SSLEnforced *bool     `json:"sslEnforced,omitempty"`
	OpenToAll   *bool     `json:"openToAll,omitempty"` // network restrictions allow 0.0.0.0/0
	Security    *Lints    `json:"securityAdvisor,omitempty"`
	Performance *Lints    `json:"performanceAdvisor,omitempty"`

	// Read with a token only; nil when unread.
	Disk          *Disk    `json:"disk,omitempty"`
	ReadOnly      *bool    `json:"readOnly,omitempty"`      // the database is in read-only mode
	Compute       *string  `json:"compute,omitempty"`       // the compute add-on, such as "ci_micro"; "" when none is selected
	DatabaseBytes *float64 `json:"databaseBytes,omitempty"` // the postgres database's size, from the metrics scrape
	Metrics       *Metrics `json:"metrics,omitempty"`       // from the metrics scrape

	scrapedAt time.Time // when the first metrics scrape came back
}

// Metrics are the primary database's readings at the time of the scrape.
// The *Total fields count up from the last stats reset, so only the change
// between two runs says what happened in between.
type Metrics struct {
	MemTotalBytes     float64  `json:"memTotalBytes"`
	MemAvailableBytes float64  `json:"memAvailableBytes"`
	SwapTotalBytes    float64  `json:"swapTotalBytes"`
	SwapFreeBytes     float64  `json:"swapFreeBytes"`
	Backends          float64  `json:"backends"`
	MaxConnections    float64  `json:"maxConnections"`
	SlotLagBytes      *float64 `json:"slotLagBytes,omitempty"` // nil: no replication slots
	// Memory the kernel has promised to processes, and the most it will
	// promise. nil when the scrape didn't carry the series.
	CommittedBytes     *float64 `json:"committedBytes,omitempty"`
	CommitLimitBytes   *float64 `json:"commitLimitBytes,omitempty"`
	LongestXactSeconds float64  `json:"longestXactSeconds"`
	WALSizeMB          float64  `json:"walSizeMB"`

	DeadlocksTotal        float64  `json:"deadlocksTotal"`
	RollbacksTotal        float64  `json:"rollbacksTotal"`
	CommitsTotal          float64  `json:"commitsTotal"`
	BlocksHitTotal        float64  `json:"blocksHitTotal"`
	BlocksReadTotal       float64  `json:"blocksReadTotal"`
	TempBytesTotal        float64  `json:"tempBytesTotal"`
	StatementsTotal       float64  `json:"statementsTotal"`
	StatementSecondsTotal float64  `json:"statementSecondsTotal"`
	SwapInPagesTotal      *float64 `json:"swapInPagesTotal,omitempty"` // pages read back from swap since boot; nil when unread
	// Pages read back from swap per second, from a second scrape taken
	// SwapWindow after the first, and the seconds between the two. nil when
	// the second scrape failed or the counter went back (a restart).
	SwapInPerSecond     *float64 `json:"swapInPerSecond,omitempty"`
	SwapInWindowSeconds float64  `json:"swapInWindowSeconds,omitempty"`
}

// SwapWindow is the time between the two metrics scrapes that measure swap
// activity. The counter only says what happened between two readings, and a
// minute is long enough to see a sustained rate. Tests shorten it.
var SwapWindow = time.Minute

// Disk is the database disk's use, and how far autoscale may grow it.
type Disk struct {
	SizeBytes      int64 `json:"sizeBytes"`
	UsedBytes      int64 `json:"usedBytes"`
	AutoscaleMaxGB *int  `json:"autoscaleMaxGB,omitempty"` // nil: Supabase's default
}

// Lints counts an advisor's findings by level, with their titles.
type Lints struct {
	Errors int      `json:"errors"`
	Warns  int      `json:"warns"`
	Infos  int      `json:"infos"`
	Titles []string `json:"titles,omitempty"` // error and warning titles, with counts
}

// DefaultTokenFile is where a token is looked for when none is set.
func DefaultTokenFile() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "deployment-audit", "supabase-token")
}

// Token finds a personal access token: SUPABASE_ACCESS_TOKEN, else the
// token file. It never prints the token, and refuses a file others can read.
func Token(file string) (string, error) {
	if t := strings.TrimSpace(os.Getenv("SUPABASE_ACCESS_TOKEN")); t != "" {
		return t, nil
	}
	if file == "" {
		file = DefaultTokenFile()
	}
	fi, err := os.Stat(file)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("%s can be read by other users; run chmod 600 on it", file)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// Source reads one JSON document: an API path, or the CLI's equivalent.
type Source interface {
	// Get returns the HTTP-like status (200, 404, ...) and the body.
	Get(ctx context.Context, what Request) (int, []byte, error)
	Name() string
}

// Request names one read, with the project it's about.
type Request struct {
	Kind string // projects, backups, ssl, network, security, performance, disk, autoscale, readonly, addons, metrics
	Ref  string
}

// API reads the Management API with a token, GET only.
type API struct {
	Token string
	Base  string
	HTTP  *http.Client
}

// Name implements Source.
func (a *API) Name() string { return "api" }

// Get implements Source.
func (a *API) Get(ctx context.Context, r Request) (int, []byte, error) {
	path := map[string]string{
		"projects":    "v1/projects",
		"backups":     "v1/projects/%s/database/backups",
		"ssl":         "v1/projects/%s/ssl-enforcement",
		"network":     "v1/projects/%s/network-restrictions",
		"security":    "v1/projects/%s/advisors/security",
		"performance": "v1/projects/%s/advisors/performance",
		"disk":        "v1/projects/%s/config/disk/util",
		"autoscale":   "v1/projects/%s/config/disk/autoscale",
		"readonly":    "v1/projects/%s/readonly",
		"addons":      "v1/projects/%s/billing/addons",
		"metrics":     "v1/projects/%s/analytics/endpoints/metrics",
	}[r.Kind]
	if strings.Contains(path, "%s") {
		path = fmt.Sprintf(path, r.Ref)
	}
	base := a.Base
	if base == "" {
		base = apiBase
	}
	hc := a.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 60 * time.Second}
	}
	var status int
	var body []byte
	for attempt := 0; attempt < 2; attempt++ {
		var hdr http.Header
		var err error
		status, hdr, body, err = a.once(ctx, hc, base+path)
		if err != nil {
			return status, nil, fmt.Errorf("supabase: %s: %w", path, err)
		}
		if attempt > 0 || !ratelimit.Retry(ctx, status, hdr) {
			break
		}
	}
	return status, body, nil
}

// once sends one GET and reads the capped answer.
func (a *API) once(ctx context.Context, hc *http.Client, u string) (int, http.Header, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+a.Token)
	resp, err := hc.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil || len(body) > maxBody {
		return resp.StatusCode, nil, nil, errors.New("response too large or unreadable")
	}
	return resp.StatusCode, resp.Header, body, nil
}

// CLI runs the supabase CLI's read-only commands under the person's login.
// Advisors aren't available this way.
type CLI struct {
	run func(ctx context.Context, args []string) ([]byte, error)
}

// Name implements Source.
func (c *CLI) Name() string { return "cli" }

// Get implements Source.
func (c *CLI) Get(ctx context.Context, r Request) (int, []byte, error) {
	args := map[string][]string{
		"projects": {"projects", "list", "-o", "json"},
		"backups":  {"backups", "list", "--project-ref", r.Ref, "-o", "json"},
		"ssl":      {"ssl-enforcement", "get", "--project-ref", r.Ref, "--experimental", "-o", "json"},
		"network":  {"network-restrictions", "get", "--project-ref", r.Ref, "--experimental", "-o", "json"},
	}[r.Kind]
	if args == nil {
		return 404, nil, nil // advisors, disk, compute and metrics need the API
	}
	run := c.run
	if run == nil {
		run = func(ctx context.Context, args []string) ([]byte, error) {
			ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
			defer cancel()
			// The CLI caches the project it's asked about in ./supabase/.temp,
			// so it runs in an empty directory of its own rather than leaving
			// files in someone's repo.
			dir, err := os.MkdirTemp("", "deployment-audit-supabase-")
			if err != nil {
				return nil, err
			}
			defer os.RemoveAll(dir)
			cmd := exec.CommandContext(ctx, "supabase", args...)
			cmd.Dir = dir
			var out, errOut bytes.Buffer
			cmd.Stdout = &out
			cmd.Stderr = &errOut
			if err = cmd.Run(); err != nil {
				msg := strings.TrimSpace(errOut.String())
				if i := strings.IndexByte(msg, '\n'); i >= 0 {
					msg = msg[:i]
				}
				if len(msg) > 200 {
					msg = msg[:200]
				}
				err = fmt.Errorf("%w: %s", err, msg)
			}
			return out.Bytes(), err
		}
	}
	out, err := run(ctx, args)
	if err != nil && ratelimit.Text(err.Error()+string(out)) && ratelimit.PauseText(ctx) {
		out, err = run(ctx, args) // rate limited: once more
	}
	// The CLI may print an update notice before the JSON.
	if i := bytes.IndexAny(out, "[{"); i >= 0 {
		out = out[i:]
	} else {
		if err == nil {
			err = errors.New("no JSON in the output")
		}
		return 0, nil, fmt.Errorf("supabase %s: %w", strings.Join(args[:2], " "), err)
	}
	return 200, out, nil
}

// Collect reads every project the source can see.
func Collect(ctx context.Context, src Source, concurrency int) (*Fleet, []railway.Problem) {
	var problems []railway.Problem
	var mu sync.Mutex
	add := func(scope, msg string) {
		mu.Lock()
		defer mu.Unlock()
		problems = append(problems, railway.Problem{Provider: "supabase", Scope: scope, Message: msg})
	}
	f := &Fleet{Source: src.Name()}
	st, body, err := src.Get(ctx, Request{Kind: "projects"})
	if err != nil || st != 200 {
		add("supabase", fmt.Sprintf("projects not read (HTTP %d): %v", st, err))
		return f, problems
	}
	var raw []struct {
		ID       string `json:"id"`
		Ref      string `json:"ref"`
		Name     string `json:"name"`
		Region   string `json:"region"`
		Status   string `json:"status"`
		Database struct {
			Version string `json:"version"`
		} `json:"database"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		add("supabase", "projects aren't JSON: "+err.Error())
		return f, problems
	}
	f.Projects = make([]Project, len(raw))
	if concurrency < 1 {
		concurrency = 4
	}
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for i, r := range raw {
		ref := r.Ref
		if ref == "" {
			ref = r.ID
		}
		f.Projects[i] = Project{Ref: ref, Name: r.Name, Region: r.Region, Status: r.Status, PGVersion: r.Database.Version}
		wg.Add(1)
		go func(p *Project) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			read(ctx, src, p, add)
		}(&f.Projects[i])
	}
	wg.Wait()
	// The second scrape for swap activity. Each waits for its own first
	// scrape's window before taking a slot, so the waits overlap.
	for i := range f.Projects {
		p := &f.Projects[i]
		if p.Metrics == nil || p.Metrics.SwapInPagesTotal == nil {
			continue
		}
		wg.Add(1)
		go func(p *Project) {
			defer wg.Done()
			wait, cancel := context.WithDeadline(ctx, p.scrapedAt.Add(SwapWindow))
			<-wait.Done()
			cancel()
			if ctx.Err() != nil {
				return
			}
			sem <- struct{}{}
			defer func() { <-sem }()
			readSwapRate(ctx, src, p, add)
		}(p)
	}
	wg.Wait()
	sort.Slice(f.Projects, func(i, j int) bool { return f.Projects[i].Name < f.Projects[j].Name })
	sort.SliceStable(problems, func(i, j int) bool { return problems[i].Scope < problems[j].Scope })
	if src.Name() == "cli" {
		problems = append(problems, railway.Problem{Provider: "supabase", Scope: "supabase",
			Message: "no personal access token (SUPABASE_ACCESS_TOKEN, or " + DefaultTokenFile() + "): advisors not read; the CLI's read-only commands only"})
	}
	return f, problems
}

func read(ctx context.Context, src Source, p *Project, add func(string, string)) {
	scope := "supabase " + p.Name
	if st, body, err := src.Get(ctx, Request{Kind: "backups", Ref: p.Ref}); err == nil && st == 200 {
		var b struct {
			PITR    bool `json:"pitr_enabled"`
			Backups []struct {
				Status     string    `json:"status"`
				InsertedAt time.Time `json:"inserted_at"`
			} `json:"backups"`
		}
		if json.Unmarshal(body, &b) == nil {
			p.BackupsRead, p.PITR = true, &b.PITR
			for _, x := range b.Backups {
				if x.Status == "COMPLETED" && x.InsertedAt.After(p.LastBackup) {
					p.LastBackup = x.InsertedAt
				}
			}
		}
	} else {
		add(scope, fmt.Sprintf("backups not read (HTTP %d) %v", st, err))
	}
	if st, body, err := src.Get(ctx, Request{Kind: "ssl", Ref: p.Ref}); err == nil && st == 200 {
		var s struct {
			Current struct {
				Database bool `json:"database"`
			} `json:"currentConfig"`
		}
		if json.Unmarshal(body, &s) == nil {
			p.SSLEnforced = &s.Current.Database
		}
	}
	if st, body, err := src.Get(ctx, Request{Kind: "network", Ref: p.Ref}); err == nil && st == 200 {
		var n struct {
			Config struct {
				V4 []string `json:"dbAllowedCidrs"`
			} `json:"config"`
		}
		if json.Unmarshal(body, &n) == nil {
			open := len(n.Config.V4) == 0
			for _, c := range n.Config.V4 {
				if c == "0.0.0.0/0" {
					open = true
				}
			}
			p.OpenToAll = &open
		}
	}
	readInfra(ctx, src, p, add)
	for _, kind := range []string{"security", "performance"} {
		st, body, err := src.Get(ctx, Request{Kind: kind, Ref: p.Ref})
		if err != nil || st != 200 {
			if src.Name() == "api" {
				add(scope, fmt.Sprintf("%s advisor not read (HTTP %d; the endpoint is experimental)", kind, st))
			}
			continue
		}
		var l struct {
			Lints []struct {
				Level string `json:"level"`
				Title string `json:"title"`
			} `json:"lints"`
		}
		if json.Unmarshal(body, &l) != nil {
			continue
		}
		out := &Lints{}
		counts := map[string]int{}
		for _, x := range l.Lints {
			switch strings.ToUpper(x.Level) {
			case "ERROR":
				out.Errors++
				counts["error: "+x.Title]++
			case "WARN":
				out.Warns++
				counts["warn: "+x.Title]++
			default:
				out.Infos++
			}
		}
		for t, n := range counts {
			out.Titles = append(out.Titles, fmt.Sprintf("%s (%d)", t, n))
		}
		sort.Strings(out.Titles)
		if kind == "security" {
			p.Security = out
		} else {
			p.Performance = out
		}
	}
}

// readInfra reads the disk, read-only mode, compute size and the metrics
// scrape. The CLI can't, so with it these stay nil.
func readInfra(ctx context.Context, src Source, p *Project, add func(string, string)) {
	scope := "supabase " + p.Name
	get := func(kind string) []byte {
		st, body, err := src.Get(ctx, Request{Kind: kind, Ref: p.Ref})
		if err != nil || st != 200 {
			if src.Name() == "api" {
				add(scope, fmt.Sprintf("%s not read (HTTP %d) %v", kind, st, err))
			}
			return nil
		}
		return body
	}
	if b := get("disk"); b != nil {
		var u struct {
			Metrics struct {
				Size int64 `json:"fs_size_bytes"`
				Used int64 `json:"fs_used_bytes"`
			} `json:"metrics"`
		}
		if json.Unmarshal(b, &u) == nil && u.Metrics.Size > 0 {
			p.Disk = &Disk{SizeBytes: u.Metrics.Size, UsedBytes: u.Metrics.Used}
			if b := get("autoscale"); b != nil {
				var a struct {
					Max *int `json:"max_size_gb"`
				}
				if json.Unmarshal(b, &a) == nil {
					p.Disk.AutoscaleMaxGB = a.Max
				}
			}
		}
	}
	if b := get("readonly"); b != nil {
		var r struct {
			Enabled bool `json:"enabled"`
		}
		if json.Unmarshal(b, &r) == nil {
			p.ReadOnly = &r.Enabled
		}
	}
	if b := get("addons"); b != nil {
		var a struct {
			Selected []struct {
				Type    string `json:"type"`
				Variant struct {
					ID string `json:"id"`
				} `json:"variant"`
			} `json:"selected_addons"`
		}
		if json.Unmarshal(b, &a) == nil {
			c := ""
			for _, x := range a.Selected {
				if x.Type == "compute_instance" {
					c = x.Variant.ID
				}
			}
			p.Compute = &c
		}
	}
	if b := get("metrics"); b != nil {
		p.scrapedAt = time.Now()
		readMetrics(b, p)
	}
}

// readSwapRate scrapes the metrics a second time and turns the change in
// pages read back from swap into a rate.
func readSwapRate(ctx context.Context, src Source, p *Project, add func(string, string)) {
	st, body, err := src.Get(ctx, Request{Kind: "metrics", Ref: p.Ref})
	at := time.Now()
	if err != nil || st != 200 {
		add("supabase "+p.Name, fmt.Sprintf("metrics not read a second time, so swap activity isn't measured (HTTP %d) %v", st, err))
		return
	}
	for _, s := range parseMetrics(body, "node_vmstat_pswpin") {
		if id, ok := s.Labels["supabase_identifier"]; ok && id != p.Ref {
			continue
		}
		d, secs := s.Value-*p.Metrics.SwapInPagesTotal, at.Sub(p.scrapedAt).Seconds()
		if d >= 0 && secs > 0 {
			r := d / secs
			p.Metrics.SwapInPerSecond, p.Metrics.SwapInWindowSeconds = &r, math.Round(secs)
		}
		return
	}
}

// metricFields maps each kept series to where it goes.
var metricFields = map[string]func(*Metrics) *float64{
	"node_memory_MemTotal_bytes":            func(m *Metrics) *float64 { return &m.MemTotalBytes },
	"node_memory_MemAvailable_bytes":        func(m *Metrics) *float64 { return &m.MemAvailableBytes },
	"node_memory_SwapTotal_bytes":           func(m *Metrics) *float64 { return &m.SwapTotalBytes },
	"node_memory_SwapFree_bytes":            func(m *Metrics) *float64 { return &m.SwapFreeBytes },
	"pg_stat_database_num_backends":         func(m *Metrics) *float64 { return &m.Backends },
	"max_connections_connection_count":      func(m *Metrics) *float64 { return &m.MaxConnections },
	"pg_stat_activity_xact_runtime":         func(m *Metrics) *float64 { return &m.LongestXactSeconds },
	"pg_wal_size_mb":                        func(m *Metrics) *float64 { return &m.WALSizeMB },
	"pg_stat_database_deadlocks_total":      func(m *Metrics) *float64 { return &m.DeadlocksTotal },
	"pg_stat_database_xact_rollback_total":  func(m *Metrics) *float64 { return &m.RollbacksTotal },
	"pg_stat_database_xact_commit_total":    func(m *Metrics) *float64 { return &m.CommitsTotal },
	"pg_stat_database_blks_hit_total":       func(m *Metrics) *float64 { return &m.BlocksHitTotal },
	"pg_stat_database_blks_read_total":      func(m *Metrics) *float64 { return &m.BlocksReadTotal },
	"pg_stat_database_temp_bytes_total":     func(m *Metrics) *float64 { return &m.TempBytesTotal },
	"pg_stat_statements_total_queries":      func(m *Metrics) *float64 { return &m.StatementsTotal },
	"pg_stat_statements_total_time_seconds": func(m *Metrics) *float64 { return &m.StatementSecondsTotal },
}

// optionalMetrics maps each kept series that may be missing to where it
// goes; a series the scrape didn't carry stays nil, never zero.
var optionalMetrics = map[string]func(*Metrics) **float64{
	"node_memory_Committed_AS_bytes": func(m *Metrics) **float64 { return &m.CommittedBytes },
	"node_memory_CommitLimit_bytes":  func(m *Metrics) **float64 { return &m.CommitLimitBytes },
	"node_vmstat_pswpin":             func(m *Metrics) **float64 { return &m.SwapInPagesTotal },
}

// readMetrics keeps the series the standard uses, from the project's own
// database (a read replica reports under another identifier).
func readMetrics(b []byte, p *Project) {
	names := []string{"pg_database_size_bytes", "replication_slots_max_lag_bytes"}
	for n := range optionalMetrics {
		names = append(names, n)
	}
	for n := range metricFields {
		names = append(names, n)
	}
	m := &Metrics{}
	seen := false
	for _, s := range parseMetrics(b, names...) {
		if id, ok := s.Labels["supabase_identifier"]; ok && id != p.Ref {
			continue
		}
		switch s.Name {
		case "pg_database_size_bytes":
			if s.Labels["datname"] == "postgres" {
				v := s.Value
				p.DatabaseBytes = &v
			}
		case "replication_slots_max_lag_bytes":
			if !math.IsNaN(s.Value) { // NaN: no slots
				v := s.Value
				m.SlotLagBytes = &v
			}
			seen = true
		default:
			if f, ok := optionalMetrics[s.Name]; ok {
				v := s.Value
				*f(m) = &v
			} else {
				*metricFields[s.Name](m) = s.Value
			}
			seen = true
		}
	}
	if seen {
		p.Metrics = m
	}
}

// sample is one line of a Prometheus scrape.
type sample struct {
	Name   string
	Labels map[string]string
	Value  float64
}

// parseMetrics reads the Prometheus text format and keeps the named series
// only. It skips comments and any line it can't read.
func parseMetrics(b []byte, names ...string) []sample {
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	var out []sample
	for _, line := range strings.Split(string(b), "\n") {
		if line == "" || line[0] == '#' {
			continue
		}
		name, rest := line, ""
		if i := strings.IndexAny(line, "{ "); i >= 0 {
			name, rest = line[:i], line[i:]
		}
		if !want[name] {
			continue
		}
		labels := map[string]string{}
		if strings.HasPrefix(rest, "{") {
			end := strings.LastIndexByte(rest, '}')
			if end < 0 {
				continue
			}
			for _, kv := range strings.Split(rest[1:end], ",") {
				if k, v, ok := strings.Cut(kv, "="); ok {
					labels[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
				}
			}
			rest = rest[end+1:]
		}
		f := strings.Fields(rest)
		if len(f) == 0 {
			continue
		}
		v, err := strconv.ParseFloat(f[0], 64)
		if err != nil {
			continue
		}
		out = append(out, sample{Name: name, Labels: labels, Value: v})
	}
	return out
}
