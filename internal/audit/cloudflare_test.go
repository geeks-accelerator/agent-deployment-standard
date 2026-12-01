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
	f := &cloudflare.Fleet{TokenUsed: token, Probes: []cloudflare.Probe{{Domain: "alpha.example", IPs: []string{"104.21.0.1"}, Proxied: true, HTTPSRedirect: true, HSTS: true, HTTPSStatus: 200, TLSRead: true}}}
	if mutate != nil {
		mutate(&z, &s, f)
	}
	if token {
		f.Zones = append([]cloudflare.Zone{z}, f.Zones...)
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
		{"no token, the TLS probe got no answer", false, func(_ *cloudflare.Zone, _ *railway.ServiceInstance, f *cloudflare.Fleet) { f.Probes[0].TLSRead = false }, "CF-S2", NotChecked},
		{"no token, HTTPS didn't answer", false, func(_ *cloudflare.Zone, _ *railway.ServiceInstance, f *cloudflare.Fleet) {
			f.Probes[0].HSTS, f.Probes[0].HTTPSStatus = false, 0
		}, "CF-S3", NotChecked},
		{"no token, no HSTS header", false, func(_ *cloudflare.Zone, _ *railway.ServiceInstance, f *cloudflare.Fleet) { f.Probes[0].HSTS = false }, "CF-S3", Fail},
		{"origin redirect counts for Always Use HTTPS", true, func(z *cloudflare.Zone, _ *railway.ServiceInstance, _ *cloudflare.Fleet) { z.AlwaysHTTPS = "off" }, "CF-S2", Pass},
		{"no redirect anywhere", true, func(z *cloudflare.Zone, _ *railway.ServiceInstance, f *cloudflare.Fleet) {
			z.AlwaysHTTPS, f.Probes[0].HTTPSRedirect = "off", false
		}, "CF-S2", Fail},
		{"origin HSTS counts", true, func(z *cloudflare.Zone, _ *railway.ServiceInstance, _ *cloudflare.Fleet) { z.HSTS = false }, "CF-S3", Pass},
		{"HSTS nowhere", true, func(z *cloudflare.Zone, _ *railway.ServiceInstance, f *cloudflare.Fleet) {
			z.HSTS, f.Probes[0].HSTS = false, false
		}, "CF-S3", Fail},
		{"DNSSEC off", true, func(z *cloudflare.Zone, _ *railway.ServiceInstance, _ *cloudflare.Fleet) { z.DNSSEC = "disabled" }, "CF-D1", Warn},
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

// X-2 covers every zone the token reads, not only those serving Railway domains.
func TestDanglingInAnotherZone(t *testing.T) {
	r := cfRun(t, true, func(_ *cloudflare.Zone, _ *railway.ServiceInstance, f *cloudflare.Fleet) {
		f.Zones = []cloudflare.Zone{{Name: "retired.example", RecordsRead: true,
			Records: []cloudflare.Record{{Name: "app.retired.example", Type: "CNAME", Content: "old.up.railway.app"}}}}
	})
	found := false
	for _, f := range r.Findings {
		if f.ID == "X-2" && f.Subject == "zone retired.example" {
			found = f.Status == Fail
		}
	}
	if !found {
		t.Error("a dangling record in a zone with no Railway domains should fail X-2")
	}
}

func TestCloudflareRefinements(t *testing.T) {
	on := true
	cases := []struct {
		name   string
		mutate func(*cloudflare.Zone, *railway.ServiceInstance, *cloudflare.Fleet)
		id     string
		want   Status
	}{
		{"edge redirect in front of a dead target", func(z *cloudflare.Zone, _ *railway.ServiceInstance, f *cloudflare.Fleet) {
			z.Records = append(z.Records, cloudflare.Record{Name: "old.alpha.example", Type: "CNAME", Content: "gone.up.railway.app", Proxied: true})
			f.Probes = append(f.Probes, cloudflare.Probe{Domain: "old.alpha.example", EdgeRedirect: true, HTTPSStatus: 301})
		}, "X-2", Warn},
		{"Railway says application not found", func(z *cloudflare.Zone, _ *railway.ServiceInstance, f *cloudflare.Fleet) {
			z.Records = append(z.Records, cloudflare.Record{Name: "old.alpha.example", Type: "CNAME", Content: "gone.up.railway.app", Proxied: true})
			f.Probes = append(f.Probes, cloudflare.Probe{Domain: "old.alpha.example", RailwayNotFound: true, HTTPSStatus: 404})
		}, "X-2", Fail},
		{"cache-everything rule for another host is ignored", func(z *cloudflare.Zone, _ *railway.ServiceInstance, _ *cloudflare.Fleet) {
			z.CacheRules = []cloudflare.CacheRule{{Expression: `(http.host eq "media.alpha.example")`, Cache: &on, Enabled: true}}
		}, "CF-K1", Pass},
		{"one docs page under /api isn't the API", func(z *cloudflare.Zone, _ *railway.ServiceInstance, _ *cloudflare.Fleet) {
			z.CacheRules = []cloudflare.CacheRule{{Expression: `(http.request.uri.path in {"/" "/api/docs" "/feed.xml"})`, Cache: &on, Enabled: true}}
		}, "CF-K1", Pass},
		{"excluding /api isn't caching it", func(z *cloudflare.Zone, _ *railway.ServiceInstance, _ *cloudflare.Fleet) {
			z.CacheRules = []cloudflare.CacheRule{{Expression: `(http.host eq "alpha.example" and ends_with(http.request.uri.path, "/") and not starts_with(http.request.uri.path, "/api/"))`, Cache: &on, Enabled: true}}
		}, "CF-K1", Pass},
		{"a /api prefix is the API", func(z *cloudflare.Zone, _ *railway.ServiceInstance, _ *cloudflare.Fleet) {
			z.CacheRules = []cloudflare.CacheRule{{Expression: `(starts_with(http.request.uri.path, "/api/"))`, Cache: &on, Enabled: true}}
		}, "CF-K1", Fail},
		{"health path / isn't any slash", func(z *cloudflare.Zone, s *railway.ServiceInstance, _ *cloudflare.Fleet) {
			s.HealthcheckPath = "/"
			z.CacheRules = []cloudflare.CacheRule{{Expression: `(http.request.full_uri wildcard r"https://alpha.example/sitemap.xml")`, Cache: &on, Enabled: true}}
		}, "X-3", Pass},
		{"health path named exactly", func(z *cloudflare.Zone, _ *railway.ServiceInstance, _ *cloudflare.Fleet) {
			z.CacheRules = []cloudflare.CacheRule{{Expression: `(http.request.uri.path eq "/api/health")`, Cache: &on, Enabled: true}}
		}, "X-3", Fail},
	}
	for _, c := range cases {
		r := cfRun(t, true, c.mutate)
		if got, why := status(r, c.id); got != c.want {
			t.Errorf("%s: %s = %q (%s), want %s", c.name, c.id, got, why, c.want)
		}
	}
}
