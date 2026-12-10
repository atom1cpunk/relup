# shellcheck shell=bash
# Immutable releases: the flag from GitHub's release list, the VERIFY_SIGNATURE policy, noticing a
# project that stops publishing immutable releases, and the record of what was verified.
# No extra tools are involved (relup never runs gh for this).

# An rpm program like std_rpm_app, with the newest release <latest> and an older v0.9.0.
# <latest-mode>/<older-mode>: immutable or plain.
imm_rpm_app() {  # imm_rpm_app <id> <latest> <latest-mode> [older-mode] [policy] [digest-mode]
    local id=$1 ver=$2 r="acme/$1" new=() old=()
    [[ $3 == immutable ]] && new=(--immutable)
    [[ ${4:-plain} == immutable ]] && old=(--immutable)
    set_releases "$r" \
        "$(mk_release "v$ver" "${new[@]}" "$(mk_asset "$r" "v$ver" "$id-$ver-1.x86_64.rpm" "$(fake_rpm "$id" "$ver")" "${6:-auto}")")" \
        "$(mk_release v0.9.0 "${old[@]}" --date 2026-01-01 "$(mk_asset "$r" v0.9.0 "$id-0.9.0-1.x86_64.rpm" "$(fake_rpm "$id" 0.9.0)")")"
    app_conf "$id" NAME="$id" SOURCE=github REPO="$r" TAG_PREFIX=v \
        'ASSET_REGEX=^'"$id"'-[0-9][0-9.]*-1\.x86_64\.rpm$' INSTALL=rpm PKG="$id" VERIFY_CHECKSUM=auto \
        VERIFY_SIGNATURE="${5:-auto}"
}
verified_state() { printf '%s/relup/verified/%s' "$XDG_STATE_HOME" "$1"; }

test_immutable_release_is_reported_and_recorded() {
    imm_rpm_app tool 2.0.0 immutable
    run cli -y update tool
    assert_status 0
    assert_contains "Checksum OK"
    assert_contains "Immutable release: v2.0.0 can't have been changed since it was published, and the file matches GitHub's checksum."
    assert_eq "$(rpm_version tool)" 2.0.0 "installed version"
    assert_file_contains "$(verified_state tool)" "IMMUTABLE='yes'"
    assert_file_contains "$(verified_state tool)" "VERIFIED_BY='immutable'"
    assert_file_contains "$(verified_state tool)" "TAG='v2.0.0'"
    run cli list
    assert_line '^1 +tool .* 2\.0\.0 +[0-9-]+ +immutable$'
}

test_checksum_mismatch_still_blocks_an_immutable_release() {
    imm_rpm_app tool 2.0.0 immutable plain auto "sha256:$(printf '0%.0s' {1..64})"
    run cli -y update tool
    assert_failed
    assert_contains "CHECKSUM MISMATCH"
    assert_not_contains "Immutable release:"
    assert_no_sudo
    assert_missing "$(verified_state tool)"
}

test_plain_release_installs_quietly() {
    imm_rpm_app tool 2.0.0 plain
    run cli -y update tool
    assert_status 0
    assert_not_contains "mmutable"
    assert_file_contains "$(verified_state tool)" "IMMUTABLE='no'"
    assert_file_contains "$(verified_state tool)" "VERIFIED_BY='checksum'"
}

test_required_refuses_a_plain_release() {
    imm_rpm_app tool 2.0.0 plain plain required
    run cli -y update tool
    assert_failed
    assert_contains "v2.0.0 is neither signed by a trusted key nor an immutable release, and VERIFY_SIGNATURE=required — tool-2.0.0-1.x86_64.rpm was not installed."
    assert_no_sudo
}

test_required_accepts_an_immutable_release() {
    imm_rpm_app tool 2.0.0 immutable plain required
    run cli -y update tool
    assert_status 0
    assert_eq "$(rpm_version tool)" 2.0.0 "installed version"
}

test_required_needs_the_checksum_check() {
    imm_rpm_app tool 2.0.0 immutable plain required
    sed -i "s/^VERIFY_CHECKSUM=.*/VERIFY_CHECKSUM='skip'/" "$APPS/tool.conf"
    run cli -y update tool
    assert_failed
    assert_contains "VERIFY_SIGNATURE=required also needs the checksum check"
    assert_no_sudo
}

test_skip_policy_ignores_lost_immutability() {
    imm_rpm_app tool 2.0.0 plain immutable skip
    rpm_installed tool 0.9.0
    run cli -y update tool
    assert_status 0
    assert_not_contains "Earlier releases"
    assert_eq "$(rpm_version tool)" 2.0.0 "installed version"
}

# The project used to publish immutable releases (an older one is) and the newest isn't.
test_lost_immutability_asks_and_y_does_not_answer() {
    imm_rpm_app tool 2.0.0 plain immutable
    rpm_installed tool 0.9.0
    run cli -y update tool
    assert_failed
    assert_contains "Earlier releases of tool were immutable on GitHub (they can't be changed after publishing), but v2.0.0 is not."
    assert_contains "Install it anyway? [y/N]"
    assert_no_sudo
    assert_eq "$(rpm_version tool)" 0.9.0 "installed version"
}

test_lost_immutability_can_be_accepted_once() {
    imm_rpm_app tool 2.0.0 plain immutable
    rpm_installed tool 0.9.0
    run cli update tool <<< $'y\ny'                # proceed, install anyway
    assert_status 0
    assert_contains "Earlier releases of tool were immutable"
    assert_eq "$(rpm_version tool)" 2.0.0 "installed version"
    assert_file_contains "$(verified_state tool)" "IMMUTABLE='no'"
    # A later plain release isn't asked about again: the change was accepted.
    imm_rpm_app tool 2.1.0 plain immutable
    run cli -y update tool
    assert_status 0
    assert_not_contains "Earlier releases"
    assert_eq "$(rpm_version tool)" 2.1.0 "installed version"
}

# The last install was immutable (recorded), even though no older immutable release is on the page.
test_lost_immutability_is_noticed_from_the_last_install() {
    imm_rpm_app tool 2.0.0 immutable
    run cli -y update tool
    assert_status 0
    imm_rpm_app tool 2.1.0 plain plain
    run cli -y update tool
    assert_failed
    assert_contains "Earlier releases of tool were immutable on GitHub (they can't be changed after publishing), but v2.1.0 is not."
    assert_eq "$(rpm_version tool)" 2.0.0 "installed version"
    imm_rpm_app tool 2.1.0 plain plain required
    run cli -y update tool
    assert_contains "VERIFY_SIGNATURE=required — tool-2.1.0-1.x86_64.rpm was not installed."
}

test_dry_run_describes_the_release() {
    imm_rpm_app tool 2.0.0 immutable
    run cli -n update tool
    assert_contains "Release:   immutable on GitHub (its files can't be changed after publishing)"
    imm_rpm_app tool 2.0.0 plain immutable
    run cli -n update tool
    assert_contains "Release:   not immutable, although earlier releases were; you would be asked before installing"
    imm_rpm_app tool 2.0.0 plain
    run cli -n update tool
    assert_contains "Release:   not immutable"
}

test_binary_install_reports_immutable_release() {
    local r=acme/cli
    set_releases $r "$(mk_release v1.2.0 --immutable "$(mk_asset $r v1.2.0 cli-1.2.0-linux-x86_64.AppImage "$(fake_elf 1.2.0)")")"
    app_conf cli NAME=cli SOURCE=github REPO=$r TAG_PREFIX=v 'ASSET_REGEX=^cli-[0-9.]*-linux-x86_64\.AppImage$' \
        INSTALL=binary BIN_NAME=cli
    run cli -y update cli
    assert_status 0
    assert_contains "Immutable release: v1.2.0"
    assert_exists "$BIN/cli"
    assert_file_contains "$(verified_state cli)" "VERIFIED_BY='immutable'"
}

test_bad_signature_policy_is_rejected() {
    imm_rpm_app tool 2.0.0 plain plain bogus
    run cli check
    assert_status 1
    assert_contains "VERIFY_SIGNATURE must be auto, required or skip"
}

test_removing_a_program_forgets_its_verification_record() {
    imm_rpm_app tool 2.0.0 immutable
    run cli -y update tool
    assert_exists "$(verified_state tool)"
    run cli remove tool <<< $'2\ny'                # only stop tracking
    assert_contains "No longer tracking tool."
    assert_missing "$(verified_state tool)"
}

test_wizard_shows_immutable_release_and_writes_policy() {
    local r=acme/tool
    set_releases $r "$(mk_release v2.0.0 --immutable "$(mk_asset $r v2.0.0 tool-2.0.0.rpm "$(fake_rpm tool 2.0.0)")")"
    run cli add acme/tool <<< $'y\nn'              # track, don't install
    assert_status 0
    assert_contains "Release:     immutable on GitHub (its files can't be changed after publishing)"
    assert_file_contains "$APPS/tool.conf" "VERIFY_SIGNATURE='auto'"
}

test_releases_keep_only_a_real_immutable_flag() {
    load_relup
    api_set "repos/acme/x/releases?per_page=100" \
        '[{"tag_name":"v2","immutable":true,"assets":[]},{"tag_name":"v1","immutable":"true","assets":[]},{"tag_name":"v0","assets":[]}]'
    assert_eq "$(github_releases acme/x | jq -c '[.[].immutable]')" '[true,false,false]' "immutable flags"
}

test_relup_never_runs_gh_for_verification() {
    ! grep -nE '(^|[^_a-z])gh (release|attestation)' "$RELUP" || fail "relup runs gh to verify downloads"
}

# F2: an older release picked on purpose is judged on its own flag, not the newest release's.
older_mixed() {  # older_mixed <newest-mode> <older-mode>: acme/tool v2.0.0 and v1.0.0 rpms
    local r=acme/tool new=() old=()
    [[ $1 == immutable ]] && new=(--immutable)
    [[ $2 == immutable ]] && old=(--immutable)
    set_releases $r \
        "$(mk_release v2.0.0 "${new[@]}" "$(mk_asset $r v2.0.0 tool-2.0.0.rpm "$(fake_rpm tool 2.0.0)")")" \
        "$(mk_release v1.0.0 "${old[@]}" --date 2026-01-01 "$(mk_asset $r v1.0.0 tool-1.0.0.rpm "$(fake_rpm tool 1.0.0)")")"
}

test_older_release_is_not_blamed_for_newer_immutable_ones() {
    older_mixed immutable plain
    run cli add acme/tool <<< $'c\n1\n2\n1\ny\ny'  # change, version, previous versions, v1.0.0, track, proceed
    assert_status 0
    assert_not_contains "Earlier releases of"
    assert_not_contains "Immutable release:"
    assert_eq "$(rpm_version tool)" 1.0.0 "installed version"
    assert_file_contains "$(verified_state tool)" "IMMUTABLE='no'"
    assert_file_contains "$(verified_state tool)" "TAG='v1.0.0'"
}

test_older_immutable_release_is_reported() {
    older_mixed plain immutable
    run cli add acme/tool <<< $'c\n1\n2\n1\ny\ny'
    assert_status 0
    assert_contains "Immutable release: v1.0.0 can't have been changed since it was published"
    assert_eq "$(rpm_version tool)" 1.0.0 "installed version"
    assert_file_contains "$(verified_state tool)" "VERIFIED_BY='immutable'"
}
