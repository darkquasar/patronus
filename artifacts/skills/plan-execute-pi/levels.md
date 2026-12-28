# Execution level, guardrails and handoff

Read this before the level recommendation, before any unattended run, and when the coordinator nears its handoff line.

- **L1:** this session coordinates; leaves run through pi-subagents. Native mission/run state carries the run across a handoff: a successor coordinator session resumes from it.
- **L2** (a thin master relaying successive coordinator sessions) is **not qualified on Pi**: there is no verified session relay. Always recommend L1. If the owner asks for L2, say it is unqualified here and wait for the reply; do not improvise a relay from background shells.

```
  +---------------+   pi-subagents    +--------+
  | coordinator N | ================> | leaves |
  +---------------+                   +--------+
     |  handoff line: settle runs, record native state, write handoff
     v
  +---------------+   owner starts it; reads handoff + native mission state
  | coordinator   |   ~> resumes ready work (one active coordinator)
  | N+1           |
  +---------------+
```

## Estimate and recommendation

Estimate this coordinator's context, replacing each default with numbers measured on this repo (prior runs, or the first task) when you have them:

```
40k base + 15k per writer step (brief, short report, inspection, native-state note)
  + 8k per peer review + 30k per review/correction cycle
```

Count writer steps, not tasks: a task whose expected worker context exceeds the writer target splits into several steps. The **handoff line** is the owner's number; otherwise the host's compaction point minus 60k when known; when unknown, say so and propose a number. Divide the estimate by the line to get the expected handoffs.

```
Level recommendation: L1 (L2 is not qualified on Pi)
Size: 14 tasks, 6 split in two writer steps (20 steps), 1 review cycle per wave over
  3 waves, peer review per task end: ~550k against a 340k line, 2 handoffs
Wall clock: ~12 h, overnight
Handoffs: native mission state + handoff file; the owner starts each successor
Settings: handoff line 340k, handoff cap 4, writer target 150k, 2 lightweight lanes, disk floor 20 GiB,
  peer review codex-exec per task end (available)
Reply "L1" with any setting change. Waiting.
```

Ask through `contact_supervisor need_decision` and wait for the actual reply. Continue without waiting only when the invocation already names L1, or explicitly leaves the setup or level to you ("use whatever setup you think best"); then record `Level: L1 (delegated)` and proceed. Urgency alone ("just get going", "go ahead") names neither. Delegation never broadens permissions, grants or the peer-review granularity. With handoffs expected in an unattended run, say plainly that the run pauses at the first handoff until the owner starts the successor.

## Guardrails

| Setting | Default | Notes |
|---|---|---|
| Writer brief target | "aim under ~150k tokens" | at ~60% of target with work left: commit what is green or save a WIP patch, write the handoff note, return PARTIAL |
| Writer stop | the parent run `timeoutMs` | native timeout/stop retains partial receipts and uncertain worktree ownership; never treat stop as permission to delete |
| Writer steps | one numbered step per writer | expect a fresh writer every 2-3 steps on large tasks |
| Lanes, RAM, heavy jobs | plan-execute-parallel-pi Admission | its RAM reserve, expensive-job floor, lightweight-lane start and one expensive job under the project lock govern; no second set |
| Disk floor | larger of 15% free or 20 GiB | check before each writer launch and before composed checks; give each lane its own build cache or serialize builds; clean only caches this run created |
| Test runs | always under `timeout` | a hung test holding the lock stalls every lane |
| Handoff cap M | expected handoffs plus one, at least 4 | raising M is an owner decision; at handoff k = M settle every run and return a final partial report instead of a handoff |
| Active coordinators | exactly 1 | the successor starts only after this one settled every run |

- **In sdd and parallel runs (writer modes) coordinators delegate task work.** In solo (inline) mode the coordinator implements, but still reads only short check output. Delegating coordinators read short reports (about 30 lines; detail goes in a handoff note), `git status`/`git log`, native status and the tail of check logs. They do not read source, plans or long logs beyond what a decision needs.
- **Exit codes:** `cmd > log 2>&1; echo "EXIT $?" >> log`, then read the `EXIT` line. Never infer green from text.
- **Waiters:** await native completion notifications; bounded `bg_wait` only for runtimes without them. Never loop on `pgrep -f '<pattern>'` where the pattern matches the waiting shell's own command line.
- **Make first steps hard.** A step the brief calls "advised" gets skipped; name it as step 1 and require it in the report.

## Handoff

At the handoff line stop admitting, settle every run and promise, record results and references in native mission state (and reference notes in the tracker when it is the work source), write the handoff file below outside the checkout, and tell the owner how to start the successor. Do not launch it yourself. The successor reads the handoff, reconciles native state and actual source, and continues under the inherited mode record.

```
# Handoff: <run> coordinator <N> -> <N+1> (handoff <k> of <M>)
Written <date> by coordinator <N>.
Overrides (newest first): <dated lines; settings changed mid-run go here>
## Owner rules (binding; pass on verbatim)
## Authority: native mission/run IDs; tracker query for open work (if any); mode and level record
## State: root, branch, base, head; per lane, the last peer-reviewed base, head and patch identity;
   live runs: none; retained evidence paths; residual findings and dispositions
## Next: ordered ready items, each with why it is ready
## Open owner items (non-blocking unless marked)
## Facts and machine lessons
## Settings: handoff line, handoff cap M, writer target, lanes, disk floor, peer-review engine and granularity
```

State is a pointer (mission IDs, head SHA, tracker query), not a second status list. A mid-run setting change is prepended to the overrides and recorded in native state, so a coordinator resuming after compaction sees it.

## Stopping safely

When the owner says stop, stop admitting, settle leaves (native stop after a grace period, partial evidence kept), record native state, write a handoff marked "stopped by owner" and stop. Runs whose settlement or ownership is unknown are recorded as unknown, so the next session inspects actual source before trusting the handoff.

## Owner decisions (never automatic)

Changing the level, permissions or grants; raising budgets or the handoff line; unresolved Critical/Major after the one correction; accepting Medium residuals; interface or invariant changes; push, PR, merge, tag or release; destructive cleanup (branches, worktrees, caches the run did not create); installs, logins and auth; a coordinator that stopped without a handoff; a stuck run.
