# relup 0.5.0: live checklist

Done by hand before each pre-release, with real releases from GitHub; automated tests use only fakes. Each line: what to do → what must happen. The number in brackets is the phase it starts with (`GO-PLAN.md` §6).

## Adding

- [ ] [2] `relup add <link to a release page>` → that repository; the summary shows the chosen file.
- [ ] [2] `relup add ente-io/ente` → asks which product, by readable names.
- [ ] [2] `relup add nosuch/repo` → says it doesn't exist; with `--yes`, exit `3`.
- [ ] [4] An rpm that's already installed (one from 0.4.x, one from Fedora's repositories) → relup says it's installed and tracks it; `relup list` shows its version and `relup update` updates it.
- [ ] [4] A program already in `~/.local/bin` → tracked, with its version, when it matches a release; otherwise relup asks before replacing it.
- [ ] [4] A program Fedora packages but the project publishes only as a single file → relup shows that package's version and asks: keep it (`list` and `check` show its version, also after `dnf upgrade`), or replace it (dnf asks, then only GitHub's copy is there).
- [ ] [5] `relup add keepassxc` → a list with no default; picking one goes on as with a link. With `--yes`, exit `3`.

## Installing

- [ ] [4] A program with a GitHub digest → installed; the installed file's `sha256sum` equals the digest on GitHub.
- [ ] [4] An old release without a digest, by `relup pin <program> <version>` → installed; the summary says "no digest".
- [ ] [4] ripgrep's `.tar.gz` → only `rg` in `~/.local/bin`.
- [ ] [4] LocalSend's AppImage → one file and a menu entry that starts it.
- [ ] [4] LMMS's AppImage without `fuse-libs` → relup offers the package; after a no nothing is installed, after a yes LMMS starts.
- [ ] [4] Zen's `.tar.xz` → its folder, a link that starts it, a menu entry with its icon.
- [ ] [4] Bitwarden's rpm → dnf's own list and question; `rpm -q` shows the version.
- [ ] [4] Answering no to dnf → nothing installed, and relup says so.
- [ ] [4] A name that would hide a command no package owns → not installed; relup says where that command is and only reports new versions.

## Updating and removing

- [ ] [4] Pin an older version, unpin, `relup update` → the newest is installed. One single file, one folder program, one rpm.
- [ ] [4] `relup change <program>`, the file, from an rpm to an AppImage and back → only the new one is installed. The name → its command and menu entry have it.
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
