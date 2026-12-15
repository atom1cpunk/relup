# relup 0.5.0: live checklist

Done by hand before each pre-release, on a real system with real releases from GitHub; CI uses only fakes (`GO-PLAN.md` §7). Each line: what to do → what must happen. The phase in brackets is the first pre-release that must pass the line: Fedora for phases 2–5b, every system from phase 6 (section K). The programs are suggestions chosen for the case they exercise; any project of the same shape will do. While 0.4.x is installed, the command is `relup-next` (`GO-PLAN.md` 7a.8); the lines say `relup`.

## A. Installing relup [5a]

- [ ] Download a release by hand, keeping its file names; `gpg --verify SHA256SUMS.asc SHA256SUMS` → good signature; the signer's primary fingerprint equals the README's; `sha256sum -c --ignore-missing SHA256SUMS` → OK; then install it.
- [ ] `relup --version` → exactly the tag's version. 0.4.x's `relup` still runs, and its files are untouched.

## B. Adding [2, 4, 5a]

- [ ] [2] `relup add <link to a release page>` → that repository; the summary shows the chosen file and its label.
- [ ] [2] `relup add ente-io/ente` → asks which product, by readable names (Ente Auth, Ente CLI, …).
- [ ] [2] `relup add zen-browser/desktop` → no question about Twilight; "also publishes: Zen Twilight (rolling build, not supported)".
- [ ] [2] `relup add atom1cpunk/relup` → refused, pointing to `relup self-update`.
- [ ] [2] `relup add nosuch/repo` → says it doesn't exist; with `--yes`, exit `3` and no search.
- [ ] [2] A project with per-distribution packages (found in phase 2) → the file tagged for this release is chosen.
- [ ] [4] A program Fedora installed from its repositories (`keepassxc`) → "installed by dnf from …", left alone; hand-over or watch only offered only when GitHub is newer.
- [ ] [5a] An AppImage already in `~/Applications` → tracked as found; the first update installs to `~/.local/bin` and shows the command to delete the old one, which stays untouched.
- [ ] [5a] A copy in `~/.local/bin` matching no release → "version unknown"; the first update asks (no default); a `--yes` run skips it with exit `3`.
- [ ] [5a] A pipx tool in `~/.local/bin` → watch only, "managed by another tool".
- [ ] [5a] An rpm installed by hand from a downloaded file → the take-over question, no default (Enter shows a hint); under `--yes`, not taken over and reported.

## C. Verifying [3, 4]

- [ ] [3] A signed program (KeePassXC) → the first-use question shows the claimed owner, fingerprint, source and creation date; no default; the details one key away.
- [ ] [3] Trusted → the summary says `signed by …`. Declined (another program) → `signature not trusted (checksum ✓)`, and not asked again.
- [ ] [3] A project with checksums and no signature (typst) → `not signed (checksum ✓)`, no question.
- [ ] [3] Syncthing (a signed checksum list; its key served without a name) → the label and details as 6b.2 says; no error.
- [ ] [3] `relup info <program>` → the verification details, one line per check.
- [ ] [4] An old release with no digest, checksum or signature, installed with `relup pin <program> <version>` → "No checksum or signature … Install anyway? [y/N]".

## D. Installing each kind [4]

- [ ] A single program in an archive (ripgrep's musl `.tar.gz`) → only `rg` in `~/.local/bin`, mode `0755`.
- [ ] An AppImage (LocalSend) → one file, `~/.local/bin/localsend`; "Add a menu entry? [Y/n]" → the entry is in the desktop's menu and starts it.
- [ ] A folder app (Zen's `.tar.xz`) → a folder under `~/.local/share/relup/apps/`; `~/.local/bin/zen` starts it; a menu entry with Zen's icon; opening a file with Zen from the file manager works.
- [ ] An rpm (Bitwarden) → the plan question lists extra packages and the label; one root prompt; "Installing Bitwarden (dnf)…"; nothing from dnf on screen; `rpm -q` shows the version.
- [ ] A command name that would shadow a system command → refused, another name asked.
- [ ] A single file needing a library that isn't installed → not installed; the summary names the library and `sudo dnf install …`.
- [ ] An AppImage with the old runtime and no `libfuse.so.2` → the missing library named; one with the static runtime and `fusermount3` → installed.

## E. Updating [4, 5a]

- [ ] [4] `relup pin <program> <older version>`, for one single file and one rpm → installed after a confirmation, then pinned; `relup check` shows "pinned (…; … available)".
- [ ] [4] `relup unpin`, then `relup update <program>` → the newest; the summary shows old → new and the label.
- [ ] [4] `relup skip <program> <version>` → that version isn't offered; the next one is.
- [ ] [4] Updating a program while it runs → "restart … to use …"; it keeps running.
- [ ] [4] Updating Zen while it runs → the new folder in place; the old one kept until Zen exits, deleted by a later run.
- [ ] [4] Ctrl-C during the rpm's install → "Finishing installing …, then stopping"; exit `130`; `relup list` is right.
- [ ] [4] `kill -9` during a single-file update → the next changing run settles it without asking; `relup log` shows it.
- [ ] [5a] `relup update` with a single file, a folder app and an rpm → questions in two rounds, then the installs without interruption; one root prompt.
- [ ] [5a] `relup update --yes < /dev/null | cat` → single files updated, packages reported as not installed, exit `3`; one line per step, no colour.
- [ ] [5a] yt-dlp updated by `yt-dlp -U` → the next `relup check` records the new version without asking.

## F. Checking, offline, GitHub [2]

- [ ] `relup check` → exit `4` with updates, `0` without; piped, one tab-separated line per program, no header, no colour; `NO_COLOR=1` and `--no-color` honoured.
- [ ] `relup token set` (hidden input) → the token file `0600`; a wrong token → said plainly, the check goes on without it; `relup token remove`.
- [ ] Offline → `relup check` shows the saved answers with their age, exit `1`; `relup update` stops with a clear message; `list`, `info` and `log` work; `relup pin <program> <version>` refuses.
- [ ] A changing run while another runs → "waiting for another relup (PID …)"; Ctrl-C cancels. `relup list` meanwhile → no wait, no error.

## G. Removing [4]

- [ ] A single file → the program, its menu entry and its icon gone; `relup log` lists them.
- [ ] A program with a trusted key → the forget-key question too; `relup remove <program> --yes` alone → nothing removed, exit `3`.
- [ ] A program file replaced by hand, then `relup remove <program> --yes` → asked; not deleted without an answer.
- [ ] A folder app while it runs → the link and menu entry gone at once, the folder later.
- [ ] An rpm → the plan shown, one root prompt; `rpm -q` says it isn't installed.
- [ ] "Stop tracking, leave it installed" → the files stay; `relup list` no longer shows it.
- [ ] After uninstalling KeePassXC → "Data that may belong to KeePassXC: ~/.config/keepassxc (…)" listed; nothing deleted.

## H. Changing [5a]

- [ ] `relup change <program>` → numbered choices: another file; pre-releases on (the next check offers one); forget the signing key (a security question showing the fingerprint).
- [ ] Switching an installed rpm program to its AppImage → refused, "uninstall it first".

## I. Self-update [5a]

- [ ] With the previous pre-release installed → `relup check` and `relup list` say a new relup exists; `relup self-update` → replaced, `relup --version` new, the release notes shown.
- [ ] A development build → `relup self-update` says "development build" and does nothing.
- [ ] A `--yes` or piped run → never updates relup; the notice in the summary.

## J. Searching [5b]

- [ ] `relup add keepassxc` → results with "✓ verified org", stars, the latest version, whether it installs here; no default (Enter shows a hint); picking one goes on as with a link.
- [ ] `relup add keepassxc --yes` → exit `3`, nothing picked.
- [ ] A misspelt name (`bitwardn`) → the real project among the results; nothing picked by itself.

## K. Every other system [6]: Debian 13, Ubuntu LTS and newest, Mint, LMDE, Arch

- [ ] Sections D (a package in the system's format), E (an older version, then the update) and G (removal) with the system's package tool.
- [ ] Its root tool: sudo (`sudo-rs` on Ubuntu); doas with and without `persist`; run0 with the desktop's dialog.
- [ ] Debian and Ubuntu: a config file changed by hand survives an update (the new one saved as `.dpkg-dist`).
- [ ] Ubuntu: an Electron AppImage → the sandbox warning, installed anyway.
- [ ] Arch: `~/.local/bin` not on PATH → said, with the fix; a plan that would upgrade a library alone → "Update your system first: sudo pacman -Syu"; pacman's lock held → its message after the wait.
- [ ] Mint: a deb tagged with Ubuntu's codename chosen; LMDE: a Debian-tagged one.

## L. The TUI [7]

Written with the TUI's design at the start of phase 7.
