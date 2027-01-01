# Packages, single files and archives

Back to the [README](../README.md).

## Packages

relup gives the package to your system's own tool, run through `sudo`, `doas` or `run0`. relup itself never runs as root and never sees your password.

| System | Package | Installed with | Its question |
|---|---|---|---|
| Fedora | `.rpm` | `dnf install` | always |
| Debian, Ubuntu, Linux Mint, LMDE | `.deb` | `apt-get install` | only when it would change more than the packages it was given |
| Arch | `.pkg.tar.zst`, `.pkg.tar.xz` | `pacman -U` | always |

The tool shows its own list of changes. relup never answers its question for you, and adds none of its own where `apt-get` doesn't ask.

If `apt-get` leaves a package half installed, relup counts it as not installed: the next `relup update` gives it to `apt-get` again, and `relup remove` uninstalls it.

`apt-get` may end with a note that the download was "performed unsandboxed as root". It's harmless: the file is in your home folder, which `apt-get`'s own user can't read.

`dnf` may say that it skipped OpenPGP checks. That's normal for a package installed from a file: relup has already compared it with GitHub's digest (see [Verification](verification.md)).

## Single files

A plain program, a script or an AppImage becomes `~/.local/bin/<name>`. relup refuses anything that isn't a program for your processor, such as a web page.

A program that was only compressed (`.gz` or `.bz2`, as restic's is) is unpacked first.

If your shell doesn't look in `~/.local/bin`, relup tells you.

## AppImages

Many AppImages can't start without the library `libfuse.so.2`, which not every system has. relup sees this in the downloaded file and offers to install what's missing with the system's package tool, before it installs or replaces anything: `fuse-libs` and `fuse` on Fedora, `libfuse2t64` and `fuse3` on Debian, Ubuntu and Mint, `fuse2` on Arch. If you say no, the AppImage isn't installed, and a version you already have stays. relup doesn't remove these packages later, since other programs may use them.

On Arch, relup never refreshes `pacman`'s package list, since that could leave your system half updated. If the download of `fuse2` fails, run `sudo pacman -Syu` first.

### If an AppImage doesn't start

relup checks for no other library. To find out what's missing:

1. Start the program in a terminal by its name, and read the error.
2. If it names a missing library, such as `libexample.so.1`, ask your system which package has it: `dnf provides '*/libexample.so.1'` on Fedora, `apt-file search libexample.so.1` on Debian, Ubuntu and Mint (from the package `apt-file`, after `sudo apt-file update`), `pacman -F libexample.so.1` on Arch (after `sudo pacman -Fy`). Then install that package.
3. Otherwise, look in the project's README for what it needs.

## Archives

`.tar`, `.tar.gz`, `.tar.bz2`, `.tar.xz`, `.tar.zst` and `.zip`. If a release has the same build as `.tar.gz` and `.zip`, relup takes the `.tar.gz`.

- **If the program stands alone**, only the program is installed, as `~/.local/bin/<name>`. ripgrep's archive gives you just `rg`.
- **If it needs the files around it**, the whole folder goes to `~/.local/share/relup/apps/<name>-<version>/`, with a command in `~/.local/bin` that starts it.

An update puts the new folder in place, then removes the old one. If the program is running, it keeps running, and a later run removes the old folder. Files that you or the program added or changed in the folder are kept, and relup says where; empty files don't count. If the program updated itself, relup deletes all the files it had put there, changed or not, and keeps only what was added.

An archive that tries to write outside its own folder is refused.

## Menu entries

For a graphical program that isn't a package, relup offers once to add it to the applications menu. It writes its own entry, with the program's name, icon and file types. To get them from an AppImage, relup runs the checked file with its `--appimage-extract` option. If that doesn't work, the entry has no icon.

Packages bring their own menu entries.
