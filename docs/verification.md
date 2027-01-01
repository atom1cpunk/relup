# Verification

Back to the [README](../README.md).

relup has one security rule: **the file it installs is the file GitHub lists for the program you chose.**

1. **The right repository.** A program is followed by its repository's GitHub ID, not its name. A rename is followed; someone who takes over the old name isn't. relup asks before following a new owner.
2. **The right file.** Files are downloaded by their GitHub ID.
3. **Unchanged on the way.** Only HTTPS is used, and the file's SHA-256 must equal the digest GitHub lists. If it differs, nothing is installed, and no option overrides that.
4. **The checked file is the installed file.** It's never downloaded a second time.

`relup self-update` follows the same rule.

Older releases on GitHub have no digest. Then only the size can be compared, and relup says "no digest" when it installs the file.

## What this doesn't protect against

- **A bad release from the project itself.** Whoever controls the project's GitHub account can publish one, and relup would install it. The same goes for relup's own account.
- **GitHub itself** listing the wrong file.

relup reads no signatures, signing keys or checksum files, on purpose. Trusting a project is your decision, made when you add it.

## Care with your system

- relup never runs as root. Only the package tool does, through `sudo`, `doas` or `run0`.
- Names and versions from GitHub are checked before they become part of a path or a command, and control characters are removed before anything is shown.
- Files are written under a temporary name and then renamed, so there's never half a program.
- Your GitHub token is sent only to `api.github.com`, and never shown or logged.
