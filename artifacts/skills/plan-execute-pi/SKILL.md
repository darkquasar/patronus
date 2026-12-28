---
name: plan-execute-pi
description: "Execute approved plans or ordered ticket trackers inline or through phase-separated leaf assignments"
---

# Plan execute

Coordinator routing only. Leaves execute their assigned task, return complete evidence and stop, without delegation or successor admission. Read the approved plan, or the ticket tracker the owner points at ([tickets.md](tickets.md): it supplies tasks, order and acceptance and receives references only), exact source/root/base and current native state before selecting a mode. Prefer inline execution and parent verification when suitable. For independent disjoint lanes use plan-execute-parallel-pi with serial consumption/integration barriers; task count alone never justifies fanout.

## Scope and recovery

Act only within the task's current grant. Research, authorship, review, planning, execution, integration, publication and cleanup are separate actions. Existing explicit approval remains valid within its recorded root, outputs and revalidation conditions; do not ask again merely because the stage changed. Changed scope or destructive actions need revalidation. Before work and after compaction, reread the mandatory brief, native mission state, latest decisions and project instructions, then inspect current artifacts. A leaf never delegates, mutates native mission state or writes lessons. Only the coordinator does so when authorized. Use contact_supervisor need_decision/interview_request for a material unresolved choice and wait for the actual reply; steering delivery is not consent. Do not switch model, provider, protocol or isolation on failure. The one exception is the cross-model peer reviewer in [peer-review.md](peer-review.md): a named, read-only review pass chosen in the level record, not a fallback engine.
## Select testing before implementation

Record `critical-tdd` or `focused-postcheck` in the existing task brief, separately
from execution mode. New or changed auth/secrets, migration/removal, ownership,
concurrency/settlement/isolation behavior and reproducible behavior bugs require
`critical-tdd` and an actual read of tdd-pi. Use short public-behavior slices:
observe the intended invented-data failure, implement minimally, then run green
and relevant negative/legacy regressions. Explicit test-first requests and
project-required checks govern.

Other features and behavior changes default to the same TDD loop. A different
strategy needs a concrete reason and owner agreement unless task/project policy
already approves it. Pure behavior-preserving refactors stay green on existing
coverage and characterize uncertain legacy behavior before restructuring.
Use the existing `critical-tdd` label for test-first work, including this default
behavioral tier; strategy labels introduce no new skill or directory.

Routine prose/manifests/mechanical wiring without a changed safety invariant use
`focused-postcheck`: exact diff inspection, positive/negative cases and approved
focused checks after editing. Preserve existing safety tests. Do not invent red
cycles or prose-substring tests. An absent strategy uses tdd-pi defaults: record
the selection in the existing brief/handoff, without another approval ritual.
Genuine classification conflicts or proposed exceptions need an owner decision.

Neither strategy waives required fresh independent whole-change implementation
review. Mode selection grants no additional checks or mutation authority.

## Step 2: Resolve the mode

Apply these rules **in order**. The first one that fires decides.

**Rule 1: an explicit user mode request governs within its recorded authority.** If the invocation names a mode,
record it without pretending it was an assessed choice. If its required capabilities or grants are missing, stop; do not silently change mode. There is no flag to parse: match on the mode
words in what the user actually said. "Execute this plan solo", "run it in sdd mode",
"just do it solo" all count. When Rule 1 fires, the record says the mode was requested,
not assessed.

**Rule 2: any hard trigger selects `sdd`**, regardless of how many tasks the plan has. A
one-task schema migration goes to `sdd`.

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
tasks do not count toward the floor. With fewer than two, SDD's startup cost cannot
amortize: select `solo`.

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

The floor in Rule 3 binds soft-signal routing only. It never overrides Rule 2.

Raw task count is not a criterion beyond that floor. Twenty mechanical tasks with no
trigger is a `solo` plan.

### Reading the plan, not the words in it

A trigger fires on what the plan **does**, not on vocabulary that appears in it. A docs
task that mentions "schema migration" while implementing nothing is not a hard trigger.
Qualitative wording that another section of the same plan pins to an exact oracle is not
a soft signal: read the whole plan before scoring it.

### Guarding against your own bias

Under cost pressure you will drift toward `solo`. Primed by "sdd is higher quality" you
will drift toward `sdd`. The citation requirement is the check. A mode chosen with no
nameable, quotable trigger is a preference, not a decision, so name the plan section or
choose the other mode.

## Record and execute

Cite the actual plan sections that triggered each risk, selected mode and authority. Read [solo.md](solo.md) or [sdd.md](sdd.md), not both by default. `solo` is sequential execution by the parent or one assigned writer; `sdd` is phase-separated execution, not fresh review after each task. A risk trigger selects execution structure, not reviewer admission. Weak deterministic verification, task count or framework use alone creates no earlier review gate. Earlier review needs a named changed safety/compatibility invariant or irreversible boundary and its acceptance point before dependent consumption.

An existing execution grant permits continuation; a mode decision does not grant delegation, worktree deletion or integration. Both modes retain one fresh independent aggregate implementation reviewer under requesting-code-review-pi. Only the owner may explicitly waive that gate. Batch accepted findings into at most one correction/disposition, with no automatic review/fix successors. Hybrid means isolated independent lanes plus serial consumption/integration barriers. Existing host/resource controls and explicitly authorized campaign limits apply; ordinary development needs no new root-wide numerical budget, form or cumulative start ledger.

Do not stop for an answer about the mode. Before the first writer launch, recommend the level per [levels.md](levels.md) and wait for the owner (the one pre-launch question): L1 with native handoff, since L2 is not qualified on Pi. Follow its guardrails once the run is unattended or a writer is expected to exceed ~100k tokens. In both modes read [peer-review.md](peer-review.md) at the first milestone or task end: the cross-model peer review there is the one standing per-task pass, read-only, with no fixer or successor reviewer. It is neither an earlier review gate nor a substitute for the aggregate reviewer.

Before writer launch read using-git-worktrees-pi. Bind exclusive report paths; record run/session/mission/attempt lineage, source/output hashes, owners, open asks and applicable host controls. Every promise must settle before transition or cleanup; await dependent runs.run and ordered runs.all results. Child async receipts are not completion. A missing tool/output or infrastructure failure preserves evidence and stops the lane for coordinator disposition, never silent inline/model/provider fallback.

## Declared-target delivery barrier

After any mutation-producing task, do not admit review, validation, integration, publication, or another dependent stage from a receipt, report, verdict, structured claim, or `outputReference`. The coordinator must independently read and hash every exact declared target from its authorized location, bind each target to its pre-run identity and required post-run change or deterministic postcondition, verify syntax and task semantics against actual bytes, and compare the complete authorized path set and source status before/after for unauthorized additions, modifications, or deletions. Compare the child report with actual target bytes and record divergence.

A missing target, unchanged target when change was required, malformed target, wrong-target write, report-target divergence, preidentity drift, or unauthorized sibling mutation produces blocking delivery evidence and zero dependent launches. Preserve the report, actual hashes, path-set observations, and unknown ownership state. This is a parent gate at the existing workflow seam, not permission to build a generic delivery framework or silently repair the child result.

Helpers [task-brief](scripts/task-brief), [review-package](scripts/review-package) and [sdd-workspace](scripts/sdd-workspace) perform only local extraction/Git reads/file writes when separately permitted. They are not authority gates. Defaults share a plan workspace: coordinator serializes use or passes explicit attempt-qualified OUTFILE paths. Copy/hash authoritative brief/native-state/reports into the approved durable location before temporary cleanup. A nonempty helper output is not acceptance. The numbered [fixtures](fixtures/README.md) and RESULTS are dated source provenance, not new Pi behavior or runtime proof.

## Review disposition and authority

Normalize by consequence to **Critical / Major / Medium / Low**: catastrophic security/data-loss impact; substantial requirement/correctness/safety failure; bounded material defect; or presentation/low-impact improvement, respectively. Preserve original severity and every source finding ID under a canonical defect ID, with location, evidence, consequence rationale, proposed correction and unresolved status. Never mechanically convert Important to Major or Minor to Low, or downgrade severity to fit a threshold. A reduction needs concrete consequence evidence and a recorded parent disposition.

Use one independent reviewer per exact subject and at most one batched bounded correction/disposition, with no automatic reviewer/fixer successors. Unresolved Critical/Major or more than two distinct Medium findings block; one or two Medium residuals require explicit owner acceptance, never coordinator self-approval. Low findings receive recorded disposition. Required tests, authority, evidence and requirement coverage independently block. Preserve source IDs, consequences and old/new hashes.

The coordinator may resolve a fixed defect only by checking the cited defect, corrected exact bytes and sufficient relevant positive, negative and regression evidence against the existing acceptance criterion. Retain that evidence in the original report as parent-verified, not independently re-reviewed. A changed public interface, safety invariant or acceptance scope, or an oracle insufficient to prove defect removal, stops self-clearance and needs an owner decision or additional independent-review grant. Critical/Major residuals cannot be waived into acceptance. Stop at the correction bound and return unresolved decisions; focused edit/test iterations inside the granted batch are not new review waves.
