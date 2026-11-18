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
}

// ConfigFile is one Railway config file, by format.
type ConfigFile struct {
	Path   string `json:"path"`   // relative to the repo root
	Format string `json:"format"` // railway.ts, railway.py, railway.go, railway.json or railway.toml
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
			return nil
		}
		name, dir := d.Name(), filepath.Base(filepath.Dir(p))
		switch {
		case name == "railway.json" || name == "railway.toml":
			r.RailwayConfig = append(r.RailwayConfig, ConfigFile{Path: rel, Format: name})
		case dir == ".railway" && (name == "railway.ts" || name == "railway.py" || name == "railway.go"):
			r.RailwayConfig = append(r.RailwayConfig, ConfigFile{Path: rel, Format: name})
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
		}
		return nil
	})
	return r, err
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
