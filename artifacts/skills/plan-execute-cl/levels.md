# Levels, guardrails and the L2 relay

Read this on the SKILL.md Step 4 triggers. Claude Code facts checked for CLI
2.1.319. An L2 recommendation adds the handoff count, wall clock, why L1 would stall,
and concrete settings from the table below, including the permission mode.

## Guardrails

| Setting | Default |
|---|---|
| Writer brief | "aim under ~150k tokens"; at ~60% with work left: commit green or save a WIP patch, write a handoff note, return PARTIAL |
| Writer nudge / stop | ~180k (SendMessage) / ~250k (TaskStop); keep the brief target well below the stop; keep partial evidence |
| Building lanes | 2; one heavy job (full suite, integration build) at a time under one `flock` lock; read-only reviews may run in parallel |
| Disk floor | larger of 15% free or 20 GiB, checked before each launch and composed check |
| Build caches | one per lane or serialized builds; clean only this run's, under the lock |
| Test runs | always under `timeout` |
| Handoff cap M (L2) | propose expected handoffs + 1, at least 4; the recorded level choice binds; master relays do not count |

- Writer modes delegate all task work; coordinators read ~30-line reports,
  `git status`/`log` and log tails, not source, plans or long logs, except what
  a decision or required verification needs. Solo implements, reading the same
  short output.
- Record `cmd > log 2>&1; echo "EXIT $?" >> log`; trust only the `EXIT` line.
- Wait on a notification, file, lock or session state, never on a `pgrep -f`
  pattern that matches the waiting shell.
- Name a required first step as step 1 and require it in the report.

## Handoff (both levels)

At its handoff line a coordinator stops admitting, settles leaves, records results
in the progress authority, writes `kickoff-<N+1>.md` (schema below) in a run directory
outside the checkout, and stops; it never launches its successor. At L1 it gives the owner a
one-line command that starts the successor; at L2 it replies `HANDOFF
kickoff-<N+1> ready`, or at k = M writes a final report instead.

## L2 check

`claude --help` lists `--bg` and `-n`, and this session has `SendMessage` and
`ListAgents`; record the version. Otherwise L2 is unavailable.

## L2 roles

- **Master:** a main session (only those can subscribe to idle notices), no task
  work; reads kickoffs, the progress authority's summary and session tails. Near
  ~200k tokens it writes a master kickoff (active child, run directory, watch
  state), launches `claude --bg -n <run>-m<k> --permission-mode <own mode> "Read
  <run-dir>/master-kickoff-<k>.md and resume watching <run>-cN."` with its own
  tool restrictions, and exits; the successor re-subscribes and restarts one
  heartbeat while the child is live.
- **Coordinator N:** L1 over the next ready work, inheriting the arm/mode record.
  Whoever accepts the last task runs the aggregate review.
- **Leaves** report only to their coordinator. Owner questions wait in the master
  and the progress authority; the master answers only within existing grants, and
  work they do not block continues.

## L2 launch and watch

1. Write `kickoff-1.md` in the run directory (uncommitted; logs, `STOP` location),
   then launch one coordinator at a time:
   `claude --bg -n <run>-c1 --permission-mode <mode> "Read <run-dir>/kickoff-1.md and follow it. You are coordinator 1, handoff 0 of <M>."`
2. `SendMessage` with `notify_when_idle: true` (fires once, expires in 12 h), plus
   one heartbeat polling `claude agents --json --all` every >= 15 min, exiting on a
   `state` change, `STOP` or 3 h. After a wake, re-subscribe and restart it while
   the child is live; never subscribe or send input to a finished session.
3. Each wake, read `claude logs <run>-cN | tail -n 40` and the run directory; the
   first matching row wins:

| Observation | Action |
|---|---|
| `STOP` file | stop (below) |
| `failed`, `stopped`, or `blocked` on a prompt | tell the owner; no relaunch |
| blocking owner question | relay verbatim; launch nothing while open |
| final report | relay; stop |
| idle, last reply `HANDOFF kickoff-<N+1> ready`, kickoff says no live workers | check k < M and disk; launch N+1 the same way; note "coordinator N+1 launched, handoff k of M" |
| idle without that reply, work left | tell the owner; no relaunch |
| working, no progress or commit for 3 h | tell the owner; do not intervene |
| otherwise | wait |

A new kickoff file alone is not a handoff.

## Permission mode

Children run in the master's mode or narrower, with its tool restrictions, and
inherit the owner's grants, never more; if the launch line cannot reproduce them,
do not relay. Modes: `manual` (default, stalls unattended), `acceptEdits`, `plan`,
`auto`, `dontAsk`, `bypassPermissions`. For unattended runs the docs recommend
`auto`, or `dontAsk` with an allow list; when the current mode would stall, say so,
and the owner chooses. `--permission-prompts
none` is `-p` only. Bypass only when the owner names it, in a container or VM, as
non-root. A denied action blocks its lane and is an owner item.

## Kickoff file

```
# Kickoff: <run> coordinator <N> (handoff <k> of <M>)
Written <date> by <coordinator N-1 | master>.
Overrides (newest first): <dated mid-run setting changes>
## Owner rules (binding; pass on verbatim)
## Authority: progress authority + open-work query (or "interim authority: this
   file" while tracker writes are pending); level/arm/mode record; run dir
## State: root, branch, base, head; per lane: last peer-reviewed base, head, patch;
   live workers: none; evidence paths; residual findings and dispositions
## Next: ordered ready items, each with why it is ready
## Open owner items (non-blocking unless marked)
## Facts and machine lessons
## Settings: permission mode, handoff line, writer budgets, M, disk floor, lanes,
   peer review availability and granularity
```

State is a pointer (head SHA, tracker query, record path), not a status copy,
unless the kickoff is the interim authority. A mid-run change is prepended to the
overrides and messaged to the live coordinator.

## Stop

On the owner's word or a `STOP` file the master messages the coordinator "stop:
settle and hand off" and launches nothing further. The coordinator stops admitting,
settles leaves (TaskStop after a grace period, partial evidence kept), writes a
kickoff marked "stopped by owner" and exits. Use `claude stop <name>` only after 30
minutes without an answer; record the state as unknown and reconcile actual source
and worker state before resuming.

## Owner decisions

Level or permission mode; raising M or budgets; Critical/Major unresolved after the
one correction; Medium residuals; interface or invariant changes; push, PR, merge,
tag, release; destructive cleanup (branches, worktrees, caches the run did not
create); installs, logins, auth; a coordinator stopped without a kickoff; a stuck
session.
