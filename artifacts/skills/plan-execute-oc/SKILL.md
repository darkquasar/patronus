---
name: plan-execute-oc
description: "OpenCode only: execute an approved plan or an ordered ticket set (tk, Jira, Linear, GitHub issues) serially or as parallel-ready isolated tasks, across manual coordinator handoffs when needed, with evidence-based mode selection and independent review."
---

# Execute an approved plan in OpenCode

Read the approved spec/plan, or, when the owner points at a ticket tracker instead,
[tickets.md](tickets.md): the tracker is then the work source and sole progress
authority. Read project instructions, exact source root/base/head,
owned paths, acceptance criteria, applicable resource limits and prior outputs. Verify that the
execution grant covers this stage. A worker executes its assigned task only;
only the coordinator admits workers, selects the mode and requests reviews.
Implementers, fixers and reviewers are leaves: return complete evidence and stop,
without delegating successors, adding gates or updating shared progress. Scope change, destructive
action, overlap or architecture ambiguity needs lead/owner authorization.

## Select and record the mode

First record one coordinator-owned plan-level choice, once, in the mode record:

- **parallel-ready** when the accepted execution graph has at least two candidate
  tasks with disjoint owned paths and isolated roots are available. Mixed graphs use
  this arm; a serial section is one ready task at a time. Follow "Parallel-ready
  tasks" below. Named-invariant boundary reviews keep the rule below.
- **serial** otherwise. The assessment below applies unchanged inside this arm.

Both arms end with one serial integration, fresh composed checks and one aggregate
review for the whole plan.

An explicit authorized mode request governs. Otherwise assess the actual plan:

- A changed security/trust or ownership boundary, irreversible state change,
  concurrency correctness or public compatibility invariant selects serial
  implementation with a coordinator-admitted boundary review when it has its own
  acceptance point. Name the changed safety/compatibility invariant or irreversible
  boundary and its consequence. Weak deterministic verification or shared-framework
  use alone is insufficient.
- Two or more soft signals prompt that same assessment only with at least two
  implementation tasks: a new architectural pattern, a cross-module invariant,
  paired producer/consumer change, qualitative acceptance without an oracle,
  negative requirements or several plausible designs. Boundary review still needs
  the named changed invariant/boundary and its own acceptance point; otherwise use
  serial implementation with required independent whole-change review.
- Otherwise the lead implements serially and obtains independent whole-change
  review at the end. Task count alone does not justify delegation.

Cite actual plan sections for the chosen mode and each boundary acceptance point.
An explicit mode request does not remove the named-invariant requirement; resolve
an unclear request with the lead before launch. All modes retain required fresh
independent whole-change implementation review, even for small deliveries. Only
an explicit owner decision may waive that gate. Boundary reviewers are read-only
OpenCode subagents (`@patronus-technical-reviewer-oc` through the Task tool),
admitted after checking the installed role and its read-only permissions. Serial lead implementation never means concurrent workers
writing in the lead checkout. A requested isolated implementer mode needs an
approved isolation mechanism before any implementation starts. No automatic mode,
provider, protocol or model changes when capabilities fail (one exception below).

## Recommend the level and wait

The mode is recorded, not asked. **L1:** this session coordinates native subagent
leaves, with manual handoffs when the work outgrows it. L2 is unavailable: no
verified OpenCode mechanism relays successive coordinator sessions. Estimate this
coordinator's context, measured on this repo (prior runs, the first task) when you
can:

```
40k base + 15k per writer step (brief, short report, inspection, progress note)
  + 8k per peer review + 30k per review/correction cycle
```

Count writer steps, not tasks: one numbered step per writer, more for a task
expected to exceed the ~150k writer target. Serial lead mode has no writers: add
each task's expected implementation context; if one task alone would pass ~100k,
say so and offer an isolated implementer mode. Check peer review availability
(gate below) once for the Settings line. The **handoff line** is the owner's
number, else 60k below the host's compaction point, else 140k. When two or more
handoffs are expected, or one falls while the owner is away, say so: the run pauses
at each until the owner starts the successor.

Read [levels.md](levels.md) only when a handoff is expected, before an unattended
run, at a handoff line, or before admitting a writer expected to exceed ~100k tokens.

```
Level recommendation: L1 (L2 unavailable on OpenCode: no verified session relay)
Size: 2 tasks, 2 writer steps, 2 task-end peer reviews, 1 review cycle:
  ~116k against the 140k fallback line, no handoff
Settings: permissions yours, peer reviewer @<reviewer> on <model> (available)
Reply "L1", with any setting change. Waiting.
```

Wait for the owner's reply unless the invocation names L1 or explicitly leaves the
setup or level to you; then record `Level: L1 (delegated)`. For an explicit L2
request, including a reply to the recommendation, explain why it is unavailable and
wait. Urgency ("just get going", "go
ahead") is not delegation. Delegation never broadens permissions or the peer-review
granularity; when permissions would stall an unattended run, say so and wait. The
owner may coarsen peer review (for example per wave) here.

## Parallel-ready tasks

Only the parallel-ready arm reads this section. The coordinator admits every leaf.

- **Readiness:** `start:` inputs accepted and owned paths disjoint from every running
  writer. Waves are presentation; `join:` inputs matter only at integration or
  verification.
- **Scouts:** optional, read-only, next-wave, on stable snapshots, through
  `{skillsDir}/dispatching-parallel-subagents/SKILL.md`; re-scout only changed seams.
- **Writers:** one isolated root per writer through
  `{skillsDir}/using-git-worktrees/SKILL.md`, each ready task a leaf writer through
  the dispatcher. Never write concurrently in the lead checkout.
- **Settlement and inspection:** settled only when the writer, its background jobs
  and their descendants have stopped. Before consumption, verify its complete
  tracked and untracked capture against its prepared baseline, required input
  hashes, base/head, path ownership and actual check results.
- **Fail closed:** input or base drift, a conflicting patch, an unexpected or unowned
  path change, or a failed or incomplete capture stops acceptance and integration of
  the affected work and keeps its root and evidence. Unaffected accepted work
  proceeds. Nothing is repaired, retried or reviewed automatically.
- **Join:** integrate accepted patches serially under the integration grant, run
  fresh composed checks, then admit one aggregate review through
  `{skillsDir}/requesting-code-review-oc/SKILL.md`, with at most one batched
  correction as described below.
- **No usable split:** return to plan-writing for a revision under existing
  authority; never decompose ad hoc.
- **CLI supervisor:** `{skillsDir}/isolated-writer-supervisor/SKILL.md` only by
  explicit user choice, never as a native fallback.

## Execute and verify

For each ready task, read current source/tests and the accepted brief.
Use the installed tdd-oc defaults and record strategy/rationale in the existing
brief/handoff. Explicit test-first requests and required project checks govern.
Critical auth/secrets, ownership, concurrency/isolation/settlement, migration/
removal and reproducible behavioral bugs require public-behavior TDD. Other
features/behavior changes default to TDD; a different strategy needs a concrete
reason and owner agreement unless already approved. Use `critical-tdd` for
short test-first slices: invented-data intended RED, minimum GREEN and relevant
negative/legacy regressions. Pure behavior-preserving refactors work from green
coverage and characterize uncertain legacy behavior first. Nonbehavioral prose/
manifests/mechanical wiring without a changed safety invariant use
`focused-postcheck`, not manufactured reds or prose-substring tests. Omission
alone applies these defaults and records selection, without another approval or
ledger; genuine classification, conflict or exception ambiguity needs owner
direction. Keep existing safety tests. Tests do not admit successor reviewers.

Follow project commands and resource locks; unavailable or unapproved required
checks are blocked, not passed. Preserve prior interfaces and legacy behavior.
Only edit assigned files. Keep code and supporting source discoverable.

The lead reads `{skillsDir}/verification-before-completion-oc/SKILL.md` before
claims, then `{skillsDir}/requesting-code-review-oc/SKILL.md` for one fresh
independent whole-change review of the exact base/head plus dirty patch hashes.
Boundary review is required only in the selected reviewed mode at the named
invariant/boundary's acceptance point; it does not replace the whole-change gate.
Read complete findings before accepting delivery.
Use `{skillsDir}/receiving-code-review-oc/SKILL.md` for technical correction.
Batch accepted fixes into at most one bounded correction/disposition per review
subject, not one fixer per finding. Fixers return evidence and stop without
launching reviewers. The coordinator checks corrected bytes and affected
regressions. A changed interface, safety invariant or acceptance scope needs an
owner decision, not an automatic review wave. Corrected bytes are parent-verified,
not independently re-reviewed. Unresolved
Critical/Major or more than two Medium block. Up to two Medium require explicit
owner-accepted residuals. Never silently downgrade or automatically relaunch.

Missing worker primitive, authentication, output or required test stops the lane
as blocked. Preserve partial evidence and ask the lead for a decision; do not
invoke a CLI model or treat serial execution as failed-engine fallback. The one
exception to these rules is the owner-configured read-only peer reviewer (gate
below): it reviews, never implements, and is not a fallback engine.

Report the selected testing strategy and rationale, changed files, added tests
(or none for focused postchecks), base/head, input/output hashes, actual commands
with exits/readable logs, applicable red/green or postcheck evidence, findings
dispositions and residual risks. Commit, integration, publication and cleanup
each need their own grant. Review completion never
implies permission to merge, push, remove worktrees or discard source.

### Peer review gate

Each **task end** (an accepted task or ticket patch) and **milestone** (a settled
writer step leaving a green commit inside a larger task) is one subject. The peer
review adds to the gates above. At every subject the reviewer is **available** only
when the owner named a reviewer agent and a model of another family than yours,
whose role cannot mutate (`edit: deny`, `bash: deny`, no subagent spawning or
mutating MCP and other integrations, or an enforced OS sandbox, not permission
rules) and can read the review root. The installed
`@patronus-technical-reviewer-oc` pattern's allowlisted Bash is cooperative: it
qualifies only in an owner variant meeting this rule.

- **Available:** at the first such subject read [peer-review.md](peer-review.md)
  and follow it for each available subject.
- **Otherwise, or on timeout or crash:** record `peer review unavailable: <failed condition,
  timeout or crash>` in the progress authority and continue; never configure a reviewer, change a
  model, widen a role's permissions, hold dependent work or relabel a same-model
  review. Each lane's next available review starts at its last peer-reviewed base,
  head and patch identity, advanced only after a complete review. Under a standing owner requirement, tell the owner once,
  at the first unavailable subject, without waiting; otherwise name the gap and the
  fix (configure a read-only reviewer on another model family) once in the final
  report. If the reviewer never returned, offer one catch-up review of the
  unreviewed range before merge.
