# Cross-model peer review (Claude reviews a Codex coordinator)

When available, Claude peer-reviews each writer milestone and task end: one named,
read-only pass per subject, not a fallback engine, never replacing the whole-change review.

- **Task end:** the accepted patch of a task or ticket.
- **Milestone:** a settled writer step that leaves a green, committed state
  inside a larger task. A task done in one writer step has one review, at its end.

The owner may coarsen the granularity (for example per wave) when choosing the
level; record it in the level record and the kickoff.

## Availability, checked at every subject

```
command -v claude >/dev/null && claude auth status < /dev/null > /dev/null 2>&1
```

Exit 0 means available; any other exit, a timeout, a crash or a sandbox denial
means unavailable for that subject. Record one line in the progress authority:
`peer review unavailable: <reason>`, continue with the existing gates, and do not
run `claude auth login` or hold dependent work. Never relabel a same-model review
as a peer review.

- Track, per lane, the last peer-reviewed base, head and captured patch identity,
  and advance it only after that subject's complete review. The next available
  review of a lane starts there, so skipped subjects are covered when the
  reviewer returns.
- When the owner made peer review a standing requirement, tell them once, at the
  first unavailable subject, without waiting for an answer. Otherwise name the gap
  and the fix (sign in to Claude) once in the final report.
- If the reviewer never returned, offer one catch-up peer review before merge.

## Run it

Subagents inherit the coordinator's sandbox, so admit a review-runner leaf whose
only job is these steps, or start the command detached yourself (`nohup sh
<run.sh> &`) and read its `EXIT` line later. Never widen the sandbox for it.

1. Make a protected checkout at the exact head, separate from every writer root
   (setup under the run's worktree grant; removing it needs the cleanup grant):
   `git worktree add --detach <review-root> <head>`, then `chmod -R a-w <review-root>`.
   When the subject is an uncommitted captured patch, apply it there before
   `chmod` and record its hash. The reviewer has no Git or shell, so before
   `chmod` also write the exact diff (`git diff <base>..<head>` plus any captured
   uncommitted patch, untracked files included) to `<review-root>/REVIEW.diff`
   and name it in the prompt. Record `git -C <review-root> status --porcelain`
   and HEAD before and after the review; any change during the review voids it.
2. Write the prompt (shape below) to a file outside the review root, then run:

```
cd <review-root> && timeout 30m claude -p --restricted --strict-mcp-config \
  --tools "Read,Grep,Glob" --permission-mode plan --permission-prompts none \
  --output-format json --no-session-persistence "$(cat <prompt.md>)" \
  < /dev/null > <review.json> 2> <review.log>; echo "EXIT $?" >> <review.log>
```

   `--restricted` drops code-running tools and WebFetch and ignores user, project
   and local settings (so no hooks); `--strict-mcp-config` with no `--mcp-config`
   loads no MCP servers. If either flag is missing from `claude --help`, the peer
   is unavailable for that subject.
   `< /dev/null` keeps the CLI off stdin. The review is the JSON `result` field;
   `is_error` true counts as a crash. The model follows the owner's settings.
3. The runner returns the verdict, counts and every finding line verbatim, plus
   the exit and the clean-checkout evidence, and stops without triaging.

## Prompt shape

```
Independent peer review, read-only. Do not edit, build or run tests; read and
report, then stop. Prefer simple fixes; do not ask for new abstractions.
Subject: <task/ticket id or milestone>, range <base>..<head>, commits: <one line each>
Diff: REVIEW.diff in this checkout (the exact change under review)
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

## Triage (the coordinator decides)

| Severity | Disposition |
|---|---|
| Critical, Major | FIX |
| Medium | FIX only if important, cheap now, or a footgun; otherwise DEFER (to where) or ACCEPT (why) |
| Low | record a disposition |

Record the triage as one table (ID, severity, location, finding, disposition with
its reason) in the progress authority or a file it references.

- **One bounded correction per review,** batched and folded into the lane's next
  writer brief, or one correction leaf when the lane has no next writer.
- The coordinator verifies it: the cited defect, RED with assertion text where
  behavior changed, GREEN exit 0 and check exits. Label it "parent-verified, not
  re-reviewed". The next peer review's range covers it; no successor review is
  launched for the correction itself.
- A correction that would change an interface, invariant or acceptance scope goes
  to the owner.
- DEFER and ACCEPT Mediums carry to the whole-change gate. More than two unresolved
  Mediums block; one or two need explicit owner acceptance.

The same defect class found at site after site calls for one structural fix
briefed to the next writer, not another point fix.
