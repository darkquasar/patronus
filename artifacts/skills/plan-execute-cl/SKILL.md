---
name: plan-execute-cl
description: Use when you have a written implementation plan, or a ticket tracker (tk, Jira, Linear, GitHub issues) holding ordered tasks, to execute serially or as parallel-ready tasks, in one coordinator session or across successive coordinator sessions
---

# Plan Execute

Execute a written plan or an ordered ticket set. The coordinator chooses the arm and
mode by ownership, risk and context needs, and the level by the size of the work.
SDD uses fresh implementer leaves, not automatic per-task reviewers; the Step 5
cross-model peer review is the one standing per-task pass.

**Announce at start:** "I'm using the plan-execute-cl skill to implement this plan."

## Where this sits

The coordinator, not the plan reviewer, makes one plan-level choice:

- **parallel-ready** when the accepted execution graph has at least two candidate
  tasks with disjoint owned paths and isolated roots are available. Mixed graphs use
  this arm, running a serial section one ready task at a time. See
  [Parallel-ready tasks](#parallel-ready-tasks).
- **serial** otherwise (shared files or ordered tasks), which forks again on
  proportionality.

Valid existing grants remain valid within scope. Both arms end with one serial
integration, fresh composed checks and one aggregate review for the whole plan, so
solo has no "unreviewed" gap.

```
  plan file | ticket tracker (tickets.md)                      [Step 1]
  |
  plan-execute-cl
  |
  +-- parallel-ready --> ## Parallel-ready tasks
  +-- serial
      +-- hard trigger, or 2+ soft signals with 2+ implementation tasks --> sdd.md
      +-- otherwise                                                      --> solo.md
  |
  level: L1 one coordinator | L2 master relays coordinators            [Step 4]
  peer review per milestone and task end, when available               [Step 5]
```

The work source and the level wrap the arm and mode; they do not change them.

## Step 1: Load the work source

Read the plan file, or, when the owner points at a ticket tracker instead, read
[tickets.md](tickets.md) and derive the execution graph from the tickets; the tracker
is then the sole progress authority. Review the source critically and raise any
questions or concerns with your human partner before starting.

## Step 2: Resolve the mode

First record the arm from the plan's actual ownership and `start:`/`join:`
dependencies. An explicit request for serial execution wins; a request for parallel
execution cannot override overlapping paths or missing isolated roots. The
parallel-ready arm skips the rules below except the named-invariant boundary review
rule after the hard triggers.

In the serial arm, apply these rules **in order**. The first one that fires decides.

**Rule 1: an explicit user mode request wins outright.** If the invocation names a mode
("execute this plan solo", "run it in sdd mode", "just do it solo"), use it and skip
the assessment. Match the user's actual words; there is no flag. The record says the
mode was requested, not assessed.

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
- a named safety/compatibility invariant with uncertain verification before dependent
  consumption, or a named irreversible acceptance boundary

A hard trigger selects fresh context, not a task reviewer. An earlier review needs a
named changed invariant or irreversible boundary (weak tests, framework use, several
consumers or task count do not qualify) and never replaces aggregate review.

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

## Step 3: Emit the decision record

State the choice, then continue. Do not stop for an answer about the mode: an
unattended run would stall at the prompt. The level in Step 4 is the one pre-launch
question.

```
Arm: serial
Mode: sdd
Hard triggers: Task 3 alters the persisted lockfile format (compatibility contract)
Soft signals: none needed
Proceeding. Say "run this solo" to override.
```

Cite the plan sections (task number or heading) that drove the decision. Each
citation must exist and support its trigger; one that does not is a gate failure:
go back to Step 2 and score the plan again.

When Rule 1 fired, say so:

```
Arm: serial
Mode: solo (requested)
Mode assessment skipped: you asked for solo. Safety and aggregate review remain.
Note: this plan has a hard trigger (Task 2 expands file permissions). Proceeding solo.
```

In the parallel-ready arm, cite the graph that makes two tasks ready together:

```
Arm: parallel-ready
Graph: H1, H2, H4 have start: H0 and disjoint owned paths; H3 has start: H1, H2
Proceeding. Say "run this serially" to override.
```

The record names one arm, and in the serial arm one mode, for the whole plan. There
is no per-task mode switching.

## Step 4: Recommend the level and wait

**L1:** this session coordinates subagent leaves (the default). **L2:** this session
is a thin master, doing no task work, that launches one coordinator session at a
time, each running L1 from a kickoff file.

Estimate this coordinator's context, with numbers measured on this repo (prior runs,
the first task) when you have them:

```
40k base + 15k per writer step (brief, short report, inspection, progress note)
  + 8k per peer review + 30k per review/correction cycle
```

Count writer steps, not tasks: one numbered step per writer, and a task expected to
exceed the writer target (~150k) splits into several. In solo there are no writers:
add each task's expected implementation context instead, and when one task alone
would pass ~100k say so and offer sdd. Run the peer-review predicate from Step 5
once now for the Settings line. The **handoff line** is the
auto-compact window minus 60k (about 340k on the ~400k default for 1M-context
models, 140k on 200k windows); the owner's number wins.

- **L1** when the estimate fits under the line, or the owner is present and at most
  one manual handoff is expected.
- **L2** when two or more handoffs are expected, or any falls in an unattended run,
  and the host passes the L2 check in levels.md. Otherwise recommend L1 with manual
  handoffs and say why.

Read [levels.md](levels.md) only to recommend L2, when the owner chooses L2, before
an unattended run, at a handoff line, or before admitting a writer expected to exceed
~100k tokens.

```
Level recommendation: L1
Size: 5 tasks, 5 writer steps, 5 task-end peer reviews, 1 review cycle:
  ~185k against a 340k line, no handoff
Settings: permission mode yours, Codex peer review per task end (available)
Reply "L1" or "L2", with any setting change. Waiting.
```

Wait for the owner's choice, unless the invocation names a level or explicitly
leaves the setup or level to you ("use whatever setup you think best"): then record
`Level: <L> (delegated)` and proceed. Urgency ("just get going", "go ahead") is not
delegation. Delegation never broadens the permission mode or the peer-review
granularity, and never covers launching L2 into a mode that would stall on prompts:
send the recommendation and wait for the mode choice. An owner choice of L2, after
any recommendation, passes the levels.md L2 check and permission rule before the
first launch; if either fails, say so and wait. The owner may coarsen peer
review (for example per wave) in the level record.

## Step 5: Load the sidecar and run it

- serial `sdd` → read [sdd.md](sdd.md) and follow it.
- serial `solo` → read [solo.md](solo.md) and follow it.
- parallel-ready → follow [Parallel-ready tasks](#parallel-ready-tasks); load neither
  sidecar.

Read one; the other mode does not enter your context. The Step 4 levels.md triggers
hold for the whole run.

### Peer review gate

Each **task end** (a task's or ticket's accepted patch) and **milestone** (a settled
writer step leaving a green commit inside a larger task) is one subject; a one-step
task has one, at its end. At every subject run:

```
command -v codex >/dev/null && codex login status < /dev/null > /dev/null 2>&1
```

- **Exit 0:** at the first such subject read [peer-review.md](peer-review.md); follow
  it for each available subject.
- **Otherwise, or the review times out or crashes:** record `peer review
  unavailable: <reason>` (codex missing, login status exit N, timeout, crash) in the
  progress authority and continue with the existing gates. Never run `codex login`,
  hold dependent work, or call a same-model review a peer review. Keep each lane's
  last peer-reviewed base, head and patch identity, advanced only after a complete
  review; its next available review
  starts there. Under a standing owner requirement for peer review, tell the owner
  once, at the first unavailable subject, without waiting; otherwise name the gap
  and the fix (`codex login`) once in the final report. If the reviewer never
  returned, offer one catch-up review of the unreviewed range before merge.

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
  requesting-code-review-cl and ../requesting-code-review-cl/code-reviewer.md, with
  at most one batched correction.
- **No usable split:** return to plan-writing-cl for a revision under existing
  authority; never decompose ad hoc.
- **CLI supervisor:** `{skillsDir}/isolated-writer-supervisor/SKILL.md` only by
  explicit user choice, never as a native fallback.

Record spec-to-file traceability with [PROVENANCE-GUIDE.md](PROVENANCE-GUIDE.md).

## Integration

plan-writing-cl writes the accepted plan and plan-review-cl reviews it; the
coordinator chooses the mode. requesting-code-review-cl ships the `code-reviewer.md`
prompt for the final whole-branch review, and dispatching-parallel-subagents and
using-git-worktrees serve the parallel-ready arm; all three install through
`requires:`. finishing-a-development-branch-cl consumes the accepted aggregate
evidence within its separate grant.

Only the coordinator admits leaves and successors. No mandatory numerical root
budgets, per-task reviewer chains or automatic model escalation. Use the sole
selected progress authority. In the serial arm, read the chosen sidecar's bounded
correction, settlement, TDD and aggregate acceptance contract; parallel-ready writers
keep their briefed tdd-cl strategy. Explicit solo does not waive those safety and
review obligations.
