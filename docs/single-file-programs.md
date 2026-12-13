# Single-file programs

Some projects publish one runnable file instead of a package: an AppImage, a static executable or a script. `relup` installs these by copying the file into a folder (`BIN_DIR`, by default `~/.local/bin`) and marking it executable. Make sure that folder is in your `PATH`; `relup` warns when it isn't.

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

## Which files qualify

AppImages, Linux executables and scripts: files with no extension, or one such as `.AppImage`, `.sh`, `.run` or `.bin`. The add wizard hides source archives and archives it can't unpack (`.tar.zst`, `.7z`), packages for other systems, update packages such as `.mar`, checksum and signature files, and builds for other operating systems. When a release has both an `.rpm` and an AppImage, the `INSTALL_TYPE` setting decides which one is used (see [Adding programs](adding-programs.md#choosing-the-program-and-the-file)).

## Programs packed in an archive

Some projects ship their Linux build packed in a `.zip`, `.tar.gz` or `.tar.xz` (Jellyfin Desktop: `…-linux-appimage-x86_64.zip`; ripgrep: `ripgrep-…-x86_64-unknown-linux-musl.tar.gz`). The add wizard offers such an archive when its name says Linux and the release has no plain AppImage or executable for Linux (installer scripts such as `uv-installer.sh` don't count).

When installing, `relup` first verifies the downloaded archive (checksum, signature, immutable release), then takes exactly one program out of it:

1. the AppImage, or else the single program file. In a tar archive only files marked executable count, so shell completions and docs are left out. A zip made on Windows has no such marks, so well-known documents such as `LICENSE` and `README` are left out instead;
2. if there are several, the one for your architecture;
3. if there are still several, the one named like the command.

It stops and lists the files if it can't tell which one to install. It refuses:

- links, and names that could reach outside the archive's folder;
- a name that appears twice;
- anything over 4 GB;
- a program that comes with its own libraries (a whole folder, like Zen Browser's `.tar.xz`), since it wouldn't run on its own.

On the first install the command is named after the program inside (ripgrep's is `rg`, so it goes to `~/.local/bin/rg`), and the config is updated to match. It keeps the release's own name instead when a file with that name is already there, or the name is already a command elsewhere on your PATH or a shell command (a program called `sudo` or `ls` can't take over that command).

Unpacking uses `unzip`, `tar` and `xz`, which come with Fedora.

## Safe replacement

The new file is installed next to the old one and then renamed over it, so a program that is running can be replaced. A file that isn't an ELF binary, AppImage or script (for example an archive with an unlucky name) is refused before anything is touched. `sudo` is only used when the install folder isn't writable by you.

## Remembering the version

There is no package database for single files, so `relup` records what it installed in `~/.local/state/relup/installed/<id>`.

If a file is already at the destination but `relup` didn't put it there (for example a program you downloaded by hand before tracking it), `relup` compares its SHA-256 with the checksums GitHub publishes for that file in recent releases. If one matches, `relup` knows the version, remembers it, and treats the program as installed. The file is only read, never run.

If nothing matches (a self-built copy, a release without published checksums, or a program that came in an archive, where GitHub's checksum is of the archive), the add wizard lists the release tags and asks which one you installed:

- If you name a version, `relup` trusts your answer and only offers an update when a newer release comes out.
- The default is "I don't know": the version then shows as `unknown`, and `relup` asks before replacing it with the latest release. That question is always asked, even with `-y` or after "Proceed with all?", since the file may be newer than any release. Once you have said yes, the file is `relup`'s own and updates run as usual.

## Keeping relup itself up to date

`relup` is a single script, so it can track its own releases:

```bash
relup add atom1cpunk/relup
```

It reads its own version from the installed script, so it knows where it stands from the start. After it updates itself, restart it to run the new version.
