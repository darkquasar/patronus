# Cross-model peer review

When available, the other AI peer-reviews each writer milestone and each task's
end: Codex when Claude coordinates. It is one read-only pass per subject, adds to
the existing gates and never replaces the one aggregate review.

- **Task end:** the accepted patch of a task or ticket.
- **Milestone:** a settled writer step that leaves a green, committed state
  inside a larger task. A task done in one writer step has one review, at its end.

The owner may coarsen the granularity (for example per wave) when choosing the
level. Record that choice in the level record and the kickoff.

## Availability, checked at every subject

```
command -v codex >/dev/null && codex login status < /dev/null > /dev/null 2>&1
```

Exit 0 means available. Otherwise record one line in the progress authority:
`peer review unavailable: <codex missing | codex login status exit N>`. Then
continue with the existing gates. Do not run `codex login` and do not hold
dependent work. Do not relabel a same-model review as a peer review. A timeout or
crash is recorded the same way for that subject.

- Record the last peer-reviewed base, head and patch identity per lane. That
  lane's next available review starts there, so skipped subjects are covered
  when the reviewer returns.
- When the owner made peer review a standing requirement, tell them once, at the
  first unavailable subject, without waiting for an answer. Otherwise name the gap
  and the fix (`codex login`) once in the final report.
- If the reviewer never returned, offer one catch-up peer review over the
  unreviewed range before merge.

## Run it (a review-runner leaf runs this; the coordinator reads the result)

1. Make a protected checkout at the exact head, separate from every writer
   root (setup under the run's worktree grant; removing it needs the cleanup
   grant): `git worktree add --detach <review-root> <head>`, then
   `chmod -R a-w <review-root>`. When the subject is an uncommitted captured
   patch, apply it there before `chmod` and record its hash. Record
   `git -C <review-root> status --porcelain` and HEAD before and after the
   review; any change during the review voids it.
2. Write the prompt (shape below) to a file outside the review root, then run:

```
timeout 30m codex exec -s read-only -C <review-root> -c approval_policy="never" \
  --ephemeral --skip-git-repo-check -o <report.md> "$(cat <prompt.md>)" \
  < /dev/null > <review.log> 2>&1; echo "EXIT $?" >> <review.log>
```

   `< /dev/null` matters: the CLI waits on stdin otherwise. Model and effort
   follow the owner's Codex config unless the brief names `-m` or
   `-c model_reasoning_effort=...`.
3. The runner returns the verdict line, the counts and every finding line
   verbatim, plus the exit and the clean-checkout evidence. It stops without
   triaging.

## Prompt shape

```
Independent peer review, read-only. Do not edit, build or run tests; read and
report, then stop. Prefer simple fixes; do not ask for new abstractions.
Subject: <task/ticket id or milestone>, range <base>..<head>, commits: <one line each>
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
- DEFER and ACCEPT Mediums carry to the aggregate gate. More than two unresolved
  Mediums block; one or two need explicit owner acceptance.

The same defect class found at site after site calls for one structural fix
briefed to the next writer, not another point fix.
