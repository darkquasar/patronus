# Cross-model peer review

When available, a reviewer from another model family reviews each writer milestone and task end: one named, read-only pass per subject through workflow-peer-review-pi, not a fallback engine. It never replaces the aggregate review and admits no fixer or successor.

- **Task end:** the accepted patch of a task or ticket.
- **Milestone:** a settled writer step leaving a green, committed state inside a larger task; a one-step task has one review, at its end.

The owner may coarsen the granularity (for example per wave) in the level reply. Choose the engine once, in the level record, from the coordinator's family: `codex-exec` for a Claude coordinator, `claude-code` for an OpenAI one, otherwise either. `native` is never the peer; a same-family review is never relabelled a peer review.

## Availability, checked at every subject

Run workflow-peer-review-pi's discovery for the selected engine only. Nonsecret auth evidence is exit 0 from `codex login status` or `claude auth status`, run with `< /dev/null` and output discarded.

- `available` runs the review below; `unverified` auth launches only under an explicit scoped `allowUnverified` grant.
- Otherwise record in native state `peer review unavailable: <engine>: <missing | version unsupported | auth status exit N>` and continue with the existing gates; do not log in, install or hold dependent work. Timeouts, failed launches and blocked requests count the same, with no retry on another engine.
- Track, per lane, the last peer-reviewed base, head and captured patch identity in native state, advanced only after that subject's complete review. The next available review of a lane starts there, covering skipped subjects.
- If the owner made peer review a standing requirement, say so once at the first unavailable subject, without waiting; otherwise name the gap and fix once in the final report. If it never returned, offer one catch-up review of the unreviewed range before merge.

## Run it

1. Under the worktree grant (using-git-worktrees-pi), make a protected checkout at the exact head: `git worktree add --detach <review-root> <head>`, then `chmod -R a-w <review-root>`. Apply an uncommitted captured patch before `chmod` and record its hash. Record `git -C <review-root> status --porcelain` and HEAD before and after; any change voids the review.
2. Build the request per workflow-peer-review-pi, with `cwd` the review root (also in `sourceRoots`) and the engine saved in the level record, the same value used for discovery:

```
"reviewSelection": {
  "riskRationale": "<subject>",
  "reviewers": [{ "key": "peer", "engine": "<engine from the level record>", "purpose": "<subject>",
    "independence": "<engine> family differs from coordinator",
    "policy": { "mode": "read-only" } }],
  "disposition": "parent",
  "reducedReviewEvidence": "one cross-model peer per subject" }
```

3. External peers read only inline evidence, within the skill's byte limits: the diff, requirements and `EXIT` lines. Narrow a larger subject and disclose the omitted scope; never truncate silently.
4. Validate, then make the one top-level call per workflow-peer-review-pi. Read the saved report bytes and the clean-checkout evidence.

## Prompt shape (the inline question)

```
Independent peer review, read-only. Do not edit, build or run tests; read and
report, then stop. Prefer simple fixes; do not ask for new abstractions.
Subject: <task/ticket id or milestone>, range <base>..<head>, commits: <one line each>
Requirements: <plan task or ticket acceptance, quoted>
Coordinator decisions to judge, not relitigate: <list>
Previous review of this lane and its triage: <summary>; check fixes landed, do not
re-raise declined or deferred items
Known, do not report: <list>
Evidence: <check logs with EXIT lines>
Output: first line VERDICT: READY | NOT READY (NOT READY if any Critical or Major,
or more than two Medium). Then counts. Then one line per finding:
ID | Critical/Major/Medium/Low | file:line | failure scenario | concrete fix
```

## Triage (the coordinator decides)

Normalize findings per SKILL.md's Review disposition and authority, then:

| Severity | Disposition |
|---|---|
| Critical, Major | FIX |
| Medium | FIX only if important, cheap now, or a footgun; otherwise DEFER (to where) or ACCEPT (why) |
| Low | record a disposition |

Record the triage as one table (ID, severity, location, finding, disposition, reason) in native state or a file it references.

- **One bounded correction per review,** batched into the lane's next writer brief, or one correction leaf when there is none.
- The coordinator verifies it (cited defect, RED with assertion text where behavior changed, GREEN exit 0, check exits) and labels it "parent-verified, not independently re-reviewed". The next peer review's range covers it; no successor review.
- A correction changing an interface, invariant or acceptance scope goes to the owner.
- DEFER and ACCEPT Mediums carry to the aggregate gate. More than two unresolved Mediums block; one or two need explicit owner acceptance.

A defect class repeated across sites gets one structural fix in the next writer brief.
