# Levels and guardrails (OpenCode)

Read this on the SKILL.md level-step triggers. **L2 is unavailable on this host:**
no OpenCode mechanism for one session to launch, watch and relay successive
coordinator sessions has been verified. L1 runs with manual handoffs when the work
outgrows one coordinator. When handoffs are expected, the recommendation adds
their count, the pause each causes and concrete settings from the table below.

```
  +-------------+  native subagents  +--------+
  | coordinator | =================> | leaves |
  +-------------+                    +--------+
        |  ~> kickoff-<N+1>.md + start command
        v
  +-------+   starts   +-----------------+
  | owner | =========> | coordinator N+1 |
  +-------+            +-----------------+
```

## Guardrails (OpenCode)

| Setting | Default |
|---|---|
| Writer brief | "aim under ~150k tokens"; at ~60% with work left: commit green or save a WIP patch, write a handoff note, return PARTIAL |
| Writer stop | only through the host's own subagent controls; keep the brief target well below any stop; keep partial evidence |
| Native subagents | depth 1; leaves do not spawn subagents |
| Building lanes | 2; one heavy job (full suite, integration build) at a time under one `flock` lock; read-only reviews may run in parallel |
| Disk floor | larger of 15% free or 20 GiB, checked before each launch and composed check |
| Build caches | one per lane or serialized builds; clean only this run's, under the lock |
| Test runs | always under `timeout` |
| Permissions | the owner's; when they would stall an unattended run on prompts, say so and the owner chooses; a denied action blocks its lane and is an owner item |
| Handoff cap M | propose expected handoffs + 1, at least 4; the recorded level choice binds |
| Active coordinators | exactly 1; the owner starts the next only after the previous one stopped |

- Writer modes (isolated implementer, parallel-ready) delegate all task work;
  coordinators read ~30-line reports, `git status`/`log` and log tails, not source
  or long logs, except what a decision or required verification needs. Serial lead mode implements, reading the same short output.
- Record `cmd > log 2>&1; echo "EXIT $?" >> log`; trust only the `EXIT` line.
- Wait on the subagent result, a result file or a lock, never a `pgrep -f`
  pattern that matches the waiting shell.
- Name a required first step as step 1 and require it in the report.

## Manual handoff

At its handoff line a coordinator stops admitting, settles workers, records results
in the progress authority, writes `kickoff-<N+1>.md` (schema below) in a run
directory outside the checkout, and gives the owner a one-line instruction: start a
new OpenCode session told "Read <run-dir>/kickoff-<N+1>.md and follow it. You are
coordinator <N+1>, handoff <k> of <M>." It never launches the successor itself. At
handoff k = M it writes a final report instead.

Owner questions while the owner is away become open items in the progress
authority; work they do not block continues.

## Kickoff file

```
# Kickoff: <run> coordinator <N> (handoff <k> of <M>)
Written <date> by coordinator <N-1>.
Overrides (newest first): <dated mid-run setting changes>
## Owner rules (binding; pass on verbatim)
## Authority: progress authority + open-work query (or "interim authority: this
   file" while tracker writes are pending); level/arm/mode record; run dir
## State: root, branch, base, head; per lane: last peer-reviewed base, head, patch;
   live workers: none; evidence paths; residual findings and dispositions
## Next: ordered ready items, each with why it is ready
## Open owner items (non-blocking unless marked)
## Facts and machine lessons
## Settings: permissions, handoff line, writer budgets, M, disk floor, lanes,
   peer reviewer, model and granularity
```

State is a pointer (head SHA, tracker query, record path), not a status copy,
unless the kickoff is the interim authority (tickets.md). A mid-run change from
the owner is prepended to the active kickoff's overrides, so a coordinator resuming
after compaction sees it.

## Stop

On the owner's word the coordinator launches nothing further, stops admitting,
settles its leaves through the host's subagent controls (partial evidence kept),
writes a kickoff marked "stopped by owner" and stops. A coordinator that ended
without a kickoff, or was forced to stop, has unknown state: reconcile actual source
and worker state before resuming or trusting any handoff.

## Owner decisions

Level or permissions; raising M or budgets; Critical/Major unresolved after the one
correction; Medium residuals; interface or invariant changes; push, PR, merge, tag,
release; destructive cleanup (branches, worktrees, caches the run did not create);
installs, logins, auth; a coordinator stopped without a kickoff; a stuck session.
