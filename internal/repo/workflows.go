package repo

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Workflow is what the standard needs from one GitHub Actions workflow file.
// It's read with a small line-based reader, not a full YAML parser: the
// workflow keys it looks for sit at fixed, conventional indentation.
type Workflow struct {
	File             string   `json:"file"`
	OnPush           bool     `json:"onPush"`
	PushBranches     bool     `json:"pushBranches"`    // push limited to branches or tags
	PushPathsFilter  bool     `json:"pushPathsFilter"` // push has paths or paths-ignore
	PushIgnoresDocs  bool     `json:"pushIgnoresDocs"` // that filter leaves out docs or Markdown
	OnPullRequest    bool     `json:"onPullRequest"`
	Schedules        []string `json:"schedules,omitempty"`
	CancelInProgress bool     `json:"cancelInProgress"`
	Jobs             int      `json:"jobs"`
	JobsWithTimeout  int      `json:"jobsWithTimeout"`
	RunsOn           []string `json:"runsOn,omitempty"`
	Uses             []string `json:"uses,omitempty"`
	Permissions      bool     `json:"permissions"` // top-level, or on every job
	IDTokenWrite     bool     `json:"idTokenWrite"`
	Release          bool     `json:"release"` // looks like a release or publish workflow
}

// DependabotEntry is one updates entry in .github/dependabot.yml.
type DependabotEntry struct {
	Ecosystem   string   `json:"ecosystem"`
	Directories []string `json:"directories"`
}

// Ecosystem is a package ecosystem the repo uses, and where.
type Ecosystem struct {
	Name      string `json:"name"`      // npm, gomod, pip, docker, github-actions
	Directory string `json:"directory"` // "/" or "/.railway"
}

var (
	jobKey      = regexp.MustCompile(`^  ([A-Za-z0-9_-]+):\s*$`)
	topKey      = regexp.MustCompile(`^([A-Za-z_"'-]+):`)
	cronRe      = regexp.MustCompile(`cron:\s*["']([^"']+)["']`)
	usesRe      = regexp.MustCompile(`uses:\s*["']?([^\s"'#]+)`)
	runsOnRe    = regexp.MustCompile(`runs-on:\s*\[?\s*["']?([\w.${}-]+)`)
	ecoRe       = regexp.MustCompile(`package-ecosystem:\s*["']?([\w-]+)`)
	dirRe       = regexp.MustCompile(`directory:\s*["']?([^\s"'#]+)`)
	dirsItemRe  = regexp.MustCompile(`^\s*-\s*["']?(/[^\s"'#]*)`)
	releaseName = regexp.MustCompile(`(?i)release|publish|deploy`)
)

// parseWorkflow reads one workflow file.
func parseWorkflow(rel, text string) Workflow {
	w := Workflow{File: rel, Release: releaseName.MatchString(filepath.Base(rel))}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(text, "\n")

	// Split into top-level blocks.
	blocks := map[string][]string{}
	inline := map[string]string{}
	cur := ""
	for _, l := range lines {
		if strings.TrimSpace(l) == "" || strings.HasPrefix(strings.TrimSpace(l), "#") {
			continue
		}
		if m := topKey.FindStringSubmatch(l); m != nil && !strings.HasPrefix(l, " ") {
			cur = strings.Trim(m[1], `"'`)
			if cur == "true" { // YAML 1.1 reads a bare `on:` key as true
				cur = "on"
			}
			inline[cur] = strings.TrimSpace(l[len(m[0]):])
			continue
		}
		if cur != "" {
			blocks[cur] = append(blocks[cur], l)
		}
	}

	// Triggers.
	on := blocks["on"]
	events := map[string]bool{}
	for _, e := range regexp.MustCompile(`[\w_]+`).FindAllString(inline["on"], -1) {
		events[e] = true
	}
	var pushBlock []string
	inPush := false
	for _, l := range on {
		indent := len(l) - len(strings.TrimLeft(l, " "))
		trimmed := strings.TrimSpace(l)
		if indent <= 2 {
			key := strings.TrimSuffix(strings.Fields(trimmed)[0], ":")
			events[key] = true
			inPush = key == "push"
			continue
		}
		if inPush {
			pushBlock = append(pushBlock, trimmed)
		}
	}
	w.OnPush, w.OnPullRequest = events["push"], events["pull_request"] || events["pull_request_target"]
	push := strings.Join(pushBlock, "\n")
	w.PushBranches = strings.Contains(push, "branches") || strings.Contains(push, "tags")
	w.PushPathsFilter = strings.Contains(push, "paths")
	if w.PushPathsFilter {
		lower := strings.ToLower(push)
		ignore := strings.Contains(lower, "paths-ignore")
		w.PushIgnoresDocs = (ignore && (strings.Contains(lower, "docs") || strings.Contains(lower, ".md"))) || !ignore
	}
	for _, m := range cronRe.FindAllStringSubmatch(strings.Join(on, "\n"), -1) {
		w.Schedules = append(w.Schedules, m[1])
	}

	// Jobs.
	jobs := blocks["jobs"]
	var jobText []string
	jobPerms := 0
	flush := func() {
		if jobText == nil {
			return
		}
		w.Jobs++
		body := strings.Join(jobText, "\n")
		if regexp.MustCompile(`(?m)^    timeout-minutes:`).MatchString(body) {
			w.JobsWithTimeout++
		}
		if regexp.MustCompile(`(?m)^    permissions:`).MatchString(body) {
			jobPerms++
		}
	}
	for _, l := range jobs {
		if jobKey.MatchString(l) {
			flush()
			jobText = []string{}
			continue
		}
		if jobText != nil {
			jobText = append(jobText, l)
		}
	}
	flush()
	w.Permissions = blocks["permissions"] != nil || inline["permissions"] != "" || (w.Jobs > 0 && jobPerms == w.Jobs)

	w.CancelInProgress = regexp.MustCompile(`cancel-in-progress:\s*(true|\$\{\{)`).MatchString(text)
	w.IDTokenWrite = regexp.MustCompile(`id-token:\s*write`).MatchString(text)
	seenRun, seenUse := map[string]bool{}, map[string]bool{}
	for _, m := range runsOnRe.FindAllStringSubmatch(text, -1) {
		if !seenRun[m[1]] {
			seenRun[m[1]] = true
			w.RunsOn = append(w.RunsOn, m[1])
		}
	}
	for _, m := range usesRe.FindAllStringSubmatch(text, -1) {
		if !seenUse[m[1]] {
			seenUse[m[1]] = true
			w.Uses = append(w.Uses, m[1])
		}
	}
	return w
}

// parseDependabot reads the updates entries of a dependabot.yml.
func parseDependabot(text string) []DependabotEntry {
	var out []DependabotEntry
	inDirs := false
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if m := ecoRe.FindStringSubmatch(l); m != nil {
			out = append(out, DependabotEntry{Ecosystem: m[1]})
			inDirs = false
			continue
		}
		if len(out) == 0 {
			continue
		}
		e := &out[len(out)-1]
		switch {
		case strings.Contains(l, "directories:"):
			inDirs = true
		case strings.Contains(l, "directory:"):
			if m := dirRe.FindStringSubmatch(l); m != nil {
				e.Directories = append(e.Directories, m[1])
			}
			inDirs = false
		case inDirs:
			if m := dirsItemRe.FindStringSubmatch(l); m != nil {
				e.Directories = append(e.Directories, m[1])
			} else if strings.TrimSpace(l) != "" {
				inDirs = false
			}
		}
	}
	return out
}

// ecosystemsAt lists the package ecosystems whose manifests sit in dir
// (repo-relative, "" for the root).
func ecosystemsAt(root, dir string) []Ecosystem {
	d := "/" + dir
	if dir == "" {
		d = "/"
	}
	has := func(names ...string) bool {
		for _, n := range names {
			if _, err := os.Stat(filepath.Join(root, dir, n)); err == nil {
				return true
			}
		}
		return false
	}
	var out []Ecosystem
	if has("package.json") {
		out = append(out, Ecosystem{Name: "npm", Directory: d})
	}
	if has("go.mod") {
		out = append(out, Ecosystem{Name: "gomod", Directory: d})
	}
	if has("requirements.txt", "pyproject.toml", "Pipfile") {
		out = append(out, Ecosystem{Name: "pip", Directory: d})
	}
	if matches, _ := filepath.Glob(filepath.Join(root, dir, "Dockerfile*")); len(matches) > 0 {
		out = append(out, Ecosystem{Name: "docker", Directory: d})
	}
	return out
}

// readWorkflows fills in the repo's workflows, Dependabot entries and ecosystems.
func (r *Repo) readWorkflows() {
	files, _ := filepath.Glob(filepath.Join(r.Path, ".github", "workflows", "*.y*ml"))
	sort.Strings(files)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil || len(b) > 1<<20 {
			continue
		}
		rel, _ := filepath.Rel(r.Path, f)
		r.WorkflowFiles = append(r.WorkflowFiles, parseWorkflow(filepath.ToSlash(rel), string(b)))
	}
	if r.Dependabot != "" {
		if b, err := os.ReadFile(filepath.Join(r.Path, r.Dependabot)); err == nil && len(b) < 1<<20 {
			r.DependabotEntries = parseDependabot(string(b))
		}
	}
	r.Ecosystems = ecosystemsAt(r.Path, "")
	r.Ecosystems = append(r.Ecosystems, ecosystemsAt(r.Path, ".railway")...)
	if len(r.WorkflowFiles) > 0 {
		r.Ecosystems = append(r.Ecosystems, Ecosystem{Name: "github-actions", Directory: "/"})
	}
}
