# Threat model

This is the threat model of the Chaos plugin for Tailpipe. It says what is worth protecting, who or
what can reach the code, and which control holds each boundary, so a change to a boundary or a
control can be checked against it. A change that weakens a control below, or adds an input, an
asset or a network listener this file does not name, updates this file in the same pull request.
`tools/threatmodel` checks the parts of it a machine can check.

The plugin is a test fixture: it generates fake rows for other Tailpipe plugins to be tested
against. It holds no credentials of its own and talks to no service. Most of the risk is in how it
is built and released, because users install the released binary and run it with their own
privileges.

## Assets

- **The release binaries and the registry image.** The plugin is built for Linux and macOS (amd64
  and arm64) and published as an OCI image to the GitHub Container Registry. A user who installs it
  with `tailpipe plugin install chaos` runs it on their machine, so a tampered binary is code
  execution there. This is the asset that matters most.
- **The release job's token and secrets.** The tag-triggered release job holds a `GITHUB_TOKEN`
  with `packages: write` (to publish the image) and, because the workflow passes `secrets: inherit`,
  every secret the repository can see. Leaking them, or running attacker-chosen code beside them, is
  the second risk.
- **The base branch and the tags.** `develop` is what releases are cut from; a `v*` tag is what
  starts a release.
- **The module supply chain.** The Go modules in `go.mod` and `go.sum` end up inside the binary.

The plugin keeps no user data. The rows it emits are fake, and the data it reads (below) is test
data the operator supplied.

## Inputs

| Input | Who writes it | Where it is read |
|---|---|---|
| Partition configuration (`~/.tailpipe/config/chaos.tpc`), including the `row_count` option | The operator, on their own machine | Decoded by HCL into `DateTimeSourceConfig` and the other source configs, then validated |
| Artifact files for the `date_time` table | The operator chooses the artifact source and location; the files' contents come from wherever that points | Read by the SDK's artifact source and passed as bytes to `DateTimeExtractor.Extract`, which decodes them as JSON into `rows.DateTime` values. The extractor opens no file, runs nothing and builds no path from what it reads |
| The folder argument of `generate/main.go` | The developer running the generator | Joined into the paths of the test log files the tool writes. It is a development tool, not part of any release binary |
| Go modules and the bats test libraries | Their maintainers | Modules are fetched at build time and checked against `go.sum`. The bats libraries are git submodules used only by the acceptance tests, which a person runs by hand; no CI job checks them out |

The configuration and the artifact files are trusted to the same degree as the operator who chose
them, but the plugin still treats the artifact contents as untrusted data: it only decodes them and
returns an error on input that is not valid JSON.

## Boundaries and their controls

1. **Source to release: only a tag releases.** `.github/workflows/registry-publish.yml` runs on
   pushes of tags matching `v*` and on nothing else, so merging to `develop` publishes nothing. The
   job's own permissions are `contents: read` and `packages: write` only. The release job is the
   shared workflow `turbot/steampipe-workflows/.github/workflows/registry-publish-ghcr.yml`.
   *Known gap:* it is called by the branch name `@main` and with `secrets: inherit`; #31 tracks
   pinning it to a commit and passing it only what it needs. Update this paragraph when that lands.
   Keep tag creation to maintainers.
2. **Pull request to `develop`: the `test-pr` check.** `.github/workflows/test-pr.yml` is required
   by the `develop` branch rule. It runs with a read-only token (`permissions: contents: read`),
   checks out without keeping credentials (`persist-credentials: false`), uses no secrets, and
   every action it uses is pinned to a full commit SHA, so a moved tag in an action's repository
   cannot change what runs. It builds, runs the tests, lints, and builds the release binaries.
3. **Build to binary: the static build check.** `tools/releasecheck` fails a pull request unless
   the Linux release binaries are statically linked, built with cgo off and built by the Go version that
   `go.mod`'s `toolchain` line pins (`.goreleaser.yml` sets `CGO_ENABLED=0` and `GOTOOLCHAIN` to the
   same version). A change that adds a C dependency, or lets a different compiler build the
   release, fails before it merges. The macOS binaries are built from the same config but the
   check does not inspect them.
4. **Dependencies to build: `go.sum`.** Every module version, direct and indirect, is pinned with
   a hash in `go.sum`, so a changed module fails the build rather than entering the binary.
   Dependabot raises the version bumps.
5. **Operator input to the plugin: decode and validate.** Configuration goes through HCL decoding
   and each source config's `Validate`; artifact contents go through `json.Unmarshal` into a typed
   row. Neither is passed to a shell, a file path or a query. There is no limit on the size of an
   artifact file the extractor decodes: it holds the whole file in memory, which is acceptable for
   a test fixture run by the operator on their own data.
6. **Plugin to the machine: no network listener.** The plugin opens no network listener of its
   own. It is started by Tailpipe and serves only the SDK's local plugin transport (`plugin.Serve`
   in `main.go`), which Tailpipe connects to on the same machine. Nothing in this repository calls
   `net.Listen`, `http.ListenAndServe` or starts an HTTP or gRPC server, and `tools/threatmodel`
   fails if code that does is added to the plugin.

## Out of scope

- Compromise of the machine the operator runs Tailpipe on, or of Tailpipe itself.
- Compromise of GitHub, the GitHub Container Registry or the Go module proxy as services.
- The security of the shared `turbot/steampipe-workflows` workflow beyond how this repository
  calls it.
- Denial of service by an operator against their own machine, such as a very large artifact file.

## Keeping this file true

When a workflow, a control or an input changes, change this file with it. `tools/threatmodel`
fails when this file is missing or does not name the assets, inputs and controls above, when a workflow or tool it names is gone,
when `test-pr` loses its read-only token, its credential-free checkout or its commit-pinned
actions, when the release workflow no longer runs on tags alone, or when plugin code opens a
network listener.
