# shellcheck shell=bash
# A program packed in a .tar.gz or .tar.xz (F6, 0.4.0): command-line tools often ship this way
# (ripgrep). The archive is verified like any download, then exactly one program is taken out and
# installed. Hostile archives (names with "../", links, the same name twice) must not write anything
# outside relup's temp folder, and a program that needs its whole folder is refused.

RG_DIR=ripgrep-14.1.1-x86_64-unknown-linux-musl

# acme/tool v<ver>: tool-<ver>-x86_64-linux.<ext> holding the given entries; config tracks it
tar_app() {  # tar_app <ver> <ext> [<name> <content>]...  (default: tool/ with an executable "tool")
    local ver=$1 ext=$2 r=acme/tool a
    a="$T/tool-$ver.$ext"
    shift 2
    if (($# == 0)); then set -- "tool-$ver/README.md" "read me" "x:tool-$ver/tool" "$(fake_elf "$ver")"; fi
    mk_tar "$a" "$@"
    set_releases $r "$(mk_release "v$ver" "$(mk_asset $r "v$ver" "tool-$ver-x86_64-linux.$ext" "@$a")")"
    app_conf tool NAME=Tool SOURCE=github REPO=$r TAG_PREFIX=v \
        "ASSET_REGEX=^tool-[0-9][0-9.]*-x86_64-linux\\.${ext//./\\.}\$" INSTALL=binary BIN_NAME=tool
}

test_tar_gz_program_is_installed() {
    tar_app 2.0.0 tar.gz "tool-2.0.0/README.md" "read me" "tool-2.0.0/complete/_tool" "#compdef tool" \
        "tool-2.0.0/complete/tool.bash" "complete -F _tool tool" "x:tool-2.0.0/tool" "$(fake_elf 2.0.0)"
    run cli -y update tool
    assert_status 0
    assert_contains "Checksum OK"
    assert_contains "Unpacked tool from tool-2.0.0-x86_64-linux.tar.gz."
    assert_not_contains "The program inside is called"   # same name: nothing to rename,
    assert_contains "tool 2.0.0 installed to $BIN/tool ("  # but the location is always shown
    assert_eq "$(cat "$BIN/tool")" "$(fake_elf 2.0.0)" "installed program"
    assert_file_contains "$STATE/tool" "VERSION='2.0.0'"
    [[ -z $(ls -A "$DL") ]] || fail "temporary files left behind: $(ls -A "$DL")"
}

test_tar_xz_program_is_installed() {
    tar_app 2.0.0 tar.xz
    run cli -y update tool
    assert_status 0
    assert_contains "Unpacked tool from tool-2.0.0-x86_64-linux.tar.xz."
    assert_eq "$(cat "$BIN/tool")" "$(fake_elf 2.0.0)" "installed program"
}

test_tar_is_verified_before_unpacking() {
    tar_app 2.0.0 tar.gz
    local f="$MOCK_GH/api/repos_acme_tool_releases_per_page_100.json"
    api_set "repos/acme/tool/releases?per_page=100" "$(jq -c ".[0].assets[0].digest = \"sha256:$(printf '0%.0s' {1..64})\"" "$f")"
    run cli -y update tool
    assert_failed
    assert_contains "CHECKSUM MISMATCH"
    assert_not_contains "Unpacked"
    assert_missing "$BIN/tool"
}

test_tar_only_counts_executable_files() {
    # a completion script without the executable bit is not a second program
    tar_app 2.0.0 tar.gz "x:tool-2.0.0/tool" "$(fake_elf 2.0.0)" "tool-2.0.0/install.sh" "$(fake_script x)"
    run cli -y update tool
    assert_status 0
    assert_eq "$(cat "$BIN/tool")" "$(fake_elf 2.0.0)" "installed program"
}

test_tar_with_paths_and_links_writes_nothing_outside() {
    tar_app 1.9.0 tar.gz "x:../../../../escaped" "$(fake_elf 1.9.0)" "x:/tmp/escaped" "$(fake_elf 1.9.0)"
    run cli -y update tool
    assert_failed
    assert_contains "has no AppImage or program inside that relup can install"
    tar_app 2.0.0 tar.gz
    run cli -y update tool
    assert_status 0
    [[ -z $(find "$T" -name escaped -not -path "$MOCK_GH/*") ]] || fail "a file escaped:\n$(find "$T" -name escaped)"
    # links are never candidates
    tar_app 2.0.1 tar.gz "tool" "@link:/etc/passwd" "hard" "@hard:/etc/passwd"
    run cli -y update tool
    assert_failed
    assert_contains "has no AppImage or program inside that relup can install"
    # a file and then a link with the same name: unpacking would leave the link
    tar_app 2.0.2 tar.gz "x:tool" "$(fake_elf 2.0.2)" "tool" "@link:/etc/passwd"
    run cli -y update tool
    assert_failed
    assert_contains "tool appears more than once in tool-2.0.2-x86_64-linux.tar.gz; not installing it."
    assert_eq "$(cat "$BIN/tool")" "$(fake_elf 2.0.0)" "left alone"
}

test_tar_with_its_own_libraries_is_refused() {
    # Zen Browser's .tar.xz: a whole folder with the program and its libraries
    tar_app 2.0.0 tar.xz "x:zen/zen" "$(fake_elf 2.0.0)" "zen/libxul.so" "lib" "zen/libmozgtk.so.1" "lib"
    run cli -y update tool
    assert_failed
    assert_contains "zen/zen in tool-2.0.0-x86_64-linux.tar.xz comes with its own libraries (a whole folder of files) and won't run on its own."
    assert_missing "$BIN/tool"
}

test_tar_several_programs_picks_the_named_one() {
    tar_app 2.0.0 tar.gz "x:d/tool-helper" "$(fake_elf helper)" "x:d/tool" "$(fake_elf 2.0.0)"
    run cli -y update tool
    assert_status 0
    assert_eq "$(cat "$BIN/tool")" "$(fake_elf 2.0.0)" "the one called tool"
    tar_app 2.0.1 tar.gz "x:d/one" "$(fake_elf one)" "x:d/two" "$(fake_elf two)"
    run cli -y update tool
    assert_failed
    assert_contains "holds several programs, and relup can't tell which one to install:"
}

test_tar_size_limit() {
    load_relup
    mk_tar "$T/big.tar.gz" "x:tool" "0123456789"
    ARCHIVE_MAX_BYTES=5
    run unpack_archive "$T/big.tar.gz" "$T/out"
    assert_failed
    assert_contains "tool in big.tar.gz is larger than 4 GB; not unpacking it."
    assert_missing "$T/out/tool"
}

test_tar_entries_listing() {
    load_relup
    mk_tar "$T/a.tgz" "d" "@dir" "x:d/my tool" "abc" "d/notes.txt" "hello" "d/link" "@link:/etc/passwd"
    assert_eq "$(archive_entries "$T/a.tgz")" $'d\t0\t0\td/\nf\t1\t3\td/my tool\nf\t0\t5\td/notes.txt\no\t0\t0\td/link' "entries"
    assert_true is_packed_program "ripgrep-14.1.1-x86_64-unknown-linux-musl.tar.gz"
    assert_true is_packed_program "tool-linux-amd64.tgz"
    assert_true is_packed_program "zen.linux-x86_64.tar.xz"
    assert_false is_packed_program "ripgrep-14.1.1-x86_64-unknown-linux-musl.tar.gz.sha256"
    assert_false is_packed_program "ripgrep-14.1.1-x86_64-apple-darwin.tar.gz"
    assert_false is_packed_program "src-1.0.0.tar.gz"
    assert_false is_packed_program "tool-linux.tar.zst"
}

test_dry_run_describes_the_unpacking() {
    tar_app 2.0.0 tar.gz
    run cli update tool -n
    assert_contains "Would run: unpack the program in tool-2.0.0-x86_64-linux.tar.gz, then install -m 755 <it> $BIN/tool"
    [[ -z $(download_requests) ]] || fail "dry run downloaded something"
}

ripgrep_like() {
    local r=BurntSushi/ripgrep a="$T/rg.tar.gz"
    mk_tar "$a" "$RG_DIR/README.md" "read me" "$RG_DIR/doc/rg.1" "man" "$RG_DIR/complete/_rg" "#compdef rg" \
        "x:$RG_DIR/rg" "$(fake_elf 14.1.1)"
    set_releases $r "$(mk_release 14.1.1 \
        "$(mk_asset $r 14.1.1 "$RG_DIR.tar.gz" "@$a")" \
        "$(mk_asset $r 14.1.1 "$RG_DIR.tar.gz.sha256" "x  $RG_DIR.tar.gz")" \
        "$(mk_asset $r 14.1.1 ripgrep-14.1.1-x86_64-apple-darwin.tar.gz mac)" \
        "$(mk_asset $r 14.1.1 ripgrep-14.1.1-x86_64-pc-windows-msvc.zip win)" \
        "$(mk_asset $r 14.1.1 ripgrep_14.1.1-1_amd64.deb deb)")"
}

# The live case: ripgrep ships its Linux build only as a .tar.gz, and the command is "rg"
test_add_ripgrep_installs_as_rg() {
    ripgrep_like
    run cli add BurntSushi/ripgrep <<< $'y\ny'             # track, proceed
    assert_status 0
    assert_contains "File:        $RG_DIR.tar.gz   (the program inside is unpacked when installing)"
    assert_not_contains "darwin"
    assert_contains "Unpacked rg from $RG_DIR.tar.gz."
    assert_contains "The program inside is called 'rg', so it is installed as rg instead of ripgrep (config updated)."
    assert_contains "ripgrep 14.1.1 installed to $BIN/rg ("
    assert_contains "Installs to: $BIN/ripgrep   (or the name of the program inside the archive)"
    assert_eq "$(cat "$BIN/rg")" "$(fake_elf 14.1.1)" "installed program"
    assert_missing "$BIN/ripgrep"
    assert_file_contains "$APPS/ripgrep.conf" "BIN_NAME='rg'"
    run cli check
    assert_status 0
}

test_add_keeps_name_when_command_exists() {
    ripgrep_like
    printf 'mine\n' > "$BIN/rg"
    run cli add BurntSushi/ripgrep <<< $'y\ny'
    assert_status 0
    assert_contains "The program inside is called 'rg', but $BIN/rg already exists; installing it as ripgrep."
    assert_eq "$(cat "$BIN/rg")" "mine" "left alone"
    assert_eq "$(cat "$BIN/ripgrep")" "$(fake_elf 14.1.1)" "installed program"
}

# A program called like a command elsewhere on PATH must not take it over (BIN_DIR comes first)
test_add_does_not_take_a_command_name_from_path() {
    tar_app 2.0.0 tar.gz "x:d/sudo" "$(fake_elf 2.0.0)"
    printf 'real\n' > "$SYSBIN/sudo"
    run cli -y update tool
    assert_status 0
    assert_contains "The program inside is called 'sudo', but that name is already $SYSBIN/sudo; installing it as tool."
    assert_missing "$BIN/sudo"
    assert_eq "$(cat "$BIN/tool")" "$(fake_elf 2.0.0)" "installed under its own name"
    assert_file_contains "$APPS/tool.conf" "BIN_NAME='tool'"
}

test_add_does_not_take_a_shell_builtin_name() {
    tar_app 2.0.0 tar.gz "x:d/cd" "$(fake_elf 2.0.0)"
    run cli -y update tool
    assert_status 0
    assert_contains "The program inside is called 'cd', but that name is already a shell command; installing it as tool."
    assert_missing "$BIN/cd"
}

test_update_keeps_the_configured_name() {
    tar_app 2.0.0 tar.gz "x:d/other" "$(fake_elf 2.0.0)"
    run cli -y update tool
    assert_status 0
    assert_contains "so it is installed as other instead of tool (config updated)"
    local r=acme/tool a="$T/next.tar.gz"
    mk_tar "$a" "x:d/third" "$(fake_elf 2.0.1)"
    set_releases $r "$(mk_release v2.0.1 "$(mk_asset $r v2.0.1 tool-2.0.1-x86_64-linux.tar.gz "@$a")")"
    run cli -y update tool
    assert_status 0
    assert_not_contains "The program inside is called"
    assert_eq "$(cat "$BIN/other")" "$(fake_elf 2.0.1)" "updated in place"
    assert_missing "$BIN/third"
}

# The bar is redrawn on one line; a shorter last frame must not leave the end of a longer one
test_progress_bar_clears_the_rest_of_the_line() {
    load_relup
    run draw_bar 1048576 1048576
    [[ $output == *$'1 MB / 1 MB\e[K' ]] || fail "no clear-to-end-of-line after the bar: $(printf %q "$output")"
}

# cargo-dist releases (uv, ruff, atuin): installer scripts next to the Linux archives. The scripts
# (and a macOS build without an extension) must not hide the Linux archive.
test_linux_archive_beside_installer_scripts() {
    load_relup
    W_RELEASE='{"assets":[
        {"name":"uv-installer.sh","size":10,"url":"u/sh"},{"name":"uv-installer.ps1","size":10,"url":"u/ps1"},
        {"name":"uv-x86_64-unknown-linux-gnu.tar.gz","size":10,"url":"u/linux"},
        {"name":"uv-aarch64-apple-darwin.tar.gz","size":10,"url":"u/mac"},
        {"name":"uv-x86_64-unknown-linux-gnu.tar.gz.sha256","size":10,"url":"u/sum"}]}'
    assert_eq "$(asset_rows binary "" | cut -f1)" "uv-x86_64-unknown-linux-gnu.tar.gz" "only the Linux archive"
    W_RELEASE='{"assets":[{"name":"tool-macos","size":10,"url":"u/mac"},
        {"name":"tool-linux-x86_64.tar.gz","size":10,"url":"u/linux"}]}'
    assert_eq "$(asset_rows binary "" | cut -f1)" "tool-linux-x86_64.tar.gz" "not hidden by a macOS build"
    W_RELEASE='{"assets":[{"name":"tool-linux-x86_64","size":10,"url":"u/plain"},
        {"name":"tool-linux-x86_64.tar.gz","size":10,"url":"u/linux"}]}'
    assert_eq "$(asset_rows binary "" | cut -f1)" "tool-linux-x86_64" "a plain Linux program still wins"
}

# A hint about an archive relup can't unpack belongs to the add that found it, not the next one.
test_archive_hint_does_not_carry_over_to_the_next_add() {
    load_relup
    local r=acme/other
    set_releases $r "$(mk_release v1.0.0 "$(mk_asset $r v1.0.0 other-1.0.0.dmg "x")")"
    W_ARCHIVE_HINT="The Linux build is packed in an archive (stale)."
    output=$(add_program "https://github.com/acme/other/releases/tag/v1.0.0" 2>&1 </dev/null)
    assert_contains "Nothing in v1.0.0"
    assert_not_contains "stale"
}

# 0.4.1: a command name chosen in the wizard's summary is kept, also for a program from an archive
test_add_chosen_command_name_is_not_replaced_by_the_archives() {
    ripgrep_like
    run cli add BurntSushi/ripgrep <<< $'c\n1\nrgx\ny\ny'   # change, command name, rgx, track, proceed
    assert_status 0
    assert_contains "Installs to: $BIN/rgx   ["
    assert_eq "$(grep -c "or the name of the program inside the archive" <<< "$output")" 1 "summaries naming the archive's program (only the first)"
    assert_not_contains "installed as rg"
    assert_file_contains "$APPS/ripgrep.conf" "BIN_NAME='rgx'"
    assert_eq "$(cat "$BIN/rgx")" "$(fake_elf 14.1.1)" "installed program"
    assert_missing "$BIN/rg"
}
