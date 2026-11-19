package cloudflare

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsCloudflare(t *testing.T) {
	for ip, want := range map[string]bool{"104.21.3.4": true, "172.67.1.1": true, "2606:4700::6810:1": true, "153.52.255.53": false, "8.8.8.8": false, "nope": false} {
		if got := IsCloudflare(ip); got != want {
			t.Errorf("IsCloudflare(%s) = %v", ip, got)
		}
	}
}

func TestTokenFile(t *testing.T) {
	t.Setenv("CLOUDFLARE_API_TOKEN", "")
	dir := t.TempDir()
	f := filepath.Join(dir, "token")
	if tok, err := Token(f); tok != "" || err != nil {
		t.Errorf("a missing file means no token, not an error: %q %v", tok, err)
	}
	os.WriteFile(f, []byte("  secret-value\n"), 0o644)
	if _, err := Token(f); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Errorf("a file others can read should be refused: %v", err)
	}
	os.Chmod(f, 0o600)
	if tok, err := Token(f); tok != "secret-value" || err != nil {
		t.Errorf("token = %q, %v", tok, err)
	}
	t.Setenv("CLOUDFLARE_API_TOKEN", "from-env")
	if tok, _ := Token(f); tok != "from-env" {
		t.Errorf("the environment wins: %q", tok)
	}
}

func TestCollectWithToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, `{"success":false}`, http.StatusForbidden)
			return
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/zones/z1/settings"):
			w.Write([]byte(`{"success":true,"result":[{"id":"ssl","value":"full"},{"id":"always_use_https","value":"on"},{"id":"min_tls_version","value":"1.2"},{"id":"development_mode","value":"off"},{"id":"security_header","value":{"strict_transport_security":{"enabled":true}}}]}`))
		case r.URL.Path == "/zones/z1/dnssec":
			w.Write([]byte(`{"success":true,"result":{"status":"active"}}`))
		case r.URL.Path == "/zones/z1/dns_records":
			w.Write([]byte(`{"success":true,"result":[{"name":"alpha.example","type":"CNAME","content":"abc.up.railway.app","proxied":true}],"result_info":{"total_pages":1}}`))
		case strings.HasPrefix(r.URL.Path, "/zones/z1/rulesets"):
			w.Write([]byte(`{"success":true,"result":{"rules":[{"expression":"(http.request.uri.path eq \"/logo.png\")","action_parameters":{"cache":true}}]}}`))
		case r.URL.Path == "/zones":
			w.Write([]byte(`{"success":true,"result":[{"id":"z1","name":"alpha.example","status":"active","account":{"name":"Example"},"plan":{"name":"Free"}}],"result_info":{"total_pages":1}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	f, problems := Collect(context.Background(), &Client{Token: "tok", Base: srv.URL + "/"}, nil, Options{})
	if len(problems) != 0 || !f.TokenUsed || len(f.Zones) != 1 {
		t.Fatalf("fleet %+v, problems %+v", f, problems)
	}
	z := f.Zones[0]
	if z.SSL != "full" || z.AlwaysHTTPS != "on" || z.MinTLS != "1.2" || !z.HSTS || z.DNSSEC != "active" || z.DevMode != "off" {
		t.Errorf("settings: %+v", z)
	}
	if !z.RecordsRead || len(z.Records) != 1 || !z.Records[0].Proxied || !z.CacheRead || len(z.CacheRules) != 1 || !z.CacheRules[0].Enabled {
		t.Errorf("records and rules: %+v", z)
	}
	if z.id != "z1" {
		t.Error("the zone ID is kept for requests")
	}
}

func TestNoTokenIsAProblemNotAnError(t *testing.T) {
	f, problems := Collect(context.Background(), nil, nil, Options{})
	if f.TokenUsed || len(problems) != 1 || !strings.Contains(problems[0].Message, "no API token") {
		t.Errorf("fleet %+v, problems %+v", f, problems)
	}
}

func TestGetRetriesOnceWhenLimited(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.Header().Set("Retry-After", "0")
			http.Error(w, `{"success":false}`, http.StatusTooManyRequests)
			return
		}
		w.Write([]byte(`{"success":true,"result":[]}`))
	}))
	defer srv.Close()
	st, _, err := (&Client{Token: "t", Base: srv.URL + "/"}).Get(context.Background(), "zones")
	if err != nil || st != 200 || calls != 2 {
		t.Errorf("%d calls, status %d, %v; want one retry", calls, st, err)
	}
}
