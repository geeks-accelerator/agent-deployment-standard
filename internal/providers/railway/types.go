package railway

import "time"

// Fleet is everything the collector read for one environment name
// (usually "production") across every workspace the login can see.
type Fleet struct {
	Environment string      `json:"environment"`
	Workspaces  []Workspace `json:"workspaces"`
	Projects    []Project   `json:"projects"`
}

// Workspace is a Railway workspace.
type Workspace struct {
	ID                string           `json:"id"`
	Name              string           `json:"name"`
	TwoFactorEnforced bool             `json:"twoFactorEnforced"`
	Policy            *WorkspacePolicy `json:"policy,omitempty"` // nil when it couldn't be read
}

// WorkspacePolicy holds the workspace guardrails the standard checks.
type WorkspacePolicy struct {
	RestrictPublicTCPProxies bool `json:"restrictPublicTcpProxies"`
}

// Project is a Railway project and its environment of interest.
type Project struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	WorkspaceID string       `json:"workspaceId"`
	Environment *Environment `json:"environment,omitempty"` // nil when the project has no such environment
	// EstimatedUsage is Railway's estimate of this month's usage, by
	// measurement (CPU_USAGE in vCPU-minutes, MEMORY_USAGE_GB and
	// DISK_USAGE_GB in GB-minutes, NETWORK_TX_GB in GB); nil when unread.
	EstimatedUsage map[string]float64 `json:"estimatedUsage,omitempty"`
}

// Environment is one environment of a project.
type Environment struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Services []ServiceInstance `json:"services"`
	Volumes  []Volume          `json:"volumes"`
}

// ServiceInstance is a service's settings in one environment.
type ServiceInstance struct {
	ServiceID string `json:"serviceId"`
	Name      string `json:"name"`
	Kind      string `json:"kind,omitempty"` // set by the classifier

	SourceRepo        string `json:"sourceRepo,omitempty"`  // "owner/name" on GitHub
	SourceImage       string `json:"sourceImage,omitempty"` // a container image
	RootDirectory     string `json:"rootDirectory,omitempty"`
	ConfigFile        string `json:"configFile,omitempty"`        // the json/toml config file Railway read for the latest deploy
	ConfigFileSetting string `json:"configFileSetting,omitempty"` // the dashboard's Config File Path

	// SettingsSource says where the settings below came from: "deploy
	// manifest" (what the latest deployment ran with) or "service settings".
	SettingsSource string `json:"settingsSource"`

	Builder                 string     `json:"builder"`
	BuildEnvironment        string     `json:"buildEnvironment,omitempty"`
	DockerfilePath          string     `json:"dockerfilePath,omitempty"`
	WatchPatterns           []string   `json:"watchPatterns,omitempty"`
	StartCommand            string     `json:"startCommand,omitempty"`
	HealthcheckPath         string     `json:"healthcheckPath,omitempty"`
	HealthcheckTimeout      *int       `json:"healthcheckTimeout,omitempty"`
	RestartPolicyType       string     `json:"restartPolicyType"`
	RestartPolicyMaxRetries int        `json:"restartPolicyMaxRetries"`
	DrainingSeconds         *int       `json:"drainingSeconds,omitempty"`
	OverlapSeconds          *int       `json:"overlapSeconds,omitempty"`
	NumReplicas             *int       `json:"numReplicas,omitempty"`
	CronSchedule            string     `json:"cronSchedule,omitempty"`
	NextCronRunAt           *time.Time `json:"nextCronRunAt,omitempty"`
	SleepApplication        bool       `json:"sleepApplication"`
	RailwayAuth             bool       `json:"railwayAuth"` // Railway Authentication protects its HTTP domains

	CustomDomains  []CustomDomain `json:"customDomains,omitempty"`
	ServiceDomains []string       `json:"serviceDomains,omitempty"` // *.up.railway.app
	TCPProxies     []TCPProxy     `json:"tcpProxies,omitempty"`
	VariableNames  []string       `json:"variableNames,omitempty"` // names only, never values
	// VariablesUpdatedAt is when this service's variables last changed.
	// Railway captures variables per deployment, so a later change waits for a redeploy.
	VariablesUpdatedAt *time.Time `json:"variablesUpdatedAt,omitempty"`

	// Trigger is the GitHub deploy trigger: which repo and branch deploy,
	// and whether Railway waits for the commit's CI checks (checkSuites).
	Trigger *Trigger `json:"trigger,omitempty"`

	ActiveDeployments int         `json:"activeDeployments"`
	LatestDeployment  *Deployment `json:"latestDeployment,omitempty"`

	// Crashes is when this service's deployments ended CRASHED, newest
	// first (the project's last 50). Nil when unread, empty when none.
	Crashes []time.Time `json:"crashes"`
	// Usage is CPU and memory over the metrics window; nil when unread.
	Usage *Usage `json:"usage,omitempty"`
	// Requests summarizes a sample of the latest deployment's HTTP requests,
	// for services with a domain; nil when unread.
	Requests *Requests `json:"requests,omitempty"`
}

// Usage is a service's hourly CPU and memory over the metrics window.
type Usage struct {
	Days          int     `json:"days"`
	Samples       int     `json:"samples"`
	CPUPeak       float64 `json:"cpuPeak"` // vCPU, hourly average
	CPUP95        float64 `json:"cpuP95"`
	CPULimit      float64 `json:"cpuLimit"`
	MemoryPeakGB  float64 `json:"memoryPeakGB"`
	MemoryP95GB   float64 `json:"memoryP95GB"`
	MemoryLimitGB float64 `json:"memoryLimitGB"`
}

// Requests counts a sample of a deployment's HTTP requests. Only counts and
// durations are kept: never a path, an IP or a user agent.
type Requests struct {
	Since          time.Time `json:"since"` // the oldest request in the sample
	Sampled        int       `json:"sampled"`
	ServerErrors   int       `json:"serverErrors"`   // HTTP 5xx
	UpstreamErrors int       `json:"upstreamErrors"` // the proxy reported an upstream error
	P95Ms          int       `json:"p95Ms"`
}

// Trigger is a service's deploy trigger.
type Trigger struct {
	Repository  string `json:"repository"`
	Branch      string `json:"branch"`
	CheckSuites bool   `json:"checkSuites"`
}

// CustomDomain is a custom domain and its verification state on Railway.
type CustomDomain struct {
	Domain            string `json:"domain"`
	Verified          bool   `json:"verified"`
	CertificateStatus string `json:"certificateStatus,omitempty"`
	CDNProvider       string `json:"cdnProvider,omitempty"`
	// Target is the DNS value Railway asks the domain to point at (a CNAME
	// target such as abc123.up.railway.app).
	Target string `json:"target,omitempty"`
}

// TCPProxy is a public TCP proxy into a service.
type TCPProxy struct {
	Domain          string `json:"domain"`
	ProxyPort       int    `json:"proxyPort"`
	ApplicationPort int    `json:"applicationPort"`
}

// Deployment is the subset of a deployment the standard needs. Commit
// messages are deliberately left out.
type Deployment struct {
	ID         string    `json:"id"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"createdAt"`
	Branch     string    `json:"branch,omitempty"`
	CommitHash string    `json:"commitHash,omitempty"`
	Repo       string    `json:"repo,omitempty"`
	Regions    []string  `json:"regions,omitempty"` // from the deploy manifest's multi-region config
	// ApprovalReason is why Railway held the deployment for approval, such as
	// EXTERNAL_CONTRIBUTOR: the commit's author isn't a member of the workspace.
	ApprovalReason string   `json:"approvalReason,omitempty"`
	CommitAuthor   string   `json:"commitAuthor,omitempty"`
	Instances      []string `json:"instances,omitempty"` // each instance's status, such as RUNNING or CRASHED
}

// Volume is a volume attached to a service, with its backup schedules.
type Volume struct {
	ID              string           `json:"id"`
	ServiceID       string           `json:"serviceId,omitempty"`
	MountPath       string           `json:"mountPath"`
	UsedMB          float64          `json:"usedMB"`  // Railway's currentSizeMB
	LimitMB         float64          `json:"limitMB"` // the volume's size; 0 when unknown
	BackupSchedules []BackupSchedule `json:"backupSchedules"`
}

// BackupSchedule is one backup schedule on a volume.
type BackupSchedule struct {
	Kind             string `json:"kind"`
	Cron             string `json:"cron"`
	RetentionSeconds *int   `json:"retentionSeconds,omitempty"`
}

// Problem is something the collector couldn't read. Items that depend on it
// are reported as "not checked", never as passing.
type Problem struct {
	Provider string `json:"provider"`
	Scope    string `json:"scope"` // e.g. "project alpha", "alpha/web"
	Message  string `json:"message"`
}
