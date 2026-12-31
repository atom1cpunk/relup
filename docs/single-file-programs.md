# Packages, single files and archives

Back to the [README](../README.md).

## Packages

`.rpm` packages are installed with `dnf install`, run through `sudo`, `doas` or `run0`. relup itself never runs as root and never sees your password. `dnf` shows its own list of changes and asks its own question; relup never answers it for you.

`dnf` may say that it skipped OpenPGP checks. That's normal for a package installed from a file: relup has already compared it with GitHub's digest (see [Verification](verification.md)).

## Single files

A plain program, a script or an AppImage becomes `~/.local/bin/<name>`. relup refuses anything that isn't a program for your processor, such as a web page.

If your shell doesn't look in `~/.local/bin`, relup tells you.

## AppImages

Many AppImages can't start without the library `libfuse.so.2`, which Fedora doesn't always have. relup sees this in the downloaded file and offers to install the missing package (`fuse-libs`, and `fuse` if that's missing too) through `dnf`, before it installs or replaces anything. If you say no, the AppImage isn't installed, and a version you already have stays. relup doesn't remove these packages later, since other programs may use them.

### If an AppImage doesn't start

relup checks for no other library. To find out what's missing:

1. Start the program in a terminal by its name, and read the error.
2. If it names a missing library, such as `libexample.so.1`, ask Fedora which package has it: `dnf provides '*/libexample.so.1'`. Then install that package with `sudo dnf install`.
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
