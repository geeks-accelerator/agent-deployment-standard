package guard

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const root = "../.."

// No third-party modules: the standard library only.
func TestNoDependencies(t *testing.T) {
	mod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if regexp.MustCompile(`(?m)^\s*require\b`).Match(mod) {
		t.Fatal("go.mod has a require directive; this module uses the standard library only")
	}
	if _, err := os.Stat(filepath.Join(root, "go.sum")); err == nil {
		t.Fatal("go.sum exists; this module uses the standard library only")
	}
}

// Read-only: no GraphQL mutation appears in non-test source.
func TestNoMutations(t *testing.T) {
	mutation := regexp.MustCompile(`\bmutation\b`)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "testdata") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if mutation.Match(src) {
			t.Errorf("%s mentions a GraphQL mutation; the scorecard only reads", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The supported Go lines are stated the same way in go.mod, the CI matrix and AGENTS.md.
func TestGoLinesAgree(t *testing.T) {
	mod, _ := os.ReadFile(filepath.Join(root, "go.mod"))
	m := regexp.MustCompile(`(?m)^go (\d+\.\d+)`).FindSubmatch(mod)
	if m == nil {
		t.Fatal("go.mod has no go directive")
	}
	min := string(m[1])
	ci, err := os.ReadFile(filepath.Join(root, ".github/workflows/ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ci), `"`+min+`.x"`) {
		t.Errorf("ci.yml's Go matrix doesn't include the go.mod minimum %s", min)
	}
	agents, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(agents), "Go "+min) {
		t.Errorf("AGENTS.md doesn't name the minimum Go version %s", min)
	}
}
