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
provider, protocol or model changes when capabilities fail. The cross-model peer
reviewer in [peer-review.md](peer-review.md) is a named read-only review pass on an
owner-configured model, not a fallback engine.

## Recommend the level and wait

The mode is recorded, not asked; the level waits for the owner. Read [levels.md](levels.md),
estimate this coordinator's context and recommend **L1** (this session coordinates
native subagent leaves, with manual handoffs when the work outgrows it); L2 is
unavailable on this host. Use the recommendation record shown there. Continue
without waiting only when the invocation already names L1, or explicitly leaves
the setup or level to you; then record `Level: L1 (delegated)`. An explicit
request for L2: explain why it is unavailable and wait for the owner's choice. Urgency
alone ("just get going", "go ahead") names neither. Delegation never broadens
permissions or the peer-review granularity. Follow the levels.md guardrails once
the run is unattended or a writer is expected to exceed ~100k tokens.

## Parallel-ready tasks

Only the parallel-ready arm reads this section. The coordinator admits every leaf.

- **Readiness:** a task is ready when its `start:` inputs are accepted and its owned
  paths are disjoint from every running writer. Wave numbers are only presentation;
  `join:` inputs are needed only at integration or verification.
- **Scouts:** optional read-only next-wave scouts run through
  `{skillsDir}/dispatching-parallel-subagents/SKILL.md` on stable snapshots.
  Re-scout only changed seams.
- **Writers:** prepare one isolated root per writer through
  `{skillsDir}/using-git-worktrees/SKILL.md`, then launch each ready task as a leaf
  writer through the dispatcher. Never write concurrently in the lead checkout.
- **Settlement and inspection:** a writer is settled only when it, its started
  background jobs and their descendants have stopped. Before consumption, verify its
  complete tracked and untracked capture against its prepared baseline, the required
  input hashes, base/head, path ownership and actual check results.
- **Fail closed:** input or base drift, a conflicting patch, an unexpected or unowned
  path change, or a failed or incomplete capture stops acceptance and integration of
  the affected work and keeps its root and evidence. Unaffected accepted work
  proceeds. Nothing is repaired, retried or reviewed automatically.
- **Join:** integrate accepted patches serially under the integration grant, run
  fresh composed checks, then admit one aggregate review through
  `{skillsDir}/requesting-code-review-oc/SKILL.md`, with at most one batched
  correction as described below.
- **No usable split:** return to plan-writing for a plan revision under existing
  revision authority. Do not decompose ad hoc at execution time.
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
Read complete findings before accepting delivery. At each writer milestone and
each task end, run the cross-model peer review in [peer-review.md](peer-review.md)
when available; it adds to these gates and replaces none of them.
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
exception is the owner-configured read-only peer reviewer in peer-review.md, which
reviews, never implements, and when unavailable is recorded without blocking.

Report the selected testing strategy and rationale, changed files, added tests
(or none for focused postchecks), base/head, input/output hashes, actual commands
with exits/readable logs, applicable red/green or postcheck evidence, findings
dispositions and residual risks. Commit, integration, publication and cleanup
each need their own grant. Review completion never
implies permission to merge, push, remove worktrees or discard source.
