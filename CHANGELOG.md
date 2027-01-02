# Changelog

All notable changes to `relup` are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/). While the version is below 1.0, a minor version (0.x.0) can change behaviour.

## [Unreleased]

### Changed
- **When a project renames its file**, `check` shows the new version, and `update` asks whether the new file is the one you use. Before, relup stayed on the old version, and `check` said so only after three releases.
- `list` and `check` call the newest version `LATEST` in their column titles.

### Fixed
- A processor written straight after the system in a file's name (`LinuxARM64`) is read, so an ARM file is no longer offered on x86_64.

## [0.5.0-alpha.3] - 2027-01-01

Search by name, a watch list, and four more families of systems. Once this version has changed your list of programs, earlier alphas can still show it, but not change it.

### Added
- **Debian, Ubuntu, Linux Mint, LMDE and Arch**, in their current releases, on x86_64. `.deb` packages go through `apt-get` and Arch packages through `pacman`, each with its own list of changes. Everything relup does on Fedora works there too.
- **Search by name.** `relup add keepassxc` shows what GitHub finds, programs with a file for your system first, and you pick.
- **The watch list.** `relup watch` shows the new releases of projects you only want news of; `relup watch <name>` adds one and `relup unwatch <name>` takes it off. A project with no file for your system goes there by itself when you `add` it.
- **A link to one release** means that program and that version. If it isn't the newest, relup asks, installs it and pins it.
- **Compressed programs**, `.gz` and `.bz2`, such as restic's.

### Changed
- **A project's own single file that would hide its package** is replaced by the package, after a question.

## [0.5.0-alpha.2] - 2026-12-31

Repairs after the first alpha, and less that can go wrong. Fedora on x86_64 only for now. Once this version has changed your list of programs, `0.5.0-alpha.1` can still show it, but not change it.

### Added
- **Programs that update themselves are left alone.** `update` says so once and only reports their new versions from then on. `change` turns installing on again.
- **Your own link or file at a program's command** is replaced only after a question, which `--yes` doesn't answer. A program skipped for this is named at the end, with what to run.

### Changed
- **What your distribution installed stays as it is.** When a project publishes no package for your system and you have the program already, `add` installs and tracks nothing; it says how to uninstall that copy if you want GitHub's.
- **`change` only changes settings.** It no longer switches a program to another file or another program of the repository. To pick again where `add` asked which file, uninstall the program and add it again. A project's package is always taken when there is one, so switching from an `.rpm` to its AppImage is gone.
- **The name in relup and the command are separate.** Changing one leaves the other alone.
- **`add` lists the programs you already track** when a repository publishes several, so adding one again never installs another.
- `list`, `check` and `update` go by name.
- The log is shorter, and says what was installed already.
- When a release has the same build as `.tar.gz` and `.zip`, relup takes the `.tar.gz` without asking.
- "no digest" is shown with `--quiet` and by `self-update` too.
- `add` exits with `1` when the repository doesn't exist, also without a terminal.

### Fixed
- Giving a program the name it already has made relup forget what it had installed.
- After relup's settings were reset, a new program could be given another program's record.
- When the package database couldn't be read, `remove` could forget a package that was still installed.
- Ctrl-C just before `dnf` started to uninstall a package didn't always stop it.
- A program picked from an archive with several wasn't always remembered.
- A program whose folder was deleted counted as installed.
- A file written by a newer relup could be taken for a damaged one.

## [0.5.0-alpha.1] - 2026-12-26

The first pre-release of a new relup, written from scratch in Go. It isn't an update of 0.4.x: install it beside it, as `relup-next`. It imports nothing from 0.4.x. Fedora on x86_64 only for now.

### Added
- **One program with nothing to install around it.** `curl`, `jq` and Bash are no longer needed; `xz` is, for `.tar.xz` archives.
- **Programs that need their folder**, such as Zen from its `.tar.xz`, and menu entries with icons for AppImages and archives.
- **`pin`, `unpin` and `skip`**: hold a program at a version, older or newer, or pass over one version.
- **`change`**: switch a program to another file (from an `.rpm` to an AppImage and back), another program of the same repository, pre-releases, another name, or to only being told about new versions.
- **`info`**: everything about a program, with every file relup manages for it, or about this system.
- **`log`**: what relup did lately, or everything it did with one program, even a removed one. `--debug` logs more.
- **AppImages that need `fuse-libs`**: relup offers to install it before it installs the AppImage.
- **`token`**: save a GitHub token, readable only by you.
- **`self-update`**: relup updates itself, and only when the new version starts.
- **More archives:** `.tar`, `.tar.bz2` and `.tar.zst`.
- **Output for scripts:** one tab-separated line per program when piped.

### Changed
- **`add` installs without asking first.** For packages, `dnf` still asks. If the program is already installed, relup tracks that copy.
- **Several packages are updated together**, with one list and one question from `dnf`, which now has the terminal.
- **Repositories are followed by their GitHub ID**, so a rename is followed and someone who takes over an old name isn't.
- **A download must match the SHA-256 digest GitHub lists**, and nothing overrides that. Without a digest, relup says so and goes on.
- **relup never touches a program's settings or data**, not even when uninstalling.
- **`update` without names updates everything**; `--all` is gone.
- **Exit codes:** `check` exits with `4` when there are updates (it was `10`); `3` means that something needs a person.
- **Settings are one file**, `config.json`; there are no global settings.

### Removed
- Signatures, signing keys, checksum files and the checks on immutable releases.
- The dry run, `edit` and `config`.

### Not there yet
- The menu, and adding a program by its name. Both are planned for 0.5.0.

## [0.4.1] - 2026-12-12

### Changed
- **The add wizard asks fewer questions.** It no longer asks which kind of file you want: it takes your system's own package format (`.rpm` on Fedora and relatives, where `dnf` is available) when the release has one, otherwise the AppImage or executable. With `INSTALL_TYPE` set to `rpm` or `binary`, the summary says when the release had only the other kind. It no longer asks which architecture: it takes the build for this machine, and lists every build only when none is made for it. Two new settings change this: `INSTALL_TYPE` (`auto`, `rpm`, `binary` or `ask`, the old question) and `ARCH` (`auto` or a name such as `aarch64`). An older `settings.conf` gets both, commented out.
- **Repositories with several programs are shown by name.** The question lists each program by its name (Ente Auth, Ensu), taken from its files or, when those are named alike, from its release titles, instead of the start of its release tags (`auth-v`, `(no prefix)`). Programs with nothing `relup` can install (Android-only builds) are left out, a program under an older tag (`cli-v` and `ente-cli-v`) counts once, and one that only publishes pre-releases is mentioned instead of offered when another has final releases: adding Zen Browser no longer asks about Twilight builds.
- **One question before saving, with `c = change`.** The add wizard takes the latest final release without asking (the version menu came before the summary). `c` changes the version (latest, a pre-release or a previous version, as before), the command name of a single-file program (not a shell command or a command elsewhere on your PATH), or the file (any file `relup` could install from the release, of either kind and for any CPU), then shows the summary again. A command name you choose is kept on the first install of a program from an archive, which otherwise takes the name of the program inside.
- **Installing is part of that question.** For a program that isn't installed, the question is "Install and track this program?"; for an older installed version, "Track this program and update it to 2.0.0?". The "Proceed?" that used to follow it is gone. `c` also offers "Track only, don't install now" (and back). The questions that are always asked (no published checksum, replacing a copy relup didn't install whose version is unknown, trusting a signing key) still come.

### Fixed
- `relup remove` left the program's trusted signing key in `~/.local/share/relup/keys/`. It now deletes it with the config (both choices) and says "Removed the signing key", unless another tracked program uses the same key, which keeps it. The key was never trusted without the config, so this only tidies up.

## [0.4.0] - 2026-12-09

### Added
- **OpenPGP (GPG) signatures.** When a release is signed, relup shows the signing key (name and fingerprint, fetched from keys.openpgp.org or keyserver.ubuntu.com, or from an address you give) and asks once whether to trust it; `-y` never answers this. The fingerprint is then pinned in the program's config (`SIGNING_KEY`), and every install is checked with `gpgv` against that key only. A bad signature, a signature only by other keys, or an expired or revoked trusted key blocks the install (a file signed by the trusted key and another one is accepted, and an expired spare subkey of the trusted key doesn't matter); a release with no signature any more asks first. Signatures of the file, of a checksum file, and clearsigned checksum lists are understood; `.sig` files in other formats (minisign, cosign) are ignored quietly, and another file's signed checksum file is skipped. Your own gpg keyring is never used; trusted keys are kept in `~/.local/share/relup/keys/`. Needs only `gpg`/`gpgv`, which every Fedora has.
- **Immutable releases.** relup notices GitHub's immutable releases, whose files can't be changed after publishing. With the checksum check, that means the installed file is exactly what was published. No extra tools or API requests are needed.
- **A warning when a project stops publishing immutable releases.** If earlier releases were immutable and the new one isn't, relup warns and asks before installing; `-y` never answers this. Once accepted, it isn't asked again until immutable releases return.
- **`VERIFY_SIGNATURE`** per program: `auto` (default; also used for configs without the key), `required` (install only releases signed by the trusted key; until a key is trusted, immutable releases too) or `skip`. New configs written by the add wizard include it.
- The add wizard and `update --dry-run` show "Signature" and "Release" lines, and `relup list` has a VERIFIED column (what was checked at relup's last install of each program, recorded in `~/.local/state/relup/verified/`).
- **Choose which version to install.** The add wizard asks: 1) Latest (the default), Pre-releases (alpha, beta, rc; only listed when there are some newer than the latest final release) or Previous versions. Each list has `0` to go back. The chosen release is checked against its own checksum, signature and immutable flag, and relup never installs an older version over a newer one. After a previous version, the next update offers the latest again. If the newest final release has nothing relup can install (Jellyfin Desktop: only `.deb`, `.dmg` and `.exe`, with the Linux build in its pre-releases), the wizard takes the program's files from a newer pre-release or an older release instead. When the only Linux build is packed in a kind of archive relup can't unpack (`.tar.zst`, `.7z`), it says so.
- **Pre-releases.** New per-program setting `PRERELEASES` (`no` by default, also for configs without it): `yes` makes updates bring the newest release, pre-release or final. When you choose a pre-release in the wizard, relup asks whether to keep getting them, and you can change it later with `relup edit`. File patterns made by the wizard now also match pre-release file names (`tool-2.1.0-beta.1.AppImage`).
- **Finding a copy that is already installed.** When the program isn't where relup would put it, the add wizard looks in your `PATH`, `~/Applications` and `/opt` for a file named like it. It offers to track that file where it is (recognising its version by checksum when it can) or to install relup's own copy. Files that belong to an rpm package, folders in `/opt`, files inside another installation's folder (a link into `/opt/zen/`), installed packages with a similar name (`brave-origin` vs `brave-origin-nightly`) and Flatpak apps are mentioned as notes, since installing would add a second copy. When nothing is found, the summary says where relup looked. Nothing found is ever run.
- **Programs packed in a `.zip`, `.tar.gz` or `.tar.xz` archive** (Jellyfin Desktop ships its AppImage zipped, ripgrep its Linux build as a `.tar.gz`). The wizard offers such an archive when its name says Linux and the release has no plain AppImage or executable for Linux (installer scripts such as `uv-installer.sh` don't count). The archive is verified like any download, then exactly one program is taken out and installed as a single-file program: the AppImage, or else the one program file (only files marked executable count; in a zip made on Windows, well-known documents such as `LICENSE` are left out), choosing by your architecture and then by the command's name if there are several. Links, names reaching outside the archive's folder, a name that appears twice, entries over 4 GB and programs that come with their own libraries (a whole folder, like Zen Browser's `.tar.xz`) are refused. On the first install the command takes the name of the program inside (ripgrep installs as `rg`) unless a file with that name is already there, or the name is already a command elsewhere on your PATH or a shell command (so a program called `sudo` or `ls` can't take over that command); the config is updated. Needs `unzip` for zips; `tar` and `xz` handle the rest. All three come with Fedora.
- **Asking which version is installed.** When a single file is already where relup would install it but its checksum matches no file GitHub lists (for example an AppImage that came in a `.zip`, where GitHub's checksum is of the zip), the add wizard lists the release tags and asks which one you installed. The default, "I don't know", keeps the old behaviour (the first update replaces it). A version you name is recorded only once the program is saved.
- **Looking a program up by name.** Typing a name in the add wizard (`jellyfin`, or several words) now searches GitHub's repository names and also lists the repositories of the account with that exact name. Results are grouped by owner under headings that say whose repositories they are (user or organization, website), with verified organizations first and marked "✓ verified by GitHub" (green in a terminal). An account's own name and website can't imitate that mark: only letters, digits, spaces and a few punctuation marks are kept in them (no check marks or look-alikes, no `·` separators), and the word "verified" is taken out, also when hidden inside itself. Before, a single word was taken as an account name only, so typing `zen` listed the repositories of a private user called `zen`, without saying whose they were.
- **Repositories with several products.** Instead of picking a release to recognise the program's files, the wizard starts from the newest release and asks which product only when the tags show more than one (`auth-v…`, `photos-v…`).

### Changed
- After installing a single-file program, relup says where it went (`typst 0.15.1 installed to ~/.local/bin/typst (2026-12-07).`). Before, it only said so when a program from an archive was renamed, so installs looked different from one program to the next. For a program from an archive, the wizard's summary says the command may take the name of the program inside.

### Fixed
- `-y` (also with `update --all`) replaced a single file relup didn't install and couldn't put a version to, although it may be a newer build than any release. Replacing it is now always asked; unattended runs report the program as not updated and say to run `relup update <id>` once in a terminal.
- File patterns made by the add wizard: `-64bit` in a file name was taken for a build number, so the pattern also matched the `-32bit` file; and for a pre-release tag whose file writes the marker differently (tag `v2.0.0-beta.1`, file `tool-2.0.0-beta1-…`) the marker was kept literally, so later releases were never found.
- A question with a list of choices that got no input (`relup remove <id> < /dev/null`, an unattended `relup add`) ended relup with exit status 0 halfway through. It now cancels and the command fails.
- A number typed with a leading zero at a numbered question was read as octal: `010` picked item 8, and `08` gave a Bash error.
- Ctrl-C during a GitHub request could leave small temporary files in `/tmp`; they now go into a folder of the run that is removed on exit. The same goes for a signature or key being looked at when you quit at "Trust this key?".
- An rpm pre-release (rpm writes `2.1.0~beta.1` for the tag `2.1.0-beta.1`) never counted as up to date, and each update failed with "Nothing changed".
- The download progress bar could leave stray characters at its end (`1 MB / 1 MB B`) when its last line was shorter than an earlier one.
- A final release now counts as newer than its own pre-release (`2.1.0` > `2.1.0-beta.1`). `sort -V` ranked them the other way round, so a pre-release would have stayed "up to date" for good.
- The add wizard copied a build number after the version into the file pattern (`KeePassXC-2.8.0-1-x86_64.AppImage` became `…-1-x86_64…`), so a later release without it (or with `-2`) was never found and the program stayed "up to date" for good. That part is now optional (`(-[0-9]+)?`). Found in the first live test of signature checks. Configs made before this keep their old pattern; run the wizard again or edit `ASSET_REGEX`.

## [0.3.1] - 2026-11-30

### Added
- **Update right after a check.** When a check finds updates, relup offers to install them ("Update localsend to 1.20.0 now?" or "Update all 2 (…) now?"). It only asks in the menu or when `relup check` runs in a terminal; `-y` never answers it, so `relup check` in a script stays read-only.
- **Exit codes for `relup check`:** 0 everything up to date, 10 updates available, 1 a program could not be checked.
- **Warning about tracking a program twice.** If another config already covers the file you are adding (same repository and tag prefix, and its file pattern matches), the add wizard names it and the confirmation defaults to "no".

### Fixed
- The same version written differently by a release tag and by rpm (`1.0` and `1.0.0`, or `1.2.3-1` and `1.2.3`) was never "up to date", so such a program showed an update forever and every `update` ended with "Nothing changed".
- An expired or revoked token (HTTP 401) gave a vague "GitHub API returned HTTP 401". relup now says the token is the problem and how to renew it, and uses the last saved answer if it has one.
- Repository descriptions shown by the add wizard are stripped of terminal control characters, so a description can't change your terminal.

### Changed
- The add wizard explains that the release you pick is only used to recognise the program's files, and that relup always installs the newest release. If you pick an older release, it says which release will be installed instead. (Found in live testing: picking Zen 1.24b led, without explanation, to an offer to install 1.25b.)
- Long messages are wrapped at word boundaries, a little short of the terminal's right edge (at most 100 columns), keeping their indentation. Output to a script or a file is not wrapped.
- LocalSend replaces Brave as the example program in the help, the add wizard and the README (Brave's newest GitHub releases are nightly builds).

## [0.3.0] - 2026-11-27

### Added
- **Single-file programs.** A new `binary` install type for AppImages, executables and scripts. Files are installed into `BIN_DIR` (default `~/.local/bin`), replaced safely while running, and refused if they are not an ELF binary, AppImage or script. What was installed is recorded in `~/.local/state/relup/installed/`. `sudo` is only used when the folder isn't writable.
- **relup can track and update itself** (`relup add atom1cpunk/relup`). It reads its own installed version from the script and reminds you to restart after an update.
- **`update --dry-run` / `-n`.** Shows each file, its size, source, how it would be verified and the exact command that would run, without downloading or installing.
- **ETag cache** for GitHub API answers (`~/.cache/relup/`). Unchanged answers are fast, and free of the rate limit when authenticated. If the rate limit is exhausted, the last saved answer is used and the user is told. Old cache entries are pruned after 30 days.
- **`USE_GH_AUTH=yes`** setting: reuse the GitHub CLI login for API requests (`GITHUB_TOKEN` still takes precedence).
- **Settings** `BIN_DIR`, `CACHE` and `CLEAR_SCREEN` (turn off screen clearing).
- **New settings reach existing settings files.** When `settings.conf` lacks settings added by a newer version, they are appended commented out with their explanation, and you are told once. Values you have set are never changed.
- Program config keys `BIN_NAME` and `DEST_DIR` for single-file programs.
- **Recognising single-file programs you installed yourself.** When a file relup didn't install is already at the destination, its SHA-256 is compared with the checksums GitHub publishes for recent releases. A match gives its version, which is remembered, so a program you downloaded by hand counts as installed (and up to date, if it is the latest) instead of `unknown` with an offer to install it. A copy that matches nothing is still `unknown`, and relup now asks "Replace … with X?" instead of "Proceed?".
- When a release has both an `.rpm` and an AppImage or executable, the wizard asks which kind to track. It hides archives, packages for other systems, checksum and signature files, and other operating systems' builds.
- Automated tests (`tests/run.sh`), using the real `jq` with fake `curl`, `rpm` and `sudo`.

### Fixed
- **Security:** a file size in GitHub's answer (or in the local cache) was used in shell arithmetic without checking that it is a number, and Bash can run commands hidden in such a value. Sizes are now checked to be digits before use.
- **Security:** the GitHub token was passed to `curl` on its command line, where other users on the same computer can see it (for example with `ps`). It is now passed on `curl`'s standard input.
- A one-line checksum file for another file (for example `tool.tar.gz.sha256` next to `tool`) was used for the wrong file and caused a false checksum mismatch. Such files are now skipped and the next checksum source is tried.
- A program config whose `SOURCE` or `INSTALL` happened to name an internal function (for example `SOURCE='get'`) passed validation and made `relup check` hang. Only the real values (`github`; `rpm`, `binary`) are accepted.
- Without `-y` and with no input, `relup update` and `update --all` printed "Skipped" and exited successfully, so a cron job without `-y` silently did nothing. They now fail with a message suggesting `-y`.
- Cache entries in use were deleted every 30 days, because an unchanged (304) answer didn't refresh their age.
- A checksum list that names several similar files (for example `tool-linux-amd64` and `tool-linux-amd64.tar.gz`) could give the hash of the wrong file, so a good download was refused as a checksum mismatch. The line for exactly that file name is now used (also in BSD style and with a folder in front of the name).
- The wizard missed AppImages whose name doesn't say "linux" (e.g. `zen-x86_64.AppImage`) when another file did (e.g. `linux.mar`), and offered unknown formats such as Firefox-style `.mar` update packages as programs. AppImages now always count as Linux files, and only files with no extension or a program extension (`.AppImage`, `.sh`, `.run`, `.bin`, ...) are offered.
- The program name derived from a file like `zen-x86_64.AppImage` was "Zen X86" instead of "Zen".
- With no input to answer a question (an unattended `relup -y update --all`, e.g. from cron), `relup` exited at the first question, such as "install a download without a checksum?", skipped every remaining program and still reported success. Now no input counts as "no": that program is skipped, the rest are updated, and the run ends with an error status.

### Changed
- A new `settings.conf` has every setting commented out, so untouched settings follow the built-in defaults even if a later version changes them. Existing files keep their values; comment a line out to go back to following the default.
- The wizard no longer asks about architecture when no file name mentions one.
- Every wizard question shows "q to cancel", and an invalid answer asks again instead of ending the wizard.
- In the interactive menu, every question (choosing a program, the uninstall choices, the wizard, yes/no questions) accepts `b` to go straight back to the menu and `q` to quit, and says so. Choosing a program asks again after an invalid answer. The uninstall menu's `c) Cancel` option is replaced by these.
- Checking and updating show a live status line (`Checking for updates 2/5: brave-browser...`) instead of a blank screen while GitHub is asked about each program. It is only shown in a terminal.
- The uninstall confirmation shows the exact command that will run.
- `--help` documents the new options, folders and environment variables.

## [0.2.1] - 2026-11-25

### Fixed
- Releases are searched across up to 300 entries, so a product in a busy shared repository is no longer missed when its newest release falls past the first page.
- Checksum files larger than 2 MB are ignored and never downloaded.
- Program config files with unsafe names are skipped with a warning instead of breaking list handling.
- Config edits no longer use `sed`, and editors with arguments (for example `code -w`) work.
- The release-file pattern generated when adding a program no longer generalises part of a longer number.
- Stray command-line arguments (for example `relup check extra`) are rejected.

### Changed
- `-y` no longer answers the "no checksum published, install anyway?" question. For a program you trust that publishes no checksum, set `VERIFY_CHECKSUM='skip'` in its config to update it unattended.

## [0.2.0] - 2026-11-24

First public release.

### Added
- Guided setup from a GitHub URL, `owner/repo` or username, with the package name read from the RPM header so installed programs are detected.
- Update one program or all of them, with release and install dates.
- Checksum verification before installing (GitHub's digest, or a checksum file in the release).
- Interactive menu, `--help`, and plain-text per-program config files that are parsed as data, never executed.
- Support for `.rpm` packages installed with `dnf`.

[Unreleased]: https://github.com/atom1cpunk/relup/compare/v0.5.0-alpha.2...HEAD
[0.5.0-alpha.2]: https://github.com/atom1cpunk/relup/compare/v0.5.0-alpha.1...v0.5.0-alpha.2
[0.5.0-alpha.1]: https://github.com/atom1cpunk/relup/compare/v0.4.1...v0.5.0-alpha.1
[0.4.1]: https://github.com/atom1cpunk/relup/compare/v0.4.0...v0.4.1
[0.4.0]: https://github.com/atom1cpunk/relup/compare/v0.3.1...v0.4.0
[0.3.1]: https://github.com/atom1cpunk/relup/compare/v0.3.0...v0.3.1
[0.3.0]: https://github.com/atom1cpunk/relup/compare/v0.2.1...v0.3.0
[0.2.1]: https://github.com/atom1cpunk/relup/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/atom1cpunk/relup/releases/tag/v0.2.0
