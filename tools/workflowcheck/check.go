// Package workflowcheck checks this repo's GitHub Actions workflows for what lets another repo
// change, or read the secrets of, a job here: an action or reusable workflow called at a branch or
// tag instead of a full commit SHA, and a job that hands every secret on with `secrets: inherit`.
//
// A change on the default branch of a workflow called at `@main` runs in this repo's next job, with
// that job's token and every secret `secrets: inherit` passes it. The release job holds
// `packages: write`, so such a change could publish a tampered plugin image.
//
// One exception, by name: a job that calls a reusable workflow of turbot/shipyard-workflows at
// exactly `@v0` (shipyardV0). Shipyard's fixed files call it that way on purpose: one Shipyard
// release moves `v0` for every repo that uses it, and only that release moves the tag, so pinning
// it here to a SHA would hold this repo back from every Shipyard fix. The exception reaches no
// further: that repo at any other ref, a step action from it, and every other repo still need a
// full commit SHA, and `secrets: inherit` is refused on every job.
//
// Its test reads the workflows that will be live (Workflows) and fails on any problem, so `go test
// ./...` in CI stops a change that brings either back.
package workflowcheck

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

var fullSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// shipyardV0 is the one `uses:` a job may call at a tag: a reusable workflow of
// turbot/shipyard-workflows at exactly `v0` (see the package comment for why).
var shipyardV0 = regexp.MustCompile(`^turbot/shipyard-workflows/\.github/workflows/[A-Za-z0-9_.-]+\.yml@v0$`)

// Problems returns what is wrong with one workflow file, one line each: every `uses:` (a job's
// reusable workflow or a step's action) that is not pinned to a full commit SHA with a trailing
// comment naming the branch or tag it stands for, and every job with `secrets: inherit`. A local
// action (`./…`) and a container image (`docker://…`) are not refs to another repo and pass, and
// so does a job's call of a Shipyard reusable workflow at `@v0` (shipyardV0). A file with no jobs
// (a parked dependabot.yml, say) is no workflow and has none.
func Problems(data []byte) ([]string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 {
		return nil, nil
	}
	jobs := mapValue(doc.Content[0], "jobs")
	if jobs == nil || jobs.Kind != yaml.MappingNode {
		return nil, nil
	}
	var problems []string
	for i := 0; i+1 < len(jobs.Content); i += 2 {
		id, job := jobs.Content[i].Value, jobs.Content[i+1]
		if job.Kind != yaml.MappingNode {
			continue
		}
		for j := 0; j+1 < len(job.Content); j += 2 {
			key, val := job.Content[j], job.Content[j+1]
			switch key.Value {
			case "uses":
				if val.Kind == yaml.ScalarNode && shipyardV0.MatchString(val.Value) {
					continue
				}
				if p := usesProblem(key, val); p != "" {
					problems = append(problems, fmt.Sprintf("job %s: %s", id, p))
				}
			case "secrets":
				if val.Kind == yaml.ScalarNode && val.Value == "inherit" {
					problems = append(problems, fmt.Sprintf("job %s: secrets: inherit hands the called workflow every repository and organisation secret; pass only the ones it declares", id))
				}
			case "steps":
				if val.Kind != yaml.SequenceNode {
					continue
				}
				for n, step := range val.Content {
					uses := mapValue(step, "uses")
					if uses == nil {
						continue
					}
					if p := usesProblem(mapKey(step, "uses"), uses); p != "" {
						problems = append(problems, fmt.Sprintf("job %s step %d: %s", id, n+1, p))
					}
				}
			}
		}
	}
	return problems, nil
}

// usesProblem says what is wrong with one `uses:` value, or returns "".
func usesProblem(key, val *yaml.Node) string {
	ref := val.Value
	if strings.HasPrefix(ref, "./") || strings.HasPrefix(ref, "docker://") {
		return ""
	}
	at := strings.LastIndex(ref, "@")
	if at < 0 {
		return fmt.Sprintf("uses %s with no ref; pin it to a full commit SHA", ref)
	}
	if !fullSHA.MatchString(ref[at+1:]) {
		return fmt.Sprintf("uses %s at %q, which another repo can move; pin it to a full commit SHA", ref[:at], ref[at+1:])
	}
	comment := val.LineComment
	if comment == "" {
		comment = key.LineComment
	}
	if strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(comment), "#")) == "" {
		return fmt.Sprintf("uses %s at a SHA with no trailing comment naming the branch or tag it stands for", ref[:at])
	}
	return ""
}

func mapKey(m *yaml.Node, name string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == name {
			return m.Content[i]
		}
	}
	return nil
}

func mapValue(m *yaml.Node, name string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == name {
			return m.Content[i+1]
		}
	}
	return nil
}

// Workflows returns the workflow files under root that will be live once any parked change is
// moved into place, by name, each the path to read. A fleet run cannot push a change under
// .github/workflows/, so it parks the edited copy in .github/pending/ for a person to move over the
// live file: a copy there stands for the live file of the same name, and a new one is a workflow
// to come.
func Workflows(root string) (map[string]string, error) {
	files := map[string]string{}
	for _, dir := range []string{".github/workflows", ".github/pending"} {
		entries, err := os.ReadDir(filepath.Join(root, dir))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			ext := filepath.Ext(e.Name())
			if e.IsDir() || (ext != ".yml" && ext != ".yaml") {
				continue
			}
			files[e.Name()] = filepath.Join(root, dir, e.Name())
		}
	}
	return files, nil
}
