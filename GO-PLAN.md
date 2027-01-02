# relup: plan for 0.5.0 (Go)

Rewritten from scratch on 2026-12-22. The first plan (32,800 words) is in git history: `git show 376e386:GO-PLAN.md`. It's background only; nothing in it is a rule any more. How to write the code: `CLAUDE.md`.

## 1. Goal

The user decides which program they want. relup gets its newest release straight from the project on GitHub and installs it, without waiting for the distribution's package manager or software store. It's for programs the distribution doesn't offer, or offers too old, which the user would otherwise download by hand.

**It works with the system's package manager, never around it.** When a project publishes a package for this system, relup takes that and hands it to the package manager. Anything else is only for projects without one, and goes into the user's home folder. What the distribution installed is the distribution's: relup doesn't replace it with a file, remove it to make room, or track it. Only when the project publishes that same package does relup track it, and the package manager still does the updating.

**The one security rule: the file relup installs is the file GitHub lists for the program the user chose.**

1. **The right repository.** A program is tracked by its repository's GitHub ID, never by name, so a rename is followed and someone who takes over an old name isn't.
2. **The right file.** Files are downloaded by their GitHub ID, not by tag and name.
3. **Unchanged on the way.** HTTPS only, and the file's SHA-256 must equal the digest GitHub lists. If it differs, nothing is installed and nothing overrides that. Older releases have no digest: the size must match, the summary says "no digest", and there's no question.
4. **The checked file is the installed file.** It's never downloaded a second time.

relup's own updates follow the same rule.

**What this doesn't protect against, on purpose:** whoever controls a project's GitHub account can publish a bad release, and relup will install it. The same goes for relup's own account. Trusting the project is the user's choice, made when they add the program. relup reads no signatures, signing keys or checksum lists.

**relup is not:** a package manager, an AUR helper, or a tool for Flatpak, Snap or any source but GitHub. It resolves no dependencies (`dnf`, `apt` and `pacman` do that for packages), with one exception: what an AppImage needs for FUSE (§3.5).

## 2. Careful with the user's system

These rules prevent accidents. They aren't more security layers.

1. relup never runs as root. Only the package tool does, through `sudo`, `doas` or `run0`; relup never sees the password.
2. relup only ever replaces or deletes the program itself and the menu entry and icon it added. It never touches a program's settings or data, not even when uninstalling. One exception: the folder of a program that updated itself (§3.5).
3. Names and versions from GitHub are checked before they become part of a path or command: letters, digits, `.`, `_`, `+` and `-` only, not starting with `-` or `.`.
4. An archive is unpacked inside its own folder (`os.Root`); one that tries to write outside it is refused.
5. Control characters are removed from GitHub's text before it's shown.
6. The GitHub token is sent only to `api.github.com`, and never shown or logged.
7. One changing run at a time, by a lock. Commands that only read don't wait for it.
8. relup's files are written to a temporary name, then renamed, so there's never half a file.
9. Ctrl-C stops a lookup, download or question at once. While relup is putting a program in place, it finishes that program, saves the record, then stops. During a package install, the package tool decides how to stop.

## 3. Features

### 3.1 Settings and records

- `~/.config/relup/config.json`: tracked programs and the choices made for each, the watch list, and the TUI's settings (§3.10). There are no other global settings.
- `~/.local/state/relup/state.json`: what relup installed: version, kind, every path, the file's SHA-256, whether GitHub had a digest, and when; and which releases of the watched projects the user has seen.
- `~/.cache/relup/`: saved GitHub answers and the temporary folder. It can be deleted at any time.
- `~/.config/relup/token`: the optional GitHub token, readable by the user only. `GITHUB_TOKEN` wins when it's set.
- `~/.local/state/relup/relup.log`: the log. What the user asked and answered; each change to packages and to relup's files, a line before it and one after (`config.json` and `state.json`, which are replaced whole, get one after or none); relup's own work (downloads, digest checks, GitHub errors, choices changed); package versions changed outside relup; how it ended.
  - It's short: what was fetched, what was found, what relup did about it. `add` ends with one line saying what came of it. How relup knew, and steps that changed nothing, are for `--debug`.
  - Each action has its own number. The core logs its own work, so the TUI gets it too. A front end adds only the request, the answers, what it refused, and the results.
  - `--debug` adds each download's start, why a release and file were chosen, each GitHub request, and the saved answers used. There are no settings and no other levels.
  - relup never decides anything by the log, and never reads a package manager's.
  - Never logged: the token, hidden input, request headers, a link's password and anything after its `?`, the arguments of a mistyped command.
  - Readable by the user only. At 1 MB it becomes `relup.log.1`, replacing the one before. If it can't be written, relup warns once and goes on.
- Each JSON file has a format number and one previous good copy. A file from a newer relup is never overwritten; for a damaged one, relup offers the previous copy or a fresh start.
- Nothing is read or imported from 0.4.x.

### 3.2 GitHub

- Works without a token (60 requests an hour) and suggests one when the limit is reached.
- Answers are saved and asked for again only if changed. Offline or at the limit, `check` shows the saved answers with their age and exits `1`. Nothing is installed from saved answers.
- Without a token, checks relup starts by itself reuse answers younger than an hour.
- A rejected token is reported, and the run goes on without it.

### 3.3 Adding a program

- `add` takes a GitHub link, `owner/repo`, or a name to search for. A link to one release means the program that release is of, never another from the same repository; if it isn't the newest version, relup asks whether to install it (default no; `--yes` answers it) and pins it, so updates don't replace it. After a no nothing is installed. The file name remembered for later is the newest release's when the older file's was different.
- **Search:** GitHub's first 10 results, READMEs searched too. Programs with a file for this system come first, then exact names, then GitHub's order; those without a file are marked, and so are archived projects. A person always picks; there's no default and scripts can't pick.
- **Several products in one repository** (Ente Auth, Ente Photos) are told apart by their tag prefix. relup asks only if more than one fits this system. Products already tracked count too, and are marked in the list.
- **Choosing the file:** for this system and processor only. The system's own package format first (§1); only without one a plain program, an AppImage, an archive, a compressed program (`.gz` or `.bz2`, restic's), in that order. One build in two kinds of archive isn't unclear: `.tar.gz` is taken. relup asks only when it's truly unclear, and remembers the choice for later releases: the file as a name pattern, a program in an archive by its path there. It asks again when that program is gone, and when a newer release has no file named like the remembered one but others of its kind: relup never picks a renamed file by itself, and `--yes` doesn't answer it. Files with the same SHA-256 are one file.
- **Its name** is the program's own, in relup and as a command: `zen` from `zen-x86_64.AppImage`, `rg` from inside ripgrep's archive. The repository's name is used only when the file doesn't show one. There are no rules for single programs: a name that isn't nice is the user's to change.
- **The name in relup and the command are separate** once the user changes one. The name can be changed at any time and touches no file; the command, and the folder and menu entry named after it, stay until the user changes the command itself. No program can take another's name or command. A package has only the name.
- **Tracked but not installed** (its download failed, or the user said no to the package tool): `add` installs it.
- **Already installed:** relup says so. A package or file that the project publishes is tracked, and updated from then on.
  - **A package:** its name is read from the release's file, and its installed version from the package database.
  - **A file at `~/.local/bin/<name>`:** recognised when its SHA-256 matches a recent release's digest and it can run on this system. Then it's the one tracked, also when it hides a copy elsewhere. Otherwise (a program that came out of an archive, or the user's own script) relup asks once before replacing it, default no; `--yes` doesn't answer it.
  - **Both:** a project's single file is there, and the project publishes a package too. The file would hide the package's command, so relup says so and asks whether to replace the file with the package. The file goes once the package is installed; after a no nothing changes.
  - **A command elsewhere,** when the project publishes no package for this system: relup installs and tracks nothing. It says where the command is and, when it belongs to a package, that package's name and version and the system's own command to uninstall it (`dnf`, `apt` or `pacman`). The user who wants GitHub's uninstalls that one, then adds the program again.
- **The repository's owner changed:** relup asks once whether to keep following it, since it may no longer be the program the user chose. No default, and `--yes` doesn't answer it.

### 3.4 Versions

- The highest version among recent releases wins, not the latest date. Drafts never count; pre-releases only if the user turned them on for that program, which `add` offers when it finds no other release. Rolling builds aren't supported: tags without a version, and those with a word like `nightly` or `twilight` before it.
- When two versions can't be compared (Zen's `1.27b` and `1.27.1b`), the later release date wins; there's no question.
- An installed package is compared with the release's tag first. Only when that shows something newer, or can't tell, is the package downloaded, and then the version inside it decides: LocalSend's `1.19.1` calls its package `1.19.1+66`.
- relup never downgrades by itself.
- `pin` holds a version, or installs an older one and holds it. If that version's file has another name, relup asks only when the newest release also has several files to choose from. It can't stop the system's own updates from changing a package the distribution also provides. `skip` passes over one version; pinning that version ends it.

### 3.5 Installing

**Packages (`.rpm`, `.deb`, `.pkg.tar.zst`, `.pkg.tar.xz`).** relup runs the system's tool on the checked files: `dnf install`, `apt-get install` or `pacman -U`. The tool has the terminal: its own list of changes, its own question, its own errors. `apt-get` asks only when it would change more than the packages it was given; relup adds no question for that. relup doesn't judge them, and never passes a flag that answers yes or turns off one of the tool's checks. Several packages go to the tool together, for one question. Afterwards the package database says what is installed, and relup records that. A package the tool left half installed counts as not installed; the next `update` gives it to the tool again, and `remove` uninstalls it. When the tool ends with status `1` (a no to its question, or a problem it has just described), relup only says what wasn't done.

**Single files.** One program or AppImage, as `~/.local/bin/<name>`. It must be a program for this processor, an AppImage, or a script with a `#!` line. A name that would hide an existing command is refused; what `add` does then is in §3.3.

**Archives** (`.tar`, `.tar.gz`, `.tar.bz2`, `.tar.xz`, `.tar.zst`, `.zip`). If the program stands alone, only it is installed. If it needs its folder (Zen), the folder goes to `~/.local/share/relup/apps/<name>-<version>/` with a link in `~/.local/bin`; a program that is a script gets a two-line starter script instead, since through a link it may not find its own files. A `.tar.xz` is unpacked with the system's `xz`. An update unpacks the new folder, switches the link or starter, then removes the old one, or leaves it for a later run while the program is still running.

**Menu entries** for graphical programs, offered once. relup writes its own entry from the name, icon and file types; it never copies the program's `.desktop` file as it is. An AppImage is asked to unpack its own entry and icon; one that can't gets a plain entry with no icon.

**An AppImage that needs `libfuse.so.2`** can't start without that library and `fusermount`. When one is missing, relup offers the system's package for it before it installs or replaces anything, with one question for a whole update. Without it, the AppImage isn't installed and what's there stays. Installing it needs a person. relup doesn't track that package or remove it. On Arch relup never refreshes pacman's package list, which could leave the system half updated: when that package isn't installed, it says to run `pacman -Syu` first if the download failed.

When an old program folder is removed, only the files relup put there are deleted. If the program or the user added or changed anything in it, that stays, and relup says where; empty files don't count. If the program had updated itself, every file relup had put there goes, changed or not.

**A program that updated itself:** its own file is no longer the one relup installed. `update` changes none of its files, says so once, and only reports new versions from then on, until `change` turns installing on again. relup shows its version only when its SHA-256 matches a release; otherwise `check` says "updates itself", with GitHub's newest version. `remove` uninstalls it as usual.

**Something else at a program's command,** which relup knows only when it's a link relup didn't make, or another file where relup had put a folder program's link or starter: `update` asks before replacing it, default no, and `--yes` doesn't answer it. A program skipped for this is named at the end of the run, with the file that was modified and what to run to decide. `remove`, and `change` for the command's name, leave that file alone. A single file with other contents counts as a program that updated itself.

### 3.6 Updating and removing

- `update` takes named programs or all. It downloads and checks everything first, then installs single files, then packages. One failure doesn't stop the others. Without names, programs that aren't installed are left out; a named one is offered, unless it's pinned.
- `remove` asks one question with two choices: uninstall, or stop tracking and leave everything as it is. Uninstalling deletes the program and the menu entry and icon relup added, or removes the package with `dnf remove`, `apt-get remove` or `pacman -R`. Nothing else is deleted or looked for. `--yes` uninstalls. A program running from its folder must be closed first.
- `change` changes only settings, and installs nothing. For another file of the same program, the user uninstalls it and adds it again; another program from the same repository is simply added.
- `self-update` replaces relup with its newest release. `check` and `update` say when there is one; relup never updates itself unasked. The new version must run and say its version before it replaces the old one. Development builds don't update.

### 3.7 Commands

| Command | What it does |
|---|---|
| `relup` | the TUI (phase 7); until then, and without a terminal, short help |
| `add <link \| owner/repo \| name>` | adds a program and installs it, without asking first |
| `list` | tracked programs and their versions |
| `check` | asks GitHub what's new; changes nothing |
| `update [program…]` | updates some or all |
| `remove <program>` | removes or stops tracking |
| `pin <program> [version]`, `unpin <program>`, `skip <program> <version>` | version control |
| `change <program>` | changes the settings: name, command, pre-releases, whether new versions are only reported |
| `info [program]` | everything about one program, with every file relup manages for it; without one, a check of this system |
| `watch [link \| owner/repo \| name]`, `unwatch <name>` | the watch list: shows it, or adds a project; takes one off it |
| `log [program]` | the last actions; or all about one program, even one that was removed |
| `token set`, `token remove` | the GitHub token |
| `self-update` | updates relup |

Flags: `--yes`, `--quiet`, `--no-color`, `--debug`, `--help`, `--version`.

After a failure relup names its log, and for a package the package tool's log too.

**Scripts:** with no person present, relup asks nothing. An ordinary question takes its default; anything else is skipped and reported. Packages are never installed without a person, since they need root. Piped output is one tab-separated line per program.

**Exit codes:** `0` done, or nothing to do; `1` something failed; `2` wrong usage; `3` something was skipped because it needs a person; `4` `check` found updates; `130`, `143`, `129` stopped by a signal.

### 3.8 The watch list

Projects the user only wants news of, for any kind of device. relup installs and downloads nothing for them, and doesn't look at what's on the system.

- A project goes there when the user chooses that, or by itself, with a line saying so, when none of its recent releases has a file for this system. A pre-release that has one is offered first (§3.4); a rolling build isn't supported, and that's said instead.
- A project is in one place only: `watch` refuses one that's among the tracked programs, and one that gets installed leaves the watch list, with a line saying so.
- It reads like a news feed: what was released since the user last looked, then each project's latest release from before that. One line per project: name, version, date, link, and how many more releases there were. No versions are compared, no products chosen, no release notes shown.
- Pre-releases are left out, unless the project publishes nothing else. If it publishes both, `watch` asks when it's added, default no. Those shown are marked.
- It's separate from the tracked programs. GitHub is asked only when the list is opened, never by `check` or `update`, so the programs come first. A project GitHub gave no answer for is named, and doesn't count as looked at.
- An answer younger than an hour is used again, with its age shown, and the list stays as it was: what was new is still new. A project just added is asked about at once.

### 3.9 Systems

Current releases only: Fedora, Debian stable, Ubuntu (LTS and newest), Linux Mint and LMDE, Arch. x86_64 for now, with nothing that rules out arm64. The system is read from `/etc/os-release`. Every rule, feature and message is designed for all of them from the start, also while only Fedora can be tested (until phase 6).

### 3.10 The TUI

Decided so far (phase 7); the rest of its design is open (§8).

- **Panels:** statistics, programs, details, watch list and activity (what relup is doing, or else its last actions). The number keys show or hide each; programs always stays.
- **Layouts:** a layout is only the panels it starts with and the size of its logo. `v` steps through them: dashboard (all panels; the first one shown), focus (programs and details) and compact (programs, one line of statistics). Styles that need their own way around, such as tabs or a side menu, are left out, and so are layouts the user designs.
- **Size:** everything follows the size of the window. Panels without room are left out until there is room again; the list of programs is usable down to 40 by 10 characters, and below that the TUI asks for a larger window.
- **Colours:** dark blue, with the logo's blue and orange. Every status has a symbol and a word too.
- **Logo:** relup's name in small dots (braille characters), four lines tall, fading from orange through cream to light blue. The version is in the top right corner, never part of the logo. In a low window the empty lines around it go first, and the statistics move beside it; only without room for it is the name written as ordinary text, in the same colours. There's no second drawing of it. Whether the dots are square or round is up to the terminal.
- **Its movement:** the colours sway from side to side while relup is doing something, and are still otherwise, and always with `NO_COLOR`.
- **Words:** "Latest" for the newest version, "Type" for what was installed (rpm package, AppImage, archive, single file), "watch list" in the statistics.
- **Built for themes and other logos from the start:** every colour comes from one theme, which the screens only refer to by what it's for ("update", "pinned"), and the logo's picture and its movement are each chosen by name. 0.5.0 has one theme, one logo and one movement; adding another changes no screen.
- **Settings of its own,** on a settings page in the TUI, saved with relup's other settings. They change only how the TUI looks and behaves, never what relup installs.

## 4. Later, not in 0.5.0

Crash recovery records; checks for missing libraries and the Ubuntu sandbox; rolling builds; rollback; scheduled checks; man pages and shell completions; proxies; signatures; taking a project's AppImage or archive when its package is broken (to be looked at again if it happens). A second source besides GitHub: not planned.

What leaving them out costs: after a crash or power cut in the middle of an install, relup may not have recorded a file it had just put in place; it then treats it as already installed (§3.3). A program that needs a missing library (other than what an AppImage needs for FUSE) installs but doesn't start. The log doesn't have the package tool's reason for a failure, can't tell the user's "no" to it from an error, and doesn't list other packages it added or removed.
- **From a release candidate to the final version, on Debian and its relatives** (decided 2027-01-01: only if it becomes a problem). Some projects call their `.deb` of a release candidate `2.6.0-rc`, and dpkg takes that for newer than `2.6.0`. `check` then offers 2.6.0, but `update` leaves the release candidate until a higher version is out. The fix would be to trust relup's own comparison in this one case and give 2.6.0 to `apt-get`, which calls it a downgrade and asks.
- **Themes for the TUI, and a choice of the logo's movement** (decided 2027-01-01): sway, flow, shine or still. They become choices on the TUI's settings page (§3.10).

## 5. How it's built

- Standard library first. Dependencies: `golang.org/x/term` and `x/sys`; `klauspost/compress` for `.tar.zst`; `go-cmp` in tests; a TUI library in phase 7.
- The core never prints or reads. It asks and reports through one small interface, implemented by the commands, the TUI, and a fake in tests.
- Tests use a fake GitHub server and fake package tools. Real installs are checked by hand with `LIVE-CHECKLIST.md`.

| Package | What it holds |
|---|---|
| `cmd/relup` | the commands, questions, output and exit codes |
| `internal/core` | the operations, choosing products, files and releases, the digest check, self-update |
| `internal/github` | GitHub's API: releases, search, limits, saved answers |
| `internal/fetch` | the HTTP client: allowed hosts, redirects, size limits |
| `internal/store` | relup's own files, the log, the lock, the temporary folder |
| `internal/system` | which system this is; the package tools; getting root |
| `internal/install` | single files, archives, menu entries (phase 4) |
| `internal/version`, `internal/safetext` | comparing versions; cleaning text |
| `internal/tui` | the TUI (phase 7) |

**Releasing.** A static binary, `relup-<version>-linux-amd64`, built from an exact tag on the user's machine and uploaded as an immutable release. relup finds its own version from the tag. Until 0.5.0, it's a pre-release from `go`, installed beside 0.4.x as `relup-next`.

## 6. Phases

| Phase | Result |
|---|---|
| 1. Foundation | done 2026-12-15 |
| 2. Reading: `add`, `list`, `check`, `info`, `token` | done 2026-12-15 |
| 3. Simplify (built 2026-12-22) | the signature and key code deleted, `--debug` and `log` dropped, code comments pointing at this plan; the digest check in place, with tests |
| 4. Installing on Fedora: 4a single files and archives (built 2026-12-22); 4b rpm packages (built 2026-12-22); 4c update, remove, pin, skip and change (built 2026-12-22); 4d self-update (built 2026-12-22); 4e the log and `--debug` (built 2026-12-22) | done: **`v0.5.0-alpha.1`** released 2026-12-26, for daily use |
| 4f. Repairs: the bugs found after `alpha.1`, together with the work since then; and less to go wrong: `change` only for settings, the distribution's copies left alone | done: **`v0.5.0-alpha.2`** released 2026-12-31 |
| 5. 5a search by name (built 2026-12-31); 5b a link to one release, compressed programs, a single file that hides the project's package (built 2026-12-31); 5c the watch list (built 2026-12-31) | done 2026-12-31, checked on Fedora; no release of its own: it went out with `alpha.3` |
| 6. Debian, Ubuntu, Mint, Arch: 6a Debian, Ubuntu and Mint packages (built 2027-01-01); 6b Arch packages (built 2027-01-01); 6c what an AppImage needs, which package owns a command, logs and wording, on all of them (built 2027-01-01); 6d the review (done 2027-01-01), then the live test on each (Mint and LMDE in virtual machines; passed 2027-01-01) | done: **`v0.5.0-alpha.3`** released 2027-01-01, checked on each |
| 7. TUI: design agreed with the user first; its own lines in the log (opened, closed, choices, crashes), never raw keystrokes | **`v0.5.0-beta.1`** |
| 8. Fixes from daily use, then docs | **`v0.5.0`**; `go` takes over `main` and the Bash version is retired |

**Each phase gets one review** (phase 4 gets four: after 4b, 4d, 4e and 4f), before it's merged into `go`, by a fresh helper. Its question: does this break the rule in §1, a rule in §2, or normal use? A bug that does is fixed before merging. Anything else is written down, and fixed only if it's simple. The fixes get the usual tests, not another review.

## 7. Lessons from the first attempt

The first attempt spent phase 3 on signatures and keys. About 170 review findings later, each round still found around six serious ones.

1. Every rule must serve the goal in one sentence. If it doesn't, it's left out.
2. No promise without an end, such as "read every damaged file".
3. If a second look still finds serious bugs in the same place, change the design instead of patching it.
4. A limit refuses; it never quietly uses part of something.
5. This plan stays short. A new rule replaces an old one or needs the user's agreement, and details belong in the code.

## 8. Open

- The rest of the TUI's design (§3.10): the screens for adding, finding, pinning and the other actions, the settings page and help, and a plain mode for terminals that can't show the dots. Its first settings, proposed: the layout, the logo's movement (while busy, or off) and plain symbols (automatic, or always).
