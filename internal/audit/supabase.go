package audit

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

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
			for _, id := range []string{"SB-A1", "SB-A2", "SB-B1", "SB-B2", "SB-N1", "SB-D1", "SB-D4", "SB-P2", "SB-P3", "SB-P4"} {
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
			} else if age := c.now.Sub(p.LastBackup); age.Hours() > 48 {
				c.add("SB-B1", project, "", subject, Fail, "the last completed backup is from "+p.LastBackup.Format("2006-01-02")+", "+ago(age), "stale")
			} else {
				c.add("SB-B1", project, "", subject, Pass, "a completed backup from "+p.LastBackup.Format("2006-01-02")+", "+ago(age), "daily")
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
		c.disk(project, subject, p, sb.Source)
		c.dbHealth(project, subject, p, sb.Source)
		if isLinked {
			c.colocated(project, subject, p)
		}
	}
}

// freeCompute is the Free plan's compute; it has a fixed disk and a database
// quota. https://supabase.com/docs/guides/platform/database-size
const (
	freeCompute    = "ci_nano"
	freeQuotaBytes = 500 << 20
	// defaultAutoscaleMaxGB is how far Supabase grows a disk on its own when
	// the project sets no maximum.
	defaultAutoscaleMaxGB = 200
)

// disk runs SB-D1 to SB-D3 and records the disk and database sizes.
func (c *checker) disk(project, subject string, p supabase.Project, source string) {
	unread := "the disk couldn't be read"
	if source == "cli" {
		unread = "disk, compute and metrics need a personal access token"
	}
	free := p.Compute != nil && *p.Compute == freeCompute

	// SB-D1: the disk has headroom, and the database isn't read-only.
	switch {
	case p.ReadOnly != nil && *p.ReadOnly:
		c.add("SB-D1", project, "", subject, Fail, "the database is in read-only mode, so every write fails", "read-only")
	case p.Disk == nil:
		c.add("SB-D1", project, "", subject, NotChecked, unread, "")
	default:
		pct := 100 * float64(p.Disk.UsedBytes) / float64(p.Disk.SizeBytes)
		c.measure(project, "", subject, "disk_used_bytes", float64(p.Disk.UsedBytes))
		c.measure(project, "", subject, "disk_size_bytes", float64(p.Disk.SizeBytes))
		c.measure(project, "", subject, "disk_used_pct", pct)
		c.add("SB-D1", project, "", subject, c.headroom(pct),
			fmt.Sprintf("%.1f of %.1f GB used (%.0f%%)", gb(p.Disk.UsedBytes), gb(p.Disk.SizeBytes), pct), band(pct))
	}

	// SB-D2: autoscale can still grow the disk. The Free plan doesn't autoscale.
	switch {
	case free:
	case p.Disk == nil:
		c.add("SB-D2", project, "", subject, NotChecked, unread, "")
	default:
		max, set := defaultAutoscaleMaxGB, "Supabase's default maximum"
		if p.Disk.AutoscaleMaxGB != nil {
			max, set = *p.Disk.AutoscaleMaxGB, "the project's maximum"
		}
		pct := 100 * gb(p.Disk.SizeBytes) / float64(max)
		c.add("SB-D2", project, "", subject, c.headroom(pct),
			fmt.Sprintf("the disk is %.1f GB of %s, %d GB (%.0f%%)", gb(p.Disk.SizeBytes), set, max, pct), band(pct))
	}

	// SB-D3: a Free plan database stays under its quota.
	if p.DatabaseBytes != nil {
		c.measure(project, "", subject, "database_bytes", *p.DatabaseBytes)
	}
	switch {
	case p.Compute == nil && source == "cli":
		c.add("SB-D3", project, "", subject, NotChecked, unread, "")
	case p.Compute == nil:
		c.add("SB-D3", project, "", subject, NotChecked, "the compute size couldn't be read, so the plan isn't known", "")
	case !free:
	case p.DatabaseBytes == nil:
		c.add("SB-D3", project, "", subject, NotChecked, "the database size couldn't be read", "")
	default:
		pct := 100 * *p.DatabaseBytes / freeQuotaBytes
		c.add("SB-D3", project, "", subject, c.headroom(pct),
			fmt.Sprintf("the database is %.0f MB of the Free plan's 500 MB (%.0f%%)", *p.DatabaseBytes/(1<<20), pct), band(pct))
	}
}

// dbHealth runs SB-D4 and SB-P2 to SB-P4 from the metrics scrape, and
// records its readings and running totals. The readings are from the moment
// of the scrape, not averages.
func (c *checker) dbHealth(project, subject string, p supabase.Project, source string) {
	m := p.Metrics
	if m == nil {
		why := "the metrics scrape couldn't be read"
		if source == "cli" {
			why = "disk, compute and metrics need a personal access token"
		}
		for _, id := range []string{"SB-D4", "SB-P2", "SB-P3", "SB-P4"} {
			c.add(id, project, "", subject, NotChecked, why, "")
		}
		return
	}
	measure := func(name string, v float64) { c.measure(project, "", subject, name, v) }
	for name, v := range map[string]float64{
		"connections": m.Backends, "max_connections": m.MaxConnections, "longest_xact_seconds": m.LongestXactSeconds,
		"wal_size_mb": m.WALSizeMB, "deadlocks_total": m.DeadlocksTotal, "rollbacks_total": m.RollbacksTotal,
		"commits_total": m.CommitsTotal, "blocks_hit_total": m.BlocksHitTotal, "blocks_read_total": m.BlocksReadTotal,
		"temp_bytes_total": m.TempBytesTotal, "statements_total": m.StatementsTotal, "statement_seconds_total": m.StatementSecondsTotal,
	} {
		measure(name, v)
	}

	// SB-D4: no replication slot holds WAL.
	if m.SlotLagBytes == nil {
		c.add("SB-D4", project, "", subject, Pass, "no replication slots", "no slots")
	} else {
		lag := *m.SlotLagBytes
		measure("slot_lag_bytes", lag)
		st, value := Pass, "under 100 MB"
		switch {
		case lag >= float64(c.v.SlotLagWarnMB)*(1<<20):
			st, value = Warn, fmt.Sprintf("%d MB or more", c.v.SlotLagWarnMB)
		case lag >= 100<<20:
			value = fmt.Sprintf("100 to %d MB", c.v.SlotLagWarnMB)
		}
		c.add("SB-D4", project, "", subject, st, fmt.Sprintf("the furthest-behind replication slot holds %.0f MB of WAL", lag/(1<<20)), value)
	}

	// SB-P2: memory fits the compute, judged by swap activity: pages read
	// back from swap, per second, over the minute between two scrapes. That
	// is what slows a database short of memory. Memory in use, swap in use
	// and memory commitment are recorded, not judged: Postgres fills memory
	// with cache, swap can hold parked pages for weeks without harm, and
	// Linux doesn't enforce the commit limit, so small instances run past it.
	if m.MemTotalBytes > 0 {
		swap := 0.0
		if m.SwapTotalBytes > 0 {
			swap = 100 * (1 - m.SwapFreeBytes/m.SwapTotalBytes)
		}
		measure("memory_used_pct", 100*(1-m.MemAvailableBytes/m.MemTotalBytes))
		measure("swap_used_pct", swap)
	}
	if m.SwapInPagesTotal != nil {
		measure("swap_in_pages_total", *m.SwapInPagesTotal)
	}
	if m.CommittedBytes != nil && m.CommitLimitBytes != nil && *m.CommitLimitBytes > 0 {
		measure("memory_commit_pct", 100**m.CommittedBytes / *m.CommitLimitBytes)
	}
	if m.SwapInPerSecond == nil {
		c.add("SB-P2", project, "", subject, NotChecked, "swap activity wasn't measured: it needs two metrics scrapes a minute apart", "")
	} else {
		r, limit := *m.SwapInPerSecond, float64(c.v.SwapInWarnPerSecond)
		measure("swap_in_per_sec", r)
		st, value := Pass, fmt.Sprintf("under %d pages/s", c.v.SwapInWarnPerSecond)
		if r >= limit {
			st, value = Warn, fmt.Sprintf("%d pages/s or more", c.v.SwapInWarnPerSecond)
		}
		c.add("SB-P2", project, "", subject, st, fmt.Sprintf("%.1f pages a second read back from swap over %.0f seconds", r, m.SwapInWindowSeconds), value)
	}

	// SB-P3: connections have headroom.
	if m.MaxConnections <= 0 {
		c.add("SB-P3", project, "", subject, NotChecked, "the connection limit wasn't in the scrape", "")
	} else {
		pct := 100 * m.Backends / m.MaxConnections
		st := Pass
		if pct >= float64(c.v.ConnectionWarnPercent) {
			st = Warn
		}
		c.add("SB-P3", project, "", subject, st, fmt.Sprintf("%.0f of %.0f connections in use (%.0f%%) at the scrape", m.Backends, m.MaxConnections, pct), band(pct))
	}

	// SB-P4: no long-running transaction.
	limit := float64(c.v.LongTransactionMinutes) * 60
	if m.LongestXactSeconds >= limit {
		c.add("SB-P4", project, "", subject, Warn, fmt.Sprintf("a transaction has been open for %.0f minutes", m.LongestXactSeconds/60), fmt.Sprintf("%d minutes or more", c.v.LongTransactionMinutes))
	} else {
		c.add("SB-P4", project, "", subject, Pass, fmt.Sprintf("the longest open transaction is %.0f seconds", m.LongestXactSeconds), fmt.Sprintf("under %d minutes", c.v.LongTransactionMinutes))
	}
}

// gb is decimal gigabytes, as Supabase's dashboard shows them.
func gb(b int64) float64 { return float64(b) / 1e9 }

// ago is a rough age, such as "20 hours ago" or "3 days ago".
func ago(d time.Duration) string {
	if h := int(d.Hours()); h < 48 {
		return fmt.Sprintf("%d hours ago", h)
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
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
