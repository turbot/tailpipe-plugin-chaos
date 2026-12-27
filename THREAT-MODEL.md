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
- **The release jobs' tokens and secrets.** The tag publish job holds a `GITHUB_TOKEN` with
  `contents: read` and `packages: write` (to publish the image) and is passed no secrets. The release
  flow's job (`.github/workflows/shipyard-release.yml`) may write the repository's contents,
  packages, pull requests, issues, statuses, actions and attestations, may ask for an OIDC token, and
  passes on four secrets by name: `RELEASE_APP_PRIVATE_KEY`, `SHIPYARD_SLACK_BOT_TOKEN`,
  `RELEASE_SIGNING_KEY` and `RELEASE_SIGNING_PASSPHRASE`. Misusing these, or running attacker-chosen
  code beside them, is the second risk.
- **The branches and the tags.** `develop` is where changes land, a release pull request into `main`
  is what leads to a release, and a `v*` tag is what publishes the image.
- **The module supply chain.** The Go modules in `go.mod` and `go.sum` end up inside the binary.

The plugin keeps no user data. The rows it emits are fake, and the data it reads (below) is test
data the operator supplied.

## Inputs

| Input | Who writes it | Where it is read |
|---|---|---|
| Partition configuration (`~/.tailpipe/config/chaos.tpc`), including the `row_count` option | The operator, on their own machine | Decoded by HCL into `DateTimeSourceConfig` and the other source configs, then validated |
| Artifact files for the `date_time` table | The operator chooses the artifact source and location; the files' contents come from wherever that points | Read by the SDK's artifact source and passed as bytes to `DateTimeExtractor.Extract`, which decodes them as JSON into `rows.DateTime` values. The extractor opens no file, runs nothing and builds no path from what it reads |
| The folder argument of `generate/main.go` | The developer running the generator | Joined into the paths of the test log files the tool writes. It is a development tool, not part of any release binary |
| Pull requests, their events, and comments on them that start with `/` | Anyone who can open a pull request or comment on this public repository | `.github/workflows/test-pr.yml` builds and runs the code of a pull request into `develop` with a read-only token; `shipyard-release.yml` runs for pull requests into `main`; `shipyard-pr.yml` calls a shared Shipyard workflow with a write token |
| The inputs of a manual run of `shipyard-release.yml` or `test-candidate.yml` | Whoever may run workflows here, a person or an App | `shipyard-release.yml` hands them to the shared router. `test-candidate.yml` checks out and runs the commit it is given, with a read-only token and no secrets |
| Go modules and the bats test libraries | Their maintainers | Modules are fetched at build time and checked against `go.sum`. The bats libraries are git submodules used only by the acceptance tests, which a person runs by hand; no CI job checks them out |

The configuration and the artifact files are trusted to the same degree as the operator who chose
them, but the plugin still treats the artifact contents as untrusted data: it only decodes them and
returns an error on input that is not valid JSON.

## Boundaries and their controls

1. **Source to image: only a tag publishes.** `.github/workflows/registry-publish.yml` runs on
   pushes of tags matching `v*` and on nothing else, so merging to `develop` publishes nothing. Its
   permissions are `contents: read` and `packages: write` only. The job is the shared workflow
   `turbot/steampipe-workflows/.github/workflows/registry-publish-ghcr.yml`, pinned to a full commit
   SHA and passed no secrets. A tag ruleset on the repository limits who may create, move or delete a
   tag; the release tag is made by the hub's release App (`.github/shipyard.yml`).
2. **Release flow: the shared Shipyard router.** `.github/workflows/shipyard-release.yml` runs on
   pushes to `main` and `main-*`, on tags, on pull requests into those branches and their reviews,
   and by manual run, and calls `turbot/shipyard-workflows/.github/workflows/router.yml`. A push or manual
   run started by a bot runs the job only for three listed bot accounts. It names each secret it
   passes, and no workflow here passes `secrets: inherit`. The `main` branch rule asks for a team's
   approval and the `shipyard/release` status. *Known gap:* the router is called at the moving tag
   `@v0`, so what runs with these permissions and secrets changes when that tag moves.
3. **Pull request events to a write token.** `.github/workflows/shipyard-pr.yml` runs on
   `pull_request_target`, so a pull request from a fork runs this repository's copy of the file with
   a token that can write pull requests, issues, statuses and actions and ask for an OIDC token. It
   also runs on `/` comments and by manual run. The file checks out nothing itself, passes no
   secrets and only calls `turbot/shipyard-workflows/.github/workflows/pr.yml`. *Known gap:* that
   call is also at the moving tag `@v0`.
4. **Pull request to `develop`: the `test-pr` check.** `.github/workflows/test-pr.yml` is required
   by the `develop` branch rule. It runs with a read-only token (`permissions: contents: read`),
   checks out without keeping credentials (`persist-credentials: false`), uses no secrets, and
   every action it uses is pinned to a full commit SHA, so a moved tag in an action's repository
   cannot change what runs. It builds, runs the tests, lints, and builds the release binaries.
5. **Build to binary: the static build check.** `tools/releasecheck` fails a pull request unless
   the Linux release binaries are statically linked, built with cgo off and built by the Go version that
   `go.mod`'s `toolchain` line pins (`.goreleaser.yml` sets `CGO_ENABLED=0` and `GOTOOLCHAIN` to the
   same version). A change that adds a C dependency, or lets a different compiler build the
   release, fails before it merges. The macOS binaries are built from the same config but the
   check does not inspect them.
6. **Dependencies to build: `go.sum`.** Every module version, direct and indirect, is pinned with
   a hash in `go.sum`, so a changed module fails the build rather than entering the binary.
   Dependabot raises the version bumps.
7. **Operator input to the plugin: decode and validate.** Configuration goes through HCL decoding
   and each source config's `Validate`; artifact contents go through `json.Unmarshal` into a typed
   row. Neither is passed to a shell, a file path or a query. There is no limit on the size of an
   artifact file the extractor decodes: it holds the whole file in memory, which is acceptable for
   a test fixture run by the operator on their own data.
8. **Plugin to the machine: no network listener.** The plugin opens no network listener of its
   own. It is started by Tailpipe and serves only the SDK's local plugin transport (`plugin.Serve`
   in `main.go`), which Tailpipe connects to on the same machine. Nothing in this repository calls
   `net.Listen`, `http.ListenAndServe` or starts an HTTP or gRPC server, and `tools/threatmodel`
   fails if code that does is added to the plugin.

## Out of scope

- Compromise of the machine the operator runs Tailpipe on, or of Tailpipe itself.
- Compromise of GitHub, the GitHub Container Registry or the Go module proxy as services.
- The security of the shared `turbot/steampipe-workflows` and `turbot/shipyard-workflows`
  workflows beyond how this repository calls them.
- Denial of service by an operator against their own machine, such as a very large artifact file.

## Keeping this file true

When a workflow, a control or an input changes, change this file with it. `tools/threatmodel`
fails when this file is missing or does not name the assets, inputs and controls above, when a
workflow or tool it names is gone, when `test-pr` loses its read-only token, its credential-free
checkout or its commit-pinned actions, when the tag publish runs on more than tags, changes its
permissions, loses its commit pin or is passed a secret, when a workflow passes `secrets: inherit`,
when `shipyard-pr.yml` passes any secret, or when plugin code opens a network listener. It does not
check the repository's branch and tag rules.
