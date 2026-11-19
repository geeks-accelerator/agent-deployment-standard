// Package repo reads what the standard needs from a local clone: which
// deployment config files it has and where its GitHub remote points. It only
// reads, and only the files named here.
package repo

import (
	"bufio"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Repo is what was found in one local clone.
type Repo struct {
	Path           string       `json:"path"`
	Remote         string       `json:"remote,omitempty"` // "owner/name" on GitHub, from the origin remote
	RailwayConfig  []ConfigFile `json:"railwayConfig,omitempty"`
	SupabaseConfig []string     `json:"supabaseConfig,omitempty"` // paths to supabase/config.toml
	Dependabot     string       `json:"dependabot,omitempty"`     // path to .github/dependabot.yml
	Workflows      []string     `json:"workflows,omitempty"`
	SecurityPolicy bool         `json:"securityPolicy"`
	License        bool         `json:"license"`
	Stub           *Stub        `json:"stub,omitempty"` // the pointer to the standard, when the repo has one

	// Build inputs.
	NodeVersions []VersionPin `json:"nodeVersions,omitempty"` // engines.node, .nvmrc, .node-version, Dockerfile FROM node
	BaseImages   []VersionPin `json:"baseImages,omitempty"`   // every Dockerfile FROM, with its file
	BuildIgnore  string       `json:"buildIgnore,omitempty"`  // .dockerignore or .railwayignore at the root
	DocsOrData   []string     `json:"docsOrData,omitempty"`   // top-level docs/ or data/ folders the build context would carry

	// SupabaseRef is the project this clone is linked to (supabase/.temp/project-ref).
	SupabaseRef string `json:"supabaseRef,omitempty"`

	// GitHub inputs.
	WorkflowFiles     []Workflow        `json:"workflowFiles,omitempty"`
	DependabotEntries []DependabotEntry `json:"dependabotEntries,omitempty"`
	Ecosystems        []Ecosystem       `json:"ecosystems,omitempty"`
}

// VersionPin is a version or image named in a file.
type VersionPin struct {
	File  string `json:"file"`
	Value string `json:"value"`
}

// Stub is a repo's pointer to the Agent Deployment Standard (STANDARD.md,
// "Adopting the standard in a repo"), with the items the project declines.
type Stub struct {
	File     string    `json:"file"`          // relative to the repo root
	Ref      string    `json:"ref,omitempty"` // the release tag the link pins, or "main"
	Declines []Decline `json:"declines,omitempty"`
}

// Decline is one item a project declines in writing. It counts as met.
type Decline struct {
	ID      string `json:"id"`
	Service string `json:"service,omitempty"` // empty means every service in the project
	Reason  string `json:"reason"`
}

// ConfigFile is one Railway config file, by format.
type ConfigFile struct {
	Path   string `json:"path"`   // relative to the repo root
	Format string `json:"format"` // railway.ts, railway.py, railway.go, railway.json or railway.toml
	// Variables is "unmanaged" or "managed" when an IaC file says who owns
	// service variables, and empty when it doesn't say.
	Variables string `json:"variables,omitempty"`
}

// skip lists directories never worth walking.
var skip = map[string]bool{
	".git": true, "node_modules": true, ".next": true, "dist": true, "build": true, "vendor": true,
	".venv": true, "venv": true, ".worktrees": true, "__pycache__": true, ".turbo": true, "coverage": true,
}

// maxDepth bounds how deep Scan looks: files at most two directories down
// (apps/web/railway.json), so site/railway.toml and .railway/railway.ts are found.
const maxDepth = 2

// Scan reads one clone at path.
func Scan(path string) (Repo, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Repo{}, err
	}
	r := Repo{Path: abs}
	if url, err := originURL(abs); err == nil {
		r.Remote = ParseRemote(url)
	}
	err = filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable entries are skipped, not fatal
		}
		rel, _ := filepath.Rel(abs, p)
		rel = filepath.ToSlash(rel)
		depth := strings.Count(rel, "/")
		if d.IsDir() {
			if p != abs && (skip[d.Name()] || depth >= maxDepth || isRepo(p)) {
				return filepath.SkipDir // a nested repo is scanned on its own
			}
			if p != abs && depth == 0 && (d.Name() == "docs" || d.Name() == "data") {
				r.DocsOrData = append(r.DocsOrData, rel+"/")
			}
			return nil
		}
		name, dir := d.Name(), filepath.Base(filepath.Dir(p))
		switch {
		case name == "railway.json" || name == "railway.toml":
			r.RailwayConfig = append(r.RailwayConfig, ConfigFile{Path: rel, Format: name})
		case dir == ".railway" && (name == "railway.ts" || name == "railway.py" || name == "railway.go"):
			r.RailwayConfig = append(r.RailwayConfig, ConfigFile{Path: rel, Format: name, Variables: iacVariables(p)})
		case dir == "supabase" && name == "config.toml":
			r.SupabaseConfig = append(r.SupabaseConfig, rel)
		case rel == ".github/dependabot.yml" || rel == ".github/dependabot.yaml":
			r.Dependabot = rel
		case strings.HasPrefix(rel, ".github/workflows/") && depth == 2 && (strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".yaml")):
			r.Workflows = append(r.Workflows, rel)
		case rel == "SECURITY.md" || rel == ".github/SECURITY.md":
			r.SecurityPolicy = true
		case depth == 0 && (strings.HasPrefix(name, "LICENSE") || strings.HasPrefix(name, "LICENCE")):
			r.License = true
		case depth == 0 && (name == ".nvmrc" || name == ".node-version"):
			if v := firstLine(p); v != "" {
				r.NodeVersions = append(r.NodeVersions, VersionPin{File: rel, Value: v})
			}
		case depth == 0 && name == "package.json":
			if v := enginesNode(p); v != "" {
				r.NodeVersions = append(r.NodeVersions, VersionPin{File: rel + " engines.node", Value: v})
			}
		case depth == 0 && (name == ".dockerignore" || name == ".railwayignore") && r.BuildIgnore == "":
			r.BuildIgnore = rel
		case strings.HasPrefix(name, "Dockerfile") && !strings.HasSuffix(name, ".md"):
			for _, img := range dockerFroms(p) {
				r.BaseImages = append(r.BaseImages, VersionPin{File: rel, Value: img})
				if n, tag, ok := strings.Cut(img, ":"); ok && (n == "node" || strings.HasSuffix(n, "/node")) {
					r.NodeVersions = append(r.NodeVersions, VersionPin{File: rel + " FROM", Value: tag})
				}
			}
		}
		return nil
	})
	if err == nil {
		r.Stub = findStub(abs)
		r.readWorkflows()
		if v := firstLine(filepath.Join(abs, "supabase", ".temp", "project-ref")); len(v) == 20 && strings.Trim(v, "abcdefghijklmnopqrstuvwxyz") == "" {
			r.SupabaseRef = v
		}
	}
	return r, err
}

// stubFiles are where a project keeps its pointer stub, in the order checked.
var stubFiles = []string{"CLAUDE.md", "AGENTS.md", "docs/deployment.md", "DEPLOYMENT.md"}

var (
	stubLink    = regexp.MustCompile(`agent-deployment-standard/blob/([\w.-]+)/STANDARD\.md`)
	declineLine = regexp.MustCompile(`^\s*[-*]\s+((?:RW|GH|CF|SB)-[A-Z]\d+|X-\d+)(?:\s*\(([^)]+)\))?\s*:\s*(.+?)\s*$`)
)

// findStub reads the first stub file that links the standard. Declines are
// the list under a line mentioning "Declined items", up to the next heading
// or the first line that isn't part of the list.
func findStub(root string) *Stub {
	for _, f := range stubFiles {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil || len(b) > 1<<20 {
			continue
		}
		text := string(b)
		m := stubLink.FindStringSubmatch(text)
		if m == nil {
			continue
		}
		s := &Stub{File: f, Ref: m[1]}
		in := false
		for _, line := range strings.Split(text, "\n") {
			trimmed := strings.TrimSpace(line)
			switch {
			case strings.Contains(strings.ToLower(trimmed), "declined items"):
				in = true
			case in && strings.HasPrefix(trimmed, "#"):
				in = false
			case in && trimmed == "":
			case in:
				d := declineLine.FindStringSubmatch(line)
				if d == nil {
					if !strings.HasPrefix(trimmed, "-") && !strings.HasPrefix(trimmed, "*") {
						in = false
					}
					continue
				}
				s.Declines = append(s.Declines, Decline{ID: d[1], Service: strings.TrimSpace(d[2]), Reason: d[3]})
			}
		}
		return s
	}
	return nil
}

var managedRe = regexp.MustCompile(`(?is)variables\W{0,40}?managed\W{0,6}(true|false)`)

// iacVariables reports what an IaC file says about variable ownership.
func iacVariables(path string) string {
	b, err := os.ReadFile(path)
	if err != nil || len(b) > 1<<20 {
		return ""
	}
	m := managedRe.FindSubmatch(b)
	if m == nil {
		return ""
	}
	if strings.EqualFold(string(m[1]), "true") {
		return "managed"
	}
	return "unmanaged"
}

func firstLine(path string) string {
	b, err := os.ReadFile(path)
	if err != nil || len(b) > 4096 {
		return ""
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(b)), "\n")
	return strings.TrimSpace(line)
}

var enginesRe = regexp.MustCompile(`"engines"\s*:\s*\{[^}]*"node"\s*:\s*"([^"]+)"`)

func enginesNode(path string) string {
	b, err := os.ReadFile(path)
	if err != nil || len(b) > 1<<20 {
		return ""
	}
	if m := enginesRe.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}

var fromRe = regexp.MustCompile(`(?im)^\s*FROM\s+(?:--platform=\S+\s+)?(\S+)(?:\s+AS\s+(\S+))?`)

// dockerFroms lists the external images a Dockerfile builds from, leaving
// out its own stage names, scratch, and images named by a build argument.
func dockerFroms(path string) []string {
	b, err := os.ReadFile(path)
	if err != nil || len(b) > 1<<20 {
		return nil
	}
	stages := map[string]bool{}
	var out []string
	for _, m := range fromRe.FindAllStringSubmatch(string(b), -1) {
		img := m[1]
		external := !stages[strings.ToLower(img)] && !strings.EqualFold(img, "scratch") && !strings.Contains(img, "$")
		if m[2] != "" {
			stages[strings.ToLower(m[2])] = true
		}
		if external {
			out = append(out, img)
		}
	}
	return out
}

// Discover finds clones under root, at most depth directories down.
func Discover(root string, depth int) ([]string, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	var found []string
	err = filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(abs, p)
		level := 0
		if rel != "." {
			level = strings.Count(filepath.ToSlash(rel), "/") + 1
		}
		if p != abs && skip[d.Name()] {
			return filepath.SkipDir
		}
		if isRepo(p) {
			found = append(found, p)
		}
		if level >= depth {
			return filepath.SkipDir
		}
		return nil
	})
	sort.Strings(found)
	return found, err
}

func isRepo(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// originURL reads the origin remote's URL from the repo's git config,
// following a .git file (worktrees, submodules) to the real git directory.
func originURL(dir string) (string, error) {
	gitDir := filepath.Join(dir, ".git")
	if fi, err := os.Stat(gitDir); err == nil && !fi.IsDir() {
		b, err := os.ReadFile(gitDir)
		if err != nil {
			return "", err
		}
		target := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(b)), "gitdir:"))
		if !filepath.IsAbs(target) {
			target = filepath.Join(dir, target)
		}
		gitDir = target
		// A worktree's config lives in the main repo's git directory.
		if b, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil {
			common := strings.TrimSpace(string(b))
			if !filepath.IsAbs(common) {
				common = filepath.Join(gitDir, common)
			}
			gitDir = common
		}
	}
	f, err := os.Open(filepath.Join(gitDir, "config"))
	if err != nil {
		return "", err
	}
	defer f.Close()
	inOrigin := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") {
			inOrigin = line == `[remote "origin"]`
			continue
		}
		if inOrigin {
			if k, v, ok := strings.Cut(line, "="); ok && strings.TrimSpace(k) == "url" {
				return strings.TrimSpace(v), nil
			}
		}
	}
	return "", fs.ErrNotExist
}

// githubRemote matches GitHub remotes, including SSH host aliases such as
// git@github-work:owner/name.git (a Host entry in ~/.ssh/config for a second account).
var githubRemote = regexp.MustCompile(`^(?:https?://(?:[^@/]+@)?github\.com/|ssh://git@github(?:\.com|[-.][\w.-]+)/|git@github(?:\.com|[-.][\w.-]+):)([^/]+)/([^/]+?)(?:\.git)?/?$`)

// ParseRemote turns a GitHub remote URL into "owner/name", or "" when the
// remote isn't on GitHub. An SSH alias counts as GitHub when its name starts
// with "github" (github-work, github.com-work).
func ParseRemote(url string) string {
	m := githubRemote.FindStringSubmatch(strings.TrimSpace(url))
	if m == nil {
		return ""
	}
	return m[1] + "/" + m[2]
}
