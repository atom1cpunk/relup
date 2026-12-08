# shellcheck shell=bash
# A program packed in a .zip (F6, 0.4.0): Jellyfin Desktop ships its AppImage zipped. The zip is
# verified like any download, then exactly one program is taken out and installed. Hostile zips
# (names with "../", symlinks, several programs) must not write anything outside relup's temp folder.

skip_without_unzip() { if ! command -v unzip >/dev/null; then echo "skipped: unzip not installed"; exit 0; fi; }

# acme/tool v<ver>: tool-<ver>-linux-appimage-x86_64.zip holding the given entries; config tracks it
zip_app() {  # zip_app <ver> [<name> <content>]...  (default: one AppImage)
    local ver=$1 r=acme/tool z="$T/tool-$1.zip"
    shift
    if (($# == 0)); then set -- "Tool-x86_64.AppImage" "$(fake_elf "$ver")"; fi
    mk_zip "$z" "$@"
    set_releases $r "$(mk_release "v$ver" "$(mk_asset $r "v$ver" "tool-$ver-linux-appimage-x86_64.zip" "@$z")")"
    app_conf tool NAME=Tool SOURCE=github REPO=$r TAG_PREFIX=v \
        'ASSET_REGEX=^tool-[0-9][0-9.]*-linux-appimage-x86_64\.zip$' INSTALL=binary BIN_NAME=tool
}

test_zipped_appimage_is_installed() {
    skip_without_unzip
    zip_app 2.0.0 "Tool-x86_64.AppImage" "$(fake_elf 2.0.0)" "README.txt" "read me" "tool.desktop" "[Desktop Entry]"
    run cli -y update tool
    assert_status 0
    assert_contains "Checksum OK"
    assert_contains "Unpacked Tool-x86_64.AppImage from tool-2.0.0-linux-appimage-x86_64.zip."
    assert_eq "$(cat "$BIN/tool")" "$(fake_elf 2.0.0)" "installed program"
    assert_file_contains "$STATE/tool" "VERSION='2.0.0'"
    [[ -z $(ls -A "$DL") ]] || fail "temporary files left behind: $(ls -A "$DL")"
    run cli list
    assert_line '^1 +tool .* 2\.0\.0'
}

test_zip_is_verified_before_unpacking() {
    skip_without_unzip
    zip_app 2.0.0
    # GitHub's published digest doesn't match the zip
    local f="$MOCK_GH/api/repos_acme_tool_releases_per_page_100.json"
    api_set "repos/acme/tool/releases?per_page=100" "$(jq -c ".[0].assets[0].digest = \"sha256:$(printf '0%.0s' {1..64})\"" "$f")"
    run cli -y update tool
    assert_failed
    assert_contains "CHECKSUM MISMATCH"
    assert_not_contains "Unpacked"
    assert_missing "$BIN/tool"
}

test_zip_with_paths_and_links_writes_nothing_outside() {
    skip_without_unzip
    zip_app 2.0.0 "../../../../escaped.AppImage" "$(fake_elf evil)" "link.AppImage" "@link:/etc/passwd"
    run cli -y update tool
    assert_failed                                       # "../" is skipped; the zip lists the link as a link
    assert_contains "tool-2.0.0-linux-appimage-x86_64.zip has no AppImage or program inside that relup can install."
    zip_app 2.0.1 "../../../../escaped.AppImage" "$(fake_elf 2.0.1)" "sub/Tool.AppImage" "$(fake_elf 2.0.1)"
    run cli -y update tool
    assert_status 0
    assert_contains "Unpacked Tool.AppImage"             # the name reaching outside is never a candidate
    assert_eq "$(cat "$BIN/tool")" "$(fake_elf 2.0.1)" "installed program"
    [[ -z $(find "$T" -name escaped.AppImage -not -path "$MOCK_GH/*") ]] || fail "a file escaped:\n$(find "$T" -name escaped.AppImage)"
    zip_app 2.0.2 "link.AppImage" "@link:/etc/passwd"
    run cli -y update tool
    assert_failed
    assert_contains "tool-2.0.2-linux-appimage-x86_64.zip has no AppImage or program inside that relup can install."
    assert_missing "$BIN/link.AppImage"
}

test_zip_picks_this_machines_architecture() {
    skip_without_unzip
    [[ $(uname -m) == x86_64 ]] || { echo "skipped: not an x86_64 machine"; exit 0; }
    zip_app 2.0.0 "Tool-aarch64.AppImage" "$(fake_elf arm)" "Tool-x86_64.AppImage" "$(fake_elf 2.0.0)"
    run cli -y update tool
    assert_status 0
    assert_eq "$(cat "$BIN/tool")" "$(fake_elf 2.0.0)" "the x86_64 one"
}

test_zip_without_a_program_is_refused() {
    skip_without_unzip
    zip_app 2.0.0 "README.txt" "read me" "icons/tool.png" "png" "-d" "$(fake_elf x)" "a*b.AppImage" "$(fake_elf x)"
    run cli -y update tool
    assert_failed
    assert_contains "tool-2.0.0-linux-appimage-x86_64.zip has no AppImage or program inside that relup can install. It holds:"
    assert_contains "  icons/tool.png"
    assert_missing "$BIN/tool"
}

test_dry_run_describes_the_unzip() {
    skip_without_unzip
    zip_app 2.0.0
    run cli update tool -n
    assert_contains "Would run: unzip the program in tool-2.0.0-linux-appimage-x86_64.zip, then install -m 755 <it> $BIN/tool"
    [[ -z $(download_requests) ]] || fail "dry run downloaded something"
}

# The live case: Jellyfin Desktop's Linux build exists only as a zipped AppImage in its pre-releases.
test_add_jellyfin_zipped_appimage() {
    skip_without_unzip
    local r=jellyfin/jellyfin-desktop z="$T/j.zip"
    mk_zip "$z" "Jellyfin_Desktop-x86_64.AppImage" "$(fake_elf 2.1.0-pre2)"
    set_releases $r \
        "$(mk_release v2.1.0-pre2 --pre --date 2026-11-20 \
            "$(mk_asset $r v2.1.0-pre2 jellyfin-desktop-v2.1.0-pre2-linux-appimage-x86_64.zip "@$z")" \
            "$(mk_asset $r v2.1.0-pre2 jellyfin-desktop-v2.1.0-pre2-windows-x64-portable.zip zip)" \
            "$(mk_asset $r v2.1.0-pre2 jellyfin-desktop-v2.1.0-pre2-macos-arm64.zip zip)")" \
        "$(mk_release v1.12.0 --date 2025-03-20 \
            "$(mk_asset $r v1.12.0 jellyfin-media-player_1.12.0-noble.deb deb)" \
            "$(mk_asset $r v1.12.0 JellyfinMediaPlayer-1.12.0-windows-x64.exe exe)")"
    run cli add jellyfin/jellyfin-desktop <<< $'1\n1\ny\ny'   # x86_64, the pre-release, track, proceed
    assert_status 0
    assert_contains "using v2.1.0-pre2 (a pre-release) to recognise the program's files"
    assert_contains "File:        jellyfin-desktop-v2.1.0-pre2-linux-appimage-x86_64.zip   (the program inside is unpacked when installing)"
    assert_contains "Program:     Jellyfin Desktop   (id: jellyfin-desktop)"
    assert_not_contains "windows"
    assert_contains "Unpacked Jellyfin_Desktop-x86_64.AppImage"
    assert_eq "$(cat "$BIN/jellyfin-desktop")" "$(fake_elf 2.1.0-pre2)" "installed program"
    assert_file_contains "$APPS/jellyfin-desktop.conf" "PRERELEASES='yes'"
}

test_plain_appimage_preferred_over_zip() {
    local r=acme/tool
    set_releases $r "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0-x86_64.AppImage "$(fake_elf 2)")" \
        "$(mk_asset $r v2.0.0 tool-2.0.0-linux-appimage-x86_64.zip zip)")"
    run cli add acme/tool <<< $'1\ny\nn'
    assert_status 0
    assert_contains "File:        tool-2.0.0-x86_64.AppImage"
    assert_not_contains ".zip"
}

# A zipped AppImage you installed by hand: GitHub's checksum is of the zip, so relup can't recognise
# the file and asks which release it is (default: don't know).
hand_installed_zip_tool() {
    local r=acme/tool z2="$T/t2.zip" z1="$T/t1.zip"
    mk_zip "$z2" "Tool-x86_64.AppImage" "$(fake_elf 2.0.0)"
    mk_zip "$z1" "Tool-x86_64.AppImage" "$(fake_elf 1.0.0)"
    set_releases $r \
        "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0-linux-appimage-x86_64.zip "@$z2")")" \
        "$(mk_release v1.0.0 --date 2026-01-01 "$(mk_asset $r v1.0.0 tool-1.0.0-linux-appimage-x86_64.zip "@$z1")")"
    printf %s "$(fake_elf 1.0.0)" > "$BIN/tool"; chmod +x "$BIN/tool"
}

test_wizard_asks_which_version_is_installed() {
    skip_without_unzip
    hand_installed_zip_tool
    run cli add acme/tool <<< $'1\n1\n2\ny\ny'          # x86_64, latest, "it's v1.0.0", track, proceed
    assert_status 0
    # shellcheck disable=SC2088  # relup prints the ~ literally
    assert_contains "~/.local/bin/tool is already there, but relup can't tell its version (its checksum matches no file GitHub lists)."
    assert_contains "Which release did you install?"
    assert_contains "   0) I don't know (the first update replaces it)"
    assert_contains "Release number (q to cancel) [0]:"
    assert_contains "[installed: 1.0.0 (as you said), since"
    assert_contains "Tool: 1.0.0 -> 2.0.0"
    assert_not_contains "Replace"
    assert_eq "$(cat "$BIN/tool")" "$(fake_elf 2.0.0)" "updated"
    run cli check
    assert_status 0
}

test_wizard_installed_version_unknown_by_default() {
    skip_without_unzip
    hand_installed_zip_tool
    run cli add acme/tool <<< $'1\n1\n\ny\nn'           # x86_64, latest, Enter = don't know, track, don't replace
    assert_status 0
    assert_contains "a copy relup didn't install is there; it matches no recent release, so the first update replaces it"
    assert_contains "Replace $BIN/tool with 2.0.0?"
    assert_missing "$STATE/tool"
    assert_eq "$(cat "$BIN/tool")" "$(fake_elf 1.0.0)" "left alone"
}

test_named_version_is_not_recorded_when_cancelled() {
    skip_without_unzip
    hand_installed_zip_tool
    run cli add acme/tool <<< $'1\n1\n2\nn'             # x86_64, latest, "it's v1.0.0", then don't track
    assert_contains "Cancelled."
    assert_missing "$STATE/tool"
    assert_missing "$APPS/tool.conf"
}

# A command-line tool zipped with its LICENSE and README: only the executable file is a program.
test_zip_with_license_and_readme() {
    skip_without_unzip
    zip_app 2.0.0 "d/toolctl" "$(fake_elf 2.0.0)" "r:d/LICENSE" "MIT License" "r:d/README" "read me"
    run cli -y update tool
    assert_status 0
    assert_contains "Unpacked toolctl from tool-2.0.0-linux-appimage-x86_64.zip."
    assert_eq "$(cat "$BIN/toolctl")" "$(fake_elf 2.0.0)" "installed program"
}

# Made on Windows: no permissions to go by, but LICENSE and COPYING are known names.
test_zip_without_permissions_skips_document_names() {
    skip_without_unzip
    zip_app 2.0.0 "w:toolctl" "$(fake_elf 2.0.0)" "w:LICENSE" "MIT License" "w:COPYING" "GPL"
    run cli -y update tool
    assert_status 0
    assert_contains "Unpacked toolctl from"
    assert_eq "$(cat "$BIN/toolctl")" "$(fake_elf 2.0.0)" "installed program"
}
