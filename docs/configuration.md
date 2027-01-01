# Configuration

Back to the [README](../README.md).

There are no global settings. Each program's settings are changed with `relup change`, `pin`, `unpin` and `skip`.

## Files

| Path | What it holds |
|---|---|
| `~/.config/relup/config.json` | Your programs and the choices made for each, and the watch list |
| `~/.config/relup/token` | Your GitHub token, if you set one |
| `~/.local/state/relup/state.json` | What relup installed: versions, files, digests; and which releases of watched projects you've seen |
| `~/.local/state/relup/relup.log` | [The log](using-relup.md#the-log); `relup.log.1` is the one before |
| `~/.cache/relup/` | Saved GitHub answers and temporary files; can be deleted at any time |
| `~/.local/bin/` | The programs' commands |
| `~/.local/share/relup/apps/` | Programs that need their own folder |
| `~/.local/share/relup/icons/` | Icons of the menu entries |
| `~/.local/share/applications/relup-<name>.desktop` | The menu entries |

The standard variables `XDG_CONFIG_HOME`, `XDG_STATE_HOME`, `XDG_CACHE_HOME` and `XDG_DATA_HOME` are followed.

relup keeps one previous copy of `config.json` and `state.json`. If one is damaged, the next command that changes something offers to restore that copy or start again. A file written by a newer relup is left alone. Nothing is read from relup 0.4.x, which keeps other files in the same folders.

## GitHub's limit and a token

Without a token, GitHub answers 60 requests an hour, which is enough for a small number of programs. relup asks again only for what has changed, and tells you when the limit is reached.

A token raises the limit. relup only reads public information, so create a [fine-grained token](https://github.com/settings/personal-access-tokens/new) with public read-only access and no extra permissions, then:

```bash
relup token set       # asks for it without showing it
relup token remove
```

It's saved in a file only you can read, and sent only to `api.github.com`. If the variable `GITHUB_TOKEN` is set, it's used instead. When GitHub rejects a token, relup says so and goes on without it.
