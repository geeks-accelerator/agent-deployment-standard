package railway

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Options narrows what the collector reads.
type Options struct {
	Environment string // environment name; defaults to "production"
	Workspace   string // workspace name or ID; empty means every workspace
	Project     string // project name or ID; empty means every project
	Concurrency int    // projects read at once; defaults to 6
	// Now anchors the metrics window and the request sample; defaults to time.Now.
	Now time.Time
}

// MetricsDays is the window CPU and memory are read over.
const MetricsDays = 30

// Collect reads the fleet. It returns an error only when nothing could be
// read at all; anything narrower becomes a Problem.
func Collect(ctx context.Context, t Transport, opts Options) (*Fleet, []Problem, error) {
	if opts.Environment == "" {
		opts.Environment = "production"
	}
	if opts.Concurrency < 1 {
		opts.Concurrency = 6
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	c := &collector{t: t, opts: opts}

	var ws struct {
		Me struct {
			Workspaces []struct {
				ID                string `json:"id"`
				Name              string `json:"name"`
				Has2FAEnforcement bool   `json:"has2FAEnforcement"`
				Projects          struct {
					PageInfo struct {
						HasNextPage bool `json:"hasNextPage"`
					} `json:"pageInfo"`
					Edges []struct {
						Node struct {
							ID        string  `json:"id"`
							Name      string  `json:"name"`
							DeletedAt *string `json:"deletedAt"`
						} `json:"node"`
					} `json:"edges"`
				} `json:"projects"`
			} `json:"workspaces"`
		} `json:"me"`
	}
	if err := c.query(ctx, "workspaces", qWorkspaces, nil, &ws); err != nil {
		return nil, nil, fmt.Errorf("listing workspaces: %w", err)
	}

	fleet := &Fleet{Environment: opts.Environment}
	var stubs []Project
	for _, w := range ws.Me.Workspaces {
		if opts.Workspace != "" && opts.Workspace != w.Name && opts.Workspace != w.ID {
			continue
		}
		fleet.Workspaces = append(fleet.Workspaces, Workspace{ID: w.ID, Name: w.Name, TwoFactorEnforced: w.Has2FAEnforcement})
		if w.Projects.PageInfo.HasNextPage {
			c.problem("workspace "+w.Name, "more than 100 projects; only the first 100 were read")
		}
		for _, e := range w.Projects.Edges {
			p := e.Node
			if p.DeletedAt != nil {
				continue
			}
			if opts.Project != "" && opts.Project != p.Name && opts.Project != p.ID {
				continue
			}
			stubs = append(stubs, Project{ID: p.ID, Name: p.Name, WorkspaceID: w.ID})
		}
	}
	if opts.Workspace != "" && len(fleet.Workspaces) == 0 {
		return nil, nil, fmt.Errorf("no workspace named %q", opts.Workspace)
	}

	for i := range fleet.Workspaces {
		w := &fleet.Workspaces[i]
		var pol struct {
			WorkspacePolicy *WorkspacePolicy `json:"workspacePolicy"`
		}
		switch err := c.query(ctx, "workspace "+w.Name, qWorkspacePolicy, map[string]any{"id": w.ID}, &pol); {
		case err != nil:
			c.problem("workspace "+w.Name, "workspace policy: "+err.Error())
		case pol.WorkspacePolicy == nil:
			// Railway answers null when the workspace has no guardrails policies to read.
			c.problem("workspace "+w.Name, "workspace policy isn't available (Railway returned none)")
		default:
			w.Policy = pol.WorkspacePolicy
		}
	}

	fleet.Projects = make([]Project, len(stubs))
	sem := make(chan struct{}, opts.Concurrency)
	var wg sync.WaitGroup
	for i, stub := range stubs {
		wg.Add(1)
		go func(i int, p Project) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			c.project(ctx, &p)
			fleet.Projects[i] = p
		}(i, stub)
	}
	wg.Wait()

	order := map[string]int{}
	for i, w := range fleet.Workspaces {
		order[w.ID] = i
	}
	sort.SliceStable(fleet.Projects, func(i, j int) bool {
		a, b := fleet.Projects[i], fleet.Projects[j]
		if order[a.WorkspaceID] != order[b.WorkspaceID] {
			return order[a.WorkspaceID] < order[b.WorkspaceID]
		}
		return a.Name < b.Name
	})
	sort.SliceStable(c.problems, func(i, j int) bool { return c.problems[i].Scope < c.problems[j].Scope })
	return fleet, c.problems, nil
}

type collector struct {
	t        Transport
	opts     Options
	mu       sync.Mutex
	problems []Problem
}

func (c *collector) problem(scope, msg string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.problems = append(c.problems, Problem{Provider: "railway", Scope: scope, Message: msg})
}

// query runs one query and decodes its data into out. Errors in the
// response fail the query only when no data came back with them.
func (c *collector) query(ctx context.Context, scope, q string, vars map[string]any, out any) error {
	r, err := c.t.Query(ctx, q, vars)
	if err != nil {
		return err
	}
	if len(r.Data) == 0 || string(r.Data) == "null" {
		if len(r.Errors) > 0 {
			return r.Errors[0]
		}
		return errNoData
	}
	if err := json.Unmarshal(r.Data, out); err != nil {
		return fmt.Errorf("decoding response: %w", err)
	}
	for _, e := range r.Errors {
		c.problem(scope, "partial answer: "+e.Message)
	}
	return nil
}

type rawService struct {
	ServiceID               string     `json:"serviceId"`
	ServiceName             string     `json:"serviceName"`
	Builder                 string     `json:"builder"`
	HealthcheckPath         *string    `json:"healthcheckPath"`
	HealthcheckTimeout      *int       `json:"healthcheckTimeout"`
	RestartPolicyType       string     `json:"restartPolicyType"`
	RestartPolicyMaxRetries int        `json:"restartPolicyMaxRetries"`
	DrainingSeconds         *int       `json:"drainingSeconds"`
	OverlapSeconds          *int       `json:"overlapSeconds"`
	NumReplicas             *int       `json:"numReplicas"`
	WatchPatterns           []string   `json:"watchPatterns"`
	StartCommand            *string    `json:"startCommand"`
	RailwayConfigFile       *string    `json:"railwayConfigFile"`
	RootDirectory           *string    `json:"rootDirectory"`
	SleepApplication        *bool      `json:"sleepApplication"`
	CronSchedule            *string    `json:"cronSchedule"`
	NextCronRunAt           *time.Time `json:"nextCronRunAt"`
	ClearanceEffective      bool       `json:"clearanceEffective"`
	Source                  *struct {
		Image *string `json:"image"`
		Repo  *string `json:"repo"`
	} `json:"source"`
	ResolvedFileConfig *struct {
		ConfigFile *string `json:"configFile"`
	} `json:"resolvedFileConfig"`
	Domains struct {
		ServiceDomains []struct {
			Domain string `json:"domain"`
		} `json:"serviceDomains"`
		CustomDomains []struct {
			Domain string `json:"domain"`
			Status *struct {
				Verified          bool    `json:"verified"`
				CertificateStatus string  `json:"certificateStatus"`
				CDNProvider       *string `json:"cdnProvider"`
				DNSRecords        []struct {
					FQDN          string `json:"fqdn"`
					RecordType    string `json:"recordType"`
					RequiredValue string `json:"requiredValue"`
				} `json:"dnsRecords"`
			} `json:"status"`
		} `json:"customDomains"`
	} `json:"domains"`
	ActiveDeployments []struct {
		ID string `json:"id"`
	} `json:"activeDeployments"`
	LatestDeployment *struct {
		ID        string          `json:"id"`
		Status    string          `json:"status"`
		CreatedAt time.Time       `json:"createdAt"`
		Meta      json.RawMessage `json:"meta"`
		Instances []struct {
			Status string `json:"status"`
		} `json:"instances"`
	} `json:"latestDeployment"`
}

type rawEnvironment struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Variables struct {
		Edges []struct {
			Node struct {
				Name      string     `json:"name"`
				ServiceID *string    `json:"serviceId"`
				UpdatedAt *time.Time `json:"updatedAt"`
			} `json:"node"`
		} `json:"edges"`
	} `json:"variables"`
	VolumeInstances struct {
		Edges []struct {
			Node struct {
				ID            string  `json:"id"`
				MountPath     string  `json:"mountPath"`
				ServiceID     *string `json:"serviceId"`
				CurrentSizeMB float64 `json:"currentSizeMB"`
				SizeMB        float64 `json:"sizeMB"`
			} `json:"node"`
		} `json:"edges"`
	} `json:"volumeInstances"`
	ServiceInstances struct {
		Edges []struct {
			Node rawService `json:"node"`
		} `json:"edges"`
	} `json:"serviceInstances"`
}

// project fills in p.Environment, recording what it couldn't read.
func (c *collector) project(ctx context.Context, p *Project) {
	scope := "project " + p.Name
	var raw struct {
		Project struct {
			Environments struct {
				Edges []struct {
					Node rawEnvironment `json:"node"`
				} `json:"edges"`
			} `json:"environments"`
		} `json:"project"`
	}
	if err := c.query(ctx, scope, qProject, map[string]any{"id": p.ID}, &raw); err != nil {
		c.problem(scope, err.Error())
		return
	}
	var env *rawEnvironment
	for i := range raw.Project.Environments.Edges {
		if e := &raw.Project.Environments.Edges[i].Node; e.Name == c.opts.Environment {
			env = e
			break
		}
	}
	if env == nil {
		return // no such environment: reported by the scorecard, not a read failure
	}

	names := map[string][]string{}
	changed := map[string]time.Time{}
	for _, e := range env.Variables.Edges {
		if id := deref(e.Node.ServiceID); id != "" {
			names[id] = append(names[id], e.Node.Name)
			if u := e.Node.UpdatedAt; u != nil && u.After(changed[id]) {
				changed[id] = *u
			}
		}
	}

	out := &Environment{ID: env.ID, Name: env.Name, Services: []ServiceInstance{}, Volumes: []Volume{}}
	for _, e := range env.ServiceInstances.Edges {
		s := convertService(e.Node)
		s.VariableNames = names[s.ServiceID]
		sort.Strings(s.VariableNames)
		if u, ok := changed[s.ServiceID]; ok {
			s.VariablesUpdatedAt = &u
		}
		var tp struct {
			TCPProxies []TCPProxy `json:"tcpProxies"`
		}
		vars := map[string]any{"env": env.ID, "service": s.ServiceID}
		if err := c.query(ctx, p.Name+"/"+s.Name, qTCPProxies, vars, &tp); err != nil {
			c.problem(p.Name+"/"+s.Name, "TCP proxies: "+err.Error())
		} else {
			s.TCPProxies = tp.TCPProxies
		}
		var tr struct {
			DeploymentTriggers struct {
				Edges []struct {
					Node struct {
						Repository  string `json:"repository"`
						Branch      string `json:"branch"`
						CheckSuites bool   `json:"checkSuites"`
						Provider    string `json:"provider"`
					} `json:"node"`
				} `json:"edges"`
			} `json:"deploymentTriggers"`
		}
		if s.SourceRepo != "" {
			tvars := map[string]any{"project": p.ID, "env": env.ID, "service": s.ServiceID}
			if err := c.query(ctx, p.Name+"/"+s.Name, qTriggers, tvars, &tr); err != nil {
				c.problem(p.Name+"/"+s.Name, "deploy trigger: "+err.Error())
			} else {
				for _, e := range tr.DeploymentTriggers.Edges {
					if e.Node.Provider == "github" || e.Node.Provider == "" {
						s.Trigger = &Trigger{Repository: e.Node.Repository, Branch: e.Node.Branch, CheckSuites: e.Node.CheckSuites}
						break
					}
				}
			}
		}
		out.Services = append(out.Services, s)
	}
	sort.Slice(out.Services, func(i, j int) bool { return out.Services[i].Name < out.Services[j].Name })
	c.health(ctx, p, env.ID, out.Services)

	for _, e := range env.VolumeInstances.Edges {
		v := Volume{ID: e.Node.ID, ServiceID: deref(e.Node.ServiceID), MountPath: e.Node.MountPath, UsedMB: e.Node.CurrentSizeMB, LimitMB: e.Node.SizeMB}
		var bs struct {
			List []BackupSchedule `json:"volumeInstanceBackupScheduleList"`
		}
		if err := c.query(ctx, scope, qBackupSchedules, map[string]any{"id": v.ID}, &bs); err != nil {
			c.problem(scope, "backup schedules for "+v.MountPath+": "+err.Error())
			v.BackupSchedules = nil // unknown, not "none"
		} else {
			v.BackupSchedules = append([]BackupSchedule{}, bs.List...)
		}
		out.Volumes = append(out.Volumes, v)
	}
	p.Environment = out
}

func convertService(r rawService) ServiceInstance {
	s := ServiceInstance{
		ServiceID:               r.ServiceID,
		Name:                    r.ServiceName,
		Builder:                 r.Builder,
		HealthcheckPath:         deref(r.HealthcheckPath),
		HealthcheckTimeout:      r.HealthcheckTimeout,
		RestartPolicyType:       r.RestartPolicyType,
		RestartPolicyMaxRetries: r.RestartPolicyMaxRetries,
		DrainingSeconds:         r.DrainingSeconds,
		OverlapSeconds:          r.OverlapSeconds,
		NumReplicas:             r.NumReplicas,
		WatchPatterns:           r.WatchPatterns,
		StartCommand:            deref(r.StartCommand),
		ConfigFileSetting:       deref(r.RailwayConfigFile),
		RootDirectory:           deref(r.RootDirectory),
		CronSchedule:            deref(r.CronSchedule),
		NextCronRunAt:           r.NextCronRunAt,
		RailwayAuth:             r.ClearanceEffective,
		ActiveDeployments:       len(r.ActiveDeployments),
		SettingsSource:          "service settings",
	}
	if r.SleepApplication != nil {
		s.SleepApplication = *r.SleepApplication
	}
	if r.Source != nil {
		s.SourceRepo, s.SourceImage = deref(r.Source.Repo), deref(r.Source.Image)
	}
	if r.ResolvedFileConfig != nil {
		s.ConfigFile = deref(r.ResolvedFileConfig.ConfigFile)
	}
	for _, d := range r.Domains.ServiceDomains {
		s.ServiceDomains = append(s.ServiceDomains, d.Domain)
	}
	for _, d := range r.Domains.CustomDomains {
		cd := CustomDomain{Domain: d.Domain}
		if d.Status != nil {
			cd.Verified, cd.CertificateStatus, cd.CDNProvider = d.Status.Verified, d.Status.CertificateStatus, deref(d.Status.CDNProvider)
			for _, r := range d.Status.DNSRecords {
				if strings.EqualFold(strings.TrimSuffix(r.FQDN, "."), d.Domain) && strings.Contains(r.RecordType, "CNAME") {
					cd.Target = strings.TrimSuffix(r.RequiredValue, ".")
				}
			}
		}
		s.CustomDomains = append(s.CustomDomains, cd)
	}
	if ld := r.LatestDeployment; ld != nil {
		d := &Deployment{ID: ld.ID, Status: ld.Status, CreatedAt: ld.CreatedAt}
		for _, in := range ld.Instances {
			d.Instances = append(d.Instances, in.Status)
		}
		var meta struct {
			Branch          string    `json:"branch"`
			CommitHash      string    `json:"commitHash"`
			CommitAuthor    string    `json:"commitAuthor"`
			ApprovalReason  string    `json:"approvalReason"`
			Repo            string    `json:"repo"`
			ServiceManifest *manifest `json:"serviceManifest"`
		}
		if len(ld.Meta) > 0 && json.Unmarshal(ld.Meta, &meta) == nil {
			d.Branch, d.CommitHash, d.Repo = meta.Branch, meta.CommitHash, meta.Repo
			d.CommitAuthor, d.ApprovalReason = meta.CommitAuthor, meta.ApprovalReason
			if m := meta.ServiceManifest; m != nil {
				for region := range m.Deploy.MultiRegionConfig {
					d.Regions = append(d.Regions, region)
				}
				sort.Strings(d.Regions)
				m.overlay(&s)
			}
		}
		if s.SourceRepo == "" {
			s.SourceRepo = d.Repo
		}
		s.LatestDeployment = d
	}
	s.SourceRepo = strings.TrimSpace(s.SourceRepo)
	return s
}

// manifest is the configuration a deployment actually ran with. Railway's
// service settings can show defaults where a config file or Railway's own
// detection decided otherwise (a Dockerfile build, a health check set in
// railway.json), so the manifest wins wherever it has a value.
type manifest struct {
	Build struct {
		Builder          *string   `json:"builder"`
		BuildEnvironment *string   `json:"buildEnvironment"`
		DockerfilePath   *string   `json:"dockerfilePath"`
		WatchPatterns    *[]string `json:"watchPatterns"`
	} `json:"build"`
	Deploy struct {
		HealthcheckPath         *string                    `json:"healthcheckPath"`
		HealthcheckTimeout      *int                       `json:"healthcheckTimeout"`
		RestartPolicyType       *string                    `json:"restartPolicyType"`
		RestartPolicyMaxRetries *int                       `json:"restartPolicyMaxRetries"`
		DrainingSeconds         *int                       `json:"drainingSeconds"`
		OverlapSeconds          *int                       `json:"overlapSeconds"`
		NumReplicas             *int                       `json:"numReplicas"`
		StartCommand            *string                    `json:"startCommand"`
		CronSchedule            *string                    `json:"cronSchedule"`
		SleepApplication        *bool                      `json:"sleepApplication"`
		MultiRegionConfig       map[string]json.RawMessage `json:"multiRegionConfig"`
	} `json:"deploy"`
}

func (m *manifest) overlay(s *ServiceInstance) {
	s.SettingsSource = "deploy manifest"
	setS := func(dst *string, v *string) {
		if v != nil && *v != "" {
			*dst = *v
		}
	}
	setS(&s.Builder, m.Build.Builder)
	setS(&s.BuildEnvironment, m.Build.BuildEnvironment)
	setS(&s.DockerfilePath, m.Build.DockerfilePath)
	if m.Build.WatchPatterns != nil {
		s.WatchPatterns = *m.Build.WatchPatterns
	}
	d := m.Deploy
	setS(&s.HealthcheckPath, d.HealthcheckPath)
	setS(&s.StartCommand, d.StartCommand)
	setS(&s.CronSchedule, d.CronSchedule)
	if d.HealthcheckTimeout != nil {
		s.HealthcheckTimeout = d.HealthcheckTimeout
	}
	if d.RestartPolicyType != nil && *d.RestartPolicyType != "" {
		if *d.RestartPolicyType != s.RestartPolicyType && d.RestartPolicyMaxRetries == nil {
			s.RestartPolicyMaxRetries = 0 // the setting's retry count belonged to another policy
		}
		s.RestartPolicyType = *d.RestartPolicyType
	}
	if d.RestartPolicyMaxRetries != nil {
		s.RestartPolicyMaxRetries = *d.RestartPolicyMaxRetries
	}
	if d.DrainingSeconds != nil {
		s.DrainingSeconds = d.DrainingSeconds
	}
	if d.OverlapSeconds != nil {
		s.OverlapSeconds = d.OverlapSeconds
	}
	if d.NumReplicas != nil {
		s.NumReplicas = d.NumReplicas
	}
	if d.SleepApplication != nil {
		s.SleepApplication = *d.SleepApplication
	}
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// health reads what's happening in a project's services: crashed
// deployments, CPU and memory, a sample of requests, and estimated usage.
func (c *collector) health(ctx context.Context, p *Project, envID string, svcs []ServiceInstance) {
	scope := "project " + p.Name
	byID := map[string]*ServiceInstance{}
	for i := range svcs {
		byID[svcs[i].ServiceID] = &svcs[i]
	}

	var cr struct {
		Deployments struct {
			Edges []struct {
				Node struct {
					ServiceID string    `json:"serviceId"`
					CreatedAt time.Time `json:"createdAt"`
				} `json:"node"`
			} `json:"edges"`
		} `json:"deployments"`
	}
	if err := c.query(ctx, scope, qCrashed, map[string]any{"project": p.ID, "env": envID}, &cr); err != nil {
		c.problem(scope, "crashed deployments: "+err.Error())
	} else {
		for i := range svcs {
			svcs[i].Crashes = []time.Time{}
		}
		for _, e := range cr.Deployments.Edges {
			if s := byID[e.Node.ServiceID]; s != nil {
				s.Crashes = append(s.Crashes, e.Node.CreatedAt)
			}
		}
	}

	var mr struct {
		Metrics []struct {
			Measurement string `json:"measurement"`
			Tags        struct {
				ServiceID string `json:"serviceId"`
			} `json:"tags"`
			Values []struct {
				Value float64 `json:"value"`
			} `json:"values"`
		} `json:"metrics"`
	}
	start := c.opts.Now.Add(-MetricsDays * 24 * time.Hour).UTC().Format(time.RFC3339)
	if err := c.query(ctx, scope, qMetrics, map[string]any{"project": p.ID, "env": envID, "start": start}, &mr); err != nil {
		c.problem(scope, "metrics: "+err.Error())
	} else {
		for _, m := range mr.Metrics {
			s := byID[m.Tags.ServiceID]
			if s == nil || len(m.Values) == 0 {
				continue // a deleted service, or no samples
			}
			if s.Usage == nil {
				s.Usage = &Usage{Days: MetricsDays}
			}
			vals := make([]float64, len(m.Values))
			for i, v := range m.Values {
				vals[i] = v.Value
			}
			peak, p95 := peakAndP95(vals)
			switch m.Measurement {
			case "CPU_USAGE":
				s.Usage.CPUPeak, s.Usage.CPUP95, s.Usage.Samples = peak, p95, len(vals)
			case "CPU_LIMIT":
				s.Usage.CPULimit = vals[len(vals)-1]
			case "MEMORY_USAGE_GB":
				s.Usage.MemoryPeakGB, s.Usage.MemoryP95GB = peak, p95
			case "MEMORY_LIMIT_GB":
				s.Usage.MemoryLimitGB = vals[len(vals)-1]
			}
		}
	}

	var ur struct {
		EstimatedUsage []struct {
			Measurement    string  `json:"measurement"`
			EstimatedValue float64 `json:"estimatedValue"`
		} `json:"estimatedUsage"`
	}
	if err := c.query(ctx, scope, qUsage, map[string]any{"project": p.ID}, &ur); err != nil {
		c.problem(scope, "estimated usage: "+err.Error())
	} else {
		p.EstimatedUsage = map[string]float64{}
		for _, u := range ur.EstimatedUsage {
			p.EstimatedUsage[u.Measurement] = u.EstimatedValue
		}
	}

	anchor := c.opts.Now.UTC().Format(time.RFC3339)
	before := c.opts.Now.Add(-24 * time.Hour).UTC().Format(time.RFC3339)
	for i := range svcs {
		s := &svcs[i]
		if s.LatestDeployment == nil || len(s.CustomDomains)+len(s.ServiceDomains) == 0 {
			continue
		}
		var hr struct {
			HTTPLogs []struct {
				Timestamp      time.Time `json:"timestamp"`
				HTTPStatus     int       `json:"httpStatus"`
				TotalDuration  float64   `json:"totalDuration"`
				UpstreamErrors string    `json:"upstreamErrors"`
			} `json:"httpLogs"`
		}
		vars := map[string]any{"deployment": s.LatestDeployment.ID, "anchor": anchor, "before": before}
		if err := c.query(ctx, p.Name+"/"+s.Name, qHTTPLogs, vars, &hr); err != nil {
			c.problem(p.Name+"/"+s.Name, "requests: "+err.Error())
			continue
		}
		r := &Requests{Sampled: len(hr.HTTPLogs)}
		durs := make([]float64, 0, len(hr.HTTPLogs))
		for _, l := range hr.HTTPLogs {
			if r.Since.IsZero() || l.Timestamp.Before(r.Since) {
				r.Since = l.Timestamp
			}
			if l.HTTPStatus >= 500 {
				r.ServerErrors++
			}
			if e := strings.TrimSpace(l.UpstreamErrors); e != "" && e != "[]" {
				r.UpstreamErrors++
			}
			durs = append(durs, l.TotalDuration)
		}
		if len(durs) > 0 {
			_, p95 := peakAndP95(durs)
			r.P95Ms = int(p95)
		}
		s.Requests = r
	}
}

// peakAndP95 returns the largest value and the 95th percentile.
func peakAndP95(vals []float64) (float64, float64) {
	s := append([]float64(nil), vals...)
	sort.Float64s(s)
	i := int(0.95*float64(len(s))+0.5) - 1
	if i < 0 {
		i = 0
	}
	return s[len(s)-1], s[i]
}
