# relup: project guide for Claude

Read this at the start of every session and keep it current as decisions change.

## What relup is

A single-file Bash tool (`relup`) that keeps programs installed by hand up to date from their GitHub releases: an interactive menu plus commands (`add`, `list`, `check`, `update <id>|--all`, `edit`, `remove`, `config`). Author: Dmitry Goldshmidt, GPLv3. Repo: `atom1cpunk/relup`. Target: Fedora (bash 4.4+, `curl`, `jq`, `sha256sum`, `rpm`, `dnf`); `gh` is installed and logged in on the user's machine.

- **Current version: 0.4.1** (`TOOL_VERSION`), released 2026-12-12 (GitHub releases are immutable). Work happens on a branch, merged into `main` by fast-forward.
- **Next:** 0.5.0 as a rewrite in Go (see Roadmap), unless the user wants a 0.4.2 first (candidates: TODO.md Inbox, and whatever the open live tests find).
- The name may change: never hard-code it, use `TOOL_NAME` / `TOOL_VERSION`.

## Files

- `relup`: the whole program.
- `README.md` (short: pitch, install, quick start, commands, the "always asks, even with `-y`" list, safety summary), `docs/*.md` (details: `using-relup`, `adding-programs`, `single-file-programs`, `verification`, `configuration`), `CONTRIBUTING.md` (tests), `CHANGELOG.md` (Keep a Changelog), `LICENSE`, `docs/*.png` (screenshots). Each rule is stated in one place and linked from the others.
- `tests/`: `run.sh` (plain Bash runner), `lib.sh` (fresh fake HOME per test, fixture builders, assertions, `mk_zip`/`mk_tar` via Python, throwaway gpg keys), `test_*.sh`, and `mocks/`: fake `curl` (GitHub served from files, ETags, rate limit, offline, `$MOCK_GH/slow` for interrupts, fake keyserver), `rpm` (`$MOCK_RPMDB`, `-qf` owners in `.owners`), `sudo` (fake `dnf`) and `flatpak` (`$MOCK_FLATPAK`). Only these four are mocked; real `jq` and `gpg` are used. `setup_env` points `RELUP_FIND_PATH`/`RELUP_FIND_DIRS` at fake folders; tests set `RELUP_NATIVE=rpm`.
- `.claude/hooks/check-relup.sh`: runs `bash -n` and `shellcheck` after every edit of `relup`. `.github/workflows/tests.yml`: the same plus `tests/run.sh` on every push and PR (Ubuntu; older shellcheck).
- Not committed (`.gitignore`): `TODO.md` (only the user's notes: "Next session" with the live-test checklist, "Inbox" with Claude's first answers in brackets, ideas waiting for a version, "My notes"; nothing finished stays there), `DESIGN.md` (open feature notes F1, F4, F5, F7, F8, F10, F11, UI sketches, the Go decision), `GO-PLAN.md` (0.5.0 plan), `LANGUAGE-SURVEY.md` and `GO-VS-RUST.md` (Go vs Rust; background only: Go chosen 2026-12-13). At the start of a session, sort the Inbox with the user: decisions go into this file, designs into `DESIGN.md`, finished items leave `TODO.md`.
- User data: `~/.config/relup/settings.conf`, `~/.config/relup/apps.d/<id>.conf`, cache `~/.cache/relup/`, state `~/.local/state/relup/{installed,verified}/<id>`, trusted keys `~/.local/share/relup/keys/<FPR>.gpg`.

## Design rules (do not break these without asking)

### Safety and structure
- **Config files are data, never code.** Read by `parse_conf` with a whitelist of keys; no `source`, no `eval`. `load_app` accepts only methods/sources listed in `INSTALL_METHODS` / `RELEASE_SOURCES`.
- **Data from GitHub is untrusted.** Check a value is digits before it reaches `(( ))`, `[[ -lt ]]` and the like (Bash runs `$(...)` hidden in an array index). Logins and `owner/repo` are checked with `LOGIN_RE`/`REPO_RE` before reaching an API path or a config. Text shown to the user from GitHub is filtered (no control characters; account names/websites keep only safe characters and lose the word "verified").
- **`set -euo pipefail`.** `main` runs only when executed, so tests can `source ./relup`.
- **Plug-in install methods.** Method `<m>` provides `installed_version_<m>`, `install_<m>`, `uninstall_<m>`, `install_command_<m>`, `uninstall_command_<m>`, `describe_target_<m>`, optionally `installed_date_<m>`, `package_name_<m>`. Today `rpm` (dnf) and `binary`. Sources: `<source>_releases`, only `github`.
- **Temporary files.** Downloads in `TMP_DIR` (removed by `cleanup`), gpg work in `GPG_HOME` (made by `gpg_init` in the main shell), everything else in `RUN_TMP` (removed by the EXIT trap). Nothing elsewhere: `q` and Ctrl-C must leave nothing behind.
- **No dependency on `gh` for verification** (relup is for regular users). `gh` is only an optional token source (`USE_GH_AUTH`). Verification uses what stock Fedora has (`gpg`/`gpgv`; no `openssl` command).

### Questions
- **`confirm` vs `confirm_strict`.** `-y` answers `confirm` only. No input (EOF) answers "no", never exits: `ask` returns 1 with `NO_INPUT=1`; `ask_choice` says "No answer (no input); cancelled." and the command fails (only the main menu quits on Ctrl-D). Always `confirm_strict`: uninstalling, replacing a config, installing with no published checksum, trusting a key, a release no longer signed or no longer immutable, and replacing a file relup didn't install whose version is unknown (`replace_unknown_ok`, also after "Proceed with all?"; unattended runs report it as not updated). `VERIFY_CHECKSUM='skip'` is the unattended route for missing checksums. Typed numbers go through `number_answer` (decimal, at most 9 digits).
- **Every question has a way out.** In the menu (`IN_MENU=1`), `_confirm`, `ask_choice` and `ask_number` accept `b` (sets `BACK_TO_MENU`, unwinds as "no") and `q` (exit); outside the menu `ask_choice` takes `q` as cancel. `ask_line` returns 2 for a way out, 1 for no input; `trust_signing_key`/`wizard_trust_key` pass the 2 on and nothing is installed or saved. Use these helpers, never bare `ask`. Slow steps use `progress`/`progress_done` (terminal only).

### Releases and versions
- **Choosing a release.** Up to 3 pages (300 releases); drafts skipped; pre-releases only with `PRERELEASES='yes'`; tags whose version doesn't start with a digit skipped (`MATCHING_RELEASES_JQ`); `TAG_PREFIX` separates products in shared repos; the first release with a file matching `ASSET_REGEX` wins. `build_asset_regex` allows an optional pre-release part (`PRE_FILE_RE`).
- **Versions.** `version_norm` strips a leading `v` and `+build`, and writes `~`/`_`/`.`/nothing before alpha|beta|rc|pre|preview|dev as `-` (rpm's `2.1.0~beta.1` = `2.1.0-beta.1`). `version_ge` uses `sort -V`, except a final release beats its own pre-release (`PRE_SUFFIX_RE`). `version_canon` (equality only) treats `1`/`1.0`/`1.0.0` and `1.2.3-1`/`1.2.3` as equal. Installed same or newer = up to date: **nothing is ever downgraded**. "none"/"unknown" are never versions. Not full semver; relies on GitHub's prerelease flag.

### Verification
- **Checksums.** GitHub's per-file digest first, then a checksum file in the release (over 2 MB ignored; exact file-name line). A mismatch always blocks. Doesn't detect a compromised release.
- **Immutable releases.** `github_releases` keeps the `immutable` flag (no extra request). `verify_release` runs after `verify_download`; the verified state file records `IMMUTABLE`/`VERIFIED_BY`/`TAG` after each install. `immutability_lost` warns and asks (`confirm_strict`). GitHub's attestations are deliberately not verified (needs `gh`/crypto tools, trusts GitHub anyway).
- **OpenPGP.** `verify_gpg` returns 0 = signed by the pinned key, 4 = nothing to check, else block. `find_signature` lists candidates best first (`.asc|.sig|.gpg|.sign`, signed sidecar checksum, signed list, clearsigned list), skipping another file's sidecar and cosign `.sig`s; the first that `signature_kind` reads as OpenPGP is used; minisign etc. ignored quietly. Key trust is TOFU with a human check: issuer fingerprint from the signature, key fetched by it (keys.openpgp.org, keyserver.ubuntu.com, or an https URL the user gives), shown with advice to compare it with the project's website, trusted only via `confirm_strict`. `SIGNING_KEY` (primary fingerprint) is pinned in the config; only that key is kept, re-fetched when missing or on unknown subkey/expiry. `gpgv_check` judges each signature: one GOODSIG+VALIDSIG of the pinned key is enough; EXPKEYSIG/REVKEYSIG of it = block; other key only = block; KEYEXPIRED/KEYREVOKED ignored. With no usable signature once a key is pinned: warn and ask (`required`: refuse). gpg always runs with a temporary `--homedir` and `--no-autostart`; `~/.gnupg` is never touched. `relup remove` deletes the key file unless `key_users` finds another config using it (never prints the fingerprint).
- **`VERIFY_SIGNATURE=required`.** Once a key is pinned, only releases signed by it (unsigned is refused even if immutable); until then, immutable releases are accepted too.

### Installing
- **rpm installs are verified afterwards.** The installed version is re-queried ("dnf did nothing" = failure); the real package name is read from the downloaded rpm and written back into the config.
- **Binary installs** copy next to the target and `mv` over it, refuse anything not ELF/AppImage/script, use `sudo` only when the folder isn't writable, and record the install in the state file. A file relup didn't install is identified by SHA-256 against GitHub digests of recent releases (`identify_by_checksum`, from `find_latest`'s `.known`). **Never run an unknown binary.**
- **Archives (`.zip`, `.tar.gz`/`.tgz`, `.tar.xz`/`.txz`).** Offered (`is_packed_program`) only when no plain Linux file is left. The archive is verified first, then `unpack_archive`. `archive_pick_entry` takes the AppImage, else the single program file (tar: executable files only; Windows zip: skip well-known documents), narrowed by arch then `BIN_NAME`; refuses wildcard/control/backslash/leading-`-`/escaping names, duplicates, links, over 4 GB (`ARCHIVE_MAX_BYTES`), and a non-AppImage beside `.so` files. Paths are dropped when unpacking. `adopt_command_name` names the command after the unpacked program (ripgrep → `rg`) on first install only, if plain, unused, not on PATH elsewhere and not a builtin; never replaces a name the user chose. Unsupported archives (`.tar.zst`, `.7z`, ...) only give `W_ARCHIVE_HINT`.

### The add wizard
- **Almost no typing; ask only when the choice isn't clear.** One confirmation before saving: `confirm_or_change` (never answered by `-y`; `c` returns 3). Its question covers installing ("Install and track this program?", "Track this program and update it to X?", "Track this program?"; `W_WILL_INSTALL`); the install then runs with `SKIP_UPDATE_CONFIRM=1` (no "Proceed?"), while `confirm_strict` questions still ask. `wizard_change_menu` lists only what has a choice (version; command name for a binary not tracked in place; file; "Track only" / "Install it now as well" via `W_TRACK_ONLY`), `0` = back. The summary loop redoes the package-name lookup and copy detection only when kind, file or command changed.
- **Lookup by name.** A word or words without a slash go to `wizard_find_repo`: `users/<word>` (single word, silent 404) plus `search/repositories` by stars. Grouped by owner (exact account first, `FIND_PER_ACCOUNT`=10; then `FIND_PER_GROUP`=3 for up to `FIND_GROUPS`=6 owners); verified organizations first, heading says "✓ verified by GitHub" (colour never the only signal). Several API answers go to jq on stdin, not `--argjson` (argument length).
- **Product, kind, build.** `wizard_choose_product` groups by tag prefix, keeps products with an installable file among their 10 newest releases, names each from its file (release-title words, digit-free, when names clash), mentions pre-release-only products, asks only when more than one is left (rows joined with `\x1f`). Kind follows `INSTALL_TYPE` (`auto` = native format via `native_install_type`, or `rpm`/`binary`/`ask`; falls back to the other kind, noted only when set explicitly). Only builds for `target_arch` (`ARCH`) or arch-less names count; all builds listed only when none fits. `wizard_installable_release` falls back to newer pre-releases, then older releases.
- **Version.** Latest final release without asking (no final: newest pre-release and `PRERELEASES='yes'`). `c` → `wizard_change_version`: Latest / Pre-releases (newer than the newest final) / Previous versions. Picking a pre-release asks whether to keep getting them (`confirm_strict`, default no). `PRERELEASES` is always written to new configs. `install_chosen_release` checks against that release's own files (`release_json`). No pinning yet.
- **Existing copies (only when installed = `none`).** `wizard_find_existing` searches `FIND_PATH` (PATH) and `FIND_DIRS` (`~/Applications:/opt`, one level) for names that reduce to the program's (`COPY_NAME_AWK`). A single non-rpm file directly in a searched folder is offered (track in place or install relup's copy); rpm-owned files, folders, files inside another installation, `similar_rpm_packages` and `find_flatpaks` are notes only. Nothing found is run. If a found file's version can't be identified, `wizard_ask_installed_version` asks (default "I don't know"), recorded only after saving. `tracking_configs` warns when another config covers the same file.

### Other behaviour
- **GitHub API.** ETag cache; token from `GITHUB_TOKEN` or `gh auth token` (`USE_GH_AUTH=yes`), passed to curl on stdin (`-H @-`), never on the command line. Rate limited or HTTP 401: use the last saved answer and explain.
- **`relup check`** never installs in scripts, but may record a copy it recognised by checksum. `offer_updates` only in the menu or with a terminal on stdin and stdout, via `confirm_strict`. Exit codes 0 / 10 updates / 1 error.
- **settings.conf.** Active lines are never rewritten; new files have every setting commented out; `add_missing_settings` appends missing ones commented out. Add new settings to `settings_doc` and `SETTINGS_KEYS`, with defaults equal to those at the top of the script (a test checks).

## Verified on real systems

Live-confirmed: rpm and single-file installs/updates (Brave, Ente Auth, Bitwarden, LocalSend; Caligula identified by checksum); GitHub's per-asset `digest`; the `immutable` flag, including a full `relup -y update relup` to 0.4.1 (2026-12-12); OpenPGP with KeePassXC and Brave (Syncthing's newer OpenPGP format isn't readable by Fedora's gpg 2.4, reported correctly); 0.4.0 live tests (2026-12-09); 0.4.1 `add zen` and `add ente-io/ente`.

**Not yet confirmed live:** reading the package name from a partial rpm download; `USE_GH_AUTH` with the real `gh`; the rest of the 0.4.1 checklist in `TODO.md`. Tests (fake curl/rpm/sudo/flatpak) are not a substitute.

## Working conventions

- After changes run `bash -n relup`, `shellcheck relup`, `shellcheck -x tests/run.sh tests/lib.sh tests/test_*.sh tests/mocks/*` and `tests/run.sh`; add a test for each fix or new behaviour (one that fails on the old code). `shellcheck relup` reports only known notes, which the hook and CI exclude: SC2088 (3), SC2034 (4), SC2018/SC2019 (1 each), SC2174 (4). Counts as of 2026-12-12.
- Update `README.md`, the matching `docs/*.md` page and `CHANGELOG.md` whenever behaviour changes; they must always agree (e.g. the Flatpak warning). The README stays short.
- Never commit tokens. Never move or delete a published tag or overwrite assets on a release.
- Release: bump `TOOL_VERSION`, update the README status line and CHANGELOG, commit and push, then `gh release create vX.Y.Z relup --target main --title "relup X.Y.Z" --notes-file <notes>`.
- Explain things plainly. Ask before large or irreversible changes, and say what you ran and what happened.

## Writing Go (rules for Claude, for the 0.5.0 work)

- This project uses Go 1.27.5 (see `go.mod`, once the Go code exists; until then the installed toolchain, `/usr/bin/go` from Fedora). `GOTOOLCHAIN=local`: Go never downloads another toolchain, so the `go` line in `go.mod` must stay at 1.27 or lower.
- Run `go doc fmt.Println` or `go doc net/http` to get exact, version-matched documentation for any package, including our dependencies. Use `go doc` to check APIs rather than guessing (from memory or from older Go versions).
- Source material: the Go 1.27 release notes, https://go.dev/doc/go1.27 (what's new in this version: language, standard library, tools). Read them before relying on a 1.27 feature.
- **Keep it simple (the user's rule, 2026-12-13): no over-engineering; efficient and effective.** Concretely:
  - Layout per https://go.dev/doc/modules/layout ("command with supporting packages"), 6 packages (decided 2026-12-13; details in `GO-PLAN.md`, Packages):
    - `cmd/relup`: main, flags, the commands (list/check/update/remove/edit/config) and the add wizard.
    - `internal/config`: settings.conf, apps.d (whitelist parser, writing), `installed/` and `verified/` state.
    - `internal/github`: API client, ETag cache, token, rate limit; choosing a release, products, versions.
    - `internal/verify`: checksums, immutable releases, policy, OpenPGP (gpgv).
    - `internal/install`: `Method` interface, `Runner`; rpm, binary, archives, finding existing copies.
    - `internal/ui`: `Asker` interface, plain prompts and output, a scripted `Asker` for tests; the TUI later.
  - One file per topic inside a package (`install/rpm.go`, `verify/pgp.go`, `github/version.go`). A new package only when one gets hard to read or needs its own boundary (the wizard is the likeliest); ask first. Not a package per Bash section.
  - Style per https://go.dev/doc/effective_go (written for 2009, not updated: nothing on modules, generics, `%w`/`errors.Is`, or the Go 1.22 loop variable; the release notes and `go doc` win where they differ). Use: `gofmt`; short package names, no stutter (`version.Compare`, not `version.VersionCompare`); `Owner()` not `GetOwner()`; early return, happy path down the left; `defer` cleanup right after acquiring; a useful zero value; errors returned last, lower-case, never discarded, wrapped with `%w`.
  - Interfaces only where there are two real implementations or a test needs a fake (install `Method`, `Asker`, the HTTP client); accept interfaces, return concrete types. No frameworks, no dependency injection containers, no getters/setters, no goroutines where a loop will do.
  - https://go101.org (Go 101, current for Go 1.25) is a reference for language details when a question comes up (defer, `nil` interfaces, slices sharing a backing array, strings vs `[]byte`), not reading for every change. Optimizations 101 only after a measured problem.
- Generic methods and `encoding/json/v2` are available (both checked on this machine 2026-12-13; `jsonv2` is on by default in this build, no `GOEXPERIMENT` needed).
- Run `go vet ./...` and `go test ./...` before finishing.
- **Use these (chosen 2026-12-13):**
  - `os.Root` for unpacking archives and any other file work confined to one folder: the OS refuses paths that escape it, on top of relup's own entry-name checks.
  - Fuzz the parsers with `go test -fuzz`: config parsing, version comparison, archive entry names, gpg status lines, GitHub JSON.
  - A `golangci-lint` config (installed, 2.15.0) with at least `gosec`, `errcheck`, `bodyclose`, `errorlint`, `noctx`, `staticcheck`, `govet`; run `golangci-lint run ./...` alongside `go vet` and `go test`.
  - Command Line Interface Guidelines (https://clig.dev) as the design reference for output, errors, colour, prompts and scripting; honour `NO_COLOR` (https://no-color.org).
  - Later: `charm.land/glamour/v2` to show release notes (Markdown from GitHub is untrusted: sanitise).
- **TUI tools (installed from Fedora 2026-12-13): `vhs` 0.12.1 and `ttyd` 1.7.7** (vhs needs ttyd and `ffmpeg`). `vhs <file>.tape` drives a terminal from a script and saves images: use it for the `docs/*.png` screenshots, to check layouts at 80×24 and wider, and to look at a screen (read the PNG). In a tape, `Screenshot x.png` saves one image; `Output x.png` saves a folder of frames. Keep tapes and output in the scratchpad unless they are docs. For text-only checks, drive the program in `tmux` (`send-keys`, `capture-pane`).

## Roadmap and standing decisions

- **0.5.0 = look and feel, as a rewrite in Go** (the user's decision 2026-12-06; confirmed 2026-12-13 after looking at Rust and at staying in Bash with `gum`, both rejected). Don't start the Go work, or shape Bash code for it, before 0.4.x is done. Contents so far: UI redesign (sketches in `DESIGN.md`; the user picks first), relup updating itself (offer, never force), first-run settings wizard and restore-defaults, and the systems below. Details in `GO-PLAN.md` §1.
- **Purpose (2026-12-13):** the newest versions of programs without waiting for the distribution's package manager or software store. relup takes the release from GitHub, checks it, and hands it to the system's own tool (`dnf`, `apt`, `pacman`) or puts a single file in place. It is not a package manager: no dependency resolving, repositories, AUR or PPAs.
- **Supported systems in 0.5.0 (2026-12-13):** Fedora, Debian, Ubuntu, Linux Mint (and LMDE), Arch, all from the start; current releases only (Ubuntu: current LTS and newest). RHEL and older releases are not supported; no workarounds for them in the code. Other derivatives may work but aren't promised.
- **Never overwrite what a package manager installed (2026-12-13).** relup changes only what it installed itself (its own record, checked against the system's: owner of the file, the package, where it came from). What it does when it finds such a program is still open (`GO-PLAN.md` §1, §11).
- **Later:** logging; cleaning up a program's data on uninstall (always asks); scheduled checks with a notification; release notes before updating; export/import; pin/skip a version; keeping the previous version for rollback; parallel checks; `.desktop` entries for AppImages; minisign.
- **No second release source (GitLab etc.)** until relup's features and design have settled (2026-11-30). Don't propose one.
- **No sandboxed apps: Flatpak and Snap will never be install types.** 0.5.0 drops the Flatpak warning as well (2026-12-13). Bash 0.4.x keeps its warning unless the user wants it removed in a 0.4.2.
- **Security work is top priority** (the user's rule).
