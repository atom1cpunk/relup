# relup: plan for 0.5.0 (Go)

The plan for relup 0.5.0: a new program in Go, designed from scratch, for Fedora, Debian, Ubuntu, Linux Mint and Arch. How to write it: `CLAUDE.md` ("Two versions, kept apart" and "Writing Go"). What it does: the decisions below.

**Status (2026-12-15):** the feature review's 15 items are decided (§1). Next, to finish phase 0: confirm the package sketch (§5), plan the stages of phases 1–6, draft the live checklist, the user's approval; the experiments of phase 0b alongside. The plan audit (2026-12-14/15) is done: every finding decided and written in where it belongs. No Go code before phase 0 is done (§9). 0.4.x is feature-frozen at 0.4.1 (2026-12-14): `main` takes security fixes only.

**Contents:** 1. Decided · 2. Bash as reference · 3. The feature review · 4. Technology · 5. Architecture (provisional) · 6. TUI · 7. Tests · 8. Building and releasing · 9. Phases · 10. Risks · 11. Open decisions · 12. Sources

---

## 1. Decided

Decided with the user, 2026-12-13, for Go, in the feature review; refined by the plan audit (2026-12-14/15), whose decisions are marked where they were made.

**Purpose.** Install the newest versions of programs without waiting for the distribution's package manager or software store. relup gets the newest release straight from the project on GitHub, checks it, and hands it to the system's own tool (`dnf`, `apt`, `pacman`), or puts a single file in place.

**Not doing:**
- Not a package manager: no dependency resolving of its own, no repositories, no package database of its own, not an AUR helper, not a PPA tool. `dnf`/`apt`/`pacman` keep doing that; relup never installs a single file's missing library itself in commands (below; the TUI can offer it on Fedora, phase 7).
- No sandboxed apps: no Flatpak, no Snap, not even a warning about an existing copy. AppImages are not sandboxed and are in scope.
- No support for older releases (RHEL and its rebuilds included), and no workarounds for them in the code.
- No `--json` output (nothing needs it; add it when a real need appears).

**Threat model** (independent audit, 2026-12-15). Every security rule in this plan defends against something below; each security review checks against this list.

*Defended against:*
1. **A taken-over GitHub account or repository** (it can publish releases, replace files, rename things): signatures by the pinned key, signature dates only forward (6b.9), publication-date rules (6b.6, 6b.8, 6b.11), blocks with no override, plan checks on packages (7c.2), the repository ID (4a).
2. **Look-alike and squatted names:** no Enter default and no search pick without a person (4b.3, 4a.4), a question when a repository's owner changes (4a).
3. **Hostile files:** archives (paths, links, sizes: 7b), package headers (`Obsoletes`, names: 7c), text from GitHub (15.6), AppImages (7a).
4. **A stolen project signing key**, as far as the project revokes it: refresh and revocation (6b.10–11).
5. **The network:** HTTPS; digest, checksum and signature checks (6); the token only to `api.github.com` (3a, 15.9).
6. **Other users on the machine:** user-only file permissions, the token file (3a), temp folders.
7. **Accidents:** Ctrl-C and stop signals (9a.3), crashes, two runs at once (the lock), interrupted installs.

*Not defended against, and why:*
1. **Malware running as the user:** it can already change relup's files, PATH and shell, or catch the sudo password; relup doesn't protect the user from their own account. So files root reads from the user's folders (a downloaded package, dnf's saved transaction) aren't guarded against the user's own processes.
2. **GitHub itself compromised:** no second source (decided); a pinned key still protects updates.
3. **A malicious project, or a build compromised before signing:** relup installs what the project signs; trusting the project is the user's choice.
4. **The first trust of a key** from the release itself: said plainly, it proves nothing (6b.2).
5. **The distribution's repositories and package tools.**
6. **GitHub down, or the rate limit:** relup carries on with what it has and says so (3b).

### Compatibility with 0.4.x: none, a fresh start (review item 1)

0.5.0 assumes relup has never been on the machine. It doesn't look for, read, import or migrate anything from 0.4.x: no import command, no compatibility code. The user tests 0.5.0 with the same programs, added by hand, so 0.5.0 creates all its own settings and configs.

Consequences:
- Config format, file names and locations, command names and exit codes are free; the review decides them (items 2, 10).
- While both versions are installed on the user's machine, 0.5.0's files and its command must not clash with 0.4.x's (`~/.local/bin/relup`, `~/.config/relup/...`): decided with configuration (item 2) and installing (item 7).
- Programs already installed (by 0.4.x, or by hand) are found by the general features for existing copies and packages installed from a file (item 8), not by migration.

### Configuration (review item 2)

**Format and editing (2a):** JSON, managed only through relup (the user's idea). **No global settings yet, so no settings machinery** (independent audit, 2026-12-15): no `relup config`/`config set`, no settings screen, no "use default"; the first real setting (2c) brings its command and screen, with one check shared by both so a bad value is never saved; the format version keeps adding it safe. Per-program choices go through `relup change` (10a) and show in `relup info`. No dependency (JSON is built into Go). Files are written safely (a temporary file, synced, then a rename, then the folder synced, so a power cut on btrfs can't leave an empty or old file; the same for installed files; independent audit, 2026-12-15), carry a format version, and are never meant for editing by hand. **Format version rules** (independent audit, 2026-12-15; Go's JSON reader ignores unknown fields and writing the struct back drops them, so an older or development build would silently delete newer fields): the version goes up whenever a field is added or changes meaning, during development too. A build that finds a newer format than it knows opens the files read-only: read-only commands work, changing ones stop with "these files were written by a newer relup (format 7; this build knows 6)", exit `1`. An older format is upgraded at the next save. Unknown fields are never carried through (`,unknown`): an older build would change a program while keeping data it can't understand. One check at load, one test. A damaged file is detected at start: relup says which file, still starts, offers the previous good copy (2b) first (plan audit, 2026-12-15; restoring `state.json` may lose the last change: a program updated since gets the "changed since" question once, one removed since reappears until its next check finds its files gone, and the signature date floor (6b.9) drops to the older install's; relup says "restored from the previous copy; the last change may be missing"; independent audit, 2026-12-15), otherwise to reset it, keeping the damaged one as a backup. Resetting `state.json` comes with a plain warning that relup no longer knows what it installed (the files stay; programs can be re-added and adopted, 8a). After a config reset, a program whose record says it was signed but has no pinned key is blocked until its key is trusted again (6b.3). Every setting must earn its place, since each needs a UI: fewer settings, good automatic defaults.

**Files and folders (2b):** the standard XDG folders, following `XDG_CONFIG_HOME`, `XDG_STATE_HOME`, `XDG_CACHE_HOME`, and `XDG_DATA_HOME` for everything relup puts under `~/.local/share` (menu entries, icons, the apps folder, completions; desktops look there) (independent audit, 2026-12-15):
- `~/.config/relup/config.json`: the user's choices: tracked programs (with their choices), and the signing keys the user trusted (stored with the program that uses them; no keys folder).
- `~/.local/state/relup/state.json`: what relup did: what it installed, where, which version, how it was verified.
- `~/.cache/relup/`: GitHub answers and the runs' temp folders (`tmp/`, 15.10); can be deleted at any time. Downloads aren't resumed.

One config file: one safe write, one format version; the previous good copy is kept (of `state.json` too). **The lock** (plan audit, 2026-12-15): one lock file (`~/.local/state/relup/lock`). Commands that change things hold it for their whole run; the TUI only while it's changing something (from an action's first download until its record is written; independent audit, 2026-12-15), never while it's just open. **Every change works on fresh data** (independent audit, 2026-12-15): take the lock, re-read `config.json` and `state.json`, apply this one change, save, release; never a write-back of what the run read earlier (the TUI's copy may be hours old). If the re-read shows another run got there first (the program already updated or removed), the run decides again and says so ("already updated by another relup run"). Tested with two runs interleaved: nothing from either is lost. Self-update holds the lock too; the TUI's restart after it (13e.2) replaces the process (`syscall.Exec`), never a child waiting for its own parent's lock. Read-only commands don't take it (saves are atomic renames, so a reader sees the old file or the new one). A second changing run waits: in a terminal "waiting for another relup (PID 1234)…", Esc or Ctrl-C cancels; in a script up to 60 seconds, then exit `1`, saying another relup is running. None of these names is used by 0.4.x (`settings.conf`, `apps.d/`, `installed/`, `verified/`, `keys/`), so both versions can share the folders while the user tests (0.4.x's 30-day cache cleanup may delete 0.5.0 cache files; harmless).

**Which settings exist (2c):** decided in the review item each belongs to; configuration only fixes how settings work. A setting is added only for a concrete need, with a good default. Not carried over from 0.4.x: a download folder (downloads go to the cache and are cleaned up), clearing the screen (the TUI handles it), turning the cache off, overriding the architecture (read from the system; tests set it without a setting). Decided since: where single files go (item 7: `~/.local/bin`, no setting), the GitHub token (item 3, a token file), overriding native-first (item 4: per program only, no setting).

### GitHub access (review item 3)

**Token (3a):** optional; relup works without one (60 API requests an hour). For higher limits the user creates a GitHub fine-grained token with no permissions (it can only read public data, all relup needs); the docs show how. relup never asks `gh` for its token (that one usually has write access).
- Entered once, in the TUI or by a command that asks with hidden input (never as a command-line argument, so it's not in the shell history or the process list).
- Stored in its own file, `~/.config/relup/token`, created readable only by the user (`0600`), not in `config.json` (so showing, copying or exporting the config never leaks it). If the file's permissions are looser, relup ignores it for that run and says how to fix it (`chmod 600`) (plan audit, 2026-12-15). Removed by a command or in the TUI.
- `GITHUB_TOKEN` is honoured when it's set, and wins over the file for that run. relup never sets it and never touches shell files.
- The token is sent only to `api.github.com` over HTTPS, attached at the transport (15.9): never to download or key hosts, never printed or logged.

**Caching, limits, offline (3b):**
1. Ask GitHub, cheaply: every check is a conditional request against the saved answer; within one run each request is made once. **An unchanged answer is free only with a token** (tested 2026-12-14 in the plan audit: without a token each `304` still cost one of the 60 requests an hour; confirmed again 2026-12-15 in the independent audit, reading `/rate_limit` after each request; a test that seems to show them free has usually crossed the hourly reset). A busy project's release list changes with its download counts (KeePassXC's within about a minute), so a check isn't always a cheap `304`, even with a token. So:
   - **With a token:** every check asks GitHub; release results are never stale. (An organization's GitHub verification, used only for ranking search results, is cached for weeks: 4b.4.)
   - **Without a token:** automatic checks (opening the TUI, 11a.1) reuse saved answers younger than one hour, shown with their age ("checked 20 min ago"): at most one request per program per hour. Checks the user asks for (`relup check`, refresh in the TUI) always ask GitHub, and so does every install of an update. Fixed behaviour, no setting.
   - Downloads come from `github.com`, not the API, and don't count either way.
   - **Always the same `Accept` header** (`application/vnd.github+json`): GitHub's saved answers vary by it, and a different one gets a full `200` instead of a `304` (seen in the same test). Tests against the fake GitHub check that conditional requests repeat it.
2. Rate limit reached: use the saved answers and say so, with their age and when the limit resets (GitHub reports it); suggest a token if there is none. The system check (13a.5) also suggests one when more than about 20 programs are tracked without a token: a suggestion, never a question.
3. Token rejected (expired, revoked): say so plainly and how to replace it; carry on without the token for that run.
4. Offline: checks show saved answers marked with their age; anything that needs a download stops with a clear message. Nothing is ever installed on saved data alone.
5. Saved answers unused for 30 days are deleted; the cache can be cleared at any time.

### Finding programs (review item 4)

**One input (4a):** like github.com's search box, one input takes anything typed or pasted; no modes. Read in order:
1. a `github.com` link (any page of a repository, including a release page): that repository;
2. something shaped like `owner/repo`: that repository directly (one request); if it doesn't exist, a search instead, so a typo still finds something (with a person present only: 4);
3. anything else: a search.
4. **No person present** (`--yes`, no terminal; plan audit, 2026-12-14): `add` takes only an exact link or `owner/repo`; if it doesn't exist, it fails (exit `3`) instead of searching. Picking a search result always needs a person, so `relup add bitwardn --yes` can't pick a look-alike.

**Repository identity (plan audit, 2026-12-14):** a repository is tracked by GitHub's numeric ID, stored when adding; every API call uses it (`/repositories/<id>/releases`), not the name. Renames and transfers keep the ID, so relup follows them; a new repository registered under a deleted or renamed account's old name has another ID and is never asked. Costs no extra request. Name changed within the same owner: a note in the summary. The owner part changed (an account rename looks the same as a transfer): a security question, once ("moved from A to B; keep following?"). Repository gone: said plainly, never replaced by a search by name.

Unlike github.com, relup looks only for programs it can install or track: archived repositories are left out (forks are already left out by GitHub's search), and each shown result says whether its latest release (GitHub's "latest", a cheap hint only; the version actually chosen follows 5a) has a file for this system (checked for the top results only, about 10, one request each; the rest marked "not checked yet"). Results that can be installed here rank first (ranking: 4b).

**Ranking and display (4b):**
1. Order: installable here first; within that, exact matches (repository or account name equals the query), then organizations verified by GitHub, then GitHub's own relevance order; results not checked yet come last, in GitHub's order.
2. Each row: `owner/repo`, "✓ verified org" (GitHub verified the organization's domain; not "verified" alone, which would read as relup having checked the software; word and symbol, never colour alone), stars, the latest version and its date, whether it installs here, and a short description (text from GitHub is untrusted; cleaned as in 15.6).
3. **No default** (independent audit, 2026-12-15): picking a search result always needs a deliberate choice (9a.2): in the TUI the cursor starts on no row (↓ then Enter), on the command line "Pick 1–10:" with no default. An exact account name is no trust signal (names go to whoever registers them first; 0.4.0's `zen` found "a private user called zen"), and "✓ verified org" only proves the organization owns some domain, so a squatted, verified name would get the default. Costs one keypress, only after a search; a link or `owner/repo` shows no list.
4. Cost: a first search is up to about 20 requests (1 search, about 10 release checks, up to 10 organization checks; verification is cached for weeks); with a token, repeats cost little (unchanged release checks are free); without one, a repeat costs the same as the first search. Without a token that's 2–3 fresh searches an hour, and relup says so when limited (3b).
5. **Tunable in the backend, not by the user:** searching and checking produce plain facts per result; one pure function (no network, no output) turns facts into the order. Tuning after live tests changes only that function. Its table tests are built from real search results: each bad ranking found live becomes a test case, so later tuning can't undo an earlier fix. No user setting for ranking.

**Several products in one repository (4c):** e.g. `ente-io/ente` (`auth-v…`, `photos-v…`, `cli-v…`), `zen-browser/desktop` (releases plus the rolling `twilight`).
1. Products are told apart by tag prefix (no prefix is a product too), among the repository's recent releases.
2. Only products with a file for this system among their recent releases count.
3. Ask only when more than one is left; one is chosen silently.
4. Readable names from release titles or file names ("Ente Auth", "Ente CLI"); the raw tag prefix only as a last resort.
5. Rolling and pre-release-only builds (Zen Twilight, nightlies, products never released as final) aren't equal choices: mentioned underneath ("also publishes: Zen Twilight (rolling build)") and pickable through "change".
6. The chosen product is remembered in the program's config; later checks look only at its releases. **A renamed prefix** (independent audit, 2026-12-15; Ente's `cli-v` became `ente-cli-v`, and the old product would look up to date for good): the repository's prefixes at the time of choosing are remembered too (already worked out for 1, no extra request). When a new prefix with a file for this system appears and the remembered product has had no release since it first appeared, `check` and the TUI show one line (`Ente CLI: no release since May; the repository now also publishes "ente-cli"`) with "change": switch, or keep the current product; either way the new prefix becomes known and the line stops. Never a question; in unattended runs only in the summary. No time limit (quiet products would trigger it). Tested: a renamed prefix (the line, gone after "change"), a new unrelated product while ours keeps releasing (nothing).
7. Like ranking: one pure function over collected facts, tunable in the backend, table tests from real repositories (Ente, Zen).

**Choosing the file in a release (4d):**
1. Never a program here: Windows and macOS files, source archives, checksums and signatures (used for verifying, not installed), debug symbols.
2. Processor: only files for this machine (`x86_64`, also `amd64`/`x64`; later `aarch64`/`arm64`) or files naming no processor. Nothing fits: say so, install nothing.
3. Kind: the system's package format first; otherwise a single file, preferring a plain program, then an AppImage, then an archive (the order is tunable).
   **Distribution tags** (independent audit, 2026-12-15; many projects publish one package per distribution release: `.el9.rpm`, `.fc44.rpm`, `_debian13_amd64.deb`, `_ubuntu24.04_amd64.deb`, `_noble_amd64.deb`): read from file names and matched against `/etc/os-release` (`ID`, `VERSION_ID`, `VERSION_CODENAME`; `UBUNTU_CODENAME` for Mint). A file tagged for this system and release wins over the rest of its kind, untagged files included; files tagged for another distribution are never chosen (§1: no RHEL); only another release of this distribution (only `fc44` on Fedora 45) is unclear: ask (4). Untagged files as before.
4. Ask only when truly unclear (two different programs such as `app-cli` and `app-gui`; builds whose difference matters, e.g. `gnu` versus `musl`, where `musl` needs no libraries and may be preferred automatically). Otherwise silent, and shown in the summary.
5. Overridable per program through "change" (another file, or a single file even when a package exists). No global setting to override native-first.
6. Future releases: relup remembers a pattern made from the chosen file name with the version left variable (`ripgrep-{version}-x86_64-unknown-linux-musl.tar.gz`), and a distribution tag too (`app-{version}.{distro}.rpm`), filled from the current system, so after an upgrade from Fedora 45 to 46 the `fc46` file is chosen without asking. A release with no matching file is skipped quietly (independent audit, 2026-12-15: usually harmless, the Linux file uploaded hours later or none for this system; 5a.5 takes the newest release that has a match). **Only a run of misses counts:** when the 3 newest releases after the last match all lack a matching file (files renamed, or no longer published for this system), `check` and the TUI show one line, `Zen: no matching file in the last 3 releases`, with "change" to choose again; never a question, in unattended runs only in the summary; never guess silently. Tested: a late upload (nothing shown), three misses in a row (the line).
7. One pure, tunable function over the file names, with table tests from real releases (per-distribution packages among them: projects found in phase 0b).

### Releases and versions (review item 5)

**Which releases count (5a):**
1. Drafts never.
2. Pre-releases (GitHub's flag) off by default; each program can opt in through "change". No global setting.
3. Rolling builds (a tag with no version, e.g. `twilight`, `nightly`) are their own product (4c), never "the newest version" of a normal product.
4. The version comes from the tag, without the product prefix and a leading `v` (`auth-v4.4.27` → `4.4.27`); if the tag gives none, the release title is tried; otherwise the release is skipped.
5. Releases are read newest first (by date), 100 a page; on the first page that has a matching file for the product, the **highest version** among the matching releases is taken (not the first by date: a backport `1.9.5` can be published after `2.0.0`). After 3 pages (300 releases) relup gives up and says so.

**Comparing versions (5b):**
1. Numbers compared part by part as numbers (`1.10` > `1.9`); date versions (`2026.12.01`) the same way.
2. Pre-release words are older than the final: `alpha` < `beta` < `rc` < final. Other letters compare as text after the numbers (`1.25b` < `1.25c`).
3. The version decides the order, not the release date.
4. Never downgrade automatically: if the installed version is newer than the newest release, say so and do nothing.
5. The installed version comes from the package manager for packages (`rpm`, `dpkg`, `pacman`), from `state.json` for single files; both sides are normalised the same way before comparing (rpm `1.2.3~beta1` = tag `v1.2.3-beta.1`), but only where no exact pair is recorded (7d.3): packages relup didn't install (8b), or a recorded package now at another version; where normalising can't decide, 6 asks. Tested: `2:1.2.3-1.fc45` from `v1.2.3` is confirmed, then no update until a newer tag (independent audit, 2026-12-15).
6. Two versions that can't be compared reliably: say so and ask; never guess.
7. The release date is used for: detecting a numbering reset (the "newest" version is much older than releases published after it, e.g. `2024.5` then `1.0`): say so and ask, never get stuck silently; breaking ties (the same version published twice: the newer release wins); showing both dates when asking (point 6); display ("released 3 days ago").
8. One pure function, table tests from real tags, fuzzed (tags come from outside).

**Version control (5c):** all three, per program:
1. **Pin:** hold a program at its installed version; no updates offered. Set through "change"; `check` always shows it ("pinned (2.4.1; 2.5.0 available)"), so it's never forgotten.
2. **Skip one version:** when an update is offered, "skip 2.5.0": that version isn't offered again, the next one is.
3. **Install an older version:** chosen from a list of releases (TUI) or named with `relup pin <program> <version>` (10a), only when asked, with a confirmation; verified like any install; packages downgraded with each system's own tool. Afterwards the program is pinned automatically (so the broken version isn't offered again), and relup says so.

### Verification (review item 6)

**Checksums (6a):**
1. GitHub's digest (SHA-256, given per file by the API) is always checked when present. A mismatch **blocks**, no override.
2. The project's checksum file is checked when the release has one listing the chosen file (`SHA256SUMS`, `file.sha256`, SHA-512 variants). A mismatch **blocks**, no override. MD5 and SHA-1 are ignored, never trusted. A clearsigned checksum file (`SHA256SUMS.asc` holding the text) is read only from its signed text; a file listed twice with different hashes blocks (plan audit, 2026-12-15).
3. A missing digest or checksum file doesn't block on its own; what missing proof means is the policy (6c).
4. Checks run on the file in relup's own temp folder before anything is installed or moved; the checked file is the installed file (no re-download, no gap).
5. The checksum-file parser is fuzzed.
6. The summary shows what was checked ("GitHub digest ✓, SHA256SUMS ✓, signature: none").

**Signatures (6b):** trust a key once, then pin it.
1. Found as a signature file next to the chosen file (`.asc`, `.sig`, `.gpg`; Arch packages' `.sig` included) or as a signed checksum file (`SHA256SUMS.asc`) that lists it. **Signatures inside packages** (an rpm's header signature; deb's rarely used `debsig`) are not checked in 0.5.0 (independent audit, 2026-12-15): Later list; the docs say that "not signed" means relup found no signature it checks, and that a signature inside an rpm isn't checked yet. Nothing changes on screen.
2. Where the key comes from is shown: from outside the release (`keys.openpgp.org` by the signature's fingerprint, or the project's website if the user gives the link; stronger), or a key file in the same release (said plainly: it proves nothing today, it only protects future updates). **Keys without a name** (independent audit, 2026-12-15): `keys.openpgp.org` serves a key without its name and email until the owner confirms the email (Syncthing's release keys, for one), and `go-crypto` refuses a v4 key with no user ID. Such a key adds nothing (no confirmed owner), so it counts as not found there, said only in the verification details (6c.9): relup goes on as when `keys.openpgp.org` has no key (the project's link, if the user gives one, or a key file in the release), and the user sees only the usual label (6c). The docs say that for some projects relup needs the project's key link. Reading them properly: Later list.
3. First use: relup shows the owner as a claim ("claims to be KeePassXC Release <…>"; "email confirmed" only when the key came from `keys.openpgp.org`, which publishes only identities whose email it verified), fingerprint, source and creation date, and asks; no default; the verification details (6c.9) are one key away. Keys are looked up by full fingerprint; when an old signature names only a short key ID, a fetched key is used only if it verifies the signature, and its full fingerprint is pinned. **Declined:** the label is `signature not trusted (checksum ✓)` and the question returns only if the key changes. **A program that starts signing later:** the first-use question at its next update with a person present; unattended runs carry on as before (not signed) with a note. The docs show how to compare the fingerprint with the project's website.
4. Then the key is pinned to the program (on screen and in the docs it's the **trusted key**; "pin" there means only a held version, 5c.1; independent audit, 2026-12-15): its **primary key's fingerprint** in `config.json` (the user's choice); the full public key, kept current (10), in `state.json` (7d). Every later update must be signed by the primary key or by a signing subkey the primary key has certified.
5. **Block, no override:** a bad signature by the pinned key, even next to a good one (it never happens with a real release); no good signature by the pinned key; a key revoked as compromised or with no reason (11); a release published after the key expired (6); a pinned program whose new release has no signature.
6. Pass: **at least one good signature by the pinned key and no bad one by it** (independent audit, 2026-12-15); other signatures in the same file (common while a project changes keys) are ignored and listed in the details. **Expiry:** the signature's own date is chosen by the signer, so a stolen expired key could backdate; GitHub's publication date can't be changed by an account takeover. A release published after the key expired is blocked, whatever date its signature claims; one published while the key was valid passes (with a note if the key has expired since), so older versions (5c.3) still install. A project that extends its key's expiry is picked up by the refresh (10), not blocked.
7. Key change: blocked as in 5; relup explains, shows the new key (and whether the old key signed it), and the user can trust it deliberately, as on first use. Once the release has verified with the new key, **the old key is kept, valid only for releases published before the change** (one date per old key, checked against the publication date, 6c.8), so an older version (5c.3) still installs across a key change. **Forgetting a key** deliberately: "Forget signing key" in "change", a security question showing the fingerprint and what is lost (signatures no longer required), logged (13c); removing and re-adding a program is never the way round a block (plan audit, 2026-12-14).
8. In-process with `go-crypto`'s **`openpgp/v2` API**; the user's GPG keyring is never read or changed. Key and signature parsing fuzzed. **go-crypto checks the signatures, relup applies the date rules** (independent audit, 2026-12-15): go-crypto checks the cryptography (each signature, subkey bindings, its own validity rules) and reports each signature's result separately (`VerifyDetachedSignatureReader`, `SignatureCandidates`); it judges key validity at the signature's own date, which can be backdated. relup's policy function (6c.8) then applies 5, 6 and 11 against the publication date: the key or signing subkey expired before the release was published, revoked as compromised, with no reason or an unknown reason (any date), or revoked as superseded or retired before it was published: block. relup only adds rejections, never overrides one of go-crypto's. Not v1 (`openpgp`): it judges a revocation with no reason as soft, checks only the first signature by a known key, and with `Config.Time` set to the publication date it also rejects every signature made after publishing (common: a release published first, signed files uploaded after).
9. **Signature dates only move forward** (decided in the plan audit, 2026-12-14): a signature covers the file's bytes, not the tag or the file name, so a hijacked account could republish an old signed release under a higher tag (`v9.9.9`) and leave the user stuck on it. The signature's creation date is signed data, so relup records it with the install (7d) and **blocks, no override**, an update whose signature is older than the installed one's, saying why ("signed on 2026-03-02, before the version you have, signed 2026-09-14: it looks like an old release republished"). The same for packages, single files and archives. Not applied when there's nothing to compare (first install, the first signed release of a program) or to an older version the user asked for (5c.3); in both cases the new date is recorded. A blocked release stops that program's update until the user skips that version (5c.2), which offers the next one. A stolen key can sign with any date: that's key refresh and revocation, not this rule.
10. **Refreshing the key** (decided in the plan audit, 2026-12-14): just before installing an update of a program, relup refreshes its key from every source it has: where the key first came from (`keys.openpgp.org` by fingerprint, or the user's link) and a key file in the new release. An update counts only if the primary key itself signed it (new subkeys, new expiry dates, revocations), so any source is safe; relup adds what's new and never drops what it has (a revocation, once seen, stays even if a later source leaves it out). A key without a name from `keys.openpgp.org` (2) is no update from that source. If the refresh fails (offline, key server down), relup goes on with the key it has and the summary says "key not refreshed": blocking would let an outage stop every update. relup's own built-in key (13e) is never fetched; how it rotates is decided with its custody.
11. **Revocation:** a key (or subkey) revoked as compromised, or with no reason given: every signature by it is invalid, whatever its date; updates are blocked and relup says the project reports its key compromised; the way on is a deliberate key change (7). Revoked as superseded or retired: releases **published** before the revocation still count (older versions); new releases need the new key, through 7. Judged by GitHub's publication date, not the signature's date, which the signer chooses (6), as everywhere here (independent audit, 2026-12-15).

**Policy (6c):** like a package manager: checks are silent unless something is wrong; the user is informed by brief labels, not warnings. **The labels say what was proven** (decided in the plan audit, 2026-12-14): GitHub's digest and a checksum file in the same release prove only that this is the file the GitHub account uploaded (no corruption, no tampering on the way), since whoever controls the account uploads both; only a signature by a pinned key shows the file came from the project. So the word "verified" is never used for a file.
1. **Signed** (good signature by the pinned key): install; the summary shows `signed by <key owner>`.
2. **Checksum only** (digest and/or checksum file matched, no signature): install, no warning; the summary shows `not signed (checksum ✓)` as a plain fact (no warning colour, no advice, nothing repeated on updates). No extra question for unsigned packages; the summary shown when a program is added includes its label, so "not signed" is seen when deciding to add it.
3. A signature exists but no key is trusted yet: the first-use question (6b), asked once when adding the program; declined: `signature not trusted (checksum ✓)` (6b.3).
4. **Unverified** (no digest, no checksum, no signature; rare for files uploaded since GitHub added digests (2025); older releases have none (independent audit, 2026-12-15), so an older version with no checksum file or signature asks): the only case that interrupts, with one short question, every time, default no, no setting to turn it off: `No checksum or signature for app-1.2.tar.gz. Install anyway? [y/N]`. Installed after a yes, the label is `not signed, no checksum`.
5. Blocks (mismatch, bad signature, wrong or revoked key, missing signature for a pinned program): short and clear, what failed and that nothing was installed. The only red messages.
6. A pinned key means signatures are required. Immutable releases are shown as a fact (`immutable ✓`), not required.
7. Unattended runs never answer a security question: anything that would ask is skipped and reported.
8. One pure function: the facts (digest, checksum, signature result, pinned key, the signature's date against the installed one's, the key's revocation (and its reason) and expiry against the release's publication date, an old key's cut-off date (6b.7), whether the key was refreshed, immutable) in, block / install / ask out, **with a short reason for each fact** (independent audit, 2026-12-15); every combination tested.
9. **Verification details, only when asked for** (independent audit, 2026-12-15): the screen shows only the short label (1–5); the details list each check and what came of it, from the reasons in 8 ("GitHub digest ✓", "SHA256SUMS ✓", "key sources: keys.openpgp.org: key without a name, not used; release key file: none", "result: signature not trusted"). One view for every case (a key without a name, a key change, a refresh that failed, an expired key), never a prompt, never shown in unattended runs. Shown by `relup info <program>` (so during the alpha too), in the TUI on a program's label (phase 7), and one key away during the first-use question (6b.3).

### Installing (review item 7)

**Single files (7a):**
1. Per user, in `~/.local/bin`: no root, nothing system-wide. (Packages are always system-wide: that's how `dnf`/`apt`/`pacman` work.)
2. No setting for the folder (0.4.x's `BIN_DIR` dropped); one fixed place keeps PATH, removal and existing-copy detection simple.
3. AppImages go there too, as one file named after the command (`~/.local/bin/localsend`), the same name across updates.
4. **Menu entries and icons** for graphical programs, offered as part of the install. **Archives with a `.desktop` file:** a menu entry built from the safe fields of the program's own `.desktop` file (15.4), its start command pointed at `~/.local/bin/<name>`, written to `~/.local/share/applications/`; its icon to `~/.local/share/icons/hicolor/<size>/apps/<name>.png` (or `scalable/…svg`). Refreshed on every update, removed with the program; no icon means the desktop's generic one. **AppImages** (independent audit, 2026-12-15): a plain entry, asked when adding ("Add a menu entry? [Y/n]"; relup can't tell a graphical app from a command-line one without looking inside): the program's name, the generic icon, the start command pointed at `~/.local/bin/<name>`.
5. **AppImages aren't opened in 0.5.0** (independent audit, 2026-12-15): reading their squashfs needed the plan's weakest dependency (CalebQ42/squashfs v1.4.1 brings three more decompressors of untrusted data, among them an untagged 2020 LZO module), plus offset handling, symlinks inside the image, limits and fuzzing, and DwarFS images fail anyway. Only the ELF header in front is read (the FUSE check). Never `--appimage-extract` (that would run the download). Their icons and full menu entries: Later list.
6. Never overwrite a file relup didn't install: an unknown `~/.local/bin/<name>` is an existing copy (item 8).
7. Written next to the destination under a temporary name, then renamed into place: a running program keeps working, a failure leaves no half file, and it stays atomic even when `~/.cache` is on another disk.
8. While both versions are on the user's machine: 0.4.x keeps `~/.local/bin/relup`; the 0.5.0 build under test runs from where it's built (or as `~/.local/bin/relup-next`, for the testing period only); never installed over 0.4.x. At 0.5.0 it takes the normal name.

**Archives (7b):**
1. Formats: `.tar.gz`, `.tar.bz2`, `.zip` (standard library); `.tar.xz`, `.tar.zst` with `github.com/ulikunitz/xz` and `github.com/klauspost/compress/zstd`, reviewed before they're added. Anything else: unsupported, said so.
2. Unpacked in relup's temp folder, confined with `os.Root`: entries leading outside (`../`, absolute paths, symlinks out) rejected; device files rejected; **the archive's file modes ignored**: `0755` for programs and folders, `0644` for everything else (so setuid/setgid never survive, and nothing is group- or world-writable); **hardlinks** only to a file already unpacked inside the same root, written as a copy, otherwise rejected; limits on total size, file count and compression ratio (archive bombs); parsers fuzzed.
3. The program inside: executable files for this machine's processor (checked to be real programs, not just files marked executable). One: chosen. Several: the one matching the program's name preferred; asked only when unclear (`app` and `app-helper`). Remembered as a pattern for future releases (as in 4d).
4. **One program or a whole folder:** a program with only docs or a licence beside it: just the program into `~/.local/bin`. A program that needs its folder (libraries, resources): the whole folder to `~/.local/share/relup/apps/<name>-<version>/`, with `~/.local/bin/<name>` a link to the program inside. Updates unpack the new version's folder, switch the link by a rename (a non-empty folder can't be swapped in one step, a link can), then remove the old folder (plan audit, 2026-12-15); removal deletes it. **Never under a running program** (independent audit, 2026-12-15; a running browser or Electron app keeps opening files, helpers and new windows' processes from its folder): the old folder is deleted only when none of the user's processes runs a program inside it (`/proc/<pid>/exe`, as 11a.5); otherwise it's recorded in `state.json` as "old, to remove" (checked like every recorded path, 15.3) and a later run deletes it once nothing runs from it. Nothing extra on screen (11a.5's "restart Zen to use …" covers it). Tested with a fake process running from the old folder. **The link in `~/.local/bin`:** shell launchers that find their files from `dirname "$0"` break through a symlink; checked in phase 0b with real archives (Zen, an Electron app); fallback: a two-line wrapper script (`exec "<folder>/<program>" "$@"`) written from validated names. Menu entry and icon from the archive (7a).
5. The command name comes from the program's file name; changeable through "change".

**Packages (7c):** relup keeps the whole screen; the package tool works behind it, consistent on every system.
1. The checked file is handed to the system's tool by its local path:

   | System | Install or update | Older version (5c) | Remove |
   |---|---|---|---|
   | Fedora | `dnf install ./app.rpm` | `dnf downgrade ./app.rpm` | `dnf remove <package>` |
   | Debian, Ubuntu, Mint | `apt-get install ./app.deb` | the same, with `--allow-downgrades` | `apt-get remove <package>` |
   | Arch | `pacman -U app.pkg.tar.zst` | the same | `pacman -R <package>` |

   The real run answers the tool's question with `dnf -y`, `apt-get -y`, `pacman --noconfirm` (never `pacman -y`: that means refresh). `apt-get`, not `apt`, whose command line isn't stable for scripts. Every tool relup parses runs with `LC_ALL=C.UTF-8`, passed explicitly through the root tool (`sudo env LC_ALL=C.UTF-8 dnf …`), in the fixed environment of 15.1; what the user sees is relup's own text.

2. **Plan first** (judged and checked: decided in the plan audit, 2026-12-14): relup asks the tool what it would do (a dry run: dnf's saved transaction (below), `apt-get install -s`, `pacman -U --print`), parses it into one list of changes (install, upgrade, downgrade, remove, replace/obsolete; package; where it comes from) and shows it in its own interface ("also installs: libsecret (1 MB)", "also upgrades: …"): one question, the same on every system.
   - **Allowed:** the program itself, installed or upgraded, under its recorded package name (5), downgraded only when the user asked for an older version (5c.3); new dependencies from the system's repositories; upgrades of installed packages from the system's repositories, **except on Arch** (independent audit, 2026-12-15): Arch supports only whole-system upgrades, so a library upgraded alone (a partial upgrade) can break other programs; there any upgrade of an installed package blocks with `Update your system first: sudo pacman -Syu`. Table-tested: the same plan with an upgrade, blocked on Arch, allowed on Fedora.
   - **Blocked, no override, explained:** anything removed; anything replaced or obsoleted (a release package with `Obsoletes: sudo`), **except** this program's own recorded package replaced by the new name the user just accepted (5; a project renaming its package; independent audit, 2026-12-15: dnf shows it obsoleted, apt removed; pacman's conflict question is answered no under `--noconfirm`, so if phase 0b confirms it relup says `Remove the old package first: sudo pacman -R foo`; afterwards the record holds the new name, 7d.3; tested: the recorded package obsoleted after the question, allowed; any other, blocked); any other package downgraded; anything but the program itself coming from the downloaded file.
   - One pure function over the parsed plan, table-tested. The plan parsers are tested against real output (phase 0b) and fuzzed.
   - **The real run uses the same information as the plan** (independent audit, 2026-12-15; this replaces "dnf runs both with `--cacheonly`": `--cacheonly` also forbids downloading packages, and dnf removes packages after installing them, so a new dependency would fail; and a non-root dnf reads its own cache in `~/.cache/libdnf5`, not root's, so the plan was judged on other data than the real run used):
     - **dnf: save the plan, then run exactly it** (if phase 0b confirms it). The plan is made without root on root's package lists, read-only: `dnf install --store=<folder>` with `--setopt=cachedir=<dnf's system cache folder>` (read from dnf's settings, not hard-coded) and `--setopt=cacheonly=metadata`. dnf downloads every package into the folder and writes `transaction.json`, which relup parses (structured data, no text parser) and judges. The real run is `dnf replay <folder>` as root: exactly those operations, and it fails on any difference. Downloads happen before any root prompt, so a missing package fails early. Replay must check the repository packages' signatures as an ordinary dnf install does (phase 0b); if it doesn't, the fallback below is used. (That the folder is the user's is out of scope: threat model, §1.)
     - **dnf fallback**, if phase 0b rules that out: the dry run `dnf install --assumeno -C` on root's package lists (`--setopt=cachedir=` as above), the real run with `--setopt=cacheonly=metadata` (packages may be downloaded, package lists are never refreshed).
     - **apt and pacman** keep one system-wide package list, which the dry run and the real run both read; `apt-get` and `pacman -U` don't refresh it by themselves and relup never asks them to.
     - **Out-of-date package lists** (all systems): relup never refreshes them (that changes the system and needs another root prompt). Fedora's `updates` repository keeps only the newest builds, so old lists can name a dependency that's gone: when a package can't be found or downloaded, relup says so plainly and names the command to run (`sudo dnf makecache`, `sudo apt-get update`; on Arch `sudo pacman -Syu`, as for partial upgrades above).
   - **Checked afterwards** on every system (15.7), because without a replay the tool's own guarantee doesn't exist (`-y` accepts whatever it resolves at run time): the installed packages and versions before and after (`rpm -qa`, `dpkg-query -W`, `pacman -Q`) are compared with the plan; any difference is reported loudly and logged (it can't be undone, but it's never unnoticed), worded for the other likely cause: "Not in the plan: libfoo upgraded (another package tool may have run at the same time)", details in the log (independent audit, 2026-12-15). The precise check (each tool's record of this one transaction: dnf history, apt's `history.log`, `pacman.log`) is on the Later list.
3. **Output captured:** nothing from the tool is printed to the terminal. relup shows its own progress, the same steps on every system: Downloading → Verifying → Installing → Finishing (exact for relup's own work; for installing, "Installing Bitwarden (dnf)…" with a spinner (plan audit, 2026-12-15): exact progress would need three more parsers of tool output; it can come with PackageKit). On failure: a short message, and the full output saved to a log, viewable in the interface.
4. **Root:** relup briefly hands the screen to the system's own prompt (`sudo`/`doas` in the terminal, `run0` usually the desktop's dialog), then takes it back; relup never handles the password. Only the real install or remove needs root (dry runs and package lists don't): one call per package (plan audit, 2026-12-15). **Asked up front, then never during the real run** (independent audit, 2026-12-15; a program outside the terminal's foreground process group (11) is stopped by the kernel if it reads the terminal, so it can't prompt there): `sudo -v` once, in the foreground, then `sudo -n` for each call; `doas true`, then `doas -n` (needs `persist` in `doas.conf`; the docs recommend it); `run0 true`, then `run0 --no-ask-password` (works only if polkit keeps the authorization for a new run0 process: phase 0b). If it has run out, the prompt is shown again, up front. **Fallback** where the root tool can't keep it (doas without `persist`; run0 if polkit doesn't): the real run goes in the foreground with the terminal as its input, so the prompt works, one per package, the screen handed over each time; Ctrl-C then reaches the tool, and relup relies on rpm, dpkg and pacman stopping only where it's safe (11, phase 0b); relup still finishes the step and writes its record. Not batched into one tool call: that would blur which program failed.
   **Another package tool running** (independent audit, 2026-12-15; Ubuntu's daily unattended-upgrades, PackageKit): every tool waits up to 10 minutes, with "Waiting for another package tool…" on screen; Ctrl-C stops waiting (11). apt: `-o DPkg::Lock::Timeout=600`; dnf waits by itself; pacman has no wait option, so relup retries while the error is the lock, and after 10 minutes says "pacman's database is locked; if no pacman is running, remove /var/lib/pacman/db.lck" (never deleted by relup). **Tools that would ask** (plan audit, 2026-12-15): every package tool runs with its input closed, so it can't wait for an answer; while it runs the screen shows "Installing (dnf)…", no time limit. apt with `DEBIAN_FRONTEND=noninteractive` and `-o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold` (the user's changed config files kept, the new default saved beside them as `.dpkg-dist`); rpm and pacman do the same silently (`.rpmnew`, `.pacnew`); pacman's conflict question defaults to no under `--noconfirm`, which stops the install (phase 0b).
5. The package name and **version** (epoch, version, release; independent audit, 2026-12-15) are read from the file before the plan (`rpm -qp`, `dpkg-deb -f`, `pacman -Qip`) and recorded at the first install. A repository package with that name already installed: leave it alone ("Programs already installed by a package manager"). On an update the name must equal the recorded one; a changed name is a security question with no default.
6. relup never changes the system's trust settings (relup never imports keys itself; dnf may import a key configured for a repository as part of its normal install under `-y`: that's dnf's trust flow, set up by whoever added the repository (phase 0b; independent audit, 2026-12-15); never a switch that turns off the tool's checks (plan audit, 2026-12-15); if the system's own settings refuse a local file (dnf's `localpkg_gpgcheck`), relup says so and stops).
7. Unattended runs never install packages; they report what's available.
8. Packages that add their own repository (a file into `/etc/yum.repos.d/` or `/etc/apt/sources.list.d/`): found in the package's file list before installing (many vendors add it from an install script instead, which this misses: the real safety net is 8b.6's check on every run that a repository now provides the package; independent audit, 2026-12-15) and said plainly ("after installing, dnf will keep it up to date"); after installing, the program becomes watch only, changeable through "change".
9. **One adapter per tool** (dnf, apt, pacman) behind one interface, so a PackageKit adapter can be added later (Later list) without changing anything above it: progress is reported as events (step; percentage or unknown); getting root belongs to the adapter (PackageKit would use polkit); plan, install, remove, errors and log have the same shape for every adapter.
10. **Said plainly in the docs:** installing a package runs its install scripts as root; that's normal for packages, and why a signature matters most here.
11. **The tool is never killed** (9a.3): its real run isn't tied to the context that Ctrl-C cancels (`exec.CommandContext` would kill it), and it runs in its own process group, so the terminal's Ctrl-C doesn't reach it either (except in 4's fallback, where the root tool must prompt in the foreground). A second Ctrl-C (for a hang, e.g. dnf waiting for another dnf's lock) asks the tool to stop with SIGINT through the root tool, and relup reports what happened; rpm, dpkg and pacman protect their own transactions, stopping only where it's safe. Never SIGKILL. Where the root tool can't pass the signal on (phase 0b), the second Ctrl-C only stops relup waiting and says the tool is still running.

**Install records (7d):** in `state.json`, per program, the current install only:
1. What: version, release, source file, kind (package, single file, AppImage, folder).
2. Every path relup put on disk (program, folder, link, menu entry, icon, man pages, completions). Removal deletes exactly these; this record, not the history (13c), is what removal uses; nothing else is ever touched.
3. Packages: the package name, and the package version with the tag it came from (independent audit, 2026-12-15: while the package manager reports that version, the installed tag is known exactly and tags compare with tags, no normalising, 5b.5); the package manager stays the truth for version and files.
4. Single files: the SHA-256 of what was installed. Before an update: unchanged, update silently; changed (replaced by the user or another tool), ask before overwriting. **Updated itself first** (independent audit, 2026-12-15; Electron AppImages, `yt-dlp -U`, `rclone selfupdate`, and 0.4.x while both are tested): before asking, the file's SHA-256 is compared with the digests of the project's recent releases (as 8a.3). A match with a release newer than the record: that release is verified against the file on disk by the normal rules (6b, 6c: pinned key, signature dates); if it passes, the new version is recorded, nothing on screen; if not, the question. A match with an older release, or none: the question, now a real case. Single files and AppImages only (archives can't be recognised, 8a.3). Tested: self-updated (recorded), changed to an unknown file (asked).
5. How it was verified: the level (signed, checksum only, none as answered; shown with the labels of 6c) and the key fingerprint if signed, with the signature's creation date (6b.9) and the program's current public key, refreshed and merged (6b.10); shown in the program's details.
6. When: the install time.
7. No history (rollback is on the Later list; the format version (2a) makes adding it safe).
8. Written only after a successful install, safely (temp file, then rename); a failed install leaves the previous record unchanged.
9. **A pending entry against crashes** (independent audit, 2026-12-15; deferring Ctrl-C doesn't cover a crash, `kill -9`, the out-of-memory killer or a power cut): before a change step, relup writes into `state.json` what it's about to do (program, new version, the expected SHA-256 or package version; or a removal) and clears it with the record. At the next start, under the lock, a pending entry is settled without asking: the file or package matches what was expected → recorded; it matches the old record → dropped; neither → the normal "changed since" question (4), now a real case; a pending removal whose files are gone → the record removed. Settling is logged in the history (13c), nothing on screen. Tested: a crash after the rename and before the record (recorded), and before the rename (dropped).

### Existing copies (review item 8)

**Single files installed by hand (8a):**
1. Looked for when adding: the command on PATH, and AppImages in the usual places (`~/Applications`, `~/.local/bin`). Each one found is checked with the package manager first; if a package owns it, the §1 rules apply.
2. **The user can point to it:** when nothing is found, the add screen also offers to choose its location (a path field and a file browser in the TUI; wording to be settled in phase 7), besides "not installed". relup checks the choice: it exists; it's a program, an AppImage, or a program in a folder; no package owns it.
3. The version is recognised without running it: its SHA-256 against the digests of the project's recent releases ("installed: 1.2.0 (recognised)"); no match: "version unknown", and the first update installs the newest. Only when the release file is the program itself (a single file, an AppImage); programs shipped in archives are always "version unknown" (downloading old archives to compare would cost too much) (plan audit, 2026-12-15).
4. In `~/.local/bin`: adopted in place (recorded with its checksum; updated there). **Except what another tool manages** (independent audit, 2026-12-15): a symlink relup didn't record, or a script whose `#!` points outside `/usr/bin` and `/bin` (pipx and `uv tool` launchers point into a virtual environment): tracked as watch only, never overwritten; the add summary says "managed by another tool: watch only". Tested with a pipx-style launcher.
5. **Elsewhere** (found or chosen): tracked in place. On the first update relup asks: replace it where it is, or install the new version in relup's location (`~/.local/bin`, then offering to delete the old copy). **The answer is remembered per program**, changeable through "change".
6. Replacing in place only where the user can write without root (single files never need root, 7a). In a system folder (e.g. `/usr/local/bin`), only relup's location is offered, and the command to delete the old copy is shown, never run.
7. If the old copy would still win (earlier in PATH), relup says so (checked, not assumed). Menu entries pointing to an old copy are mentioned, never edited.
8. Nothing is moved, replaced or deleted without asking.

**Packages installed from a downloaded file (8b):** known to the package manager, but no repository provides them, so nothing else updates them (e.g. rpm programs installed from downloaded files, such as 0.4.x's).
1. Detected: Fedora, `dnf` origin `@commandline`; Debian, Ubuntu, Mint, `apt-cache policy` lists no repository, only the local install; Arch, `pacman -Qm` (foreign; AUR builds look the same, point 3).
2. Confirmed as this project's package by the package name read from the release's package file (after downloading and verifying it); a similar-looking name isn't enough.
3. **Arch:** a foreign package may be the GitHub file or an AUR build; relup doesn't try to tell them apart (plan audit, 2026-12-15). The take-over question (4) says plainly that it may come from the AUR, where a helper would update it, and offers watch only; no default.
4. Take-over is offered once, when adding: "Bitwarden 2026.11.0 was installed from a downloaded file; no repository updates it. Let relup keep it up to date?" **No default** (plan audit, 2026-12-14): a look-alike repository whose package claims the same name must not take over the real one by Enter; the user is present when adding anyway. Not answered by `--yes`: not taken over, and reported.
5. Taken over: treated exactly like a package relup installed (updates and removal through the tool (7c), the version from the package manager).
6. Checked on every run: if a repository later provides the package, the §1 rules apply (leave alone, hand-over, watch only), and relup says so.
7. Declined: left alone; can be tracked as watch only.

### Questions and unattended use (review item 9)

**Rules for every question (9a):**
1. Two kinds. **Security questions**, never answered automatically: trusting a key or a new key (6b), installing an unverified file (6c), overwriting a file changed since relup installed it (7d), deleting an old copy (8a), taking over a package installed from a file (8b.4), a repository whose owner changed (4a), forgetting a signing key (6b.7). **Ordinary questions:** everything else (which product, which file, confirming an update). Choosing a search result is ordinary but always needs a person (4a.4).
2. A visible default where one is safe, chosen by Enter, and it is always the safe answer: pressing Enter repeatedly never does anything risky. Otherwise no default (trusting a key, picking a search result, take-over), and Enter only shows a hint (plan audit, 2026-12-15).
3. A way out of every question: Esc (or `q`) cancels the whole action cleanly, nothing half-done, back where it started. **Ctrl-C** (decided in the plan audit, 2026-12-14) depends on the kind of work:
   - **Waiting** (lookups, downloads, verifying, questions): stops at once; the temp folder is removed; exit `130`.
   - **A change step** (from the first change on disk until relup's record of it is written: a package tool's real run; putting a single file or folder in place, with its menu entry; removing a program; relup replacing itself (13e.6)): Ctrl-C is **deferred**. relup shows "Finishing installing Bitwarden, then stopping", completes the step, writes the record and stops before the next one; exit `130`. No step is left half-done and nothing is installed without its record. A second Ctrl-C during a package tool's run: 7c.11.
   - SIGTERM (a script or systemd stopping relup) and SIGHUP (the terminal closed) are handled like Ctrl-C; with no terminal, the outcome goes to the log only. Exit codes by the shell's convention, 128 + the signal: `130` Ctrl-C, `143` SIGTERM, `129` SIGHUP (independent audit, 2026-12-15).
4. "Yes to all" only when updating several programs, and only for ordinary questions; security questions are still asked one by one.
5. No person present (a script, no terminal, a future scheduled check): ordinary questions take their default; a question without a default is treated like a security question; security questions aren't asked, that program is skipped and reported; the exit code tells a script something was skipped; packages aren't installed at all (7c).
6. Questions up front where possible: "update all" collects every question first, then does the work without interrupting.

**Unattended runs and reporting (9b):** scripts mainly automate updating programs already set up and verified; anything needing a person is skipped and logged.
1. No person present: no terminal for input or output (a pipe, a script, a scheduled job), detected by relup itself.
2. `--yes` answers ordinary questions with yes (like `apt -y`), for scripts. Never security questions (those programs are skipped and reported); packages still aren't installed unattended (root needs a person).
3. While working: in the TUI, progress bars per program and step (7c) and a live list (done, working, waiting, skipped); in plain output (piped), one line per step, no bars, animation or colour. Errors to stderr, results to stdout (clig.dev).
4. Always a summary at the end: updated (old → new version, verification label), skipped (and why, e.g. "needs your answer: new signing key"), failed (short reason, where the log is). The exit code reflects the worst outcome (fine, skipped, failed); exact codes in item 10.

### Commands and output (review item 10)

**Commands (10a):** `relup` alone opens the TUI (in a terminal; without one, short help). The commands serve scripts, quick tasks and the time before the TUI; each does one thing on the same core as the TUI; clig.dev (`--help` everywhere, flags `--word-word`).

| Command | What it does |
|---|---|
| `relup` | the TUI (in a terminal); otherwise short help |
| `relup add <anything>` | adds a program: a link, `owner/repo` or a name (4a); asks its questions, then offers to install |
| `relup list` | tracked programs: installed and newest version, status (pinned, watch only…), verification label |
| `relup check` | asks GitHub what's new; changes nothing |
| `relup update [program…]` | updates the named programs, or all; never relup itself |
| `relup remove <program>` | removes a program and everything relup installed for it |
| `relup pin <program> [version]`, `relup unpin <program>` | holds or releases a program's version (5c); with a version, installs that version first (verified like any install, after a confirmation) and holds it there (5c.3) |
| `relup skip <program> <version>` | skips one version (5c) |
| `relup log [program]` | the history (13c) |
| `relup changelog` | relup's own changelog, built in (13e) |
| `relup info [program]` | everything about one program: location, file pattern, pinned key, verification level and its details (6c.9), last install; without a program, the system check (13a.5) |
| `relup token set`, `relup token remove` | the GitHub token, hidden input (3a) |
| `relup self-update` | updates relup itself: only a release signed by the built-in key; refuses (and names the tool) if a package manager installed relup; details in item 13 (F11) |
| `relup --version`, `relup --help` | the usual |

- Programs are named by their short name (`localsend`) or `owner/repo`.
- Global flags: `--yes` (9b), `--no-color` (as well as `NO_COLOR`), `--quiet` (only errors and the final summary), `--debug` (decision trace into the run details, 13c).
- **Flags go anywhere** (decided in the plan audit, 2026-12-14): `relup update --yes localsend` = `relup update localsend --yes` (clig.dev). The standard `flag` package stops at the first argument, so the command switch parses again after each one (a small loop, no library); `--` ends the flags. The global flags work before or after the command: every command's flag set registers them through one shared helper. `--version` means only relup's own version. Tests cover every position.
- `check`, `list` and the TUI say when a new relup exists ("relup 0.5.1 is available: run `relup self-update`").
- Per-program choices in "change" not covered above (product, file, pre-releases, location, take-over, watch only, the command name, forgetting a key) go through **`relup change <program>`** (independent audit, 2026-12-15; otherwise a key change or a wrong file would be stuck for the whole alpha): the program's choices as a numbered list, each the same question the TUI asks later, on the same core function; security choices stay security questions (no default, never with `--yes`, logged). Interactive only, no flags; a flag for scripts is added when a script needs one. The TUI's change screen (phase 7) uses the same core.

**Exit codes, output for scripts, colour (10b):**

| Code | Meaning |
|---|---|
| `0` | success, or nothing to do |
| `1` | something failed (the summary says what) |
| `2` | wrong usage (unknown command, bad flag, missing argument) |
| `3` | finished, but something was skipped because it needs a person (9a) |
| `4` | `check` only: updates are available (`relup check \|\| …`, like `dnf check-update`) |
| `130`, `143`, `129` | stopped with Ctrl-C, SIGTERM, SIGHUP (9a.3) |

Several outcomes in one run: the first in this order wins (plan audit, 2026-12-15): `130` > `1` > `3` > `4` > `0`. `relup` with no command and no terminal shows short help with exit `2` (a script expecting the TUI got nothing).
- In a terminal: readable, aligned tables, colour where helpful. Piped: `list` and `check` print one program per line, tab-separated fields, no header, no colour; the field order is documented and stable within 0.5.x. Messages and errors to stderr.
- Colour only to a terminal, without `NO_COLOR`, `--no-color` or `TERM=dumb`. Never the only signal (`✓ signed`, `✗ failed`, `skipped`). Red only for failures and blocks.

### Updating (review item 11)

**The update flow (11a):**
1. Opening the TUI checks automatically (free for unchanged answers with a token; without one, answers younger than an hour are reused, 3b.1). Plain commands check only when asked.
2. "Update all" in three stages: questions first (9a); then every file downloaded and verified, nothing installed yet (a program failing verification is dropped from the run and reported, the others continue); then installing: single files and folders (no root), then packages one after another, after one password moment (7c). Ctrl-C while installing finishes the current program and stops (9a.3); the rest show as "not done (stopped)" in the summary.
3. Each program on its own: one failure never stops the rest or leaves a program half-updated (single file: the old stays until the new is renamed in; folder: new in place first, then the old removed; package: **one transaction per package**).
4. **A failed dependency fails the program:** a package dependency that can't be installed fails that transaction; a single file's missing library means the new version isn't installed, since it wouldn't run. Either way: marked failed, the old version stays, the cause logged, and the summary says which dependency ("Bitwarden: dependency libsecret couldn't be installed"; for a single file, the missing library and the command, below).
5. Running programs: relup sees which updated programs are running and says "restart LocalSend to use 1.17.1"; it never closes anything. How (plan audit, 2026-12-15): the user's own processes only; plain programs by `/proc/<pid>/exe`; AppImages by the `APPIMAGE` variable in `/proc/<pid>/environ` (their `exe` points into a temporary mount). Phase 0b.
6. The summary (9b): updated, skipped, failed.

### Removing (review item 12)

**Removing a program (12a):**
1. Two choices, asked once: "Uninstall and stop tracking" or "Stop tracking, leave it installed". Default: cancel; `--yes` works for single files (removing is a deliberate command). Packages aren't removed with nobody present (root needs a person): skipped and reported, exit `3` (plan audit, 2026-12-15).
2. Uninstalling removes exactly what relup recorded (7d): program or folder, link, menu entry, icon; nothing else. A folder app's folder goes only when nothing runs from it (7b.4); the link and menu entry go at once. Packages through the tool, with its plan shown first (7c), since it may also remove packages that depend on it. Libraries installed for a single file through the TUI stay (§1).
3. A copy tracked in place that relup didn't install (8a): deleting it is a security question (default no).
4. The pinned key, the program's config and its record go with it; cached GitHub answers expire on their own (3b).
5. **Leftover data (F10): listed, never deleted** (independent audit, 2026-12-15; this replaces deleting it after a warning: the folders are found by guessing names, and one can belong to another copy of the same program that stays installed, e.g. the distribution's `keepassxc` package uses the same `~/.config/keepassxc`). After uninstalling, relup lists folders named after the program (command, repository, product name, the app ID from its menu entry) in `~/.config`, `~/.local/share`, `~/.local/state`, `~/.cache`, with paths and sizes ("Data that may belong to KeePassXC: ~/.config/keepassxc (2 MB)"); deleting is left to the user. Never relup's own folders. Nothing found: nothing shown. Deleting with certainty: Later list.
6. Watch-only programs just stop being tracked.

### Planned features (review item 13)

**First run (13a, F4):** a welcome, no wizard (there are almost no settings to ask about).
1. The first time the TUI opens with nothing tracked: one sentence on what relup does, a prominent "Add your first program" (the search, 4a), and a short line on the optional GitHub token (`relup token set` and its how-to).
2. Problems shown on it, only if there are any: `~/.local/bin` not on PATH (with the fix), no `sudo`/`doas`/`run0` (packages can't be installed), the Ubuntu AppImage note if it applies.
3. No questions before starting. Files are created on first save; opening relup writes no config or state (the self-check and the automatic check write only the cache; independent audit, 2026-12-15).
4. Scripts and plain commands see no welcome.
5. The same checks are available any time as a **system check** (in the TUI, and `relup info` without a program).

**Restore defaults (13b, F5): dropped**, and with it "use default" (no settings yet, 2a; independent audit, 2026-12-15). A damaged config keeps its reset (2a), and the previous good copy is kept (2b). If settings grow, a `relup config reset` (backup first, asks) can be added then.

**Logging (13c, F7):**
1. **History** (`~/.local/state/relup/history.jsonl`, JSON lines, the last 12 months): one entry per event: time, program, what happened (installed, updated, removed, failed, skipped, key trusted, key changed, take-over), versions (old → new), verification label, a short reason for failures and skips; **the method** (package via `dnf`/`apt`/`pacman`, single file, AppImage, folder, adopted in place, taken over) and **every path created, replaced or deleted** (program, folder, link, menu entry, icon; package name and the extra packages the tool installed or removed; old copies deleted). A folder app is logged as its folder, not its contents. It survives uninstalling: a record of every change relup made in the last 12 months.
2. **Run details** (`~/.local/state/relup/runs/<time>.log`, plain text, the last 30 runs that changed something): the package tool's captured output, errors in full, the files downloaded and checked. Opened by "show details" after a failure.
3. **`--debug`**: adds the decision trace to that run's details: why a file was chosen (4d), why a result ranked first (4b), product detection (4c), GitHub requests and cache hits, policy decisions (6c). Never on screen, never by default.
4. Read with `relup log` (`relup log <program>` for one) and the TUI's history view.
5. Never logged, even with `--debug`: the token or anything secret. Outside text cleaned before it's written (15.6).
6. Old entries removed automatically; no setting for how much is logged.
7. Tests can check history entries (the paths and method an install used).

**Parallel lookups (13d, F8):** the time is spent waiting on the network, so a loop isn't enough here.
1. Network lookups (checking programs for updates; a search's per-result checks, 4b) run **up to 4 at once**: one named constant, passed in to the one function that runs lookups, never assumed elsewhere. Tuning means changing the constant; a setting could be added later (a new `config.json` field, missing means the default) without changing that function. No setting now.
2. Results always in a fixed order (the program list, or the ranking), never arrival order.
3. Cache-safe: each saved answer is its own file, written safely (temp file, then rename).
4. Downloads one at a time (bandwidth is the limit, not waiting).
5. The same number of requests, just sooner; Ctrl-C stops all of them (through `context`). `--debug` records how long lookups took.
6. Standard library only.

**Self-update and offline mode (13e, F11):** relup's self-update is separate from how it tracks other programs. **Offered, never forced** (independent audit, 2026-12-15; this replaces "every newer release is required": for one user who publishes the releases a notice does the same, while forcing let a broken release block all work and, under `--yes`, installed a new relup with nobody watching).
1. **A notice, not a requirement:** `check`, `list` and the TUI say when a newer relup exists ("relup 0.5.1 is available: run `relup self-update`", 10a); no optional or security labels.
2. **TUI:** the self-check is the first thing at start-up; an update is one key (never a default answer); after updating, the TUI restarts itself in place with the same arguments (`syscall.Exec`, 2b); no loop guard is needed, since nothing forces a re-check.
3. **Commands** never check or update relup on their own; `relup self-update` does it, with a person present (it's never run by `--yes` or a script).
4. **Unattended runs** never update relup; the notice goes into their summary.
5. **Verification, refused with no override if anything is missing:** `SHA256SUMS` and `SHA256SUMS.asc` signed by the user's key, **whose public key is built in** (no keyserver; relup never creates keys: the user creates the release key once and signs each release; the built-in key is pinned by its primary fingerprint, and an updated public key in the release is merged as in 6b.10, in memory only for that one check and not stored, since the new binary carries the new key (independent audit, 2026-12-15)); relup's binary listed with a matching checksum, **its file name carrying the release's version** (`relup-0.5.1-linux-amd64`): the version in the name must equal the tag's version and be newer than the running one, so an old signed `SHA256SUMS` can't be republished under a new tag (6b.9's case; relup can't use 6b.9 itself, since it's signed after it's built); GitHub's digest too when present; immutable shown as a fact. **A release that fails verification doesn't count** (a publishing mistake, or an attack such as a hijacked GitHub account): that update is refused, the current version stays, a loud warning, logged; **other tasks carry on** (blocking would let an attacker stop relup).
6. **Replacing itself** (one change step, 9a.3: Ctrl-C is deferred until it's done): the new file next to the running one, the old one kept as a backup; renamed into place; the new binary run once (`--version`), which must print exactly the expected version; if not, the old one is restored and the user told; otherwise the backup removed. Never a downgrade. Logged in the history (13c). It updates the file it runs from: not writable without root, say so and stop (no root for itself); owned by a package manager, refuse and name the tool.
7. **After restarting from a self-update, the new version's changelog is shown, dismissible** (the TUI shows it once; with commands the summary says how to see it, `relup changelog`). The changelog is built into the binary, so it's covered by the signature and available offline; it shows every entry between the old and the new version.
8. **Offline mode:** the TUI shows one status line and greys out what needs the network, with the reason: no internet ("Offline"); GitHub not responding; the rate limit reached, with a countdown to the reset (GitHub reports it). Still available: browsing, `list`, `info`, `log`, pin/unpin/skip, and **remove** (it downloads nothing). Unavailable: search/add, check, update, self-update. Everything re-enables by itself when the connection returns or the limit resets. When the self-check can't be made for these reasons, relup proceeds in offline mode instead of blocking.
9. **Development builds** (not built from an exact release tag, §8) skip the self-check: recognised by a pseudo-version (`v0.5.0-alpha.1.0.20261215…-abcdef…`), `+dirty` or `(devel)` in `Main.Version`, which otherwise look like valid versions newer than the release; self-update says "development build" and does nothing (independent audit, 2026-12-15).
10. **Testing:** automated tests against a fake GitHub (`httptest`) with releases signed by a test key made in the test (newer release, bad signature, wrong key, missing `.asc`, a new binary that won't start, the TUI's restart in place); the code receives the current version, public key and GitHub address as inputs. A separate test build (a Go build tag) accepts a local fake server and a test key for trying it by hand; **release builds can never be pointed elsewhere** (GitHub's address and the key are fixed at compile time). The real test: pre-release to pre-release on the user's machine.
11. **Pre-releases:** a pre-release build is offered the newest pre-release or final; a final build only finals. **Self-update is in alpha.1** (decided 2026-12-13): built in phase 5, next to the signing key, so it's tested in real use for the whole alpha and beta period. alpha.1 is installed by hand; every later pre-release and 0.5.0 arrive by self-update.

**Man pages and shell completions (13f):** installed automatically when an archive contains them, in the standard user places: `~/.local/share/man/man1/`, `~/.local/share/bash-completion/completions/`, `~/.local/share/zsh/site-functions/`, `~/.local/share/fish/vendor_completions.d/`. Recorded, refreshed on update, removed (7d, 12a) and logged (13c). Recognised by the usual names and folders (`*.1`, `complete/`, `completions/`, `_app`, `app.fish`) in a small tunable function. **Only files named after the program's own command** (plan audit, 2026-12-15): completions `<cmd>`, `<cmd>.bash`, `_<cmd>`, `<cmd>.fish`; man pages `<cmd>.1` and `<cmd>-*.1`; anything else ignored (shells load the user's completions first, so a `completions/sudo` would run the release's code on `sudo <Tab>`). Nothing else from an archive is installed and no scripts are run. If zsh doesn't search that folder, the system check (13a) says how to add it. No per-program folder for extra files: the standard places work everywhere without setup.

### The Later list (review item 14)

- **In 0.5.0: release notes before updating.** GitHub sends them with the release info relup already fetches (no extra request): shown on the update screen in the TUI ("what's new", collapsible) and in `relup info`, cleaned of control characters like all GitHub text.
- **Later (after 0.5.0):** scheduled checks with a notification (a systemd user timer and desktop notifications; the groundwork is decided: 9b, 10b); rollback ("an older version + pin" (5c) covers the need; true rollback needs history in `state.json`, left out in 7d); export/import of the setup (easy with the versioned JSON config); minisign (when a tracked program needs it; 6c has room); **deleting a removed program's data, only with certainty** (a way to know exactly which files and folders belong to the program, such as the program declaring its paths or relup recording what it creates; until then leftover data is only listed, 12a.5); **AppImage icons and full menu entries** (a squashfs reader, the library chosen then; 7a.5); **checking a package change against the tool's own record** of that one transaction (dnf history, apt's `history.log`, `pacman.log`) instead of before/after package lists, if other tools running at the same time turn out to cause false reports (7c.2); **signatures inside rpm packages** (checked in-process or with `rpmkeys` against the pinned key; moves up if a tracked program needs it; 6b.1); **proxy support** (relup's own requests and the package tools' downloads through `https_proxy` and the like; dropped from the fixed environment for now, 15.1; independent audit, 2026-12-15); **keys without a name from `keys.openpgp.org`** (read properly, mainly to catch revocations; needs key-validity code of our own or a change to `go-crypto`; independent audit, 2026-12-15); the PackageKit adapter (7c).
- **No second release source** (GitLab and others) for 0.5.0: confirmed. Every decision is GitHub-shaped (API, digests, immutable releases).

### Safety rules (review item 15)

Bash's safety lessons checked against items 1–14; these close the gaps:
1. **Names from GitHub are validated before reaching a path or URL:** `owner/repo`, product names, command names, icon names, app IDs: no `/`, `..`, leading `-`, control characters, or empty names. **Names reaching a command line** (plan audit, 2026-12-15): downloads are saved under names relup chooses (`download.rpm`) and tools get absolute paths; package names (from a file's header) and library names (from `DT_NEEDED`) are checked against strict patterns before any command, with `--` before them where the tool accepts it. **A fixed environment for every program relup runs** (independent audit, 2026-12-15): built from a short allow-list, never from relup's own environment: `PATH=/usr/bin:/usr/sbin`, `LC_ALL=C.UTF-8`, `HOME`, `TERM` only for steps that hand the terminal to `sudo` or `doas`, `DEBIAN_FRONTEND=noninteractive` for apt (7c.4); a variable a tool is shown to need (phase 0b) is added by name. Everything else is dropped: `GITHUB_TOKEN` (3a: the token reaches only `api.github.com`), `APT_CONFIG` (it would change the dry run but not the root run), `LD_PRELOAD`, proxy settings. The root tool gets the same environment, so doas's `keepenv` passes nothing extra to root. One helper; a test checks that a variable set in relup's environment never reaches a child. **System tools by absolute path:** `sudo`, `doas`, `run0`, `dnf`, `apt-get`, `pacman`, `rpm`, `dpkg` and the rest are run from the system folders (`/usr/bin`, `/usr/sbin`), never looked up through PATH, where `~/.local/bin` comes first.
2. **No shadowing:** a command name in `~/.local/bin` must not shadow an existing command or shell builtin (`~/.local/bin` usually comes first on PATH); refused, and another name asked for. Checked again on each update: a system command with the same name that appeared since is reported in the summary. Not a clash: the program's own tracked old copy that the new one replaces (8a.5); if the user keeps it, 8a.7 says which one runs first.
3. **Removal checks its records:** before deleting, every recorded path must lie inside the places relup installs to (`~/.local/bin`, its apps folder, menu entries, icons, man pages, completions); anything else is refused and reported (a damaged or tampered `state.json` can't point removal elsewhere). Deleting goes through `os.Root` opened on each install folder, not by comparing path text, so a symlink can't lead outside it (plan audit, 2026-12-15).
4. **relup writes its own menu entries:** only safe fields are taken from a program's `.desktop` file (name, comment, icon, categories, file types, window class); never `[Desktop Action]` commands, `TryExec`, D-Bus activation; the file is never copied as it is. The start command keeps the original `Exec` field codes (`%U`, `%F`, …), or opening files with the program stops working (independent audit, 2026-12-15).
5. **Size limits** on checksum files, signatures, keys and API answers; added by the plan audit (2026-12-15): a download stops beyond the size the API declared, and free space is checked before it starts, for the whole batch in "update all" (11a.2 downloads everything before installing; if it doesn't fit, relup says how much is needed; independent audit, 2026-12-15); the package tool's captured output keeps only the last few MB; ELF files read behind a limit. The ELF reader (`debug/elf` has crashed on malformed input) and the `.desktop` reader are fuzzed.
6. **GitHub text can't imitate relup's labels** (independent audit, 2026-12-15): text from GitHub is never shown where relup's labels go, but visibly apart (indented, or in its own box in the TUI, under a heading such as "Release notes (from GitHub)"); check and cross marks in it (`✓ ✔ ✅ ☑ 🗸 ✗ ✘ ❌` and the like, named as a class) are replaced; words such as "signed" or "verified" are left alone. **Outside text is cleaned in one place** (plan audit, 2026-12-15): at the two places text leaves relup, the UI and the log writer, every string from outside (GitHub, key owner names, the package tool's output, server errors) loses control and format characters (Unicode Cc and Cf, including the bidi ones that reorder text), keeping only tab and newline where the layout allows; no source can be forgotten. Some joined emoji then show as their parts.
7. **Installs are confirmed afterwards:** after the package tool reports success, the installed version is queried again; not the new one means failed, whatever the tool said. For packages "the new one" is the version read from the downloaded file (7c.5), compared exactly as text, never the tag (independent audit, 2026-12-15). For packages, the whole change is compared with the plan (7c.2): installed packages and versions before and after.
8. **One path, one program:** two tracked programs never manage the same path; adding one that would is refused, naming the other. **One name, one program** (independent audit, 2026-12-15): program names are unique (two repositories called `desktop`, a package and a single file of the same name): on a clash `add` asks for another name; the same repository and product tracked twice is refused ("already tracked as zen").
9. **Network** (the list decided in the plan audit, 2026-12-14): HTTPS only, every redirect included; relup connects only to these, and anything else is refused:

   | Where | For | Token |
   |---|---|---|
   | `api.github.com` | the API | sent only here |
   | `github.com` and GitHub's asset hosts (`*.githubusercontent.com`; exact names from phase 0b) | downloads | never |
   | `keys.openpgp.org` | signing keys by fingerprint (6b.2, 6b.10) | never |
   | a link the user gave for one program's key | that key only: first use and each refresh (6b.10) | never |

   A redirect to plain HTTP, or out of its row (a GitHub download only to GitHub's asset hosts), is refused; a key link may redirect over HTTPS. The user's key link is stored with the program's key in `config.json`, never guessed or used for anything else. Self-update talks only to GitHub (13e.10). Keys fall under the size limits (5). **The token is attached at the transport** (the lowest level that sends requests), on every request including redirects, only when it goes to exactly `https://api.github.com`: Go's HTTP client would otherwise copy it onto redirects to subdomains.
10. **Temp files:** one private temp folder per run (`0700`) under `~/.cache/relup/tmp/` (not `/tmp`, which Fedora keeps in memory: a large AppImage would fill it), removed on exit, Ctrl-C and errors. Leftovers are cleaned only while holding the lock (2b): only changing runs download, and they hold the lock from their first download, so anything there then is from a crashed run (plan audit, 2026-12-15).
11. **What counts as a program:** a single file must be an ELF program for this processor, an AppImage, or a script with a `#!` line; anything else is refused.
12. **GitHub's attestations are deliberately not used:** they need extra tooling and ultimately trust GitHub itself, which the signature check doesn't.
13. **Immutability lost** (a program's releases were immutable, a new one isn't): a short note in the summary ("no longer an immutable release") and a log entry; no question (checksums and signatures still apply). Kept by the plan audit: an attacker with the account doesn't need to turn immutability off (a new immutable release with bad files works as well), so it's a weak signal, and a question would mostly fire on harmless changes.
14. **Never as root** (plan audit, 2026-12-15): relup refuses to start with user ID 0 ("run relup as your user; it asks for root itself when needed"), so it never reads archives or AppImages as root or installs into root's home. Container tests (phase 6) run as a normal user.

### Supported systems

| System | Releases | Package method | Notes |
|---|---|---|---|
| Fedora | current release (the previous one has the same dnf 5, so it works, but only the current is tested) | rpm via `dnf` | |
| Debian | current stable (13) | deb via `apt-get install ./file.deb` (resolves dependencies; `dpkg -i` doesn't) | `sudo` may not be set up (root password chosen at install) |
| Ubuntu | current LTS (26.04) and the newest release | deb, as Debian | `sudo` is `sudo-rs` from 25.10 on, same use; AppImage caveat below |
| Linux Mint | current release, and LMDE | deb, as Ubuntu / Debian | built on the Ubuntu LTS; `ID=linuxmint`, `ID_LIKE="ubuntu debian"` |
| Arch | rolling | `.pkg.tar.zst` via `pacman -U` | no `sudo` in a base install; `~/.local/bin` not on PATH by default; few projects publish Arch packages on GitHub, so mostly single files |

Other derivatives (Manjaro, EndeavourOS, Pop!_OS, ...) will probably work through the same detection but are not promised.

- **Native packages first, on every system including Arch:** when a release has a package in the system's own format, relup installs that; a single file (binary, AppImage, archive) is the fallback. A package in another system's format is never used (no `.rpm` on Debian, no conversion). Forcing another kind per program: 4d.5.
- **Only the current releases.** When a new release comes out (Fedora 46, Debian 14, Ubuntu 26.10), test on it, then drop the oldest.
- **Detecting the system:** `/etc/os-release` (`ID`, `ID_LIKE`) picks the native method once, and the package tool must really be there. No system checks outside the install code.
- **Getting root:** detect `sudo`, `doas` or `run0`; if none works, say so clearly and stop installing packages (single files still work, 13a.2; independent audit, 2026-12-15); relup never asks for a password itself. When root is needed: only for package installs and removals (7a.1, 7c.4).
- **`~/.local/bin` on PATH:** check it and say how to add it (Arch).
- **Architecture names** are per package format: `amd64`/`arm64` for deb, `x86_64`/`aarch64` for rpm and Arch.
- **Versions from the system** are cleaned up before comparing: no epoch (`1:`), no Debian revision (`-1`, `-0ubuntu1`), no Arch release number (`-1`).

### Missing dependencies of single files (all systems)

Native packages get theirs from `dnf`/`apt`/`pacman` as part of installing. For an AppImage or binary, relup checks before installing, without running it, what it needs and what is missing:
- AppImages: FUSE, by runtime (independent audit, 2026-12-15): the **old runtime** (an ELF interpreter at the start of the file) loads `libfuse.so.2` with `dlopen`, so it isn't in `DT_NEEDED`: check for it (Fedora `fuse-libs`, Debian 13 and Ubuntu `libfuse2t64`, Arch `fuse2`; Mint probably has it, check); the **current static runtime** (no interpreter; AppImage's type2-runtime) needs `fusermount3` or `fusermount` in `/usr/bin` (`fuse3` on every system). Told apart in-process from the ELF header, nothing run; tested with two small ELF fixtures (one with an interpreter, one static).
- Binaries: the libraries listed in the ELF file (`debug/elf`, `DT_NEEDED`), looked up in the system's library folders, taken from the dynamic linker's own configuration (`ld.so.cache`/`ld.so.conf`), never hard-coded (`/usr/lib64`, `/usr/lib/x86_64-linux-gnu` and `/usr/lib/aarch64-linux-gnu` differ by system and processor); tests cover both processors. Library → package: `dnf provides` on Fedora; on Debian/Ubuntu/Arch only where it's reliable without extra tools (`apt-file` and pacman's file database aren't installed by default); otherwise relup names the library and doesn't guess.
- **Detect and say, never install** (independent audit, 2026-12-15): with something missing, the new version isn't installed (it wouldn't run), the old one stays, and the summary names the library and the command: on Fedora the package is looked up without root (`dnf provides`), `Bitwarden: needs libsecret-1.so.0: sudo dnf install libsecret`; elsewhere only the library (`needs libsecret-1.so.0 (not installed)`). The next run finds it and installs as normal. So single files never need root, with or without a person, and unattended runs need no extra rule.
- **The TUI can run it** (phase 7, Fedora first; only where the package name is known reliably, never guessed): one key, "Install libsecret", through the package adapter's install-by-name from the system's repositories, with the plan shown and judged (7c.2) and the root prompt as for packages (7c.4); then the program installs. Never in commands or unattended runs. Can move to the Later list if phase 7 is crowded.
- Packages installed that way stay when the program is removed: they belong to the package manager.

**The Electron/Chromium sandbox on Ubuntu: warn only.** Since 23.10 AppArmor limits unprivileged user namespaces, which these apps' own sandbox needs; it's a security setting, not a missing package. Electron `.deb` packages work around it, and native packages come first, so this only matters when relup falls back to an AppImage, or installs an Electron or Chromium app from an archive (a folder app) (independent audit, 2026-12-15). Then relup warns, without blocking: the app may not start on Ubuntu because of a security setting; look for the project's `.deb` or its instructions. relup never writes an AppArmor file, never turns the limit off, never adds `--no-sandbox`, and doesn't look inside the AppImage. A per-app AppArmor file can be reconsidered if this turns out to be common. Check whether Mint has the same limit.

### Programs already installed by a package manager

**Rule: relup never overwrites, replaces or upgrades anything a package manager installed.** It only changes what it installed itself.

How relup tells the two apart:
- **relup's own record** of what it installed (packages and single files) is the main source.
- **The system's record** is the second check, every time before installing:
  - a file's owner: `rpm -qf`, `dpkg -S`, `pacman -Qo`;
  - a package by name: `rpm -q`, `dpkg-query -W`, `pacman -Q`;
  - where an installed package came from: Fedora `dnf repoquery --installed --queryformat '%{from_repo}'` (`@commandline` = installed from a file); Debian/Ubuntu/Mint `apt-cache policy` (only `/var/lib/dpkg/status` = installed from a file); Arch `pacman -Qm` (not in the sync databases: a local file, or the AUR).
- A package relup installed that the system later replaced from a repository (`dnf upgrade`, `apt upgrade`, `pacman -Syu`) is no longer relup's: relup notices and stops updating it.
- The same program under another name (distribution package `ripgrep` owns `/usr/bin/rg`, relup would put `rg` in `~/.local/bin`) counts as installed too, so relup doesn't quietly shadow it.

**What relup does when it finds one:**
1. **Leave it alone, by default:** report who installed it and from where (e.g. "installed by dnf from fedora-updates, 14.1.0") and don't install anything.
2. **Offer the hand-over only when GitHub has a newer version:** show the exact command to remove the system's copy (relup never runs it); once it's gone, relup installs and tracks its own copy.
3. **Offer watch only:** track it and say when GitHub is ahead of the distribution, never install, never touched by a bulk or unattended update.

Not offered: a second copy side by side. Watch only is stored as a per-program flag in `config.json` (plan audit, 2026-12-15).

### Verification and releases

- **OpenPGP is checked inside relup** with ProtonMail `go-crypto`: no `gpg`/`gpgv` needed at runtime, the same behaviour on all five systems (`gpgv` may be missing on Debian 13, whose apt uses Sequoia's `sqv`), and RFC 9580 / v6 signatures (Syncthing) are readable. What is checked and when: 6a–6c.
- **relup's own releases are signed with the user's OpenPGP key:** created before the first alpha (phase 5), so every published pre-release is signed; never on GitHub or in CI. **Custody (plan audit, 2026-12-14):** the primary key offline on an encrypted USB stick, with a backup copy, used only to make, revoke or extend subkeys; releases are signed with a signing subkey on the user's (encrypted) laptop, protected by a passphrase; preferred instead (independent audit, 2026-12-15): the subkey on a hardware key with touch-to-sign (YubiKey, Nitrokey), so the laptop that holds the GitHub login can't sign alone; the steps in phase 5 offer both. relup pins the primary key's fingerprint; each release may include relup's updated public key, merged as in 6b.10, so a new subkey reaches every copy without a manual reinstall. Subkey stolen: revoked with the offline primary key, the revocation shipped in the next release. Primary key stolen: a new key, a notice in the README, one manual reinstall. The docs show how to check the first install by hand (`gpg --verify SHA256SUMS.asc`, `sha256sum -c`). Each release gets a `SHA256SUMS` signed locally before `gh release create`. relup has the public key built in and refuses a self-update not signed by it (13e). The fingerprint is published in the README; losing the key means a new key and one manual update.

### Project

- **Branches:** the Go code lives on `go` through pre-alpha, alpha and beta; `main` stays Bash 0.4.x until 0.5.0 is ready for a real release, then `go` is merged into `main` and takes over. No 0.4.x branch afterwards; the Bash version stays at its tag.
- **Builds:** `linux/amd64` (x86_64) only for now; every piece arm64-ready (`CLAUDE.md`).
- **The TUI** is designed from scratch, at the start of phase 7 (§6). All earlier UI ideas are dropped.
- **Style:** the Google Go Style Guide, `go-cmp` in tests, test-only `<pkg>test` packages, docs at each pre-release (`CLAUDE.md`).

## 2. Bash as reference

`go` carries the Bash version (rebased onto `main`): `relup`, `tests/`, `docs/`, and its rules in `CONTRIBUTING.md`. They are reference material only:
- **Use them for:** what features exist, the lessons and edge cases behind them (the review findings; live cases like Caligula, Jellyfin, Zen), and test cases worth keeping. Every lesson that matters gets decided in the review and written as a Go rule; nothing is adopted silently.
- **Don't use them as:** a specification, a structure to copy (sections, globals, function names, setting names), or a parity target. The Go version is not checked against Bash's output.
- The Bash files are deleted from `go` in the 0.5.0 release commit.

**0.4.x changes after 0.4.1, for the review:** 0.4.x is feature-frozen at 0.4.1 (2026-12-14); `main` takes security fixes only. After each, rebase `go` and add a line here. Each is a candidate for the review, not a requirement.
- (none yet)

## 3. The feature review (phase 0)

The whole review is done before any Go code is written (decided 2026-12-13), so code isn't written unnecessarily or in the wrong direction. Features are reviewed with the user one at a time: **keep, change or drop**, and for each kept one, its rules written into §1 (or a new section here). Sources: what Bash does (its rules, code and tests), the Bash-era design notes (`DESIGN.md`, deleted once all were decided), the "Later" list, and new ideas. Done 2026-12-13.

1. ~~**Compatibility with 0.4.x**~~ decided: none, a fresh start (§1).
2. ~~**Configuration**~~ decided (§1).
3. ~~**GitHub access**~~ decided (§1).
4. ~~**Finding programs**~~ decided (§1).
5. ~~**Releases and versions**~~ decided (§1).
6. ~~**Verification**~~ decided (§1).
7. ~~**Installing**~~ decided (§1).
8. ~~**Existing copies**~~ decided (§1).
9. ~~**Questions and unattended use**~~ decided (§1).
10. ~~**Commands and output**~~ decided (§1).
11. ~~**Updating**~~ decided (§1).
12. ~~**Removing**~~ decided (§1).
13. ~~**Planned features** (the Bash-era design notes)~~ decided (§1).
14. ~~**Later list**~~ decided (§1). Later, after 0.5.0: scheduled checks with a notification, rollback, export/import, minisign, a **PackageKit adapter** (native integration, the desktop's password dialog, full progress; dnf/apt/pacman as fallback; decided after an experiment on each system).
15. ~~**Safety lessons from Bash**~~ decided (§1).

## 4. Technology

| Need | Choice | Notes |
|---|---|---|
| Go | 1.27, Fedora's `golang` (`GOTOOLCHAIN=local`) | `go.mod` stays at 1.27 or lower |
| HTTP, JSON | standard library (`net/http`, `encoding/json`) | |
| SHA-256 | `crypto/sha256` | |
| OpenPGP | ProtonMail `go-crypto` | `openpgp/v2` (6b.8; independent audit, 2026-12-15) |
| Archives | `archive/zip`, `archive/tar`, `compress/gzip`, `compress/bzip2` (standard); `.xz` via `github.com/ulikunitz/xz`; `.zst` via `github.com/klauspost/compress/zstd` (7b.1) | each reviewed before it's added |
| Package tools | call `rpm`/`dnf`, `dpkg`/`apt`, `pacman` through one small runner, with `sudo`/`doas`/`run0` | reading package headers in Go only if a tool can't read a downloaded file |
| Command line | standard `flag` with a small hand-written command switch; flags anywhere through a small re-parse loop (10a) | |
| Terminal | `golang.org/x/term` (plan audit, 2026-12-15): hidden token input (3a), detecting a terminal (9b.1) | from the Go project; reviewed before it's added |
| TUI | chosen with the new design (§6); Bubble Tea v2 (Charm) is the obvious candidate | |
| Test comparisons | `github.com/google/go-cmp` (tests only) | |
| Config format | JSON, standard library (2a) | |

Dependencies are few and all well known; each one is reviewed before it's added (supply chain), and `go.sum` is committed.

## 5. Architecture (provisional)

Principles that hold whatever the review decides:
- **The core never prints or reads.** It reports and asks through a small interface, implemented by the plain command-line front end and by the TUI, and by a scripted fake in tests (which records every question, so a test can check that nothing answered a security question automatically). The shape of that interface follows 9a–9b.
- **Everything system-specific sits behind one boundary** (package tools, getting root, the system's records), with one implementation per package format and a fake for tests. Nothing outside it calls a package tool.
- **Everything that can wait takes a `context.Context`**, so Ctrl-C stops it cleanly; the exception is a change step (9a.3), which finishes before relup stops.
- **One process,** no front end/back end split.

A first sketch of the packages, to be confirmed in phase 0 (step 1, with the audit's notes below): `cmd/relup` (main, flags, commands), `internal/config`, `internal/github`, `internal/verify`, `internal/install`, `internal/ui`, plus test-only `internal/ui/uitest` and `internal/install/installtest`.

**Input for confirming it** (plan audit, 2026-12-15): the sketch has no home yet for the core (which owns the UI interface: by `CLAUDE.md` the consumer defines an interface, so it doesn't belong in `internal/ui`), search and ranking (4a–4d), versions (5b), system detection and the three package adapters (7c.9), archives (7b), history and logging (13c), self-update (13e), the cache (3b); each pure function (4b.5, 4c.7, 4d.7, 5b.8, 6c.8, 7c.2) needs a package.

## 6. TUI

The interaction model (which questions exist, what unattended runs may do, what is reported while working) is decided in 9a–9b. The visual design is done from scratch at the start of phase 7, once the core works, and reviewed with the user through `vhs` screenshots. All earlier UI ideas are dropped, including whether a line menu survives. The plain commands for scripts: 10a.

**Wording to settle with the user in phase 7** (the user isn't happy with the working phrase):
- Pointing to an existing copy relup didn't find (8a, point 2); working phrase "It's already installed somewhere: choose its location".

**Lessons from 0.4.x live tests, for the design** (Zen, 2026-12-12):
- Enter in the repository list after a name search: 0.4.x had no default even when the top result was clearly the one; kept: no default (4b.3).
- `update --dry-run` (0.4.x): dropped; the package plan is shown before installing (7c.2) and `check` serves scripts (independent audit, 2026-12-15).
- Column layout must use display width, not character count: wide characters (Chinese, Japanese, emoji) take two columns, and a long name or description must not push other columns out of place (e.g. `OneDragon-Anything/ZenlessZoneZero-OneDragon`).

## 7. Tests

- **Go tests** per `CLAUDE.md`: table-driven, `go-cmp`, no assertion libraries; fuzz every parser of outside data.
- **Fake GitHub:** an `httptest.Server` serving fixtures (ETags, rate limit, offline, slow responses), with the API address injectable.
- **Fake system tools:** behind the system boundary (§5), so tests cover every package format and the "installed by a package manager" cases on each system.
- **Live tests per system:** `podman` containers `fedora:latest`, `debian:stable`, the Ubuntu LTS and the newest `ubuntu`, `archlinux:latest`, with real installs from GitHub; Linux Mint in a VM, for Mint's own differences only. Containers have no desktop, polkit dialog or FUSE: `run0`, the AppImage FUSE check and menu entries are checked on the Fedora host or in a VM.
- **OpenPGP:** signatures made by real gpg with throwaway keys (so relup is checked against what projects really publish), including a v6 (RFC 9580) signature; a fake keyserver on the test server.
- **Bash tests** are a source of edge cases (§2), adopted case by case where the reviewed feature keeps them.
- **CI:** the Go checks in `CLAUDE.md` on every push, plus a container matrix (Fedora, Debian, Ubuntu, Arch); the Bash checks keep running on `main`.

## 8. Building and releasing

- `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w"`: a static binary. **relup's version comes from Go's build information** (`runtime/debug.ReadBuildInfo`, `Main.Version`, stamped from the git tag) (plan audit, 2026-12-15), so no `-X` and no package-level variable for it. A build not made from an exact tag is a development build (13e.9). The built-in public key and changelog are embedded (`//go:embed`): the one allowed exception to "no package-level mutable state", read-only data read once in `main` and passed down.
- Each release: the binary, named with version, system and processor from `runtime.GOARCH`'s naming (`relup-0.5.1-linux-amd64`; `relup-0.5.1-linux-arm64` later), a `SHA256SUMS` file and its signature (from phase 5), as an immutable release. Reproducible builds are worth aiming for (`-trimpath`, a pinned toolchain).
- Installing relup itself: download the binary for the machine's processor to `~/.local/bin/relup` (renamed). A COPR/AUR package maybe later; not for 0.5.0.

## 9. Phases

Decided with the user 2026-12-13. The order follows six principles:
1. **Decide before building:** the whole feature review comes first.
2. **Prove risky assumptions before designing on them:** throwaway experiments (phase 0b).
3. **Security before installing:** no code that installs anything exists before verification does.
4. **All three package formats designed in from the start** (rpm, deb, pacman built together against fakes), live on Fedora first, then on the other systems.
5. **The core before the TUI,** so the screens show real, working behaviour.
6. **Every phase ends with something that runs, is tested, and can be checked.**

| Phase | Goal | Contents | Done when |
|---|---|---|---|
| **0. Feature review** (no code) | every feature decided | §3, one area at a time with the user, compatibility first; for each kept feature its rules written and numbered as Go rules; the interaction model (§6); a live checklist per feature | every feature has a decision and rules; the package sketch (§5) confirmed or changed; the stages of phases 1–6 planned; the user approves |
| **0b. Experiments** (alongside 0; scratchpad only, never merged) | confirm the facts the design relies on | `go-crypto` reads real KeePassXC, Brave and Syncthing signatures; real output of `dnf repoquery … %{from_repo}`, `apt-cache policy`, `pacman -Qm`, `rpm -qf`/`dpkg -S`/`pacman -Qo`; `podman` with all four images; `sudo`/`doas`/`run0`; reading an ELF file's libraries; the FUSE check with one AppImage of each runtime (old: `libfuse.so.2`; static: `fusermount3`), on the Fedora host; the TUI library builds with Go 1.27; added by the review: the dry-run output of `dnf install --assumeno`, `apt-get install -s`, `pacman -U --print`; `run0` and its password dialog (7c); added by the plan audit: `go-crypto` gives each signature's creation date, v4 and v6 (6b.9); `go-crypto` merging key updates, checking subkey certifications and reading revocation reasons, v4 and v6 (6b.10–11); whether each dry run shows removals, obsoletes and downgrades, and whether `pacman -U --print` shows conflicts (with `--noconfirm` pacman's conflict question defaults to no, stopping the install) (7c.2); `LC_ALL` through `sudo`, `doas`, `run0`; `apt-get install ./x.deb`; which hosts GitHub's release downloads redirect to today (15.9); downgrades with `apt-get --allow-downgrades` and `pacman -U` (5c.3); `rpm -qp`, `dpkg-deb -f`, `pacman -Qip` on a downloaded file (7c.5); the order GitHub lists releases in (5a.5 assumes by date); key lookup by short key ID (6b.3); `dnf provides` for a library (missing dependencies); finding running programs (11a.5); added by the independent audit (7c.2): dnf5's saved transactions with a local rpm (`--store` without root: is the rpm copied into the folder, and does `transaction.json` show removals, obsoletes, downgrades and each package's repository), whether `dnf replay` as root checks the repository packages' signatures (if not: the fallback), and whether it refuses a folder changed after saving; the fallback (`-C` dry run on root's package lists, real run with `cacheonly=metadata`) with a new dependency; the messages for a package that's gone from out-of-date lists (dnf, apt); what `keys.openpgp.org` serves for a revoked key without a name (for the Later list; doesn't block, 6b.2); whether `sudo`, `doas`, `run0` pass SIGINT on to the tool (doas switches every user ID to root, so relup may not be allowed to signal it), and what rpm/dnf5, dpkg and pacman do with SIGINT mid-transaction (7c.11; listed as confirmed before, but never answered); `sudo`, `doas` and `run0` (its password dialog and its terminal fallback) work in the fixed environment (15.1); doas with and without `persist`, `run0 --no-ask-password` after one `run0 true` (with the desktop's dialog and without), and the foreground fallback (7c.4); whether dnf `-y` imports a repository's key for a new dependency (7c.6); launchers of real folder apps (Zen, an Electron app) through a symlink (7b.4); the output parsers tolerate apt's "Download is performed unsandboxed as root" notice for a local `.deb`, and pacman's lock error is recognised (7c.4). **Already confirmed** (2026-12-15, independent audit): `--cacheonly` refuses to download packages; a non-root dnf uses `~/.cache/libdnf5`, root `/var/cache/libdnf5`; a non-root dry run with `--setopt=cachedir=` on root's folder reads it without changing it; `dnf install --store=<folder> --setopt=cacheonly=metadata` works without root and saves the downloaded packages and `transaction.json` in the folder; `keys.openpgp.org` lookup by fingerprint (`/vks/v1/by-fingerprint/`) works; `go-crypto`'s `openpgp/v2` reports each signature's result (source, v1.5.2: 6b.8); without a token a `304` costs a request (3b.1, again); the by-ID API calls (`/repositories/<id>/releases`) answer conditional requests with `304` (4a); files uploaded before GitHub added digests (2025) have none (KeePassXC 2.7.4 of 2022 and 2.7.10 of March 2025: none; 2.8.0: `sha256:`) (6c.4); release files are often uploaded after the release is published (KeePassXC 2.8.0's AppImages two days later), so signatures made after publication must pass (6b.8); `go-crypto` v1.5.2 refuses a v4 key with no user ID in both APIs (`v4 entity without any identities`), and Syncthing's current and old release keys come from `keys.openpgp.org` without one (6b.2). **Already confirmed** (2026-12-14): without a token a `304` costs a request (3b.1); `dnf install --assumeno` works without root but exits `1`, so `1` isn't a failure there; `dnf repoquery --installed --queryformat '%{from_repo}'` works; dnf5 `downgrade` takes a local rpm | each assumption confirmed or the design adjusted; results written here |
| **1. Foundation** | an empty, production-grade skeleton | `go.mod`, the package layout, `golangci-lint` config, an edit hook for Go files; CI (the Go checks, an empty container matrix); the build with version information, `relup --version`; Ctrl-C through `context`, with deferred change steps (9a.3), temp folders, exit codes and error output (clig.dev); test helpers: the fake GitHub server and fake system tools | CI green; a static binary builds; tests show Ctrl-C at any point leaves nothing behind and nothing half-done |
| **2. Read-only core** (first working slice) | say what's tracked and what's new, change nothing | configuration and data (as reviewed), the GitHub client (cache, token, rate limits, offline), choosing releases, comparing versions, the installed version through the system boundary; the list and check commands, plain output; **a minimal `relup add`** (`owner/repo` or a GitHub URL; no name search or ranking; product and file chosen by the 4c/4d functions, a plain prompt only when unclear) and removing a program relup hasn't installed (its config entry only), so real programs can be tracked (plan audit, 2026-12-14) | correct results for the user's real programs, added with `relup add`; parsers fuzzed; only relup's own config and cache are written, never the system. Single files installed by 0.4.x show "installed version unknown" until phase 5 (8a); rpms show their version (read from rpm) |
| **3. Verification** (security core) | everything that decides whether a download can be trusted, before anything can install | downloading to the run's temp folder; checksums; immutable releases; OpenPGP with `go-crypto` (finding signatures, trusting and pinning keys, judging signatures); the policies | every verification rule tested, with real signatures and tampered files; signature and key parsing fuzzed; the date rules (6b.8): a backdated signature by an expired key, a key revoked as superseded before publication, a revocation with no reason, one good and one bad signature by the pinned key, a signature made after the release was published (passes); xhigh `/code-review` of the phase |
| **4. Installing** (rpm, deb, pacman against fakes; live on Fedora) | installing and updating, safely | system detection, getting root, recording installs; the "installed by a package manager" check and its three answers; single files; archives (`os.Root`); the dependency check; rpm, deb and pacman installs; updating and removing one program; **installing an older version (5c.3) and pin/unpin (5c.1)**, including `relup pin <program> <version>`, since a live update needs an older version installed first | on Fedora, one single file and one rpm (programs relup installs itself, not 0.4.x's) each installed at an older version, then updated live; every package-manager case tested per format; a signal during a fake package tool's run (a sleeping fake): the install finishes and its record is written; xhigh `/code-review` |
| **5. Adding programs** (full lifecycle, Fedora) | add → install → check → update → remove, end to end, plain prompts | `add` grown into the full flow: name search and ranking (4a–4b), `relup change <program>` (10a), existing copies (8a) and taking over packages installed from a file, such as 0.4.x's (8b); updating everything, **self-update** (13e) and **the release signing key created** (§1) | the lifecycle checklist passes live on Fedora; **`v0.5.0-alpha.1`**, signed |
| **6. All five systems** | the same lifecycle on Debian, Ubuntu (LTS and newest), Mint and Arch | live runs in containers as a normal user (15.14; Mint in a VM), fixes for what each system does differently, `doas`/`run0`, the PATH check, the Ubuntu AppImage warning; the container matrix in CI | the lifecycle checklist passes on every system; **`v0.5.0-alpha.N`** |
| **7. TUI** | the new interface | the visual design from scratch (reviewed through `vhs` screenshots), then built on the same core; the offer to install a single file's missing library (Fedora first; missing dependencies); the plain commands stay for scripts | daily use for updates; works at 80×24 and wider; `NO_COLOR` and no-colour terminals handled; **`v0.5.0-beta.1`** |
| **8. Remaining features** | what the review kept beyond the core | the remaining features from the review (§3, items 13 and anything else kept) | each with its tests and live check; **`v0.5.0-beta.N`** |
| **9. Hardening** (feature freeze, on the last beta) | production quality, nothing new | xhigh `/code-review` of the whole codebase, longer fuzzing runs, `govulncheck`, a dependency review; failure testing (offline, rate limit, disk full, Ctrl-C at every step, a broken download, a missing package tool); every error message reviewed; start-up time and API usage; a reproducible build; README, docs, CHANGELOG and how to switch from 0.4.x | nothing open but cosmetics; published as the last **`v0.5.0-beta.N`** |
| **10. Release** | 0.5.0 | the user's live checklist on all five systems with the last beta; signed `SHA256SUMS`; `go` fast-forwarded into `main` with the Bash files deleted in that commit; tag `v0.5.0`; release notes; the user's machine switched | 0.5.0 released and in use; 0.4.x retired (it stays at its tag) |

No release-candidate stage: 0.5.0 isn't a 1.0 (decided 2026-12-13). Hardening happens on the last beta.

### Pre-release stages

| Stage | Phases | Published |
|---|---|---|
| pre-alpha | 1–4 | no: local builds only |
| alpha | 5–6 (the core works end to end, plain prompts) | GitHub pre-release `v0.5.0-alpha.N` from `go`, signed |
| beta | 7–9 (TUI, remaining features, hardening) | GitHub pre-release `v0.5.0-beta.N` from `go`, signed |
| 0.5.0 | 10 | `go` merged into `main`, release `v0.5.0` |

Pre-releases go through the real release path (checksums, immutable release, signed `SHA256SUMS`) and are installed on the user's machine with relup itself, so that path is tested long before 0.5.0. Release with `gh release create v0.5.0-alpha.N ... --target go --prerelease`. Published releases and tags are permanent.

### Every phase

- **Small stages:** a few hundred lines, reviewable in one sitting; built on a branch off `go`, fast-forwarded into it; the checks in `CLAUDE.md` pass. Assembled as we go, not at the end (the problems sit in the joins): the program always runs.
- **`GO-PLAN.md`** after each stage: status, what was decided and learned.
- **0.4.x changes on `main`:** rebase `go`, add the change to §2 as a candidate for the review.
- **Docs** at each pre-release; Go doc comments with every change.
- **Security phases** (3, 4, 9) each end with an xhigh `/code-review`; security stages within any phase get one before merging.

## 10. Risks

| Risk | How to keep it small |
|---|---|
| A lesson from Bash is forgotten (security fixes, live-test cases) | the review goes through every Bash feature and the safety lessons explicitly (§3, item 15) |
| Bash habits creep back in as unexamined rules | `CLAUDE.md` "Two versions, kept apart"; every Go rule comes from the review |
| A security regression | security stages reviewed separately (xhigh `/code-review`); the scripted test fake records every question |
| Doing too much at once | the whole review first; small stages; the TUI only after the core works |
| Learning Go while writing security code | start with the simplest pieces; vet, golangci-lint and the race detector catch a lot |
| Five systems multiply the testing | one implementation per package format behind one boundary; the same container checklist on each; only current releases |
| Overwriting a package manager's program | the check runs before every install; tests per case and system |
| Dependencies (supply chain) | few, well known, reviewed; `govulncheck` in CI |

## 11. Open decisions

- [x] The feature review (§3): all 15 items decided, 2026-12-13.
- [ ] Finish phase 0: the package sketch (§5), the stage plan for phases 1–6, the live checklist, approval.
- [ ] Phase 0b experiments.
- [ ] With the stage plan: a feature → phase table (plan audit, 2026-12-15). Features with no phase yet: logging and history (13c; needed by phases 4–5), parallel lookups (13d), skip (5c.2), existing copies in detail (8a, 8b), menu entries and icons (7a.4), man pages and completions (13f), leftover data (12a.5), release notes (14), exit code `5` and `relup changelog` (13e); phase 8's "items 13 and anything else kept" made exact (13a is the TUI, 13e phase 5).
- [x] The plan audit (2026-12-14/15): every finding decided. Decided: replayed old releases (6b.9, 13e.5–6, §8); refreshing pinned keys, revocation and expiry (6b.4–6, 6b.10–11); judging and checking package install plans (7c.1–2, 7c.5, 7c.10, 15.7); honest verification labels (6c, 7d.5, 4b.2); Ctrl-C and stop signals during change steps (9a.3, 7c.11, 13e.6, 11a.2); phase order: a minimal `add` in phase 2, older versions and pin in phase 4 (§9); checks without a token (3b.1–2, 4b.4, 11a.1); flags anywhere, older versions through `pin` (10a, 5c.3, §4); the network list and where the token is attached (15.9, 3a); the final batch: immutability kept as a note, the version from build information, no check-disabling switches, clearsigned and duplicate checksums, removal through `os.Root`, loose token files ignored, no AUR detection, leftover data deleted with a plain warning, simple install progress (15.13, §8, 13e.9, 7c.3, 7c.6, 6a.2, 15.3, 3a, 8b.3, 12a.5); repository identity by ID (4a), relup's signing-key custody, first-use details, forgetting and old keys, no automatic search picks or take-over (6b.3, 6b.7, 8b.4, 9a); names on command lines and tools by absolute path, never as root, unpacking modes and hardlinks, own-name completions, one cleaning boundary, more size limits (15.1–2, 15.5–6, 15.14, 7b.2, 7a.5, 13f); stale lines, watch-only storage, archives' version unknown, running programs, the technology table, more 0b experiments, input for the package sketch and the stage plan (8a.3, 11a.5, §1, §4, §5, §9, §11); the lock and temp folders, questions without a default, tools that would ask, root prompts per tool, unattended removal, damaged files, exit-code order (2a–b, 7b.4, 7c.4, 9a, 12a.1, 15.2, 15.10, 10b).
- [ ] The independent audit (2026-12-15): each finding decided with the user. Decided so far: dnf's cache and saved transactions, out-of-date package lists (7c.2, 0b); keys without a name (6b.2, 6b.10, Later list, 0b); verification details only when asked for (6c.8–9, 6b.3, `relup info`); go-crypto's `openpgp/v2` with relup's own date rules, one bad signature blocks (6b.5–6, 6b.8, 6b.11, §4, phase 3); the `304` cost confirmed, no change (3b.1, 0b); the 0b list's open and answered questions sorted, older files without digests (6c.4, 0b); no Enter default for search results (4b.3, 4b.5); a fixed environment for every program relup runs, proxies on the Later list (15.1, 7c.1, 0b); no partial upgrades on Arch (7c.2); root prompts up front, the real run never prompts, a foreground fallback (7c.4, 7c.11, 0b); a threat model (§1), so a replay without signature checks falls back to an ordinary install (7c.2); signatures inside packages on the Later list (6b.1); "trusted key" on screen, GitHub text kept apart from relup's labels, dnf's key imports, a hardware signing key preferred (6b.4, 15.6, 7c.6, §8); every change re-reads under the lock, the TUI holds it from the first download, an exec restart (2b, 15.10); a pending entry against crashes, synced writes, what restoring the previous state loses (7d.9, 2a); a newer format version opens read-only (2a); folder apps' old folders kept while running, the launcher link checked (7b.4, 12a.2, 0b); programs that update themselves recognised, other tools' launchers watch only (7d.4, 8a.4); packages checked against the file's own version, the (package version, tag) pair recorded (15.7, 7c.5, 7d.3, 5b.5); waiting for another package tool, the before/after message, the precise check on the Later list (7c.2, 7c.4, 0b); the FUSE check by AppImage runtime (missing dependencies, 0b); distribution tags in file names (4d.3, 4d.6–7); a release without a matching file skipped quietly, a run of 3 misses noted (4d.6); a renamed tag prefix noticed (4c.6); a project renaming its own package allowed after the name question (7c.2); `relup change <program>` in phase 5 (10a, §9); the smaller logic points: `XDG_DATA_HOME`, development builds, the AppArmor note, repositories from install scripts, `Exec` field codes, unique names, root wording, opening writes no config, signal exit codes, free space for the batch, `update --dry-run` dropped (2b, 13e.9, 7c.8, 15.4, 15.8, 13a.3, 9a.3, 10b, 15.5, §2); the built-in changelog's embedding decided with the changelog itself; no settings machinery until a setting exists (2a, 2b, 10a, 13b, 13e.3–4); self-update offered, never forced: no exit `5`, no restart of commands, no loop guard, relup's own updated key merged in memory only (13e, 10b); missing libraries of single files detected and named, never installed by commands, offered in the TUI on Fedora (missing dependencies, 11a.4, §1, phase 7); AppImages not opened, a plain menu entry, the squashfs reader on the Later list (7a.4–5, §4, 0b); leftover data listed, never deleted, deleting with certainty on the Later list (12a.5, 9a.1, 13c).
- [ ] The TUI's visual design, at the start of phase 7.

## 12. Sources

- Charm v2 announcement (Bubble Tea, Lip Gloss, Bubbles, 23 Feb 2026): https://charm.land/blog/v2/
- Bubble Tea v2 package docs: https://pkg.go.dev/github.com/charmbracelet/bubbletea/v2
- ProtonMail go-crypto releases (RFC 9580 support): https://github.com/ProtonMail/go-crypto/releases
- GopenPGP v3 (RFC 9580 profile): https://pkg.go.dev/github.com/ProtonMail/gopenpgp/v3
- RFC 9580 (OpenPGP): https://rfc-editor.org/rfc/rfc9580
- Google Go Style Guide (the standard): https://google.github.io/styleguide/go/guide, https://google.github.io/styleguide/go/decisions, https://google.github.io/styleguide/go/best-practices
- Organizing a Go module: https://go.dev/doc/modules/layout
- Effective Go (2009; background the Google guide assumes): https://go.dev/doc/effective_go
- Go 101 (Go 1.25; a reference): https://go101.org/
