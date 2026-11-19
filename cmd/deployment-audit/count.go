package main

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/github"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/railway"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/supabase"
)

// requests counts what each provider's API was asked, so heavy use shows:
// a provider's rate limit is shared with the account's other tools. A
// rate-limit retry inside a transport counts once, except Cloudflare's,
// which is counted per HTTP request. Outside-in probes of a fleet's own
// domains aren't API requests and aren't counted.
type requests struct{ railway, github, cloudflare, supabase atomic.Int64 }

func (n *requests) snapshot() map[string]int {
	out := map[string]int{}
	for name, c := range map[string]*atomic.Int64{"railway": &n.railway, "github": &n.github, "cloudflare": &n.cloudflare, "supabase": &n.supabase} {
		if v := c.Load(); v > 0 {
			out[name] = int(v)
		}
	}
	return out
}

// requestLine is the summary: "Sent 412 requests: cloudflare 120, github 140, ...".
func requestLine(m map[string]int) string {
	if len(m) == 0 {
		return ""
	}
	names := make([]string, 0, len(m))
	total := 0
	for k, v := range m {
		names = append(names, k)
		total += v
	}
	sort.Strings(names)
	parts := make([]string, len(names))
	for i, k := range names {
		parts[i] = fmt.Sprintf("%s %d", k, m[k])
	}
	return fmt.Sprintf("Sent %d API requests: %s.", total, strings.Join(parts, ", "))
}

type countRailway struct {
	railway.Transport
	n *atomic.Int64
}

func (c countRailway) Query(ctx context.Context, q string, vars map[string]any) (*railway.Response, error) {
	c.n.Add(1)
	return c.Transport.Query(ctx, q, vars)
}

type countGitHub struct {
	github.Transport
	n *atomic.Int64
}

func (c countGitHub) Get(ctx context.Context, path string) (*github.Response, error) {
	c.n.Add(1)
	return c.Transport.Get(ctx, path)
}

type countSupabase struct {
	supabase.Source
	n *atomic.Int64
}

func (c countSupabase) Get(ctx context.Context, r supabase.Request) (int, []byte, error) {
	c.n.Add(1)
	return c.Source.Get(ctx, r)
}

type countRoundTrip struct {
	next http.RoundTripper
	n    *atomic.Int64
}

func (c countRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	c.n.Add(1)
	return c.next.RoundTrip(r)
}
