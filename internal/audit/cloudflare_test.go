package audit

import (
	"testing"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/cloudflare"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/railway"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/snapshot"
)

func cfZone() cloudflare.Zone {
	on := true
	return cloudflare.Zone{Name: "alpha.example", SettingsRead: true, SSL: "full", AlwaysHTTPS: "on", MinTLS: "1.2", HSTS: true,
		DevMode: "off", DNSSEC: "active", RecordsRead: true, CacheRead: true,
		Records:    []cloudflare.Record{{Name: "alpha.example", Type: "CNAME", Content: "abc.up.railway.app", Proxied: true}},
		CacheRules: []cloudflare.CacheRule{{Expression: `(http.request.uri.path.extension eq "png")`, Cache: &on, Enabled: true}}}
}

func cfRun(t *testing.T, token bool, mutate func(*cloudflare.Zone, *railway.ServiceInstance, *cloudflare.Fleet)) *Results {
	t.Helper()
	s := good()
	s.CustomDomains = []railway.CustomDomain{{Domain: "alpha.example", Target: "abc.up.railway.app", CertificateStatus: "CERTIFICATE_STATUS_TYPE_ISSUING", CDNProvider: "DETECTED_CDN_PROVIDER_CLOUDFLARE"}}
	z := cfZone()
	f := &cloudflare.Fleet{TokenUsed: token, Probes: []cloudflare.Probe{{Domain: "alpha.example", IPs: []string{"104.21.0.1"}, Proxied: true, HTTPSRedirect: true, HSTS: true}}}
	if mutate != nil {
		mutate(&z, &s, f)
	}
	if token {
		f.Zones = []cloudflare.Zone{z}
	}
	snap := snapshot.Build(fleetOf(s), nil, nil, at)
	snap.Cloudflare = f
	return Run(snap, DefaultValues(), nil, at)
}

func TestCloudflareGoodPasses(t *testing.T) {
	for _, f := range cfRun(t, true, nil).Findings {
		if (len(f.ID) > 2 && f.ID[:3] == "CF-" || f.ID == "X-1" || f.ID == "X-2" || f.ID == "X-3" || f.ID == "X-11") && f.Status != Pass {
			t.Errorf("%s %s: %s (%s)", f.ID, f.Target(), f.Status, f.Reason)
		}
	}
}

func TestCloudflareRules(t *testing.T) {
	on := true
	cases := []struct {
		name   string
		token  bool
		mutate func(*cloudflare.Zone, *railway.ServiceInstance, *cloudflare.Fleet)
		id     string
		want   Status
	}{
		{"flexible", true, func(z *cloudflare.Zone, _ *railway.ServiceInstance, _ *cloudflare.Fleet) { z.SSL = "flexible" }, "CF-S1", Fail},
		{"strict warns", true, func(z *cloudflare.Zone, _ *railway.ServiceInstance, _ *cloudflare.Fleet) { z.SSL = "strict" }, "CF-S1", Warn},
		{"no token, SSL", false, nil, "CF-S1", NotChecked},
		{"TLS 1.0 minimum", true, func(z *cloudflare.Zone, _ *railway.ServiceInstance, _ *cloudflare.Fleet) { z.MinTLS = "1.0" }, "CF-S2", Fail},
		{"no token, TLS 1.1 seen from outside", false, func(_ *cloudflare.Zone, _ *railway.ServiceInstance, f *cloudflare.Fleet) { f.Probes[0].TLS11 = true }, "CF-S2", Fail},
		{"no token, clean from outside", false, nil, "CF-S2", Pass},
		{"no token, no HSTS header", false, func(_ *cloudflare.Zone, _ *railway.ServiceInstance, f *cloudflare.Fleet) { f.Probes[0].HSTS = false }, "CF-S3", Fail},
		{"DNSSEC off", true, func(z *cloudflare.Zone, _ *railway.ServiceInstance, _ *cloudflare.Fleet) { z.DNSSEC = "disabled" }, "CF-D1", Fail},
		{"development mode", true, func(z *cloudflare.Zone, _ *railway.ServiceInstance, _ *cloudflare.Fleet) { z.DevMode = "on" }, "CF-E1", Fail},
		{"cache everything", true, func(z *cloudflare.Zone, _ *railway.ServiceInstance, _ *cloudflare.Fleet) {
			z.CacheRules = []cloudflare.CacheRule{{Expression: "true", Cache: &on, Enabled: true}}
		}, "CF-K1", Fail},
		{"cache the API", true, func(z *cloudflare.Zone, _ *railway.ServiceInstance, _ *cloudflare.Fleet) {
			z.CacheRules = []cloudflare.CacheRule{{Expression: `(starts_with(http.request.uri.path, "/api"))`, Cache: &on, Enabled: true}}
		}, "CF-K1", Fail},
		{"cache everything hits the health check", true, func(z *cloudflare.Zone, _ *railway.ServiceInstance, _ *cloudflare.Fleet) {
			z.CacheRules = []cloudflare.CacheRule{{Expression: `(http.host eq "alpha.example")`, Cache: &on, Enabled: true}}
		}, "X-3", Fail},
		{"DNS-only record", true, func(z *cloudflare.Zone, _ *railway.ServiceInstance, _ *cloudflare.Fleet) {
			z.Records[0].Proxied = false
		}, "X-1", Fail},
		{"wrong target", true, func(z *cloudflare.Zone, _ *railway.ServiceInstance, _ *cloudflare.Fleet) {
			z.Records[0].Content = "old.up.railway.app"
		}, "X-1", Fail},
		{"no token, DNS-only from outside", false, func(_ *cloudflare.Zone, _ *railway.ServiceInstance, f *cloudflare.Fleet) {
			f.Probes[0].Proxied, f.Probes[0].IPs = false, []string{"153.52.255.53"}
		}, "X-1", Fail},
		{"dangling record", true, func(z *cloudflare.Zone, _ *railway.ServiceInstance, _ *cloudflare.Fleet) {
			z.Records = append(z.Records, cloudflare.Record{Name: "old.alpha.example", Type: "CNAME", Content: "gone.up.railway.app", Proxied: true})
		}, "X-2", Fail},
		{"no token, dangling", false, nil, "X-2", NotChecked},
		{"DNS-only domain without a valid cert", false, func(_ *cloudflare.Zone, s *railway.ServiceInstance, f *cloudflare.Fleet) {
			f.Probes[0].Proxied, f.Probes[0].IPs = false, []string{"153.52.255.53"}
			s.CustomDomains[0].CDNProvider = ""
		}, "X-11", Fail},
		{"issue failed", true, func(_ *cloudflare.Zone, s *railway.ServiceInstance, _ *cloudflare.Fleet) {
			s.CustomDomains[0].CertificateStatus = "CERTIFICATE_STATUS_TYPE_ISSUE_FAILED"
		}, "X-11", Fail},
		{"issuing behind Cloudflare is fine", true, nil, "X-11", Pass},
	}
	for _, c := range cases {
		r := cfRun(t, c.token, c.mutate)
		if got, why := status(r, c.id); got != c.want {
			t.Errorf("%s: %s = %q (%s), want %s", c.name, c.id, got, why, c.want)
		}
	}
}
