# relup

*Installs the newest versions of programs straight from their GitHub releases.*

You choose a program; relup gets its newest release from the project on GitHub, checks the download, and installs it, without waiting for your distribution's package manager or software store. After that, one command updates everything you installed this way.

> **Status:** 0.5.0 is a new program, written in Go, and this is its third alpha. It works on **Fedora, Debian, Ubuntu, Linux Mint (and LMDE) and Arch**, in their current releases, on x86_64. Expect rough edges. The stable version is [0.4.1](https://github.com/atom1cpunk/relup/tree/v0.4.1), the older Bash program, which gets security fixes only.

## What it does

- **Adds a program by name or link.** Search GitHub by name and pick from the list, or give a link or `owner/repo`. relup picks the file for your system and asks only when the choice is unclear.
- **Installs packages and single files.** Packages go through your system's own tool (`dnf`, `apt-get` or `pacman`), which shows what it will change. Programs, AppImages and archives go into your home folder, without root.
- **Updates one program or all of them**, in one command.
- **Leaves you in control.** Pin a version, go back to an older one, skip one, or only be told about new ones.
- **Watches other projects.** Keep a list of projects you only want news of, such as apps for your phone.
- **Keeps its hands off your settings.** relup only replaces or deletes the program itself and the menu entry and icon it added.
- **Stays out of your distribution's way.** What your distribution installed stays as it is, and a project's package always goes through the system's package tool.

relup is not a package manager: it resolves no dependencies (`dnf`, `apt-get` and `pacman` do that for packages; the one exception is what an AppImage needs to start), and GitHub is its only source.

## Install the alpha

relup is one file and needs nothing else, except `xz` to unpack `.tar.xz` archives. Download `relup-0.5.0-alpha.3-linux-amd64` from the [releases page](https://github.com/atom1cpunk/relup/releases), then:

```bash
sha256sum relup-0.5.0-alpha.3-linux-amd64    # compare with the digest on the releases page
mkdir -p ~/.local/bin
install -m 755 relup-0.5.0-alpha.3-linux-amd64 ~/.local/bin/relup-next
relup-next --version
```

The name `relup-next` keeps it apart from 0.4.x, so you can have both. They don't share their lists of programs, and the alpha imports nothing from 0.4.x. This documentation, and relup's own messages, write `relup`: type `relup-next` instead.

If you have an earlier alpha, `relup-next self-update` installs the newest one.

## Quick start

```bash
relup add localsend                                 # search GitHub, and pick from the list
relup add https://github.com/localsend/localsend    # or a link, or localsend/localsend
relup check                                         # what's new?
relup update                                        # update everything
relup remove localsend
```

Once it knows which program you mean, `add` downloads and installs it straight away. If you already have it, relup says so: see [Programs you already have](docs/adding-programs.md#programs-you-already-have).

## Commands

| Command | What it does |
|---|---|
| `relup add <name \| link \| owner/repo>` | Add a program and install it |
| `relup list` | Show your programs and their versions, without asking GitHub |
| `relup check` | Ask GitHub what's new; changes nothing |
| `relup update [program…]` | Update the named programs, or all of them |
| `relup remove <program>` | Uninstall a program, or only stop tracking it |
| `relup pin <program> [version]` | Hold a program at its version, or install another version and hold that |
| `relup unpin <program>` | Release a pinned program |
| `relup skip <program> <version>` | Pass over one version |
| `relup change <program>` | Change its settings: name, command, pre-releases, or only report new versions |
| `relup watch [name \| link \| owner/repo]` | News of the projects you only watch; with a name, watch that one too |
| `relup unwatch <name>` | Stop watching a project |
| `relup info [program]` | Everything about a program; without one, about this system |
| `relup log [program]` | What relup did lately, or everything it did with one program |
| `relup token set`, `relup token remove` | Set or remove a GitHub token |
| `relup self-update` | Update relup itself |

Every command takes `--yes`, `--quiet`, `--no-color`, `--debug`, `--help` and `--version`. [Using relup](docs/using-relup.md) explains the commands, scripts and exit codes.

## What it checks

**The file relup installs is the file GitHub lists for the program you chose.** Downloads use HTTPS only, and each file's SHA-256 must equal the digest GitHub lists for it. If it differs, nothing is installed.

relup doesn't judge whether a project can be trusted: whoever controls a project's GitHub account can publish a bad release, and relup would install it. Only add projects you trust. [Verification](docs/verification.md) has the details.

## Not there yet

A full-screen interface is planned for 0.5.0.

## More documentation

- [Using relup](docs/using-relup.md): every command, the log, scripts, exit codes
- [Adding programs](docs/adding-programs.md): how relup chooses the file and the name, and programs you already have
- [Packages, single files and archives](docs/single-file-programs.md): what is installed where, menu entries, and AppImages that don't start
- [Verification](docs/verification.md): what is checked, and what isn't
- [Configuration](docs/configuration.md): relup's files, the GitHub token

## License

Copyright (C) 2026 Dmitry Goldshmidt

This program is free software: you can redistribute it and/or modify it under the terms of the GNU General Public License as published by the Free Software Foundation, either version 3 of the License, or (at your option) any later version. See [LICENSE](LICENSE) or <https://www.gnu.org/licenses/>.
