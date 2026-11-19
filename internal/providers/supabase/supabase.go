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
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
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
	Kind string // projects, backups, ssl, network, security, performance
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
		return 404, nil, nil // advisors need the API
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
