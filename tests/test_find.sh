# shellcheck shell=bash
# Looking a program up by name in the add wizard: GitHub search plus the account of that name,
# grouped by owner under headings that say whose repositories they are, verified organizations
# first (in green in a terminal). Fixtures stand in for GitHub's users, orgs and search answers.

account() {  # account <login> <User|Organization> [name] [verified true|false] [website]
    api_set "users/$1" "$(jq -nc --arg l "$1" --arg t "$2" --arg n "${3:-}" '{login: $l, type: $t, name: $n}')"
    if [[ $2 == Organization ]]; then
        api_set "orgs/$1" "$(jq -nc --arg l "$1" --arg n "${3:-}" --argjson v "${4:-false}" --arg b "${5:-}" \
            '{login: $l, name: $n, is_verified: $v, blog: $b}')"
    fi
}
account_repos() {  # account_repos <login> <repo-json>...
    local l=$1; shift
    api_set "users/$l/repos?per_page=100&sort=pushed" "$(printf '%s\n' "$@" | jq -sc '.')"
}
repo() {  # repo <owner/name> <stars> [description] [owner-type] [archived]  -> repository JSON
    jq -nc --arg f "$1" --argjson s "$2" --arg d "${3:-}" --arg t "${4:-User}" --argjson a "${5:-false}" \
        '{full_name: $f, name: ($f | split("/")[1]), owner: {login: ($f | split("/")[0]), type: $t},
          stargazers_count: $s, description: $d, archived: $a}'
}
search_results() {  # search_results <words> <repo-json>...
    local q=${1// /+}; shift
    api_set "search/repositories?q=${q}+in:name+archived:false&sort=stars&order=desc&per_page=30" \
        "$(printf '%s\n' "$@" | jq -sc '{items: .}')"
}
tool_release() {
    local r=$1
    set_releases "$r" "$(mk_release v2.0.0 "$(mk_asset "$r" v2.0.0 tool-2.0.0.AppImage "$(fake_elf 2)")")"
}

test_find_groups_repositories_by_owner() {
    account acme Organization "Acme Corp" true "https://acme.example/"
    account_repos acme "$(repo acme/tool 50 'The tool' Organization)" "$(repo acme/old 900 'gone' Organization true)" \
        "$(repo acme/lib 10 'A library' Organization)"
    account bigorg Organization "Big Org" false
    search_results acme "$(repo acme/tool 50 'The tool' Organization)" "$(repo bigorg/acme-thing 100 'Not it' Organization)" \
        "$(repo someone/acme-tool 5 'A copy' User)"
    tool_release acme/tool
    run cli add acme <<< $'1\ny\nn'                       # acme/tool, track, don't install
    assert_status 0
    assert_contains "Acme Corp (acme)  ·  organization  ·  ✓ verified by GitHub  ·  acme.example"
    assert_contains "Big Org (bigorg)  ·  organization"
    assert_contains "someone  ·  user"
    assert_not_contains "Big Org (bigorg)  ·  organization  ·  ✓"
    assert_line '^ +1\) acme/tool +★50 +The tool$'          # most stars first, archived left out
    assert_line '^ +2\) acme/lib +★10 +A library$'
    assert_line '^ +3\) bigorg/acme-thing +★100 '         # numbers run on across the groups
    assert_line '^ +4\) someone/acme-tool +★5 '
    assert_not_contains "acme/old"
    [[ $(grep -c 'acme/tool ' <<< "$output") == 1 ]] || fail "acme/tool listed twice"
    assert_line '^─+$'                                     # a line under each heading and after each group
    assert_file_contains "$APPS/tool.conf" "REPO='acme/tool'"
}

test_find_puts_verified_owners_first() {
    account zen User "Some Person"                         # an account with that name, not the project
    account_repos zen "$(repo zen/dotfiles 3 'My files')"
    account zen-browser Organization "Zen" true "zen-browser.app"
    search_results zen "$(repo zen-browser/desktop 46000 'Welcome to a calmer internet' Organization)" \
        "$(repo zen/dotfiles 3 'My files')"
    run cli add zen <<< 'q'
    local verified_line person_line
    verified_line=$(grep -n 'Zen (zen-browser)' <<< "$output" | cut -d: -f1)
    person_line=$(grep -n 'Some Person (zen)  ·  user' <<< "$output" | cut -d: -f1)
    [[ -n $verified_line && -n $person_line ]] || fail "both groups should be shown"
    ((verified_line < person_line)) || fail "the verified organization should come first"
    assert_line '^ +1\) zen-browser/desktop '
    assert_line '^ +2\) zen/dotfiles '
}

test_find_several_words_is_a_search() {
    search_results "acme tool" "$(repo acme/tool 50 'The tool' User)"
    tool_release acme/tool
    run cli add "acme tool" <<< $'1\ny\nn'
    assert_status 0
    assert_contains "acme  ·  user"
    assert_file_contains "$APPS/tool.conf" "REPO='acme/tool'"
    ! grep -q 'api.github.com/users/' "$MOCK_LOG" || fail "several words were looked up as an account"
}

test_find_unknown_account_is_quiet() {
    search_results nobodyhere "$(repo acme/nobodyhere 7 'x' User)"
    run cli add nobodyhere <<< 'q'
    assert_not_contains "Not found on GitHub"
    assert_contains "acme  ·  user"
}

test_find_nothing_found() {
    search_results nothinghere
    run cli add nothinghere <<< 'q'
    assert_failed
    assert_contains 'Nothing found on GitHub for "nothinghere". Enter the owner/repo or the GitHub address instead.'
}

test_find_accepts_owner_repo_and_strips_control_characters() {
    account acme User "Acme"
    account_repos acme "$(repo acme/tool 1 $'A \e[2Jtool\u009b')"
    search_results acme
    tool_release acme/other
    run cli add acme <<< $'7\nacme/other\ny\nn'          # out of range, then owner/repo typed in
    assert_status 0
    assert_line '^ +1\) acme/tool +★1 +A \[2Jtool$'
    [[ $output != *$'\e'* ]] || fail "an escape character from a repository description reached the terminal"
    assert_contains "Please enter a number from 1 to 1, or owner/repo."
    assert_file_contains "$APPS/tool.conf" "REPO='acme/other'"
}

test_find_verified_heading_is_green_in_a_terminal() {
    skip_without_python
    account acme Organization "Acme Corp" true
    account_repos acme "$(repo acme/tool 50 'The tool' Organization)"
    account other Organization "Other" false
    search_results acme "$(repo other/acme 5 'x' Organization)"
    run_tty bash -c "bash '$RELUP' add acme < /dev/null"   # output to a terminal, no answers
    [[ $output == *$'\e[32m\e[1mAcme Corp (acme)'* ]] || fail "the verified heading should be green"
    [[ $output != *$'\e[32m\e[1mOther (other)'* ]] || fail "an unverified heading should not be green"
}

test_find_unverified_owner_cannot_fake_the_verified_mark() {
    account fakeorg Organization "Acme  ·  organization  ·  ✓ Verified by GitHub" false "acme.example ✅ verified"
    account_repos fakeorg "$(repo fakeorg/tool 50 'The tool' Organization)"
    account someone User "Some One ✔ VERIFIED by GitHub"
    search_results fakeorg "$(repo someone/fakeorg-tool 5 'A copy' User)"
    tool_release fakeorg/tool
    run cli add fakeorg <<< $'1\ny\nn'
    assert_status 0
    assert_not_contains "✓"
    assert_not_contains "✔"
    assert_not_contains "✅"
    assert_not_contains "erified"
    assert_contains "Acme organization by GitHub (fakeorg)  ·  organization  ·  acme.example"
}

test_find_org_without_a_name_keeps_its_website_in_place() {
    account acme Organization "" false "https://acme.example/"
    account_repos acme "$(repo acme/tool 50 'The tool' Organization)"
    search_results acme "$(repo acme/tool 50 'The tool' Organization)"
    tool_release acme/tool
    run cli add acme <<< $'1\ny\nn'
    assert_status 0
    assert_contains "acme  ·  organization  ·  acme.example"
    assert_not_contains "acme.example (acme)"
}

test_find_owner_heading_drops_lookalike_marks_and_nested_words() {
    account fakeorg Organization "veriverifiedfied √ Acme ∙ Tools" false "acme.example"
    account_repos fakeorg "$(repo fakeorg/tool 50 'The tool' Organization)"
    search_results fakeorg "$(repo fakeorg/tool 50 'The tool' Organization)"
    tool_release fakeorg/tool
    run cli add fakeorg <<< $'1\ny\nn'
    assert_status 0
    assert_not_contains "erified"
    assert_not_contains "√"
    assert_not_contains "∙"
    assert_contains "Acme Tools (fakeorg)  ·  organization  ·  acme.example"
}

# GitHub's answers are data: a repository or owner name that isn't a real one is never listed, so it
# can't reach an API path or the config.
test_find_skips_names_that_are_not_real_repositories() {
    search_results toolz "$(repo 'evil/../../x' 900 'Bad' User)" "$(repo 'ok/toolz' 5 'Fine' User)" \
        "$(jq -c '.owner.login = "bad owner" | .full_name = "bad owner/toolz"' <<< "$(repo x/y 800 'Bad owner' User)")"
    tool_release ok/toolz
    run cli add toolz <<< $'q'
    assert_contains " 1) ok/toolz"
    assert_not_contains "evil/"
    assert_not_contains "bad owner"
    assert_not_contains " 2) "
}

test_find_number_with_a_leading_zero_is_decimal() {
    local rows=() n
    for n in $(seq -w 1 12); do rows+=("$(repo "acme/tool$n" $((100 - 10#$n)) "Tool $n" Organization)"); done
    account acme Organization "Acme" false
    account_repos acme "${rows[@]}"
    search_results acme
    tool_release acme/tool10
    run cli add acme <<< $'010\nq'
    assert_contains "Repository: acme/tool10"
    assert_not_contains "value too great"
}
