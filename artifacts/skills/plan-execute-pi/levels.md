# Guardrails and the L1 handoff

Read this on the SKILL.md level triggers: when a handoff is expected, before an unattended run, at a handoff line, or before admitting a writer expected to exceed ~100k tokens. The estimate, handoff line, wait rule and level record stay in SKILL.md. L2 is not qualified on Pi, so every run is L1 with native handoffs.

## Guardrails

| Setting | Pi default |
|---|---|
| Writer brief | "aim under ~150k tokens"; at ~60% with work left: commit green or save a WIP patch, write a handoff note, return PARTIAL |
| Writer steps | one numbered step per writer; expect a fresh writer every 2-3 steps on large tasks |
| Writer stop | the parent run `timeoutMs`; native timeout/stop keeps partial receipts and uncertain worktree ownership, and a stop never permits deletion |
| Lanes, RAM, heavy jobs | plan-execute-parallel-pi Admission: its RAM reserve, expensive-job floor, lightweight-lane start and one expensive job under the project lock govern; no second set |
| Disk floor | larger of 15% free or 20 GiB, checked before each writer launch and composed check |
| Build caches | one per lane or serialized builds; clean only this run's build caches |
| Test runs | always under `timeout`; a hung test holding the lock stalls every lane |
| Handoff cap M | propose expected handoffs + 1, at least 4; the recorded level choice binds; at k = M settle every run and return a final partial report instead of a handoff |
| Active coordinators | exactly 1; a successor starts only after this one settled every run |

- Writer modes (sdd, parallel) delegate all task work; coordinators read ~30-line reports, `git status`/`log`, native status and log tails, not source, plans or long logs, except what a decision, required verification or the delivery barrier needs. Inline solo implements, reading the same short output.
- Record `cmd > log 2>&1; echo "EXIT $?" >> log`; trust only the `EXIT` line.
- Await native completion notifications; bounded `bg_wait` only for runtimes without them. Never loop on a `pgrep -f` pattern that matches the waiting shell.
- Name a required first step as step 1 and require it in the report.

## Handoff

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

At its handoff line the coordinator stops admitting, settles every run and promise, records results and references in native mission state (reference notes in the tracker when it is the work source), writes the handoff file below outside the checkout, gives the owner a one-line command that starts the successor, and stops. It never launches the successor. The successor reads the handoff, reconciles native state and actual source, and continues under the inherited mode record.

```
# Handoff: <run> coordinator <N> -> <N+1> (handoff <k> of <M>)
Written <date> by coordinator <N>.
Overrides (newest first): <dated mid-run setting changes>
## Owner rules (binding; pass on verbatim)
## Authority: native mission/run IDs; tracker query for open work (if any);
   level, mode and engine record
## State: root, branch, base, head; per lane: last peer-reviewed base, head, patch;
   live runs: none; evidence paths; residual findings and dispositions
## Next: ordered ready items, each with why it is ready
## Open owner items (non-blocking unless marked)
## Facts and machine lessons
## Settings: handoff line, M, writer target, lanes, disk floor, peer-review engine
   and granularity
```

State is a pointer (mission IDs, head SHA, tracker query), not a second status list. A mid-run change is prepended to the overrides and recorded in native state, so a coordinator resuming after compaction sees it.

## Stop

On the owner's word the coordinator admits and launches nothing further, settles leaves (native stop after a grace period, partial evidence kept), records native state, writes a handoff marked "stopped by owner" and stops. Runs whose settlement or ownership is unknown are recorded as unknown; after any forced stop, reconcile actual source and worker state before trusting the handoff or resuming.

## Owner decisions

Level, permissions or grants; raising M, budgets or the handoff line; Critical/Major unresolved after the one correction; Medium residuals; interface or invariant changes; push, PR, merge, tag, release; destructive cleanup (branches, worktrees, caches the run did not create); installs, logins, auth; a coordinator stopped without a handoff; a stuck run.
