# Cross-model peer review (Claude reviews Codex)

Read this at the first available subject; the SKILL.md gate holds the subjects,
availability and fallback.

## Run it

A review-runner leaf runs these steps in the coordinator's sandbox, never widened,
or, chosen before launch, run them detached (`nohup sh <run.sh> &`) and read the
`EXIT` line later. A sandbox denial is unavailable (SKILL.md gate), not a retry.

1. Make a protected checkout at the exact head, apart from every writer root
   (worktree grant; removal needs the cleanup grant):
   `git worktree add --detach <review-root> <head>`; apply any uncommitted captured
   patch and record its hash. The reviewer has no Git or shell: write the exact
   diff (`git diff <base>..<head>` plus the captured patch with untracked
   files) to `<review-root>/REVIEW.diff`, then `chmod -R a-w <review-root>`.
   Record `git -C <review-root> status --porcelain` and HEAD before and after the
   review; any change during the review voids it.
2. Write the prompt (below) to a file outside the review root and run:

```
cd <review-root> && timeout 30m claude -p --restricted --strict-mcp-config \
  --tools "Read,Grep,Glob" --permission-mode plan --permission-prompts none \
  --output-format json --no-session-persistence "$(cat <prompt.md>)" \
  < /dev/null > <review.json> 2> <review.log>; echo "EXIT $?" >> <review.log>
```

   `--restricted` and `--strict-mcp-config` leave no code-running tools, WebFetch,
   settings, hooks or MCP servers; `< /dev/null` keeps the CLI off stdin. The
   review is the JSON `result`; `is_error` true is a crash.
3. The runner returns the verdict, counts and every finding line verbatim, with
   the exit and clean-checkout evidence, without triaging.

## Prompt shape

```
Independent peer review, read-only. Do not edit, build or run tests; read and
report, then stop. Prefer simple fixes; no new abstractions.
Subject: <task/ticket id or milestone>, range <base>..<head>, commits: <one line each>
Diff: REVIEW.diff in this checkout
Requirements: <plan task or ticket acceptance, quoted or pointed to>
Coordinator decisions to judge, not relitigate: <list>
Previous review of this lane and its triage: <path>; check fixes landed, do not
re-raise declined or deferred items
Known, do not report: <list>
Evidence: <check logs with EXIT lines>
Output: first line VERDICT: READY | NOT READY (NOT READY if any Critical or Major,
or more than two Medium). Then counts. Then one line per finding:
ID | Critical/Major/Medium/Low | file:line | failure scenario | concrete fix
```

## Triage (coordinator)

| Severity | Disposition |
|---|---|
| Critical, Major | FIX |
| Medium | FIX only if important, cheap now, or a footgun; otherwise DEFER (to where) or ACCEPT (why) |
| Low | record a disposition |

Record the triage as one table (ID, severity, location, finding, disposition and
reason) and the lane's reviewed base, head and patch identity in the progress
authority or a file it references.

- **One bounded correction per review,** batched and folded into the lane's next
  writer brief, or one correction leaf when the lane has no next writer. A defect
  class recurring site after site gets one structural fix, not another point fix.
- The coordinator verifies it: the cited defect, RED with assertion text where
  behavior changed, GREEN exit 0 and check exits. Label it "parent-verified, not
  re-reviewed"; the next peer review's range covers it, with no review of its own.
- A correction changing an interface, invariant or acceptance scope goes to the
  owner.
- DEFER and ACCEPT Mediums carry to the whole-change gate. More than two unresolved
  Mediums block; one or two need explicit owner acceptance.
