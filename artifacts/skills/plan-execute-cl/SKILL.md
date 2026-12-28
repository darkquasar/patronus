---
name: plan-execute-cl
description: Use when you have a written implementation plan, or a ticket tracker (tk, Jira, Linear, GitHub issues) holding ordered tasks, to execute serially or as parallel-ready tasks, in one coordinator session or across successive coordinator sessions
---

# Plan Execute

Execute a written plan or an ordered ticket set. The coordinator chooses the execution
mode by ownership, risk and context needs, and the level by the size of the work.
SDD uses fresh implementer leaves, not automatic per-task reviewers; the cross-model
peer review in [peer-review.md](peer-review.md) is the one standing per-task pass.

**Announce at start:** "I'm using the plan-execute-cl skill to implement this plan."

## Where this sits

The coordinator, not the plan reviewer, makes one plan-level choice:

- **parallel-ready** when the accepted execution graph has at least two candidate
  tasks with disjoint owned paths and isolated roots are available. Mixed graphs use
  this arm; a serial section is one ready task at a time. Read
  [Parallel-ready tasks](#parallel-ready-tasks).
- **serial** otherwise: shared files or ordered tasks. This is today's route, and
  inside it this skill forks again, on proportionality.

Valid existing grants remain valid within scope. One serial integration, fresh
composed checks and one aggregate review follow for the whole plan in both arms.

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
  level: L1 one coordinator | L2 master relays coordinators (levels.md)  [Step 4]
  peer review per milestone and task end, when available (peer-review.md)
```

Both serial modes end with an independent whole-branch review. That is what makes two modes
enough: there is no "solo but reviewed" gap to fill, because solo is already reviewed at
the end. The work source and the level wrap the arm and mode; they do not change them.

## Step 1: Load the work source

Read the plan file, or, when the owner points at a ticket tracker instead, read
[tickets.md](tickets.md) and derive the execution graph from the tickets; the tracker
is then the sole progress authority. Review the source critically and identify
questions or concerns about it before deciding how to run it. If you find concerns,
raise them with your human partner before starting.

## Step 2: Resolve the mode

First record the arm, serial or parallel-ready, from the plan's actual ownership and
`start:`/`join:` dependencies (see [Where this sits](#where-this-sits)). An explicit
user request for serial execution wins; a request for parallel execution cannot
override overlapping paths or missing isolated roots. The parallel-ready arm skips
the rules below except the named-invariant boundary review rule after the hard triggers.

In the serial arm, apply these rules **in order**. The first one that fires decides.

**Rule 1: an explicit user mode request wins outright.** If the invocation names a mode,
use it and skip the assessment entirely. There is no flag to parse: match on the mode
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
- a named safety/compatibility invariant with uncertain verification before dependent
  consumption, or a named irreversible acceptance boundary

Weak tests, framework use, several consumers or task count alone do not create an
earlier review gate. A hard execution trigger selects fresh context; it does not
admit a task reviewer. Earlier review requires the named changed invariant or
irreversible boundary, and never replaces aggregate review.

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

Cite the plan sections that drove the decision, by task number or heading. Every citation
must point at a section that exists and must actually support the trigger it is named
for. A record whose citation does not hold up is a gate failure, not a valid record: go
back to Step 2 and score the plan again.

When Rule 1 fired, say so:

```
Arm: serial
Mode: solo (requested)
Mode assessment skipped: you asked for solo. Safety and aggregate review remain.
Note: this plan has a hard trigger (Task 2 expands file permissions). Proceeding solo.
Proceeding.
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

- **L1:** this session coordinates with subagent leaves. Today's default.
- **L2:** this session becomes a thin master that launches successive coordinator
  sessions, one at a time, each running L1 from a written kickoff file.

Estimate this coordinator's context, replacing each default with numbers measured on
this repo (prior runs, or the first task) when you have them:

```
40k base + 15k per writer step (brief, short report, inspection, progress note)
  + 8k per peer review + 30k per review/correction cycle
```

Count writer steps, not tasks: a task whose expected worker context exceeds the
writer target in levels.md splits into several steps. Compare the estimate with the
handoff line in [levels.md](levels.md): the auto-compact window minus 60k, or 340k
when the window is unknown on a 1M-context model and 140k on a 200k one.

- Recommend **L1** when the estimate fits one coordinator, or the owner is present
  and at most one manual handoff is expected.
- Recommend **L2** when two or more handoffs are expected, or any handoff falls in an
  unattended run, and the host passes the L2 check in levels.md. Read levels.md
  first, so the settings you propose are concrete. Propose a handoff cap of the
  expected handoffs plus one, and at least 4.
- When L2 is unavailable on this host, recommend L1 with manual handoffs and say why.
- When the current permission mode would stall an unattended run on prompts, say
  so and name the narrower unattended options in levels.md; changing it is the
  owner's choice.

```
Level recommendation: L2
Size: 14 tasks, 6 of them split in two writer steps (20 steps, so 6 milestone and
  14 task-end peer reviews), 1 review cycle per wave over 3 waves: ~590k against
  a 340k line, so 2 coordinator sessions and 1 handoff
Wall clock: ~12 h, overnight
Why: at L1 the run stops at that handoff with nobody to start the successor
Settings: permission mode manual (yours; prompts would stall, auto or dontAsk
  plus an allow list avoids that), handoff cap 4, writer target 150k, 2 building
  lanes, disk floor 20 GiB, Codex peer review per milestone and task end (available)
Reply "L1" or "L2", with any setting change. Waiting.
```

Wait for the owner's choice. Continue without waiting only when the invocation
already names a level, or explicitly leaves the setup or level to you ("use
whatever setup you think best"); then record `Level: <L> (delegated)` and proceed.
Urgency alone ("just get going", "go ahead") names neither. Delegation never
broadens the permission mode or the peer-review granularity, and it does not cover
launching L2 into a mode that would stall on prompts: then send the recommendation
and wait for the owner's mode choice. At L2, write
`kickoff-1.md` and launch per levels.md; the master does no task work.

## Step 5: Load the sidecar and run it

- serial `sdd` → read [sdd.md](sdd.md) and follow it.
- serial `solo` → read [solo.md](solo.md) and follow it.
- parallel-ready → follow [Parallel-ready tasks](#parallel-ready-tasks); load neither
  sidecar.

Read one. The mode you did not choose does not enter your context.

In every arm and mode, read [peer-review.md](peer-review.md) at the first milestone or
task end, and follow the guardrails in [levels.md](levels.md) once the run is
unattended or a writer is expected to exceed ~100k tokens.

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
  requesting-code-review-cl and ../requesting-code-review-cl/code-reviewer.md, with
  at most one batched correction.
- **No usable split:** return to plan-writing-cl for a plan revision under existing
  revision authority. Do not decompose ad hoc at execution time.
- **CLI supervisor:** `{skillsDir}/isolated-writer-supervisor/SKILL.md` only by
  explicit user choice, never as a native fallback.

Record spec-to-file traceability with [PROVENANCE-GUIDE.md](PROVENANCE-GUIDE.md).

## Integration

- **plan-writing-cl** — creates the accepted plan this skill executes.
- **plan-review-cl** — the independent plan-review subject; the coordinator chooses execution mode.
- **requesting-code-review-cl** — ships the `code-reviewer.md` prompt every arm uses for
  the final whole-branch review. The `requires:` edge installs it alongside this skill.
- **dispatching-parallel-subagents**, **using-git-worktrees** — the shared dispatcher and
  root preparation for the parallel-ready arm, installed through `requires:`.
- **finishing-a-development-branch-cl** — consumes the accepted aggregate evidence within its separate grant.

Only the coordinator admits leaves and successors. No mandatory numerical root
budgets, per-task reviewer chains or automatic model escalation. Use the sole
selected progress authority. In the serial arm, read the chosen sidecar's bounded
correction, settlement, TDD and aggregate acceptance contract; parallel-ready writers
keep their briefed tdd-cl strategy. Explicit solo does not waive those safety and
review obligations.
