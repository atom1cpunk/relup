---
name: fresh-review
description: Run relup's one review of a Go phase in a fresh helper agent that has no memory of this conversation. Use for the review CLAUDE.md "Checks" asks for before a phase is merged into go, never /code-review from the working session.
argument-hint: <range> <phase>
---

# Fresh review

Arguments: `$ARGUMENTS`: a git range (`go...install`) and the phase (`4`). Ask for whatever is missing and can't be read from the branch name or `GO-PLAN.md`.

Why a fresh helper: a reviewer forked from the working session shares the author's reasoning. Use a `general-purpose` agent, never `fork`.

## 1. Launch the helper

One `Agent` call, `subagent_type: general-purpose`, in the background, `effort: high` (the user's rule), no `model` override. The prompt, filled in:

> You are reviewing code in the git repository at `<absolute path of the checkout>` (the Go rewrite of relup). Read `CLAUDE.md` and all of `GO-PLAN.md` first, then run `/code-review high <range>`. Change nothing in the repository: no edits, commits, branches, `git stash` or `checkout`; scratch files go in your scratchpad.
>
> The code is phase `<phase>`. Report only bugs that (a) break the rule in `GO-PLAN.md` §1, (b) break a rule in §2, or (c) make a real run fail, lose data or do the wrong thing in normal use. The plan says what relup doesn't protect against and what is left for later: those aren't bugs. Don't propose new safeguards.
>
> Every bug needs a failing test: the file, the line and the exact input, as a Go test in your scratchpad, run with `go test -overlay` and failing there. Drop any bug you can't show failing.
>
> List separately, in one line each, places where the plan and the code disagree.
>
> Your final message is the report and nothing else is passed on. For each bug give: which of (a), (b), (c); file and line; the input; what goes wrong; the test's full code, its path, the command that runs it, and the failure it prints.

## 2. When the report arrives

- Run each bug's test. Drop a bug whose test is missing or doesn't fail, and say so.
- Save the report in the scratchpad. Tell the user every remaining bug in plain words, the serious ones first, with the report's full path.
- Fix the bugs that hold up the merge, each with a test that fails without the fix. No second review.
- If fixing one place keeps producing new bugs there, stop and propose a simpler design to the user.
