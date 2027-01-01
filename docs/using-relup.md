# Using relup

Back to the [README](../README.md).

A program is named as `relup list` shows it (`localsend`), or by its repository (`localsend/localsend`) when only one of your programs comes from there.

## Seeing what you have

- **`relup list`** shows each program's repository, installed version, the newest version known, and when that was last checked. It doesn't ask GitHub, so it works offline.
- **`relup check`** asks GitHub what's new for every program. It changes nothing. Offline, or at GitHub's limit, it shows the saved answers with their age.
- **`relup info <program>`** shows everything about one program: its settings, what's installed, every file relup manages for it, and whether the download matched GitHub's digest. **`relup info`** alone shows your system and where relup keeps its files.

Programs are sorted by name. A `-` means "none" or "not known".

## Updating

`relup update` updates every program that's installed; `relup update localsend gum` only those. relup downloads and checks everything first, then installs the single files, then the packages. Several packages go to the system's package tool (`dnf`, `apt-get` or `pacman`) together, so there's one list and at most one question. If one program fails, the others still go on.

If you answer no to it, those packages stay as they are, and relup says which versions you still have. To install only one of several, name it: `relup update gum`.

A named program that isn't installed is offered. relup never replaces a version with an older one by itself.

### Programs that update themselves

If a program's own file has changed since relup installed it, `update` leaves it alone, says so once, and only reports new versions from then on. relup can't tell whether the program or you changed it. To let relup install new versions over it, run `relup change <program>` and turn installing on again.

### Something else in a program's place

If you put your own link where relup had put a program, or your own file where relup had put a link or starter script, `update` asks before replacing it. `--yes` doesn't answer that question: the program is skipped, and named at the end with what to run. `relup remove` leaves your link or file alone.

## Holding a version

- **`relup pin gum`** holds gum at the installed version. **`relup pin gum 2.0.0`** installs 2.0.0, older or newer, and holds it. `update` leaves a pinned program alone.
- **`relup unpin gum`** releases it; the next `update` installs the newest version.
- **`relup skip gum 2.0.2`** passes over that one version. The next one is offered as usual.

A pin holds back relup only. If your distribution also provides the package, the system's own updates can still change it.

## Changing a program's settings

`relup change <program>` asks what to change:

- **The name in relup.** No file changes, and the command stays as it is.
- **Pre-releases**: follow them or not.
- **New versions**: install them, or only report them.
- **The command**: the name you start the program by. Packages don't have this choice.

It installs nothing. If relup asked which file to take and you want another one, uninstall the program and add it again. For another program from the same repository, just add it.

## Removing

`relup remove <program>` asks one question: uninstall it, or stop tracking it and leave the program where it is. Uninstalling deletes the program and the menu entry and icon relup added; packages are removed with the system's package tool. **Your settings and data are never touched.** A program that runs from its own folder has to be closed first.

## The watch list

For projects you only want news of, such as an app for your phone. relup installs nothing for them and doesn't look at what you have.

- **`relup watch localsend`** adds a project, by name, link or `owner/repo`. If it publishes both releases and pre-releases, relup asks whether to show the pre-releases too.
- **`relup watch`** shows what was released since you last looked, then the other projects' latest releases: version, date and link.
- **`relup unwatch localsend`** takes one off the list.

A project that `add` finds no file for goes on the list by itself, and relup says so. A project is either watched or one of your programs: when you install a watched one, it leaves the list.

GitHub is asked only when you open the list, never by `check` or `update`. Within an hour you see the same list again, with its age.

## Updating relup

`relup self-update` replaces relup with its newest release, after the same check as for any program, and only if the new version starts. `check` and `update` tell you when there is one; relup never updates itself unasked. A pre-release is updated to the next pre-release or release.

## The log

relup writes down what it does: what you asked and answered, each download and its check, each change to a package or file, and how it ended.

- **`relup log`** shows the last ten actions.
- **`relup log gum`** shows everything relup did with gum, even after you removed it.
- **`--debug`**, with any command, adds more to the log: why a release and file were chosen, and each request to GitHub.

When something fails, relup says where its log is, and for a package where the package tool's is. Your GitHub token is never logged, and only you can read the file. At 1 MB relup starts a new one and keeps the one before.

relup doesn't see why the package tool failed, so a no to its question looks like any other failure in the log. A package that something else updated is logged as "changed outside relup" the next time relup changes or updates something.

## Scripts

Without a terminal, relup asks nothing. An ordinary question takes its default; anything that needs a person is skipped and reported.

- **Packages are never installed or removed without a person**, because they need root. Single files and archives are, except an AppImage that needs a package you don't have (see [AppImages](single-file-programs.md#appimages)).
- **`--yes`** answers yes to ordinary questions, such as adding a menu entry. `relup remove --yes` uninstalls. It doesn't choose from a list (so scripts can't search by name), replace a file or link relup doesn't recognise, or accept a repository's new owner.
- **`--quiet`** shows only errors, the final summary, and when an installed file had no digest.

When the output is piped, `list`, `check`, `update` and `watch` write one line per program, its fields separated by tabs, with no header:

| Command | Fields |
|---|---|
| `list` | name, repository, installed version, newest version, when it was checked |
| `check` | name, installed version, newest version, status: `update`, `current`, `pinned`, `unknown`, `none`, `unclear` or `failed` |
| `update` | name, version before, newest version, result: `updated`, `installed`, `current`, `pinned`, `none`, `unclear`, `skipped` or `failed` |
| `watch` | repository, newest release, when it was published, its page, how many releases are new since the last look |

Messages go to standard error, so they don't mix with these lines.

### Exit codes

| Code | Meaning |
|---|---|
| `0` | Done, or nothing to do |
| `1` | Something failed |
| `2` | Wrong usage |
| `3` | Something was skipped because it needs a person |
| `4` | `check` found updates |
| `130`, `143`, `129` | Stopped by Ctrl-C, SIGTERM or SIGHUP |

Ctrl-C stops a lookup, a download or a question at once. While relup is putting a program in place, it finishes that program first.
