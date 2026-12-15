package threatmodel

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// repoRoot is the repository root, two levels above this package.
const repoRoot = "../.."

// modelTerms is what THREAT-MODEL.md must name: its three parts, then each asset, input and
// control the issue asks for. A term is matched as written, ignoring case.
var modelTerms = []string{
	// the parts
	"## Assets",
	"## Inputs",
	"## Boundaries and their controls",
	// assets
	"release binaries",
	"registry image",
	"token",
	"secrets",
	// inputs
	"partition configuration",
	"date_time",
	"extractor",
	"generate/main.go",
	// controls
	"registry-publish.yml",
	"v*",
	"test-pr",
	"read-only",
	"commit sha",
	"go.sum",
	"tools/releasecheck",
	// no listener
	"no network listener",
	"plugin transport",
}

// modelProblems lists the terms the threat model does not name.
func modelProblems(doc string) []string {
	var problems []string
	lower := strings.ToLower(doc)
	for _, term := range modelTerms {
		if !strings.Contains(lower, strings.ToLower(term)) {
			problems = append(problems, "THREAT-MODEL.md does not name "+strconv.Quote(term))
		}
	}
	return problems
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

var pinnedAction = regexp.MustCompile(`@[0-9a-f]{40}$`)

// testPRProblems checks the pull request workflow keeps the controls the threat model names: a
// read-only token, a checkout that keeps no credentials, no secrets, and actions pinned to a commit.
func testPRProblems(data []byte, raw string) []string {
	var wf map[string]any
	if err := yaml.Unmarshal(data, &wf); err != nil {
		return []string{"test-pr.yml does not parse: " + err.Error()}
	}
	var problems []string

	perms := asMap(wf["permissions"])
	if len(perms) != 1 || perms["contents"] != "read" {
		problems = append(problems, "test-pr.yml permissions are not exactly contents: read")
	}
	if strings.Contains(raw, "secrets.") {
		problems = append(problems, "test-pr.yml reads a secret")
	}

	for name, j := range asMap(wf["jobs"]) {
		job := asMap(j)
		// a job's permissions are a map of scopes, or one string such as write-all
		if str, ok := job["permissions"].(string); ok {
			problems = append(problems, "test-pr.yml job "+name+" sets permissions: "+str)
		}
		for scope, level := range asMap(job["permissions"]) {
			if level != "read" && level != "none" {
				problems = append(problems, "test-pr.yml job "+name+" asks for "+scope+": "+toString(level))
			}
		}
		// a job that calls a reusable workflow is held to the same pin, and passes it no secrets
		if uses, _ := job["uses"].(string); uses != "" && !pinnedAction.MatchString(uses) {
			problems = append(problems, "test-pr.yml job "+name+" calls "+uses+", not pinned to a commit")
		}
		if _, ok := job["secrets"]; ok {
			problems = append(problems, "test-pr.yml job "+name+" passes secrets to a workflow")
		}
		steps, _ := job["steps"].([]any)
		for _, s := range steps {
			step := asMap(s)
			uses, _ := step["uses"].(string)
			if uses == "" {
				continue
			}
			if !pinnedAction.MatchString(uses) {
				problems = append(problems, "test-pr.yml job "+name+" uses "+uses+", not pinned to a commit")
			}
			if strings.HasPrefix(uses, "actions/checkout@") {
				if asMap(step["with"])["persist-credentials"] != false {
					problems = append(problems, "test-pr.yml job "+name+" checks out without persist-credentials: false")
				}
			}
		}
	}
	return problems
}

func toString(v any) string {
	s, _ := v.(string)
	return s
}

// releaseProblems checks the release workflow runs on version tags and nothing else.
func releaseProblems(data []byte) []string {
	var wf map[string]any
	if err := yaml.Unmarshal(data, &wf); err != nil {
		return []string{"registry-publish.yml does not parse: " + err.Error()}
	}
	triggers := asMap(wf["on"])
	push := asMap(triggers["push"])
	tags, _ := push["tags"].([]any)
	var problems []string
	if len(triggers) != 1 || push == nil {
		problems = append(problems, "registry-publish.yml runs on more than a push")
	}
	if len(tags) == 0 {
		problems = append(problems, "registry-publish.yml does not run on tags")
	}
	for k := range push {
		if k != "tags" {
			problems = append(problems, "registry-publish.yml push trigger also filters on "+k)
		}
	}
	return problems
}

// listenerProblems lists the places the plugin's own Go code opens a network listener or starts a
// server. It reads every non-test Go file under root.
func listenerProblems(t *testing.T, root string) []string {
	t.Helper()
	var problems []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "dist", "lib":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		// the local names of the packages that open listeners or start servers
		local := map[string]string{}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			switch p {
			case "net", "net/http", "google.golang.org/grpc":
				name := filepath.Base(p)
				if imp.Name != nil {
					name = imp.Name.Name
				}
				local[name] = p
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok || local[id.Name] == "" {
				return true
			}
			name := sel.Sel.Name
			if strings.HasPrefix(name, "Listen") || strings.HasPrefix(name, "Serve") || name == "Server" || name == "NewServer" {
				rel, _ := filepath.Rel(root, path)
				problems = append(problems, rel+": "+id.Name+"."+name+" opens a listener or starts a server")
			}
			return true
		})
		return nil
	})
	require.NoError(t, err)
	return problems
}

// The threat model exists and names what the issue asks for.
func TestThreatModelNamesAssetsInputsAndControls(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join(repoRoot, "THREAT-MODEL.md"))
	require.NoError(t, err, "the repo keeps a THREAT-MODEL.md at its root")
	assert.Empty(t, modelProblems(string(doc)))
}

// Every control the threat model names is still in the repository.
func TestNamedControlsHold(t *testing.T) {
	for _, p := range []string{
		".github/workflows/registry-publish.yml",
		".github/workflows/test-pr.yml",
		"tools/releasecheck/main.go",
		"go.sum",
		"generate/main.go",
		".goreleaser.yml",
	} {
		_, err := os.Stat(filepath.Join(repoRoot, p))
		assert.NoError(t, err, "THREAT-MODEL.md names %s", p)
	}

	testPR, err := os.ReadFile(filepath.Join(repoRoot, ".github/workflows/test-pr.yml"))
	require.NoError(t, err)
	assert.Empty(t, testPRProblems(testPR, string(testPR)))

	release, err := os.ReadFile(filepath.Join(repoRoot, ".github/workflows/registry-publish.yml"))
	require.NoError(t, err)
	assert.Empty(t, releaseProblems(release))

	// test-pr runs the release check on the binaries it builds
	assert.Contains(t, string(testPR), "./tools/releasecheck")
}

// The plugin opens no network listener of its own.
func TestPluginOpensNoListener(t *testing.T) {
	assert.Empty(t, listenerProblems(t, repoRoot))
}

// The checks fail on the weakening the threat model exists to catch.
func TestChecksCatchWeakenedBoundaries(t *testing.T) {
	t.Run("an empty or partial threat model is not enough", func(t *testing.T) {
		assert.NotEmpty(t, modelProblems(""))
		doc, err := os.ReadFile(filepath.Join(repoRoot, "THREAT-MODEL.md"))
		require.NoError(t, err)
		without := strings.ReplaceAll(string(doc), "tools/releasecheck", "")
		assert.Contains(t, strings.Join(modelProblems(without), "\n"), "tools/releasecheck")
	})

	t.Run("test-pr with a write token, a moved tag or a kept credential fails", func(t *testing.T) {
		bad := `
permissions:
  contents: write
jobs:
  test:
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5
`
		got := strings.Join(testPRProblems([]byte(bad), bad), "\n")
		assert.Contains(t, got, "not exactly contents: read")
		assert.Contains(t, got, "actions/checkout@v4, not pinned")
		assert.Contains(t, got, "persist-credentials: false")
		assert.NotContains(t, got, "setup-go")

		jobLevel := `
permissions:
  contents: read
jobs:
  a:
    permissions: write-all
    steps: []
  b:
    uses: someone/workflows/.github/workflows/x.yml@main
    secrets: inherit
`
		got = strings.Join(testPRProblems([]byte(jobLevel), jobLevel), "\n")
		assert.Contains(t, got, "job a sets permissions: write-all")
		assert.Contains(t, got, "job b calls someone/workflows/.github/workflows/x.yml@main, not pinned")
		assert.Contains(t, got, "job b passes secrets")

		withSecret := `
permissions:
  contents: read
jobs:
  test:
    steps:
      - run: echo ${{ secrets.TOKEN }}
`
		assert.Contains(t, strings.Join(testPRProblems([]byte(withSecret), withSecret), "\n"), "reads a secret")
	})

	t.Run("a release that runs on a branch push or by hand fails", func(t *testing.T) {
		onBranch := "on:\n  push:\n    tags: ['v*']\n    branches: [develop]\n"
		assert.NotEmpty(t, releaseProblems([]byte(onBranch)))
		byHand := "on:\n  push:\n    tags: ['v*']\n  workflow_dispatch:\n"
		assert.NotEmpty(t, releaseProblems([]byte(byHand)))
		noTags := "on:\n  push:\n    branches: [main]\n"
		assert.NotEmpty(t, releaseProblems([]byte(noTags)))
	})

	t.Run("plugin code that opens a listener fails", func(t *testing.T) {
		dir := t.TempDir()
		src := `package x

import (
	"net"
	nethttp "net/http"
)

func f() {
	_, _ = net.Listen("tcp", ":0")
	_ = nethttp.ListenAndServe(":0", nil)
}
`
		require.NoError(t, os.WriteFile(filepath.Join(dir, "x.go"), []byte(src), 0o600))
		// a test file's listener is not plugin code
		require.NoError(t, os.WriteFile(filepath.Join(dir, "x_test.go"), []byte(src), 0o600))
		got := listenerProblems(t, dir)
		assert.Len(t, got, 2)
		assert.Contains(t, strings.Join(got, "\n"), "net.Listen")
		assert.Contains(t, strings.Join(got, "\n"), "nethttp.ListenAndServe")
	})
}
