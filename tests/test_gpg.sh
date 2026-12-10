# shellcheck shell=bash
# OpenPGP signatures: finding the signature, trusting a key by its fingerprint (keyserver or a
# URL), pinning it, and refusing anything signed by another key or not signed at all any more.
# Uses the real gpg/gpgv with throwaway keys; the keyserver is served by the fake curl.

# A signed rpm program: acme/<id> v<ver>, its file, and <file>.asc signed by <key> (a test key name).
# <sig>: file (a signature of the file), sums (<file>.sha256 + its signature), clear (a clearsigned
# SHA256SUMS.asc), none, or tampered (a signature of different content).
signed_app() {  # signed_app <id> <ver> <key> [sig] [policy] [pinned-key-name]
    local id=$1 ver=$2 key=$3 mode=${4:-file} r="acme/$1" name content assets=() hash
    name="$id-$ver-1.x86_64.rpm"; content=$(fake_rpm "$id" "$ver")
    hash=$(sha_of "$content")
    assets+=("$(mk_asset "$r" "v$ver" "$name" "$content")")
    case $mode in
        file)     assets+=("$(mk_asset "$r" "v$ver" "$name.asc" "$(sign_text "$key" "$content")")") ;;
        tampered) assets+=("$(mk_asset "$r" "v$ver" "$name.asc" "$(sign_text "$key" "something else")")") ;;
        sums)     assets+=("$(mk_asset "$r" "v$ver" "$name.sha256" "$hash  $name")")
                  assets+=("$(mk_asset "$r" "v$ver" "$name.sha256.asc" "$(sign_text "$key" "$hash  $name")")") ;;
        badsums)  local wrong; wrong=$(sha_of "other")
                  assets+=("$(mk_asset "$r" "v$ver" "$name.sha256" "$wrong  $name")")
                  assets+=("$(mk_asset "$r" "v$ver" "$name.sha256.asc" "$(sign_text "$key" "$wrong  $name")")") ;;
        clear)    assets+=("$(mk_asset "$r" "v$ver" "SHA256SUMS.asc" \
                      "$(sign_text "$key" "$(sha_of x)  other-file"$'\n'"$hash  $name" --clear)")") ;;
        none)     ;;
    esac
    set_releases "$r" "$(mk_release "v$ver" "${assets[@]}")"
    app_conf "$id" NAME="$id" SOURCE=github REPO="$r" TAG_PREFIX=v \
        'ASSET_REGEX=^'"$id"'-[0-9][0-9.]*-1\.x86_64\.rpm$' INSTALL=rpm PKG="$id" VERIFY_SIGNATURE="${5:-auto}"
    if [[ -n ${6:-} ]]; then test_key "$6"; printf "SIGNING_KEY='%s'\n" "$KEY_FPR" >> "$APPS/$id.conf"; fi
}
no_gpg_leftovers() {  # relup's temporary gpg folders must be gone after it exits
    local left
    left=$(find "$TMPDIR" -maxdepth 1 -name 'relup-*' 2>/dev/null)
    [[ -z $left ]] || fail "temporary folders left behind:\n$left"
}
verified_state() { printf '%s/relup/verified/%s' "$XDG_STATE_HOME" "$1"; }
keys_dir() { printf '%s/relup/keys' "$XDG_DATA_HOME"; }
spaced() {  # the fingerprint as relup shows it
    local f=$1
    printf '%s %s %s %s %s  %s %s %s %s %s' "${f:0:4}" "${f:4:4}" "${f:8:4}" "${f:12:4}" "${f:16:4}" \
        "${f:20:4}" "${f:24:4}" "${f:28:4}" "${f:32:4}" "${f:36:4}"
}

test_first_install_shows_the_key_and_pins_it() {
    skip_without_gpg
    publish_key acme; signed_app tool 2.0.0 acme
    run cli update tool <<< $'y\ny'                    # proceed, trust the key
    assert_status 0
    assert_contains "tool's releases are signed with this OpenPGP key:"
    assert_contains "acme Release <release@acme.example>"
    assert_contains "$(spaced "$KEY_FPR")"
    assert_contains "Compare this fingerprint with the one on the project's own website"
    assert_contains "Trust this key for tool? [y/N]"
    assert_contains "Signature OK (OpenPGP key $(spaced "$KEY_FPR"))"
    assert_eq "$(rpm_version tool)" 2.0.0 "installed version"
    assert_file_contains "$APPS/tool.conf" "SIGNING_KEY='$KEY_FPR'"
    assert_exists "$(keys_dir)/$KEY_FPR.gpg"
    assert_file_contains "$(verified_state tool)" "VERIFIED_BY='signature'"
    assert_missing "$HOME/.gnupg"                      # your own gpg folder is never used
    no_gpg_leftovers
    run cli list
    assert_line '^1 +tool .* 2\.0\.0 +[0-9-]+ +signature$'
}

test_pinned_key_needs_no_question() {
    skip_without_gpg
    publish_key acme; signed_app tool 2.0.0 acme file auto acme
    run cli -y update tool
    assert_status 0
    assert_not_contains "Trust this key"
    assert_contains "Signature OK"
    assert_exists "$(keys_dir)/$KEY_FPR.gpg"           # fetched again by its fingerprint (new computer)
}

test_bad_signature_blocks_install() {
    skip_without_gpg
    publish_key acme; signed_app tool 2.0.0 acme tampered auto acme
    run cli -y update tool
    assert_failed
    assert_contains "SIGNATURE CHECK FAILED for tool-2.0.0-1.x86_64.rpm — the file was not installed."
    assert_no_sudo
}

test_signature_by_another_key_blocks_install() {
    skip_without_gpg
    publish_key acme; publish_key mallory
    signed_app tool 2.0.0 mallory file auto acme      # signed by mallory, acme is trusted
    run cli -y update tool
    assert_failed
    assert_contains "SIGNED WITH A DIFFERENT KEY: tool-2.0.0-1.x86_64.rpm is not signed by the key you trust for tool"
    assert_contains "remove SIGNING_KEY from the config (relup edit tool)"
    assert_no_sudo
    no_gpg_leftovers
}

test_release_without_signature_after_pinning_asks() {
    skip_without_gpg
    publish_key acme; signed_app tool 2.0.0 acme none auto acme
    run cli -y update tool
    assert_failed
    assert_contains "tool's releases have been signed with the key $(spaced "$KEY_FPR"), but v2.0.0 has no signature."
    assert_contains "Install it anyway? [y/N]"
    assert_no_sudo
    signed_app tool 2.0.0 acme none required acme
    run cli -y update tool
    assert_contains "VERIFY_SIGNATURE=required — tool-2.0.0-1.x86_64.rpm was not installed."
}

test_declining_the_key_installs_with_checksum_only() {
    skip_without_gpg
    publish_key acme; signed_app tool 2.0.0 acme
    run cli -y update tool                            # no input: the trust question is answered "no"
    assert_status 0
    assert_contains "Trust this key for tool? [y/N]"
    assert_contains "The signature was not checked. relup will ask again next time; to stop that, set VERIFY_SIGNATURE='skip'"
    assert_file_lacks "$APPS/tool.conf" "SIGNING_KEY"
    assert_eq "$(rpm_version tool)" 2.0.0 "installed version"
    signed_app tool 2.0.0 acme file required
    rpm_installed tool 1.0.0
    run cli -y update tool
    assert_failed
    assert_contains "v2.0.0 is neither signed by a trusted key nor an immutable release, and VERIFY_SIGNATURE=required"
}

test_key_from_a_url_when_not_on_keyservers() {
    skip_without_gpg
    signed_app tool 2.0.0 acme                         # acme's key isn't on the keyserver
    mkdir -p "$MOCK_GH/web/example.org"
    public_key acme > "$MOCK_GH/web/example.org/acme.asc"
    run cli update tool <<< $'y\nhttps://example.org/acme.asc\ny'
    assert_status 0
    assert_contains "isn't on the public keyservers"
    assert_contains "Signature OK"
    assert_file_contains "$APPS/tool.conf" "SIGNING_KEY='$KEY_FPR'"
}

test_key_url_must_match_the_signature() {
    skip_without_gpg
    signed_app tool 2.0.0 acme
    mkdir -p "$MOCK_GH/web/example.org"
    public_key mallory > "$MOCK_GH/web/example.org/other.asc"
    run cli update tool <<< $'y\nhttps://example.org/other.asc'
    assert_contains "That address didn't give a key matching the signature"
    assert_file_lacks "$APPS/tool.conf" "SIGNING_KEY"
    assert_eq "$(rpm_version tool)" 2.0.0 "installed version (checksum only, the key wasn't trusted)"
    signed_app tool2 2.0.0 acme
    run cli update tool2 <<< $'y\nhttp://example.org/other.asc'
    assert_contains "Only https:// addresses are accepted."
}

test_signed_checksum_file() {
    skip_without_gpg
    publish_key acme; signed_app tool 2.0.0 acme sums auto acme
    run cli -y update tool
    assert_status 0
    assert_contains "Signature OK (OpenPGP key $(spaced "$KEY_FPR"), on the checksum file)"
}

test_signed_checksum_file_must_match_the_download() {
    skip_without_gpg
    publish_key acme; signed_app tool 2.0.0 acme badsums auto acme
    run cli -y update tool
    assert_failed
    assert_contains "doesn't match the signed checksum — not installed."
    assert_no_sudo
}

test_clearsigned_checksum_list() {
    skip_without_gpg
    publish_key acme; signed_app tool 2.0.0 acme clear auto acme
    run cli -y update tool
    assert_status 0
    assert_contains "Signature OK (OpenPGP key $(spaced "$KEY_FPR"), on the checksum file)"
}

test_dry_run_describes_the_signature() {
    skip_without_gpg
    publish_key acme; signed_app tool 2.0.0 acme
    run cli -n update tool
    assert_contains "Signature: OpenPGP; you'll be shown the key and asked to trust it"
    signed_app tool 2.0.0 acme sums auto acme
    run cli -n update tool
    assert_contains "Signature: OpenPGP (on the checksum file), must be signed by key $(spaced "$KEY_FPR")"
    signed_app tool 2.0.0 acme none
    run cli -n update tool
    assert_contains "Signature: none published"
    [[ ! -d $(keys_dir) ]] || fail "a dry run fetched keys"
}

test_wizard_asks_to_trust_the_key() {
    skip_without_gpg
    publish_key acme
    local r=acme/tool content
    content=$(fake_rpm tool 2.0.0)
    set_releases $r "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0.rpm "$content")" \
        "$(mk_asset $r v2.0.0 tool-2.0.0.rpm.asc "$(sign_text acme "$content")")")"
    run cli add acme/tool <<< $'y\ny\nn'                 # track, trust the key, don't install
    assert_status 0
    assert_contains "Signature:   OpenPGP; you'll be shown the key and asked to trust it"
    assert_contains "$(spaced "$KEY_FPR")"
    assert_file_contains "$APPS/tool.conf" "SIGNING_KEY='$KEY_FPR'"
    no_gpg_leftovers
}

test_bad_signing_key_in_config_is_rejected() {
    app_conf tool NAME=tool SOURCE=github REPO=acme/tool 'ASSET_REGEX=^tool$' INSTALL=rpm PKG=tool SIGNING_KEY=1234
    run cli check
    assert_status 1
    assert_contains "SIGNING_KEY must be a key fingerprint (40 hexadecimal digits)"
}

test_find_signature_prefers_the_file_signature() {
    load_relup
    LATEST_NAME=t.rpm
    LATEST_JSON='{"assets":[
        {"name":"SHA256SUMS.asc","url":"u/clear","size":10},
        {"name":"t.rpm.sha256","url":"u/side","size":10},{"name":"t.rpm.sha256.asc","url":"u/sidesig","size":10},
        {"name":"t.rpm","url":"u/file","size":10},{"name":"t.rpm.sig","url":"u/filesig","size":10},
        {"name":"t.rpm.zsync.sig","url":"u/zsync","size":10}]}'
    assert_eq "$(find_signature)" $'file\tu/filesig\t\nsums\tu/sidesig\tu/side\nclear\tu/clear\t' "every candidate, best first"
    LATEST_JSON=$(jq -c '.assets |= map(select(.name != "t.rpm.sig"))' <<< "$LATEST_JSON")
    assert_eq "$(find_signature | head -n1)" $'sums\tu/sidesig\tu/side' "signed sidecar checksum"
    LATEST_JSON=$(jq -c '.assets |= map(select(.name | startswith("t.rpm.sha256") | not))' <<< "$LATEST_JSON")
    assert_eq "$(find_signature)" $'clear\tu/clear\t' "clearsigned list"
    LATEST_JSON=$(jq -c '.assets |= map(select(.name != "SHA256SUMS.asc"))' <<< "$LATEST_JSON")
    assert_eq "$(find_signature)" "" "nothing usable"
}

# F2: an older release picked on purpose is checked against its own signature file.
older_signed() {  # older_signed <older-sig: file|tampered>: v2.0.0 and v1.0.0, both with <file>.asc by acme
    local r=acme/tool c2 c1 s1
    c2=$(fake_rpm tool 2.0.0); c1=$(fake_rpm tool 1.0.0)
    s1=$c1; [[ $1 == tampered ]] && s1="something else"
    set_releases $r \
        "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0.rpm "$c2")" \
            "$(mk_asset $r v2.0.0 tool-2.0.0.rpm.asc "$(sign_text acme "$c2")")")" \
        "$(mk_release v1.0.0 --date 2026-01-01 "$(mk_asset $r v1.0.0 tool-1.0.0.rpm "$c1")" \
            "$(mk_asset $r v1.0.0 tool-1.0.0.rpm.asc "$(sign_text acme "$s1")")")"
}

test_older_release_signature_is_checked() {
    skip_without_gpg
    publish_key acme; older_signed file
    run cli add acme/tool <<< $'c\n1\n2\n1\ny\ny\ny'     # change, version, previous versions, v1.0.0, track, trust the key, proceed
    assert_status 0
    assert_contains "Signature OK (OpenPGP key $(spaced "$KEY_FPR"))"
    assert_eq "$(rpm_version tool)" 1.0.0 "installed version"
    grep -q 'v1.0.0/tool-1.0.0.rpm.asc' "$MOCK_LOG" || fail "the older release's signature wasn't fetched"
    no_gpg_leftovers
}

test_older_release_with_a_bad_signature_is_blocked() {
    skip_without_gpg
    publish_key acme; older_signed tampered
    run cli add acme/tool <<< $'c\n1\n2\n1\ny\ny\ny'
    assert_contains "SIGNATURE CHECK FAILED for tool-1.0.0.rpm — the file was not installed."
    assert_eq "$(rpm_version tool)" none "installed version"
    assert_no_sudo
    no_gpg_leftovers
}

# Keys made in the past with gpg's --faked-system-time, so their expiry dates are long gone.
#   oldsub: a key that never expires, with a spare signing subkey that expired in 2020
#   gone:   a key that itself expired in 2020 (its signature was made while it was still valid)
past_key() {  # past_key <oldsub|gone>: sets KEY_HOME and KEY_FPR like test_key
    KEY_HOME="$TEST_TMP_ROOT/keys/$1"
    if [[ ! -d $KEY_HOME ]]; then
        mkdir -p "$KEY_HOME"; chmod 700 "$KEY_HOME"
        local expiry=never
        [[ $1 == gone ]] && expiry=2d
        _tgpg --faked-system-time 20200101T000000 --quick-gen-key "$1 Release <release@$1.example>" ed25519 sign "$expiry" 2>/dev/null
        test_key "$1"
        if [[ $1 == oldsub ]]; then
            _tgpg --faked-system-time 20200101T000000 --quick-add-key "$KEY_FPR" ed25519 sign 2d 2>/dev/null
        fi
    fi
    test_key "$1"
}

test_expired_spare_subkey_does_not_block_a_good_signature() {
    skip_without_gpg
    past_key oldsub; publish_key oldsub
    local r=acme/tool content
    content=$(fake_rpm tool 2.0.0)
    _tgpg --armor --detach-sign -u "$KEY_FPR!" -o "$T/sig" <(printf '%s' "$content") 2>/dev/null
    set_releases $r "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0-1.x86_64.rpm "$content")" \
        "$(mk_asset $r v2.0.0 tool-2.0.0-1.x86_64.rpm.asc "$(cat "$T/sig")")")"
    app_conf tool NAME=tool SOURCE=github REPO=$r TAG_PREFIX=v 'ASSET_REGEX=^tool-[0-9][0-9.]*-1\.x86_64\.rpm$' \
        INSTALL=rpm PKG=tool SIGNING_KEY="$KEY_FPR"
    run cli -y update tool
    assert_status 0
    assert_contains "Signature OK (OpenPGP key $(spaced "$KEY_FPR"))"
    assert_eq "$(rpm_version tool)" 2.0.0 "installed version"
}

test_expired_signing_key_blocks_install() {
    skip_without_gpg
    past_key gone; publish_key gone
    local r=acme/tool content
    content=$(fake_rpm tool 2.0.0)
    _tgpg --faked-system-time 20200101T120000 --armor --detach-sign -o "$T/sig" <(printf '%s' "$content") 2>/dev/null
    set_releases $r "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0-1.x86_64.rpm "$content")" \
        "$(mk_asset $r v2.0.0 tool-2.0.0-1.x86_64.rpm.asc "$(cat "$T/sig")")")"
    app_conf tool NAME=tool SOURCE=github REPO=$r TAG_PREFIX=v 'ASSET_REGEX=^tool-[0-9][0-9.]*-1\.x86_64\.rpm$' \
        INSTALL=rpm PKG=tool SIGNING_KEY="$KEY_FPR"
    run cli -y update tool
    assert_failed
    assert_contains "The key you trust for tool has expired or was revoked"
    assert_no_sudo
}

# A project changing keys signs with both; relup has only the pinned one.
test_signature_by_two_keys_one_of_them_pinned() {
    skip_without_gpg
    publish_key acme
    local r=acme/tool content
    content=$(fake_rpm tool 2.0.0)
    { sign_text acme "$content" | gpg --dearmor; sign_text mallory "$content" | gpg --dearmor; } > "$T/both.sig"
    set_releases $r "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0-1.x86_64.rpm "$content")" \
        "$(mk_asset $r v2.0.0 tool-2.0.0-1.x86_64.rpm.sig "@$T/both.sig")")"
    test_key acme
    app_conf tool NAME=tool SOURCE=github REPO=$r TAG_PREFIX=v 'ASSET_REGEX=^tool-[0-9][0-9.]*-1\.x86_64\.rpm$' \
        INSTALL=rpm PKG=tool SIGNING_KEY="$KEY_FPR"
    run cli -y update tool
    assert_status 0
    assert_contains "Signature OK (OpenPGP key $(spaced "$KEY_FPR"))"
    assert_eq "$(rpm_version tool)" 2.0.0 "installed version"
    # and the other way round: signed by mallory only (twice) is still refused
    { sign_text mallory "$content" | gpg --dearmor; sign_text mallory "$content" | gpg --dearmor; } > "$T/both.sig"
    set_releases $r "$(mk_release v2.1.0 "$(mk_asset $r v2.1.0 tool-2.1.0-1.x86_64.rpm "$(fake_rpm tool 2.1.0)")" \
        "$(mk_asset $r v2.1.0 tool-2.1.0-1.x86_64.rpm.sig "@$T/both.sig")")"
    run cli -y update tool
    assert_failed
    assert_contains "SIGNED WITH A DIFFERENT KEY"
}

# A way out of the key questions never installs the unchecked file, and leaves nothing behind.
no_key_leftovers() {
    no_gpg_leftovers
    local left
    left=$(find "$(keys_dir)" -mindepth 1 2>/dev/null)
    [[ -z $left ]] || fail "files left in the keys folder:\n$left"
}

test_menu_back_at_trust_this_key_installs_nothing() {
    skip_without_gpg
    publish_key acme; signed_app tool 2.0.0 acme
    run cli <<< $'2\n1\ny\nb\nq'                       # update tool, proceed, back at "Trust this key?"
    assert_status 0
    assert_contains "Trust this key for tool? [y/N, b = menu, q = quit]"
    assert_eq "$(rpm_version tool)" none "installed version"
    assert_not_contains "The signature was not checked"
    assert_not_contains "Press Enter"
    assert_file_lacks "$APPS/tool.conf" "SIGNING_KEY"
    assert_no_sudo
    no_key_leftovers
}

test_menu_quit_at_trust_this_key_leaves_nothing_behind() {
    skip_without_gpg
    publish_key acme; signed_app tool 2.0.0 acme
    run cli <<< $'2\n1\ny\nq'
    assert_status 0
    assert_eq "$(rpm_version tool)" none "installed version"
    no_key_leftovers
}

test_cancel_at_key_url_installs_nothing() {
    skip_without_gpg
    signed_app tool 2.0.0 acme                         # acme's key isn't on the keyserver
    run cli update tool <<< $'y\nq'
    assert_failed
    assert_contains "Key URL (q to cancel): "
    assert_contains "Cancelled — tool-2.0.0-1.x86_64.rpm was not installed."
    assert_eq "$(rpm_version tool)" none "installed version"
    assert_no_sudo
    no_key_leftovers
    run cli <<< $'2\n1\ny\nb\nq'                       # in the menu: b at "Key URL"
    assert_contains "Key URL (b = menu, q = quit): "
    assert_eq "$(rpm_version tool)" none "installed version"
    assert_not_contains "Press Enter"
    no_key_leftovers
}

test_wizard_back_at_trust_this_key_saves_nothing() {
    skip_without_gpg
    publish_key acme
    local r=acme/tool content
    content=$(fake_rpm tool 2.0.0)
    set_releases $r "$(mk_release v2.0.0 "$(mk_asset $r v2.0.0 tool-2.0.0.rpm "$content")" \
        "$(mk_asset $r v2.0.0 tool-2.0.0.rpm.asc "$(sign_text acme "$content")")")"
    run cli <<< $'y\nacme/tool\ny\nb\nq'               # first program: add, track, back at "Trust this key?"
    assert_status 0
    assert_missing "$APPS/tool.conf"
    assert_not_contains "Press Enter"
    no_key_leftovers
    run cli <<< $'y\nacme/tool\ny\nq'                  # quit there
    assert_status 0
    assert_missing "$APPS/tool.conf"
    no_key_leftovers
}

test_find_signature_skips_other_files_and_sigstore() {
    load_relup
    LATEST_NAME=app-x86_64.AppImage
    # another file's signed sidecar (with and without the sidecar itself), and cosign's checksums.txt.sig
    LATEST_JSON='{"assets":[
        {"name":"app-x86_64.AppImage","url":"u/file","size":10},
        {"name":"app-aarch64.AppImage","url":"u/arm","size":10},
        {"name":"app-aarch64.AppImage.sha256","url":"u/armsum","size":10},
        {"name":"app-aarch64.AppImage.sha256.asc","url":"u/armsumsig","size":10},
        {"name":"app-aarch64.AppImage.sha512.asc","url":"u/armclear","size":10},
        {"name":"checksums.txt","url":"u/sums","size":10},
        {"name":"checksums.txt.sig","url":"u/cosign","size":10},
        {"name":"checksums.txt.pem","url":"u/cert","size":10}]}'
    assert_eq "$(find_signature)" "" "nothing that is about this file"
    # its own sidecar comes before the general list
    LATEST_JSON=$(jq -c '.assets += [{"name":"app-x86_64.AppImage.sha256","url":"u/own","size":10},
        {"name":"app-x86_64.AppImage.sha256.asc","url":"u/ownsig","size":10},
        {"name":"SHA256SUMS","url":"u/list","size":10},{"name":"SHA256SUMS.asc","url":"u/listsig","size":10}]' <<< "$LATEST_JSON")
    assert_eq "$(find_signature)" $'sums\tu/ownsig\tu/own\nsums\tu/listsig\tu/list' "own sidecar first"
}

# Tauri apps sign with minisign (<file>.sig): not OpenPGP, so nothing to check and nothing to warn about.
minisign_app() {  # minisign_app [extra asset json...]
    local r=acme/tool content
    content=$(fake_rpm tool 2.0.0)
    set_releases $r "$(mk_release v2.0.0 --immutable "$(mk_asset $r v2.0.0 tool-2.0.0-1.x86_64.rpm "$content")" \
        "$(mk_asset $r v2.0.0 tool-2.0.0-1.x86_64.rpm.sig "dW50cnVzdGVkIGNvbW1lbnQ6IHNpZ25hdHVyZSBmcm9tIHRhdXJpIHNlY3JldCBrZXkK")" "$@")"
    app_conf tool NAME=tool SOURCE=github REPO=$r TAG_PREFIX=v 'ASSET_REGEX=^tool-[0-9][0-9.]*-1\.x86_64\.rpm$' INSTALL=rpm PKG=tool
}

test_minisign_signature_is_ignored_quietly() {
    skip_without_gpg
    minisign_app
    run cli -y update tool
    assert_status 0
    assert_not_contains "can't be read"
    assert_not_contains "Trust this key"
    assert_not_contains "Signature OK"
    assert_eq "$(rpm_version tool)" 2.0.0 "installed version"
    # VERIFY_SIGNATURE=required: no OpenPGP signature, but the release is immutable, so it is installed
    rpm_installed tool 1.0.0
    printf "VERIFY_SIGNATURE='required'\n" >> "$APPS/tool.conf"
    run cli -y update tool
    assert_status 0
    assert_contains "Immutable release"
    assert_eq "$(rpm_version tool)" 2.0.0 "installed version"
    rpm_installed tool 1.0.0
    run cli -n update tool
    assert_contains "Signature: a .sig file (checked if it is OpenPGP)"
}

test_minisign_file_signature_falls_through_to_a_signed_list() {
    skip_without_gpg
    publish_key acme
    local content hash
    content=$(fake_rpm tool 2.0.0); hash=$(sha_of "$content")
    minisign_app "$(mk_asset acme/tool v2.0.0 SHA256SUMS.asc "$(sign_text acme "$hash  tool-2.0.0-1.x86_64.rpm" --clear)")"
    printf "SIGNING_KEY='%s'\n" "$KEY_FPR" >> "$APPS/tool.conf"
    run cli -y update tool
    assert_status 0
    assert_contains "Signature OK (OpenPGP key $(spaced "$KEY_FPR"), on the checksum file)"
    no_gpg_leftovers
}

test_wizard_ignores_a_minisign_signature() {
    skip_without_gpg
    minisign_app
    rm -f "$APPS/tool.conf"
    run cli add acme/tool <<< $'y\nn'             # track, don't install
    assert_status 0
    assert_not_contains "Trust this key"
    assert_not_contains "No key trusted"
    assert_not_contains "can't be read"
    assert_exists "$APPS/tool.conf"
    no_gpg_leftovers
}

# VERIFY_SIGNATURE=required: until a key is trusted, an immutable release is enough (README, config comment)
test_required_accepts_an_immutable_release_when_no_key_is_trusted() {
    skip_without_gpg
    publish_key acme; signed_app tool 2.0.0 acme file required
    api_set "repos/acme/tool/releases?per_page=100" \
        "$(jq -c '.[0].immutable = true' "$MOCK_GH/api/repos_acme_tool_releases_per_page_100.json")"
    run cli -y update tool                            # no input: the key is not trusted
    assert_status 0
    assert_contains "The signature was not checked"
    assert_contains "Immutable release"
    assert_eq "$(rpm_version tool)" 2.0.0 "installed version"
}

test_required_without_gpg() {
    load_relup
    # shellcheck disable=SC2329  # replaces relup's own have_gpg, called by verify_gpg
    have_gpg() { return 1; }
    NAME=tool LATEST_NAME=t.rpm LATEST_TAG=v2 VERIFY_SIGNATURE=required SIGNING_KEY=""
    LATEST_JSON='{"assets":[{"name":"t.rpm","url":"u/f","size":9},{"name":"t.rpm.asc","url":"u/s","size":9}]}'
    local rc=0
    verify_gpg x 2>/dev/null || rc=$?
    assert_eq "$rc" 4 "no key trusted: the immutable check decides"
    SIGNING_KEY=0123456789ABCDEF0123456789ABCDEF01234567; rc=0
    verify_gpg x 2>/dev/null || rc=$?
    assert_eq "$rc" 1 "a trusted key that can't be checked blocks"
}

test_required_with_a_trusted_key_refuses_an_unsigned_immutable_release() {
    skip_without_gpg
    publish_key acme; signed_app tool 2.0.0 acme none required acme
    api_set "repos/acme/tool/releases?per_page=100" \
        "$(jq -c '.[0].immutable = true' "$MOCK_GH/api/repos_acme_tool_releases_per_page_100.json")"
    run cli -y update tool
    assert_failed
    assert_contains "VERIFY_SIGNATURE=required — tool-2.0.0-1.x86_64.rpm was not installed."
    assert_no_sudo
}

# "Install it anyway?" for a release that is no longer signed doesn't skip the immutability check
test_unsigned_release_still_gets_the_immutability_question() {
    skip_without_gpg
    publish_key acme; signed_app tool 2.0.0 acme none auto acme
    mkdir -p "$XDG_STATE_HOME/relup/verified"
    printf "IMMUTABLE='yes'\nVERIFIED_BY='signature'\nTAG='v1.0.0'\n" > "$XDG_STATE_HOME/relup/verified/tool"
    run cli update tool <<< $'y\ny\nn'                # proceed, install unsigned anyway, then no
    assert_failed
    assert_contains "has no signature."
    assert_contains "Earlier releases of tool were immutable on GitHub"
    assert_eq "$(rpm_version tool)" none "installed version"
    assert_no_sudo
}
