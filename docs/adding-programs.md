# Adding programs

`relup add` (or **Add a program** in the menu) starts a short guided setup. It works out almost everything by itself and asks only when there is a real choice.

<p align="center">
  <img src="add-program.png" alt="The first step of adding a program: relup asks for a GitHub address, owner/repo or the program's name to look it up, with b for the menu and q to quit" width="720">
</p>

Every question shows its default in brackets (press Enter to accept it), and you can type `q` at any question to cancel (in the menu: `b` to go back to the menu, `q` to quit). With no input at all (nothing on stdin, or Ctrl-D), a question counts as unanswered: the command stops and exits with an error instead of carrying on.

## Finding the repository

Enter one of:

- a GitHub address, such as `https://github.com/localsend/localsend/releases`;
- `owner/repo`, such as `localsend/localsend`;
- the program's name, such as `jellyfin` or `jellyfin desktop`.

For a name, `relup` searches GitHub's repository names, most stars first, and also lists the repositories of the account with exactly that name, if there is one. The results are grouped by owner. Each group has a heading saying whose repositories they are: the account's name, whether it is a user or an organization, its website, and **✓ verified by GitHub** (green in a terminal) for an organization GitHub has verified. Verified organizations come first. Pick a repository by its number, or type `owner/repo`.

A verified organization is GitHub's strongest sign that an account belongs to the project. It doesn't say the software is safe, and a single developer's account can't be verified at all. An account can't fake the mark through its own name or website: `relup` keeps only letters, digits, spaces and a few punctuation marks in them, and takes the word "verified" out.

## Choosing the program and the file

**Several programs in one repository.** Some repositories publish several programs, told apart by their release tags (Ente's `auth-v…`, `ensu-v…`, `ente-cli-v…`). You pick one by its name (Ente Auth, Ensu, Ente CLI), taken from its files, or from its release titles when the files are named alike. Only programs with something `relup` can install are offered. A program that only publishes pre-releases (nightly builds such as Zen's Twilight) is mentioned rather than offered when another one has final releases. With one program left there is no question.

**The kind of file** is chosen without asking: your system's own package format (`.rpm` on Fedora and relatives, where `dnf` is available) when the release has one, otherwise the AppImage or executable. The `INSTALL_TYPE` setting changes this (`rpm`, `binary`, or `ask` to be asked); with `rpm` or `binary`, the summary says when the release didn't have that kind and the other was taken.

**The build** is the one for this machine's CPU (the `ARCH` setting changes this). You only pick a file when several still fit, and see every build only when none is made for your machine.

`relup` then reads the package name from the file's header, or derives the command name for a single-file program.

## The version

The version is the latest final release, without a question. A project with no final releases yet gets its newest pre-release, and updates keep bringing pre-releases.

To pick another, answer `c` at the summary's question and choose **Version**:

- **Latest**;
- **Pre-releases** (alpha, beta, rc), listed only when there are some newer than the latest final release;
- **Previous versions**.

Each list has `0` to go back. Whatever you choose gets the same checks as any install (its own checksum, signature and immutable flag), and `relup` never installs an older version over a newer one. After a previous version, the next update offers the latest again.

When you choose a pre-release, `relup` asks whether to keep getting pre-releases for updates. The answer is saved as `PRERELEASES` in the program's config, and you can change it any time with `relup edit <id>`.

## A copy you already have

`relup` checks whether the program is already installed: with `rpm` for a package, or at the destination for a single file (identified by its checksum; see [Single-file programs](single-file-programs.md#remembering-the-version)).

If it isn't where `relup` would put it, `relup` also looks in your `PATH`, `~/Applications` and `/opt` for a file named like the program (`Zen.AppImage`, `zen-x86_64.AppImage`). If it finds one, it asks whether to track that file where it is or to install its own copy.

These are only mentioned, since installing would add a second copy:

- a file that belongs to an rpm package;
- a folder in `/opt`, or a file inside another installation's folder (a link such as `/usr/local/bin/zen` pointing into `/opt/zen/`);
- an installed package with a similar name (`brave-origin` when the release has `brave-origin-nightly`);
- a Flatpak of the program. `relup` is meant for installing programs without Flatpak: it never installs Flatpaks, it only tells you when one is already there.

Nothing it finds is run. If nothing turns up, the summary says where it looked. `relup` also warns if another config already tracks the same file.

## The summary

Last, `relup` shows a short summary and asks one question:

- **Install and track this program? [Y/n, c = change]** when it isn't installed;
- **Track this program and update it to 2.0.0?** when an older version is installed;
- **Track this program?** when it is up to date, or when it is a copy `relup` didn't install and doesn't know the version of.

That one question covers installing too; there is no second "Proceed?". The questions that are [always asked](../README.md#unattended-use-and--y) still come when they apply: a download with no published checksum, replacing a copy whose version is unknown, and trusting a signing key.

`c` lets you change, where there is a choice:

- the **version** (see [above](#the-version));
- the **command name** of a single-file program. A name that is a shell command or already a command elsewhere on your PATH is refused. A name you choose is kept, also for a program from an archive;
- the **file**: any file `relup` could install from the release, of either kind and for any CPU;
- **Track only, don't install now** (switched back with **Install it now as well**). `relup update <id>` installs it later.

Then the summary is shown again.
