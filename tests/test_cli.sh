# shellcheck shell=bash
# Command line handling, --dry-run, list, settings, and the "add" wizard.

test_version_and_help() {
    run cli --version
    assert_eq "$output" "relup $(sed -n 's/^TOOL_VERSION="\(.*\)"$/\1/p' "$RELUP")" "--version"
    run cli --help
    assert_status 0
    assert_contains "update --all"
    assert_contains "--dry-run"
}

test_bad_arguments_are_rejected() {
    run cli check extra
    assert_status 1
    assert_contains "Unexpected argument: extra"
    run cli update a b
    assert_status 1
    assert_contains "Unexpected argument: b"
    run cli frobnicate
    assert_status 1
    assert_contains "Unknown command: frobnicate"
    run cli -n list
    assert_status 1
    assert_contains "--dry-run only applies to 'update'"
}

test_update_needs_a_target() {
    std_rpm_app tool 2.0.0
    run cli update
    assert_status 1
    assert_contains "Usage: relup update <id> | --all"
    run cli update nope
    assert_failed
    assert_contains "Unknown program: nope"
}

test_no_programs_yet() {
    run cli check
    assert_status 0
    assert_contains "No programs tracked yet."
}

test_settings_file_created_on_first_run() {
    rm "$CONF_DIR/settings.conf"
    run cli list
    assert_status 0
    for key in DOWNLOAD_DIR CLEAR_SCREEN BIN_DIR CACHE USE_GH_AUTH; do
        assert_file_contains "$CONF_DIR/settings.conf" "${key}="
    done
}

test_list_works_offline() {
    std_rpm_app tool 2.0.0; rpm_installed tool 1.0.0
    touch "$MOCK_GH/offline"
    run cli list
    assert_status 0
    assert_line '^1 +tool +tool +acme/tool +1\.0\.0 '
    [[ ! -s $MOCK_LOG ]] || fail "list contacted the network:\n$(cat "$MOCK_LOG")"
}

test_config_naming_a_helper_function_does_not_hang() {
    app_conf x REPO=acme/x 'ASSET_REGEX=x' SOURCE=get
    status=0; output=$(timeout 10 bash "$RELUP" check 2>&1) || status=$?
    [[ $status -ne 124 ]] || fail "relup check hung"
    assert_contains "SOURCE 'get' is not supported"
}

test_list_flags_broken_config() {
    app_conf broken REPO=nonsense
    run cli list
    assert_line '^1 +broken +\(config has errors, try: relup edit broken\)$'
}

test_unsafe_config_file_name_is_skipped() {
    std_rpm_app tool 2.0.0
    printf "REPO='acme/x'\n" > "$APPS/bad name.conf"
    run cli list
    assert_status 0
    assert_contains "Ignoring $APPS/bad name.conf"
    assert_line '^1 +tool '
    assert_not_contains "bad name  "
}

test_dry_run_changes_nothing() {
    std_rpm_app tool 2.0.0
    run cli update tool --dry-run
    assert_status 0
    assert_contains "tool: not installed -> 2.0.0  (released 2026-11-20)"
    assert_contains "File:      tool-2.0.0-1.x86_64.rpm (1 KB)"
    assert_contains "From:      https://github.com/acme/tool/releases/download/v2.0.0/tool-2.0.0-1.x86_64.rpm"
    assert_contains "Checksum:  sha256 digest published by GitHub"
    assert_contains "Would run: sudo dnf install -y $DL/relup.XXXXXX/tool-2.0.0-1.x86_64.rpm"
    assert_contains "Dry run: nothing was downloaded or installed."
    [[ -z $(download_requests) ]] || fail "dry run downloaded:\n$(download_requests)"
    assert_no_sudo
    assert_eq "$(rpm_version tool)" none "installed version"
}

test_dry_run_explains_checksum_situation() {
    std_rpm_app aaa 2.0.0 none; rpm_installed aaa 1.0.0
    std_rpm_app bbb 2.0.0 none; rpm_installed bbb 1.0.0
    printf "VERIFY_CHECKSUM='required'\n" >> "$APPS/bbb.conf"
    run cli update --all -n
    assert_status 0
    assert_contains "Would run: sudo dnf upgrade -y"
    assert_contains "none published; you would be asked before installing"
    assert_contains "none published; the install would be refused (VERIFY_CHECKSUM=required)"
    assert_not_contains "Proceed with all?"
    [[ -z $(download_requests) ]] || fail "dry run downloaded something"
}

# ---------- the add wizard ----------

test_add_rpm_program() {
    local r=acme/tool
    set_releases $r "$(mk_release v2.0.0 \
        "$(mk_asset $r v2.0.0 tool-2.0.0-1.x86_64.rpm "$(fake_rpm tool-bin 2.0.0)")" \
        "$(mk_asset $r v2.0.0 tool-2.0.0-1.aarch64.rpm "$(fake_rpm tool-bin 2.0.0)")")"
    # change, track only (this machine's build is taken; one release: no version question), track
    run cli add https://github.com/acme/tool/releases <<< $'c\n2\ny'
    assert_status 0
    assert_not_contains "Which build"
    assert_contains "Package:     tool-bin   [not installed]"
    assert_contains "Install and track this program? [Y/n, c = change]"
    assert_contains "   2) Track only, don't install now"
    assert_contains "Track this program (without installing it now)? [Y/n, c = change]"
    assert_contains "Not installed now, as you chose. 'relup update tool' installs it whenever you like."
    assert_not_contains "Proceed?"
    local f="$APPS/tool.conf"
    assert_exists "$f"
    assert_file_contains "$f" "NAME='Tool'"
    assert_file_contains "$f" "REPO='acme/tool'"
    assert_file_contains "$f" "TAG_PREFIX='v'"
    assert_file_contains "$f" "ASSET_REGEX='^tool-[0-9][0-9.]*([-.~_]?(alpha|beta|rc|pre|preview|dev|a|b)[0-9.]*)?(-[0-9]+)?\.x86_64\.rpm\$'"
    assert_file_contains "$f" "INSTALL='rpm'"
    assert_file_contains "$f" "PKG='tool-bin'"
    grep -q $'\t0-524287\t' "$MOCK_LOG" || fail "package name not read from the start of the file:\n$(cat "$MOCK_LOG")"
    assert_no_sudo
    run cli check
    assert_line '^1 +tool +none +2\.0\.0 .*not installed$'
}

test_add_detects_installed_program() {
    local r=acme/tool
    set_releases $r "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0.rpm "$(fake_rpm tool-bin 2.0.0)")")"
    rpm_installed tool-bin 2.0.0
    run cli add acme/tool <<< $'y'
    assert_status 0
    assert_contains "Package:     tool-bin   [installed: 2.0.0, since"
    assert_contains "-> up to date"
    assert_not_contains "Which build"           # no architecture in the file name
}

test_add_chooses_single_file_over_rpm() {
    local r=localsend/localsend
    set_releases $r "$(mk_release v1.19.0 \
        "$(mk_asset $r v1.19.0 LocalSend-1.19.0-linux-x86-64.rpm "$(fake_rpm localsend_app 1.19.0)")" \
        "$(mk_asset $r v1.19.0 LocalSend-1.19.0-linux-x86-64.AppImage "$(fake_elf 1.19.0)")" \
        "$(mk_asset $r v1.19.0 LocalSend-1.19.0-linux-x86-64.tar.gz "tgz")" \
        "$(mk_asset $r v1.19.0 LocalSend-1.19.0-windows-x86-64.exe "exe")")"
    # INSTALL_TYPE=binary: the single file without a question; track it, install now
    echo "INSTALL_TYPE=binary" >> "$CONF_DIR/settings.conf"
    run cli add localsend/localsend <<< $'y'
    assert_status 0
    assert_not_contains "two kinds of files"
    assert_not_contains "Which build"
    local f="$APPS/localsend.conf"
    assert_file_contains "$f" "NAME='LocalSend'"
    assert_file_contains "$f" "ASSET_REGEX='^LocalSend-[0-9][0-9.]*([-.~_]?(alpha|beta|rc|pre|preview|dev|a|b)[0-9.]*)?-linux-x86-64\.AppImage\$'"
    assert_file_contains "$f" "INSTALL='binary'"
    assert_file_contains "$f" "BIN_NAME='localsend'"
    assert_file_lacks "$f" "PKG="
    assert_eq "$(cat "$BIN/localsend")" "$(fake_elf 1.19.0)" "installed file"
}

test_add_zen_browser_finds_appimage() {
    local r=zen-browser/desktop name args=()
    for name in linux-aarch64.mar linux.mar macos.mar windows.mar zen-aarch64.AppImage zen-aarch64.AppImage.zsync \
                zen-x86_64.AppImage.zsync zen.installer.exe zen.linux-x86_64.tar.xz zen.macos-universal.dmg; do
        args+=("$(mk_asset $r 1.24.3b "$name" "other file")")
    done
    args+=("$(mk_asset $r 1.24.3b zen-x86_64.AppImage "$(fake_elf 1.24.3b)")")
    set_releases $r "$(mk_release 1.24.3b "${args[@]}")"
    # install and track it (this machine's build is taken without asking)
    run cli add https://github.com/zen-browser/desktop/releases <<< $'y'
    assert_status 0
    assert_not_contains "is built for"
    assert_not_contains "Which build"
    assert_not_contains ".mar"
    assert_contains "File: zen-x86_64.AppImage"
    assert_file_contains "$APPS/zen.conf" "ASSET_REGEX='^zen-x86_64\.AppImage\$'"
    assert_file_contains "$APPS/zen.conf" "TAG_PREFIX=''"
    assert_file_contains "$APPS/zen.conf" "INSTALL='binary'"
    run cli check
    assert_line '^1 +zen +1\.24\.3b +1\.24\.3b .*up to date$'
}

test_add_can_be_cancelled_at_every_question() {
    local r=acme/tool
    set_releases $r "$(mk_release v2.0.0 \
        "$(mk_asset $r v2.0.0 tool-2.0.0-1.x86_64.rpm "$(fake_rpm tool 2.0.0)")" \
        "$(mk_asset $r v2.0.0 tool-2.0.0-linux-x86_64.AppImage "$(fake_elf 2)")" \
        "$(mk_asset $r v2.0.0 tool-2.0.0-linux-arm64.AppImage "$(fake_elf 2)")")"
    echo "INSTALL_TYPE=ask" >> "$CONF_DIR/settings.conf"   # so the kind of file is asked
    run cli add acme/tool <<< 'q'                  # kind
    assert_contains "(q to cancel)"
    assert_contains "Cancelled."
    assert_missing "$APPS/tool.conf"
    run cli add <<< 'q'                            # the first question too
    assert_contains "Cancelled."
    assert_no_sudo
}

test_add_asks_again_after_invalid_number() {
    local r=acme/tool
    set_releases $r "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0.AppImage "$(fake_elf 2)")")" \
        "$(mk_release v1.0.0 "$(mk_asset $r v1.0.0 tool-1.0.0.AppImage "$(fake_elf 1)")")"
    run cli add acme/tool <<< $'c\n1\n7\nabc\n1\ny' # change, version: latest or previous
    assert_status 0
    assert_contains "Please enter a number from 1 to 2."
    assert_exists "$APPS/tool.conf"
}

test_add_recognises_existing_copy() {        # the Caligula case from the live test
    local r=ifd3f/caligula
    set_releases $r \
        "$(mk_release v0.5.0 "$(mk_asset $r v0.5.0 caligula-x86_64-linux "$(fake_elf 0.5.0)")")" \
        "$(mk_release v0.4.0 --date 2026-01-01 "$(mk_asset $r v0.4.0 caligula-x86_64-linux "$(fake_elf 0.4.0)")")"
    printf %s "$(fake_elf 0.5.0)" > "$BIN/caligula"   # byte-identical to the release file
    run cli add ifd3f/caligula <<< $'y'         # track (the latest, this machine's build: no questions)
    assert_status 0
    assert_contains "Installs to: $BIN/caligula   [installed: 0.5.0 (recognised from its checksum), since"
    assert_contains "-> up to date"
    assert_not_contains "Proceed?"
    assert_not_contains "Replace"
    assert_file_contains "$STATE/caligula" "VERSION='0.5.0'"
    [[ -z $(download_requests) ]] || fail "something was downloaded:\n$(download_requests)"
}

# The live test of 0.3.1: picking an older release (Zen 1.24b) silently led to an offer to install
# the newest. Since 0.4.0 the wizard asks which version to install: latest, a pre-release or a
# previous version (F2, F12).
older_tool() {  # acme/tool v2.0.0 and v1.0.0, AppImages; <older-digest> for v1.0.0 (default: right)
    local r=acme/tool
    set_releases $r \
        "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0.AppImage "$(fake_elf 2)")")" \
        "$(mk_release v1.0.0 --date 2026-01-01 "$(mk_asset $r v1.0.0 tool-1.0.0.AppImage "$(fake_elf 1)" "${1:-auto}")")"
}

test_add_older_release_installs_it_on_purpose() {
    older_tool
    run cli add acme/tool <<< $'c\n1\n2\n1\ny'       # change, version, previous versions, v1.0.0, install and track
    assert_status 0
    assert_contains "Which version do you want to install?"
    assert_contains "   1) Latest: v2.0.0  (2026-11-20)"
    assert_contains "   2) Previous versions (1)"
    assert_not_contains "Pre-releases"
    assert_contains "   0) Back to: latest / pre-releases / previous versions"
    assert_contains "Version:     1.0.0 (an older release; the latest is v2.0.0, which the next update offers)"
    assert_contains "Tool: not installed -> 1.0.0"
    assert_contains "Checksum OK"
    assert_contains "tool 1.0.0 installed to $BIN/tool ("
    assert_contains "The latest version, 2.0.0, is available; 'relup update tool' installs it."
    assert_not_contains "Are you sure?"
    assert_eq "$(cat "$BIN/tool")" "$(fake_elf 1)" "installed file"
    assert_file_contains "$APPS/tool.conf" "PRERELEASES='no'"
    assert_file_contains "$STATE/tool" "VERSION='1.0.0'"
    assert_file_contains "$XDG_STATE_HOME/relup/verified/tool" "TAG='v1.0.0'"
    run cli check
    assert_status 10                                     # the newest is offered again
    assert_line '^1 +tool .* 1\.0\.0 +2\.0\.0 .*update available'
    run cli -y update tool
    assert_status 0
    assert_eq "$(cat "$BIN/tool")" "$(fake_elf 2)" "updated file"
}

test_add_version_lists_lead_back() {
    older_tool
    # change, version, previous versions, back, latest; change, track only; track
    run cli add acme/tool <<< $'c\n1\n2\n0\n1\nc\n3\ny'
    assert_status 0
    assert_contains "Version:     2.0.0 (the latest, released 2026-11-20)"
    assert_contains "   3) Track only, don't install now"
    assert_contains "Not installed now, as you chose."
    # out of range asks again; v1.0.0; change, track only; track; (y = replace the config)
    run cli add acme/tool <<< $'c\n1\n2\n5\n1\nc\n3\ny\ny'
    assert_contains "Please enter a number from 0 to 1."
    assert_contains "Version:     1.0.0 (an older release"
    assert_contains "Not installed now, as you chose. 'relup update tool' installs it whenever you like."
    assert_missing "$BIN/tool"
    [[ -z $(download_requests) ]] || fail "something was downloaded:\n$(download_requests)"
}

test_add_older_release_checks_its_own_file() {
    older_tool "sha256:$(printf '0%.0s' {1..64})"        # v1.0.0's published digest is wrong
    run cli add acme/tool <<< $'c\n1\n2\n1\ny'
    assert_contains "CHECKSUM MISMATCH"
    assert_contains "tool: not updated."
    assert_missing "$BIN/tool"
}

test_add_older_release_never_downgrades() {
    older_tool
    mkdir -p "$STATE"; printf %s "$(fake_elf 1.5)" > "$BIN/tool"
    printf "VERSION='1.5.0'\nFILE='%s'\n" "$BIN/tool" > "$STATE/tool"   # relup installed 1.5.0
    run cli -y add acme/tool <<< $'c\n1\n2\n1\ny'               # older than what is installed: nothing is installed,
    assert_status 0                                       # not even the latest (-y answers "Proceed?")
    assert_contains "Tool 1.5.0 is installed, which is the same as or newer than 1.0.0 (the version you chose); relup never installs an older version over a newer one."
    assert_contains "The latest version, 2.0.0, is available; 'relup update tool' installs it."
    assert_not_contains "Tool: 1.5.0 -> 2.0.0"
    assert_eq "$(cat "$BIN/tool")" "$(fake_elf 1.5)" "file left alone"
}

test_add_single_release_asks_no_version() {
    local r=acme/tool
    set_releases $r "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0.AppImage "$(fake_elf 2)")")"
    run cli add acme/tool <<< $'y'
    assert_status 0
    assert_not_contains "Which version"
    assert_contains "Version:     2.0.0 (the latest"
}

# Pre-releases: v2.1.0-beta.1 (newer than the latest final), v2.0.0, v2.0.0-rc1 (older: not offered), v1.0.0
pre_tool() {
    local r=acme/tool v
    set_releases $r \
        "$(mk_release v2.1.0-beta.1 --pre --date 2026-11-25 "$(mk_asset $r v2.1.0-beta.1 tool-2.1.0-beta.1.AppImage "$(fake_elf 2.1b)")")" \
        "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0.AppImage "$(fake_elf 2)")")" \
        "$(mk_release v2.0.0-rc1 --pre --date 2026-11-01 "$(mk_asset $r v2.0.0-rc1 tool-2.0.0-rc1.AppImage "$(fake_elf rc)")")" \
        "$(mk_release v1.0.0 --date 2026-01-01 "$(mk_asset $r v1.0.0 tool-1.0.0.AppImage "$(fake_elf 1)")")" \
        "$@"
}

test_add_pre_release_one_off() {
    pre_tool
    run cli add acme/tool <<< $'c\n1\n2\n1\nn\ny'    # change, version, pre-releases, the beta, don't keep them, install and track
    assert_status 0
    assert_contains "   2) Pre-releases (1)"
    assert_contains "   3) Previous versions (1)"
    assert_not_contains "v2.0.0-rc1"                     # older than the final 2.0.0: not listed
    assert_contains "Keep getting pre-releases for updates? [y/N]"
    assert_contains "Version:     2.1.0-beta.1 (pre-release; updates bring final releases only)"
    assert_contains "File:        tool-2.1.0-beta.1.AppImage"
    assert_contains "tool 2.1.0-beta.1 installed to $BIN/tool ("
    assert_not_contains "is available"
    assert_file_contains "$APPS/tool.conf" "PRERELEASES='no'"
    run cli check
    assert_status 0                                      # the beta is newer than 2.0.0
    # the final 2.1.0 comes out: it is newer than its own beta
    local r=acme/tool
    pre_tool "$(mk_release v2.1.0 --date 2026-12-01 "$(mk_asset $r v2.1.0 tool-2.1.0.AppImage "$(fake_elf 2.1)")")"
    api_set "repos/acme/tool/releases?per_page=100" "$(jq -c 'sort_by(.published_at) | reverse' \
        "$MOCK_GH/api/repos_acme_tool_releases_per_page_100.json")"
    run cli check
    assert_status 10
    assert_line '^1 +tool .* 2\.1\.0-beta\.1 +2\.1\.0 .*update available'
}

test_add_pre_release_followed() {
    pre_tool
    run cli add acme/tool <<< $'c\n1\n2\n1\ny\ny'    # change, version, pre-releases, the beta, keep getting them, install and track
    assert_status 0
    assert_contains "Version:     2.1.0-beta.1 (pre-release; updates bring pre-releases too)"
    assert_contains "Tool: not installed -> 2.1.0-beta.1"
    assert_file_contains "$APPS/tool.conf" "PRERELEASES='yes'"
    local r=acme/tool
    pre_tool "$(mk_release v2.2.0-beta.1 --pre --date 2026-12-02 "$(mk_asset $r v2.2.0-beta.1 tool-2.2.0-beta.1.AppImage "$(fake_elf 2.2b)")")"
    api_set "repos/acme/tool/releases?per_page=100" "$(jq -c 'sort_by(.published_at) | reverse' \
        "$MOCK_GH/api/repos_acme_tool_releases_per_page_100.json")"
    run cli check
    assert_status 10
    assert_line '^1 +tool .* 2\.1\.0-beta\.1 +2\.2\.0-beta\.1 .*update available'
    # changed your mind: edit the setting
    sed -i "s/^PRERELEASES='yes'/PRERELEASES='no'/" "$APPS/tool.conf"
    run cli check
    assert_status 0
}

test_add_only_pre_releases() {
    local r=acme/tool
    set_releases $r \
        "$(mk_release v0.2.0-alpha --pre "$(mk_asset $r v0.2.0-alpha tool-0.2.0-alpha.AppImage "$(fake_elf a2)")")" \
        "$(mk_release v0.1.0-alpha --pre --date 2026-01-01 "$(mk_asset $r v0.1.0-alpha tool-0.1.0-alpha.AppImage "$(fake_elf a1)")")"
    run cli add acme/tool <<< $'y'                    # the newest alpha (no question), install and track
    assert_status 0
    assert_contains "There are no final releases yet, only pre-releases"
    assert_not_contains "0) Back"
    assert_not_contains "Keep getting pre-releases"
    assert_file_contains "$APPS/tool.conf" "PRERELEASES='yes'"
    assert_contains "Tool: not installed -> 0.2.0-alpha"
}

test_add_picks_product_in_shared_repo() {
    local r=ente/ente
    set_releases $r \
        "$(mk_release photos-v1.2.0 --date 2026-11-25 "$(mk_asset $r photos-v1.2.0 ente-photos-1.2.0.AppImage "$(fake_elf p)")")" \
        "$(mk_release auth-v4.4.27 "$(mk_asset $r auth-v4.4.27 ente-auth-4.4.27-x86_64.AppImage "$(fake_elf a)")")" \
        "$(mk_release auth-v4.4.26 --date 2026-11-01 "$(mk_asset $r auth-v4.4.26 ente-auth-4.4.26-x86_64.AppImage "$(fake_elf a0)")")"
    run cli add ente/ente <<< $'2\ny'                # product 2 (auth), install and track
    assert_status 0
    assert_contains "ente/ente publishes several programs"
    assert_line '^ +1\) Ente Photos +newest: photos-v1\.2\.0'
    assert_line '^ +2\) Ente Auth +newest: auth-v4\.4\.27'
    assert_not_contains "Which version"
    assert_file_contains "$APPS/ente-auth.conf" "TAG_PREFIX='auth-v'"
    # "v1.0" and "1.0" tags are one product, not two
    r=acme/tool
    set_releases $r \
        "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0.AppImage "$(fake_elf 2)")")" \
        "$(mk_release 1.0.0 --date 2026-01-01 "$(mk_asset $r 1.0.0 tool-1.0.0.AppImage "$(fake_elf 1)")")"
    run cli add acme/tool <<< $'y'
    assert_not_contains "several programs"
}

# 0.4.1: products are named like the program, and only real choices are offered (the Zen live test)
test_add_rolling_pre_release_product_is_not_a_choice() {
    local r=zen-browser/desktop
    set_releases $r \
        "$(mk_release twilight-1 --pre --date 2026-12-09 --title "Twilight build - 1.27t (2026-12-09 at 23:42:30)" \
            "$(mk_asset $r twilight-1 zen-x86_64.AppImage "$(fake_elf t)")")" \
        "$(mk_release 1.25.1b --date 2026-12-04 --title "Release build - 1.25.1b (2026-12-04)" \
            "$(mk_asset $r 1.25.1b zen-x86_64.AppImage "$(fake_elf 1.25.1b)")")"
    run cli add zen-browser/desktop <<< $'y'
    assert_status 0
    assert_not_contains "several programs"
    assert_not_contains "(no prefix)"
    assert_contains "zen-browser/desktop also publishes Zen Twilight (pre-releases only, newest twilight-1); it isn't offered here."
    assert_file_contains "$APPS/zen.conf" "TAG_PREFIX=''"
}

test_add_offers_only_products_with_installable_files() {
    local r=ente-io/ente
    set_releases $r \
        "$(mk_release locker-v1.0.14 --date 2026-12-08 "$(mk_asset $r locker-v1.0.14 ente-locker-v1.0.14.apk apk)")" \
        "$(mk_release ente-cli-v0.4.8 --date 2026-12-07 "$(mk_asset $r ente-cli-v0.4.8 ente-cli-v0.4.8-linux-amd64 "$(fake_elf c)")")" \
        "$(mk_release cli-v0.3.0 --date 2026-06-01 "$(mk_asset $r cli-v0.3.0 ente-cli-v0.3.0-linux-amd64 "$(fake_elf c0)")")" \
        "$(mk_release auth-v4.4.27 "$(mk_asset $r auth-v4.4.27 ente-auth-4.4.27-x86_64.AppImage "$(fake_elf a)")")"
    run cli add ente-io/ente <<< $'2\ny'
    assert_status 0
    assert_line '^ +1\) Ente Cli +newest: ente-cli-v0\.4\.8'
    assert_line '^ +2\) Ente Auth +newest: auth-v4\.4\.27'
    assert_not_contains "Locker"           # Android only
    assert_not_contains "cli-v0.3.0"       # the same program under its older tag
    assert_file_contains "$APPS/ente-auth.conf" "TAG_PREFIX='auth-v'"
}

# A config under another name that already covers the same file would be a near-duplicate (0.3.1).
test_add_warns_when_already_tracked() {
    local r=acme/tool
    set_releases $r "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0.AppImage "$(fake_elf 2)")")"
    cat > "$APPS/my-tool.conf" <<'CONF'
NAME='My Tool'
REPO='Acme/Tool'
TAG_PREFIX='v'
ASSET_REGEX='^tool-.*\.AppImage$'
INSTALL='binary'
BIN_NAME='tool'
CONF
    run cli add acme/tool <<< $'\n'                      # Enter takes the default, which is now "no"
    assert_contains "Note: this file is already tracked as 'My Tool' (my-tool.conf)."
    assert_contains "Install and track this program? [y/N"
    assert_contains "Cancelled."
    assert_missing "$APPS/tool.conf"
    run cli add acme/tool <<< $'y'                    # saying yes still saves it (and installs it)
    assert_exists "$APPS/tool.conf"
    # a different file in the same repository, or another tag prefix, is not a duplicate
    set_releases $r "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0.rpm "$(fake_rpm tool 2.0.0)")")"
    rm "$APPS/tool.conf"
    run cli add acme/tool <<< $'n'
    assert_not_contains "already tracked"
    assert_contains "Install and track this program? [Y/n"
}

test_add_without_installable_files() {
    local r=acme/src
    set_releases $r "$(mk_release v1.0.0 "$(mk_asset $r v1.0.0 src-1.0.0.tar.gz "tgz")" "$(mk_asset $r v1.0.0 src-1.0.0.zip "zip")")"
    run cli add acme/src <<< $'1'
    assert_failed
    assert_contains "Nothing in v1.0.0 or the other recent releases can be installed"
    assert_contains "Files in v1.0.0:"
    assert_contains "  src-1.0.0.tar.gz"
    assert_not_contains "packed in an archive"         # source archives, not a Linux build
    assert_missing "$APPS/src.conf"
}

# Jellyfin Desktop (live test, 2026-12-06): the newest final release has only .deb, .dmg and .exe;
# the Linux AppImage is in the pre-releases. The wizard must look there instead of giving up.
jellyfin_like() {  # jellyfin_like <linux-file-name-in-pre-releases>
    local r=jellyfin/jellyfin-desktop f=$1
    set_releases $r \
        "$(mk_release v2.1.0-pre2 --pre --date 2026-11-20 "$(mk_asset $r v2.1.0-pre2 "${f//VER/2.1.0-pre2}" "$(fake_elf p2)")" \
            "$(mk_asset $r v2.1.0-pre2 jellyfin-desktop-v2.1.0-pre2-windows-x64-installer.zip zip)")" \
        "$(mk_release v2.1.0-pre1 --pre --date 2026-11-03 "$(mk_asset $r v2.1.0-pre1 "${f//VER/2.1.0-pre1}" "$(fake_elf p1)")")" \
        "$(mk_release v2.0.0 --pre --date 2025-12-14)" \
        "$(mk_release v1.12.0 --date 2025-03-20 \
            "$(mk_asset $r v1.12.0 jellyfin-media-player_1.12.0-noble.deb deb)" \
            "$(mk_asset $r v1.12.0 JellyfinMediaPlayer-1.12.0-Intel.dmg dmg)" \
            "$(mk_asset $r v1.12.0 JellyfinMediaPlayer-1.12.0-windows-x64.exe exe)")"
}

test_add_takes_files_from_pre_release_when_final_has_none() {
    jellyfin_like jellyfin-desktop-vVER-linux-x86_64.AppImage   # as if the AppImage weren't zipped
    run cli add jellyfin/jellyfin-desktop <<< $'y'          # install and track (the newest pre-release)
    assert_status 0
    assert_contains "The newest final release, v1.12.0, has no files relup can install; using v2.1.0-pre2 (a pre-release) to recognise the program's files."
    assert_contains "There are no final releases yet, only pre-releases"
    assert_contains "Version:     2.1.0-pre2 (pre-release; updates bring pre-releases too)"
    assert_file_contains "$APPS/jellyfin-desktop.conf" "PRERELEASES='yes'"
}

test_add_explains_a_tarred_linux_build() {
    jellyfin_like jellyfin-desktop-vVER-linux-x86_64.tar.zst    # .zip/.tar.gz/.tar.xz are handled; .tar.zst not
    run cli add jellyfin/jellyfin-desktop <<< ''
    assert_failed
    assert_contains "Nothing in v1.12.0 or the other recent releases can be installed by relup."
    assert_contains "The Linux build is packed in an archive (v2.1.0-pre2: jellyfin-desktop-v2.1.0-pre2-linux-x86_64.tar.zst). relup can unpack .zip, .tar.gz and .tar.xz archives, not this kind."
}

test_add_uses_tag_from_url() {
    local r=acme/tool
    set_releases $r \
        "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0.AppImage "$(fake_elf 2)")")" \
        "$(mk_release v1.0.0 "$(mk_asset $r v1.0.0 tool-1.0.0.AppImage "$(fake_elf 1)")")"
    run cli add https://github.com/acme/tool/releases/tag/v1.0.0 <<< $'\ny'   # latest, install and track
    assert_status 0
    assert_contains "Using release v1.0.0 from the URL to recognise the program's files."
    assert_contains "File:        tool-2.0.0.AppImage"         # the chosen (latest) release's file
    assert_contains "Version:     2.0.0 (the latest"
}

test_add_replacing_config_asks_even_with_y() {
    local r=acme/tool
    set_releases $r "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0.AppImage "$(fake_elf 2)")")"
    app_conf tool REPO=acme/other 'ASSET_REGEX=x'
    run cli -y add acme/tool <<< $'y\nn'
    assert_contains "tool.conf already exists and would be replaced"
    assert_contains "Replace the existing tool.conf? [y/N]"
    assert_contains "Cancelled."
    assert_file_contains "$APPS/tool.conf" "REPO='acme/other'"
}

# No input at a list question cancels, and the command fails (it used to stop halfway with exit 0).
test_no_input_at_a_list_question_fails() {
    std_rpm_app tool 2.0.0; rpm_installed tool 2.0.0
    run cli remove tool < /dev/null
    assert_failed
    assert_contains "No answer (no input); cancelled."
    assert_contains "tool: nothing removed (no answer)."
    assert_exists "$APPS/tool.conf"
    run cli remove tool <<< 'q'                         # q is a choice, not a failure
    assert_status 0
    assert_exists "$APPS/tool.conf"
    local r=acme/two
    set_releases $r "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 two-2.0.0.AppImage "$(fake_elf 2)")")" \
        "$(mk_release v1.0.0 --date 2026-01-01 "$(mk_asset $r v1.0.0 two-1.0.0.AppImage "$(fake_elf 1)")")"
    run cli add acme/two < /dev/null                   # stops at the version question
    assert_failed
    assert_missing "$APPS/two.conf"
}

test_numbered_answers_are_decimal() {
    load_relup
    ask_number "Choice" 12 <<< "010" 2>/dev/null
    assert_eq "$ANSWER" 10 "010"
    output=$(ask_number "Choice" 12 <<< $'08\n' 2>&1)
    assert_not_contains "value too great"
    ask_number "Choice" 12 <<< $'0000000000000000000000001\n3' 2>/dev/null
    assert_eq "$ANSWER" 3 "an absurdly long number is asked again"
}

# Ctrl-C in the middle of a GitHub request: nothing of the run stays in the temporary folder.
test_interrupt_during_a_request_leaves_nothing_behind() {
    skip_without_python
    std_rpm_app tool 2.0.0; rpm_installed tool 1.0.0
    : > "$MOCK_GH/slow"
    python3 -I - "$RELUP" "$MOCK_GH/slow.started" <<'PY'
import os, signal, subprocess, sys, time
p = subprocess.Popen(["bash", sys.argv[1], "check"], start_new_session=True,
                     stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                     preexec_fn=lambda: signal.signal(signal.SIGINT, signal.SIG_DFL))
for _ in range(100):
    if os.path.exists(sys.argv[2]): break
    time.sleep(0.05)
time.sleep(0.2)
os.killpg(p.pid, signal.SIGINT)           # what Ctrl-C in a terminal does
p.wait(timeout=20)
PY
    local left
    left=$(find "$TMPDIR" "$DL" -mindepth 1 2>/dev/null)
    [[ -z $left ]] || fail "left behind after Ctrl-C:\n$left"
}

# 0.4.1: the add wizard asks neither the kind of file nor the architecture when the choice is clear.
both_kinds_release() {  # an rpm and an AppImage for x86_64, plus arm64 builds of both
    local r=acme/tool
    set_releases $r "$(mk_release v2.0.0 \
        "$(mk_asset $r v2.0.0 tool-2.0.0-1.x86_64.rpm "$(fake_rpm tool 2.0.0)")" \
        "$(mk_asset $r v2.0.0 tool-2.0.0-1.aarch64.rpm "$(fake_rpm tool 2.0.0)")" \
        "$(mk_asset $r v2.0.0 tool-2.0.0-linux-x86_64.AppImage "$(fake_elf 2)")" \
        "$(mk_asset $r v2.0.0 tool-2.0.0-linux-arm64.AppImage "$(fake_elf 2)")")"
}

test_add_takes_the_systems_package_format_without_asking() {
    both_kinds_release
    run cli add acme/tool <<< $'y'
    assert_status 0
    assert_not_contains "two kinds of files"
    assert_not_contains "Which build"
    assert_file_contains "$APPS/tool.conf" "INSTALL='rpm'"
    assert_file_contains "$APPS/tool.conf" 'x86_64\.rpm'
    # a system without dnf: the single file
    rm "$APPS/tool.conf"
    RELUP_NATIVE=binary run cli add acme/tool <<< $'y'
    assert_not_contains "two kinds of files"
    assert_file_contains "$APPS/tool.conf" "INSTALL='binary'"
    assert_file_contains "$APPS/tool.conf" 'linux-x86_64\.AppImage'
}

test_add_install_type_ask_keeps_the_question() {
    both_kinds_release
    echo "INSTALL_TYPE=ask" >> "$CONF_DIR/settings.conf"
    run cli add acme/tool <<< $'2\ny'
    assert_contains "two kinds of files"
    assert_file_contains "$APPS/tool.conf" "INSTALL='binary'"
}

test_add_without_an_rpm_says_it_takes_the_single_file() {
    local r=acme/tool
    # the rpm exists only for arm64, so on x86_64 the AppImage is the one that fits
    set_releases $r "$(mk_release v2.0.0 \
        "$(mk_asset $r v2.0.0 tool-2.0.0-1.aarch64.rpm "$(fake_rpm tool 2.0.0)")" \
        "$(mk_asset $r v2.0.0 tool-2.0.0-linux-x86_64.AppImage "$(fake_elf 2)")")"
    run cli add acme/tool <<< $'y'
    assert_status 0
    assert_not_contains "No .rpm package"            # INSTALL_TYPE=auto: no note
    assert_file_contains "$APPS/tool.conf" "INSTALL='binary'"
    rm "$APPS/tool.conf"
    echo "INSTALL_TYPE=rpm" >> "$CONF_DIR/settings.conf"
    run cli add acme/tool <<< $'y'
    assert_contains "No .rpm package for x86_64 in this release; the single-file program is installed instead."
    assert_file_contains "$APPS/tool.conf" "INSTALL='binary'"
    # INSTALL_TYPE=binary and only an rpm: the rpm, said so
    set_releases $r "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0-1.x86_64.rpm "$(fake_rpm tool 2.0.0)")")"
    echo "INSTALL_TYPE=binary" >> "$CONF_DIR/settings.conf"
    rm "$APPS/tool.conf"
    run cli add acme/tool <<< $'y'
    assert_contains "No single-file program in this release; the .rpm package is installed with dnf instead."
    assert_file_contains "$APPS/tool.conf" "INSTALL='rpm'"
}

test_add_arch_setting_picks_another_build() {
    both_kinds_release
    printf 'ARCH=aarch64\nINSTALL_TYPE=binary\n' >> "$CONF_DIR/settings.conf"
    run cli add acme/tool <<< $'y'
    assert_status 0
    assert_not_contains "Which build"
    assert_file_contains "$APPS/tool.conf" 'linux-arm64\.AppImage'
    # a value that isn't a plain name counts as this machine
    rm "$APPS/tool.conf"
    printf 'ARCH=x86_64|.*\n' >> "$CONF_DIR/settings.conf"
    run cli add acme/tool <<< $'y'
    assert_file_contains "$APPS/tool.conf" 'linux-x86_64\.AppImage'
}

test_add_lists_other_builds_when_none_fits_this_machine() {
    local r=acme/tool
    set_releases $r "$(mk_release v2.0.0 \
        "$(mk_asset $r v2.0.0 tool-2.0.0-linux-arm64.AppImage "$(fake_elf 2)")" \
        "$(mk_asset $r v2.0.0 tool-2.0.0-linux-riscv64.AppImage "$(fake_elf 2)")")"
    run cli add acme/tool <<< $'2\ny'
    assert_status 0
    assert_contains "is built for x86_64 (this machine); showing every file relup could install."
    assert_contains "File number"
    assert_file_contains "$APPS/tool.conf" 'riscv64\.AppImage'
}

# 0.4.1: one question in the summary, "Track this program? [Y/n, c = change]"
test_add_change_command_name() {
    local r=acme/tool
    set_releases $r "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0-x86_64.AppImage "$(fake_elf 2)")")"
    printf 'other\n' > "$SYSBIN/taken"
    # change, command name (one release, one file: no version or file choice); refused names, then
    # "mytool"; install and track
    run cli add acme/tool <<< $'c\n1\ncd\nbad/name\n-x\ntaken\nmytool\ny'
    assert_status 0
    assert_contains "Install and track this program? [Y/n, c = change]"
    assert_contains "   1) Command name: tool"
    assert_not_contains "Version: v2.0.0"            # nothing to choose: one release
    assert_contains "'cd' is a shell command; pick another name."
    assert_contains "Use letters, digits and . _ + - only, starting with a letter or digit."
    assert_contains "'taken' is already a command ($SYSBIN/taken); pick another name."
    assert_contains "Installs to: $BIN/mytool   [not installed]"
    assert_file_contains "$APPS/tool.conf" "BIN_NAME='mytool'"
    assert_eq "$(cat "$BIN/mytool")" "$(fake_elf 2)" "installed as mytool"
    assert_not_contains "Proceed?"
    # Enter keeps the name; 0 goes back without changing anything
    rm "$APPS/tool.conf"
    run cli add acme/tool <<< $'c\n1\n\nc\n0\ny'
    assert_status 0
    assert_file_contains "$APPS/tool.conf" "BIN_NAME='tool'"
}

# 0.4.1 (Inbox note 8): the summary's question covers installing too; no "Proceed?" afterwards.
test_add_installs_without_a_second_question() {
    local r=acme/tool
    set_releases $r "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0-1.x86_64.rpm "$(fake_rpm tool 2.0.0)")")"
    run cli add acme/tool <<< $'y'
    assert_status 0
    assert_contains "Install and track this program? [Y/n, c = change]"
    assert_not_contains "Proceed?"
    assert_eq "$(rpm_version tool)" 2.0.0 "installed version"
    # an older version installed: the question says it will be updated
    rm "$APPS/tool.conf"; rpm_installed tool 1.0.0
    run cli add acme/tool <<< $'y'
    assert_status 0
    assert_contains "Package:     tool   [installed: 1.0.0, since"
    assert_contains "Track this program and update it to 2.0.0? [Y/n, c = change]"
    assert_not_contains "Proceed?"
    assert_eq "$(rpm_version tool)" 2.0.0 "updated version"
    # n still cancels: nothing saved, nothing installed
    rm "$APPS/tool.conf"; rpm_installed tool 1.0.0
    run cli add acme/tool <<< $'n'
    assert_contains "Cancelled."
    assert_missing "$APPS/tool.conf"
    assert_eq "$(rpm_version tool)" 1.0.0 "installed version"
}

test_add_track_only_can_be_switched_back() {
    local r=acme/tool
    set_releases $r "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0-x86_64.AppImage "$(fake_elf 2)")")"
    # change, track only; change, install it as well; install and track
    run cli add acme/tool <<< $'c\n2\nc\n2\ny'
    assert_status 0
    assert_contains "Track this program (without installing it now)? [Y/n, c = change]"
    assert_contains "   2) Install it now as well (now: track only)"
    assert_eq "$(cat "$BIN/tool")" "$(fake_elf 2)" "installed file"
    # track only, saved: nothing downloaded, and check reports it as not installed
    rm "$APPS/tool.conf" "$BIN/tool"; rm -f "$STATE/tool"
    : > "$MOCK_LOG"
    run cli add acme/tool <<< $'c\n2\ny'
    assert_status 0
    assert_file_contains "$APPS/tool.conf" "BIN_NAME='tool'"
    assert_missing "$BIN/tool"
    [[ -z $(download_requests) ]] || fail "something was downloaded:\n$(download_requests)"
    run cli check
    assert_line '^1 +tool +none +2\.0\.0 .*not installed$'
}

# The questions that always ask still come after "Install and track": a download without a
# published checksum, and replacing a copy relup didn't install whose version is unknown.
test_add_install_still_asks_the_strict_questions() {
    local r=acme/tool
    set_releases $r "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0-x86_64.AppImage "$(fake_elf 2)" none)")"
    run cli add acme/tool <<< $'y\nn'
    assert_contains "Install and track this program?"
    assert_contains "Install it anyway? [y/N]"
    assert_exists "$APPS/tool.conf"
    assert_missing "$BIN/tool"
    rm "$APPS/tool.conf"
    run cli -y add acme/tool <<< $'y'                 # -y answers neither
    assert_contains "Install it anyway? [y/N]"
    assert_missing "$BIN/tool"
}

test_add_change_file_to_the_other_kind() {
    both_kinds_release
    # change, file (the rpm has no command name to change), the x86_64 AppImage, track, don't install
    run cli add acme/tool <<< $'c\n1\n3\ny'
    assert_status 0
    assert_contains "   1) File: tool-2.0.0-1.x86_64.rpm"
    assert_contains "   0) Keep tool-2.0.0-1.x86_64.rpm"
    assert_contains "File:        tool-2.0.0-linux-x86_64.AppImage"
    assert_file_contains "$APPS/tool.conf" "INSTALL='binary'"
    assert_file_contains "$APPS/tool.conf" 'linux-x86_64\.AppImage'
}

test_add_nothing_to_change_and_ways_out() {
    local r=acme/tool
    set_releases $r "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0-1.x86_64.rpm "$(fake_rpm tool 2.0.0)")")"
    rpm_installed tool 2.0.0                         # up to date: no "track only" either
    run cli add acme/tool <<< $'c\ny'
    assert_status 0
    assert_contains "There is nothing else to choose for this program."
    assert_contains "Track this program? [Y/n, c = change]"
    assert_exists "$APPS/tool.conf"
    rm "$APPS/tool.conf"
    both_kinds_release
    run cli add acme/tool <<< $'c\nq'                # q at the change menu
    assert_contains "Cancelled."
    assert_missing "$APPS/tool.conf"
    run cli -y add acme/tool < /dev/null             # -y never answers the summary's question
    assert_missing "$APPS/tool.conf"
}
