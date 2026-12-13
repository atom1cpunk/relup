# Contributing

## Tests

```bash
tests/run.sh               # run every test
tests/run.sh checksum      # only tests whose name contains "checksum"
tests/run.sh -v            # also show the output of passing tests
```

The tests need only `bash`, `jq` and coreutils. They use the real `jq` but replace `curl`, `rpm`, `sudo` and `flatpak` with small fakes (in `tests/mocks/`): a pretend GitHub served from files, a pretend rpm database, a `sudo dnf` that only updates that database, and a pretend list of Flatpaks. Each test runs in its own temporary home folder, so your real configuration, installed programs and the network are never touched.

Before sending a change, also run:

```bash
bash -n relup
shellcheck relup
shellcheck -x tests/run.sh tests/lib.sh tests/test_*.sh tests/mocks/*
```

GitHub runs the same checks (syntax, `shellcheck` and the tests) on every push and pull request.
