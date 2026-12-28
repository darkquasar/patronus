# Levels, guardrails and the L2 relay (Codex)

Read this on the SKILL.md level-step triggers (codex-cli 0.167.0).
An L2 recommendation adds the handoff count, wall clock, why L1 would stall and
the table's settings.

## Guardrails (Codex)

| Setting | Default |
|---|---|
| Writer brief | "aim under ~150k tokens"; at ~60% with work left: commit green or save a WIP patch, write a handoff note, return PARTIAL |
| Writer nudge / stop | ~180k (`send_input`) / ~250k (`close_agent`), or the messaging and interrupt controls the session exposes, confirmed before admission; verify settlement after a stop; keep the brief target well below the stop; keep partial evidence |
| Native threads | `agents.max_concurrent_threads_per_session` (default 6) shared by all leaves; `agents.max_depth` 1: leaves cannot spawn |
| Building lanes | 2; one heavy job at a time under one `flock` lock; read-only reviews may run in parallel; tests always under `timeout` |
| Disk floor | larger of 15% free or 20 GiB, checked before each launch and composed check; build caches per lane or serialized, cleaning only this run's under the lock |
| Sandbox and approvals | the master's `-s` or narrower, `-c approval_policy="never"`, inherited by subagents; `danger-full-access` only when the owner names it, in a container or VM, as non-root; a stalling policy is the owner's call; a denied action blocks its lane and is an owner item |
| Handoff cap M (L2) | propose expected handoffs + 1, at least 4; the recorded level choice binds; master relays do not count |

- Writer modes (isolated implementer, parallel-ready) delegate all task work; the
  coordinator reads ~30-line reports, `git status`/`log` and log tails, not source,
  except what a decision or required verification needs.
  Serial lead mode implements, reading the same short output.
- Run `cmd > log 2>&1; echo "EXIT $?" >> log`; trust only the `EXIT` line.
- Wait with `wait_agent`, a result file or a lock, never a `pgrep -f`
  pattern matching the waiting shell.
- Name a required first step as step 1 and require it in the report.

## Handoff (both levels)

At its handoff line a coordinator stops admitting, settles workers, records results
in the progress authority, writes `kickoff-<N+1>.md` in a run
directory outside the checkout, and stops; it never launches its successor. At L1
it gives the owner a one-line command that starts the successor; at L2 it ends with
`HANDOFF kickoff-<N+1> ready` and exits, or at k = M writes `final.md` instead.

## L2 check

`codex exec --help` lists `--json` and `-o`, and `command -v tmux` succeeds; record
`codex --version`. Otherwise L2 is unavailable.

## L2 roles

- **Master:** no task work; reads kickoffs, the progress summary and output
  tails. Near ~200k tokens it writes a master kickoff (active coordinator,
  run directory, poll state), launches a successor master the same way as a
  coordinator, told "Read <run-dir>/master-kickoff-<k>.md and resume watching
  <run>-c<N>", and exits;
  the successor restarts one bounded poll while the coordinator is live.
- **Coordinator N:** L1 over the next ready work, inheriting the arm/mode record;
  whoever accepts the last task runs the aggregate review. It cannot receive
  messages, so before each admission it reads `overrides.md` and checks for `STOP`
  in the run directory.
- **Leaves** report only to their coordinator. Owner questions become open items
  in the progress authority and the last message; unblocked work continues, and one
  blocking all work ends the coordinator by a normal handoff. The master answers
  only within existing grants.

## L2 launch and watch

1. The run directory (kickoffs, logs, `overrides.md`, `STOP`) lies outside the
   checkout, within the owner-approved writable scope; `--add-dir` grants exactly
   it. Write `kickoff-<N>.md` and `c<N>.sh`, then run
   `tmux new-session -d -s <run>-c<N> "sh <run-dir>/c<N>.sh"`.

```
codex exec -C <root> -s <sandbox> --add-dir <run-dir> -c approval_policy="never" \
  --json -o <run-dir>/c<N>-last.md \
  "Read <run-dir>/kickoff-<N>.md and follow it. You are coordinator <N>, handoff <k> of <M>." \
  < /dev/null > <run-dir>/c<N>.jsonl 2> <run-dir>/c<N>.err
echo "EXIT $?" > <run-dir>/c<N>.exit
```

2. Watch with one bounded poll, re-run while work remains:
   `timeout 50m sh -c 'until [ -e <run-dir>/c<N>.exit ]; do sleep 300; done'`,
   or an optional `notify` program on agent-turn-complete (JSON argument) that
   touches a marker; neither wake alone proves exit or handoff.
3. Each wake or poll timeout, read `c<N>.exit`, `c<N>-last.md`, the last
   `turn.completed` usage in `c<N>.jsonl` and the run directory; the first matching row wins:

| Observation | Action |
|---|---|
| `STOP` file | stop (below) |
| non-zero exit, or no `c<N>.exit` and `tmux has-session -t <run>-c<N>` fails | tell the owner; no relaunch |
| owner question blocking all work | relay verbatim; launch nothing while open; answer in the next kickoff's overrides |
| unknown worker state | tell the owner; no relaunch |
| running, no progress or commit for 3 h | tell the owner; do not intervene |
| exit 0 and `final.md` | relay; stop |
| exit 0, last message `HANDOFF kickoff-<N+1> ready`, kickoff says no live workers | check k < M and disk; launch N+1; note "coordinator N+1 launched, handoff k of M" with any non-blocking question |
| otherwise | keep polling while the session is alive, else tell the owner |

A kickoff file without exit 0 and the matching reply is not a handoff.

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
## Settings: sandbox, approvals, handoff line, writer budgets, M, disk floor, lanes,
   peer review availability and granularity
```

State is a pointer (head SHA, tracker query, record path), not a status copy,
unless the kickoff is the interim authority (tickets.md). A mid-run change is
prepended to the overrides and written to `overrides.md`.

## Stop

On the owner's word or a `STOP` file the master launches nothing further. At its
next admission check the coordinator stops admitting, settles leaves (`close_agent`
after a grace period), writes a kickoff marked "stopped by
owner" and exits. Use `tmux kill-session -t <run>-c<N>` only after 30 minutes
without an exit; record the state as unknown and reconcile actual source and worker
state before resuming.

## Owner decisions

Level, sandbox or approvals; raising M or budgets; Critical/Major unresolved
after the one correction; Medium residuals; interface or invariant changes; push,
PR, merge, tag, release; destructive cleanup (branches, worktrees, caches the run
did not create); installs, logins, auth; a coordinator stopped without a kickoff;
a stuck session.
