# Cross-model peer review (OpenCode)

Read this at the first available subject; the SKILL.md gate holds the subjects,
availability and fallback. The owner-configured reviewer, on a model family other
than the coordinator's, makes one read-only pass per subject, added to the existing
gates, never replacing the whole-change review.

## Run it

1. Make a protected checkout at the exact head, apart from every writer root
   (worktree grant; removal needs the cleanup grant):
   `git worktree add --detach <review-root> <head>`; apply any uncommitted captured
   patch and record its hash; then `chmod -R a-w <review-root>`. Record
   `git -C <review-root> status --porcelain` and HEAD before and after the review;
   any change during the review voids it.
2. Launch the configured reviewer through the Task tool with the prompt below,
   naming the review root as its only subject.
3. Read its complete output: the verdict line, the counts and every finding line,
   plus the clean-checkout evidence. The reviewer stops without triaging.

## Prompt shape

```
Independent peer review, read-only. Do not edit, build or run tests; read and
report, then stop. Prefer simple fixes; no new abstractions.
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
