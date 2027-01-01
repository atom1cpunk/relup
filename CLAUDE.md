# relup: project guide for Claude

Read this at the start of every session and keep it current as decisions change. Each rule is stated once; other files link to it.

## What relup is

relup installs the newest versions of programs straight from their GitHub releases, without waiting for the distribution's package manager or software store. It checks that each download is the file GitHub lists, then hands a package to the system's own tool or puts a single file in place. It is not a package manager. Author: Dmitry Goldshmidt, GPLv3. Repo: `atom1cpunk/relup`. The user is relup's only user.

- **0.4.x, Bash, branch `main`:** one file, `relup`; Fedora only. Current version **0.4.1** (released 2026-12-12). Feature-frozen (2026-12-14): no new work; security fixes only, released as 0.4.x.
- **0.5.0, Go, branch `go`:** a new program, for Fedora, Debian, Ubuntu, Linux Mint and Arch. Plan: `GO-PLAN.md`, rewritten much smaller on 2026-12-22 (the first plan's signature and key checking is dropped). Phases 1 and 2 are done; phase 3 (simplifying: the signature and key code deleted, the digest check added) is done (2026-12-22). Phase 4 (installing on Fedora) is done: `v0.5.0-alpha.1` was released 2026-12-26, for daily use as `relup-next`. Stage 4f (repairs) is done: `v0.5.0-alpha.2` was released 2026-12-31. Phase 5 (search by name, the watch list) is done (2026-12-31) and merged into `go`; it goes out with the next alpha. Phase 6 (Debian, Ubuntu, Mint, Arch) is under way: built, reviewed and tested on each system (2027-01-01); merging into `go` and the next alpha are left.
- The name may change: never hard-code it.

## Two versions, kept apart

- **Go is a clean slate.** Write Go with Go rules only: this file's "Writing Go", and the decisions recorded in `GO-PLAN.md`. The Bash code, its rules, tests and docs are reference material (lessons, edge cases), never a specification. Nothing from Bash carries over unless it's decided with the user and written into `GO-PLAN.md`. The first Go plan (before 2026-12-22, in git history) is background in the same way: none of its rules hold any more. No code exists only to imitate or stay compatible with Bash unless that was decided.
- **Bash rules bind only Bash.** They are in `CONTRIBUTING.md` ("Rules for the Bash version"): read them before changing `relup` on `main`, and not as guidance for Go.
- A change on `main` doesn't become a Go requirement: ask the user whether 0.5.0 needs it.

## Files

- On `main` (and, through rebasing, on `go`): `relup`, `README.md` (short), `docs/*.md` (`using-relup`, `adding-programs`, `single-file-programs`, `verification`, `configuration`), `CHANGELOG.md` (Keep a Changelog), `CONTRIBUTING.md` (Bash tests and Bash rules), `LICENSE`, `docs/*.png` (`main` only), `tests/`, `.claude/hooks/check-relup.sh` (`bash -n` and `shellcheck` after every edit of `relup`), `.github/workflows/tests.yml`.
- Only on `go` (they reach `main` with 0.5.0): `GO-PLAN.md` (the 0.5.0 plan), `LIVE-CHECKLIST.md` (the checks done by hand before each pre-release), the Go code (`go.mod`, `cmd/relup/`, `internal/`), `.golangci.yml`, `.claude/hooks/check-go.sh` (`gofmt` and `golangci-lint` on the package after every edit of a Go file), `.claude/skills/fresh-review/` (the review in a fresh helper), `.github/workflows/go.yml`. Public: no personal details or machine-specific notes.
- Not committed: `TODO.md` (the user's notes; at the start of a session sort its Inbox with the user: decisions into this file or `GO-PLAN.md`, finished items out), `LANGUAGE-SURVEY.md`, `GO-VS-RUST.md` (background only).

## Working rules

- **Branches.** `main`: work on a branch, fast-forward into `main`. `go`: stages branch off `go` and fast-forward into it; never into `main` until the real 0.5.0, when `go` takes over (no 0.4.x branch afterwards; the Bash version stays at its tag). After every change on `main`, rebase `go` onto it (push with `--force-with-lease`).
- **Checks.** Bash: `bash -n relup`, `shellcheck relup`, `shellcheck -x tests/run.sh tests/lib.sh tests/test_*.sh tests/mocks/*`, `tests/run.sh`. Go: `gofmt`, `go vet ./...`, `golangci-lint run ./...`, `go test -race ./...`; CI also `govulncheck` and the static build. Build with `-o` outside the checkout: `go build ./cmd/relup` from the root writes `./relup` over the Bash script. **Reviews** (2026-12-22): each phase gets one (phase 4 four, `GO-PLAN.md` §6), before it's merged into `go`, in a fresh helper at high effort (`/fresh-review <range> <phase>`; code is written at medium effort); never `/code-review` from the working session, whose reviewer shares the author's reasoning. It asks whether the code breaks the rule in `GO-PLAN.md` §1, a rule in §2, or normal use. Only such bugs hold up the merge; the rest is written down and fixed only if it's simple. The fixes get the usual checks, not another review. **Every bug comes with a failing test** (the user's rule, 2026-12-17), run with `go test -overlay` from the scratchpad; one without is dropped. If the same place still has serious bugs after its fixes, change the design with the user instead of patching. Every fix or new behaviour gets a test that fails without it.
- **Docs.** On `main`: `README.md`, the matching `docs/*.md` page and `CHANGELOG.md` change with every behaviour change and always agree; the README stays short. On `go`: Go doc comments and `GO-PLAN.md` with every change; the plan stays short: a new rule replaces an old one or needs the user's agreement, and details live in doc comments and tests; README, docs and CHANGELOG at each pre-release; a full review at 0.5.0.
- **Releases.** 0.4.x: bump `TOOL_VERSION`, the README status line and CHANGELOG; commit, push; `gh release create vX.Y.Z relup --target main --title "relup X.Y.Z" --notes-file <notes>`. 0.5.0: see `GO-PLAN.md` (pre-releases from `go`). Never move or delete a tag, never overwrite release assets, never commit tokens.
- **Talking to the user.** Explain plainly. Ask before large or irreversible changes; say what was run and what happened.

## Writing Go

- **Style: the Google Go Style Guide** (https://google.github.io/styleguide/go/): the Guide and Decisions are binding, Best Practices is the default. It assumes Effective Go (2009; background only). Not adopted (Google-internal): underscore flag names (use `--word-word`, per https://clig.dev), `google/subcommands`/cobra (the standard `flag` package and a small command switch), glog/`log.Exit`, Bazel, protobuf.
- **Our additions:**
  - Keep it simple (the user's rule): least mechanism; no frameworks, no dependency-injection containers, no goroutines where a loop will do. Every dependency is reviewed before it's added; `go.sum` is committed.
  - Layout per https://go.dev/doc/modules/layout: `cmd/relup` plus few packages under `internal/`, one file per topic; shared test fakes in test-only `<pkg>test` packages. The package list is in `GO-PLAN.md` §5; ask before adding a package.
  - Interfaces only where Google's guide allows (two real implementations, or a fake the tests need at a system boundary); defined by the consumer. No interface around the HTTP client: tests point the real client at an `httptest` server.
  - Anything that can wait (network, package tools, downloads) takes a `context.Context` first, so Ctrl-C stops it cleanly; never stored in a struct.
  - No package-level mutable state; dependencies are passed explicitly.
  - Errors: `%w` only when callers need to inspect the cause, `%v` otherwise; `%w` at the end.
  - Comments (the user's rule, 2026-12-17): only what is true and why: what the code does, and the reason it can't show (a library's behaviour, a decision in `GO-PLAN.md`). No reasoning that argues the code is right or safe, and no history: which review, finding or round prompted a change belongs in the commit message and `GO-PLAN.md`, never in a comment.
  - Tests: plain `testing`, table-driven, `go-cmp` for comparisons (tests only); no assertion libraries; failures read `Func(input) = got, want want`. Fuzz every parser of outside data (`go test -fuzz`).
  - `os.Root` for all file work confined to one folder (unpacking).
  - Output, errors, colour, prompts and scripting follow https://clig.dev; honour `NO_COLOR` (https://no-color.org); colour is never the only signal.
  - x86_64 builds only for now, every piece arm64-ready: architecture from `runtime.GOARCH`, no hard-coded x86_64, no cgo or assembly, tests cover both.
- **Toolchain.** Go 1.27.5 (Fedora's `/usr/bin/go`), `GOTOOLCHAIN=local`, so `go.mod` stays at 1.27 or lower. Check APIs with `go doc` rather than memory; read https://go.dev/doc/go1.27 before relying on a 1.27 feature. Generic methods and `encoding/json/v2` are available (no `GOEXPERIMENT`). `golangci-lint` (2.15.0) with at least `gosec`, `errcheck`, `bodyclose`, `errorlint`, `noctx`, `staticcheck`, `govet`. Language details: https://go101.org (Go 1.25), as a reference.
- **TUI tools.** `vhs` 0.12.1 and `ttyd` 1.7.7 (vhs also needs `ffmpeg`): `vhs <file>.tape` drives a terminal and saves PNGs (layouts at 80×24 and wider; `Screenshot x.png` one image, `Output x.png` frames); tapes and output stay in the scratchpad unless they're docs. Text-only checks: `tmux` (`send-keys`, `capture-pane`).

## Standing decisions (both versions)

- **The one security goal** (the user's rule, 2026-12-22; it replaces "security work is top priority"): the program the user selects is the program relup retrieves from GitHub, nothing more (`GO-PLAN.md` §1). Don't propose signatures, keys or other safeguards beyond it.
- **relup only replaces or deletes the program itself and the menu entry and icon it added** (the user's rule, 2026-12-22; `GO-PLAN.md` §2). It never touches settings or data, not even when uninstalling; don't propose cleaning them up.
- **Everything is for all supported systems** (the user's rule, 2026-12-27; `GO-PLAN.md` §3.9), from the first design to the last message, never for Fedora first with the others added later.
- **relup never clashes with the system's package manager** (the user's rule, 2026-12-27; `GO-PLAN.md` §1).
- **No second release source** (GitLab etc.) for now (2026-11-30; confirmed for 0.5.0 in the feature review, 2026-12-13); don't propose one.
- The 0.5.0 decisions (systems, packages, releases, UI) are in `GO-PLAN.md`; that is their one place.
