---
name: plan-execute-parallel-pi
description: "Execute independent file-owning lanes with serial consumption barriers"
---

# Execute independent file-owning lanes with serial consumption barriers

## Scope and recovery

Act only within the task's current grant. Research, authorship, review, planning, execution, integration, publication and cleanup are separate actions. Existing explicit approval remains valid within its recorded root, outputs and revalidation conditions; do not ask again merely because the stage changed. Changed scope or destructive actions need revalidation. Before work and after compaction, reread the mandatory brief, native mission state, latest decisions and project instructions, then inspect current artifacts. A leaf never delegates, mutates native mission state or writes lessons. Only the coordinator does so when authorized. Use contact_supervisor need_decision/interview_request for a material unresolved choice and wait for the actual reply; steering delivery is not consent. Do not switch model, provider, protocol or isolation on failure. The one exception is the cross-model peer reviewer below: a named, read-only review pass chosen in the level record, not a fallback engine.
## Work source, level and peer review

Use the shared plan-execute-pi rules; do not restate them. When the owner points at a ticket tracker, read [{skillsDir}/plan-execute-pi/tickets.md]({skillsDir}/plan-execute-pi/tickets.md): ready tickets with disjoint owned paths are the lanes, the tracker receives references only and native mission state stays the run authority; starting or closing a ticket needs a separate explicit tracker-transition grant, and an installed ticket-pi's delivered identity preflight gates every tk mutation. Unless this run already did so, apply the level step and Peer review gate of [{skillsDir}/plan-execute-pi/SKILL.md]({skillsDir}/plan-execute-pi/SKILL.md) before the first writer launch (L1 with native handoff; L2 is not qualified on Pi), and run that gate at each lane milestone and task end. Read [{skillsDir}/plan-execute-pi/levels.md]({skillsDir}/plan-execute-pi/levels.md) only on its triggers (its resource guardrails defer to Admission below) and [{skillsDir}/plan-execute-pi/peer-review.md]({skillsDir}/plan-execute-pi/peer-review.md) only at the first available subject.

## Admission

Only the coordinator routes work. Read the actual spec/plan/native-state and source contracts; authorize each independent decision and exclusive output. Overlapping files or dependent choices stay sequential. Select the largest useful independent ready set within measured free/available RAM and container headroom, initially at most two lightweight children on 2CPU/4GiB. Keep existing runtime concurrency/spawnLimit/timeouts, resource reserves and expensive-job locks; ordinary work needs no new root numerical budget, form or cumulative start ledger. This deployment uses >=500 MB reserve and no expensive admission below 750 MiB free OR available. Unknown headroom means bounded source reads/sequential work if already authorized, otherwise escalation. No mandatory fanout count.

Check installed pi-subagents availability and activation, effective roles, tools, providers and permissions before launch. No implicit installation or builtin substitute. Use one parent top-level async workflow, stable task keys and descriptive labels. Inside it await runs.run dependencies; use await runs.all only for independent items and consume its ordered results. Omit child async:true when the next stage needs completed output: a dispatch receipt never satisfies acceptance. Track every promise through failure; no transition or cleanup while any remains unsettled.

## Testing strategy

Apply the approved strategy and tdd-pi defaults to each write assignment: critical auth/secrets, ownership, concurrency/isolation/settlement, migration/removal and reproducible behavior bugs require intended public-behavior RED, minimal GREEN and relevant negative/legacy regressions. Other features and behavior changes default to the same TDD loop; exceptions need a concrete reason and owner agreement unless task/project policy already approves them. Pure behavior-preserving refactors stay green on existing coverage and characterize uncertain legacy behavior. Nonbehavioral prose/manifests/mechanical wiring use focused postchecks without manufactured reds or prose-substring tests. An absent strategy uses these defaults and records selection in the existing brief/handoff; genuine classification conflicts or proposed exceptions need an owner decision. Use existing `critical-tdd` for test-first work, including the default behavioral tier, and `focused-postcheck` for eligible postchecks. This grants no extra checks or successor workers.

## Isolation and output

Read using-git-worktrees-pi before writer launch. Choose clean named-base native capture with exact prelaunch deletion grant OR coordinator-retained cwd when retention/private-LSP approval is needed. Each leaf has one isolated owner, its complete mandatory brief/native-state/project/skill reads, exact file boundary, expected source/base/output hashes, applicable host controls and stop conditions. Bind exclusive outputs through runtime output, not task prose alone. If write is unavailable return full content for runtime persistence; the parent reads saved bytes even when file-only mode returns a pointer.

Record source revision, stable keys, run/session/mission IDs, owners, output hashes and decisions in upstream native mission state and receipts, the sole task/execution authority. Leaves never claim unrelated work or mutate shared state. After compaction inspect latest status and read output bytes before a bounded same-protocol action. No model/provider/runtime fallback or competing ledger.

## Consume, verify delivery, review and integrate

Verify settled run status, actual readable hashes, structured acceptance and exact-byte review. Child completion, reports, structured output, verdicts, `outputReference`, and success prose settle only the child-output obligation. Before any dependent integration, review, validation, publication, or other successor, the coordinator independently applies the declared-target delivery barrier:

1. Read and hash every exact declared target from its authorized location.
2. Bind every target to its pre-run identity and required post-run change or deterministic postcondition.
3. Verify required syntax, structure, and task-specific semantics against actual target bytes.
4. Compare complete authorized path and source-status observations before/after for unauthorized additions, modifications, or deletions.
5. Compare report claims with actual target bytes and record divergence.

A missing target, unchanged target when change was required, malformed target, wrong-target write, report-target divergence, preidentity drift, or unauthorized sibling mutation creates blocking delivery evidence and zero dependent launches. Preserve the report, hashes, path observations, and unknown ownership state. Do not repair or broaden a child task while applying this gate, and do not create a generic delivery framework.

A blocked lane stops its dependents; independent work may continue only under its own grant. Settle and capture every writer before separately authorized serial integration. Integrate only after durable handoffs and passed declared-target records, then verify the integrated target delivery and run fresh aggregate checks. Only after those checks pass does the coordinator admit one independent aggregate reviewer of the exact integrated checkout. If integration is ungranted, aggregate review and acceptance remain pending.

The coordinator reads complete findings and deduplicates without dropping IDs, then dispositions at most one batched correction; unresolved blockers and required test/authority/evidence failures block. Clean final closure needs no spare wave. At the ceiling record correction hashes and parent verification, not invented rereview. Publication and discard remain separate. Capture failure, drift or unknown processes/ownership retains work. Report exact changed files, checks and limitations, not reviewer prose parsed as success.

Use installed workflow-research-pi for independent investigations and phase-separated workflow-implement-pi write/integrate/validate operations for implementation. Prefer inline work and parent-direct verification when suitable. For aggregate review, select one reviewer with workflow-peer-review-pi `reviewSelection`, record the approved policy in `reducedReviewEvidence`, and set `disposition:"parent"`. Earlier review needs a named changed safety/compatibility invariant or irreversible boundary with its acceptance point. No automatic per-task review/fix chain or successor admission; the cross-model peer review above is the one standing per-task pass, with its correction folded into the lane's next writer. Do not substitute an effort-specific generated orchestration. Native completion notifications replace polling; bounded bg_wait is only for runtimes without notification support.
