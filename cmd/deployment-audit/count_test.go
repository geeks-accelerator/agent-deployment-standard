package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/github"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/railway"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/supabase"
)

type okRailway struct{}

func (okRailway) Query(context.Context, string, map[string]any) (*railway.Response, error) {
	return &railway.Response{}, nil
}

type okGitHub struct{}

func (okGitHub) Get(context.Context, string) (*github.Response, error) {
	return &github.Response{Status: 200}, nil
}

type okSupabase struct{}

func (okSupabase) Name() string                                               { return "api" }
func (okSupabase) Get(context.Context, supabase.Request) (int, []byte, error) { return 200, nil, nil }

func TestRequestCounts(t *testing.T) {
	var n requests
	ctx := context.Background()
	rw := countRailway{okRailway{}, &n.railway}
	for i := 0; i < 3; i++ {
		rw.Query(ctx, "query { me { id } }", nil)
	}
	countGitHub{okGitHub{}, &n.github}.Get(ctx, "repos/x/y")
	sb := countSupabase{okSupabase{}, &n.supabase}
	sb.Get(ctx, supabase.Request{Kind: "projects"})
	if sb.Name() != "api" {
		t.Error("the wrapper keeps the source's name, which decides what the CLI can't read")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	hc := &http.Client{Transport: countRoundTrip{http.DefaultTransport, &n.cloudflare}}
	for i := 0; i < 2; i++ {
		if resp, err := hc.Get(srv.URL); err == nil {
			resp.Body.Close()
		}
	}
	got := n.snapshot()
	if got["railway"] != 3 || got["github"] != 1 || got["supabase"] != 1 || got["cloudflare"] != 2 {
		t.Errorf("counts: %v", got)
	}
	if line := requestLine(got); line != "Sent 7 API requests: cloudflare 2, github 1, railway 3, supabase 1." {
		t.Errorf("line: %q", line)
	}
	var none requests
	if len(none.snapshot()) != 0 || requestLine(none.snapshot()) != "" {
		t.Error("no requests, no line")
	}
}
