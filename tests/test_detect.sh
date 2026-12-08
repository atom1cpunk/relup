# shellcheck shell=bash
# Finding a program that is already installed by other means when adding it (F3): a single file
# elsewhere in PATH or in ~/Applications (offered for tracking), a file that belongs to an rpm
# package, a folder in /opt, an rpm package with a similar name, and a Flatpak (warnings only).
# The search folders and Flatpak list are fakes (see setup_env); nothing found is ever run.

one_tool() {  # acme/tool v2.0.0 and v1.0.0, AppImages
    local r=acme/tool
    set_releases $r \
        "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0.AppImage "$(fake_elf 2)")")" \
        "$(mk_release v1.0.0 --date 2026-01-01 "$(mk_asset $r v1.0.0 tool-1.0.0.AppImage "$(fake_elf 1)")")"
}

test_says_where_it_looked() {
    one_tool
    run cli add acme/tool <<< $'1\ny\nn'                # latest, track, don't install
    assert_status 0
    assert_contains "[not installed]"
    assert_contains "Looked in:   ~/.local/bin/tool, your PATH, ~/Applications, $OPT, Flatpak apps"
    assert_not_contains "Note:"
}

test_copy_in_path_can_be_tracked() {
    one_tool
    printf %s "$(fake_elf 1)" > "$SYSBIN/tool"; chmod +x "$SYSBIN/tool"   # the v1.0.0 file, put there by hand
    run cli add acme/tool <<< $'1\n1\ny\ny'             # latest, track that file, track, proceed
    assert_status 0
    assert_contains "Tool seems to be installed already: $SYSBIN/tool (version 1.0.0, recognised from its checksum)."
    assert_contains "1) Track that file: relup updates it where it is"
    assert_contains "Installs to: $SYSBIN/tool   (the copy that was already there)   [installed: 1.0.0 (recognised from its checksum)"
    assert_not_contains "Looked in:"
    assert_file_contains "$APPS/tool.conf" "DEST_DIR='$SYSBIN'"
    assert_file_contains "$APPS/tool.conf" "BIN_NAME='tool'"
    assert_contains "Tool: 1.0.0 -> 2.0.0"
    assert_eq "$(cat "$SYSBIN/tool")" "$(fake_elf 2)" "updated in place"
    assert_missing "$BIN/tool"
}

test_copy_in_path_left_alone_on_request() {
    one_tool
    printf 'not a release file' > "$SYSBIN/tool"; chmod +x "$SYSBIN/tool"
    run cli add acme/tool <<< $'1\n2\ny\ny'             # install relup's own copy instead
    assert_status 0
    assert_contains "(version unknown)"
    assert_contains "Note: Another copy is at $SYSBIN/tool; installing adds a second one (whichever comes first in your PATH runs)."
    assert_file_contains "$APPS/tool.conf" "#DEST_DIR="
    assert_eq "$(cat "$BIN/tool")" "$(fake_elf 2)" "relup's own copy"
    assert_eq "$(cat "$SYSBIN/tool")" "not a release file" "the other copy is untouched"
}

test_appimage_in_applications_via_symlink() {
    one_tool
    mkdir -p "$HOME/Applications"
    printf %s "$(fake_elf 2)" > "$HOME/Applications/Tool-x86_64.AppImage"; chmod +x "$HOME/Applications/Tool-x86_64.AppImage"
    ln -s "$HOME/Applications/Tool-x86_64.AppImage" "$SYSBIN/tool"
    run cli add acme/tool <<< $'1\n1\ny'                # latest, track that file, track
    assert_status 0
    assert_contains "Tool seems to be installed already: $SYSBIN/tool -> ~/Applications/Tool-x86_64.AppImage (version 2.0.0, recognised from its checksum)."
    assert_not_contains "Another copy"                  # the link and the file are one copy
    assert_file_contains "$APPS/tool.conf" "DEST_DIR='$HOME/Applications'"
    assert_file_contains "$APPS/tool.conf" "BIN_NAME='Tool-x86_64.AppImage'"
    assert_contains "-> up to date"
}

test_file_from_a_package_is_only_mentioned() {
    one_tool
    printf %s "$(fake_elf 1)" > "$SYSBIN/tool"; chmod +x "$SYSBIN/tool"
    rpm_installed tool-bin 1.0.0
    printf '%s\ttool-bin\n' "$SYSBIN/tool" > "$MOCK_RPMDB/.owners"
    run cli add acme/tool <<< $'1\ny\nn'
    assert_status 0
    assert_not_contains "seems to be installed already"
    assert_contains "Note: $SYSBIN/tool belongs to the package tool-bin (installed with dnf)."
    assert_file_contains "$APPS/tool.conf" "#DEST_DIR="
}

test_folder_in_opt_is_only_mentioned() {
    one_tool
    mkdir -p "$OPT/Tool"
    run cli add acme/tool <<< $'1\ny\nn'
    assert_contains "Note: Found the folder $OPT/Tool; relup doesn't manage it."
}

test_flatpak_copy_is_warned_about() {
    one_tool
    printf 'com.acme.Tool\tTool\t1.9.0\norg.other.Thing\tThing\t1.0\n' > "$MOCK_FLATPAK"
    run cli add acme/tool <<< $'1\ny\nn'
    assert_status 0
    assert_contains "Note: A Flatpak of Tool is installed (com.acme.Tool 1.9.0). Installing from GitHub adds a second copy; the Flatpak keeps its own data in ~/.var/app/com.acme.Tool/."
    assert_not_contains "Thing"
    assert_exists "$APPS/tool.conf"                    # only a warning
}

test_flatpak_matched_by_name() {
    local r=ente-io/ente
    set_releases $r "$(mk_release auth-v4.4.27 "$(mk_asset $r auth-v4.4.27 ente-auth-4.4.27-x86_64.AppImage "$(fake_elf a)")")"
    printf 'io.ente.auth\tEnte Auth\t4.4.20\n' > "$MOCK_FLATPAK"
    run cli add ente-io/ente <<< $'1\ny\nn'            # architecture, track, don't install
    assert_contains "Note: A Flatpak of Ente Auth is installed (io.ente.auth 4.4.20)."
}

# Brave on the user's machine: installed as brave-origin, GitHub's files are brave-origin-nightly.
test_similar_rpm_package_is_mentioned() {
    local r=brave/brave-browser
    set_releases $r "$(mk_release v1.86.1 "$(mk_asset $r v1.86.1 brave-origin-nightly-1.86.1-1.x86_64.rpm \
        "$(fake_rpm brave-origin-nightly 1.86.1)")")"
    rpm_installed brave-origin 1.85.118
    rpm_installed brave-keyring 1.19            # repository setup, not a copy of Brave
    rpm_installed bash 5.2
    run cli add brave/brave-browser <<< $'1\ny\nn'    # architecture, track, don't install
    assert_status 0
    assert_contains "Package:     brave-origin-nightly   [not installed]"
    assert_contains "Looked in:   package brave-origin-nightly, your PATH"
    assert_contains "Note: A similar package is installed: brave-origin 1.85.118. It is not brave-origin-nightly, so installing would add a second copy."
    assert_not_contains "brave-keyring"
    assert_not_contains "bash 5.2"
}

test_find_copies_matches_names_loosely() {
    load_relup
    mkdir -p "$HOME/Applications"
    local f
    for f in Zen.AppImage zen-x86_64.AppImage zen-1.24b-linux.AppImage zenith zen.txt; do
        printf x > "$HOME/Applications/$f"
    done
    printf x > "$SYSBIN/zen"            # in PATH but not executable: not a program
    RELUP_FIND_PATH=$SYSBIN; FIND_PATH=$SYSBIN; FIND_DIRS="$HOME/Applications"
    local got
    got=$(find_copies zen | cut -f1 | sed "s|$HOME/Applications/||" | LC_ALL=C sort | tr '\n' ' ')
    assert_eq "$got" "Zen.AppImage zen-1.24b-linux.AppImage zen-x86_64.AppImage " "matches"
    assert_eq "$(find_copies ab)" "" "names under 3 letters are not searched"
}

# A PATH link into an application folder (/usr/local/bin/zen -> /opt/zen/zen) is part of that
# installation: replacing that one file with a single-file program would break it. A note only.
test_file_inside_an_application_folder_is_not_offered() {
    one_tool
    mkdir -p "$OPT/tool"
    printf %s "$(fake_elf 1)" > "$OPT/tool/tool"; chmod +x "$OPT/tool/tool"; : > "$OPT/tool/libxul.so"
    ln -s "$OPT/tool/tool" "$SYSBIN/tool"
    run cli add acme/tool <<< $'1\ny\nn'                # latest, track, don't install
    assert_status 0
    assert_not_contains "Track that file"
    assert_contains "Note: $SYSBIN/tool is part of the folder $OPT/tool (another installation); relup doesn't manage it."
    assert_file_contains "$APPS/tool.conf" "#DEST_DIR="
    assert_eq "$(cat "$OPT/tool/tool")" "$(fake_elf 1)" "left alone"
}
