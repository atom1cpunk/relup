# relup: plan for 0.5.0 (Go)

The plan for relup 0.5.0: a new program in Go, designed from scratch, for Fedora, Debian, Ubuntu, Linux Mint and Arch. How to write it: `CLAUDE.md` ("Two versions, kept apart" and "Writing Go"). What it does: the decisions below, and whatever the feature review (§3) decides.

**Status (2026-12-13):** the decisions in §1 are made. Next: the feature review (§3), starting with compatibility. No Go code before the review has covered what a stage needs. 0.4.x work continues on `main` in parallel.

**Contents:** 1. Decided · 2. Bash as reference · 3. The feature review · 4. Technology · 5. Architecture (provisional) · 6. TUI · 7. Tests · 8. Building and releasing · 9. Phases · 10. Risks · 11. Open decisions · 12. Sources

---

## 1. Decided

Decided with the user, 2026-12-13, for Go. Each still gets its details written as rules when the review reaches its feature.

**Purpose.** Install the newest versions of programs without waiting for the distribution's package manager or software store. relup gets the newest release straight from the project on GitHub, checks it, and hands it to the system's own tool (`dnf`, `apt`, `pacman`), or puts a single file in place.

**Not doing:**
- Not a package manager: no dependency resolving of its own, no repositories, no package database of its own, not an AUR helper, not a PPA tool. `dnf`/`apt`/`pacman` keep doing that; relup may ask them to install a missing dependency of a single file (below).
- No sandboxed apps: no Flatpak, no Snap, not even a warning about an existing copy. AppImages are not sandboxed and are in scope.
- No support for older releases (RHEL and its rebuilds included), and no workarounds for them in the code.
- No `--json` output (nothing needs it; add it when a real need appears).

### Supported systems

| System | Releases | Package method | Notes |
|---|---|---|---|
| Fedora | current release (the previous one has the same dnf 5, so it works, but only the current is tested) | rpm via `dnf` | |
| Debian | current stable (13) | deb via `apt install ./file.deb` (resolves dependencies; `dpkg -i` doesn't) | `sudo` may not be set up (root password chosen at install) |
| Ubuntu | current LTS (26.04) and the newest release | deb, as Debian | `sudo` is `sudo-rs` from 25.10 on, same use; AppImage caveat below |
| Linux Mint | current release, and LMDE | deb, as Ubuntu / Debian | built on the Ubuntu LTS; `ID=linuxmint`, `ID_LIKE="ubuntu debian"` |
| Arch | rolling | `.pkg.tar.zst` via `pacman -U` | no `sudo` in a base install; `~/.local/bin` not on PATH by default; few projects publish Arch packages on GitHub, so mostly single files |

Other derivatives (Manjaro, EndeavourOS, Pop!_OS, ...) will probably work through the same detection but are not promised.

- **Native packages first, on every system including Arch:** when a release has a package in the system's own format, relup installs that; a single file (binary, AppImage, archive) is the fallback. A package in another system's format is never used (no `.rpm` on Debian, no conversion). Whether the user can force one kind: feature review.
- **Only the current releases.** When a new release comes out (Fedora 46, Debian 14, Ubuntu 26.10), test on it, then drop the oldest.
- **Detecting the system:** `/etc/os-release` (`ID`, `ID_LIKE`) picks the native method once, and the package tool must really be there. No system checks outside the install code.
- **Getting root:** detect `sudo`, `doas` or `run0`; if none works, say so clearly and stop; relup never asks for a password itself. When root is needed at all: feature review.
- **`~/.local/bin` on PATH:** check it and say how to add it (Arch).
- **Architecture names** are per package format: `amd64`/`arm64` for deb, `x86_64`/`aarch64` for rpm and Arch.
- **Versions from the system** are cleaned up before comparing: no epoch (`1:`), no Debian revision (`-1`, `-0ubuntu1`), no Arch release number (`-1`).

### Missing dependencies of single files (all systems)

Native packages get theirs from `dnf`/`apt`/`pacman` as part of installing. For an AppImage or binary, relup checks before installing, without running it, what it needs and what is missing:
- AppImages: FUSE 2 (Fedora `fuse-libs`, Debian 13 and Ubuntu `libfuse2t64`, Arch `fuse2`; Mint probably has it, check).
- Binaries: the libraries listed in the ELF file (`debug/elf`, `DT_NEEDED`), looked up in the system's library folders. Library → package: `dnf provides` on Fedora; on Debian/Ubuntu/Arch only where it's reliable without extra tools (`apt-file` and pacman's file database aren't installed by default); otherwise relup names the library and doesn't guess.
- relup says what's missing and why, and offers to install the missing packages with the system's own tool, from the distribution's repositories only, together with the program. It always asks, even in an unattended run; an unattended update that newly needs something is reported as not updated, with the reason.
- Removing the program leaves those packages alone: they belong to the package manager.

**The Electron/Chromium sandbox on Ubuntu: warn only.** Since 23.10 AppArmor limits unprivileged user namespaces, which these apps' own sandbox needs; it's a security setting, not a missing package. Electron `.deb` packages work around it, and native packages come first, so this only matters when relup falls back to an AppImage. Then relup warns, without blocking: the app may not start on Ubuntu because of a security setting; look for the project's `.deb` or its instructions. relup never writes an AppArmor file, never turns the limit off, never adds `--no-sandbox`, and doesn't look inside the AppImage. A per-app AppArmor file can be reconsidered if this turns out to be common. Check whether Mint has the same limit.

### Programs already installed by a package manager

**Rule: relup never overwrites, replaces or upgrades anything a package manager installed.** It only changes what it installed itself.

How relup tells the two apart:
- **relup's own record** of what it installed (packages and single files) is the main source.
- **The system's record** is the second check, every time before installing:
  - a file's owner: `rpm -qf`, `dpkg -S`, `pacman -Qo`;
  - a package by name: `rpm -q`, `dpkg-query -W`, `pacman -Q`;
  - where an installed package came from: Fedora `dnf repoquery --installed --queryformat '%{from_repo}'` (`@commandline` = installed from a file); Debian/Ubuntu/Mint `apt-cache policy` (only `/var/lib/dpkg/status` = installed from a file); Arch `pacman -Qm` (not in the sync databases: a local file, or the AUR).
- A package relup installed that the system later replaced from a repository (`dnf upgrade`, `apt upgrade`, `pacman -Syu`) is no longer relup's: relup notices and stops updating it.
- The same program under another name (distribution package `ripgrep` owns `/usr/bin/rg`, relup would put `rg` in `~/.local/bin`) counts as installed too, so relup doesn't quietly shadow it.

**What relup does when it finds one:**
1. **Leave it alone, by default:** report who installed it and from where (e.g. "installed by dnf from fedora-updates, 14.1.0") and don't install anything.
2. **Offer the hand-over only when GitHub has a newer version:** show the exact command to remove the system's copy (relup never runs it); once it's gone, relup installs and tracks its own copy.
3. **Offer watch only:** track it and say when GitHub is ahead of the distribution, never install, never touched by a bulk or unattended update.

Not offered: a second copy side by side. How watch only is stored: feature review.

### Verification and releases

- **OpenPGP is checked inside relup** with ProtonMail `go-crypto`: no `gpg`/`gpgv` needed at runtime, the same behaviour on all five systems (`gpgv` may be missing on Debian 13, whose apt uses Sequoia's `sqv`), and RFC 9580 / v6 signatures (Syncthing) are readable. What is checked and when: feature review.
- **relup's own releases are signed with the user's OpenPGP key:** created in phase 5 (self-update), kept on the user's machine only (never on GitHub or in CI), with a backup. Each release gets a `SHA256SUMS` signed locally before `gh release create`. relup has the fingerprint built in and refuses a self-update not signed by it. The fingerprint is published in the README; losing the key means a new key and one manual update.

### Project

- **Branches:** the Go code lives on `go` through pre-alpha, alpha and beta; `main` stays Bash 0.4.x until 0.5.0 is ready for a real release, then `go` is merged into `main` and takes over. No 0.4.x branch afterwards; the Bash version stays at its tag.
- **Builds:** `linux/amd64` (x86_64) only for now; every piece arm64-ready (`CLAUDE.md`).
- **The TUI** is designed from scratch, before phase 4. All earlier UI ideas are dropped.
- **Style:** the Google Go Style Guide, `go-cmp` in tests, test-only `<pkg>test` packages, docs at each pre-release (`CLAUDE.md`).

## 2. Bash as reference

`go` carries the Bash version (rebased onto `main`): `relup`, `tests/`, `docs/`, and its rules in `CONTRIBUTING.md`. They are reference material only:
- **Use them for:** what features exist, the lessons and edge cases behind them (the review findings; live cases like Caligula, Jellyfin, Zen), and test cases worth keeping. Every lesson that matters gets decided in the review and written as a Go rule; nothing is adopted silently.
- **Don't use them as:** a specification, a structure to copy (sections, globals, function names, setting names), or a parity target. The Go version is not checked against Bash's output.
- The Bash files are deleted from `go` in the 0.5.0 release commit.

**0.4.x changes after 0.4.1, for the review:** work continues on `main`; after each change there, rebase `go` and add a line here. Each is a candidate for the review, not a requirement.
- (none yet)

## 3. The feature review (phase 0)

Before coding a stage, the features it needs are reviewed with the user, one at a time: **keep, change or drop**, and for each kept one, its rules written into §1 (or a new section here). Sources: what Bash does (its rules, code and tests), the ideas in `DESIGN.md`, the "Later" list, and new ideas. Start with compatibility, because it decides the most.

1. **Compatibility with 0.4.x:** does 0.5.0 need to read 0.4.x's configs, state and keys, keep its commands and output, or start fresh (with a one-time import, or none)? This decides the config format, file locations, the state format, command names and exit codes, and how watch only is stored.
2. **Configuration:** global settings and per-program settings; format; what's configurable at all.
3. **GitHub access:** API use, caching, rate limits, token (environment, `gh`), offline behaviour.
4. **Finding programs:** by `owner/repo`, URL or name; search and ranking; products in shared repos; choosing the file (kind, architecture).
5. **Releases and versions:** which releases count (drafts, pre-releases, tag formats), comparing versions, never downgrading, choosing an older or pre-release version, pinning or skipping.
6. **Verification:** checksums (GitHub's digest, checksum files), immutable releases, OpenPGP (where signatures are found, trusting and pinning keys, judging signatures, policies), what blocks and what asks.
7. **Installing:** packages per system, single files, archives (formats, which file inside, safety limits, naming the command), where single files go, getting root, recording installs, dependencies, programs installed by a package manager.
8. **Existing copies:** finding programs installed by hand, recognising them (by checksum), tracking in place or replacing.
9. **Questions and unattended use:** which questions exist, which are security questions that nothing answers automatically, a "yes to all" option, no input, a way out of every question, progress.
10. **Commands and output:** the command set, output for scripts, exit codes, colour.
11. **Updating:** check, update one, update all, offering updates, what an unattended run may do.
12. **Removing:** uninstalling, keys, data left behind (F10).
13. **Planned features (`DESIGN.md`):** first-run setup (F4), restore defaults (F5), logging (F7), parallel checks (F8), data cleanup (F10), self-update (F11), extra files and icons.
14. **Later list:** scheduled checks with a notification, release notes before updating, export/import, pin/skip, rollback, `.desktop` entries for AppImages, minisign, `--json`; and whether "no second release source" still holds.
15. **Safety lessons from Bash,** checked against the list above so none is lost: untrusted data from GitHub, temporary files and interrupts, never running an unknown program, archive entries that try to escape, a checksum mismatch always blocking.

## 4. Technology

| Need | Choice | Notes |
|---|---|---|
| Go | 1.27, Fedora's `golang` (`GOTOOLCHAIN=local`) | `go.mod` stays at 1.27 or lower |
| HTTP, JSON | standard library (`net/http`, `encoding/json`) | |
| SHA-256 | `crypto/sha256` | |
| OpenPGP | ProtonMail `go-crypto` | check with `go doc` whether `openpgp` or `openpgp/v2` gives the per-signature detail needed |
| Archives (if kept) | `archive/zip`, `archive/tar`, `compress/gzip`, `compress/bzip2` (standard); `.xz` via `github.com/ulikunitz/xz` | `.zst` via a library would also be possible |
| Package tools | call `rpm`/`dnf`, `dpkg`/`apt`, `pacman` through one small runner, with `sudo`/`doas`/`run0` | reading package headers in Go only if a tool can't read a downloaded file |
| Command line | standard `flag` with a small hand-written command switch | |
| TUI | chosen with the new design (§6); Bubble Tea v2 (Charm) is the obvious candidate | |
| Test comparisons | `github.com/google/go-cmp` (tests only) | |
| Config format | decided in the review (§3, items 1–2) | |

Dependencies are few and all well known; each one is reviewed before it's added (supply chain), and `go.sum` is committed.

## 5. Architecture (provisional)

Principles that hold whatever the review decides:
- **The core never prints or reads.** It reports and asks through a small interface, implemented by the plain command-line front end and by the TUI, and by a scripted fake in tests (which records every question, so a test can check that nothing answered a security question automatically). The shape of that interface follows the review (§3, item 9).
- **Everything system-specific sits behind one boundary** (package tools, getting root, the system's records), with one implementation per package format and a fake for tests. Nothing outside it calls a package tool.
- **Everything that can wait takes a `context.Context`**, so Ctrl-C stops it cleanly.
- **One process,** no front end/back end split.

A first sketch of the packages, to be confirmed after the review: `cmd/relup` (main, flags, commands), `internal/config`, `internal/github`, `internal/verify`, `internal/install`, `internal/ui`, plus test-only `internal/ui/uitest` and `internal/install/installtest`.

## 6. TUI

To be designed from scratch, before phase 4. All earlier UI ideas are dropped, including whether a line menu survives. The plain commands for scripts are part of the review (§3, item 10).

## 7. Tests

- **Go tests** per `CLAUDE.md`: table-driven, `go-cmp`, no assertion libraries; fuzz every parser of outside data.
- **Fake GitHub:** an `httptest.Server` serving fixtures (ETags, rate limit, offline, slow responses), with the API address injectable.
- **Fake system tools:** behind the system boundary (§5), so tests cover every package format and the "installed by a package manager" cases on each system.
- **Live tests per system:** `podman` containers `fedora:latest`, `debian:stable`, the Ubuntu LTS and the newest `ubuntu`, `archlinux:latest`, with real installs from GitHub; Linux Mint in a VM, for Mint's own differences only.
- **OpenPGP:** signatures made by real gpg with throwaway keys (so relup is checked against what projects really publish), including a v6 (RFC 9580) signature; a fake keyserver on the test server.
- **Bash tests** are a source of edge cases (§2), adopted case by case where the reviewed feature keeps them.
- **CI:** the Go checks in `CLAUDE.md` on every push, plus a container matrix (Fedora, Debian, Ubuntu, Arch); the Bash checks keep running on `main`.

## 8. Building and releasing

- `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=…"`: a static binary.
- Each release: the binary, a `SHA256SUMS` file and its signature (from phase 5), as an immutable release. Reproducible builds are worth aiming for (`-trimpath`, a pinned toolchain).
- Installing relup itself: download the binary to `~/.local/bin/relup`. A COPR/AUR package maybe later; not for 0.5.0.

## 9. Phases

| Phase | Content | Done when |
|---|---|---|
| 0. Feature review | §3, with the user; started 2026-12-13 with the decisions in §1 | every feature a stage needs is decided before that stage starts |
| 1–3. Core | the reviewed features, in small stages (below), with plain prompts | the stages are planned after the review; published as `v0.5.0-alpha.N` once the core works end to end |
| 4. TUI | the new TUI | live use for daily updates |
| 5. Features | self-update and the other 0.5.0 features the review keeps | |
| 6. Release | the user's live checklist on all five systems, README/CHANGELOG written, release signing | 0.5.0 released |

### Pre-release stages

| Stage | Phases | Published |
|---|---|---|
| pre-alpha | 1–2 | no: local builds only |
| alpha | 3 (the core works end to end, plain prompts) | GitHub pre-release `v0.5.0-alpha.N` from `go` |
| beta | 4–5 (TUI, self-update, the remaining features) | GitHub pre-release `v0.5.0-beta.N` from `go` |
| 0.5.0 | 6 | `go` merged into `main`, release `v0.5.0` |

Pre-releases go through the real release path (checksums, immutable release, signed `SHA256SUMS` once the key exists) and are installed on the user's machine with relup itself, so that path is tested before 0.5.0. Release with `gh release create v0.5.0-alpha.N ... --target go --prerelease`. Published releases and tags are permanent.

### Small stages, assembled as we go

The rewrite is done in very small stages that can each be checked easily (the user's direction), and assembled as it goes, not at the end (the problems sit in the joins): a thin working slice early (read-only: list what's tracked, check for updates), then one piece per stage, connected right away, so the program always runs.

**Each stage:** one package or one part of one, a few hundred lines with its tests, reviewable in one sitting; its own branch off `go`, reviewed and fast-forwarded into `go`; the checks in `CLAUDE.md` pass; security stages get an xhigh `/code-review`.

## 10. Risks

| Risk | How to keep it small |
|---|---|
| A lesson from Bash is forgotten (security fixes, live-test cases) | the review goes through every Bash feature and the safety lessons explicitly (§3, item 15) |
| Bash habits creep back in as unexamined rules | `CLAUDE.md` "Two versions, kept apart"; every Go rule comes from the review |
| A security regression | security stages reviewed separately (xhigh `/code-review`); the scripted test fake records every question |
| Doing too much at once | small stages; the TUI only after the core works |
| Learning Go while writing security code | start with the simplest pieces; vet, golangci-lint and the race detector catch a lot |
| Five systems multiply the testing | one implementation per package format behind one boundary; the same container checklist on each; only current releases |
| Overwriting a package manager's program | the check runs before every install; tests per case and system |
| Dependencies (supply chain) | few, well known, reviewed; `govulncheck` in CI |

## 11. Open decisions

- [ ] The feature review (§3), starting with compatibility with 0.4.x.
- [ ] The TUI design, before phase 4.

## 12. Sources

- Charm v2 announcement (Bubble Tea, Lip Gloss, Bubbles, 23 Feb 2026): https://charm.land/blog/v2/
- Bubble Tea v2 package docs: https://pkg.go.dev/github.com/charmbracelet/bubbletea/v2
- ProtonMail go-crypto releases (RFC 9580 support): https://github.com/ProtonMail/go-crypto/releases
- GopenPGP v3 (RFC 9580 profile): https://pkg.go.dev/github.com/ProtonMail/gopenpgp/v3
- RFC 9580 (OpenPGP): https://rfc-editor.org/rfc/rfc9580
- Google Go Style Guide (the standard): https://google.github.io/styleguide/go/guide, https://google.github.io/styleguide/go/decisions, https://google.github.io/styleguide/go/best-practices
- Organizing a Go module: https://go.dev/doc/modules/layout
- Effective Go (2009; background the Google guide assumes): https://go.dev/doc/effective_go
- Go 101 (Go 1.25; a reference): https://go101.org/
