# Configuration

Files live in `~/.config/relup/` (or `$XDG_CONFIG_HOME/relup/`):

```
~/.config/relup/
├── settings.conf        relup's own settings
└── apps.d/
    ├── localsend.conf
    └── ente-auth.conf   one file per tracked program
```

More folders hold data that `relup` can recreate:

- `~/.cache/relup/`: saved GitHub answers (honours `XDG_CACHE_HOME`);
- `~/.local/state/relup/installed/`: what was installed, for single-file programs (honours `XDG_STATE_HOME`);
- `~/.local/state/relup/verified/`: what was verified at each program's last install;
- `~/.local/share/relup/keys/`: the signing keys you chose to trust (honours `XDG_DATA_HOME`). If that folder is lost, `relup` fetches each key again by the fingerprint in the program's config. `relup remove` deletes a program's key along with its config, unless another tracked program uses the same key.

## Program config

`relup add` writes these for you, but you can edit them by hand (`relup edit <id>`):

```ini
NAME='Ente Auth'
SOURCE='github'
REPO='ente-io/ente'
TAG_PREFIX='auth-v'
ASSET_REGEX='(x86_64|amd64).*\.rpm$'
INSTALL='rpm'
PKG='enteauth'
VERIFY_CHECKSUM='auto'
VERIFY_SIGNATURE='auto'
```

| Key | Meaning |
|---|---|
| `NAME` | Display name used in tables and messages. Filled in automatically; change it freely. |
| `SOURCE` | Where releases come from (`github` only, for now) |
| `REPO` | GitHub `owner/repo` |
| `TAG_PREFIX` | Only releases whose tag starts with this are considered. Separates products in shared repos (`auth-v`, `desktop-v`). May be empty. |
| `ASSET_REGEX` | Regular expression the release file name must match |
| `INSTALL` | How the file is installed: `rpm` (system package, via `dnf`) or `binary` (a single file copied into a folder) |
| `PKG` | `rpm` only. Package name as known to `rpm` (check with `rpm -q <name>`). It can differ from the release file's name (e.g. `LocalSend-….rpm` contains the package `localsend_app`); `relup` reads the real name from the downloaded file and corrects the config automatically, telling you when it does. |
| `BIN_NAME` | `binary` only. Name of the installed command (default: the program's id) |
| `DEST_DIR` | `binary` only, optional. Absolute path of the folder to install into, instead of `BIN_DIR` from the settings |
| `VERIFY_CHECKSUM` | `auto`, `required` or `skip` (see [Checksums](verification.md#checksums)) |
| `VERIFY_SIGNATURE` | `auto`, `required` or `skip` (see [the policy](verification.md#the-verify_signature-policy)). Configs from older versions don't have it and use `auto`. |
| `PRERELEASES` | `no` (default): updates bring final releases only. `yes`: updates bring the newest release, pre-release or final. Configs without it use `no`. Patterns written by `relup` before 0.4.0 may not match pre-release file names; add the program again, or edit `ASSET_REGEX`. |
| `SIGNING_KEY` | Fingerprint of the OpenPGP key this program's releases must be signed with. Written by `relup` when you trust a key; remove it to be asked about a new key. |

A single-file program's config is shown in [Single-file programs](single-file-programs.md).

Rules: one `KEY='value'` per line, `#` comments on their own line, no inline comments. The file is read as data and never run.

## Settings

`relup config` opens `~/.config/relup/settings.conf`. In a new file every setting is commented out (`#CACHE=yes`) and uses the built-in default shown after the `=`. To change a setting, remove the `#` and edit the value. A setting you have set this way is never changed by `relup`, while commented-out settings follow the built-in default even if a later version changes it.

When a new version of `relup` adds settings that your file doesn't have yet, they are added at the end, commented out and with their explanation, and `relup` tells you once. Nothing you set is changed.

| Key | Meaning | Default |
|---|---|---|
| `DOWNLOAD_DIR` | Where downloads are staged before installing. A temporary subfolder is created and removed afterwards. | `/tmp` |
| `CLEAR_SCREEN` | `yes` or `no`. Clear the screen before each menu and job. Set to `no` to keep earlier output on screen. | `yes` |
| `BIN_DIR` | Folder where single-file programs are installed | `~/.local/bin` |
| `CACHE` | `yes` or `no`. Keep GitHub's answers between runs (see [rate limits](#github-rate-limits-and-caching)) | `yes` |
| `USE_GH_AUTH` | `yes` or `no`. Reuse your GitHub CLI login (`gh auth login`) for API requests | `no` |
| `INSTALL_TYPE` | What the add wizard installs when a release has both a package and a single-file program: `auto` (your system's own package format: `.rpm` where `dnf` is available, otherwise the single file), `rpm`, `binary`, or `ask`. When the preferred kind isn't in a release, the other is used; with `rpm` or `binary` the summary says so | `auto` |
| `ARCH` | Which build the add wizard takes: `auto` (this machine's) or a name such as `x86_64` or `aarch64`. Other builds are listed only when none fits | `auto` |

## GitHub rate limits and caching

Without authentication, GitHub allows 60 API requests per hour, and each program costs at least one request per check. `relup` saves every answer together with its ETag in `~/.cache/relup/`, and next time only asks GitHub whether anything has changed. Per GitHub's documentation, an unchanged (`304`) answer **doesn't count against your rate limit when the request is authenticated**. Without a token it still counts, although it is faster. So if you track more than a handful of programs, authenticate in one of two ways:

1. Set a personal access token (no special scopes are needed for public repositories):

   ```bash
   export GITHUB_TOKEN=ghp_your_token_here
   ```

2. If you use the GitHub CLI, set `USE_GH_AUTH=yes` in `settings.conf` to reuse its login (`gh auth login`), so there is no token to manage.

The token is only ever sent to `api.github.com`, and is handed to `curl` on its standard input, so it never appears in the process list. `GITHUB_TOKEN` wins if both are set. Never commit a token to a repository.

If you do run out of requests, `relup` falls back to the last saved answer and tells you so, instead of failing. If a token has expired or been revoked, GitHub answers "401" and `relup` says so (renew `GITHUB_TOKEN`, or run `gh auth login` when using `USE_GH_AUTH=yes`), and uses the last saved answer where it has one.

Set `CACHE=no` to turn the cache off; it is always safe to delete `~/.cache/relup/`.
