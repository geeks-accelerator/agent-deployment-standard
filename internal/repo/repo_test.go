package repo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseRemote(t *testing.T) {
	cases := map[string]string{
		"git@github.com:example-org/alpha.git":        "example-org/alpha",
		"https://github.com/example-org/alpha.git":    "example-org/alpha",
		"https://github.com/example-org/alpha":        "example-org/alpha",
		"https://token@github.com/example-org/alpha/": "example-org/alpha",
		"ssh://git@github.com/Example-Org/Alpha.git":  "Example-Org/Alpha",
		"git@github-work:example-org/alpha.git":       "example-org/alpha",
		"git@github.com-work:example-org/alpha.git":   "example-org/alpha",
		"ssh://git@github-work/example-org/alpha.git": "example-org/alpha",
		"git@gitlab.com:example-org/alpha.git":        "",
		"git@githubber:example-org/alpha.git":         "",
		"https://github.com/example-org/alpha/extra":  "",
		"": "",
	}
	for in, want := range cases {
		if got := ParseRemote(in); got != want {
			t.Errorf("ParseRemote(%q) = %q, want %q", in, got, want)
		}
	}
}

// write creates files under root; a trailing slash makes a directory.
func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

const gitConfig = "[core]\n\tbare = false\n[remote \"upstream\"]\n\turl = git@github.com:other/fork.git\n[remote \"origin\"]\n\turl = git@github.com:example-org/alpha.git\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n"

func TestScan(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		".git/config":                   gitConfig,
		".railway/railway.ts":           "",
		"site/railway.toml":             "",
		"supabase/config.toml":          "",
		".github/dependabot.yml":        "",
		".github/workflows/ci.yml":      "",
		".github/workflows/notes.md":    "",
		"SECURITY.md":                   "",
		"LICENSE":                       "",
		"node_modules/pkg/railway.json": "", // skipped directory
		"a/b/c/railway.json":            "", // too deep
		"nested/.git/config":            gitConfig,
		"nested/railway.json":           "", // belongs to the nested repo
	})
	r, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if r.Remote != "example-org/alpha" {
		t.Errorf("remote = %q, want origin's", r.Remote)
	}
	var formats []string
	for _, c := range r.RailwayConfig {
		formats = append(formats, c.Path+"="+c.Format)
	}
	if got := strings.Join(formats, " "); got != ".railway/railway.ts=railway.ts site/railway.toml=railway.toml" {
		t.Errorf("railway config = %s", got)
	}
	if len(r.SupabaseConfig) != 1 || r.Dependabot != ".github/dependabot.yml" || len(r.Workflows) != 1 || !r.SecurityPolicy || !r.License {
		t.Errorf("repo = %+v", r)
	}
}

func TestScanWorktree(t *testing.T) {
	root := t.TempDir()
	main := filepath.Join(root, "main")
	wt := filepath.Join(root, "wt")
	write(t, main, map[string]string{".git/config": gitConfig, ".git/worktrees/wt/commondir": "../..\n"})
	write(t, wt, map[string]string{".git": "gitdir: " + filepath.Join(main, ".git/worktrees/wt") + "\n"})
	r, err := Scan(wt)
	if err != nil || r.Remote != "example-org/alpha" {
		t.Errorf("worktree remote = %q, err = %v", r.Remote, err)
	}
}

func TestDiscover(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"one/.git/":              "",
		"group/two/.git/":        "",
		"group/three/deep/.git/": "", // three levels down: past the limit
		"node_modules/x/.git/":   "",
	})
	got, err := Discover(root, 2)
	if err != nil {
		t.Fatal(err)
	}
	var rel []string
	for _, p := range got {
		r, _ := filepath.Rel(root, p)
		rel = append(rel, filepath.ToSlash(r))
	}
	if strings.Join(rel, " ") != "group/two one" {
		t.Errorf("Discover = %v", rel)
	}
}

func TestStubAndDeclines(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"CLAUDE.md": "# Project\n\nNothing about deployment here.\n",
		"AGENTS.md": `# Deployment

This project follows the Agent Deployment Standard:
https://github.com/example-org/agent-deployment-standard/blob/v1.2.0/STANDARD.md

Declined items, with reasons:
- RW-N1: one replica is load-bearing; the rate limiter is in memory
- RW-H3 (worker): migrations run at startup and take up to four minutes
* X-6: not a real decline, but a valid list marker
- not an item

Project-specific notes:
- RW-B3: this is a note, not a decline
`,
		".railway/railway.ts": "export default defineRailway(() => project(\"x\", { variables: { managed: false }, resources: [] }))",
	})
	r, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	s := r.Stub
	if s == nil || s.File != "AGENTS.md" || s.Ref != "v1.2.0" {
		t.Fatalf("stub = %+v", s)
	}
	want := []Decline{
		{ID: "RW-N1", Reason: "one replica is load-bearing; the rate limiter is in memory"},
		{ID: "RW-H3", Service: "worker", Reason: "migrations run at startup and take up to four minutes"},
		{ID: "X-6", Reason: "not a real decline, but a valid list marker"},
	}
	if len(s.Declines) != len(want) {
		t.Fatalf("declines = %+v", s.Declines)
	}
	for i := range want {
		if s.Declines[i] != want[i] {
			t.Errorf("decline %d = %+v, want %+v", i, s.Declines[i], want[i])
		}
	}
	if len(r.RailwayConfig) != 1 || r.RailwayConfig[0].Variables != "unmanaged" {
		t.Errorf("railway config = %+v", r.RailwayConfig)
	}
}

func TestIaCVariables(t *testing.T) {
	root := t.TempDir()
	cases := map[string]string{
		"variables: { managed: true }":         "managed",
		"variables={'managed': False}":         "unmanaged",
		"Variables: Variables{Managed: false}": "unmanaged",
		"no mention":                           "",
	}
	for body, want := range cases {
		p := filepath.Join(root, "railway.ts")
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := iacVariables(p); got != want {
			t.Errorf("iacVariables(%q) = %q, want %q", body, got, want)
		}
	}
	if s := findStub(t.TempDir()); s != nil {
		t.Errorf("a repo with no stub should have none: %+v", s)
	}
}

func TestBuildInputs(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		".nvmrc":            "26.12.1\n",
		"package.json":      `{"name":"x","engines":{"node":">=26"}}`,
		"Dockerfile.worker": "ARG BASE=node\nFROM node:26.12-bookworm-slim AS build\nFROM build AS test\nFROM ${BASE}:26\nFROM --platform=linux/amd64 nginx:1.27.3\nFROM scratch\n",
		".dockerignore":     "docs\n",
		"docs/x.md":         "",
		"data/y.json":       "",
	})
	r, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	var nv, bi []string
	for _, v := range r.NodeVersions {
		nv = append(nv, v.File+"="+v.Value)
	}
	for _, v := range r.BaseImages {
		bi = append(bi, v.Value)
	}
	if strings.Join(nv, " ") != ".nvmrc=26.12.1 Dockerfile.worker FROM=26.12-bookworm-slim package.json engines.node=>=26" {
		t.Errorf("node versions = %v", nv)
	}
	if strings.Join(bi, " ") != "node:26.12-bookworm-slim nginx:1.27.3" {
		t.Errorf("base images = %v; stage names, scratch and ARG images are left out", bi)
	}
	if r.BuildIgnore != ".dockerignore" || strings.Join(r.DocsOrData, " ") != "data/ docs/" {
		t.Errorf("ignore %q, docs/data %v", r.BuildIgnore, r.DocsOrData)
	}
}
