package workflowcheck

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const sha = "e4f1a3181638032f31ee181b06cd02b331de8259"

// The release job as it should be: the shared workflow at a commit, no inherited secrets.
const pinnedRelease = `on:
  push:
    tags: ['v*']
permissions:
  contents: read
  packages: write
jobs:
  registry_publish_workflow_ghcr:
    uses: turbot/steampipe-workflows/.github/workflows/registry-publish-ghcr.yml@` + sha + ` # main
    with:
      pipeling: tailpipe
`

func TestProblems(t *testing.T) {
	t.Run("a called workflow pinned to a commit with no inherited secrets passes", func(t *testing.T) {
		wantNone(t, pinnedRelease)
	})
	t.Run("steps pinned to a commit, a local action and a container image pass", func(t *testing.T) {
		wantNone(t, `jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@`+sha+` # v7.0.1
      - uses: ./.github/actions/local
      - uses: docker://alpine:3.20
      - run: go test ./...
`)
	})
	t.Run("a file with no jobs is no workflow", func(t *testing.T) {
		wantNone(t, "version: 2\nupdates: []\n")
	})

	// The exploit: whoever can change the shared repo's main branch changes what the next v* tag
	// push runs here, with packages: write and every inherited secret.
	t.Run("the release job calling the shared workflow at main fails", func(t *testing.T) {
		wf := strings.Replace(pinnedRelease, "@"+sha+" # main", "@main", 1)
		wantProblem(t, wf, `job registry_publish_workflow_ghcr: uses turbot/steampipe-workflows/.github/workflows/registry-publish-ghcr.yml at "main"`)
	})
	t.Run("secrets: inherit fails", func(t *testing.T) {
		wf := strings.Replace(pinnedRelease, "    with:\n", "    secrets: inherit\n    with:\n", 1)
		wantProblem(t, wf, "job registry_publish_workflow_ghcr: secrets: inherit")
	})
	t.Run("a step action at a tag fails", func(t *testing.T) {
		wantProblem(t, "jobs:\n  a:\n    steps:\n      - run: true\n      - uses: actions/checkout@v4\n",
			`job a step 2: uses actions/checkout at "v4"`)
	})
	t.Run("a short SHA fails", func(t *testing.T) {
		wf := strings.Replace(pinnedRelease, sha, sha[:7], 1)
		wantProblem(t, wf, "which another repo can move")
	})
	t.Run("a ref with no @ fails", func(t *testing.T) {
		wantProblem(t, "jobs:\n  a:\n    uses: org/repo/.github/workflows/x.yml\n", "with no ref")
	})
	t.Run("a SHA with no comment naming its branch fails", func(t *testing.T) {
		wf := strings.Replace(pinnedRelease, " # main", "", 1)
		wantProblem(t, wf, "no trailing comment naming the branch or tag")
	})
	t.Run("a job calling a Shipyard reusable workflow at v0 passes", func(t *testing.T) {
		wantNone(t, shipyardJob("turbot/shipyard-workflows/.github/workflows/pr.yml@v0"))
		wantNone(t, shipyardJob("turbot/shipyard-workflows/.github/workflows/router.yml@v0"))
	})
	// Only a job's call of turbot/shipyard-workflows at exactly v0 is let through by name; every
	// other ref, place or repo still needs a full commit SHA.
	for name, c := range map[string]struct{ wf, want string }{
		"Shipyard at main fails": {
			shipyardJob("turbot/shipyard-workflows/.github/workflows/pr.yml@main"),
			`job release: uses turbot/shipyard-workflows/.github/workflows/pr.yml at "main"`,
		},
		"Shipyard at v1 fails": {
			shipyardJob("turbot/shipyard-workflows/.github/workflows/pr.yml@v1"),
			`job release: uses turbot/shipyard-workflows/.github/workflows/pr.yml at "v1"`,
		},
		"Shipyard at a tag that starts with v0 fails": {
			shipyardJob("turbot/shipyard-workflows/.github/workflows/pr.yml@v0.1"),
			`at "v0.1"`,
		},
		"a step action from Shipyard at v0 fails": {
			"jobs:\n  a:\n    steps:\n      - uses: turbot/shipyard-workflows/.github/actions/setup@v0\n",
			`job a step 1: uses turbot/shipyard-workflows/.github/actions/setup at "v0"`,
		},
		"a step naming a Shipyard workflow file at v0 fails": {
			"jobs:\n  a:\n    steps:\n      - uses: turbot/shipyard-workflows/.github/workflows/pr.yml@v0\n",
			`job a step 1: uses turbot/shipyard-workflows/.github/workflows/pr.yml at "v0"`,
		},
		"another repo's reusable workflow at v0 fails": {
			shipyardJob("turbot/steampipe-workflows/.github/workflows/pr.yml@v0"),
			`job release: uses turbot/steampipe-workflows/.github/workflows/pr.yml at "v0"`,
		},
		"a repo whose name starts with shipyard-workflows at v0 fails": {
			shipyardJob("turbot/shipyard-workflows-fork/.github/workflows/pr.yml@v0"),
			`uses turbot/shipyard-workflows-fork/.github/workflows/pr.yml at "v0"`,
		},
		"another owner's shipyard-workflows at v0 fails": {
			shipyardJob("someone/shipyard-workflows/.github/workflows/pr.yml@v0"),
			`uses someone/shipyard-workflows/.github/workflows/pr.yml at "v0"`,
		},
		"a Shipyard file outside .github/workflows at v0 fails": {
			shipyardJob("turbot/shipyard-workflows/.github/workflows/sub/pr.yml@v0"),
			`uses turbot/shipyard-workflows/.github/workflows/sub/pr.yml at "v0"`,
		},
		"secrets: inherit on a Shipyard v0 call still fails": {
			shipyardJob("turbot/shipyard-workflows/.github/workflows/router.yml@v0") + "    secrets: inherit\n",
			"job release: secrets: inherit",
		},
	} {
		t.Run(name, func(t *testing.T) { wantProblem(t, c.wf, c.want) })
	}
	t.Run("a workflow that is not YAML is an error", func(t *testing.T) {
		if _, err := Problems([]byte("jobs: [")); err == nil {
			t.Fatal("want a parse error")
		}
	})
}

func TestWorkflows(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".github/workflows/release.yml", "live release")
	write(t, root, ".github/workflows/ci.yaml", "live ci")
	write(t, root, ".github/workflows/README.md", "not a workflow")
	write(t, root, ".github/pending/release.yml", "parked release")
	write(t, root, ".github/pending/new.yml", "parked new")

	got, err := Workflows(root)
	if err != nil {
		t.Fatal(err)
	}
	if names := slices.Sorted(maps.Keys(got)); !slices.Equal(names, []string{"ci.yaml", "new.yml", "release.yml"}) {
		t.Fatalf("got %v", names)
	}
	for name, want := range map[string]string{"release.yml": "parked release", "ci.yaml": "live ci", "new.yml": "parked new"} {
		data, err := os.ReadFile(got[name])
		if err != nil || string(data) != want {
			t.Errorf("%s: got %q (%v); want %q", name, data, err, want)
		}
	}

	t.Run("no pending folder reads the live files", func(t *testing.T) {
		root := t.TempDir()
		write(t, root, ".github/workflows/ci.yml", "live")
		got, err := Workflows(root)
		if err != nil || len(got) != 1 || got["ci.yml"] != filepath.Join(root, ".github/workflows/ci.yml") {
			t.Fatalf("got %v, %v", got, err)
		}
	})
}

// This repo's workflows, as they will be once any parked copy is moved into place, call nothing at
// a ref another repo can move, save Shipyard's reusable workflows at v0, and inherit no secrets.
// The release job is the one that matters: it
// publishes the plugin image with packages: write.
func TestThisRepo(t *testing.T) {
	files, err := Workflows(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := files["registry-publish.yml"]; !ok {
		t.Fatalf("no registry-publish.yml among %v", slices.Sorted(maps.Keys(files)))
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		data, err := os.ReadFile(files[name])
		if err != nil {
			t.Fatal(err)
		}
		problems, err := Problems(data)
		if err != nil {
			t.Errorf("%s: %v", files[name], err)
		}
		for _, p := range problems {
			t.Errorf("%s: %s", files[name], p)
		}
	}
}

// shipyardJob is a workflow whose one job calls uses, as Shipyard's fixed files do.
func shipyardJob(uses string) string {
	return "on: [push]\njobs:\n  release:\n    uses: " + uses + "\n"
}

func wantNone(t *testing.T, wf string) {
	t.Helper()
	problems, err := Problems([]byte(wf))
	if err != nil || len(problems) != 0 {
		t.Fatalf("want none, got %v, %v", problems, err)
	}
}

func wantProblem(t *testing.T, wf, want string) {
	t.Helper()
	problems, err := Problems([]byte(wf))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		if strings.Contains(p, want) {
			return
		}
	}
	t.Fatalf("want a problem containing %q, got %v", want, problems)
}

func write(t *testing.T, root, rel, data string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}
