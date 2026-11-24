package audit

import (
	"regexp"
	"sort"
	"strings"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/cloudflare"
	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/railway"
)

// domainInfo is one Railway custom domain and the service behind it.
type domainInfo struct {
	project string
	svc     railway.ServiceInstance
	domain  railway.CustomDomain
}

// cloudflare runs the Cloudflare items and the cross-provider items that need Cloudflare.
func (c *checker) cloudflare() {
	cf := c.snap.Cloudflare
	if cf == nil || c.snap.Railway == nil {
		return
	}
	var domains []domainInfo
	targets := map[string]bool{}
	for _, p := range c.snap.Railway.Projects {
		if p.Environment == nil {
			continue
		}
		name := c.label[p.ID]
		if name == "" {
			name = p.Name
		}
		for _, s := range p.Environment.Services {
			for _, d := range s.CustomDomains {
				domains = append(domains, domainInfo{project: name, svc: s, domain: d})
				if d.Target != "" {
					targets[strings.ToLower(d.Target)] = true
				}
			}
		}
	}
	probes := map[string]cloudflare.Probe{}
	for _, p := range cf.Probes {
		probes[strings.ToLower(p.Domain)] = p
	}

	// The zones that serve Railway domains: from the token, or the domains' apexes.
	type zone struct {
		name    string
		api     *cloudflare.Zone
		project string
		domains []domainInfo
	}
	zones := map[string]*zone{}
	var order []string
	zoneOf := func(domain string) *zone {
		domain = strings.ToLower(domain)
		var best *zone
		if cf.TokenUsed {
			for i := range cf.Zones {
				z := &cf.Zones[i]
				n := strings.ToLower(z.Name)
				if domain == n || strings.HasSuffix(domain, "."+n) {
					if best == nil || len(n) > len(best.name) {
						if zones[n] == nil {
							zones[n] = &zone{name: n, api: z}
							order = append(order, n)
						}
						best = zones[n]
					}
				}
			}
			return best
		}
		labels := strings.Split(domain, ".")
		apex := domain
		if len(labels) > 2 {
			apex = strings.Join(labels[len(labels)-2:], ".")
		}
		if zones[apex] == nil {
			zones[apex] = &zone{name: apex}
			order = append(order, apex)
		}
		return zones[apex]
	}
	for _, d := range domains {
		if z := zoneOf(d.domain.Domain); z != nil {
			z.domains = append(z.domains, d)
			if z.project == "" {
				z.project = d.project
			}
		}
	}
	sort.Strings(order)

	for _, n := range order {
		z := zones[n]
		subject := "zone " + z.name
		add := func(id string, st Status, reason, value string) { c.add(id, z.project, "", subject, st, reason, value) }
		var zp []cloudflare.Probe
		for _, d := range z.domains {
			if p, ok := probes[strings.ToLower(d.domain.Domain)]; ok {
				zp = append(zp, p)
			}
		}
		api := z.api
		if api != nil && !api.SettingsRead {
			api = nil
		}

		// CF-S1: SSL mode.
		switch {
		case api == nil:
			add("CF-S1", NotChecked, "the zone's SSL mode needs a Cloudflare token", "")
		case api.SSL == "full":
			add("CF-S1", Pass, "SSL mode Full, as Railway recommends", "full")
		case api.SSL == "strict":
			add("CF-S1", Warn, "SSL mode Full (strict): Railway's docs say strict won't work as intended and can stop certificates issuing", "strict")
		default:
			add("CF-S1", Fail, "SSL mode "+orDefault(api.SSL, "unknown")+": Flexible sends plaintext to the origin and loops on Railway's HTTPS redirect", api.SSL)
		}

		// What the zone's domains do from outside, whatever the setting says.
		allRedirect, allHSTS := len(zp) > 0, len(zp) > 0
		var noHSTS []string
		for _, p := range zp {
			if !p.HTTPSRedirect {
				allRedirect = false
			}
			if !p.HSTS {
				allHSTS = false
				noHSTS = append(noHSTS, p.Domain)
			}
		}

		// CF-S2: HTTPS always, TLS 1.2 minimum. HTTPS is met by Cloudflare's
		// setting or by the origin redirecting every domain (Railway does).
		switch {
		case api != nil:
			var bad []string
			if api.AlwaysHTTPS != "on" && !allRedirect {
				bad = append(bad, "Always Use HTTPS is "+orDefault(api.AlwaysHTTPS, "unset")+" and not every domain redirects to HTTPS")
			}
			if api.MinTLS < "1.2" {
				bad = append(bad, "minimum TLS is "+orDefault(api.MinTLS, "unset"))
			}
			switch {
			case len(bad) > 0:
				add("CF-S2", Fail, strings.Join(bad, "; "), strings.Join(bad, "; "))
			case api.AlwaysHTTPS != "on":
				add("CF-S2", Pass, "TLS 1.2 minimum; HTTPS enforced by the origin's redirect", "")
			default:
				add("CF-S2", Pass, "HTTPS always, TLS 1.2 minimum", "")
			}
		case len(zp) == 0:
			add("CF-S2", NotChecked, "no probe answered for this zone's domains", "")
		default:
			var noRedirect, tls11, errs, silent []string
			for _, p := range zp {
				switch {
				case p.Error != "" && !p.HTTPSRedirect:
					errs = append(errs, p.Domain)
				case !p.HTTPSRedirect:
					noRedirect = append(noRedirect, p.Domain)
				}
				switch {
				case p.TLS11:
					tls11 = append(tls11, p.Domain)
				case !p.TLSRead:
					silent = append(silent, p.Domain) // no answer isn't a refusal
				}
			}
			switch {
			case len(noRedirect) > 0 || len(tls11) > 0:
				var bad []string
				if len(noRedirect) > 0 {
					bad = append(bad, "HTTP isn't redirected to HTTPS on "+strings.Join(noRedirect, ", "))
				}
				if len(tls11) > 0 {
					bad = append(bad, "TLS 1.0 or 1.1 is still accepted on "+strings.Join(tls11, ", "))
				}
				add("CF-S2", Fail, strings.Join(bad, "; ")+" (seen from outside)", strings.Join(bad, "; "))
			case len(errs) > 0:
				add("CF-S2", NotChecked, "probes failed for "+strings.Join(errs, ", "), "")
			case len(silent) > 0:
				add("CF-S2", NotChecked, "the TLS probe got no answer from "+strings.Join(silent, ", "), "")
			default:
				add("CF-S2", Pass, "HTTP redirects to HTTPS, and TLS 1.0 and 1.1 are refused (seen from outside)", "")
			}
		}

		// CF-S3: HSTS, from Cloudflare's setting or from the origin's header.
		switch {
		case api != nil && api.HSTS:
			add("CF-S3", Pass, "HSTS is on", "on")
		case allHSTS:
			add("CF-S3", Pass, "every domain sends HSTS from the origin", "origin")
		case api != nil:
			reason := "HSTS is off in Cloudflare"
			if len(noHSTS) > 0 {
				reason += ", and these domains don't send it themselves: " + strings.Join(noHSTS, ", ")
			}
			add("CF-S3", Fail, reason, "off")
		case len(zp) == 0:
			add("CF-S3", NotChecked, "no probe answered for this zone's domains", "")
		default:
			var missing, unread []string
			for _, p := range zp {
				switch {
				case p.HTTPSStatus == 0:
					unread = append(unread, p.Domain) // HTTPS never answered, so there was no header to read
				case !p.HSTS:
					missing = append(missing, p.Domain)
				}
			}
			switch {
			case len(missing) > 0:
				add("CF-S3", Fail, "no Strict-Transport-Security header on "+strings.Join(missing, ", ")+" (seen from outside)", strings.Join(missing, " "))
			case len(unread) > 0:
				add("CF-S3", NotChecked, "HTTPS didn't answer on "+strings.Join(unread, ", "), "")
			default:
				add("CF-S3", Pass, "every domain sends HSTS (seen from outside)", "")
			}
		}

		// CF-D1, CF-E1, CF-K1 need the token.
		if api == nil {
			add("CF-D1", NotChecked, "DNSSEC needs a Cloudflare token", "")
			add("CF-E1", NotChecked, "Development Mode needs a Cloudflare token", "")
		} else {
			if api.DNSSEC == "active" {
				add("CF-D1", Pass, "DNSSEC is active", "active")
			} else {
				add("CF-D1", Fail, "DNSSEC is "+orDefault(api.DNSSEC, "off"), orDefault(api.DNSSEC, "off"))
			}
			if api.DevMode == "on" {
				add("CF-E1", Fail, "Development Mode is on, so Cloudflare's cache is bypassed", "on")
			} else {
				add("CF-E1", Pass, "Development Mode is off", "")
			}
		}
		switch {
		case z.api == nil || !z.api.CacheRead:
			add("CF-K1", NotChecked, "cache rules need a Cloudflare token with cache-rule read access", "")
		default:
			var bad []string
			for _, r := range z.api.CacheRules {
				applies := false
				for _, d := range z.domains {
					if matchesHost(r.Expression, d.domain.Domain) {
						applies = true
					}
				}
				if !applies {
					continue // a rule for another host, such as a media subdomain
				}
				if cachesAll(r) {
					bad = append(bad, "caches every path: "+r.Expression)
				} else if cachesAPI(r) {
					bad = append(bad, "caches API paths: "+r.Expression)
				}
			}
			if len(bad) > 0 {
				add("CF-K1", Fail, strings.Join(bad, "; "), strings.Join(bad, "; "))
			} else {
				add("CF-K1", Pass, "no cache rule caches API paths or every path", "")
			}
		}

		if !cf.TokenUsed {
			add("X-2", NotChecked, "finding dangling records needs a Cloudflare token with DNS read access", "")
		}
	}

	// X-2 covers every zone the token reads: a retired project's zone can
	// still point at a Railway service that's gone.
	for i := range cf.Zones {
		z := &cf.Zones[i]
		project := ""
		if rz := zones[strings.ToLower(z.Name)]; rz != nil {
			project = rz.project
		}
		subject := "zone " + z.Name
		if !z.RecordsRead {
			c.add("X-2", project, "", subject, NotChecked, "the zone's DNS records couldn't be read", "")
			continue
		}
		var dangling, redirected []string
		for _, r := range z.Records {
			content := strings.ToLower(strings.TrimSuffix(r.Content, "."))
			if r.Type != "CNAME" || !strings.HasSuffix(content, ".railway.app") || targets[content] {
				continue
			}
			entry := r.Name + " -> " + content
			p, probed := probes[strings.ToLower(r.Name)]
			switch {
			case probed && p.RailwayNotFound:
				dangling = append(dangling, entry+" (Railway answers \"Application not found\")")
			case probed && p.EdgeRedirect:
				redirected = append(redirected, entry)
			default:
				dangling = append(dangling, entry)
			}
		}
		sort.Strings(dangling)
		sort.Strings(redirected)
		switch {
		case len(dangling) > 0:
			c.add("X-2", project, "", subject, Fail, "records point at Railway targets no production service uses (dangling, unless they serve another environment): "+strings.Join(dangling, ", "), strings.Join(dangling, ", "))
		case len(redirected) > 0:
			c.add("X-2", project, "", subject, Warn, "a Cloudflare redirect answers first, but these records still point at unused Railway targets; point them at a placeholder: "+strings.Join(redirected, ", "), strings.Join(redirected, ", "))
		default:
			c.add("X-2", project, "", subject, Pass, "no record points at an unused Railway target", "")
		}
	}

	// Per Railway domain: X-1, X-3, X-11.
	for _, d := range domains {
		add := func(id string, st Status, reason, value string) {
			c.add(id, d.project, d.svc.Name, d.domain.Domain, st, reason, value)
		}
		probe, probed := probes[strings.ToLower(d.domain.Domain)]
		z := zoneOf(d.domain.Domain)
		var rec *cloudflare.Record
		if z != nil && z.api != nil && z.api.RecordsRead {
			for i := range z.api.Records {
				r := &z.api.Records[i]
				if strings.EqualFold(r.Name, d.domain.Domain) && (r.Type == "CNAME" || r.Type == "A" || r.Type == "AAAA") {
					rec = r
					break
				}
			}
		}
		proxied := false
		switch {
		case rec != nil:
			proxied = rec.Proxied
			target := strings.ToLower(strings.TrimSuffix(rec.Content, "."))
			switch {
			case !rec.Proxied:
				add("X-1", Fail, "DNS-only: the domain bypasses Cloudflare", "dns-only")
			case rec.Type == "CNAME" && d.domain.Target != "" && target != strings.ToLower(d.domain.Target):
				add("X-1", Fail, "points at "+target+", but Railway expects "+d.domain.Target, target)
			default:
				add("X-1", Pass, "proxied through Cloudflare to Railway", "proxied")
			}
		case z != nil && z.api != nil && z.api.RecordsRead:
			add("X-1", Fail, "the zone has no record for this domain", "no record")
		case probed && probe.Error == "" && !probe.Proxied:
			add("X-1", Fail, "DNS-only: resolves to "+strings.Join(probe.IPs, ", ")+", not Cloudflare (seen from outside)", "dns-only")
		case probed && probe.Proxied:
			proxied = true
			add("X-1", Pass, "proxied through Cloudflare (seen from outside; the record's target needs a token)", "proxied")
		default:
			add("X-1", NotChecked, "the domain couldn't be resolved or read", "")
		}
		if !proxied && strings.Contains(d.domain.CDNProvider, "CLOUDFLARE") && rec == nil && !probed {
			proxied = true
		}

		switch cs := d.domain.CertificateStatus; {
		case strings.HasSuffix(cs, "ISSUE_FAILED"):
			add("X-11", Fail, "Railway failed to issue the domain's certificate", "issue failed")
		case proxied:
			add("X-11", Pass, "Cloudflare terminates TLS for visitors (Railway's certificate: "+certWord(cs)+")", "")
		case strings.HasSuffix(cs, "_VALID"):
			add("X-11", Pass, "Railway's certificate is valid", "")
		default:
			add("X-11", Fail, "the domain isn't behind Cloudflare, so visitors need Railway's certificate, which is "+certWord(cs), certWord(cs))
		}

		if d.svc.HealthcheckPath != "" && proxied {
			switch {
			case z == nil || z.api == nil || !z.api.CacheRead:
				add("X-3", NotChecked, "whether Cloudflare caches the health check needs a token", "")
			default:
				var hit []string
				for _, r := range z.api.CacheRules {
					if r.Enabled && r.Cache != nil && *r.Cache && matchesHost(r.Expression, d.domain.Domain) &&
						(cachesAll(r) || namesPath(r.Expression, d.domain.Domain, d.svc.HealthcheckPath)) {
						hit = append(hit, r.Expression)
					}
				}
				if len(hit) > 0 {
					add("X-3", Fail, "a cache rule can cache "+d.svc.HealthcheckPath+": "+strings.Join(hit, "; "), d.svc.HealthcheckPath)
				} else {
					add("X-3", Pass, "no cache rule covers "+d.svc.HealthcheckPath, "")
				}
			}
		}
	}
}

func certWord(s string) string {
	s = strings.TrimPrefix(s, "CERTIFICATE_STATUS_TYPE_")
	if s == "" {
		return "unknown"
	}
	return strings.ToLower(strings.ReplaceAll(s, "_", " "))
}

// cachesAll reports an enabled rule that turns caching on without limiting paths.
func cachesAll(r cloudflare.CacheRule) bool {
	if !r.Enabled || r.Cache == nil || !*r.Cache {
		return false
	}
	e := r.Expression
	return !strings.Contains(e, "uri.path") && !strings.Contains(e, "extension") && !strings.Contains(e, "uri")
}

// cachesAPI reports an enabled rule that turns caching on for an /api path.
func cachesAPI(r cloudflare.CacheRule) bool {
	if !r.Enabled || r.Cache == nil || !*r.Cache {
		return false
	}
	e := strings.ToLower(r.Expression)
	for _, m := range apiPrefix.FindAllStringIndex(e, -1) {
		if !strings.HasSuffix(strings.TrimRight(e[:m[0]], " ("), "not") {
			return true // an /api tree the rule includes, not one it excludes
		}
	}
	return false
}

// apiPrefix matches rules that cover a whole /api tree, not one page under it.
var apiPrefix = regexp.MustCompile(`starts_with\([^)]*"/api|"/api/?"|/api/\*|matches\s+"\^?/api`)

// namesPath reports whether an expression names exactly this path on host.
func namesPath(expr, host, path string) bool {
	quoted := `"` + path + `"`
	return strings.Contains(expr, quoted) || strings.Contains(expr, `r"https://`+host+path+`"`) ||
		strings.Contains(expr, `"https://`+host+path+`"`)
}

// matchesHost reports whether an expression applies to host: it names it, or names no host at all.
func matchesHost(expr, host string) bool {
	if !strings.Contains(expr, "http.host") && !strings.Contains(expr, "http.request.full_uri") {
		return true
	}
	e, h := strings.ToLower(expr), strings.ToLower(host)
	return strings.Contains(e, `"`+h+`"`) || strings.Contains(e, "://"+h+"/") || strings.Contains(e, "://"+h+`"`)
}
