package guard

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/audit"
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

// checklistRow matches a STANDARD.md §13 row: | ID | Item | Level | Applies to | Checked by | Fixed by |
var checklistRow = regexp.MustCompile(`(?m)^\| ((?:RW|GH|CF|SB)-[A-Z]\d+|X-\d+) \| ([^|]+) \| (R|Rec|N) \| ([^|]+) \| ([^|]+) \| ([^|]+) \|$`)

// The scorecard runs exactly the checklist: same IDs, same levels, same
// "checked by", same "fixed by".
func TestChecklistMatchesCode(t *testing.T) {
	std, err := os.ReadFile(filepath.Join(root, "STANDARD.md"))
	if err != nil {
		t.Fatal(err)
	}
	section := string(std)
	if i := strings.Index(section, "## 13. The standard checklist"); i >= 0 {
		section = section[i:]
		if j := strings.Index(section[3:], "\n## "); j >= 0 {
			section = section[:j+3]
		}
	} else {
		t.Fatal("STANDARD.md has no §13 checklist")
	}
	rows := map[string][]string{}
	for _, m := range checklistRow.FindAllStringSubmatch(section, -1) {
		rows[m[1]] = m
	}
	code := map[string]audit.Item{}
	for _, it := range audit.Items() {
		code[it.ID] = it
		row, ok := rows[it.ID]
		if !ok {
			t.Errorf("%s is scored but missing from the STANDARD.md checklist", it.ID)
			continue
		}
		if row[3] != it.Level.Short() {
			t.Errorf("%s runs as %s but the checklist says %s", it.ID, it.Level.Short(), row[3])
		}
		if got := strings.Join(it.CheckedBy, ", "); strings.TrimSpace(row[5]) != got {
			t.Errorf("%s is checked by %q in code but %q in the checklist", it.ID, got, strings.TrimSpace(row[5]))
		}
		switch it.Work {
		case audit.RepoChange, audit.Setting, audit.Case, audit.Drill:
			if strings.TrimSpace(row[6]) != string(it.Work) {
				t.Errorf("%s is fixed by %q in code but %q in the checklist", it.ID, it.Work, strings.TrimSpace(row[6]))
			}
		default:
			t.Errorf("%s has no kind of work (%q); every item is repo, setting, case or drill", it.ID, it.Work)
		}
		// A drill is what --recorded records, so the two name the same items.
		recorded := false
		for _, c := range it.CheckedBy {
			recorded = recorded || c == "recorded"
		}
		if recorded != (it.Work == audit.Drill) {
			t.Errorf("%s: checked by %q but fixed by %q; drill and recorded go together", it.ID, strings.Join(it.CheckedBy, ", "), it.Work)
		}
		if !strings.Contains(string(std), "**"+it.ID+" ") {
			t.Errorf("%s has a checklist row but no item text (**%s ...**) in STANDARD.md", it.ID, it.ID)
		}
	}
	for id := range rows {
		if _, ok := code[id]; !ok {
			t.Errorf("%s is in the checklist but the scorecard doesn't run it", id)
		}
	}
}

// "Last verified" is no earlier than the newest source read in §14.
func TestLastVerified(t *testing.T) {
	std, _ := os.ReadFile(filepath.Join(root, "STANDARD.md"))
	m := regexp.MustCompile(`(?m)^\*\*Last verified:\*\* (\d{4}-\d{2}-\d{2})$`).FindSubmatch(std)
	if m == nil {
		t.Fatal(`STANDARD.md needs a "**Last verified:** YYYY-MM-DD" line`)
	}
	newest := ""
	for _, r := range regexp.MustCompile(`read (\d{4}-\d{2}-\d{2})`).FindAllSubmatch(std, -1) {
		if string(r[1]) > newest {
			newest = string(r[1])
		}
	}
	if string(m[1]) < newest {
		t.Errorf("Last verified is %s, but a source was read %s", m[1], newest)
	}
}

// Writing rule: no em dashes in the docs agents copy from.
func TestNoEmDashes(t *testing.T) {
	for _, f := range []string{"STANDARD.md", "README.md", "AGENTS.md", "docs/adopting.md", "docs/recipes.md"} {
		b, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			continue
		}
		if strings.Contains(string(b), "—") {
			t.Errorf("%s contains an em dash", f)
		}
	}
}

// Read-only REST: the GitHub and Cloudflare providers only send GET requests.
func TestGitHubOnlyGets(t *testing.T) {
	write := regexp.MustCompile(`http\.Method(Post|Put|Patch|Delete)|"--method",\s*"(POST|PUT|PATCH|DELETE)"|-X\s*(POST|PUT|PATCH|DELETE)`)
	files, _ := filepath.Glob(filepath.Join(root, "internal/providers/github/*.go"))
	cf, _ := filepath.Glob(filepath.Join(root, "internal/providers/cloudflare/*.go"))
	sb, _ := filepath.Glob(filepath.Join(root, "internal/providers/supabase/*.go"))
	files = append(files, cf...)
	files = append(files, sb...)
	if len(files) < 2 {
		t.Fatal("no GitHub or Cloudflare provider source found")
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		if write.Match(b) {
			t.Errorf("%s sends a write request; providers only read", f)
		}
		// The Supabase CLI path may only run read-only subcommands.
		if strings.Contains(f, "supabase") && regexp.MustCompile(`"(update|delete|create|push|reset|link|advisors|login)"`).Match(b) {
			t.Errorf("%s names a Supabase CLI subcommand that writes (or db advisors, which creates a login role)", f)
		}
		// SQL goes to the logs endpoint only, never to the database: the
		// database/query endpoint runs SQL with access to every row.
		if strings.Contains(f, "supabase") && regexp.MustCompile(`database/query|/sql\b|database/migrations`).Match(b) {
			t.Errorf("%s names an endpoint that runs SQL against the database", f)
		}
		if strings.Contains(string(b), "secret-scanning/alerts") && !strings.Contains(string(b), "hide_secret=true") {
			t.Errorf("%s reads secret-scanning alerts without hide_secret=true", f)
		}
	}
}

// The standard version the scorecard reports is the one STANDARD.md states.
func TestStandardVersionMatches(t *testing.T) {
	std, _ := os.ReadFile(filepath.Join(root, "STANDARD.md"))
	m := regexp.MustCompile(`(?m)^\*\*Version:\*\* (\d+\.\d+)`).FindSubmatch(std)
	if m == nil {
		t.Fatal(`STANDARD.md needs a "**Version:** X.Y" line`)
	}
	if string(m[1]) != audit.StandardVersion {
		t.Errorf("audit.StandardVersion is %s, but STANDARD.md says %s", audit.StandardVersion, m[1])
	}
}
