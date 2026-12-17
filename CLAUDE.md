# relup: project guide for Claude

Read this at the start of every session and keep it current as decisions change. Each rule is stated once; other files link to it.

## What relup is

relup installs the newest versions of programs straight from their GitHub releases, without waiting for the distribution's package manager or software store. It checks each download, then hands a package to the system's own tool or puts a single file in place. It is not a package manager. Author: Dmitry Goldshmidt, GPLv3. Repo: `atom1cpunk/relup`. The user is relup's only user.

- **0.4.x, Bash, branch `main`:** one file, `relup`; Fedora only. Current version **0.4.1** (released 2026-12-12). Feature-frozen (2026-12-14): no new work; security fixes only, released as 0.4.x.
- **0.5.0, Go, branch `go`:** a new program, designed from scratch, for Fedora, Debian, Ubuntu, Linux Mint and Arch. Plan: `GO-PLAN.md`. The feature review is done (2026-12-13); the plan audits are done (2026-12-15); the package layout and the stage plan are confirmed (`GO-PLAN.md` §5, §9); the live checklist is written (`LIVE-CHECKLIST.md`); phase 0 approved (2026-12-15); the phase 0b experiments are done (2026-12-15); phase 1 done (2026-12-15: module and checks, the command line, stopping, `store` basics, the fake GitHub); phase 2 done (2026-12-15: `version`, `safetext`, config, state, token, `fetch`, `github`, `system` read-only, choosing products, files and releases, and the commands `add`, `list`, `check`, `info`, `remove`, `token`); phase 3 (verification) in progress (S3.1–S3.4 done, 2026-12-15 and 2026-12-16; the redone reviews of S3.1–S3.3 closed, 2026-12-17; next: S3.5, the policy, split into smaller stages first).
- The name may change: never hard-code it.

## Two versions, kept apart

- **Go is a clean slate.** Write Go with Go rules only: this file's "Writing Go", and the decisions recorded in `GO-PLAN.md`. The Bash code, its rules, tests and docs are reference material for the feature review (lessons, edge cases), never a specification. Nothing from Bash carries over unless it is decided in the feature review and written down as a Go rule. No code exists only to imitate or stay compatible with Bash unless that was decided.
- **Bash rules bind only Bash.** They are in `CONTRIBUTING.md` ("Rules for the Bash version"): read them before changing `relup` on `main`, and not as guidance for Go.
- A change on `main` doesn't become a Go requirement: it's added to `GO-PLAN.md` as a candidate for the review.

## Files

- On `main` (and, through rebasing, on `go`): `relup`, `README.md` (short), `docs/*.md` (`using-relup`, `adding-programs`, `single-file-programs`, `verification`, `configuration`), `CHANGELOG.md` (Keep a Changelog), `CONTRIBUTING.md` (Bash tests and Bash rules), `LICENSE`, `docs/*.png`, `tests/`, `.claude/hooks/check-relup.sh` (`bash -n` and `shellcheck` after every edit of `relup`), `.github/workflows/tests.yml`.
- Only on `go` (they reach `main` with 0.5.0): `GO-PLAN.md` (the 0.5.0 plan, its decisions and the feature review), `LIVE-CHECKLIST.md` (the checks done by hand before each pre-release), the Go code (`go.mod`, `cmd/relup/`, `internal/`), `.golangci.yml`, `.claude/hooks/check-go.sh` (`gofmt` and `golangci-lint` on the package after every edit of a Go file), `.claude/skills/fresh-review/` (the review in a fresh helper), `.github/workflows/go.yml`. Public: no personal details or machine-specific notes.
- Not committed: `TODO.md` (the user's notes; at the start of a session sort its Inbox with the user: decisions into this file or `GO-PLAN.md`, finished items out), `LANGUAGE-SURVEY.md`, `GO-VS-RUST.md` (background only).

## Working rules

- **Branches.** `main`: work on a branch, fast-forward into `main`. `go`: stages branch off `go` and fast-forward into it; never into `main` until the real 0.5.0, when `go` takes over (no 0.4.x branch afterwards; the Bash version stays at its tag). After every change on `main`, rebase `go` onto it (push with `--force-with-lease`).
- **Checks.** Bash: `bash -n relup`, `shellcheck relup`, `shellcheck -x tests/run.sh tests/lib.sh tests/test_*.sh tests/mocks/*`, `tests/run.sh`. Go: `gofmt`, `go vet ./...`, `golangci-lint run ./...`, `go test -race ./...`; CI also `govulncheck` and the static build. Build with `-o` outside the checkout: `go build ./cmd/relup` from the root writes `./relup` over the Bash script. Security work (verification, installing, unpacking) gets an xhigh `/code-review` before merging. **The review runs in a fresh helper** (2026-12-16): `/fresh-review <range>` (`.claude/skills/fresh-review/SKILL.md`: how the helper is told, what's passed back, the row in `GO-PLAN.md` §9 "Reviews"); never `/code-review` from the working session, whose reviewer shares the author's reasoning. **Every bug comes with a failing test** (the user's rule, 2026-12-17): the file, the line, and the exact input that makes it fail, as a test that fails on the code reviewed (written in the scratchpad, run with `go test -overlay`); a bug without one is an opinion and is dropped, whoever raised it. **Gaps are not bugs** (2026-12-17): a case the plan doesn't decide, a step no stage owns, or a doc that says something the code doesn't do is reported apart from the bugs, with the plan section or doc comment and the code it concerns, and needs no failing test; gaps are decided with the user and written into the plan or the docs, and don't count in the rounds. **Rounds** (2026-12-16): important findings (a bad file could be installed or a check skipped; a real run fails, loses data or breaks the system; with ordinary input or input an attacker could control) are fixed in one commit, which gets one fresh fixes-only review (`/fresh-review <range> fixes`); smaller findings go in a commit of their own, with the usual checks and no fresh review unless they touch verifying, downloading or installing. Before fixing an important finding, look for the same problem elsewhere and fix every place; a fix that changes the design is decided with the user first. Stop when a round finds nothing important, after three rounds at most; what's left is fixed if serious, otherwise written down. **Each security phase ends with a review of the whole phase** in a fresh helper (`/fresh-review`, `go` at the phase's start to its end, with every stage's plan sections), on how the stages fit: gaps, paths that skip a check, stages that disagree; not bugs inside one stage. Every fix or new behaviour gets a test that fails without it.
- **Docs.** On `main`: `README.md`, the matching `docs/*.md` page and `CHANGELOG.md` change with every behaviour change and always agree; the README stays short. On `go`: Go doc comments and `GO-PLAN.md` with every change; when a stage lands, its plan sections shrink to the decision, its reason and a pointer to the code, and the details live in doc comments and tests; README, docs and CHANGELOG at each pre-release; a full review at 0.5.0.
- **Releases.** 0.4.x: bump `TOOL_VERSION`, the README status line and CHANGELOG; commit, push; `gh release create vX.Y.Z relup --target main --title "relup X.Y.Z" --notes-file <notes>`. 0.5.0: see `GO-PLAN.md` (pre-releases from `go`, signed `SHA256SUMS`). Never move or delete a tag, never overwrite release assets, never commit tokens; the release signing key never goes to GitHub or CI.
- **Talking to the user.** Explain plainly. Ask before large or irreversible changes; say what was run and what happened.

## Writing Go

- **Style: the Google Go Style Guide** (https://google.github.io/styleguide/go/): the Guide and Decisions are binding, Best Practices is the default. It assumes Effective Go (2009; background only). Not adopted (Google-internal): underscore flag names (use `--word-word`, per https://clig.dev), `google/subcommands`/cobra (the standard `flag` package and a small command switch), glog/`log.Exit`, Bazel, protobuf.
- **Our additions:**
  - Keep it simple (the user's rule): least mechanism; no frameworks, no dependency-injection containers, no goroutines where a loop will do. Every dependency is reviewed before it's added; `go.sum` is committed.
  - Layout per https://go.dev/doc/modules/layout: `cmd/relup` plus few packages under `internal/`, one file per topic; shared test fakes in test-only `<pkg>test` packages. The package list is in `GO-PLAN.md` §5 (confirmed 2026-12-15); ask before adding a package.
  - Interfaces only where Google's guide allows (two real implementations, or a fake the tests need at a system boundary); defined by the consumer. No interface around the HTTP client: tests point the real client at an `httptest` server.
  - Anything that can wait (network, package tools, downloads) takes a `context.Context` first, so Ctrl-C stops it cleanly; never stored in a struct.
  - No package-level mutable state; dependencies are passed explicitly.
  - Errors: `%w` only when callers need to inspect the cause, `%v` otherwise; `%w` at the end.
  - Tests: plain `testing`, table-driven, `go-cmp` for comparisons (tests only); no assertion libraries; failures read `Func(input) = got, want want`. Fuzz every parser of outside data (`go test -fuzz`).
  - `os.Root` for all file work confined to one folder (unpacking).
  - Output, errors, colour, prompts and scripting follow https://clig.dev; honour `NO_COLOR` (https://no-color.org); colour is never the only signal.
  - x86_64 builds only for now, every piece arm64-ready: architecture from `runtime.GOARCH`, no hard-coded x86_64, no cgo or assembly, tests cover both.
- **Toolchain.** Go 1.27.5 (Fedora's `/usr/bin/go`), `GOTOOLCHAIN=local`, so `go.mod` stays at 1.27 or lower. Check APIs with `go doc` rather than memory; read https://go.dev/doc/go1.27 before relying on a 1.27 feature. Generic methods and `encoding/json/v2` are available (no `GOEXPERIMENT`). `golangci-lint` (2.15.0) with at least `gosec`, `errcheck`, `bodyclose`, `errorlint`, `noctx`, `staticcheck`, `govet`. Language details: https://go101.org (Go 1.25), as a reference.
- **TUI tools.** `vhs` 0.12.1 and `ttyd` 1.7.7 (vhs also needs `ffmpeg`): `vhs <file>.tape` drives a terminal and saves PNGs (layouts at 80×24 and wider; `Screenshot x.png` one image, `Output x.png` frames); tapes and output stay in the scratchpad unless they're docs. Text-only checks: `tmux` (`send-keys`, `capture-pane`).

## Standing decisions (both versions)

- **Security work is top priority** (the user's rule).
- **No second release source** (GitLab etc.) for now (2026-11-30; confirmed for 0.5.0 in the feature review, 2026-12-13); don't propose one.
- The 0.5.0 decisions (systems, packages, verification, releases, branches, UI) are in `GO-PLAN.md`; that is their one place.
