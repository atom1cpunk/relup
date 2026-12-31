# Adding programs

Back to the [README](../README.md).

```bash
relup add https://github.com/BurntSushi/ripgrep
relup add BurntSushi/ripgrep
```

Any link to the repository works, such as its releases page. relup finds the newest release, chooses the file for your system, downloads it, checks it and installs it. It doesn't ask first: adding a program means installing it. For a package, `dnf` still shows its list and asks.

If the download failed or you said no, the program stays on your list. Run the same `add` again to install it.

Searching by name isn't there yet.

## Which file

relup only considers files for your system and processor. It takes the first of these that the release has:

1. your system's package (`.rpm`)
2. a plain program
3. an AppImage
4. an archive

If several files suit equally, it asks. It remembers the choice as a name pattern (`KeePassXC-{version}-x86_64.AppImage`) and uses it for later releases. If an archive holds several programs, it remembers the one you picked too. When a later release no longer has your choice, relup asks again.

To pick another of those files, uninstall the program with `relup remove` and add it again; the program's own settings stay. The order above always holds: when there's a package, relup takes the package.

## Which version

The highest version among the recent releases, not the latest date. Pre-releases count only if you follow them; when a project has published nothing else yet, relup asks whether to. Rolling builds aren't supported: tags without a version, and tags such as `nightly-…` or `twilight-1`.

## Several programs in one repository

Some projects publish several programs from one repository, as [ente-io/ente](https://github.com/ente-io/ente) does. If more than one fits your system, relup asks which one you want. Run `add` again for another; those you have already are marked in the list.

## The name

A program gets its own name, in relup and as a command: `rg` from ripgrep's archive, `zen` from `zen-x86_64.AppImage`. If that name is already taken in relup, you're asked for another. `relup change` changes the name or the command later, each on its own.

## Programs you already have

- **A package that the project publishes too**, installed by relup 0.4.x, by hand or from Fedora: relup recognises it from the downloaded file, tracks it, and offers the newer version through `dnf` if there is one.
- **A file in `~/.local/bin`** that matches one of the project's recent releases: relup recognises it, says which version it is, and updates it if it's older.
- **Any other file there with that name**: relup asks before replacing it. `--yes` doesn't answer that question.
- **A program installed elsewhere or in another way**, for example Fedora's package when the project publishes none: relup leaves it alone, and installs and tracks nothing. It says where the program is and, for a package, how to uninstall it. If you want GitHub's version, uninstall that one first, then add the program again.

## If a project moves

relup follows a repository by its GitHub ID, so a renamed one is still found, and someone who takes over the old name isn't followed. If the repository gets a new owner, relup asks once, at the next update, whether to keep following it.
