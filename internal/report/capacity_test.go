package report

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/audit"
)

func meas(project, service, subject string, kv ...any) []audit.Measurement {
	var out []audit.Measurement
	for i := 0; i < len(kv); i += 2 {
		out = append(out, audit.Measurement{Project: project, Service: service, Subject: subject, Name: kv[i].(string), Value: kv[i+1].(float64)})
	}
	return out
}

func capRun(day int, ms ...[]audit.Measurement) *audit.Results {
	r := &audit.Results{Schema: audit.SchemaVersion, TakenAt: time.Date(2026, 11, day, 12, 0, 0, 0, time.UTC), Projects: map[string]audit.Score{}}
	for _, m := range ms {
		r.Measurements = append(r.Measurements, m...)
	}
	return r
}

func svc(mem, p95cpu, replicas float64) []audit.Measurement {
	return meas("alpha", "web", "", "memory_peak_gb", mem, "memory_p95_gb", mem/2, "memory_limit_gb", 32.0,
		"cpu_peak_vcpu", 0.5, "cpu_p95_vcpu", p95cpu, "cpu_limit_vcpu", 32.0, "replicas", replicas, "p95_ms", 120.0)
}

func db(deadlocks, commits, hit, read float64) []audit.Measurement {
	return meas("alpha", "", "supabase alpha-db", "max_connections", 60.0, "connections", 12.0, "memory_used_pct", 40.0, "swap_used_pct", 10.0,
		"deadlocks_total", deadlocks, "rollbacks_total", 5.0, "commits_total", commits, "blocks_hit_total", hit, "blocks_read_total", read,
		"temp_bytes_total", 0.0, "statements_total", 1000.0, "statement_seconds_total", 2.0)
}

func TestCapacityHints(t *testing.T) {
	prev := capRun(1, svc(1, 0.01, 2), meas("alpha", "web", "/data", "used_mb", 1000.0, "limit_mb", 5000.0), db(0, 100, 990, 10),
		meas("alpha", "", "", "estimated_memory_usage_gb", 43200.0, "estimated_cpu_usage", 4320.0, "estimated_network_tx_gb", 2.0))
	cur := capRun(8, svc(2, 0.01, 2), meas("alpha", "web", "/data", "used_mb", 2000.0, "limit_mb", 5000.0), db(3, 400, 1980, 120),
		meas("alpha", "", "", "estimated_memory_usage_gb", 86400.0, "estimated_cpu_usage", 4320.0, "estimated_network_tx_gb", 2.0))
	c := CapacityOf(cur, prev)
	if c.Since == "" || len(c.Services) != 1 || len(c.Storage) != 1 || len(c.Databases) != 1 || len(c.Projects) != 1 {
		t.Fatalf("capacity: %+v", c)
	}
	h := strings.Join(c.Services[0].Hints, "|")
	if !strings.Contains(h, "idle") || !strings.Contains(h, "2 replicas") || c.Services[0].Replicas != "2" || !strings.Contains(h, "up 100%") {
		t.Errorf("service hints: %q", h)
	}
	if s := c.Storage[0]; s.Pct != 40 || s.Change != "+1.00 GB" || !strings.Contains(s.FullIn, "weeks") {
		t.Errorf("storage: %+v (1 GB a week with 2.9 GB free is about 3 weeks)", s)
	}
	d := c.Databases[0]
	if !strings.Contains(d.Since, "3 deadlocks") || !strings.Contains(d.Since, "300 commits") || !strings.Contains(strings.Join(d.Hints, "|"), "deadlocks") {
		t.Errorf("database since: %+v", d)
	}
	if !strings.Contains(strings.Join(d.Hints, "|"), "from memory") {
		t.Errorf("a 94%% cache hit should hint: %+v", d)
	}
	if p := c.Projects[0]; p.Memory != "2.00 GB" || p.CPU != "0.10 vCPU" || !strings.Contains(p.Change, "memory up 100%") {
		t.Errorf("project usage: %+v", p)
	}
}

func TestCapacityResetAndFirstRun(t *testing.T) {
	c := CapacityOf(capRun(2, db(1, 50, 10, 0)), capRun(1, db(5, 500, 10, 0)))
	if c.Databases[0].Since != "statistics were reset since the previous run" {
		t.Errorf("counters that went down mean a reset: %q", c.Databases[0].Since)
	}
	first := CapacityOf(capRun(1, svc(1, 0.3, 1), meas("alpha", "web", "/data", "used_mb", 10.0, "limit_mb", 5000.0)), nil)
	if first.Since != "" || first.Storage[0].Change != "" || len(first.Services[0].Hints) != 0 {
		t.Errorf("a first run has no changes or growth hints: %+v", first)
	}
	if !CapacityOf(capRun(1), nil).Empty() {
		t.Error("no measurements, no section")
	}
}

func TestHTMLCapacitySection(t *testing.T) {
	cur := capRun(8, meas("<b>alpha</b>", "web", "/data", "used_mb", 2000.0, "limit_mb", 5000.0))
	var buf bytes.Buffer
	if err := HTML(&buf, cur, []*audit.Results{capRun(1, meas("<b>alpha</b>", "web", "/data", "used_mb", 1000.0, "limit_mb", 5000.0))}); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "<h2>Capacity</h2>") || !strings.Contains(out, "1.00 GB") || strings.Contains(out, "<b>alpha</b>") {
		t.Error("the capacity section should render, with names escaped")
	}
	buf.Reset()
	HTML(&buf, capRun(1), nil)
	if strings.Contains(buf.String(), "<h2>Capacity</h2>") {
		t.Error("no measurements, no capacity section")
	}
}

func TestCapacitySlowStatements(t *testing.T) {
	cur := capRun(2)
	for i := 0; i < 25; i++ {
		cur.SlowStatements = append(cur.SlowStatements, audit.SlowStatement{Project: "alpha", Subject: "supabase alpha-db",
			Fingerprint: fmt.Sprintf("SELECT <x> FROM t%d WHERE id = ?", i), Count: 1, MaxMs: float64(100 * i), TotalMs: float64(100 * i)})
	}
	c := CapacityOf(cur, nil)
	if c.Empty() || len(c.Slow) != maxSlowRows || c.Slow[0].Total != "2.4 s" || c.Slow[0].Target != "alpha:supabase alpha-db" {
		t.Fatalf("slow rows: %d, first %+v", len(c.Slow), c.Slow[0])
	}
	var buf bytes.Buffer
	if err := HTML(&buf, cur, nil); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "Slow statements, last day") || strings.Contains(out, "SELECT <x>") {
		t.Error("the slow table should render, with statements escaped")
	}
}
