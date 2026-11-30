# shellcheck shell=bash
# 0.3.1: "relup check" exit codes, offering to update right after a check, and an expired token.

test_check_exit_codes() {
    std_rpm_app aaa 2.0.0; rpm_installed aaa 2.0.0
    run cli check
    assert_status 0                                       # everything up to date
    std_rpm_app bbb 2.0.0                                 # tracked but not installed: nothing to update
    run cli check
    assert_status 0
    std_rpm_app ccc 2.0.0; rpm_installed ccc 1.0.0
    run cli check
    assert_status 10                                      # an update is available
    app_conf ddd REPO=acme/missing 'ASSET_REGEX=x' PKG=ddd
    run cli check
    assert_status 1                                       # a program could not be checked: errors win
}

test_check_in_a_script_never_offers_to_update() {
    std_rpm_app tool 2.0.0; rpm_installed tool 1.0.0
    run cli -y check <<< 'y'                              # not a terminal; -y must not install either
    assert_status 10
    assert_not_contains "now?"
    assert_no_sudo
    assert_eq "$(rpm_version tool)" 1.0.0 "installed version"
}

test_menu_check_offers_one_update() {
    std_rpm_app tool 2.0.0; rpm_installed tool 1.0.0
    run cli <<< $'1\ny\n\nq'                              # check, yes, Enter after the job, quit
    assert_contains "Update tool to 2.0.0 now? [y/N, b = menu, q = quit]"
    assert_contains "tool is now at 2.0.0"
    assert_eq "$(rpm_version tool)" 2.0.0 "installed version"
}

test_menu_check_offers_all_updates() {
    std_rpm_app aaa 2.0.0; rpm_installed aaa 1.0.0
    std_rpm_app bbb 3.0.0; rpm_installed bbb 2.0.0
    std_rpm_app ccc 1.0.0; rpm_installed ccc 1.0.0
    run cli <<< $'1\ny\n\nq'
    assert_contains "Update all 2 (aaa bbb) now?"
    assert_eq "$(rpm_version aaa)/$(rpm_version bbb)" "2.0.0/3.0.0" "versions"
}

test_menu_check_offer_declined_or_backed_out() {
    std_rpm_app tool 2.0.0; rpm_installed tool 1.0.0
    run cli <<< $'1\nn\n\nq'                              # no: stays on the results, then the pause
    assert_contains "Update tool to 2.0.0 now?"
    assert_contains "Press Enter to return to the main menu"
    run cli -y <<< $'1\nb\nq'                             # b: straight back to the menu; -y doesn't answer it
    assert_contains "Update tool to 2.0.0 now?"
    assert_eq "$(grep -c '— GitHub release updater' <<< "$output")" 2 "menus shown"
    assert_no_sudo
    assert_eq "$(rpm_version tool)" 1.0.0 "installed version"
}

test_menu_check_without_updates_asks_nothing() {
    std_rpm_app tool 2.0.0; rpm_installed tool 2.0.0
    run cli <<< $'1\n\nq'
    assert_not_contains "now?"
    assert_contains "up to date"
}

test_expired_token_is_explained() {
    std_rpm_app tool 2.0.0
    export GITHUB_TOKEN=expired-token
    touch "$MOCK_GH/unauthorized"
    run cli check
    assert_status 1
    assert_contains "GitHub rejected the login token (HTTP 401): it has probably expired or been revoked."
    assert_contains "Renew GITHUB_TOKEN, or run 'gh auth login' if USE_GH_AUTH=yes."
}

test_expired_token_falls_back_to_cache() {
    std_rpm_app tool 2.0.0
    export GITHUB_TOKEN=good-token
    run cli check                                         # fills the cache
    touch "$MOCK_GH/unauthorized"                         # then the token expires
    run cli check
    assert_contains "GitHub rejected the login token"
    assert_contains "Using the last saved data for repos/acme/tool/releases."
    assert_line '^1 +tool +none +2\.0\.0 '
}

# A release tag and rpm often write the same version differently. Those must count as up to date,
# or every run would offer an "update" that dnf can't perform.
test_versions_written_differently_are_up_to_date() {
    std_rpm_app short 1.0.0;  rpm_installed short 1.0          # tag 1.0.0, rpm says 1.0
    set_releases acme/rel "$(mk_release v1.2.3-1 "$(mk_asset acme/rel v1.2.3-1 rel-1.2.3-1.x86_64.rpm "$(fake_rpm rel 1.2.3)")")"
    app_conf rel REPO=acme/rel TAG_PREFIX=v 'ASSET_REGEX=^rel-.*\.x86_64\.rpm$' PKG=rel
    rpm_installed rel 1.2.3                                    # tag v1.2.3-1 carries a packaging release number
    run cli check
    assert_status 0
    assert_line '^1 +rel +1\.2\.3 +1\.2\.3-1 .*up to date$'
    assert_line '^2 +short +1\.0 +1\.0\.0 .*up to date$'
}
