package report

import (
	"fmt"
	"sort"
	"strings"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/audit"
)

// Capacity is the report's capacity section: what the measurements say,
// with hints. It's never pass or fail; the scored items do that.
type Capacity struct {
	Since     string // the previous run compared against; "" when there is none
	Services  []ServiceUsage
	Storage   []StorageRow
	Databases []DatabaseRow
	Projects  []ProjectUsage
	Slow      []SlowRow
}

// SlowRow is one statement shape from a database's slow-statement log.
type SlowRow struct {
	Target, Statement, Count, Slowest, Total string
	total                                    float64
}

// Empty reports whether the run had no measurements to show.
func (c Capacity) Empty() bool {
	return len(c.Services)+len(c.Storage)+len(c.Databases)+len(c.Projects)+len(c.Slow) == 0
}

// ServiceUsage is one Railway service's CPU and memory over the metrics window.
type ServiceUsage struct {
	Target, CPU, Memory, Latency, Replicas string // Replicas is "" when the run didn't record them
	Hints                                  []string
	memPeak                                float64
}

// StorageRow is one volume or database disk.
type StorageRow struct {
	Target, Kind, Used, Change, FullIn string
	Pct                                int
}

// DatabaseRow is one Supabase database's readings, and what changed since the previous run.
type DatabaseRow struct {
	Target, Memory, Connections, CacheHit, AvgQuery, Since string
	Hints                                                  []string
}

// ProjectUsage is Railway's estimate of a project's usage this month,
// as monthly averages.
type ProjectUsage struct {
	Project, CPU, Memory, Network, Change string
	mem                                   float64
}

// The thresholds behind the hints. They're hints, so they aren't fleet values.
const (
	idleVCPU     = 0.05 // 95th-percentile CPU below this all window is idle
	growthFactor = 1.5  // a reading up by half since the previous run
	cacheHitLow  = 99.0 // Postgres serving under 99% of reads from memory
	minuteMonth  = 30 * 24 * 60
	maxSlowRows  = 20 // across the fleet, by total time
)

func seconds(ms float64) string {
	if ms < 1000 {
		return fmt.Sprintf("%.0f ms", ms)
	}
	return fmt.Sprintf("%.1f s", ms/1000)
}

type readings map[string]map[string]float64 // target -> name -> value

func readingsOf(r *audit.Results) readings {
	out := readings{}
	if r == nil {
		return out
	}
	for _, m := range r.Measurements {
		t := m.Target()
		if out[t] == nil {
			out[t] = map[string]float64{}
		}
		out[t][m.Name] = m.Value
	}
	return out
}

// CapacityOf builds the section from this run and the previous run with
// measurements (nil when there is none).
func CapacityOf(cur, prev *audit.Results) Capacity {
	now, before := readingsOf(cur), readingsOf(prev)
	var c Capacity
	var days float64
	if prev != nil && len(prev.Measurements) > 0 {
		c.Since = prev.TakenAt.UTC().Format("2006-01-02 15:04Z")
		days = cur.TakenAt.Sub(prev.TakenAt).Hours() / 24
	}
	targets := make([]string, 0, len(now))
	for t := range now {
		targets = append(targets, t)
	}
	sort.Strings(targets)

	for _, t := range targets {
		m, p := now[t], before[t]
		has := func(k string) bool { _, ok := m[k]; return ok }
		was := func(k string) (float64, bool) { v, ok := p[k]; return v, ok }

		if has("memory_peak_gb") {
			replicas := int(m["replicas"])
			s := ServiceUsage{Target: t, memPeak: m["memory_peak_gb"],
				CPU:    fmt.Sprintf("%.2f peak, %.2f p95 of %.0f vCPU", m["cpu_peak_vcpu"], m["cpu_p95_vcpu"], m["cpu_limit_vcpu"]),
				Memory: fmt.Sprintf("%.2f peak, %.2f p95 of %.0f GB", m["memory_peak_gb"], m["memory_p95_gb"], m["memory_limit_gb"])}
			if replicas > 0 {
				s.Replicas = fmt.Sprint(replicas)
			}
			if has("p95_ms") {
				s.Latency = fmt.Sprintf("%.0f ms", m["p95_ms"])
			}
			if m["cpu_p95_vcpu"] < idleVCPU {
				s.Hints = append(s.Hints, "idle most of the window: a candidate for sleeping when idle, or removal")
				if replicas > 1 {
					s.Hints = append(s.Hints, fmt.Sprintf("%d replicas, all mostly idle", replicas))
				}
			}
			if v, ok := was("memory_peak_gb"); ok && v > 0 && m["memory_peak_gb"] >= growthFactor*v {
				s.Hints = append(s.Hints, fmt.Sprintf("memory peak up %.0f%% since the previous run: a leak shows like this", 100*(m["memory_peak_gb"]/v-1)))
			}
			c.Services = append(c.Services, s)
		}

		if has("limit_mb") {
			c.Storage = append(c.Storage, storage(t, "volume", m["used_mb"]/1000, m["limit_mb"]/1000, p["used_mb"]/1000, hasKey(p, "used_mb"), days, true))
		}
		if has("disk_size_bytes") {
			c.Storage = append(c.Storage, storage(t, "database disk", m["disk_used_bytes"]/1e9, m["disk_size_bytes"]/1e9, p["disk_used_bytes"]/1e9, hasKey(p, "disk_used_bytes"), days, false))
		}

		if has("max_connections") {
			d := DatabaseRow{Target: t,
				Memory:      fmt.Sprintf("%.0f%% used, swap %.0f%%", m["memory_used_pct"], m["swap_used_pct"]),
				Connections: fmt.Sprintf("%.0f of %.0f", m["connections"], m["max_connections"])}
			if hit, read := m["blocks_hit_total"], m["blocks_read_total"]; hit+read > 0 {
				pct := 100 * hit / (hit + read)
				d.CacheHit = fmt.Sprintf("%.2f%%", pct)
				if pct < cacheHitLow {
					d.Hints = append(d.Hints, fmt.Sprintf("under %.0f%% of reads come from memory: the working set may not fit", cacheHitLow))
				}
			}
			if q := m["statements_total"]; q > 0 {
				d.AvgQuery = fmt.Sprintf("%.1f ms", 1000*m["statement_seconds_total"]/q)
			}
			if p != nil {
				var parts []string
				reset := false
				for _, k := range []struct{ name, label string }{{"deadlocks_total", "deadlocks"}, {"rollbacks_total", "rollbacks"}, {"commits_total", "commits"}} {
					v, ok := was(k.name)
					switch {
					case !ok:
					case m[k.name] < v:
						reset = true
					default:
						parts = append(parts, fmt.Sprintf("%.0f %s", m[k.name]-v, k.label))
					}
				}
				if v, ok := was("temp_bytes_total"); ok && m["temp_bytes_total"] >= v {
					parts = append(parts, fmt.Sprintf("%.0f MB spilled to temp files", (m["temp_bytes_total"]-v)/(1<<20)))
				}
				dq, dsec := m["statements_total"]-p["statements_total"], m["statement_seconds_total"]-p["statement_seconds_total"]
				if hasKey(p, "statements_total") && dq > 0 && dsec >= 0 {
					d.AvgQuery += fmt.Sprintf(" (%.1f ms since)", 1000*dsec/dq)
				}
				switch {
				case reset:
					d.Since = "statistics were reset since the previous run"
				default:
					d.Since = strings.Join(parts, ", ")
				}
				if v, ok := was("deadlocks_total"); ok && m["deadlocks_total"] > v {
					d.Hints = append(d.Hints, "deadlocks since the previous run")
				}
			}
			c.Databases = append(c.Databases, d)
		}

		if has("estimated_memory_usage_gb") {
			u := ProjectUsage{Project: t, mem: m["estimated_memory_usage_gb"],
				CPU:     fmt.Sprintf("%.2f vCPU", m["estimated_cpu_usage"]/minuteMonth),
				Memory:  fmt.Sprintf("%.2f GB", m["estimated_memory_usage_gb"]/minuteMonth),
				Network: fmt.Sprintf("%.1f GB", m["estimated_network_tx_gb"])}
			var up []string
			for _, k := range []struct{ name, label string }{{"estimated_memory_usage_gb", "memory"}, {"estimated_cpu_usage", "CPU"}, {"estimated_network_tx_gb", "network"}} {
				if v, ok := was(k.name); ok && v > 0 && m[k.name] >= growthFactor*v {
					up = append(up, fmt.Sprintf("%s up %.0f%%", k.label, 100*(m[k.name]/v-1)))
				}
			}
			u.Change = strings.Join(up, ", ")
			c.Projects = append(c.Projects, u)
		}
	}
	for _, s := range cur.SlowStatements {
		c.Slow = append(c.Slow, SlowRow{Target: audit.Measurement{Project: s.Project, Subject: s.Subject}.Target(), Statement: s.Fingerprint,
			Count: fmt.Sprint(s.Count), Slowest: seconds(s.MaxMs), Total: seconds(s.TotalMs), total: s.TotalMs})
	}
	sort.SliceStable(c.Slow, func(i, j int) bool { return c.Slow[i].total > c.Slow[j].total })
	if len(c.Slow) > maxSlowRows {
		c.Slow = c.Slow[:maxSlowRows]
	}
	sort.SliceStable(c.Services, func(i, j int) bool { return c.Services[i].memPeak > c.Services[j].memPeak })
	sort.SliceStable(c.Storage, func(i, j int) bool { return c.Storage[i].Pct > c.Storage[j].Pct })
	sort.SliceStable(c.Projects, func(i, j int) bool { return c.Projects[i].mem > c.Projects[j].mem })
	return c
}

func hasKey(m map[string]float64, k string) bool { _, ok := m[k]; return ok }

// storage is one row of the storage table. A volume gets a rough "full in"
// from its growth; a database disk grows on its own, so it doesn't.
func storage(target, kind string, used, size, prevUsed float64, hasPrev bool, days float64, fullIn bool) StorageRow {
	pct := 0
	if size > 0 {
		pct = int(100 * used / size)
	}
	r := StorageRow{Target: target, Kind: kind, Pct: pct, Used: fmt.Sprintf("%.2f of %.1f GB (%d%%)", used, size, pct)}
	if !hasPrev {
		return r
	}
	delta := used - prevUsed
	r.Change = fmt.Sprintf("%+.2f GB", delta)
	// A rate from less than a day is mostly noise.
	if fullIn && delta > 0 && days >= 1 {
		if weeks := (size - used) / (delta / days) / 7; weeks < 104 {
			r.FullIn = fmt.Sprintf("about %.0f weeks at this rate", weeks)
		}
	}
	return r
}

// previousWithMeasurements is the latest run before r that has measurements.
func previousWithMeasurements(past []*audit.Results) *audit.Results {
	for i := len(past) - 1; i >= 0; i-- {
		if len(past[i].Measurements) > 0 {
			return past[i]
		}
	}
	return nil
}
