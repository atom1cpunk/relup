# Using relup

## The menu

Running `relup` with no command opens the main menu once you track at least one program:

<p align="center">
  <img src="main-menu.png" alt="The relup main menu: check for updates, update one or all programs, list, add, edit, uninstall, settings, quit" width="720">
</p>

The menu stays at the top of a cleared screen (set `CLEAR_SCREEN=no` to keep earlier output). Every question in the menu, including yes/no questions, also accepts `b` to drop what you are doing and go straight back to the menu, and `q` to quit `relup`. The hint is shown next to each question. After each job, `relup` waits so you can read the output, then lets you return to the menu (Enter) or quit (`q`).

While `relup` asks GitHub about your programs (checking or updating), a status line shows which program it is on, for example `Checking for updates 2/5: localsend...`. It disappears when the results appear.

## Listing tracked programs

`relup list` (or option 4 in the menu) shows every program you track, where it comes from, the installed version and date, and what was verified when `relup` last installed it:

- `signature`: signed by the key you trust;
- `immutable`: an immutable release whose checksum matched;
- `checksum`;
- `none`;
- `-` when nothing is recorded yet.

It works offline. Options 6 and 7 show the same list and then ask which program to edit or uninstall:

<p align="center">
  <img src="list-installed.png" alt="The list of tracked programs with id, name, GitHub repository, installed version and install date, followed by the question which program to pick" width="720">
</p>

## Checking for updates

`relup check` (or option 1 in the menu) compares what you have installed with the latest release of every tracked program:

<p align="center">
  <img src="check-for-updates.png" alt="relup check output: a table of tracked programs with installed version, latest version, release date, install date and status, all up to date" width="720">
</p>

- **RELEASED** is the date the latest release was published on GitHub.
- **INSTALLED ON** is when the program was installed or last upgraded.
- Build suffixes are ignored when comparing, so `1.19.0+65` installed counts as up to date against a `1.19.0` release (as with `localsend` above). See [how versions are compared](verification.md#how-a-release-is-chosen).

When updates are found, `relup` offers to install them straight away: `Update localsend to 1.20.0 now?`, or `Update all 2 (…) now?` for several. It only asks in the menu or when you run `relup check` yourself in a terminal, and `-y` never answers it, so `relup check` in a script or cron job never installs anything.

`relup check` ends with an exit code that scripts can use: **0** everything is up to date, **10** updates are available, **1** at least one program could not be checked.

## Previewing an update

`relup update --all --dry-run` (or `relup update <id> --dry-run`, short form `-n`) shows what would happen and changes nothing:

```
Relup: 0.4.0 -> 0.4.1  (released 2026-12-12)
  File:      relup (170 KB)
  From:      https://github.com/atom1cpunk/relup/releases/download/v0.4.1/relup
  Checksum:  sha256 digest published by GitHub
  Signature: none published
  Release:   immutable on GitHub (its files can't be changed after publishing)
  Would run: install -m 755 <downloaded relup> /home/you/.local/bin/relup
```

Nothing is downloaded or installed, and no prompts appear. It also tells you how a missing checksum would be handled (`none published; you would be asked before installing`), which makes it a quick way to test a new program's configuration. A dry run may still refresh the local GitHub cache.

## Removing a program

`relup remove <id>` (or option 7 in the menu) asks whether to uninstall the program and delete its config, or only delete the config (the program stays installed). Either way it asks for confirmation, even with `-y`. The signing key you trusted for the program is deleted with its config, unless another tracked program uses the same key.
