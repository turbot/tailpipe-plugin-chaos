## Kind: design

PR #24 is a Dependabot branch (`dependabot/go_modules/go_modules-f4353c3fe2`) at head 7f20301a46b5b32b7f8d9b93c17390cb730df953. It had no verdict, comment or thread; `fleet:feedback` was a record round (no proof record in the body).

The owed `lint` check fails: `sources/all_columns/all_columns_source.go:9:2: SA1019: golang.org/x/exp/rand is deprecated: use the math/rand/v2 package instead.` The bump moved `golang.org/x/exp` to v0.0.0-20260410095643-746e56fc9e2f, where that package is deprecated. `build` and `unit` pass.

Only a commit fixes it (move that file to `math/rand/v2`), and the fleet makes no commit on a Dependabot branch it has not taken over. I posted the dependabot-fix comment for this head; the dispatcher takes the branch over on that mark and starts a fix round, or a person fixes it, closes it, or asks Dependabot (`@dependabot rebase`, `@dependabot recreate`).

Recommendation: let the fix round migrate `sources/all_columns/all_columns_source.go` to `math/rand/v2`, then render the proof record.
