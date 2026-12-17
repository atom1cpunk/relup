---
name: fresh-review
description: Run relup's xhigh code review of a Go stage in a fresh helper agent that has no memory of this conversation, then record the result. Use for every review CLAUDE.md "Checks" asks for (a stage before merging, a round of fixes, a redo of an old stage, a whole phase), never /code-review from the working session.
argument-hint: <range> [stage] [fixes]
---

# Fresh review

Arguments: `$ARGUMENTS`: a git range (`go...s3.5a-policy`, `7912767...e575f7b`), the stage (`S3.5a`; or `phase 3` for a whole-phase review), and `fixes` when this round reviews only the previous round's fixes. Ask for whatever is missing and can't be read from the branch name or `GO-PLAN.md`.

Why a fresh helper: a reviewer forked from the working session shares the author's reasoning and assumptions. The helper must start cold: a `general-purpose` agent, never `fork`.

## 1. Gather, in this session

- The stage's `GO-PLAN.md` sections: its entry in §9 ("Stages of phases 1–6") and every §1 rule it cites (`6b.6`, `15.9`, …), as section numbers the helper reads itself; don't paste them.
- For a round after the first: the earlier rounds' rows in §9 "Reviews", and the commit messages of their fixes.
- For `fixes`: what each fix was meant to solve, one line per finding, and each rejected finding with the reason it was rejected.
- For an old stage being redone: the stage's original range, including the earlier review's fixes.

## 2. Launch the helper

One `Agent` call, `subagent_type: general-purpose`, in the background, no `model` or `effort` override. The prompt, filled in:

> You are reviewing code in the git repository at `<absolute path of the checkout>` (the Go rewrite of relup, on branch `go`). Read `CLAUDE.md` first, then run `/code-review xhigh <range>`. Change nothing: no edits, no commits, no branches, no `git stash` or `checkout`; put any scratch files in your scratchpad, never in the repository.
>
> The code is stage `<stage>`. Check it against `GO-PLAN.md`: `<the §9 entry and the §1 rule numbers>`. Report where the code breaks a rule there, and where the plan leaves a gap the code falls into.
>
> `<For a redo:>` An earlier review of this range found and fixed: `<the list>`. Say for each of your findings whether it still applies on `go` today, and whether it's one of those again.
>
> `<For fixes only:>` This round reviews only the fixes in `<range>`. Each was meant to solve: `<finding → fix>`. These findings were rejected: `<finding: reason>`. Check that each fix solves its problem everywhere, that it breaks nothing else, and that the rejections hold.
>
> `<For a whole phase:>` Review how the stages fit together, not bugs inside one stage: gaps, a path that skips a check, stages that disagree. The stages and their plan sections: `<list>`.
>
> Severity: **important** means a bad file could be installed or a check skipped, or a real run fails, loses data or breaks the system, with ordinary input or input an attacker could control; anything else is smaller. **Every finding needs a failing test**: the file, the line, and the exact input that makes it fail, as a Go test in your scratchpad, run against the repository with `go test -overlay` and failing there. A finding you can't show failing is an opinion, not a bug: drop it, and don't report it.
>
> Your final message is the report and nothing else is passed on, so put every finding in it in full: file and line, the exact input, what goes wrong and the concrete scenario, severity, and the failing test: its full code, its path in your scratchpad, the command that runs it, and the failure it prints. Leave none out and don't summarise.

## 3. When the report arrives

- Run each finding's test with the command given, and drop any finding whose test is missing or doesn't fail; tell the user which were dropped and why. CLAUDE.md "Checks": a finding without a failing test is an opinion.
- Pass the user every remaining finding in full, grouped important first. Don't shorten it: the helper's report reaches only this session.
- Save the report in the scratchpad, and give the user its full path.
- Add the row to `GO-PLAN.md` §9 "Reviews" (stage, round, reviewer `fresh`, findings, important, and the fix commit once there is one); update "Still to run".
- Then follow CLAUDE.md "Checks" for the rounds: important findings in one commit, looked for elsewhere first, design changes decided with the user; smaller ones in a commit of their own; each fix with a test that fails without it.
