---
name: plan-execute-pi
description: "Execute approved plans or ordered ticket trackers inline or through phase-separated leaf assignments"
---

# Plan execute

Coordinator routing only. Leaves execute their assigned task, return complete evidence and stop, without delegation or successor admission. Read the approved plan, or the ticket tracker the owner points at ([tickets.md](tickets.md)), exact source/root/base and current native state before selecting a mode. A tracker supplies tasks, order and acceptance and receives references only: native mission state stays the run authority, starting or closing a ticket needs a separate explicit tracker-transition grant, and an installed ticket-pi's delivered identity preflight gates every tk mutation. Prefer inline execution and parent verification when suitable. For independent disjoint lanes use plan-execute-parallel-pi with serial consumption/integration barriers; task count alone never justifies fanout.

## Scope and recovery

Act only within the task's current grant. Research, authorship, review, planning, execution, integration, publication and cleanup are separate actions. Existing explicit approval remains valid within its recorded root, outputs and revalidation conditions; do not ask again merely because the stage changed. Changed scope or destructive actions need revalidation. Before work and after compaction, reread the mandatory brief, native mission state, latest decisions and project instructions, then inspect current artifacts. A leaf never delegates, mutates native mission state or writes lessons. Only the coordinator does so when authorized. Use contact_supervisor need_decision/interview_request for a material unresolved choice and wait for the actual reply; steering delivery is not consent. Do not switch model, provider, protocol or isolation on failure. The one exception is the Peer review gate's cross-model reviewer, a named read-only pass chosen in the level record, not a fallback engine.
## Select testing before implementation

Record `critical-tdd` or `focused-postcheck` in the existing task brief, separately
from execution mode; explicit test-first requests and project-required checks govern.
New or changed auth/secrets, migration/removal, ownership,
concurrency/settlement/isolation behavior and reproducible behavior bugs require
`critical-tdd` and an actual read of tdd-pi: short public-behavior slices, observe
the intended invented-data failure, implement minimally, then run green and
relevant negative/legacy regressions.

Other features and behavior changes default to the same loop, also labelled
`critical-tdd`; a different strategy needs a concrete reason and owner agreement
unless task/project policy already approves it. Labels add no skill or directory.
Pure behavior-preserving refactors stay green on existing coverage and
characterize uncertain legacy behavior first.

Routine prose/manifests/mechanical wiring without a changed safety invariant use
`focused-postcheck`: exact diff inspection, positive/negative cases and approved
focused checks after editing, keeping existing safety tests, without invented red
cycles or prose-substring tests. An absent strategy uses tdd-pi defaults, recorded
in the existing brief/handoff without another approval ritual. Genuine
classification conflicts or proposed exceptions need an owner decision.

No strategy or mode waives the aggregate review or grants additional checks or
mutation authority.

## Step 2: Resolve the mode

Apply these rules **in order**. The first one that fires decides.

**Rule 1: an explicit user mode request governs within its recorded authority.** If the invocation names a mode
("execute this plan solo", "run it in sdd mode", "just do it solo"), use it and skip
the assessment. Match the user's actual words; there is no flag. The record says the
mode was requested, not assessed. If its required capabilities or grants are missing,
stop; do not silently change mode.

**Rule 2: any hard trigger selects `sdd`**, regardless of task count: a one-task schema
migration goes to `sdd`.

Hard triggers:

- security or trust boundary (auth, secrets, crypto, sandboxing, untrusted input,
  permission expansion)
- irreversible or hard-to-recover state change (schema migration, destructive data
  operation, deployment cutover, public API removal)
- concurrency or distributed correctness (locking, retries, idempotency, ordering,
  transactions, caches)
- compatibility contract (public API, wire format, persisted format, CLI compatibility)
- weak verification: important behaviour the plan cannot cover with deterministic
  automated tests
- high blast radius: a changed safety/compatibility invariant in a shared framework,
  installer, profile resolver or code with several independent consumers. Using an
  existing shared framework alone is insufficient

**Rule 3: two or more soft signals select `sdd`**, but only if the plan has at least two
implementation tasks. An implementation task changes source; docs-only and scaffolding
tasks do not count. With fewer than two, SDD's startup cost cannot amortize: select
`solo`.

Soft signals:

- introduces a new architectural pattern rather than following an existing one
- correctness depends on an invariant spanning three or more modules
- changes both producer and consumer sides of a contract
- acceptance criteria use qualitative terms ("appropriate", "robust") with no exact
  oracle
- relies on negative requirements ("must never", "no behaviour change") that tests
  commonly miss
- implementation requires choosing among several plausible designs

**Rule 4: otherwise `solo`.**

The Rule 3 floor binds soft-signal routing only and never overrides Rule 2. Raw task
count is no criterion beyond it: twenty mechanical tasks with no trigger is `solo`.

### Reading the plan, not the words in it

A trigger fires on what the plan **does**, not on its vocabulary. A docs task that
mentions "schema migration" while implementing nothing is not a hard trigger.
Qualitative wording that another section pins to an exact oracle is not a soft
signal: read the whole plan before scoring it.

### Guarding against your own bias

Cost pressure drifts you toward `solo`; "sdd is higher quality" toward `sdd`. A mode
with no nameable, quotable trigger is a preference: cite the plan section or choose
the other mode.

## Record and execute

Cite the plan sections that triggered each risk, selected mode and authority. Read [solo.md](solo.md) or [sdd.md](sdd.md), not both by default. `solo` is sequential execution by the parent or one assigned writer; `sdd` is phase-separated execution, not fresh review after each task. A risk trigger selects execution structure, not reviewer admission. Earlier review needs a named changed safety/compatibility invariant or irreversible boundary and its acceptance point before dependent consumption; weak deterministic verification, task count or framework use alone never qualify.

An existing execution grant permits continuation; a mode decision does not grant delegation, worktree deletion or integration. Both modes retain one fresh independent aggregate implementation reviewer under requesting-code-review-pi. Only the owner may explicitly waive that gate. Existing host/resource controls and explicitly authorized campaign limits apply; ordinary development needs no new root-wide numerical budget, form or cumulative start ledger.

Before writer launch read using-git-worktrees-pi. Bind exclusive report paths; record run/session/mission/attempt lineage, source/output hashes, owners, open asks and applicable host controls. Every promise must settle before transition or cleanup; await dependent runs.run and ordered runs.all results. Async receipts are not completion. A missing tool/output or infrastructure failure preserves evidence and stops the lane for coordinator disposition, never silent inline/model/provider fallback.

## Level: recommend L1 and wait

The level is the one pre-launch question, not the mode. **L1:** this session coordinates leaves through pi-subagents, and native mission state carries the run across a handoff. **L2** (a relaying master) is not qualified on Pi: if asked, even in reply to the recommendation, say so and wait; never improvise a relay. Before the first writer launch, estimate this coordinator's context, with measured numbers when known:

```
40k base + 15k per writer step (brief, short report, inspection, native-state note)
  + 8k per peer review + 30k per review/correction cycle
```

Count writer steps, not tasks: one numbered step per writer; a task expected to exceed the writer target (~150k) splits into several. In inline solo there are no writers: add each task's expected implementation context instead, and when one task alone would pass ~100k say so and offer sdd. Run the peer-review predicate below once now for the Settings line. The **handoff line** is the owner's number; otherwise Pi's compaction point minus 60k when known, else say so and propose one. Each expected handoff (estimate over line) pauses the run until the owner starts the successor; flag it for an unattended run. When a handoff is expected, the level record names the expected count and the proposed cap M (levels.md).

Read [levels.md](levels.md) only when a handoff is expected, before an unattended run, at a handoff line, or before admitting a writer expected to exceed ~100k tokens.

```
Level recommendation: L1 (L2 is not qualified on Pi)
Size: 5 writer steps, 5 task-end peer reviews, 1 review cycle: ~185k
  against the owner's 300k line, no handoff
Settings: peer review codex-exec per task end (available)
Reply "L1", with any setting change. Waiting.
```

Ask via `contact_supervisor need_decision` and wait, unless the invocation names L1 or explicitly leaves the setup or level to you ("use whatever setup you think best"): then record `Level: L1 (delegated)` and proceed. Urgency ("just get going", "go ahead") is not delegation. Delegation never broadens permissions, grants or the peer-review granularity. The owner's reply may coarsen peer review (say, per wave).

## Peer review gate

Each **task end** (a task's or ticket's accepted patch) and **milestone** (a settled writer step leaving a green commit inside a larger task) is one subject; a one-step task has one, at its end. The peer, one read-only workflow-peer-review-pi pass, is the one standing per-task pass: no fixer or successor reviewer, never an earlier gate or a substitute for the aggregate reviewer. Choose its engine once, in the level record, by coordinator family: `codex-exec` for a Claude coordinator, `claude-code` for an OpenAI one, otherwise either; `native` is never the peer.

At every subject the peer is **available** when that engine's discovery reports `available` with nonsecret auth evidence (`codex login status` or `claude auth status` exit 0, run with `< /dev/null`, output discarded), or `unverified` under an explicit scoped `allowUnverified` grant.

- **Available:** at the first such subject read [peer-review.md](peer-review.md) and follow it for each.
- **Otherwise, or the launch fails, times out or is blocked:** record `peer review unavailable: <engine>: <reason>` (missing, version unsupported, auth status exit N, timeout, failed launch) in native state and continue with existing gates. Never log in, install, hold dependent work, switch engine, or call a same-family review a peer review. Keep each lane's last peer-reviewed base, head and patch identity in native state, advanced only after a complete review; the next available review starts there. Under a standing owner requirement for it, tell the owner once, at the first unavailable subject, without waiting; otherwise name the gap and fix once in the final report. If it never returned, offer one catch-up review of the unreviewed range before merge.

## Declared-target delivery barrier

After any mutation-producing task, do not admit review, validation, integration, publication, or another dependent stage from a receipt, report, verdict, structured claim, or `outputReference`. The coordinator must independently read and hash every exact declared target from its authorized location, bind each target to its pre-run identity and required post-run change or deterministic postcondition, verify syntax and task semantics against actual bytes, and compare the complete authorized path set and source status before/after for unauthorized additions, modifications, or deletions. Compare the child report with actual target bytes and record divergence.

A missing target, unchanged target when change was required, malformed target, wrong-target write, report-target divergence, preidentity drift, or unauthorized sibling mutation produces blocking delivery evidence and zero dependent launches. Preserve the report, actual hashes, path-set observations, and unknown ownership state. This is a parent gate at the existing workflow seam, not permission to build a generic delivery framework or silently repair the child result.

Helpers [task-brief](scripts/task-brief), [review-package](scripts/review-package) and [sdd-workspace](scripts/sdd-workspace) perform only local extraction/Git reads/file writes when separately permitted. They are not authority gates. Defaults share a plan workspace: coordinator serializes use or passes explicit attempt-qualified OUTFILE paths. Copy/hash authoritative brief/native-state/reports to the approved durable location before temporary cleanup. A nonempty helper output is not acceptance. The numbered [fixtures](fixtures/README.md) and RESULTS are dated source provenance, not new Pi behavior or runtime proof.

## Review disposition and authority

Normalize by consequence to **Critical / Major / Medium / Low**: catastrophic security/data-loss impact; substantial requirement/correctness/safety failure; bounded material defect; or presentation/low-impact improvement, respectively. Preserve original severity and every source finding ID under a canonical defect ID, with location, evidence, consequence rationale, proposed correction and unresolved status. Never mechanically convert Important to Major or Minor to Low, or downgrade severity to fit a threshold. A reduction needs concrete consequence evidence and a recorded parent disposition.

Use one independent reviewer per exact subject and at most one batched bounded correction/disposition, with no automatic reviewer/fixer successors. Unresolved Critical/Major or more than two distinct Medium findings block; one or two Medium residuals require explicit owner acceptance, never coordinator self-approval. Low findings receive recorded disposition. Required tests, authority, evidence and requirement coverage independently block. Preserve old/new hashes.

The coordinator may resolve a fixed defect only by checking the cited defect, corrected exact bytes and sufficient relevant positive, negative and regression evidence against the existing acceptance criterion, retaining that evidence in the original report as parent-verified, not independently re-reviewed. A changed public interface, safety invariant or acceptance scope, or an oracle insufficient to prove defect removal, stops self-clearance and needs an owner decision or additional independent-review grant. Critical/Major residuals cannot be waived into acceptance. Stop at the correction bound and return unresolved decisions; focused edit/test iterations inside the granted batch are not new review waves.
