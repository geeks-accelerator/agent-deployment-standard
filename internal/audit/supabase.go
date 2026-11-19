package audit

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/supabase"
)

// supabase runs the Supabase items and X-4. Findings for a Supabase project
// are filed under the Railway project that uses it, found through a clone's
// supabase/.temp/project-ref, the fleet's supabaseLinks, or a matching name.
// A project nothing uses is filed under its own name.
func (c *checker) supabase() {
	sb := c.snap.Supabase
	if sb == nil {
		return
	}
	linked := c.supabaseLinks()
	for _, p := range sb.Projects {
		project, isLinked := linked[p.Ref], true
		if project == "" {
			project, isLinked = p.Name, false
		}
		subject := "supabase " + p.Name
		paused := p.Status == "INACTIVE" || p.Status == "PAUSING" || p.Status == "PAUSED"

		// SB-P1: running, on supported Postgres.
		major := pgMajor(p.PGVersion)
		switch {
		case paused && !isLinked:
			c.add("SB-P1", project, "", subject, Warn, "paused, and no Railway project uses it: delete it, or decline with why it's kept", "paused, unused")
		case paused:
			c.add("SB-P1", project, "", subject, Fail, "paused, but a Railway project uses it", "paused")
		case p.Status != "ACTIVE_HEALTHY":
			c.add("SB-P1", project, "", subject, Fail, "the project's status is "+p.Status, strings.ToLower(p.Status))
		case major == 0:
			c.add("SB-P1", project, "", subject, NotChecked, "the Postgres version wasn't read", "")
		case major < 15:
			c.add("SB-P1", project, "", subject, Fail, fmt.Sprintf("Postgres %d is past Supabase's support", major), "postgres "+strconv.Itoa(major))
		default:
			c.add("SB-P1", project, "", subject, Pass, fmt.Sprintf("running, Postgres %d", major), "postgres "+strconv.Itoa(major))
		}
		if paused {
			for _, id := range []string{"SB-A1", "SB-A2", "SB-B1", "SB-B2", "SB-N1"} {
				c.add(id, project, "", subject, NotChecked, "the project is paused", "")
			}
			continue
		}

		c.advisor("SB-A1", project, subject, "Security", p.Security, sb.Source)
		c.advisor("SB-A2", project, subject, "Performance", p.Performance, sb.Source)

		// SB-B1 and SB-B2: backups.
		switch {
		case !p.BackupsRead:
			c.add("SB-B1", project, "", subject, NotChecked, "backups couldn't be read", "")
			c.add("SB-B2", project, "", subject, NotChecked, "backups couldn't be read", "")
		case p.PITR != nil && *p.PITR:
			c.add("SB-B1", project, "", subject, Pass, "point-in-time recovery is on", "pitr")
			c.add("SB-B2", project, "", subject, Pass, "point-in-time recovery is on", "on")
		default:
			if p.LastBackup.IsZero() {
				c.add("SB-B1", project, "", subject, Fail, "Supabase holds no completed backup (the Free plan has none)", "none")
			} else if c.now.Sub(p.LastBackup).Hours() > 48 {
				c.add("SB-B1", project, "", subject, Fail, "the last completed backup is from "+p.LastBackup.Format("2006-01-02"), "stale")
			} else {
				c.add("SB-B1", project, "", subject, Pass, "a completed backup from "+p.LastBackup.Format("2006-01-02"), "daily")
			}
			c.add("SB-B2", project, "", subject, Fail, "point-in-time recovery is off", "off")
		}

		// SB-N1: SSL enforced.
		switch {
		case p.SSLEnforced == nil:
			c.add("SB-N1", project, "", subject, NotChecked, "SSL enforcement couldn't be read", "")
		case *p.SSLEnforced:
			c.add("SB-N1", project, "", subject, Pass, "the database accepts SSL connections only", "enforced")
		default:
			c.add("SB-N1", project, "", subject, Fail, "the database accepts connections without SSL", "not enforced")
		}

		c.recorded("SB-T1", project, "", subject, project+":"+subject, "restore")
		if isLinked {
			c.colocated(project, subject, p)
		}
	}
}

// advisor scores one advisor: errors fail, warnings warn.
func (c *checker) advisor(id, project, subject, name string, l *supabase.Lints, source string) {
	switch {
	case l == nil && source == "cli":
		c.add(id, project, "", subject, NotChecked, "advisors need a personal access token", "")
	case l == nil:
		c.add(id, project, "", subject, NotChecked, "the "+name+" Advisor couldn't be read", "")
	case l.Errors > 0:
		c.add(id, project, "", subject, Fail, fmt.Sprintf("%d errors, %d warnings: %s", l.Errors, l.Warns, strings.Join(l.Titles, "; ")),
			fmt.Sprintf("%d errors, %d warnings", l.Errors, l.Warns))
	case l.Warns > 0:
		c.add(id, project, "", subject, Warn, fmt.Sprintf("no errors, %d warnings: %s", l.Warns, strings.Join(l.Titles, "; ")),
			fmt.Sprintf("0 errors, %d warnings", l.Warns))
	default:
		c.add(id, project, "", subject, Pass, "no errors or warnings", "clean")
	}
}

// supabaseLinks maps a Supabase project ref to the Railway project (by the
// name findings use) that uses it.
func (c *checker) supabaseLinks() map[string]string {
	out := map[string]string{}
	if c.snap.Supabase == nil {
		return out
	}
	labelOf := func(id, name string) string {
		if l := c.label[id]; l != "" {
			return l
		}
		return name
	}
	// From the clones: repo -> ref, repo -> Railway project.
	byPath := map[string][]string{}
	for _, l := range c.snap.Links {
		if l.Path != "" {
			byPath[l.Path] = appendUnique(byPath[l.Path], labelOf(l.ProjectID, l.Project))
		}
	}
	for _, r := range c.snap.Repos {
		if r.SupabaseRef == "" || out[r.SupabaseRef] != "" {
			continue
		}
		if ps := byPath[r.Path]; len(ps) > 0 {
			sort.Strings(ps)
			out[r.SupabaseRef] = ps[0]
		}
	}
	railwayNames := map[string]string{}
	if c.snap.Railway != nil {
		for _, p := range c.snap.Railway.Projects {
			railwayNames[squash(p.Name)] = labelOf(p.ID, p.Name)
		}
	}
	for _, p := range c.snap.Supabase.Projects {
		if out[p.Ref] != "" {
			continue
		}
		if r := c.v.SupabaseLinks[p.Name]; r != "" {
			out[p.Ref] = r
		} else if r := railwayNames[squash(p.Name)]; r != "" {
			out[p.Ref] = r
		}
	}
	return out
}

// colocated is X-4: the Railway project's services run in the same area as
// the database, so every query doesn't cross a continent.
func (c *checker) colocated(project, subject string, p supabase.Project) {
	area := supabaseArea(p.Region)
	if c.snap.Railway == nil {
		return
	}
	var regions, far []string
	for _, rp := range c.snap.Railway.Projects {
		name := c.label[rp.ID]
		if name == "" {
			name = rp.Name
		}
		if name != project || rp.Environment == nil {
			continue
		}
		for _, s := range rp.Environment.Services {
			if s.Kind == "database" || s.Kind == "utility-image" || s.LatestDeployment == nil {
				continue
			}
			for _, r := range s.LatestDeployment.Regions {
				regions = appendUnique(regions, r)
				if railwayArea(r) != area {
					far = appendUnique(far, s.Name+" in "+r)
				}
			}
		}
	}
	sort.Strings(regions)
	switch {
	case len(regions) == 0:
		c.add("X-4", project, "", subject, NotChecked, "no service's region was read", "")
	case area == "":
		c.add("X-4", project, "", subject, NotChecked, "the Supabase region "+p.Region+" isn't mapped yet", "")
	case len(far) > 0:
		sort.Strings(far)
		c.add("X-4", project, "", subject, Fail, "the database is in "+p.Region+"; "+strings.Join(far, ", "), p.Region+" vs "+strings.Join(regions, " "))
	default:
		c.add("X-4", project, "", subject, Pass, "the database ("+p.Region+") and services ("+strings.Join(regions, ", ")+") share an area", p.Region+" with "+strings.Join(regions, " "))
	}
}

// squash keeps a name's letters and digits, so "examplestore-ai" matches "example-store-ai".
func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, strings.ToLower(s))
}

// The areas are groups of regions a few milliseconds apart.
func supabaseArea(region string) string {
	switch {
	case strings.HasPrefix(region, "us-west-"):
		return "us-west"
	case strings.HasPrefix(region, "us-east-"), region == "ca-central-1":
		return "us-east"
	case strings.HasPrefix(region, "eu-"):
		return "europe"
	case region == "ap-southeast-1":
		return "southeast-asia"
	}
	return ""
}

func railwayArea(region string) string {
	switch {
	case strings.HasPrefix(region, "us-west"):
		return "us-west"
	case strings.HasPrefix(region, "us-east"):
		return "us-east"
	case strings.HasPrefix(region, "europe-"):
		return "europe"
	case strings.HasPrefix(region, "asia-southeast"):
		return "southeast-asia"
	}
	return region
}

// pgMajor reads the major version from "15.8.1.044" or "17.4.1".
func pgMajor(v string) int {
	n, _ := strconv.Atoi(strings.SplitN(v, ".", 2)[0])
	return n
}
