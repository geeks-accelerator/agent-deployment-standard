// Package cloudflare reads the Cloudflare settings the standard checks. With
// a read-only API token it reads zones, settings, DNS records and cache
// rules through GET requests. Without one, it probes each domain from
// outside: where it resolves, whether HTTP redirects to HTTPS, HSTS, and
// whether TLS 1.1 is still accepted.
package cloudflare

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/railway"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/ratelimit"
)

const (
	apiBase = "https://api.cloudflare.com/client/v4/"
	maxBody = 32 << 20
)

// Fleet is what was read from Cloudflare.
type Fleet struct {
	TokenUsed bool    `json:"tokenUsed"`
	Zones     []Zone  `json:"zones,omitempty"`
	Probes    []Probe `json:"probes,omitempty"`
}

// Zone is one zone's settings, records and cache rules.
type Zone struct {
	id           string      // needed for requests only; never written to the snapshot
	Name         string      `json:"name"`
	Account      string      `json:"account,omitempty"`
	Status       string      `json:"status,omitempty"`
	Plan         string      `json:"plan,omitempty"`
	SettingsRead bool        `json:"settingsRead"`
	SSL          string      `json:"ssl,omitempty"`         // off, flexible, full, strict
	AlwaysHTTPS  string      `json:"alwaysHttps,omitempty"` // on, off
	MinTLS       string      `json:"minTls,omitempty"`      // 1.0 .. 1.3
	HSTS         bool        `json:"hsts"`
	DevMode      string      `json:"developmentMode,omitempty"`
	DNSSEC       string      `json:"dnssec,omitempty"` // active, disabled, pending...
	RecordsRead  bool        `json:"recordsRead"`
	Records      []Record    `json:"records,omitempty"`
	CacheRead    bool        `json:"cacheRulesRead"`
	CacheRules   []CacheRule `json:"cacheRules,omitempty"`
}

// Record is a DNS record.
type Record struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Content string `json:"content"`
	Proxied bool   `json:"proxied"`
}

// CacheRule is one enabled or disabled cache rule.
type CacheRule struct {
	Expression string `json:"expression"`
	Cache      *bool  `json:"cache,omitempty"`
	Enabled    bool   `json:"enabled"`
}

// Probe is what one domain shows from outside.
type Probe struct {
	Domain        string   `json:"domain"`
	IPs           []string `json:"ips,omitempty"`
	Proxied       bool     `json:"proxied"`
	HTTPSRedirect bool     `json:"httpsRedirect"`
	HSTS          bool     `json:"hsts"`
	TLS11         bool     `json:"tls11Accepted"` // a TLS 1.0 or 1.1 handshake succeeded
	TLSRead       bool     `json:"tlsRead"`       // the server answered that handshake, either way
	HTTPSStatus   int      `json:"httpsStatus,omitempty"`
	// RailwayNotFound is Railway's own "Application not found" answer: the
	// name reaches Railway, and no service claims it.
	RailwayNotFound bool   `json:"railwayNotFound"`
	EdgeRedirect    bool   `json:"edgeRedirect"` // HTTPS answered with a redirect by Cloudflare itself
	Error           string `json:"error,omitempty"`
}

// Options say where the token comes from.
type Options struct {
	TokenFile string // default: ~/.config/deployment-audit/cloudflare-token
	Probe     bool   // probe domains from outside
	// KnownTargets are the Railway targets live custom domains use. Records
	// pointing at any other Railway target are probed, to tell a dangling
	// record from one a Cloudflare redirect answers first.
	KnownTargets map[string]bool
}

// DefaultTokenFile is where a token is looked for when none is set.
func DefaultTokenFile() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "deployment-audit", "cloudflare-token")
}

// Token finds a token: CLOUDFLARE_API_TOKEN, else the token file. It never
// prints the token. A token file others can read is refused.
func Token(file string) (string, error) {
	if t := strings.TrimSpace(os.Getenv("CLOUDFLARE_API_TOKEN")); t != "" {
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

// Client reads the Cloudflare API with GET requests only.
type Client struct {
	Token string
	Base  string
	HTTP  *http.Client
}

type envelope struct {
	Success bool                       `json:"success"`
	Errors  []struct{ Message string } `json:"errors"`
	Result  json.RawMessage            `json:"result"`
	Info    *struct {
		TotalPages int `json:"total_pages"`
	} `json:"result_info"`
}

// Get fetches one path and returns the HTTP status and the decoded envelope.
func (c *Client) Get(ctx context.Context, path string) (int, *envelope, error) {
	base := c.Base
	if base == "" {
		base = apiBase
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 60 * time.Second}
	}
	var status int
	var body []byte
	for attempt := 0; attempt < 2; attempt++ {
		var hdr http.Header
		var err error
		status, hdr, body, err = c.once(ctx, hc, base+strings.TrimPrefix(path, "/"))
		if err != nil {
			return status, nil, fmt.Errorf("cloudflare: reading %s: %w", path, err)
		}
		if attempt > 0 || !ratelimit.Retry(ctx, status, hdr) {
			break
		}
	}
	var e envelope
	if err := json.Unmarshal(body, &e); err != nil {
		return status, nil, fmt.Errorf("cloudflare: %s isn't JSON", path)
	}
	return status, &e, nil
}

// once sends one GET and reads the capped answer.
func (c *Client) once(ctx context.Context, hc *http.Client, u string) (int, http.Header, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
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

// Collect reads every zone the token can see (when there is a token) and
// probes each domain from outside (when opts.Probe is set).
func Collect(ctx context.Context, c *Client, domains []string, opts Options) (*Fleet, []railway.Problem) {
	f := &Fleet{}
	var problems []railway.Problem
	add := func(scope, msg string) {
		problems = append(problems, railway.Problem{Provider: "cloudflare", Scope: scope, Message: msg})
	}
	if c != nil && c.Token != "" {
		f.TokenUsed = true
		zones, err := c.zones(ctx)
		if err != nil {
			add("cloudflare", "zones: "+err.Error())
		}
		for _, z := range zones {
			z := z
			c.zone(ctx, &z, add)
			f.Zones = append(f.Zones, z)
		}
	} else {
		add("cloudflare", "no API token (CLOUDFLARE_API_TOKEN, or "+DefaultTokenFile()+"): zone settings, DNS records and cache rules not read; outside-in probes only")
	}
	if opts.Probe {
		names := append([]string{}, domains...)
		seen := map[string]bool{}
		for _, d := range domains {
			seen[strings.ToLower(d)] = true
		}
		for _, z := range f.Zones {
			for _, r := range z.Records {
				content := strings.ToLower(strings.TrimSuffix(r.Content, "."))
				name := strings.ToLower(r.Name)
				if r.Type == "CNAME" && strings.HasSuffix(content, ".railway.app") && !opts.KnownTargets[content] && !seen[name] {
					seen[name] = true
					names = append(names, r.Name)
				}
			}
		}
		f.Probes = ProbeAll(ctx, names, 4)
	}
	return f, problems
}

func (c *Client) zones(ctx context.Context) ([]Zone, error) {
	var out []Zone
	for page := 1; page <= 50; page++ {
		st, e, err := c.Get(ctx, fmt.Sprintf("zones?per_page=50&page=%d", page))
		if err != nil {
			return out, err
		}
		if st != 200 || !e.Success {
			return out, fmt.Errorf("HTTP %d%s", st, errText(e))
		}
		var zs []struct {
			Name    string `json:"name"`
			ID      string `json:"id"`
			Status  string `json:"status"`
			Account struct {
				Name string `json:"name"`
			} `json:"account"`
			Plan struct {
				Name string `json:"name"`
			} `json:"plan"`
		}
		if err := json.Unmarshal(e.Result, &zs); err != nil {
			return out, err
		}
		for _, z := range zs {
			out = append(out, Zone{id: z.ID, Name: z.Name, Account: z.Account.Name, Status: z.Status, Plan: z.Plan.Name})
		}
		if e.Info == nil || page >= e.Info.TotalPages {
			break
		}
	}
	return out, nil
}

func (c *Client) zone(ctx context.Context, z *Zone, add func(string, string)) {
	id := z.id
	scope := "zone " + z.Name
	if st, e, err := c.Get(ctx, "zones/"+id+"/settings"); err == nil && st == 200 && e.Success {
		var settings []struct {
			ID    string          `json:"id"`
			Value json.RawMessage `json:"value"`
		}
		if json.Unmarshal(e.Result, &settings) == nil {
			z.SettingsRead = true
			for _, s := range settings {
				var str string
				_ = json.Unmarshal(s.Value, &str)
				switch s.ID {
				case "ssl":
					z.SSL = str
				case "always_use_https":
					z.AlwaysHTTPS = str
				case "min_tls_version":
					z.MinTLS = str
				case "development_mode":
					z.DevMode = str
				case "security_header":
					var h struct {
						STS struct {
							Enabled bool `json:"enabled"`
						} `json:"strict_transport_security"`
					}
					if json.Unmarshal(s.Value, &h) == nil {
						z.HSTS = h.STS.Enabled
					}
				}
			}
		}
	} else {
		add(scope, "settings not readable (the token needs Zone Settings: Read)")
	}
	if st, e, err := c.Get(ctx, "zones/"+id+"/dnssec"); err == nil && st == 200 && e.Success {
		var d struct {
			Status string `json:"status"`
		}
		if json.Unmarshal(e.Result, &d) == nil {
			z.DNSSEC = d.Status
		}
	}
	recs, err := c.records(ctx, id)
	if err != nil {
		add(scope, "DNS records not readable (the token needs DNS: Read): "+err.Error())
	} else {
		z.RecordsRead, z.Records = true, recs
	}
	st, e, err := c.Get(ctx, "zones/"+id+"/rulesets/phases/http_request_cache_settings/entrypoint")
	switch {
	case err != nil:
		add(scope, "cache rules: "+err.Error())
	case st == 404:
		z.CacheRead = true // no cache rules
	case st == 200 && e.Success:
		var rs struct {
			Rules []struct {
				Expression string `json:"expression"`
				Enabled    *bool  `json:"enabled"`
				Params     struct {
					Cache *bool `json:"cache"`
				} `json:"action_parameters"`
			} `json:"rules"`
		}
		if json.Unmarshal(e.Result, &rs) == nil {
			z.CacheRead = true
			for _, r := range rs.Rules {
				enabled := r.Enabled == nil || *r.Enabled
				z.CacheRules = append(z.CacheRules, CacheRule{Expression: r.Expression, Cache: r.Params.Cache, Enabled: enabled})
			}
		}
	default:
		add(scope, fmt.Sprintf("cache rules not readable (HTTP %d; the token needs Cache Rules: Read)", st))
	}
}

func (c *Client) records(ctx context.Context, id string) ([]Record, error) {
	var out []Record
	for page := 1; page <= 100; page++ {
		st, e, err := c.Get(ctx, fmt.Sprintf("zones/%s/dns_records?per_page=1000&page=%d", id, page))
		if err != nil {
			return nil, err
		}
		if st != 200 || !e.Success {
			return nil, fmt.Errorf("HTTP %d%s", st, errText(e))
		}
		var rs []Record
		if err := json.Unmarshal(e.Result, &rs); err != nil {
			return nil, err
		}
		out = append(out, rs...)
		if e.Info == nil || page >= e.Info.TotalPages {
			break
		}
	}
	return out, nil
}

func errText(e *envelope) string {
	if e == nil || len(e.Errors) == 0 {
		return ""
	}
	return ": " + e.Errors[0].Message
}

// ProbeAll checks each domain from outside, a few at a time.
func ProbeAll(ctx context.Context, domains []string, concurrency int) []Probe {
	sort.Strings(domains)
	out := make([]Probe, len(domains))
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for i, d := range domains {
		wg.Add(1)
		go func(i int, d string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i] = probe(ctx, d)
		}(i, d)
	}
	wg.Wait()
	return out
}

// probeClient never follows redirects, so the first answer is what's judged.
var probeClient = &http.Client{
	Timeout:       15 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func probe(ctx context.Context, domain string) Probe {
	p := Probe{Domain: domain}
	ips, err := net.DefaultResolver.LookupHost(ctx, domain)
	if err != nil {
		p.Error = "DNS: " + err.Error()
		return p
	}
	sort.Strings(ips)
	p.IPs = ips
	p.Proxied = len(ips) > 0
	for _, ip := range ips {
		if !IsCloudflare(ip) {
			p.Proxied = false
		}
	}
	get := func(u string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "deployment-audit (read-only probe)")
		resp, err := probeClient.Do(req)
		if err != nil {
			return nil, err
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		resp.Body.Close()
		if strings.Contains(string(body), "Application not found") {
			p.RailwayNotFound = true
		}
		return resp, nil
	}
	if resp, err := get("http://" + domain + "/"); err == nil {
		if loc, err := url.Parse(resp.Header.Get("Location")); err == nil && resp.StatusCode/100 == 3 && loc.Scheme == "https" {
			p.HTTPSRedirect = true
		}
	} else {
		p.Error = "http: " + err.Error()
	}
	if resp, err := get("https://" + domain + "/"); err == nil {
		p.HSTS = resp.Header.Get("Strict-Transport-Security") != ""
		p.HTTPSStatus = resp.StatusCode
		p.EdgeRedirect = resp.StatusCode/100 == 3 && strings.EqualFold(resp.Header.Get("Server"), "cloudflare") && resp.Header.Get("X-Railway-Request-Id") == "" && resp.Header.Get("X-Railway-Edge") == ""
	} else if p.Error == "" {
		p.Error = "https: " + err.Error()
	}
	p.TLS11, p.TLSRead = oldTLS(ctx, net.JoinHostPort(domain, "443"), domain)
	return p
}

// oldTLS offers only TLS 1.0 and 1.1. accepted says the handshake succeeded.
// read says the server answered at all: with a handshake, or with a TLS alert
// refusing the version. A timeout, a reset or a failed connection is neither,
// so the caller can't take silence for a refusal.
func oldTLS(ctx context.Context, addr, serverName string) (accepted, read bool) {
	d := &tls.Dialer{NetDialer: &net.Dialer{Timeout: 10 * time.Second},
		Config: &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS11}}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err == nil {
		conn.Close()
		return true, true
	}
	var op *net.OpError
	return false, errors.As(err, &op) && op.Op == "remote error"
}

// cloudflareRanges are Cloudflare's published IP ranges (cloudflare.com/ips).
var cloudflareRanges = func() []*net.IPNet {
	var out []*net.IPNet
	for _, c := range []string{
		"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18", "108.162.192.0/18",
		"190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17", "162.158.0.0/15", "104.16.0.0/13",
		"104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
		"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32", "2a06:98c0::/29", "2c0f:f248::/32",
	} {
		_, n, _ := net.ParseCIDR(c)
		out = append(out, n)
	}
	return out
}()

// IsCloudflare reports whether ip is in Cloudflare's published ranges.
func IsCloudflare(ip string) bool {
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return false
	}
	for _, n := range cloudflareRanges {
		if n.Contains(parsed) {
			return true
		}
	}
	return false
}
