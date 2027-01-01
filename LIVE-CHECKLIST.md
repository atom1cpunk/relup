# relup 0.5.0: live checklist

Done by hand before each pre-release, with real releases from GitHub; automated tests use only fakes. Each line: what to do → what must happen. The number in brackets is the phase it starts with (`GO-PLAN.md` §6).

## Adding

- [ ] [2] `relup add <link to a release page>` → that repository; the summary shows the chosen file.
- [ ] [2] `relup add ente-io/ente` → asks which product, by readable names.
- [ ] [2] `relup add nosuch/repo` → says it doesn't exist; exit `1`, with `--yes` too.
- [ ] [4] An rpm that's already installed (one from 0.4.x, one from Fedora's repositories) → relup says it's installed and tracks it; `relup list` shows its version and `relup update` updates it.
- [ ] [4] A program already in `~/.local/bin` → tracked, with its version, when it matches a release; otherwise relup asks before replacing it.
- [ ] [4] A program installed from the distribution, whose project publishes no package → nothing is installed or tracked; relup names the package, its version and the command to uninstall it. After uninstalling it, `relup add` installs GitHub's.
- [ ] [5] `relup add keepassxc` → a list with no default; those without a file for this system are marked; picking one goes on as with a link. From a script, exit `3`.

- [ ] [5] `relup add` a project with no file for this system → on the watch list, and relup says so. `relup check` doesn't ask GitHub about it.
- [ ] [5] `relup watch <name>` of a project with pre-releases → asks whether to show those. `relup watch` → what was released since the last look, with links that open; again within the hour → the same list, with its age.
- [ ] [5] `relup add` of a watched project → installed, and off the watch list. `relup watch` of one of your programs → refused.

- [ ] [5] `relup add <link to an older release of one program of several>` → that program; relup says which version is the newest and asks whether to install the older one. After a yes it's installed and pinned: `relup update` leaves it, and after `relup unpin` updates it.
- [ ] [5] The same with a project that has renamed its file since (duf 0.9.0 on Arch) → after `relup unpin`, `relup update` installs the newest.
- [ ] [5] A project's own single file in `~/.local/bin`, then `relup add` of that project, which has a package → relup asks; after a no nothing changes; after a yes the package is installed and the file is gone; after a yes, but a no to dnf, the file stays.

## Installing

- [ ] [5] restic's `.bz2` → `~/.local/bin/restic`, which starts.
- [ ] [4] A program with a GitHub digest → installed; the installed file's `sha256sum` equals the digest on GitHub.
- [ ] [4] An old release without a digest, by `relup pin <program> <version>` → installed; the summary says "no digest".
- [ ] [4] ripgrep's `.tar.gz` → only `rg` in `~/.local/bin`.
- [ ] [4] LocalSend's AppImage → one file and a menu entry that starts it.
- [ ] [4] LMMS's AppImage without `fuse-libs` → relup offers the package; after a no nothing is installed, after a yes LMMS starts.
- [ ] [4] Zen's `.tar.xz` → its folder, a link that starts it, a menu entry with its icon.
- [ ] [4] Bitwarden's rpm → dnf's own list and question; `rpm -q` shows the version.
- [ ] [4] Answering no to dnf → nothing installed, and relup says so.
- [ ] [4] A name that would hide a command no package owns → not installed or tracked; relup says where that command is.

## Updating and removing

- [ ] [4] Pin an older version, unpin, `relup update` → the newest is installed. One single file, one folder program, one rpm.
- [ ] [4] `relup change <program>` → offers only settings. A new name → `relup list` shows it; its command, files and menu entry stay as they were. A new command → the program starts by it.
- [ ] [4] A program that updated itself, then `relup update` twice → none of its files change; relup says once that it only reports new versions now.
- [ ] [4] Your own link at a program's command, then `relup update` → relup asks before replacing it; with `--yes` the program is skipped and named at the end, with the file, exit `3`; `relup remove` leaves the link.
- [ ] [7] A program whose project renamed its file since the installed version → `relup check` says so; `relup update` asks about the new file; after Enter nothing changes; after a choice it's installed, and the next update doesn't ask.
- [ ] [4] `relup skip <program> <version>` → that version isn't offered.
- [ ] [4] Updating Zen while it runs → it keeps running; the old folder goes in a later run.
- [ ] [4] Ctrl-C while a program is put in place → it finishes, then stops; exit `130`; `relup list` is right.
- [ ] [4] `relup update --yes < /dev/null | cat` → single files updated, packages reported as skipped, exit `3`.
- [ ] [4] `relup remove` for each kind → the program, its menu entry and its icon are gone; its settings are still there. With "stop tracking", everything stays.
- [ ] [4] Change a setting in each kind of program, then update it → the setting is still there.
- [ ] [4] A settings file added inside a folder program's folder, then an update → the file is kept, and relup says where.
- [ ] [4] `relup update` with two or more rpm updates → one list and one question from dnf.
- [ ] [4] Zen, with an update from `1.27b` to `1.27.1b` or the like → offered without a question about versions.
- [ ] [4] `relup self-update` from the previous pre-release → the new version runs.

## Checking and GitHub

- [ ] [2] `relup check` → exit `4` with updates, `0` without; piped, one tab-separated line per program.
- [ ] [2] `relup token set` → hidden input, file mode `0600`; a wrong token is reported and the check goes on.
- [ ] [2] Offline → `relup check` shows saved answers with their age, exit `1`; `relup update` stops with a clear message.

## The log

- [ ] [4] After installing, updating and removing one of each kind, `relup log <program>` → every file relup created, replaced, renamed or deleted, and nothing that isn't so; still there after the program is removed.
- [ ] [4] Two packages in one dnf run → each has its own result and dnf's exit code.
- [ ] [4] A package updated with dnf itself, then `relup update` twice → the log says "changed outside relup" with both versions, once.
- [ ] [4] `relup update --debug` → why each release and file was chosen, and each GitHub request.
- [ ] [4] A failure → relup names its log; for a package, dnf's too.
- [ ] [4] Search `relup.log` and `relup.log.1` for the token → nothing; `ls -l` shows mode `0600`.
- [ ] [4] `relup.log` made read-only → one warning, and the install goes on.
- [ ] [4] `kill -9` during an install → the log's last line shows where it stopped.

## Every other system [6]: Debian, Ubuntu LTS and newest, Mint, LMDE, Arch

- [ ] Install, update and remove one package and one single file.
- [ ] `~/.local/bin` not on PATH → relup says so, with the fix.

## The TUI [7]

Written with its design.
