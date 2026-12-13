# relup: plan for 0.5.0 in Go with a TUI

The plan for relup 0.5.0: a rewrite in Go with a new TUI, for Fedora, Debian, Ubuntu, Linux Mint and Arch. The rules every version follows are in `CLAUDE.md` (its design rules are the specification for the rewrite); open feature notes (F4, F5, F7, F8, F10, F11) are in `DESIGN.md`.

**Status (2026-12-13):** decided, except the TUI design (§11). 0.4.x work continues on `main` in parallel with the Go work here (decided 2026-12-13).

**Contents:** 1. Goals and non-goals · 2. What must not change · 3. What there is to port · 4. Technology choices · 5. Architecture · 6. TUI design · 7. Tests · 8. Building and releasing · 9. Phases · 10. Risks · 11. Open decisions · 12. Sources

---

## 1. Goals and non-goals

**Purpose:** install the newest versions of programs without waiting for the distribution's package manager or software store to catch up. relup gets the newest release straight from the project on GitHub, checks it, and hands it to the system's own tool (`dnf`, `apt`, `pacman`), or puts a single file in place. It is not a package manager of its own.

**Goals**
- One static binary with no runtime dependencies beyond what a stock system has (no `jq`, no `curl`; the system's own `dnf`/`apt`/`pacman` stay, since they install the packages).
- The same behaviour and the same security rules as 0.4.x, with the same user data, so 0.5.0 is a drop-in replacement.
- A new full-screen TUI, designed from scratch (§6), plus the plain commands for scripts, unchanged.
- Full support for Fedora, Debian, Ubuntu, Linux Mint and Arch from the start (below), not added later.
- Never overwrite or replace anything a package manager installed (below).
- A structure where features (F4, F5, F7, F8, F11) are easy to add.

**Non-goals for 0.5.0**
- No new release source (the decision of 2026-11-30 still holds).
- No sandboxed apps: no Flatpak, no Snap, not even a warning about an existing copy (the Bash version's Flatpak warning is dropped). AppImages are not sandboxed and stay.
- Not a package manager: no dependency resolving of its own, no repositories, no package database of its own, not an AUR helper, not a PPA tool. `dnf`/`apt`/`pacman` keep doing all of that. relup may ask them to install a missing dependency of a single file from the distribution's repositories (below).
- No support for older releases (RHEL and its rebuilds included): only the current releases listed below.
- No change to the config file format.
- No `--json` output: nothing uses it, and `relup check`'s exit codes cover scripts. Add it when a real need appears.

### Supported systems

| System | Releases | Package method | Notes |
|---|---|---|---|
| Fedora | current release (the previous one has the same dnf 5, so it works, but only the current is tested) | rpm via `dnf` | today's target |
| Debian | current stable (13) | deb via `apt install ./file.deb` (resolves dependencies; `dpkg -i` doesn't) | `sudo` may not be set up (root password chosen at install) |
| Ubuntu | current LTS (26.04) and the newest release | deb, as Debian | `sudo` is `sudo-rs` from 25.10 on, same use; AppImage caveat below |
| Linux Mint | current release, and LMDE | deb, as Ubuntu / Debian | built on the Ubuntu LTS; `ID=linuxmint`, `ID_LIKE="ubuntu debian"` |
| Arch | rolling | `.pkg.tar.zst` via `pacman -U` | no `sudo` in a base install; `~/.local/bin` not on PATH by default; few projects publish Arch packages on GitHub, so mostly single files |

**Native packages first, on every system including Arch:** when a release has a package in the system's own format, relup installs that; a single file (binary, AppImage, archive) is the fallback when there isn't one. A package in another system's format is never used (no `.rpm` on Debian, no conversion). This is what `INSTALL_TYPE='auto'` already means in 0.4.x, extended to deb and Arch; `INSTALL_TYPE` can still force one kind. Single files work the same on all systems. Other derivatives (Manjaro, EndeavourOS, Pop!_OS, ...) will probably work through the same detection but are not promised.

Rules:
- **Only the current releases.** When a new release comes out (Fedora 46, Debian 14, Ubuntu 26.10), test on it, then drop the oldest. No version checks or workarounds for old releases in the code.
- **Detecting the system:** `/etc/os-release` (`ID`, `ID_LIKE`) picks the native method once, and the package tool must really be there. No `if fedora` outside `internal/install`.
- **Getting root:** detect `sudo`, `doas` or `run0`; if none works, say so clearly and stop (never ask for a password ourselves). Only when the target folder isn't writable, as today.
- **`~/.local/bin` on PATH:** check it and say how to add it (Arch).
- **Dependencies of single files (all systems):** native packages get theirs from `dnf`/`apt`/`pacman` as part of installing. For an AppImage or binary, relup checks before installing, without running it, what it needs and what is missing:
  - AppImages: FUSE 2 (Fedora `fuse-libs`, Debian 13 and Ubuntu `libfuse2t64`, Arch `fuse2`; Mint probably has it, check).
  - Binaries: the libraries listed in the ELF file (`debug/elf`, `DT_NEEDED`), looked up in the system's library folders. Library → package: `dnf provides` on Fedora; on Debian/Ubuntu/Arch only where it's reliable without extra tools (`apt-file` and pacman's file database aren't installed by default); otherwise relup names the library and doesn't guess.
  - relup says what's missing and why, and offers to install the missing packages with the system's own tool, from the distribution's repositories only, in the same step as the program. Always asks (`confirm_strict`; `-y` never answers). An unattended update that newly needs something is reported as "not updated: needs X".
  - Removing the program leaves those packages alone: they belong to the package manager.
- **The Electron/Chromium sandbox on Ubuntu: warn only.** Since 23.10 AppArmor limits unprivileged user namespaces, which these apps' own sandbox needs; it is a security setting, not a missing package. Electron `.deb` packages work around it, and native packages come first, so this only matters when relup falls back to an AppImage. Then relup warns, without blocking: such an app may not start on Ubuntu because of a security setting; look for the project's `.deb` or its instructions. relup never writes an AppArmor file, never turns the limit off, never adds `--no-sandbox`, and doesn't look inside the AppImage (no squashfs reader). A per-app AppArmor file can be reconsidered if this turns out to be common. Check whether Mint has the same limit.
- **Architecture names** are per method: `amd64`/`arm64` for deb, `x86_64`/`aarch64` for rpm and Arch.
- **Versions from the system** are cleaned up by the method before relup compares them: no epoch (`1:`), no Debian revision (`-1`, `-0ubuntu1`), no Arch release number (`-1`).

### Programs already installed by a package manager

**Rule: relup never overwrites, replaces or upgrades anything a package manager installed.** It only changes what it installed itself.

How relup tells the two apart:
- **relup's own record** (`installed/<id>`) is the main source. The Bash version writes it only for single files; 0.5.0 writes it for packages too (check that Bash 0.4.x ignores it safely).
- **The system's record** is the second check, every time before installing:
  - a file's owner: `rpm -qf`, `dpkg -S`, `pacman -Qo`;
  - a package by name: `rpm -q`, `dpkg-query -W`, `pacman -Q`;
  - where an installed package came from: Fedora `dnf repoquery --installed --queryformat '%{from_repo}'` (`@commandline` = installed from a file); Debian/Ubuntu/Mint `apt-cache policy` (only `/var/lib/dpkg/status` = installed from a file); Arch `pacman -Qm` (not in the sync databases: a local file, or the AUR).
- A package relup installed from a file that the system later replaced from a repository (`dnf upgrade`, `apt upgrade`, `pacman -Syu`) is no longer relup's: relup notices and stops updating it.
- The same program under another name (distribution package `ripgrep` owns `/usr/bin/rg`, relup would put `rg` in `~/.local/bin`) counts as installed too, so relup doesn't quietly shadow it.
- **Existing users:** rpm programs already tracked by Bash 0.4.x have no `installed/` record. 0.5.0 adopts one only if the system says it was installed from a file (`@commandline`), and asks first.

**What relup does when it finds one:**
1. **Leave it alone, by default:** report who installed it and from where (e.g. "installed by dnf from fedora-updates, 14.1.0") and don't install anything.
2. **Offer the hand-over only when GitHub has a newer version** than the installed one: show the exact command to remove the system's copy (relup never runs it); once it's gone, relup installs and tracks its own copy.
3. **Offer watch only:** track it and say when GitHub is ahead of the distribution, never install. A watched program is never updated by `update --all` or `-y`.

Not offered: installing a second copy side by side.

How watch only is stored: as `INSTALL='watch'` in the program's config, not a new key. Bash 0.4.x ignores unknown keys with a warning, so a new key would let 0.4.x update the program (overwriting the package manager's copy) if the user went back; an install method 0.4.x doesn't know makes it refuse the program instead (`load_app` accepts only `INSTALL_METHODS`). Check this in a test against 0.4.x.

## 2. What must not change (the compatibility contract)

A user who replaces the Bash `relup` with the Go binary must notice nothing except the new look.

| Thing | Where | Rule |
|---|---|---|
| Settings | `~/.config/relup/settings.conf` | Same `KEY=value` format and keys; active lines never rewritten; `#KEY=default` for untouched ones |
| Program configs | `~/.config/relup/apps.d/<id>.conf` | Same keys, same whitelist; data, never code |
| Cache | `~/.cache/relup/` | Can change format (it's only a cache), but a new format must ignore the old files safely |
| State | `~/.local/state/relup/installed/<id>`, `verified/<id>` | Same format: 0.4.x and 0.5.0 must be able to read each other's (users may go back) |
| Pinned keys | `~/.local/share/relup/keys/<FPR>.gpg`, `SIGNING_KEY` | Same |
| Commands | `add`, `list`, `check`, `update <id>\|--all`, `edit`, `remove`, `config`, `-y` | Same names, flags and meaning |
| Exit codes | `relup check` | 0 up to date, 10 updates available, 1 errors |
| Environment | `GITHUB_TOKEN`, `NO_COLOR`, `RELUP_*` used by tests | Keep the ones users can set; test-only ones may change |

**Intentional differences from 0.4.x:** no Flatpak warning; nothing a package manager installed is ever updated or replaced (0.4.x updates an rpm package whichever way it was installed).

**Every design rule in `CLAUDE.md` carries over.** That section is the specification for the rewrite. In particular:
- `confirm` vs `confirm_strict`: `-y` never answers the strict ones; no input means "no", never "exit".
- Every question has a way out (`b`, `q`, Esc in the TUI).
- A checksum mismatch always blocks; no published checksum asks (`confirm_strict`) unless `VERIFY_CHECKSUM='skip'`.
- OpenPGP: TOFU with a human check, the key pinned by fingerprint, the per-signature judgement of `gpgv_check` (same outcomes, now made in Go), the user's `~/.gnupg` never touched (0.5.0 doesn't run gpg at all).
- Immutable releases and `immutability_lost`.
- Never downgrade; versions compared as `version_ge` does (a final beats its own pre-release).
- Never run an unknown binary to learn its version.
- Data from GitHub is untrusted (Go removes the `(( ))` injection class, but names and paths still need the same checks: `LOGIN_RE`, `REPO_RE`, archive entry names, heading sanitising).
- Temporary files only in the run's temp folders; Ctrl-C and `q` leave nothing behind.
- No dependency on `gh` for verification.

Step 0 of the rewrite: turn the design rules into a numbered checklist (R1, R2, ...) and tag each Go test with the rule it covers, so nothing is lost silently.

## 3. What there is to port

The Bash version (0.4.1): 3,488 lines, 184 functions; tests 3,896 lines, 256 test cases.

| Bash section | Lines | Go package (proposed) | Notes |
|---|---:|---|---|
| output helpers | 112 | `ui` | colour, wrap, progress line |
| prompts | 110 | `ui` (`Asker` and its plain version; TUI later) | the most important design point, see 5 |
| setup | 118 | `config` | defaults, `settings_doc`, `add_missing_settings` |
| config parsing | 28 | `config` | whitelist parser |
| tracked programs | 51 | `config` | |
| GitHub | 165 | `github` | `net/http`, ETag cache, token, rate limit, 401 |
| install methods | 382 | `install` | one `Method` interface; `rpm.go`, `binary.go` |
| status | 119 | `cmd/relup` | |
| checksums | 103 | `verify` | |
| OpenPGP signatures | 383 | `verify` (`pgp.go`) | see 4 |
| release protection | 113 | `verify` | immutable, overall policy |
| update | 334 | `cmd/relup` | |
| add wizard | 702 | `cmd/relup` | the biggest; logic split from questions; own package only if it outgrows `main` |
| finding existing copies | 509 | `install` (`detect.go`) | PATH, `/opt`, owner via the package manager (no Flatpak in 0.5.0) |
| manage | 60 | `cmd/relup` | |
| interactive | 84 | `ui` (TUI, phase 4) | replaced by the TUI |
| main | 65 | `cmd/relup` | |

**0.4.x changes after 0.4.1 (to port):** 0.4.x keeps going on `main` while Go is built here, so the spec moves. After each change on `main`, rebase `go` onto it and add a line here; tick it once the Go version has it.
- (none yet)

Rough size of the Go version: 6,000–8,000 lines plus tests (Go is longer per feature than Bash because of error handling, but each piece is simpler).

## 4. Technology choices

| Need | Proposal | Alternatives / notes |
|---|---|---|
| Go | 1.27, Fedora's `golang` (`GOTOOLCHAIN=local`) | `go.mod` stays at 1.27 or lower |
| HTTP, JSON | standard library (`net/http`, `encoding/json`) | replaces `curl` and `jq` |
| Archives | `archive/zip`, `archive/tar`, `compress/gzip` (standard); `.xz` via `github.com/ulikunitz/xz` | or keep calling `xz`; a library also makes `.tar.zst`/`.tar.bz2` cheap to add later (`bz2` is in the standard library) |
| SHA-256 | `crypto/sha256` | replaces `sha256sum` |
| OpenPGP | ProtonMail `go-crypto`, inside relup: no `gpg`/`gpgv` at runtime | the same behaviour on all five systems (`gpgv` may be missing on Debian 13, whose apt uses Sequoia's `sqv`); reads RFC 9580 / v6 signatures (Syncthing) that gpg 2.4 can't. A security change: its own stages, every Bash gpg test ported, the same outcomes as `gpgv_check`, an xhigh `/code-review`. Check with `go doc` whether `openpgp` or `openpgp/v2` gives the per-signature detail |
| TUI | to be chosen with the new design (§6); Bubble Tea v2 (Charm, stable since 23 Feb 2026) was the earlier proposal | tview |
| Command line | standard `flag` with a small hand-written command switch | cobra is overkill for 7 commands |
| Config | own parser, same whitelist | no TOML/YAML: the format stays |
| Package tools | keep calling `rpm`/`dnf`, `dpkg`/`apt`, `pacman`, through `Runner`, with `sudo`/`doas`/`run0` | reading package headers in Go (e.g. `github.com/cavaliergopher/rpm`) is possible; optional, only if a tool can't read a downloaded file |

Dependencies are few and all well known; each one is reviewed before it's added (supply chain), and `go.sum` is committed.

## 5. Architecture

### The key design point: questions as an interface

In Bash, the security questions (trust a key, install without a checksum, replace an unknown copy, uninstall) are asked deep inside the core. In Go the core never prints or reads anything; it calls an interface:

```go
type Asker interface {
    Confirm(q Question) (Answer, error)        // -y may answer
    ConfirmStrict(q Question) (Answer, error)  // -y never answers
    Choose(q Choice) (int, error)              // lists, 0 = back
    Line(q Prompt) (string, error)             // free text
    Progress(label string) Progress
}
// errors: ErrBack (b / Esc), ErrQuit (q), ErrNoInput (EOF) — all mean "no"
```

Implementations:
- plain (in `ui`): line prompts for the commands (scripts, `-y`, non-terminals).
- TUI (in `ui`, phase 4): the same questions inside the new TUI (§6).
- a scripted `Asker` for tests (in `ui`): scripted answers for tests, which also records every question asked (so a test can check that `-y` never answered a strict one).

`ConfirmStrict` is a separate method, not a flag, so the "strict" rule can't be forgotten at a call site. The core stays in one process (no front end/back end split).

### Packages

```
cmd/relup/          main, command switch, flags; check/update/remove/list, the add wizard
internal/config/    settings.conf, apps.d (whitelist parser, writing), installed/ and verified/ state
internal/github/    API client, ETag cache, token, rate limit; choosing a release, products, versions
internal/verify/    checksums, immutable releases, policy, OpenPGP (go-crypto)
internal/install/   Method and System interfaces, Runner; rpm, deb, pacman, binary, archives, finding existing copies
internal/ui/        Asker interface, plain prompts and output, scripted Asker for tests; TUI in phase 4
```

Per https://go.dev/doc/modules/layout and the "keep it simple" rule in `CLAUDE.md`: 6 packages, not one per Bash section. Inside a package, one file per topic (`install/rpm.go`, `install/archive.go`, `verify/pgp.go`, `github/version.go`). Split a package off only when it gets hard to read or needs its own boundary; the wizard is the likeliest candidate.

Install methods keep the plug-in idea as a Go interface:

```go
type Method interface {
    Name() string                                 // "rpm", "deb", "pacman", "binary"
    InstalledVersion(app App) (string, error)     // already cleaned up (no epoch, revision, pkgrel)
    Install(app App, file string, a Asker) error
    Uninstall(app App, a Asker) error
    DescribeTarget(app App) string
    PackageName(file string) (string, error)      // from the downloaded file
    ArchNames() []string                          // e.g. amd64 for deb, x86_64 for rpm/Arch
    // optional: InstalledDate
}

// What the system's package manager knows (rpm, deb, pacman; nil on no system).
type System interface {
    Owner(path string) (pkg string, err error)    // rpm -qf, dpkg -S, pacman -Qo
    Installed(name string) (Pkg, error)           // version and origin: repository or local file
}
```

Three package methods (rpm, deb, pacman) plus binary, all in 0.5.0. The native one is chosen once from `/etc/os-release`. Nothing outside `internal/install` calls a package tool; a test checks that only the method's own file mentions it.

### Concurrency
F8 (parallel checks) becomes a worker pool with the table from `DESIGN.md` F8; results are printed in a fixed order. The cache writes go through one place with atomic renames.

## 6. TUI design

**To be designed from scratch, before phase 4** (the user's decision, 2026-12-13: all earlier UI ideas are dropped, including whether a line menu survives).

What still binds any UI (safety and scripting rules, not looks):
- Strict questions (`confirm_strict`) are never answered by `-y` and never default to "yes"; a fingerprint is shown in full.
- Every question has a way out; no input means "no".
- The commands (`relup add`, `check`, `update`, ...), their output for scripts, and the exit codes stay as they are.
- `NO_COLOR` is honoured; colour is never the only signal.

## 7. Tests

- **Go unit tests** for the pure parts (versions, product names, asset regexes, archive entry checks, config parsing): ported from `test_unit.sh` and friends as table tests.
- **Fake GitHub:** `httptest.Server` serving the same fixture style as `tests/mocks/curl` (ETags, rate limit, offline, slow responses), with the API base URL injectable.
- **Fake system tools:** `rpm`/`dnf`, `dpkg`/`apt`, `pacman`, and `sudo`/`doas`/`run0`, called through a small `Runner` interface, so tests swap in fakes without PATH tricks (the PATH shims can still be used for end-to-end tests). Every "installed by a package manager" case is a test on each system: owned file, same package, same program under another name, a relup package later replaced from a repository.
- **Live tests per system:** `podman` containers `fedora:latest`, `debian:stable`, the Ubuntu LTS and newest `ubuntu`, `archlinux:latest`, with real installs from GitHub (one checklist run on each: add, check, update, remove, and the "already installed" cases). Linux Mint has no official image: a VM, for Mint's own differences only.
- **OpenPGP:** signatures made by real gpg with throwaway ed25519 keys, as now (so relup is checked against what projects really publish), and checked by `go-crypto`; also a v6 (RFC 9580) signature; the fake keyserver on the test server.
- **Parity check:** the black-box tests that run `relup` as a command (`test_cli.sh` and the like) are pointed at the Go binary during the rewrite, so both versions are checked against the same expectations while both exist.
- **TUI:** tested at the level of key presses and final screens with whatever the chosen library offers (§6); keep it to the main paths, the logic is tested below the UI.
- **CI:** `go vet`, `staticcheck`, `govulncheck`, `go test -race` on every push, plus a container matrix (Fedora, Debian, Ubuntu, Arch) for the per-system tests; the Bash checks keep running on `main` until 0.5.0.

## 8. Building and releasing

- `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=…"`: a static binary, about 10 MB with the TUI libraries.
- Architectures: **`linux/amd64` (x86_64) only for now.** Code is written so arm64 needs only a build line and a test run: no x86_64 assumptions outside the per-method architecture names (`ArchNames()`), the machine's architecture read at runtime (`runtime.GOARCH`, overridable by `ARCH`), tests that cover both names, no assembly or cgo.
- Each release: the binary, a `SHA256SUMS` file and its signature, as an immutable release.
- **Release signing:** the user's own OpenPGP key, created in phase 5 (with F11, self-update), kept on the user's machine only (never on GitHub or in CI), with a backup. Each release gets a signed `SHA256SUMS`, made locally as one extra step before `gh release create`. relup has the fingerprint built in and refuses a self-update not signed by it (on top of the checksum and the immutable release), so a hijacked GitHub account can't publish a working fake. The fingerprint is published in the README. Losing the key means a new key and one manual update; say so in the README.
- Reproducible builds (same source → same binary) are worth aiming for; Go makes it fairly easy with `-trimpath` and a pinned toolchain.
- **Branches:** same repository. The Go code lives on a separate long-lived branch, `go`, through pre-alpha, alpha and beta; `main` stays the Bash 0.4.x line until then. Only when 0.5.0 is ready for a real release is `go` merged into `main` and takes over from 0.4.x. The user is the only user, so after that no 0.4.x branch is kept; the Bash version stays at tag `v0.4.1` (or the last 0.4.x tag), and a branch can be made from it if ever needed.
- While both exist: rebase `go` onto `main` whenever `main` changes (0.4.x fixes, `CLAUDE.md`), so the final merge is a fast-forward and the project guide is the same on both. The Bash script stays on `go` until 0.5.0 too, as the reference for the parity checks; it's deleted in the release commit.
- Installing: download the binary to `~/.local/bin/relup` (same place as now). Later maybe a COPR/AUR package; not for 0.5.0.
- The repository layout changes (`cmd/`, `internal/`, `go.mod`) on the `go` branch only.

## 9. Phases

Each phase ends with something that runs and is tested. The TUI comes **after** the Go core matches the Bash version, so the rewrite and the redesign never break at the same time.

| Phase | Content | Done when |
|---|---|---|
| 0. Preparation | rule checklist (R1...) from `CLAUDE.md` (the `go` branch exists) | checklist written |
| 1. Skeleton, read-only | `go.mod`, CI, `config` (settings, apps.d, state), `github` (cache, token, rate limit, releases, versions); `relup list`, `relup check` | output and exit codes match Bash on your real configs; nothing written |
| 2. Verify and install | checksums, immutable, OpenPGP, system detection and getting root, rpm, deb, pacman and binary methods, the "already installed" check, archives; `relup update`, `remove` | all update/verification tests ported and passing; live update of 2–3 real programs |
| 3. Add wizard and detection | wizard logic, products, detection of existing copies, `edit`, `config`; plain `Asker` | Go binary = Bash 0.4.x, with plain prompts; published as `v0.5.0-alpha.N` |
| 4. TUI | the new TUI, designed from scratch first (§6) | live use for daily updates |
| 5. 0.5.0 features | F11 self-update, F4 first-run wizard, F5 restore defaults; maybe F8 parallel checks | |
| 6. Release | your live checklist, README/CHANGELOG rewritten, release signing | 0.5.0 released |

### Pre-release stages

| Stage | Phases | Published |
|---|---|---|
| pre-alpha | 1–2 (read, check, install, verify) | no: local builds only |
| alpha | 3 (does everything Bash 0.4.x does, plain prompts) | GitHub pre-release `v0.5.0-alpha.N` from `go` |
| beta | 4–5 (TUI, self-update, first-run setup) | GitHub pre-release `v0.5.0-beta.N` from `go` |
| 0.5.0 | 6 (the user's live checklist passed) | `go` merged into `main`, release `v0.5.0` |

Pre-releases go through the real release path (checksums, immutable release, signed `SHA256SUMS` once the key exists) and are installed on the user's machine with relup itself (`PRERELEASES='yes'` in relup's own config), so that path is tested before 0.5.0. Release with `gh release create v0.5.0-alpha.N ... --target go --prerelease`. Published releases and tags are permanent: never moved or deleted.

### Small stages, assembled as we go

The rewrite is done in very small stages that can each be checked easily (the user's direction), and assembled as it goes, not at the end (the problems sit in the joins). Build a thin working slice early, then add one module per stage and connect it right away, so the program always runs and is compared with Bash at each step.

**Each stage:**
- one package or one part of one, a few hundred lines with its tests: reviewable in one sitting;
- its own branch off `go`, review and fast-forward merge into `go` (never into `main`);
- tests ported from the Bash suite, tagged with the rules they cover (R1, R2, ... from phase 0);
- `go vet ./...`, `golangci-lint run ./...`, `go test ./...` pass; security stages also get a `/code-review` before merging;
- once a command exists, its output and exit codes are compared with Bash 0.4.x on the user's real configs.

**Not split too far:** the shared interfaces (`Asker`, `Runner`, `Method`) are sketched early (stage 5), even roughly, so later stages are built against the same shapes.

| Stage | Content | Check |
|---|---|---|
| **Phase 1: read-only** | | |
| 1 | `go.mod`, `cmd/relup` printing `--version`, CI (vet, golangci-lint, test, govulncheck), golangci-lint config | CI green; binary builds with `CGO_ENABLED=0` |
| 2 | `github/version.go`: `norm`, `ge`, `canon` | Bash version tests ported; fuzz test |
| 3 | `internal/config`: read `settings.conf` and `apps.d` (whitelist, no writing yet) | Bash parse tests ported; fuzz test; reads the user's real files |
| 4 | `internal/config` (`state.go`): read `installed/` and `verified/` | reads the user's real files |
| 5 | Interfaces `Asker`, `Runner`, `Method` (rough) with test fakes | compiles; fakes used by stage 6 |
| 6 | `install` (rpm, deb, pacman and binary): system detection from `/etc/os-release`; installed version and origin only, through `Runner` | tests with the fake `Runner`; `relup list` correct in each container |
| 7 | **First slice: `relup list`** | output matches Bash on the user's configs |
| 8 | `internal/github`: client, ETag cache, token, rate limit, 401 | `httptest` fake GitHub (same fixtures as `tests/mocks/curl`) |
| 9 | `internal/github` (`release.go`): choosing a release (drafts, pre-releases, `TAG_PREFIX`, `ASSET_REGEX`, 3 pages) | Bash release tests ported |
| 10 | **`relup check`** | output and exit codes (0/10/1) match Bash |
| **Phase 2: verify and install** | | |
| 11 | Download to the run's temp folder; checksums (GitHub digest, checksum file) | mismatch blocks; Ctrl-C leaves nothing |
| 12 | Immutable releases; writing `verified/` and `installed/` (first writes) | files readable by Bash 0.4.x |
| 13 | Binary install (copy + `mv`, ELF/AppImage/script check, `sudo` via `Runner`) → **`relup update <id>`** for a single-file program | live update of one real program |
| 14a | The "already installed by a package manager" check (owner, package, origin, another name) for all three systems | a test per case and system; nothing owned by a package manager is ever touched |
| 14b / 14c / 14d | rpm / deb / pacman install, the check afterwards, package name from the file, getting root | live update of one package on Fedora / Debian and Ubuntu / Arch |
| 15a / 15b | Archives: listing and picking an entry / unpacking with `os.Root` | Bash archive tests ported; fuzz entry names; `/code-review` |
| 16a / 16b / 16c | OpenPGP with `go-crypto`: finding the signature / judging each signature (pinned key, expired, revoked, other key, subkeys) / key trust (TOFU, `confirm_strict`) | Bash gpg tests ported (fixtures still made with real gpg and throwaway keys); fuzz the signature and key parsing; xhigh `/code-review` |
| 17 | `update --all`, `remove` (key file cleanup) | Bash tests ported |
| **Phase 3: add wizard and detection** | | |
| 18 | Identifying a copy by checksum; finding existing copies | Bash detection tests ported |
| 19a ... | Add wizard, one step per stage: find repo, product, kind/build, version, summary and change menu | Bash wizard tests ported (every question recorded by the fake `Asker`) |
| 20 | `edit`, `config`, writing configs and `settings.conf` | files readable by Bash 0.4.x |

After stage 20 the Go binary should match Bash 0.4.x (end of phase 3); the TUI (phase 4) starts only then. Stage numbers are a guide: split a stage further whenever it grows past one sitting.

Later (0.5.x / 0.6): F7 logging, F10 data cleanup, pin/skip, rollback.

## 10. Risks

| Risk | How to keep it small |
|---|---|
| Subtle fixes from the Bash version are lost (there are many: the 22 review findings, live-test cases like Caligula, Jellyfin, Zen) | rule checklist; port the tests before or with the code; parity check |
| A security regression | the core's security code reviewed separately (an xhigh `/code-review` of `verify/` and `install/` before release); `Asker` records every question in tests |
| Doing too much at once | phases 1–3 without a TUI; no new features until parity |
| Learning Go while porting security code | start with the simplest packages (versions, config); Go's standard tools (`vet`, `staticcheck`, race detector) catch a lot |
| Five systems multiply the testing | one method per package format, all behind `Method`/`System`; the same container checklist on each; only current releases |
| Overwriting a package manager's program | the check runs before every install, not only in the wizard; tests per case and system |
| The TUI gets in the way of scripts | the commands and their output stay as they are (§6) |
| Dependencies (supply chain) | few, well known, reviewed; `govulncheck` in CI |

## 11. Open decisions

- [ ] The TUI: a new design from scratch, before phase 4.

Everything else was decided on 2026-12-13 and is written into the sections above.

## 12. Sources

Checked 2026-12-09:
- Charm v2 announcement (Bubble Tea, Lip Gloss, Bubbles out of beta, 23 Feb 2026): https://charm.land/blog/v2/
- Bubble Tea releases: https://github.com/charmbracelet/bubbletea/releases
- Bubble Tea v2 package docs: https://pkg.go.dev/github.com/charmbracelet/bubbletea/v2
- ProtonMail go-crypto releases (RFC 9580 support): https://github.com/ProtonMail/go-crypto/releases
- GopenPGP v3 (RFC 9580 profile): https://pkg.go.dev/github.com/ProtonMail/gopenpgp/v3
- RFC 9580 (OpenPGP): https://rfc-editor.org/rfc/rfc9580
- Fedora 45 `golang` package: 1.27.4 (`dnf info golang`, local)

Added 2026-12-13 (how they are used: `CLAUDE.md`, "Writing Go"):
- Organizing a Go module: https://go.dev/doc/modules/layout
- Effective Go (2009, not updated): https://go.dev/doc/effective_go
- Go 101 books (current for Go 1.25; parts of Optimizations and Details & Tips are paid): https://go101.org/
