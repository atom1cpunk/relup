#!/usr/bin/env bash
# Claude Code hook (PostToolUse on Edit|Write): after Claude edits a Go file, check that it is
# formatted and run golangci-lint (which includes go vet) on its package. Problems go back to
# Claude (exit 2, message on stderr) so they are fixed straight away. Other files are ignored.
f=$(jq -r '.tool_input.file_path // .tool_response.filePath // empty')
[[ -n $f && $f == *.go && -f $f ]] || exit 0
root=${CLAUDE_PROJECT_DIR:-.}
dir=$(realpath --relative-to="$root" -- "$(dirname -- "$f")") || exit 0
[[ $dir != ..* ]] || exit 0 # outside the project
cd -- "$root" || exit 0

if out=$(gofmt -l -- "$f" 2>&1) && [[ -n $out ]]; then
    printf 'gofmt: %s is not formatted (run gofmt -w)\n' "$f" >&2
    exit 2
elif [[ -n $out ]]; then
    printf 'gofmt found a problem in %s:\n%s\n' "$f" "$out" >&2
    exit 2
fi

command -v golangci-lint >/dev/null || exit 0
if ! out=$(golangci-lint run "./$dir" 2>&1); then
    printf 'golangci-lint found problems in ./%s:\n%s\n' "$dir" "$out" >&2
    exit 2
fi
exit 0
