# relup

*Update programs installed from GitHub releases, one at a time or all at once.*

An interactive Bash tool that keeps programs you installed by hand up to date, straight from their GitHub releases.

If you download `.rpm` packages, AppImages or single executables from GitHub release pages instead of using a package repository, `relup` remembers where each one came from, tells you when a newer release exists, and updates one program or all of them in a single step. It can even keep itself up to date.

> **Status:** early development (v0.4.0). It installs **`.rpm` packages via `dnf`** (Fedora, RHEL and relatives) and **single-file programs** (AppImages, executables, scripts, also when packed in a `.zip`, `.tar.gz` or `.tar.xz` archive). Other package formats are planned, see the [roadmap](#roadmap). GitHub is the only release source.

## Features

- **Guided setup with almost no typing.** Paste a GitHub URL, type `owner/repo`, or just the program's name to look it up. `relup` works out the file pattern, the display name and the package name by itself, detects whether the program is already installed, and asks for one confirmation before saving.
- **Two kinds of programs.** System packages (`.rpm`, installed with `dnf`) and [single-file programs](#single-file-programs) (AppImages, executables, scripts, installed into a folder like `~/.local/bin`).
- **Preview before you act.** `relup update --all --dry-run` shows each file, its size, whether a checksum exists and the exact command that would run, without downloading or installing anything.
- **Gentle on GitHub's rate limit.** Answers are cached with their ETag, and you can reuse your `gh` login. See [rate limits and caching](#github-rate-limits-and-caching).
- **Update one or all.** Interactive menu or plain commands. The menu stays at the top of a cleared screen, and after each job you choose between returning to it or quitting.
- **Dates.** Shows each release's date and when each program was installed or last upgraded.
- **Checksum verification** before anything is installed (see [Checksums](#checksums)).
- **Signature checks.** For projects that sign their releases with OpenPGP (GPG), `relup` shows you the signing key once, and after you confirm its fingerprint it installs only releases signed with that key (see [Signatures](#signatures-openpgp)). It also warns when a project that publishes **immutable releases** suddenly stops (see [Immutable releases](#immutable-releases)).
- **Works with shared repositories** that publish several products (for example `desktop-v…` and `web-v…` tags in the same repo).
- **Plain-text config**: one small file per program, easy to read and edit.
- **No code in config files.** They are parsed as data and never executed.

## Requirements

- Bash 4.4 or newer
- `curl`, `jq` and `sha256sum`
- For `.rpm` programs: `rpm` and `dnf`, with `sudo` access
- For single-file programs: nothing extra; `sudo` is only used if the install folder isn't writable by you
- For signature checks: `gpg` and `gpgv` (package `gnupg2`, installed on every Fedora system)

On Fedora: `sudo dnf install curl jq` (the rest is normally already present).

## Install

```bash
git clone https://github.com/atom1cpunk/relup.git
cd relup
install -m 755 relup ~/.local/bin/relup     # make sure ~/.local/bin is in your PATH
```

## Quick start

```bash
relup
```

On first run, `relup` offers to add your first program. For example, enter:

```
https://github.com/localsend/localsend/releases
```

<p align="center">
  <img src="docs/add-program.png" alt="The first step of adding a program: relup asks for a GitHub address, owner/repo or the program's name to look it up, with b for the menu and q to quit" width="720">
</p>

If you type a name instead of an address (`jellyfin`, or several words such as `jellyfin desktop`), `relup` searches GitHub's repository names, most stars first, and also lists the repositories of the account with exactly that name, if there is one. The results are grouped by owner. Each group has a heading saying whose repositories they are: the account's name, whether it is a user or an organization, its website, and **✓ verified by GitHub** (green in a terminal) for an organization GitHub has verified. An account can't fake that mark through its own name or website: `relup` keeps only letters, digits, spaces and a few punctuation marks in them, and takes the word "verified" out. Verified organizations come first. A verified organization is GitHub's strongest sign that an account belongs to the project. It doesn't say the software is safe, and a single developer's account can't be verified at all. Pick a repository by its number, or type `owner/repo`.

Every question shows its default in brackets (press Enter to accept it), and you can type `q` at any question to cancel (in the menu: `b` to go back to the menu, `q` to quit). With no input at all (nothing on stdin, or Ctrl-D), a question counts as unanswered: the command stops and exits with an error instead of carrying on. If the repository publishes several programs, told apart by their release tags (Ente's `auth-v…`, `ensu-v…`, `ente-cli-v…`), you pick one by its name (Ente Auth, Ensu, Ente CLI), taken from its files, or from its release titles when the files are named alike. Only programs with something `relup` can install are offered, and a program that only publishes pre-releases (nightly builds such as Zen's Twilight) is mentioned rather than offered when another one has final releases; with one program left there is no question. The kind of file and the build are chosen without asking: your system's own package format (`.rpm` on Fedora and relatives, where `dnf` is available) when the release has one, otherwise the AppImage or executable (when you set `INSTALL_TYPE` to `rpm` or `binary`, the summary says when it had to take the other kind); and the build for this machine's CPU. The `INSTALL_TYPE` and `ARCH` settings change this. You only pick a file when several still fit, and see every build only when none is made for your machine.

The version is the latest final release, without a question (a project with no final releases yet gets its newest pre-release). To pick another, answer `c` (change) at the summary's question, described below: **Version** offers **1) Latest**, **Pre-releases** (alpha, beta, rc; only listed when there are some newer than the latest final release) or **Previous versions**, and each list has `0` to go back. Whatever you choose gets the same checks as any install (its own checksum, signature and immutable flag), and `relup` never installs an older version over a newer one. After a previous version, the next update offers the latest again. When you choose a pre-release, `relup` asks whether to keep getting pre-releases for updates; the answer is saved as `PRERELEASES` in the program's config, and you can change it any time with `relup edit <id>`. A project with no final releases yet gets pre-releases automatically. `relup` reads the package name from the file's header and checks whether you already have the program installed. If it isn't where `relup` would put it, `relup` also looks in your `PATH`, `~/Applications` and `/opt` for a file named like the program (`Zen.AppImage`, `zen-x86_64.AppImage`). If it finds one, it asks whether to track that file where it is or to install its own copy. A file that belongs to an rpm package, a folder in `/opt`, a file inside another installation's folder (a link such as `/usr/local/bin/zen` pointing into `/opt/zen/`), an installed package with a similar name (`brave-origin` when the release has `brave-origin-nightly`) or a Flatpak of the program is only mentioned, since installing would add a second copy. (`relup` is meant for installing programs without Flatpak; it never installs Flatpaks, it only tells you when one is already there.) Nothing it finds is run. If nothing turns up, the summary says where it looked. It then warns if another config already tracks the same file, shows a short summary and asks once before saving. If the program isn't installed yet, or an older version is, that one question covers installing too: **Install and track this program? [Y/n, c = change]** (or **Track this program and update it to 2.0.0?**), and there is no second "Proceed?". When it is already up to date, the question is **Track this program?**. The questions that are always asked still come when they apply: installing a download with no published checksum, replacing a copy `relup` didn't install whose version is unknown, and trusting a signing key. `c` lets you change, where there is a choice, the **version**, the **command name** of a single-file program (refused if it is a shell command or already a command elsewhere on your PATH; a name you choose is kept, also for a program from an archive), the **file** (any file `relup` could install from the release, of either kind and for any CPU), or **Track only, don't install now** (switched back with **Install it now as well**; `relup update <id>` installs it later), and then shows the summary again.

Once you are tracking programs, running `relup` opens the main menu:

<p align="center">
  <img src="docs/main-menu.png" alt="The relup 0.3.0 main menu: check for updates, update one or all programs, list, add, edit, uninstall, settings, quit" width="720">
</p>

Every question in the menu, including yes/no questions, also accepts `b` to drop what you are doing and go straight back to the menu, and `q` to quit `relup`. The hint is shown next to each question. After each job, `relup` waits so you can read the output, then lets you return to the menu (Enter) or quit (`q`).

While `relup` asks GitHub about your programs (checking or updating), a status line shows which program it is on, for example `Checking for updates 2/5: localsend...`. It disappears when the results appear.

## Commands

| Command | What it does |
|---|---|
| `relup` | Open the interactive menu |
| `relup add [URL\|owner/repo]` | Start tracking a program (guided) |
| `relup list` | List tracked programs, installed versions and install dates (works offline) |
| `relup check` | Compare installed vs. latest version (with release and install dates) for every program |
| `relup update <id>` | Update one program |
| `relup update --all` | Update every program that has a newer release |
| `relup update <id> --dry-run` | Show what an update would do, without downloading or installing (also works with `--all`; short form `-n`) |
| `relup edit <id>` | Edit a program's config in `$VISUAL` / `$EDITOR` |
| `relup remove <id>` | Uninstall a program and/or stop tracking it |
| `relup config` | Edit `relup`'s own settings |
| `relup --help`, `relup --version` | Help and version |

Add `-y` / `--yes` to answer yes to ordinary confirmation prompts. Uninstalling, replacing a config, installing a download that has no published checksum, trusting a signing key, and installing a release that is no longer signed or no longer immutable, and replacing a file `relup` didn't install whose version it can't tell, always ask, even with `-y`. Unattended, such a program is reported as not updated; run `relup update <id>` once in a terminal. For a program you trust that publishes no checksum, set `VERIFY_CHECKSUM='skip'` in its config to update it unattended.

When there is no input to answer a question (for example `relup -y update --all` run from cron), the answer counts as **no**. `relup` skips that program, carries on with the others, and exits with an error status so the skipped program doesn't go unnoticed.

### Listing tracked programs

`relup list` (or option 4 in the menu) shows every program you track, where it comes from, the installed version and date, and what was verified when `relup` last installed it (`signature`: signed by the key you trust; `immutable`: an immutable release whose checksum matched; `checksum`; `none`; or `-` when nothing is recorded yet). It works offline. Options 6 and 7 show the same list and then ask which program to edit or uninstall:

<p align="center">
  <img src="docs/list-installed.png" alt="The list of tracked programs with id, name, GitHub repository, installed version and install date, followed by the question which program to pick" width="720">
</p>

### Checking for updates

`relup check` (or option 1 in the menu) compares what you have installed with the latest release of every tracked program:

<p align="center">
  <img src="docs/check-for-updates.png" alt="relup check output: a table of tracked programs with installed version, latest version, release date, install date and status, all up to date" width="720">
</p>

- **RELEASED** is the date the latest release was published on GitHub.
- **INSTALLED ON** is when the package was installed or last upgraded.
- Build suffixes are ignored when comparing, so `1.19.0+65` installed counts as up to date against a `1.19.0` release (as with `localsend` above). Versions written differently also count as the same: `1.0` and `1.0.0`, or a `1.2.3-1` release and an installed `1.2.3`.

When updates are found, `relup` offers to install them straight away: `Update localsend to 1.20.0 now?`, or `Update all 2 (…) now?` for several. It only asks in the menu or when you run `relup check` yourself in a terminal, and `-y` never answers it, so `relup check` in a script or cron job never installs anything.

`relup check` ends with an exit code that scripts can use: **0** everything is up to date, **10** updates are available, **1** at least one program could not be checked.

### Previewing an update

`relup update --all --dry-run` (or `relup update <id> --dry-run`, short form `-n`) shows what would happen and changes nothing:

```
Relup: 0.2.1 -> 0.3.0  (released 2026-11-27)
  File:      relup (48 KB)
  From:      https://github.com/atom1cpunk/relup/releases/download/v0.3.0/relup
  Checksum:  sha256 digest published by GitHub
  Signature: none published
  Release:   not immutable
  Would run: install -m 755 <downloaded relup> /home/you/.local/bin/relup
```

Nothing is downloaded or installed, and no prompts appear. It also tells you how a missing checksum would be handled (`none published; you would be asked before installing`), which makes it a quick way to test a new program's configuration. A dry run may still refresh the local GitHub cache.

## Single-file programs

Some projects publish one runnable file instead of a package: an AppImage, a static executable or a script. `relup` installs these by copying the file into a folder (`BIN_DIR`, by default `~/.local/bin`) and marking it executable.

- **Which files qualify.** AppImages, Linux executables and scripts: files with no extension, or one such as `.AppImage`, `.sh`, `.run` or `.bin`. The wizard hides source archives and archives it can't unpack (`.tar.zst`, `.7z`), packages for other systems, update packages such as `.mar`, checksum and signature files, and builds for other operating systems. When a release has both an `.rpm` and an AppImage, it asks which you want.
- **Programs packed in an archive (`.zip`, `.tar.gz`, `.tar.xz`).** Some projects ship their Linux build packed (Jellyfin Desktop: `…-linux-appimage-x86_64.zip`; ripgrep: `ripgrep-…-x86_64-unknown-linux-musl.tar.gz`). The wizard offers such an archive when its name says Linux and the release has no plain AppImage or executable for Linux (installer scripts such as `uv-installer.sh` don't count). When installing, `relup` first verifies the downloaded archive (checksum, signature, immutable release), then takes exactly one program out of it: the AppImage, or else the single program file (only files marked executable count, so shell completions and docs are left out; in a zip made on Windows, which has no such marks, well-known documents such as `LICENSE` and `README` are left out), or the one for your architecture, or the one named like the command, if there are several. It refuses links, names that could reach outside the archive's folder, a name that appears twice, anything over 4 GB, and a program that comes with its own libraries (a whole folder, like Zen Browser's `.tar.xz`), since it wouldn't run on its own. It stops and lists the files if it can't tell which one to install. On the first install the command is named after the program inside (ripgrep's is `rg`, so it goes to `~/.local/bin/rg`) unless a file with that name is already there, or the name is already a command elsewhere on your PATH or a shell command (a program called `sudo` or `ls` keeps the release's own name, so it can't take over that command), and the config is updated to match. Unpacking uses `unzip`, `tar` and `xz`, which come with Fedora.
- **Safe replacement.** The new file is installed next to the old one and then renamed over it, so a program that is running can be replaced. A file that isn't an ELF binary, AppImage or script (for example an archive with an unlucky name) is refused before anything is touched.
- **Remembering the version.** There is no package database for single files, so `relup` records what it installed in `~/.local/state/relup/installed/<id>`. If a file is already at the destination but `relup` didn't put it there (for example a program you downloaded by hand before tracking it), `relup` compares its SHA-256 with the checksums GitHub publishes for that file in recent releases. If one matches, `relup` knows the version, remembers it, and treats the program as installed. The file is only read, never run. If nothing matches (a self-built copy, a release without published checksums, or a program that came in an archive, where GitHub's checksum is of the archive), the add wizard lists the release tags and asks which one you installed. The default is "I don't know": the version then shows as `unknown`, and `relup` asks before replacing it with the latest release. That question is always asked, even with `-y` or after "Proceed with all?" (the file may be newer than any release); once you have said yes, the file is `relup`'s own and updates run as usual. A copy recognised by its checksum in the add wizard is remembered as soon as the program is saved. If you name a version, `relup` trusts your answer and only offers an update when a newer release comes out. `sudo` is only used when the install folder isn't writable by you.
- **Make sure the folder is in your `PATH`.** `relup` warns when it isn't.

A single-file program's config looks like this:

```ini
NAME='LocalSend'
SOURCE='github'
REPO='localsend/localsend'
TAG_PREFIX='v'
ASSET_REGEX='^LocalSend-[0-9][0-9.]*-linux-x86-64\.AppImage$'
INSTALL='binary'
BIN_NAME='localsend'
VERIFY_CHECKSUM='auto'
```

### Keeping relup itself up to date

`relup` is a single script, so it can track its own releases:

```bash
relup add atom1cpunk/relup
```

It reads its own version from the installed script, so it knows where it stands from the start. After it updates itself, restart it to run the new version.

## Configuration

Files live in `~/.config/relup/` (or `$XDG_CONFIG_HOME/relup/`):

```
~/.config/relup/
├── settings.conf        relup's own settings
└── apps.d/
    ├── localsend.conf
    └── ente-auth.conf   one file per tracked program
```

More folders hold data that `relup` can recreate: `~/.cache/relup/` (saved GitHub answers), `~/.local/state/relup/installed/` (what was installed, for single-file programs) and `~/.local/state/relup/verified/` (what was verified at each program's last install). The signing keys you chose to trust are kept in `~/.local/share/relup/keys/` (honours `XDG_DATA_HOME`); if that folder is lost, `relup` fetches each key again by the fingerprint in the program's config. `relup remove` deletes a program's key along with its config, unless another tracked program uses the same key. Both honour `XDG_CACHE_HOME` and `XDG_STATE_HOME`.

### Program config

`relup add` writes these for you, but you can edit them by hand (`relup edit <id>`):

```ini
NAME='Ente Auth'
SOURCE='github'
REPO='ente-io/ente'
TAG_PREFIX='auth-v'
ASSET_REGEX='(x86_64|amd64).*\.rpm$'
INSTALL='rpm'
PKG='enteauth'
VERIFY_CHECKSUM='auto'
VERIFY_SIGNATURE='auto'
```

| Key | Meaning |
|---|---|
| `NAME` | Display name used in tables and messages. Filled in automatically; change it freely. |
| `SOURCE` | Where releases come from (`github` only, for now) |
| `REPO` | GitHub `owner/repo` |
| `TAG_PREFIX` | Only releases whose tag starts with this are considered. Separates products in shared repos (`auth-v`, `desktop-v`). May be empty. |
| `ASSET_REGEX` | Regular expression the release file name must match |
| `INSTALL` | How the file is installed: `rpm` (system package, via `dnf`) or `binary` (a single file copied into a folder) |
| `PKG` | Package name as known to `rpm` (check with `rpm -q <name>`). It can differ from the release file's name (e.g. `LocalSend-….rpm` contains the package `localsend_app`); `relup` reads the real name from the downloaded file and corrects the config automatically, telling you when it does. |
| `BIN_NAME` | `binary` only. Name of the installed command (default: the program's id) |
| `DEST_DIR` | `binary` only, optional. Absolute path of the folder to install into, instead of `BIN_DIR` from the settings |
| `VERIFY_CHECKSUM` | `auto`, `required` or `skip` (see [Checksums](#checksums)) |
| `VERIFY_SIGNATURE` | `auto`, `required` or `skip` (see [Signatures](#signatures-openpgp)). Configs from older versions don't have it and use `auto`. |
| `PRERELEASES` | `no` (default): updates bring final releases only. `yes`: updates bring the newest release, pre-release or final. Configs without it use `no`. Patterns written by `relup` before 0.4.0 may not match pre-release file names; add the program again, or edit `ASSET_REGEX`. |
| `SIGNING_KEY` | Fingerprint of the OpenPGP key this program's releases must be signed with. Written by `relup` when you trust a key; remove it to be asked about a new key. |

`PKG` applies to `rpm` programs only. A `binary` program has `BIN_NAME` instead; see [single-file programs](#single-file-programs) for an example.

Rules: one `KEY='value'` per line, `#` comments on their own line, no inline comments.

### Settings

`relup config` opens `~/.config/relup/settings.conf`. In a new file every setting is commented out (`#CACHE=yes`) and uses the built-in default shown after the `=`. To change a setting, remove the `#` and edit the value. A setting you have set this way is never changed by `relup`, while commented-out settings follow the built-in default even if a later version changes it.

When a new version of `relup` adds settings that your file doesn't have yet, they are added at the end, commented out and with their explanation, and `relup` tells you once. Nothing you set is changed.

| Key | Meaning | Default |
|---|---|---|
| `DOWNLOAD_DIR` | Where downloads are staged before installing. A temporary subfolder is created and removed afterwards. | `/tmp` |
| `CLEAR_SCREEN` | `yes` or `no`. Clear the screen before each menu and job. Set to `no` to keep earlier output on screen. | `yes` |
| `BIN_DIR` | Folder where single-file programs are installed | `~/.local/bin` |
| `CACHE` | `yes` or `no`. Keep GitHub's answers between runs (see [caching](#github-rate-limits-and-caching)) | `yes` |
| `USE_GH_AUTH` | `yes` or `no`. Reuse your GitHub CLI login (`gh auth login`) for API requests | `no` |
| `INSTALL_TYPE` | What the add wizard installs when a release has both a package and a single-file program: `auto` (your system's own package format: `.rpm` where `dnf` is available, otherwise the single file), `rpm`, `binary`, or `ask`. When the preferred kind isn't in a release, the other is used; with `rpm` or `binary` the summary says so | `auto` |
| `ARCH` | Which build the add wizard takes: `auto` (this machine's) or a name such as `x86_64` or `aarch64`. Other builds are listed only when none fits | `auto` |

## How a release is chosen

For each program, `relup` reads the repository's recent releases, up to 300 (skipping drafts, and pre-releases unless `PRERELEASES='yes'`), keeps those whose tag starts with `TAG_PREFIX`, and takes the newest one that has a file matching `ASSET_REGEX`. The version is the tag with the prefix (and a leading `v`) removed, and it is compared with the version `rpm` reports for `PKG`. Build metadata after a `+` (for example `1.19.0+65`) is ignored in the comparison, and an installed version that is the same or newer than the latest release counts as up to date, so nothing is ever "updated" backwards.

Versions are compared number by number, the way `sort -V` does, with one addition: a final release is newer than its own pre-releases (`2.1.0` is newer than `2.1.0-beta.1`, `2.1.0-rc1` or rpm's `2.1.0~alpha`), so you are never left on a beta. This is not full semantic versioning, and `relup` relies on GitHub's own pre-release flag to tell pre-releases apart. If a project tags release candidates without flagging them, or uses an unusual scheme, check how it compares before trusting `relup update --all` with it. After each install, `relup` re-checks the installed version, so a package manager that quietly does nothing is reported as a failure.

## Checksums

Before installing, `relup` tries to verify the download, in this order:

1. The SHA-256 digest GitHub lists for the file in the release.
2. A checksum file attached to the same release (`<file>.sha256`, `SHA256SUMS`, `checksums.txt` and similar). The line for exactly that file name is used, so `tool` and `tool.tar.gz` in the same list are never confused.

If the checksum does not match, the file is **not** installed. If the release publishes no checksum, `relup` warns and asks before installing (`VERIFY_CHECKSUM='auto'`, and `-y` does not answer for you), refuses (`required`), or skips the check (`skip`). Checksum files larger than 2 MB are ignored.

Note that the checksum comes from the same release as the download. It catches corrupted or swapped files, but it cannot detect a release that was compromised at the source. That is what [signatures](#signatures-openpgp) are for.

## Signatures (OpenPGP)

Some projects sign their releases with an OpenPGP (GPG) key they keep off GitHub, for example KeePassXC, Mullvad and Cryptomator. A signature protects you even if the project's GitHub account is taken over: whoever takes it over can publish a release, but can't sign it.

The hard part is knowing which key is the right one, so `relup` asks you once:

```
KeePassXC's releases are signed with this OpenPGP key:
  KeePassXC Release <release@keepassxc.org>
  BF5A 669F 2272 CF43 24C1  FDA8 CFB4 C216 6397 D0D2
  Compare this fingerprint with the one on the project's own website (not on GitHub).
  If you trust it, relup will only install releases signed with this key from now on.
Trust this key for KeePassXC? [y/N]
```

This happens in the add wizard, or at the first install of a program you already track. `relup` reads the key's fingerprint from the signature and fetches the key from the public keyservers (keys.openpgp.org, then keyserver.ubuntu.com). If the key isn't there, it asks for the address of the key on the project's website, and uses it only if it is the key that made the signature. `-y` never answers this question.

Once you trust a key, its fingerprint is saved in the program's config (`SIGNING_KEY`), and every install checks the signature with `gpgv` against that key only:

- signed by that key: installed (`Signature OK`);
- signed by that key and also by another one (common while a project changes keys): installed; one good signature by the trusted key is enough;
- a bad signature, a signature by any other key only, or the trusted key has expired or was revoked: **not installed**. An old subkey of the trusted key that has expired doesn't matter as long as the signature was made with a valid one. If the project really changed its key (it will say so on its website), remove `SIGNING_KEY` from the config with `relup edit <id>` and `relup` asks about the new key;
- no signature at all any more: `relup` warns and asks before installing, even with `-y`. If you go ahead and the earlier releases were immutable but this one isn't, you are asked about that too.

`relup` understands a signature of the file itself (`<file>.asc`, `<file>.sig`), a signature of a checksum file (`<file>.sha256.asc`, `SHA256SUMS.asc`/`.sig`), and a checksum list with the signature inside it ("clearsigned"). With a signed checksum file, the file's checksum must be in that list and match. A `.sig` file that isn't OpenPGP (minisign, which Tauri apps use, or cosign/sigstore) is ignored quietly, and `relup` goes on to the next signature it finds, if any; a signed checksum file that belongs to another file of the release (the `aarch64` build's, when you install the `x86_64` one) is skipped.

Your own `gpg` keyring is never read or changed: `relup` works in a temporary folder of its own and keeps the keys you trust in `~/.local/share/relup/keys/`. If you decline a key, the program is installed with the checksum check only, and `relup` asks again next time; set `VERIFY_SIGNATURE='skip'` to stop that.

## Immutable releases

Some projects turn on GitHub's **immutable releases**. The files of such a release can't be changed or replaced after it is published, not even by the project's owner. Because `relup` checks every download against the checksum GitHub lists for that exact file, a matching checksum on an immutable release means you got exactly what was published. No extra tools are needed, and since the flag comes with the release list `relup` already downloads, it costs no extra API requests.

The add wizard, `relup update --dry-run` and `relup list` show whether a program's releases are immutable.

If a program's earlier releases were immutable and the new one is not, `relup` warns and asks before installing, even with `-y`. The project may have changed how it publishes, or someone else may have published the release. Once you accept, you aren't asked again until the project publishes immutable releases again.

`VERIFY_SIGNATURE` in a program's config sets the policy for signatures and immutable releases together: `auto` (as described), `required` (install only releases signed by the trusted key, and never ask; until you have trusted a key for the program, immutable releases are accepted too. Once a key is trusted, an unsigned release is refused even if it is immutable: a release published from a taken-over account can be immutable as well), or `skip` (check neither).

This does not help if the project's GitHub account itself is taken over and a new release is published; a [signature](#signatures-openpgp) would. (GitHub also signs an *attestation* for immutable releases. Checking that signature needs the `gh` command-line tool or crypto tools most systems don't have, and it relies on GitHub just the same, so `relup` doesn't use it.)

## GitHub rate limits and caching

Without authentication, GitHub allows 60 API requests per hour, and each program costs at least one request per check. `relup` saves every answer together with its ETag in `~/.cache/relup/`, and next time only asks GitHub whether anything has changed. Per GitHub's documentation, an unchanged (`304`) answer **doesn't count against your rate limit when the request is authenticated**. Without a token it still counts, although it is faster. So if you track more than a handful of programs, authenticate in one of two ways:

1. Set a personal access token (no special scopes are needed for public repositories):

   ```bash
   export GITHUB_TOKEN=ghp_your_token_here
   ```

2. If you use the GitHub CLI, set `USE_GH_AUTH=yes` in `settings.conf` to reuse its login (`gh auth login`), so there is no token to manage. The token is only ever sent to `api.github.com`, and is handed to `curl` on its standard input, so it never appears in the process list. `GITHUB_TOKEN` wins if both are set.

If you do run out of requests, `relup` falls back to the last saved answer and tells you so, instead of failing. Set `CACHE=no` to turn the cache off; it is always safe to delete `~/.cache/relup/`. Never commit a token to a repository.

If a token has expired or been revoked, GitHub answers "401" and `relup` says so (renew `GITHUB_TOKEN`, or run `gh auth login` when using `USE_GH_AUTH=yes`), and uses the last saved answer where it has one.

## Tests

```bash
tests/run.sh               # run every test
tests/run.sh checksum      # only tests whose name contains "checksum"
tests/run.sh -v            # also show the output of passing tests
```

The tests need only `bash`, `jq` and coreutils. They use the real `jq` but replace `curl`, `rpm` and `sudo` with small fakes (in `tests/mocks/`): a pretend GitHub served from files, a pretend rpm database, and a `sudo dnf` that only updates that database. Each test runs in its own temporary home folder, so your real configuration, installed programs and the network are never touched. GitHub runs the same checks (syntax, `shellcheck` and the tests) on every push and pull request.

## Roadmap

Planned:
- More signature formats: minisign and similar
- A tidier main menu with a short status line (programs tracked, last check)
- A first-run settings wizard, and restoring the default settings
- More install types (`.deb`)
- Logging
- Pin / skip a version, and keep the previous version for rollback
- Checking several programs in parallel

**GitHub is the only release source.** Other sources, such as GitLab, are not planned until `relup`'s features and design have settled.

## Security notes

`relup` runs `sudo dnf install`, `upgrade` and `remove` on `.rpm` files, and copies single-file programs into a folder (using `sudo` only if that folder isn't writable), in both cases from the repositories you configure. Only track projects you trust. With `USE_GH_AUTH=yes`, `relup` borrows your `gh` login for read-only GitHub API requests.

## License

Copyright (C) 2026 Dmitry Goldshmidt

This program is free software: you can redistribute it and/or modify it under the terms of the GNU General Public License as published by the Free Software Foundation, either version 3 of the License, or (at your option) any later version. See [LICENSE](LICENSE) or <https://www.gnu.org/licenses/>.
