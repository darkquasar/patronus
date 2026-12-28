# Execution levels and guardrails (OpenCode)

Read this before recommending a level, before any unattended run, and when a
coordinator nears its handoff line. **L2 is unavailable on this host:** no
OpenCode mechanism for one session to launch, watch and relay successive
coordinator sessions has been verified. Recommend L1, with manual handoffs when
the work outgrows one coordinator: the coordinator writes the kickoff file and
gives the owner the start command.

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

## Recommend the level

Estimate this coordinator's context, replacing each default with numbers measured
on this repo (prior runs, or the first task) when you have them:

```
40k base + 15k per writer step (brief, short report, inspection, progress note)
  + 8k per peer review + 30k per review/correction cycle
```

Count writer steps, not tasks: a task whose expected worker context exceeds the
writer target splits into several steps. Compare the estimate with the handoff
line and count the expected manual handoffs.

- Recommend **L1** always, and say why L2 is unavailable.
- When two or more handoffs are expected, or a handoff would fall while the owner
  is away, say so: the run pauses at that handoff until the owner starts the
  successor. Propose a handoff cap of the expected handoffs plus one, and at least 4.
- When the current permission settings would stall an unattended run on prompts,
  say so; changing them is the owner's choice.

```
Level recommendation: L1 (L2 unavailable on OpenCode: no verified session relay)
Size: 14 tasks, 20 writer steps, 3 review cycles, peer review per task end:
  ~550k against a 140k line, 3 manual handoffs
Why: each handoff pauses until you start the successor with the command I give
Settings: permission settings yours, handoff cap 4, writer target 150k, 2
  building lanes, disk floor 20 GiB, peer reviewer @<your reviewer> on <model>
  (configured) or unavailable
Reply "L1", with any setting change. Waiting.
```

## Guardrails

| Setting | Default | Notes |
|---|---|---|
| Coordinator handoff line | the owner's number | otherwise 60k below the host's compaction point, or 140k when that is unknown |
| Writer brief target | "aim under ~150k tokens" | at ~60% of target with work left: commit what is green or save a WIP patch, write the handoff note, return PARTIAL |
| Writer stop | only through the host's own subagent controls | keep the brief target well below any stop; preserve partial evidence |
| Native subagents | depth 1 | leaves do not spawn subagents |
| Building lanes | 2 at most; 1 heavy job (full suite, integration build) at a time | serialize heavy jobs under one lock (`flock`); read-only reviews may run in parallel |
| Disk floor | larger of 15% free or 20 GiB | check before each launch and before composed checks; clean only caches this run created, under the lock |
| Test runs | always under `timeout` | a hung test holding the lock stalls every lane |
| Handoff cap M | 4 coordinator handoffs | raising M is an owner decision |
| Active coordinators | exactly 1 | the owner starts the next only after the previous one stopped |

- **In sdd and parallel-ready runs (writer modes) coordinators delegate all task
  work.** They read short reports (about 30 lines), `git status`/`git log` and the
  tail of check logs, not source or long logs. In serial lead mode the coordinator
  implements, but still reads only short check output.
- **Exit codes:** `cmd > log 2>&1; echo "EXIT $?" >> log`, then read the `EXIT`
  line. Never infer green from text.
- **Waiters:** wait on the subagent result, a result file or a lock. Never loop on
  `pgrep -f '<pattern>'` where the pattern matches the waiting shell itself.
- **Make first steps hard.** Name a required step as step 1 and require it in the report.
- **Manual handoff:** at the handoff line, stop admitting, settle workers, record
  results in the progress authority, write `kickoff-<N+1>.md` (schema below) in a
  run directory outside the checkout, and give the owner the one-line instruction
  to start the successor: a new OpenCode session told "Read <run-dir>/kickoff-<N+1>.md
  and follow it. You are coordinator <N+1>, handoff <k> of <M>." Do not launch it
  yourself. At handoff k = M write a final report instead.
- **Owner questions** while the owner is away become open items in the progress
  authority. Work they do not block continues.

## Kickoff file

```
# Kickoff: <run> coordinator <N> (handoff <k> of <M>)
Written <date> by coordinator <N-1>.
Overrides (newest first): <dated lines; settings changed mid-run go here>
## Owner rules (binding; pass on verbatim)
## Authority and records: progress authority + query for open work (or "interim
   progress authority: this handoff" while tracker write access is pending); level/arm/mode record; run dir
## State: root, branch, base, head; per lane, the last peer-reviewed base, head and patch identity;
   live workers: none; retained evidence paths; residual findings and dispositions
## Next: ordered ready items, each with why it is ready
## Open owner items (non-blocking unless marked)
## Facts and machine lessons
## Settings: permission settings, handoff line, writer budgets, handoff cap M,
   disk floor, building lanes, peer reviewer and model
```

State is a pointer (head SHA, tracker query, record path), not a second status
list, except while the handoff is the interim progress authority (see tickets.md). A mid-run setting change from the owner is prepended to the active kickoff's
overrides, so a coordinator resuming after compaction sees it.

## Stopping safely

The owner says stop: the coordinator stops admitting, settles its leaves (partial
evidence kept), writes a kickoff marked "stopped by owner" and stops. A
coordinator that ended without a kickoff has unknown state: the next run inspects
actual source before trusting any handoff.

## Owner decisions (never automatic)

Changing the level or permission settings; raising the handoff cap or budgets;
unresolved Critical/Major after the one correction; accepting Medium residuals;
interface or invariant changes; push, PR, merge, tag or release; destructive
cleanup (branches, worktrees, caches the run did not create); installs, logins
and auth; a coordinator that stopped without a kickoff; a stuck session.
