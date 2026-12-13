# relup: design notes

Feature ideas (F4, F5, ...) written in the Bash era. **They are input for the 0.5.0 feature review (`GO-PLAN.md` §3), not decisions:** they assume Bash-era details (`settings.conf`, `confirm_strict`, setting names) that the review may change or drop. Each idea leaves this file once the review decides it (into `GO-PLAN.md`) or once it's built.

**Contents:** [F4. First-run setup wizard](#f4-first-run-setup-wizard) · [F5. Restore default settings](#f5-restore-default-settings) · [F7. Logging](#f7-logging) · [F8. Check several programs at the same time](#f8-check-several-programs-at-the-same-time) · [F10. Clean up a program's data](#f10-clean-up-a-programs-data-when-uninstalling) · [F11. relup updates itself](#f11-relup-updates-itself) · [Extra files and icons](#extra-files-and-icons)

## F4. First-run setup wizard
On a brand-new install, before the first screen:
- Briefly explain each setting and ask whether to turn it on or off (for example: reuse the `gh` login, clear the screen, the install folder for single-file programs).
- Offer **"Keep all defaults"** as a one-key choice at the start.
- Create `settings.conf` from the answers, then carry on.

**Notes:**
- Settings you answer become active lines (your choices); anything skipped stays commented out and keeps following the defaults.
- Only run it in an interactive terminal. A first run from a script or cron job should quietly create the default file, as now.
- `b` / `q` should work as in every other question.

## F5. Restore default settings
A menu option (and maybe a `relup config --reset` command) that replaces `settings.conf` with a fresh default file.
- Always save a backup first, for example `settings.conf.bak-2026-11-26`, and say where it is.
- Ask for confirmation every time, even with `-y`, as relup does for other destructive actions.
- Possibly offer to run the first-run wizard (F4) right after resetting.

## F7. Logging
Start designing a log of what relup does.
- What to record: installs, upgrades, removals, failures, checksum results, config corrections (such as a fixed package name).
- Where: probably `~/.local/state/relup/relup.log`.
- How big it may grow, and when old entries are removed or rotated.
- How to read it: a `relup log` command or a menu option showing the latest entries.
- Whether a setting should control how much is logged.

## F8. Check several programs at the same time
Today relup checks programs one after another. Each program costs 1 to 3 requests to GitHub, so with many programs the wait adds up (the live "Checking for updates 2/5..." line makes it visible).
- Checking in parallel is faster but costs the same number of API requests, so it doesn't help with rate limits.
- Results must still be printed in a fixed order, and the cache must stay safe when several checks write to it.

**How many at once: decide automatically** from the number of tracked programs, so GitHub isn't flooded:

| Programs tracked | Checks at once |
|---|---|
| 5 or fewer | 1 (as today) |
| 6 to 9 | 2 |
| 10 or more | 4 |

- Possibly a setting for people who like to tinker, for example `CHECK_JOBS=auto` (default) or a number.

## F10. Clean up a program's data when uninstalling
Some programs leave data behind after uninstalling, for example Zen's profile and other data in `~/.config/zen`.
- After uninstalling, offer to remove the program's data too.
- relup doesn't know where a program keeps its data. Options: guess from the name in `~/.config`, `~/.local/share` and `~/.cache` and show what was found, or let the user list the folders in the program's config (for example `DATA_DIRS`).
- Always show the exact folders (and their size) before deleting, and always ask (`confirm_strict`, never answered by `-y`). Maybe move them to the trash (`gio trash`) instead of deleting them outright.
- Never touch anything outside the home folder.

## F11. relup updates itself
Planned for 0.5.0 (phase 5 of `GO-PLAN.md`). relup should keep itself up to date, shown in a place of its own rather than as one of the tracked programs.
- Check relup's own latest release using the same cache and ETags (cheap), and show it only when there is one: "relup 0.5.1 is available (you have 0.5.0). Update now?".
- **Offer, never force.** Blocking other work until relup is updated would break offline use and scripts. `relup check` in scripts never updates relup; at most it mentions it.
- Install: download to a temporary file; verify the checksum, the immutable release and the signature by the user's own release key (fingerprint built into relup; an update without it is refused, `GO-PLAN.md` §8); then `mv` it over the running binary (a new file, so the running copy is safe) and restart relup with the same arguments.
- If relup was installed in a folder you can't write to, get root as binary installs do. If it was installed some other way (a package), only say an update exists.
- Maybe a `relup self-update` command for scripts, and a setting to turn the check off.

## Extra files and icons
- Only relevant to single-file programs; packages (rpm, deb, Arch) put their own files in place.
- Idea: give each program its own folder where relup keeps its extra files. Claude's suggestion: use `~/.local/share/relup/<id>/` rather than `~/.config/<program>/`, because `~/.config` is meant for settings, and the program itself may already use `~/.config/<program>/`.
- Icons for `.desktop` entries would live there too, or in `~/.local/share/icons/`, where desktop environments look for them.
- Later, every program could get such a folder, so relup has one place per program for everything it installed. Uninstalling then removes that folder too.
