# relup

*Update programs installed from GitHub releases, one at a time or all at once.*

An interactive Bash tool that keeps programs you installed by hand up to date, straight from their GitHub releases.

If you download `.rpm` packages, AppImages or single executables from GitHub release pages instead of using a package repository, `relup` remembers where each one came from, tells you when a newer release exists, and updates one program or all of them in a single step. It can even keep itself up to date.

> **Status:** early development (v0.4.1). It installs **`.rpm` packages via `dnf`** (Fedora, RHEL and relatives) and **single-file programs** (AppImages, executables, scripts, also when packed in a `.zip`, `.tar.gz` or `.tar.xz` archive). Other package formats are planned, see the [roadmap](#roadmap). GitHub is the only release source.

## Features

- **Guided setup with almost no typing.** Paste a GitHub URL, type `owner/repo`, or just the program's name. `relup` works out the rest, notices a copy you already have, and asks once before saving.
- **Two kinds of programs.** System packages (`.rpm`, installed with `dnf`) and [single-file programs](docs/single-file-programs.md) (AppImages, executables, scripts, installed into a folder like `~/.local/bin`).
- **Verified downloads.** Checksums, OpenPGP signatures and GitHub's immutable releases (see [below](#how-relup-keeps-you-safe)).
- **Update one or all.** Interactive menu or plain commands, with a dry run that shows exactly what would happen.
- **Gentle on GitHub's rate limit.** Answers are cached, and you can reuse your `gh` login.
- **Plain-text config.** One small file per program, parsed as data and never executed.

## Requirements

- Bash 4.4 or newer, `curl`, `jq` and `sha256sum`
- For `.rpm` programs: `rpm` and `dnf`, with `sudo` access
- For signature checks: `gpg` and `gpgv` (package `gnupg2`, on every Fedora system)

On Fedora: `sudo dnf install curl jq` (the rest is normally already present).

## Install

```bash
git clone https://github.com/atom1cpunk/relup.git
cd relup
install -m 755 relup ~/.local/bin/relup     # make sure ~/.local/bin is in your PATH
```

## Quick start

Run `relup`. On first run it offers to add your first program: paste a release page such as `https://github.com/localsend/localsend/releases`, type `owner/repo`, or type the program's name to search GitHub.

<p align="center">
  <img src="docs/add-program.png" alt="The first step of adding a program: relup asks for a GitHub address, owner/repo or the program's name to look it up, with b for the menu and q to quit" width="720">
</p>

`relup` picks the latest release, the right file for your system and CPU, and the package or command name. It also tells you if the program is already installed. Then it shows a summary and asks one question, such as **Install and track this program? [Y/n, c = change]**. Press `c` to pick another version, file or command name. [Adding programs](docs/adding-programs.md) explains every step.

Once you track programs, `relup` opens the main menu:

<p align="center">
  <img src="docs/main-menu.png" alt="The relup main menu: check for updates, update one or all programs, list, add, edit, uninstall, settings, quit" width="720">
</p>

Every question shows its default in brackets (Enter accepts it). `q` cancels at any question; in the menu, `b` goes back to the menu.

## Commands

| Command | What it does |
|---|---|
| `relup` | Open the interactive menu |
| `relup add [URL\|owner/repo\|name]` | Start tracking a program (guided) |
| `relup list` | List tracked programs, installed versions, install dates and what was verified (works offline) |
| `relup check` | Compare installed and latest versions for every program |
| `relup update <id>` | Update one program |
| `relup update --all` | Update every program that has a newer release |
| `relup update <id> --dry-run` | Show what an update would do, without downloading or installing (also with `--all`; short form `-n`) |
| `relup edit <id>` | Edit a program's config in `$VISUAL` / `$EDITOR` |
| `relup remove <id>` | Uninstall a program and/or stop tracking it |
| `relup config` | Edit `relup`'s own settings |
| `relup --help`, `relup --version` | Help and version |

`relup check` exits with **0** when everything is up to date, **10** when updates are available and **1** when a program could not be checked. Run in a terminal, it offers to install what it found; in a script it never installs anything. [Using relup](docs/using-relup.md) shows the menu, `list`, `check` and a dry run in detail.

### Unattended use and `-y`

`-y` / `--yes` answers yes to ordinary questions. These always ask, even with `-y`:

- uninstalling a program, or replacing its config;
- installing a download that has no published checksum;
- trusting a signing key, or installing a release that is no longer signed or no longer immutable;
- replacing a file `relup` didn't install whose version it can't tell.

With no input to answer a question (for example `relup -y update --all` from cron), the answer is **no**: that program is skipped, the others carry on, and `relup` exits with an error so the skipped program doesn't go unnoticed. Run `relup update <id>` once in a terminal to answer it. For a trusted program that publishes no checksum, set `VERIFY_CHECKSUM='skip'` in its config.

## How relup keeps you safe

- **Checksums.** Every download is checked against the SHA-256 digest GitHub lists for it, or a checksum file in the same release. A mismatch always blocks the install.
- **Signatures.** For projects that sign their releases with OpenPGP, `relup` shows you the key once. After you confirm its fingerprint, it installs only releases signed with that key.
- **Immutable releases.** `relup` tells you when a release's files can't have been changed after publishing. It warns if a project that used immutable releases stops.
- **Nothing is ever downgraded, and nothing unknown is ever run.** A file `relup` finds on disk is identified by its checksum, never by running it.

[Verification](docs/verification.md) explains each check, what it does and doesn't protect against, and how a release is chosen.

## Configuration

Each tracked program has a small file in `~/.config/relup/apps.d/`, written by `relup add`:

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

Edit it with `relup edit <id>`, and `relup`'s own settings with `relup config`. [Configuration](docs/configuration.md) lists every key and setting, where files are kept, and how to use a GitHub token.

To keep `relup` itself up to date: `relup add atom1cpunk/relup`.

## More documentation

- [Using relup](docs/using-relup.md): the menu, listing, checking, previewing and removing
- [Adding programs](docs/adding-programs.md): the add wizard, searching by name, versions and pre-releases, copies you already have
- [Single-file programs](docs/single-file-programs.md): AppImages, executables, archives
- [Verification](docs/verification.md): checksums, signatures, immutable releases, version comparison
- [Configuration](docs/configuration.md): program configs, settings, files, rate limits and tokens
- [Contributing](CONTRIBUTING.md): running the tests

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
