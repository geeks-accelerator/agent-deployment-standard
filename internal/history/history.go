// Package history saves audit results and follows each finding across runs:
// when it first failed, when it was fixed, whether it came back.
package history

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/audit"
)

// FileName is the results file name for a run: its UTC time, sortable.
func FileName(t time.Time) string { return t.UTC().Format("2006-01-02T150405Z") + ".json" }

// MaxGap is the longest a saved history goes without a new run while the
// audit keeps running: an unchanged run is still saved once the latest saved
// run is this old, so measurements are kept at least daily.
const MaxGap = 24 * time.Hour

// Save writes res into dir, unless every finding matches the latest saved
// run, that run is under MaxGap old, and always is false. It returns the path
// written, or "" when skipped.
func Save(dir string, res *audit.Results, always bool) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if !always {
		runs, err := Load(dir)
		if err != nil {
			return "", err
		}
		if last := len(runs) - 1; last >= 0 && Same(runs[last], res) && res.TakenAt.Sub(runs[last].TakenAt) < MaxGap {
			return "", nil
		}
	}
	b, err := json.Marshal(res) // compact: history is kept in git
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, FileName(res.TakenAt))
	if _, err := os.Stat(path); err == nil {
		return "", fmt.Errorf("%s already exists", path)
	}
	return path, os.WriteFile(path, append(b, '\n'), 0o644)
}

// Same reports whether two runs found the same things: the same keys with
// the same status and value. Reasons are left out, since they can mention ages.
func Same(a, b *audit.Results) bool {
	sig := func(r *audit.Results) []string {
		out := make([]string, 0, len(r.Findings))
		for _, f := range r.Findings {
			out = append(out, f.Key()+"\x00"+string(f.Status)+"\x00"+f.Value)
		}
		sort.Strings(out)
		return out
	}
	x, y := sig(a), sig(b)
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

// Load reads every results file in dir, oldest first. It reads every schema
// version up to the current one.
func Load(dir string) ([]*audit.Results, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var runs []*audit.Results
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		r, err := LoadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		runs = append(runs, r)
	}
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].TakenAt.Before(runs[j].TakenAt) })
	return runs, nil
}

// LoadFile reads one results file.
func LoadFile(path string) (*audit.Results, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r audit.Results
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if r.Schema < 1 || r.Schema > audit.SchemaVersion {
		return nil, fmt.Errorf("%s: results schema %d isn't one this version reads (1 to %d)", path, r.Schema, audit.SchemaVersion)
	}
	return &r, nil
}

func bad(s audit.Status) bool { return s == audit.Fail || s == audit.Warn }

// Entry is one finding's history.
type Entry struct {
	Key         string        `json:"key"`
	Latest      audit.Finding `json:"latest"`
	FirstBad    *time.Time    `json:"firstBad,omitempty"`  // the first run it failed or warned
	OpenSince   *time.Time    `json:"openSince,omitempty"` // the start of the current failing streak
	FixedAt     *time.Time    `json:"fixedAt,omitempty"`   // the last time it went from bad to good
	Regressions int           `json:"regressions"`         // times it went bad again after a fix
	Gone        bool          `json:"gone"`                // missing from the latest run
}

// DaysOpen is how long the current failing streak has lasted at now.
func (e Entry) DaysOpen(now time.Time) int {
	if e.OpenSince == nil {
		return 0
	}
	return int(now.Sub(*e.OpenSince).Hours() / 24)
}

// Timeline follows every finding key through the runs, oldest first.
func Timeline(runs []*audit.Results) []Entry {
	type state struct {
		e       Entry
		wasBad  bool
		fixedEv bool
	}
	byKey := map[string]*state{}
	var order []string
	for i, r := range runs {
		at := r.TakenAt
		seen := map[string]bool{}
		for _, f := range r.Findings {
			k := f.Key()
			seen[k] = true
			s, ok := byKey[k]
			if !ok {
				s = &state{e: Entry{Key: k}}
				byKey[k] = s
				order = append(order, k)
			}
			s.e.Latest, s.e.Gone = f, false
			switch {
			case bad(f.Status) && !s.wasBad:
				t := at
				if s.e.FirstBad == nil {
					s.e.FirstBad = &t
				} else if s.fixedEv {
					s.e.Regressions++
				}
				s.e.OpenSince = &t
				s.wasBad = true
			case !bad(f.Status) && f.Status != audit.NotChecked && s.wasBad:
				t := at
				s.e.FixedAt, s.e.OpenSince, s.wasBad, s.fixedEv = &t, nil, false, true
			}
		}
		if i == len(runs)-1 {
			for _, k := range order {
				if !seen[k] {
					byKey[k].e.Gone = true
				}
			}
		}
	}
	out := make([]Entry, 0, len(order))
	for _, k := range order {
		out = append(out, byKey[k].e)
	}
	return out
}

// Diff is what changed between two runs.
type Diff struct {
	Fixed     []audit.Finding `json:"fixed"`     // was fail or warn, now pass or declined
	New       []audit.Finding `json:"new"`       // fail or warn now, and not before
	Changed   []audit.Finding `json:"changed"`   // still bad, but the value changed
	NowApply  []audit.Finding `json:"nowApply"`  // keys that didn't exist before
	Gone      []audit.Finding `json:"gone"`      // keys that no longer exist
	Unchanged int             `json:"unchanged"` // same status and value
}

// Compare lists what changed from prev to cur.
func Compare(prev, cur *audit.Results) Diff {
	old := map[string]audit.Finding{}
	for _, f := range prev.Findings {
		old[f.Key()] = f
	}
	var d Diff
	seen := map[string]bool{}
	for _, f := range cur.Findings {
		k := f.Key()
		seen[k] = true
		o, ok := old[k]
		switch {
		case !ok:
			d.NowApply = append(d.NowApply, f)
			if bad(f.Status) {
				d.New = append(d.New, f)
			}
		case bad(o.Status) && !bad(f.Status) && f.Status != audit.NotChecked:
			d.Fixed = append(d.Fixed, f)
		case !bad(o.Status) && bad(f.Status):
			d.New = append(d.New, f)
		case bad(f.Status) && (o.Status != f.Status || o.Value != f.Value):
			d.Changed = append(d.Changed, f)
		default:
			d.Unchanged++
		}
	}
	for _, f := range prev.Findings {
		if !seen[f.Key()] {
			d.Gone = append(d.Gone, f)
		}
	}
	return d
}
