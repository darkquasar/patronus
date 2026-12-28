# Cross-model peer review (OpenCode)

When the owner has configured one, a reviewer on a different model family from the
coordinator's peer-reviews each writer milestone and each task's end. It is one
named, read-only review pass per subject, not a fallback engine: it adds to the
existing gates and never replaces the one whole-change review.

- **Task end:** the accepted patch of a task or ticket.
- **Milestone:** a settled writer step that leaves a green, committed state
  inside a larger task. A task done in one writer step has one review, at its end.

The owner may coarsen the granularity (for example per wave) when choosing the
level. Record that choice in the level record and the kickoff.

## Availability, checked at every subject

The peer reviewer is available only when all of these hold:

- the owner named the reviewer agent and its model, for example the installed
  `@patronus-technical-reviewer-oc` pattern configured on another provider's model;
- that model's family differs from the coordinator's own;
- the role cannot mutate: `edit: deny`, `bash: deny` (no shell tool), no
  subagent spawning and no mutating MCP or other integrations, or it runs in an
  enforced read-only environment (an OS sandbox, not permission rules). The
  installed pattern's allowlisted Bash is cooperative, so it qualifies only in an
  owner-configured variant that meets this rule;
- its permissions let it read the review root below.

Otherwise record one line in the progress authority: `peer review unavailable:
<no reviewer configured | same model family | role can run a shell or mutate |
review root not readable>`. Then continue with the existing gates. Do not configure a
reviewer, change a model or widen a role's permissions yourself, and do not hold
dependent work. Do not relabel a same-model review as a peer review. A timeout or
crash is recorded the same way for that subject.

- Track, per lane, the last peer-reviewed base, head and captured patch identity,
  and advance it only after that subject's complete review. The next available
  review of a lane starts there, so skipped subjects are covered when the
  reviewer returns.
- When the owner made peer review a standing requirement, tell them once, at the
  first unavailable subject, without waiting for an answer. Otherwise name the gap
  and the fix (configure a read-only reviewer on another model family) once in
  the final report.
- If the reviewer never returned, offer one catch-up peer review over the
  unreviewed range before merge.

## Run it

1. Make a protected checkout at the exact head, separate from every writer root
   (setup under the run's worktree grant; removing it needs the cleanup grant):
   `git worktree add --detach <review-root> <head>`, then `chmod -R a-w <review-root>`.
   When the subject is an uncommitted captured patch, apply it there before
   `chmod` and record its hash. Record `git -C <review-root> status --porcelain`
   and HEAD before and after the review; any change during the review voids it.
2. Launch the configured reviewer through the Task tool with the prompt below,
   naming the review root as its only subject.
3. Read its complete output: the verdict line, the counts and every finding line,
   plus the clean-checkout evidence. The reviewer stops without triaging.

## Prompt shape

```
Independent peer review, read-only. Do not edit, build or run tests; read and
report, then stop. Prefer simple fixes; do not ask for new abstractions.
Review root: <path>. Subject: <task/ticket id or milestone>, range <base>..<head>,
commits: <one line each>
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
