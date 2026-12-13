# Contributing

## Tests

```bash
tests/run.sh               # run every test
tests/run.sh checksum      # only tests whose name contains "checksum"
tests/run.sh -v            # also show the output of passing tests
```

The tests need only `bash`, `jq` and coreutils. They use the real `jq` but replace `curl`, `rpm`, `sudo` and `flatpak` with small fakes (in `tests/mocks/`): a pretend GitHub served from files, a pretend rpm database, a `sudo dnf` that only updates that database, and a pretend list of Flatpaks. Each test runs in its own temporary home folder, so your real configuration, installed programs and the network are never touched.

Before sending a change, also run:

```bash
bash -n relup
shellcheck relup
shellcheck -x tests/run.sh tests/lib.sh tests/test_*.sh tests/mocks/*
```

GitHub runs the same checks (syntax, `shellcheck` and the tests) on every push and pull request.

The test setup in more detail: `tests/run.sh` is a plain Bash runner; `tests/lib.sh` gives each test a fresh fake home folder and has the fixture builders, assertions, `mk_zip`/`mk_tar` (via Python) and throwaway gpg keys. The fakes in `tests/mocks/`: `curl` (GitHub served from files, ETags, rate limit, offline, `$MOCK_GH/slow` for interrupts, a fake keyserver), `rpm` (`$MOCK_RPMDB`, `-qf` owners in `.owners`), `sudo` (a fake `dnf`) and `flatpak` (`$MOCK_FLATPAK`). Only these four are faked; the real `jq` and `gpg` are used. `setup_env` points `RELUP_FIND_PATH`/`RELUP_FIND_DIRS` at fake folders, and tests set `RELUP_NATIVE=rpm`.

`shellcheck relup` reports only known notes, which the edit hook (`.claude/hooks/check-relup.sh`) and CI exclude: SC2088 (3), SC2034 (4), SC2018/SC2019 (1 each), SC2174 (4) (counts as of 2026-12-12). CI runs on Ubuntu, with an older shellcheck. Add a test for each fix or new behaviour (one that fails on the old code).

## Rules for the Bash version (0.4.x, `main` only)

Requirements: bash 4.4+, `curl`, `jq`, `sha256sum`, `rpm`, `dnf`, `gpg`/`gpgv` (Fedora). The program name may change: use `TOOL_NAME` / `TOOL_VERSION`, never hard-code it. User data: `~/.config/relup/settings.conf`, `~/.config/relup/apps.d/<id>.conf`, cache `~/.cache/relup/`, state `~/.local/state/relup/{installed,verified}/<id>`, trusted keys `~/.local/share/relup/keys/<FPR>.gpg`. The Flatpak note stays in 0.4.x (no release just to remove it).

These rules describe the Bash version and bind only work on it. They are **not** rules for the Go version (0.5.0, branch `go`), which is designed from scratch; there they are reference material for the feature review, nothing more.

### Design rules (do not break these without asking)

#### Safety and structure
- **Config files are data, never code.** Read by `parse_conf` with a whitelist of keys; no `source`, no `eval`. `load_app` accepts only methods/sources listed in `INSTALL_METHODS` / `RELEASE_SOURCES`.
- **Data from GitHub is untrusted.** Check a value is digits before it reaches `(( ))`, `[[ -lt ]]` and the like (Bash runs `$(...)` hidden in an array index). Logins and `owner/repo` are checked with `LOGIN_RE`/`REPO_RE` before reaching an API path or a config. Text shown to the user from GitHub is filtered (no control characters; account names/websites keep only safe characters and lose the word "verified").
- **`set -euo pipefail`.** `main` runs only when executed, so tests can `source ./relup`.
- **Plug-in install methods.** Method `<m>` provides `installed_version_<m>`, `install_<m>`, `uninstall_<m>`, `install_command_<m>`, `uninstall_command_<m>`, `describe_target_<m>`, optionally `installed_date_<m>`, `package_name_<m>`. Today `rpm` (dnf) and `binary`. Sources: `<source>_releases`, only `github`.
- **Temporary files.** Downloads in `TMP_DIR` (removed by `cleanup`), gpg work in `GPG_HOME` (made by `gpg_init` in the main shell), everything else in `RUN_TMP` (removed by the EXIT trap). Nothing elsewhere: `q` and Ctrl-C must leave nothing behind.
- **No dependency on `gh` for verification** (relup is for regular users). `gh` is only an optional token source (`USE_GH_AUTH`). Verification uses what stock Fedora has (`gpg`/`gpgv`; no `openssl` command).

#### Questions
- **`confirm` vs `confirm_strict`.** `-y` answers `confirm` only. No input (EOF) answers "no", never exits: `ask` returns 1 with `NO_INPUT=1`; `ask_choice` says "No answer (no input); cancelled." and the command fails (only the main menu quits on Ctrl-D). Always `confirm_strict`: uninstalling, replacing a config, installing with no published checksum, trusting a key, a release no longer signed or no longer immutable, and replacing a file relup didn't install whose version is unknown (`replace_unknown_ok`, also after "Proceed with all?"; unattended runs report it as not updated). `VERIFY_CHECKSUM='skip'` is the unattended route for missing checksums. Typed numbers go through `number_answer` (decimal, at most 9 digits).
- **Every question has a way out.** In the menu (`IN_MENU=1`), `_confirm`, `ask_choice` and `ask_number` accept `b` (sets `BACK_TO_MENU`, unwinds as "no") and `q` (exit); outside the menu `ask_choice` takes `q` as cancel. `ask_line` returns 2 for a way out, 1 for no input; `trust_signing_key`/`wizard_trust_key` pass the 2 on and nothing is installed or saved. Use these helpers, never bare `ask`. Slow steps use `progress`/`progress_done` (terminal only).

#### Releases and versions
- **Choosing a release.** Up to 3 pages (300 releases); drafts skipped; pre-releases only with `PRERELEASES='yes'`; tags whose version doesn't start with a digit skipped (`MATCHING_RELEASES_JQ`); `TAG_PREFIX` separates products in shared repos; the first release with a file matching `ASSET_REGEX` wins. `build_asset_regex` allows an optional pre-release part (`PRE_FILE_RE`).
- **Versions.** `version_norm` strips a leading `v` and `+build`, and writes `~`/`_`/`.`/nothing before alpha|beta|rc|pre|preview|dev as `-` (rpm's `2.1.0~beta.1` = `2.1.0-beta.1`). `version_ge` uses `sort -V`, except a final release beats its own pre-release (`PRE_SUFFIX_RE`). `version_canon` (equality only) treats `1`/`1.0`/`1.0.0` and `1.2.3-1`/`1.2.3` as equal. Installed same or newer = up to date: **nothing is ever downgraded**. "none"/"unknown" are never versions. Not full semver; relies on GitHub's prerelease flag.

#### Verification
- **Checksums.** GitHub's per-file digest first, then a checksum file in the release (over 2 MB ignored; exact file-name line). A mismatch always blocks. Doesn't detect a compromised release.
- **Immutable releases.** `github_releases` keeps the `immutable` flag (no extra request). `verify_release` runs after `verify_download`; the verified state file records `IMMUTABLE`/`VERIFIED_BY`/`TAG` after each install. `immutability_lost` warns and asks (`confirm_strict`). GitHub's attestations are deliberately not verified (needs `gh`/crypto tools, trusts GitHub anyway).
- **OpenPGP.** `verify_gpg` returns 0 = signed by the pinned key, 4 = nothing to check, else block. `find_signature` lists candidates best first (`.asc|.sig|.gpg|.sign`, signed sidecar checksum, signed list, clearsigned list), skipping another file's sidecar and cosign `.sig`s; the first that `signature_kind` reads as OpenPGP is used; minisign etc. ignored quietly. Key trust is TOFU with a human check: issuer fingerprint from the signature, key fetched by it (keys.openpgp.org, keyserver.ubuntu.com, or an https URL the user gives), shown with advice to compare it with the project's website, trusted only via `confirm_strict`. `SIGNING_KEY` (primary fingerprint) is pinned in the config; only that key is kept, re-fetched when missing or on unknown subkey/expiry. `gpgv_check` judges each signature: one GOODSIG+VALIDSIG of the pinned key is enough; EXPKEYSIG/REVKEYSIG of it = block; other key only = block; KEYEXPIRED/KEYREVOKED ignored. With no usable signature once a key is pinned: warn and ask (`required`: refuse). gpg always runs with a temporary `--homedir` and `--no-autostart`; `~/.gnupg` is never touched. `relup remove` deletes the key file unless `key_users` finds another config using it (never prints the fingerprint).
- **`VERIFY_SIGNATURE=required`.** Once a key is pinned, only releases signed by it (unsigned is refused even if immutable); until then, immutable releases are accepted too.

#### Installing
- **rpm installs are verified afterwards.** The installed version is re-queried ("dnf did nothing" = failure); the real package name is read from the downloaded rpm and written back into the config.
- **Binary installs** copy next to the target and `mv` over it, refuse anything not ELF/AppImage/script, use `sudo` only when the folder isn't writable, and record the install in the state file. A file relup didn't install is identified by SHA-256 against GitHub digests of recent releases (`identify_by_checksum`, from `find_latest`'s `.known`). **Never run an unknown binary.**
- **Archives (`.zip`, `.tar.gz`/`.tgz`, `.tar.xz`/`.txz`).** Offered (`is_packed_program`) only when no plain Linux file is left. The archive is verified first, then `unpack_archive`. `archive_pick_entry` takes the AppImage, else the single program file (tar: executable files only; Windows zip: skip well-known documents), narrowed by arch then `BIN_NAME`; refuses wildcard/control/backslash/leading-`-`/escaping names, duplicates, links, over 4 GB (`ARCHIVE_MAX_BYTES`), and a non-AppImage beside `.so` files. Paths are dropped when unpacking. `adopt_command_name` names the command after the unpacked program (ripgrep → `rg`) on first install only, if plain, unused, not on PATH elsewhere and not a builtin; never replaces a name the user chose. Unsupported archives (`.tar.zst`, `.7z`, ...) only give `W_ARCHIVE_HINT`.

#### The add wizard
- **Almost no typing; ask only when the choice isn't clear.** One confirmation before saving: `confirm_or_change` (never answered by `-y`; `c` returns 3). Its question covers installing ("Install and track this program?", "Track this program and update it to X?", "Track this program?"; `W_WILL_INSTALL`); the install then runs with `SKIP_UPDATE_CONFIRM=1` (no "Proceed?"), while `confirm_strict` questions still ask. `wizard_change_menu` lists only what has a choice (version; command name for a binary not tracked in place; file; "Track only" / "Install it now as well" via `W_TRACK_ONLY`), `0` = back. The summary loop redoes the package-name lookup and copy detection only when kind, file or command changed.
- **Lookup by name.** A word or words without a slash go to `wizard_find_repo`: `users/<word>` (single word, silent 404) plus `search/repositories` by stars. Grouped by owner (exact account first, `FIND_PER_ACCOUNT`=10; then `FIND_PER_GROUP`=3 for up to `FIND_GROUPS`=6 owners); verified organizations first, heading says "✓ verified by GitHub" (colour never the only signal). Several API answers go to jq on stdin, not `--argjson` (argument length).
- **Product, kind, build.** `wizard_choose_product` groups by tag prefix, keeps products with an installable file among their 10 newest releases, names each from its file (release-title words, digit-free, when names clash), mentions pre-release-only products, asks only when more than one is left (rows joined with `\x1f`). Kind follows `INSTALL_TYPE` (`auto` = native format via `native_install_type`, or `rpm`/`binary`/`ask`; falls back to the other kind, noted only when set explicitly). Only builds for `target_arch` (`ARCH`) or arch-less names count; all builds listed only when none fits. `wizard_installable_release` falls back to newer pre-releases, then older releases.
- **Version.** Latest final release without asking (no final: newest pre-release and `PRERELEASES='yes'`). `c` → `wizard_change_version`: Latest / Pre-releases (newer than the newest final) / Previous versions. Picking a pre-release asks whether to keep getting them (`confirm_strict`, default no). `PRERELEASES` is always written to new configs. `install_chosen_release` checks against that release's own files (`release_json`). No pinning yet.
- **Existing copies (only when installed = `none`).** `wizard_find_existing` searches `FIND_PATH` (PATH) and `FIND_DIRS` (`~/Applications:/opt`, one level) for names that reduce to the program's (`COPY_NAME_AWK`). A single non-rpm file directly in a searched folder is offered (track in place or install relup's copy); rpm-owned files, folders, files inside another installation, `similar_rpm_packages` and `find_flatpaks` are notes only. Nothing found is run. If a found file's version can't be identified, `wizard_ask_installed_version` asks (default "I don't know"), recorded only after saving. `tracking_configs` warns when another config covers the same file.

#### Other behaviour
- **GitHub API.** ETag cache; token from `GITHUB_TOKEN` or `gh auth token` (`USE_GH_AUTH=yes`), passed to curl on stdin (`-H @-`), never on the command line. Rate limited or HTTP 401: use the last saved answer and explain.
- **`relup check`** never installs in scripts, but may record a copy it recognised by checksum. `offer_updates` only in the menu or with a terminal on stdin and stdout, via `confirm_strict`. Exit codes 0 / 10 updates / 1 error.
- **settings.conf.** Active lines are never rewritten; new files have every setting commented out; `add_missing_settings` appends missing ones commented out. Add new settings to `settings_doc` and `SETTINGS_KEYS`, with defaults equal to those at the top of the script (a test checks).

### Verified on real systems

Live-confirmed: rpm and single-file installs/updates (Brave, Ente Auth, Bitwarden, LocalSend; Caligula identified by checksum); GitHub's per-asset `digest`; the `immutable` flag, including a full `relup -y update relup` to 0.4.1 (2026-12-12); OpenPGP with KeePassXC and Brave (Syncthing's newer OpenPGP format isn't readable by Fedora's gpg 2.4, reported correctly); 0.4.0 live tests (2026-12-09); 0.4.1 live tests, all passed (2026-12-13): `add zen`, `add ente-io/ente`, rpm chosen over an AppImage and `c` → File, `c` → Version (previous and pre-release), `c` → Command name kept, a program not installed ("Install and track", no "Proceed?", "Track only").

**Not yet confirmed live:** reading the package name from a partial rpm download; `USE_GH_AUTH` with the real `gh`. Tests (fake curl/rpm/sudo/flatpak) are not a substitute.
